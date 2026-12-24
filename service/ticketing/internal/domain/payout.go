package domain

import (
	"time"

	"github.com/unedtamps/ticketbus/pkg/dto"
)

const (
	ReviewReasonComplaint   = "complaint"
	ReviewReasonFirstPayout = "first_payout"
	ReviewReasonHighAmount  = "high_amount"
)

type OrganizerPayoutAccount struct {
	OrganizerID           string    `json:"organizer_id"`
	BankCode              string    `json:"bank_code"`
	BankAccountNumber     string    `json:"bank_account_number"`
	BankAccountHolderName string    `json:"bank_account_holder_name"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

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
	ReviewReasons         []string         `json:"review_reasons"`
	ReviewNote            string           `json:"review_note,omitempty"`
	ReviewedBy            *string          `json:"reviewed_by,omitempty"`
	ReviewedAt            *time.Time       `json:"reviewed_at,omitempty"`
	RequestedAt           time.Time        `json:"requested_at"`
	CompletedAt           *time.Time       `json:"completed_at,omitempty"`
	CreatedAt             time.Time        `json:"created_at"`
	UpdatedAt             time.Time        `json:"updated_at"`
}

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
	CollectableRupiah     int64            `json:"collectable_rupiah"`
	Provider              string           `json:"provider"`
	ProviderRef           string           `json:"provider_ref,omitempty"`
	FailureReason         string           `json:"failure_reason,omitempty"`
	ReviewReasons         []string         `json:"review_reasons"`
	ReviewNote            string           `json:"review_note,omitempty"`
	OpenComplaintsCount   int              `json:"open_complaints_count"`
	EvidenceCount         int              `json:"evidence_count"`
	RequestedAt           time.Time        `json:"requested_at"`
	CompletedAt           *time.Time       `json:"completed_at,omitempty"`
}

type EventPayoutSummary struct {
	EventID           string               `json:"event_id"`
	Status            dto.PayoutStatus     `json:"status"`
	AmountRupiah      int64                `json:"amount_rupiah"`
	CollectableRupiah int64                `json:"collectable_rupiah"`
	Attempts          int                  `json:"attempts"`
	AttemptsList      []EventPayoutAttempt `json:"attempts_list"`
	ProviderRef       string               `json:"provider_ref,omitempty"`
	FailureReason     string               `json:"failure_reason,omitempty"`
	RequestedAt       *time.Time           `json:"requested_at,omitempty"`
	CompletedAt       *time.Time           `json:"completed_at,omitempty"`

	ReviewReasons []string `json:"review_reasons"`
	ReviewNote    string   `json:"review_note,omitempty"`

	Complaints          []EventComplaint `json:"complaints"`
	OpenComplaintsCount int              `json:"open_complaints_count"`

	EvidenceSubmissions []PayoutEvidence `json:"evidence_submissions"`

	HoldWindowEndsAt time.Time `json:"hold_window_ends_at"`
	PayoutEligible   bool      `json:"payout_eligible"`
}
