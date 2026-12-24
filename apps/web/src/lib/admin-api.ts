import { api } from "./api-client";
import type { EventItem, EventPayout, PayoutStatus, RefundStatus } from "@/types";

export const adminApi = {
  listAll(status = "", limit = 20, offset = 0) {
    const qs = new URLSearchParams({ limit: String(limit), offset: String(offset) });
    if (status) qs.set("status", status);
    return api.get<{ events: EventItem[]; total: number }>(`/api/admin/events?${qs.toString()}`);
  },

  // Admin payout queue. status filters to one PayoutStatus; empty is all.
  listPayouts(status = "", limit = 50) {
    return api.get<AdminPayout[]>("/api/admin/payouts", {
      status,
      limit,
    });
  },

  // Full review detail for one event: complaints, evidence rounds and notes.
  getPayoutDetail(eventID: string) {
    return api.get<EventPayout>(`/api/admin/events/${eventID}/payout`);
  },

  approvePayout(eventID: string) {
    return api.post<{ status: string }>(`/api/admin/events/${eventID}/payout/approve`);
  },

  requestPayoutProof(eventID: string, note: string) {
    return api.post<{ status: string }>(`/api/admin/events/${eventID}/payout/request-proof`, { note });
  },

  rejectPayout(eventID: string, reason: string) {
    return api.post<{ status: string }>(`/api/admin/events/${eventID}/payout/reject`, { reason });
  },

  // Creates the next payout attempt for an event, reusing the organizer's
  // saved account. Only valid when the current attempt failed.
  retryPayout(eventID: string) {
    return api.post<void>(`/api/admin/events/${eventID}/payout/retry`);
  },
};

// AdminPayout is one row of the admin payout queue: the newest attempt of an
// event, with the review context the queue surfaces inline.
export interface AdminPayout {
  event_id: string;
  event_title: string;
  attempt: number;
  organizer_id: string;
  bank_code: string;
  bank_account_number: string;
  bank_account_holder_name: string;
  status: PayoutStatus;
  amount_rupiah: number;
  // What a retry would actually send. Zero means there is nothing left to pay,
  // so Retry is disabled (the backend rejects it too).
  collectable_rupiah: number;
  provider_ref?: string;
  failure_reason?: string;
  requested_at: string;
  completed_at?: string;
  review_reasons?: string[];
  review_note?: string;
  open_complaints_count?: number;
  evidence_count?: number;
}

export interface AdminRefund {
  id: string;
  booking_id: string;
  event_id: string;
  customer_email: string;
  amount_rupiah: number;
  currency: string;
  // Same four states customers see, but the admin table shows the raw value.
  status: RefundStatus;
  reason: string;
  provider_ref?: string;
  failure_reason?: string;
  // The destination itself is not in the admin payload — only whether the
  // customer registered one. Retry is impossible without it.
  has_destination: boolean;
  created_at: string;
  processed_at?: string;
}

export const adminRefundApi = {
  list(status = "", limit = 50) {
    const qs = new URLSearchParams({ limit: String(limit) });
    if (status) qs.set("status", status);
    return api.get<AdminRefund[]>(`/api/admin/refunds?${qs.toString()}`);
  },
  retry(id: string) {
    return api.post<void>(`/api/admin/refunds/${id}/retry`);
  },
};

export type DeadLetterStatus = "pending" | "replayed" | "ignored";

// DeadLetter is one row of the admin DLQ table. The payload is only present on
// the detail endpoint.
export interface DeadLetter {
  id: string;
  service: string;
  origin_topic: string;
  origin_partition: number;
  origin_offset: number;
  dlq_topic: string;
  dlq_partition: number;
  dlq_offset: number;
  key: string;
  error: string;
  attempts: number;
  first_failed_at: string;
  status: DeadLetterStatus;
  replay_count: number;
  replayed_at?: string;
  replayed_by?: string;
  created_at: string;
  payload?: string;
}

export interface DeadLetterQuery {
  status?: DeadLetterStatus | "";
  service?: string;
  origin_topic?: string;
  limit?: number;
  offset?: number;
}

export const dlqApi = {
  list(params: DeadLetterQuery = {}) {
    return api.get<DeadLetter[]>("/api/admin/dead-letters", {
      status: params.status ?? "",
      service: params.service ?? "",
      origin_topic: params.origin_topic ?? "",
      limit: params.limit ?? 25,
      offset: params.offset ?? 0,
    });
  },

  get(id: string) {
    return api.get<DeadLetter>(`/api/admin/dead-letters/${id}`);
  },

  // Publishes the stored payload back to its origin topic. The backend refuses
  // a row that is not pending.
  replay(id: string) {
    return api.post<DeadLetter>(`/api/admin/dead-letters/${id}/replay`);
  },

  ignore(id: string) {
    return api.post<{ status: string }>(`/api/admin/dead-letters/${id}/ignore`);
  },
};
