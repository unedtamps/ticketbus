package handler

import (
	"github.com/go-chi/chi/v5"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
)

// Routes registers the event HTTP routes onto the provided router.
func (h *EventHandler) Routes(r chi.Router) chi.Router {

	// Public routes
	r.Get("/api/events", h.ListPublished)
	r.Get("/api/events/{id}", h.GetEvent)

	// EO routes
	r.Group(func(r chi.Router) {
		r.Use(sharedhttp.WithUserContext)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).Post("/api/events", h.CreateEvent)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Put("/api/events/{id}", h.UpdateEvent)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Post("/api/events/{id}/cancel", h.CancelEvent)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Post("/api/events/{id}/cancel-reprocess", h.ReprocessCancellation)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Get("/api/events/mine", h.ListMyEvents)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Get("/api/payout-account", h.GetPayoutAccount)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Put("/api/payout-account", h.SetPayoutAccount)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Post("/api/events/{id}/payout", h.RequestPayout)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Get("/api/events/{id}/payout", h.GetPayout)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Post("/api/events/{id}/payout/proof", h.SubmitPayoutProof)
		r.With(sharedhttp.RequireRole(sdomain.RoleEO)).
			Post("/api/events/{id}/photo", h.UploadEventPhoto)

		// Complaint visibility for the event owner or an admin; the service
		// checks ownership.
		r.With(sharedhttp.RequireRole(sdomain.RoleEO, sdomain.RoleAdmin)).
			Get("/api/events/{id}/complaints", h.ListEventComplaints)
	})

	// Customer routes
	r.Group(func(r chi.Router) {
		r.Use(sharedhttp.WithUserContext)
		r.With(sharedhttp.RequireRole(sdomain.RoleCustomer)).
			Post("/api/events/{id}/complaints", h.CreateComplaint)
		r.With(sharedhttp.RequireRole(sdomain.RoleCustomer)).
			Get("/api/events/{id}/complaints/mine", h.GetMyComplaint)
	})

	// Admin routes
	r.Group(func(r chi.Router) {
		r.Use(sharedhttp.WithUserContext)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).Get("/api/admin/events", h.ListAll)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/cancel", h.AdminCancelEvent)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/cancel-reprocess", h.ReprocessCancellation)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Get("/api/admin/payouts", h.ListAdminPayouts)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/payout/retry", h.AdminRetryPayout)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Get("/api/admin/events/{id}/payout", h.AdminGetPayout)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/payout/approve", h.AdminApprovePayout)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/payout/request-proof", h.AdminRequestPayoutProof)
		r.With(sharedhttp.RequireRole(sdomain.RoleAdmin)).
			Post("/api/admin/events/{id}/payout/reject", h.AdminRejectPayout)
	})

	return r
}
