---
name: verify-consumer-delivery
description: Check the shared Kafka consumer in pkg/kafka against its delivery invariant with a TLA+ model. Use when changing consumer commit semantics, retries, dead-lettering, partition workers, or the per-service consumer wiring.
---

# Verify consumer delivery

One promise: **a partition's committed offset never moves past a message that was neither handled nor dead-lettered.** Breaking it loses events silently. The handler fails, the offset advances anyway, and nothing retries.

Tests reach the happy path and a few failures. They do not enumerate the interleavings of handler failure, retry budget, dead-letter failure and commit, which is where the loss happens. The model checks every interleaving in its scope.

## What the model describes

| Code | What the model captures |
|---|---|
| `pkg/kafka/kafka.go` `Consumer.handle` | handler attempts, retry budget, dead-letter write, commit |
| `pkg/kafka/kafka.go` `Consumer.Consume` | one ordered worker per partition |
| `pkg/kafka/retry.go` | attempt bound and the wait between attempts |
| `pkg/kafka/errors.go` | permanent errors skip retries |
| `pkg/kafka/dlq.go` `DLQPublisher.Publish` | a failed write does not publish |
| `service/{payment,ticketing,mail}/internal/kafka/*.go` `start` | the options each service passes |

Model files: `docs/formal/consumer-delivery/` (`ConsumerDelivery.tla`, `delivery.cfg`, `delivery-view.ts`, the generated chart and report).

Read every result with the `/statechart` skill. It runs the model, shows each violated rule as its shortest path in plain words, and draws a chart when the rules hold. Use that skill's current command and paths; do not copy an invocation from another document.

## Pass

The run reports 28 states and 38 steps, every rule holds, and writes a chart of 7 states and 9 arrows. The rules are:

- `CommitOnlyAfterResolution`
- `DeadLetterFailureIsNotPublished`
- `RetriesBounded`
- `PermanentStopsRetry`
- `NoDoubleApply`
- `TypeOK`, `NoDeadlock`

## When the check fails

Read the path in the `/statechart` report and compare it with `Consumer.handle`.

- The path reaches `committed` without `applied = 1` or `dlq = "published"`. Real bug: some code path commits before the message is resolved.
- The path commits while `waiting-dlq`. Real bug: a failed dead-letter write no longer stalls the partition.
- The path retries past `MaxAttempts`. Real bug in the retry loop.
- The path contradicts a guard the code does have. The model has drifted. Update the model, not the code.

Do not weaken a rule to make it pass. If the intended behavior changed, change the rule only with the user.

## Prove the check can fail

Before trusting a pass, break the model in a scratch copy and watch it fail.

1. Copy `ConsumerDelivery.tla` to a scratch directory outside the repo and rename the module.
2. Change the `Commit` action to require `phase = "handling"` instead of `phase = "resolved"`. That is the code regression "commit before the handler succeeds".
3. Run it. `CommitOnlyAfterResolution` must break with a two-step path: read, then commit while handling.
4. Delete the scratch copy. Never commit the broken variant.

If the broken variant passes, the check is not live. Fix the model before using it.

## Companion check on the real code

The model does not run the Go code. After a change, also run the delivery integration tests. Docker is required.

```sh
go test -tags integration ./pkg/kafka -run 'TestConsumer_' -count=1
```

They cover retry-then-commit, exhaustion to the dead letter with the next message still flowing, permanent errors, and a dead-letter write failure stalling the partition. About two minutes.

## Coverage and sync commit

Last confirmed against the code at commit `deab5c1`.

| Covered | Not covered |
|---|---|
| `Consumer.Consume`, `Consumer.handle`, `Consumer.commit` | more than one message per partition in the model |
| `RetryPolicy`, `Permanent` | rebalances and crashes |
| `DLQPublisher.Publish`, `RunDLQ` | exactly-once delivery (this is at-least-once) |
| the per-service `start` wiring | DLQ topic retention and replay tooling |
| | `CONSUMER_CONCURRENCY` interaction across partitions |

When any covered file changes after `deab5c1`, re-read it against the model. Move the sync commit forward only after confirming the model still describes the code. If a change touched this code and the check did not run, hand it to `/maintain-formal-verification-skill`.
