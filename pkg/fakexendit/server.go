// Package fakexendit implements an in-memory imitation of the Xendit Payment
// Sessions (v1) and Payouts (v2) APIs plus a /__test control API, so integration
// and E2E suites can drive the payment service without reaching the real
// gateway. The wire format mirrors what service/payment/internal/processor
// sends and expects; the control API lets a test decide exactly when money
// moves, which webhook fires, and which call fails.
package fakexendit

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// Defaults applied when the matching Config field is left empty.
const (
	defaultCheckoutBaseURL    = "https://fake-xendit.local/checkout"
	defaultPayoutStatus       = "ACCEPTED"
	defaultRefundStatus       = "SUCCEEDED"
	defaultHTTPClientTimeout  = 10 * time.Second
	defaultPayoutFailureCode  = "INSUFFICIENT_BALANCE"
	headerIdempotencyKey      = "Idempotency-Key"
	headerCallbackToken       = "x-callback-token"
	contentTypeJSON           = "application/json"
	paymentSessionIDPrefix    = "ps-fake-"
	payoutIDPrefix            = "disb-"
	paymentSessionCompleted   = "payment_session.completed"
	paymentSessionExpired     = "payment_session.expired"
	payoutSucceededEvent      = "payout.succeeded"
	payoutFailedEvent         = "payout.failed"
	payoutV3EventPrefix       = "v3_payout."
	sessionStatusActive       = "ACTIVE"
	sessionStatusCompleted    = "COMPLETED"
	sessionStatusExpired      = "EXPIRED"
	payoutStatusSucceeded     = "SUCCEEDED"
	payoutStatusFailed        = "FAILED"
	errorCodeValidation       = "API_VALIDATION_ERROR"
	errorCodeSessionNotFound  = "PAYMENT_SESSION_NOT_FOUND"
	errorCodePayoutNotFound   = "PAYOUT_NOT_FOUND"
	errorCodeWebhookUndeliver = "WEBHOOK_DELIVERY_FAILED"
)

// Sentinel errors returned by the exported helper methods. Handlers wrap them
// into HTTP responses; in-process tests can match with errors.Is.
var (
	// ErrNotFound is returned when a session or payout does not exist.
	ErrNotFound = errors.New("fakexendit: not found")
	// ErrNoWebhookURL is returned when an event has nowhere to be delivered.
	ErrNoWebhookURL = errors.New("fakexendit: webhook url is not configured")
	// ErrInvalidOutcome is returned for an unknown session outcome.
	ErrInvalidOutcome = errors.New("fakexendit: invalid outcome")
	// ErrInvalidStatus is returned when a payout status is empty.
	ErrInvalidStatus = errors.New("fakexendit: invalid payout status")
)

// Config holds the fake gateway's identity and default behaviour. The zero
// value is usable: NewServer fills in every default.
type Config struct {
	// APIKey is the secret half of the Basic auth credential
	// (base64(APIKey+":")). Empty disables authentication on the API routes.
	APIKey string
	// SessionWebhookURL receives payment_session.* events.
	SessionWebhookURL string
	// PayoutWebhookURL receives payout.* / v3_payout.* events.
	PayoutWebhookURL string
	// WebhookToken is sent as the x-callback-token header on every webhook.
	WebhookToken string
	// CheckoutBaseURL prefixes the session's checkout and payment link URLs.
	CheckoutBaseURL string
	// DefaultPayoutStatus is the initial status of a non-refund payout.
	DefaultPayoutStatus string
	// DefaultRefundStatus is the initial status of a refund payout.
	DefaultRefundStatus string
	// HTTPClient delivers webhooks. Defaults to a 10s-timeout client.
	HTTPClient *http.Client
}

