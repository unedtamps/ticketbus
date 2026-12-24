"use client";

import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  Loader2,
  RefreshCw,
  ShieldAlert,
  FileQuestion,
  X,
} from "lucide-react";
import { adminApi } from "@/lib/admin-api";
import { fmtIDR } from "@/lib/format";
import { LocalTime } from "@/components/ui/local-time";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { toast } from "@/components/ui/toast";
import { ComplaintList } from "@/components/payouts/complaint-list";
import { EvidenceHistory } from "@/components/payouts/evidence-history";
import {
  HoldWindowNote,
  PayoutStatusBadge,
  ReviewNote,
  ReviewReasonBadges,
  SectionLabel,
} from "@/components/payouts/payout-bits";

type Verdict = "approve" | "proof" | "reject";

// Sliding review panel for one payout: complaints, the organizer's proof
// rounds and the three verdicts an admin can hand down while it is
// under_review, plus Retry for a failed gateway attempt.
export function AdminPayoutDrawer({
  eventID,
  eventTitle,
  onClose,
}: {
  eventID: string;
  eventTitle?: string;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [verdict, setVerdict] = useState<Verdict | null>(null);

  const detailQuery = useQuery({
    queryKey: ["adminPayoutDetail", eventID],
    queryFn: () => adminApi.getPayoutDetail(eventID),
  });
  const payout = detailQuery.data;

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // A verdict dialog is on top: let it close first.
      if (e.key === "Escape" && !verdict) onClose();
    };
    document.addEventListener("keydown", onKey);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = previousOverflow;
    };
  }, [onClose, verdict]);

  function refresh() {
    queryClient.invalidateQueries({ queryKey: ["adminPayouts"] });
    queryClient.invalidateQueries({ queryKey: ["adminPayoutDetail", eventID] });
  }

  const approveMutation = useMutation({
    mutationFn: () => adminApi.approvePayout(eventID),
    onSuccess: () => {
      toast.success("Payout approved and queued for transfer.");
      setVerdict(null);
      refresh();
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const requestProofMutation = useMutation({
    mutationFn: (note: string) => adminApi.requestPayoutProof(eventID, note),
    onSuccess: () => {
      toast.success("Proof requested from the organizer.");
      setVerdict(null);
      refresh();
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const rejectMutation = useMutation({
    mutationFn: (reason: string) => adminApi.rejectPayout(eventID, reason),
    onSuccess: () => {
      toast.success("Payout rejected. Buyer refunds are queued.");
      setVerdict(null);
      refresh();
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const retryMutation = useMutation({
    mutationFn: () => adminApi.retryPayout(eventID),
    onSuccess: () => {
      toast.success("Payout dikembalikan ke antrean");
      refresh();
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const latestAttempt = payout?.attempts_list?.length
    ? [...payout.attempts_list].sort((a, b) => a.attempt - b.attempt)[payout.attempts_list.length - 1]
    : undefined;

  // amount_rupiah only counts money already transferred, so an attempt that is
  // still in flight reads as Rp 0. Fall back to what is still collectable.
  const displayAmount = payout
    ? payout.amount_rupiah > 0
      ? payout.amount_rupiah
      : (payout.collectable_rupiah ?? 0)
    : 0;
  // The status check already narrows paid_out out of the false branch.
  const amountLabel =
    payout?.status === "paid_out"
      ? "Paid out"
      : displayAmount > 0 && payout?.amount_rupiah === 0
        ? "Requested"
        : "Amount";

  return (
    <div className="fixed inset-0 z-50" role="dialog" aria-modal="true" aria-label="Payout review">
      <div
        className="absolute inset-0 bg-[#16224A]/40 backdrop-blur-sm"
        onClick={onClose}
      />
      <aside className="absolute inset-y-0 right-0 flex w-full max-w-[560px] flex-col bg-white shadow-2xl">
        <header className="flex items-start justify-between gap-3 border-b border-[#E4EAF4] px-5 py-4">
          <div className="min-w-0">
            <p className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Payout review
            </p>
            <p className="mt-0.5 truncate font-[family-name:var(--font-display)] text-lg text-[#16224A]">
              {eventTitle || `Event ${eventID.slice(0, 8)}`}
            </p>
            {payout && (
              <div className="mt-1.5 flex flex-wrap items-center gap-2">
                <PayoutStatusBadge status={payout.status} />
                <ReviewReasonBadges reasons={payout.review_reasons} />
              </div>
            )}
          </div>
          <button
            onClick={onClose}
            aria-label="Close review"
            className="flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-lg border border-[#E4EAF4] text-[#9AA6BC] transition-colors hover:border-[#C9D4E8] hover:text-[#16224A]"
          >
            <X className="h-4 w-4" />
          </button>
        </header>

        <div className="flex-1 space-y-4 overflow-y-auto px-5 py-4">
          {detailQuery.isLoading && (
            <div className="flex items-center justify-center py-12 text-[#6E7B96]">
              <Loader2 className="h-5 w-5 animate-spin" />
            </div>
          )}

          {detailQuery.isError && (
            <div className="rounded-xl bg-[#F6F9FC] px-4 py-6 text-center">
              <p className="text-sm font-semibold text-[#B3362A]">Could not load this payout.</p>
              <button
                onClick={() => detailQuery.refetch()}
                className="mt-2 text-sm font-bold text-[#2450D9] hover:underline"
              >
                Try again
              </button>
            </div>
          )}

          {payout && (
            <>
              <div className="grid grid-cols-3 gap-2">
                <div className="rounded-xl bg-[#F6F9FC] px-3 py-2.5">
                  <p className="text-[9px] font-extrabold uppercase tracking-[0.08em] text-[#9AA6BC]">
                    {amountLabel}
                  </p>
                  <p className="mt-0.5 text-[13px] font-extrabold tabular-nums text-[#16224A]">
                    {fmtIDR(displayAmount)}
                  </p>
                </div>
                <div className="rounded-xl bg-[#F6F9FC] px-3 py-2.5">
                  <p className="text-[9px] font-extrabold uppercase tracking-[0.08em] text-[#9AA6BC]">
                    Attempt
                  </p>
                  <p className="mt-0.5 text-[13px] font-extrabold tabular-nums text-[#16224A]">
                    {payout.attempts}
                  </p>
                </div>
                <div className="rounded-xl bg-[#F6F9FC] px-3 py-2.5">
                  <p className="text-[9px] font-extrabold uppercase tracking-[0.08em] text-[#9AA6BC]">
                    Requested
                  </p>
                  <p className="mt-0.5 text-[11.5px] font-bold text-[#16224A]">
                    {payout.requested_at ? (
                      <LocalTime iso={payout.requested_at} format="short" />
                    ) : (
                      "—"
                    )}
                  </p>
                </div>
              </div>

              {latestAttempt?.bank_code && (
                <p className="text-[11px] font-semibold text-[#6E7B96]">
                  Destination: {latestAttempt.bank_code} ····{latestAttempt.bank_account_number?.slice(-4)}{" "}
                  · {latestAttempt.bank_account_holder_name}
                </p>
              )}

              <HoldWindowNote payout={payout} />
              <ReviewNote note={payout.review_note} />

              <ComplaintList
                complaints={payout.complaints}
                openCount={payout.open_complaints_count}
              />

              <EvidenceHistory
                submissions={payout.evidence_submissions}
                emptyLabel="The organizer has not submitted proof yet."
              />

              {(payout.attempts_list?.length ?? 0) > 0 && (
                <div>
                  <SectionLabel>Attempt history</SectionLabel>
                  <div className="space-y-1.5">
                    {(payout.attempts_list ?? []).map((a) => (
                      <div
                        key={a.attempt}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[#E4EAF4] px-2.5 py-1.5 text-xs"
                      >
                        <span className="font-semibold text-[#3D4A66]">
                          #{a.attempt} · <LocalTime iso={a.requested_at} format="short" />
                        </span>
                        <span className="flex items-center gap-2">
                          <span className="font-bold tabular-nums text-[#16224A]">
                            {a.amount_rupiah === 0 &&
                            a.status !== "paid_out" &&
                            a.attempt === latestAttempt?.attempt &&
                            (payout.collectable_rupiah ?? 0) > 0
                              ? fmtIDR(payout.collectable_rupiah ?? 0)
                              : fmtIDR(a.amount_rupiah)}
                          </span>
                          <PayoutStatusBadge status={a.status} />
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {payout.failure_reason && (
                <p className="rounded-lg bg-[#F6F9FC] px-3 py-2 text-[11.5px] font-semibold text-[#B3362A]">
                  {payout.failure_reason}
                </p>
              )}

              {payout.status === "under_review" && (
                <div className="rounded-xl border border-[#2450D9]/25 bg-[#F0F5FF] p-3">
                  <SectionLabel>Verdict</SectionLabel>
                  <button
                    onClick={() => setVerdict("approve")}
                    className="btn-accent w-full justify-center text-xs"
                  >
                    <Check className="h-3.5 w-3.5" />
                    Approve payout
                  </button>
                  <div className="mt-2 grid grid-cols-2 gap-2">
                    <button
                      onClick={() => setVerdict("proof")}
                      className="btn-outline justify-center text-xs"
                    >
                      <FileQuestion className="h-3.5 w-3.5" />
                      Request proof
                    </button>
                    <button
                      onClick={() => setVerdict("reject")}
                      className="btn-danger justify-center text-xs"
                    >
                      <ShieldAlert className="h-3.5 w-3.5" />
                      Reject fraud
                    </button>
                  </div>
                  <p className="mt-2 text-[10.5px] font-semibold leading-relaxed text-[#6E7B96]">
                    Rejecting refunds every buyer and closes this payout. Requesting proof
                    pauses the payout until the organizer answers.
                  </p>
                </div>
              )}

              {payout.status === "failed" && (
                <button
                  onClick={() => retryMutation.mutate()}
                  disabled={retryMutation.isPending}
                  className="btn-outline w-full justify-center text-xs disabled:cursor-not-allowed disabled:opacity-40"
                >
                  {retryMutation.isPending ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <RefreshCw className="h-3.5 w-3.5" />
                  )}
                  Retry gateway payout
                </button>
              )}
            </>
          )}
        </div>
      </aside>

      {verdict === "approve" && (
        <ConfirmDialog
          open
          title="Approve Payout"
          message={`Release ${payout ? fmtIDR(displayAmount) : "this payout"} to the organizer's saved account?`}
          confirmLabel="Yes, approve"
          variant="success"
          loading={approveMutation.isPending}
          onConfirm={() => approveMutation.mutate()}
          onClose={() => setVerdict(null)}
        />
      )}

      {verdict === "proof" && (
        <ConfirmDialog
          open
          title="Request More Proof"
          message="The organizer is asked for a clarification and 1–5 images. The payout stays on hold until they answer."
          confirmLabel="Request proof"
          variant="warning"
          requireReason
          reasonLabel="What is missing?"
          reasonPlaceholder="e.g. Attach the venue permit and the refund receipts…"
          loading={requestProofMutation.isPending}
          onConfirm={(note) => requestProofMutation.mutate(note || "")}
          onClose={() => setVerdict(null)}
        />
      )}

      {verdict === "reject" && (
        <ConfirmDialog
          open
          title="Reject as Fraud & Refund Buyers"
          message="This rejects the payout, refunds every buyer and closes the event's payout. It cannot be undone."
          confirmLabel="Reject & refund"
          variant="danger"
          requireReason
          reasonLabel="Fraud reason"
          reasonPlaceholder="e.g. Event never took place and the organizer submitted forged proof…"
          loading={rejectMutation.isPending}
          onConfirm={(reason) => rejectMutation.mutate(reason || "")}
          onClose={() => setVerdict(null)}
        />
      )}
    </div>
  );
}
