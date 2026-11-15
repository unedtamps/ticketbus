# Availability

Public event detail exposes live per-ticket-type availability. The listing
endpoint returns only live events and carries no seat counts. This feature
proves the read model before and after a hold, confirmation, and expiry.

## Sub-features

- `availability-detail` returns each ticket type's `quantity`, `available`,
  and `max_per_order` from `GET /api/events/{id}`.
- `availability-list` returns the live event from `GET /api/events` without
  ticket types.
- `availability-hold` lowers `available` by the reserved quantity immediately.
- `availability-confirm` keeps the seats consumed after confirmation.
- `availability-expire` restores the seats after the hold expires.

## How to get to it (user POV)

- The home page lists live events from `GET /api/events`.
- An event card opens `/events/{id}`, which reads `GET /api/events/{id}` and
  renders the steppers from `available`.
- Sold-out types show `Sold out`; a published event outside its window shows
  `Unavailable` and the quota instead of the live counter.

## Driving it with the e2e gateway harness

Preconditions:

- `doctor` reports ready and the stack is owned by this run.
- A fresh `fixture` ran and `$OUT/env.sh` is sourced.
- VIP availability is greater than zero.

- **Detail.** Run
  `curl -fsS "$BASE/api/events/$EVENT_ID" -o "$OUT/event-detail.json"`. The
  response contains `ticket_types[]` with `name`, `quantity`, `available`, and
  `max_per_order`. Select VIP by name; its `available` equals
  `VIP_AVAILABLE_BEFORE`.
- **Listing.** Run
  `curl -fsS "$BASE/api/events" -o "$OUT/events-list.json"`. The fixture event
  is present because it is published and started; `jq '.data[] | .id'` contains
  `$EVENT_ID`. The listing has no ticket types or availability.
- **Hold.** Reserve 2 VIP seats with
  `BOOKING=$($S reserve 2 "$OUT" | tail -1)`, then read the detail again.
  VIP `available` is `VIP_AVAILABLE_BEFORE - 2`.
- **Confirm.** Run `$S settle "$BOOKING" "$OUT"`, then read the detail again.
  VIP `available` is still `VIP_AVAILABLE_BEFORE - 2`; confirmation does not
  return inventory.
- **Expire.** Reserve 1 seat, run `$S expire "$B" "$OUT"` on it, then read the
  detail. VIP `available` is back to the value before that hold.
- **Proof.** Keep `event-detail.json`, `events-list.json`, `event-after.json`,
  and `booking-expired.json`. The detail after each action is the second view
  of the same counter the booking path wrote.

## Gotchas

- The listing deliberately omits availability; do not treat the missing field
  as a regression.
- Ticket-type order is not stable across detail calls. Match by `id` or `name`.
- `GET /api/events/{id}` is public and has no status filter; a draft or
  cancelled event is readable by UUID. The listing is the only live-only view.
- A transient database error in `SeatReader.Available` renders `0`, which looks
  sold out. If the counter unexpectedly reads zero while the database shows
  seats, check the ticketing logs rather than the UI.
- Detail fills availability with one query per ticket type (N+1). Do not use a
  large number of ticket types as a timing benchmark.
- The counter already excludes pending holds; a re-read does not subtract them
  again.