// Session is the fake gateway's representation of a Xendit payment session.
// The API responses carry the same fields the real Payment Sessions API does,
// plus the request's amount/currency for assertions.
type Session struct {
	PaymentSessionID string            `json:"payment_session_id"`
	ReferenceID      string            `json:"reference_id"`
	Status           string            `json:"status"`
	CheckoutURL      string            `json:"checkout_url"`
	PaymentLinkURL   string            `json:"payment_link_url"`
	ExpiresAt        string            `json:"expires_at"`
	Amount           int64             `json:"amount"`
	Currency         string            `json:"currency"`
	SessionType      string            `json:"session_type"`
	Mode             string            `json:"mode"`
	Country          string            `json:"country"`
	Customer         *Customer         `json:"customer,omitempty"`
	MerchantMetadata map[string]string `json:"merchant_metadata,omitempty"`
}

// Customer mirrors the session request's customer object.
type Customer struct {
	ReferenceID      string            `json:"reference_id"`
	Type             string            `json:"type"`
	Email            string            `json:"email,omitempty"`
	IndividualDetail *IndividualDetail `json:"individual_detail,omitempty"`
}

// IndividualDetail mirrors the session request's individual_detail object.
type IndividualDetail struct {
	GivenNames string `json:"given_names"`
	Surname    string `json:"surname"`
}

