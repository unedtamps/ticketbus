export const title = "Customer refund: one transaction, one payout";

export const colors = {
  Neutral: "blue",
  Payout: "purple",
  Pending: "yellow",
  Gateway: "orange",
  Done: "teal",
  Failed: "pink",
};

export function state(v) {
  if (v.refundPhase === "pending")
    return v.attempt === 0 ? "Refund pending" : "Retry pending";
  if (v.refundPhase === "processing") return "At gateway";
  if (v.refundPhase === "succeeded") return "Refunded";
  if (v.refundPhase === "failed") return "Refund failed";

  // refundPhase === "none": the organizer side decides what can happen next.
  if (v.payoutStatus === "pending") return "Payout pending";
  if (v.payoutStatus === "paid_out") return "Payout paid, no refund";
  if (v.payoutStatus === "failed") return "Payout failed, refund eligible";
  return "No refund";
}

export function group(v) {
  if (v.refundPhase === "succeeded") return "Done";
  if (v.refundPhase === "failed") return "Failed";
  if (v.refundPhase === "processing") return "Gateway";
  if (v.refundPhase === "pending") return "Pending";
  if (v.payoutStatus === "paid_out") return "Done";
  if (v.payoutStatus === "pending") return "Payout";
  if (v.payoutStatus === "failed") return "Failed";
  return "Neutral";
}

export function step(action) {
  switch (String(action).split("(")[0]) {
    case "StartPayout": return "the organizer requests a payout";
    case "PayoutSucceeds": return "the gateway pays the organizer";
    case "PayoutFails": return "the gateway rejects the payout";
    case "CancelEvent": return "the event is cancelled and a refund is created";
    case "ClaimRefund": return "the refund is sent to the gateway";
    case "RefundSucceeds": return "the gateway pays the customer";
    case "RefundFails": return "the gateway rejects the refund";
    case "RetryRefund": return "the admin retries after the gateway failure";
    default: return null;
  }
}
