# Plan: idempotency key for reserve

Status: **implemented on 2026-11-15**. Migration 013, the reserve transaction,
the gateway header, the web key lifecycle, and the integration/e2e tests are in
place.

## Implemented

- `migrations/ticketing/013_add_booking_idempotency.{up,down}.sql` adds
  `idempotency_key`, `request_fingerprint`, and the partial unique index on
  `(user_id, idempotency_key)`.
- `BookingService.Reserve` and `BookingRepo.CreateReservation` insert the
  keyed booking first, then decrement seats; a conflict replays the stored
  booking. The legacy no-key method and repository path are gone.
- The handler requires and validates `Idempotency-Key`, returns `200` with
  `Idempotency-Replayed: true` on replay, `400` when the header is missing or
  malformed, and `409` on a fingerprint mismatch.
- The web reserve mutation generates one key per selection and keeps it across
  network/5xx retries.
- CORS allows `Idempotency-Key` in both Traefik configs.
- Integration tests cover replay, different body, different user, invalid key,
  and replay after expiry. The e2e test and verify-reserve `idempotent` command
  prove the gateway path. Last proof:
  `docs/verification/reserve/artifacts/run-idempotency-proof/`.

## Problem

`POST /api/bookings/reserve` has no idempotency key. The handler generates a new
booking ID on every call (`reserve_service.go`), and
`BookingRepo.CreateReservation` decrements `ticket_types.available_seat` and
inserts a booking on every call. If the server commits and the response is lost
— connection drop, tab suspended, proxy timeout — the browser retry creates a
second pending booking and holds a second set of seats. The customer sees one
order; the event loses inventory until both holds expire.

The TLA+ model in `docs/formal/reserve-idempotency/` reproduces this at depth 5
and shows the proposed design passing. Current log:
`results/current.log`. Proposed log: `results/proposed.log`.

## Goal

One user intent produces at most one booking and decrements inventory once, no
matter how many times the request is retried with the same idempotency key.
Different user intents (different keys), and different users, remain
independent.

Non-goals for this change:

- Preventing two different keys from creating two legitimate holds.
- Preventing a customer from holding seats in two tabs with two keys. That is
  inventory policy, not request idempotency.
- Changing the payment transaction idempotency. `transactions.booking_id` is
  already unique.

## API contract

- Request header: `Idempotency-Key: <opaque string>`.
- Scope: `(user_id, idempotency_key)`. The same key from another user is a
  different intent.
- Format: 8–255 characters from `[A-Za-z0-9._:-]`. A UUID is recommended.
  Invalid values return `400`.
- Required. A missing header returns `400`; the web client always sends one.
- First success: `201 Created`, as today.
- Replay: `200 OK` with the **same** `booking_id`, `event_id`, `total_rupiah`,
  `status`, and `expires_at` as the original response, plus
  `Idempotency-Replayed: true`.
- Same key, different request body: `409 Conflict` with
  `idempotency key already used with a different request`. Do not return the
  old booking, because it does not describe what the caller asked for.
- Same key after the booking became `expired` or `cancelled`: `200` with that
  current status. Idempotency means “show me what happened”, not “create a new
  hold”. The customer starts a new reservation with a new key.
- A request that fails before commit (`409` no seats, `400` price mismatch,
  event not live) does **not** persist the key. A later retry with the same key
  is evaluated fresh.

## Data model

Add migration `migrations/ticketing/013_add_booking_idempotency.up.sql`:

```sql
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS idempotency_key TEXT,
    ADD COLUMN IF NOT EXISTS request_fingerprint TEXT;

ALTER TABLE bookings
    ADD CONSTRAINT bookings_idempotency_key_len
    CHECK (idempotency_key IS NULL OR length(idempotency_key) BETWEEN 8 AND 255);

CREATE UNIQUE INDEX IF NOT EXISTS bookings_user_idempotency_key_uniq
    ON bookings (user_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
```

Down migration drops the index, constraint, and columns.

`request_fingerprint` is a SHA-256 hex digest of the canonical request
(`event_id` plus items sorted by `ticket_type_id`, each with
`ticket_type_id`, `quantity`, `unit_price_rupiah`). It detects key reuse with a
different body.

Keys are kept for the life of the booking. No cleanup job is needed now; the
column is small and the booking table already grows per order. If retention
becomes a concern, a separate `idempotency_keys` table with a TTL is the next
step, but it adds a second write and a replay-response store.

