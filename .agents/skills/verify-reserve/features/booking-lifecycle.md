# Booking lifecycle

A reservation moves through `pending`, `confirmed`, `expired`, and `cancelled`.
This feature proves the two outcomes a customer can drive without an admin:
paying through the mock gateway and letting the gateway expire the session.
It also proves that a customer cannot release a hold manually.

## Sub-features

- `lifecycle-pending` shows a new reservation as `pending` with an
  `expires_at` and a `payment_deadline`.
- `lifecycle-confirm` turns `pending` into `confirmed` after a completed
  payment and keeps the seats consumed.
- `lifecycle-expire` turns `pending` into `expired` after the gateway reports
  expiry and returns the seats to inventory.
- `lifecycle-no-cancel` always answers `409` for a customer release request.

## How to get to it (user POV)

- Reserve from `/events/{id}`; checkout opens at `/checkout/{booking_id}`.
- The checkout page starts a payment session and routes to
  `/payment/{transaction_id}`.
- The payment page polls the transaction and links to the hosted gateway.
- The dashboard lists the booking and links a pending one back to checkout.

## Driving it with the e2e gateway harness

Preconditions:

- `doctor` reports ready and the stack is owned by this run.
- A fresh `fixture` ran and `$OUT/env.sh` is sourced.
- VIP availability is greater than zero.

- **Pending.** Reserve 2 VIP seats with
  `BOOKING=$($S reserve 2 "$OUT" | tail -1)`. `GET /api/bookings/{id}` returns
  `status: "pending"`, a non-empty `expires_at`, and `payment_deadline` ten
  minutes before it.
- **Confirm.** Run `$S settle "$BOOKING" "$OUT"`. The helper starts the mock
  session, posts the success webhook on the direct payment port, and polls.
  The booking becomes `confirmed`; `GET /api/payments/booking/{id}` returns
  `completed`; VIP availability stays at `VIP_AVAILABLE_BEFORE - 2`.
- **Expire.** Reserve one more seat, then run
  `B2=$($S reserve 1 "$OUT" | tail -1); $S expire "$B2" "$OUT"`. The helper
  starts a session and posts the expiry webhook. The booking becomes
  `expired`; VIP availability returns to its pre-hold value.
- **No cancel.** Run:

  ```sh
  curl -sS -o "$OUT/delete.json" -w '%{http_code}\n' \
    -X DELETE "$BASE/api/bookings/reserve/$BOOKING" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN"
  ```

  Expect `409` and
  `reservation cannot be cancelled; seats are released automatically when the payment expires`.
- **Proof.** Keep `pay-start.json`, `mock-success.json`,
  `booking-settled.json`, `payment-status.json`, `mock-expired.json`,
  `booking-expired.json`, and `delete.json`. Cross-check storage with
  `select status, count(*) from bookings group by status`.

## Gotchas

- Confirmation is asynchronous: payment writes an outbox row, Kafka publishes,
  and ticketing confirms. Poll; do not read once.
- The payment page can show `completed` before the booking is `confirmed`.
  Assert both endpoints separately.
- `POST /api/payments/booking/{id}` returns the transaction status read before
  the transition, so its body says `initiated` while the row is `pending`.
- The mock success/expiry routes are blocked at the gateway and reachable only
  on `http://localhost:18083`.
- The payment transaction is created by an outbox dispatcher, so an immediate
  pay-start can return `404 transaction not found`. Retry.
- Event cancellation is a separate release path and is not covered by this
  feature. It uses the same guarded seat release.
- The helper polls for up to 60 seconds. A slower machine needs a longer wait,
  not a shorter one.
