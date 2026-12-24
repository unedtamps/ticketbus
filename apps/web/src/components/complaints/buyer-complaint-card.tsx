"use client";

import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Loader2, MessageSquare, Send } from "lucide-react";
import { api } from "@/lib/api-client";
import { useAuth } from "@/lib/auth-context";
import { toast } from "@/components/ui/toast";
import { LocalTime } from "@/components/ui/local-time";
import { useNow } from "@/components/ui/countdown";
import {
  COMPLAINT_REASON_LABEL,
  COMPLAINT_STATUS_LABEL,
  complaintBadgeClass,
} from "@/lib/payout";
import type {
  ComplaintReason,
  EventComplaint,
  MyComplaintResponse,
} from "@/types";

const REASONS: ComplaintReason[] = [
  "event_not_held",
  "cancelled_without_refund",
  "misrepresentation",
  "other",
];

// Buyer-facing complaint box. It only appears once the post-event window has
// opened (or a complaint already exists), and the backend decides whether the
// caller actually has a confirmed booking to complain about.
export function BuyerComplaintCard({ eventID }: { eventID: string }) {
  const { user, isCustomer } = useAuth();
  const queryClient = useQueryClient();
  const now = useNow();
  const [reason, setReason] = useState<ComplaintReason>("event_not_held");
  const [description, setDescription] = useState("");

  const complaintQuery = useQuery({
    queryKey: ["myComplaint", eventID],
    queryFn: () => api.get<MyComplaintResponse>(`/api/events/${eventID}/complaints/mine`),
    enabled: !!user && isCustomer,
    retry: false,
  });

  const submitMutation = useMutation({
    mutationFn: () =>
      api.post<EventComplaint>(`/api/events/${eventID}/complaints`, {
        reason,
        description: description.trim(),
      }),
    onSuccess: () => {
      toast.success("Complaint submitted. The organizer's payout is held while it is reviewed.");
      setDescription("");
      queryClient.invalidateQueries({ queryKey: ["myComplaint", eventID] });
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const data = complaintQuery.data;
  if (!isCustomer || !data) return null;

  const opensAt = new Date(data.window_opens_at).getTime();
  const closesAt = new Date(data.window_closes_at).getTime();
  // now === 0 until the client clock starts; before that only a complaint or
  // an explicit can_complain renders, which keeps SSR stable.
  const windowOpen = now > 0 && now >= opensAt && now <= closesAt;

  if (!data.complaint && !data.can_complain && !windowOpen) return null;

  const complaint = data.complaint;

  return (
    <div className="card mt-6 space-y-3">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-[#FFF4CC] text-[#8A6400]">
            {complaint ? <MessageSquare className="h-4 w-4" /> : <AlertTriangle className="h-4 w-4" />}
          </span>
          <div>
            <p className="text-sm font-extrabold text-[#16224A]">
              {complaint ? "Your complaint" : "Something wrong with this event?"}
            </p>
            <p className="text-[11px] font-semibold text-[#6E7B96]">
              {complaint
                ? "Sent to the event review team"
                : "Complaints are open during the post-event window."}
            </p>
          </div>
        </div>
        {complaint && (
          <span className={`badge ${complaintBadgeClass(complaint.status)}`}>
            {COMPLAINT_STATUS_LABEL[complaint.status] ?? complaint.status}
          </span>
        )}
      </div>

      {complaint ? (
        <div className="rounded-lg border border-[#E4EAF4] bg-[#FBFCFE] px-3 py-2.5">
          <p className="text-[12px] font-extrabold text-[#16224A]">
            {COMPLAINT_REASON_LABEL[complaint.reason] ?? complaint.reason}
          </p>
          {complaint.description && (
            <p className="mt-1 text-[11.5px] font-semibold leading-relaxed text-[#6E7B96]">
              {complaint.description}
            </p>
          )}
          <p className="mt-1.5 text-[10px] font-bold uppercase tracking-[0.06em] text-[#9AA6BC]">
            <LocalTime iso={complaint.created_at} format="short" />
            {complaint.resolved_at ? (
              <>
                {" "}· Resolved <LocalTime iso={complaint.resolved_at} format="short" />
              </>
            ) : null}
          </p>
          {complaint.status === "open" && (
            <p className="mt-1.5 text-[11px] font-semibold text-[#8A6400]">
              The organizer&apos;s payout is held until this is reviewed.
            </p>
          )}
        </div>
      ) : data.can_complain ? (
        <>
          <div>
            <label className="mb-1 block text-[10px] font-extrabold uppercase tracking-[0.08em] text-[#6E7B96]">
              What happened?
            </label>
            <select
              value={reason}
              onChange={(e) => setReason(e.target.value as ComplaintReason)}
              className="input-field"
            >
              {REASONS.map((r) => (
                <option key={r} value={r}>
                  {COMPLAINT_REASON_LABEL[r]}
                </option>
              ))}
            </select>
          </div>
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={3}
            className="input-field"
            placeholder="Tell us what went wrong. Include dates, what you paid and what you expected…"
          />
          <div className="flex items-center justify-between gap-3">
            <p className="text-[10.5px] font-semibold text-[#9AA6BC]">
              Window closes <LocalTime iso={data.window_closes_at} format="datetime" />
            </p>
            <button
              type="button"
              onClick={() => submitMutation.mutate()}
              disabled={description.trim().length === 0 || submitMutation.isPending}
              className="btn-accent text-xs disabled:cursor-not-allowed"
            >
              {submitMutation.isPending ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin" /> Submitting…
                </>
              ) : (
                <>
                  <Send className="h-3.5 w-3.5" /> Submit complaint
                </>
              )}
            </button>
          </div>
        </>
      ) : (
        <p className="text-[11.5px] font-semibold leading-relaxed text-[#6E7B96]">
          The complaint window closes{" "}
          <LocalTime iso={data.window_closes_at} format="datetime" />. Only buyers
          with a confirmed booking can file a complaint.
        </p>
      )}
    </div>
  );
}
