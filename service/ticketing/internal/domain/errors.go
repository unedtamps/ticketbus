package domain

import "errors"

var (
	ErrOrganizerExists     = errors.New("organizer already exists for this user")
	ErrOrganizerNotFound   = errors.New("organizer not found")
	ErrEventNotFound       = errors.New("event not found")
	ErrEventNotEditable    = errors.New("event is not in an editable state")
	ErrEventNotCancellable = errors.New("only published events can be cancelled")
	// ErrCancelAfterEnd separates the two cancellation paths: until the event
	// ends the organizer may still cancel it, afterwards only an admin may.
	// An organizer who could cancel a finished event would both collect the
	// payout and get every ticket refunded.
	ErrCancelAfterEnd      = errors.New("an ended event can only be cancelled by an admin")
	ErrEventNotCancelled   = errors.New("only cancelled events can be reprocessed")
	ErrEventNotPayoutable  = errors.New("event is not eligible for payout")
	ErrEventNotEnded       = errors.New("event has not ended yet")
	ErrPayoutExists        = errors.New("a payout has already been requested for this event")
	ErrPayoutInFlight      = errors.New("a payout for this event is already in progress")
	ErrPayoutNotRetryable  = errors.New("only a failed payout can be retried")
	ErrPayoutNoEarnings    = errors.New("there is nothing left to pay out for this event")
	ErrPayoutNotFound      = errors.New("payout not found")
	ErrPayoutAccountAbsent = errors.New("payout account is not set")
	ErrInvalidPayoutBank   = errors.New("invalid bank account details")
	// ErrPayoutHoldWindowActive: the buyer complaint window after the event is
	// still open, so the payout gate is not released yet.
	ErrPayoutHoldWindowActive = errors.New("payout is on hold until the complaint window closes")
	// ErrPayoutRejected: an admin rejected this event's payout after review.
	// The event is cancelled and cannot be paid out.
	ErrPayoutRejected = errors.New("this event's payout was rejected")
	// ErrPayoutNotUnderReview: the admin verdict requires an attempt that
	// actually reached the review stage.
	ErrPayoutNotUnderReview = errors.New("payout is not awaiting admin review")
	// ErrPayoutNotAwaitingProof: proof can only be submitted for an attempt
	// that a risk trigger held back.
	ErrPayoutNotAwaitingProof = errors.New("payout is not awaiting proof")
	ErrPayoutProofInvalid     = errors.New("proof requires a clarification and 1-5 images")
	ErrPayoutReviewNoteEmpty  = errors.New("a note is required for this payout decision")
	ErrNotEventOwner          = errors.New("you do not own this event")
	ErrInvalidStatus          = errors.New("invalid event status")
	ErrEventInvalidCategory   = errors.New("invalid event category")
	ErrTicketTypesEmpty       = errors.New("at least one ticket type is required")
	ErrCapacityExceeded       = errors.New("total ticket quantity exceeds venue capacity")

	ErrNoSeatsAvailable       = errors.New("not enough seats available")
	ErrReservationNotFound    = errors.New("reservation not found or expired")
	ErrReservationExpired     = errors.New("reservation has expired")
	ErrBookingNotFound        = errors.New("booking not found")
	ErrInvalidQuantity        = errors.New("invalid quantity")
	ErrEventNotActive         = errors.New("event is not active for reservations")
	ErrEventNotStarted        = errors.New("event has not started yet")
	ErrEventInvalidWindow     = errors.New("end time must be after start time")
	ErrEventEnded             = errors.New("event has already ended")
	ErrPriceMismatch          = errors.New("unit_price_rupiah does not match ticket type price")
	ErrPaymentUnavailable     = errors.New("payment service unavailable")
	ErrIdempotencyKeyRequired = errors.New("Idempotency-Key is required")
	ErrIdempotencyConflict    = errors.New("idempotency key already used with a different request")

	ErrImageUnsupported = errors.New("image must be jpeg, png, or webp")
	ErrImageTooLarge    = errors.New("image exceeds the 5 MB limit")

	// Buyer complaints (post-event, inside the payout hold window).
	ErrComplaintInvalidReason = errors.New("invalid complaint reason")
	ErrComplaintNotEligible   = errors.New("only a confirmed booker can complain about this event")
	ErrComplaintWindowNotOpen = errors.New("the complaint window has not opened yet")
	ErrComplaintWindowClosed  = errors.New("the complaint window has closed")
	ErrComplaintAlreadyExists = errors.New("you already filed a complaint for this event")
	ErrComplaintNotFound      = errors.New("complaint not found")
)
