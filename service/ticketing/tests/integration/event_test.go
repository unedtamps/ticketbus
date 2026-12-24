//go:build integration

package integration

// event_test.go — TestEvent_*: event lifecycle, instant publishing, admin
// takedown, and ownership.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEvent_EO_CreatesPublished covers instant publishing: the create response
// is already published and its seats are initialized, with no approval step.
func TestEvent_EO_CreatesPublished(t *testing.T) {
	env := getTestEnv()

	ev := createEventRaw(t, env, newEO())
	assert.Equal(t, "Integration E2E Event", ev.Title)
	assert.Equal(t, "published", ev.Status, "events are live on create")

	detail := env.eventDetail(t, ev.ID)
	require.NotEmpty(t, detail.TicketTypes)
	for _, tt := range detail.TicketTypes {
		assert.Greater(t, tt.Available, 0, "seats for %s must be initialized on create", tt.Name)
	}
}

// TestEvent_RejectsInvertedWindow covers a create request whose end time is
// not after its start time: such an event could never be booked, so it is
// rejected instead of stored.
func TestEvent_RejectsInvertedWindow(t *testing.T) {
	env := getTestEnv()
	eo := newEO()

	start := time.Now().Add(24 * time.Hour)
	payload := map[string]interface{}{
		"title":          "Backwards Event",
		"description":    "end before start",
		"venue_name":     "Test Stadium",
		"venue_address":  "123 Test St",
		"venue_capacity": 100,
		"start_at":       start.Format(time.RFC3339),
		"end_at":         start.Add(-time.Hour).Format(time.RFC3339),
		"ticket_types": []map[string]interface{}{
			{"name": "GA", "price_rupiah": 5000, "quantity": 10, "max_per_order": 5},
		},
	}

	resp, body, err := doJSON(http.MethodPost, env.apiURL+"/api/events", payload, eo.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode,
		"an inverted event window must be rejected: %s", body)
}

func TestEvent_EO_SeesOnlyOwnEvents(t *testing.T) {
	env := getTestEnv()

	eo1 := newEO()
	eo2 := newEO()

	createEventRaw(t, env, eo1)

	resp, body, err := doJSON(http.MethodGet, env.apiURL+"/api/events/mine", nil, eo2.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)

	// /api/events/mine is paginated: {events, next_cursor, summary}.
	var mine struct {
		Data struct {
			Events []eventResp `json:"events"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &mine))
	assert.Empty(t, mine.Data.Events, "EO2 should not see EO1's events")
}

// TestEvent_LegacyApprovalRoutesGone pins the removal of the pre-event admin
// approval: an event is published on create, so /approve, /reject and
// /events/pending no longer exist.
func TestEvent_LegacyApprovalRoutesGone(t *testing.T) {
	env := getTestEnv()
	ev := createEventRaw(t, env, newEO())
	admin := adminActor()

	for _, path := range []string{
		"/api/events/" + ev.ID + "/approve",
		"/api/events/" + ev.ID + "/reject",
	} {
		resp, body, err := doJSON(http.MethodPost, env.apiURL+path, nil, admin.headers)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "%s must be gone: %s", path, body)
	}

	resp, body, err := doJSON(http.MethodGet, env.apiURL+"/api/events/pending", nil, admin.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "pending queue must be gone: %s", body)
}

// TestEvent_Admin_Takedown covers the replacement for the old reject step: an
// admin cancels a published event after the fact.
func TestEvent_Admin_Takedown(t *testing.T) {
	env := getTestEnv()
	ev := createEventRaw(t, env, newEO())

	resp, body, err := doJSON(http.MethodPost,
		env.apiURL+"/api/admin/events/"+ev.ID+"/cancel", nil, adminActor().headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "admin cancel: %s", body)

	var cancelled eventResp
	require.NoError(t, decodeDataPayload(body, &cancelled), "decode: %s", body)
	assert.Equal(t, "cancelled", cancelled.Status)

	detail := env.eventDetail(t, ev.ID)
	assert.Equal(t, "cancelled", detail.Event.Status)
}

// TestEvent_TakedownRequiresAdmin keeps the admin takedown route behind the
// admin role.
func TestEvent_TakedownRequiresAdmin(t *testing.T) {
	env := getTestEnv()
	ev := createEventRaw(t, env, newEO())

	for name, caller := range map[string]actor{
		"organizer": newEO(),
		"customer":  newCustomer(),
	} {
		t.Run(name, func(t *testing.T) {
			resp, _, err := doJSON(http.MethodPost,
				env.apiURL+"/api/admin/events/"+ev.ID+"/cancel", nil, caller.headers)
			require.NoError(t, err)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})
	}
}

func TestEvent_Customer_ViewsWithSeats(t *testing.T) {
	env := getTestEnv()

	ev := createEventRaw(t, env, newEO())

	// No approval step: the seats exist as soon as create returns.
	detail := env.eventDetail(t, ev.ID)
	require.NotEmpty(t, detail.TicketTypes)
	assert.Greater(t, detail.TicketTypes[0].Available, 0)
}

func TestEvent_Admin_CannotCreate(t *testing.T) {
	env := getTestEnv()

	resp, _, err := doJSON(http.MethodPost, env.apiURL+"/api/events", map[string]interface{}{
		"title": "Admin Event",
	}, adminActor().headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

// TestEvent_RequiresIdentity verifies RequireRole rejects a request that carries
// no gateway-injected identity headers at all.
func TestEvent_RequiresIdentity(t *testing.T) {
	env := getTestEnv()

	resp, _, err := doJSON(http.MethodPost, env.apiURL+"/api/events", map[string]string{
		"title": "Bad",
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}
