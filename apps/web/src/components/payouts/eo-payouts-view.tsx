"use client";

import { useState } from "react";
import Link from "next/link";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Building2,
  Check,
  Clock,
  Loader2,
  Minus,
  Wallet,
} from "lucide-react";
import { api } from "@/lib/api-client";
import { fmtIDR } from "@/lib/format";
import { toast } from "@/components/ui/toast";
import { PayoutAccountDialog } from "@/components/ui/payout-account-dialog";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { LocalTime } from "@/components/ui/local-time";
import { EoPayoutPanel } from "@/components/payouts/eo-payout-panel";
import type {
  EventItem,
  OrganizerEventListResponse,
  OrganizerSummary,
  PayoutAccount,
  PayoutRequestResponse,
} from "@/types";

export function EoPayoutsView() {
  const queryClient = useQueryClient();
  const [accountDialogOpen, setAccountDialogOpen] = useState(false);
  const [payoutTarget, setPayoutTarget] = useState<EventItem | null>(null);
  const [historyFor, setHistoryFor] = useState<string | null>(null);
  const [nowMs] = useState(() => Date.now());

  const eventsQuery = useInfiniteQuery({
    queryKey: ["myEvents", "payouts"],
    queryFn: ({ pageParam }) =>
      api.get<OrganizerEventListResponse>("/api/events/mine", {
        limit: 50,
        cursor: pageParam,
      }),
    initialPageParam: "",
    getNextPageParam: (last) => last.next_cursor || undefined,
  });

  const payoutAccountQuery = useQuery({
    queryKey: ["payoutAccount"],
    queryFn: () => api.get<PayoutAccount>("/api/payout-account"),
    retry: false,
  });
  const payoutAccount = payoutAccountQuery.data;

  const saveAccountMutation = useMutation({
    mutationFn: (values: {
      bank_code: string;
      bank_account_number: string;
      bank_account_holder_name: string;
    }) => api.put<PayoutAccount>("/api/payout-account", values),
    onSuccess: () => {
      toast.success("Payout account saved");
      queryClient.invalidateQueries({ queryKey: ["payoutAccount"] });
      setAccountDialogOpen(false);
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const requestPayoutMutation = useMutation({
    mutationFn: (eventID: string) =>
      api.post<PayoutRequestResponse>(`/api/events/${eventID}/payout`),
    onSuccess: (data) => {
      if (data.status === "needs_proof") {
        toast.info("Payout needs more proof. Upload it in the payout panel below.");
        setHistoryFor(data.event_id);
      } else {
        toast.success("Payout requested — we are preparing the transfer");
      }
      queryClient.invalidateQueries({ queryKey: ["myEvents"] });
      setPayoutTarget(null);
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const pages = eventsQuery.data?.pages || [];
  const allEvents = pages.flatMap((p) => p.events);
  const summary: OrganizerSummary | undefined = pages[0]?.summary;

  const availableToCollect = summary?.available_to_collect || 0;
  const totalConfirmed = summary?.confirmed_total || 0;
  const totalPaidOut = summary?.paid_out_total || 0;
  const collectableEvents = summary?.collectable_events || 0;

  // Show events that have ended or already have a payout state.
  const payoutEvents = allEvents.filter((e) => {
    const ended = new Date(e.end_at).getTime() < nowMs;
    const hasState = e.payout_status && e.payout_status !== "none";
    return ended || hasState;
  });

  const collectableOf = (e: EventItem) =>
    Math.max(0, (e.confirmed_revenue_rupiah || 0) - (e.payout_amount_rupiah || 0));

  return (
    <>
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
            Payouts
          </p>
          <p className="text-[#6E7B96] text-sm">
            Track earnings, manage your bank account, and submit proof when requested.
          </p>
        </div>
        <button
          onClick={() => setAccountDialogOpen(true)}
          className="flex items-center gap-1.5 text-xs font-extrabold px-3.5 py-2 rounded-xl border border-[#C9D4E8] text-[#2450D9] bg-white hover:bg-[#F0F5FF] transition-colors"
        >
          <Building2 className="w-3.5 h-3.5" />
          {payoutAccount ? "Edit bank account" : "Set up bank account"}
        </button>
      </div>

      {/* Bank + Summary Card */}
      <section className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white mb-7">
        <div className="flex flex-wrap items-center justify-between gap-4 px-5 py-4 bg-[#F6F9FC] border-b border-[#E4EAF4]">
          <p className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
            Payout Summary
          </p>
          <div className="flex items-center gap-2 text-xs font-bold text-[#3D4A66]">
            <span className="flex items-center justify-center px-2 py-1 rounded-md bg-white border border-[#E4EAF4] text-[10px] font-extrabold text-[#2450D9]">
              {payoutAccount?.bank_code || "—"}
            </span>
            {payoutAccount
              ? `${payoutAccount.bank_account_holder_name} · ····${payoutAccount.bank_account_number.slice(-4)}`
              : "No payout account yet"}
          </div>
        </div>

        <div className="grid sm:grid-cols-2">
          <div className="px-5 py-4 sm:border-r border-[#E4EAF4]">
            <p className="text-[10.5px] font-extrabold uppercase tracking-[0.1em] text-[#9AA6BC] mb-1.5">
              Available to collect
            </p>
            <p className="font-[family-name:var(--font-display)] text-2xl text-[#2450D9] leading-none">
              {fmtIDR(availableToCollect)}
            </p>
            <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-1.5">
              {collectableEvents > 0
                ? `${collectableEvents} event${collectableEvents === 1 ? "" : "s"} ready to collect`
                : "Nothing waiting right now"}
            </p>
          </div>
          <div className="px-5 py-4">
            <p className="text-[10.5px] font-extrabold uppercase tracking-[0.1em] text-[#9AA6BC] mb-1.5">
              Paid out lifetime
            </p>
            <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] leading-none">
              {fmtIDR(totalPaidOut)}
            </p>
            <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-1.5">
              From {fmtIDR(totalConfirmed)} confirmed
            </p>
          </div>
        </div>
      </section>

      {historyFor && (
        <div className="mb-6">
          <EoPayoutPanel
            eventID={historyFor}
            onClose={() => setHistoryFor(null)}
          />
        </div>
      )}

      {eventsQuery.isLoading ? (
        <div className="card text-center py-10">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-[#6E7B96] text-sm">Loading payouts…</p>
        </div>
      ) : payoutEvents.length === 0 ? (
        <div className="card text-center py-12">
          <Wallet className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
          <p className="text-[#6E7B96] text-sm mb-2">No ended events or payout requests yet.</p>
          <Link href="/dashboard/events" className="text-[#2450D9] text-sm font-bold hover:underline">
            View My Events &rarr;
          </Link>
        </div>
      ) : (
        <div className="rounded-xl border border-[#E4EAF4] bg-white overflow-hidden">
          <div className="grid grid-cols-[1fr_132px_190px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Event</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Confirmed</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Payout Action</span>
          </div>

          {payoutEvents.map((e) => {
            const collectable = collectableOf(e);
            const ps = e.payout_status || "none";
            return (
              <div
                key={e.id}
                className="grid grid-cols-[1fr_132px_190px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0 hover:bg-[#FCFDFF]"
              >
                <div className="min-w-0">
                  <Link
                    href={`/events/${e.id}`}
                    className="text-sm font-extrabold text-[#16224A] hover:text-[#2450D9] truncate block"
                  >
                    {e.title}
                  </Link>
                  <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-0.5 truncate">
                    Ended <LocalTime iso={e.end_at} format="short" />
                  </p>
                </div>

                <div className="text-right">
                  <p className="text-[13px] font-extrabold tabular-nums text-[#16224A]">
                    {fmtIDR(e.confirmed_revenue_rupiah || 0)}
                  </p>
                  <p className="text-[10px] font-bold text-[#9AA6BC] tabular-nums">
                    Paid {fmtIDR(e.payout_amount_rupiah || 0)}
                  </p>
                </div>

                <div className="flex items-center justify-end gap-2">
                  {ps === "needs_proof" ? (
                    <button
                      onClick={() => setHistoryFor(e.id)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#FFF4CC] text-[#8A6400] text-[11.5px] font-extrabold hover:bg-[#FFEFB0] transition-colors"
                    >
                      <AlertTriangle className="w-3.5 h-3.5" />
                      Upload proof
                    </button>
                  ) : ps === "under_review" ? (
                    <button
                      onClick={() => setHistoryFor(e.id)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#E7EEFF] text-[#2450D9] text-[11.5px] font-extrabold"
                    >
                      <Clock className="w-3.5 h-3.5" />
                      Under review
                    </button>
                  ) : ps === "pending" ? (
                    <button
                      onClick={() => setHistoryFor(e.id)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#FFF4CC] text-[#8A6400] text-[11.5px] font-extrabold"
                    >
                      <Clock className="w-3.5 h-3.5" />
                      Pending
                    </button>
                  ) : ps === "rejected" ? (
                    <button
                      onClick={() => setHistoryFor(e.id)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#EDF1F7] text-[#5F6B7E] text-[11.5px] font-extrabold"
                    >
                      <Minus className="w-3.5 h-3.5" />
                      Rejected
                    </button>
                  ) : e.status === "cancelled" ? (
                    <span className="text-xs font-bold text-[#9AA6BC]">Cancelled</span>
                  ) : collectable > 0 ? (
                    <button
                      onClick={() => setPayoutTarget(e)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#2450D9] text-white text-[11.5px] font-extrabold hover:bg-[#1D3FAE] transition-colors"
                    >
                      <Wallet className="w-3.5 h-3.5" />
                      Collect
                    </button>
                  ) : (ps === "paid_out") ? (
                    <button
                      onClick={() => setHistoryFor(e.id)}
                      className="flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[#E4F5EA] text-[#1D7A45] text-[11.5px] font-extrabold"
                    >
                      <Check className="w-3.5 h-3.5" />
                      History
                    </button>
                  ) : (
                    <span className="text-xs font-bold text-[#9AA6BC]">No sales</span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {accountDialogOpen && (
        <PayoutAccountDialog
          account={payoutAccount}
          loading={saveAccountMutation.isPending}
          onSubmit={(values) => saveAccountMutation.mutate(values)}
          onClose={() => setAccountDialogOpen(false)}
        />
      )}

      {payoutTarget && (
        <ConfirmDialog
          open
          title="Request Payout"
          message={`Send the completed, non-refunded earnings from "${payoutTarget.title}" to ${
            payoutAccount
              ? `${payoutAccount.bank_code} ••••${payoutAccount.bank_account_number.slice(-4)}`
              : "your saved payout account"
          }?`}
          confirmLabel="Request Payout"
          variant="success"
          loading={requestPayoutMutation.isPending}
          onConfirm={() => requestPayoutMutation.mutate(payoutTarget.id)}
          onClose={() => setPayoutTarget(null)}
        />
      )}
    </>
  );
}