## Backend changes

### Handler

`service/ticketing/internal/handler/booking_handler.go`:

1. Read `Idempotency-Key` with `r.Header.Get("Idempotency-Key")`.
2. Validate format when present; return `400` on invalid input.
3. Pass the key to `BookingService.Reserve`.
4. If the service reports a replay, return `200` with the existing
   `ReservationResponse` and `Idempotency-Replayed: true`; otherwise keep
   `201`.

`BookingService.Reserve` gains a key parameter and returns
`(*domain.Reservation, replayed bool, error)`. The reservation response for a
replay must be built from the stored booking, not from freshly generated IDs.

### Domain

`service/ticketing/internal/domain/booking.go`:

- Add `IdempotencyKey *string` and `RequestFingerprint string` to `Booking`.
- Update the stale `Reservation` comment that still says “temporary hold in
  Redis”; the hold is the pending booking plus the Postgres counter.

### Repository and transaction

`service/ticketing/internal/postgres/booking_repo.go`:

Recommended order inside the existing transaction:

1. Compute the fingerprint.
2. Attempt the booking insert first:
   `INSERT INTO bookings (...) SELECT ... WHERE EXISTS (event live)
   ON CONFLICT (user_id, idempotency_key) DO NOTHING RETURNING id`.
   `ON CONFLICT` must name the partial unique index columns, or the predicate
   must match the index.
3. If zero rows were inserted, query the booking by
   `(user_id, idempotency_key)`:
   - Found and fingerprint matches: roll back the transaction (nothing was
     written) and return the existing booking with `replayed = true`.
   - Found and fingerprint differs: return `ErrIdempotencyConflict`.
   - Not found: the conditional insert failed because the event is no longer
     live; return `ErrEventNotActive`.
   A pre-check `SELECT` before the insert can be added as a fast path, but it
   is not the guarantee. The unique index is.
4. If the booking row was inserted, run the existing conditional seat
   decrement per item. If any item has insufficient seats, return
   `ErrNoSeatsAvailable`; the transaction rolls back, so neither the booking nor
   the key is persisted.
5. Insert `booking_items` and the `payment.initiate` outbox row, then commit.

Why insert the booking before decrementing seats: a duplicate key is detected
before inventory is touched, and a failed seat decrement still rolls the key
back. The current order (decrement first, insert second) also works if the
conflict path rolls back and then reads the existing booking, but it does
unnecessary counter updates and makes the conflict path harder to reason about.

Concurrency: two transactions with the same `(user_id, key)` both attempt the
insert. PostgreSQL blocks the second on the unique index until the first
commits or rolls back. If the first commits, the second inserts zero rows and
replays. If the first rolls back, the second proceeds and may create the
booking. This is exactly the behavior the TLA+ model assumes.

Add `ErrIdempotencyConflict` to `service/ticketing/internal/domain/errors.go`
and map it to `409` in the handler.

### Seat counter and event check

No change to `SeatCounter.Reserve` / `Release`. The existing conditional
`UPDATE ... WHERE available_seat >= qty` remains the oversell guard.

The event-live `EXISTS` check stays in the same insert. Do not move it out of
the transaction.

## Web changes

`apps/web/src/app/events/[id]/event-page.tsx`:

- Generate one key per reserve intent, for example
  `crypto.randomUUID()`, and keep it in a `useRef`.
- Send it as `Idempotency-Key` on `POST /api/bookings/reserve`.
- Keep the same key when the mutation fails without a server response
  (network error) or with a retryable `5xx`.
- Reset the key when the user changes the selection, when the server returns a
  definitive `4xx` (for example no seats or price mismatch), and after a
  successful navigation.
- Optional follow-up: persist the key in `sessionStorage` keyed by event ID
  plus a selection hash, so a page refresh during a lost response can still
  replay. Without it, a refresh starts a new intent and can still duplicate a
  committed booking. Keep this out of the first release unless refresh
  duplication is in scope.

`apps/web/src/lib/api-client.ts`:

- Extend `post` to accept request headers, or add a `postWithHeaders` variant.
  The existing 401 refresh-and-retry path re-sends the same `options`, so the
  header survives the token refresh.
- Ensure the header is not dropped when the body is `undefined`.

CORS:

