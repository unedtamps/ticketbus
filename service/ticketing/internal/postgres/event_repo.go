package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

type EventRepo struct {
	pool *pgxpool.Pool
}

func NewEventRepo(pool *pgxpool.Pool) *EventRepo {
	return &EventRepo{pool: pool}
}

func (r *EventRepo) CreateEvent(ctx context.Context, event *domain.Event) error {
	category := event.Category
	if category == "" {
		category = domain.DefaultEventCategory
	}
	_, err := r.pool.Exec(
		ctx,
		`
		INSERT INTO events (id, organizer_id, title, description, category, venue_name, venue_address, venue_capacity, start_at, end_at, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		event.ID,
		event.OrganizerID,
		event.Title,
		event.Description,
		category,
		event.VenueName,
		event.VenueAddress,
		event.VenueCapacity,
		event.StartAt,
		event.EndAt,
		string(event.Status),
	)
	return err
}

func (r *EventRepo) UpdateEvent(ctx context.Context, event *domain.Event) error {
	category := event.Category
	if category == "" {
		category = domain.DefaultEventCategory
	}
	_, err := r.pool.Exec(
		ctx,
		`
		UPDATE events SET title=$1, description=$2, category=$3, start_at=$4, end_at=$5, status=$6, reviewed_by=$7, reviewed_at=$8, updated_at=$9
		WHERE id=$10`,
		event.Title,
		event.Description,
		category,
		event.StartAt,
		event.EndAt,
		string(event.Status),
		event.ReviewedBy,
		event.ReviewedAt,
		time.Now(),
		event.ID,
	)
	return err
}

func (r *EventRepo) CancelAndPublish(ctx context.Context, eventID string, ev domain.OutboxEvent) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`UPDATE events SET status=$1, updated_at=NOW() WHERE id=$2 AND status=$3`,
		string(sdomain.EventStatusCancelled), eventID, string(sdomain.EventStatusPublished))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	if err := outbox.NewStore(tx).Insert(ctx, ev.Topic, ev.Key, ev.Payload); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *EventRepo) FindEventByID(ctx context.Context, id string) (*domain.Event, error) {
	var e domain.Event
	var status string
	err := r.pool.QueryRow(ctx, `
		SELECT id, organizer_id, title, description, category, image_key, venue_name, venue_address, venue_capacity, start_at, end_at, status, reviewed_by, reviewed_at, created_at, updated_at
		FROM events WHERE id=$1`, id).
		Scan(&e.ID, &e.OrganizerID, &e.Title, &e.Description, &e.Category, &e.ImageKey, &e.VenueName, &e.VenueAddress, &e.VenueCapacity, &e.StartAt, &e.EndAt, &status, &e.ReviewedBy, &e.ReviewedAt, &e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		return nil, err
	}
	e.Status = sdomain.EventStatus(status)
	return &e, nil
}

func (r *EventRepo) ListPublished(
	ctx context.Context,
	limit, offset int,
) ([]domain.Event, int, error) {
	var total int
	r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM events
		WHERE status='published' AND start_at <= NOW() AND NOW() < end_at`).
		Scan(&total)

	rows, err := r.pool.Query(ctx, `
		SELECT id, organizer_id, title, description, category, image_key, venue_name, venue_address, venue_capacity, start_at, end_at, status, created_at, updated_at
		FROM events
		WHERE status='published' AND start_at <= NOW() AND NOW() < end_at
		ORDER BY start_at ASC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var status string
		if err := rows.Scan(
			&e.ID,
			&e.OrganizerID,
			&e.Title,
			&e.Description,
			&e.Category,
			&e.ImageKey,
			&e.VenueName,
			&e.VenueAddress,
			&e.VenueCapacity,
			&e.StartAt,
			&e.EndAt,
			&status,
			&e.CreatedAt,
			&e.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		e.Status = sdomain.EventStatus(status)
		events = append(events, e)
	}
	return events, total, nil
}

func (r *EventRepo) ListByOrganizer(
	ctx context.Context,
	organizerID string,
	limit int,
	cursor *domain.Cursor,
) ([]domain.Event, error) {
	seek := ""
	if cursor != nil {
		seek = "AND (e.created_at, e.id) < ($2, $3)"
	}
	limitArg := "$2"
	if cursor != nil {
		limitArg = "$4"
	}

	rows, err := r.pool.Query(ctx, `
		SELECT e.id, e.organizer_id, e.title, e.description, e.category, e.image_key, e.venue_name, e.venue_address,
		       e.venue_capacity, e.start_at, e.end_at, e.status, e.created_at, e.updated_at,
		       COALESCE(p.status, 'none'), COALESCE(p.amount, 0),
		       p.requested_at, p.completed_at,
		       COALESCE(rev.confirmed, 0),
		       COALESCE(cmp.total, 0), COALESCE(cmp."open", 0)
		FROM events e
		LEFT JOIN LATERAL (
			SELECT
				CASE
					WHEN COUNT(*) FILTER (WHERE a.status = 'paid_out') > 0 THEN 'paid_out'
					ELSE COALESCE((array_agg(a.status ORDER BY a.attempt DESC))[1], 'none')
				END AS status,
				COALESCE(SUM(a.amount_rupiah) FILTER (WHERE a.status = 'paid_out'), 0) AS amount,
				(array_agg(a.requested_at ORDER BY a.attempt DESC))[1] AS requested_at,
				(array_agg(a.completed_at ORDER BY a.attempt DESC)
					FILTER (WHERE a.completed_at IS NOT NULL))[1] AS completed_at
			FROM event_payout_attempts a
			WHERE a.event_id = e.id
		) p ON TRUE
		LEFT JOIN LATERAL (
			SELECT SUM(bi.total_price_rupiah) AS confirmed
			FROM bookings b
			JOIN booking_items bi ON bi.booking_id = b.id
			WHERE b.event_id = e.id AND b.status = 'confirmed'
		) rev ON TRUE
		LEFT JOIN LATERAL (
			SELECT
				COUNT(*) AS total,
				COUNT(*) FILTER (WHERE c.status = 'open') AS "open"
			FROM event_complaints c
			WHERE c.event_id = e.id
		) cmp ON TRUE
		WHERE e.organizer_id = $1 `+seek+`
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT `+limitArg, r.organizerArgs(organizerID, limit, cursor)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var status string
		var payoutStatus string
		if err := rows.Scan(
			&e.ID,
			&e.OrganizerID,
			&e.Title,
			&e.Description,
			&e.Category,
			&e.ImageKey,
			&e.VenueName,
			&e.VenueAddress,
			&e.VenueCapacity,
			&e.StartAt,
			&e.EndAt,
			&status,
			&e.CreatedAt,
			&e.UpdatedAt,
			&payoutStatus,
			&e.PayoutAmountRupiah,
			&e.PayoutRequestedAt,
			&e.PayoutCompletedAt,
			&e.ConfirmedRevenueRupiah,
			&e.ComplaintsCount,
			&e.OpenComplaintsCount,
		); err != nil {
			return nil, err
		}
		e.Status = sdomain.EventStatus(status)
		e.PayoutStatus = sdomain.PayoutStatus(payoutStatus)
		events = append(events, e)
	}
	return events, rows.Err()
}

func (r *EventRepo) organizerArgs(organizerID string, limit int, cursor *domain.Cursor) []any {
	if cursor == nil {
		return []any{organizerID, limit}
	}
	return []any{organizerID, cursor.CreatedAt, cursor.ID, limit}
}

func (r *EventRepo) OrganizerSummary(
	ctx context.Context,
	organizerID string,
) (*domain.OrganizerSummary, error) {
	var s domain.OrganizerSummary
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(x.confirmed), 0),
		       COALESCE(SUM(x.paid_out), 0),
		       COALESCE(SUM(GREATEST(0, x.confirmed - x.paid_out)), 0),
		       COUNT(*) FILTER (WHERE x.confirmed > x.paid_out)
		FROM (
			SELECT COALESCE((
			           SELECT SUM(bi.total_price_rupiah)
			           FROM bookings b
			           JOIN booking_items bi ON bi.booking_id = b.id
			           WHERE b.event_id = e.id AND b.status = 'confirmed'
			       ), 0) AS confirmed,
			       COALESCE((
			           SELECT SUM(a.amount_rupiah)
			           FROM event_payout_attempts a
			           WHERE a.event_id = e.id AND a.status = 'paid_out'
			       ), 0) AS paid_out
			FROM events e
			WHERE e.organizer_id = $1
		) x`, organizerID,
	).Scan(
		&s.ConfirmedTotal,
		&s.PaidOutTotal,
		&s.AvailableToCollect,
		&s.CollectableEvents,
	)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *EventRepo) FindAll(
	ctx context.Context,
	status string,
	limit, offset int,
) ([]domain.Event, int, error) {
	var total int
	r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM events WHERE ($1 = '' OR status = $1)`, status).
		Scan(&total)

	rows, err := r.pool.Query(ctx, `
		SELECT id, organizer_id, title, description, category, image_key, venue_name, venue_address, venue_capacity, start_at, end_at, status, created_at, updated_at
		FROM events WHERE ($1 = '' OR status = $1) ORDER BY created_at DESC LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var st string
		if err := rows.Scan(
			&e.ID,
			&e.OrganizerID,
			&e.Title,
			&e.Description,
			&e.Category,
			&e.ImageKey,
			&e.VenueName,
			&e.VenueAddress,
			&e.VenueCapacity,
			&e.StartAt,
			&e.EndAt,
			&st,
			&e.CreatedAt,
			&e.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		e.Status = sdomain.EventStatus(st)
		events = append(events, e)
	}
	return events, total, nil
}

