//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdto "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

func completedTransaction(t *testing.T, env *TestEnv, eventID string) (customer, string, string) {
	t.Helper()
	cust := newCustomer()
	bookingID := uuid.NewString()
	env.seedTxn(t, cust, bookingID, eventID, defaultAmount, time.Hour)
	env.initiate(t, cust, bookingID)
	env.postCompletedWebhook(t, bookingID)
	return cust, bookingID, env.txnIDByBooking(t, bookingID)
}

func TestRefund_CancelBlockedWhilePayoutPending(t *testing.T) {
	env := getTestEnv()
	eventID := newEventID()
	_, _, txnID := completedTransaction(t, env, eventID)
	ctx := context.Background()

	_, err := env.payPool.Exec(ctx,
		`UPDATE transactions SET payout_status='pending' WHERE id=$1`, txnID)
	require.NoError(t, err)

	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))
	var n int
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Zero(t, n, "a pending organizer payout must block an automatic refund")
	assert.Equal(t, "none", env.refundStatus(t, txnID))

	// A failed payout is no longer a double-pay risk, so the refund is allowed.
	_, err = env.payPool.Exec(ctx,
		`UPDATE transactions SET payout_status='failed' WHERE id=$1`, txnID)
	require.NoError(t, err)
	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Equal(t, 1, n)
	assert.Equal(t, "pending", env.refundStatus(t, txnID),
		"refund creation and the transaction mirror are atomic")

	// Reprocessing must not create a second refund or regress the mirror.
	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Equal(t, 1, n)
	assert.Equal(t, "pending", env.refundStatus(t, txnID))
}

func TestRefund_LatePaymentRequestDoesNotDuplicateCancelRefund(t *testing.T) {
	env := getTestEnv()
	eventID := newEventID()
	_, bookingID, txnID := completedTransaction(t, env, eventID)
	ctx := context.Background()

	// The cancellation already refunded this transaction under its own
	// idempotency key ("event-cancelled:<txn>").
	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))

	// The late-payment path uses a different key per transaction
	// ("late-payment:<txn>"), so only the one-refund-per-transaction guard
	// stops the same money from being refunded twice.
	require.NoError(t, env.svc.HandleRefundRequested(ctx, sdto.RefundRequested{
		TransactionID: txnID,
		BookingID:     bookingID,
		EventID:       eventID,
		Reason:        "late_payment_after_cancelled",
	}))

	var n int
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Equal(t, 1, n, "a completed transaction can be refunded exactly once")
	assert.Equal(t, "pending", env.refundStatus(t, txnID))
}

// TestRefund_LatePaymentAfterCancellation covers the ordering hole: the event
// is cancelled while the payment is still pending, so the cancel pass has
// nothing to refund; the money arrives afterwards. Ticketing publishes
// refund.requested when it cannot confirm the booking, and payment refunds it.
func TestRefund_LatePaymentAfterCancellation(t *testing.T) {
	env := getTestEnv()
	eventID := newEventID()
	ctx := context.Background()

	cust := newCustomer()
	bookingID := uuid.NewString()
	env.seedTxn(t, cust, bookingID, eventID, defaultAmount, time.Hour)
	env.initiate(t, cust, bookingID)

	// Cancellation happens while the transaction is still pending: there is no
	// captured money yet, so no refund is created.
	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))

	// The customer pays afterwards.
	env.postCompletedWebhook(t, bookingID)
	txnID := env.txnIDByBooking(t, bookingID)

	// Ticketing could not confirm the booking and asks for the refund.
	require.NoError(t, env.svc.HandleRefundRequested(ctx, sdto.RefundRequested{
		TransactionID: txnID,
		BookingID:     bookingID,
		EventID:       eventID,
		Reason:        "late_payment_after_cancelled",
	}))

	var n int
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Equal(t, 1, n, "the late payment must be refunded")
	assert.Equal(t, "pending", env.refundStatus(t, txnID))

	// At-least-once delivery: a redelivered request must not refund again.
	require.NoError(t, env.svc.HandleRefundRequested(ctx, sdto.RefundRequested{
		TransactionID: txnID,
		BookingID:     bookingID,
		EventID:       eventID,
		Reason:        "late_payment_after_cancelled",
	}))
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestRefund_CancelBlockedAfterPayoutPaidOut(t *testing.T) {
	env := getTestEnv()
	eventID := newEventID()
	_, _, txnID := completedTransaction(t, env, eventID)
	ctx := context.Background()

	_, err := env.payPool.Exec(ctx,
		`UPDATE transactions SET payout_status='paid_out' WHERE id=$1`, txnID)
	require.NoError(t, err)

	require.NoError(t, env.svc.HandleEventCancelled(ctx, eventID))
	var n int
	require.NoError(t, env.payPool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&n))
	assert.Zero(t, n, "a paid-out organizer payout must not be refunded automatically")
}

