package application_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sdto "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain/mocks"
	fixtures "github.com/unedtamps/ticketbus/service/payment/internal/testfixtures"
)

// HandleRefundRequested is the consumer side of ticketing's late-payment
// refund request: the money was captured, but the booking can no longer be
// confirmed, so payment refunds it exactly once.

func TestHandleRefundRequested_CreatesRefund(t *testing.T) {
	txnRepo := mocks.NewMockTransactionRepository(t)
	refundRepo := mocks.NewMockRefundRepository(t)
	svc := newPaymentService(t, txnRepo, refundRepo, mocks.NewMockPaymentProcessor(t),
		mocks.NewMockEventConsumer(t))
	ctx := context.Background()

	txn := fixtures.NewTestTransaction(
		fixtures.WithTransactionID("txn-1"),
		fixtures.WithTransactionBookingID("book-1"),
		fixtures.WithTransactionStatus(domain.StatusCompleted),
		fixtures.WithTransactionAmount(25000),
	)
	txnRepo.EXPECT().FindByID(ctx, "txn-1").Return(txn, nil)
	refundRepo.EXPECT().Create(ctx, mock.MatchedBy(func(r *domain.RefundRequest) bool {
		return r.TransactionID == "txn-1" &&
			r.BookingID == "book-1" &&
			r.AmountRupiah == 25000 &&
			r.Status == domain.RefundPending &&
			r.IdempotencyKey == "late-payment:txn-1" &&
			r.Reason == "late_payment_after_cancelled"
	})).Return(nil)

	err := svc.HandleRefundRequested(ctx, sdto.RefundRequested{
		TransactionID: "txn-1",
		BookingID:     "book-1",
		EventID:       "event-1",
		Reason:        "late_payment_after_cancelled",
	})
	require.NoError(t, err)
}

func TestHandleRefundRequested_SkipsTransactionWithoutCapturedMoney(t *testing.T) {
	txnRepo := mocks.NewMockTransactionRepository(t)
	refundRepo := mocks.NewMockRefundRepository(t)
	svc := newPaymentService(t, txnRepo, refundRepo, mocks.NewMockPaymentProcessor(t),
		mocks.NewMockEventConsumer(t))
	ctx := context.Background()

	txnRepo.EXPECT().FindByID(ctx, "txn-1").Return(fixtures.NewTestTransaction(
		fixtures.WithTransactionID("txn-1"),
		fixtures.WithTransactionStatus(domain.StatusExpired),
	), nil)

	err := svc.HandleRefundRequested(ctx, sdto.RefundRequested{TransactionID: "txn-1"})
	require.NoError(t, err)
}

func TestHandleRefundRequested_UnknownTransactionIsIgnored(t *testing.T) {
	txnRepo := mocks.NewMockTransactionRepository(t)
	svc := newPaymentServiceDefaults(t, txnRepo, mocks.NewMockPaymentProcessor(t),
		mocks.NewMockEventConsumer(t))
	ctx := context.Background()

	txnRepo.EXPECT().FindByID(ctx, "txn-1").Return(nil, pgx.ErrNoRows)

	err := svc.HandleRefundRequested(ctx, sdto.RefundRequested{TransactionID: "txn-1"})
	require.NoError(t, err)
}

func TestHandleRefundRequested_PayoutGuardIsNotRetried(t *testing.T) {
	txnRepo := mocks.NewMockTransactionRepository(t)
	refundRepo := mocks.NewMockRefundRepository(t)
	svc := newPaymentService(t, txnRepo, refundRepo, mocks.NewMockPaymentProcessor(t),
		mocks.NewMockEventConsumer(t))
	ctx := context.Background()

	txnRepo.EXPECT().FindByID(ctx, "txn-1").Return(fixtures.NewTestTransaction(
		fixtures.WithTransactionID("txn-1"),
		fixtures.WithTransactionStatus(domain.StatusCompleted),
	), nil)
	refundRepo.EXPECT().Create(ctx, mock.Anything).Return(domain.ErrRefundBlockedByPayout)

	// The payout guard is a deliberate business outcome, not a transient
	// failure: the message must be committed, not retried forever.
	err := svc.HandleRefundRequested(ctx, sdto.RefundRequested{TransactionID: "txn-1"})
	require.NoError(t, err)
}