func (r *EventRepo) SetEventImage(ctx context.Context, eventID, imageKey string) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE events SET image_key=$2, updated_at=NOW() WHERE id=$1`,
		eventID, imageKey,
	)
	return err
}

func (r *EventRepo) CreateTicketTypes(ctx context.Context, types []domain.TicketType) error {
	for _, tt := range types {
		_, err := r.pool.Exec(
			ctx,
			`INSERT INTO ticket_types (id, event_id, name, price_rupiah, quantity, available_seat, max_per_order) VALUES ($1,$2,$3,$4,$5,$5,$6)`,
			tt.ID,
			tt.EventID,
			tt.Name,
			tt.PriceRupiah,
			tt.Quantity,
			tt.MaxPerOrder,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *EventRepo) ListTicketTypesByEvent(
	ctx context.Context,
	eventID string,
) ([]domain.TicketType, error) {
	rows, err := r.pool.Query(
		ctx,
		`SELECT id, event_id, name, price_rupiah, quantity, max_per_order FROM ticket_types WHERE event_id=$1`,
		eventID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var types []domain.TicketType
	for rows.Next() {
		var tt domain.TicketType
		if err := rows.Scan(
			&tt.ID,
			&tt.EventID,
			&tt.Name,
			&tt.PriceRupiah,
			&tt.Quantity,
			&tt.MaxPerOrder,
		); err != nil {
			return nil, err
		}
		types = append(types, tt)
	}
	return types, nil
}

func (r *EventRepo) ListBookerEmails(
	ctx context.Context,
	eventID string,
	statuses []string,
) ([]sdomain.EventCancelledBooker, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, customer_email FROM bookings
		WHERE event_id=$1 AND status = ANY($2) AND customer_email <> ''`,
		eventID, statuses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bookers []sdomain.EventCancelledBooker
	for rows.Next() {
		var b sdomain.EventCancelledBooker
		if err := rows.Scan(&b.BookingID, &b.Email); err != nil {
			return nil, err
		}
		bookers = append(bookers, b)
	}
	return bookers, rows.Err()
}
