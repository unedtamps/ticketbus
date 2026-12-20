package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

// RefundRepo implements domain.RefundRepository.
type RefundRepo struct {
	pool *pgxpool.Pool
}

// NewRefundRepo creates a new RefundRepo.
func NewRefundRepo(pool *pgxpool.Pool) *RefundRepo {
	return &RefundRepo{pool: pool}
}

// Create inserts a refund request and mirrors its status onto the
// transaction, all in one transaction. It is idempotent per idempotency_key.
//
// The transaction row is locked first: if the organizer payout is already
// pending or paid out, the refund is rejected instead of paying both sides of
// the same transaction.
func (r *RefundRepo) Create(ctx context.Context, refund *domain.RefundRequest) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var payoutStatus string
	err = tx.QueryRow(ctx, `
		SELECT payout_status FROM transactions WHERE id = $1 FOR UPDATE`,
		refund.TransactionID).Scan(&payoutStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("transaction %s not found", refund.TransactionID)
	}
	if err != nil {
		return err
	}
	if payoutStatus == domain.PayoutStatusPending || payoutStatus == domain.PayoutStatusPaidOut {
		return domain.ErrRefundBlockedByPayout
	}

	// One refund per transaction is a hard invariant. The cancel path keys its
	// refund "event-cancelled:<txn>" and the late-payment path keys it
	// "late-payment:<txn>", so the idempotency key alone would allow the same
	// money to be refunded twice. The transaction row is already locked FOR
	// UPDATE, so this check cannot race another Create for the same money.
	var existingStatus string
	err = tx.QueryRow(ctx, `
		SELECT status FROM refund_requests WHERE transaction_id = $1 LIMIT 1`,
		refund.TransactionID).Scan(&existingStatus)
	if err == nil {
		// A refund already exists. Repair a missing mirror from it and stop:
		// a retry is a duplicate, not a second payout.
		if _, err := tx.Exec(ctx, `
			UPDATE transactions SET refund_status = $2, updated_at = NOW()
			WHERE id = $1 AND refund_status = 'none'`,
			refund.TransactionID, existingStatus); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	var insertedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO refund_requests (id, event_id, booking_id, transaction_id, customer_email, amount_rupiah, currency, status, reason, idempotency_key, provider_ref)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id`,
		refund.ID, refund.EventID, refund.BookingID, refund.TransactionID,
		refund.CustomerEmail, refund.AmountRupiah, refund.Currency, refund.Status, refund.Reason, refund.IdempotencyKey, refund.ProviderRef).Scan(&insertedID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Duplicate creation: never regress a settled mirror, but repair a
		// missing one from the existing refund row.
		if _, err := tx.Exec(ctx, `
			UPDATE transactions t
			SET refund_status = r.status, updated_at = NOW()
			FROM refund_requests r
			WHERE r.idempotency_key = $2 AND t.id = $1 AND t.refund_status = 'none'`,
			refund.TransactionID, refund.IdempotencyKey); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE transactions SET refund_status = $2, updated_at = NOW() WHERE id = $1`,
		refund.TransactionID, refund.Status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ListPendingWithDestination returns pending refunds whose customer registered
// a refund destination, joined with the destination details — the executor's
// claim queue. Refunds without a destination wait (the customer is asked to
// register one); refunds past the 25-day guard stay pending for admin
// handling, since channels have refund windows (QRIS: 30 days).
func (r *RefundRepo) ListPendingWithDestination(ctx context.Context, limit int) ([]domain.RefundSweep, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.id, r.amount_rupiah, r.currency, r.attempt,
		       d.channel_code, d.account_number, d.account_holder_name
		FROM refund_requests r
		JOIN transactions t ON t.id = r.transaction_id
		JOIN customer_refund_destinations d ON d.user_id = t.user_id
		WHERE r.status = 'pending' AND r.created_at > NOW() - INTERVAL '25 days'
		ORDER BY r.created_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.RefundSweep
	for rows.Next() {
		var j domain.RefundSweep
		if err := rows.Scan(&j.RefundID, &j.AmountRupiah, &j.Currency, &j.Attempt,
			&j.ChannelCode, &j.AccountNumber, &j.AccountHolderName); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ClaimForDisbursement atomically moves one refund from pending to processing
// and writes the refund.disbursement outbox row in the same transaction — the
// claim and the payout job commit together, so a claimed refund is never left
// without a payout job after a crash. Reports whether the claim was applied.
func (r *RefundRepo) ClaimForDisbursement(
	ctx context.Context,
	refundID string,
	job dto.RefundDisbursementRequested,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`UPDATE refund_requests SET status='processing', updated_at=NOW()
		 WHERE id=$1 AND status='pending'`, refundID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE transactions SET refund_status='processing', updated_at=NOW()
		WHERE id = (SELECT transaction_id FROM refund_requests WHERE id=$1)`,
		refundID); err != nil {
		return false, err
	}
	if err := outbox.NewStore(tx).Insert(ctx, dto.TopicRefundDisbursement, refundID, job); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// AttachProviderRef stores the gateway payout id on a processing refund after
// the gateway accepted the disbursement.
func (r *RefundRepo) AttachProviderRef(ctx context.Context, refundID, providerRef string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE refund_requests SET provider_ref=$2, updated_at=NOW() WHERE id=$1`,
		refundID, providerRef)
	return err
}

// Complete settles a processing refund and writes the refund.completed outbox
// row in the same transaction, so a refund can never settle without the rest of
// the system hearing about it. The transaction ledger is updated in the same
// transaction so the customer-facing payment view stays consistent. The
// processing-only guard makes it idempotent against concurrent webhook
// deliveries; an already-settled refund is a no-op rather than an error.
func (r *RefundRepo) Complete(ctx context.Context, refundID, status, providerRef, failureReason string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var bookingID, transactionID, eventID, email, currency string
	var amount int64
	err = tx.QueryRow(ctx, `
		UPDATE refund_requests
		SET status=$2, provider_ref=$3, failure_reason=NULLIF($4,''),
		    processed_at=NOW(), updated_at=NOW()
		WHERE id=$1 AND status='processing'
		RETURNING booking_id, transaction_id, event_id,
		          COALESCE(customer_email,''), amount_rupiah, currency`,
		refundID, status, providerRef, failureReason).
		Scan(&bookingID, &transactionID, &eventID, &email, &amount, &currency)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Already settled by a concurrent webhook or by reconciliation.
			return nil
		}
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE transactions SET refund_status=$2, updated_at=NOW() WHERE id=$1`,
		transactionID, status); err != nil {
		return err
	}
	payload := dto.RefundCompleted{
		BookingID:     bookingID,
		RefundID:      refundID,
		EventID:       eventID,
		Email:         email,
		AmountRupiah:  amount,
		Currency:      currency,
		Status:        status,
		FailureReason: failureReason,
		At:            time.Now(),
	}
	if err := outbox.NewStore(tx).Insert(ctx, dto.TopicRefundCompleted, bookingID, payload); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FindByID returns one refund by its own id.
func (r *RefundRepo) FindByID(ctx context.Context, id string) (*domain.RefundRequest, error) {
	var refund domain.RefundRequest
	err := r.pool.QueryRow(ctx, `
		SELECT id, event_id, booking_id, transaction_id, customer_email, amount_rupiah,
		       currency, status, reason, provider_ref, idempotency_key, attempt,
		       created_at, updated_at, processed_at
		FROM refund_requests WHERE id = $1`, id).
		Scan(&refund.ID, &refund.EventID, &refund.BookingID, &refund.TransactionID,
			&refund.CustomerEmail, &refund.AmountRupiah, &refund.Currency, &refund.Status,
			&refund.Reason, &refund.ProviderRef, &refund.IdempotencyKey, &refund.Attempt,
			&refund.CreatedAt, &refund.UpdatedAt, &refund.ProcessedAt)
	if err != nil {
		return nil, err
	}
	return &refund, nil
}

// FindByProviderRef locates the refund that owns a gateway payout id — payout
// webhooks address refunds by their gateway payout id.
func (r *RefundRepo) FindByProviderRef(ctx context.Context, providerRef string) (*domain.RefundRequest, error) {
	var refund domain.RefundRequest
	err := r.pool.QueryRow(ctx, `
		SELECT id, event_id, booking_id, transaction_id, customer_email, amount_rupiah,
		       currency, status, reason, provider_ref, idempotency_key, attempt,
		       created_at, updated_at, processed_at
		FROM refund_requests WHERE provider_ref = $1`, providerRef).
		Scan(&refund.ID, &refund.EventID, &refund.BookingID, &refund.TransactionID,
			&refund.CustomerEmail, &refund.AmountRupiah, &refund.Currency, &refund.Status,
			&refund.Reason, &refund.ProviderRef, &refund.IdempotencyKey, &refund.Attempt,
			&refund.CreatedAt, &refund.UpdatedAt, &refund.ProcessedAt)
	if err != nil {
		return nil, err
	}
	return &refund, nil
}

// ListDispatchedStale returns processing refunds already sent to the gateway
// (provider_ref set) and untouched since olderThan — the reconciliation poll's
// work queue.
func (r *RefundRepo) ListDispatchedStale(ctx context.Context, olderThan time.Time, limit int) ([]*domain.RefundRequest, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, event_id, booking_id, transaction_id, customer_email, amount_rupiah,
		       currency, status, reason, provider_ref, idempotency_key, attempt,
		       created_at, updated_at, processed_at
		FROM refund_requests
		WHERE status = 'processing' AND provider_ref <> '' AND updated_at < $1
		ORDER BY updated_at LIMIT $2`, olderThan, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.RefundRequest
	for rows.Next() {
		refund := &domain.RefundRequest{}
		if err := rows.Scan(&refund.ID, &refund.EventID, &refund.BookingID, &refund.TransactionID,
			&refund.CustomerEmail, &refund.AmountRupiah, &refund.Currency, &refund.Status,
			&refund.Reason, &refund.ProviderRef, &refund.IdempotencyKey, &refund.Attempt,
			&refund.CreatedAt, &refund.UpdatedAt, &refund.ProcessedAt); err != nil {
			return nil, err
		}
		out = append(out, refund)
	}
	return out, rows.Err()
}

// ListAll returns refunds for the admin refund table, newest first, optionally
// filtered by status.
func (r *RefundRepo) ListAll(ctx context.Context, status string, limit, offset int) ([]*domain.RefundRequest, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.id, r.event_id, r.booking_id, r.transaction_id, r.customer_email, r.amount_rupiah,
		       r.currency, r.status, r.reason, r.provider_ref, r.idempotency_key, r.attempt,
		       r.created_at, r.updated_at, r.processed_at, COALESCE(r.failure_reason, ''),
		       (d.user_id IS NOT NULL) AS has_destination
		FROM refund_requests r
		JOIN transactions t ON t.id = r.transaction_id
		LEFT JOIN customer_refund_destinations d ON d.user_id = t.user_id
		WHERE ($1 = '' OR r.status = $1)
		ORDER BY r.created_at DESC LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.RefundRequest
	for rows.Next() {
		refund := &domain.RefundRequest{}
		if err := rows.Scan(&refund.ID, &refund.EventID, &refund.BookingID, &refund.TransactionID,
			&refund.CustomerEmail, &refund.AmountRupiah, &refund.Currency, &refund.Status,
			&refund.Reason, &refund.ProviderRef, &refund.IdempotencyKey, &refund.Attempt,
			&refund.CreatedAt, &refund.UpdatedAt, &refund.ProcessedAt,
			&refund.FailureReason, &refund.HasDestination); err != nil {
			return nil, err
		}
		out = append(out, refund)
	}
	return out, rows.Err()
}

// ListByCustomer returns the caller's own refunds, newest first, joined with
// the destination the payout was sent to. Scoped by transactions.user_id so a
// customer can only ever see their own rows.
func (r *RefundRepo) ListByCustomer(ctx context.Context, userID string, limit, offset int) ([]*domain.CustomerRefund, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.id, r.booking_id, r.event_id, r.amount_rupiah, r.currency,
		       r.status, r.reason, COALESCE(r.failure_reason, ''),
		       COALESCE(d.channel_code, ''), COALESCE(d.account_number, ''),
		       (d.user_id IS NOT NULL) AS has_account,
		       r.created_at, r.processed_at
		FROM refund_requests r
		JOIN transactions t ON t.id = r.transaction_id
		LEFT JOIN customer_refund_destinations d ON d.user_id = t.user_id
		WHERE t.user_id = $1
		ORDER BY r.created_at DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.CustomerRefund
	for rows.Next() {
		refund := &domain.CustomerRefund{}
		if err := rows.Scan(&refund.ID, &refund.BookingID, &refund.EventID,
			&refund.AmountRupiah, &refund.Currency, &refund.Status, &refund.Reason,
			&refund.FailureReason, &refund.ChannelCode, &refund.AccountNumber,
			&refund.HasAccount, &refund.CreatedAt, &refund.ProcessedAt); err != nil {
			return nil, err
		}
		out = append(out, refund)
	}
	return out, rows.Err()
}

// ResetForRetry returns a failed or stuck processing refund to the pending
// queue and bumps its attempt counter — the Payouts idempotency key includes
// the attempt, so the retry gets a fresh gateway payout instead of replaying
// the failed one. Reports whether the reset was applied.
func (r *RefundRepo) ResetForRetry(ctx context.Context, refundID string) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var transactionID string
	err = tx.QueryRow(ctx, `
		UPDATE refund_requests r
		SET status='pending', attempt = r.attempt + 1, provider_ref=NULL,
		    failure_reason=NULL, processed_at=NULL, updated_at=NOW()
		WHERE r.id=$1 AND r.status IN ('failed', 'processing')
		  AND EXISTS (
			SELECT 1 FROM transactions t
			JOIN customer_refund_destinations d ON d.user_id = t.user_id
			WHERE t.id = r.transaction_id
			  AND t.payout_status NOT IN ('pending', 'paid_out')
		  )
		RETURNING r.transaction_id`, refundID).Scan(&transactionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE transactions SET refund_status='pending', updated_at=NOW() WHERE id=$1`,
		transactionID); err != nil {
		return false, err
	}
	// A retry gets a new attempt number. Any old, still-undelivered job for
	// this refund belongs to the previous attempt; retire it so the dispatcher
	// cannot send both.
	if _, err := tx.Exec(ctx, `
		UPDATE outbox SET delivered=true
		WHERE topic=$2 AND delivered=false AND payload->>'refund_id'=$1`,
		refundID, dto.TopicRefundDisbursement); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
