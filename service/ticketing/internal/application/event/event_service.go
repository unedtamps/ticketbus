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

// MaxImageBytes bounds one event photo.
const MaxImageBytes = 5 << 20

// MaxProofImages bounds one payout proof submission, per the review contract.
const MaxProofImages = 5

// Defaults for the risk-tiered payout gate. They apply when the service is
// built without an explicit policy; main always passes the configured values.
const (
	DefaultPayoutHoldWindow          = 48 * time.Hour
	DefaultHighPayoutThresholdRupiah = 10_000_000
)

// allowedImageTypes maps an accepted image content type to its file extension.
var allowedImageTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

// EventService orchestrates event management operations.
type EventService struct {
	repo            domain.EventRepository
	seatReader      domain.SeatReader
	seatInitializer domain.SeatInitializer
	outbox          outbox.StoreInterface
	images          domain.ImageStorage

	// Payout policy. holdWindow is how long buyers may complain after an event
	// ends; the payout gate stays closed until it passes. highThreshold is the
	// collectable amount that triggers admin review (0 disables the trigger).
	holdWindow          time.Duration
	highPayoutThreshold int64
}

// NewEventService creates a new EventService.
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

// WithPayoutPolicy overrides the post-event complaint window and the
// high-amount review threshold. A negative window is clamped to zero (tests
// and local runs disable the hold); a zero threshold disables that trigger.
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

// CreateEvent creates a new event. It is published immediately — there is no
// pre-event admin approval — so the seat counters are initialized and priced in
// the same call, exactly as approval used to do.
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

	// Seat availability and prices live in PostgreSQL, not in ticket_types.
	// Publishing on create means they have to be seeded here: a published event
	// with no seat state would look sold out and refuse every reservation.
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

// UpdateEvent updates an existing event. A published event stays editable until
// it starts: title, description and window are what buyers read before the
// doors open, and there is no approval step to lean on any more. Once it has
// started (or ended, or was cancelled) the event is frozen.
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
		// Legacy rows saved before instant publishing stay editable.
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
	// An omitted category means "leave it alone": partial/legacy update requests
	// must not wipe what the organizer already chose.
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

// UploadEventPhoto stores an event's photo in object storage and records its
// key on the event. Photos are cosmetic, so any non-cancelled event accepts
// one — unlike field edits, which are limited to draft/pending. The content
// type has already been sniffed by the handler; the size limit is re-checked
// here so nothing bypasses it.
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
