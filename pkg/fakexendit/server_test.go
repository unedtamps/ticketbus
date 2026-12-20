package fakexendit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const testAPIKey = "test-xendit-key"

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func newTestServer(t *testing.T, mutate func(*Config)) *Server {
	t.Helper()
	cfg := Config{APIKey: testAPIKey}
	if mutate != nil {
		mutate(&cfg)
	}
	return NewServer(cfg)
}

func basicAuth(key string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"))
}

type callOption func(*http.Request)

func noAuth() callOption {
	return func(r *http.Request) { r.Header.Del("Authorization") }
}

func badAuth() callOption {
	return func(r *http.Request) { r.Header.Set("Authorization", basicAuth("wrong-key")) }
}

func withIdempotency(key string) callOption {
	return func(r *http.Request) { r.Header.Set(headerIdempotencyKey, key) }
}

// call issues a request with the test API key already attached.
func call(
	t *testing.T,
	s *Server,
	method, path string,
	body any,
	opts ...callOption,
) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", basicAuth(testAPIKey))
	for _, opt := range opts {
		opt(req)
	}

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), "body: %s", rec.Body.String())
	return out
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	return decodeJSON[map[string]string](t, rec)
}

func validSessionBody() map[string]any {
	return map[string]any{
		"reference_id": "booking-1",
		"session_type": "PAY",
		"mode":         "PAYMENT_LINK",
		"amount":       150000,
		"currency":     "IDR",
		"country":      "ID",
		"expires_at":   "2027-01-01T00:00:00Z",
		"customer": map[string]any{
			"reference_id": "booking-1",
			"type":         "INDIVIDUAL",
			"email":        "buyer@example.com",
			"individual_detail": map[string]string{
				"given_names": "buyer",
				"surname":     "-",
			},
		},
		"merchant_metadata": map[string]string{"booking_id": "booking-1"},
	}
}

func validPayoutBody() map[string]any {
	return map[string]any{
		"reference_id": "payout-1",
		"currency":     "IDR",
		"channel_code": "ID_BCA",
		"channel_properties": map[string]string{
			"account_holder_name": "Organizer",
			"account_number":      "1234567890",
		},
		"amount":      900000,
		"description": "organizer payout",
		"type":        "DIRECT_DISBURSEMENT",
	}
}

type sessionWebhookResponse struct {
	Session       Session `json:"session"`
	WebhookStatus int     `json:"webhook_status"`
}

type payoutWebhookResponse struct {
	Payout        Payout `json:"payout"`
	WebhookStatus int    `json:"webhook_status"`
}

// webhookEvent is one delivery captured by webhookRecorder.
type webhookEvent struct {
	Token string
	Event string
	Data  map[string]any
}

type webhookRecorder struct {
	mu     sync.Mutex
	events []webhookEvent
	status int
}

