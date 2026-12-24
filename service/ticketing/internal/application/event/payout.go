package event

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// supportedBankCodes is the set of Indonesian banks Xendit supports for local
// IDR payouts. Stored without the ID_ channel prefix; the payment service maps
// it to the gateway channel code.
var supportedBankCodes = map[string]struct{}{
	"BCA":     {},
	"BNI":     {},
	"BRI":     {},
	"MANDIRI": {},
	"PERMATA": {},
	"CIMB":    {},
	"MAYBANK": {},
}

func normalizeBankCode(code string) (string, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if _, ok := supportedBankCodes[code]; !ok {
		return "", false
	}
	return code, true
}

func validAccountNumber(number string) bool {
	if len(number) < 5 || len(number) > 20 {
		return false
	}
	for _, r := range number {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *EventService) GetPayoutAccount(
	ctx context.Context,
	organizerID string,
) (*domain.OrganizerPayoutAccount, error) {
	acct, err := s.repo.FindPayoutAccount(ctx, organizerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPayoutAccountAbsent
	}
	if err != nil {
		return nil, err
	}
	return acct, nil
}

func (s *EventService) SetPayoutAccount(
	ctx context.Context,
	organizerID, bankCode, accountNumber, holderName string,
) (*domain.OrganizerPayoutAccount, error) {
	code, ok := normalizeBankCode(bankCode)
	number := strings.TrimSpace(accountNumber)
	holder := strings.TrimSpace(holderName)
	if !ok || !validAccountNumber(number) || holder == "" {
		return nil, domain.ErrInvalidPayoutBank
	}

	acct := &domain.OrganizerPayoutAccount{
		OrganizerID:           organizerID,
		BankCode:              code,
		BankAccountNumber:     number,
		BankAccountHolderName: holder,
	}
	if err := s.repo.UpsertPayoutAccount(ctx, acct); err != nil {
		return nil, err
	}
	return acct, nil
}

func (s *EventService) RequestPayout(
	ctx context.Context,
	eventID, organizerID string,
) (*domain.EventPayoutAttempt, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.OrganizerID != organizerID {
		return nil, domain.ErrNotEventOwner
	}
	if event.Status != sdomain.EventStatusPublished {
		return nil, domain.ErrEventNotPayoutable
	}

	now := time.Now()
	if !now.After(event.EndAt) {
		return nil, domain.ErrEventNotEnded
	}
	if now.Before(event.EndAt.Add(s.holdWindow)) {
		return nil, domain.ErrPayoutHoldWindowActive
	}

	attempts, err := s.repo.ListPayoutAttempts(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range attempts {
		switch a.Status {
		case sdomain.PayoutStatusRejected:
			return nil, domain.ErrPayoutRejected
		case sdomain.PayoutStatusPending, sdomain.PayoutStatusNeedsProof, sdomain.PayoutStatusUnderReview:
			return nil, domain.ErrPayoutInFlight
		}
	}

	acct, err := s.repo.FindPayoutAccount(ctx, organizerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPayoutAccountAbsent
	}
	if err != nil {
		return nil, err
	}

	collectable := s.repo.CollectableRupiah(ctx, event.ID)

	attempt := &domain.EventPayoutAttempt{
		ID:                    uuid.NewString(),
		EventID:               event.ID,
		OrganizerID:           organizerID,
		BankCode:              acct.BankCode,
		BankAccountNumber:     acct.BankAccountNumber,
		BankAccountHolderName: acct.BankAccountHolderName,
		Status:                sdomain.PayoutStatusPending,
		AmountRupiah:          collectable,
		RequestedAt:           now,
	}

	reasons, err := s.reviewTriggers(ctx, event, collectable)
	if err != nil {
		return nil, err
	}
	if len(reasons) > 0 {
		attempt.Status = sdomain.PayoutStatusNeedsProof
		attempt.ReviewReasons = reasons
	}

	applied, err := s.repo.RequestPayout(ctx, attempt, func(attemptNo int) any {
		return s.payoutRequestedPayload(event, attempt, attemptNo)
	})
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrPayoutInFlight
	}
	return attempt, nil
}

func (s *EventService) reviewTriggers(ctx context.Context, event *domain.Event, collectableRupiah int64) ([]string, error) {
	reasons := make([]string, 0, 3)

	open, err := s.repo.CountOpenComplaints(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	if open > 0 {
		reasons = append(reasons, domain.ReviewReasonComplaint)
	}

	prior, err := s.repo.CountPaidOutAttemptsByOrganizer(ctx, event.OrganizerID)
	if err != nil {
		return nil, err
	}
	if prior == 0 {
		reasons = append(reasons, domain.ReviewReasonFirstPayout)
	}

	if s.highPayoutThreshold > 0 {
		if collectableRupiah >= s.highPayoutThreshold {
			reasons = append(reasons, domain.ReviewReasonHighAmount)
		}
	}
	return reasons, nil
}

func (s *EventService) payoutRequestedPayload(
	event *domain.Event,
	attempt *domain.EventPayoutAttempt,
	attemptNo int,
) sdomain.PayoutRequested {
	return sdomain.PayoutRequested{
		EventID:               event.ID,
		OrganizerID:           attempt.OrganizerID,
		PayoutID:              attempt.ID,
		Attempt:               attemptNo,
		BankCode:              attempt.BankCode,
		BankAccountNumber:     attempt.BankAccountNumber,
		BankAccountHolderName: attempt.BankAccountHolderName,
		At:                    attempt.RequestedAt,
	}
}

func (s *EventService) SubmitPayoutProof(
	ctx context.Context,
	eventID, organizerID, clarification string,
	images []domain.PayoutProofImage,
) (*domain.PayoutEvidence, error) {
	clarification = strings.TrimSpace(clarification)
	if clarification == "" || len(images) == 0 || len(images) > MaxProofImages {
		return nil, domain.ErrPayoutProofInvalid
	}

	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.OrganizerID != organizerID {
		return nil, domain.ErrNotEventOwner
	}

	attempt, err := s.latestAttempt(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	if attempt == nil || attempt.Status != sdomain.PayoutStatusNeedsProof {
		return nil, domain.ErrPayoutNotAwaitingProof
	}

	keys := make([]string, 0, len(images))
	for _, img := range images {
		ext, ok := allowedImageTypes[img.ContentType]
		if !ok {
			return nil, domain.ErrImageUnsupported
		}
		if img.Size <= 0 || img.Size > MaxImageBytes {
			return nil, domain.ErrImageTooLarge
		}
		key := fmt.Sprintf("payout-evidence/%s/%s/%s.%s",
			event.ID, attempt.ID, uuid.NewString(), ext)
		if err := s.images.Upload(ctx, key, img.Body, img.Size, img.ContentType); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}

	evidence := &domain.PayoutEvidence{
		AttemptID:     attempt.ID,
		EventID:       event.ID,
		OrganizerID:   organizerID,
		Clarification: clarification,
		ImageKeys:     keys,
	}
	if err := s.repo.AttachPayoutEvidence(ctx, evidence); err != nil {
		return nil, err
	}
	return evidence, nil
}

func (s *EventService) GetEventPayout(
	ctx context.Context,
	eventID, organizerID string,
) (*domain.EventPayoutSummary, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	if event.OrganizerID != organizerID {
		return nil, domain.ErrNotEventOwner
	}
	return s.eventPayoutSummary(ctx, event)
}

func (s *EventService) GetEventPayoutAsAdmin(
	ctx context.Context,
	eventID string,
) (*domain.EventPayoutSummary, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}
	return s.eventPayoutSummary(ctx, event)
}

func (s *EventService) eventPayoutSummary(
	ctx context.Context,
	event *domain.Event,
) (*domain.EventPayoutSummary, error) {
	summary, err := s.repo.PayoutSummary(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	summary.CollectableRupiah = s.repo.CollectableRupiah(ctx, event.ID)
	complaints, err := s.repo.ListComplaints(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	evidence, err := s.repo.ListPayoutEvidence(ctx, event.ID)
	if err != nil {
		return nil, err
	}

	open := 0
	for _, c := range complaints {
		if c.Status == domain.ComplaintStatusOpen {
			open++
		}
	}
	summary.Complaints = complaints
	summary.OpenComplaintsCount = open
	summary.EvidenceSubmissions = evidence
	summary.HoldWindowEndsAt = event.EndAt.Add(s.holdWindow)
	summary.PayoutEligible = s.payoutEligible(event, summary)
	return summary, nil
}

func (s *EventService) payoutEligible(event *domain.Event, summary *domain.EventPayoutSummary) bool {
	if event.Status != sdomain.EventStatusPublished {
		return false
	}
	if time.Now().Before(event.EndAt.Add(s.holdWindow)) {
		return false
	}
	if n := len(summary.AttemptsList); n > 0 {
		switch summary.AttemptsList[n-1].Status {
		case sdomain.PayoutStatusPending,
			sdomain.PayoutStatusNeedsProof,
			sdomain.PayoutStatusUnderReview,
			sdomain.PayoutStatusRejected:
			return false
		}
	}
	return true
}

func (s *EventService) latestAttempt(ctx context.Context, eventID string) (*domain.EventPayoutAttempt, error) {
	attempts, err := s.repo.ListPayoutAttempts(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 {
		return nil, nil
	}
	latest := attempts[len(attempts)-1]
	return &latest, nil
}

// HandlePayoutCompleted applies the gateway result to one payout attempt. It
// is idempotent: only a pending attempt is updated.
func (s *EventService) HandlePayoutCompleted(
	ctx context.Context,
	evt sdomain.PayoutCompleted,
) error {
	status := sdomain.PayoutStatus(evt.Status)
	if status != sdomain.PayoutStatusPaidOut && status != sdomain.PayoutStatusFailed {
		return fmt.Errorf("invalid payout status %q", evt.Status)
	}
	_, err := s.repo.SetPayoutResult(
		ctx, evt.EventID, evt.Attempt, status, evt.AmountRupiah, evt.ProviderRef, evt.Reason,
	)
	return err
}

func (s *EventService) ListAdminPayouts(
	ctx context.Context,
	status string,
	limit int,
) ([]domain.AdminPayoutRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.repo.ListPayoutAttemptsForAdmin(ctx, status, limit)
}

func (s *EventService) ApprovePayout(
	ctx context.Context,
	eventID, adminID string,
) (*domain.EventPayoutAttempt, error) {
	event, attempt, err := s.underReviewAttempt(ctx, eventID)
	if err != nil {
		return nil, err
	}

	applied, err := s.repo.ApprovePayoutAttempt(ctx, event.ID, attempt.Attempt,
		domain.ReviewDecision{Reasons: attempt.ReviewReasons, AdminID: adminID},
		s.payoutRequestedPayload(event, attempt, attempt.Attempt))
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrPayoutNotUnderReview
	}
	attempt.Status = sdomain.PayoutStatusPending
	return attempt, nil
}

func (s *EventService) RequestPayoutProof(
	ctx context.Context,
	eventID, adminID, note string,
) (*domain.EventPayoutAttempt, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return nil, domain.ErrPayoutReviewNoteEmpty
	}
	event, attempt, err := s.underReviewAttempt(ctx, eventID)
	if err != nil {
		return nil, err
	}

	applied, err := s.repo.ReturnPayoutAttemptForProof(ctx, event.ID, attempt.Attempt,
		domain.ReviewDecision{Reasons: attempt.ReviewReasons, Note: note, AdminID: adminID})
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrPayoutNotUnderReview
	}
	attempt.Status = sdomain.PayoutStatusNeedsProof
	attempt.ReviewNote = note
	return attempt, nil
}

func (s *EventService) RejectPayout(
	ctx context.Context,
	eventID, adminID, reason string,
) (*domain.EventPayoutAttempt, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, domain.ErrPayoutReviewNoteEmpty
	}
	event, attempt, err := s.underReviewAttempt(ctx, eventID)
	if err != nil {
		return nil, err
	}

	bookers, err := s.repo.ListBookerEmails(ctx, event.ID, []string{"confirmed", "pending"})
	if err != nil {
		return nil, err
	}

	applied, err := s.repo.RejectPayoutAttempt(ctx, event.ID, attempt.Attempt,
		domain.ReviewDecision{Reasons: attempt.ReviewReasons, Note: reason, AdminID: adminID},
		bookers,
		sdomain.EventCancelled{
			EventID:      event.ID,
			At:           time.Now(),
			EventTitle:   event.Title,
			EventVenue:   event.VenueName,
			EventStartAt: event.StartAt,
			Bookers:      bookers,
		})
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrPayoutNotUnderReview
	}
	attempt.Status = sdomain.PayoutStatusRejected
	attempt.ReviewNote = reason
	event.Status = sdomain.EventStatusCancelled
	return attempt, nil
}

