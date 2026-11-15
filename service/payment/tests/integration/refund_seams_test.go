//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func makeProcessingRefund(t *testing.T, env *TestEnv, eventID string) (string, string) {
	t.Helper()
	cust, _, txnID := completedTransaction(t, env, eventID)
	require.NoError(t, env.svc.SaveRefundAccount(context.Background(),
		cust.id, "BCA", "1234567890", "Customer"))
	require.NoError(t, env.svc.HandleEventCancelled(context.Background(), eventID))
	_ = cust

	var refundID string
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT id FROM refund_requests WHERE transaction_id=$1`, txnID).Scan(&refundID))

	result, err := env.mock.CreatePayout(context.Background(), domain.PayoutRequest{
		ReferenceID:       "gw-" + refundID,
		AmountRupiah:      defaultAmount,
		Currency:          "IDR",
		BankCode:          "BCA",
		AccountNumber:     "1234567890",
		Description:       "TicketBus refund",
		AccountHolderName: "Customer",
	})
	require.NoError(t, err)

	_, err = env.payPool.Exec(context.Background(), `
		UPDATE refund_requests
		SET status='processing', provider_ref=$2, attempt=0
		WHERE id=$1`, refundID, result.ProviderRef)
	require.NoError(t, err)
	_, err = env.payPool.Exec(context.Background(), `
		UPDATE transactions SET refund_status='processing' WHERE id=$1`, txnID)
	require.NoError(t, err)
	return refundID, txnID
}

func TestRetryRefund_ProcessingSucceededSettlesInsteadOfRepaying(t *testing.T) {
	env := getTestEnv()
	refundID, txnID := makeProcessingRefund(t, env, newEventID())
	env.mock.SetPayoutStatus(domain.GatewayPayoutSucceeded)

	require.NoError(t, env.svc.RetryRefund(context.Background(), refundID))

	var status string
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status FROM refund_requests WHERE id=$1`, refundID).Scan(&status))
	assert.Equal(t, domain.RefundSucceeded, status)
	assert.Equal(t, domain.RefundSucceeded, env.refundStatus(t, txnID))
}

func TestRetryRefund_ProcessingInFlightRejects(t *testing.T) {
	env := getTestEnv()
	refundID, _ := makeProcessingRefund(t, env, newEventID())
	env.mock.SetPayoutStatus(domain.GatewayPayoutPending)

	err := env.svc.RetryRefund(context.Background(), refundID)
	assert.ErrorIs(t, err, domain.ErrRefundInFlight)

	var status string
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status FROM refund_requests WHERE id=$1`, refundID).Scan(&status))
	assert.Equal(t, domain.RefundProcessing, status)
}

func TestRetryRefund_ProcessingFailedResets(t *testing.T) {
	env := getTestEnv()
	refundID, txnID := makeProcessingRefund(t, env, newEventID())
	env.mock.SetPayoutStatus(domain.GatewayPayoutFailed)

	require.NoError(t, env.svc.RetryRefund(context.Background(), refundID))

	var status string
	var attempt int
	require.NoError(t, env.payPool.QueryRow(context.Background(),
		`SELECT status, attempt FROM refund_requests WHERE id=$1`, refundID).Scan(&status, &attempt))
	assert.Equal(t, domain.RefundPending, status)
	assert.Equal(t, 1, attempt)
	assert.Equal(t, domain.RefundPending, env.refundStatus(t, txnID))
}
