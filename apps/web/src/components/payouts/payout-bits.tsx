"use client";

import { AlertTriangle, Clock, MessageSquare, TrendingUp, Wallet } from "lucide-react";
import { Countdown, useNow } from "@/components/ui/countdown";
import { LocalTime } from "@/components/ui/local-time";
import {
  PAYOUT_STATUS_LABEL,
  payoutBadgeClass,
  reviewTriggerLabel,
} from "@/lib/payout";
import type { EventPayout, PayoutStatus } from "@/types";

export function PayoutStatusBadge({ status }: { status: PayoutStatus }) {
  return <span className={`badge ${payoutBadgeClass(status)}`}>{PAYOUT_STATUS_LABEL[status]}</span>;
}

const TRIGGER_ICON: Record<string, typeof AlertTriangle> = {
  complaint: MessageSquare,
  first_payout: Wallet,
  high_amount: TrendingUp,
};

// Small chips explaining why a payout was pulled into manual review.
export function ReviewReasonBadges({ reasons }: { reasons?: string[] }) {
  if (!reasons || reasons.length === 0) return null;
  return (
    <span className="flex flex-wrap items-center gap-1.5">
      {reasons.map((reason) => {
        const Icon = TRIGGER_ICON[reason] ?? AlertTriangle;
        return (
          <span
            key={reason}
            className="inline-flex items-center gap-1 rounded-md bg-[#FFF4CC] px-1.5 py-1 text-[9.5px] font-extrabold uppercase tracking-[0.06em] text-[#8A6400]"
          >
            <Icon className="w-3 h-3" />
            {reviewTriggerLabel(reason)}
          </span>
        );
      })}
    </span>
  );
}

// The post-event complaint hold window. payout_eligible comes from the server;
// the countdown only makes the wait legible. The window can be long gone while
// the payout is still ineligible (a review is unresolved), so check the clock
// before blaming the complaint window.
export function HoldWindowNote({ payout }: { payout: EventPayout }) {
  const now = useNow();

  if (!payout.hold_window_ends_at && payout.payout_eligible === undefined) return null;

  // Eligible: the window has passed and nothing blocks the payout.
  if (payout.payout_eligible) {
    return (
      <div className="flex items-start gap-2 rounded-xl border border-[#E4EAF4] bg-[#F6F9FC] px-3 py-2.5">
        <Clock className="mt-0.5 h-3.5 w-3.5 flex-shrink-0 text-[#2450D9]" />
        <p className="text-[11.5px] font-semibold leading-relaxed text-[#3D4A66]">
          Payout eligible &mdash; the buyer complaint hold window has passed.
        </p>
      </div>
    );
  }

  // Eligibility is decided by the server, but the hold window may already be
  // closed: the blocker is the review state, not the complaint window.
  if (payout.hold_window_ends_at) {
    // Pre-hydration: no client clock yet, so render nothing rather than flash
    // the wrong explanation.
    if (now === 0) return null;

    if (new Date(payout.hold_window_ends_at).getTime() <= now) {
      let message = "Buyer complaint window closed.";
      if (payout.status === "pending") {
        message =
          "Buyer complaint window closed — payout is being processed by the gateway.";
      } else if (payout.status === "needs_proof") {
        message =
          "Buyer complaint window closed — waiting for organizer proof before admin review.";
      } else if (payout.status === "under_review") {
        message = "Buyer complaint window closed — waiting for admin review verdict.";
      } else if (payout.status === "rejected") {
        message = "Buyer complaint window closed — this payout was rejected.";
      }
      return (
        <div className="flex items-start gap-2 rounded-xl border border-[#E4EAF4] bg-[#F6F9FC] px-3 py-2.5">
          <Clock className="mt-0.5 h-3.5 w-3.5 flex-shrink-0 text-[#2450D9]" />
          <p className="text-[11.5px] font-semibold leading-relaxed text-[#3D4A66]">
            {message}
          </p>
        </div>
      );
    }
  }

  // The window is genuinely still running.
  return (
    <div className="flex items-start gap-2 rounded-xl border border-[#FFF4CC] bg-[#FFFDF5] px-3 py-2.5">
      <Clock className="mt-0.5 h-3.5 w-3.5 flex-shrink-0 text-[#8A6400]" />
      <p className="text-[11.5px] font-semibold leading-relaxed text-[#3D4A66]">
        Payout held for the buyer complaint window.
        {payout.hold_window_ends_at && (
          <>
            {" "}Ends in{" "}
            <span className="font-extrabold text-[#16224A]">
              <Countdown to={payout.hold_window_ends_at} expiredLabel="a moment" />
            </span>{" "}
            (<LocalTime iso={payout.hold_window_ends_at} format="datetime" />).
          </>
        )}
      </p>
    </div>
  );
}

export function ReviewNote({ note }: { note?: string }) {
  if (!note) return null;
  return (
    <div className="rounded-xl border border-[#E4EAF4] bg-[#F6F9FC] px-3 py-2.5">
      <p className="mb-1 text-[9.5px] font-extrabold uppercase tracking-[0.1em] text-[#9AA6BC]">
        Admin note
      </p>
      <p className="text-[12px] font-semibold leading-relaxed text-[#3D4A66]">{note}</p>
    </div>
  );
}

export function SectionLabel({ children }: { children: React.ReactNode }) {
  return (
    <p className="mb-2 text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
      {children}
    </p>
  );
}
