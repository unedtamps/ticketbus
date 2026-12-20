// Package disbursement is the single execution engine for money leaving the
// platform. It drives organizer payouts and customer refunds through the same
// outbox delivery loop, gateway outcome mapper, reconciliation poll, and
// webhook resolver; the two ledgers keep their own tables and business rules.
package disbursement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// Kind distinguishes the two business products that share this engine.
type Kind string

const (
	KindPayout Kind = "organizer_payout"
	KindRefund Kind = "customer_refund"
)

// ErrNotFound is returned by a ledger lookup when no row owns the provider ref.
var ErrNotFound = errors.New("disbursement not found")

// Job is the normalized unit this engine executes. It is built from an
// outbox payload or from a ledger row during reconciliation.
type Job struct {
	Kind              Kind
	LedgerID          string
	EventID           string
	Attempt           int
	AmountRupiah      int64
	Currency          string
	BankCode          string
	AccountNumber     string
	AccountHolderName string
	Description       string
	ProviderRef       string
	Status            string
}

// ReferenceID is the value sent to the gateway as reference_id.
func (j Job) ReferenceID() string { return j.LedgerID }

// IdempotencyKey is the gateway idempotency key. The attempt is part of it so
// an explicit retry gets a fresh payout rather than replaying a stored failure.
func (j Job) IdempotencyKey() string {
	prefix := "payout"
	if j.Kind == KindRefund {
		prefix = "refund"
	}
	return fmt.Sprintf("%s-%s-%d", prefix, j.LedgerID, j.Attempt)
}

// Ledger is the adapter contract for one business ledger. The shared runner
// owns delivery and reconciliation; each adapter owns its table's guards.
type Ledger interface {
	Kind() Kind
	// Claim moves eligible rows to their in-flight state and writes their
	// disbursement outbox rows. Payout is driven by an earlier Kafka request
	// and returns zero.
	Claim(ctx context.Context, limit int) (int, error)
	// Current reports whether this exact job is still the ledger's open work.
	// It rejects stale outbox rows left behind by a retry.
	Current(ctx context.Context, job Job) (bool, error)
	Complete(ctx context.Context, job Job, status, providerRef, reason string) error
	AttachProviderRef(ctx context.Context, job Job, providerRef string) error
	// Reconcile returns jobs already sent to the gateway that are due for a
	// status poll.
	Reconcile(ctx context.Context, olderThan time.Time, limit int) ([]Job, error)
	FindByProviderRef(ctx context.Context, providerRef string) (Job, error)
}

// Decode turns an outbox row into a Job.
func Decode(topic string, payload []byte) (Job, error) {
	switch topic {
	case dto.TopicPaymentDisbursement:
		var p dto.PaymentDisbursementRequested
		if err := json.Unmarshal(payload, &p); err != nil {
			return Job{}, fmt.Errorf("invalid payout disbursement payload: %w", err)
		}
		return Job{
			Kind:              KindPayout,
			LedgerID:          p.PayoutID,
			EventID:           p.EventID,
			Attempt:           p.Attempt,
			AmountRupiah:      p.AmountRupiah,
			Currency:          p.Currency,
			BankCode:          p.BankCode,
			AccountNumber:     p.BankAccountNumber,
			AccountHolderName: p.BankAccountHolderName,
			Description:       p.Description,
		}, nil

	case dto.TopicRefundDisbursement:
		var r dto.RefundDisbursementRequested
		if err := json.Unmarshal(payload, &r); err != nil {
			return Job{}, fmt.Errorf("invalid refund disbursement payload: %w", err)
		}
		return Job{
			Kind:              KindRefund,
			LedgerID:          r.RefundID,
			Attempt:           r.Attempt,
			AmountRupiah:      r.AmountRupiah,
			Currency:          r.Currency,
			BankCode:          r.ChannelCode,
			AccountNumber:     r.AccountNumber,
			AccountHolderName: r.AccountHolderName,
			Description:       r.Description,
		}, nil

	default:
		return Job{}, fmt.Errorf("unknown disbursement topic %q", topic)
	}
}

// Outcome maps a gateway status to the local status for the job's ledger.
func Outcome(kind Kind, gatewayStatus, failureCode string) (status, reason string, terminal bool) {
	if kind == KindRefund {
		return domain.RefundOutcome(gatewayStatus, failureCode)
	}
	return domain.PayoutOutcome(gatewayStatus, failureCode)
}

// FailedStatus is the terminal local status for a permanent gateway rejection.
func FailedStatus(kind Kind) string {
	if kind == KindRefund {
		return domain.RefundFailed
	}
	return domain.PayoutStatusFailed
}

// FailedReason is the user-facing reason for a permanent gateway rejection.
func FailedReason(kind Kind) string {
	if kind == KindRefund {
		return "Detail rekening refund tidak diterima oleh penyedia pembayaran. Periksa kembali nomor dan nama pemilik rekening."
	}
	return "Detail rekening payout tidak diterima oleh penyedia pembayaran. Periksa kembali nomor dan nama pemilik rekening."
}

// IsOpen reports whether the ledger row is still waiting for a gateway
// confirmation. Terminal rows must not be re-settled by a late webhook.
func IsOpen(kind Kind, status string) bool {
	if kind == KindRefund {
		return status == domain.RefundProcessing
	}
	return status == domain.PayoutStatusPending
}

// Resolver finds the ledger that owns a gateway provider ref. Payout is tried
// first, matching the historical webhook precedence.
type Resolver struct {
	ledgers []Ledger
}

// NewResolver creates a resolver over the available ledgers.
func NewResolver(ledgers ...Ledger) *Resolver {
	return &Resolver{ledgers: ledgers}
}

// Resolve returns the job and the ledger that owns providerRef.
func (r *Resolver) Resolve(ctx context.Context, providerRef string) (Job, Ledger, error) {
	for _, ledger := range r.ledgers {
		job, err := ledger.FindByProviderRef(ctx, providerRef)
		if err == nil {
			return job, ledger, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return Job{}, nil, err
		}
	}
	return Job{}, nil, ErrNotFound
}
