package event_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/application/event"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain/mocks"
	fixtures "github.com/unedtamps/ticketbus/service/ticketing/internal/testfixtures"
)

func newEventService(
	t testing.TB,
	repo domain.EventRepository,
	seatReader domain.SeatReader,
) *event.EventService {
	t.Helper()
	return newEventServiceWithImages(t, repo, seatReader, mocks.NewMockImageStorage(t))
}

// newEventServiceWithImages builds a service with a caller-provided image store.
func newEventServiceWithImages(
	t testing.TB,
	repo domain.EventRepository,
	seatReader domain.SeatReader,
	images domain.ImageStorage,
) *event.EventService {
	t.Helper()
	return event.NewEventService(repo, seatReader, nil, outbox.NoopStore{}, images).
		WithPayoutPolicy(0, 10_000_000)
}

// eventServiceWithHold builds a service with an explicit post-event complaint
// window, so hold-window behaviour can be tested without waiting.
func eventServiceWithHold(
	t testing.TB,
	repo domain.EventRepository,
	seatReader domain.SeatReader,
	hold time.Duration,
) *event.EventService {
	t.Helper()
	return event.NewEventService(repo, seatReader, nil, outbox.NoopStore{}, mocks.NewMockImageStorage(t)).
		WithPayoutPolicy(hold, 10_000_000)
}

// TestCreateEvent_SeedsSeatState proves instant publishing: the seat counters
// are initialized and priced in the same call that creates the event (approval
// used to do this).
func TestCreateEvent_SeedsSeatState(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	seats := mocks.NewMockSeatCounter(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	ticketTypes := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("VIP"), fixtures.WithTicketTypeQuantity(10), fixtures.WithTicketTypePrice(10000)),
	}
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	repo.EXPECT().CreateTicketTypes(ctx, mock.Anything).Return(nil)
	seats.On("Init", ctx, mock.AnythingOfType("string"), mock.AnythingOfType("string"), 10).Return(nil)
	seats.On("SetPrice", ctx, mock.AnythingOfType("string"), mock.AnythingOfType("string"), 10000).Return(nil)

	svc := event.NewEventService(repo, seatReader, seats, outbox.NoopStore{}, mocks.NewMockImageStorage(t)).
		WithPayoutPolicy(0, 10_000_000)
	ev, err := svc.CreateEvent(ctx, "org-1", "Festival", "desc", "", "Venue", "Addr", 100,
		start, start.Add(3*time.Hour), ticketTypes)
	require.NoError(t, err)
	assert.Equal(t, sdomain.EventStatusPublished, ev.Status)
}

func TestCreateEvent_Success(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	ticketTypes := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("VIP"), fixtures.WithTicketTypeQuantity(10), fixtures.WithTicketTypePrice(10000)),
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("GA"), fixtures.WithTicketTypeQuantity(40), fixtures.WithTicketTypePrice(5000)),
	}
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	repo.EXPECT().CreateTicketTypes(ctx, mock.Anything).Return(nil)
	svc := newEventService(t, repo, seatReader)
	event, err := svc.CreateEvent(ctx, "org-1", "Festival", "desc", "", "Venue", "Addr", 100, start, start.Add(3*time.Hour), ticketTypes)
	require.NoError(t, err)
	assert.Equal(t, sdomain.EventStatusPublished, event.Status)
	assert.NotEmpty(t, event.ID)
}

func TestCreateEvent_EndBeforeStart(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	ticketTypes := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("VIP"), fixtures.WithTicketTypeQuantity(10), fixtures.WithTicketTypePrice(10000)),
	}
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "Festival", "desc", "", "Venue", "Addr", 100,
		start, start.Add(-time.Hour), ticketTypes)
	assert.ErrorIs(t, err, domain.ErrEventInvalidWindow)
}

func TestCreateEvent_EndEqualStart(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	ticketTypes := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("VIP"), fixtures.WithTicketTypeQuantity(10), fixtures.WithTicketTypePrice(10000)),
	}
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "Festival", "desc", "", "Venue", "Addr", 100,
		start, start, ticketTypes)
	assert.ErrorIs(t, err, domain.ErrEventInvalidWindow)
}

func TestUpdateEvent_EndBeforeStart(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft), fixtures.WithEventOrganizerID("org-1"))
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "", start, start.Add(-time.Hour))
	assert.ErrorIs(t, err, domain.ErrEventInvalidWindow)
}

func TestCreateEvent_EmptyTicketTypes(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "E", "d", "", "V", "A", 100, start, start.Add(time.Hour), nil)
	assert.ErrorIs(t, err, domain.ErrTicketTypesEmpty)
}

func TestCreateEvent_CapacityExceeded(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeQuantity(60)),
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeQuantity(50)),
	}
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "E", "d", "", "V", "A", 100, start, start.Add(time.Hour), types)
	assert.ErrorIs(t, err, domain.ErrCapacityExceeded)
}

