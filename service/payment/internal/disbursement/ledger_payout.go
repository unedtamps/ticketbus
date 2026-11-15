package disbursement

import (
	"context"
	"errors"
	"time"

	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// PayoutLedger adapts the organizer payout repository to the shared engine.
type PayoutLedger struct {
	repo domain.PayoutRepository
}

// NewPayoutLedger creates the organizer payout adapter.
func NewPayoutLedger(repo domain.PayoutRepository) *PayoutLedger {
	return &PayoutLedger{repo: repo}
}

func (l *PayoutLedger) Kind() Kind { return KindPayout }

// Claim is a no-op: payouts are created by the ticketing payout request and
// prepared by the payment consumer, not swept by this engine.
func (l *PayoutLedger) Claim(context.Context, int) (int, error) { return 0, nil }

func (l *PayoutLedger) Current(ctx context.Context, job Job) (bool, error) {
	p, err := l.repo.FindByEvent(ctx, job.EventID, job.Attempt)
	if errors.Is(err, domain.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return p.Status == domain.PayoutStatusPending && p.ProviderRef == "", nil
}

func (l *PayoutLedger) Complete(ctx context.Context, job Job, status, providerRef, reason string) error {
	return l.repo.Complete(ctx, job.EventID, job.Attempt, status, job.AmountRupiah, providerRef, reason)
}

func (l *PayoutLedger) AttachProviderRef(ctx context.Context, job Job, providerRef string) error {
	return l.repo.AttachProviderRef(ctx, job.EventID, job.Attempt, providerRef)
}

func (l *PayoutLedger) Reconcile(ctx context.Context, olderThan time.Time, limit int) ([]Job, error) {
	rows, err := l.repo.ListPendingDispatched(ctx, olderThan, limit)
	if err != nil {
		return nil, err
	}
	jobs := make([]Job, 0, len(rows))
	for _, p := range rows {
		jobs = append(jobs, Job{
			Kind:         KindPayout,
			LedgerID:     p.ID,
			EventID:      p.EventID,
			Attempt:      p.Attempt,
			AmountRupiah: p.AmountRupiah,
			Currency:     p.Currency,
			ProviderRef:  p.ProviderRef,
			Status:       p.Status,
		})
	}
	return jobs, nil
}

func (l *PayoutLedger) FindByProviderRef(ctx context.Context, providerRef string) (Job, error) {
	p, err := l.repo.FindByProviderRef(ctx, providerRef)
	if errors.Is(err, domain.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return Job{
		Kind:         KindPayout,
		LedgerID:     p.ID,
		EventID:      p.EventID,
		Attempt:      p.Attempt,
		AmountRupiah: p.AmountRupiah,
		Currency:     p.Currency,
		ProviderRef:  p.ProviderRef,
		Status:       p.Status,
	}, nil
}