// Payout is the fake gateway's representation of a Xendit payout.
type Payout struct {
	ID          string    `json:"id"`
	ReferenceID string    `json:"reference_id"`
	Status      string    `json:"status"`
	FailureCode string    `json:"failure_code"`
	Amount      int64     `json:"amount"`
	Currency    string    `json:"currency"`
	ChannelCode string    `json:"channel_code"`
	Description string    `json:"description,omitempty"`
	Type        string    `json:"type,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Server is the fake Xendit gateway. All state is in memory and guarded by a
// single mutex; webhooks are delivered without holding it.
type Server struct {
	mu         sync.Mutex
	cfg        Config
	httpClient *http.Client
	handler    http.Handler

	sessions     map[string]Session // payment_session_id -> session
	sessionOrder []string
	payouts      map[string]Payout // payout id -> payout
	payoutOrder  []string

	sessionIdem map[string]string // idempotency key -> payment_session_id
	payoutIdem  map[string]string // idempotency key -> payout id
	payoutSeq   int

	payoutCalls int

	checkoutBaseURL   string
	sessionWebhookURL string
	payoutWebhookURL  string
	webhookToken      string

	defaultPayoutStatus string
	defaultRefundStatus string
	// initial* keep the Config values so /__test/reset can restore them.
	initialPayoutStatus string
	initialRefundStatus string

	payoutErrorStatus   int
	payoutErrorCode     string
	payoutErrorMessage  string
	sessionErrorStatus  int
	sessionErrorCode    string
	sessionErrorMessage string
}

// NewServer builds a fake gateway from cfg. The returned Server is safe for
// concurrent use.
func NewServer(cfg Config) *Server {
	if cfg.CheckoutBaseURL == "" {
		cfg.CheckoutBaseURL = defaultCheckoutBaseURL
	}
	cfg.CheckoutBaseURL = strings.TrimSuffix(cfg.CheckoutBaseURL, "/")
	if cfg.DefaultPayoutStatus == "" {
		cfg.DefaultPayoutStatus = defaultPayoutStatus
	}
	if cfg.DefaultRefundStatus == "" {
		cfg.DefaultRefundStatus = defaultRefundStatus
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: defaultHTTPClientTimeout}
	}

	s := &Server{
		cfg:                 cfg,
		httpClient:          cfg.HTTPClient,
		sessions:            make(map[string]Session),
		payouts:             make(map[string]Payout),
		sessionIdem:         make(map[string]string),
		payoutIdem:          make(map[string]string),
		checkoutBaseURL:     cfg.CheckoutBaseURL,
		sessionWebhookURL:   cfg.SessionWebhookURL,
		payoutWebhookURL:    cfg.PayoutWebhookURL,
		webhookToken:        cfg.WebhookToken,
		defaultPayoutStatus: cfg.DefaultPayoutStatus,
		defaultRefundStatus: cfg.DefaultRefundStatus,
		initialPayoutStatus: cfg.DefaultPayoutStatus,
		initialRefundStatus: cfg.DefaultRefundStatus,
		payoutErrorCode:     "SERVER_ERROR",
		payoutErrorMessage:  "injected payout error",
		sessionErrorCode:    errorCodeValidation,
		sessionErrorMessage: "injected session error",
	}
	s.handler = s.routes()
	return s
}

// Handler returns the http.Handler serving the fake gateway.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) routes() http.Handler {
	r := chi.NewRouter()

	r.Get("/health", s.handleHealth)

	r.Post("/v1/sessions", s.requireAuth(s.handleCreateSession))
	r.Get("/v1/sessions/{id}", s.requireAuth(s.handleGetSession))
	r.Post("/v1/sessions/{id}/cancel", s.requireAuth(s.handleCancelSession))

	r.Post("/v2/payouts", s.requireAuth(s.handleCreatePayout))
	r.Get("/v2/payouts/{id}", s.requireAuth(s.handleGetPayout))

	r.Route("/__test", func(r chi.Router) {
		r.Get("/sessions", s.handleListSessions)
		r.Post("/sessions/{key}/complete", s.handleCompleteSession)
		r.Post("/sessions/{key}/expire", s.handleExpireSession)

		r.Get("/payouts", s.handleListPayouts)
		r.Post("/payouts/{key}/succeed", s.handleSucceedPayout)
		r.Post("/payouts/{key}/fail", s.handleFailPayout)
		r.Post("/payouts/{key}/status", s.handleUpdatePayoutStatus)

		r.Post("/config", s.handleConfig)
		r.Post("/reset", s.handleReset)
	})

	return r
}

// requireAuth enforces Authorization: Basic base64(APIKey+":") when an API key
// is configured.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.APIKey != "" && !s.authorized(r) {
			writeError(w, http.StatusUnauthorized, errorCodeValidation, "invalid api key")
			return
		}
		next(w, r)
	}
}

func (s *Server) authorized(r *http.Request) bool {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(s.cfg.APIKey+":"))
	got := r.Header.Get("Authorization")
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "fake-xendit"})
}

// ---------------------------------------------------------------------------
// Payment Sessions API
// ---------------------------------------------------------------------------

type sessionRequest struct {
	ReferenceID      string            `json:"reference_id"`
	SessionType      string            `json:"session_type"`
	Mode             string            `json:"mode"`
	Amount           int64             `json:"amount"`
	Currency         string            `json:"currency"`
	Country          string            `json:"country"`
	ExpiresAt        string            `json:"expires_at"`
	Customer         *Customer         `json:"customer"`
	MerchantMetadata map[string]string `json:"merchant_metadata"`
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	status, code, message := s.sessionErrorStatus, s.sessionErrorCode, s.sessionErrorMessage
	s.mu.Unlock()
	if status != 0 {
		writeError(w, status, code, message)
		return
	}

	var req sessionRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}
	switch {
	case strings.TrimSpace(req.ReferenceID) == "":
		writeError(w, http.StatusBadRequest, errorCodeValidation, "reference_id is required")
		return
	case req.Amount <= 0:
		writeError(w, http.StatusBadRequest, errorCodeValidation, "amount must be greater than zero")
		return
	case strings.TrimSpace(req.Currency) == "":
		writeError(w, http.StatusBadRequest, errorCodeValidation, "currency is required")
		return
	}

	idem := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))

	s.mu.Lock()
	if idem != "" {
		if id, ok := s.sessionIdem[idem]; ok {
			if sess, ok := s.sessions[id]; ok {
				s.mu.Unlock()
				writeJSON(w, http.StatusOK, sess)
				return
			}
		}
	}
	sess := s.newSessionLocked(req)
	s.storeSessionLocked(sess)
	if idem != "" {
		s.sessionIdem[idem] = sess.PaymentSessionID
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) newSessionLocked(req sessionRequest) Session {
	id := paymentSessionIDPrefix + req.ReferenceID
	return Session{
		PaymentSessionID: id,
		ReferenceID:      req.ReferenceID,
		Status:           sessionStatusActive,
		CheckoutURL:      s.checkoutBaseURL + "/" + id,
		PaymentLinkURL:   s.checkoutBaseURL + "/" + id,
		ExpiresAt:        req.ExpiresAt,
		Amount:           req.Amount,
		Currency:         req.Currency,
		SessionType:      req.SessionType,
		Mode:             req.Mode,
		Country:          req.Country,
		Customer:         req.Customer,
		MerchantMetadata: req.MerchantMetadata,
	}
}

// storeSessionLocked inserts or replaces a session, keeping creation order
// free of duplicates.
func (s *Server) storeSessionLocked(sess Session) {
	if _, exists := s.sessions[sess.PaymentSessionID]; !exists {
		s.sessionOrder = append(s.sessionOrder, sess.PaymentSessionID)
	}
	s.sessions[sess.PaymentSessionID] = sess
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sess, ok := s.findSessionLocked(chi.URLParam(r, "id"))
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errorCodeSessionNotFound, "payment session not found")
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleCancelSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sess, ok := s.findSessionLocked(chi.URLParam(r, "id"))
	if ok {
		sess.Status = sessionStatusExpired
		s.storeSessionLocked(sess)
	}
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errorCodeSessionNotFound, "payment session not found")
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

// findSessionLocked resolves a session by payment_session_id first, then by
// reference_id. The caller must hold s.mu.
func (s *Server) findSessionLocked(key string) (Session, bool) {
	if sess, ok := s.sessions[key]; ok {
		return sess, true
	}
	for _, id := range s.sessionOrder {
		sess := s.sessions[id]
		if sess.ReferenceID == key {
			return sess, true
		}
	}
	return Session{}, false
}

// ---------------------------------------------------------------------------
// Payouts API
// ---------------------------------------------------------------------------

type payoutRequest struct {
	ReferenceID       string                  `json:"reference_id"`
	Currency          string                  `json:"currency"`
	ChannelCode       string                  `json:"channel_code"`
	ChannelProperties payoutChannelProperties `json:"channel_properties"`
	Amount            int64                   `json:"amount"`
	Description       string                  `json:"description"`
	Type              string                  `json:"type"`
}

type payoutChannelProperties struct {
	AccountHolderName string `json:"account_holder_name"`
	AccountNumber     string `json:"account_number"`
}

func (s *Server) handleCreatePayout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.payoutCalls++
	status, code, message := s.payoutErrorStatus, s.payoutErrorCode, s.payoutErrorMessage
	s.mu.Unlock()
	if status != 0 {
		writeError(w, status, code, message)
		return
	}

	var req payoutRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}
	switch {
	case strings.TrimSpace(req.ReferenceID) == "":
		writeError(w, http.StatusBadRequest, errorCodeValidation, "reference_id is required")
		return
	case req.Amount <= 0:
		writeError(w, http.StatusBadRequest, errorCodeValidation, "amount must be greater than zero")
		return
	case strings.TrimSpace(req.ChannelCode) == "":
		writeError(w, http.StatusBadRequest, errorCodeValidation, "channel_code is required")
		return
	}

	idem := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))

	s.mu.Lock()
	if idem != "" {
		if id, ok := s.payoutIdem[idem]; ok {
			if payout, ok := s.payouts[id]; ok {
				s.mu.Unlock()
				writeJSON(w, http.StatusOK, payout)
				return
			}
		}
	}
	payout := s.newPayoutLocked(req, idem)
	s.payouts[payout.ID] = payout
	s.payoutOrder = append(s.payoutOrder, payout.ID)
	if idem != "" {
		s.payoutIdem[idem] = payout.ID
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, payout)
}

func (s *Server) newPayoutLocked(req payoutRequest, idem string) Payout {
	status := s.defaultPayoutStatus
	if strings.HasPrefix(idem, "refund-") ||
		strings.Contains(strings.ToLower(req.Description), "refund") {
		status = s.defaultRefundStatus
	}
	return Payout{
		ID:          s.uniquePayoutIDLocked(payoutIDPrefix + req.ReferenceID),
		ReferenceID: req.ReferenceID,
		Status:      status,
		// Payouts never start failed.
		FailureCode: "",
		Amount:      req.Amount,
		Currency:    req.Currency,
		ChannelCode: req.ChannelCode,
		Description: req.Description,
		Type:        req.Type,
		CreatedAt:   time.Now().UTC(),
	}
}

// uniquePayoutIDLocked returns base when free, otherwise base-<seq> with a
// monotonically increasing seq so a retried reference_id still gets a distinct
// payout id.
func (s *Server) uniquePayoutIDLocked(base string) string {
	if _, taken := s.payouts[base]; !taken {
		return base
	}
	for {
		s.payoutSeq++
		candidate := fmt.Sprintf("%s-%d", base, s.payoutSeq)
		if _, taken := s.payouts[candidate]; !taken {
			return candidate
		}
	}
}

func (s *Server) handleGetPayout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	payout, ok := s.payouts[chi.URLParam(r, "id")]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errorCodePayoutNotFound, "payout not found")
		return
	}
	writeJSON(w, http.StatusOK, payout)
}

// findLatestPayoutLocked resolves the most recently created payout matching
// key as an id, a reference_id, or a description substring. The caller must
// hold s.mu.
func (s *Server) findLatestPayoutLocked(key string) (Payout, bool) {
	if payout, ok := s.payouts[key]; ok {
		return payout, true
	}
	for i := len(s.payoutOrder) - 1; i >= 0; i-- {
		payout := s.payouts[s.payoutOrder[i]]
		if payout.ReferenceID == key || (key != "" && strings.Contains(payout.Description, key)) {
			return payout, true
		}
	}
	return Payout{}, false
}

// ---------------------------------------------------------------------------
// Test control API
// ---------------------------------------------------------------------------

func (s *Server) handleCompleteSession(w http.ResponseWriter, r *http.Request) {
	s.handleSessionOutcome(w, r, "complete")
}

func (s *Server) handleExpireSession(w http.ResponseWriter, r *http.Request) {
	s.handleSessionOutcome(w, r, "expire")
}

func (s *Server) handleSessionOutcome(w http.ResponseWriter, r *http.Request, outcome string) {
	sess, webhookStatus, err := s.triggerSessionWebhook(r.Context(), chi.URLParam(r, "key"), outcome)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, errorCodeSessionNotFound, "payment session not found")
		return
	case errors.Is(err, ErrInvalidOutcome):
		writeError(w, http.StatusBadRequest, errorCodeValidation, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, errorCodeWebhookUndeliver, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":        sess,
		"webhook_status": webhookStatus,
	})
}

func (s *Server) handleSucceedPayout(w http.ResponseWriter, r *http.Request) {
	s.handlePayoutOutcome(w, r, payoutStatusSucceeded, "")
}

func (s *Server) handleFailPayout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status      string `json:"status"`
		FailureCode string `json:"failure_code"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}
	status := strings.ToUpper(strings.TrimSpace(body.Status))
	if status == "" {
		status = payoutStatusFailed
	}
	failureCode := strings.TrimSpace(body.FailureCode)
	if failureCode == "" && status == payoutStatusFailed {
		failureCode = defaultPayoutFailureCode
	}
	s.handlePayoutOutcome(w, r, status, failureCode)
}

