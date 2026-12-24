"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Calendar,
  CalendarPlus,
  Check,
  ChevronLeft,
  ChevronRight,
  Clock,
  History,
  ImagePlus,
  Loader2,
  MessageSquare,
  Minus,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Ticket,
  Wallet,
  X,
} from "lucide-react";
import { api } from "@/lib/api-client";
import { fmtIDR } from "@/lib/format";
import { toast } from "@/components/ui/toast";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { Tooltip } from "@/components/ui/tooltip";
import { LocalTime } from "@/components/ui/local-time";
import { EoPayoutPanel } from "@/components/payouts/eo-payout-panel";
import { EVENT_CATEGORIES, getEventCategory } from "@/lib/event-categories";
import type {
  EventCategory,
  EventItem,
  OrganizerEventListResponse,
  PayoutAccount,
  PayoutRequestResponse,
} from "@/types";

const MY_EVENTS_PAGE_SIZE = 10;

function CollectAction({
  event,
  ended,
  collectable,
  onCollect,
  onOpenHistory,
}: {
  event: EventItem;
  ended: boolean;
  collectable: number;
  onCollect: (e: EventItem) => void;
  onOpenHistory: (e: EventItem) => void;
}) {
  const base =
    "flex items-center justify-center gap-1.5 w-full h-8 rounded-lg text-[11.5px] font-extrabold tabular-nums whitespace-nowrap";
  const inert = `${base} cursor-default select-none`;
  const hasSales = (event.confirmed_revenue_rupiah || 0) > 0;

  if (event.payout_status === "pending") {
    return (
      <Tooltip label="A payout request is being processed. Collect unlocks once the transfer settles.">
        <span className={`${inert} bg-[#FFF4CC] text-[#8A6400]`}>
          <Clock className="w-3.5 h-3.5" />
          Payout pending
        </span>
      </Tooltip>
    );
  }

  if (event.payout_status === "needs_proof") {
    return (
      <Tooltip label="An admin asked for more proof. Open Payout history to upload it.">
        <button
          onClick={() => onOpenHistory(event)}
          className={`${base} bg-[#FFF4CC] text-[#8A6400] transition-colors duration-150 hover:bg-[#FFEFB0]`}
        >
          <AlertTriangle className="w-3.5 h-3.5" />
          More proof needed
        </button>
      </Tooltip>
    );
  }

  if (event.payout_status === "under_review") {
    return (
      <Tooltip label="An admin is reviewing this payout. It unlocks once they decide.">
        <span className={`${inert} bg-[#E7EEFF] text-[#2450D9]`}>
          <Clock className="w-3.5 h-3.5" />
          Under review
        </span>
      </Tooltip>
    );
  }

  if (event.payout_status === "rejected") {
    return (
      <Tooltip label="This payout was rejected as fraud. Buyers are being refunded.">
        <span className={`${inert} bg-[#EDF1F7] text-[#5F6B7E]`}>
          <Minus className="w-3.5 h-3.5" />
          Rejected
        </span>
      </Tooltip>
    );
  }

  if (event.status === "cancelled") {
    return (
      <Tooltip label="This event was cancelled. Sales are refunded in full, so there is nothing to collect.">
        <span className={`${inert} bg-[#EDF1F7] text-[#5F6B7E]`}>
          <Minus className="w-3.5 h-3.5" />
          Cancelled
        </span>
      </Tooltip>
    );
  }

  if (event.status === "published" && !ended) {
    return (
      <Tooltip label="Collect opens once the event ends.">
        <span className={`${inert} bg-[#F4F6FA] text-[#9AA6BC]`}>
          <Calendar className="w-3.5 h-3.5" />
          After event ends
        </span>
      </Tooltip>
    );
  }

  if (collectable <= 0) {
    return hasSales ? (
      <Tooltip label={`Fully paid. Reopens as "More" if a late payment confirms.`}>
        <span className={`${inert} bg-[#E4F5EA] text-[#1D7A45]`}>
          <Check className="w-3.5 h-3.5" />
          Fully paid
        </span>
      </Tooltip>
    ) : (
      <Tooltip label="This event had no confirmed bookings.">
        <span className={`${inert} bg-[#EDF1F7] text-[#5F6B7E]`}>
          <Minus className="w-3.5 h-3.5" />
          No sales
        </span>
      </Tooltip>
    );
  }

  const isTopUp = (event.payout_amount_rupiah || 0) > 0;

  return (
    <Tooltip
      label={
        isTopUp
          ? "New confirmed earnings since the last payout. Collect the difference."
          : "Send this event's confirmed earnings to your payout account."
      }
    >
      <button
        onClick={() => onCollect(event)}
        className={`${base} transition-colors duration-150 ${
          isTopUp
            ? "bg-[#F0F5FF] text-[#2450D9] border border-[#C9D4E8] hover:bg-[#E7EEFF] hover:border-[#2450D9]"
            : "bg-[#2450D9] text-white hover:bg-[#1D3FAE]"
        }`}
      >
        {isTopUp ? <Plus className="w-3.5 h-3.5" /> : <Wallet className="w-3.5 h-3.5" />}
        {isTopUp ? "More" : "Collect"} {fmtIDR(collectable)}
      </button>
    </Tooltip>
  );
}

