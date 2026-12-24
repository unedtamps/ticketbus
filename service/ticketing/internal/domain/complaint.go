package domain

import (
	"io"
	"time"
)

// Complaint statuses. An open complaint holds the payout gate; a dismissal
// releases it, an upheld complaint rejects the payout and cancels the event.
const (
	ComplaintStatusOpen      = "open"
	ComplaintStatusDismissed = "dismissed"
	ComplaintStatusUpheld    = "upheld"
)

// ValidComplaintReasons is the closed set of buyer complaint reasons. Message
// keys, not prose: the UI renders the wording.
var ValidComplaintReasons = map[string]struct{}{
	"event_not_held":           {},
	"cancelled_without_refund": {},
	"misrepresentation":        {},
	"other":                    {},
}

// ValidComplaintReason reports whether reason is one of the accepted keys.
func ValidComplaintReason(reason string) bool {
	_, ok := ValidComplaintReasons[reason]
	return ok
}

// EventComplaint is one buyer complaint against a finished event. Only a
// confirmed booker of the event may file one, and only inside the post-event
// hold window.
type EventComplaint struct {
	ID          string     `json:"id"`
	EventID     string     `json:"event_id"`
	BookingID   string     `json:"booking_id"`
	UserID      string     `json:"user_id"`
	Reason      string     `json:"reason"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	ResolvedBy  *string    `json:"resolved_by,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// ComplaintState is the customer's view of the post-event complaint window:
// what they already filed, whether they may file now, and when the window
// opens and closes.
type ComplaintState struct {
	Complaint      *EventComplaint `json:"complaint"`
	CanComplain    bool            `json:"can_complain"`
	WindowOpensAt  time.Time       `json:"window_opens_at"`
	WindowClosesAt time.Time       `json:"window_closes_at"`
}

// ReviewDecision is one admin verdict on a held payout: the reasons it was
// held (snapshotted at request time), the admin's note, and who decided.
type ReviewDecision struct {
	Reasons []string
	Note    string
	AdminID string
}

// PayoutEvidence is one proof submission for a held payout attempt. Round
// starts at 1 for the first submission and increases when the admin sends the
// attempt back for more proof.
type PayoutEvidence struct {
	ID            string    `json:"id"`
	AttemptID     string    `json:"attempt_id"`
	EventID       string    `json:"event_id"`
	OrganizerID   string    `json:"organizer_id"`
	Round         int       `json:"round"`
	Clarification string    `json:"clarification"`
	ImageKeys     []string  `json:"image_keys"`
	AdminNote     string    `json:"admin_note,omitempty"`
	SubmittedAt   time.Time `json:"submitted_at"`
}

// PayoutProofImage is one uploaded image attached to a proof submission. The
// handler sniffs the content type; the service stores it under the attempt's
// evidence prefix.
type PayoutProofImage struct {
	ContentType string
	Size        int64
	Body        io.Reader
}
