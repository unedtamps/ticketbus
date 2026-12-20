# Disbursement statecharts

Two reader-facing charts for the money-out flows after the shared-engine
refactor:

- **Organizer payout** — one event/transaction, at most two attempts, no
  double payment.
- **Customer refund** — payout/refund coordination, gateway-checked retry, no
  stale job, one refund payout.

The model is a design-level state machine, not the whole service. It leaves out
timers, Kafka/outbox delivery races, concurrent transactions, refund
destination existence, and the 25-day sweep window. Those are covered by the
integration and e2e suites.

## Organizer payout chart

Source: `EOPayoutChart.tla`, `eo.cfg`, `eo-view.ts`.
Generated: `charts/eo/chart.mmd`, `charts/eo/report.md`.

TLC result: 12 states, 18 steps; the chart draws 9 states and 12 arrows. The
view hides 5 `Done` self-loops, so terminal states look terminal.

Rules that hold:

- `NoDoublePayout` — one transaction is paid at most once.
- `PaidImpliesTxn` — a successful payout count means the transaction is paid.
- `TypeOK`, `NoDeadlock`.

What the reader sees:

- Event ended → payout requested → at gateway → paid out or failed.
- A failed attempt can be retried.
- A paid attempt can request a top-up; the top-up finds nothing left to pay.
- A top-up or retry can be rejected by the gateway; it never pays the same
  transaction twice.

## Customer refund chart

Source: `RefundChart.tla`, `refund.cfg`, `refund-view.ts`.
Generated: `charts/refund/chart.mmd`, `charts/refund/report.md`.

TLC result: 28 states, 36 steps; the chart draws 9 states and 10 arrows. The
view hides 9 `Done` self-loops.

Rules that hold:

- `NoRefundWhilePayout` — a pending or paid organizer payout blocks a refund.
- `RetryOnlyAfterGatewayFailure` — a retried refund is only pending after the
  gateway reported failure.
- `NoStaleJob` — a processing refund’s job attempt matches the current attempt.
- `NoDoubleRefund` — at most one successful refund payout.
- `TypeOK`, `NoDeadlock`.

What the reader sees:

- No refund → payout pending → paid (no refund) or failed (refund eligible).
- A cancellation before a payout creates a refund; a failed payout makes the
  refund eligible.
- Refund pending → at gateway → refunded or failed.
- A failed refund can be retried; the retry goes through the gateway again.
- There is no arrow from “Payout pending” or “Payout paid, no refund” to a
  refund, and no retry arrow from “At gateway”.

## Re-run

From a scratch copy, or with a new `--out` folder:

```sh
statechart EOPayoutChart.tla --config eo.cfg --view eo-view.ts --out /tmp/eo-chart
statechart RefundChart.tla --config refund.cfg --view refund-view.ts --out /tmp/refund-chart
```

The statechart tool pins TLC 1.7.4. If `tlc.out` reports a SANY XML mismatch,
set `TLA2TOOLS` to the 1.7.4 jar as described in the verify-reserve skill.

## Where the guards live

| Model rule | Code |
|---|---|
| `NoDoublePayout` | `service/payment/internal/postgres/payout_repo.go` (`payout_status`, `Complete`) |
| `NoRefundWhilePayout` | `service/payment/internal/postgres/refund_repo.go` (`Create` locks the transaction and checks `payout_status`) |
| `RetryOnlyAfterGatewayFailure` | `service/payment/internal/application/payment_service.go` (`RetryRefund` calls `GetPayout`) |
| `NoStaleJob` | `service/payment/internal/disbursement/ledger_refund.go` (`Current`) and `refund_repo.go` (`ResetForRetry`) |
| `NoDoubleRefund` | `refund_repo.go` (`Complete` processing-only guard) |

The integration tests in `service/payment/tests/integration/refund_seams_test.go`
replay the safety paths against real Postgres; the e2e suite replays the
organizer payout and cancellation flows through the gateway.