function EventRowMenu({
  event,
  uploading,
  hasHistory,
  historyOpen,
  onUpload,
  onToggleHistory,
  onCancel,
  onReprocess,
  ended,
}: {
  event: EventItem;
  uploading: boolean;
  hasHistory: boolean;
  historyOpen: boolean;
  onUpload: (eventID: string, file?: File) => void;
  onToggleHistory: (eventID: string) => void;
  onCancel: (e: EventItem) => void;
  onReprocess: (e: EventItem) => void;
  ended: boolean;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    function onDown(ev: MouseEvent) {
      if (ref.current && !ref.current.contains(ev.target as Node)) setOpen(false);
    }
    function onKey(ev: KeyboardEvent) {
      if (ev.key === "Escape") setOpen(false);
    }
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const canUpload = event.status !== "cancelled";
  const canCancel = event.status === "published" && !ended;
  const canReprocess = event.status === "cancelled";

  const itemCls =
    "flex w-full items-center gap-2 px-3 py-2 text-left text-xs font-bold text-[#3D4A66] hover:bg-[#F6F9FC] transition-colors first:rounded-t-lg last:rounded-b-lg";

  return (
    <div ref={ref} className="relative flex-shrink-0">
      <button
        onClick={() => setOpen(v => !v)}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label="More actions"
        className={`flex items-center justify-center w-7 h-7 rounded-lg border transition-colors duration-150 ${
          open
            ? "border-[#C9D4E8] text-[#16224A] bg-[#F6F9FC]"
            : "border-[#E4EAF4] text-[#9AA6BC] hover:text-[#16224A] hover:border-[#C9D4E8]"
        }`}
      >
        <MoreHorizontal className="w-3.5 h-3.5" />
      </button>

      {open && (
        <div
          role="menu"
          className="absolute right-0 top-9 z-30 w-48 rounded-lg border border-[#E4EAF4] bg-white shadow-[0_8px_24px_rgba(22,34,74,0.10)] overflow-hidden"
        >
          {canUpload && (
            <button
              role="menuitem"
              onClick={() => fileRef.current?.click()}
              disabled={uploading}
              className={`${itemCls} disabled:opacity-50 disabled:cursor-not-allowed`}
            >
              <ImagePlus className="w-3.5 h-3.5 text-[#9AA6BC]" />
              {uploading ? "Uploading…" : event.image_url ? "Replace photo" : "Add photo"}
            </button>
          )}

          {hasHistory && (
            <button
              role="menuitem"
              onClick={() => {
                onToggleHistory(event.id);
                setOpen(false);
              }}
              className={itemCls}
            >
              <History className="w-3.5 h-3.5 text-[#9AA6BC]" />
              {historyOpen ? "Hide payout history" : "Payout history"}
            </button>
          )}

          <Link
            role="menuitem"
            href={`/events/${event.id}#complaints`}
            onClick={() => setOpen(false)}
            className={itemCls}
          >
            <MessageSquare className="w-3.5 h-3.5 text-[#9AA6BC]" />
            View complaints
          </Link>

          {canReprocess && (
            <button
              role="menuitem"
              onClick={() => {
                onReprocess(event);
                setOpen(false);
              }}
              className={itemCls}
            >
              <RefreshCw className="w-3.5 h-3.5 text-[#2450D9]" />
              Reprocess refunds
            </button>
          )}

          {canCancel && (
            <button
              role="menuitem"
              onClick={() => {
                onCancel(event);
                setOpen(false);
              }}
              className={`${itemCls} text-[#16224A] hover:bg-[#EDF1F7]`}
            >
              <X className="w-3.5 h-3.5 text-[#9AA6BC]" />
              Cancel event
            </button>
          )}
        </div>
      )}

      <input
        ref={fileRef}
        type="file"
        accept="image/jpeg,image/png,image/webp"
        className="hidden"
        disabled={uploading}
        onChange={ev => {
          onUpload(event.id, ev.target.files?.[0]);
          ev.target.value = "";
          setOpen(false);
        }}
      />
    </div>
  );
}

// Compact complaint count chip that deep-links to the read-only complaint card
// on the event page. Amber while complaints are open, slate once they are all
// resolved.
function ComplaintChip({
  eventID,
  total,
  open,
}: {
  eventID: string;
  total: number;
  open: number;
}) {
  return (
    <Link
      href={`/events/${eventID}#complaints`}
      className={`inline-flex flex-shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[10px] font-extrabold tabular-nums whitespace-nowrap transition-colors duration-150 ${
        open > 0
          ? "bg-[#FFF4CC] text-[#8A6400] hover:bg-[#FFEFB0]"
          : "bg-[#EDF1F7] text-[#5F6B7E] hover:bg-[#E2E8F0]"
      }`}
    >
      <MessageSquare className="w-3 h-3" />
      {open > 0
        ? `${open} open complaint${open === 1 ? "" : "s"}`
        : `${total} complaint${total === 1 ? "" : "s"}`}
    </Link>
  );
}

export function EoEventsView() {
  const queryClient = useQueryClient();
  const [cancelling, setCancelling] = useState<EventItem | null>(null);
  const [reprocessing, setReprocessing] = useState<EventItem | null>(null);
  const [payoutTarget, setPayoutTarget] = useState<EventItem | null>(null);
  const [historyFor, setHistoryFor] = useState<string | null>(null);
  const [uploadingPhoto, setUploadingPhoto] = useState<string | null>(null);
  const [myEventPageIndex, setMyEventPageIndex] = useState(0);
  const [categoryFilter, setCategoryFilter] = useState<EventCategory | "all">("all");
  const [nowMs] = useState(() => Date.now());

  const myEventsQuery = useInfiniteQuery({
    queryKey: ["myEvents"],
    queryFn: ({ pageParam }) =>
      api.get<OrganizerEventListResponse>("/api/events/mine", {
        limit: MY_EVENTS_PAGE_SIZE,
        cursor: pageParam,
      }),
    initialPageParam: "",
    getNextPageParam: last => last.next_cursor || undefined,
  });

  const payoutAccountQuery = useQuery({
    queryKey: ["payoutAccount"],
    queryFn: () => api.get<PayoutAccount>("/api/payout-account"),
    retry: false,
  });
  const payoutAccount = payoutAccountQuery.data;

  const requestPayoutMutation = useMutation({
    mutationFn: (eventID: string) =>
      api.post<PayoutRequestResponse>(`/api/events/${eventID}/payout`),
    onSuccess: (data) => {
      if (data.status === "needs_proof") {
        toast.info("Payout needs more proof. Upload it in the payout panel.");
        setHistoryFor(data.event_id);
      } else {
        toast.success("Payout requested — we are preparing the transfer");
      }
      queryClient.invalidateQueries({ queryKey: ["myEvents"] });
      setPayoutTarget(null);
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const uploadPhoto = async (eventID: string, file?: File) => {
    if (!file) return;
    setUploadingPhoto(eventID);
    try {
      const fd = new FormData();
      fd.append("photo", file);
      await api.postForm(`/api/events/${eventID}/photo`, fd);
      toast.success("Event photo uploaded.");
      myEventsQuery.refetch();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Photo upload failed.");
    } finally {
      setUploadingPhoto(null);
    }
  };

  const badgeClass = (s: string) =>
    "badge " + (
      s === "published" ? "badge-green" :
      s === "cancelled" || s === "rejected" ? "badge-red" :
      s === "pending" ? "badge-yellow" : "badge-ink"
    );

  const collectableOf = (e: EventItem) =>
    Math.max(
      0,
      (e.confirmed_revenue_rupiah || 0) - (e.payout_amount_rupiah || 0),
    );

  const myEventPages = myEventsQuery.data?.pages || [];
  const currentPage = myEventPages[myEventPageIndex];
  const myEvents = currentPage?.events || [];

  // Filter counts read every page already loaded so the pill labels stay
  // stable while paging; the filter itself narrows the visible page.
  const loadedEvents = myEventPages.flatMap(p => p.events);
  const categoryCounts = EVENT_CATEGORIES.map(c => ({
    meta: c,
    count: loadedEvents.filter(e => getEventCategory(e.category).value === c.value).length,
  })).filter(c => c.count > 0);

  const activeCategoryLabel =
    categoryFilter === "all" ? "" : getEventCategory(categoryFilter).label;

  const visibleEvents =
    categoryFilter === "all"
      ? myEvents
      : myEvents.filter(e => getEventCategory(e.category).value === categoryFilter);

  const pickCategory = (next: EventCategory | "all") => {
    setCategoryFilter(next);
    setMyEventPageIndex(0);
  };

  const canGoPrev = myEventPageIndex > 0;
  const canGoNext =
    myEventPageIndex < myEventPages.length - 1 || !!currentPage?.next_cursor;

  const goPrev = () => {
    if (myEventPageIndex > 0) setMyEventPageIndex(myEventPageIndex - 1);
  };

  const goNext = () => {
    const target = myEventPageIndex + 1;
    if (target < myEventPages.length) {
      setMyEventPageIndex(target);
      return;
    }
    if (!currentPage?.next_cursor || myEventsQuery.isFetchingNextPage) return;
    myEventsQuery.fetchNextPage().then(() => setMyEventPageIndex(target));
  };

  const isPaging = myEventsQuery.isFetchingNextPage || myEventsQuery.isFetchingPreviousPage;

  return (
    <>
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
            My Events
          </p>
          <p className="text-[#6E7B96] text-sm">
            Manage published events, upload posters, and collect earnings.
          </p>
        </div>
        <Link
          href="/dashboard/create"
          className="btn-accent inline-flex items-center gap-1.5 text-xs px-3.5 py-2"
        >
          <CalendarPlus className="w-3.5 h-3.5" />
          Create Event
        </Link>
      </div>

      {myEventsQuery.isLoading && (
        <div className="card text-center py-10">
          <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
          <p className="text-[#6E7B96] text-sm">Loading events...</p>
        </div>
      )}

      {!myEventsQuery.isLoading && myEvents.length === 0 && (
        <div className="card text-center py-12">
          <Ticket className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
          <p className="text-[#6E7B96] text-sm mb-2">No events yet</p>
          <Link href="/dashboard/create" className="text-[#2450D9] text-sm font-bold hover:underline">
            Create your first event &rarr;
          </Link>
        </div>
      )}

      {historyFor && (
        <div className="mb-5">
          <EoPayoutPanel
            eventID={historyFor}
            onClose={() => setHistoryFor(null)}
          />
        </div>
      )}

      {!myEventsQuery.isLoading && myEvents.length > 0 && categoryCounts.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by category">
          <button
            type="button"
            onClick={() => pickCategory("all")}
            aria-pressed={categoryFilter === "all"}
            className={`rounded-full border px-2.5 py-1 text-[11px] font-extrabold transition-colors ${
              categoryFilter === "all"
                ? "border-[#16224A] bg-[#16224A] text-white"
                : "border-[#E4EAF4] bg-white text-[#6E7B96] hover:border-[#C9D4E8] hover:text-[#16224A]"
            }`}
          >
            All <span className="opacity-60 tabular-nums">{loadedEvents.length}</span>
          </button>
          {categoryCounts.map(({ meta, count }) => {
            const active = categoryFilter === meta.value;
            return (
              <button
                key={meta.value}
                type="button"
                onClick={() => pickCategory(meta.value)}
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

      {!myEventsQuery.isLoading && myEvents.length > 0 && (
        <div className="relative z-10 rounded-xl border border-[#E4EAF4] bg-white">
          <div className="grid grid-cols-[1fr_96px_132px_178px_28px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4] rounded-t-xl">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Event</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Status</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Total earning</span>
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Collect</span>
            <span />
          </div>

          {visibleEvents.length === 0 && (
            <div className="px-4 py-9 text-center">
              <p className="text-sm font-bold text-[#16224A]">No {activeCategoryLabel} events on this page</p>
              <p className="text-xs font-semibold text-[#6E7B96] mt-1">
                The filter applies to loaded pages — try another page, or pick All.
              </p>
            </div>
          )}

          {visibleEvents.map(e => {
            const payoutStatus = e.payout_status || "none";
            const ended = new Date(e.end_at).getTime() < nowMs;
            const category = getEventCategory(e.category);
            return (
              <div
                key={e.id}
                className={`grid grid-cols-[1fr_96px_132px_178px_28px] gap-3 items-center px-4 py-3.5 border-l-[3px] transition-colors hover:bg-[#FCFDFF] last:rounded-b-xl ${
                  e.status === "published" && !ended ? "border-l-[#2E9E5B]" :
                  e.status === "published" ? "border-l-[#2450D9]" :
                  e.status === "pending" ? "border-l-[#FFD43B]" : "border-l-[#EDF1F7]"
                }`}
              >
                <div className="group min-w-0">
                  <Link href={`/events/${e.id}`} className="block min-w-0">
                    <p className="text-sm font-extrabold text-[#16224A] group-hover:text-[#2450D9] transition-colors truncate">{e.title}</p>
                  </Link>
                  <div className="mt-1 flex items-center gap-1.5 min-w-0">
                    <span
                      className="badge flex-shrink-0"
                      style={{ backgroundColor: category.bg, color: category.text }}
                    >
                      {category.label}
                    </span>
                    <span className="text-[11.5px] font-semibold text-[#6E7B96] truncate">
                      <LocalTime iso={e.start_at} format="short" /> &middot; {e.venue_name}
                    </span>
                    {(e.complaints_count ?? 0) > 0 && (
                      <ComplaintChip
                        eventID={e.id}
                        total={e.complaints_count ?? 0}
                        open={e.open_complaints_count ?? 0}
                      />
                    )}
                  </div>
                </div>

                <span className={badgeClass(e.status)}>{e.status}</span>

                <div className="text-right">
                  <p className={`text-[13px] font-extrabold tabular-nums ${
                    (e.confirmed_revenue_rupiah || 0) > 0 ? "text-[#16224A]" : "text-[#9AA6BC]"
                  }`}>
                    {fmtIDR(e.confirmed_revenue_rupiah || 0)}
                  </p>
                  <p className={`text-[9.5px] font-bold uppercase tracking-[0.06em] mt-0.5 ${
                    e.status === "published" && !ended ? "text-[#1D7A45]" : "text-[#9AA6BC]"
                  }`}>
                    {e.status === "published" && !ended ? "so far" : "confirmed"}
                  </p>
                </div>

                <CollectAction
                  event={e}
                  ended={ended}
                  collectable={collectableOf(e)}
                  onCollect={setPayoutTarget}
                  onOpenHistory={(ev) => setHistoryFor(ev.id)}
                />

                <EventRowMenu
                  event={e}
                  uploading={uploadingPhoto === e.id}
                  hasHistory={payoutStatus !== "none"}
                  historyOpen={historyFor === e.id}
                  onUpload={uploadPhoto}
                  onToggleHistory={id => setHistoryFor(historyFor === id ? null : id)}
                  onCancel={setCancelling}
                  onReprocess={setReprocessing}
                  ended={ended}
                />
              </div>
            );
          })}

          {(canGoPrev || canGoNext) && (
            <div className="flex items-center justify-end gap-2 px-4 py-3 border-t border-[#E4EAF4] bg-[#FCFDFF] rounded-b-xl">
              <button
                onClick={goPrev}
                disabled={!canGoPrev || isPaging}
                aria-label="Previous page"
                className="flex items-center gap-1 rounded-lg border border-[#E4EAF4] bg-white px-3 py-1.5 text-[11.5px] font-extrabold text-[#3D4A66] transition-colors duration-150 hover:bg-[#F6F9FC] hover:border-[#C9D4E8] disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:bg-white"
              >
                <ChevronLeft className="w-3.5 h-3.5" />
                Prev
              </button>
              <button
                onClick={goNext}
                disabled={!canGoNext || isPaging}
                aria-label="Next page"
                className="flex items-center gap-1 rounded-lg border border-[#C9D4E8] bg-white px-3 py-1.5 text-[11.5px] font-extrabold text-[#2450D9] transition-colors duration-150 hover:bg-[#F0F5FF] disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:bg-white"
              >
                {isPaging ? (
                  <>
                    Loading
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  </>
                ) : (
                  <>
                    Next
                    <ChevronRight className="w-3.5 h-3.5" />
                  </>
                )}
              </button>
            </div>
          )}
        </div>
      )}

      <ConfirmDialog
        open={!!cancelling}
        title="Cancel Event"
        message={`Are you sure you want to cancel "${cancelling?.title}"? This action cannot be undone. All confirmed bookings will be cancelled and refunds issued.`}
        confirmLabel="Yes, Cancel"
        variant="danger"
        loading={false}
        onConfirm={() => {
          if (!cancelling) return;
          const cancelledID = cancelling.id;
          api.post<void>(`/api/events/${cancelledID}/cancel`)
            .then(() => {
              toast.success("Event cancelled");
              queryClient.setQueryData<{
                pages: OrganizerEventListResponse[];
                pageParams: unknown[];
              }>(["myEvents"], prev =>
                prev
                  ? {
                      ...prev,
                      pages: prev.pages.map(page => ({
                        ...page,
                        events: page.events.map(e =>
                          e.id === cancelledID
                            ? {
                                ...e,
                                status: "cancelled",
                                confirmed_revenue_rupiah: 0,
                                payout_status: "none" as const,
                              }
                            : e,
                        ),
                      })),
                    }
                  : prev,
              );
              queryClient.invalidateQueries({ queryKey: ["myEvents"] });
              queryClient.invalidateQueries({ queryKey: ["adminEvents"] });
            })
            .catch((err: Error) => toast.error(err.message))
            .finally(() => setCancelling(null));
        }}
        onClose={() => setCancelling(null)}
      />

      <ConfirmDialog
        open={!!reprocessing}
        title="Reprocess Cancellation"
        message={`Re-run the cancellation for "${reprocessing?.title}"? This will issue refunds for payments that completed after the cancellation and cancel any remaining pending bookings.`}
        confirmLabel="Yes, Reprocess"
        variant="warning"
        onConfirm={() => {
          if (!reprocessing) return;
          api.post<void>(`/api/events/${reprocessing.id}/cancel-reprocess`)
            .then(() => {
              toast.success("Cancellation reprocessed");
              queryClient.invalidateQueries({ queryKey: ["myEvents"] });
            })
            .catch((err: Error) => toast.error(err.message))
            .finally(() => setReprocessing(null));
        }}
        onClose={() => setReprocessing(null)}
      />

      {payoutTarget && (
        <ConfirmDialog
          open
          title={
            payoutTarget.payout_status === "failed"
              ? "Retry Payout"
              : payoutTarget.payout_status === "paid_out"
                ? "Collect More"
                : "Request Payout"
          }
          message={`Send the completed, non-refunded earnings from "${payoutTarget.title}" to ${
            payoutAccount
              ? `${payoutAccount.bank_code} ••••${payoutAccount.bank_account_number.slice(-4)}`
              : "your saved payout account"
          }? The amount is calculated automatically and any earlier payout is kept.`}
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