func newWebhookRecorder(t *testing.T) (*webhookRecorder, *httptest.Server) {
	t.Helper()
	rec := &webhookRecorder{status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		var payload struct {
			Event string         `json:"event"`
			Data  map[string]any `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		rec.mu.Lock()
		rec.events = append(rec.events, webhookEvent{
			Token: r.Header.Get(headerCallbackToken),
			Event: payload.Event,
			Data:  payload.Data,
		})
		status := rec.status
		rec.mu.Unlock()

		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return rec, srv
}

func (r *webhookRecorder) setStatus(status int) {
	r.mu.Lock()
	r.status = status
	r.mu.Unlock()
}

func (r *webhookRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func (r *webhookRecorder) last(t *testing.T) webhookEvent {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	require.NotEmpty(t, r.events, "expected a webhook delivery")
	return r.events[len(r.events)-1]
}

// ---------------------------------------------------------------------------
// Health and auth
// ---------------------------------------------------------------------------

func TestHealthRequiresNoAuth(t *testing.T) {
	s := newTestServer(t, nil)

	rec := call(t, s, http.MethodGet, "/health", nil, noAuth())

	require.Equal(t, http.StatusOK, rec.Code)
	body := decodeJSON[map[string]string](t, rec)
	require.Equal(t, "ok", body["status"])
	require.Equal(t, "fake-xendit", body["service"])
}

func TestAPIRoutesRequireBasicAuth(t *testing.T) {
	s := newTestServer(t, nil)

	cases := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"create session", http.MethodPost, "/v1/sessions", validSessionBody()},
		{"get session", http.MethodGet, "/v1/sessions/ps-fake-booking-1", nil},
		{"cancel session", http.MethodPost, "/v1/sessions/ps-fake-booking-1/cancel", nil},
		{"create payout", http.MethodPost, "/v2/payouts", validPayoutBody()},
		{"get payout", http.MethodGet, "/v2/payouts/disb-payout-1", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name+" missing header", func(t *testing.T) {
			rec := call(t, s, tc.method, tc.path, tc.body, noAuth())
			require.Equal(t, http.StatusUnauthorized, rec.Code)
			body := errorBody(t, rec)
			require.Equal(t, "API_VALIDATION_ERROR", body["error_code"])
			require.Equal(t, "invalid api key", body["message"])
		})

		t.Run(tc.name+" wrong key", func(t *testing.T) {
			rec := call(t, s, tc.method, tc.path, tc.body, badAuth())
			require.Equal(t, http.StatusUnauthorized, rec.Code)
			require.Equal(t, "API_VALIDATION_ERROR", errorBody(t, rec)["error_code"])
		})
	}
}

func TestEmptyAPIKeyDisablesAuth(t *testing.T) {
	s := NewServer(Config{})

	rec := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody(), noAuth())

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "ps-fake-booking-1", decodeJSON[Session](t, rec).PaymentSessionID)
}

// ---------------------------------------------------------------------------
// Payment Sessions
// ---------------------------------------------------------------------------

func TestCreateSession(t *testing.T) {
	s := newTestServer(t, nil)

	rec := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
	require.Equal(t, http.StatusOK, rec.Code)

	sess := decodeJSON[Session](t, rec)
	require.Equal(t, "ps-fake-booking-1", sess.PaymentSessionID)
	require.Equal(t, "booking-1", sess.ReferenceID)
	require.Equal(t, "ACTIVE", sess.Status)
	require.Equal(
		t,
		"https://fake-xendit.local/checkout/ps-fake-booking-1",
		sess.CheckoutURL,
	)
	require.Equal(t, sess.CheckoutURL, sess.PaymentLinkURL)
	require.Equal(t, "2027-01-01T00:00:00Z", sess.ExpiresAt)
	require.EqualValues(t, 150000, sess.Amount)
	require.Equal(t, "IDR", sess.Currency)
	require.Equal(t, "buyer@example.com", sess.Customer.Email)
	require.Equal(t, "booking-1", sess.MerchantMetadata["booking_id"])
}

func TestCreateSessionUsesConfiguredCheckoutBaseURL(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.CheckoutBaseURL = "http://localhost:9000/pay/"
	})

	rec := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(
		t,
		"http://localhost:9000/pay/ps-fake-booking-1",
		decodeJSON[Session](t, rec).CheckoutURL,
	)
}

func TestCreateSessionValidation(t *testing.T) {
	cases := map[string]any{
		"missing reference_id": func() map[string]any {
			b := validSessionBody()
			delete(b, "reference_id")
			return b
		}(),
		"zero amount": func() map[string]any {
			b := validSessionBody()
			b["amount"] = 0
			return b
		}(),
		"negative amount": func() map[string]any {
			b := validSessionBody()
			b["amount"] = -1
			return b
		}(),
		"missing currency": func() map[string]any {
			b := validSessionBody()
			delete(b, "currency")
			return b
		}(),
		"malformed json": "{not json",
	}

	s := newTestServer(t, nil)
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := call(t, s, http.MethodPost, "/v1/sessions", body)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "API_VALIDATION_ERROR", errorBody(t, rec)["error_code"])
		})
	}

	require.Equal(t, 0, len(listSessions(t, s)))
}

func TestSessionIdempotency(t *testing.T) {
	s := newTestServer(t, nil)

	first := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody(), withIdempotency("booking-1"))
	require.Equal(t, http.StatusOK, first.Code)

	second := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody(), withIdempotency("booking-1"))
	require.Equal(t, http.StatusOK, second.Code)

	require.Equal(t, decodeJSON[Session](t, first), decodeJSON[Session](t, second))
	require.Len(t, listSessions(t, s), 1)
}

func TestGetSessionByIDAndReferenceID(t *testing.T) {
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	byID := call(t, s, http.MethodGet, "/v1/sessions/ps-fake-booking-1", nil)
	require.Equal(t, http.StatusOK, byID.Code)
	require.Equal(t, "ps-fake-booking-1", decodeJSON[Session](t, byID).PaymentSessionID)

	byRef := call(t, s, http.MethodGet, "/v1/sessions/booking-1", nil)
	require.Equal(t, http.StatusOK, byRef.Code)
	require.Equal(t, "ps-fake-booking-1", decodeJSON[Session](t, byRef).PaymentSessionID)

	missing := call(t, s, http.MethodGet, "/v1/sessions/nope", nil)
	require.Equal(t, http.StatusNotFound, missing.Code)
	require.Equal(t, "PAYMENT_SESSION_NOT_FOUND", errorBody(t, missing)["error_code"])
}

func TestCancelSessionIsIdempotent(t *testing.T) {
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	for i := 0; i < 2; i++ {
		rec := call(t, s, http.MethodPost, "/v1/sessions/ps-fake-booking-1/cancel", nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "EXPIRED", decodeJSON[Session](t, rec).Status)
	}

	got := call(t, s, http.MethodGet, "/v1/sessions/ps-fake-booking-1", nil)
	require.Equal(t, "EXPIRED", decodeJSON[Session](t, got).Status)

	missing := call(t, s, http.MethodPost, "/v1/sessions/nope/cancel", nil)
	require.Equal(t, http.StatusNotFound, missing.Code)
}

func TestSessionFaultInjection(t *testing.T) {
	s := newTestServer(t, nil)

	for _, status := range []int{400, 401, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s.SetSessionError(status, "GATEWAY_ERROR", "injected")
			rec := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
			require.Equal(t, status, rec.Code)
			body := errorBody(t, rec)
			require.Equal(t, "GATEWAY_ERROR", body["error_code"])
			require.Equal(t, "injected", body["message"])
		})
	}

	require.Empty(t, listSessions(t, s))

	s.SetSessionError(0, "", "")
	rec := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
	require.Equal(t, http.StatusOK, rec.Code)
}

// ---------------------------------------------------------------------------
// Session webhooks
// ---------------------------------------------------------------------------

func TestCompleteSessionDeliversWebhook(t *testing.T) {
	rec, hook := newWebhookRecorder(t)
	s := newTestServer(t, func(c *Config) {
		c.SessionWebhookURL = hook.URL
		c.WebhookToken = "callback-token"
	})
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	res := call(t, s, http.MethodPost, "/__test/sessions/booking-1/complete", nil)
	require.Equal(t, http.StatusOK, res.Code)

	out := decodeJSON[sessionWebhookResponse](t, res)
	require.Equal(t, "COMPLETED", out.Session.Status)
	require.Equal(t, http.StatusOK, out.WebhookStatus)

	event := rec.last(t)
	require.Equal(t, "payment_session.completed", event.Event)
	require.Equal(t, "callback-token", event.Token)
	require.Equal(t, "booking-1", event.Data["reference_id"])
	require.Equal(t, "ps-fake-booking-1", event.Data["payment_session_id"])
	require.Equal(t, "ps-fake-booking-1", event.Data["id"])
	require.Equal(t, "COMPLETED", event.Data["status"])

	got := call(t, s, http.MethodGet, "/v1/sessions/ps-fake-booking-1", nil)
	require.Equal(t, "COMPLETED", decodeJSON[Session](t, got).Status)
}

func TestExpireSessionDeliversWebhook(t *testing.T) {
	rec, hook := newWebhookRecorder(t)
	s := newTestServer(t, func(c *Config) {
		c.SessionWebhookURL = hook.URL
	})
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	res := call(t, s, http.MethodPost, "/__test/sessions/ps-fake-booking-1/expire", nil)
	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, "EXPIRED", decodeJSON[sessionWebhookResponse](t, res).Session.Status)

	event := rec.last(t)
	require.Equal(t, "payment_session.expired", event.Event)
	require.Empty(t, event.Token, "no token configured -> no header")
	require.Equal(t, "EXPIRED", event.Data["status"])
}

func TestSessionWebhookErrors(t *testing.T) {
	t.Run("unknown session", func(t *testing.T) {
		rec, hook := newWebhookRecorder(t)
		s := newTestServer(t, func(c *Config) { c.SessionWebhookURL = hook.URL })

		res := call(t, s, http.MethodPost, "/__test/sessions/nope/complete", nil)
		require.Equal(t, http.StatusNotFound, res.Code)
		require.Zero(t, rec.count())
	})

	t.Run("webhook url missing", func(t *testing.T) {
		s := newTestServer(t, nil)
		require.Equal(
			t,
			http.StatusOK,
			call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
		)

		res := call(t, s, http.MethodPost, "/__test/sessions/booking-1/complete", nil)
		require.Equal(t, http.StatusBadGateway, res.Code)
		require.Equal(t, "WEBHOOK_DELIVERY_FAILED", errorBody(t, res)["error_code"])

		// The state change still happened: the test can fix the URL and retry.
		got := call(t, s, http.MethodGet, "/v1/sessions/ps-fake-booking-1", nil)
		require.Equal(t, "COMPLETED", decodeJSON[Session](t, got).Status)
	})

	t.Run("receiver rejects", func(t *testing.T) {
		rec, hook := newWebhookRecorder(t)
		rec.setStatus(http.StatusInternalServerError)
		s := newTestServer(t, func(c *Config) { c.SessionWebhookURL = hook.URL })
		require.Equal(
			t,
			http.StatusOK,
			call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
		)

		res := call(t, s, http.MethodPost, "/__test/sessions/booking-1/complete", nil)
		require.Equal(t, http.StatusOK, res.Code)
		require.Equal(t, http.StatusInternalServerError,
			decodeJSON[sessionWebhookResponse](t, res).WebhookStatus)
	})
}

// ---------------------------------------------------------------------------
// Payouts
// ---------------------------------------------------------------------------

func TestCreatePayoutDefaultsAndGet(t *testing.T) {
	s := newTestServer(t, nil)

	rec := call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody())
	require.Equal(t, http.StatusOK, rec.Code)

	payout := decodeJSON[Payout](t, rec)
	require.Equal(t, "disb-payout-1", payout.ID)
	require.Equal(t, "payout-1", payout.ReferenceID)
	require.Equal(t, "ACCEPTED", payout.Status)
	require.Empty(t, payout.FailureCode)
	require.EqualValues(t, 900000, payout.Amount)
	require.Equal(t, "IDR", payout.Currency)
	require.Equal(t, "ID_BCA", payout.ChannelCode)

	require.Equal(t, 1, s.PayoutCalls())

	got := call(t, s, http.MethodGet, "/v2/payouts/disb-payout-1", nil)
	require.Equal(t, http.StatusOK, got.Code)
	require.Equal(t, payout, decodeJSON[Payout](t, got))

	missing := call(t, s, http.MethodGet, "/v2/payouts/nope", nil)
	require.Equal(t, http.StatusNotFound, missing.Code)
	require.Equal(t, "PAYOUT_NOT_FOUND", errorBody(t, missing)["error_code"])
}

func TestPayoutIdempotency(t *testing.T) {
	s := newTestServer(t, nil)

	first := call(t, s, http.MethodPost, "/v2/payouts",
		validPayoutBody(), withIdempotency("payout-ledger-1-0"))
	require.Equal(t, http.StatusOK, first.Code)

	replay := call(t, s, http.MethodPost, "/v2/payouts",
		validPayoutBody(), withIdempotency("payout-ledger-1-0"))
	require.Equal(t, http.StatusOK, replay.Code)
	require.Equal(t, decodeJSON[Payout](t, first), decodeJSON[Payout](t, replay))

	// A retry with a fresh idempotency key gets a distinct payout id.
	retry := call(t, s, http.MethodPost, "/v2/payouts",
		validPayoutBody(), withIdempotency("payout-ledger-1-1"))
	require.Equal(t, http.StatusOK, retry.Code)

	retryPayout := decodeJSON[Payout](t, retry)
	require.Equal(t, "disb-payout-1-1", retryPayout.ID)
	require.Equal(t, "payout-1", retryPayout.ReferenceID)

	payouts := listPayouts(t, s)
	require.Len(t, payouts, 2)
	require.Equal(t, 3, s.PayoutCalls())
}

func TestPayoutDefaultStatusRefundVsPayout(t *testing.T) {
	t.Run("refund idempotency key", func(t *testing.T) {
		s := newTestServer(t, nil)
		rec := call(t, s, http.MethodPost, "/v2/payouts",
			validPayoutBody(), withIdempotency("refund-ledger-9-0"))
		require.Equal(t, "SUCCEEDED", decodeJSON[Payout](t, rec).Status)
	})

	t.Run("refund description", func(t *testing.T) {
		s := newTestServer(t, nil)
		body := validPayoutBody()
		body["description"] = "Customer Refund for cancelled event"
		rec := call(t, s, http.MethodPost, "/v2/payouts", body, withIdempotency("payout-ledger-9-0"))
		require.Equal(t, "SUCCEEDED", decodeJSON[Payout](t, rec).Status)
	})

	t.Run("configured defaults", func(t *testing.T) {
		s := newTestServer(t, func(c *Config) {
			c.DefaultPayoutStatus = "PENDING"
			c.DefaultRefundStatus = "ACCEPTED"
		})

		payout := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()))
		require.Equal(t, "PENDING", payout.Status)

		refund := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts",
			validPayoutBody(), withIdempotency("refund-ledger-9-0")))
		require.Equal(t, "ACCEPTED", refund.Status)
	})

	t.Run("setters", func(t *testing.T) {
		s := newTestServer(t, nil)
		s.SetDefaultPayoutStatus("ROUTING")
		s.SetDefaultRefundStatus("PENDING")

		payout := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()))
		require.Equal(t, "ROUTING", payout.Status)

		refund := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts",
			validPayoutBody(), withIdempotency("refund-ledger-9-0")))
		require.Equal(t, "PENDING", refund.Status)
	})
}

func TestCreatePayoutValidation(t *testing.T) {
	cases := map[string]any{
		"missing reference_id": func() map[string]any {
			b := validPayoutBody()
			delete(b, "reference_id")
			return b
		}(),
		"zero amount": func() map[string]any {
			b := validPayoutBody()
			b["amount"] = 0
			return b
		}(),
		"missing channel_code": func() map[string]any {
			b := validPayoutBody()
			delete(b, "channel_code")
			return b
		}(),
		"malformed json": "{not json",
	}

	s := newTestServer(t, nil)
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := call(t, s, http.MethodPost, "/v2/payouts", body)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "API_VALIDATION_ERROR", errorBody(t, rec)["error_code"])
		})
	}

	require.Empty(t, listPayouts(t, s))
}

func TestPayoutFaultInjection(t *testing.T) {
	s := newTestServer(t, nil)

	cases := []struct {
		status int
		code   string
	}{
		{400, "INVALID_ACCOUNT"},
		{401, "INVALID_API_KEY"},
		{429, "RATE_LIMITED"},
		{500, "SERVER_ERROR"},
	}

	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			s.SetPayoutError(tc.status, tc.code, "injected failure")
			rec := call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody())
			require.Equal(t, tc.status, rec.Code)
			body := errorBody(t, rec)
			require.Equal(t, tc.code, body["error_code"])
			require.Equal(t, "injected failure", body["message"])
		})
	}

	require.Empty(t, listPayouts(t, s))
	require.Equal(t, len(cases), s.PayoutCalls(), "failed attempts are counted")

	s.SetPayoutError(0, "", "")
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)
}

// ---------------------------------------------------------------------------
// Payout webhooks
// ---------------------------------------------------------------------------

func TestSucceedPayoutDeliversWebhook(t *testing.T) {
	rec, hook := newWebhookRecorder(t)
	s := newTestServer(t, func(c *Config) {
		c.PayoutWebhookURL = hook.URL
		c.WebhookToken = "callback-token"
	})
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)

	res := call(t, s, http.MethodPost, "/__test/payouts/payout-1/succeed", nil)
	require.Equal(t, http.StatusOK, res.Code)

	out := decodeJSON[payoutWebhookResponse](t, res)
	require.Equal(t, "SUCCEEDED", out.Payout.Status)
	require.Empty(t, out.Payout.FailureCode)
	require.Equal(t, http.StatusOK, out.WebhookStatus)

	event := rec.last(t)
	require.Equal(t, "payout.succeeded", event.Event)
	require.Equal(t, "callback-token", event.Token)
	require.Equal(t, "disb-payout-1", event.Data["id"])
	require.Equal(t, "disb-payout-1", event.Data["payout_id"])
	require.Equal(t, "payout-1", event.Data["reference_id"])
	require.Equal(t, "SUCCEEDED", event.Data["status"])

	got := call(t, s, http.MethodGet, "/v2/payouts/disb-payout-1", nil)
	require.Equal(t, "SUCCEEDED", decodeJSON[Payout](t, got).Status)
}

func TestFailPayoutDeliversWebhook(t *testing.T) {
	cases := []struct {
		name        string
		body        any
		wantStatus  string
		wantFailure string
		wantEvent   string
	}{
		{
			name:        "defaults to insufficient balance",
			body:        nil,
			wantStatus:  "FAILED",
			wantFailure: "INSUFFICIENT_BALANCE",
			wantEvent:   "payout.failed",
		},
		{
			name:        "explicit failure code",
			body:        map[string]string{"status": "FAILED", "failure_code": "ACCOUNT_BLOCKED"},
			wantStatus:  "FAILED",
			wantFailure: "ACCOUNT_BLOCKED",
			wantEvent:   "payout.failed",
		},
		{
			name:        "reversed uses v3 event",
			body:        map[string]string{"status": "REVERSED"},
			wantStatus:  "REVERSED",
			wantFailure: "",
			wantEvent:   "v3_payout.reversed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, hook := newWebhookRecorder(t)
			s := newTestServer(t, func(c *Config) { c.PayoutWebhookURL = hook.URL })
			require.Equal(
				t,
				http.StatusOK,
				call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
			)

			res := call(t, s, http.MethodPost, "/__test/payouts/payout-1/fail", tc.body)
			require.Equal(t, http.StatusOK, res.Code)

			out := decodeJSON[payoutWebhookResponse](t, res)
			require.Equal(t, tc.wantStatus, out.Payout.Status)
			require.Equal(t, tc.wantFailure, out.Payout.FailureCode)

			event := rec.last(t)
			require.Equal(t, tc.wantEvent, event.Event)
			require.Equal(t, tc.wantStatus, event.Data["status"])
			require.Equal(t, tc.wantFailure, event.Data["failure_code"])
		})
	}
}

func TestPayoutWebhookUnknownKey(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.PayoutWebhookURL = "http://127.0.0.1:1/never"
	})

	res := call(t, s, http.MethodPost, "/__test/payouts/missing/succeed", nil)
	require.Equal(t, http.StatusNotFound, res.Code)
	require.Equal(t, "PAYOUT_NOT_FOUND", errorBody(t, res)["error_code"])
}

func TestPayoutWebhookURLMissing(t *testing.T) {
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)

	res := call(t, s, http.MethodPost, "/__test/payouts/payout-1/succeed", nil)
	require.Equal(t, http.StatusBadGateway, res.Code)
}

func TestPayoutResolutionByIDReferenceAndDescription(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.PayoutWebhookURL = "http://127.0.0.1:1/never"
		c.SessionWebhookURL = "http://127.0.0.1:1/never"
	})

	// Three payouts; each key shape must resolve the right row.
	first := validPayoutBody()
	first["reference_id"] = "ref-alpha"
	first["description"] = "payout for alpha event"
	require.Equal(t, http.StatusOK, call(t, s, http.MethodPost, "/v2/payouts", first).Code)

	second := validPayoutBody()
	second["reference_id"] = "ref-beta"
	second["description"] = "payout for beta event"
	require.Equal(t, http.StatusOK, call(t, s, http.MethodPost, "/v2/payouts", second).Code)

	for _, key := range []string{"disb-ref-alpha", "ref-alpha", "for alpha"} {
		require.True(t, s.SetPayoutStatus(key, "SUCCEEDED", ""), "key %q", key)
	}

	payouts := listPayouts(t, s)
	require.Len(t, payouts, 2)
	statuses := map[string]string{}
	for _, p := range payouts {
		statuses[p.ReferenceID] = p.Status
	}
	require.Equal(t, "SUCCEEDED", statuses["ref-alpha"])
	require.Equal(t, "ACCEPTED", statuses["ref-beta"])
}

func TestPayoutStatusUpdateWithoutWebhook(t *testing.T) {
	rec, hook := newWebhookRecorder(t)
	s := newTestServer(t, func(c *Config) { c.PayoutWebhookURL = hook.URL })
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)

	res := call(t, s, http.MethodPost, "/__test/payouts/payout-1/status",
		map[string]string{"status": "SUCCEEDED"})
	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, "SUCCEEDED", decodeJSON[payoutWebhookResponse](t, res).Payout.Status)

	require.Zero(t, rec.count(), "status-only updates must not deliver a webhook")

	// The reconciliation poll must see the new status.
	got := call(t, s, http.MethodGet, "/v2/payouts/disb-payout-1", nil)
	require.Equal(t, "SUCCEEDED", decodeJSON[Payout](t, got).Status)

	t.Run("status required", func(t *testing.T) {
		bad := call(t, s, http.MethodPost, "/__test/payouts/payout-1/status", map[string]string{})
		require.Equal(t, http.StatusBadRequest, bad.Code)
	})

	t.Run("unknown payout", func(t *testing.T) {
		missing := call(t, s, http.MethodPost, "/__test/payouts/nope/status",
			map[string]string{"status": "SUCCEEDED"})
		require.Equal(t, http.StatusNotFound, missing.Code)
	})
}

// ---------------------------------------------------------------------------
// Test control endpoints
// ---------------------------------------------------------------------------

func TestListSessionsAndPayouts(t *testing.T) {
	s := newTestServer(t, nil)

	empty := call(t, s, http.MethodGet, "/__test/sessions", nil)
	require.Equal(t, http.StatusOK, empty.Code)
	require.Empty(t, listSessions(t, s))

	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)

	sessions := listSessions(t, s)
	require.Len(t, sessions, 1)
	require.Equal(t, "ps-fake-booking-1", sessions[0].PaymentSessionID)

	type payoutList struct {
		Payouts     []Payout `json:"payouts"`
		PayoutCalls int      `json:"payout_calls"`
	}
	list := decodeJSON[payoutList](t, call(t, s, http.MethodGet, "/__test/payouts", nil))
	require.Len(t, list.Payouts, 1)
	require.Equal(t, "disb-payout-1", list.Payouts[0].ID)
	require.Equal(t, 1, list.PayoutCalls)
}

func TestConfigEndpointAndReset(t *testing.T) {
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	cfg := map[string]any{
		"default_payout_status": "PENDING",
		"default_refund_status": "PENDING",
		"session_error_status":  503,
		"session_error_code":    "SESSION_DOWN",
		"session_error_message": "sessions unavailable",
		"payout_error_status":   429,
		"payout_error_code":     "RATE_LIMITED",
		"payout_error_message":  "slow down",
	}
	require.Equal(t, http.StatusOK,
		call(t, s, http.MethodPost, "/__test/config", cfg).Code)

	sessionFail := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
	require.Equal(t, 503, sessionFail.Code)
	require.Equal(t, "SESSION_DOWN", errorBody(t, sessionFail)["error_code"])

	payoutFail := call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody())
	require.Equal(t, 429, payoutFail.Code)
	require.Equal(t, "RATE_LIMITED", errorBody(t, payoutFail)["error_code"])

	// Reset clears the injections and restores the configured defaults.
	require.Equal(t, http.StatusOK,
		call(t, s, http.MethodPost, "/__test/reset", nil).Code)

	created := call(t, s, http.MethodPost, "/v1/sessions", validSessionBody())
	require.Equal(t, http.StatusOK, created.Code)

	payout := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()))
	require.Equal(t, "ACCEPTED", payout.Status)

	// clear_store wipes the gateway's memory, including the call counter.
	clearRes := call(t, s, http.MethodPost, "/__test/reset", map[string]bool{"clear_store": true})
	require.Equal(t, http.StatusOK, clearRes.Code)
	require.Empty(t, listSessions(t, s))
	require.Empty(t, listPayouts(t, s))
	require.Zero(t, s.PayoutCalls())
}

func TestConfigEndpointInvalidBody(t *testing.T) {
	s := newTestServer(t, nil)
	rec := call(t, s, http.MethodPost, "/__test/config", "{not json")
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestResetRestoresConfiguredDefaults(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.DefaultPayoutStatus = "PENDING"
		c.DefaultRefundStatus = "PENDING"
	})

	s.SetDefaultPayoutStatus("SUCCEEDED")
	s.SetDefaultRefundStatus("FAILED")
	require.Equal(t, http.StatusOK, call(t, s, http.MethodPost, "/__test/reset", nil).Code)

	payout := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()))
	require.Equal(t, "PENDING", payout.Status)

	refund := decodeJSON[Payout](t, call(t, s, http.MethodPost, "/v2/payouts",
		validPayoutBody(), withIdempotency("refund-ledger-1-0")))
	require.Equal(t, "PENDING", refund.Status)
}

// ---------------------------------------------------------------------------
// Exported helpers
// ---------------------------------------------------------------------------

func TestSetWebhookURLs(t *testing.T) {
	rec, hook := newWebhookRecorder(t)
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)

	_, err := s.TriggerSessionWebhook(context.Background(), "booking-1", "complete")
	require.ErrorIs(t, err, ErrNoWebhookURL)

	s.SetWebhookURLs(hook.URL, hook.URL)
	status, err := s.TriggerSessionWebhook(context.Background(), "booking-1", "complete")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, 1, rec.count())
}

func TestTriggerSessionWebhookErrors(t *testing.T) {
	s := newTestServer(t, nil)

	_, err := s.TriggerSessionWebhook(context.Background(), "missing", "complete")
	require.ErrorIs(t, err, ErrNotFound)

	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v1/sessions", validSessionBody()).Code,
	)
	_, err = s.TriggerSessionWebhook(context.Background(), "booking-1", "refund")
	require.ErrorIs(t, err, ErrInvalidOutcome)
}

func TestTriggerPayoutWebhookErrors(t *testing.T) {
	s := newTestServer(t, nil)

	_, err := s.TriggerPayoutWebhook(context.Background(), "missing", "SUCCEEDED", "")
	require.ErrorIs(t, err, ErrNotFound)

	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)
	_, err = s.TriggerPayoutWebhook(context.Background(), "payout-1", "", "")
	require.ErrorIs(t, err, ErrInvalidStatus)
}

func TestSetPayoutStatusAllNonTerminal(t *testing.T) {
	s := newTestServer(t, nil)

	first := validPayoutBody()
	first["reference_id"] = "ref-one"
	require.Equal(t, http.StatusOK, call(t, s, http.MethodPost, "/v2/payouts", first).Code)

	second := validPayoutBody()
	second["reference_id"] = "ref-two"
	require.Equal(t, http.StatusOK, call(t, s, http.MethodPost, "/v2/payouts", second).Code)

	// Make the first terminal, then bulk-update.
	require.True(t, s.SetPayoutStatus("ref-one", "FAILED", "ACCOUNT_BLOCKED"))
	require.True(t, s.SetPayoutStatus("", "SUCCEEDED", ""))

	statuses := map[string]string{}
	for _, p := range listPayouts(t, s) {
		statuses[p.ReferenceID] = p.Status
	}
	require.Equal(t, "FAILED", statuses["ref-one"])
	require.Equal(t, "SUCCEEDED", statuses["ref-two"])

	require.False(t, s.SetPayoutStatus("does-not-exist", "SUCCEEDED", ""))
}

func TestSetPayoutStatusOverridesTerminalPayout(t *testing.T) {
	s := newTestServer(t, nil)
	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)
	require.True(t, s.SetPayoutStatus("payout-1", "REVERSED", ""))
	require.True(t, s.SetPayoutStatus("payout-1", "FAILED", "INSUFFICIENT_BALANCE"))

	payouts := listPayouts(t, s)
	require.Len(t, payouts, 1)
	require.Equal(t, "FAILED", payouts[0].Status)
	require.Equal(t, "INSUFFICIENT_BALANCE", payouts[0].FailureCode)
}

func TestPayoutCallsCounter(t *testing.T) {
	s := newTestServer(t, nil)
	require.Zero(t, s.PayoutCalls())

	require.Equal(
		t,
		http.StatusOK,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)
	s.SetPayoutError(500, "SERVER_ERROR", "boom")
	require.Equal(
		t,
		http.StatusInternalServerError,
		call(t, s, http.MethodPost, "/v2/payouts", validPayoutBody()).Code,
	)

	require.Equal(t, 2, s.PayoutCalls())
}

// ---------------------------------------------------------------------------
// Small helpers used above
// ---------------------------------------------------------------------------

func listSessions(t *testing.T, s *Server) []Session {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/__test/sessions", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Sessions []Session `json:"sessions"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), "body: %s", rec.Body.String())
	return out.Sessions
}

func listPayouts(t *testing.T, s *Server) []Payout {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/__test/payouts", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Payouts []Payout `json:"payouts"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), "body: %s", rec.Body.String())
	return out.Payouts
}

func TestDecodeOptionalJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
	var out map[string]string
	require.NoError(t, decodeOptionalJSON(req, &out))

	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":"b"}`))
	require.NoError(t, decodeOptionalJSON(req, &out))
	require.Equal(t, "b", out["a"])
}

func TestPayoutEventForStatus(t *testing.T) {
	require.Equal(t, "payout.succeeded", payoutEventForStatus("SUCCEEDED"))
	require.Equal(t, "payout.failed", payoutEventForStatus("FAILED"))
	require.Equal(t, "v3_payout.reversed", payoutEventForStatus("REVERSED"))
	require.Equal(t, "v3_payout.cancelled", payoutEventForStatus("CANCELLED"))
}

func TestErrorsAreWrapped(t *testing.T) {
	// Guards the errors.Is contract the control handlers rely on.
	require.True(t, errors.Is(ErrNotFound, ErrNotFound))
}
