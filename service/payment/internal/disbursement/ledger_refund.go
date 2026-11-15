package disbursement

import (
	"context"
	"errors"
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// RefundLedger adapts the customer refund repository to the shared engine.
type RefundLedger struct {
	repo domain.RefundRepository
}

// NewRefundLedger creates the customer refund adapter.
func NewRefundLedger(repo domain.RefundRepository) *RefundLedger {
	return &RefundLedger{repo: repo}
}

func (l *RefundLedger) Kind() Kind { return KindRefund }

// Claim moves pending refunds with a destination to processing and enqueues
// their disbursement jobs.
func (l *RefundLedger) Claim(ctx context.Context, limit int) (int, error) {
	rows, err := l.repo.ListPendingWithDestination(ctx, limit)
	if err != nil {
		return 0, err
	}
	claimed := 0
	for _, r := range rows {
		job := dto.RefundDisbursementRequested{
			RefundID:          r.RefundID,
			Attempt:           r.Attempt,
			AmountRupiah:      r.AmountRupiah,
			Currency:          r.Currency,
			ChannelCode:       r.ChannelCode,
			AccountNumber:     r.AccountNumber,
			AccountHolderName: r.AccountHolderName,
			Description:       "TicketBus refund",
		}
		applied, err := l.repo.ClaimForDisbursement(ctx, r.RefundID, job)
		if err != nil {
			return claimed, err
		}
		if applied {
			claimed++
		}
	}
	return claimed, nil
}

func (l *RefundLedger) Current(ctx context.Context, job Job) (bool, error) {
	refund, err := l.repo.FindByID(ctx, job.LedgerID)
	if errors.Is(err, domain.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return refund.Status == domain.RefundProcessing &&
		refund.Attempt == job.Attempt &&
		refund.ProviderRef == "", nil
}

func (l *RefundLedger) Complete(ctx context.Context, job Job, status, providerRef, reason string) error {
	return l.repo.Complete(ctx, job.LedgerID, status, providerRef, reason)
}

func (l *RefundLedger) AttachProviderRef(ctx context.Context, job Job, providerRef string) error {
	return l.repo.AttachProviderRef(ctx, job.LedgerID, providerRef)
}

func (l *RefundLedger) Reconcile(ctx context.Context, olderThan time.Time, limit int) ([]Job, error) {
	rows, err := l.repo.ListDispatchedStale(ctx, olderThan, limit)
	if err != nil {
		return nil, err
	}
	jobs := make([]Job, 0, len(rows))
	for _, r := range rows {
		jobs = append(jobs, Job{
			Kind:         KindRefund,
			LedgerID:     r.ID,
			EventID:      r.EventID,
			Attempt:      r.Attempt,
			AmountRupiah: r.AmountRupiah,
			Currency:     r.Currency,
			ProviderRef:  r.ProviderRef,
			Status:       r.Status,
		})
	}
	return jobs, nil
}

func (l *RefundLedger) FindByProviderRef(ctx context.Context, providerRef string) (Job, error) {
	r, err := l.repo.FindByProviderRef(ctx, providerRef)
	if errors.Is(err, domain.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return Job{
		Kind:         KindRefund,
		LedgerID:     r.ID,
		EventID:      r.EventID,
		Attempt:      r.Attempt,
		AmountRupiah: r.AmountRupiah,
		Currency:     r.Currency,
		ProviderRef:  r.ProviderRef,
		Status:       r.Status,
	}, nil
}
