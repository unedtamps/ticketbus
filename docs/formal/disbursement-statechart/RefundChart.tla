---------------------------- MODULE RefundChart ----------------------------
\* Chart-sized customer refund model. A refund is created only when no
\* organizer payout is pending or paid; a processing refund is retried only
\* after the gateway reports failure; a stale job cannot pay an old attempt.
\* ----------------------------------------------------------------------------

EXTENDS Naturals, TLC

VARIABLES
    refundPhase,   \* none -> pending -> processing -> succeeded / failed
    payoutStatus,  \* none / pending / paid_out / failed
    attempt,       \* refund retry counter 0..2
    jobAttempt,    \* the disbursement job's attempt
    gateway,       \* none / pending / succeeded / failed
    paidCount      \* successful refund payouts, history

vars == <<refundPhase, payoutStatus, attempt, jobAttempt, gateway, paidCount>>

TypeOK ==
    /\ refundPhase \in {"none", "pending", "processing", "succeeded", "failed"}
    /\ payoutStatus \in {"none", "pending", "paid_out", "failed"}
    /\ attempt \in 0..2
    /\ jobAttempt \in 0..2
    /\ gateway \in {"none", "pending", "succeeded", "failed"}
    /\ paidCount \in 0..2

Init ==
    /\ refundPhase = "none"
    /\ payoutStatus = "none"
    /\ attempt = 0
    /\ jobAttempt = 0
    /\ gateway = "none"
    /\ paidCount = 0

StartPayout ==
    /\ refundPhase = "none"
    /\ payoutStatus = "none"
    /\ payoutStatus' = "pending"
    /\ UNCHANGED <<refundPhase, attempt, jobAttempt, gateway, paidCount>>

PayoutSucceeds ==
    /\ payoutStatus = "pending"
    /\ payoutStatus' = "paid_out"
    /\ UNCHANGED <<refundPhase, attempt, jobAttempt, gateway, paidCount>>

PayoutFails ==
    /\ payoutStatus = "pending"
    /\ payoutStatus' = "failed"
    /\ UNCHANGED <<refundPhase, attempt, jobAttempt, gateway, paidCount>>

CancelEvent ==
    /\ refundPhase = "none"
    /\ payoutStatus \in {"none", "failed"}
    /\ refundPhase' = "pending"
    /\ UNCHANGED <<payoutStatus, attempt, jobAttempt, gateway, paidCount>>

ClaimRefund ==
    /\ refundPhase = "pending"
    /\ refundPhase' = "processing"
    /\ jobAttempt' = attempt
    /\ gateway' = "pending"
    /\ UNCHANGED <<payoutStatus, attempt, paidCount>>

RefundSucceeds ==
    /\ refundPhase = "processing"
    /\ jobAttempt = attempt
    /\ refundPhase' = "succeeded"
    /\ gateway' = "succeeded"
    /\ paidCount' = paidCount + 1
    /\ UNCHANGED <<payoutStatus, attempt, jobAttempt>>

RefundFails ==
    /\ refundPhase = "processing"
    /\ jobAttempt = attempt
    /\ refundPhase' = "failed"
    /\ gateway' = "failed"
    /\ UNCHANGED <<payoutStatus, attempt, jobAttempt, paidCount>>

RetryRefund ==
    /\ refundPhase = "failed"
    /\ gateway = "failed"
    /\ attempt < 2
    /\ refundPhase' = "pending"
    /\ attempt' = attempt + 1
    /\ UNCHANGED <<payoutStatus, jobAttempt, gateway, paidCount>>

Done ==
    /\ \/ refundPhase = "succeeded"
       \/ (refundPhase = "failed" /\ attempt = 2)
       \/ (refundPhase = "none" /\ payoutStatus = "paid_out")
    /\ UNCHANGED vars

Next ==
    StartPayout \/ PayoutSucceeds \/ PayoutFails \/ CancelEvent \/
    ClaimRefund \/ RefundSucceeds \/ RefundFails \/ RetryRefund \/ Done

Spec == Init /\ [][Next]_vars

NoRefundWhilePayout ==
    (payoutStatus \in {"pending", "paid_out"}) => refundPhase = "none"

RetryOnlyAfterGatewayFailure ==
    (refundPhase = "pending" /\ attempt > 0) => gateway = "failed"

NoStaleJob ==
    refundPhase = "processing" => jobAttempt = attempt

NoDoubleRefund == paidCount <= 1

===============================================================================
