# ReserveIdempotencyChart

TLC reached 8 states and 10 steps. The chart draws 7 states and 7 arrows.
The view hides 2 steps, so the chart does not draw them.

## OneBookingPerIntent breaks
The shortest path has 4 steps:
0. Ready to reserve
1. you press Reserve: Sending reserve
2. the server holds the seats, but the reply is lost: Hold placed, reply lost
3. you press Reserve again: Retrying reserve
4. the server holds the seats again: Two holds placed

## Rules that hold
TypeOK, SeatsMatchBookings, NoDeadlock
