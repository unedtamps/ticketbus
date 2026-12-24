package event_test

import (
	"context"
	"strings"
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

func endedEvent() *domain.Event {
	return &domain.Event{
		ID:          "evt-1",
		OrganizerID: "org-1",
		Status:      sdomain.EventStatusPublished,
		EndAt:       time.Now().Add(-time.Hour),
	}
}

func payoutAccount() *domain.OrganizerPayoutAccount {
	return &domain.OrganizerPayoutAccount{
		OrganizerID:           "org-1",
		BankCode:              "BCA",
		BankAccountNumber:     "1234567890",
		BankAccountHolderName: "Budi",
	}
}

// stubCleanPayoutGate removes every risk trigger: no complaints, the organizer
// has been paid out before, and the collectable amount is below the threshold.
func stubCleanPayoutGate(repo *mocks.MockEventRepository, ctx context.Context, eventID, organizerID string) {
	repo.On("ListPayoutAttempts", ctx, eventID).Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("CountOpenComplaints", ctx, eventID).Return(0, nil)
	repo.On("CountPaidOutAttemptsByOrganizer", ctx, organizerID).Return(1, nil)
	// Read once per request: the same value fills the attempt and feeds the
	// high-amount trigger.
	repo.On("CollectableRupiah", ctx, eventID).Return(int64(250_000)).Once()
}

func TestRequestPayout_Success(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	stubCleanPayoutGate(repo, ctx, "evt-1", "org-1")
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	var captured *domain.EventPayoutAttempt
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"),
		mock.AnythingOfType("func(int) interface {}")).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*domain.EventPayoutAttempt)
			// The repository allocates the attempt number; the payload builder
			// receives it.
			payload := args.Get(2).(func(int) any)(3)
			req, ok := payload.(sdomain.PayoutRequested)
			require.True(t, ok)
			assert.Equal(t, 3, req.Attempt)
			assert.Equal(t, "evt-1", req.EventID)
			assert.Equal(t, "BCA", req.BankCode)
			assert.Equal(t, "1234567890", req.BankAccountNumber)
		}).
		Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusPending, payout.Status)
	assert.Empty(t, payout.ReviewReasons)
	// A clean request is not held, so it must already carry the amount the
	// gateway will send instead of a placeholder 0.
	assert.Equal(t, int64(250_000), payout.AmountRupiah)
	assert.Equal(t, "BCA", payout.BankCode)
	assert.Equal(t, "1234567890", payout.BankAccountNumber)
	assert.Equal(t, "Budi", payout.BankAccountHolderName)
	assert.NotEmpty(t, payout.ID)
	require.NotNil(t, captured)
	assert.Equal(t, payout.ID, captured.ID)
}

// TestRequestPayout_FirstPayoutHeldForProof covers trigger 2: an organizer's
// very first payout needs proof and admin review, never the gateway.
func TestRequestPayout_FirstPayoutHeldForProof(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("CountOpenComplaints", ctx, "evt-1").Return(0, nil)
	repo.On("CountPaidOutAttemptsByOrganizer", ctx, "org-1").Return(0, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(0)).Once()
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"), mock.Anything).
		Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusNeedsProof, payout.Status)
	assert.Equal(t, []string{domain.ReviewReasonFirstPayout}, payout.ReviewReasons)
}

// TestRequestPayout_ComplaintHeldForProof covers trigger 1: an open buyer
// complaint holds the money until an admin looks at it.
func TestRequestPayout_ComplaintHeldForProof(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("CountOpenComplaints", ctx, "evt-1").Return(2, nil)
	repo.On("CountPaidOutAttemptsByOrganizer", ctx, "org-1").Return(3, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(0)).Once()
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"), mock.Anything).
		Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusNeedsProof, payout.Status)
	assert.Equal(t, []string{domain.ReviewReasonComplaint}, payout.ReviewReasons)
}

// TestRequestPayout_HighAmountHeldForProof covers trigger 3.
func TestRequestPayout_HighAmountHeldForProof(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("CountOpenComplaints", ctx, "evt-1").Return(0, nil)
	repo.On("CountPaidOutAttemptsByOrganizer", ctx, "org-1").Return(2, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(10_000_000)).Once()
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"), mock.Anything).
		Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusNeedsProof, payout.Status)
	assert.Equal(t, []string{domain.ReviewReasonHighAmount}, payout.ReviewReasons)
	// A held attempt must still show its amount: it is what the admin reviews
	// and what the gateway sends once approved.
	assert.Equal(t, int64(10_000_000), payout.AmountRupiah)
}

