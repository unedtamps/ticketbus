export const title = "Late payment on a cancelled event: refunded once";

export const colors = {
  Holding: "blue",
  Paid: "yellow",
  Confirmed: "teal",
  Cancelled: "pink",
  Refunded: "teal",
  Expired: "orange",
};

export function state(v) {
  if (v.booking === "confirmed") return "Confirmed with tickets";
  if (v.booking === "expired") return "Payment expired";
  if (v.booking === "cancelled") {
    if (v.refund === "paid") return "Cancelled and refunded";
    if (v.refund === "pending") return "Cancelled, refund requested";
    if (v.txn === "expired") return "Cancelled, payment expired";
    return "Cancelled, nothing paid yet";
  }
  // booking === "pending"
  if (v.txn === "completed") return "Paid, awaiting confirmation";
  return "Booking held";
}

export function group(v) {
  if (v.booking === "confirmed") return "Confirmed";
  if (v.refund === "paid") return "Refunded";
  if (v.refund === "pending") return "Cancelled";
  if (v.booking === "expired") return "Expired";
  if (v.booking === "cancelled") return "Cancelled";
  if (v.txn === "completed") return "Paid";
  return "Holding";
}

export function step(action) {
  switch (String(action).split("(")[0]) {
    case "Pay": return "the customer pays";
    case "Confirm": return "the booking is confirmed and tickets are issued";
    case "CancelBeforePayment": return "the event is cancelled before the payment lands";
    case "CancelAfterPayment": return "the payment lands but no ticket can be issued";
    case "PayAfterCancellation": return "the payment lands after the event was cancelled";
    case "ExpirePayment": return "the payment session expires";
    case "SettleRefund": return "the refund is paid out";
    default: return null;
  }
}
