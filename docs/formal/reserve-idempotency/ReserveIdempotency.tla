---------------------------- MODULE ReserveIdempotency ----------------------------
\* Model of POST /api/bookings/reserve under a lost response.
\*
\* The failure this models:
\*   1. The client sends a reserve request.
\*   2. The server commits the booking and decrements the seat counter.
\*   3. The connection drops before the client receives the 201.
\*   4. The client retries the same user intent.
\*
\* Current code (UseIdempotency = FALSE): step 4 decrements the counter again
\* and creates a second pending booking. The customer is charged no money but
\* two holds now exist, and available_seat is understated.
\*
\* Proposed code (UseIdempotency = TRUE): the reserve transaction records
\* (user_id, idempotency_key) with the booking. A retry with the same key
\* replays the existing booking and does not touch the counter.
\*
\* The transaction in BookingRepo.CreateReservation is modeled as one
\* indivisible step, because it is one database transaction. The planned unique
\* index on (user_id, idempotency_key) is what makes the duplicate decision
\* atomic inside that step; the model does not split the transaction into
\* check-then-insert, because the implementation must not either.
\*
\* Run:
\*   tlc -config ReserveIdempotency.current.cfg  ReserveIdempotency.tla
\*   tlc -config ReserveIdempotency.proposed.cfg ReserveIdempotency.tla
\* ------------------------------------------------------------------------------

EXTENDS Naturals, TLC, FiniteSets

CONSTANTS
    \* One value per customer intent. A retry reuses the same key.
    Keys,
    \* Ticket-type inventory for the event. Two is enough to let a duplicate
    \* retry succeed while still detecting it.
    Capacity,
    \* FALSE models the code as it exists today; TRUE models the planned
    \* idempotency-key transaction.
    UseIdempotency

ASSUME Capacity \in Nat /\ Capacity > 0
ASSUME IsFiniteSet(Keys) /\ Keys # {}

VARIABLES
    seats,          \* ticket_types.available_seat
    clientState,    \* per key: idle -> awaiting -> retry -> awaiting -> done
    booked,         \* per key: booking id created by the last successful commit
    bookingCount,   \* per key: how many bookings were actually created
    totalBookings,  \* bookings created across all keys
    nextBooking     \* next booking id

vars == <<seats, clientState, booked, bookingCount, totalBookings, nextBooking>>

TypeOK ==
    /\ seats \in 0..Capacity
    /\ clientState \in [Keys -> {"idle", "awaiting", "retry", "done"}]
    /\ booked \in [Keys -> 0..Capacity]
    /\ bookingCount \in [Keys -> 0..Capacity]
    /\ totalBookings \in 0..Capacity
    /\ nextBooking \in 1..(Capacity + 1)

Init ==
    /\ seats = Capacity
    /\ clientState = [k \in Keys |-> "idle"]
    /\ booked = [k \in Keys |-> 0]
    /\ bookingCount = [k \in Keys |-> 0]
    /\ totalBookings = 0
    /\ nextBooking = 1

\* The web client sends Reserve, or retries after a lost response. Only one
\* request is in flight at a time, which is the retry case we care about.
Send(k) ==
    /\ clientState[k] \in {"idle", "retry"}
    /\ \A j \in Keys : clientState[j] # "awaiting"
    /\ clientState' = [clientState EXCEPT ![k] = "awaiting"]
    /\ UNCHANGED <<seats, booked, bookingCount, totalBookings, nextBooking>>

\* BookingRepo.CreateReservation succeeds: decrement inventory, insert the
\* pending booking, insert booking_items and the payment.initiate outbox row.
\* The response is then delivered or lost. With idempotency enabled, a key that
\* already created a booking is not allowed to create another one.
ServerCreate(k) ==
    /\ clientState[k] = "awaiting"
    /\ seats > 0
    /\ ~(UseIdempotency /\ booked[k] # 0)
    /\ seats' = seats - 1
    /\ booked' = [booked EXCEPT ![k] = nextBooking]
    /\ bookingCount' = [bookingCount EXCEPT ![k] = @ + 1]
    /\ totalBookings' = totalBookings + 1
    /\ nextBooking' = nextBooking + 1
    /\ \/ clientState' = [clientState EXCEPT ![k] = "done"]   \* 201 received
       \/ clientState' = [clientState EXCEPT ![k] = "retry"]  \* connection lost

\* Planned behavior: the idempotency key already maps to a booking. Return that
\* booking (200 or 201 with the same id) and do not decrement seats again.
ServerReplay(k) ==
    /\ UseIdempotency
    /\ clientState[k] = "awaiting"
    /\ booked[k] # 0
    /\ UNCHANGED <<seats, booked, bookingCount, totalBookings, nextBooking>>
    /\ \/ clientState' = [clientState EXCEPT ![k] = "done"]
       \/ clientState' = [clientState EXCEPT ![k] = "retry"]

\* No inventory left and no booking to replay.
SoldOut(k) ==
    /\ clientState[k] = "awaiting"
    /\ seats = 0
    /\ ~(UseIdempotency /\ booked[k] # 0)
    /\ clientState' = [clientState EXCEPT ![k] = "done"]
    /\ UNCHANGED <<seats, booked, bookingCount, totalBookings, nextBooking>>

Next ==
    \E k \in Keys :
        Send(k) \/ ServerCreate(k) \/ ServerReplay(k) \/ SoldOut(k)

Spec == Init /\ [][Next]_vars

\* The property the idempotency key exists to protect: one user intent never
\* creates more than one booking, however many times the request is retried.
SingleBookingPerKey ==
    \A k \in Keys : bookingCount[k] <= 1

\* Every consumed seat belongs to exactly one booking. This catches a model
\* that deduplicates bookings but still decrements the counter twice.
SeatsConserved ==
    seats + totalBookings = Capacity

===============================================================================
