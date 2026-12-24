package event

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

const MaxImageBytes = 5 << 20

const MaxProofImages = 5

const (
	DefaultPayoutHoldWindow          = 48 * time.Hour
	DefaultHighPayoutThresholdRupiah = 10_000_000
)

var allowedImageTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

type EventService struct {
	repo            domain.EventRepository
	seatReader      domain.SeatReader
	seatInitializer domain.SeatInitializer
	outbox          outbox.StoreInterface
	images          domain.ImageStorage

	holdWindow          time.Duration
	highPayoutThreshold int64
}

func NewEventService(
	repo domain.EventRepository,
	seatReader domain.SeatReader,
	seatInitializer domain.SeatInitializer,
	ob outbox.StoreInterface,
	images domain.ImageStorage,
) *EventService {
	return &EventService{
		repo:                repo,
		seatReader:          seatReader,
		seatInitializer:     seatInitializer,
		outbox:              ob,
		images:              images,
		holdWindow:          DefaultPayoutHoldWindow,
		highPayoutThreshold: DefaultHighPayoutThresholdRupiah,
	}
}

func (s *EventService) WithPayoutPolicy(holdWindow time.Duration, highThresholdRupiah int64) *EventService {
	if holdWindow < 0 {
		holdWindow = 0
	}
	if highThresholdRupiah < 0 {
		highThresholdRupiah = 0
	}
	s.holdWindow = holdWindow
	s.highPayoutThreshold = highThresholdRupiah
	return s
}

func (s *EventService) CreateEvent(
	ctx context.Context,
	organizerID, title, description, category, venueName, venueAddress string,
	venueCapacity int,
	startAt, endAt time.Time,
	ticketTypes []domain.TicketType,
) (*domain.Event, error) {
	if len(ticketTypes) == 0 {
		return nil, domain.ErrTicketTypesEmpty
	}
	if !endAt.After(startAt) {
		return nil, domain.ErrEventInvalidWindow
	}
	normalizedCategory, ok := domain.NormalizeEventCategory(category)
	if !ok {
		return nil, domain.ErrEventInvalidCategory
	}
	totalQty := 0
	for _, tt := range ticketTypes {
		totalQty += tt.Quantity
	}
	if totalQty > venueCapacity {
		return nil, domain.ErrCapacityExceeded
	}

	eventID := uuid.NewString()
	event := &domain.Event{
		ID:            eventID,
		OrganizerID:   organizerID,
		Title:         title,
		Description:   description,
		Category:      normalizedCategory,
		VenueName:     venueName,
		VenueAddress:  venueAddress,
		VenueCapacity: venueCapacity,
		StartAt:       startAt,
		EndAt:         endAt,
		Status:        sdomain.EventStatusPublished,
	}

	if err := s.repo.CreateEvent(ctx, event); err != nil {
		return nil, err
	}

	for i := range ticketTypes {
		ticketTypes[i].ID = uuid.NewString()
		ticketTypes[i].EventID = eventID
	}
	if err := s.repo.CreateTicketTypes(ctx, ticketTypes); err != nil {
		return nil, err
	}

	for _, tt := range ticketTypes {
		if s.seatInitializer == nil {
			continue
		}
		if err := s.seatInitializer.Init(ctx, eventID, tt.ID, tt.Quantity); err != nil {
			return nil, err
		}
		if err := s.seatInitializer.SetPrice(ctx, eventID, tt.ID, tt.PriceRupiah); err != nil {
			return nil, err
		}
	}

	return event, nil
}

func (s *EventService) UpdateEvent(
	ctx context.Context,
	eventID, organizerID, title, description, category string,
	startAt, endAt time.Time,
) (*domain.Event, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.OrganizerID != organizerID {
		return nil, domain.ErrNotEventOwner
	}
	switch event.Status {
	case sdomain.EventStatusDraft:
	case sdomain.EventStatusPublished:
		if !time.Now().Before(event.StartAt) {
			return nil, domain.ErrEventNotEditable
		}
	default:
		return nil, domain.ErrEventNotEditable
	}
	if !endAt.After(startAt) {
		return nil, domain.ErrEventInvalidWindow
	}
	if category != "" {
		normalizedCategory, ok := domain.NormalizeEventCategory(category)
		if !ok {
			return nil, domain.ErrEventInvalidCategory
		}
		event.Category = normalizedCategory
	} else if event.Category == "" {
		event.Category = domain.DefaultEventCategory
	}
	event.Title = title
	event.Description = description
	event.StartAt = startAt
	event.EndAt = endAt
	event.UpdatedAt = time.Now()
	if err := s.repo.UpdateEvent(ctx, event); err != nil {
		return nil, err
	}
	return event, nil
}

func (s *EventService) UploadEventPhoto(
	ctx context.Context,
	eventID, organizerID, contentType string,
	r io.Reader,
	size int64,
) (string, error) {
	ext, ok := allowedImageTypes[contentType]
	if !ok {
		return "", domain.ErrImageUnsupported
	}
	if size <= 0 || size > MaxImageBytes {
		return "", domain.ErrImageTooLarge
	}
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return "", domain.ErrEventNotFound
	}
	if event.OrganizerID != organizerID {
		return "", domain.ErrNotEventOwner
	}
	if event.Status == sdomain.EventStatusCancelled {
		return "", domain.ErrEventNotEditable
	}

	key := fmt.Sprintf("events/%s/%s.%s", eventID, uuid.NewString(), ext)
	if err := s.images.Upload(ctx, key, r, size, contentType); err != nil {
		return "", err
	}
	if err := s.repo.SetEventImage(ctx, eventID, key); err != nil {
		return "", err
	}
	return s.images.PublicURL(key), nil
}
