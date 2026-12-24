"use client";

import { MessageSquare } from "lucide-react";
import { LocalTime } from "@/components/ui/local-time";
import {
  COMPLAINT_REASON_LABEL,
  COMPLAINT_STATUS_LABEL,
  complaintBadgeClass,
} from "@/lib/payout";
import type { EventComplaint } from "@/types";
import { SectionLabel } from "./payout-bits";

interface ComplaintListProps {
  complaints?: EventComplaint[];
  openCount?: number;
  emptyLabel?: string;
  hideHeader?: boolean;
}

// Buyer complaints attached to one event. Shown to the organizer (context for
// a held payout) and to the admin reviewing it.
export function ComplaintList({
  complaints,
  openCount,
  emptyLabel = "No complaints on this event.",
  hideHeader = false,
}: ComplaintListProps) {
  const rows = complaints ?? [];
  return (
    <div>
      {!hideHeader && (
        <SectionLabel>
          Buyer complaints
          {openCount !== undefined ? ` · ${openCount} open` : ""}
        </SectionLabel>
      )}
      {rows.length === 0 ? (
        <p className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[#9AA6BC]">
          <MessageSquare className="h-3.5 w-3.5" />
          {emptyLabel}
        </p>
      ) : (
        <div className="space-y-2">
          {rows.map((c) => (
            <div
              key={c.id}
              className={`rounded-lg border border-[#E4EAF4] border-l-[3px] bg-white px-3 py-2.5 ${
                c.status === "open"
                  ? "border-l-[#FFD43B]"
                  : c.status === "upheld"
                    ? "border-l-[#2450D9]"
                    : "border-l-[#EDF1F7]"
              }`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="text-[12px] font-extrabold text-[#16224A]">
                  {COMPLAINT_REASON_LABEL[c.reason] ?? c.reason}
                </p>
                <span className={`badge ${complaintBadgeClass(c.status)}`}>
                  {COMPLAINT_STATUS_LABEL[c.status] ?? c.status}
                </span>
              </div>
              {c.description ? (
                <p className="mt-1 text-[11.5px] font-semibold leading-relaxed text-[#6E7B96]">
                  {c.description}
                </p>
              ) : null}
              <p className="mt-1.5 text-[10px] font-bold uppercase tracking-[0.06em] text-[#9AA6BC]">
                <LocalTime iso={c.created_at} format="short" />
                {c.resolved_at ? (
                  <>
                    {" "}· Resolved <LocalTime iso={c.resolved_at} format="short" />
                  </>
                ) : null}
              </p>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