func (s *Server) handlePayoutOutcome(w http.ResponseWriter, r *http.Request, status, failureCode string) {
	payout, webhookStatus, err := s.triggerPayoutWebhook(
		r.Context(), chi.URLParam(r, "key"), status, failureCode,
	)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, errorCodePayoutNotFound, "payout not found")
		return
	case errors.Is(err, ErrInvalidStatus):
		writeError(w, http.StatusBadRequest, errorCodeValidation, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, errorCodeWebhookUndeliver, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"payout":         payout,
		"webhook_status": webhookStatus,
	})
}

// handleUpdatePayoutStatus changes a payout's status in memory without sending
// a webhook, so a test can exercise the dispatcher's reconciliation poll.
func (s *Server) handleUpdatePayoutStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status      string `json:"status"`
		FailureCode string `json:"failure_code"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}
	status := strings.ToUpper(strings.TrimSpace(body.Status))
	if status == "" {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "status is required")
		return
	}

	key := chi.URLParam(r, "key")
	s.mu.Lock()
	payout, ok := s.findLatestPayoutLocked(key)
	if ok {
		payout.Status = status
		payout.FailureCode = body.FailureCode
		s.payouts[payout.ID] = payout
	}
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errorCodePayoutNotFound, "payout not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"payout": payout})
}

func (s *Server) handleListSessions(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	sessions := make([]Session, 0, len(s.sessionOrder))
	for _, id := range s.sessionOrder {
		sessions = append(sessions, s.sessions[id])
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleListPayouts(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	payouts := make([]Payout, 0, len(s.payoutOrder))
	for _, id := range s.payoutOrder {
		payouts = append(payouts, s.payouts[id])
	}
	calls := s.payoutCalls
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"payouts": payouts, "payout_calls": calls})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		DefaultPayoutStatus *string `json:"default_payout_status"`
		DefaultRefundStatus *string `json:"default_refund_status"`
		PayoutErrorStatus   *int    `json:"payout_error_status"`
		PayoutErrorCode     *string `json:"payout_error_code"`
		PayoutErrorMessage  *string `json:"payout_error_message"`
		SessionErrorStatus  *int    `json:"session_error_status"`
		SessionErrorCode    *string `json:"session_error_code"`
		SessionErrorMessage *string `json:"session_error_message"`
	}
	if err := decodeOptionalJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}

	s.mu.Lock()
	if patch.DefaultPayoutStatus != nil {
		s.defaultPayoutStatus = *patch.DefaultPayoutStatus
	}
	if patch.DefaultRefundStatus != nil {
		s.defaultRefundStatus = *patch.DefaultRefundStatus
	}
	if patch.PayoutErrorStatus != nil {
		s.payoutErrorStatus = *patch.PayoutErrorStatus
	}
	if patch.PayoutErrorCode != nil {
		s.payoutErrorCode = *patch.PayoutErrorCode
	}
	if patch.PayoutErrorMessage != nil {
		s.payoutErrorMessage = *patch.PayoutErrorMessage
	}
	if patch.SessionErrorStatus != nil {
		s.sessionErrorStatus = *patch.SessionErrorStatus
	}
	if patch.SessionErrorCode != nil {
		s.sessionErrorCode = *patch.SessionErrorCode
	}
	if patch.SessionErrorMessage != nil {
		s.sessionErrorMessage = *patch.SessionErrorMessage
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClearStore bool `json:"clear_store"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeValidation, "invalid request body")
		return
	}

	s.mu.Lock()
	s.payoutErrorStatus = 0
	s.payoutErrorCode = "SERVER_ERROR"
	s.payoutErrorMessage = "injected payout error"
	s.sessionErrorStatus = 0
	s.sessionErrorCode = errorCodeValidation
	s.sessionErrorMessage = "injected session error"
	s.defaultPayoutStatus = s.initialPayoutStatus
	s.defaultRefundStatus = s.initialRefundStatus
	if body.ClearStore {
		s.sessions = make(map[string]Session)
		s.sessionOrder = nil
		s.payouts = make(map[string]Payout)
		s.payoutOrder = nil
		s.sessionIdem = make(map[string]string)
		s.payoutIdem = make(map[string]string)
		s.payoutSeq = 0
		s.payoutCalls = 0
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---------------------------------------------------------------------------
// Exported helpers for in-process integration tests
// ---------------------------------------------------------------------------

// SetWebhookURLs repoints both webhook destinations.
func (s *Server) SetWebhookURLs(sessionURL, payoutURL string) {
	s.mu.Lock()
	s.sessionWebhookURL = sessionURL
	s.payoutWebhookURL = payoutURL
	s.mu.Unlock()
}

// SetDefaultPayoutStatus changes the status a new non-refund payout starts in.
func (s *Server) SetDefaultPayoutStatus(status string) {
	s.mu.Lock()
	s.defaultPayoutStatus = status
	s.mu.Unlock()
}

// SetDefaultRefundStatus changes the status a new refund payout starts in.
func (s *Server) SetDefaultRefundStatus(status string) {
	s.mu.Lock()
	s.defaultRefundStatus = status
	s.mu.Unlock()
}

// SetPayoutError makes POST /v2/payouts fail with httpStatus. A zero status
// clears the injection.
func (s *Server) SetPayoutError(httpStatus int, errorCode, message string) {
	s.mu.Lock()
	s.payoutErrorStatus = httpStatus
	if errorCode != "" {
		s.payoutErrorCode = errorCode
	}
	if message != "" {
		s.payoutErrorMessage = message
	}
	s.mu.Unlock()
}

// SetSessionError makes POST /v1/sessions fail with httpStatus. A zero status
// clears the injection.
func (s *Server) SetSessionError(httpStatus int, errorCode, message string) {
	s.mu.Lock()
	s.sessionErrorStatus = httpStatus
	if errorCode != "" {
		s.sessionErrorCode = errorCode
	}
	if message != "" {
		s.sessionErrorMessage = message
	}
	s.mu.Unlock()
}

// SetPayoutStatus updates a payout in memory without delivering a webhook. An
// empty key updates every payout that has not reached a terminal status. It
// reports whether anything matched.
func (s *Server) SetPayoutStatus(key, status, failureCode string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if key == "" {
		updated := false
		for _, id := range s.payoutOrder {
			payout := s.payouts[id]
			if isTerminalPayoutStatus(payout.Status) {
				continue
			}
			payout.Status = status
			payout.FailureCode = failureCode
			s.payouts[id] = payout
			updated = true
		}
		return updated
	}

	payout, ok := s.findLatestPayoutLocked(key)
	if !ok {
		return false
	}
	payout.Status = status
	payout.FailureCode = failureCode
	s.payouts[payout.ID] = payout
	return true
}

// PayoutCalls reports how many times POST /v2/payouts was called, including
// failed attempts.
func (s *Server) PayoutCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.payoutCalls
}

