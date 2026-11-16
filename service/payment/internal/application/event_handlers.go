package application

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"

	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// HandleRefundRequested creates the refund for a completed payment whose
// booking could no longer be confirmed — a late payment for a cancelled,
// expired or unpublished event. Ticketing publishes it because only ticketing
// knows the booking state; payment owns the money. Idempotent per transaction.
func (s *PaymentService) HandleRefundRequested(
	ctx context.Context,
	evt sdomain.RefundRequested,
) error {
	txn, err := s.txnRepo.FindByID(ctx, evt.TransactionID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.logger.Warn("refund requested for unknown transaction", "txn_id", evt.TransactionID)
		return nil
	}
	if err != nil {
		return err
	}
	if txn.Status != domain.StatusCompleted {
		// No captured money: the payment expired or failed, so there is
		// nothing to give back. The booking side is already settled.
		s.logger.Info(
			"refund requested for a transaction without captured money",
			"txn_id", txn.ID,
			"status", txn.Status,
		)
		return nil
	}

	reason := evt.Reason
	if reason == "" {
		reason = "late_payment"
	}
	if err := s.createLateRefund(ctx, txn, reason); err != nil {
		return err
	}
	s.logger.Warn(
		"refund requested for an unconfirmable booking",
		"txn_id", txn.ID,
		"booking_id", txn.BookingID,
		"reason", reason,
	)
	return nil
}

// HandleEventCancelled creates refund requests for completed transactions of
// a cancelled event. Pending payments are left to run their course; late
// completions are picked up by an EO/admin-triggered cancel-reprocess. They
// are also covered automatically: ticketing watches payment.completed and
// publishes refund.requested when the booking can no longer be confirmed.
// Idempotent per transaction.
func (s *PaymentService) HandleEventCancelled(ctx context.Context, eventID string) error {
	txns, err := s.txnRepo.ListByEventID(ctx, eventID)
	if err != nil {
		return err
	}

	for i := range txns {
		txn := &txns[i]
		switch txn.Status {
		case domain.StatusCompleted:
			refund := &domain.RefundRequest{
				ID:             uuid.NewString(),
				EventID:        txn.EventID,
				BookingID:      txn.BookingID,
				TransactionID:  txn.ID,
				CustomerEmail:  txn.CustomerEmail,
				AmountRupiah:   int64(txn.AmountRupiah),
				Currency:       txn.Currency,
				Status:         domain.RefundPending,
				Reason:         "event_cancelled",
				IdempotencyKey: "event-cancelled:" + txn.ID,
				// ProviderRef stays empty until the executor submits the
				// payout: seeding it with the payment-session id made the
				// reconciliation poll treat a never-sent refund as dispatched.
			}
			if err := s.refundRepo.Create(ctx, refund); err != nil {
				if errors.Is(err, domain.ErrRefundBlockedByPayout) {
					s.logger.Warn(
						"refund skipped: organizer payout is pending or paid out",
						"event_id", eventID,
						"transaction_id", txn.ID,
					)
					continue
				}
				return err
			}
			s.logger.Info(
				"refund requested for cancelled event",
				"event_id",
				eventID,
				"transaction_id",
				txn.ID,
			)

		case domain.StatusInitiated, domain.StatusPending:
			// Initiated and pending payments are intentionally left to run
			// their course: the customer may still complete the payment, and
			// the session expires on its own. A completion after this pass is
			// refunded automatically when ticketing sees payment.completed for
			// the now-cancelled booking, or by an EO/admin-triggered
			// cancel-reprocess if that event was ever missed.
			s.logger.Info(
				"payment left for cancelled event",
				"event_id",
				eventID,
				"transaction_id",
				txn.ID,
				"status",
				txn.Status,
			)
		}
	}
	return nil
}

// StartConsumer starts the reservation and event lifecycle listeners.
func (s *PaymentService) StartConsumer(ctx context.Context) error {
	s.consumer.OnEventCancelled(ctx, func(ctx context.Context, eventID string) error {
		s.logger.Info("event cancelled received", "event_id", eventID)
		return s.HandleEventCancelled(ctx, eventID)
	})
	s.consumer.OnRefundRequested(ctx, func(ctx context.Context, evt sdomain.RefundRequested) error {
		s.logger.Info(
			"refund requested received",
			"txn_id", evt.TransactionID,
			"booking_id", evt.BookingID,
			"reason", evt.Reason,
		)
		return s.HandleRefundRequested(ctx, evt)
	})
	s.consumer.OnPayoutRequested(ctx, func(ctx context.Context, evt sdomain.PayoutRequested) error {
		s.logger.Info("payout requested received", "event_id", evt.EventID)
		return s.HandlePayoutRequested(ctx, evt)
	})

	go func() {
		if err := s.consumer.Start(ctx); err != nil {
			s.logger.Error("consumer error", "error", err)
		}
	}()
	return nil
}
