//go:build integration

package integration

// helpers.go — HTTP helpers, synthesized identities, the fake payment client,
// event fixtures, and the Kafka producer that stands in for the payment
// service's outbox.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/pkg/dto"
)

func doJSON(
	method, url string,
	body interface{},
	headers map[string]string,
) (*http.Response, []byte, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	return resp, respBody, err
}

// pollFor calls fn every interval until it returns true or the timeout expires.
func pollFor(t *testing.T, timeout, interval time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(interval)
	}
	t.Fatalf("%s timed out after %v", msg, timeout)
}

// actor is a synthetic caller. WithUserContext reads the X-Authenticated-*
// headers the API gateway injects and never verifies a signature, so no auth
// service call is needed to act as any role.
//
// The id is a bare UUID because organizer_id and bookings.user_id are UUID.
type actor struct {
	id      string
	headers map[string]string
}

func newActor(role dto.Role) actor {
	id := uuid.NewString()
	return actor{
		id: id,
		headers: map[string]string{
			"X-Authenticated-User-ID":    id,
			"X-Authenticated-User-Role":  string(role),
			"X-Authenticated-User-Email": id + "@test.local",
		},
	}
}

func newCustomer() actor { return newActor(dto.RoleCustomer) }

func newEO() actor { return newActor(dto.RoleEO) }

func adminActor() actor { return newActor(dto.RoleAdmin) }

// fakePaymentClient stands in for the payment service. The outbox REST
// dispatcher calls it with each payment.initiate payload; the calls are
// recorded so tests can assert the ticketing side handed off correctly.
type fakePaymentClient struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakePaymentClient) InitiateTxnForBooking(
	ctx context.Context,
	bookingID, eventID, userID, email string,
	amountRupiah int,
	expiresAt time.Time,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, bookingID)
	return nil
}

func (f *fakePaymentClient) calledFor(bookingID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.calls {
		if id == bookingID {
			return true
		}
	}
	return false
}

// outboxInitiateCount returns how many payment.initiate outbox rows exist for
// the booking. Written in the same transaction as the reservation, so it is
// visible immediately after reserve returns.
func (env *TestEnv) outboxInitiateCount(t *testing.T, bookingID string) int {
	t.Helper()
	var n int
	err := env.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM outbox WHERE topic = 'payment.initiate' AND key = $1`,
		bookingID).Scan(&n)
	require.NoError(t, err)
	return n
}

// outboxCount returns how many outbox rows exist for a topic and key. The
// worker only marks rows delivered, so the count stays stable after delivery.
func (env *TestEnv) outboxCount(t *testing.T, topic, key string) int {
	t.Helper()
	var n int
	require.NoError(t, env.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM outbox WHERE topic = $1 AND key = $2`, topic, key).Scan(&n))
	return n
}

// requirePaymentInitiated waits for the REST dispatcher to hand the booking to
// (fake) payment. Delivery is asynchronous (outbox poll → REST call).
func (env *TestEnv) requirePaymentInitiated(t *testing.T, bookingID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return env.fakePay.calledFor(bookingID)
	}, 10*time.Second, 100*time.Millisecond,
		"dispatcher should have initiated a payment transaction for %s", bookingID)
}

