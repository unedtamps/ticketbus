package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// FindConfirmedBookingID returns the id of the user's confirmed booking for the
// event. Complaint eligibility hangs off it: only a buyer who actually paid can
// complain, and one complaint per event per user is enforced by the table's
// unique constraint.
func (r *EventRepo) FindConfirmedBookingID(ctx context.Context, eventID, userID string) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		SELECT id FROM bookings
		WHERE event_id = $1 AND user_id = $2 AND status = 'confirmed'
		ORDER BY created_at DESC LIMIT 1`, eventID, userID).Scan(&id)
	return id, err
}

// CreateComplaint inserts a buyer complaint. A second complaint by the same
// user for the same event is reported as ErrComplaintAlreadyExists instead of
// a raw unique violation.
func (r *EventRepo) CreateComplaint(ctx context.Context, c *domain.EventComplaint) error {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO event_complaints (event_id, booking_id, user_id, reason, description, status)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id, created_at, updated_at`,
		c.EventID, c.BookingID, c.UserID, c.Reason, c.Description, c.Status,
	).Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.ErrComplaintAlreadyExists
		}
		return err
	}
	return nil
}

// FindComplaintByUser returns the user's complaint for the event, if any.
func (r *EventRepo) FindComplaintByUser(ctx context.Context, eventID, userID string) (*domain.EventComplaint, error) {
	var c domain.EventComplaint
	err := r.pool.QueryRow(ctx, `
		SELECT id, event_id, booking_id, user_id, reason, description, status,
		       resolved_by, resolved_at, created_at, updated_at
		FROM event_complaints WHERE event_id = $1 AND user_id = $2`,
		eventID, userID).
		Scan(&c.ID, &c.EventID, &c.BookingID, &c.UserID, &c.Reason, &c.Description,
			&c.Status, &c.ResolvedBy, &c.ResolvedAt, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListComplaints returns every complaint filed for the event, oldest first.
func (r *EventRepo) ListComplaints(ctx context.Context, eventID string) ([]domain.EventComplaint, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, event_id, booking_id, user_id, reason, description, status,
		       resolved_by, resolved_at, created_at, updated_at
		FROM event_complaints WHERE event_id = $1 ORDER BY created_at ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.EventComplaint
	for rows.Next() {
		var c domain.EventComplaint
		if err := rows.Scan(&c.ID, &c.EventID, &c.BookingID, &c.UserID, &c.Reason,
			&c.Description, &c.Status, &c.ResolvedBy, &c.ResolvedAt,
			&c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountOpenComplaints counts the complaints that still hold the payout gate.
func (r *EventRepo) CountOpenComplaints(ctx context.Context, eventID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM event_complaints
		WHERE event_id = $1 AND status = 'open'`, eventID).Scan(&n)
	return n, err
}
