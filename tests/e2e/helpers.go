//go:build e2e

package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	adminEmail    = "admin@test.com"
	adminPassword = "Admin123!"
	testPassword  = "Test123!"

	// Must match WEBHOOK_CALLBACK_TOKEN in docker-compose.e2e.yml. The webhook
	// route is public at the gateway, so the shared secret is the only check.
	callbackToken = "e2e-callback-token"

	txnTimeout = 30 * time.Second

	settleTimeout = 60 * time.Second

	pollInterval = 500 * time.Millisecond

	// payoutHoldGrace pads PAYOUT_HOLD_WINDOW_SEC ("3" in
	// docker-compose.e2e.yml). Tests wait until now is past end_at + this, so a
	// payout request can never race the hold window on a slow clock.
	payoutHoldGrace = 4 * time.Second
)

func (env *TestEnv) doJSON(method, path string, body interface{}, headers map[string]string) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, env.url(path), r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := env.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	return resp.StatusCode, out, err
}

func bearer(a account) map[string]string {
	return map[string]string{"Authorization": "Bearer " + a.token}
}

func decodeData(body []byte, target interface{}) error {
	var envelope struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return err
	}
	if envelope.Error != "" {
		return fmt.Errorf("api error: %s", envelope.Error)
	}
	return json.Unmarshal(envelope.Data, target)
}

func pollFor(t *testing.T, timeout, interval time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(interval)
	}
	t.Fatalf("%s: timed out after %v", msg, timeout)
}

type account struct {
	id    string
	email string
	role  string
	token string
}

func (env *TestEnv) registerCustomer(t *testing.T) account {
	t.Helper()
	email := uniqueEmail("cust")
	status, body, err := env.doJSON(http.MethodPost, "/api/auth/register", map[string]interface{}{
		"email": email, "password": testPassword, "name": "E2E Customer", "role": "customer",
	}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "register customer: %s", body)
	return env.login(t, email)
}

func (env *TestEnv) registerEO(t *testing.T) account {
	t.Helper()
	email := uniqueEmail("eo")
	status, body, err := env.doJSON(http.MethodPost, "/api/auth/register/organizer", map[string]interface{}{
		"email": email, "password": testPassword, "name": "E2E EO",
		"organizer_name": "E2E Org", "description": "e2e",
		"profile_link": "https://org.test", "contact_email": email,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "register eo: %s", body)
	return env.login(t, email)
}

func (env *TestEnv) loginAdmin(t *testing.T) account {
	t.Helper()
	return env.login(t, adminEmail)
}

func (env *TestEnv) login(t *testing.T, email string) account {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPost, "/api/auth/login", map[string]string{
		"email": email, "password": testPassword,
	}, nil)
	if status == http.StatusUnauthorized {
		status, body, err = env.doJSON(http.MethodPost, "/api/auth/login", map[string]string{
			"email": email, "password": adminPassword,
		}, nil)
	}
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "login %s: %s", email, body)

	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, decodeData(body, &out), "login %s: %s", email, body)
	require.NotEmpty(t, out.AccessToken)

	me := env.me(t, out.AccessToken)
	return account{id: me.id, email: me.email, role: me.role, token: out.AccessToken}
}

func (env *TestEnv) me(t *testing.T, token string) account {
	t.Helper()
	status, body, err := env.doJSON(http.MethodGet, "/api/auth/me", nil, map[string]string{
		"Authorization": "Bearer " + token,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "me: %s", body)

	var out struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
			Role  string `json:"role"`
		} `json:"user"`
	}
	require.NoError(t, decodeData(body, &out), "me: %s", body)
	return account{id: out.User.ID, email: out.User.Email, role: out.User.Role, token: token}
}

func uniqueEmail(prefix string) string {
	return fmt.Sprintf("%s_%d@test.com", prefix, time.Now().UnixNano())
}

type ticketType struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Available   int    `json:"available"`
	PriceRupiah int    `json:"price_rupiah"`
}

type eventDetail struct {
	Event struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Status string `json:"status"`
	} `json:"event"`
	TicketTypes []ticketType `json:"ticket_types"`
}

