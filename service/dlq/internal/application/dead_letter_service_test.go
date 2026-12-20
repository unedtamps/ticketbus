package application_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/service/dlq/internal/application"
	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
)

var testLogger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

type fakeRepo struct {
	mu   sync.Mutex
	rows map[string]domain.DeadLetter
}

func newFakeRepo(rows ...domain.DeadLetter) *fakeRepo {
	r := &fakeRepo{rows: make(map[string]domain.DeadLetter)}
	for _, row := range rows {
		r.rows[row.ID] = row
	}
	return r
}

func (r *fakeRepo) Insert(_ context.Context, dl *domain.DeadLetter) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.rows {
		if existing.DLQTopic == dl.DLQTopic &&
			existing.DLQPartition == dl.DLQPartition &&
			existing.DLQOffset == dl.DLQOffset {
			return nil
		}
	}
	r.rows[dl.ID] = *dl
	return nil
}

func (r *fakeRepo) List(_ context.Context, _ domain.ListFilter) ([]domain.DeadLetter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.DeadLetter, 0, len(r.rows))
	for _, row := range r.rows {
		out = append(out, row)
	}
	return out, nil
}

func (r *fakeRepo) Get(_ context.Context, id string) (*domain.DeadLetter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &row, nil
}

func (r *fakeRepo) MarkReplayed(_ context.Context, id, actor string) error {
	return r.mark(id, domain.StatusReplayed, actor)
}

func (r *fakeRepo) MarkIgnored(_ context.Context, id, actor string) error {
	return r.mark(id, domain.StatusIgnored, actor)
}

func (r *fakeRepo) mark(id string, status domain.Status, actor string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[id]
	if !ok {
		return domain.ErrNotFound
	}
	if row.Status != domain.StatusPending {
		return domain.ErrNotReplayable
	}
	row.Status = status
	if status == domain.StatusReplayed {
		row.ReplayCount++
		row.ReplayedBy = actor
		now := time.Now()
		row.ReplayedAt = &now
	}
	r.rows[id] = row
	return nil
}

type fakePublisher struct {
	mu       sync.Mutex
	calls    []publishCall
	failWith error
}

type publishCall struct {
	topic   string
	key     string
	value   []byte
	headers map[string]string
}

func (p *fakePublisher) PublishRaw(_ context.Context, topic, key string, value []byte, headers map[string]string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failWith != nil {
		return p.failWith
	}
	p.calls = append(p.calls, publishCall{topic: topic, key: key, value: value, headers: headers})
	return nil
}

func pendingRow() domain.DeadLetter {
	return domain.DeadLetter{
		ID:            "dl-1",
		Service:       "payment",
		OriginTopic:   "payment.completed",
		DLQTopic:      "payment.dlq",
		DLQPartition:  0,
		DLQOffset:     7,
		Key:           "booking-1",
		Payload:       []byte(`{"booking_id":"booking-1"}`),
		Error:         "boom",
		Attempts:      5,
		FirstFailedAt: time.Now(),
		Status:        domain.StatusPending,
		CreatedAt:     time.Now(),
	}
}

func TestReplayPublishesToOriginAndMarksReplayed(t *testing.T) {
	repo := newFakeRepo(pendingRow())
	pub := &fakePublisher{}
	svc := application.NewService(repo, pub, testLogger)

	dl, err := svc.Replay(context.Background(), "dl-1", "admin-1")
	require.NoError(t, err)

	require.Len(t, pub.calls, 1)
	call := pub.calls[0]
	assert.Equal(t, "payment.completed", call.topic)
	assert.Equal(t, "booking-1", call.key)
	assert.Equal(t, `{"booking_id":"booking-1"}`, string(call.value))
	assert.Equal(t, "1", call.headers["dlq.replay.count"])
	assert.Equal(t, "admin-1", call.headers["dlq.replayed_by"])

	assert.Equal(t, domain.StatusReplayed, dl.Status)
	assert.Equal(t, 1, dl.ReplayCount)
	assert.Equal(t, "admin-1", dl.ReplayedBy)
}

func TestReplayRejectsNonPendingRow(t *testing.T) {
	row := pendingRow()
	row.Status = domain.StatusReplayed
	repo := newFakeRepo(row)
	pub := &fakePublisher{}
	svc := application.NewService(repo, pub, testLogger)

	_, err := svc.Replay(context.Background(), "dl-1", "admin-1")
	require.ErrorIs(t, err, domain.ErrNotReplayable)
	assert.Empty(t, pub.calls)
}

func TestReplayPublishFailureKeepsRowPending(t *testing.T) {
	repo := newFakeRepo(pendingRow())
	pub := &fakePublisher{failWith: errors.New("kafka down")}
	svc := application.NewService(repo, pub, testLogger)

	_, err := svc.Replay(context.Background(), "dl-1", "admin-1")
	require.Error(t, err)

	row, err := repo.Get(context.Background(), "dl-1")
	require.NoError(t, err)
	assert.Equal(t, domain.StatusPending, row.Status)
	assert.Zero(t, row.ReplayCount)
}

func TestIgnoreMarksRowIgnoredWithoutPublishing(t *testing.T) {
	repo := newFakeRepo(pendingRow())
	pub := &fakePublisher{}
	svc := application.NewService(repo, pub, testLogger)

	require.NoError(t, svc.Ignore(context.Background(), "dl-1", "admin-1"))

	row, err := repo.Get(context.Background(), "dl-1")
	require.NoError(t, err)
	assert.Equal(t, domain.StatusIgnored, row.Status)
	assert.Empty(t, pub.calls)
}

func TestIgnoreRejectsNonPendingRow(t *testing.T) {
	row := pendingRow()
	row.Status = domain.StatusIgnored
	repo := newFakeRepo(row)
	svc := application.NewService(repo, &fakePublisher{}, testLogger)

	err := svc.Ignore(context.Background(), "dl-1", "admin-1")
	require.ErrorIs(t, err, domain.ErrNotReplayable)
}
