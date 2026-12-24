"use client";

import { useState, type ReactNode } from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Loader2, Shield, Ticket, X } from "lucide-react";
import { api } from "@/lib/api-client";
import { adminApi } from "@/lib/admin-api";
import { toast } from "@/components/ui/toast";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { LocalTime } from "@/components/ui/local-time";
import { initialsOf } from "@/lib/format";
import { EVENT_CATEGORIES, getEventCategory } from "@/lib/event-categories";
import type { EventCategory, EventItem } from "@/types";

type StatusFilter = "" | "published" | "cancelled";

const STATUS_FILTERS: { key: StatusFilter; label: string }[] = [
  { key: "", label: "All" },
  { key: "published", label: "Published" },
  { key: "cancelled", label: "Cancelled" },
];

function statusBadgeClass(status: string): string {
  return (
    "badge " +
    (status === "published"
      ? "badge-green"
      : status === "cancelled"
        ? "badge-red"
        : status === "pending"
          ? "badge-yellow"
          : "badge-ink")
  );
}

function StatCard({
  active,
  onClick,
  icon,
  iconClass,
  value,
  label,
}: {
  active: boolean;
  onClick: () => void;
  icon: ReactNode;
  iconClass: string;
  value: ReactNode;
  label: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={`card flex items-center gap-4 p-4 text-left transition-colors ${
        active ? "border-[#2450D9] bg-[#FCFDFF]" : "hover:bg-[#FCFDFF]"
      }`}
    >
      <span className={`icon-tile ${iconClass}`}>{icon}</span>
      <div>
        <p className="text-2xl font-extrabold text-[#16224A] tabular-nums">{value}</p>
        <p className="text-xs font-semibold text-[#6E7B96]">{label}</p>
      </div>
    </button>
  );
}

