--------------------------- MODULE PayoutReview ---------------------------
\* Exhaustive model of the TicketBus post-event payout review and buyer
\* complaint gate (service/ticketing/internal/application/event/{payout,complaints}.go).
\*
\* Core promise: no payout is dispatched to payment/Xendit while the complaint
\* hold window is open, while an unresolved complaint exists, while a risk
\* trigger awaits proof/admin approval, or after an event is rejected as fraud.
\* Rejecting as fraud always cancels the event and emits the buyer refund
\* cascade without ever having dispatched the rejected attempt.
\* ---------------------------------------------------------------------------

EXTENDS Naturals, TLC

CONSTANTS
    MaxAttempts,      \* bound on payout attempts per event (e.g. 2)
    MaxProofRounds    \* bound on EO proof submission rounds (e.g. 2)

VARIABLES
    timePhase,        \* "live" -> "ended_hold" -> "hold_closed"
    eventStatus,      \* "published" -> "cancelled"
    complaint,        \* "none" -> "open" -> ("dismissed" | "upheld")
    payoutStatus,     \* "none" | "needs_proof" | "under_review" | "pending" | "paid_out" | "failed" | "rejected"
    establishedEO,    \* TRUE iff organizer already has >= 1 prior paid_out attempt
    highAmount,       \* TRUE iff collectable_rupiah >= HIGH_PAYOUT_THRESHOLD_RUPIAH
    proofRounds,      \* number of proof rounds submitted (0..MaxProofRounds)
    attempts,         \* number of payout attempts created (0..MaxAttempts)
    currentDispatched,\* whether the current attempt emitted payout.requested
    refundEmitted     \* whether event.cancelled was written to outbox for fraud refund

vars == <<timePhase, eventStatus, complaint, payoutStatus, establishedEO,
          highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

TypeOK ==
    /\ timePhase \in {"live", "ended_hold", "hold_closed"}
    /\ eventStatus \in {"published", "cancelled"}
    /\ complaint \in {"none", "open", "dismissed", "upheld"}
    /\ payoutStatus \in {"none", "needs_proof", "under_review", "pending",
                         "paid_out", "failed", "rejected"}
    /\ establishedEO \in BOOLEAN
    /\ highAmount \in BOOLEAN
    /\ proofRounds \in 0..MaxProofRounds
    /\ attempts \in 0..MaxAttempts
    /\ currentDispatched \in BOOLEAN
    /\ refundEmitted \in BOOLEAN

\* Events publish immediately on create (no pre-event pending approval).
\* Both first-time and established EOs, and both normal and high-amount events,
\* are explored from Init.
Init ==
    /\ timePhase = "live"
    /\ eventStatus = "published"
    /\ complaint = "none"
    /\ payoutStatus = "none"
    /\ establishedEO \in BOOLEAN
    /\ highAmount \in BOOLEAN
    /\ proofRounds = 0
    /\ attempts = 0
    /\ currentDispatched = FALSE
    /\ refundEmitted = FALSE

\* Confirmed buyer files a complaint during [start_at, end_at + holdWindow].
FileComplaint ==
    /\ eventStatus = "published"
    /\ timePhase \in {"live", "ended_hold"}
    /\ complaint = "none"
    /\ complaint' = "open"
    /\ UNCHANGED <<timePhase, eventStatus, payoutStatus, establishedEO,
                   highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

\* Clock advances: event reaches end_at.
EventEnds ==
    /\ timePhase = "live"
    /\ timePhase' = "ended_hold"
    /\ UNCHANGED <<eventStatus, complaint, payoutStatus, establishedEO,
                   highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

\* Clock advances: complaint hold window (end_at + PAYOUT_HOLD_WINDOW_SEC) closes.
HoldWindowCloses ==
    /\ timePhase = "ended_hold"
    /\ timePhase' = "hold_closed"
    /\ UNCHANGED <<eventStatus, complaint, payoutStatus, establishedEO,
                   highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

RiskTriggerFires ==
    complaint = "open" \/ ~establishedEO \/ highAmount

\* EO requests payout with 0 risk triggers -> auto-withdraw directly to pending.
RequestPayoutAuto ==
    /\ eventStatus = "published"
    /\ timePhase = "hold_closed"
    /\ payoutStatus \in {"none", "failed"}
    /\ attempts < MaxAttempts
    /\ ~RiskTriggerFires
    /\ payoutStatus' = "pending"
    /\ attempts' = attempts + 1
    /\ currentDispatched' = TRUE
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, proofRounds, refundEmitted>>

\* EO requests payout with >= 1 risk trigger -> held as needs_proof, no Kafka emit.
RequestPayoutHeld ==
    /\ eventStatus = "published"
    /\ timePhase = "hold_closed"
    /\ payoutStatus \in {"none", "failed"}
    /\ attempts < MaxAttempts
    /\ RiskTriggerFires
    /\ payoutStatus' = "needs_proof"
    /\ attempts' = attempts + 1
    /\ currentDispatched' = FALSE
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, proofRounds, refundEmitted>>

