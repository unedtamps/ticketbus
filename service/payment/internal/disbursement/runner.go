package disbursement

import (
	"context"
	"log/slog"
	"time"

	shareddb "github.com/unedtamps/ticketbus/pkg/db"
	"github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// Runner delivers both disbursement topics, claims refunds, and reconciles
// sent-but-unconfirmed payouts. One loop serves both ledgers.
type Runner struct {
	db          shareddb.DBTx
	ledgers     map[Kind]Ledger
	processor   domain.PaymentProcessor
	logger      *slog.Logger
	poll        time.Duration
	sweep       time.Duration
	failBackoff time.Duration
	reconcile   time.Duration
	staleAfter  time.Duration
}

// NewRunner creates the shared engine. sweepSec controls the refund claim
// cadence; reconcileSec controls how often dispatched rows are polled at the
// gateway (<= 0 disables reconciliation).
func NewRunner(
	db shareddb.DBTx,
	payout Ledger,
	refund Ledger,
	processor domain.PaymentProcessor,
	logger *slog.Logger,
	pollMs, sweepSec, reconcileSec int,
) *Runner {
	poll := time.Duration(pollMs) * time.Millisecond
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	sweep := time.Duration(sweepSec) * time.Second
	if sweep <= 0 {
		sweep = 60 * time.Second
	}
	r := &Runner{
		db:          db,
		ledgers:     map[Kind]Ledger{KindPayout: payout, KindRefund: refund},
		processor:   processor,
		logger:      logger,
		poll:        poll,
		sweep:       sweep,
		failBackoff: time.Second,
	}
	if reconcileSec > 0 {
		r.reconcile = time.Duration(reconcileSec) * time.Second
		r.staleAfter = 2 * r.reconcile
	}
	return r
}

// Run blocks until ctx is cancelled.
func (r *Runner) Run(ctx context.Context) {
	poller := time.NewTicker(r.poll)
	defer poller.Stop()
	sweeper := time.NewTicker(r.sweep)
	defer sweeper.Stop()

	var reconcileC <-chan time.Time
	if r.reconcile > 0 {
		reconciler := time.NewTicker(r.reconcile)
		defer reconciler.Stop()
		reconcileC = reconciler.C
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-sweeper.C:
			r.claim(ctx)
		case <-poller.C:
			if !r.processBatch(ctx) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(r.failBackoff):
				}
			}
		case <-reconcileC:
			r.reconcilePending(ctx)
		}
	}
}

// claim asks each ledger to move eligible rows into their in-flight state.
// Payout returns zero; refund creates its disbursement jobs here.
func (r *Runner) claim(ctx context.Context) {
	for kind, ledger := range r.ledgers {
		if ledger == nil {
			continue
		}
		n, err := ledger.Claim(ctx, 50)
		if err != nil {
			r.logger.Error("disbursement claim failed", "kind", kind, "error", err)
			continue
		}
		if n > 0 {
			r.logger.Info("disbursements claimed", "kind", kind, "count", n)
		}
	}
}

type outboxRow struct {
	ID           int64
	Topic        string
	Payload      []byte
	TraceContext *string
}

func (r *Runner) processBatch(ctx context.Context) bool {
	rows, err := r.db.Query(ctx, `
		SELECT id, topic, payload, trace_context
		FROM outbox
		WHERE delivered = false AND topic IN ($1, $2)
		ORDER BY id LIMIT 20`,
		dto.TopicPaymentDisbursement, dto.TopicRefundDisbursement)
	if err != nil {
		r.logger.Error("disbursement query failed", "error", err)
		return false
	}

	var batch []outboxRow
	for rows.Next() {
		var row outboxRow
		if err := rows.Scan(&row.ID, &row.Topic, &row.Payload, &row.TraceContext); err != nil {
			r.logger.Error("disbursement scan failed", "error", err)
			continue
		}
		batch = append(batch, row)
	}
	rows.Close()
	if len(batch) == 0 {
		return true
	}

	allOK := true
	for _, row := range batch {
		job, err := Decode(row.Topic, row.Payload)
		if err != nil {
			// A malformed payload cannot be retried into validity; retire it
			// so it cannot poison the batch forever.
			r.logger.Error("invalid disbursement payload; marking delivered",
				"id", row.ID, "topic", row.Topic, "error", err)
			r.markDelivered(ctx, row.ID)
			continue
		}
		ledger := r.ledgers[job.Kind]
		if ledger == nil {
			r.logger.Error("no ledger for disbursement kind; marking delivered",
				"id", row.ID, "kind", job.Kind)
			r.markDelivered(ctx, row.ID)
			continue
		}

		current, err := ledger.Current(ctx, job)
		if err != nil {
			r.logger.Error("disbursement state check failed",
				"id", row.ID, "kind", job.Kind, "error", err)
			allOK = false
			continue
		}
		if !current {
			r.logger.Info("stale disbursement job skipped",
				"id", row.ID, "kind", job.Kind, "ledger_id", job.LedgerID)
			r.markDelivered(ctx, row.ID)
			continue
		}

		if err := r.deliver(ctx, ledger, job, row.TraceContext); err != nil {
			r.logger.Warn("disbursement delivery failed, will retry",
				"id", row.ID, "kind", job.Kind, "ledger_id", job.LedgerID, "error", err)
			allOK = false
			continue
		}
		r.markDelivered(ctx, row.ID)
	}
	return allOK
}

