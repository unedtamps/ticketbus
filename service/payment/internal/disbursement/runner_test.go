package disbursement

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain/mocks"
)

type ledgerCall struct {
	job         Job
	status      string
	providerRef string
	reason      string
}

type fakeLedger struct {
	kind          Kind
	completed     []ledgerCall
	attached      []ledgerCall
	claimCount    int
	claimErr      error
	current       bool
	currentErr    error
	reconcileJobs []Job
	reconcileErr  error
	findJob       Job
	findErr       error
}

func (f *fakeLedger) Kind() Kind { return f.kind }
func (f *fakeLedger) Claim(context.Context, int) (int, error) {
	return f.claimCount, f.claimErr
}
func (f *fakeLedger) Current(context.Context, Job) (bool, error) {
	return f.current, f.currentErr
}
func (f *fakeLedger) Complete(_ context.Context, job Job, status, providerRef, reason string) error {
	f.completed = append(f.completed, ledgerCall{job, status, providerRef, reason})
	return nil
}
func (f *fakeLedger) AttachProviderRef(_ context.Context, job Job, providerRef string) error {
	f.attached = append(f.attached, ledgerCall{job: job, providerRef: providerRef})
	return nil
}
func (f *fakeLedger) Reconcile(context.Context, time.Time, int) ([]Job, error) {
	return f.reconcileJobs, f.reconcileErr
}
func (f *fakeLedger) FindByProviderRef(context.Context, string) (Job, error) {
	return f.findJob, f.findErr
}

func testRunner(payout, refund Ledger, processor *mocks.MockPaymentProcessor) *Runner {
	return NewRunner(nil, payout, refund, processor,
		slog.New(slog.NewTextHandler(io.Discard, nil)), 10, 60, 0)
}

func payoutJob() Job {
	return Job{
		Kind:              KindPayout,
		LedgerID:          "payout-1",
		EventID:           "event-1",
		Attempt:           1,
		AmountRupiah:      50000,
		Currency:          "IDR",
		BankCode:          "BCA",
		AccountNumber:     "1234567890",
		AccountHolderName: "Organizer",
		Description:       "Event payout event-1",
	}
}

func TestRunner_DeliverPayoutSettles(t *testing.T) {
	ledger := &fakeLedger{kind: KindPayout}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().CreatePayout(mock.Anything, mock.MatchedBy(func(req domain.PayoutRequest) bool {
		return req.ReferenceID == "payout-1" &&
			req.IdempotencyKey == "payout-payout-1-1" &&
			req.AmountRupiah == 50000 &&
			req.AccountNumber == "1234567890"
	})).Return(&domain.PayoutResult{ProviderRef: "gw-1", Status: "SUCCEEDED"}, nil)

	r := testRunner(ledger, nil, processor)
	require.NoError(t, r.deliver(context.Background(), ledger, payoutJob(), nil))
	require.Len(t, ledger.completed, 1)
	assert.Equal(t, domain.PayoutStatusPaidOut, ledger.completed[0].status)
	assert.Equal(t, "gw-1", ledger.completed[0].providerRef)
}

func TestRunner_DeliverPayoutAcceptedAttaches(t *testing.T) {
	ledger := &fakeLedger{kind: KindPayout}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().CreatePayout(mock.Anything, mock.Anything).
		Return(&domain.PayoutResult{ProviderRef: "gw-1", Status: "PENDING"}, nil)

	r := testRunner(ledger, nil, processor)
	require.NoError(t, r.deliver(context.Background(), ledger, payoutJob(), nil))
	assert.Empty(t, ledger.completed)
	require.Len(t, ledger.attached, 1)
	assert.Equal(t, "gw-1", ledger.attached[0].providerRef)
}

func TestRunner_DeliverPermanentMarksFailed(t *testing.T) {
	ledger := &fakeLedger{kind: KindPayout}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().CreatePayout(mock.Anything, mock.Anything).
		Return(nil, &domain.PermanentProcessorError{Err: errors.New("bad account")})

	r := testRunner(ledger, nil, processor)
	require.NoError(t, r.deliver(context.Background(), ledger, payoutJob(), nil))
	require.Len(t, ledger.completed, 1)
	assert.Equal(t, domain.PayoutStatusFailed, ledger.completed[0].status)
	assert.Contains(t, ledger.completed[0].reason, "Detail rekening payout")
}

func TestRunner_DeliverAuthErrorReturnsError(t *testing.T) {
	ledger := &fakeLedger{kind: KindPayout}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().CreatePayout(mock.Anything, mock.Anything).
		Return(nil, &domain.AuthProcessorError{Err: errors.New("401")})

	r := testRunner(ledger, nil, processor)
	require.Error(t, r.deliver(context.Background(), ledger, payoutJob(), nil))
	assert.Empty(t, ledger.completed)
	assert.Empty(t, ledger.attached)
}

func TestRunner_DeliverRefundUsesAttemptKey(t *testing.T) {
	ledger := &fakeLedger{kind: KindRefund}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().CreatePayout(mock.Anything, mock.MatchedBy(func(req domain.PayoutRequest) bool {
		return req.ReferenceID == "refund-1" &&
			req.IdempotencyKey == "refund-refund-1-2"
	})).Return(&domain.PayoutResult{ProviderRef: "gw-r1", Status: "SUCCEEDED"}, nil)

	r := testRunner(nil, ledger, processor)
	job := Job{Kind: KindRefund, LedgerID: "refund-1", Attempt: 2, AmountRupiah: 10000, Currency: "IDR"}
	require.NoError(t, r.deliver(context.Background(), ledger, job, nil))
	require.Len(t, ledger.completed, 1)
	assert.Equal(t, domain.RefundSucceeded, ledger.completed[0].status)
}

func TestRunner_ClaimCallsBothLedgers(t *testing.T) {
	payout := &fakeLedger{kind: KindPayout}
	refund := &fakeLedger{kind: KindRefund, claimCount: 3}
	r := testRunner(payout, refund, mocks.NewMockPaymentProcessor(t))
	r.claim(context.Background())
	assert.Equal(t, 3, refund.claimCount)
}

func TestRunner_ReconcileSettlesTerminal(t *testing.T) {
	payout := &fakeLedger{
		kind:          KindPayout,
		reconcileJobs: []Job{{Kind: KindPayout, LedgerID: "p1", EventID: "e1", Attempt: 1, AmountRupiah: 100, ProviderRef: "gw-1"}},
	}
	refund := &fakeLedger{kind: KindRefund}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().GetPayout(mock.Anything, "gw-1").
		Return(&domain.PayoutResult{ProviderRef: "gw-1", Status: "COMPLETED"}, nil)

	r := testRunner(payout, refund, processor)
	r.reconcilePending(context.Background())
	require.Len(t, payout.completed, 1)
	assert.Equal(t, domain.PayoutStatusPaidOut, payout.completed[0].status)
}

func TestRunner_ReconcileIgnoresNonTerminal(t *testing.T) {
	payout := &fakeLedger{
		kind:          KindPayout,
		reconcileJobs: []Job{{Kind: KindPayout, LedgerID: "p1", EventID: "e1", Attempt: 1, AmountRupiah: 100, ProviderRef: "gw-1"}},
	}
	processor := mocks.NewMockPaymentProcessor(t)
	processor.EXPECT().GetPayout(mock.Anything, "gw-1").
		Return(&domain.PayoutResult{ProviderRef: "gw-1", Status: "PENDING"}, nil)

	r := testRunner(payout, &fakeLedger{kind: KindRefund}, processor)
	r.reconcilePending(context.Background())
	assert.Empty(t, payout.completed)
}
