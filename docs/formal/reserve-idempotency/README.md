# Reserve idempotency — formal model

This directory holds the TLA+ model for the double-reserve-on-retry problem and
the two TLC runs that bracket the fix.

Status: **implemented on 2026-11-15** in migration
`migrations/ticketing/013_add_booking_idempotency.up.sql` and
`BookingService.ReserveWithIdempotency`. The proposed config now describes the
code path; the current config remains the counterexample baseline.

## What is modeled

A customer sends `POST /api/bookings/reserve`. The server commits the booking
and decrements `ticket_types.available_seat`, but the connection drops before
the `201` reaches the browser. The browser retries the same user intent.

- `ReserveIdempotency.current.cfg` — `UseIdempotency = FALSE`, matching the
  code today. The retry creates a second pending booking and consumes a second
  seat.
- `ReserveIdempotency.proposed.cfg` — `UseIdempotency = TRUE`, matching the
  planned `(user_id, idempotency_key)` uniqueness. The retry replays the first
  booking and leaves the counter alone.

The model treats `BookingRepo.CreateReservation` as one indivisible step, which
is what the database transaction is. The planned unique index is what makes the
duplicate decision atomic inside that step. The model deliberately does not
split the transaction into check-then-insert, because the implementation must
not either.

## Run

```sh
cd docs/formal/reserve-idempotency

# Expected: SingleBookingPerKey is violated.
tlc -config ReserveIdempotency.current.cfg ReserveIdempotency.tla

# Expected: no error.
tlc -config ReserveIdempotency.proposed.cfg ReserveIdempotency.tla
```

Tool used: TLC2 2026.11.06.222357 (`/usr/local/bin/tlc`, Java 25).

## Results

### Current code — fails as expected

`SingleBookingPerKey` is violated at depth 5:

1. `Send("k1")` — the browser sends the first request.
2. `ServerCreate("k1")` — seats `2 -> 1`, `bookingCount[k1] = 1`, and the
   response is lost (`clientState[k1] = "retry"`).
3. `Send("k1")` — the browser retries the same intent.
4. `ServerCreate("k1")` — seats `1 -> 0`, `bookingCount[k1] = 2`.

The full log is in [`results/current.log`](results/current.log).

### Proposed code — passes

TLC checked the complete reachable graph:

```text
Model checking completed. No error has been found.
49 states generated, 29 distinct states found, 0 states left on queue.
The depth of the complete state graph search is 6.
```

The full log is in [`results/proposed.log`](results/proposed.log).

## Bounds and assumptions

- Two idempotency keys and a ticket type with capacity 2. Two seats are needed
  so the retry can succeed and duplicate the booking; with one seat the retry
  would hit `SoldOut` and the bug would hide.
- One in-flight request per key. This is the retry-after-lost-response case.
- Concurrent requests with the same key are handled by the database unique
  index and the atomic transaction, not by a separate model step. The plan
  requires the unique index to be in the same transaction as the booking insert.
- Payment creation, the outbox dispatcher, and expiry are out of scope. The
  property only concerns booking creation and seat decrement.
- Key reuse with a different request body is out of scope for the model; the
  plan adds a request fingerprint and a `409` for that case.
- The model is a safety check, not a liveness check.

## Code this model describes

- `service/ticketing/internal/handler/booking_handler.go` — reserve handler.
- `service/ticketing/internal/application/booking/reserve_service.go` — hold
  computation and price checks.
- `service/ticketing/internal/postgres/booking_repo.go` —
  `CreateReservation` and `insertBooking`.
- `service/ticketing/internal/postgres/seat_counter.go` — conditional
  decrement/release.
- `migrations/ticketing/003_create_bookings.up.sql` — current booking columns.

Implementation plan: [`docs/plans/reserve-idempotency.md`](../../plans/reserve-idempotency.md).
