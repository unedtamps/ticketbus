package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/application/event"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// defaultPageSize is the page size used when the client omits ?limit.
const defaultPageSize = 10

// maxPageSize caps a client-supplied ?limit. Without it any caller could ask
// for the entire table in one request.
const maxPageSize = 100

// EventHandler handles HTTP requests for the event service.
type EventHandler struct {
	svc      *event.EventService
	images   domain.ImageStorage
	validate *validator.Validate
}

// NewEventHandler creates a new EventHandler.
func NewEventHandler(svc *event.EventService, images domain.ImageStorage) *EventHandler {
	return &EventHandler{svc: svc, images: images, validate: validator.New()}
}

// imageURL resolves an event's photo URL; events without a photo get an empty
// string so the JSON field is omitted.
func (h *EventHandler) imageURL(e *domain.Event) string {
	if e.ImageKey == "" {
		return ""
	}
	return h.images.PublicURL(e.ImageKey)
}

// CreateEvent handles POST /events.
func (h *EventHandler) CreateEvent(w http.ResponseWriter, r *http.Request) {
	var req CreateEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	userID := sharedhttp.UserIDFromContext(r.Context())
	ticketTypes := make([]domain.TicketType, len(req.TicketTypes))
	for i, tt := range req.TicketTypes {
		mpo := tt.MaxPerOrder
		if mpo == 0 {
			mpo = 5
		}
		ticketTypes[i] = domain.TicketType{
			Name:        tt.Name,
			PriceRupiah: tt.PriceRupiah,
			Quantity:    tt.Quantity,
			MaxPerOrder: mpo,
		}
	}
	event, err := h.svc.CreateEvent(
		r.Context(),
		userID,
		req.Title,
		req.Description,
		req.Category,
		req.VenueName,
		req.VenueAddress,
		req.VenueCapacity,
		req.StartAt,
		req.EndAt,
		ticketTypes,
	)
	if err != nil {
		if errors.Is(err, domain.ErrCapacityExceeded) ||
			errors.Is(err, domain.ErrTicketTypesEmpty) ||
			errors.Is(err, domain.ErrEventInvalidWindow) ||
			errors.Is(err, domain.ErrEventInvalidCategory) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to create event")
		return
	}
	sharedhttp.Created(w, h.eventResponse(event))
}

// UpdateEvent handles PUT /events/:id.
func (h *EventHandler) UpdateEvent(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	var req UpdateEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	userID := sharedhttp.UserIDFromContext(r.Context())
	event, err := h.svc.UpdateEvent(
		r.Context(),
		eventID,
		userID,
		req.Title,
		req.Description,
		req.Category,
		req.StartAt,
		req.EndAt,
	)
	if err != nil {
		if errors.Is(err, domain.ErrEventNotFound) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		if errors.Is(err, domain.ErrNotEventOwner) || errors.Is(err, domain.ErrEventNotEditable) {
			sharedhttp.Forbidden(w, err.Error())
			return
		}
		if errors.Is(err, domain.ErrEventInvalidWindow) ||
			errors.Is(err, domain.ErrEventInvalidCategory) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to update event")
		return
	}
	sharedhttp.OK(w, h.eventResponse(event))
}

// eventResponse maps an event onto the wire shape, including the resolved
// image URL. Single place so the cancel paths and the CRUD paths cannot drift.
func (h *EventHandler) eventResponse(event *domain.Event) EventResponse {
	return EventResponse{
		ID:            event.ID,
		OrganizerID:   event.OrganizerID,
		VenueName:     event.VenueName,
		VenueAddress:  event.VenueAddress,
		VenueCapacity: event.VenueCapacity,
		Title:         event.Title,
		Description:   event.Description,
		Category:      event.Category,
		ImageURL:      h.imageURL(event),
		StartAt:       event.StartAt,
		EndAt:         event.EndAt,
		Status:        event.Status,
		CreatedAt:     event.CreatedAt,
		UpdatedAt:     event.UpdatedAt,
	}
}