export function AdminEventsView() {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<StatusFilter>("");
  const [categoryFilter, setCategoryFilter] = useState<EventCategory | "all">("all");
  const [cancelling, setCancelling] = useState<EventItem | null>(null);
  // Event ids whose poster failed to load, so the row falls back to initials
  // instead of leaving a broken-image tile in the table.
  const [imgFailed, setImgFailed] = useState<Set<string>>(new Set());

  const eventsQuery = useQuery({
    queryKey: ["adminEvents", "moderation", status],
    queryFn: () => adminApi.listAll(status, 100),
  });

  // Headline counts are fetched per status so each tile stays true whichever
  // filter is on screen. limit=1 keeps the payload tiny; only `total` is used.
  const countQuery = (value: StatusFilter) => ({
    queryKey: ["adminEvents", "count", value],
    queryFn: () => adminApi.listAll(value, 1),
  });
  const totalCountQuery = useQuery(countQuery(""));
  const publishedCountQuery = useQuery(countQuery("published"));
  const cancelledCountQuery = useQuery(countQuery("cancelled"));

  const takedownMutation = useMutation({
    mutationFn: (eventID: string) => api.post<void>(`/api/admin/events/${eventID}/cancel`),
    onSuccess: () => {
      toast.success("Event cancelled");
      queryClient.invalidateQueries({ queryKey: ["adminEvents"] });
      queryClient.invalidateQueries({ queryKey: ["myEvents"] });
    },
    onError: (err: Error) => toast.error(err.message),
    onSettled: () => setCancelling(null),
  });

  const events = eventsQuery.data?.events ?? [];

  // Category counts read the loaded page only — the same client-side
  // convention the organizer view uses.
  const categoryCounts = EVENT_CATEGORIES.map((meta) => ({
    meta,
    count: events.filter((e) => getEventCategory(e.category).value === meta.value).length,
  })).filter((c) => c.count > 0);

  const visibleEvents =
    categoryFilter === "all"
      ? events
      : events.filter((e) => getEventCategory(e.category).value === categoryFilter);

  const activeCategoryLabel =
    categoryFilter === "all" ? "" : getEventCategory(categoryFilter).label;

  const pickStatus = (next: StatusFilter) => {
    setStatus(next);
    setCategoryFilter("all");
  };

  return (
    <>
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
            Events
          </p>
          <p className="text-[#6E7B96] text-sm">
            Moderate published events, filter by status or category, and handle takedowns.
          </p>
        </div>
      </div>

      {/* Headline counts — also status filters */}
      <div className="grid gap-4 sm:grid-cols-3 mb-6 fade-up">
        <StatCard
          active={status === ""}
          onClick={() => pickStatus("")}
          icon={<Shield className="w-5 h-5" />}
          iconClass=""
          value={totalCountQuery.isLoading ? "—" : (totalCountQuery.data?.total ?? 0)}
          label="Total events"
        />
        <StatCard
          active={status === "published"}
          onClick={() => pickStatus("published")}
          icon={<Check className="w-5 h-5" />}
          iconClass="bg-[#E7EEFF] text-[#2450D9]"
          value={publishedCountQuery.isLoading ? "—" : (publishedCountQuery.data?.total ?? 0)}
          label="Published"
        />
        <StatCard
          active={status === "cancelled"}
          onClick={() => pickStatus("cancelled")}
          icon={<X className="w-5 h-5" />}
          iconClass="bg-[#EDF1F7] text-[#5F6B7E]"
          value={cancelledCountQuery.isLoading ? "—" : (cancelledCountQuery.data?.total ?? 0)}
          label="Cancelled"
        />
      </div>

      {/* Status chips */}
      <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by status">
        {STATUS_FILTERS.map((f) => (
          <button
            key={f.key || "all"}
            type="button"
            onClick={() => pickStatus(f.key)}
            aria-pressed={status === f.key}
            className={`rounded-full px-4 py-1.5 text-sm font-bold transition-colors duration-150 ${
              status === f.key
                ? "bg-[#2450D9] text-white"
                : "text-[#3D4A66] hover:bg-[#F6F9FC]"
            }`}
          >
            {f.label}
          </button>
        ))}
      </div>

      {/* Category pills */}
      {!eventsQuery.isLoading && events.length > 0 && categoryCounts.length > 0 && (
        <div className="mb-4 flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by category">
          <button
            type="button"
            onClick={() => setCategoryFilter("all")}
            aria-pressed={categoryFilter === "all"}
            className={`rounded-full border px-2.5 py-1 text-[11px] font-extrabold transition-colors ${
              categoryFilter === "all"
                ? "border-[#16224A] bg-[#16224A] text-white"
                : "border-[#E4EAF4] bg-white text-[#6E7B96] hover:border-[#C9D4E8] hover:text-[#16224A]"
            }`}
          >
            All <span className="opacity-60 tabular-nums">{events.length}</span>
          </button>
          {categoryCounts.map(({ meta, count }) => {
            const active = categoryFilter === meta.value;
            return (
              <button
                key={meta.value}
                type="button"
                onClick={() => setCategoryFilter(meta.value)}
                aria-pressed={active}
                style={active ? { backgroundColor: meta.bg, borderColor: meta.color, color: meta.text } : undefined}
                className={`flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-extrabold transition-colors ${
                  active
                    ? ""
                    : "border-[#E4EAF4] bg-white text-[#6E7B96] hover:border-[#C9D4E8] hover:text-[#16224A]"
                }`}
              >
                <span className="w-1.5 h-1.5 rounded-full flex-shrink-0" style={{ backgroundColor: meta.color }} />
                {meta.label} <span className="opacity-60 tabular-nums">{count}</span>
              </button>
            );
          })}
        </div>
      )}

      {eventsQuery.isLoading && (
        <div className="card text-center py-10">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-[#6E7B96] text-sm">Loading events...</p>
        </div>
      )}

      {eventsQuery.isError && (
        <div className="card text-center py-10">
          <p className="text-[#E05B4A] text-sm font-semibold">Could not load events</p>
          <button
            onClick={() => eventsQuery.refetch()}
            className="mt-2 text-[#2450D9] text-sm font-bold hover:underline"
          >
            Try again
          </button>
        </div>
      )}

      {!eventsQuery.isLoading && !eventsQuery.isError && events.length === 0 && (
        <div className="card text-center py-12">
          <Ticket className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
          <p className="text-[#6E7B96] text-sm">No events on this filter.</p>
        </div>
      )}

      {!eventsQuery.isLoading && !eventsQuery.isError && events.length > 0 && (
        <div className="relative z-10 rounded-xl border border-[#E4EAF4] bg-white overflow-hidden">
          <div className="grid grid-cols-[1fr_92px_190px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Event</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Status</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Actions</span>
          </div>

          {visibleEvents.length === 0 && (
            <div className="px-4 py-9 text-center">
              <p className="text-sm font-bold text-[#16224A]">No {activeCategoryLabel} events here</p>
              <p className="text-xs font-semibold text-[#6E7B96] mt-1">
                The category filter runs on the {events.length} loaded events — try another category, or pick All.
              </p>
            </div>
          )}

          {visibleEvents.map((event) => {
            // A blank title yields no words; the shared helper returns ""
            // rather than throwing on a missing character.
            const initials = initialsOf(event.title);
            const category = getEventCategory(event.category);

            return (
              <div
                key={event.id}
                className={`grid grid-cols-[1fr_92px_190px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0 border-l-[3px] transition-colors hover:bg-[#FCFDFF] ${
                  event.status === "published"
                    ? "border-l-[#2E9E5B]"
                    : event.status === "cancelled"
                      ? "border-l-[#E05B4A]"
                      : "border-l-[#EDF1F7]"
                }`}
              >
                {/* Event identity */}
                <div className="flex items-center gap-3 min-w-0">
                  {event.image_url && !imgFailed.has(event.id) ? (
                    // eslint-disable-next-line @next/next/no-img-element
                    <img
                      src={event.image_url}
                      alt=""
                      onError={() => setImgFailed((p) => new Set(p).add(event.id))}
                      className="w-10 h-10 rounded-lg object-cover flex-shrink-0 bg-[#F0F5FF]"
                    />
                  ) : (
                    <div className="w-10 h-10 rounded-lg bg-[#F0F5FF] text-[#2450D9] flex items-center justify-center font-[family-name:var(--font-display)] text-sm flex-shrink-0">
                      {initials}
                    </div>
                  )}
                  <div className="min-w-0">
                    <Link
                      href={`/events/${event.id}`}
                      className="block text-sm font-extrabold text-[#16224A] hover:text-[#2450D9] transition-colors truncate"
                    >
                      {event.title}
                    </Link>
                    <div className="mt-1 flex items-center gap-1.5 min-w-0">
                      <span
                        className="badge flex-shrink-0"
                        style={{ backgroundColor: category.bg, color: category.text }}
                      >
                        {category.label}
                      </span>
                      <span className="text-[11.5px] font-semibold text-[#6E7B96] truncate">
                        <LocalTime iso={event.start_at} format="short" /> &middot;{" "}
                        {event.venue_name || event.venue_address || "—"}
                      </span>
                    </div>
                  </div>
                </div>

                <span className={statusBadgeClass(event.status)}>{event.status}</span>

                {/* Moderation is takedown-only: events publish immediately, so
                    there is nothing to pre-approve. */}
                <div className="flex gap-2 justify-end">
                  <Link href={`/events/${event.id}`} className="btn-outline text-xs font-bold px-3 py-1.5">
                    Lihat
                  </Link>
                  {event.status !== "cancelled" && (
                    <button
                      onClick={() => setCancelling(event)}
                      className="rounded-xl bg-[#16224A] px-3 py-1.5 text-xs font-bold text-white transition-opacity hover:opacity-85"
                    >
                      Takedown
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      <ConfirmDialog
        open={!!cancelling}
        title="Cancel Event"
        message={`Are you sure you want to cancel "${cancelling?.title}"? This action cannot be undone. All confirmed bookings will be cancelled and refunds issued.`}
        confirmLabel="Yes, Cancel"
        variant="danger"
        loading={takedownMutation.isPending}
        onConfirm={() => {
          if (!cancelling) return;
          takedownMutation.mutate(cancelling.id);
        }}
        onClose={() => setCancelling(null)}
      />
    </>
  );
}
