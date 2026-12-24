package handler

import (
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
)

type CreateEventRequest struct {
	Title         string              `json:"title" validate:"required"`
	Description   string              `json:"description"`
	Category      string              `json:"category"`
	VenueName     string              `json:"venue_name" validate:"required"`
	VenueAddress  string              `json:"venue_address" validate:"required"`
	VenueCapacity int                 `json:"venue_capacity" validate:"required,min=1"`
	StartAt       time.Time           `json:"start_at" validate:"required"`
	EndAt         time.Time           `json:"end_at" validate:"required"`
	TicketTypes   []TicketTypeRequest `json:"ticket_types" validate:"required,min=1,dive"`
}

type TicketTypeRequest struct {
	Name        string `json:"name" validate:"required"`
	PriceRupiah int    `json:"price_rupiah" validate:"required,min=0"`
	Quantity    int    `json:"quantity" validate:"required,min=1"`
	MaxPerOrder int    `json:"max_per_order" validate:"omitempty,min=1"`
}

type UpdateEventRequest struct {
	Title       string    `json:"title" validate:"required"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	StartAt     time.Time `json:"start_at" validate:"required"`
	EndAt       time.Time `json:"end_at" validate:"required"`
}

type ComplaintRequest struct {
	Reason      string `json:"reason" validate:"required"`
	Description string `json:"description"`
}

type EventComplaintResponse struct {
	ID          string     `json:"id"`
	EventID     string     `json:"event_id"`
	BookingID   string     `json:"booking_id"`
	UserID      string     `json:"user_id"`
	Reason      string     `json:"reason"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

type MyComplaintResponse struct {
	Complaint      *EventComplaintResponse `json:"complaint"`
	CanComplain    bool                    `json:"can_complain"`
	WindowOpensAt  time.Time               `json:"window_opens_at"`
	WindowClosesAt time.Time               `json:"window_closes_at"`
}

type PayoutProofNoteRequest struct {
	Note string `json:"note" validate:"required"`
}

type PayoutRejectRequest struct {
	Reason string `json:"reason" validate:"required"`
}

type PayoutDecisionResponse struct {
	Status string `json:"status"`
}

type EventResponse struct {
	ID            string              `json:"id"`
	OrganizerID   string              `json:"organizer_id"`
	Title         string              `json:"title"`
	Description   string              `json:"description"`
	Category      string              `json:"category"`
	ImageURL      string              `json:"image_url,omitempty"`
	VenueName     string              `json:"venue_name"`
	VenueAddress  string              `json:"venue_address"`
	VenueCapacity int                 `json:"venue_capacity"`
	StartAt       time.Time           `json:"start_at"`
	EndAt         time.Time           `json:"end_at"`
	Status        sdomain.EventStatus `json:"status"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	// ReservationsOpen reports whether the event currently accepts
	// reservations. The server enforces the same rule; this only tells the UI
	// what to show.
	ReservationsOpen bool `json:"reservations_open"`
}

type EventDetailResponse struct {
	Event       EventResponse        `json:"event"`
	TicketTypes []TicketTypeResponse `json:"ticket_types"`
}

type TicketTypeResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PriceRupiah int    `json:"price_rupiah"`
	Quantity    int    `json:"quantity"`
	Available   int    `json:"available"`
	MaxPerOrder int    `json:"max_per_order"`
}

type EventListResponse struct {
	Events []EventResponse `json:"events"`
	Total  int             `json:"total"`
}

// OrganizerEventResponse is the organizer-scoped event view. It embeds the
// public fields and adds payout state; bank details are never returned here.
type OrganizerEventResponse struct {
	EventResponse
	PayoutStatus       string     `json:"payout_status"`
	PayoutAmountRupiah int64      `json:"payout_amount_rupiah"`
	PayoutRequestedAt  *time.Time `json:"payout_requested_at,omitempty"`
	PayoutCompletedAt  *time.Time `json:"payout_completed_at,omitempty"`
	// ConfirmedRevenueRupiah is the event's confirmed booking revenue. The
	// still-collectable amount is this minus PayoutAmountRupiah; the client
	// derives it so both figures stay visible.
	ConfirmedRevenueRupiah int64 `json:"confirmed_revenue_rupiah"`
	ComplaintsCount        int   `json:"complaints_count"`
	OpenComplaintsCount    int   `json:"open_complaints_count"`
}

// OrganizerEventListResponse is one page of an organizer's events plus the
// aggregate figures for the whole account. The summary is not page-scoped, so
// the dashboard header stays correct while the list pages.
type OrganizerEventListResponse struct {
	Events []OrganizerEventResponse `json:"events"`
	// NextCursor is opaque. Empty means this is the last page.
	NextCursor string                   `json:"next_cursor"`
	Summary    OrganizerSummaryResponse `json:"summary"`
}

type OrganizerSummaryResponse struct {
	AvailableToCollect int64 `json:"available_to_collect"`
	ConfirmedTotal     int64 `json:"confirmed_total"`
	PaidOutTotal       int64 `json:"paid_out_total"`
	CollectableEvents  int   `json:"collectable_events"`
}

type PayoutAccountRequest struct {
	BankCode              string `json:"bank_code" validate:"required"`
	BankAccountNumber     string `json:"bank_account_number" validate:"required"`
	BankAccountHolderName string `json:"bank_account_holder_name" validate:"required"`
}

type PayoutAccountResponse struct {
	BankCode              string    `json:"bank_code"`
	BankAccountNumber     string    `json:"bank_account_number"`
	BankAccountHolderName string    `json:"bank_account_holder_name"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

type PayoutResponse struct {
	EventID       string                  `json:"event_id"`
	Status        string                  `json:"status"`
	AmountRupiah  int64                   `json:"amount_rupiah"`
	Attempts      int                     `json:"attempts"`
	AttemptList   []PayoutAttemptResponse `json:"attempts_list"`
	ProviderRef   string                  `json:"provider_ref,omitempty"`
	FailureReason string                  `json:"failure_reason,omitempty"`
	RequestedAt   *time.Time              `json:"requested_at,omitempty"`
	CompletedAt   *time.Time              `json:"completed_at,omitempty"`
}

type EventPayoutSummaryResponse struct {
	PayoutResponse
	CollectableRupiah   int64                    `json:"collectable_rupiah"`
	ReviewReasons       []string                 `json:"review_reasons"`
	ReviewNote          string                   `json:"review_note"`
	OpenComplaintsCount int                      `json:"open_complaints_count"`
	Complaints          []EventComplaintResponse `json:"complaints"`
	EvidenceSubmissions []PayoutEvidenceResponse `json:"evidence_submissions"`
	HoldWindowEndsAt    time.Time                `json:"hold_window_ends_at"`
	PayoutEligible      bool                     `json:"payout_eligible"`
}

type PayoutEvidenceResponse struct {
	ID            string    `json:"id"`
	AttemptID     string    `json:"attempt_id"`
	EventID       string    `json:"event_id"`
	Round         int       `json:"round"`
	Clarification string    `json:"clarification"`
	ImageURLs     []string  `json:"image_urls"`
	AdminNote     string    `json:"admin_note"`
	SubmittedAt   time.Time `json:"submitted_at"`
}

type PayoutAttemptResponse struct {
	EventID               string     `json:"event_id"`
	Attempt               int        `json:"attempt"`
	Status                string     `json:"status"`
	AmountRupiah          int64      `json:"amount_rupiah"`
	BankCode              string     `json:"bank_code,omitempty"`
	BankAccountNumber     string     `json:"bank_account_number,omitempty"`
	BankAccountHolderName string     `json:"bank_account_holder_name,omitempty"`
	ProviderRef           string     `json:"provider_ref,omitempty"`
	FailureReason         string     `json:"failure_reason,omitempty"`
	ReviewReasons         []string   `json:"review_reasons"`
	ReviewNote            string     `json:"review_note"`
	ReviewedAt            *time.Time `json:"reviewed_at,omitempty"`
	RequestedAt           time.Time  `json:"requested_at"`
	CompletedAt           *time.Time `json:"completed_at,omitempty"`
}

// PayoutRequestResponse is the organizer's payout request result. Status is
// "pending" when the payout went straight to the gateway and "needs_proof" when
// a risk trigger held it for review.
type PayoutRequestResponse struct {
	AttemptID     string    `json:"attempt_id"`
	EventID       string    `json:"event_id"`
	Attempt       int       `json:"attempt"`
	Status        string    `json:"status"`
	ReviewReasons []string  `json:"review_reasons"`
	RequestedAt   time.Time `json:"requested_at"`
}

type AdminPayoutResponse struct {
	EventID               string   `json:"event_id"`
	EventTitle            string   `json:"event_title"`
	Attempt               int      `json:"attempt"`
	OrganizerID           string   `json:"organizer_id"`
	BankCode              string   `json:"bank_code"`
	BankAccountNumber     string   `json:"bank_account_number"`
	BankAccountHolderName string   `json:"bank_account_holder_name"`
	Status                string   `json:"status"`
	AmountRupiah          int64    `json:"amount_rupiah"`
	CollectableRupiah     int64    `json:"collectable_rupiah"`
	ProviderRef           string   `json:"provider_ref,omitempty"`
	FailureReason         string   `json:"failure_reason,omitempty"`
	ReviewReasons         []string `json:"review_reasons"`
	ReviewNote            string   `json:"review_note"`
	OpenComplaintsCount   int      `json:"open_complaints_count"`
	EvidenceCount         int      `json:"evidence_count"`
	RequestedAt           string   `json:"requested_at"`
	CompletedAt           string   `json:"completed_at,omitempty"`
}