// makeProcessingRefund drives a refund to the in-flight state against the fake
// gateway, returning the refund id, its transaction id, and the payout id
// fake-xendit issued so tests can control that payout's gateway status.
func makeProcessingRefund(t *testing.T, env *TestEnv, eventID string) (refundID, txnID, providerRef string) {
	t.Helper()
	cust, _, txnID := completedTransaction(t, env, eventID)
	require.NoError(t, env.svc.SaveRefundAccount(context.Background(),
		cust.id, "BCA", "1234567890", "Customer"))
	require.NoError(t, env.svc.HandleEventCancelled(context.Background(), eventID))
	_ = cust

	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT id FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&refundID))

	result, err := env.proc.CreatePayout(context.Background(), domain.PayoutRequest{
		ReferenceID:       "gw-" + refundID,
		AmountRupiah:      defaultAmount,
		Currency:          "IDR",
		BankCode:          "BCA",
		AccountNumber:     "1234567890",
		Description:       "TicketBus refund",
		AccountHolderName: "Customer",
	})
	require.NoError(t, err)
	providerRef = result.ProviderRef
	// The fake gateway reports refund payouts as SUCCEEDED by default; park
	// this one in an in-flight state so RetryRefund has to ask the gateway.
	require.True(t, env.xendit.SetPayoutStatus(providerRef, domain.GatewayPayoutPending, ""),
		"fake gateway has no payout %q", providerRef)

	_, err = env.payPool.Exec(context.Background(), `
		UPDATE refund_requests
		SET status='processing', provider_ref=$2, attempt=0
		WHERE id=$1`, refundID, providerRef)
	require.NoError(t, err)
	_, err = env.payPool.Exec(context.Background(), `
		UPDATE transactions SET refund_status='processing' WHERE id=$1`, txnID)
	require.NoError(t, err)
	return refundID, txnID, providerRef
}

func TestRetryRefund_ProcessingSucceededSettlesInsteadOfRepaying(t *testing.T) {
	env := getTestEnv()
	refundID, txnID, providerRef := makeProcessingRefund(t, env, newEventID())
	require.True(t, env.xendit.SetPayoutStatus(providerRef, domain.GatewayPayoutSucceeded, ""))

	require.NoError(t, env.svc.RetryRefund(context.Background(), refundID))

	var status string
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status FROM refund_requests WHERE id=$1`, refundID).Scan(&status))
	assert.Equal(t, domain.RefundSucceeded, status)
	assert.Equal(t, domain.RefundSucceeded, env.refundStatus(t, txnID))
}

func TestRetryRefund_ProcessingInFlightRejects(t *testing.T) {
	env := getTestEnv()
	refundID, _, providerRef := makeProcessingRefund(t, env, newEventID())
	require.True(t, env.xendit.SetPayoutStatus(providerRef, domain.GatewayPayoutPending, ""))

	err := env.svc.RetryRefund(context.Background(), refundID)
	assert.ErrorIs(t, err, domain.ErrRefundInFlight)

	var status string
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status FROM refund_requests WHERE id=$1`, refundID).Scan(&status))
	assert.Equal(t, domain.RefundProcessing, status)
}

func TestRetryRefund_ProcessingFailedResets(t *testing.T) {
	env := getTestEnv()
	refundID, txnID, providerRef := makeProcessingRefund(t, env, newEventID())
	require.True(t, env.xendit.SetPayoutStatus(
		providerRef, domain.GatewayPayoutFailed, "INSUFFICIENT_BALANCE"))

	require.NoError(t, env.svc.RetryRefund(context.Background(), refundID))

	var status string
	var attempt int
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status, attempt FROM refund_requests WHERE id=$1`, refundID).Scan(&status, &attempt))
	assert.Equal(t, domain.RefundPending, status)
	assert.Equal(t, 1, attempt)
	assert.Equal(t, domain.RefundPending, env.refundStatus(t, txnID))
}