// CancelEvent handles POST /events/:id/cancel (organizer).
func (h *EventHandler) CancelEvent(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	event, err := h.svc.CancelEvent(r.Context(), eventID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrEventNotFound) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		// An ended event is not an invalid request — it is a request the
		// organizer is not allowed to make. 403 makes that distinction clear
		// so the dashboard can point them at support instead of showing a
		// validation error.
		if errors.Is(err, domain.ErrCancelAfterEnd) {
			sharedhttp.Error(w, http.StatusForbidden, err.Error())
			return
		}
		if errors.Is(err, domain.ErrEventNotCancellable) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		// A database failure here means the cancellation did not land: 500
		// tells the client to retry instead of pretending it worked.
		sharedhttp.InternalServerError(w, "failed to cancel event")
		return
	}
	sharedhttp.OK(w, h.eventResponse(event))
}

// AdminCancelEvent handles POST /api/admin/events/:id/cancel. It is the only
// way to cancel an event that has already ended.
func (h *EventHandler) AdminCancelEvent(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	event, err := h.svc.CancelEventAsAdmin(r.Context(), eventID)
	if err != nil {
		if errors.Is(err, domain.ErrEventNotFound) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		if errors.Is(err, domain.ErrEventNotCancellable) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to cancel event")
		return
	}
	sharedhttp.OK(w, h.eventResponse(event))
}

// ReprocessCancellation handles POST /events/:id/cancel-reprocess (EO or
// admin). It re-publishes event.cancelled so pending bookings and late
// payments of the cancelled event are reconciled.
func (h *EventHandler) ReprocessCancellation(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	var (
		event *domain.Event
		err   error
	)
	if sharedhttp.UserRoleFromContext(r.Context()) == sdomain.RoleAdmin {
		event, err = h.svc.ReprocessCancellationAsAdmin(r.Context(), eventID)
	} else {
		event, err = h.svc.ReprocessCancellation(r.Context(), eventID, userID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrEventNotFound) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		if errors.Is(err, domain.ErrEventNotCancelled) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		// The reprocess row did not land — 500 asks the caller to retry rather
		// than reporting a reconcile that never happened.
		sharedhttp.InternalServerError(w, "failed to reprocess cancellation")
		return
	}
	sharedhttp.OK(w, map[string]interface{}{
		"event_id":  event.ID,
		"status":    event.Status,
		"reprocess": "queued",
	})
}

// GetEvent handles GET /events/:id.
func (h *EventHandler) GetEvent(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	event, types, err := h.svc.GetEvent(r.Context(), eventID)
	if err != nil {
		sharedhttp.NotFound(w, err.Error())
		return
	}
	ttResp := make([]TicketTypeResponse, len(types))
	for i, tt := range types {
		ttResp[i] = TicketTypeResponse{
			ID:          tt.ID,
			Name:        tt.Name,
			PriceRupiah: tt.PriceRupiah,
			Quantity:    tt.Quantity,
			Available:   tt.Available,
			MaxPerOrder: tt.MaxPerOrder,
		}
	}
	resp := h.eventResponse(event)
	resp.ReservationsOpen = reservationsOpen(event)
	sharedhttp.OK(w, EventDetailResponse{
		Event:       resp,
		TicketTypes: ttResp,
	})
}

// ListPublished handles GET /events.
func (h *EventHandler) ListPublished(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	events, total, err := h.svc.ListPublished(r.Context(), limit, offset)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list events")
		return
	}
	resp := make([]EventResponse, 0, len(events))
	for _, e := range events {
		er := h.eventResponse(&e)
		er.ReservationsOpen = reservationsOpen(&e)
		resp = append(resp, er)
	}
	sharedhttp.OK(w, EventListResponse{Events: resp, Total: total})
}

