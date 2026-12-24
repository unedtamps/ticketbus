export interface User {
  id: string;
  email: string;
  name: string;
  role: "admin" | "eo" | "customer";
}

export interface AuthResponse {
  user?: User;
  access_token: string;
  expires_in: number;
  refresh_token?: string;
}

export type PayoutStatus =
  | "none"
  | "needs_proof"
  | "under_review"
  | "pending"
  | "paid_out"
  | "failed"
  | "rejected";

export type EventCategory =
  | "music"
  | "conference"
  | "workshop"
  | "sports"
  | "festival"
  | "theater"
  | "community"
  | "other";

export interface EventItem {
  id: string;
  reservations_open?: boolean;
  organizer_id: string;
  title: string;
  description: string;
  category?: EventCategory | string;
  image_url?: string;
  venue_name: string;
  venue_address: string;
  venue_capacity: number;
  start_at: string;
  end_at: string;
  status: string;
  created_at: string;
  updated_at: string;
  payout_status?: PayoutStatus;
  payout_amount_rupiah?: number;
  payout_requested_at?: string;
  payout_completed_at?: string;
  confirmed_revenue_rupiah?: number;
  complaints_count?: number;
  open_complaints_count?: number;
}

export interface PayoutAccount {
  bank_code: string;
  bank_account_number: string;
  bank_account_holder_name: string;
  created_at?: string;
  updated_at?: string;
}

export interface EventPayoutAttempt {
  event_id: string;
  attempt: number;
  status: PayoutStatus;
  amount_rupiah: number;
  bank_code?: string;
  bank_account_number?: string;
  bank_account_holder_name?: string;
  provider_ref?: string;
  failure_reason?: string;
  requested_at: string;
  completed_at?: string;
}

export interface EventPayout {
  event_id: string;
  status: PayoutStatus;
  amount_rupiah: number;
  collectable_rupiah?: number;
  attempts: number;
  attempts_list?: EventPayoutAttempt[];
  provider_ref?: string;
  failure_reason?: string;
  requested_at?: string;
  completed_at?: string;
  review_reasons?: string[];
  review_note?: string;
  open_complaints_count?: number;
  complaints?: EventComplaint[];
  evidence_submissions?: PayoutEvidenceSubmission[];
  hold_window_ends_at?: string;
  payout_eligible?: boolean;
}

export interface PayoutRequestResponse {
  attempt_id: string;
  event_id: string;
  attempt: number;
  status: "pending" | "needs_proof";
  review_reasons?: string[];
  requested_at: string;
}

export type ComplaintReason =
  | "event_not_held"
  | "cancelled_without_refund"
  | "misrepresentation"
  | "other";

export type ComplaintStatus = "open" | "dismissed" | "upheld";

export interface EventComplaint {
  id: string;
  event_id: string;
  booking_id: string;
  user_id: string;
  reason: ComplaintReason;
  description: string;
  status: ComplaintStatus;
  resolved_at?: string;
  created_at: string;
}

export interface PayoutEvidenceSubmission {
  id: string;
  attempt_id: string;
  event_id: string;
  round: number;
  clarification: string;
  image_urls: string[];
  admin_note?: string;
  submitted_at: string;
}

export interface MyComplaintResponse {
  complaint: EventComplaint | null;
  can_complain: boolean;
  window_opens_at: string;
  window_closes_at: string;
}

export interface TicketType {
  id: string;
  name: string;
  price_rupiah: number;
  quantity: number;
  available: number;
  max_per_order: number;
}

export interface EventDetail {
  event: EventItem;
  ticket_types: TicketType[];
}

export interface EventListResponse {
  events: EventItem[];
  total: number;
}

export interface OrganizerSummary {
  available_to_collect: number;
  confirmed_total: number;
  paid_out_total: number;
  collectable_events: number;
}

export interface OrganizerEventListResponse {
  events: EventItem[];
  next_cursor: string;
  summary: OrganizerSummary;
}

export interface ReservationResponse {
  booking_id: string;
  event_id: string;
  total_rupiah: number;
  status: string;
  expires_at: string;
}

export interface BookingItemResp {
  id: string;
  ticket_type_id: string;
  quantity: number;
  unit_price_rupiah: number;
  total_price: number;
  ticket_type_name?: string;
}

export interface BookingResponse {
  id: string;
  user_id: string;
  event_id: string;
  status: string;
  expires_at?: string;
  /** Last moment a payment can be started: expires_at minus the gateway's
   *  minimum session lifetime. The backend enforces the same boundary. */
  payment_deadline?: string;
  total_rupiah: number;
  payment_id: string;
  items: BookingItemResp[];
  created_at: string;
  event_title?: string;
  event_start_at?: string;
  event_venue?: string;
}

export interface TransactionResponse {
  id: string;
  booking_id: string;
  amount_rupiah: number;
  currency: string;
  status: string;
  refund_status?: string;
  payment_link_url?: string;
  expires_at?: string;
  created_at: string;
}

export type RefundStatus = "pending" | "processing" | "succeeded" | "failed";

export interface CustomerRefund {
  id: string;
  booking_id: string;
  event_id: string;
  amount_rupiah: number;
  currency: string;
  status: RefundStatus;
  failure_reason?: string;
  channel_code?: string;
  account_number?: string;
  has_account: boolean;
  created_at: string;
  processed_at?: string;
}

export interface PaymentStatusResponse {
  transaction_id: string;
  status: string;
  payment_link_url?: string;
  amount_rupiah: number;
  currency: string;
}

export interface InitiatePaymentResponse {
  transaction_id: string;
  payment_session_id: string;
  payment_link_url: string;
  amount_rupiah: number;
  currency: string;
  status: string;
  expires_at: string;
}
