---------------------------- MODULE LatePaymentRefund ------------------------
\* Chart-sized model of one booking, one payment and the refund that must
\* follow when money lands after the booking can no longer be confirmed.
\* ----------------------------------------------------------------------------

EXTENDS Naturals, TLC

VARIABLES
    booking,   \* pending -> confirmed / cancelled / expired
    txn,       \* active -> completed / expired
    refund,    \* none -> pending -> paid
    ticket,    \* whether a ticket was issued
    refunds    \* refund rows created, history

vars == <<booking, txn, refund, ticket, refunds>>

TypeOK ==
    /\ booking \in {"pending", "confirmed", "cancelled", "expired"}
    /\ txn \in {"active", "completed", "expired"}
    /\ refund \in {"none", "pending", "paid"}
    /\ ticket \in BOOLEAN
    /\ refunds \in 0..1

Init ==
    /\ booking = "pending"
    /\ txn = "active"
    /\ refund = "none"
    /\ ticket = FALSE
    /\ refunds = 0

Pay ==
    /\ booking = "pending"
    /\ txn = "active"
    /\ txn' = "completed"
    /\ UNCHANGED <<booking, refund, ticket, refunds>>

Confirm ==
    /\ booking = "pending"
    /\ txn = "completed"
    /\ booking' = "confirmed"
    /\ ticket' = TRUE
    /\ UNCHANGED <<txn, refund, refunds>>

CancelBeforePayment ==
    /\ booking = "pending"
    /\ txn = "active"
    /\ booking' = "cancelled"
    /\ UNCHANGED <<txn, refund, ticket, refunds>>

\* The event stops being able to issue tickets while the money is already in.
\* Detecting the mismatch and asking for the refund is one step.
CancelAfterPayment ==
    /\ booking = "pending"
    /\ txn = "completed"
    /\ booking' = "cancelled"
    /\ refund' = "pending"
    /\ refunds' = refunds + 1
    /\ UNCHANGED <<txn, ticket>>

\* The hole this change closes: the customer pays after the event was
\* cancelled. Ticketing cannot confirm the booking, so it requests the refund.
PayAfterCancellation ==
    /\ booking = "cancelled"
    /\ txn = "active"
    /\ txn' = "completed"
    /\ refund' = "pending"
    /\ refunds' = refunds + 1
    /\ UNCHANGED <<booking, ticket>>

ExpirePayment ==
    /\ txn = "active"
    /\ booking \in {"pending", "cancelled"}
    /\ txn' = "expired"
    /\ booking' = IF booking = "pending" THEN "expired" ELSE "cancelled"
    /\ UNCHANGED <<refund, ticket, refunds>>

SettleRefund ==
    /\ refund = "pending"
    /\ refund' = "paid"
    /\ UNCHANGED <<booking, txn, ticket, refunds>>

Done ==
    /\ \/ booking = "confirmed"
       \/ booking = "cancelled" /\ (refund = "paid" \/ txn = "expired")
       \/ booking = "expired" /\ txn = "expired"
    /\ UNCHANGED vars

Next ==
    Pay \/ Confirm \/ CancelBeforePayment \/ CancelAfterPayment \/
    PayAfterCancellation \/ ExpirePayment \/ SettleRefund \/ Done

Spec == Init /\ [][Next]_vars

\* Rules the reader agrees to.
NoTicketAfterCancellation == ticket = TRUE => booking = "confirmed"

PaidCancellationIsRefunded ==
    (booking \in {"cancelled", "expired"} /\ txn = "completed") => refund /= "none"

NoRefundWithoutPayment == refund /= "none" => txn = "completed"

NoTicketAndRefund == ticket = TRUE => refund = "none"

NoDoubleRefund == refunds <= 1

===============================================================================
