# Payout Review & Complaint Gate (TLA+ Model)

Formal specification of TicketBus's post-event payout gate, buyer complaint window, EO proof resubmission loop, and 3-verdict admin review (`service/ticketing/internal/application/event/{payout,complaints}.go`).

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

## Run TLC

```sh
tlc -cleanup -config docs/formal/payout-review/payout-review.cfg docs/formal/payout-review/PayoutReview.tla
```

Expected output: **4 initial states**, **168 distinct states**, **261 transitions generated**, depth **12**, **0 errors**.

## Invariants

| Invariant | Guarantee |
|---|---|
| `TypeOK` | All variables remain within valid domains |
| `NoPayoutDuringHoldWindow` | No payout attempt exists before `end_at + PAYOUT_HOLD_WINDOW_SEC` |
| `HeldNeverDispatched` | `needs_proof` and `under_review` attempts never emit `payout.requested` |
| `NoOpenComplaintWhenDispatched` | `pending` and `paid_out` never coexist with an `open` complaint |
| `ProofRequiredBeforeReview` | `under_review` requires at least 1 EO proof submission |
| `FraudRejectCancelsAndRefunds` | `rejected` implies `~currentDispatched`, `eventStatus = "cancelled"`, and `refundEmitted = TRUE` |
| `NoPaidOutAndFraudRefund` | An event is never both `paid_out` and fraud-refunded |
| `UpheldComplaintMeansFraud` | `complaint = "upheld"` only occurs when `payoutStatus = "rejected"` and `eventStatus = "cancelled"` |
