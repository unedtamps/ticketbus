//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestE2E_ReserveIdempotency proves the gateway, forward-auth, ticketing
// handler, and the (user_id, idempotency_key) index replay one intent instead
// of holding seats twice.
func TestE2E_ReserveIdempotency(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eventID, ticketTypes := env.approvedEvent(t, admin)
	tt := ticketTypes[0]
	cust := env.registerCustomer(t)
	key := fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	before := env.availableSeats(t, eventID, tt.ID)

	headers := bearer(cust)
	headers["Idempotency-Key"] = key
	payload := map[string]interface{}{
		"event_id": eventID,
		"items": []map[string]interface{}{
			{"ticket_type_id": tt.ID, "quantity": 2, "unit_price_rupiah": tt.PriceRupiah},
		},
	}

	firstStatus, firstBody, err := env.doJSON(http.MethodPost, "/api/bookings/reserve", payload, headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, firstStatus, "first reserve: %s", firstBody)
	var first struct {
		BookingID string `json:"booking_id"`
		Status    string `json:"status"`
	}
	require.NoError(t, decodeData(firstBody, &first), "first reserve: %s", firstBody)
	require.NotEmpty(t, first.BookingID)
	require.Equal(t, "pending", first.Status)

	secondStatus, secondBody, err := env.doJSON(http.MethodPost, "/api/bookings/reserve", payload, headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, secondStatus, "replay: %s", secondBody)
	var second struct {
		BookingID string `json:"booking_id"`
		Status    string `json:"status"`
	}
	require.NoError(t, decodeData(secondBody, &second), "replay: %s", secondBody)

	assert.Equal(t, first.BookingID, second.BookingID,
		"the same key must return the original booking")
	assert.Equal(t, "pending", second.Status)
	assert.Equal(t, before-2, env.availableSeats(t, eventID, tt.ID),
		"the replay must not hold a second pair of seats")
}
