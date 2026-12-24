"use client";

import { useState } from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  ChevronRight,
  FileImage,
  Loader2,
  MessageSquare,
  Wallet,
} from "lucide-react";
import { adminApi, type AdminPayout } from "@/lib/admin-api";
import { useAuth } from "@/lib/auth-context";
import { toast } from "@/components/ui/toast";
import { fmtIDR } from "@/lib/format";
import { channelLabel, maskedAccount } from "@/lib/refund";
import {
  ACTIONABLE_PAYOUT_STATUSES,
  PAYOUT_STATUS_LABEL,
  payoutBadgeClass,
  payoutRowAccent,
} from "@/lib/payout";
import { ReviewReasonBadges } from "@/components/payouts/payout-bits";
import { AdminPayoutDrawer } from "@/components/payouts/admin-payout-drawer";
import type { PayoutStatus } from "@/types";

const FILTERS: { key: PayoutStatus | ""; label: string }[] = [
  { key: "", label: "All" },
  { key: "under_review", label: PAYOUT_STATUS_LABEL.under_review },
  { key: "needs_proof", label: PAYOUT_STATUS_LABEL.needs_proof },
  { key: "pending", label: PAYOUT_STATUS_LABEL.pending },
  { key: "failed", label: PAYOUT_STATUS_LABEL.failed },
  { key: "paid_out", label: PAYOUT_STATUS_LABEL.paid_out },
  { key: "rejected", label: PAYOUT_STATUS_LABEL.rejected },
];

// amount_rupiah only counts money already transferred. An attempt still in
// flight (pending / needs_proof / under_review) carries 0 there, so fall back to
// the amount a retry would actually send instead of showing Rp 0.
function payoutDisplayAmount(p: AdminPayout): number {
  return p.amount_rupiah > 0 ? p.amount_rupiah : (p.collectable_rupiah ?? 0);
}

function QueueMeta({ p }: { p: AdminPayout }) {
  return (
    <div className="mt-1 flex flex-wrap items-center gap-1.5">
      <ReviewReasonBadges reasons={p.review_reasons} />
      {(p.open_complaints_count ?? 0) > 0 && (
        <span className="inline-flex items-center gap-1 rounded-md bg-[#FFF4CC] px-1.5 py-1 text-[9.5px] font-extrabold uppercase tracking-[0.06em] text-[#8A6400]">
          <MessageSquare className="h-3 w-3" />
          {p.open_complaints_count} complaint{(p.open_complaints_count ?? 0) === 1 ? "" : "s"}
        </span>
      )}
      {(p.evidence_count ?? 0) > 0 && (
        <span className="inline-flex items-center gap-1 rounded-md bg-[#E7EEFF] px-1.5 py-1 text-[9.5px] font-extrabold uppercase tracking-[0.06em] text-[#2450D9]">
          <FileImage className="h-3 w-3" />
          {p.evidence_count} proof
        </span>
      )}
    </div>
  );
}

function RetryButton({
  p,
  onRetry,
  pending,
}: {
  p: AdminPayout;
  onRetry: (eventID: string) => void;
  pending: boolean;
}) {
  const nothingToPay = !(p.collectable_rupiah > 0);
  const canRetry = p.status === "failed" && !nothingToPay;
  return (
    <button
      onClick={() => onRetry(p.event_id)}
      disabled={!canRetry || pending}
      title={
        p.status === "paid_out"
          ? "Payout sudah dibayar"
          : nothingToPay
            ? "Tidak ada dana untuk dicairkan"
            : p.status === "pending"
              ? "Payout masih diproses"
              : "Buat attempt payout baru"
      }
      className={`text-xs px-3 py-1.5 disabled:cursor-not-allowed ${
        canRetry ? "btn-accent disabled:opacity-40" : "btn-outline opacity-40"
      }`}
    >
      Retry
    </button>
  );
}