type eventResp struct {
	ID            string `json:"id"`
	OrganizerID   string `json:"organizer_id"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	VenueCapacity int    `json:"venue_capacity"`
	ImageURL      string `json:"image_url"`
}

type eventDetailResp struct {
	Event struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		ImageURL string `json:"image_url"`
		Status   string `json:"status"`
	} `json:"event"`
	TicketTypes []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Available   int    `json:"available"`
		PriceRupiah int    `json:"price_rupiah"`
	} `json:"ticket_types"`
}

type reserveResp struct {
	Data struct {
		BookingID   string `json:"booking_id"`
		EventID     string `json:"event_id"`
		Status      string `json:"status"`
		TotalRupiah int    `json:"total_rupiah"`
	} `json:"data"`
}

// decodeDataPayload decodes the standard API envelope and unmarshals only its
// "data" field into target. target must be an INNER payload struct, not the
// envelope-wrapped variant. An error envelope returns a non-nil error.
func decodeDataPayload(respBody []byte, target interface{}) error {
	var envelope struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(respBody, &envelope); err != nil {
		return err
	}
	if envelope.Error != "" {
		return assert.AnError
	}
	return json.Unmarshal(envelope.Data, target)
}

// defaultTicketTypes is the ticket mix the fixture events are created with.
func defaultTicketTypes() []map[string]interface{} {
	return []map[string]interface{}{
		{"name": "VIP", "price_rupiah": 10000, "quantity": 20, "max_per_order": 5},
		{"name": "GA", "price_rupiah": 5000, "quantity": 80, "max_per_order": 10},
	}
}

// createEventRaw creates a published event as the given organizer. Events are
// live the moment they are created: there is no approval step, and their seats
// are already initialised when the response comes back.
func createEventRaw(t *testing.T, env *TestEnv, organizer actor) eventResp {
	t.Helper()
	// Reservations require a started event, so the window opens an hour ago.
	start := time.Now().Add(-time.Hour)
	end := time.Now().Add(30*24*time.Hour + 3*time.Hour)
	return createEventRawWith(t, env, organizer, "Integration E2E Event", start, end, defaultTicketTypes())
}

// createEventRawWith creates a published event with an explicit window and
// ticket mix, for tests that need a custom price or duration.
func createEventRawWith(
	t *testing.T, env *TestEnv, organizer actor,
	title string, startAt, endAt time.Time,
	ticketTypes []map[string]interface{},
) eventResp {
	t.Helper()
	resp, body, err := doJSON(http.MethodPost, env.apiURL+"/api/events", map[string]interface{}{
		"title":          title,
		"description":    "End-to-end test event",
		"venue_name":     "Test Stadium",
		"venue_address":  "123 Test St",
		"venue_capacity": 100,
		"start_at":       startAt.Format(time.RFC3339),
		"end_at":         endAt.Format(time.RFC3339),
		"ticket_types":   ticketTypes,
	}, organizer.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "create event: %s", body)

	var ev eventResp
	require.NoError(t, decodeDataPayload(body, &ev), "decode create response: %s", body)
	return ev
}

// eventDetail reads the public event detail (ticket types with live seats).
func (env *TestEnv) eventDetail(t *testing.T, eventID string) eventDetailResp {
	t.Helper()
	resp, body, err := doJSON(http.MethodGet, env.apiURL+"/api/events/"+eventID, nil, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "event detail: %s", body)
	var detail eventDetailResp
	require.NoError(t, decodeDataPayload(body, &detail), "decode event detail: %s", body)
	return detail
}

// setupPublishedEvent creates an event owned by a fresh organizer. Events are
// published on create, so the seats must be available immediately. Returns the
// event id, its ticket type ids, and the organizer that owns it.
func setupPublishedEvent(t *testing.T, env *TestEnv) (eventID string, ticketTypeIDs []string, organizer actor) {
	t.Helper()
	organizer = newEO()
	eventID, ticketTypeIDs = setupPublishedEventFor(t, env, organizer)
	return eventID, ticketTypeIDs, organizer
}

// setupPublishedEventFor is setupPublishedEvent for an existing organizer.
func setupPublishedEventFor(t *testing.T, env *TestEnv, organizer actor) (eventID string, ticketTypeIDs []string) {
	t.Helper()

	ev := createEventRaw(t, env, organizer)
	require.Equal(t, "published", ev.Status, "an event is published on create")

	// Publishing on create seeds the seat counters in the same call, so the
	// detail is expected to be complete on the very first read.
	detail := env.eventDetail(t, ev.ID)
	require.NotEmpty(t, detail.TicketTypes, "event must expose its ticket types")
	for _, tt := range detail.TicketTypes {
		require.Greater(t, tt.Available, 0, "seats for %s must be initialized on create", tt.Name)
		ticketTypeIDs = append(ticketTypeIDs, tt.ID)
	}
	return ev.ID, ticketTypeIDs
}

// ticketPrice reads the authoritative price so reserve payloads never hardcode
// a price that could drift from the created event.
func (env *TestEnv) ticketPrice(t *testing.T, ttID string) int {
	t.Helper()
	var price int
	require.NoError(t, env.pool.QueryRow(
		context.Background(), `SELECT price_rupiah FROM ticket_types WHERE id = $1`, ttID).Scan(&price))
	return price
}

// reserve reserves qty tickets of ttID for the given customer and returns the
// decoded response.
func (env *TestEnv) reserve(t *testing.T, cust actor, eventID, ttID string, qty, unitPrice int) (*http.Response, []byte, reserveResp) {
	t.Helper()
	return env.reserveWithKey(t, cust, eventID, ttID, qty, unitPrice, uuid.NewString())
}

// reserveWithKey is reserve with an Idempotency-Key header.
func (env *TestEnv) reserveWithKey(t *testing.T, cust actor, eventID, ttID string, qty, unitPrice int, key string) (*http.Response, []byte, reserveResp) {
	t.Helper()
	headers := map[string]string{"Idempotency-Key": key}
	for k, v := range cust.headers {
		headers[k] = v
	}
	resp, body, err := doJSON(http.MethodPost, env.apiURL+"/api/bookings/reserve", map[string]interface{}{
		"event_id": eventID,
		"items": []map[string]interface{}{
			{"ticket_type_id": ttID, "quantity": qty, "unit_price_rupiah": unitPrice},
		},
	}, headers)
	require.NoError(t, err)

	var rr reserveResp
	_ = json.Unmarshal(body, &rr)
	return resp, body, rr
}

// bookAndConfirm reserves qty tickets for the customer and drives the booking to
// confirmed by publishing payment.completed, as the payment service would. It
// returns the booking id.
func (env *TestEnv) bookAndConfirm(t *testing.T, cust actor, eventID, ttID string, qty int) string {
	t.Helper()
	resp, body, rr := env.reserve(t, cust, eventID, ttID, qty, env.ticketPrice(t, ttID))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "reserve: %s", body)
	require.NotEmpty(t, rr.Data.BookingID, "reserve body: %s", body)

	env.emitPaymentCompleted(t, uuid.NewString(), rr.Data.BookingID, eventID, cust.id)
	pollFor(t, 30*time.Second, 200*time.Millisecond, func() bool {
		return env.bookingStatus(t, rr.Data.BookingID) == "confirmed"
	}, "booking confirmed")
	return rr.Data.BookingID
}

// emitPaymentCompleted publishes payment.completed the way the payment service
// does through its outbox.
func (env *TestEnv) emitPaymentCompleted(t *testing.T, txnID, bookingID, eventID, userID string) {
	t.Helper()
	require.NoError(t, env.infra.Producer.Produce(
		context.Background(),
		"payment.completed",
		txnID,
		dto.PaymentCompleted{
			TransactionID: txnID,
			BookingID:     bookingID,
			EventID:       eventID,
			UserID:        userID,
			At:            time.Now(),
		},
	))
}

// emitPaymentExpired publishes payment.expired the way the payment service's
// expiry sweeper does.
func (env *TestEnv) emitPaymentExpired(t *testing.T, txnID, bookingID, eventID, userID string) {
	t.Helper()
	require.NoError(t, env.infra.Producer.Produce(
		context.Background(),
		"payment.expired",
		txnID,
		dto.PaymentExpired{
			TransactionID: txnID,
			BookingID:     bookingID,
			EventID:       eventID,
			UserID:        userID,
			Reason:        "gateway_expired",
			At:            time.Now(),
		},
	))
}

// emitEventCancelled publishes event.cancelled the way the ticketing outbox does
// on cancellation.
func (env *TestEnv) emitEventCancelled(t *testing.T, eventID string) {
	t.Helper()
	require.NoError(t, env.infra.Producer.Produce(
		context.Background(),
		"event.cancelled",
		eventID,
		dto.EventCancelled{EventID: eventID, At: time.Now()},
	))
}

func (env *TestEnv) bookingStatus(t *testing.T, bookingID string) string {
	t.Helper()
	var status string
	require.NoError(t, env.pool.QueryRow(
		context.Background(), `SELECT status FROM bookings WHERE id = $1`, bookingID).Scan(&status))
	return status
}

func (env *TestEnv) availableSeats(t *testing.T, ttID string) int {
	t.Helper()
	var n int
	require.NoError(t, env.pool.QueryRow(
		context.Background(), `SELECT available_seat FROM ticket_types WHERE id = $1`, ttID).Scan(&n))
	return n
}

// endEvent moves the event's end time an hour into the past: well outside the
// 2s hold window configured for the suite.
func (env *TestEnv) endEvent(t *testing.T, eventID string) {
	t.Helper()
	env.endEventAgo(t, eventID, time.Hour)
}

// endEventAgo moves the event's end time the given duration into the past so
// tests can sit inside (ago < hold window) or outside it.
func (env *TestEnv) endEventAgo(t *testing.T, eventID string, ago time.Duration) {
	t.Helper()
	_, err := env.pool.Exec(context.Background(),
		`UPDATE events SET end_at = NOW() - make_interval(secs => $2) WHERE id = $1`,
		eventID, ago.Seconds())
	require.NoError(t, err)
}

// emitPayoutCompleted publishes payout.completed the way the payment service
// does after the gateway settles a payout.
func (env *TestEnv) emitPayoutCompleted(
	t *testing.T, eventID string, attempt int, status string, amount int64, providerRef string,
) {
	t.Helper()
	require.NoError(t, env.infra.Producer.Produce(
		context.Background(),
		dto.TopicPayoutCompleted,
		eventID,
		dto.PayoutCompleted{
			EventID:      eventID,
			Attempt:      attempt,
			Status:       status,
			AmountRupiah: amount,
			ProviderRef:  providerRef,
			At:           time.Now(),
		},
	))
}