func (env *TestEnv) createEvent(t *testing.T, eo account, capacity int) eventDetail {
	t.Helper()
	// Reservations require a started event, so the window opens an hour ago.
	return env.createEventAt(t, eo, capacity,
		time.Now().Add(-time.Hour), time.Now().Add(30*24*time.Hour))
}

func (env *TestEnv) createEventAt(t *testing.T, eo account, capacity int, startAt, endAt time.Time) eventDetail {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPost, "/api/events", map[string]interface{}{
		"title":          "E2E Event",
		"description":    "end-to-end test event",
		"venue_name":     "Test Stadium",
		"venue_address":  "123 Test St",
		"venue_capacity": capacity,
		"start_at":       startAt.Format(time.RFC3339),
		"end_at":         endAt.Format(time.RFC3339),
		"ticket_types": []map[string]interface{}{
			{"name": "VIP", "price_rupiah": 10000, "quantity": 20, "max_per_order": 5},
			{"name": "GA", "price_rupiah": 5000, "quantity": 80, "max_per_order": 10},
		},
	}, bearer(eo))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "create event: %s", body)

	var ev struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	require.NoError(t, decodeData(body, &ev), "create event: %s", body)
	require.Equal(t, "published", ev.Status, "events publish on create: %s", body)

	return eventDetail{Event: struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Status string `json:"status"`
	}{ID: ev.ID, Status: ev.Status}}
}

func (env *TestEnv) fetchEvent(t *testing.T, eventID string) eventDetail {
	t.Helper()
	status, body, err := env.doJSON(http.MethodGet, "/api/events/"+eventID, nil, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "get event: %s", body)

	var detail eventDetail
	require.NoError(t, decodeData(body, &detail), "get event: %s", body)
	return detail
}

func (env *TestEnv) publishedEvent(t *testing.T) (string, []ticketType) {
	t.Helper()
	ev := env.createEvent(t, env.registerEO(t), 100)

	var detail eventDetail
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		detail = env.fetchEvent(t, ev.Event.ID)
		return len(detail.TicketTypes) > 0 && detail.TicketTypes[0].Available > 0
	}, "seat init on create")

	require.NotEmpty(t, detail.TicketTypes)
	return ev.Event.ID, detail.TicketTypes
}

func (env *TestEnv) availableSeats(t *testing.T, eventID, ttID string) int {
	t.Helper()
	for _, tt := range env.fetchEvent(t, eventID).TicketTypes {
		if tt.ID == ttID {
			return tt.Available
		}
	}
	t.Fatalf("ticket type %s not found on event %s", ttID, eventID)
	return 0
}

type booking struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Items  []struct {
		TicketTypeID string `json:"ticket_type_id"`
		Quantity     int    `json:"quantity"`
	} `json:"items"`
}

func (env *TestEnv) reserve(t *testing.T, cust account, eventID, ttID string, qty, unitPrice int) string {
	t.Helper()
	headers := bearer(cust)
	headers["Idempotency-Key"] = fmt.Sprintf("e2e-%d-%s", time.Now().UnixNano(), cust.id)
	status, body, err := env.doJSON(http.MethodPost, "/api/bookings/reserve", map[string]interface{}{
		"event_id": eventID,
		"items": []map[string]interface{}{
			{"ticket_type_id": ttID, "quantity": qty, "unit_price_rupiah": unitPrice},
		},
	}, headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "reserve: %s", body)

	var out struct {
		BookingID string `json:"booking_id"`
		Status    string `json:"status"`
	}
	require.NoError(t, decodeData(body, &out), "reserve: %s", body)
	require.NotEmpty(t, out.BookingID)
	require.Equal(t, "pending", out.Status)
	return out.BookingID
}

func (env *TestEnv) getBooking(t *testing.T, cust account, bookingID string) booking {
	t.Helper()
	status, body, err := env.doJSON(http.MethodGet, "/api/bookings/"+bookingID, nil, bearer(cust))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "get booking: %s", body)

	var b booking
	require.NoError(t, decodeData(body, &b), "get booking: %s", body)
	return b
}

