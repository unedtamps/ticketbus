//go:build e2e

package e2e

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE2E_Expiry_WebhookExpiresBooking(t *testing.T) {
	env := getTestEnv()

	eventID, ticketTypes := env.publishedEvent(t)
	tt := ticketTypes[0]
	availableBefore := tt.Available

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 2, tt.PriceRupiah)
	require.Equal(t, availableBefore-2, env.availableSeats(t, eventID, tt.ID),
		"reserved seats are held")

	env.payBooking(t, cust, bookingID)
	env.expireSessionViaGateway(t, bookingID)

	env.waitPaymentStatus(t, cust, bookingID, "expired", txnTimeout)
	env.waitBookingStatus(t, cust, bookingID, "expired", settleTimeout)
	assert.Equal(t, availableBefore, env.availableSeats(t, eventID, tt.ID),
		"seats should be released after the session expires")
}

// TestE2E_Webhook_SessionMismatchIgnored documents a sharp edge in the webhook
// handler: when the delivered payment_session_id does not match the one stored
// on the transaction, the delivery is acknowledged with 200 but changes nothing.
// Acknowledging rather than erroring is deliberate — it stops the gateway from
// retrying a delivery that will never apply.
//
// This is why a test must call the initiate endpoint before delivering a
// webhook: before that, transactions.provider_ref is empty, so a webhook
// carrying a session id would be silently dropped.
func TestE2E_Webhook_SessionMismatchIgnored(t *testing.T) {
	env := getTestEnv()

	eventID, ticketTypes := env.publishedEvent(t)
	tt := ticketTypes[0]

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 1, tt.PriceRupiah)

	env.waitPaymentStatus(t, cust, bookingID, "initiated", txnTimeout)

	status := env.deliverWebhook(t, "payment_session.completed", bookingID, "ps-fake-some-other-booking")
	assert.Equal(t, http.StatusOK, status, "mismatched delivery is acknowledged, not retried")

	assert.Equal(t, "initiated", env.paymentStatus(t, cust, bookingID),
		"a mismatched session id must not change the transaction")
	assert.Equal(t, "pending", env.getBooking(t, cust, bookingID).Status,
		"a mismatched session id must not confirm the booking")
}

func TestE2E_Webhook_RejectsBadCallbackToken(t *testing.T) {
	env := getTestEnv()

	eventID, ticketTypes := env.publishedEvent(t)
	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, ticketTypes[0].ID, 1, ticketTypes[0].PriceRupiah)
	sessionID := env.payBooking(t, cust, bookingID)

	status, body, err := env.doJSON(http.MethodPost, "/api/payments/webhook", map[string]interface{}{
		"event": "payment_session.completed",
		"data": map[string]string{
			"reference_id":       bookingID,
			"payment_session_id": sessionID,
			"status":             "COMPLETED",
		},
	}, map[string]string{"x-callback-token": "wrong-token"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, status, "body: %s", body)

	assert.Equal(t, "pending", env.paymentStatus(t, cust, bookingID),
		"a rejected webhook must not settle the transaction")
}
