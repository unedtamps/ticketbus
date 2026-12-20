# Reserve tickets

Reserve lets an authenticated customer hold a quantity of one or more ticket
types for a live event. The hold is a `pending` booking plus a decremented
`ticket_types.available_seat`; there is no seat map and no seat number. This
feature covers creation, the inventory guard, the reservation window, price
validation, and the current retry behavior.

## Sub-features

- `reserve-create` returns `201` with a `pending` booking for a live event.
- `reserve-hold` decrements the ticket type's `available` by the requested
  quantity and shows the booking in the customer's list.
- `reserve-no-seats` returns `409` when the conditional counter update finds
  fewer seats than requested.
- `reserve-window` returns `409` when the event is not published, not started,
  or already ended.
- `reserve-price` returns `400` when the client price differs from the stored
  ticket-type price.
- `reserve-retry-replay` proves a repeated request with the same
  `Idempotency-Key` returns the original booking and does not hold seats twice.
- `reserve-requires-key` rejects a request with no `Idempotency-Key` with `400`.

## How to get to it (user POV)

- Open `/events/{id}`, choose quantities with the ticket steppers, choose
  `Review Order`, then `Reserve`.
- The browser sends `POST /api/bookings/reserve` with a Bearer token.
- A direct API client reaches the same endpoint through
  `http://localhost:8100`.

## Driving it with the e2e gateway harness

Preconditions:

- `doctor` reports ready and the stack is owned by this run.
- `fixture` ran and `$OUT/env.sh` is sourced.
- VIP availability is greater than zero.

- **Create a hold.** Reserve 2 VIP seats. Run
  `BOOKING=$($S reserve 2 "$OUT" | tail -1)`. The helper asserts the endpoint
  returned `201`, prints the booking ID, and writes `$OUT/reserve.json`. The
  response has `status: "pending"` and `total_rupiah: 20000`.
- **Read it back.** Run `$S status "$OUT"`. The booking appears exactly once in
  `GET /api/bookings`, and VIP `available` is `VIP_AVAILABLE_BEFORE - 2`.
- **Confirm the stored row.** Run
  `docker exec e2e-postgres-ticketing psql -U ticketbus -d ticketing_db -tAc "select id,status from bookings where id='$BOOKING'"`.
  The row is `pending`.
- **Price mismatch.** Send the same request with `unit_price_rupiah` one rupiah
  higher. Run:

  ```sh
  curl -sS -o "$OUT/price-mismatch.json" -w '%{http_code}\n' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" \
    -H 'Content-Type: application/json' \
    -d "{\"event_id\":\"$EVENT_ID\",\"items\":[{\"ticket_type_id\":\"$VIP_ID\",\"quantity\":1,\"unit_price_rupiah\":$((VIP_PRICE + 1))}]}"
  ```

  Expect `400` and `unit_price_rupiah does not match ticket type price`.
  The seat counter does not move and no booking is created.
- **No seats.** Create a one-seat event as the organizer, approve it as the
  admin, reserve it once, then reserve it again. Run:

  ```sh
  START=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ)
  END=$(date -u -d '+1 day' +%Y-%m-%dT%H:%M:%SZ)
  SMALL=$(curl -sS -X POST "$BASE/api/events" \
    -H "Authorization: Bearer $EO_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"title\":\"Verify One Seat\",\"description\":\"sold out\",\"venue_name\":\"Verify Hall\",\"venue_address\":\"1 Verify St\",\"venue_capacity\":1,\"start_at\":\"$START\",\"end_at\":\"$END\",\"ticket_types\":[{\"name\":\"Only\",\"price_rupiah\":1000,\"quantity\":1,\"max_per_order\":1}]}" \
    | jq -r '.data.id')
  curl -sS -X POST "$BASE/api/events/$SMALL/approve" \
    -H "Authorization: Bearer $ADMIN_TOKEN" -o "$OUT/small-approve.json"
  SMALL_TT=$(curl -sS "$BASE/api/events/$SMALL" | jq -r '.data.ticket_types[0].id')
  curl -sS -o "$OUT/small-first.json" -w '%{http_code}\n' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"event_id\":\"$SMALL\",\"items\":[{\"ticket_type_id\":\"$SMALL_TT\",\"quantity\":1,\"unit_price_rupiah\":1000}]}"
  curl -sS -o "$OUT/small-second.json" -w '%{http_code}\n' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"event_id\":\"$SMALL\",\"items\":[{\"ticket_type_id\":\"$SMALL_TT\",\"quantity\":1,\"unit_price_rupiah\":1000}]}"
  ```

  The first call is `201`; the second is `409` with
  `not enough seats available`. The second call creates no booking.
