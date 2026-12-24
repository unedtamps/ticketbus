import type { ComplaintReason, ComplaintStatus, PayoutStatus } from "@/types";

// Human labels for the payout lifecycle. "none" never renders as a badge in a
// queue row, but the record keeps it total.
export const PAYOUT_STATUS_LABEL: Record<PayoutStatus, string> = {
  none: "No payout",
  needs_proof: "More Proof Needed",
  under_review: "Under Review",
  pending: "Processing",
  paid_out: "Paid out",
  failed: "Failed",
  rejected: "Rejected — Fraud",
};

// Only the variant colours live here; the base `.badge` class supplies shape.
export function payoutBadgeClass(status: PayoutStatus): string {
  switch (status) {
    case "paid_out":
      return "badge-green";
    case "under_review":
      return "badge-blue";
    case "needs_proof":
    case "pending":
      return "badge-yellow";
    case "failed":
      return "badge-red";
    case "rejected":
      return "badge-ink";
    default:
      return "badge-ink";
  }
}

// Left border accent for queue rows, matching the other admin tables.
export function payoutRowAccent(status: PayoutStatus): string {
  switch (status) {
    case "paid_out":
      return "border-l-[#2E9E5B]";
    case "failed":
    case "rejected":
      return "border-l-[#E05B4A]";
    case "under_review":
      return "border-l-[#2450D9]";
    case "needs_proof":
    case "pending":
      return "border-l-[#FFD43B]";
    default:
      return "border-l-[#EDF1F7]";
  }
}

// The backend sends stable slugs; unknown ones fall back to the raw value so a
// new trigger still shows up instead of vanishing.
export const REVIEW_TRIGGER_LABEL: Record<string, string> = {
  complaint: "Complaint",
  first_payout: "First payout",
  high_amount: "High amount",
};

export function reviewTriggerLabel(reason: string): string {
  return REVIEW_TRIGGER_LABEL[reason] ?? reason.replace(/_/g, " ");
}

export const COMPLAINT_REASON_LABEL: Record<ComplaintReason, string> = {
  event_not_held: "Event not held",
  cancelled_without_refund: "Cancelled without refund",
  misrepresentation: "Misrepresentation",
  other: "Other",
};

export const COMPLAINT_STATUS_LABEL: Record<ComplaintStatus, string> = {
  open: "Open",
  dismissed: "Dismissed",
  upheld: "Upheld",
};

export function complaintBadgeClass(status: ComplaintStatus): string {
  switch (status) {
    case "upheld":
      return "badge-green";
    case "open":
      return "badge-yellow";
    default:
      return "badge-ink";
  }
}

// Statuses a reviewer has to act on. Shared by the queue counters and the
// compact dashboard card.
export const ACTIONABLE_PAYOUT_STATUSES: PayoutStatus[] = [
  "under_review",
  "needs_proof",
];
