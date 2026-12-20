package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	"github.com/unedtamps/ticketbus/service/dlq/internal/application"
	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
)

// DeadLetterHandler serves the admin DLQ API.
type DeadLetterHandler struct {
	svc *application.Service
}

// NewDeadLetterHandler creates the handler.
func NewDeadLetterHandler(svc *application.Service) *DeadLetterHandler {
	return &DeadLetterHandler{svc: svc}
}

// Routes registers the admin endpoints. Callers must already run
// sharedhttp.WithUserContext so the role header is parsed.
func (h *DeadLetterHandler) Routes(r chi.Router) chi.Router {
	r.Group(func(r chi.Router) {
		r.Use(sharedhttp.RequireRole(sdomain.RoleAdmin))
		r.Get("/api/admin/dead-letters", h.List)
		r.Get("/api/admin/dead-letters/{id}", h.Get)
		r.Post("/api/admin/dead-letters/{id}/replay", h.Replay)
		r.Post("/api/admin/dead-letters/{id}/ignore", h.Ignore)
	})
	return r
}

// List handles GET /api/admin/dead-letters.
func (h *DeadLetterHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	status := domain.Status(q.Get("status"))
	switch status {
	case "", domain.StatusPending, domain.StatusReplayed, domain.StatusIgnored:
	default:
		sharedhttp.BadRequest(w, "unknown status")
		return
	}

	items, err := h.svc.List(r.Context(), domain.ListFilter{
		Status:      status,
		Service:     q.Get("service"),
		OriginTopic: q.Get("origin_topic"),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list dead letters")
		return
	}

	out := make([]DeadLetterResponse, 0, len(items))
	for i := range items {
		out = append(out, toResponse(&items[i], false))
	}
	sharedhttp.OK(w, out)
}

// Get handles GET /api/admin/dead-letters/{id}, payload included.
func (h *DeadLetterHandler) Get(w http.ResponseWriter, r *http.Request) {
	dl, err := h.svc.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	sharedhttp.OK(w, toResponse(dl, true))
}

// Replay handles POST /api/admin/dead-letters/{id}/replay.
func (h *DeadLetterHandler) Replay(w http.ResponseWriter, r *http.Request) {
	actor := sharedhttp.UserIDFromContext(r.Context())
	dl, err := h.svc.Replay(r.Context(), chi.URLParam(r, "id"), actor)
	if err != nil {
		h.writeError(w, err)
		return
	}
	sharedhttp.OK(w, toResponse(dl, false))
}

// Ignore handles POST /api/admin/dead-letters/{id}/ignore.
func (h *DeadLetterHandler) Ignore(w http.ResponseWriter, r *http.Request) {
	actor := sharedhttp.UserIDFromContext(r.Context())
	if err := h.svc.Ignore(r.Context(), chi.URLParam(r, "id"), actor); err != nil {
		h.writeError(w, err)
		return
	}
	sharedhttp.OK(w, map[string]string{"status": "ignored"})
}

func (h *DeadLetterHandler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		sharedhttp.NotFound(w, "dead letter not found")
	case errors.Is(err, domain.ErrNotReplayable):
		sharedhttp.Conflict(w, "dead letter is not pending")
	default:
		sharedhttp.InternalServerError(w, "dead letter request failed")
	}
}

// DeadLetterResponse is one row of the admin DLQ table. The payload is only
// included on the detail endpoint; the list stays small.
type DeadLetterResponse struct {
	ID              string     `json:"id"`
	Service         string     `json:"service"`
	OriginTopic     string     `json:"origin_topic"`
	OriginPartition int        `json:"origin_partition"`
	OriginOffset    int64      `json:"origin_offset"`
	DLQTopic        string     `json:"dlq_topic"`
	DLQPartition    int        `json:"dlq_partition"`
	DLQOffset       int64      `json:"dlq_offset"`
	Key             string     `json:"key"`
	Error           string     `json:"error"`
	Attempts        int        `json:"attempts"`
	FirstFailedAt   time.Time  `json:"first_failed_at"`
	Status          string     `json:"status"`
	ReplayCount     int        `json:"replay_count"`
	ReplayedAt      *time.Time `json:"replayed_at,omitempty"`
	ReplayedBy      string     `json:"replayed_by,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	Payload         string     `json:"payload,omitempty"`
}

func toResponse(dl *domain.DeadLetter, withPayload bool) DeadLetterResponse {
	out := DeadLetterResponse{
		ID:              dl.ID,
		Service:         dl.Service,
		OriginTopic:     dl.OriginTopic,
		OriginPartition: dl.OriginPartition,
		OriginOffset:    dl.OriginOffset,
		DLQTopic:        dl.DLQTopic,
		DLQPartition:    dl.DLQPartition,
		DLQOffset:       dl.DLQOffset,
		Key:             dl.Key,
		Error:           dl.Error,
		Attempts:        dl.Attempts,
		FirstFailedAt:   dl.FirstFailedAt,
		Status:          string(dl.Status),
		ReplayCount:     dl.ReplayCount,
		ReplayedAt:      dl.ReplayedAt,
		ReplayedBy:      dl.ReplayedBy,
		CreatedAt:       dl.CreatedAt,
	}
	if withPayload {
		out.Payload = string(dl.Payload)
	}
	return out
}
