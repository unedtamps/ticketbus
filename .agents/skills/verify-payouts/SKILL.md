---
name: verify-payouts
description: Launch TicketSaas's disposable e2e stack and prove the shared disbursement engine: organizer payouts, customer refunds, gateway confirmation, cancellation refunds, and retry safety. Use when changing service/payment/internal/disbursement, payout/refund handlers, cancellation refunds, or admin retry.
---

# Verify payouts

This skill proves the money-out paths in the real stack: ticketing payout
requests, payment's shared disbursement engine, the fake-xendit gateway, the
return webhook, the ledger rows, and the customer refund cascade. It exercises
the same gateway and forward-auth path a user or admin reaches.

Use it for changes to:

- `service/payment/internal/disbursement` or either ledger adapter.
- `payout.requested` / `payment.disbursement` / `payout.completed`.
- refund creation, cancellation, claim, retry, or destination handling.
- `service/ticketing/internal/application/event/payout.go` or the payout routes.
- the admin payout/refund views when the backend contract changes.

It does not verify the production Xendit account, real bank settlement, or the
Next.js rendering. Those need their own checks.

## Launch

From the repository root:

```sh
.agents/skills/verify-payouts/scripts/e2e-payouts.sh up
```

`up` runs `make e2e-keys`, then
`docker compose -f docker/docker-compose.e2e.yml up -d --wait --no-build`, and
writes an ownership marker at `/tmp/opencode/verify-payouts/owned`.

The e2e stack uses fixed host ports: gateway `:8100`, auth `:18081`, ticketing
`:18082`, payment `:18083`, mail `:18084`, maildev `:11080`, fake-xendit
`:18090`. Only one e2e stack can run at a time.

The `--no-build` path uses the existing `ticketbus/e2e-*:latest` images. After
changing payment, ticketing, or the fake gateway code, rebuild the affected
image:

```sh
docker compose -f docker/docker-compose.e2e.yml build payment ticketing
docker compose -f docker/docker-compose.e2e.yml build fake-xendit
```

If a migration changed, rebuild the migration image too:

```sh
docker compose -f docker/docker-compose.e2e.yml build migrate-payment migrate-ticketing
```

Ready means all containers healthy and the gateway answering:

```sh
curl -fsS http://localhost:8100/api/auth/health
```

`up` waits on compose healthchecks. The doctor below also checks every expected
container and the ownership marker.

## Doctor

```sh
.agents/skills/verify-payouts/scripts/e2e-payouts.sh doctor
```

It checks:

- At least 10 e2e containers are running.
- `http://localhost:8100/api/auth/health` returns the auth health envelope.
- Whether this workspace owns the stack marker.

If there is no marker, the stack was started by another verification (for
example `verify-reserve`). Run the journeys if it is the right stack, but do
not run `down`; leave teardown to the owner.

## Drive

The harness runs the repo's black-box e2e tests through the gateway. The payout
tests create an event that ends in 90 seconds, sell tickets, then request the
payout, so the full-flow command takes about 100 seconds.

```sh
S=.agents/skills/verify-payouts/scripts/e2e-payouts.sh
RUN_ID=$(date +%Y%m%d-%H%M%S)

# Organizer payout: request, fake-xendit gateway, webhook, ticketing mirror,
# second attempt with no double-pay.
$S payout "$RUN_ID"

# Failed gateway confirmation: failed status and translated reason.
$S payout-failure "$RUN_ID-fail"

# Customer refund: admin cancellation, refund rows, destination, gateway.
$S refund "$RUN_ID-refund"

# Duplicate cancellation: refund creation stays idempotent.
$S refund-idempotent "$RUN_ID-idem"

# Dump the payout/refund/attempt/transaction ledgers for the latest run.
$S db
```

The safety seams are covered by the payment integration suite:

```sh
go test -tags=integration -count=1 -v \
  -run 'TestRefund_|TestRetryRefund_' \
  ./service/payment/tests/integration
```

That suite starts its own Postgres and Kafka containers. It covers:

- a pending or paid-out organizer payout blocks an automatic refund;
- refund creation and the transaction mirror commit together;
- a processing refund that the gateway already succeeded is settled instead
  of repaid on retry;
- a processing refund that is still in flight rejects the retry;
- a failed refund is reset to pending with a new attempt.