func (s *EventService) underReviewAttempt(
	ctx context.Context,
	eventID string,
) (*domain.Event, *domain.EventPayoutAttempt, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, nil, domain.ErrEventNotFound
	}
	attempt, err := s.latestAttempt(ctx, eventID)
	if err != nil {
		return nil, nil, err
	}
	if attempt == nil || attempt.Status != sdomain.PayoutStatusUnderReview {
		return nil, nil, domain.ErrPayoutNotUnderReview
	}
	return event, attempt, nil
}

func (s *EventService) RetryPayoutAsAdmin(
	ctx context.Context,
	eventID string,
) (*domain.EventPayoutAttempt, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}

	summary, err := s.repo.PayoutSummary(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	if summary.Status != sdomain.PayoutStatusFailed {
		return nil, domain.ErrPayoutNotRetryable
	}

	collectable := s.repo.CollectableRupiah(ctx, event.ID)
	if collectable <= 0 {
		return nil, domain.ErrPayoutNoEarnings
	}

	acct, err := s.repo.FindPayoutAccount(ctx, event.OrganizerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPayoutAccountAbsent
	}
	if err != nil {
		return nil, err
	}

	attempt := &domain.EventPayoutAttempt{
		ID:                    uuid.NewString(),
		EventID:               event.ID,
		OrganizerID:           event.OrganizerID,
		BankCode:              acct.BankCode,
		BankAccountNumber:     acct.BankAccountNumber,
		BankAccountHolderName: acct.BankAccountHolderName,
		Status:                sdomain.PayoutStatusPending,
		AmountRupiah:          collectable,
		RequestedAt:           time.Now(),
	}

	applied, err := s.repo.RequestPayout(ctx, attempt, func(attemptNo int) any {
		return s.payoutRequestedPayload(event, attempt, attemptNo)
	})
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, domain.ErrPayoutInFlight
	}
	return attempt, nil
}
