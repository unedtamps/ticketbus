//go:build integration

package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBooking_Reserve_Succeeds(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, rr := env.reserve(t, cust, eventID, ttIDs[0], 1, env.ticketPrice(t, ttIDs[0]))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "reserve failed: %s", body)
	assert.NotEmpty(t, rr.Data.BookingID)
	assert.Equal(t, "pending", rr.Data.Status)

	assert.Equal(t, 1, env.outboxInitiateCount(t, rr.Data.BookingID),
		"reserve should have written one payment.initiate outbox row for %s", rr.Data.BookingID)
	env.requirePaymentInitiated(t, rr.Data.BookingID)
}

func TestBooking_Reserve_WrongPrice_400(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, _ := env.reserve(t, cust, eventID, ttIDs[0], 1, 1)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "expected 400 for wrong price: %s", body)
	assert.Contains(t, string(body), "unit_price_rupiah does not match",
		"error should mention price mismatch")
}

func TestBooking_Reserve_OverReserve_Conflict(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, _ := env.reserve(t, cust, eventID, ttIDs[0], 9999, env.ticketPrice(t, ttIDs[0]))
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "body: %s", body)
}

func TestBooking_Reserve_CannotBeCancelled(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	_, _, rr := env.reserve(t, cust, eventID, ttIDs[0], 1, env.ticketPrice(t, ttIDs[0]))
	require.NotEmpty(t, rr.Data.BookingID)

	resp, body, err := doJSON(http.MethodDelete,
		env.apiURL+"/api/bookings/reserve/"+rr.Data.BookingID, nil, cust.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "DELETE should be rejected: %s", body)
}

func TestBooking_Confirm_OnPaymentCompleted(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, rr := env.reserve(t, cust, eventID, ttIDs[0], 2, env.ticketPrice(t, ttIDs[0]))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "reserve failed: %s", body)
	bookingID := rr.Data.BookingID
	require.NotEmpty(t, bookingID, "reserve body: %s", body)

	txnID := uuid.NewString()
	env.emitPaymentCompleted(t, txnID, bookingID, eventID, cust.id)

	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		return env.bookingStatus(t, bookingID) == "confirmed"
	}, "booking confirmed via payment.completed")

	env.emitPaymentCompleted(t, txnID, bookingID, eventID, cust.id)
	assert.Equal(t, "confirmed", env.bookingStatus(t, bookingID))

	resp, listBody, err := doJSON(http.MethodGet, env.apiURL+"/api/bookings", nil, cust.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", listBody)
	assert.Contains(t, string(listBody), `"confirmed"`)
	assert.Contains(t, string(listBody), bookingID)
}

func TestBooking_Expiry_ReleasesSeats(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()
	ttID := ttIDs[0]

	availableBefore := env.availableSeats(t, ttID)
	require.Greater(t, availableBefore, 4, "not enough seats for test")

	_, body, rr := env.reserve(t, cust, eventID, ttID, 5, env.ticketPrice(t, ttID))
	bookingID := rr.Data.BookingID
	require.NotEmpty(t, bookingID, "reserve body: %s", body)

	assert.Equal(t, availableBefore-5, env.availableSeats(t, ttID), "seats should be deducted after reserve")

	env.emitPaymentExpired(t, uuid.NewString(), bookingID, eventID, cust.id)

	pollFor(t, 30*time.Second, time.Second, func() bool {
		return env.bookingStatus(t, bookingID) == "expired"
	}, "booking expired via payment.expired")

	assert.Equal(t, availableBefore, env.availableSeats(t, ttID), "seats should be released after expiry")
}

func TestBooking_CancelCascade_Idempotent(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, eo := setupPublishedEvent(t, env)
	cust := newCustomer()

	_, body, rr := env.reserve(t, cust, eventID, ttIDs[0], 1, env.ticketPrice(t, ttIDs[0]))
	bookingID := rr.Data.BookingID
	require.NotEmpty(t, bookingID, "reserve body: %s", body)

	env.emitPaymentCompleted(t, uuid.NewString(), bookingID, eventID, cust.id)
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		return env.bookingStatus(t, bookingID) == "confirmed"
	}, "booking confirmed before cancellation")

	resp, cancelBody, err := doJSON(http.MethodPost, env.apiURL+"/api/events/"+eventID+"/cancel", nil, eo.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "cancel: %s", cancelBody)

	pollFor(t, 60*time.Second, 500*time.Millisecond, func() bool {
		return env.bookingStatus(t, bookingID) == "cancelled"
	}, "booking cancelled via event.cancelled")

	env.emitEventCancelled(t, eventID)
	assert.Equal(t, "cancelled", env.bookingStatus(t, bookingID))
}