- Add `Idempotency-Key` to `accessControlAllowHeaders` in both
  `traefik/dynamic.yml` and `traefik/e2e.yml`. Without it the browser preflight
  fails before the request reaches the API.

## Tests

Backend:

- Unit/handler: absent header keeps legacy behavior; malformed header returns
  `400`; replay returns `200` and `Idempotency-Replayed: true`.
- Integration (testcontainers, `service/ticketing/tests/integration`):
  - Same key twice sequentially: one booking, one seat decrement, one
    `payment.initiate` outbox row, second call returns the same booking ID.
  - Same key concurrently: exactly one `201`, one `200`, one booking, one seat
    decrement.
  - Same key, different body: `409`.
  - Same key, different user: two bookings.
  - First attempt fails with no seats: key is not persisted; after seats are
    released, the same key can succeed.
  - Replay after expiry/cancellation returns the terminal status, not a new
    hold.
- E2E (`tests/e2e`): create an approved event, reserve twice with the same
  header, assert identical booking IDs, one booking in `GET /api/bookings`, and
  availability decreased by the quantity once. This is the black-box proof that
  the gateway, forward-auth, handler, and database agree.
- Load/concurrency: extend the existing `TestE2E_ConcurrentReservations_NoOversell`
  or add a same-key variant; the current test intentionally uses different keys,
  so it proves oversell safety, not idempotency.

Web:

- If a component test harness is added, verify the key is stable across a
  simulated network retry and changes when the selection changes.
- Manual proof: block the response in devtools after the server commits, click
  Reserve again, and confirm the same booking ID is returned and the dashboard
  shows one pending booking.

Formal:

- `docs/formal/reserve-idempotency/README.md` has the two TLC commands. The
  current config must keep failing on `SingleBookingPerKey`; the proposed config
  must keep passing. Run both after changing the reserve transaction or the
  key scope.

## Rollout

1. Ship the migration first. The partial unique index is safe with existing
   rows because `idempotency_key` is `NULL` for all of them.
2. Deploy the backend and web client together. The header is required; old
   clients without it receive `400`.
3. Watch for `409` idempotency conflicts, which indicate key reuse bugs.
4. No backfill is needed.

## Observability

- Log replays at info level with the booking ID and a truncated key. Do not log
  full keys in access logs.
- Count replays and idempotency conflicts. A sudden rise in conflicts points to
  the web client reusing a key after changing the order, or to a proxy
  rewriting the header.
- The existing request trace already carries the reserve span; the replay path
  should emit a child span or an attribute so it is visible in Tempo.

## Risks and open questions

- **Page refresh.** An in-memory key does not survive a refresh. If the first
  request committed and the user refreshes before seeing checkout, a new key
  creates a second hold. Decide whether that case is in scope; if it is, add
  `sessionStorage` persistence or a server-side “find my pending hold for this
  event” lookup.
- **Key reuse across payloads.** The fingerprint prevents silently returning
  the wrong order. Decide whether `409` is the right UX or whether the web
  should transparently generate a new key and retry.
- **Response code.** `200` on replay is explicit but a behavior change for
  clients that only accept `201`. The web client accepts both. If other
  clients exist, keep `201` on replay and signal replay only by the header.
- **Concurrent same-key requests.** The design depends on the unique index and
  the transaction. If a future refactor moves the key insert outside the
  transaction, the model no longer describes the code and the guarantee is
  lost.
- **Retention.** Keys live as long as bookings. If a booking is hard-deleted
  (none of the current flows do that), the key disappears and a late retry can
  create a new booking.
- **Key generation.** The key must represent one user intent, not one HTTP
  attempt. Generating it inside the retry loop defeats the fix.

## Files to touch when implementing

- `migrations/ticketing/013_add_booking_idempotency.up.sql`
- `migrations/ticketing/013_add_booking_idempotency.down.sql`
- `service/ticketing/internal/handler/booking_handler.go`
- `service/ticketing/internal/application/booking/reserve_service.go`
- `service/ticketing/internal/domain/booking.go`
- `service/ticketing/internal/domain/errors.go`
- `service/ticketing/internal/postgres/booking_repo.go`
- `apps/web/src/app/events/[id]/event-page.tsx`
- `apps/web/src/lib/api-client.ts`
- `traefik/dynamic.yml`
- `traefik/e2e.yml`
- `tests/e2e/` (new idempotency test)
- `service/ticketing/tests/integration/` (new cases)