\* EO uploads 1-5 images to S3 + clarification -> under_review.
SubmitProof ==
    /\ payoutStatus = "needs_proof"
    /\ proofRounds < MaxProofRounds
    /\ payoutStatus' = "under_review"
    /\ proofRounds' = proofRounds + 1
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, attempts, currentDispatched, refundEmitted>>

\* Admin Verdict 2: Request More Proof -> loops back to needs_proof with note.
AdminRequestMoreProof ==
    /\ payoutStatus = "under_review"
    /\ proofRounds < MaxProofRounds
    /\ payoutStatus' = "needs_proof"
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

\* Admin Verdict 1: Approve Payout -> pending + dismiss open complaints + emit payout.requested.
AdminApprove ==
    /\ payoutStatus = "under_review"
    /\ payoutStatus' = "pending"
    /\ currentDispatched' = TRUE
    /\ complaint' = IF complaint = "open" THEN "dismissed" ELSE complaint
    /\ UNCHANGED <<timePhase, eventStatus, establishedEO, highAmount,
                   proofRounds, attempts, refundEmitted>>

\* Admin Verdict 3: Reject as Fraud -> rejected + uphold complaints + cancel event + emit refund cascade.
AdminRejectFraud ==
    /\ payoutStatus = "under_review"
    /\ payoutStatus' = "rejected"
    /\ eventStatus' = "cancelled"
    /\ refundEmitted' = TRUE
    /\ complaint' = IF complaint = "open" THEN "upheld" ELSE complaint
    /\ UNCHANGED <<timePhase, establishedEO, highAmount, proofRounds,
                   attempts, currentDispatched>>

\* Payment service settles payout via Xendit webhook or reconciliation poll.
GatewaySucceeds ==
    /\ payoutStatus = "pending"
    /\ payoutStatus' = "paid_out"
    /\ establishedEO' = TRUE
    /\ UNCHANGED <<timePhase, eventStatus, complaint, highAmount,
                   proofRounds, attempts, currentDispatched, refundEmitted>>

\* Payment service reports Xendit disbursement failure.
GatewayFails ==
    /\ payoutStatus = "pending"
    /\ payoutStatus' = "failed"
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, proofRounds, attempts, currentDispatched, refundEmitted>>

\* Admin retries a failed gateway payout (only when event still published and no open complaint).
AdminRetryFailed ==
    /\ payoutStatus = "failed"
    /\ eventStatus = "published"
    /\ complaint # "open"
    /\ attempts < MaxAttempts
    /\ payoutStatus' = "pending"
    /\ attempts' = attempts + 1
    /\ currentDispatched' = TRUE
    /\ UNCHANGED <<timePhase, eventStatus, complaint, establishedEO,
                   highAmount, proofRounds, refundEmitted>>

\* Terminal / bound-reached stuttering so TLC only flags real deadlocks.
Done ==
    /\ \/ payoutStatus \in {"paid_out", "rejected"}
       \/ (payoutStatus = "failed" /\ attempts = MaxAttempts)
       \/ (payoutStatus = "needs_proof" /\ proofRounds = MaxProofRounds)
    /\ UNCHANGED vars

Next ==
    \/ FileComplaint
    \/ EventEnds
    \/ HoldWindowCloses
    \/ RequestPayoutAuto
    \/ RequestPayoutHeld
    \/ SubmitProof
    \/ AdminRequestMoreProof
    \/ AdminApprove
    \/ AdminRejectFraud
    \/ GatewaySucceeds
    \/ GatewayFails
    \/ AdminRetryFailed
    \/ Done

Spec == Init /\ [][Next]_vars

\* ---------------------------------------------------------------------------
\* Safety invariants
\* ---------------------------------------------------------------------------

\* No payout attempt can be created before the buyer complaint hold window closes.
NoPayoutDuringHoldWindow ==
    payoutStatus # "none" => timePhase = "hold_closed"

\* A held payout (needs_proof or under_review) has never been dispatched to payment.
HeldNeverDispatched ==
    payoutStatus \in {"needs_proof", "under_review"} => ~currentDispatched

\* Money never moves while an open buyer complaint exists.
NoOpenComplaintWhenDispatched ==
    payoutStatus \in {"pending", "paid_out"} => complaint # "open"

\* An admin can only review an attempt after at least one proof round was uploaded.
ProofRequiredBeforeReview ==
    payoutStatus = "under_review" => proofRounds >= 1

\* Fraud rejection always cancels the event, triggers buyer refunds, and never dispatched the attempt.
FraudRejectCancelsAndRefunds ==
    payoutStatus = "rejected" =>
        /\ ~currentDispatched
        /\ eventStatus = "cancelled"
        /\ refundEmitted

\* A paid-out event and a fraud-refunded event are mutually exclusive.
NoPaidOutAndFraudRefund ==
    ~(payoutStatus = "paid_out" /\ refundEmitted)

\* Upheld complaints only exist when the payout was rejected and the event cancelled.
UpheldComplaintMeansFraud ==
    complaint = "upheld" => (payoutStatus = "rejected" /\ eventStatus = "cancelled")

=============================================================================