Feature map:

- [`features/organizer-payout.md`](features/organizer-payout.md)
- [`features/customer-refund.md`](features/customer-refund.md)
- [`features/disbursement-safety.md`](features/disbursement-safety.md)

## Evidence

Every run writes under:

```text
docs/verification/payouts/artifacts/run-<id>/
```

The script produces:

- `TestE2E_Payout_FullFlow.log` or the matching test log.
- `db.txt` with `payment.payouts`, `refund_requests`,
  `ticketing.event_payout_attempts`, and `transactions`.
- For the refund path, the cancellation test log and the same ledger dump.

Proof standards:

- A payout test passes only if the ticketing mirror reaches `paid_out` or
  `failed` and the payment ledger agrees on event, attempt, amount, and
  provider ref.
- A refund test passes only if `refund_requests.status` and
  `transactions.refund_status` agree, and the amount matches the settled
  transaction.
- Capture the action and the resulting rows, not just a green test line.
- Do not weaken a journey because the fake gateway returns `ACCEPTED`; the
  test helper drives the confirmation explicitly.

A previous proof lives under `docs/verification/payouts/artifacts/` after the
first verified run.

## Cleanup

```sh
.agents/skills/verify-payouts/scripts/e2e-payouts.sh down
```

`down` runs `docker compose -f docker/docker-compose.e2e.yml down -v` only when
the ownership marker exists. It removes containers and volumes; it does not
touch `docs/verification/payouts/artifacts/`.

If the stack was started with `make e2e-up`, use `make e2e-down`. Never kill
containers by name, and never tear down a stack you did not start.

## Gotchas

- **The payout tests take about 100 seconds each** because the event must end
  before the organizer can request the money. Do not treat that as a hang.
- **The fake gateway is controlled out-of-band.** Payout confirmation drives
  `http://localhost:18090/__test/payouts/{eventID}/succeed` or `/fail`; the fake
  gateway then delivers the payout webhook through Traefik, which is the same
  path the real provider takes. That direct control API is the intended test
  boundary.
- **The engine is shared, the ledgers are not.** Organizer payouts still live in
  `payouts` + `event_payout_attempts`; refunds live in `refund_requests`.
  "Unified" means one runner and one outcome mapper, not one table.
- **Cancellation can intentionally skip a refund.** If the transaction has a
  pending or paid-out organizer payout, `RefundRepo.Create` returns
  `ErrRefundBlockedByPayout`; the cancellation handler logs and continues.
  That is the double-pay guard, not a missing refund.
- **Retry checks the gateway.** A `processing` refund with a provider ref is
  settled when the gateway says success, and returns `409` while still in
  flight. Only a failed refund is reset to `pending`.
- **Stack ownership matters.** `verify-reserve` and `verify-payouts` use the
  same fixed ports. The second one runs read-only and must not call `down`.
- **Rebuild after code changes.** `--no-build` intentionally reuses images; a
  stale payment image will verify the old engine.

## Helpers

`scripts/e2e-payouts.sh` is executable and has these subcommands:

```text
doctor                 check the e2e stack, gateway, and ownership
up                     start the e2e stack if it is not running (claims ownership)
payout [run-id]        run the organizer payout full-flow e2e test and dump ledgers
payout-failure [id]    run the organizer payout failed-confirmation e2e test
refund [run-id]        run the event-cancellation refund cascade e2e test
refund-idempotent [id] run the duplicate cancellation/refund e2e test
db [dir]               dump payout, refund, attempt, and transaction state
down                   tear down only a stack this workspace started
```

## Maintenance

After changing the runner, either ledger adapter, the cancellation/refund
interaction, or admin retry, re-run the doctor, one feature journey, and the
safety integration suite. Use `/maintain-verification-skill` to bring this map
and its evidence back in line with the code.

Last proven end to end: **2026-11-15**, run `run-payout-proof`, on the previous
in-process payment-gateway harness. The harness now drives fake-xendit and
expects `disb-…` provider refs, so re-run `$S payout` and `$S payout-failure` to
refresh this proof. The refund/cancellation e2e tests and the payment
integration safety suite pass on the same engine. Evidence:
`docs/verification/payouts/artifacts/run-payout-proof/`.