- **Closed window.** Create an event that starts tomorrow, approve it, and
  reserve. Run:

  ```sh
  TOMORROW=$(date -u -d '+1 day' +%Y-%m-%dT%H:%M:%SZ)
  DAY_AFTER=$(date -u -d '+2 days' +%Y-%m-%dT%H:%M:%SZ)
  FUTURE=$(curl -sS -X POST "$BASE/api/events" \
    -H "Authorization: Bearer $EO_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"title\":\"Verify Future Event\",\"description\":\"not started\",\"venue_name\":\"Verify Hall\",\"venue_address\":\"1 Verify St\",\"venue_capacity\":10,\"start_at\":\"$TOMORROW\",\"end_at\":\"$DAY_AFTER\",\"ticket_types\":[{\"name\":\"VIP\",\"price_rupiah\":10000,\"quantity\":10,\"max_per_order\":2}]}" \
    | jq -r '.data.id')
  curl -sS -X POST "$BASE/api/events/$FUTURE/approve" \
    -H "Authorization: Bearer $ADMIN_TOKEN" -o "$OUT/future-approve.json"
  FUTURE_TT=$(curl -sS "$BASE/api/events/$FUTURE" | jq -r '.data.ticket_types[0].id')
  curl -sS -o "$OUT/future-reserve.json" -w '%{http_code}\n' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"event_id\":\"$FUTURE\",\"items\":[{\"ticket_type_id\":\"$FUTURE_TT\",\"quantity\":1,\"unit_price_rupiah\":10000}]}"
  ```

  Expect `409` with `event has not started yet`.
- **Replay a retry.** Reserve once, then repeat the identical request with the
  same key. Run `REPLAY=$($S idempotent 1 "$OUT" | tail -1)`. The helper asserts
  the first call is `201`, the replay is `200`, both responses carry the same
  booking ID, `Idempotency-Replayed: true` is present, and VIP `available`
  dropped only once.
- **Missing key.** Repeat the request without the header. Run
  `$S retry 1 "$OUT"`. The helper asserts `400` and the body contains
  `Idempotency-Key is required`; no booking is created.
- **Proof.** Capture the booking list, event detail, and database status
  counts in `$OUT`. Keep `reserve.json`, `bookings-list.json`,
  `event-after.json`, and the SQL output.

## Gotchas

- `GET /api/events/{id}` does not keep ticket-type order stable between calls.
  In one proof run VIP was first before the reserve and GA was first after it.
  Always select by name or ID.
- The client sends `unit_price_rupiah`, but the server compares it with the
  stored price. Do not expect the server to trust the client value.
- `max_per_order` is enforced by the Next.js stepper only. A direct API client
  can reserve more, up to the seat counter.
- An organizer gets `403` from reserve; use a customer token.
- Reservations cannot be cancelled: `DELETE /api/bookings/reserve/{id}` always
  returns `409`.
- The e2e stack uses `RESERVATION_TTL=3600`, so the hold is 60 minutes, not the
  UI's 30-minute copy.
- A failed reserve (`409` or `400`) does not create a key or a booking. Only a
  committed booking consumes seats.
