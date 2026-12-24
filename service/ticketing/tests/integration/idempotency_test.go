//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBooking_Reserve_MissingIdempotencyKey(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, err := doJSON(http.MethodPost, env.apiURL+"/api/bookings/reserve", map[string]interface{}{
		"event_id": eventID,
		"items": []map[string]interface{}{
			{"ticket_type_id": ttIDs[0], "quantity": 1, "unit_price_rupiah": env.ticketPrice(t, ttIDs[0])},
		},
	}, cust.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body: %s", body)
	assert.Contains(t, string(body), "Idempotency-Key is required")
}

func TestBooking_Reserve_IdempotentReplay(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()
	price := env.ticketPrice(t, ttIDs[0])
	key := fmt.Sprintf("itest-%d", time.Now().UnixNano())
	before := env.availableSeats(t, ttIDs[0])

	first, firstBody, rr1 := env.reserveWithKey(t, cust, eventID, ttIDs[0], 2, price, key)
	require.Equal(t, http.StatusCreated, first.StatusCode, "first reserve: %s", firstBody)
	require.NotEmpty(t, rr1.Data.BookingID)

	second, secondBody, rr2 := env.reserveWithKey(t, cust, eventID, ttIDs[0], 2, price, key)
	require.Equal(t, http.StatusOK, second.StatusCode, "replay: %s", secondBody)
	assert.Equal(t, "true", second.Header.Get("Idempotency-Replayed"))
	assert.Equal(t, rr1.Data.BookingID, rr2.Data.BookingID)
	assert.Equal(t, "pending", rr2.Data.Status)
	assert.Equal(t, before-2, env.availableSeats(t, ttIDs[0]),
		"replay must not decrement the counter a second time")
	assert.Equal(t, 1, env.outboxInitiateCount(t, rr1.Data.BookingID),
		"replay must not write a second payment.initiate row")

	var rows int
	require.NoError(t, env.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM bookings WHERE user_id=$1 AND idempotency_key=$2`,
		cust.id, key).Scan(&rows))
	assert.Equal(t, 1, rows, "one key must produce one booking")
}

func TestBooking_Reserve_IdempotentDifferentBody_Conflict(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()
	price := env.ticketPrice(t, ttIDs[0])
	key := fmt.Sprintf("itest-conflict-%d", time.Now().UnixNano())
	before := env.availableSeats(t, ttIDs[0])

	first, firstBody, rr := env.reserveWithKey(t, cust, eventID, ttIDs[0], 1, price, key)
	require.Equal(t, http.StatusCreated, first.StatusCode, "first reserve: %s", firstBody)

	second, secondBody, _ := env.reserveWithKey(t, cust, eventID, ttIDs[0], 2, price, key)
	assert.Equal(t, http.StatusConflict, second.StatusCode, "body: %s", secondBody)
	assert.Contains(t, string(secondBody), "idempotency key already used")

	assert.Equal(t, before-1, env.availableSeats(t, ttIDs[0]))
	var rows int
	require.NoError(t, env.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM bookings WHERE id=$1`, rr.Data.BookingID).Scan(&rows))
	assert.Equal(t, 1, rows)
}

func TestBooking_Reserve_IdempotentDifferentUserIsIndependent(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	firstCust := newCustomer()
	secondCust := newCustomer()
	price := env.ticketPrice(t, ttIDs[0])
	key := fmt.Sprintf("itest-user-%d", time.Now().UnixNano())

	first, firstBody, rr1 := env.reserveWithKey(t, firstCust, eventID, ttIDs[0], 1, price, key)
	require.Equal(t, http.StatusCreated, first.StatusCode, "first customer: %s", firstBody)

	second, secondBody, rr2 := env.reserveWithKey(t, secondCust, eventID, ttIDs[0], 1, price, key)
	require.Equal(t, http.StatusCreated, second.StatusCode, "second customer: %s", secondBody)
	assert.NotEqual(t, rr1.Data.BookingID, rr2.Data.BookingID,
		"the key is scoped per user, not global")
}

func TestBooking_Reserve_IdempotentInvalidKey(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()

	resp, body, _ := env.reserveWithKey(t, cust, eventID, ttIDs[0], 1, env.ticketPrice(t, ttIDs[0]), "short")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body: %s", body)
	assert.Contains(t, string(body), "invalid Idempotency-Key")
}

func TestBooking_Reserve_IdempotentReplayAfterExpiry(t *testing.T) {
	env := getTestEnv()
	eventID, ttIDs, _ := setupPublishedEvent(t, env)
	cust := newCustomer()
	price := env.ticketPrice(t, ttIDs[0])
	key := fmt.Sprintf("itest-expired-%d", time.Now().UnixNano())

	first, firstBody, rr := env.reserveWithKey(t, cust, eventID, ttIDs[0], 1, price, key)
	require.Equal(t, http.StatusCreated, first.StatusCode, "first reserve: %s", firstBody)

	_, err := env.pool.Exec(context.Background(),
		`UPDATE bookings SET status='expired' WHERE id=$1`, rr.Data.BookingID)
	require.NoError(t, err)

	replay, replayBody, rr2 := env.reserveWithKey(t, cust, eventID, ttIDs[0], 1, price, key)
	require.Equal(t, http.StatusOK, replay.StatusCode, "replay: %s", replayBody)
	assert.Equal(t, rr.Data.BookingID, rr2.Data.BookingID)
	assert.Equal(t, "expired", rr2.Data.Status,
		"a replay returns the original booking state, not a new hold")
}
