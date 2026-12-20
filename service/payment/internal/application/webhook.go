package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/unedtamps/ticketbus/service/payment/internal/disbursement"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// sessionWebhookPayload is the Xendit payment session webhook envelope.
// Real Xendit payloads carry the session id in data.payment_session_id;
// documented examples use data.id — both are parsed defensively.
type sessionWebhookPayload struct {
	Event string `json:"event"`
	Data  struct {
		ReferenceID      string `json:"reference_id"`
		PaymentSessionID string `json:"payment_session_id"`
		ID               string `json:"id"`
		Status           string `json:"status"`
	} `json:"data"`
}

// sessionID returns the payment session id, preferring the real payload field
// (data.payment_session_id) over the documented variant (data.id).
func (p *sessionWebhookPayload) sessionID() string {
	if p.Data.PaymentSessionID != "" {
		return p.Data.PaymentSessionID
	}
	return p.Data.ID
}

// HandleSessionWebhook applies a verified gateway webhook directly to the
// transaction row. Terminal transitions are guarded by TransitionIfActive,
// so duplicates and concurrent deliveries are idempotent. When the
// transaction does not exist yet the caller returns a non-2xx so the gateway
// retries.
func (s *PaymentService) HandleSessionWebhook(
	ctx context.Context,
	payload []byte,
) error {
	var event sessionWebhookPayload
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("%w: %v", domain.ErrInvalidWebhook, err)
	}
	if event.Data.ReferenceID == "" {
		return fmt.Errorf("%w: missing reference_id", domain.ErrInvalidWebhook)
	}
	// Gateway test payloads (and sessions created outside our flow) carry a
	// reference_id that is not one of our booking UUIDs. Postgres answers a
	// non-UUID input with a syntax error — not ErrNoRows — so validate before
	// querying and acknowledge: no retry can ever make this match a booking.
	if _, err := uuid.Parse(event.Data.ReferenceID); err != nil {
		s.logger.Warn("session webhook with non-booking reference, ignoring",
			"reference_id", event.Data.ReferenceID,
			"event", event.Event,
		)
		return nil
	}

	txn, err := s.txnRepo.FindByBookingID(ctx, event.Data.ReferenceID)
	if err != nil {
		return err
	}

	// The session referenced by the webhook must be the one stored on the
	// transaction. A mismatch means the delivery does not belong to this
	// transaction — acknowledge and ignore instead of retrying forever.
	if sid := event.sessionID(); sid != "" && sid != txn.ProviderRef {
		s.logger.Warn(
			"webhook session mismatch, ignoring",
			"txn_id", txn.ID,
			"webhook_session_id", sid,
			"provider_ref", txn.ProviderRef,
		)
		return nil
	}

	switch event.Event {
	case "payment_session.completed":
		// Transition and the payment.completed outbox row commit together: if
		// the row were lost after a standalone transition, ticketing would
		// never learn about the money — the transition never re-fires, and a
		// redelivered webhook is answered as a duplicate.
		applied, err := s.txnRepo.CompleteIfActive(ctx, txn)
		if err != nil {
			return err
		}
		if applied {
			s.logger.Info("payment completed", "txn_id", txn.ID)
			return nil
		}
		// Not active: either a duplicate delivery or the booking was already
		// expired when the money arrived — the latter needs an auto refund.
		if txn.Status == domain.StatusExpired {
			s.requestLatePaymentRefund(ctx, txn)
		}

	case "payment_session.expired":
		// Same atomic pair as the completed path: the transition and its
		// payment.expired outbox row commit together.
		applied, err := s.txnRepo.ExpireIfActive(ctx, txn, domain.GatewayExpiredReason)
		if err != nil {
			return err
		}
		if applied {
			s.logger.Info("payment expired (gateway)", "txn_id", txn.ID)
		}

	default:
		s.logger.Info("ignoring webhook event", "event", event.Event, "txn_id", txn.ID)
	}
	return nil
}

// requestLatePaymentRefund creates a refund request when a payment completed
// after the booking was already expired. Idempotent per transaction.
func (s *PaymentService) requestLatePaymentRefund(ctx context.Context, txn *domain.Transaction) {
	if err := s.createLateRefund(ctx, txn, "late_payment"); err != nil {
		s.logger.Error("failed to create late payment refund", "txn_id", txn.ID, "error", err)
		return
	}
	s.logger.Warn("late payment refunded", "txn_id", txn.ID)
}

// createLateRefund is the single refund path for money captured after the
// booking could no longer be confirmed. It is idempotent per transaction: the
// repository refuses a second refund for the same transaction, which makes the
// "late-payment:" key and the cancel path's "event-cancelled:" key converge on
// one refund instead of two.
func (s *PaymentService) createLateRefund(
	ctx context.Context,
	txn *domain.Transaction,
	reason string,
) error {
	refund := &domain.RefundRequest{
		ID:             uuid.NewString(),
		EventID:        txn.EventID,
		BookingID:      txn.BookingID,
		TransactionID:  txn.ID,
		CustomerEmail:  txn.CustomerEmail,
		AmountRupiah:   int64(txn.AmountRupiah),
		Currency:       txn.Currency,
		Status:         domain.RefundPending,
		Reason:         reason,
		IdempotencyKey: "late-payment:" + txn.ID,
		// ProviderRef stays empty until the executor submits the payout: the
		// payment-session id here made the reconciliation poll treat a
		// never-sent refund as dispatched.
	}
	if err := s.refundRepo.Create(ctx, refund); err != nil {
		if errors.Is(err, domain.ErrRefundBlockedByPayout) {
			s.logger.Warn("late payment refund skipped: organizer payout is pending or paid out",
				"txn_id", txn.ID)
			return nil
		}
		return err
	}
	return nil
}