// ListMyEvents handles GET /events/mine.
//
// Keyset-paginated on (created_at, id) descending: pass ?cursor from the
// previous response's next_cursor. Each page carries the whole-account summary
// so the dashboard header does not shrink to the visible page.
func (h *EventHandler) ListMyEvents(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())

	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = defaultPageSize
	}
	if limit > maxPageSize {
		limit = maxPageSize
	}

	var cursor *domain.Cursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		parsed, err := domain.DecodeCursor(raw)
		if err != nil {
			sharedhttp.BadRequest(w, "invalid cursor")
			return
		}
		cursor = parsed
	}

	events, err := h.svc.ListByOrganizer(r.Context(), userID, limit+1, cursor)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list events")
		return
	}

	nextCursor := ""
	if len(events) > limit {
		events = events[:limit]
		last := events[len(events)-1]
		nextCursor = domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}.Encode()
	}

	summary, err := h.svc.OrganizerSummary(r.Context(), userID)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to summarise events")
		return
	}

	resp := make([]OrganizerEventResponse, 0, len(events))
	for _, e := range events {
		resp = append(
			resp,
			OrganizerEventResponse{
				EventResponse:      h.eventResponse(&e),
				PayoutStatus:       string(e.PayoutStatus),
				PayoutAmountRupiah: e.PayoutAmountRupiah,
				PayoutRequestedAt:  e.PayoutRequestedAt,
				PayoutCompletedAt:  e.PayoutCompletedAt,

				ConfirmedRevenueRupiah: e.ConfirmedRevenueRupiah,
				ComplaintsCount:        e.ComplaintsCount,
				OpenComplaintsCount:    e.OpenComplaintsCount,
			},
		)
	}

	sharedhttp.OK(w, OrganizerEventListResponse{
		Events:     resp,
		NextCursor: nextCursor,
		Summary: OrganizerSummaryResponse{
			AvailableToCollect: summary.AvailableToCollect,
			ConfirmedTotal:     summary.ConfirmedTotal,
			PaidOutTotal:       summary.PaidOutTotal,
			CollectableEvents:  summary.CollectableEvents,
		},
	})
}

// ListAll handles GET /admin/events (all events with optional status filter).
func (h *EventHandler) ListAll(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	events, total, err := h.svc.ListAll(r.Context(), status, limit, offset)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list events")
		return
	}
	resp := make([]EventResponse, 0, len(events))
	for _, e := range events {
		er := h.eventResponse(&e)
		er.ReservationsOpen = reservationsOpen(&e)
		resp = append(resp, er)
	}
	sharedhttp.OK(w, EventListResponse{Events: resp, Total: total})
}

// UploadEventPhoto handles POST /api/events/{id}/photo (EO). Multipart field
// "photo"; the whole body is capped at 6 MB (5 MB image + multipart overhead)
// and the real content type is sniffed from the bytes, not from the filename.
func (h *EventHandler) UploadEventPhoto(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := r.ParseMultipartForm(5 << 20); err != nil {
		sharedhttp.BadRequest(w, "invalid or oversized upload")
		return
	}
	file, header, err := r.FormFile("photo")
	if err != nil {
		sharedhttp.BadRequest(w, "missing photo field")
		return
	}
	defer file.Close()

	sniff := make([]byte, 512)
	n, _ := io.ReadFull(file, sniff)
	contentType := http.DetectContentType(sniff[:n])
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		sharedhttp.InternalServerError(w, "failed to read upload")
		return
	}

	userID := sharedhttp.UserIDFromContext(r.Context())
	imageURL, err := h.svc.UploadEventPhoto(
		r.Context(), eventID, userID, contentType, file, header.Size,
	)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrEventNotFound), errors.Is(err, domain.ErrNotEventOwner):
			sharedhttp.NotFound(w, err.Error())
		case errors.Is(err, domain.ErrImageUnsupported),
			errors.Is(err, domain.ErrImageTooLarge),
			errors.Is(err, domain.ErrEventNotEditable):
			sharedhttp.BadRequest(w, err.Error())
		default:
			sharedhttp.InternalServerError(w, "failed to upload photo")
		}
		return
	}
	sharedhttp.OK(w, map[string]string{"image_url": imageURL})
}

// GetPayoutAccount handles GET /api/payout-account (EO).
func (h *EventHandler) GetPayoutAccount(w http.ResponseWriter, r *http.Request) {
	userID := sharedhttp.UserIDFromContext(r.Context())
	acct, err := h.svc.GetPayoutAccount(r.Context(), userID)
	if err != nil {
		if errors.Is(err, domain.ErrPayoutAccountAbsent) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to load payout account")
		return
	}
	sharedhttp.OK(w, PayoutAccountResponse{
		BankCode:              acct.BankCode,
		BankAccountNumber:     acct.BankAccountNumber,
		BankAccountHolderName: acct.BankAccountHolderName,
		CreatedAt:             acct.CreatedAt,
		UpdatedAt:             acct.UpdatedAt,
	})
}

