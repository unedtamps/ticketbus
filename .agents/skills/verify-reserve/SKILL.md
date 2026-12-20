---
name: verify-reserve
description: Launch TicketSaas's disposable e2e stack and drive the reserve/seat-hold flow through the Traefik gateway, then prove booking creation, seat decrement, payment confirmation, and expiry with captured responses. Use when changing POST /api/bookings/reserve, seat counters, booking status transitions, checkout handoff, or the reserve idempotency plan.
---

# Verify reserve

This skill proves the customer reserve path in the real multi-service stack:
Traefik forward-auth, ticketing, Postgres seat counters, the outbox dispatcher,
payment, Kafka, and mail. It drives the same endpoints the web app calls, so a
pass means the API contract and the seat ledger agree.

Use it for changes to:

- `POST /api/bookings/reserve` and the reserve DTO/errors.
- `BookingRepo.CreateReservation`, `SeatCounter`, or the booking state machine.
- `payment.initiate` dispatch, payment confirmation, or expiry.
- The idempotency-key plan in `docs/plans/reserve-idempotency.md`.

It does not verify the Next.js rendering, the Xendit production gateway, or
refunds/payouts. Those need their own harness.

## Launch

From the repository root:

```sh
.agents/skills/verify-reserve/scripts/e2e-reserve.sh up
```

`up` runs `make e2e-keys`, then
`docker compose -f docker/docker-compose.e2e.yml up -d --wait --no-build`, and
writes an ownership marker at `/tmp/opencode/verify-reserve/owned`.

The `--no-build` path uses the existing `ticketbus/e2e-*:latest` images. If an
image is missing, or you changed a service after the image was built, rebuild
first:

```sh
docker compose -f docker/docker-compose.e2e.yml build
.agents/skills/verify-reserve/scripts/e2e-reserve.sh up
```

The stack publishes fixed host ports: gateway `:8100`, auth `:18081`,
ticketing `:18082`, payment `:18083`, mail `:18084`, maildev `:11080`, Tempo
`:13200`, fake-xendit `:18090`. It can run alongside `make dev` (which uses
`:8000` and different database ports), but two copies of the e2e stack cannot
share these ports. There is no per-run data directory: `down -v` discards the
volumes.

Ready means all containers healthy and the gateway answering:

```sh
curl -fsS http://localhost:8100/api/auth/health
```

`up` waits on compose healthchecks. A database healthcheck alone is not enough;
the doctor below also checks every expected container.

## Doctor

```sh
.agents/skills/verify-reserve/scripts/e2e-reserve.sh doctor
```

It checks:

- At least 10 e2e containers are running.
- `http://localhost:8100/api/auth/health` returns
  `{"data":{"service":"auth-service","status":"ok"}}`.
- Whether this workspace owns the stack marker.

If the doctor says there is no ownership marker, the stack was started by
someone else. Run the journeys if it is the right stack, but do **not** run
`down`; leave teardown to the owner. Do not drive a different e2e stack on the
same ports.

## Drive

The helper scripts are under `.agents/skills/verify-reserve/scripts/`. Run them
from the repo root. Human-readable progress goes to stderr; the booking ID is
the stdout of `reserve`/`retry`, so use `| tail -1` when capturing it.

```sh
S=.agents/skills/verify-reserve/scripts/e2e-reserve.sh

# 1. Fixture: admin login, new EO/customer, approved event, VIP/GA seats.
RUN_ID=$(date +%Y%m%d-%H%M%S)
$S fixture "$RUN_ID"
OUT="docs/verification/reserve/artifacts/run-$RUN_ID"

# 2. Reserve 2 VIP seats.
BOOKING=$($S reserve 2 "$OUT" | tail -1)

# 3. Read the booking and the live counter.
$S status "$OUT"

# 4. Pay through fake-xendit and wait for confirmation.
$S settle "$BOOKING" "$OUT"

# 5. Retry the same intent with the same key; this replays the hold.
$S idempotent 2 "$OUT"

# 6. Or expire a different hold and check the seats return.
B2=$($S reserve 1 "$OUT" | tail -1)
$S expire "$B2" "$OUT"
```

The fixture creates:

- Admin `admin@test.com` / `Admin123!` (seeded by compose).
- A fresh organizer and customer, both `Test123!`.
- An event that started one hour ago and ends in 30 days.
- VIP: 20 seats at 10,000; GA: 80 seats at 5,000.

The fixture writes `$OUT/env.sh` with the event ID, VIP ticket-type ID, price,
tokens, and availability. Source it for ad-hoc curls:

```sh
source "$OUT/env.sh"
```

Negative cases and exact assertions are in the feature map:

- [`features/reserve.md`](features/reserve.md) — success, no seats, closed
  window, price mismatch, and the current retry gap.
- [`features/booking-lifecycle.md`](features/booking-lifecycle.md) — pending,
  confirmed, expired, and the no-cancel rule.
