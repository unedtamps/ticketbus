# Disbursement safety

The shared engine executes both organizer payouts and customer refunds through
one runner, one outcome mapper, one webhook resolver, and one reconciliation
loop. The ledgers stay separate. This feature covers the three safety seams that
the refactor fixed: payout/refund coordination, atomic refund mirroring, and
gateway-checked retry.

## Sub-features

- `safety-shared-runner` delivers both `payment.disbursement` and
  `refund.disbursement` from one loop.
- `safety-cancel-block` refuses an automatic refund when the transaction has a
  pending or paid-out organizer payout.
- `safety-atomic-mirror` writes the refund row and `transactions.refund_status`
  in one transaction.
- `safety-retry-check` asks the gateway before resetting a `processing` refund.
- `safety-stale-job` skips an old disbursement job whose attempt was superseded.

## How to get to it (user POV)

- Admin cancels an event and expects refunds, except when the organizer has
  already been paid or is being paid.
- Admin retries a failed refund and expects either a new attempt or a definitive
  "still in flight" answer, never a second payout.
- Organizers and customers see the resulting ledger state in their dashboards.

## Driving it with the e2e gateway harness

Preconditions:

- Docker is available; the integration suite starts its own Postgres/Kafka.
- The working tree compiles; the suite does not need the e2e stack.

- **Cancellation block + atomic mirror.** Run:

  ```sh
  go test -tags=integration -count=1 -v \
    -run 'TestRefund_CancelBlocked' \
    ./service/payment/tests/integration
  ```

  A pending or paid-out `transactions.payout_status` must produce zero refunds;
  a failed payout must allow one refund and set `refund_status` in the same
  transaction; a reprocess must not create a second row.
- **Retry gateway check.** Run:

  ```sh
  go test -tags=integration -count=1 -v \
    -run 'TestRetryRefund_' \
    ./service/payment/tests/integration
  ```

  - Processing + gateway `SUCCEEDED` → refund `succeeded`, no second payout.
  - Processing + gateway `PENDING` → `ErrRefundInFlight` (`409` in the admin API).
  - Processing + gateway `FAILED` → refund reset to `pending`, attempt 1.
- **Shared runner + e2e.** Run `$S refund "$RUN_ID-refund"` and
  `$S payout "$RUN_ID-payout"`. Both use the same engine; the ledger dumps show
  different tables with the same status vocabulary and gateway refs.
- **Proof.** Keep the integration test logs or the e2e log plus `db.txt` under
  `docs/verification/payouts/artifacts/run-<id>/`.

## Gotchas

- "Unified" means the execution layer, not one table. Do not expect a single
  `disbursements` table.
- The organizer payout ledger has no `processing` status. A pending row with a
  provider ref is the "sent to gateway" state.
- A stale `refund.disbursement` row is retired on reset and the runner also
  checks `Current` before delivery; both guards are intentional.
- `RefundRepo.Create` locks the transaction row. If the payout `Prepare` locks
  first, the refund waits and then sees `payout_status` pending; if the refund
  locks first, the payout sees `refund_status` set. Do not remove either lock.
- The shared runner marks a malformed outbox payload delivered after logging it.
  A malformed job cannot be retried into validity.
- Reconciliation is shared config (`PAYOUT_RECONCILE_SEC`); setting it to zero
  disables the safety net for both ledgers.
