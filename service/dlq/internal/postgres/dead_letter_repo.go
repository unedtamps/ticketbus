package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
)

// DeadLetterRepo implements domain.Repository on Postgres.
type DeadLetterRepo struct {
	pool *pgxpool.Pool
}

// NewDeadLetterRepo creates a new repo.
func NewDeadLetterRepo(pool *pgxpool.Pool) *DeadLetterRepo {
	return &DeadLetterRepo{pool: pool}
}

const columns = `id, service, origin_topic, origin_partition, origin_offset,
	dlq_topic, dlq_partition, dlq_offset, message_key, payload, error, attempts,
	first_failed_at, status, replay_count, replayed_at,
	COALESCE(replayed_by, '') AS replayed_by, created_at`

// Insert stores one dead letter. A redelivery of the same DLQ record keeps the
// existing row.
func (r *DeadLetterRepo) Insert(ctx context.Context, dl *domain.DeadLetter) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO dead_letters (
			id, service, origin_topic, origin_partition, origin_offset,
			dlq_topic, dlq_partition, dlq_offset, message_key, payload, error,
			attempts, first_failed_at, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (dlq_topic, dlq_partition, dlq_offset) DO NOTHING`,
		dl.ID, dl.Service, dl.OriginTopic, dl.OriginPartition, dl.OriginOffset,
		dl.DLQTopic, dl.DLQPartition, dl.DLQOffset, dl.Key, dl.Payload,
		dl.Error, dl.Attempts, dl.FirstFailedAt, dl.Status)
	return err
}

// List returns the newest first.
func (r *DeadLetterRepo) List(ctx context.Context, f domain.ListFilter) ([]domain.DeadLetter, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+columns+`
		FROM dead_letters
		WHERE ($1 = '' OR status = $1)
		  AND ($2 = '' OR service = $2)
		  AND ($3 = '' OR origin_topic = $3)
		ORDER BY created_at DESC
		LIMIT $4 OFFSET $5`,
		string(f.Status), f.Service, f.OriginTopic, f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.DeadLetter
	for rows.Next() {
		dl, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *dl)
	}
	return out, rows.Err()
}

// Get returns one dead letter, payload included.
func (r *DeadLetterRepo) Get(ctx context.Context, id string) (*domain.DeadLetter, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+columns+` FROM dead_letters WHERE id = $1`, id)
	dl, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return dl, nil
}

// MarkReplayed moves a pending row to replayed.
func (r *DeadLetterRepo) MarkReplayed(ctx context.Context, id, actor string) error {
	return r.mark(ctx, id, actor, domain.StatusReplayed)
}

// MarkIgnored hides a pending row from the queue.
func (r *DeadLetterRepo) MarkIgnored(ctx context.Context, id, actor string) error {
	return r.mark(ctx, id, actor, domain.StatusIgnored)
}

func (r *DeadLetterRepo) mark(ctx context.Context, id, actor string, status domain.Status) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE dead_letters
		SET status = $2, replay_count = replay_count + CASE WHEN $2 = 'replayed' THEN 1 ELSE 0 END,
		    replayed_at = CASE WHEN $2 = 'replayed' THEN NOW() ELSE replayed_at END,
		    replayed_by = CASE WHEN $2 = 'replayed' THEN $3 ELSE replayed_by END
		WHERE id = $1 AND status = 'pending'`,
		id, string(status), actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotReplayable
	}
	return nil
}

type scanner interface {
	Scan(...any) error
}

func scan(row scanner) (*domain.DeadLetter, error) {
	var dl domain.DeadLetter
	err := row.Scan(
		&dl.ID, &dl.Service, &dl.OriginTopic, &dl.OriginPartition, &dl.OriginOffset,
		&dl.DLQTopic, &dl.DLQPartition, &dl.DLQOffset, &dl.Key, &dl.Payload,
		&dl.Error, &dl.Attempts, &dl.FirstFailedAt, &dl.Status, &dl.ReplayCount,
		&dl.ReplayedAt, &dl.ReplayedBy, &dl.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &dl, nil
}
