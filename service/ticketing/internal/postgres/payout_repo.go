package postgres

import (
	"context"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// UpsertPayoutAccount stores (or replaces) the organizer's payout destination.
func (r *EventRepo) UpsertPayoutAccount(ctx context.Context, acct *domain.OrganizerPayoutAccount) error {
	return r.pool.QueryRow(ctx, `
		INSERT INTO organizer_payout_accounts
			(organizer_id, bank_code, bank_account_number, bank_account_holder_name)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (organizer_id) DO UPDATE SET
			bank_code = EXCLUDED.bank_code,
			bank_account_number = EXCLUDED.bank_account_number,
			bank_account_holder_name = EXCLUDED.bank_account_holder_name,
			updated_at = NOW()
		RETURNING created_at, updated_at`,
		acct.OrganizerID, acct.BankCode, acct.BankAccountNumber, acct.BankAccountHolderName,
	).Scan(&acct.CreatedAt, &acct.UpdatedAt)
}

// FindPayoutAccount returns the organizer's saved payout account.
func (r *EventRepo) FindPayoutAccount(ctx context.Context, organizerID string) (*domain.OrganizerPayoutAccount, error) {
	var a domain.OrganizerPayoutAccount
	err := r.pool.QueryRow(ctx, `
		SELECT organizer_id, bank_code, bank_account_number, bank_account_holder_name,
		       created_at, updated_at
		FROM organizer_payout_accounts WHERE organizer_id=$1`, organizerID).
		Scan(&a.OrganizerID, &a.BankCode, &a.BankAccountNumber, &a.BankAccountHolderName,
			&a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// RequestPayout inserts the next payout attempt for an event and, when the
// attempt goes straight to the gateway, the payout.requested outbox event in
// one transaction.
//
// The attempt number is allocated inside the transaction, so two concurrent
// requests cannot claim the same one (the unique constraint turns the loser
// into a conflict). An attempt that is pending, awaiting proof, or under review
// blocks new requests: the organizer waits for the gateway result or the admin
// verdict before asking again. A held attempt (needs_proof) is inserted without
// its outbox row — nothing reaches the payment service until an admin approves.
//
// The attempt stores the collectable amount it was created for, so the ledger
// already explains a held or in-flight request; the gateway result overwrites it
// with the authoritative amount once it settles.
func (r *EventRepo) RequestPayout(
	ctx context.Context,
	attempt *domain.EventPayoutAttempt,
	payload func(attempt int) any,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var next int
	if err := tx.QueryRow(ctx,
		`SELECT COALESCE(MAX(attempt), 0) + 1 FROM event_payout_attempts WHERE event_id = $1`,
		attempt.EventID,
	).Scan(&next); err != nil {
		return false, err
	}

	var inFlight bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM event_payout_attempts
		   WHERE event_id = $1 AND status IN ('pending', 'needs_proof', 'under_review'))`,
		attempt.EventID,
	).Scan(&inFlight); err != nil {
		return false, err
	}
	if inFlight {
		return false, nil
	}

	attempt.Attempt = next
	_, err = tx.Exec(ctx, `
		INSERT INTO event_payout_attempts
			(id, event_id, attempt, organizer_id, bank_code, bank_account_number,
			 bank_account_holder_name, status, review_reasons, requested_at,
			 amount_rupiah)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE($9::text[], '{}'),NOW(),
		        NULLIF($10, 0))`,
		attempt.ID, attempt.EventID, attempt.Attempt, attempt.OrganizerID,
		attempt.BankCode, attempt.BankAccountNumber, attempt.BankAccountHolderName,
		string(attempt.Status), attempt.ReviewReasons, attempt.AmountRupiah)
	if err != nil {
		return false, err
	}

	// Only a payout that cleared every risk trigger reaches the gateway.
	if attempt.Status == sdomain.PayoutStatusPending {
		if err := outbox.NewStore(tx).Insert(
			ctx, sdomain.TopicPayoutRequested, attempt.EventID, payload(attempt.Attempt),
		); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// CountPaidOutAttemptsByOrganizer counts an organizer's settled payouts across
// every event. Zero means this would be their first payout — a risk trigger.
func (r *EventRepo) CountPaidOutAttemptsByOrganizer(ctx context.Context, organizerID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM event_payout_attempts
		 WHERE organizer_id = $1 AND status = 'paid_out'`, organizerID,
	).Scan(&n)
	return n, err
}

