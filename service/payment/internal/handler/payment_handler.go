package handler

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	"github.com/unedtamps/ticketbus/service/payment/internal/application"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// PaymentHandler handles HTTP requests for the payment service.
type PaymentHandler struct {
	svc           *application.PaymentService
	internalKey   string
	callbackToken string
}

// NewPaymentHandler creates a new PaymentHandler.
func NewPaymentHandler(
	svc *application.PaymentService,
	internalKey string,
	callbackToken string,
) *PaymentHandler {
	return &PaymentHandler{
		svc:           svc,
		internalKey:   internalKey,
		callbackToken: callbackToken,
	}
}

// requireInternalKey protects internal (service-to-service) routes.
func (h *PaymentHandler) requireInternalKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare(
			[]byte(r.Header.Get("X-Internal-Key")),
			[]byte(h.internalKey),
		) != 1 {
			sharedhttp.Unauthorized(w, "invalid internal key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// InitiateTxnForBooking handles POST /api/payments/internal (ticketing → payment).
func (h *PaymentHandler) InitiateTxnForBooking(w http.ResponseWriter, r *http.Request) {
	var req InternalCreateRequest
	if err := sharedhttp.DecodeJSON(r, &req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if req.BookingID == "" || req.UserID == "" || req.EventID == "" || req.AmountRupiah <= 0 {
		sharedhttp.BadRequest(w, "booking_id, event_id, user_id and amount_rupiah are required")
		return
	}

	txn, created, err := h.svc.InitiateTxnForBooking(
		r.Context(),
		req.BookingID,
		req.EventID,
		req.UserID,
		req.Email,
		req.AmountRupiah,
		req.ExpiresAt,
	)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to create transaction")
		return
	}
	resp := InternalCreateResponse{
		TransactionID: txn.ID,
		BookingID:     txn.BookingID,
		Created:       created,
	}
	if created {
		sharedhttp.Created(w, resp)
		return
	}
	// 200 = idempotent success: the booking already had a transaction. The
	// caller (ticketing's REST dispatcher) treats any 2xx as delivered.
	sharedhttp.OK(w, resp)
}

// ProcessPayment handles POST /api/payments/booking/{booking_id}.
func (h *PaymentHandler) ProcessPayment(w http.ResponseWriter, r *http.Request) {
	bookingID := chi.URLParam(r, "booking_id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	if userID == "" {
		sharedhttp.Unauthorized(w, "authentication required")
		return
	}

	txn, result, err := h.svc.ProcessPayment(r.Context(), bookingID, userID)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrTransactionNotFound):
			sharedhttp.NotFound(w, "transaction not found")
		case errors.Is(err, domain.ErrAlreadyProcessed):
			sharedhttp.Error(w, http.StatusConflict, "payment already initiated")
		case errors.Is(err, domain.ErrTransactionExpired):
			sharedhttp.Error(w, http.StatusConflict, "booking has expired")
		case errors.Is(err, domain.ErrGatewayUnavailable):
			fmt.Println(err)
			sharedhttp.Error(
				w,
				http.StatusBadGateway,
				"payment provider unavailable, please try again",
			)
		default:
			fmt.Println(err)
			sharedhttp.InternalServerError(w, "failed to initiate payment")
		}
		return
	}

	sharedhttp.OK(w, ProcessPaymentResponse{
		TransactionID:    txn.ID,
		PaymentSessionID: result.ProviderRef,
		PaymentLinkURL:   result.PaymentLinkURL,
		AmountRupiah:     txn.AmountRupiah,
		Currency:         txn.Currency,
		Status:           txn.Status,
		ExpiresAt:        formatTime(txn.ExpiresAt),
	})
}

