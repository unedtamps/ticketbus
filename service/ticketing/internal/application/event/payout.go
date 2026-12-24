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

// GetPayoutAccount returns the organizer's saved payout destination.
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

// SetPayoutAccount creates or updates the organizer's payout destination.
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

// RequestPayout validates the event's eligibility and applies the risk-tiered
// payout gate.
//
// The request is only accepted once the event ended and the buyer complaint
// window closed. One attempt may be in flight (pending, needs_proof,
// under_review) and a rejected event cannot be paid out at all. Three triggers
// hold the payout for proof and admin review:
//
//  1. an open buyer complaint,
//  2. the organizer's first payout ever,
//  3. a collectable amount at or above the high-amount threshold.
//
// Without a trigger the attempt goes straight to the gateway: it is inserted as
// pending together with its payout.requested outbox row. With a trigger it is
// inserted as needs_proof and nothing is emitted until an admin approves. Either
// way the attempt snapshots the collectable amount, so a request that is still in
// flight or held already shows what it will send.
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
	// Buyers can still complain until end_at + holdWindow; the money stays put
	// until then.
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

	// What this attempt actually sends. It is also the high-amount trigger's
	// input, so it is read once per request and reused.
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

	// The attempt number is allocated by the repository inside the same
	// transaction as the insert, so the payload is built once it is known. The
	// repository only emits it when the attempt cleared the gate.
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

// reviewTriggers returns every risk trigger that applies to a payout request.
// The reasons are ordered as they are evaluated so the admin queue reads
// consistently. collectableRupiah is the amount the caller already read, so the
// ledger is not queried twice for one request.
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

// payoutRequestedPayload builds the outbox payload for one attempt. The bank
// destination is snapshotted, so a later account change never rewrites history.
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

// SubmitPayoutProof stores the organizer's proof for a held attempt and moves it
// to admin review. The images go to object storage under the attempt's evidence
// prefix; the submission row keeps the keys, so URLs are resolved on read.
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

// GetEventPayout returns the aggregated payout state for an event owned by the
// organizer, including complaints and proof submissions.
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

// GetEventPayoutAsAdmin is the admin view of an event's payout state; it is the
// same summary without the ownership check.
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

// eventPayoutSummary loads the aggregate payout state, its complaints, its proof
// submissions, and whether the organizer may request a payout right now.
func (s *EventService) eventPayoutSummary(
	ctx context.Context,
	event *domain.Event,
) (*domain.EventPayoutSummary, error) {
	summary, err := s.repo.PayoutSummary(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	// Legacy attempts store amount_rupiah as NULL, so a held or in-flight
	// attempt would read as 0. The ledger query is the source of truth for what
	// a payout would send, so the detail view reports it alongside the attempts.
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

// payoutEligible mirrors the RequestPayout guards so the organizer's screen can
// enable or explain the button without a failed request.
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

// latestAttempt returns the newest payout attempt of an event, or nil when the
// event has none.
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

// ListAdminPayouts returns the admin payout queue: the newest attempt of every
// event that has one, optionally filtered by status (status=under_review is the
// review queue).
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

// ApprovePayout releases a held payout: under_review → pending, the event's open
// complaints are dismissed, and the payout.requested outbox row is written in
// the same transaction.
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

// RequestPayoutProof sends a held payout back to the organizer: under_review →
// needs_proof, with the admin's note stored on the attempt and on the latest
// evidence submission so it sits next to what was uploaded.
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

// RejectPayout refuses a held payout: under_review → rejected, the event's open
// complaints are upheld, the event is cancelled, and event.cancelled is written
// to the outbox with the snapshotted bookers so the payment service refunds
// every confirmed buyer.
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

// underReviewAttempt resolves the event and its newest attempt, which must be
// waiting for an admin verdict.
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

// RetryPayoutAsAdmin creates the next payout attempt for an event on an
// admin's decision. It reuses the organizer's saved payout account and skips
// the owner check, so an attempt stuck in failed can be re-queued without the
// organizer having to act. The repo still enforces one attempt in flight.
func (s *EventService) RetryPayoutAsAdmin(
	ctx context.Context,
	eventID string,
) (*domain.EventPayoutAttempt, error) {
	event, err := s.repo.FindEventByID(ctx, eventID)
	if err != nil {
		return nil, domain.ErrEventNotFound
	}

	// Only a failed attempt is retryable. A paid_out attempt already moved the
	// money, and a pending one is still in flight — creating another attempt
	// would pay the organizer twice or duplicate work.
	summary, err := s.repo.PayoutSummary(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	if summary.Status != sdomain.PayoutStatusFailed {
		return nil, domain.ErrPayoutNotRetryable
	}

	// Nothing collectable means the last attempt failed with no_earnings (or
	// every confirmed transaction was already paid out). A retry would create
	// an attempt with amount 0 and fail identically, so it is rejected here —
	// the UI disables the button, and this is the guard for direct API calls.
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