func (env *TestEnv) waitBookingStatus(t *testing.T, cust account, bookingID, want string, timeout time.Duration) booking {
	t.Helper()
	var last string
	pollFor(t, timeout, 500*time.Millisecond, func() bool {
		b := env.getBooking(t, cust, bookingID)
		last = b.Status
		return last == want
	}, "booking "+bookingID+" to become "+want+" (last saw "+last+")")
	return env.getBooking(t, cust, bookingID)
}

func (env *TestEnv) payBooking(t *testing.T, cust account, bookingID string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var status int
	var body []byte
	var err error
	for {
		status, body, err = env.doJSON(
			http.MethodPost, "/api/payments/booking/"+bookingID, nil, bearer(cust))
		require.NoError(t, err)
		if status != http.StatusNotFound || time.Now().After(deadline) {
			break
		}
		time.Sleep(pollInterval)
	}
	require.Equal(t, http.StatusOK, status, "initiate payment: %s", body)

	var out struct {
		TransactionID    string `json:"transaction_id"`
		PaymentSessionID string `json:"payment_session_id"`
		PaymentLinkURL   string `json:"payment_link_url"`
		Status           string `json:"status"`
	}
	require.NoError(t, decodeData(body, &out), "initiate payment: %s", body)
	require.NotEmpty(t, out.PaymentSessionID, "initiate payment: %s", body)
	require.NotEmpty(t, out.PaymentLinkURL, "initiate payment: %s", body)

	// The initiate response reports "initiated", not "pending", even though the
	// row has just been transitioned. ProcessPayment holds the transaction it
	// loaded before calling TransitionIfInitiated, and the repo methods mutate
	// only the database, so the handler serialises the pre-transition snapshot.
	// GET /api/payments/booking/{id} re-reads the row and does report "pending".
	require.Equal(t, "initiated", out.Status,
		"initiate echoes the pre-transition status; the GET endpoint reports pending")
	return out.PaymentSessionID
}

func (env *TestEnv) paymentStatus(t *testing.T, cust account, bookingID string) string {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodGet, "/api/payments/booking/"+bookingID, nil, bearer(cust))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "payment status: %s", body)

	var out struct {
		Status string `json:"status"`
	}
	require.NoError(t, decodeData(body, &out), "payment status: %s", body)
	return out.Status
}

func (env *TestEnv) waitPaymentStatus(t *testing.T, cust account, bookingID, want string, timeout time.Duration) {
	t.Helper()
	var last string
	pollFor(t, timeout, 500*time.Millisecond, func() bool {
		status, body, err := env.doJSON(
			http.MethodGet, "/api/payments/booking/"+bookingID, nil, bearer(cust))
		require.NoError(t, err)
		if status == http.StatusNotFound {
			last = "not found yet"
			return false
		}
		require.Equal(t, http.StatusOK, status, "payment status: %s", body)
		var out struct {
			Status string `json:"status"`
		}
		require.NoError(t, decodeData(body, &out), "payment status: %s", body)
		last = out.Status
		return last == want
	}, "transaction "+bookingID+" to become "+want+" (last saw "+last+")")
}

func (env *TestEnv) deliverWebhook(t *testing.T, event, bookingID, sessionID string) int {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPost, "/api/payments/webhook", map[string]interface{}{
		"event": event,
		"data": map[string]string{
			"reference_id":       bookingID,
			"payment_session_id": sessionID,
			"status":             webhookStatus(event),
		},
	}, map[string]string{"x-callback-token": callbackToken})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "deliver %s webhook: %s", event, body)
	return status
}

func webhookStatus(event string) string {
	if event == "payment_session.completed" {
		return "COMPLETED"
	}
	return "EXPIRED"
}

func (env *TestEnv) settle(t *testing.T, cust account, bookingID string) string {
	t.Helper()
	sessionID := env.payBooking(t, cust, bookingID)
	env.completeSessionViaGateway(t, bookingID)
	return sessionID
}

