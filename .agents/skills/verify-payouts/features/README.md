# Payouts and refunds verification map

This directory is the maintained source for verifying TicketSaas's shared
disbursement engine. Read the index before driving the app, then use the
matching feature file as the recipe.

## Baseline preconditions

- Launch the disposable e2e stack with
  `.agents/skills/verify-payouts/scripts/e2e-payouts.sh up`.
- Run `doctor` and require every e2e container healthy plus
  `http://localhost:8100/api/auth/health`.
- Build `payment` and `ticketing` images after code changes; `up --no-build`
  reuses `ticketbus/e2e-*:latest`.
- The seeded admin is `admin@test.com` / `Admin123!`; the e2e helpers create
  fresh organizers and customers.
- The payout journeys create their own event, sell tickets, and wait for the
  event to end before requesting money. They do not depend on previous runs.

Common setup:

```sh
S=.agents/skills/verify-payouts/scripts/e2e-payouts.sh
RUN_ID=$(date +%Y%m%d-%H%M%S)
```

## Driving conventions

- Every user/API request goes through Traefik at `http://localhost:8100`.
- The mock gateway confirmation is direct-only on `http://localhost:18083`; the
  e2e test helpers already use it.
- The e2e tests create their own data. Do not seed payout/refund rows manually
  unless a feature explicitly says to.
- Use `db` to read the ledger; never infer success from a green test line
  alone.
- One e2e stack only. If this workspace does not own the marker, do not run
  `down`.

## Proof and skip reporting

- A payout proof needs the ticketing mirror and the payment ledger to agree on
  event, attempt, amount, status, and provider ref.
- A refund proof needs `refund_requests.status` and
  `transactions.refund_status` to agree.
- Capture the test log and the ledger dump in
  `docs/verification/payouts/artifacts/run-<id>/`.
- Report an unreachable path with the attempted command and the unmet
  precondition; do not report it as verified through another path.
- A cancellation that skips a refund because a payout is pending or paid out is
  a correct safety result, not a failed journey.

## Features

- [Organizer payout](./organizer-payout.md) — request, gateway confirmation,
  failure reason, and no double-pay on a second attempt.
- [Customer refund](./customer-refund.md) — event-cancel cascade, duplicate
  reprocess, destination, and safe retry.
- [Disbursement safety](./disbursement-safety.md) — the shared runner and the
  three seams: payout/refund coordination, atomic refund mirror, gateway-checked
  retry.
