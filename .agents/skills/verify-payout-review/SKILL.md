---
name: verify-payout-review
description: Check the post-event payout gate, buyer complaint window, EO proof loop, and 3-verdict admin review in service/ticketing against safety invariants with a TLA+ model. Use when changing payout eligibility, hold windows, risk triggers, buyer complaints, proof uploads, or admin payout verdicts.
---

# Verify payout review & complaints

One promise: **no money ever leaves the platform while the buyer complaint hold window is open, while an unresolved complaint exists, while a risk-triggered payout awaits proof or admin approval, or after an event is rejected as fraud — and rejecting as fraud always cancels the event and triggers buyer refunds without ever having dispatched the rejected attempt.**

Unit and E2E tests cover individual scenarios. They do not enumerate every interleaving of buyer complaints, hold-window timing, first-payout / high-amount triggers, multi-round proof resubmission, gateway failures, retries, and admin verdicts. The TLA+ model checks every reachable interleaving in its scope.

## Statechart

```mermaid
stateDiagram-v2
    [*] --> EventPublished : POST /api/events (instant publish + seat init)

    state "Buyer Complaint Window (start_at .. end_at + hold_window)" as ComplaintWindow {
        EventPublished --> ComplaintOpen : POST /events/{id}/complaints (confirmed booker, 1/user)
        ComplaintOpen --> ComplaintDismissed : Admin Approve
        ComplaintOpen --> ComplaintUpheld : Admin Reject as Fraud
    }

    state "Payout Attempt Lifecycle (after end_at + PAYOUT_HOLD_WINDOW_SEC)" as PayoutFlow {
        [*] --> Eligible : Hold window closes (status = none)
        Eligible --> RiskGate : POST /api/events/{id}/payout

        state RiskGate <<choice>>
        RiskGate --> Pending : 0 triggers (Auto-Withdraw + outbox payout.requested)
        RiskGate --> NeedsProof : >= 1 trigger (complaint | first_payout | high_amount)

        NeedsProof --> UnderReview : POST /payout/proof (1-5 S3 images + clarification)
        UnderReview --> NeedsProof : Admin Request More Proof (saves review_note)
        UnderReview --> Pending : Admin Approve (dismiss complaints + outbox payout.requested)
        UnderReview --> Rejected : Admin Reject as Fraud (uphold complaints + cancel event + outbox event.cancelled)

        Pending --> PaidOut : Kafka payout.completed (Xendit SUCCEEDED)
        Pending --> Failed : Kafka payout.completed (Xendit FAILED / 4xx)
        Failed --> Pending : Admin Retry (collectable > 0, attempt + 1)
        Failed --> RiskGate : EO re-requests payout

        PaidOut --> [*]
        Rejected --> [*]
    }
```

## What the model describes

| Code | What the model captures |
|---|---|
| `service/ticketing/internal/application/event/event_service.go` `CreateEvent` | immediate `published` status (no pre-event `pending` gate) |
| `service/ticketing/internal/application/event/complaints.go` `CreateComplaint` | buyer complaint window `[start_at, end_at + holdWindow]` |
| `service/ticketing/internal/application/event/payout.go` `RequestPayout` | hold-window guard, 3 risk triggers (`complaint`, `first_payout`, `high_amount`), auto-withdraw vs `needs_proof` |
| `service/ticketing/internal/application/event/payout.go` `SubmitPayoutProof` | `needs_proof -> under_review` with bounded proof rounds |
| `service/ticketing/internal/application/event/payout.go` `ApprovePayout`, `RequestPayoutProof`, `RejectPayout` | 3 admin verdicts and atomic complaint/event/outbox updates |
| `service/ticketing/internal/application/event/payout.go` `HandlePayoutCompleted`, `RetryPayoutAsAdmin` | `pending -> paid_out / failed` and failed-attempt retry |
| `service/ticketing/internal/postgres/payout_repo.go`, `complaint_repo.go` | atomic DB transitions and single in-flight attempt guard |

Model files: `docs/formal/payout-review/` (`PayoutReview.tla`, `payout-review.cfg`, `README.md`).

## Run the model check

```sh
tlc -cleanup -config docs/formal/payout-review/payout-review.cfg docs/formal/payout-review/PayoutReview.tla
```

## Pass

The run reports **4 initial states**, **168 distinct states**, **261 transitions generated**, depth **12**, and zero errors. All 8 invariants hold:

- `TypeOK`
- `NoPayoutDuringHoldWindow`
- `HeldNeverDispatched`
- `NoOpenComplaintWhenDispatched`
- `ProofRequiredBeforeReview`
- `FraudRejectCancelsAndRefunds`
- `NoPaidOutAndFraudRefund`
- `UpheldComplaintMeansFraud`

## When the check fails

Read the shortest counterexample trace from TLC and compare it against `service/ticketing/internal/application/event/{payout,complaints}.go`:

- `NoPayoutDuringHoldWindow` fails → a code path allows creating a payout attempt before `end_at + PAYOUT_HOLD_WINDOW_SEC`.
- `HeldNeverDispatched` fails → a held payout (`needs_proof` or `under_review`) emitted `payout.requested` prematurely.
- `NoOpenComplaintWhenDispatched` fails → an open buyer complaint was not dismissed on approval or was bypassed on auto-withdraw/retry.
- `FraudRejectCancelsAndRefunds` fails → rejecting as fraud left the event published, skipped `event.cancelled`, or ran on an already-dispatched attempt.
- If the trace contradicts a guard the code actually enforces, the model has drifted — update the model, not the code.

Do not weaken an invariant to make TLC pass. If intended product behavior changed, update the invariant only with the user.

## Prove the check can fail

Before trusting a pass, break the model in a scratch copy outside the repo and watch TLC catch it:

1. Copy `PayoutReview.tla` and `payout-review.cfg` to a temp directory and rename the module to `PayoutReviewBroken`.
2. In `RequestPayoutHeld`, change `currentDispatched' = FALSE` to `currentDispatched' = TRUE` (simulating a regression where a held payout still emits `payout.requested`).
3. Run TLC. `HeldNeverDispatched` must fail with a 4-step counterexample (`Init -> EventEnds -> HoldWindowCloses -> RequestPayoutHeld`).
4. Delete the temp directory. Never commit the broken variant.

## Companion checks on the real code

The TLA+ model does not execute Go or SQL. After a change, also run the real suites (Docker required for integration & E2E):

```sh
go test -race -count=1 ./service/ticketing/internal/application/event/...
go test -tags=integration -race -count=1 -v ./service/ticketing/tests/integration/... -run 'TestPayout|TestComplaint'
make e2e
```

## Coverage and sync point

Last confirmed on branch `feat/payout-review-and-complaints` (after adding `pkg/fakes3`).

| Covered | Not covered |
|---|---|
| Hold window (`PAYOUT_HOLD_WINDOW_SEC`) vs complaint & payout timing | Multiple distinct buyers complaining simultaneously (modeled as `none`/`open`/`dismissed`/`upheld`) |
| 3 risk triggers (`complaint`, `first_payout`, `high_amount`) | S3 upload failure / retry semantics (`pkg/s3` / `pkg/fakes3`) |
| `needs_proof <-> under_review` resubmission loop | Payment-side Xendit disbursement retries & reconciliation polling (covered by `docs/formal/disbursement-statechart/`) |
| 3 admin verdicts (`approve`, `request-proof`, `reject`) & refund cascade | Top-up payouts after an earlier `paid_out` attempt |
| Gateway `paid_out` / `failed` and failed-payout retry | Pre-event admin takedown (`AdminCancelEvent`) |
