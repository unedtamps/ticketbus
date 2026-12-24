//go:build e2e

package e2e

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE2E_EventCancelCascade(t *testing.T) {
	env := getTestEnv()

	eo := env.registerEO(t)
	ev := env.createEvent(t, eo, 100)
	eventID := ev.Event.ID

	var ticketTypes []ticketType
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		ticketTypes = env.fetchEvent(t, eventID).TicketTypes
		return len(ticketTypes) > 0 && ticketTypes[0].Available > 0
	}, "seat init on create")
	require.NotEmpty(t, ticketTypes)
	tt := ticketTypes[0]
	availableBefore := tt.Available

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 2, tt.PriceRupiah)

	env.settleBooking(t, cust, bookingID)
	require.Equal(t, availableBefore-2, env.availableSeats(t, eventID, tt.ID),
		"confirmed seats should be held")

	env.cancelEvent(t, eo, eventID)

	env.waitBookingStatus(t, cust, bookingID, "cancelled", settleTimeout)
	assert.Equal(t, availableBefore, env.availableSeats(t, eventID, tt.ID),
		"seats should be released after event cancellation")
}

func TestE2E_EventCancel_CancelBeforeConfirm(t *testing.T) {
	env := getTestEnv()

	eo := env.registerEO(t)
	ev := env.createEvent(t, eo, 100)
	eventID := ev.Event.ID

	var ticketTypes []ticketType
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		ticketTypes = env.fetchEvent(t, eventID).TicketTypes
		return len(ticketTypes) > 0 && ticketTypes[0].Available > 0
	}, "seat init on create")
	require.NotEmpty(t, ticketTypes)
	tt := ticketTypes[0]
	availableBefore := tt.Available

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 1, tt.PriceRupiah)

	sessionID := env.payBooking(t, cust, bookingID)

	env.cancelEvent(t, eo, eventID)
	env.waitBookingStatus(t, cust, bookingID, "cancelled", settleTimeout)

	env.deliverWebhook(t, "payment_session.completed", bookingID, sessionID)
	env.waitPaymentStatus(t, cust, bookingID, "completed", txnTimeout)

	assert.Equal(t, "cancelled", env.getBooking(t, cust, bookingID).Status,
		"a late payment must not confirm a booking whose event was cancelled")
	assert.Equal(t, availableBefore, env.availableSeats(t, eventID, tt.ID),
		"seats should stay released after cancel-before-confirm")
}

func TestE2E_EventCancel_Idempotent(t *testing.T) {
	env := getTestEnv()

	eo := env.registerEO(t)
	ev := env.createEvent(t, eo, 100)
	eventID := ev.Event.ID

	var ticketTypes []ticketType
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		ticketTypes = env.fetchEvent(t, eventID).TicketTypes
		return len(ticketTypes) > 0 && ticketTypes[0].Available > 0
	}, "seat init on create")
	require.NotEmpty(t, ticketTypes)
	tt := ticketTypes[0]
	availableBefore := tt.Available

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, eventID, tt.ID, 1, tt.PriceRupiah)
	env.settleBooking(t, cust, bookingID)

	env.cancelEvent(t, eo, eventID)
	env.waitBookingStatus(t, cust, bookingID, "cancelled", settleTimeout)
	require.Equal(t, availableBefore, env.availableSeats(t, eventID, tt.ID),
		"seats released exactly once")

	status, body, err := env.doJSON(
		http.MethodPost, "/api/events/"+eventID+"/cancel", nil, bearer(eo))
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, status, "repeat cancel: %s", body)
	assert.Contains(t, string(body), "only published events can be cancelled",
		"the rejection must name the state that blocked it")

	assert.Equal(t, availableBefore, env.availableSeats(t, eventID, tt.ID),
		"a rejected repeat cancel must not release seats a second time")
}