// TriggerSessionWebhook moves a session to COMPLETED ("complete") or EXPIRED
// ("expire") and delivers the matching event. It returns the receiver's HTTP
// status.
func (s *Server) TriggerSessionWebhook(ctx context.Context, key, outcome string) (int, error) {
	_, webhookStatus, err := s.triggerSessionWebhook(ctx, key, outcome)
	return webhookStatus, err
}

// TriggerPayoutWebhook updates a payout and delivers the matching event. It
// returns the receiver's HTTP status.
func (s *Server) TriggerPayoutWebhook(ctx context.Context, key, status, failureCode string) (int, error) {
	_, webhookStatus, err := s.triggerPayoutWebhook(ctx, key, status, failureCode)
	return webhookStatus, err
}

// ---------------------------------------------------------------------------
// Internals
// ---------------------------------------------------------------------------

func (s *Server) triggerSessionWebhook(ctx context.Context, key, outcome string) (Session, int, error) {
	var (
		event  string
		status string
	)
	switch outcome {
	case "complete":
		event, status = paymentSessionCompleted, sessionStatusCompleted
	case "expire":
		event, status = paymentSessionExpired, sessionStatusExpired
	default:
		return Session{}, 0, fmt.Errorf("%w: %q", ErrInvalidOutcome, outcome)
	}

	s.mu.Lock()
	sess, ok := s.findSessionLocked(key)
	if !ok {
		s.mu.Unlock()
		return Session{}, 0, fmt.Errorf("%w: session %q", ErrNotFound, key)
	}
	sess.Status = status
	s.storeSessionLocked(sess)
	webhookURL, token := s.sessionWebhookURL, s.webhookToken
	s.mu.Unlock()

	payload := map[string]any{
		"event": event,
		"data": map[string]string{
			"reference_id":       sess.ReferenceID,
			"payment_session_id": sess.PaymentSessionID,
			"id":                 sess.PaymentSessionID,
			"status":             status,
		},
	}
	webhookStatus, err := s.deliver(ctx, webhookURL, token, payload)
	return sess, webhookStatus, err
}

