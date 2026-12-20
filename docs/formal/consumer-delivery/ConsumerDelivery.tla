--------------------------- MODULE ConsumerDelivery ---------------------------
\* Chart-sized model of one partition's delivery loop after the manual-commit
\* change: retry in place, then dead-letter, then commit. The rule the reader
\* cares about is that an offset never moves past a message that is unresolved.
\* -----------------------------------------------------------------------------

EXTENDS Naturals, TLC

CONSTANT MaxAttempts

VARIABLES
    phase,      \* arrived -> handling -> resolved -> committed, or stalled
    attempts,   \* handler attempts for this message
    applied,    \* whether the handler succeeded
    dlq,        \* none -> published
    permanent   \* the handler marked the message unretryable

vars == <<phase, attempts, applied, dlq, permanent>>

TypeOK ==
    /\ phase \in {"arrived", "handling", "retrying", "dead-lettering",
                  "waiting-dlq", "resolved", "committed"}
    /\ attempts \in 0..MaxAttempts
    /\ applied \in 0..1
    /\ dlq \in {"none", "published"}
    /\ permanent \in BOOLEAN

Init ==
    /\ phase = "arrived"
    /\ attempts = 0
    /\ applied = 0
    /\ dlq = "none"
    /\ permanent = FALSE

Begin ==
    /\ phase = "arrived"
    /\ phase' = "handling"
    /\ attempts' = 1
    /\ UNCHANGED <<applied, dlq, permanent>>

HandleSucceeds ==
    /\ phase = "handling"
    /\ phase' = "resolved"
    /\ applied' = 1
    /\ UNCHANGED <<attempts, dlq, permanent>>

HandleFails ==
    /\ phase = "handling"
    /\ attempts < MaxAttempts
    /\ phase' = "retrying"
    /\ UNCHANGED <<attempts, applied, dlq, permanent>>

Retry ==
    /\ phase = "retrying"
    /\ phase' = "handling"
    /\ attempts' = attempts + 1
    /\ UNCHANGED <<applied, dlq, permanent>>

Exhausted ==
    /\ phase = "handling"
    /\ attempts = MaxAttempts
    /\ phase' = "dead-lettering"
    /\ UNCHANGED <<attempts, applied, dlq, permanent>>

PermanentFailure ==
    /\ phase = "handling"
    /\ ~permanent
    /\ phase' = "dead-lettering"
    /\ permanent' = TRUE
    /\ UNCHANGED <<attempts, applied, dlq>>

DeadLetterWritten ==
    /\ phase = "dead-lettering"
    /\ phase' = "resolved"
    /\ dlq' = "published"
    /\ UNCHANGED <<attempts, applied, permanent>>

DeadLetterFails ==
    /\ phase = "dead-lettering"
    /\ phase' = "waiting-dlq"
    /\ UNCHANGED <<attempts, applied, dlq, permanent>>

DeadLetterRetry ==
    /\ phase = "waiting-dlq"
    /\ phase' = "dead-lettering"
    /\ UNCHANGED <<attempts, applied, dlq, permanent>>

Commit ==
    /\ phase = "resolved"
    /\ phase' = "committed"
    /\ UNCHANGED <<attempts, applied, dlq, permanent>>

Done ==
    /\ phase = "committed"
    /\ UNCHANGED vars

Next ==
    Begin \/ HandleSucceeds \/ HandleFails \/ Retry \/ Exhausted \/
    PermanentFailure \/ DeadLetterWritten \/ DeadLetterFails \/
    DeadLetterRetry \/ Commit \/ Done

Spec == Init /\ [][Next]_vars

\* Rules the reader agrees to.
CommitOnlyAfterResolution ==
    phase = "committed" => (applied = 1 \/ dlq = "published")

DeadLetterFailureIsNotPublished ==
    phase = "waiting-dlq" => dlq = "none"

RetriesBounded == attempts <= MaxAttempts

PermanentStopsRetry ==
    permanent = TRUE =>
        phase \in {"dead-lettering", "waiting-dlq", "resolved", "committed"}

NoDoubleApply == applied <= 1

===============================================================================