func TestCreateEvent_EventInsertFails(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("GA"), fixtures.WithTicketTypeQuantity(10))}
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(errors.New("db error"))
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "E", "d", "", "V", "A", 100, start, start.Add(time.Hour), types)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db error")
}

func TestCreateEvent_TicketTypesInsertFails(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{*fixtures.NewTestTicketType(fixtures.WithTicketTypeName("GA"), fixtures.WithTicketTypeQuantity(10))}
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	repo.EXPECT().CreateTicketTypes(ctx, mock.Anything).Return(errors.New("ticket insert error"))
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateEvent(ctx, "org-1", "E", "d", "", "V", "A", 100, start, start.Add(time.Hour), types)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ticket insert error")
}

func TestUpdateEvent_Success_Draft(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft), fixtures.WithEventOrganizerID("org-1"))
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	svc := newEventService(t, repo, seatReader)
	updated, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "", start, start.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, "New", updated.Title)
}

// A published event is editable until it starts: with no approval step, the
// organizer still needs to fix a typo before the doors open.
func TestUpdateEvent_Success_PublishedNotStarted(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished), fixtures.WithEventOrganizerID("org-1"))
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	svc := newEventService(t, repo, seatReader)
	updated, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "", start, start.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, "New", updated.Title)
}

func TestUpdateEvent_NotFound(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, "bad-id").Return(nil, pgx.ErrNoRows)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.UpdateEvent(ctx, "bad-id", "org-1", "T", "d", "", start, start.Add(time.Hour))
	assert.ErrorIs(t, err, domain.ErrEventNotFound)
}

func TestUpdateEvent_NotOwner(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft), fixtures.WithEventOrganizerID("org-original"))
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.UpdateEvent(ctx, event.ID, "org-imposter", "T", "d", "", start, start.Add(time.Hour))
	assert.ErrorIs(t, err, domain.ErrNotEventOwner)
}

// Once the event has started its fields are frozen: buyers may already be
// holding tickets for the published window.
func TestUpdateEvent_NotEditable_PublishedStarted(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	startedAt := time.Now().Add(-time.Hour)
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusPublished),
		fixtures.WithEventOrganizerID("org-1"),
		fixtures.WithEventStartAt(startedAt),
		fixtures.WithEventEndAt(startedAt.Add(2*time.Hour)),
	)
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.UpdateEvent(ctx, event.ID, "org-1", "T", "d", "", start, start.Add(time.Hour))
	assert.ErrorIs(t, err, domain.ErrEventNotEditable)
}

func TestUpdateEvent_UpdateFails(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft), fixtures.WithEventOrganizerID("org-1"))
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(errors.New("update failed"))
	svc := newEventService(t, repo, seatReader)
	_, err := svc.UpdateEvent(ctx, event.ID, "org-1", "T", "d", "", start, start.Add(time.Hour))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "update failed")
}

func TestCancelEvent_Success(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished), fixtures.WithEventOrganizerID("org-1"))
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending"}).Return(nil, nil)
	repo.EXPECT().CancelAndPublish(ctx, event.ID, mock.Anything).Return(true, nil)
	svc := newEventService(t, repo, seatReader)
	cancelled, err := svc.CancelEvent(ctx, event.ID, "org-1")
	require.NoError(t, err)
	assert.Equal(t, sdomain.EventStatusCancelled, cancelled.Status)
}

// TestCancelEvent_AfterEnd_RejectedAsOrganizer covers the self-dealing case:
// an organizer who cancels a finished event would collect its payout and get
// every purchase refunded. Past end_at, cancellation is admin-only.
func TestCancelEvent_AfterEnd_RejectedAsOrganizer(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusPublished),
		fixtures.WithEventOrganizerID("org-1"),
		fixtures.WithEventStartAt(past.Add(-2*time.Hour)),
		fixtures.WithEventEndAt(past),
	)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.CancelEvent(ctx, event.ID, "org-1")
	assert.ErrorIs(t, err, domain.ErrCancelAfterEnd)
}

// TestCancelEventAsAdmin_AfterEnd_Succeeds covers the escape hatch: the admin
// path carries no organizer earnings, so it may cancel a finished event.
func TestCancelEventAsAdmin_AfterEnd_Succeeds(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusPublished),
		fixtures.WithEventOrganizerID("org-1"),
		fixtures.WithEventStartAt(past.Add(-2*time.Hour)),
		fixtures.WithEventEndAt(past),
	)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending"}).Return(nil, nil)
	repo.EXPECT().CancelAndPublish(ctx, event.ID, mock.Anything).Return(true, nil)
	svc := newEventService(t, repo, seatReader)

	cancelled, err := svc.CancelEventAsAdmin(ctx, event.ID)
	require.NoError(t, err)
	assert.Equal(t, sdomain.EventStatusCancelled, cancelled.Status)
}

