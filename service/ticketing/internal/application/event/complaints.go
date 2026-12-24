package event

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// complaintWindow returns the interval in which a buyer may complain about an
// event: from its start until the hold window after its end. The same window
// gates the payout, so money never leaves before buyers had their say.
func (s *EventService) complaintWindow(event *domain.Event) (time.Time, time.Time) {
	return event.StartAt, event.EndAt.Add(s.holdWindow)
}

// CreateComplaint files a buyer complaint against a finished event.
//
// Only a confirmed booker may complain, one complaint per event, and only
// between start_at and end_at + holdWindow. An open complaint holds the payout
// until an admin resolves it.
func (s *EventService) CreateComplaint(
	ctx context.Context,
	eventID, userID, reason, description string,
) (*domain.EventComplaint, error) {
	reason = strings.TrimSpace(reason)
	if !domain.ValidComplaintReason(reason) {
		return nil, domain.ErrComplaintInvalidReason
	}

	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}

	now := time.Now()
	opensAt, closesAt := s.complaintWindow(event)
	if now.Before(opensAt) {
		return nil, domain.ErrComplaintWindowNotOpen
	}
	if now.After(closesAt) {
		return nil, domain.ErrComplaintWindowClosed
	}

	bookingID, err := s.repo.FindConfirmedBookingID(ctx, eventID, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrComplaintNotEligible
	}
	if err != nil {
		return nil, err
	}

	complaint := &domain.EventComplaint{
		EventID:     event.ID,
		BookingID:   bookingID,
		UserID:      userID,
		Reason:      reason,
		Description: strings.TrimSpace(description),
		Status:      domain.ComplaintStatusOpen,
	}
	if err := s.repo.CreateComplaint(ctx, complaint); err != nil {
		return nil, err
	}
	return complaint, nil
}

// GetComplaintState returns the customer's view of the complaint window: the
// complaint they already filed (if any), whether they may file now, and when
// the window opens and closes.
func (s *EventService) GetComplaintState(
	ctx context.Context,
	eventID, userID string,
) (*domain.ComplaintState, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	opensAt, closesAt := s.complaintWindow(event)

	state := &domain.ComplaintState{
		WindowOpensAt:  opensAt,
		WindowClosesAt: closesAt,
	}

	complaint, err := s.repo.FindComplaintByUser(ctx, eventID, userID)
	switch {
	case err == nil:
		state.Complaint = complaint
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	// CanComplain mirrors CreateComplaint's guards so the UI can explain why the
	// form is unavailable instead of letting the request fail.
	if state.Complaint != nil {
		return state, nil
	}
	now := time.Now()
	if now.Before(opensAt) || now.After(closesAt) {
		return state, nil
	}
	if _, err := s.repo.FindConfirmedBookingID(ctx, eventID, userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return state, nil
		}
		return nil, err
	}
	state.CanComplain = true
	return state, nil
}

// ListEventComplaints returns every complaint filed for an event. Readable by
// the event's organizer and by an admin.
func (s *EventService) ListEventComplaints(
	ctx context.Context,
	eventID, userID string,
	isAdmin bool,
) ([]domain.EventComplaint, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if !isAdmin && event.OrganizerID != userID {
		return nil, domain.ErrNotEventOwner
	}
	return s.repo.ListComplaints(ctx, eventID)
}
