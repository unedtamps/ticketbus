package domain

import (
	"strings"
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
)

// DefaultEventCategory is the category an event falls back to when the client
// omits one, so legacy payloads keep working.
const DefaultEventCategory = "other"

// eventCategories is the canonical set of category slugs an event may carry.
// Clients may send any casing or surrounding whitespace; NormalizeEventCategory
// maps it onto one of these.
var eventCategories = map[string]struct{}{
	"music":      {},
	"conference": {},
	"workshop":   {},
	"sports":     {},
	"festival":   {},
	"theater":    {},
	"community":  {},
	"other":      {},
}

// NormalizeEventCategory trims and lowercases raw and reports whether it is a
// canonical category slug. An empty value normalizes to DefaultEventCategory
// and is always valid.
func NormalizeEventCategory(raw string) (string, bool) {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" {
		return DefaultEventCategory, true
	}
	if _, ok := eventCategories[c]; !ok {
		return "", false
	}
	return c, true
}

// Event is the aggregate root for events.
type Event struct {
	ID            string          `json:"id"`
	OrganizerID   string          `json:"organizer_id"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Category      string          `json:"category"`
	ImageKey      string          `json:"image_key,omitempty"`
	VenueName     string          `json:"venue_name"`
	VenueAddress  string          `json:"venue_address"`
	VenueCapacity int             `json:"venue_capacity"`
	StartAt       time.Time       `json:"start_at"`
	EndAt         time.Time       `json:"end_at"`
	Status        dto.EventStatus `json:"status"`
	ReviewedBy    *string         `json:"reviewed_by,omitempty"`
	ReviewedAt    *time.Time      `json:"reviewed_at,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`

	// ReservationsOpen reports whether the event currently accepts
	// reservations: published, already started, and not over.
	ReservationsOpen bool `json:"reservations_open"`

	// Payout view fields, populated only by organizer-scoped queries
	// (GET /api/events/mine, GET /api/events/{id}/payout).
	PayoutStatus       dto.PayoutStatus `json:"payout_status,omitempty"`
	PayoutAmountRupiah int64            `json:"payout_amount_rupiah,omitempty"`
	PayoutRequestedAt  *time.Time       `json:"payout_requested_at,omitempty"`
	PayoutCompletedAt  *time.Time       `json:"payout_completed_at,omitempty"`

	// ConfirmedRevenueRupiah is the sum of confirmed bookings for the event —
	// what it has earned so far. Combined with PayoutAmountRupiah it yields
	// what is still collectable. Organizer-scoped queries only.
	ConfirmedRevenueRupiah int64 `json:"confirmed_revenue_rupiah,omitempty"`

	// Buyer complaint counts, so the organizer sees open complaints from My
	// Events before requesting a payout. Organizer-scoped queries only.
	ComplaintsCount     int `json:"complaints_count,omitempty"`
	OpenComplaintsCount int `json:"open_complaints_count,omitempty"`
}

// OrganizerSummary aggregates an organizer's events for the dashboard header.
// It is computed over every event, not one page, so paging the list cannot
// change the figures.
type OrganizerSummary struct {
	// AvailableToCollect sums max(confirmed - paidOut, 0) per event, matching
	// the per-row "Collect" amount — a failed payout stays collectable.
	AvailableToCollect int64 `json:"available_to_collect"`
	ConfirmedTotal     int64 `json:"confirmed_total"`
	PaidOutTotal       int64 `json:"paid_out_total"`
	// CollectableEvents counts events with anything left to collect.
	CollectableEvents int `json:"collectable_events"`
}

// TicketType represents a ticket category for an event.
type TicketType struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	Name        string `json:"name"`
	PriceRupiah int    `json:"price_rupiah"`
	Quantity    int    `json:"quantity"`
	Available   int    `json:"available"`
	MaxPerOrder int    `json:"max_per_order"`
}
