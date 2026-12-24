package domain

import (
	"strings"
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
)

const DefaultEventCategory = "other"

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

	ReservationsOpen bool `json:"reservations_open"`

	PayoutStatus       dto.PayoutStatus `json:"payout_status,omitempty"`
	PayoutAmountRupiah int64            `json:"payout_amount_rupiah,omitempty"`
	PayoutRequestedAt  *time.Time       `json:"payout_requested_at,omitempty"`
	PayoutCompletedAt  *time.Time       `json:"payout_completed_at,omitempty"`

	ConfirmedRevenueRupiah int64 `json:"confirmed_revenue_rupiah,omitempty"`

	ComplaintsCount     int `json:"complaints_count,omitempty"`
	OpenComplaintsCount int `json:"open_complaints_count,omitempty"`
}

type OrganizerSummary struct {
	AvailableToCollect int64 `json:"available_to_collect"`
	ConfirmedTotal     int64 `json:"confirmed_total"`
	PaidOutTotal       int64 `json:"paid_out_total"`
	CollectableEvents  int   `json:"collectable_events"`
}

type TicketType struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	Name        string `json:"name"`
	PriceRupiah int    `json:"price_rupiah"`
	Quantity    int    `json:"quantity"`
	Available   int    `json:"available"`
	MaxPerOrder int    `json:"max_per_order"`
}
