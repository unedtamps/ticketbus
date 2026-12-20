# Customer refund

A cancelled event creates one refund per completed transaction. The customer
registers a destination, the shared engine claims the refund, sends a gateway
payout, and settles `refund_requests` plus `transactions.refund_status` together.
This feature proves the cancellation cascade and duplicate reprocess.

## Sub-features

- `refund-cancel-cascade` creates a pending refund per completed transaction.
- `refund-destination` requires a customer refund account before a claim.
- `refund-execute` claims, pays, and settles the refund through the shared engine.
- `refund-reprocess` is idempotent per transaction.
- `refund-retry-safety` checks the gateway before resetting a processing refund.

## How to get to it (user POV)

- Admin cancels a published event from the admin dashboard.
- Ticketing publishes `event.cancelled`; payment creates refunds.
- The customer sees refunds at `/api/refunds` and registers a destination at
  `/api/refund-account`.
- Admin retry is `POST /api/admin/refunds/{id}/retry`.

## Driving it with the e2e gateway harness

Preconditions:

- `doctor` reports ready and this workspace owns the stack.
- The `payment`, `ticketing`, and `mail` images match the working tree.
- No previous cancellation test is still running.

- **Cascade.** Run `$S refund "$RUN_ID-refund"`. The e2e test sells and settles
  a booking, cancels the event as an admin, and asserts the cancellation
  cascade, the refund row, and the ticketing booking cancellation.
- **Idempotent reprocess.** Run `$S refund-idempotent "$RUN_ID-idem"`. A
  duplicate cancellation/reprocess must not create a second refund for the same
  transaction.
- **Ledger proof.** Run `$S db`. `refund_requests.status` and
  `transactions.refund_status` must agree; the amount must equal the settled
  transaction. `event_payout_attempts` should be empty for an event with no
  payout.
- **Retry safety.** Run the integration tests from
  `features/disbursement-safety.md`. They prove a processing refund that
  already succeeded is settled instead of repaid, and an in-flight refund
  returns `409`.

## Gotchas

- A refund is created only for a completed transaction. `initiated`/`pending`
  payments are left to expire and may be refunded by a later reprocess.
- If the transaction has a pending or paid-out organizer payout, the refund is
  intentionally skipped (`ErrRefundBlockedByPayout`). This is the double-pay
  guard, not a missing refund.
- A refund without a destination stays `pending` and is never claimed.
- The claim sweep ignores refunds older than 25 days; a retry does not reset
  `created_at`, so an old refund can dead-end.
- The customer notification is sent by the mail service on `refund.completed`;
  ticketing does not consume that topic.
