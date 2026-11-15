---------------------------- MODULE EOPayoutChart ----------------------------
\* Chart-sized organizer payout model. One event, one transaction, at most two
\* attempts. The first attempt either pays or fails; a failed attempt can be
\* retried; a paid attempt can request a top-up, but the same transaction cannot
\* be paid twice.
\* ------------------------------------------------------------------------------

EXTENDS Naturals, TLC

VARIABLES
    phase,      \* ended -> prepared -> dispatched -> paid_out / failed
    attempt,    \* 0, 1, or 2
    paidCount,  \* successful payouts, history
    txnPaid     \* whether the transaction has been paid

vars == <<phase, attempt, paidCount, txnPaid>>

TypeOK ==
    /\ phase \in {"ended", "prepared", "dispatched", "paid_out", "failed"}
    /\ attempt \in 0..2
    /\ paidCount \in 0..2
    /\ txnPaid \in BOOLEAN

Init ==
    /\ phase = "ended"
    /\ attempt = 0
    /\ paidCount = 0
    /\ txnPaid = FALSE

RequestPayout ==
    /\ phase = "ended"
    /\ attempt = 0
    /\ phase' = "prepared"
    /\ attempt' = 1
    /\ UNCHANGED <<paidCount, txnPaid>>

RequestTopUp ==
    /\ phase = "paid_out"
    /\ attempt = 1
    /\ phase' = "prepared"
    /\ attempt' = 2
    /\ UNCHANGED <<paidCount, txnPaid>>

SendToGateway ==
    /\ phase = "prepared"
    /\ phase' = "dispatched"
    /\ UNCHANGED <<attempt, paidCount, txnPaid>>

GatewayPays ==
    /\ phase = "dispatched"
    /\ ~txnPaid
    /\ phase' = "paid_out"
    /\ paidCount' = paidCount + 1
    /\ txnPaid' = TRUE
    /\ UNCHANGED attempt

GatewayFails ==
    /\ phase = "dispatched"
    /\ phase' = "failed"
    /\ UNCHANGED <<attempt, paidCount, txnPaid>>

NoEarnings ==
    /\ phase = "prepared"
    /\ (attempt = 1 \/ txnPaid)
    /\ phase' = "failed"
    /\ UNCHANGED <<attempt, paidCount, txnPaid>>

RetryAfterFailure ==
    /\ phase = "failed"
    /\ attempt = 1
    /\ phase' = "prepared"
    /\ attempt' = 2
    /\ UNCHANGED <<paidCount, txnPaid>>

Done ==
    /\ phase \in {"paid_out", "failed"}
    /\ UNCHANGED vars

Next ==
    RequestPayout \/ RequestTopUp \/ SendToGateway \/
    GatewayPays \/ GatewayFails \/ NoEarnings \/ RetryAfterFailure \/ Done

Spec == Init /\ [][Next]_vars

NoDoublePayout == paidCount <= 1
PaidImpliesTxn == paidCount = 1 <=> txnPaid

===============================================================================
