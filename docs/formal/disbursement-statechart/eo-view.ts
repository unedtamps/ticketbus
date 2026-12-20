export const title = "Organizer payout: one transaction, one payment";

export const colors = {
  Ended: "blue",
  Requested: "yellow",
  Gateway: "orange",
  Paid: "teal",
  Failed: "pink",
};

export function state(v) {
  if (v.phase === "ended") return "Event ended";
  if (v.phase === "prepared")
    return v.attempt === 1
      ? "Payout requested"
      : v.txnPaid
        ? "Top-up requested"
        : "Retry requested";
  if (v.phase === "dispatched") return "At gateway";
  if (v.phase === "paid_out") return "Paid out";
  if (v.attempt === 2 && v.txnPaid) return "No more to pay";
  if (v.attempt === 2) return "Payout failed after retry";
  return "Payout failed";
}

export function group(v) {
  if (v.phase === "ended") return "Ended";
  if (v.phase === "prepared") return "Requested";
  if (v.phase === "dispatched") return "Gateway";
  if (v.phase === "paid_out") return "Paid";
  return "Failed";
}

export function step(action, from) {
  switch (String(action).split("(")[0]) {
    case "RequestPayout": return "the organizer requests the payout";
    case "RequestTopUp": return "the organizer requests a top-up";
    case "SendToGateway":
      if (from.attempt === 2)
        return from.txnPaid ? "payment sends the top-up" : "payment sends the retry";
      return "payment sends the payout";
    case "GatewayPays": return "the gateway pays the organizer";
    case "GatewayFails":
      if (from.attempt === 2)
        return from.txnPaid ? "the gateway rejects the top-up" : "the gateway rejects the retry";
      return "the gateway rejects the payout";
    case "NoEarnings":
      return from.txnPaid ? "there is nothing left to pay" : "there are no earnings to pay";
    case "RetryAfterFailure": return "the organizer retries after failure";
    default: return null;
  }
}