// GetPaymentStatus handles GET /api/payments/booking/{booking_id}.
// Only the booking's owner may read it — the response carries the live
// checkout link, which must not be handed to another customer.
func (h *PaymentHandler) GetPaymentStatus(w http.ResponseWriter, r *http.Request) {
	bookingID := chi.URLParam(r, "booking_id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	txn, err := h.svc.GetPaymentStatus(r.Context(), bookingID)
	if err != nil || txn.UserID != userID {
		sharedhttp.NotFound(w, "transaction not found")
		return
	}
	sharedhttp.OK(w, PaymentStatusResponse{
		TransactionID:  txn.ID,
		Status:         txn.Status,
		PaymentLinkURL: txn.PaymentLinkURL,
		AmountRupiah:   txn.AmountRupiah,
		Currency:       txn.Currency,
	})
}

// MockSessionWebhook handles POST /api/payments/booking/mock/{booking_id}/{status}.
// Dev-only: simulates the gateway webhook for a booking without waiting for the
// real provider. status must be "success" or "expired". Blocked externally at
// the gateway (traefik), reachable only on the service port directly.
func (h *PaymentHandler) MockSessionWebhook(w http.ResponseWriter, r *http.Request) {
	bookingID := chi.URLParam(r, "booking_id")
	status := chi.URLParam(r, "status")

	var event, sessionStatus string
	switch status {
	case "success":
		event = "payment_session.completed"
		sessionStatus = "COMPLETED"
	case "expired":
		event = "payment_session.expired"
		sessionStatus = "EXPIRED"
	default:
		sharedhttp.BadRequest(w, "status must be 'success' or 'expired'")
		return
	}

	txn, err := h.svc.GetPaymentStatus(r.Context(), bookingID)
	if err != nil {
		sharedhttp.NotFound(w, "transaction not found")
		return
	}

	payload, _ := json.Marshal(map[string]interface{}{
		"event": event,
		"data": map[string]string{
			"reference_id":       bookingID,
			"payment_session_id": txn.ProviderRef,
			"status":             sessionStatus,
		},
	})
	if err := h.svc.HandleSessionWebhook(r.Context(), payload); err != nil {
		if errors.Is(err, domain.ErrNoRows) {
			sharedhttp.NotFound(w, "transaction not found")
			return
		}
		sharedhttp.BadRequest(w, "mock webhook failed")
		return
	}

	sharedhttp.OK(w, map[string]string{"status": "received"})
}

// MockPayoutWebhook handles POST /api/payments/payout/mock/{event_id}/{status}.
// Dev-only: simulates the gateway confirming (or failing) the event's latest
// payout attempt without knowing the gateway reference. status must be
// "success" or "failed". Blocked externally at the gateway (traefik), reachable
// only on the service port directly. An attempt that has not been dispatched
// yet answers 404 so callers poll.
func (h *PaymentHandler) MockPayoutWebhook(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "event_id")
	outcome := chi.URLParam(r, "status")
	switch outcome {
	case "success", "failed":
	default:
		sharedhttp.BadRequest(w, "status must be 'success' or 'failed'")
		return
	}

	if err := h.svc.MockPayoutWebhookConfirmation(r.Context(), eventID, outcome); err != nil {
		if errors.Is(err, domain.ErrNoRows) || errors.Is(err, domain.ErrPayoutNotDispatched) {
			sharedhttp.NotFound(w, "payout attempt not dispatched yet")
			return
		}
		sharedhttp.InternalServerError(w, "mock payout webhook failed")
		return
	}

	sharedhttp.OK(w, map[string]string{"status": "received"})
}

// GetStatus handles GET /payments/:id/status.
// Owner-scoped like GetTransaction: amounts and refund state are not for
// other customers to read.
func (h *PaymentHandler) GetStatus(w http.ResponseWriter, r *http.Request) {
	txnID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	txn, err := h.svc.GetTransaction(r.Context(), txnID)
	if err != nil || txn.UserID != userID {
		sharedhttp.NotFound(w, "transaction not found")
		return
	}
	sharedhttp.OK(w, TransactionResponse{
		ID: txn.ID, BookingID: txn.BookingID, EventID: txn.EventID, AmountRupiah: txn.AmountRupiah,
		Currency: txn.Currency, Status: txn.Status, RefundStatus: txn.RefundStatus,
		CreatedAt: txn.CreatedAt.Format("2006-01-02T15:04:05Z"),
	})
}

