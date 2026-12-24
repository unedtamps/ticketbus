"use client";

import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowRight,
  BarChart3,
  Calendar,
  CheckCircle2,
  Inbox,
  Loader2,
  RotateCcw,
  Shield,
  Wallet,
} from "lucide-react";
import { dlqApi, adminApi, adminRefundApi } from "@/lib/admin-api";
import { useAuth } from "@/lib/auth-context";
import { fmtIDR } from "@/lib/format";
import { ACTIONABLE_PAYOUT_STATUSES } from "@/lib/payout";
import { EVENT_CATEGORIES, getEventCategory } from "@/lib/event-categories";
import { AdminPayoutReviewCard } from "@/components/payouts/admin-payout-queue";

interface Segment {
  label: string;
  value: number;
  color: string;
}

function DonutChart({
  segments,
  centerValue,
  centerLabel,
}: {
  segments: Segment[];
  centerValue: string;
  centerLabel: string;
}) {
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
                  <span
                    className="w-2.5 h-2.5 rounded-full flex-shrink-0"
                    style={{ backgroundColor: seg.color }}
                  />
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

function PipelineCell({ label, value, color }: { label: string; value: number; color: string }) {
  return (
    <div className="flex items-center justify-between rounded-xl border border-[#E4EAF4] bg-[#FBFCFE] px-3.5 py-3">
      <span className="flex items-center gap-2 text-xs font-bold text-[#3D4A66]">
        <span className="w-2.5 h-2.5 rounded-full" style={{ backgroundColor: color }} />
        {label}
      </span>
      <span className="text-lg font-extrabold text-[#16224A] tabular-nums">{value}</span>
    </div>
  );
}

export function AdminDashboardOverview({ userName }: { userName: string }) {
  const { user } = useAuth();

  // Loaded set powers the category breakdown and the refund/payout rollups.
  const eventsQuery = useQuery({
    queryKey: ["adminEvents", "overview"],
    queryFn: () => adminApi.listAll("", 100),
    enabled: !!user,
  });

  // Exact server totals per status; limit=1 keeps the payload tiny.
  const totalCountQuery = useQuery({
    queryKey: ["adminEvents", "count", ""],
    queryFn: () => adminApi.listAll("", 1),
    enabled: !!user,
  });
  const publishedCountQuery = useQuery({
    queryKey: ["adminEvents", "count", "published"],
    queryFn: () => adminApi.listAll("published", 1),
    enabled: !!user,
  });
  const cancelledCountQuery = useQuery({
    queryKey: ["adminEvents", "count", "cancelled"],
    queryFn: () => adminApi.listAll("cancelled", 1),
    enabled: !!user,
  });

  const payoutsQuery = useQuery({
    queryKey: ["adminPayouts", "overview"],
    queryFn: () => adminApi.listPayouts("", 50),
    enabled: !!user,
  });
  const refundsQuery = useQuery({
    queryKey: ["adminRefunds", "overview"],
    queryFn: () => adminRefundApi.list("", 50),
    enabled: !!user,
  });
  const dlqQuery = useQuery({
    queryKey: ["adminDeadLetters", "overview"],
    queryFn: () => dlqApi.list({ status: "pending", limit: 50 }),
    enabled: !!user,
  });

  const loadedEvents = eventsQuery.data?.events ?? [];
  const payouts = payoutsQuery.data ?? [];
  const refunds = refundsQuery.data ?? [];

  const totalEvents = totalCountQuery.data?.total ?? loadedEvents.length;
  const publishedTotal = publishedCountQuery.data?.total ?? 0;
  const cancelledTotal = cancelledCountQuery.data?.total ?? 0;

  const actionablePayouts = payouts.filter((p) => ACTIONABLE_PAYOUT_STATUSES.includes(p.status));
  const openComplaints = actionablePayouts.reduce((n, p) => n + (p.open_complaints_count ?? 0), 0);
  const paidOutTotal = payouts
    .filter((p) => p.status === "paid_out")
    .reduce((sum, p) => sum + p.amount_rupiah, 0);

  const failedRefunds = refunds.filter((r) => r.status === "failed").length;
  const succeededRefunds = refunds.filter((r) => r.status === "succeeded").length;
  const refundPct =
    refunds.length > 0 ? Math.min(100, Math.round((succeededRefunds / refunds.length) * 100)) : 0;

  const pendingDLQ = dlqQuery.data?.length ?? 0;

  const statusSegments: Segment[] = [
    { label: "Published", value: publishedTotal, color: "#2E9E5B" },
    { label: "Cancelled", value: cancelledTotal, color: "#E05B4A" },
  ];

  // Categories with at least one event, in canonical order so the card stays
  // stable while events are added.
  const categorySegments = EVENT_CATEGORIES.map((meta) => ({
    meta,
    count: loadedEvents.filter((e) => getEventCategory(e.category).value === meta.value).length,
  })).filter((seg) => seg.count > 0);
  const maxCategoryCount = Math.max(1, ...categorySegments.map((seg) => seg.count));

  const pipeline = [
    { label: "Under review", value: payouts.filter((p) => p.status === "under_review").length, color: "#2450D9" },
    { label: "Needs proof", value: payouts.filter((p) => p.status === "needs_proof").length, color: "#E8A600" },
    { label: "Pending", value: payouts.filter((p) => p.status === "pending").length, color: "#6E7B96" },
    { label: "Paid out", value: payouts.filter((p) => p.status === "paid_out").length, color: "#2E9E5B" },
    {
      label: "Failed / rejected",
      value: payouts.filter((p) => p.status === "failed" || p.status === "rejected").length,
      color: "#E05B4A",
    },
  ];

  return (
    <>
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
            Dashboard
          </p>
          <p className="text-[#6E7B96] text-sm flex items-center gap-2">
            {userName}
            <span className="badge badge-blue">admin</span>
          </p>
        </div>

        <div className="flex items-center gap-2.5">
          <Link
            href="/dashboard/payouts"
            className="btn-outline inline-flex items-center gap-1.5 text-xs px-3.5 py-2"
          >
            <Wallet className="w-3.5 h-3.5" />
            Payout Queue
          </Link>
          <Link
            href="/dashboard/events"
            className="btn-accent inline-flex items-center gap-1.5 text-xs px-3.5 py-2"
          >
            <Calendar className="w-3.5 h-3.5" />
            Manage Events
          </Link>
        </div>
      </div>

      {/* 4 KPI Stat Cards */}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4 mb-6 fade-up">
        <Link href="/dashboard/events" className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Total Events
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#E7EEFF] text-[#2450D9] flex items-center justify-center">
              <Calendar className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] tabular-nums leading-none">
            {totalCountQuery.isLoading ? "—" : totalEvents}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {publishedTotal} published &middot; {cancelledTotal} cancelled
          </p>
        </Link>

        <Link href="/dashboard/payouts" className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Payouts to Review
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#F0F5FF] text-[#2450D9] flex items-center justify-center">
              <Shield className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#2450D9] tabular-nums leading-none">
            {payoutsQuery.isLoading ? "—" : actionablePayouts.length}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {openComplaints} open complaint{openComplaints === 1 ? "" : "s"}
          </p>
        </Link>

        <Link href="/dashboard/refunds" className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Failed Refunds
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#FDEBE3] text-[#C2410C] flex items-center justify-center">
              <RotateCcw className="w-4 h-4" />
            </span>
          </div>
          <p
            className={`font-[family-name:var(--font-display)] text-2xl tabular-nums leading-none ${
              failedRefunds > 0 ? "text-[#E05B4A]" : "text-[#16224A]"
            }`}
          >
            {refundsQuery.isLoading ? "—" : failedRefunds}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {succeededRefunds} succeeded &middot; {refunds.length} total
          </p>
        </Link>

        <Link href="/dashboard/dead-letters" className="card p-4">
          <div className="flex items-center justify-between mb-2">
            <span className="text-[10.5px] font-extrabold uppercase tracking-[0.09em] text-[#9AA6BC]">
              Dead Letters
            </span>
            <span className="w-8 h-8 rounded-lg bg-[#F6F9FC] text-[#3D4A66] flex items-center justify-center">
              <Inbox className="w-4 h-4" />
            </span>
          </div>
          <p className="font-[family-name:var(--font-display)] text-2xl text-[#16224A] tabular-nums leading-none">
            {dlqQuery.isLoading ? "—" : pendingDLQ}
          </p>
          <p className="text-[11.5px] font-semibold text-[#6E7B96] mt-2">
            {pendingDLQ > 0 ? "Pending replay or ignore" : "Queue clear"}
          </p>
        </Link>
      </div>

      {/* Charts Grid */}
      {eventsQuery.isLoading ? (
        <div className="card text-center py-14 mb-6">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-sm text-[#6E7B96]">Loading analytics…</p>
        </div>
      ) : (
        <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr] mb-6">
          {/* Events by Category */}
          <section className="card p-5">
            <div className="flex items-start justify-between gap-4 mb-5">
              <div>
                <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
                  Events by Category
                </h2>
                <p className="text-xs font-semibold text-[#6E7B96] mt-0.5">
                  Distribution across loaded events
                </p>
              </div>
              <span className="text-[11px] font-bold text-[#6E7B96] tabular-nums">
                {loadedEvents.length} event{loadedEvents.length === 1 ? "" : "s"}
              </span>
            </div>

            {categorySegments.length === 0 ? (
              <div className="flex flex-col items-center justify-center py-12 text-center border border-dashed border-[#E4EAF4] rounded-xl">
                <BarChart3 className="w-7 h-7 text-[#C9D4E8] mb-2" />
                <p className="text-sm font-semibold text-[#6E7B96]">No events to break down yet</p>
              </div>
            ) : (
              <div className="space-y-3.5">
                {categorySegments.map(({ meta, count }) => {
                  const pct = Math.round((count / Math.max(1, loadedEvents.length)) * 100);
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
                      <div className="h-2 rounded-full bg-[#F0F4FA] overflow-hidden">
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

          {/* Event Status Donut + Refund Health */}
          <section className="card p-5 flex flex-col justify-between gap-5">
            <div>
              <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
                Event Status
              </h2>
              <p className="text-xs font-semibold text-[#6E7B96] mt-0.5 mb-5">
                Every event on the platform
              </p>
              <DonutChart
                segments={statusSegments}
                centerValue={totalCountQuery.isLoading ? "—" : String(totalEvents)}
                centerLabel="Events"
              />
            </div>

            <div className="pt-4 border-t border-[#E4EAF4]">
              <div className="flex items-center justify-between text-xs mb-1.5">
                <span className="font-bold text-[#3D4A66]">Refund Health</span>
                <span className="font-extrabold text-[#16224A] tabular-nums">
                  {refunds.length > 0 ? `${succeededRefunds}/${refunds.length} succeeded` : "No refunds"}
                </span>
              </div>
              <div className="h-2.5 rounded-full bg-[#EDF1F7] overflow-hidden">
                <div
                  className="h-full rounded-full bg-[#2E9E5B] transition-all duration-300"
                  style={{ width: `${refundPct}%` }}
                />
              </div>
              {failedRefunds > 0 && (
                <p className="mt-2 flex items-center gap-1 text-[11px] font-bold text-[#E05B4A]">
                  <AlertTriangle className="w-3.5 h-3.5" />
                  {failedRefunds} refund{failedRefunds === 1 ? "" : "s"} need a retry
                </p>
              )}
            </div>
          </section>
        </div>
      )}

      {/* Payout Pipeline + Quick Access */}
      <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr] mb-6">
        <section className="card p-5">
          <h2 className="font-[family-name:var(--font-display)] text-lg text-[#16224A]">
            Payout Pipeline
          </h2>
          <p className="text-xs font-semibold text-[#6E7B96] mt-0.5 mb-4">
            Review queue by current status
          </p>
          <div className="grid sm:grid-cols-2 gap-3">
            {pipeline.slice(0, 4).map((seg) => (
              <PipelineCell key={seg.label} label={seg.label} value={seg.value} color={seg.color} />
            ))}
            <div className="sm:col-span-2">
              <PipelineCell
                label={pipeline[4].label}
                value={pipeline[4].value}
                color={pipeline[4].color}
              />
            </div>
          </div>
          <p className="mt-3.5 flex items-center gap-1.5 text-[11.5px] font-semibold text-[#6E7B96]">
            <CheckCircle2 className="w-3.5 h-3.5 text-[#2E9E5B]" />
            {fmtIDR(paidOutTotal)} paid out across {pipeline[3].value} event
            {pipeline[3].value === 1 ? "" : "s"}
          </p>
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
              Moderate Events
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
            href="/dashboard/refunds"
            className="flex items-center justify-between rounded-xl border border-[#E4EAF4] px-4 py-3 text-sm font-bold text-[#16224A] hover:border-[#2450D9] hover:bg-[#F6F9FC] transition-colors"
          >
            <span className="flex items-center gap-2.5">
              <RotateCcw className="w-4 h-4 text-[#2450D9]" />
              Manage Refunds
            </span>
            <ArrowRight className="w-4 h-4 text-[#9AA6BC]" />
          </Link>
          <Link
            href="/dashboard/dead-letters"
            className="flex items-center justify-between rounded-xl border border-[#E4EAF4] px-4 py-3 text-sm font-bold text-[#16224A] hover:border-[#2450D9] hover:bg-[#F6F9FC] transition-colors"
          >
            <span className="flex items-center gap-2.5">
              <Inbox className="w-4 h-4 text-[#2450D9]" />
              Dead Letters Queue
            </span>
            <ArrowRight className="w-4 h-4 text-[#9AA6BC]" />
          </Link>
        </section>
      </div>

      <div className="-mt-4">
        <AdminPayoutReviewCard />
      </div>
    </>
  );
}