// TestRequestPayout_AllTriggersRecorded keeps the reasons ordered and complete
// when several triggers fire together.
func TestRequestPayout_AllTriggersRecorded(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("CountOpenComplaints", ctx, "evt-1").Return(1, nil)
	repo.On("CountPaidOutAttemptsByOrganizer", ctx, "org-1").Return(0, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(99_000_000)).Once()
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"), mock.Anything).
		Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusNeedsProof, payout.Status)
	assert.Equal(t, []string{
		domain.ReviewReasonComplaint,
		domain.ReviewReasonFirstPayout,
		domain.ReviewReasonHighAmount,
	}, payout.ReviewReasons)
}

// TestRequestPayout_HoldWindowActive keeps the money put while buyers can still
// complain.
func TestRequestPayout_HoldWindowActive(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	ev := endedEvent()
	ev.EndAt = time.Now().Add(-time.Minute)
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)

	svc := eventServiceWithHold(t, repo, seatReader, time.Hour)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrPayoutHoldWindowActive)
}

// TestRequestPayout_RejectedEvent refuses a payout an admin already rejected.
func TestRequestPayout_RejectedEvent(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{Attempt: 1, Status: sdomain.PayoutStatusRejected},
	}, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrPayoutRejected)
}

// TestRequestPayout_NeedsProofInFlight blocks a second request while the first
// one waits for the organizer's proof.
func TestRequestPayout_NeedsProofInFlight(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{Attempt: 1, Status: sdomain.PayoutStatusNeedsProof},
	}, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrPayoutInFlight)
}

func TestRequestPayout_NotOwner(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "someone-else")
	assert.ErrorIs(t, err, domain.ErrNotEventOwner)
}

func TestRequestPayout_NotEnded(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	ev := endedEvent()
	ev.EndAt = time.Now().Add(time.Hour)
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrEventNotEnded)
}

func TestRequestPayout_NotPublished(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	ev := endedEvent()
	ev.Status = sdomain.EventStatusCancelled
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrEventNotPayoutable)
}

func TestRequestPayout_NoAccount(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{}, nil)
	repo.On("FindPayoutAccount", ctx, "org-1").Return(nil, pgx.ErrNoRows)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrPayoutAccountAbsent)
}

func TestRequestPayout_AlreadyInFlight(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	stubCleanPayoutGate(repo, ctx, "evt-1", "org-1")
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	repo.On("RequestPayout", ctx, mock.Anything, mock.Anything).Return(false, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.RequestPayout(ctx, "evt-1", "org-1")
	assert.ErrorIs(t, err, domain.ErrPayoutInFlight)
}

// TestRetryPayoutAsAdmin_StampsCollectableAmount proves a retry records what it
// will send, so the attempt is not a 0-amount row while it is in flight.
func TestRetryPayoutAsAdmin_StampsCollectableAmount(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("PayoutSummary", ctx, "evt-1").Return(&domain.EventPayoutSummary{
		EventID: "evt-1",
		Status:  sdomain.PayoutStatusFailed,
	}, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(400_000)).Once()
	repo.On("FindPayoutAccount", ctx, "org-1").Return(payoutAccount(), nil)
	var captured *domain.EventPayoutAttempt
	repo.On("RequestPayout", ctx, mock.AnythingOfType("*domain.EventPayoutAttempt"), mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*domain.EventPayoutAttempt)
		}).Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	payout, err := svc.RetryPayoutAsAdmin(ctx, "evt-1")
	require.NoError(t, err)

	assert.Equal(t, sdomain.PayoutStatusPending, payout.Status)
	assert.Equal(t, int64(400_000), payout.AmountRupiah)
	require.NotNil(t, captured)
	assert.Equal(t, int64(400_000), captured.AmountRupiah)
}

// TestGetEventPayoutAsAdmin_ReportsCollectableAmount covers legacy attempts
// whose stored amount_rupiah is NULL: the detail view still tells the admin what
// a payout would send.
func TestGetEventPayoutAsAdmin_ReportsCollectableAmount(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("PayoutSummary", ctx, "evt-1").Return(&domain.EventPayoutSummary{
		EventID:  "evt-1",
		Status:   sdomain.PayoutStatusNeedsProof,
		Attempts: 1,
		AttemptsList: []domain.EventPayoutAttempt{{
			ID: "pay-1", EventID: "evt-1", Attempt: 1,
			Status: sdomain.PayoutStatusNeedsProof,
		}},
	}, nil)
	repo.On("CollectableRupiah", ctx, "evt-1").Return(int64(750_000)).Once()
	repo.On("ListComplaints", ctx, "evt-1").Return([]domain.EventComplaint{}, nil)
	repo.On("ListPayoutEvidence", ctx, "evt-1").Return([]domain.PayoutEvidence{}, nil)

	svc := newEventService(t, repo, seatReader)
	summary, err := svc.GetEventPayoutAsAdmin(ctx, "evt-1")
	require.NoError(t, err)

	assert.Equal(t, int64(750_000), summary.CollectableRupiah)
	assert.Equal(t, int64(0), summary.AmountRupiah, "nothing was paid out yet")
}