// SetPayoutAccount handles PUT /api/payout-account (EO).
func (h *EventHandler) SetPayoutAccount(w http.ResponseWriter, r *http.Request) {
	var req PayoutAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	userID := sharedhttp.UserIDFromContext(r.Context())
	acct, err := h.svc.SetPayoutAccount(
		r.Context(), userID, req.BankCode, req.BankAccountNumber, req.BankAccountHolderName,
	)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidPayoutBank) {
			sharedhttp.BadRequest(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to save payout account")
		return
	}
	sharedhttp.OK(w, PayoutAccountResponse{
		BankCode:              acct.BankCode,
		BankAccountNumber:     acct.BankAccountNumber,
		BankAccountHolderName: acct.BankAccountHolderName,
		CreatedAt:             acct.CreatedAt,
		UpdatedAt:             acct.UpdatedAt,
	})
}

// nonNil returns an empty slice for nil, so review_reasons serialises as []
// instead of null and the UI can iterate it unconditionally.
func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// attemptResponse maps one payout attempt onto the wire shape.
func attemptResponse(a domain.EventPayoutAttempt) PayoutAttemptResponse {
	return PayoutAttemptResponse{
		EventID:               a.EventID,
		Attempt:               a.Attempt,
		Status:                string(a.Status),
		AmountRupiah:          a.AmountRupiah,
		BankCode:              a.BankCode,
		BankAccountNumber:     a.BankAccountNumber,
		BankAccountHolderName: a.BankAccountHolderName,
		ProviderRef:           a.ProviderRef,
		FailureReason:         a.FailureReason,
		ReviewReasons:         nonNil(a.ReviewReasons),
		ReviewNote:            a.ReviewNote,
		ReviewedAt:            a.ReviewedAt,
		RequestedAt:           a.RequestedAt,
		CompletedAt:           a.CompletedAt,
	}
}

// complaintResponse maps one complaint onto the wire shape.
func complaintResponse(c domain.EventComplaint) EventComplaintResponse {
	return EventComplaintResponse{
		ID:          c.ID,
		EventID:     c.EventID,
		BookingID:   c.BookingID,
		UserID:      c.UserID,
		Reason:      c.Reason,
		Description: c.Description,
		Status:      c.Status,
		ResolvedAt:  c.ResolvedAt,
		CreatedAt:   c.CreatedAt,
	}
}

// evidenceResponse maps one proof submission, resolving its image keys to URLs.
func (h *EventHandler) evidenceResponse(ev domain.PayoutEvidence) PayoutEvidenceResponse {
	urls := make([]string, 0, len(ev.ImageKeys))
	for _, key := range ev.ImageKeys {
		urls = append(urls, h.images.PublicURL(key))
	}
	return PayoutEvidenceResponse{
		ID:            ev.ID,
		AttemptID:     ev.AttemptID,
		EventID:       ev.EventID,
		Round:         ev.Round,
		Clarification: ev.Clarification,
		ImageURLs:     urls,
		AdminNote:     ev.AdminNote,
		SubmittedAt:   ev.SubmittedAt,
	}
}

// payoutSummaryResponse maps the aggregate payout state plus its review
// material onto the wire shape.
func (h *EventHandler) payoutSummaryResponse(summary *domain.EventPayoutSummary) EventPayoutSummaryResponse {
	attempts := make([]PayoutAttemptResponse, 0, len(summary.AttemptsList))
	for _, a := range summary.AttemptsList {
		attempts = append(attempts, attemptResponse(a))
	}
	complaints := make([]EventComplaintResponse, 0, len(summary.Complaints))
	for _, c := range summary.Complaints {
		complaints = append(complaints, complaintResponse(c))
	}
	evidence := make([]PayoutEvidenceResponse, 0, len(summary.EvidenceSubmissions))
	for _, ev := range summary.EvidenceSubmissions {
		evidence = append(evidence, h.evidenceResponse(ev))
	}
	return EventPayoutSummaryResponse{
		PayoutResponse: PayoutResponse{
			EventID:       summary.EventID,
			Status:        string(summary.Status),
			AmountRupiah:  summary.AmountRupiah,
			Attempts:      summary.Attempts,
			AttemptList:   attempts,
			ProviderRef:   summary.ProviderRef,
			FailureReason: summary.FailureReason,
			RequestedAt:   summary.RequestedAt,
			CompletedAt:   summary.CompletedAt,
		},
		ReviewReasons:       nonNil(summary.ReviewReasons),
		ReviewNote:          summary.ReviewNote,
		CollectableRupiah:   summary.CollectableRupiah,
		OpenComplaintsCount: summary.OpenComplaintsCount,
		Complaints:          complaints,
		EvidenceSubmissions: evidence,
		HoldWindowEndsAt:    summary.HoldWindowEndsAt,
		PayoutEligible:      summary.PayoutEligible,
	}
}