func (s *Server) triggerPayoutWebhook(
	ctx context.Context,
	key, status, failureCode string,
) (Payout, int, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status == "" {
		return Payout{}, 0, ErrInvalidStatus
	}
	if status == payoutStatusSucceeded {
		// A success never carries a failure reason.
		failureCode = ""
	}

	s.mu.Lock()
	payout, ok := s.findLatestPayoutLocked(key)
	if !ok {
		s.mu.Unlock()
		return Payout{}, 0, fmt.Errorf("%w: payout %q", ErrNotFound, key)
	}
	payout.Status = status
	payout.FailureCode = failureCode
	s.payouts[payout.ID] = payout
	webhookURL, token := s.payoutWebhookURL, s.webhookToken
	s.mu.Unlock()

	payload := map[string]any{
		"event": payoutEventForStatus(status),
		"data": map[string]string{
			"id":           payout.ID,
			"payout_id":    payout.ID,
			"reference_id": payout.ReferenceID,
			"status":       status,
			"failure_code": failureCode,
		},
	}
	webhookStatus, err := s.deliver(ctx, webhookURL, token, payload)
	return payout, webhookStatus, err
}

// payoutEventForStatus maps a Xendit payout status onto the callback event
// name. REVERSED and newer v3 statuses use the v3_payout.<status> shape.
func payoutEventForStatus(status string) string {
	switch status {
	case payoutStatusSucceeded:
		return payoutSucceededEvent
	case payoutStatusFailed:
		return payoutFailedEvent
	default:
		return payoutV3EventPrefix + strings.ToLower(status)
	}
}

