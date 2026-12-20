# Late payment on a cancelled event

A statechart for the ordering hole found while reviewing the disbursement
flows: `payment.completed` and `event.cancelled` are different topics produced
by different services, so neither Kafka keys nor consumer ordering can put the
payment before the cancellation. The design answers it in the application:
when the money lands and no ticket can be issued, the booking becomes a refund.

Source: `LatePaymentRefund.tla`, `late-payment.cfg`, `late-payment-view.ts`.
Generated: `charts/chart.mmd`, `charts/report.md`.

TLC result: 8 states, 12 steps; the chart draws 8 states and 8 arrows. The view
hides 4 `Done` self-loops, so terminal states look terminal.

## The story

```
Booking held
├── the customer pays ──────────────▶ Paid, awaiting confirmation
│                                     ├── tickets issued ───▶ Confirmed with tickets
│                                     └── no ticket possible ─▶ Cancelled, refund requested
├── the event is cancelled ─────────▶ Cancelled, nothing paid yet
│                                     └── the payment lands ─▶ Cancelled, refund requested
└── the payment session expires ────▶ Payment expired
                                      Cancelled, refund requested ──▶ Cancelled and refunded
```

The decisive arrow is **Cancelled, nothing paid yet → Cancelled, refund
requested**: the customer paid after the event was cancelled, so ticketing
cannot confirm the booking and requests the refund.

The second one is **Paid, awaiting confirmation → Cancelled, refund
requested**: the payment landed first, but by the time the confirmation is
handled the event can no longer issue tickets.

## Rules that hold

- `NoTicketAfterCancellation` — a ticket exists only for a confirmed booking.
- `PaidCancellationIsRefunded` — a cancelled or expired booking with captured
  money always has a refund.
- `NoRefundWithoutPayment` — a refund exists only for captured money.
- `NoTicketAndRefund` — a customer gets a ticket or a refund, never both.
- `NoDoubleRefund` — at most one refund row per transaction.
- `TypeOK`, `NoDeadlock`.

## What the model leaves out

- Message loss and consumer lag. The refund request is modelled as part of the
  step that discovers the mismatch; in the running system the request is an
  outbox row delivered at least once.
- Cancellation after a booking was already confirmed. That path is covered by
  the existing `event.cancelled` refund cascade, not by this chart.
- The organizer-payout guard. `refund_requests` refuses to refund when a payout
  is pending or paid out; that deliberate exception is outside the model.
- The manual `cancel-reprocess` path. It re-drives the same refund creation and
  is modelled by the same arrow, not as a separate step.

## Where the guards live

| Model rule | Code |
|---|---|
| `PaidCancellationIsRefunded` | `service/ticketing/internal/application/booking/transitions_service.go` — `Confirm` requests the refund when the booking is cancelled/expired, and when the event is unpublished |
| `NoRefundWithoutPayment` | `service/payment/internal/application/event_handlers.go` — `HandleRefundRequested` ignores a transaction that is not `completed` |
| `NoDoubleRefund` | `service/payment/internal/postgres/refund_repo.go` — `Create` locks the transaction and returns the existing refund instead of inserting a second one |
| `NoTicketAfterCancellation` | `ConfirmWithTickets` — `WHERE status='pending'` |
| `NoTicketAndRefund` | the refund row exists only when the booking cannot be confirmed |

## Re-run

```sh
statechart LatePaymentRefund.tla --config late-payment.cfg --view late-payment-view.ts --out /tmp/late-payment-chart
```