func (r *Runner) markDelivered(ctx context.Context, id int64) {
	if _, err := r.db.Exec(ctx, `UPDATE outbox SET delivered = true WHERE id = $1`, id); err != nil {
		r.logger.Error("disbursement mark delivered failed", "id", id, "error", err)
	}
}

func (r *Runner) deliver(ctx context.Context, ledger Ledger, job Job, traceContext *string) error {
	deliverCtx := ctx
	if traceContext != nil && *traceContext != "" {
		deliverCtx = otel.GetTextMapPropagator().Extract(ctx,
			propagation.MapCarrier{"traceparent": *traceContext})
	}

	result, err := r.processor.CreatePayout(deliverCtx, domain.PayoutRequest{
		ReferenceID:       job.ReferenceID(),
		IdempotencyKey:    job.IdempotencyKey(),
		AmountRupiah:      job.AmountRupiah,
		Currency:          job.Currency,
		BankCode:          job.BankCode,
		AccountNumber:     job.AccountNumber,
		AccountHolderName: job.AccountHolderName,
		Description:       job.Description,
	})
	if err != nil {
		switch {
		case domain.IsAuthProcessorError(err):
			r.logger.Error(
				"disbursement gateway auth rejected — check the Xendit key has the MONEY-OUT permission",
				"kind", job.Kind, "ledger_id", job.LedgerID, "error", err,
			)
			return err
		case domain.IsPermanentProcessorError(err):
			r.logger.Warn("disbursement rejected by gateway",
				"kind", job.Kind, "ledger_id", job.LedgerID, "error", err)
			return ledger.Complete(ctx, job, FailedStatus(job.Kind), "", FailedReason(job.Kind))
		}
		return err
	}

	status, reason, terminal := Outcome(job.Kind, result.Status, result.FailureCode)
	if terminal {
		if err := ledger.Complete(ctx, job, status, result.ProviderRef, reason); err != nil {
			return err
		}
		r.logger.Info("disbursement settled",
			"kind", job.Kind,
			"ledger_id", job.LedgerID,
			"provider_ref", result.ProviderRef,
			"amount_rupiah", job.AmountRupiah,
			"status", status,
		)
		return nil
	}

	if err := ledger.AttachProviderRef(ctx, job, result.ProviderRef); err != nil {
		return err
	}
	r.logger.Info("disbursement submitted, awaiting gateway confirmation",
		"kind", job.Kind,
		"ledger_id", job.LedgerID,
		"provider_ref", result.ProviderRef,
		"gateway_status", result.Status,
	)
	return nil
}

const reconcileBatch = 50

func (r *Runner) reconcilePending(ctx context.Context) {
	olderThan := time.Now().Add(-r.staleAfter)
	for kind, ledger := range r.ledgers {
		if ledger == nil {
			continue
		}
		jobs, err := ledger.Reconcile(ctx, olderThan, reconcileBatch)
		if err != nil {
			r.logger.Error("disbursement reconcile query failed", "kind", kind, "error", err)
			continue
		}
		for _, job := range jobs {
			if job.ProviderRef == "" {
				continue
			}
			result, err := r.processor.GetPayout(ctx, job.ProviderRef)
			if err != nil {
				r.logger.Error("disbursement reconcile fetch failed",
					"kind", kind, "ledger_id", job.LedgerID,
					"provider_ref", job.ProviderRef, "error", err)
				continue
			}
			status, reason, terminal := Outcome(kind, result.Status, result.FailureCode)
			if !terminal {
				continue
			}
			if err := ledger.Complete(ctx, job, status, job.ProviderRef, reason); err != nil {
				r.logger.Error("disbursement reconcile complete failed",
					"kind", kind, "ledger_id", job.LedgerID, "error", err)
				continue
			}
			r.logger.Info("disbursement confirmed via reconciliation",
				"kind", kind,
				"ledger_id", job.LedgerID,
				"gateway_status", result.Status,
				"status", status,
			)
		}
	}
}
