package domain

import (
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
)

// Risk triggers that hold a payout request for proof and admin review. Every
// trigger present is recorded on the attempt so the queue explains itself.
const (
	ReviewReasonComplaint   = "complaint"
	ReviewReasonFirstPayout = "first_payout"
	ReviewReasonHighAmount  = "high_amount"
)

// OrganizerPayoutAccount is the bank destination an organizer uses for event
// payouts. It is stored in the ticketing database and can be updated at any
// time; each payout attempt snapshots it.
type OrganizerPayoutAccount struct {
	OrganizerID           string    `json:"organizer_id"`
	BankCode              string    `json:"bank_code"`
	BankAccountNumber     string    `json:"bank_account_number"`
	BankAccountHolderName string    `json:"bank_account_holder_name"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// EventPayoutAttempt is one payout attempt for an event. An event may have
// several attempts: a retry after a failure, or a top-up that collects
// transactions which completed after an earlier payout. The bank details are
// snapshotted so later account changes never rewrite history.
type EventPayoutAttempt struct {
	ID                    string           `json:"id"`
	EventID               string           `json:"event_id"`
	Attempt               int              `json:"attempt"`
	OrganizerID           string           `json:"organizer_id"`
	BankCode              string           `json:"bank_code"`
	BankAccountNumber     string           `json:"bank_account_number"`
	BankAccountHolderName string           `json:"bank_account_holder_name"`
	Status                dto.PayoutStatus `json:"status"`
	AmountRupiah          int64            `json:"amount_rupiah"`
	Provider              string           `json:"provider"`
	ProviderRef           string           `json:"provider_ref,omitempty"`
	FailureReason         string           `json:"failure_reason,omitempty"`
	// ReviewReasons are the risk triggers that held this attempt before the
	// gateway saw it: "complaint", "first_payout", "high_amount".
	ReviewReasons []string   `json:"review_reasons"`
	ReviewNote    string     `json:"review_note,omitempty"`
	ReviewedBy    *string    `json:"reviewed_by,omitempty"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	RequestedAt   time.Time  `json:"requested_at"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// AdminPayoutRow is one row of the admin payout queue: the newest attempt of
// an event, with the event title so the queue is readable without a lookup.
type AdminPayoutRow struct {
	ID                    string           `json:"id"`
	EventID               string           `json:"event_id"`
	EventTitle            string           `json:"event_title"`
	Attempt               int              `json:"attempt"`
	OrganizerID           string           `json:"organizer_id"`
	BankCode              string           `json:"bank_code"`
	BankAccountNumber     string           `json:"bank_account_number"`
	BankAccountHolderName string           `json:"bank_account_holder_name"`
	Status                dto.PayoutStatus `json:"status"`
	AmountRupiah          int64            `json:"amount_rupiah"`
	// CollectableRupiah is what a retry would actually send: confirmed revenue
	// minus what was already paid out. Zero means there is nothing left to pay
	// (the no_earnings case) — a retry cannot help.
	CollectableRupiah   int64      `json:"collectable_rupiah"`
	Provider            string     `json:"provider"`
	ProviderRef         string     `json:"provider_ref,omitempty"`
	FailureReason       string     `json:"failure_reason,omitempty"`
	ReviewReasons       []string   `json:"review_reasons"`
	ReviewNote          string     `json:"review_note,omitempty"`
	OpenComplaintsCount int        `json:"open_complaints_count"`
	EvidenceCount       int        `json:"evidence_count"`
	RequestedAt         time.Time  `json:"requested_at"`
	CompletedAt         *time.Time `json:"completed_at,omitempty"`
}

// EventPayoutSummary is the event-level payout state derived from its
// attempts: the cumulative amount paid out and the aggregate status.
//
// The status rule keeps a successful payout visible: if any attempt paid out,
// the event counts as paid_out even when a later attempt failed (a retry or a
// top-up with nothing to collect).
type EventPayoutSummary struct {
	EventID      string           `json:"event_id"`
	Status       dto.PayoutStatus `json:"status"`
	AmountRupiah int64            `json:"amount_rupiah"`
	// CollectableRupiah is what a retry would actually send: confirmed revenue
	// minus what was already paid out. Zero means there is nothing left to pay
	// (the no_earnings case) — a retry cannot help.
	CollectableRupiah int64                `json:"collectable_rupiah"`
	Attempts          int                  `json:"attempts"`
	AttemptsList      []EventPayoutAttempt `json:"attempts_list"`
	ProviderRef       string               `json:"provider_ref,omitempty"`
	FailureReason     string               `json:"failure_reason,omitempty"`
	RequestedAt       *time.Time           `json:"requested_at,omitempty"`
	CompletedAt       *time.Time           `json:"completed_at,omitempty"`

	// Review state of the latest attempt. ReviewReasons is empty until a risk
	// trigger holds the payout.
	ReviewReasons []string `json:"review_reasons"`
	ReviewNote    string   `json:"review_note,omitempty"`

	// Buyer complaints filed inside the post-event hold window. Open ones keep
	// the payout gate closed.
	Complaints          []EventComplaint `json:"complaints"`
	OpenComplaintsCount int              `json:"open_complaints_count"`

	// Proof the organizer submitted for a held attempt, oldest first.
	EvidenceSubmissions []PayoutEvidence `json:"evidence_submissions"`

	// HoldWindowEndsAt is end_at + the configured hold window: when buyers can
	// no longer complain and the payout can be requested.
	HoldWindowEndsAt time.Time `json:"hold_window_ends_at"`
	// PayoutEligible reports whether the organizer can request a payout now.
	PayoutEligible bool `json:"payout_eligible"`
}