// GetTransaction handles GET /payments/{txn_id}. Returns the full transaction
// details (including the stored payment link) for the payment page. Only the
// transaction owner may read it.
func (h *PaymentHandler) GetTransaction(w http.ResponseWriter, r *http.Request) {
	txnID := chi.URLParam(r, "txn_id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	txn, err := h.svc.GetTransaction(r.Context(), txnID)
	if err != nil || txn.UserID != userID {
		sharedhttp.NotFound(w, "transaction not found")
		return
	}
	sharedhttp.OK(w, TransactionResponse{
		ID: txn.ID, BookingID: txn.BookingID, EventID: txn.EventID, AmountRupiah: txn.AmountRupiah,
		Currency: txn.Currency, Status: txn.Status, RefundStatus: txn.RefundStatus,
		PaymentLinkURL: txn.PaymentLinkURL,
		ExpiresAt:      formatTime(txn.ExpiresAt),
		CreatedAt:      txn.CreatedAt.Format("2006-01-02T15:04:05Z"),
	})
}

// Webhook handles POST /api/payments/webhook (called by payment providers).
// The delivery is verified via the shared x-callback-token and applied to the
// transaction directly; when the transaction does not exist a non-2xx is
// returned so the gateway retries.
func (h *PaymentHandler) Webhook(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare(
		[]byte(r.Header.Get("x-callback-token")),
		[]byte(h.callbackToken),
	) != 1 {
		sharedhttp.Unauthorized(w, "invalid callback token")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		sharedhttp.BadRequest(w, "failed to read body")
		return
	}
	if err := h.svc.HandleSessionWebhook(r.Context(), body); err != nil {
		switch {
		case errors.Is(err, domain.ErrNoRows):
			sharedhttp.NotFound(w, "transaction not found")
		case errors.Is(err, domain.ErrInvalidWebhook):
			sharedhttp.BadRequest(w, "invalid webhook payload")
		default:
			// Our own failure — e.g. the transaction+outbox write did not
			// land. 500 makes the provider redeliver; a 400 here would end
			// the retries and a completed payment would never reach
			// ticketing.
			sharedhttp.InternalServerError(w, "failed to process webhook")
		}
		return
	}

	sharedhttp.OK(w, map[string]string{"status": "received"})
}

// PayoutWebhook handles POST /api/payments/webhook/payout (gateway payout
// callbacks), verified with the same shared x-callback-token. Unparseable or
// non-actionable deliveries are acknowledged — the dispatcher's reconciliation
// poll covers lost confirmations; only transient failures (DB) return a
// non-2xx so the gateway retries.
func (h *PaymentHandler) PayoutWebhook(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare(
		[]byte(r.Header.Get("x-callback-token")),
		[]byte(h.callbackToken),
	) != 1 {
		sharedhttp.Unauthorized(w, "invalid callback token")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		sharedhttp.BadRequest(w, "failed to read body")
		return
	}
	if err := h.svc.HandlePayoutWebhook(r.Context(), body); err != nil {
		sharedhttp.InternalServerError(w, "failed to apply payout webhook")
		return
	}

	sharedhttp.OK(w, map[string]string{"status": "received"})
}

// ListTransactions handles GET /payments.
func (h *PaymentHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())
	if userID == "" {
		sharedhttp.Unauthorized(w, "authentication required")
		return
	}
	txns, err := h.svc.ListMyTransactions(r.Context(), userID)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list transactions")
		return
	}
	resp := make([]TransactionResponse, 0, len(txns))
	for _, t := range txns {
		resp = append(resp, TransactionResponse{
			ID: t.ID, BookingID: t.BookingID, EventID: t.EventID, AmountRupiah: t.AmountRupiah,
			Currency: t.Currency, Status: t.Status, RefundStatus: t.RefundStatus,
			CreatedAt: t.CreatedAt.Format("2006-01-02T15:04:05Z"),
		})
	}
	sharedhttp.OK(w, resp)
}

func formatTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02T15:04:05Z07:00")
}

