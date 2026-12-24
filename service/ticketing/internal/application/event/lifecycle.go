package event

import (
	"context"
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// CancelEvent cancels a published event as its organizer.
// Only allowed before the event's end_at.
func (s *EventService) CancelEvent(
	ctx context.Context,
	eventID, userID string,
) (*domain.Event, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.Status != sdomain.EventStatusPublished {
		return nil, domain.ErrEventNotCancellable
	}
	if event.OrganizerID != userID {
		return nil, domain.ErrNotEventOwner
	}
	if !time.Now().Before(event.EndAt) {
		return nil, domain.ErrCancelAfterEnd
	}
	return s.cancel(ctx, event)
}

// CancelEventAsAdmin cancels a published event regardless of whether it has
// already ended. The admin path carries no organizer earnings to protect, so
// it is the only way to cancel a finished event.
func (s *EventService) CancelEventAsAdmin(
	ctx context.Context,
	eventID string,
) (*domain.Event, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.Status != sdomain.EventStatusPublished {
		return nil, domain.ErrEventNotCancellable
	}
	return s.cancel(ctx, event)
}

func (s *EventService) cancel(ctx context.Context, event *domain.Event) (*domain.Event, error) {
	bookers, err := s.repo.ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending"})
	if err != nil {
		return nil, err
	}
	event.Status = sdomain.EventStatusCancelled
	event.UpdatedAt = time.Now()
	applied, err := s.repo.CancelAndPublish(ctx, event.ID, domain.OutboxEvent{
		Topic: sdomain.TopicEventCancelled,
		Key:   event.ID,
		Payload: sdomain.EventCancelled{
			EventID:      event.ID,
			At:           time.Now(),
			EventTitle:   event.Title,
			EventVenue:   event.VenueName,
			EventStartAt: event.StartAt,
			Bookers:      bookers,
		},
	})
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrEventNotCancellable
	}
	event.Status = sdomain.EventStatusCancelled
	return event, nil
}

// ReprocessCancellation re-publishes event.cancelled for an already cancelled
// event. Consumers re-apply the cancellation idempotently, which ensures every
// booking is cancelled and any transaction that completed since the last pass
// is added to the refund requests. Callable by the event organizer.
func (s *EventService) ReprocessCancellation(
	ctx context.Context,
	eventID, userID string,
) (*domain.Event, error) {
	return s.reprocessCancellation(ctx, eventID, userID, true)
}

// ReprocessCancellationAsAdmin is the admin variant of ReprocessCancellation.
func (s *EventService) ReprocessCancellationAsAdmin(
	ctx context.Context,
	eventID string,
) (*domain.Event, error) {
	return s.reprocessCancellation(ctx, eventID, "", false)
}

func (s *EventService) reprocessCancellation(
	ctx context.Context,
	eventID, userID string,
	checkOwner bool,
) (*domain.Event, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.Status != sdomain.EventStatusCancelled {
		return nil, domain.ErrEventNotCancelled
	}
	if checkOwner && event.OrganizerID != userID {
		return nil, domain.ErrNotEventOwner
	}
	bookers, err := s.repo.ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending", "cancelled"})
	if err != nil {
		return nil, err
	}
	if err := s.outbox.Insert(ctx, sdomain.TopicEventCancelled, event.ID, sdomain.EventCancelled{
		EventID:      event.ID,
		At:           time.Now(),
		EventTitle:   event.Title,
		EventVenue:   event.VenueName,
		EventStartAt: event.StartAt,
		Bookers:      bookers,
	}); err != nil {
		return nil, err
	}
	return event, nil
}
