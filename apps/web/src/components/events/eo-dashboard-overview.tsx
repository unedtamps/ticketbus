"use client";

import { useState } from "react";
import Link from "next/link";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  BarChart3,
  Building2,
  Calendar,
  CalendarPlus,
  CheckCircle2,
  Loader2,
  Wallet,
} from "lucide-react";
import { api } from "@/lib/api-client";
import { fmtIDR } from "@/lib/format";
import { toast } from "@/components/ui/toast";
import { PayoutAccountDialog } from "@/components/ui/payout-account-dialog";
import { EVENT_CATEGORIES, getEventCategory } from "@/lib/event-categories";
import type { EventItem, OrganizerEventListResponse, OrganizerSummary, PayoutAccount } from "@/types";

const OVERVIEW_FETCH_LIMIT = 50;

function compactIDR(n: number): string {
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(1).replace(/\.0$/, "")}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(0)}k`;
  return String(n);
}

interface Segment {
  label: string;
  value: number;
  color: string;
}

function DonutChart({ segments, centerValue, centerLabel }: { segments: Segment[]; centerValue: string; centerLabel: string }) {
  const total = segments.reduce((sum, s) => sum + s.value, 0);
  const r = 46;
  const c = 2 * Math.PI * r;
  let offset = 0;

  return (
    <div className="flex flex-col sm:flex-row items-center gap-6">
      <div className="relative w-32 h-32 flex-shrink-0">
        <svg viewBox="0 0 120 120" className="w-full h-full -rotate-90" role="img" aria-label={centerLabel}>
          <circle cx="60" cy="60" r={r} fill="none" stroke="#EDF1F7" strokeWidth="14" />
          {total > 0 &&
            segments
              .filter((s) => s.value > 0)
              .map((seg) => {
                const len = (seg.value / total) * c;
                const dashOffset = -offset;
                offset += len;
                return (
                  <circle
                    key={seg.label}
                    cx="60"
                    cy="60"
                    r={r}
                    fill="none"
                    stroke={seg.color}
                    strokeWidth="14"
                    strokeDasharray={`${len} ${c - len}`}
                    strokeDashoffset={dashOffset}
                    strokeLinecap="butt"
                  />
                );
              })}
        </svg>
        <div className="absolute inset-0 flex flex-col items-center justify-center text-center pointer-events-none">
          <span className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] leading-none tabular-nums">
            {centerValue}
          </span>
          <span className="text-[10px] font-bold uppercase tracking-[0.08em] text-[#9AA6BC] mt-1">
            {centerLabel}
          </span>
        </div>
      </div>

      <div className="flex-1 w-full space-y-2.5">
        {segments.map((seg) => {
          const pct = total > 0 ? Math.round((seg.value / total) * 100) : 0;
          return (
            <div key={seg.label} className="space-y-1">
              <div className="flex items-center justify-between text-xs">
                <span className="flex items-center gap-2 font-bold text-[#3D4A66]">
                  <span className="w-2.5 h-2.5 rounded-full flex-shrink-0" style={{ backgroundColor: seg.color }} />
                  {seg.label}
                </span>
                <span className="font-extrabold text-[#16224A] tabular-nums">
                  {seg.value} <span className="text-[#9AA6BC] font-semibold">({pct}%)</span>
                </span>
              </div>
              <div className="h-1.5 rounded-full bg-[#F0F4FA] overflow-hidden">
                <div
                  className="h-full rounded-full transition-all duration-300"
                  style={{ width: `${pct}%`, backgroundColor: seg.color }}
                />
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function EoDashboardOverview({ userName }: { userName: string }) {
  const queryClient = useQueryClient();
  const [accountDialogOpen, setAccountDialogOpen] = useState(false);
  const [hoveredBar, setHoveredBar] = useState<string | null>(null);
  const [nowMs] = useState(() => Date.now());

  const eventsQuery = useInfiniteQuery({
    queryKey: ["myEvents", "overview"],
    queryFn: ({ pageParam }) =>
      api.get<OrganizerEventListResponse>("/api/events/mine", {
        limit: OVERVIEW_FETCH_LIMIT,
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

  const pages = eventsQuery.data?.pages || [];
  const allEvents: EventItem[] = pages.flatMap((p) => p.events);
  const summary: OrganizerSummary | undefined = pages[0]?.summary;

  const availableToCollect = summary?.available_to_collect || 0;
  const totalConfirmed = summary?.confirmed_total || 0;
  const totalPaidOut = summary?.paid_out_total || 0;
  const collectableEvents = summary?.collectable_events || 0;

  const activeCount = allEvents.filter(
    (e) => e.status === "published" && new Date(e.end_at).getTime() >= nowMs,
  ).length;
  const endedCount = allEvents.filter(
    (e) => e.status === "published" && new Date(e.end_at).getTime() < nowMs,
  ).length;
  const cancelledCount = allEvents.filter((e) => e.status === "cancelled").length;

  const statusSegments: Segment[] = [
    { label: "Live / Upcoming", value: activeCount, color: "#2E9E5B" },
    { label: "Ended", value: endedCount, color: "#2450D9" },
    { label: "Cancelled", value: cancelledCount, color: "#E05B4A" },
  ];

  const payoutSegments: Segment[] = [
    { label: "Paid out", value: allEvents.filter((e) => e.payout_status === "paid_out").length, color: "#2E9E5B" },
    { label: "Pending", value: allEvents.filter((e) => e.payout_status === "pending").length, color: "#2450D9" },
    {
      label: "Needs proof / review",
      value: allEvents.filter(
        (e) => e.payout_status === "needs_proof" || e.payout_status === "under_review",
      ).length,
      color: "#E8A600",
    },
    {
      label: "Failed / rejected",
      value: allEvents.filter(
        (e) => e.payout_status === "failed" || e.payout_status === "rejected",
      ).length,
      color: "#E05B4A",
    },
  ];

  // Top 6 events by confirmed revenue (or most recent when none have sales yet).
  const chartEvents = [...allEvents]
    .sort((a, b) => (b.confirmed_revenue_rupiah || 0) - (a.confirmed_revenue_rupiah || 0))
    .slice(0, 6);
  const maxRevenue = Math.max(
    1,
    ...chartEvents.map((e) => Math.max(e.confirmed_revenue_rupiah || 0, e.payout_amount_rupiah || 0)),
  );

  const settledPct = totalConfirmed > 0 ? Math.min(100, Math.round((totalPaidOut / totalConfirmed) * 100)) : 0;

  // Categories with at least one event, ordered by the canonical list so the
  // card stays stable as events are added.
  const categorySegments = EVENT_CATEGORIES.map((meta) => ({
    meta,
    count: allEvents.filter((e) => getEventCategory(e.category).value === meta.value).length,
  })).filter((seg) => seg.count > 0);
  const maxCategoryCount = Math.max(1, ...categorySegments.map((seg) => seg.count));

  return (
    <>
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
            Dashboard
          </p>
          <p className="text-[#6E7B96] text-sm flex items-center gap-2">
            {userName}
            <span className="badge badge-green">eo</span>
          </p>
        </div>

        <div className="flex items-center gap-2.5">
          <button
            onClick={() => setAccountDialogOpen(true)}
            className="flex items-center gap-1.5 text-xs font-bold px-3 py-2 rounded-xl border border-[#E4EAF4] bg-white text-[#3D4A66] hover:bg-[#F6F9FC] hover:border-[#C9D4E8] transition-colors"
          >
            <Building2 className="w-3.5 h-3.5" />
            {payoutAccount
              ? `${payoutAccount.bank_code} ····${payoutAccount.bank_account_number.slice(-4)}`
              : "Set up bank"}
          </button>
          <Link
            href="/dashboard/create"
            className="btn-accent inline-flex items-center gap-1.5 text-xs px-3.5 py-2"
          >
            <CalendarPlus className="w-3.5 h-3.5" />
            Create Event
          </Link>
        </div>
      </div>

      {/* 4 KPI Stat Cards */}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4 mb-6 fade-up">
        <div className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Available
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#E7EEFF] text-[#2450D9] flex items-center justify-center">
              <Wallet className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#2450D9] tabular-nums leading-none">
            {fmtIDR(availableToCollect)}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {collectableEvents > 0
              ? `${collectableEvents} event${collectableEvents === 1 ? "" : "s"} ready`
              : "Nothing waiting"}
          </p>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Total Earned
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#F0F5FF] text-[#16224A] flex items-center justify-center">
              <BarChart3 className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] tabular-nums leading-none">
            {fmtIDR(totalConfirmed)}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            Confirmed ticket revenue
          </p>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Paid Out
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#E4F5EA] text-[#1D7A45] flex items-center justify-center">
              <CheckCircle2 className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] tabular-nums leading-none">
            {fmtIDR(totalPaidOut)}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {settledPct}% of confirmed earnings
          </p>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Total Events
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#F6F9FC] text-[#3D4A66] flex items-center justify-center">
              <Calendar className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] tabular-nums leading-none">
            {eventsQuery.isLoading ? "—" : allEvents.length}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {activeCount} live &middot; {endedCount} ended
          </p>
        </div>
      </div>

      {/* Charts Grid */}
      {eventsQuery.isLoading ? (
        <div className="card text-center py-14 mb-6">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-sm text-[#6E7B96]">Loading analytics…</p>
        </div>
      ) : (
        <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr] mb-6">
          {/* Revenue vs Paid Out Bar Chart */}
          <section className="card p-5">
            <div className="flex items-start justify-between gap-4 mb-5">
              <div>
                <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
                  Revenue by Event
                </h2>
                <p className="text-xs font-semibold text-[#6E7B96] mt-0.5">
                  Confirmed earnings vs paid out (top {Math.min(6, chartEvents.length || 6)} events)
                </p>
              </div>
              <div className="flex items-center gap-3 text-[11px] font-bold text-[#6E7B96]">
                <span className="flex items-center gap-1.5">
                  <span className="w-2.5 h-2.5 rounded-sm bg-[#2450D9]" />
                  Earned
                </span>
                <span className="flex items-center gap-1.5">
                  <span className="w-2.5 h-2.5 rounded-sm bg-[#2E9E5B]" />
                  Paid out
                </span>
              </div>
            </div>

            {chartEvents.length === 0 ? (
              <div className="flex flex-col items-center justify-center py-12 text-center border border-dashed border-[#E4EAF4] rounded-xl">
                <BarChart3 className="w-7 h-7 text-[#C9D4E8] mb-2" />
                <p className="text-sm font-semibold text-[#6E7B96]">No event sales yet</p>
                <Link href="/dashboard/create" className="text-xs font-bold text-[#2450D9] hover:underline mt-1.5">
                  Create your first event &rarr;
                </Link>
              </div>
            ) : (
              <div className="space-y-4">
                {chartEvents.map((e) => {
                  const earned = e.confirmed_revenue_rupiah || 0;
                  const paid = e.payout_amount_rupiah || 0;
                  const earnedPct = earned > 0 ? Math.max(3, Math.round((earned / maxRevenue) * 100)) : 0;
                  const paidPct = paid > 0 ? Math.max(3, Math.round((paid / maxRevenue) * 100)) : 0;
                  const isHovered = hoveredBar === e.id;

                  return (
                    <div
                      key={e.id}
                      onMouseEnter={() => setHoveredBar(e.id)}
                      onMouseLeave={() => setHoveredBar(null)}
                      className={`rounded-xl px-2.5 py-2 -mx-2.5 transition-colors ${isHovered ? "bg-[#F6F9FC]" : ""}`}
                    >
                      <div className="flex items-center justify-between gap-3 mb-1.5">
                        <Link
                          href={`/events/${e.id}`}
                          className="text-xs font-extrabold text-[#16224A] hover:text-[#2450D9] truncate"
                        >
                          {e.title}
                        </Link>
                        <span className="text-[11px] font-bold text-[#6E7B96] tabular-nums whitespace-nowrap">
                          {isHovered ? `${fmtIDR(earned)} / ${fmtIDR(paid)}` : `Rp ${compactIDR(earned)}`}
                        </span>
                      </div>
                      <div className="space-y-1">
                        <div className="h-2.5 rounded-full bg-[#EDF1F7] overflow-hidden">
                          <div
                            className="h-full rounded-full bg-[#2450D9] transition-all duration-300"
                            style={{ width: `${earnedPct}%` }}
                          />
                        </div>
                        <div className="h-2 rounded-full bg-[#EDF1F7] overflow-hidden">
                          <div
                            className="h-full rounded-full bg-[#2E9E5B] transition-all duration-300"
                            style={{ width: `${paidPct}%` }}
                          />
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>

          {/* Event Status Donut Chart */}
          <section className="card p-5 flex flex-col justify-between gap-5">
            <div>
              <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
                Event Status
              </h2>
              <p className="text-xs font-semibold text-[#6E7B96] mt-0.5 mb-5">
                Distribution across your loaded events
              </p>
              <DonutChart
                segments={statusSegments}
                centerValue={String(allEvents.length)}
                centerLabel="Events"
              />
            </div>

            <div className="pt-4 border-t border-[#E4EAF4]">
              <div className="flex items-center justify-between text-xs mb-1.5">
                <span className="font-bold text-[#3D4A66]">Payout progress</span>
                <span className="font-extrabold text-[#16224A] tabular-nums">{settledPct}% settled</span>
              </div>
              <div className="h-2.5 rounded-full bg-[#EDF1F7] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[#2E9E5B] transition-all duration-300"
                  style={{ width: `${settledPct}%` }}
                />
              </div>
            </div>
          </section>
        </div>
      )}

      {/* Events by Category */}
      {!eventsQuery.isLoading && (
        <section className="card p-5 mb-6">
          <div className="flex items-start justify-between gap-4 mb-4">
            <div>
              <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
                Events by Category
              </h2>
              <p className="text-xs font-semibold text-[#6E7B96] mt-0.5">
                Distribution across your loaded events
              </p>
            </div>
            <span className="text-[11px] font-bold text-[#6E7B96] tabular-nums">
              {allEvents.length} event{allEvents.length === 1 ? "" : "s"}
            </span>
          </div>

          {categorySegments.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-8 text-center border border-dashed border-[#E4EAF4] rounded-xl">
              <BarChart3 className="w-7 h-7 text-[#C9D4E8] mb-2" />
              <p className="text-sm font-semibold text-[#6E7B96]">No events to break down yet</p>
            </div>
          ) : (
            <div className="grid gap-x-8 gap-y-3.5 sm:grid-cols-2">
              {categorySegments.map(({ meta, count }) => {
                const pct = Math.round((count / Math.max(1, allEvents.length)) * 100);
                return (
                  <div key={meta.value}>
                    <div className="flex items-center justify-between text-xs mb-1">
                      <span className="flex items-center gap-2 font-bold text-[#3D4A66]">
                        <span
                          className="w-2.5 h-2.5 rounded-full flex-shrink-0"
                          style={{ backgroundColor: meta.color }}
                        />
                        {meta.label}
                      </span>
                      <span className="font-extrabold text-[#16224A] tabular-nums">
                        {count}{" "}
                        <span className="text-[#9AA6BC] font-semibold">({pct}%)</span>
                      </span>
                    </div>
                    <div className="h-1.5 rounded-full bg-[#F0F4FA] overflow-hidden">
                      <div
                        className="h-full rounded-full transition-all duration-300"
                        style={{
                          width: `${Math.max(4, Math.round((count / maxCategoryCount) * 100))}%`,
                          backgroundColor: meta.color,
                        }}
                      />
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      )}

      {/* Payout Status Distribution + Quick Links */}
      {!eventsQuery.isLoading && (
        <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr]">
          <section className="card p-5">
            <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
              Payout Pipeline
            </h2>
            <p className="text-xs font-semibold text-[#6E7B96] mt-0.5 mb-4">
              Current payout status across your events
            </p>
            <div className="grid sm:grid-cols-2 gap-3">
              {payoutSegments.map((seg) => (
                <div
                  key={seg.label}
                  className="flex items-center justify-between rounded-xl border border-[#E4EAF4] bg-[#FBFCFE] px-3.5 py-3"
                >
                  <span className="flex items-center gap-2 text-xs font-bold text-[#3D4A66]">
                    <span className="w-2.5 h-2.5 rounded-full" style={{ backgroundColor: seg.color }} />
                    {seg.label}
                  </span>
                  <span className="text-lg font-extrabold text-[#16224A] tabular-nums">
                    {seg.value}
                  </span>
                </div>
              ))}
            </div>
          </section>

          <section className="card p-5 flex flex-col gap-3">
            <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
              Quick Access
            </h2>
            <Link
              href="/dashboard/events"
              className="flex items-center justify-between rounded-xl border border-[#E4EAF4] px-4 py-3 text-sm font-bold text-[#16224A] hover:border-[#2450D9] hover:bg-[#F6F9FC] transition-colors"
            >
              <span className="flex items-center gap-2.5">
                <Calendar className="w-4 h-4 text-[#2450D9]" />
                Manage My Events
              </span>
              <ArrowRight className="w-4 h-4 text-[#9AA6BC]" />
            </Link>
            <Link
              href="/dashboard/payouts"
              className="flex items-center justify-between rounded-xl border border-[#E4EAF4] px-4 py-3 text-sm font-bold text-[#16224A] hover:border-[#2450D9] hover:bg-[#F6F9FC] transition-colors"
            >
              <span className="flex items-center gap-2.5">
                <Wallet className="w-4 h-4 text-[#2450D9]" />
                Payouts &amp; Proof Review
              </span>
              <ArrowRight className="w-4 h-4 text-[#9AA6BC]" />
            </Link>
            <Link
              href="/dashboard/create"
              className="flex items-center justify-between rounded-xl border border-[#E4EAF4] px-4 py-3 text-sm font-bold text-[#16224A] hover:border-[#2450D9] hover:bg-[#F6F9FC] transition-colors"
            >
              <span className="flex items-center gap-2.5">
                <CalendarPlus className="w-4 h-4 text-[#2450D9]" />
                Create a New Event
              </span>
              <ArrowRight className="w-4 h-4 text-[#9AA6BC]" />
            </Link>
          </section>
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
    </>
  );
}