// deliver posts payload as JSON to url with the callback token header.
func (s *Server) deliver(ctx context.Context, url, token string, payload any) (int, error) {
	if url == "" {
		return 0, ErrNoWebhookURL
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("fakexendit: encode webhook payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("fakexendit: new webhook request: %w", err)
	}
	req.Header.Set("Content-Type", contentTypeJSON)
	req.Header.Set("Accept", contentTypeJSON)
	if token != "" {
		req.Header.Set(headerCallbackToken, token)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("fakexendit: deliver webhook: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))

	return resp.StatusCode, nil
}

func isTerminalPayoutStatus(status string) bool {
	switch strings.ToUpper(status) {
	case payoutStatusSucceeded, payoutStatusFailed, "REVERSED", "CANCELLED", "EXPIRED", "REJECTED":
		return true
	default:
		// PENDING, ACCEPTED, ROUTING, REQUESTED, READY, LOCKED, ... are open.
		return false
	}
}

// decodeOptionalJSON decodes an optionally empty JSON body.
func decodeOptionalJSON(r *http.Request, out any) error {
	if r.Body == nil {
		return nil
	}
	if err := json.NewDecoder(r.Body).Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, errorCode, message string) {
	writeJSON(w, status, map[string]string{
		"error_code": errorCode,
		"message":    message,
	})
}
