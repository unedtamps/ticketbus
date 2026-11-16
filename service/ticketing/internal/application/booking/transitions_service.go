package booking

import (
	"context"
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// Confirm finalizes a reservation into a confirmed booking (triggered by payment completed).
func (s *BookingService) Confirm(ctx context.Context, bookingID, paymentID string) error {
	booking, err := s.loadBooking(ctx, bookingID)
	if err != nil {
		return err
	}
	if booking == nil {
		return nil
	}
	if booking.Status != "pending" {
		return s.handleUnconfirmablePayment(ctx, booking, paymentID)
	}

	published, err := s.eventStatus.IsPublished(ctx, booking.EventID)
	if err != nil {
		return err
	}
	if !published {
		// The money is captured but the event is no longer published, so no
		// ticket can ever be issued. Release the seats first, then ask for the
		// refund: if the request fails the handler returns an error, and the
		// redelivery finds the booking cancelled and requests the same refund
		// through handleUnconfirmablePayment.
		applied, err := s.bookingRepo.TransitionAndReleaseSeats(ctx, booking, "cancelled")
		if err != nil {
			return err
		}
		if !applied {
			// The cancellation cascade cancelled the booking first. That is not
			// "already handled": the cascade releases seats but never asks for
			// a refund, so returning here would leave the captured money with
			// the platform. Re-read to see who won — only a booking that was
			// somehow confirmed in the meantime needs nothing.
			current, err := s.loadBooking(ctx, bookingID)
			if err != nil {
				return err
			}
			if current == nil || current.Status == "confirmed" {
				return nil
			}
			booking = current
		}
		return s.requestLatePaymentRefund(ctx, booking, paymentID, "event_not_published")
	}

	events := make([]domain.OutboxEvent, 0, len(booking.Items))
	for _, item := range booking.Items {
		events = append(events, domain.OutboxEvent{
			Topic: sdomain.TopicTicketIssued,
			Key:   bookingID + "-" + item.ID,
			Payload: sdomain.TicketIssued{
				TicketID:       item.ID,
				BookingID:      bookingID,
				UserID:         booking.UserID,
				Email:          booking.CustomerEmail,
				EventID:        booking.EventID,
				EventTitle:     booking.EventTitle,
				EventVenue:     booking.EventVenue,
				EventStartAt:   booking.EventStartAt,
				TicketTypeID:   item.TicketTypeID,
				TicketTypeName: item.TicketTypeName,
				Quantity:       item.Quantity,
			},
		})
	}

	// Confirm and its tickets commit together: writing the rows separately
	// left room for a confirmed booking with no (or partial) tickets, and
	// nothing re-fires once the status has moved on.
	applied, err := s.bookingRepo.ConfirmWithTickets(ctx, bookingID, events)
	if err != nil {
		return err
	}
	if !applied {
		s.logger.Info("confirm skipped, booking already transitioned", "booking_id", bookingID)
	}
	return nil
}

// ExpireOnPaymentExpired ends a reservation because its payment expired
// (triggered by payment.expired). The booking becomes expired, not cancelled.
func (s *BookingService) ExpireOnPaymentExpired(ctx context.Context, bookingID string) error {
	return s.releaseReservation(ctx, bookingID, "expired")
}

// releaseReservation transitions a pending booking to the given terminal
// status and releases its seats atomically.
func (s *BookingService) releaseReservation(ctx context.Context, bookingID, status string) error {
	booking, err := s.loadPendingBooking(ctx, bookingID)
	if err != nil {
		return err
	}
	if booking == nil {
		return nil
	}

	applied, err := s.bookingRepo.TransitionAndReleaseSeats(ctx, booking, status)
	if err != nil {
		return err
	}
	if !applied {
		return nil
	}
	return nil
}

// CancelBookings cancels bookings and releases their seats when an event is
// cancelled. Each booking transitions atomically in its own transaction.
// Idempotent: bookings already cancelled (or otherwise terminal) are skipped.
func (s *BookingService) CancelBookings(ctx context.Context, eventID string) error {
	s.logger.Info("cancelling bookings for event", "event_id", eventID)

	bookings, err := s.bookingRepo.ListByEventID(ctx, eventID)
	if err != nil {
		return err
	}

	for i := range bookings {
		b := &bookings[i]
		if b.Status != "confirmed" && b.Status != "pending" {
			continue
		}
		applied, err := s.bookingRepo.TransitionAndReleaseSeats(ctx, b, "cancelled")
		if err != nil {
			return err
		}
		if !applied {
			continue
		}
		s.logger.Info("cancelled booking for event", "event_id", eventID, "booking_id", b.ID)
	}
	return nil
}

// loadBooking loads a booking, returning nil when it does not exist.
func (s *BookingService) loadBooking(
	ctx context.Context,
	bookingID string,
) (*domain.Booking, error) {
	booking, err := s.bookingRepo.FindByID(ctx, bookingID)
	if err != nil {
		s.logger.Info("skipped, booking not found", "booking_id", bookingID)
		return nil, nil
	}
	return booking, nil
}

// loadPendingBooking loads a booking and returns nil if it is not pending,
// so transitions can skip already-settled bookings.
func (s *BookingService) loadPendingBooking(
	ctx context.Context,
	bookingID string,
) (*domain.Booking, error) {
	booking, err := s.loadBooking(ctx, bookingID)
	if err != nil || booking == nil {
		return nil, err
	}
	if booking.Status != "pending" {
		s.logger.Info(
			"skipped, booking no longer pending",
			"booking_id",
			bookingID,
			"status",
			booking.Status,
		)
		return nil, nil
	}
	return booking, nil
}

// handleUnconfirmablePayment handles payment.completed for a booking that can
// no longer be confirmed. A booking that is already confirmed is a duplicate
// delivery and needs nothing. A cancelled or expired booking means the money
// was captured but no ticket will ever be issued, so the refund is requested.
func (s *BookingService) handleUnconfirmablePayment(
	ctx context.Context,
	booking *domain.Booking,
	transactionID string,
) error {
	switch booking.Status {
	case "cancelled", "expired":
		return s.requestLatePaymentRefund(
			ctx, booking, transactionID, "late_payment_after_"+booking.Status)
	default:
		s.logger.Info(
			"skipped, booking no longer pending",
			"booking_id", booking.ID,
			"status", booking.Status,
		)
		return nil
	}
}

// requestLatePaymentRefund asks payment to refund one captured payment whose
// booking can no longer be confirmed. Only the transaction id travels: payment
// reads the amount and customer from its own ledger and creates the refund
// idempotently per transaction, so a redelivered payment.completed cannot
// refund twice.
func (s *BookingService) requestLatePaymentRefund(
	ctx context.Context,
	booking *domain.Booking,
	transactionID, reason string,
) error {
	ev := sdomain.RefundRequested{
		TransactionID: transactionID,
		BookingID:     booking.ID,
		EventID:       booking.EventID,
		Reason:        reason,
		At:            time.Now(),
	}
	if err := s.outbox.Insert(ctx, sdomain.TopicRefundRequested, booking.ID, ev); err != nil {
		return err
	}
	s.logger.Warn(
		"payment completed for an unconfirmable booking, refund requested",
		"booking_id", booking.ID,
		"transaction_id", transactionID,
		"reason", reason,
	)
	return nil
}