// RequestPayout handles POST /api/events/{id}/payout (EO). It returns 202 with
// the attempt's status: "pending" when the payout went to the gateway,
// "needs_proof" when a risk trigger held it for review.
func (h *EventHandler) RequestPayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	attempt, err := h.svc.RequestPayout(r.Context(), eventID, userID)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.Accepted(w, PayoutRequestResponse{
		AttemptID:     attempt.ID,
		EventID:       attempt.EventID,
		Attempt:       attempt.Attempt,
		Status:        string(attempt.Status),
		ReviewReasons: nonNil(attempt.ReviewReasons),
		RequestedAt:   attempt.RequestedAt,
	})
}

// GetPayout handles GET /api/events/{id}/payout (EO).
func (h *EventHandler) GetPayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	summary, err := h.svc.GetEventPayout(r.Context(), eventID, userID)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.OK(w, h.payoutSummaryResponse(summary))
}

// AdminGetPayout handles GET /api/admin/events/{id}/payout: the same payout
// summary as the organizer sees, for the review detail screen.
func (h *EventHandler) AdminGetPayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	summary, err := h.svc.GetEventPayoutAsAdmin(r.Context(), eventID)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.OK(w, h.payoutSummaryResponse(summary))
}

// SubmitPayoutProof handles POST /api/events/{id}/payout/proof (EO). Multipart
// body: "clarification" text and 1-5 "images" files. The content type of each
// file is sniffed from its bytes, not trusted from the filename.
func (h *EventHandler) SubmitPayoutProof(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	// 5 images × 5 MB plus multipart overhead.
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if err := r.ParseMultipartForm(5 << 20); err != nil {
		sharedhttp.BadRequest(w, "invalid or oversized upload")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	var images []domain.PayoutProofImage
	var opened []multipart.File
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()

	for _, header := range r.MultipartForm.File["images"] {
		file, err := header.Open()
		if err != nil {
			sharedhttp.BadRequest(w, "invalid upload")
			return
		}
		opened = append(opened, file)
		sniff := make([]byte, 512)
		n, _ := io.ReadFull(file, sniff)
		contentType := http.DetectContentType(sniff[:n])
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			sharedhttp.InternalServerError(w, "failed to read upload")
			return
		}
		images = append(images, domain.PayoutProofImage{
			ContentType: contentType,
			Size:        header.Size,
			Body:        file,
		})
	}

	userID := sharedhttp.UserIDFromContext(r.Context())
	evidence, err := h.svc.SubmitPayoutProof(
		r.Context(), eventID, userID, r.FormValue("clarification"), images,
	)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrEventNotFound),
			errors.Is(err, domain.ErrNotEventOwner),
			errors.Is(err, domain.ErrPayoutNotAwaitingProof):
			sharedhttp.Conflict(w, err.Error())
		case errors.Is(err, domain.ErrPayoutProofInvalid),
			errors.Is(err, domain.ErrImageUnsupported),
			errors.Is(err, domain.ErrImageTooLarge):
			sharedhttp.BadRequest(w, err.Error())
		default:
			sharedhttp.InternalServerError(w, "failed to submit proof")
		}
		return
	}
	sharedhttp.OK(w, h.evidenceResponse(*evidence))
}