- [`features/availability.md`](features/availability.md) — public detail,
  listing, and the counter after hold/confirm/expire.

## Evidence

Write every run under:

```text
docs/verification/reserve/artifacts/run-<id>/
```

The fixture and journeys produce:

- `health.json`, `admin-login.json`, `fixture.txt`, `env.sh`.
- `event-before.json`, `reserve.json`, `bookings-list.json`,
  `event-after.json`.
- `pay-start.json`, `session-complete.json`, `booking-settled.json`,
  `payment-status.json`.
- `session-expired.json`, `booking-expired.json` for the expiry path.

Proof standards:

- Reserve success: `201`, `status: "pending"`, the booking appears exactly once
  in `GET /api/bookings`, and VIP `available` dropped by the requested quantity.
- Confirmation: booking `confirmed`, payment `completed`, and the seats stay
  consumed.
- Expiry: booking `expired` and VIP `available` returns to its pre-hold value.
- Capture the action and the resulting state, not just the final screen.
- Verify storage with a read-only second view, for example:

```sh
docker exec e2e-postgres-ticketing psql -U ticketbus -d ticketing_db -tAc \
  "select status, count(*) from bookings group by status order by status"
```

A previous full proof lives in
`docs/verification/reserve/artifacts/run-prove-001/`: 2 seats reserved and
confirmed, a retry created a second booking (the known idempotency gap), and an
expired hold restored its seat.

Last proven end to end: 2026-11-15, working tree after removing the legacy
no-key path, run `run-no-legacy-proof` (keyed reserve, `idempotent` replay
`201`→`200` with the same booking, missing key `400`, confirm). The session
outcome is now driven through fake-xendit; re-prove after changing the reserve
transaction, the seat counter, the payment handoff, or the gateway routes.

## Cleanup

```sh
.agents/skills/verify-reserve/scripts/e2e-reserve.sh down
```

`down` runs `docker compose -f docker/docker-compose.e2e.yml down -v` only when
the ownership marker exists. It removes containers and volumes; it does not
touch `docs/verification/reserve/artifacts/`. Never kill containers by name,
and never tear down a stack you did not start.

If the stack was started with `make e2e-up`, tear it down with `make e2e-down`
instead.

## Gotchas

- **Ticket-type order is not stable.** `GET /api/events/{id}` returned VIP
  first before a reserve and GA first after it. Select by `name` or `id`, never
  by `ticket_types[0]` across calls.
- **`Idempotency-Key` is required.** A missing header returns `400`. `retry`
  proves the rejection; `idempotent` proves the replay. The web client always
  sends one.
- **Payment creation is asynchronous.** Right after reserve,
  `POST /api/payments/booking/{id}` can return `404 transaction not found`. The
  helper retries; a human should wait and retry, not assume failure.
- **The pay-start response says `status: "initiated"` even though the row is
  `pending`.** The payment page refetches. Do not assert on the POST response
  status.
- **Session outcomes are driven through fake-xendit.** Success and expiry use
  `http://localhost:18090/__test/sessions/{booking}/{complete,expire}`;
  fake-xendit then delivers the matching webhook through Traefik. That direct
  control API is the intended test boundary.
- **The hold is 60 minutes in e2e, not 30.** `RESERVATION_TTL=3600` in the e2e
  compose file; the event page copy still says 30 minutes.
- **Reservations cannot be cancelled.** `DELETE /api/bookings/reserve/{id}`
  always returns `409`. Seats return only through expiry or event cancellation.
- **`max_per_order` is UI-only.** The API accepts any quantity the counter
  allows. Do not treat a successful over-max reserve as a harness failure.
- **Customers must exist before reserving.** Reserve requires the `customer`
  role from forward-auth; an organizer gets `403`.
- Artifacts contain bearer tokens and disposable emails. Keep them local.

## Helpers

`scripts/e2e-reserve.sh` is executable and has these subcommands:

```text
doctor                 check the e2e stack and gateway
up                     start the e2e stack if it is not running (claims ownership)
fixture [run-id]       create admin/EO/customer, an approved event, and env.sh
reserve [qty] [dir]    reserve seats and print the booking id
retry [qty] [dir]      repeat without a key (now rejected with 400)
idempotent [qty] [dir] repeat with the same Idempotency-Key and replay the hold
status [dir]           list this customer's bookings and VIP availability
settle <booking> [dir] start the payment and complete the session in fake-xendit
expire <booking> [dir] start the payment, expire the session, wait for seat release
down                   tear down only a stack this workspace started
```

## Maintenance

After a change to reserve, seats, booking transitions, or the payment handoff,
re-run the doctor, one feature journey, and the TLA+ check when the transaction
changes. Use `/maintain-verification-skill` to bring this map and its evidence
back in line with the code. The idempotency work is implemented in
`docs/plans/reserve-idempotency.md`; `reserve-retry-replay` is the current
contract (same booking ID, `200`, `Idempotency-Replayed: true`).
