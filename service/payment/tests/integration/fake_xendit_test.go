//go:build integration

package integration

// fake_xendit_test.go — TestFakeXendit_*: the fake gateway itself, driving the
// payment service through /__test and through injected API faults.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFakeXendit_SessionCompleted_SettlesAndPublishes verifies that a
// payment_session.completed webhook from fake-xendit settles the transaction
// and publishes payment.completed exactly once; a redelivered webhook is
// idempotent.
func TestFakeXendit_SessionCompleted_SettlesAndPublishes(t *testing.T) {
	env := getTestEnv()
	c := newCustomer()

	bookingID, sessionID := env.seedTxnAndInitiate(t, c, defaultAmount)
	require.NotEmpty(t, sessionID)
	assert.Equal(t, "ps-fake-"+bookingID, sessionID,
		"fake-xendit names sessions after the reference id")

	env.gatewaySessionOutcome(t, bookingID, "complete")

	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		return env.txnStatusByBooking(t, bookingID) == "completed"
	}, "txn completed via fake-xendit session webhook")

	assert.Equal(t, 1, env.outboxCountForBooking(t, "payment.completed", bookingID),
		"payment.completed published exactly once")

	// Duplicate delivery is idempotent.
	env.gatewaySessionOutcome(t, bookingID, "complete")
	assert.Equal(t, 1, env.outboxCountForBooking(t, "payment.completed", bookingID),
		"duplicate fake-xendit webhook must not republish")
}

// TestFakeXendit_SessionExpired_ExpiresAndPublishes verifies that a
// payment_session.expired webhook from fake-xendit expires the transaction and
// publishes payment.expired exactly once.
func TestFakeXendit_SessionExpired_ExpiresAndPublishes(t *testing.T) {
	env := getTestEnv()
	c := newCustomer()

	bookingID, _ := env.seedTxnAndInitiate(t, c, defaultAmount)

	env.gatewaySessionOutcome(t, bookingID, "expire")
	env.gatewaySessionOutcome(t, bookingID, "expire")

	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		return env.txnStatusByBooking(t, bookingID) == "expired"
	}, "txn expired via fake-xendit session webhook")

	assert.Equal(t, 1, env.outboxCountForBooking(t, "payment.expired", bookingID),
		"payment.expired published exactly once")
}

// TestFakeXendit_UnknownSessionWebhook404 verifies the control API refuses to
// trigger a webhook for a session it never created.
func TestFakeXendit_UnknownSessionWebhook404(t *testing.T) {
	env := getTestEnv()

	resp, body, err := doJSON(
		http.MethodPost,
		env.xenditSrv.URL+"/__test/sessions/"+newBookingID()+"/complete",
		nil,
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode, "body: %s", body)

	var errBody struct {
		ErrorCode string `json:"error_code"`
	}
	require.NoError(t, json.Unmarshal(body, &errBody))
	assert.Equal(t, "PAYMENT_SESSION_NOT_FOUND", errBody.ErrorCode)
}

// TestFakeXendit_SessionError_InitiateReturns502 verifies that an upstream
// failure at session creation surfaces as 502 Bad Gateway to the client, with
// the transaction left un-initiated.
func TestFakeXendit_SessionError_InitiateReturns502(t *testing.T) {
	env := getTestEnv()
	c := newCustomer()

	env.xendit.SetSessionError(http.StatusInternalServerError, "SERVER_ERROR", "upstream down")
	defer env.xendit.SetSessionError(0, "", "")

	bookingID := newBookingID()
	env.seedTxn(t, c, bookingID, newEventID(), defaultAmount, time.Hour)

	resp, body, err := doJSON(
		http.MethodPost, env.payURL+"/api/payments/booking/"+bookingID, nil, c.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadGateway, resp.StatusCode, "initiate: %s", body)

	assert.Equal(t, "initiated", env.txnStatusByBooking(t, bookingID),
		"a failed gateway session must not move the transaction forward")
}