// payoutWebhookPayload parses a gateway payout callback. Xendit wraps the
// payout object in {event, data}; older rails post it at the top level. The
// identifier is named "id" in some versions and "payout_id" in v3, so both are
// accepted. The decision is made from the payout's status field — not from the
// event name.
type payoutWebhookPayload struct {
	Event string `json:"event"`
	Data  struct {
		ID          string `json:"id"`
		PayoutID    string `json:"payout_id"`
		Status      string `json:"status"`
		ReferenceID string `json:"reference_id"`
		FailureCode string `json:"failure_code"`
	} `json:"data"`
	ID          string `json:"id"`
	PayoutID    string `json:"payout_id"`
	Status      string `json:"status"`
	FailureCode string `json:"failure_code"`
}

// fields resolves the payout identity and outcome across both payload shapes.
func (p *payoutWebhookPayload) fields() (id, status, failureCode string) {
	id = firstNonEmpty(p.Data.PayoutID, p.Data.ID, p.PayoutID, p.ID)
	status = firstNonEmpty(p.Data.Status, p.Status)
	failureCode = firstNonEmpty(p.Data.FailureCode, p.FailureCode)
	return id, status, failureCode
}

// firstNonEmpty returns the first non-empty string, for payload fields that
// moved between gateway API versions.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// HandlePayoutWebhook applies a verified gateway payout callback to whichever
// ledger owns the provider ref. The shared engine resolves the ledger and maps
// the gateway status, so organizer payouts and customer refunds follow one path.
func (s *PaymentService) HandlePayoutWebhook(
	ctx context.Context,
	payload []byte,
) error {
	var event payoutWebhookPayload
	if err := json.Unmarshal(payload, &event); err != nil {
		s.logger.Warn("payout webhook payload not parseable", "error", err)
		return nil
	}
	payoutID, gatewayStatus, failureCode := event.fields()
	if payoutID == "" {
		s.logger.Warn("payout webhook missing payout id", "event", event.Event)
		return nil
	}

	job, ledger, err := s.disbursements.Resolve(ctx, payoutID)
	if errors.Is(err, disbursement.ErrNotFound) {
		// Retrying cannot fix an unknown reference.
		s.logger.Warn("payout webhook for unknown provider ref",
			"provider_ref", payoutID, "event", event.Event)
		return nil
	}
	if err != nil {
		return err
	}

	if !disbursement.IsOpen(job.Kind, job.Status) {
		// Terminal already (e.g. REVERSED after COMPLETED): keep the ledger.
		s.logger.Warn("payout webhook ignored, disbursement already final",
			"kind", job.Kind,
			"ledger_id", job.LedgerID,
			"ledger_status", job.Status,
			"gateway_status", gatewayStatus,
			"event", event.Event,
		)
		return nil
	}

	status, reason, terminal := disbursement.Outcome(job.Kind, gatewayStatus, failureCode)
	if !terminal {
		s.logger.Info("payout webhook non-terminal, ignoring",
			"kind", job.Kind,
			"ledger_id", job.LedgerID,
			"gateway_status", gatewayStatus,
			"event", event.Event,
		)
		return nil
	}

	if err := ledger.Complete(ctx, job, status, job.ProviderRef, reason); err != nil {
		return err
	}
	s.logger.Info("disbursement confirmed via webhook",
		"kind", job.Kind,
		"ledger_id", job.LedgerID,
		"gateway_status", gatewayStatus,
		"status", status,
	)
	return nil
}

// MockPayoutWebhookConfirmation resolves the event's latest payout attempt and
// feeds HandlePayoutWebhook a synthetic gateway callback. It backs the dev-only
// mock endpoint and mirrors MockSessionWebhook: the caller cannot know the
// gateway reference upfront (the dispatcher records it after delivery), so the
// service resolves it. An attempt that is not dispatched yet surfaces
// domain.ErrPayoutNotDispatched so callers poll until it lands.
func (s *PaymentService) MockPayoutWebhookConfirmation(
	ctx context.Context,
	eventID, outcome string,
) error {
	payout, err := s.payoutRepo.FindLatestByEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if payout.ProviderRef == "" {
		return domain.ErrPayoutNotDispatched
	}

	event, gatewayStatus, failureCode := "payout.succeeded", domain.GatewayPayoutCompleted, ""
	if outcome == "failed" {
		event, gatewayStatus, failureCode = "payout.failed", domain.GatewayPayoutFailed, "INSUFFICIENT_BALANCE"
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"event": event,
		"data": map[string]string{
			"id":           payout.ProviderRef,
			"status":       gatewayStatus,
			"failure_code": failureCode,
		},
	})
	return s.HandlePayoutWebhook(ctx, payload)
}
