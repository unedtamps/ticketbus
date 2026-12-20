# Consumer delivery

The statechart for the shared consumer after the manual-commit change. It
answers one question: when does an offset move?

Source: `ConsumerDelivery.tla`, `delivery.cfg`, `delivery-view.ts`.
Generated: `charts/chart.mmd`, `charts/report.md`.

TLC result: 28 model states, 38 steps; the chart draws 7 states and 9 arrows.
The view hides 7 `Done` self-loops.

## The story

```
Message read ──▶ Handling ──success──▶ Resolved, not committed ──▶ Committed
                    │
                    ├──failure [attempts left]──▶ Waiting to retry ──▶ Handling
                    │
                    └──retries run out / rejected──▶ Writing to dead letter
                                                        ├──written──────────▶ Resolved ──▶ Committed
                                                        └──fails──▶ Dead letter unavailable, waiting
                                                                        └──retry──▶ Writing to dead letter
```

The decisive arrow is **Resolved → Committed**. A commit is only reachable
after the handler succeeded or the dead letter was written.

The second one is **Writing → Dead letter unavailable → Writing**. A failed
dead-letter write does not move on. The partition waits and tries the write
again, because committing a later message on the same partition would commit
past the unresolved offset and drop it.

## Rules that hold

- `CommitOnlyAfterResolution` — a committed offset means the message was either
  applied or dead-lettered.
- `DeadLetterFailureIsNotPublished` — a failed write leaves the message
  unpublished.
- `RetriesBounded` — attempts never exceed the policy maximum.
- `PermanentStopsRetry` — a message marked permanent never returns to handling.
- `NoDoubleApply` — one delivery applies at most once.
- `TypeOK`, `NoDeadlock`.

## What the model leaves out

- More than one message per partition. The real loop repeats this state machine
  per message, in order, on the same partition, and a stalled partition makes
  the messages behind it wait.
- Shutdown while the dead letter is unavailable. The model has no exit from
  `Dead letter unavailable` other than retrying; the code also returns on
  context cancellation, leaving the offset uncommitted so the next start
  replays it.
- Crashes and rebalances. A crash after the handler succeeds but before commit
  replays the message; the handlers are idempotent.
- `WithConcurrency`: it caps how many partitions run at once, but each partition
  still runs this machine serially.

## Where the guards live

| Model rule | Code |
|---|---|
| `CommitOnlyAfterResolution` | `pkg/kafka/kafka.go` — `handle` commits only after `handler` returns nil or `DLQPublisher.Publish` returns nil |
| `DeadLetterFailureIsNotPublished` | `pkg/kafka/kafka.go` — the publish loop retries and never commits until `Publish` returns nil |
| `RetriesBounded` | `pkg/kafka/retry.go` — `RetryPolicy.MaxAttempts` and `Budget` |
| `PermanentStopsRetry` | `pkg/kafka/errors.go` — `Permanent` / `IsPermanent` |
| `NoDoubleApply` | handlers are state-guarded and idempotent per aggregate |

## Re-run

```sh
statechart ConsumerDelivery.tla --config delivery.cfg --view delivery-view.ts --out /tmp/consumer-delivery-chart
```
