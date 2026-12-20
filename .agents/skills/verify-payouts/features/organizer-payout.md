# Organizer payout

An organizer requests the earnings of a finished event. Ticketing records the
attempt and snapshots the bank account; payment prepares the ledger, calls the
gateway, and returns the result as `payout.completed`; ticketing mirrors it.
This feature proves the happy path, the failed confirmation, and the
no-double-pay rule.

## Sub-features

- `payout-account` validates the bank code, account number, and holder name.
- `payout-request` creates an attempt and a `payout.requested` outbox row.
- `payout-confirm` settles the attempt and the ticketing mirror as `paid_out`.
- `payout-failure` records a failed attempt with a translated reason.
- `payout-no-double-pay` records a second attempt but pays nothing twice.

## How to get to it (user POV)

- Organizer dashboard → Collect / Request payout on an ended event.
- The organizer payout history reads `GET /api/events/{id}/payout`.
- Admin payout queue reads `GET /api/admin/payouts`; retry is
  `POST /api/admin/events/{id}/payout/retry`.

## Driving it with the e2e gateway harness

Preconditions:

- `doctor` reports ready and this workspace owns the stack.
- `payment` and `ticketing` images match the working tree.
- No previous payout test is still waiting on the same event.

- **Full flow.** Run `$S payout "$RUN_ID"`. The test creates an event that ends
  in 90 seconds, sells two tickets, requests the payout, confirms the fake
  gateway, and asserts:
  - ticketing status `paid_out`;
  - amount equals the settled booking total;
  - provider ref starts with `disb-`;
  - `completed_at` is set;
  - a second request records attempt 2 but pays no transaction twice.
- **Failure path.** Run `$S payout-failure "$RUN_ID-fail"`. The test confirms
  the fake payout as failed and asserts the attempt is `failed`, the reason is
  the organizer-facing Indonesian sentence, and the raw gateway code is not
  stored.
- **Ledger proof.** Run `$S db`. The dump includes `payment.payouts`,
  `ticketing.event_payout_attempts`, and `transactions.payout_status`. Event,
  attempt, amount, status, and provider ref must agree between the two ledgers.
- **Safety integration.** Run:

  ```sh
  go test -tags=integration -count=1 -v \
    -run 'TestRefund_|TestRetryRefund_' \
    ./service/payment/tests/integration
  ```

  This is the refund side of the same engine; run it when the payout change
  touches shared code.

## Gotchas

- Each payout test takes about 100 seconds because the event must end before
  the request is allowed.
- The confirmation control API is on `:18090` (`/__test/payouts/{eventID}/…`),
  not the gateway; the fake gateway then posts the payout webhook through
  Traefik.
- Gross equals net: there is no platform fee in the current code. Do not assert
  a fee deduction.
- A second request after a successful payout is a new attempt with no earnings;
  it is not a second payout of the same transactions.
- A payout attempt stuck in `pending` blocks future requests; the shared engine
  has no timeout or force-fail path yet.
