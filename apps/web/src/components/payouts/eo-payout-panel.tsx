"use client";

import { useQuery } from "@tanstack/react-query";
import { Loader2, Wallet, X } from "lucide-react";
import { api } from "@/lib/api-client";
import { fmtIDR } from "@/lib/format";
import { LocalTime } from "@/components/ui/local-time";
import { ComplaintList } from "@/components/payouts/complaint-list";
import { EvidenceHistory } from "@/components/payouts/evidence-history";
import {
  HoldWindowNote,
  PayoutStatusBadge,
  ReviewNote,
  ReviewReasonBadges,
  SectionLabel,
} from "@/components/payouts/payout-bits";
import { ProofUploadForm } from "@/components/payouts/proof-upload-form";
import { payoutBadgeClass } from "@/lib/payout";
import type { EventPayout } from "@/types";

// Organizer-facing payout detail for one event: hold window, review state,
// complaints, proof rounds and the attempt history. Self-contained so both the
// dashboard row menu and a post-request redirect can mount it by event id.
export function EoPayoutPanel({
  eventID,
  onClose,
}: {
  eventID: string;
  onClose: () => void;
}) {
  const payoutQuery = useQuery({
    queryKey: ["payoutHistory", eventID],
    queryFn: () => api.get<EventPayout>(`/api/events/${eventID}/payout`),
  });
  const payout = payoutQuery.data;

  return (
    <div className="card mb-3 space-y-3.5 p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2">
          <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-[#F0F5FF] text-[#2450D9]">
            <Wallet className="h-4 w-4" />
          </span>
          <div>
            <p className="text-sm font-extrabold text-[#16224A]">Payout</p>
            <p className="text-[11px] font-semibold text-[#6E7B96]">
              Event {eventID.slice(0, 8)}
            </p>
          </div>
        </div>
        <div className="flex items-center gap-2">
          {payout && <PayoutStatusBadge status={payout.status} />}
          <button
            onClick={onClose}
            aria-label="Close payout panel"
            className="flex h-7 w-7 items-center justify-center rounded-lg border border-[#E4EAF4] text-[#9AA6BC] transition-colors hover:border-[#C9D4E8] hover:text-[#16224A]"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {payoutQuery.isLoading && (
        <p className="flex items-center gap-1.5 text-xs font-semibold text-[#6E7B96]">
          <Loader2 className="h-3.5 w-3.5 animate-spin" /> Loading payout…
        </p>
      )}

      {payoutQuery.isError && (
        <div className="flex items-center justify-between gap-3 rounded-lg bg-[#F6F9FC] px-3 py-2">
          <p className="text-xs font-semibold text-[#B3362A]">Could not load this payout.</p>
          <button
            onClick={() => payoutQuery.refetch()}
            className="text-xs font-bold text-[#2450D9] hover:underline"
          >
            Try again
          </button>
        </div>
      )}

      {payout && (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs font-semibold text-[#6E7B96]">
              Total paid out:{" "}
              <span className="font-extrabold text-[#16224A]">{fmtIDR(payout.amount_rupiah)}</span>{" "}
              over {payout.attempts} attempt{payout.attempts === 1 ? "" : "s"}
            </p>
            <ReviewReasonBadges reasons={payout.review_reasons} />
          </div>

          <HoldWindowNote payout={payout} />
          <ReviewNote note={payout.review_note} />

          {payout.status === "needs_proof" && (
            <ProofUploadForm eventID={eventID} hint={payout.review_note} />
          )}

          <ComplaintList
            complaints={payout.complaints}
            openCount={payout.open_complaints_count}
          />

          {(payout.evidence_submissions?.length ?? 0) > 0 && (
            <EvidenceHistory submissions={payout.evidence_submissions} />
          )}

          {(payout.attempts_list?.length ?? 0) > 0 && (
            <div>
              <SectionLabel>Attempts</SectionLabel>
              <div className="space-y-1.5">
                {(payout.attempts_list ?? []).map((a) => (
                  <div
                    key={a.attempt}
                    className="flex flex-wrap items-center justify-between gap-2 text-xs"
                  >
                    <span className="font-semibold text-[#3D4A66]">
                      Attempt {a.attempt} · <LocalTime iso={a.requested_at} format="short" />
                    </span>
                    <span className="flex items-center gap-2">
                      <span className="font-bold text-[#16224A]">{fmtIDR(a.amount_rupiah)}</span>
                      <span className={`badge ${payoutBadgeClass(a.status)}`}>{a.status}</span>
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}

          {payout.failure_reason && (
            <p className="text-[11px] font-semibold text-[#B3362A]">{payout.failure_reason}</p>
          )}
        </>
      )}
    </div>
  );
}
