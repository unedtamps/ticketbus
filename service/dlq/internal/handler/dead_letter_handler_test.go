package handler_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	"github.com/unedtamps/ticketbus/service/dlq/internal/application"
	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
	"github.com/unedtamps/ticketbus/service/dlq/internal/handler"
)

type repo struct {
	rows map[string]domain.DeadLetter
}

func (r *repo) Insert(_ context.Context, dl *domain.DeadLetter) error {
	r.rows[dl.ID] = *dl
	return nil
}
func (r *repo) List(_ context.Context, _ domain.ListFilter) ([]domain.DeadLetter, error) {
	out := make([]domain.DeadLetter, 0, len(r.rows))
	for _, row := range r.rows {
		out = append(out, row)
	}
	return out, nil
}
func (r *repo) Get(_ context.Context, id string) (*domain.DeadLetter, error) {
	row, ok := r.rows[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &row, nil
}
func (r *repo) MarkReplayed(_ context.Context, id, actor string) error {
	return r.mark(id, domain.StatusReplayed, actor)
}
func (r *repo) MarkIgnored(_ context.Context, id, actor string) error {
	return r.mark(id, domain.StatusIgnored, actor)
}
func (r *repo) mark(id string, status domain.Status, actor string) error {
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
	}
	r.rows[id] = row
	return nil
}

type publisher struct {
	calls int
}

func (p *publisher) PublishRaw(context.Context, string, string, []byte, map[string]string) error {
	p.calls++
	return nil
}

func newRouter(t *testing.T) (http.Handler, *publisher) {
	t.Helper()
	row := domain.DeadLetter{
		ID:            "dl-1",
		Service:       "payment",
		OriginTopic:   "payment.completed",
		DLQTopic:      "payment.dlq",
		Key:           "booking-1",
		Payload:       []byte(`{"booking_id":"booking-1"}`),
		Status:        domain.StatusPending,
		FirstFailedAt: time.Now(),
		CreatedAt:     time.Now(),
	}
	repo := &repo{rows: map[string]domain.DeadLetter{"dl-1": row}}
	pub := &publisher{}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := application.NewService(repo, pub, logger)

	r := chi.NewRouter()
	r.Use(sharedhttp.WithUserContext)
	handler.NewDeadLetterHandler(svc).Routes(r)
	return r, pub
}

func do(t *testing.T, h http.Handler, method, path, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if role != "" {
		req.Header.Set("X-Authenticated-User-ID", "admin-1")
		req.Header.Set("X-Authenticated-User-Role", role)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestListRequiresAdmin(t *testing.T) {
	h, _ := newRouter(t)
	rec := do(t, h, http.MethodGet, "/api/admin/dead-letters", "")
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestListReturnsRows(t *testing.T) {
	h, _ := newRouter(t)
	rec := do(t, h, http.MethodGet, "/api/admin/dead-letters", string(sdomain.RoleAdmin))
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Data []handler.DeadLetterResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, "dl-1", body.Data[0].ID)
	assert.Empty(t, body.Data[0].Payload, "the list must not carry payloads")
}

func TestReplayPublishesAndMarksReplayed(t *testing.T) {
	h, pub := newRouter(t)
	rec := do(t, h, http.MethodPost, "/api/admin/dead-letters/dl-1/replay", string(sdomain.RoleAdmin))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1, pub.calls)

	var body struct {
		Data handler.DeadLetterResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "replayed", body.Data.Status)
	assert.Equal(t, 1, body.Data.ReplayCount)

	// A second click is a conflict, not a second publish.
	rec = do(t, h, http.MethodPost, "/api/admin/dead-letters/dl-1/replay", string(sdomain.RoleAdmin))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, 1, pub.calls)
}

func TestReplayUnknownIsNotFound(t *testing.T) {
	h, _ := newRouter(t)
	rec := do(t, h, http.MethodPost, "/api/admin/dead-letters/missing/replay", string(sdomain.RoleAdmin))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