func TestSetPayoutAccount_Validates(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	svc := newEventService(t, repo, seatReader)

	cases := []struct {
		name, bank, number, holder string
	}{
		{"unknown bank", "XXX", "1234567890", "Budi"},
		{"short number", "BCA", "123", "Budi"},
		{"non numeric", "BCA", "12345abc", "Budi"},
		{"empty holder", "BCA", "1234567890", " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.SetPayoutAccount(ctx, "org-1", tc.bank, tc.number, tc.holder)
			assert.ErrorIs(t, err, domain.ErrInvalidPayoutBank)
		})
	}
}

func TestSetPayoutAccount_NormalizesBank(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.On("UpsertPayoutAccount", ctx, mock.MatchedBy(func(a *domain.OrganizerPayoutAccount) bool {
		return a.OrganizerID == "org-1" && a.BankCode == "BCA" &&
			a.BankAccountNumber == "1234567890" && a.BankAccountHolderName == "Budi"
	})).Return(nil)

	svc := newEventService(t, repo, seatReader)
	acct, err := svc.SetPayoutAccount(ctx, "org-1", " bca ", "1234567890", " Budi ")
	require.NoError(t, err)
	assert.Equal(t, "BCA", acct.BankCode)
}

func TestHandlePayoutCompleted_Applied(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()
	repo.On("SetPayoutResult", ctx, "evt-1", 2,
		sdomain.PayoutStatusPaidOut, int64(25000), "dis-1", "").Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	err := svc.HandlePayoutCompleted(ctx, sdomain.PayoutCompleted{
		EventID: "evt-1", Attempt: 2, Status: "paid_out",
		AmountRupiah: 25000, ProviderRef: "dis-1",
	})
	assert.NoError(t, err)
}

func TestHandlePayoutCompleted_RejectsUnknownStatus(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	svc := newEventService(t, repo, seatReader)

	err := svc.HandlePayoutCompleted(context.Background(), sdomain.PayoutCompleted{
		EventID: "evt-1", Attempt: 1, Status: "processing",
	})
	assert.Error(t, err)
}

// underReviewAttemptFixture is a newest-attempt snapshot waiting for an admin.
func underReviewAttemptFixture() []domain.EventPayoutAttempt {
	return []domain.EventPayoutAttempt{{
		ID:            "pay-1",
		EventID:       "evt-1",
		Attempt:       1,
		OrganizerID:   "org-1",
		BankCode:      "BCA",
		Status:        sdomain.PayoutStatusUnderReview,
		ReviewReasons: []string{domain.ReviewReasonFirstPayout},
	}}
}

func TestApprovePayout_ReleasesToPending(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return(underReviewAttemptFixture(), nil)
	repo.On("ApprovePayoutAttempt", ctx, "evt-1", 1, mock.MatchedBy(func(d domain.ReviewDecision) bool {
		return d.AdminID == "admin-1" && len(d.Reasons) == 1
	}), mock.MatchedBy(func(p sdomain.PayoutRequested) bool {
		return p.EventID == "evt-1" && p.PayoutID == "pay-1" && p.Attempt == 1
	})).Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	attempt, err := svc.ApprovePayout(ctx, "evt-1", "admin-1")
	require.NoError(t, err)
	assert.Equal(t, sdomain.PayoutStatusPending, attempt.Status)
}

func TestApprovePayout_NotUnderReview(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{Attempt: 1, Status: sdomain.PayoutStatusPending},
	}, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.ApprovePayout(ctx, "evt-1", "admin-1")
	assert.ErrorIs(t, err, domain.ErrPayoutNotUnderReview)
}

func TestRequestPayoutProof_ReturnsToNeedsProof(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return(underReviewAttemptFixture(), nil)
	repo.On("ReturnPayoutAttemptForProof", ctx, "evt-1", 1, mock.MatchedBy(func(d domain.ReviewDecision) bool {
		return d.AdminID == "admin-1" && d.Note == "attach the venue contract"
	})).Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	attempt, err := svc.RequestPayoutProof(ctx, "evt-1", "admin-1", "attach the venue contract")
	require.NoError(t, err)
	assert.Equal(t, sdomain.PayoutStatusNeedsProof, attempt.Status)
	assert.Equal(t, "attach the venue contract", attempt.ReviewNote)
}

func TestRequestPayoutProof_RequiresNote(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.RequestPayoutProof(context.Background(), "evt-1", "admin-1", "   ")
	assert.ErrorIs(t, err, domain.ErrPayoutReviewNoteEmpty)
}