// TestCancelEventAsAdmin_NotPublished confirms the admin path still refuses an
// event that is not live, so it cannot be used to cancel a draft.
func TestCancelEventAsAdmin_NotPublished(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft))
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.CancelEventAsAdmin(ctx, event.ID)
	assert.ErrorIs(t, err, domain.ErrEventNotCancellable)
}

func TestCancelEvent_NotFound(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.EXPECT().FindEventByID(ctx, "bad-id").Return(nil, pgx.ErrNoRows)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CancelEvent(ctx, "bad-id", "org-1")
	assert.ErrorIs(t, err, domain.ErrEventNotFound)
}

func TestCancelEvent_NotPublished(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusDraft))
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CancelEvent(ctx, event.ID, "org-1")
	assert.ErrorIs(t, err, domain.ErrEventNotCancellable)
}

func TestCancelEvent_NotOwner(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished), fixtures.WithEventOrganizerID("org-original"))
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CancelEvent(ctx, event.ID, "org-imposter")
	assert.ErrorIs(t, err, domain.ErrNotEventOwner)
}

func TestCancelEvent_UpdateFails(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished), fixtures.WithEventOrganizerID("org-1"))
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending"}).Return(nil, nil)
	repo.EXPECT().CancelAndPublish(ctx, event.ID, mock.Anything).Return(false, errors.New("db error"))
	svc := newEventService(t, repo, seatReader)
	_, err := svc.CancelEvent(ctx, event.ID, "org-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db error")
}

func TestGetEvent_WithAvailability(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished))
	types := []domain.TicketType{
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeEventID(event.ID), fixtures.WithTicketTypeID("tt-vip"), fixtures.WithTicketTypeQuantity(50)),
		*fixtures.NewTestTicketType(fixtures.WithTicketTypeEventID(event.ID), fixtures.WithTicketTypeID("tt-ga"), fixtures.WithTicketTypeQuantity(100)),
	}
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().ListTicketTypesByEvent(ctx, event.ID).Return(types, nil)
	seatReader.EXPECT().Available(ctx, event.ID, "tt-vip").Return(42)
	seatReader.EXPECT().Available(ctx, event.ID, "tt-ga").Return(95)
	svc := newEventService(t, repo, seatReader)
	got, gotTypes, err := svc.GetEvent(ctx, event.ID)
	require.NoError(t, err)
	assert.Equal(t, event.ID, got.ID)
	assert.Equal(t, 42, gotTypes[0].Available)
	assert.Equal(t, 95, gotTypes[1].Available)
}

func TestGetEvent_NotFound(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.EXPECT().FindEventByID(ctx, "bad-id").Return(nil, pgx.ErrNoRows)
	svc := newEventService(t, repo, seatReader)
	_, _, err := svc.GetEvent(ctx, "bad-id")
	assert.ErrorIs(t, err, domain.ErrEventNotFound)
}

func TestListPublished(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	expected := []domain.Event{*fixtures.NewTestEvent(fixtures.WithEventStatus(sdomain.EventStatusPublished))}
	repo.EXPECT().ListPublished(ctx, 10, 0).Return(expected, 1, nil)
	svc := newEventService(t, repo, seatReader)
	events, total, err := svc.ListPublished(ctx, 10, 0)
	require.NoError(t, err)
	assert.Len(t, events, 1)
	assert.Equal(t, 1, total)
}

func TestListByOrganizer(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	expected := []domain.Event{*fixtures.NewTestEvent(fixtures.WithEventOrganizerID("org-1"))}
	repo.EXPECT().ListByOrganizer(ctx, "org-1", 21, (*domain.Cursor)(nil)).Return(expected, nil)
	svc := newEventService(t, repo, seatReader)
	events, err := svc.ListByOrganizer(ctx, "org-1", 21, nil)
	require.NoError(t, err)
	assert.Len(t, events, 1)
}

