package event_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain/mocks"
)

// finishedEvent is a published event that started and ended in the past, i.e.
// inside the complaint window when the hold window is zero.
func finishedEvent() *domain.Event {
	now := time.Now()
	return &domain.Event{
		ID:          "evt-1",
		OrganizerID: "org-1",
		Status:      sdomain.EventStatusPublished,
		StartAt:     now.Add(-3 * time.Hour),
		EndAt:       now.Add(-time.Hour),
	}
}

func TestCreateComplaint_Success(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindConfirmedBookingID", ctx, "evt-1", "user-1").Return("booking-1", nil)
	repo.On("CreateComplaint", ctx, mock.AnythingOfType("*domain.EventComplaint")).
		Run(func(args mock.Arguments) {
			c := args.Get(1).(*domain.EventComplaint)
			c.ID = "cmp-1"
		}).Return(nil)

	svc := eventServiceWithHold(t, repo, seatReader, 24*time.Hour)
	complaint, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "event_not_held", "  no show  ")
	require.NoError(t, err)
	assert.Equal(t, "cmp-1", complaint.ID)
	assert.Equal(t, domain.ComplaintStatusOpen, complaint.Status)
	assert.Equal(t, "booking-1", complaint.BookingID)
	assert.Equal(t, "no show", complaint.Description)
}

func TestCreateComplaint_InvalidReason(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.CreateComplaint(context.Background(), "evt-1", "user-1", "boring", "")
	assert.ErrorIs(t, err, domain.ErrComplaintInvalidReason)
}

func TestCreateComplaint_WindowNotOpen(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	ev := finishedEvent()
	ev.StartAt = time.Now().Add(time.Hour)
	ev.EndAt = ev.StartAt.Add(time.Hour)
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "other", "")
	assert.ErrorIs(t, err, domain.ErrComplaintWindowNotOpen)
}

func TestCreateComplaint_WindowClosed(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "other", "")
	assert.ErrorIs(t, err, domain.ErrComplaintWindowClosed)
}

// TestCreateComplaint_HoldWindowExtendsTheWindow shows the window is end_at +
// holdWindow, not end_at.
func TestCreateComplaint_HoldWindowExtendsTheWindow(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindConfirmedBookingID", ctx, "evt-1", "user-1").Return("booking-1", nil)
	repo.On("CreateComplaint", ctx, mock.AnythingOfType("*domain.EventComplaint")).Return(nil)

	svc := eventServiceWithHold(t, repo, seatReader, 24*time.Hour)
	_, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "cancelled_without_refund", "")
	require.NoError(t, err)
}

func TestCreateComplaint_RequiresConfirmedBooking(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindConfirmedBookingID", ctx, "evt-1", "user-1").Return("", pgx.ErrNoRows)

	svc := eventServiceWithHold(t, repo, seatReader, 24*time.Hour)
	_, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "other", "")
	assert.ErrorIs(t, err, domain.ErrComplaintNotEligible)
}

func TestCreateComplaint_Duplicate(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindConfirmedBookingID", ctx, "evt-1", "user-1").Return("booking-1", nil)
	repo.On("CreateComplaint", ctx, mock.AnythingOfType("*domain.EventComplaint")).
		Return(domain.ErrComplaintAlreadyExists)

	svc := eventServiceWithHold(t, repo, seatReader, 24*time.Hour)
	_, err := svc.CreateComplaint(ctx, "evt-1", "user-1", "other", "")
	assert.ErrorIs(t, err, domain.ErrComplaintAlreadyExists)
}

func TestGetComplaintState_CanComplain(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindComplaintByUser", ctx, "evt-1", "user-1").Return(nil, pgx.ErrNoRows)
	repo.On("FindConfirmedBookingID", ctx, "evt-1", "user-1").Return("booking-1", nil)

	svc := eventServiceWithHold(t, repo, seatReader, 24*time.Hour)
	state, err := svc.GetComplaintState(ctx, "evt-1", "user-1")
	require.NoError(t, err)
	assert.True(t, state.CanComplain)
	assert.Nil(t, state.Complaint)
	assert.False(t, state.WindowOpensAt.IsZero())
	assert.False(t, state.WindowClosesAt.IsZero())
}

func TestGetComplaintState_ExistingComplaint(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("FindComplaintByUser", ctx, "evt-1", "user-1").
		Return(&domain.EventComplaint{ID: "cmp-1", Status: domain.ComplaintStatusOpen}, nil)

	svc := newEventService(t, repo, seatReader)
	state, err := svc.GetComplaintState(ctx, "evt-1", "user-1")
	require.NoError(t, err)
	assert.False(t, state.CanComplain)
	require.NotNil(t, state.Complaint)
	assert.Equal(t, "cmp-1", state.Complaint.ID)
}

func TestListEventComplaints_Owner(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("ListComplaints", ctx, "evt-1").
		Return([]domain.EventComplaint{{ID: "cmp-1", Status: domain.ComplaintStatusOpen}}, nil)

	svc := newEventService(t, repo, seatReader)
	complaints, err := svc.ListEventComplaints(ctx, "evt-1", "org-1", false)
	require.NoError(t, err)
	assert.Len(t, complaints, 1)
}

func TestListEventComplaints_NotOwner(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.ListEventComplaints(ctx, "evt-1", "someone-else", false)
	assert.ErrorIs(t, err, domain.ErrNotEventOwner)
}

func TestListEventComplaints_Admin(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(finishedEvent(), nil)
	repo.On("ListComplaints", ctx, "evt-1").Return([]domain.EventComplaint{}, nil)

	svc := newEventService(t, repo, seatReader)
	complaints, err := svc.ListEventComplaints(ctx, "evt-1", "admin-1", true)
	require.NoError(t, err)
	assert.Empty(t, complaints)
}

// TestGetEventPayout_EnrichesSummary proves the organizer screen receives the
// complaint window, the complaint list and the proof rounds in one payload.
func TestGetEventPayout_EnrichesSummary(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	ev := finishedEvent()
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)
	repo.On("PayoutSummary", ctx, "evt-1").Return(&domain.EventPayoutSummary{
		EventID:      "evt-1",
		Status:       sdomain.PayoutStatusNeedsProof,
		Attempts:     1,
		AttemptsList: underReviewAttemptFixture(),
	}, nil)
	repo.On("ListComplaints", ctx, "evt-1").Return([]domain.EventComplaint{
		{ID: "cmp-1", Status: domain.ComplaintStatusOpen},
		{ID: "cmp-2", Status: domain.ComplaintStatusDismissed},
	}, nil)
	repo.On("ListPayoutEvidence", ctx, "evt-1").Return([]domain.PayoutEvidence{
		{ID: "ev-1", Round: 1, ImageKeys: []string{"a.png"}},
	}, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(500_000))

	svc := newEventService(t, repo, seatReader)
	summary, err := svc.GetEventPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)
	assert.Equal(t, 1, summary.OpenComplaintsCount)
	assert.Len(t, summary.Complaints, 2)
	assert.Len(t, summary.EvidenceSubmissions, 1)
	assert.Equal(t, ev.EndAt, summary.HoldWindowEndsAt)
	assert.False(t, summary.PayoutEligible, "an attempt awaiting proof blocks a new request")
}