func TestRejectPayout_CancelsEventWithBookers(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	ev := endedEvent()
	ev.Title = "Festival"
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return(underReviewAttemptFixture(), nil)
	bookers := []sdomain.EventCancelledBooker{{BookingID: "b-1", Email: "buyer@example.com"}}
	repo.On("ListBookerEmails", ctx, "evt-1", []string{"confirmed", "pending"}).Return(bookers, nil)
	repo.On("RejectPayoutAttempt", ctx, "evt-1", 1,
		mock.MatchedBy(func(d domain.ReviewDecision) bool {
			return d.AdminID == "admin-1" && d.Note == "event did not happen"
		}),
		bookers,
		mock.MatchedBy(func(p sdomain.EventCancelled) bool {
			return p.EventID == "evt-1" && len(p.Bookers) == 1
		})).Return(true, nil)

	svc := newEventService(t, repo, seatReader)
	attempt, err := svc.RejectPayout(ctx, "evt-1", "admin-1", "event did not happen")
	require.NoError(t, err)
	assert.Equal(t, sdomain.PayoutStatusRejected, attempt.Status)
	assert.Equal(t, "event did not happen", attempt.ReviewNote)
}

func TestRejectPayout_RequiresReason(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.RejectPayout(context.Background(), "evt-1", "admin-1", "")
	assert.ErrorIs(t, err, domain.ErrPayoutReviewNoteEmpty)
}

func TestSubmitPayoutProof_Success(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	images := mocks.NewMockImageStorage(t)
	ctx := context.Background()

	ev := endedEvent()
	repo.On("FindEventByID", ctx, "evt-1").Return(ev, nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{ID: "pay-1", EventID: "evt-1", Attempt: 1, Status: sdomain.PayoutStatusNeedsProof},
	}, nil)
	images.On("Upload", ctx, mock.MatchedBy(func(key string) bool {
		return strings.HasPrefix(key, "payout-evidence/evt-1/pay-1/")
	}), mock.Anything, int64(3), "image/png").Return(nil)
	var saved *domain.PayoutEvidence
	repo.On("AttachPayoutEvidence", ctx, mock.AnythingOfType("*domain.PayoutEvidence")).
		Run(func(args mock.Arguments) {
			saved = args.Get(1).(*domain.PayoutEvidence)
			saved.ID = "ev-1"
		}).Return(nil)

	svc := newEventServiceWithImages(t, repo, seatReader, images)
	evidence, err := svc.SubmitPayoutProof(ctx, "evt-1", "org-1", "Signed contract and venue photos",
		[]domain.PayoutProofImage{{ContentType: "image/png", Size: 3, Body: strings.NewReader("img")}})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Equal(t, "ev-1", evidence.ID)
	assert.Len(t, saved.ImageKeys, 1)
}

func TestSubmitPayoutProof_RejectsWrongContentType(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{ID: "pay-1", EventID: "evt-1", Attempt: 1, Status: sdomain.PayoutStatusNeedsProof},
	}, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.SubmitPayoutProof(ctx, "evt-1", "org-1", "proof",
		[]domain.PayoutProofImage{{ContentType: "application/pdf", Size: 3, Body: strings.NewReader("pdf")}})
	assert.ErrorIs(t, err, domain.ErrImageUnsupported)
}

func TestSubmitPayoutProof_RequiresClarification(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	svc := newEventService(t, repo, seatReader)

	_, err := svc.SubmitPayoutProof(context.Background(), "evt-1", "org-1", " ",
		[]domain.PayoutProofImage{{ContentType: "image/png", Size: 3, Body: strings.NewReader("img")}})
	assert.ErrorIs(t, err, domain.ErrPayoutProofInvalid)
}

func TestSubmitPayoutProof_AttemptNotAwaitingProof(t *testing.T) {
	repo := mocks.NewMockEventRepository(t)
	seatReader := mocks.NewMockSeatReader(t)
	ctx := context.Background()

	repo.On("FindEventByID", ctx, "evt-1").Return(endedEvent(), nil)
	repo.On("ListPayoutAttempts", ctx, "evt-1").Return([]domain.EventPayoutAttempt{
		{ID: "pay-1", EventID: "evt-1", Attempt: 1, Status: sdomain.PayoutStatusPending},
	}, nil)

	svc := newEventService(t, repo, seatReader)
	_, err := svc.SubmitPayoutProof(ctx, "evt-1", "org-1", "proof",
		[]domain.PayoutProofImage{{ContentType: "image/png", Size: 3, Body: strings.NewReader("img")}})
	assert.ErrorIs(t, err, domain.ErrPayoutNotAwaitingProof)
}
