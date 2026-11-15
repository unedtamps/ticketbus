# Reserve verification map

This directory is the maintained source for verifying the customer reserve and
seat-hold behavior of TicketSaas. Read this index before driving the app, then
use the matching feature file as the recipe.

## Baseline preconditions

- Launch the disposable e2e stack with
  `.agents/skills/verify-reserve/scripts/e2e-reserve.sh up`.
- Run `doctor` and require every e2e container healthy plus
  `http://localhost:8100/api/auth/health`.
- Run `fixture` once per scenario. It creates a fresh organizer and customer,
  an approved event that started one hour ago, and VIP 20 seats at 10,000 /
  GA 80 seats at 5,000. It writes `env.sh` with the IDs and tokens.
- Use the seeded admin `admin@test.com` / `Admin123!`. Generated accounts use
  `Test123!`.
- Never drive a stack you did not start without permission; `down` refuses
  without the ownership marker.

The common shell setup:

```sh
S=.agents/skills/verify-reserve/scripts/e2e-reserve.sh
RUN_ID=$(date +%Y%m%d-%H%M%S)
$S fixture "$RUN_ID"
OUT="docs/verification/reserve/artifacts/run-$RUN_ID"
source "$OUT/env.sh"
```

## Driving conventions

- Every request goes through the gateway at `http://localhost:8100`; that is
  the only public entry point and it exercises forward-auth.
- Send `Authorization: Bearer <token>`; never send `X-Authenticated-*` headers
  yourself. Traefik produces them from the auth service.
- Use `jq` for assertions. Select ticket types by `name` or `id`, never by
  array position.
- The payment mock is reachable only on `http://localhost:18083`, because
  Traefik blocks the mock routes. That is the intended boundary.
- Treat every command literally. Keep quoted names and paths unchanged.

## Proof and skip reporting

- Capture the action and the resulting state, not only the final response.
- Mutation proof includes a read-only second view: `GET /api/bookings`,
  `GET /api/events/{id}`, and the ticketing Postgres query below.
- Record the run directory and the endpoint used with every artifact.
- Report an unreachable path with the attempted command and the unmet
  precondition; do not report it as verified through another path.
- Proof artifacts live in `docs/verification/reserve/artifacts/run-<id>/` and
  survive `down -v`.
- A database cross-check:

```sh
docker exec e2e-postgres-ticketing psql -U ticketbus -d ticketing_db -tAc \
  "select status, count(*) from bookings group by status order by status"
```

## Feature entry contract

Each feature file starts with an H1 and one paragraph, then uses exactly these
four H2 sections in this order:

1. `Sub-features` — short IDs, one line each.
2. `How to get to it (user POV)` — every user entry point.
3. `Driving it with the e2e gateway harness` — `Preconditions:` then labeled
   bullets pairing an action with a command and an observable result.
4. `Gotchas` — traps that waste or invalidate a run.

## Features

- [Reserve tickets](./reserve.md) — create a hold, decrement seats, and cover
  sold-out, closed-window, price-mismatch, and retry behavior.
- [Booking lifecycle](./booking-lifecycle.md) — pending, confirmed via the mock
  gateway, expired with seat release, and the no-cancel rule.
- [Availability](./availability.md) — public detail, live listing, and the
  counter after hold, confirmation, and expiry.
