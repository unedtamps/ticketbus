"use client";

import { useQuery } from "@tanstack/react-query";
import { Loader2, MessageSquare } from "lucide-react";
import { api } from "@/lib/api-client";
import { ComplaintList } from "@/components/payouts/complaint-list";
import type { EventComplaint } from "@/types";

// Buyer complaints filed against one event, shown to the organizer who owns it
// (and to admins). Strictly read-only: complaints are resolved during payout
// review, never from this card.
export function EventComplaintsCard({ eventID }: { eventID: string }) {
  const complaintsQuery = useQuery({
    queryKey: ["eventComplaints", eventID],
    queryFn: () => api.get<EventComplaint[]>(`/api/events/${eventID}/complaints`),
    retry: false,
  });

  const complaints = complaintsQuery.data ?? [];
  const openCount = complaints.filter((c) => c.status === "open").length;

  return (
    <section id="complaints" className="card mt-4 p-4 space-y-3 scroll-mt-24">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-[#E7EEFF] text-[#2450D9]">
            <MessageSquare className="h-4 w-4" />
          </span>
          <p className="text-sm font-extrabold text-[#16224A]">Buyer complaints</p>
        </div>
        {openCount > 0 && (
          <span className="badge bg-[#FFF4CC] text-[#8A6400]">{openCount} open</span>
        )}
      </div>

      {complaintsQuery.isLoading ? (
        <p className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[#9AA6BC]">
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
          Loading…
        </p>
      ) : complaintsQuery.isError ? (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-[11.5px] font-semibold text-[#6E7B96]">
            Could not load complaints.
          </p>
          <button
            type="button"
            onClick={() => complaintsQuery.refetch()}
            disabled={complaintsQuery.isFetching}
            className="rounded-lg border border-[#E4EAF4] bg-white px-2.5 py-1 text-[11px] font-extrabold text-[#2450D9] transition-colors duration-150 hover:border-[#C9D4E8] hover:bg-[#F0F5FF] disabled:opacity-50"
          >
            {complaintsQuery.isFetching ? "Retrying…" : "Try again"}
          </button>
        </div>
      ) : (
        <ComplaintList
          complaints={complaints}
          hideHeader
          emptyLabel="No complaints yet."
        />
      )}
    </section>
  );
}
