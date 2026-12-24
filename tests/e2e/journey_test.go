//go:build e2e

package e2e

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGateway_RequiresIdentity(t *testing.T) {
	env := getTestEnv()

	t.Run("no token is rejected by forward-auth", func(t *testing.T) {
		status, body, err := env.doJSON(http.MethodPost, "/api/events", map[string]string{
			"title": "Bad",
		}, nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, status, "body: %s", body)
	})

	t.Run("garbage token is rejected by forward-auth", func(t *testing.T) {
		status, _, err := env.doJSON(http.MethodPost, "/api/events", map[string]string{
			"title": "Bad",
		}, map[string]string{"Authorization": "Bearer not-a-real-jwt"})
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, status)
	})

	t.Run("valid token is accepted and identity reaches the service", func(t *testing.T) {
		eo := env.registerEO(t)

		created := env.createEvent(t, eo, 100)
		detail := env.fetchEvent(t, created.Event.ID)
		require.NotEmpty(t, detail.Event.ID)

		status, body, err := env.doJSON(http.MethodGet, "/api/events/mine", nil, bearer(eo))
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status, "mine: %s", body)
		assert.Contains(t, string(body), created.Event.ID,
			"organizer should see the event it created through forward-auth")
	})

	t.Run("customer cannot reach an organizer-only route", func(t *testing.T) {
		cust := env.registerCustomer(t)
		status, _, err := env.doJSON(http.MethodPost, "/api/events", map[string]string{
			"title": "Bad",
		}, bearer(cust))
		require.NoError(t, err)
		assert.Equal(t, http.StatusForbidden, status,
			"RequireRole(customer) should reject an event create")
	})
}

func TestE2E_FullBookingJourney(t *testing.T) {
	env := getTestEnv()

	eventID, ticketTypes := env.publishedEvent(t)
	tt := ticketTypes[0]

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 1, tt.PriceRupiah)
	require.Equal(t, "pending", env.getBooking(t, cust, bookingID).Status)

	env.settleBooking(t, cust, bookingID)

	confirmed := env.getBooking(t, cust, bookingID)
	assert.Equal(t, "confirmed", confirmed.Status)
	assert.Equal(t, "completed", env.paymentStatus(t, cust, bookingID))
}

func TestE2E_Webhook_RealGatewayPayload(t *testing.T) {
	env := getTestEnv()

	eventID, ticketTypes := env.publishedEvent(t)
	cust := env.registerCustomer(t)
	tt := ticketTypes[0]

	bookingID := env.reserve(t, cust, eventID, tt.ID, 1, tt.PriceRupiah)
	sessionID := env.payBooking(t, cust, bookingID)

	env.postRawWebhook(t, fixtureWebhook(t, "xendit_payment_session_completed.json", bookingID, sessionID))

	env.waitPaymentStatus(t, cust, bookingID, "completed", txnTimeout)
	env.waitBookingStatus(t, cust, bookingID, "confirmed", settleTimeout)
}