func (env *TestEnv) settleBooking(t *testing.T, cust account, bookingID string) {
	t.Helper()
	env.settle(t, cust, bookingID)

	env.waitPaymentStatus(t, cust, bookingID, "completed", 30*time.Second)
	env.waitBookingStatus(t, cust, bookingID, "confirmed", 60*time.Second)

	env.completeSessionViaGateway(t, bookingID)
	require.Equal(t, "completed", env.paymentStatus(t, cust, bookingID),
		"duplicate webhook must not change the transaction")
}

type payoutState struct {
	EventID             string           `json:"event_id"`
	Status              string           `json:"status"`
	AmountRupiah        int64            `json:"amount_rupiah"`
	Attempts            int              `json:"attempts"`
	AttemptList         []payoutAttempt  `json:"attempts_list"`
	ProviderRef         string           `json:"provider_ref"`
	FailureReason       string           `json:"failure_reason"`
	CompletedAt         string           `json:"completed_at"`
	ReviewReasons       []string         `json:"review_reasons"`
	ReviewNote          string           `json:"review_note"`
	OpenComplaintsCount int              `json:"open_complaints_count"`
	EvidenceSubmissions []payoutEvidence `json:"evidence_submissions"`
	PayoutEligible      bool             `json:"payout_eligible"`
}

type payoutAttempt struct {
	Attempt       int      `json:"attempt"`
	Status        string   `json:"status"`
	AmountRupiah  int64    `json:"amount_rupiah"`
	ProviderRef   string   `json:"provider_ref"`
	FailureReason string   `json:"failure_reason"`
	ReviewReasons []string `json:"review_reasons"`
	ReviewNote    string   `json:"review_note"`
	RequestedAt   string   `json:"requested_at"`
}

type payoutEvidence struct {
	ID            string   `json:"id"`
	AttemptID     string   `json:"attempt_id"`
	EventID       string   `json:"event_id"`
	Round         int      `json:"round"`
	Clarification string   `json:"clarification"`
	ImageURLs     []string `json:"image_urls"`
	AdminNote     string   `json:"admin_note"`
	SubmittedAt   string   `json:"submitted_at"`
}

type payoutRequestState struct {
	AttemptID     string   `json:"attempt_id"`
	EventID       string   `json:"event_id"`
	Attempt       int      `json:"attempt"`
	Status        string   `json:"status"`
	ReviewReasons []string `json:"review_reasons"`
	RequestedAt   string   `json:"requested_at"`
}