// Compact review list for the admin dashboard. Pulls the whole queue once and
// keeps only the rows a human still has to act on.
export function AdminPayoutReviewCard() {
  const { user } = useAuth();
  const [reviewing, setReviewing] = useState<AdminPayout | null>(null);

  const payoutsQuery = useQuery({
    queryKey: ["adminPayouts", "compact"],
    queryFn: () => adminApi.listPayouts("", 50),
    enabled: !!user,
  });

  const actionable = (payoutsQuery.data ?? []).filter((p) =>
    ACTIONABLE_PAYOUT_STATUSES.includes(p.status),
  );
  const openComplaints = actionable.reduce((n, p) => n + (p.open_complaints_count ?? 0), 0);

  return (
    <div className="mt-10 rounded-xl border border-[#E4EAF4] bg-white overflow-hidden">
      <div className="flex items-center justify-between gap-3 border-b border-[#E4EAF4] bg-[#F6F9FC] px-4 py-3">
        <div>
          <p className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
            Payout review
          </p>
          <p className="text-[11px] font-semibold text-[#6E7B96]">
            {actionable.length} awaiting action
            {openComplaints > 0 ? ` · ${openComplaints} open complaint${openComplaints === 1 ? "" : "s"}` : ""}
          </p>
        </div>
        <Link
          href="/dashboard/payouts"
          className="inline-flex items-center gap-1 text-[11.5px] font-extrabold text-[#2450D9] hover:underline"
        >
          Open queue <ArrowRight className="h-3.5 w-3.5" />
        </Link>
      </div>

      {payoutsQuery.isLoading ? (
        <p className="flex items-center gap-1.5 px-4 py-4 text-xs font-semibold text-[#6E7B96]">
          <Loader2 className="h-3.5 w-3.5 animate-spin" /> Loading payouts…
        </p>
      ) : actionable.length === 0 ? (
        <p className="px-4 py-4 text-xs font-semibold text-[#9AA6BC]">
          Nothing waiting for review. Payouts clear automatically when the hold
          window passes.
        </p>
      ) : (
        actionable.slice(0, 5).map((p) => (
          <button
            key={p.event_id}
            onClick={() => setReviewing(p)}
            className={`flex w-full items-center gap-3 border-b border-[#E4EAF4] border-l-[3px] px-4 py-2.5 text-left transition-colors last:border-b-0 hover:bg-[#FCFDFF] ${payoutRowAccent(p.status)}`}
          >
            <div className="min-w-0 flex-1">
              <p className="truncate text-[12.5px] font-extrabold text-[#16224A]">
                {p.event_title || p.event_id.slice(0, 8)}
              </p>
              <p className="truncate text-[10.5px] font-semibold text-[#6E7B96]">
                {fmtIDR(payoutDisplayAmount(p))} · attempt {p.attempt}
                {p.open_complaints_count ? ` · ${p.open_complaints_count} complaint${p.open_complaints_count === 1 ? "" : "s"}` : ""}
              </p>
            </div>
            <span className={`badge ${payoutBadgeClass(p.status)}`}>
              {PAYOUT_STATUS_LABEL[p.status]}
            </span>
            <ChevronRight className="h-3.5 w-3.5 flex-shrink-0 text-[#9AA6BC]" />
          </button>
        ))
      )}

      {reviewing && (
        <AdminPayoutDrawer
          eventID={reviewing.event_id}
          eventTitle={reviewing.event_title}
          onClose={() => setReviewing(null)}
        />
      )}
    </div>
  );
}

