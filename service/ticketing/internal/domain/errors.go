package domain

import "errors"

var (
	ErrOrganizerExists     = errors.New("organizer already exists for this user")
	ErrOrganizerNotFound   = errors.New("organizer not found")
	ErrEventNotFound       = errors.New("event not found")
	ErrEventNotEditable    = errors.New("event is not in an editable state")
	ErrEventNotApprovable  = errors.New("only pending events can be approved or rejected")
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
	ErrNotEventOwner       = errors.New("you do not own this event")
	ErrInvalidStatus       = errors.New("invalid event status")
	ErrTicketTypesEmpty    = errors.New("at least one ticket type is required")
	ErrCapacityExceeded    = errors.New("total ticket quantity exceeds venue capacity")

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
)
