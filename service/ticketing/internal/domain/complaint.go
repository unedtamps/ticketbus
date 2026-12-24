package domain

import (
	"io"
	"time"
)

const (
	ComplaintStatusOpen      = "open"
	ComplaintStatusDismissed = "dismissed"
	ComplaintStatusUpheld    = "upheld"
)

var ValidComplaintReasons = map[string]struct{}{
	"event_not_held":           {},
	"cancelled_without_refund": {},
	"misrepresentation":        {},
	"other":                    {},
}

func ValidComplaintReason(reason string) bool {
	_, ok := ValidComplaintReasons[reason]
	return ok
}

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

type ComplaintState struct {
	Complaint      *EventComplaint `json:"complaint"`
	CanComplain    bool            `json:"can_complain"`
	WindowOpensAt  time.Time       `json:"window_opens_at"`
	WindowClosesAt time.Time       `json:"window_closes_at"`
}

type ReviewDecision struct {
	Reasons []string
	Note    string
	AdminID string
}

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

type PayoutProofImage struct {
	ContentType string
	Size        int64
	Body        io.Reader
}
