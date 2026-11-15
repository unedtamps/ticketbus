package booking

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	sdto "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/domain"
)

// Reserve creates a temporary reservation in one atomic database transaction.
// The idempotency key is required: the booking is inserted with it first, then
// seat counters are decremented, items are written, and a payment.initiate
// outbox row is written. A repeated key replays the stored booking and reports
// replayed=true.
func (s *BookingService) Reserve(
	ctx context.Context,
	userID, userEmail, eventID string,
	items []domain.BookingItem,
	idempotencyKey string,
) (*domain.Reservation, bool, error) {
	if idempotencyKey == "" {
		return nil, false, domain.ErrIdempotencyKeyRequired
	}
	if len(items) == 0 {
		return nil, false, domain.ErrInvalidQuantity
	}

	now := time.Now()
	status, startAt, endAt, err := s.eventStatus.EventWindow(ctx, eventID)
	if err != nil {
		return nil, false, domain.ErrEventNotFound
	}
	if status != string(sdto.EventStatusPublished) {
		return nil, false, domain.ErrEventNotActive
	}
	if now.Before(startAt) {
		return nil, false, domain.ErrEventNotStarted
	}
	if !now.Before(endAt) {
		return nil, false, domain.ErrEventEnded
	}

	for _, item := range items {
		realPrice, err := s.seatCounter.GetPrice(ctx, eventID, item.TicketTypeID)
		if err != nil {
			return nil, false, err
		}
		if item.UnitPriceRupiah != realPrice {
			return nil, false, fmt.Errorf(
				"%w: expected %d, got %d",
				domain.ErrPriceMismatch,
				realPrice,
				item.UnitPriceRupiah,
			)
		}
	}

	expiresAt := now.Add(time.Duration(s.reservationTTL) * time.Second)
	res := &domain.Reservation{
		BookingID:   uuid.NewString(),
		UserID:      userID,
		EventID:     eventID,
		Items:       items,
		TotalRupiah: calculateTotal(items),
		Status:      "pending",
		ExpiresAt:   expiresAt,
		CreatedAt:   now,
	}
	for i := range res.Items {
		res.Items[i].ID = uuid.NewString()
		res.Items[i].BookingID = res.BookingID
		res.Items[i].TotalPriceRupiah = res.Items[i].UnitPriceRupiah * res.Items[i].Quantity
	}

	fingerprint := requestFingerprint(eventID, items)
	booking := &domain.Booking{
		ID:                 res.BookingID,
		UserID:             res.UserID,
		EventID:            res.EventID,
		Status:             "pending",
		ExpiresAt:          &res.ExpiresAt,
		CustomerEmail:      userEmail,
		IdempotencyKey:     &idempotencyKey,
		RequestFingerprint: fingerprint,
		Items:              res.Items,
	}
	ev := domain.OutboxEvent{
		Topic: sdto.TopicPaymentInitiate,
		Key:   res.BookingID,
		Payload: sdto.PaymentInitiateRequested{
			BookingID:    res.BookingID,
			EventID:      res.EventID,
			UserID:       res.UserID,
			Email:        userEmail,
			AmountRupiah: res.TotalRupiah,
			ExpiresAt:    res.ExpiresAt,
		},
	}

	replayed, existing, err := s.bookingRepo.CreateReservation(ctx, booking, ev)
	if err != nil {
		return nil, false, err
	}
	if replayed {
		if existing.RequestFingerprint != fingerprint {
			return nil, false, domain.ErrIdempotencyConflict
		}
		return reservationFromBooking(existing), true, nil
	}
	return res, false, nil
}

// reservationFromBooking rebuilds the reserve response from a stored booking
// so a replay returns the original booking ID and status.
func reservationFromBooking(b *domain.Booking) *domain.Reservation {
	res := &domain.Reservation{
		BookingID:   b.ID,
		UserID:      b.UserID,
		EventID:     b.EventID,
		Items:       b.Items,
		TotalRupiah: b.TotalRupiah,
		Status:      b.Status,
		CreatedAt:   b.CreatedAt,
	}
	if b.ExpiresAt != nil {
		res.ExpiresAt = *b.ExpiresAt
	}
	return res
}

type fingerprintItem struct {
	TicketTypeID    string `json:"ticket_type_id"`
	Quantity        int    `json:"quantity"`
	UnitPriceRupiah int    `json:"unit_price_rupiah"`
}

// requestFingerprint canonicalises the request so a key reused with a different
// event or item set is detected on replay.
func requestFingerprint(eventID string, items []domain.BookingItem) string {
	sorted := make([]fingerprintItem, len(items))
	for i, item := range items {
		sorted[i] = fingerprintItem{
			TicketTypeID:    item.TicketTypeID,
			Quantity:        item.Quantity,
			UnitPriceRupiah: item.UnitPriceRupiah,
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].TicketTypeID != sorted[j].TicketTypeID {
			return sorted[i].TicketTypeID < sorted[j].TicketTypeID
		}
		if sorted[i].Quantity != sorted[j].Quantity {
			return sorted[i].Quantity < sorted[j].Quantity
		}
		return sorted[i].UnitPriceRupiah < sorted[j].UnitPriceRupiah
	})

	payload := struct {
		EventID string            `json:"event_id"`
		Items   []fingerprintItem `json:"items"`
	}{EventID: eventID, Items: sorted}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// calculateTotal sums the unit prices of all reservation items.
func calculateTotal(items []domain.BookingItem) int {
	total := 0
	for _, item := range items {
		total += item.UnitPriceRupiah * item.Quantity
	}
	return total
}