type complaintState struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	BookingID   string `json:"booking_id"`
	UserID      string `json:"user_id"`
	Reason      string `json:"reason"`
	Description string `json:"description"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
}

func (env *TestEnv) setPayoutAccount(t *testing.T, eo account, bankCode, number, holder string) {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPut, "/api/payout-account", map[string]interface{}{
		"bank_code":                bankCode,
		"bank_account_number":      number,
		"bank_account_holder_name": holder,
	}, bearer(eo))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "set payout account: %s", body)
}

func (env *TestEnv) requestPayout(t *testing.T, eo account, eventID string) (int, []byte) {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodPost, "/api/events/"+eventID+"/payout", nil, bearer(eo))
	require.NoError(t, err)
	return status, body
}

func (env *TestEnv) requestPayoutState(t *testing.T, eo account, eventID string) payoutRequestState {
	t.Helper()
	status, body := env.requestPayout(t, eo, eventID)
	require.Equal(t, http.StatusAccepted, status, "request payout: %s", body)

	var out payoutRequestState
	require.NoError(t, decodeData(body, &out), "request payout: %s", body)
	require.NotEmpty(t, out.AttemptID, "request payout: %s", body)
	return out
}

func (env *TestEnv) fileComplaint(t *testing.T, cust account, eventID, reason, description string) complaintState {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPost, "/api/events/"+eventID+"/complaints", map[string]interface{}{
		"reason": reason, "description": description,
	}, bearer(cust))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "file complaint: %s", body)

	var out complaintState
	require.NoError(t, decodeData(body, &out), "file complaint: %s", body)
	require.Equal(t, reason, out.Reason, "file complaint: %s", body)
	require.Equal(t, "open", out.Status, "a fresh complaint is open: %s", body)
	return out
}

// minimalPNG is a real 1x1 transparent PNG. The service sniffs the uploaded
// bytes and only accepts image/jpeg, image/png or image/webp, so the payload
// has to be an actual image rather than a bare signature.
var minimalPNG = func() []byte {
	b, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		panic(err)
	}
	return b
}()

func (env *TestEnv) doMultipart(
	t *testing.T, path string, headers map[string]string,
	fields map[string]string, fileField string, files [][]byte,
) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, mw.WriteField(k, v))
	}
	for i, f := range files {
		part, err := mw.CreateFormFile(fileField, fmt.Sprintf("proof-%d.png", i))
		require.NoError(t, err)
		_, err = part.Write(f)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())

	req, err := http.NewRequest(http.MethodPost, env.url(path), &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := env.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, out
}

func (env *TestEnv) submitPayoutProof(
	t *testing.T, eo account, eventID, clarification string, numImages int,
) payoutEvidence {
	t.Helper()
	require.Greater(t, numImages, 0, "a proof submission needs at least one image")

	files := make([][]byte, numImages)
	for i := range files {
		files[i] = minimalPNG
	}
	status, body := env.doMultipart(
		t, "/api/events/"+eventID+"/payout/proof", bearer(eo),
		map[string]string{"clarification": clarification}, "images", files)
	require.Equal(t, http.StatusOK, status, "submit payout proof: %s", body)

	var out payoutEvidence
	require.NoError(t, decodeData(body, &out), "submit payout proof: %s", body)
	require.Len(t, out.ImageURLs, numImages, "submit payout proof: %s", body)
	return out
}

func (env *TestEnv) adminApprovePayout(t *testing.T, admin account, eventID string) string {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodPost, "/api/admin/events/"+eventID+"/payout/approve", nil, bearer(admin))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "admin approve payout: %s", body)
	return decodePayoutDecision(t, body)
}

func (env *TestEnv) adminRequestMoreProof(t *testing.T, admin account, eventID, note string) string {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodPost, "/api/admin/events/"+eventID+"/payout/request-proof",
		map[string]string{"note": note}, bearer(admin))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "admin request proof: %s", body)
	return decodePayoutDecision(t, body)
}

func (env *TestEnv) adminRejectPayout(t *testing.T, admin account, eventID, reason string) string {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodPost, "/api/admin/events/"+eventID+"/payout/reject",
		map[string]string{"reason": reason}, bearer(admin))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "admin reject payout: %s", body)
	return decodePayoutDecision(t, body)
}

func (env *TestEnv) adminGetPayoutDetail(t *testing.T, admin account, eventID string) payoutState {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodGet, "/api/admin/events/"+eventID+"/payout", nil, bearer(admin))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "admin payout detail: %s", body)

	var out payoutState
	require.NoError(t, decodeData(body, &out), "admin payout detail: %s", body)
	return out
}

func decodePayoutDecision(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Status string `json:"status"`
	}
	require.NoError(t, decodeData(body, &out), "payout decision: %s", body)
	require.NotEmpty(t, out.Status, "payout decision: %s", body)
	return out.Status
}

func (env *TestEnv) payoutStatus(t *testing.T, eo account, eventID string) payoutState {
	t.Helper()
	status, body, err := env.doJSON(
		http.MethodGet, "/api/events/"+eventID+"/payout", nil, bearer(eo))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "payout status: %s", body)

	var out payoutState
	require.NoError(t, decodeData(body, &out), "payout status: %s", body)
	return out
}

func (env *TestEnv) waitPayoutStatus(t *testing.T, eo account, eventID, want string, timeout time.Duration) payoutState {
	t.Helper()
	var last payoutState
	pollFor(t, timeout, pollInterval, func() bool {
		last = env.payoutStatus(t, eo, eventID)
		return last.Status == want
	}, "event payout "+eventID+" to become "+want+" (last saw "+last.Status+")")
	return env.payoutStatus(t, eo, eventID)
}

func (env *TestEnv) fakeXenditJSON(method, path string, body interface{}) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, env.fakeXenditURL+path, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

func (env *TestEnv) completeSessionViaGateway(t *testing.T, bookingID string) {
	t.Helper()
	env.sessionOutcomeViaGateway(t, bookingID, "complete")
}

func (env *TestEnv) expireSessionViaGateway(t *testing.T, bookingID string) {
	t.Helper()
	env.sessionOutcomeViaGateway(t, bookingID, "expire")
}

func (env *TestEnv) sessionOutcomeViaGateway(t *testing.T, bookingID, outcome string) {
	t.Helper()
	status, body, err := env.fakeXenditJSON(
		http.MethodPost, "/__test/sessions/"+bookingID+"/"+outcome, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status,
		"fake-xendit %s session %s: %s", outcome, bookingID, body)
}

func (env *TestEnv) confirmPayout(t *testing.T, eo account, eventID, outcome, want string, timeout time.Duration) payoutState {
	t.Helper()
	var (
		path string
		body interface{}
	)
	switch outcome {
	case "success":
		path = "/__test/payouts/" + eventID + "/succeed"
	case "failed":
		path = "/__test/payouts/" + eventID + "/fail"
		body = map[string]string{
			"status":       "FAILED",
			"failure_code": "INSUFFICIENT_BALANCE",
		}
	default:
		t.Fatalf("unknown payout outcome %q", outcome)
	}

	var last payoutState
	pollFor(t, timeout, pollInterval, func() bool {
		statusCode, _, err := env.fakeXenditJSON(http.MethodPost, path, body)
		if err != nil || statusCode != http.StatusOK {
			return false
		}
		last = env.payoutStatus(t, eo, eventID)
		return last.Status == want
	}, "event payout "+eventID+" to become "+want+" via "+outcome+" confirmation (last saw "+last.Status+")")
	return env.payoutStatus(t, eo, eventID)
}

func (env *TestEnv) soldEvent(t *testing.T, eo account, tickets int) (string, ticketType, time.Time, account, string) {
	t.Helper()
	endAt := time.Now().Add(90 * time.Second)
	ev := env.createEventAt(t, eo, 100, time.Now().Add(-time.Hour), endAt)

	var detail eventDetail
	pollFor(t, 30*time.Second, 500*time.Millisecond, func() bool {
		detail = env.fetchEvent(t, ev.Event.ID)
		return len(detail.TicketTypes) > 0 && detail.TicketTypes[0].Available > 0
	}, "seat init on create")
	require.NotEmpty(t, detail.TicketTypes)
	tt := detail.TicketTypes[0]

	cust := env.registerCustomer(t)
	bookingID := env.reserve(t, cust, ev.Event.ID, tt.ID, tickets, tt.PriceRupiah)
	env.settleBooking(t, cust, bookingID)

	return ev.Event.ID, tt, endAt, cust, bookingID
}

func (env *TestEnv) waitPastHoldWindow(t *testing.T, endAt time.Time) {
	t.Helper()
	pollFor(t, 3*time.Minute, time.Second, func() bool {
		return time.Now().After(endAt.Add(payoutHoldGrace))
	}, "event to end and its payout hold window to close")
}

func (env *TestEnv) endedEventWithSales(t *testing.T, eo account, tickets int) (string, ticketType) {
	t.Helper()
	eventID, tt, endAt, _, _ := env.soldEvent(t, eo, tickets)
	env.waitPastHoldWindow(t, endAt)
	return eventID, tt
}

func (env *TestEnv) cancelEvent(t *testing.T, eo account, eventID string) {
	t.Helper()
	status, body, err := env.doJSON(http.MethodPost, "/api/events/"+eventID+"/cancel", nil, bearer(eo))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "cancel event: %s", body)
}

func fixtureWebhook(t *testing.T, name, bookingID, sessionID string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err, "read testdata/%s", name)
	body := strings.ReplaceAll(string(raw), "{{bookingID}}", bookingID)
	return strings.ReplaceAll(body, "{{sessionID}}", sessionID)
}

func (env *TestEnv) postRawWebhook(t *testing.T, payload string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, env.url("/api/payments/webhook"), strings.NewReader(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-callback-token", callbackToken)

	resp, err := env.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode, "raw webhook: %s", b)
	return resp.StatusCode
}
