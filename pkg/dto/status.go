package dto

// EventStatus represents the lifecycle state of an event.
//
// Events are published the moment they are created: the organizer is trusted
// up front and there is no pre-event admin approval. Draft is kept for events
// saved before instant publishing existed; cancelled is terminal.
type EventStatus string

const (
	EventStatusDraft     EventStatus = "draft"
	EventStatusPublished EventStatus = "published"
	EventStatusCancelled EventStatus = "cancelled"
)

// PayoutStatus represents the state of an event payout, both on the ticketing
// side (event_payouts) and per transaction on the payment side.
//
// The review states sit before a payout reaches the gateway:
// needs_proof → under_review → pending, or under_review → rejected.
type PayoutStatus string

const (
	PayoutStatusNone        PayoutStatus = "none"
	PayoutStatusNeedsProof  PayoutStatus = "needs_proof"
	PayoutStatusUnderReview PayoutStatus = "under_review"
	PayoutStatusPending     PayoutStatus = "pending"
	PayoutStatusPaidOut     PayoutStatus = "paid_out"
	PayoutStatusFailed      PayoutStatus = "failed"
	PayoutStatusRejected    PayoutStatus = "rejected"
)