// CreateComplaint handles POST /api/events/{id}/complaints (customer).
func (h *EventHandler) CreateComplaint(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	var req ComplaintRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	userID := sharedhttp.UserIDFromContext(r.Context())
	complaint, err := h.svc.CreateComplaint(r.Context(), eventID, userID, req.Reason, req.Description)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrEventNotFound):
			sharedhttp.NotFound(w, err.Error())
		case errors.Is(err, domain.ErrComplaintNotEligible):
			sharedhttp.Forbidden(w, err.Error())
		case errors.Is(err, domain.ErrComplaintInvalidReason):
			sharedhttp.BadRequest(w, err.Error())
		case errors.Is(err, domain.ErrComplaintWindowNotOpen),
			errors.Is(err, domain.ErrComplaintWindowClosed),
			errors.Is(err, domain.ErrComplaintAlreadyExists):
			sharedhttp.Conflict(w, err.Error())
		default:
			sharedhttp.InternalServerError(w, "failed to file complaint")
		}
		return
	}
	sharedhttp.Created(w, complaintResponse(*complaint))
}

// GetMyComplaint handles GET /api/events/{id}/complaints/mine (customer).
func (h *EventHandler) GetMyComplaint(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	state, err := h.svc.GetComplaintState(r.Context(), eventID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrEventNotFound) {
			sharedhttp.NotFound(w, err.Error())
			return
		}
		sharedhttp.InternalServerError(w, "failed to load complaint")
		return
	}
	resp := MyComplaintResponse{
		CanComplain:    state.CanComplain,
		WindowOpensAt:  state.WindowOpensAt,
		WindowClosesAt: state.WindowClosesAt,
	}
	if state.Complaint != nil {
		c := complaintResponse(*state.Complaint)
		resp.Complaint = &c
	}
	sharedhttp.OK(w, resp)
}

// ListEventComplaints handles GET /api/events/{id}/complaints (EO owner or
// admin).
func (h *EventHandler) ListEventComplaints(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	userID := sharedhttp.UserIDFromContext(r.Context())
	isAdmin := sharedhttp.UserRoleFromContext(r.Context()) == sdomain.RoleAdmin
	complaints, err := h.svc.ListEventComplaints(r.Context(), eventID, userID, isAdmin)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrEventNotFound):
			sharedhttp.NotFound(w, err.Error())
		case errors.Is(err, domain.ErrNotEventOwner):
			sharedhttp.Forbidden(w, err.Error())
		default:
			sharedhttp.InternalServerError(w, "failed to list complaints")
		}
		return
	}
	out := make([]EventComplaintResponse, 0, len(complaints))
	for _, c := range complaints {
		out = append(out, complaintResponse(c))
	}
	sharedhttp.OK(w, out)
}

// AdminApprovePayout handles POST /api/admin/events/{id}/payout/approve: the
// payout is released, its open complaints dismissed, and the request handed to
// the payment service.
func (h *EventHandler) AdminApprovePayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	adminID := sharedhttp.UserIDFromContext(r.Context())
	attempt, err := h.svc.ApprovePayout(r.Context(), eventID, adminID)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.OK(w, PayoutDecisionResponse{Status: string(attempt.Status)})
}

// AdminRequestPayoutProof handles POST
// /api/admin/events/{id}/payout/request-proof: the attempt goes back to
// needs_proof with the admin's note.
func (h *EventHandler) AdminRequestPayoutProof(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	var req PayoutProofNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	adminID := sharedhttp.UserIDFromContext(r.Context())
	attempt, err := h.svc.RequestPayoutProof(r.Context(), eventID, adminID, req.Note)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.OK(w, PayoutDecisionResponse{Status: string(attempt.Status)})
}

// AdminRejectPayout handles POST /api/admin/events/{id}/payout/reject: the
// payout is rejected, the event cancelled, and the payment service refunds
// every confirmed buyer.
func (h *EventHandler) AdminRejectPayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	var req PayoutRejectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sharedhttp.BadRequest(w, "invalid request body")
		return
	}
	if err := h.validate.Struct(req); err != nil {
		sharedhttp.BadRequest(w, err.Error())
		return
	}
	adminID := sharedhttp.UserIDFromContext(r.Context())
	attempt, err := h.svc.RejectPayout(r.Context(), eventID, adminID, req.Reason)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.OK(w, PayoutDecisionResponse{Status: string(attempt.Status)})
}

