package event

import (
	"context"

	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

func (s *EventService) GetEvent(
	ctx context.Context,
	eventID string,
) (*domain.Event, []domain.TicketType, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, nil, domain.ErrEventNotFound
	}
	types, _ := s.repo.ListTicketTypesByEvent(ctx, eventID)
	for i := range types {
		types[i].Available = s.seatReader.Available(ctx, eventID, types[i].ID)
	}
	return event, types, nil
}

func (s *EventService) ListPublished(
	ctx context.Context,
	limit, offset int,
) ([]domain.Event, int, error) {
	return s.repo.ListPublished(ctx, limit, offset)
}

func (s *EventService) ListByOrganizer(
	ctx context.Context,
	organizerID string,
	limit int,
	cursor *domain.Cursor,
) ([]domain.Event, error) {
	return s.repo.ListByOrganizer(ctx, organizerID, limit, cursor)
}

func (s *EventService) OrganizerSummary(
	ctx context.Context,
	organizerID string,
) (*domain.OrganizerSummary, error) {
	return s.repo.OrganizerSummary(ctx, organizerID)
}

func (s *EventService) ListAll(
	ctx context.Context,
	status string,
	limit, offset int,
) ([]domain.Event, int, error) {
	return s.repo.FindAll(ctx, status, limit, offset)
}
