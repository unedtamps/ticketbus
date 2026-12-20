export const title = "One message, one partition: commit only after it is resolved";

export const colors = {
  Arrived: "blue",
  Working: "yellow",
  Retry: "purple",
  DLQ: "orange",
  Done: "teal",
  Stalled: "pink",
};

export function state(v) {
  switch (v.phase) {
    case "arrived": return "Message read";
    case "handling": return "Handling";
    case "retrying": return "Waiting to retry";
    case "dead-lettering": return "Writing to dead letter";
    case "waiting-dlq": return "Dead letter unavailable, waiting";
    case "resolved": return "Resolved, not committed";
    default: return "Committed";
  }
}

export function group(v) {
  switch (v.phase) {
    case "arrived": return "Arrived";
    case "handling": return "Working";
    case "retrying": return "Retry";
    case "dead-lettering": return "DLQ";
    case "waiting-dlq": return "DLQ";
    case "resolved": return "Done";
    default: return "Done";
  }
}

export function step(action, from) {
  switch (String(action).split("(")[0]) {
    case "Begin": return "the message is read from the partition";
    case "HandleSucceeds": return "the handler succeeds";
    case "HandleFails": return "the handler fails [while attempts remain]";
    case "Retry": return "it waits, then retries";
    case "Exhausted": return "the retries run out";
    case "PermanentFailure": return "the handler rejects the message";
    case "DeadLetterWritten": return "the dead letter is written";
    case "DeadLetterFails": return "the dead letter write fails";
    case "DeadLetterRetry": return "it waits, then writes the dead letter again";
    case "Commit": return "the offset is committed";
    default: return null;
  }
}