// Full admin payout queue with status filters, review actions and retry.
export function AdminPayoutQueue() {
  const { user } = useAuth();
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<PayoutStatus | "">("");
  const [reviewing, setReviewing] = useState<AdminPayout | null>(null);

  const payoutsQuery = useQuery({
    queryKey: ["adminPayouts", status],
    queryFn: () => adminApi.listPayouts(status),
    enabled: !!user,
  });
  const payouts = payoutsQuery.data ?? [];

  const retryMutation = useMutation({
    mutationFn: (eventID: string) => adminApi.retryPayout(eventID),
    onSuccess: () => {
      toast.success("Payout dikembalikan ke antrean");
      queryClient.invalidateQueries({ queryKey: ["adminPayouts"] });
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const underReview = payouts.filter((p) => p.status === "under_review").length;
  const needsProof = payouts.filter((p) => p.status === "needs_proof").length;
  const openComplaints = payouts.reduce((n, p) => n + (p.open_complaints_count ?? 0), 0);
  const paidOutTotal = payouts
    .filter((p) => p.status === "paid_out")
    .reduce((sum, p) => sum + p.amount_rupiah, 0);

  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4 mb-7">
        <div className="card p-4">
          <p className="text-2xl font-extrabold text-[#16224A] tabular-nums">{payouts.length}</p>
          <p className="text-xs font-semibold text-[#6E7B96]">In this queue</p>
        </div>
        <div className="card p-4">
          <p className="text-2xl font-extrabold text-[#2450D9] tabular-nums">{underReview}</p>
          <p className="text-xs font-semibold text-[#6E7B96]">Awaiting verdict</p>
        </div>
        <div className="card p-4">
          <p className="text-2xl font-extrabold text-[#8A6400] tabular-nums">{needsProof}</p>
          <p className="text-xs font-semibold text-[#6E7B96]">Needs proof</p>
        </div>
        <div className="card p-4">
          <p className="text-2xl font-extrabold text-[#16224A] tabular-nums">{openComplaints}</p>
          <p className="text-xs font-semibold text-[#6E7B96]">
            Open complaints · {fmtIDR(paidOutTotal)} paid
          </p>
        </div>
      </div>

      <div className="flex gap-2 mb-5 overflow-x-auto pb-2">
        {FILTERS.map((f) => (
          <button
            key={f.key || "all"}
            onClick={() => setStatus(f.key)}
            className={`whitespace-nowrap rounded-full px-4 py-1.5 text-sm font-bold transition-colors duration-150 ${
              status === f.key
                ? "bg-[#2450D9] text-white"
                : "text-[#3D4A66] hover:bg-[#F6F9FC]"
            }`}
          >
            {f.label}
          </button>
        ))}
      </div>

      {payoutsQuery.isLoading && (
        <div className="card text-center py-10">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-[#6E7B96] text-sm">Memuat payout...</p>
        </div>
      )}

      {payoutsQuery.isError && (
        <div className="card text-center py-10">
          <p className="text-[#E05B4A] text-sm font-semibold">Gagal memuat payout</p>
          <button
            onClick={() => payoutsQuery.refetch()}
            className="mt-2 text-[#2450D9] text-sm font-bold hover:underline"
          >
            Coba lagi
          </button>
        </div>
      )}

      {!payoutsQuery.isLoading && !payoutsQuery.isError && payouts.length === 0 && (
        <div className="card text-center py-12">
          <Wallet className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
          <p className="text-[#6E7B96] text-sm">Tidak ada payout pada filter ini</p>
        </div>
      )}

      {!payoutsQuery.isLoading && !payoutsQuery.isError && payouts.length > 0 && (
        <div className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white">
          <div className="grid grid-cols-[1fr_120px_150px_170px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Event / Tujuan
            </span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">
              Nominal
            </span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Status
            </span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">
              Aksi
            </span>
          </div>

          {payouts.map((p) => (
            <div
              key={`${p.event_id}-${p.attempt}`}
              className={`grid grid-cols-[1fr_120px_150px_170px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0 border-l-[3px] ${payoutRowAccent(p.status)}`}
            >
              <div className="min-w-0">
                <p className="truncate text-[13px] font-bold text-[#16224A]">
                  {p.event_title || p.event_id.slice(0, 8)}
                </p>
                <p className="truncate text-[11.5px] font-semibold text-[#6E7B96]">
                  {channelLabel(p.bank_code)} {maskedAccount(p.bank_account_number)} · attempt{" "}
                  {p.attempt}
                </p>
                <QueueMeta p={p} />
                {p.failure_reason && (
                  <p className="mt-0.5 text-[10.5px] font-semibold text-[#B3362A]">
                    {p.failure_reason}
                  </p>
                )}
              </div>

              <p className="text-right text-[13px] font-extrabold tabular-nums text-[#16224A]">
                {fmtIDR(payoutDisplayAmount(p))}
              </p>

              <span className={`badge ${payoutBadgeClass(p.status)}`}>
                {PAYOUT_STATUS_LABEL[p.status]}
              </span>

              <div className="flex justify-end gap-2">
                <button
                  onClick={() => setReviewing(p)}
                  className="btn-outline text-xs px-3 py-1.5"
                >
                  Review
                </button>
                {p.status === "failed" && (
                  <RetryButton
                    p={p}
                    onRetry={(id) => retryMutation.mutate(id)}
                    pending={retryMutation.isPending}
                  />
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      {reviewing && (
        <AdminPayoutDrawer
          eventID={reviewing.event_id}
          eventTitle={reviewing.event_title}
          onClose={() => setReviewing(null)}
        />
      )}
    </>
  );
}