func (h *EventHandler) writePayoutError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrEventNotFound):
		sharedhttp.NotFound(w, err.Error())
	case errors.Is(err, domain.ErrNotEventOwner):
		sharedhttp.Forbidden(w, err.Error())
	case errors.Is(err, domain.ErrPayoutNotUnderReview),
		errors.Is(err, domain.ErrPayoutNotAwaitingProof):
		sharedhttp.Conflict(w, err.Error())
	case errors.Is(err, domain.ErrPayoutReviewNoteEmpty):
		sharedhttp.BadRequest(w, err.Error())
	case errors.Is(err, domain.ErrEventNotPayoutable),
		errors.Is(err, domain.ErrEventNotEnded),
		errors.Is(err, domain.ErrPayoutExists),
		errors.Is(err, domain.ErrPayoutInFlight),
		errors.Is(err, domain.ErrPayoutNotRetryable),
		errors.Is(err, domain.ErrPayoutNoEarnings),
		errors.Is(err, domain.ErrPayoutHoldWindowActive),
		errors.Is(err, domain.ErrPayoutRejected):
		sharedhttp.Conflict(w, err.Error())
	case errors.Is(err, domain.ErrPayoutAccountAbsent),
		errors.Is(err, domain.ErrInvalidPayoutBank):
		sharedhttp.BadRequest(w, err.Error())
	default:
		sharedhttp.InternalServerError(w, "payout operation failed")
	}
}

func reservationsOpen(e *domain.Event) bool {
	if e.Status != sdomain.EventStatusPublished {
		return false
	}
	now := time.Now()
	return !now.Before(e.StartAt) && now.Before(e.EndAt)
}

// ListAdminPayouts handles GET /api/admin/payouts (admin only). It returns the
// newest payout attempt of every event that has one — the payout queue where a
// failed attempt can be retried and a held attempt reviewed. ?status= filters
// the queue (e.g. under_review, needs_proof, failed).
func (h *EventHandler) ListAdminPayouts(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	status := r.URL.Query().Get("status")
	rows, err := h.svc.ListAdminPayouts(r.Context(), status, limit)
	if err != nil {
		sharedhttp.InternalServerError(w, "failed to list payouts")
		return
	}
	out := make([]AdminPayoutResponse, 0, len(rows))
	for _, row := range rows {
		completedAt := ""
		if row.CompletedAt != nil {
			completedAt = row.CompletedAt.Format(time.RFC3339)
		}
		out = append(out, AdminPayoutResponse{
			EventID:               row.EventID,
			EventTitle:            row.EventTitle,
			Attempt:               row.Attempt,
			OrganizerID:           row.OrganizerID,
			BankCode:              row.BankCode,
			BankAccountNumber:     row.BankAccountNumber,
			BankAccountHolderName: row.BankAccountHolderName,
			Status:                string(row.Status),
			AmountRupiah:          row.AmountRupiah,
			CollectableRupiah:     row.CollectableRupiah,
			ProviderRef:           row.ProviderRef,
			FailureReason:         row.FailureReason,
			ReviewReasons:         nonNil(row.ReviewReasons),
			ReviewNote:            row.ReviewNote,
			OpenComplaintsCount:   row.OpenComplaintsCount,
			EvidenceCount:         row.EvidenceCount,
			RequestedAt:           row.RequestedAt.Format(time.RFC3339),
			CompletedAt:           completedAt,
		})
	}
	sharedhttp.OK(w, out)
}

// AdminRetryPayout handles POST /api/admin/events/{id}/payout/retry (admin
// only). It creates the next payout attempt for an event, reusing the
// organizer's saved account — an admin resolving a failed payout, not choosing
// a destination.
func (h *EventHandler) AdminRetryPayout(w http.ResponseWriter, r *http.Request) {
	eventID := chi.URLParam(r, "id")
	attempt, err := h.svc.RetryPayoutAsAdmin(r.Context(), eventID)
	if err != nil {
		h.writePayoutError(w, err)
		return
	}
	sharedhttp.Accepted(w, attemptResponse(*attempt))
}