// GetRefundAccount handles GET /api/refund-account. Returns the caller's
// registered refund destination, or null when none was set yet.
func (h *PaymentHandler) GetRefundAccount(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())
	if userID == "" {
		sharedhttp.Unauthorized(w, "authentication required")
		return
	}
	dest, err := h.svc.RefundAccount(r.Context(), userID)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to load refund account")
		return
	}
	if dest == nil {
		sharedhttp.OK(w, map[string]any{"refund_account": nil})
		return
	}
	sharedhttp.OK(w, map[string]any{"refund_account": RefundAccountResponse{
		ChannelCode:       dest.ChannelCode,
		AccountNumber:     dest.AccountNumber,
		AccountHolderName: dest.AccountHolderName,
	}})
}

// SaveRefundAccount handles PUT /api/refund-account. Registers or replaces
// the caller's refund destination — the payout target for refunds, since VA
// and retail-outlet payments cannot refund to their source.
func (h *PaymentHandler) SaveRefundAccount(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())
	if userID == "" {
		sharedhttp.Unauthorized(w, "authentication required")
		return
	}
	var req RefundAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.svc.SaveRefundAccount(r.Context(), userID,
		req.ChannelCode, req.AccountNumber, req.AccountHolderName); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	sharedhttp.OK(w, map[string]string{"status": "saved"})
}

// ListMyRefunds handles GET /api/refunds (customer only). This is the buyer's
// only view of refund state: payment owns the ledger, so there is no mirrored
// copy in ticketing to drift.
func (h *PaymentHandler) ListMyRefunds(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())
	if userID == "" {
		sharedhttp.Unauthorized(w, "authentication required")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	refunds, err := h.svc.ListMyRefunds(r.Context(), userID, limit, offset)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list refunds")
		return
	}
	out := make([]CustomerRefundResponse, 0, len(refunds))
	for _, refund := range refunds {
		out = append(out, CustomerRefundResponse{
			ID:            refund.ID,
			BookingID:     refund.BookingID,
			EventID:       refund.EventID,
			AmountRupiah:  refund.AmountRupiah,
			Currency:      refund.Currency,
			Status:        refund.Status,
			FailureReason: refund.FailureReason,
			ChannelCode:   refund.ChannelCode,
			AccountNumber: refund.AccountNumber,
			HasAccount:    refund.HasAccount,
			CreatedAt:     refund.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
			ProcessedAt:   formatTime(refund.ProcessedAt),
		})
	}
	sharedhttp.OK(w, out)
}

// ListRefunds handles GET /api/admin/refunds (admin only).
func (h *PaymentHandler) ListRefunds(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 {
		limit = 50
	}
	refunds, err := h.svc.ListRefunds(r.Context(), status, limit, offset)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list refunds")
		return
	}
	out := make([]RefundAdminResponse, 0, len(refunds))
	for _, refund := range refunds {
		out = append(out, RefundAdminResponse{
			ID:             refund.ID,
			BookingID:      refund.BookingID,
			EventID:        refund.EventID,
			CustomerEmail:  refund.CustomerEmail,
			AmountRupiah:   refund.AmountRupiah,
			Currency:       refund.Currency,
			Status:         refund.Status,
			Reason:         refund.Reason,
			ProviderRef:    refund.ProviderRef,
			FailureReason:  refund.FailureReason,
			HasDestination: refund.HasDestination,
			CreatedAt:      refund.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
			ProcessedAt:    formatTime(refund.ProcessedAt),
		})
	}
	sharedhttp.OK(w, out)
}

// RetryRefund handles POST /api/admin/refunds/{id}/retry (admin only). It
// re-queues a failed or stuck refund so the executor pays it out again.
func (h *PaymentHandler) RetryRefund(w http.ResponseWriter, r *http.Request) {
	refundID := chi.URLParam(r, "id")
	if err := h.svc.RetryRefund(r.Context(), refundID); err != nil {
		if errors.Is(err, domain.ErrRefundInFlight) {
			sharedhttp.Conflict(w, err.Error())
			return
		}
		sharedhttp.BadRequest(w, "refund is not retryable")
		return
	}
	sharedhttp.OK(w, map[string]string{"status": "queued"})
}