// ApprovePayoutAttempt moves an under_review attempt to pending and hands it to
// the payment service. The attempt transition, the dismissal of the event's
// open complaints, and the payout.requested outbox row share one transaction,
// so an approved payout can never be missing its request or vice versa.
func (r *EventRepo) ApprovePayoutAttempt(
	ctx context.Context,
	eventID string,
	attempt int,
	review domain.ReviewDecision,
	payload any,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE event_payout_attempts SET
			status = 'pending',
			review_reasons = COALESCE($3::text[], '{}'),
			review_note = NULLIF($4, ''),
			reviewed_by = NULLIF($5, '')::uuid,
			reviewed_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND attempt = $2 AND status = 'under_review'`,
		eventID, attempt, review.Reasons, review.Note, review.AdminID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	// An approval settles the buyer complaints: the payout is released.
	if _, err := tx.Exec(ctx, `
		UPDATE event_complaints SET
			status = 'dismissed',
			resolved_by = NULLIF($2, '')::uuid,
			resolved_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND status = 'open'`, eventID, review.AdminID); err != nil {
		return false, err
	}

	if err := outbox.NewStore(tx).Insert(ctx, sdomain.TopicPayoutRequested, eventID, payload); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// ReturnPayoutAttemptForProof sends an under_review attempt back to needs_proof.
// The admin note is recorded on the attempt and on the latest evidence
// submission, so the organizer sees what was missing next to their own upload.
func (r *EventRepo) ReturnPayoutAttemptForProof(
	ctx context.Context,
	eventID string,
	attempt int,
	review domain.ReviewDecision,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE event_payout_attempts SET
			status = 'needs_proof',
			review_note = NULLIF($3, ''),
			reviewed_by = NULLIF($4, '')::uuid,
			reviewed_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND attempt = $2 AND status = 'under_review'`,
		eventID, attempt, review.Note, review.AdminID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE payout_evidence_submissions SET admin_note = $2
		WHERE id = (
			SELECT s.id FROM payout_evidence_submissions s
			JOIN event_payout_attempts a ON a.id = s.attempt_id
			WHERE a.event_id = $1 AND a.attempt = $3
			ORDER BY s.round DESC LIMIT 1
		)`, eventID, review.Note, attempt); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// RejectPayoutAttempt rejects a held payout, upholds the event's open
// complaints, cancels the event, and publishes event.cancelled — all in one
// transaction. The cancellation is what makes the payment service refund every
// confirmed buyer, so it must not be separable from the rejection.
func (r *EventRepo) RejectPayoutAttempt(
	ctx context.Context,
	eventID string,
	attempt int,
	review domain.ReviewDecision,
	bookers []sdomain.EventCancelledBooker,
	payload any,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE event_payout_attempts SET
			status = 'rejected',
			review_reasons = COALESCE($3::text[], '{}'),
			review_note = NULLIF($4, ''),
			reviewed_by = NULLIF($5, '')::uuid,
			reviewed_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND attempt = $2 AND status = 'under_review'`,
		eventID, attempt, review.Reasons, review.Note, review.AdminID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE event_complaints SET
			status = 'upheld',
			resolved_by = NULLIF($2, '')::uuid,
			resolved_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND status = 'open'`, eventID, review.AdminID); err != nil {
		return false, err
	}

	// The event must still be live for the rejection to mean anything: the
	// booking cascade (and the refunds) hangs off this status change.
	tag, err = tx.Exec(ctx, `
		UPDATE events SET status = 'cancelled', updated_at = NOW()
		WHERE id = $1 AND status = 'published'`, eventID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	if err := outbox.NewStore(tx).Insert(ctx, sdomain.TopicEventCancelled, eventID, payload); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// ListPayoutAttemptsForAdmin returns the latest payout attempt of every event
// that has one, newest first, with the event title so the admin queue is
// readable. One row per event: the newest attempt carries the current state.
// An empty status returns every attempt; otherwise only attempts in that
// status (the review queue is status=under_review).
//
// CollectableRupiah is what a retry would actually send: confirmed revenue that
// was never paid out. A failed attempt with 0 collectable is the `no_earnings`
// case — retrying it would fail identically, so the UI disables the button and
// the service rejects the request.
func (r *EventRepo) ListPayoutAttemptsForAdmin(
	ctx context.Context,
	status string,
	limit int,
) ([]domain.AdminPayoutRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT a.id, a.event_id, COALESCE(e.title, ''), a.attempt, a.organizer_id,
		       a.bank_code, a.bank_account_number, a.bank_account_holder_name,
		       a.status, COALESCE(a.amount_rupiah, 0), a.provider,
		       COALESCE(a.provider_ref, ''), COALESCE(a.failure_reason, ''),
		       a.requested_at, a.completed_at,
		       a.review_reasons, COALESCE(a.review_note, ''),
		       (SELECT COUNT(*) FROM event_complaints c
		        WHERE c.event_id = a.event_id AND c.status = 'open'),
		       (SELECT COUNT(*) FROM payout_evidence_submissions s
		        WHERE s.attempt_id = a.id),
		       -- What a retry would pay: confirmed revenue not yet paid out.
		       GREATEST(0,
		           COALESCE((SELECT SUM(bi.total_price_rupiah)
		                     FROM bookings b
		                     JOIN booking_items bi ON bi.booking_id = b.id
		                     WHERE b.event_id = a.event_id AND b.status = 'confirmed'), 0)
		         - COALESCE((SELECT SUM(paid.amount_rupiah)
		                     FROM event_payout_attempts paid
		                     WHERE paid.event_id = a.event_id AND paid.status = 'paid_out'), 0)
		       ) AS collectable_rupiah
		FROM event_payout_attempts a
		LEFT JOIN events e ON e.id = a.event_id
		WHERE a.attempt = (
			SELECT MAX(inner_a.attempt) FROM event_payout_attempts inner_a
			WHERE inner_a.event_id = a.event_id
		) AND ($2 = '' OR a.status = $2)
		ORDER BY a.updated_at DESC
		LIMIT $1`, limit, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.AdminPayoutRow
	for rows.Next() {
		var row domain.AdminPayoutRow
		var st string
		if err := rows.Scan(
			&row.ID, &row.EventID, &row.EventTitle, &row.Attempt, &row.OrganizerID,
			&row.BankCode, &row.BankAccountNumber, &row.BankAccountHolderName,
			&st, &row.AmountRupiah, &row.Provider, &row.ProviderRef,
			&row.FailureReason, &row.RequestedAt, &row.CompletedAt,
			&row.ReviewReasons, &row.ReviewNote,
			&row.OpenComplaintsCount, &row.EvidenceCount,
			&row.CollectableRupiah,
		); err != nil {
			return nil, err
		}
		row.Status = sdomain.PayoutStatus(st)
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListPayoutAttempts returns every payout attempt of an event, oldest first.
func (r *EventRepo) ListPayoutAttempts(ctx context.Context, eventID string) ([]domain.EventPayoutAttempt, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, event_id, attempt, organizer_id, bank_code, bank_account_number,
		       bank_account_holder_name, status, COALESCE(amount_rupiah, 0),
		       provider, COALESCE(provider_ref, ''), COALESCE(failure_reason, ''),
		       requested_at, completed_at, created_at, updated_at,
		       review_reasons, COALESCE(review_note, ''), reviewed_by, reviewed_at
		FROM event_payout_attempts WHERE event_id = $1 ORDER BY attempt ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var attempts []domain.EventPayoutAttempt
	for rows.Next() {
		var a domain.EventPayoutAttempt
		var status string
		if err := rows.Scan(
			&a.ID, &a.EventID, &a.Attempt, &a.OrganizerID, &a.BankCode,
			&a.BankAccountNumber, &a.BankAccountHolderName, &status, &a.AmountRupiah,
			&a.Provider, &a.ProviderRef, &a.FailureReason, &a.RequestedAt,
			&a.CompletedAt, &a.CreatedAt, &a.UpdatedAt,
			&a.ReviewReasons, &a.ReviewNote, &a.ReviewedBy, &a.ReviewedAt,
		); err != nil {
			return nil, err
		}
		a.Status = sdomain.PayoutStatus(status)
		attempts = append(attempts, a)
	}
	return attempts, rows.Err()
}

// SetPayoutResult applies the gateway result to one attempt while it is still
// pending. Returns false for duplicate deliveries.
func (r *EventRepo) SetPayoutResult(
	ctx context.Context,
	eventID string,
	attempt int,
	status sdomain.PayoutStatus,
	amountRupiah int64,
	providerRef, reason string,
) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE event_payout_attempts SET
			status = $3,
			amount_rupiah = $4,
			provider_ref = NULLIF($5, ''),
			failure_reason = NULLIF($6, ''),
			completed_at = NOW(),
			updated_at = NOW()
		WHERE event_id = $1 AND attempt = $2::int AND status = 'pending'`,
		eventID, attempt, status, amountRupiah, providerRef, reason)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// PayoutSummary aggregates the attempts of an event into the event-level
// payout state.
//
// The status rule keeps a successful payout visible: if any attempt paid out,
// the event counts as paid_out even when a later attempt failed (a retry or a
// top-up with nothing left to collect). The amount is the sum of the paid out
// attempts — what the organizer actually received.
func (r *EventRepo) PayoutSummary(ctx context.Context, eventID string) (*domain.EventPayoutSummary, error) {
	attempts, err := r.ListPayoutAttempts(ctx, eventID)
	if err != nil {
		return nil, err
	}
	summary := &domain.EventPayoutSummary{
		EventID:      eventID,
		Status:       sdomain.PayoutStatusNone,
		Attempts:     len(attempts),
		AttemptsList: attempts,
	}
	if len(attempts) == 0 {
		return summary, nil
	}

	latest := attempts[len(attempts)-1]
	summary.RequestedAt = &latest.RequestedAt
	summary.FailureReason = latest.FailureReason
	summary.ProviderRef = latest.ProviderRef
	summary.CompletedAt = latest.CompletedAt
	summary.ReviewReasons = latest.ReviewReasons
	summary.ReviewNote = latest.ReviewNote

	for _, a := range attempts {
		if a.Status == sdomain.PayoutStatusPaidOut {
			summary.AmountRupiah += a.AmountRupiah
			summary.Status = sdomain.PayoutStatusPaidOut
			if a.CompletedAt != nil {
				summary.CompletedAt = a.CompletedAt
			}
		}
	}
	if summary.Status != sdomain.PayoutStatusPaidOut {
		summary.Status = latest.Status
		if latest.AmountRupiah > 0 {
			summary.AmountRupiah = latest.AmountRupiah
		}
	}
	return summary, nil
}

// CollectableRupiah returns what a new payout attempt would actually send:
// confirmed booking revenue minus every amount already paid out. Zero means a
// retry has nothing to pay (the no_earnings case).
func (r *EventRepo) CollectableRupiah(ctx context.Context, eventID string) int64 {
	var collectable int64
	_ = r.pool.QueryRow(ctx, `
		SELECT GREATEST(0,
		    COALESCE((SELECT SUM(bi.total_price_rupiah)
		              FROM bookings b
		              JOIN booking_items bi ON bi.booking_id = b.id
		              WHERE b.event_id = $1 AND b.status = 'confirmed'), 0)
		  - COALESCE((SELECT SUM(paid.amount_rupiah)
		              FROM event_payout_attempts paid
		              WHERE paid.event_id = $1 AND paid.status = 'paid_out'), 0)
		)`, eventID).Scan(&collectable)
	return collectable
}

// AttachPayoutEvidence inserts one proof submission, allocating its round, and
// moves the attempt needs_proof → under_review in the same transaction. If the
// attempt is no longer awaiting proof (a concurrent submit won), nothing is
// inserted.
func (r *EventRepo) AttachPayoutEvidence(ctx context.Context, ev *domain.PayoutEvidence) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var round int
	if err := tx.QueryRow(ctx,
		`SELECT COALESCE(MAX(round), 0) + 1 FROM payout_evidence_submissions WHERE attempt_id = $1`,
		ev.AttemptID,
	).Scan(&round); err != nil {
		return err
	}
	ev.Round = round

	if err := tx.QueryRow(ctx, `
		INSERT INTO payout_evidence_submissions
			(attempt_id, event_id, organizer_id, round, clarification, image_keys)
		VALUES ($1,$2,$3,$4,$5,COALESCE($6::text[], '{}'))
		RETURNING id, submitted_at`,
		ev.AttemptID, ev.EventID, ev.OrganizerID, ev.Round, ev.Clarification, ev.ImageKeys,
	).Scan(&ev.ID, &ev.SubmittedAt); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
		UPDATE event_payout_attempts SET status = 'under_review', updated_at = NOW()
		WHERE id = $1 AND status = 'needs_proof'`, ev.AttemptID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrPayoutNotAwaitingProof
	}

	return tx.Commit(ctx)
}

// ListPayoutEvidence returns the proof submissions of an event, oldest first.
func (r *EventRepo) ListPayoutEvidence(ctx context.Context, eventID string) ([]domain.PayoutEvidence, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, attempt_id, event_id, organizer_id, round, clarification,
		       image_keys, COALESCE(admin_note, ''), submitted_at
		FROM payout_evidence_submissions
		WHERE event_id = $1 ORDER BY submitted_at ASC, round ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.PayoutEvidence
	for rows.Next() {
		var ev domain.PayoutEvidence
		if err := rows.Scan(
			&ev.ID, &ev.AttemptID, &ev.EventID, &ev.OrganizerID, &ev.Round,
			&ev.Clarification, &ev.ImageKeys, &ev.AdminNote, &ev.SubmittedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