func TestListByOrganizer_Empty(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.EXPECT().ListByOrganizer(ctx, "new-org", 20, (*domain.Cursor)(nil)).Return(nil, nil)
	svc := newEventService(t, repo, seatReader)
	events, err := svc.ListByOrganizer(ctx, "new-org", 20, nil)
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestListByOrganizer_WithCursor(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	cursor := &domain.Cursor{CreatedAt: time.Now(), ID: "evt-1"}
	repo.EXPECT().ListByOrganizer(ctx, "org-1", 20, cursor).Return(nil, nil)
	svc := newEventService(t, repo, seatReader)
	events, err := svc.ListByOrganizer(ctx, "org-1", 20, cursor)
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestOrganizerSummary(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	expected := &domain.OrganizerSummary{
		AvailableToCollect: 575000,
		ConfirmedTotal:     4270615,
		PaidOutTotal:       3695615,
		CollectableEvents:  2,
	}
	repo.EXPECT().OrganizerSummary(ctx, "org-1").Return(expected, nil)
	svc := newEventService(t, repo, seatReader)
	got, err := svc.OrganizerSummary(ctx, "org-1")
	require.NoError(t, err)
	assert.Equal(t, expected, got)
}

// TestCreateEvent_DefaultCategoryIsOther covers the compatibility contract:
// a payload that omits category must still create an event, tagged "other".
func TestCreateEvent_DefaultCategoryIsOther(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{*fixtures.NewTestTicketType(fixtures.WithTicketTypeQuantity(10))}

	var created *domain.Event
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).
		Run(func(_ context.Context, event *domain.Event) { created = event }).
		Return(nil)
	repo.EXPECT().CreateTicketTypes(ctx, mock.Anything).Return(nil)
	svc := newEventService(t, repo, seatReader)

	ev, err := svc.CreateEvent(ctx, "org-1", "E", "d", "", "V", "A", 100, start, start.Add(time.Hour), types)
	require.NoError(t, err)
	assert.Equal(t, domain.DefaultEventCategory, ev.Category)
	require.NotNil(t, created)
	assert.Equal(t, domain.DefaultEventCategory, created.Category)
}

// TestCreateEvent_NormalizesCategory: the wire value is trimmed and lowercased
// before it is stored.
func TestCreateEvent_NormalizesCategory(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{*fixtures.NewTestTicketType(fixtures.WithTicketTypeQuantity(10))}

	var created *domain.Event
	repo.EXPECT().CreateEvent(ctx, mock.AnythingOfType("*domain.Event")).
		Run(func(_ context.Context, event *domain.Event) { created = event }).
		Return(nil)
	repo.EXPECT().CreateTicketTypes(ctx, mock.Anything).Return(nil)
	svc := newEventService(t, repo, seatReader)

	ev, err := svc.CreateEvent(ctx, "org-1", "E", "d", " Music ", "V", "A", 100, start, start.Add(time.Hour), types)
	require.NoError(t, err)
	assert.Equal(t, "music", ev.Category)
	require.NotNil(t, created)
	assert.Equal(t, "music", created.Category)
}

func TestCreateEvent_InvalidCategory(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	start := time.Now().Add(24 * time.Hour)
	types := []domain.TicketType{*fixtures.NewTestTicketType(fixtures.WithTicketTypeQuantity(10))}
	svc := newEventService(t, repo, seatReader)

	_, err := svc.CreateEvent(ctx, "org-1", "E", "d", "party", "V", "A", 100, start, start.Add(time.Hour), types)
	assert.ErrorIs(t, err, domain.ErrEventInvalidCategory)
}

// TestUpdateEvent_EmptyCategoryPreservesExisting: a legacy/partial update body
// that omits category must not wipe what the organizer already chose.
func TestUpdateEvent_EmptyCategoryPreservesExisting(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusDraft),
		fixtures.WithEventOrganizerID("org-1"),
	)
	event.Category = "festival"
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	svc := newEventService(t, repo, seatReader)

	updated, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "", start, start.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, "festival", updated.Category)
}

// TestUpdateEvent_EmptyCategoryDefaultsEmptyRowToOther covers rows written
// before the column existed: an empty stored category becomes "other" rather
// than staying blank.
func TestUpdateEvent_EmptyCategoryDefaultsEmptyRowToOther(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusDraft),
		fixtures.WithEventOrganizerID("org-1"),
	)
	event.Category = ""
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	svc := newEventService(t, repo, seatReader)

	updated, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "", start, start.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, domain.DefaultEventCategory, updated.Category)
}

func TestUpdateEvent_UpdatesCategory(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusDraft),
		fixtures.WithEventOrganizerID("org-1"),
	)
	event.Category = "festival"
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	repo.EXPECT().UpdateEvent(ctx, mock.AnythingOfType("*domain.Event")).Return(nil)
	svc := newEventService(t, repo, seatReader)

	updated, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", " Workshop ", start, start.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, "workshop", updated.Category)
}

func TestUpdateEvent_InvalidCategory(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	event := fixtures.NewTestEvent(
		fixtures.WithEventStatus(sdomain.EventStatusDraft),
		fixtures.WithEventOrganizerID("org-1"),
	)
	event.Category = "music"
	start := time.Now().Add(24 * time.Hour)
	repo.EXPECT().FindEventByID(ctx, event.ID).Return(event, nil)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.UpdateEvent(ctx, event.ID, "org-1", "New", "d", "nope", start, start.Add(time.Hour))
	assert.ErrorIs(t, err, domain.ErrEventInvalidCategory)
}
