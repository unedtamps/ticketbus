"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import Link from "next/link";
import { api } from "@/lib/api-client";
import { useAuth } from "@/lib/auth-context";
import { DashboardSidebar } from "@/components/layout/sidebar";
import { AdminDashboardOverview } from "@/components/events/admin-dashboard-overview";
import { EoDashboardOverview } from "@/components/events/eo-dashboard-overview";
import {
  History,
  ShoppingBag,
  CreditCard,
  ArrowRight,
  ChevronRight,
  Loader2,
} from "lucide-react";
import { fmtIDR } from "@/lib/format";
import { REFUND_STATUS_LABEL, refundBadgeStyle, channelLabel, maskedAccount } from "@/lib/refund";
import { LocalTime } from "@/components/ui/local-time";
import type { CustomerRefund, TransactionResponse } from "@/types";

interface BookingItem {
  ticket_type_id: string;
  quantity: number;
  unit_price_rupiah: number;
  ticket_type_name?: string;
}

interface Booking {
  id: string;
  event_id: string;
  status: string;
  total_rupiah: number;
  created_at: string;
  items: BookingItem[];
  // Joined in by GET /api/bookings so the buyer can see what they bought.
  event_title?: string;
  event_start_at?: string;
  event_venue?: string;
}

export default function DashboardPage() {
  const { user, hydrated, isAdmin, isEO, isCustomer } = useAuth();

  // Which customer booking row is expanded to show its ticket breakdown.
  const [expandedBooking, setExpandedBooking] = useState<string | null>(null);

  const bookingsQuery = useQuery({
    queryKey: ["bookings"],
    queryFn: () => api.get<Booking[]>("/api/bookings"),
    enabled: !!user && isCustomer,
  });

  const transactionsQuery = useQuery({
    queryKey: ["transactions"],
    queryFn: () => api.get<TransactionResponse[]>("/api/payments"),
    enabled: !!user && isCustomer,
  });

  // Refund ledger lives in the payment service — this is the only view of it.
  const refundsQuery = useQuery({
    queryKey: ["myRefunds"],
    queryFn: () => api.get<CustomerRefund[]>("/api/refunds"),
    enabled: !!user && isCustomer,
  });

  if (!hydrated) return null;
  if (!user) return null;

  const bookings = bookingsQuery.data || [];
  const transactions = transactionsQuery.data || [];
  const refunds = refundsQuery.data || [];

  return (
    <div className="flex gap-8 items-start">
      <DashboardSidebar />

      <main className="flex-1 min-w-0">
        {/* Header (EO and admin overviews render their own headers) */}
        {!isEO && !isAdmin && (
          <div id="dash-eo-top" className="mb-10 scroll-mt-24">
            <p className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
              Dashboard
            </p>
            <p className="text-[#6E7B96] text-sm flex items-center gap-2">
              {user.name}
              <span className="badge badge-ink">{user.role}</span>
            </p>
          </div>
        )}

        {isAdmin && <AdminDashboardOverview userName={user.name} />}

        {isEO && <EoDashboardOverview userName={user.name} />}

        {isCustomer && (
          <>
            <div className="grid gap-4 sm:grid-cols-2 mb-10 fade-up">
              <div className="card flex items-center gap-4 p-4">
                <span className="icon-tile"><ShoppingBag className="w-5 h-5" /></span>
                <div>
                  <p className="text-sm font-bold text-[#16224A]">My Tickets</p>
                  <p className="text-xs font-semibold text-[#6E7B96]">
                    {bookings.length} booking{bookings.length !== 1 ? "s" : ""}
                  </p>
                </div>
              </div>
              <div className="card flex items-center gap-4 p-4">
                <span className="icon-tile"><CreditCard className="w-5 h-5" /></span>
                <div>
                  <p className="text-sm font-bold text-[#16224A]">Payments</p>
                  <p className="text-xs font-semibold text-[#6E7B96]">
                    {transactions.length} transaction{transactions.length !== 1 ? "s" : ""}
                  </p>
                </div>
              </div>
            </div>

            <div className="flex items-center justify-between gap-4 mb-4">
              <p id="dash-tickets" className="font-[family-name:var(--font-display)] text-xl text-[#16224A] scroll-mt-24">
                My Tickets
              </p>
              <p className="text-[11.5px] font-semibold text-[#9AA6BC]">
                Tap a row to see the tickets
              </p>
            </div>

            {bookingsQuery.isLoading && (
              <div className="card text-center py-10">
                <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
                <p className="text-[#6E7B96] text-sm">Loading tickets...</p>
              </div>
            )}

            {!bookingsQuery.isLoading && bookings.length === 0 && (
              <div className="card text-center py-12">
                <ShoppingBag className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
                <p className="text-[#6E7B96] text-sm mb-2">No bookings yet</p>
                <Link href="/" className="text-[#2450D9] text-sm font-bold hover:underline">
                  Browse events &rarr;
                </Link>
              </div>
            )}

            {!bookingsQuery.isLoading && bookings.length > 0 && (
              <div className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white">
                <div className="grid grid-cols-[1fr_120px_140px_44px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Event</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Date</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Total</span>
                  <span />
                </div>

                {bookings.map(b => {
                  const isOpen = expandedBooking === b.id;
                  const ticketCount = b.items.reduce((n, i) => n + i.quantity, 0);
                  return (
                    <div key={b.id} className="border-b border-[#E4EAF4] last:border-b-0">
                      <button
                        onClick={() => setExpandedBooking(isOpen ? null : b.id)}
                        aria-expanded={isOpen}
                        className="grid w-full grid-cols-[1fr_120px_140px_44px] gap-3 items-center px-4 py-3.5 text-left transition-colors hover:bg-[#FCFDFF]"
                      >
                        <div className="min-w-0">
                          <p className="truncate text-sm font-extrabold text-[#16224A]">
                            {b.event_title || `Booking ${b.id.slice(0, 8)}`}
                          </p>
                          <p className="mt-0.5 truncate text-[11.5px] font-semibold text-[#6E7B96]">
                            {b.event_venue || "—"} &middot; {ticketCount} ticket{ticketCount === 1 ? "" : "s"}
                          </p>
                        </div>
                        <div className="text-[11.5px] font-semibold text-[#6E7B96]">
                          {b.event_start_at
                            ? <LocalTime iso={b.event_start_at} format="short" />
                            : <LocalTime iso={b.created_at} format="short" />}
                        </div>
                        <div className="text-right">
                          <p className="text-[13px] font-extrabold tabular-nums text-[#16224A]">{fmtIDR(b.total_rupiah)}</p>
                          <span className={`badge mt-1 ${
                            b.status === "confirmed" ? "badge-green" :
                            b.status === "pending" ? "badge-yellow" : "badge-red"
                          }`}>{b.status}</span>
                        </div>
                        <ChevronRight className={`w-4 h-4 justify-self-center text-[#9AA6BC] transition-transform duration-200 ${isOpen ? "rotate-90" : ""}`} />
                      </button>

                      {isOpen && (
                        <div className="px-4 pb-4">
                          <div className="rounded-lg bg-[#FBFCFE] border border-[#E4EAF4] p-3 space-y-2">
                            <div className="flex items-center justify-between">
                              <p className="text-[10px] font-extrabold uppercase tracking-[0.1em] text-[#9AA6BC]">Booking ID</p>
                              <p className="font-mono text-[11px] font-semibold text-[#3D4A66]">{b.id}</p>
                            </div>
                            {b.items.length === 0 ? (
                              <p className="text-xs text-[#6E7B96]">No ticket items recorded.</p>
                            ) : (
                              b.items.map((item, i) => (
                                <div key={i} className="flex items-center justify-between gap-3 border-t border-[#E4EAF4] pt-2 first:border-0 first:pt-0">
                                  <div className="min-w-0">
                                    <p className="truncate text-xs font-bold text-[#16224A]">
                                      {item.ticket_type_name || "Ticket"}
                                    </p>
                                    <p className="text-[11px] font-semibold text-[#6E7B96]">
                                      {item.quantity} &times; {fmtIDR(item.unit_price_rupiah)}
                                    </p>
                                  </div>
                                  <p className="text-xs font-extrabold tabular-nums text-[#16224A]">
                                    {fmtIDR(item.unit_price_rupiah * item.quantity)}
                                  </p>
                                </div>
                              ))
                            )}
                            {b.status === "pending" && (
                              <Link
                                href={`/checkout/${b.id}`}
                                className="btn-accent mt-1 flex w-full items-center justify-center gap-1.5 text-xs"
                              >
                                Continue checkout
                                <ArrowRight className="w-3 h-3" />
                              </Link>
                            )}
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            <div className="flex items-center justify-between gap-4 mb-4 mt-12">
              <p id="dash-payments" className="font-[family-name:var(--font-display)] text-xl text-[#16224A] scroll-mt-24">
                Payments
              </p>
              <p className="text-[11.5px] font-semibold text-[#9AA6BC]">Newest first</p>
            </div>

            {transactionsQuery.isLoading && (
              <div className="card text-center py-10">
                <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
                <p className="text-[#6E7B96] text-sm">Loading payments...</p>
              </div>
            )}

            {!transactionsQuery.isLoading && transactions.length === 0 && (
              <div className="card text-center py-12">
                <CreditCard className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
                <p className="text-[#6E7B96] text-sm">No payment history yet</p>
              </div>
            )}

            {!transactionsQuery.isLoading && transactions.length > 0 && (
              <div className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white">
                <div className="grid grid-cols-[1fr_140px_120px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Transaction</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Date</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Amount</span>
                </div>
                {transactions.map(t => (
                  <div key={t.id} className="grid grid-cols-[1fr_140px_120px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0">
                    <div className="min-w-0">
                      <p className="truncate font-mono text-[11.5px] font-semibold text-[#16224A]">{t.id}</p>
                      <span className={`badge mt-1 ${
                        t.status === "completed" ? "badge-green" :
                        t.status === "expired" ? "badge-red" :
                        t.status === "pending" || t.status === "initiated" ? "badge-yellow" : "badge-ink"
                      }`}>{t.status}</span>
                    </div>
                    <div className="text-[11.5px] font-semibold text-[#6E7B96]">
                      <LocalTime iso={t.created_at} format="short" />
                    </div>
                    <p className="text-right text-[13px] font-extrabold tabular-nums text-[#16224A]">
                      {fmtIDR(t.amount_rupiah)}
                    </p>
                  </div>
                ))}
              </div>
            )}

            <div className="flex items-center justify-between gap-4 mb-4 mt-12">
              <p id="dash-refunds" className="font-[family-name:var(--font-display)] text-xl text-[#16224A] scroll-mt-24">
                Refunds
              </p>
              <p className="text-[11.5px] font-semibold text-[#9AA6BC]">Newest first</p>
            </div>

            {refundsQuery.isLoading && (
              <div className="card text-center py-10">
                <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
                <p className="text-[#6E7B96] text-sm">Loading refunds...</p>
              </div>
            )}

            {refundsQuery.isError && (
              <div className="card text-center py-10">
                <p className="text-[#E05B4A] text-sm font-semibold">Could not load refunds</p>
                <button
                  onClick={() => refundsQuery.refetch()}
                  className="mt-2 text-[#2450D9] text-sm font-bold hover:underline"
                >
                  Try again
                </button>
              </div>
            )}

            {!refundsQuery.isLoading && !refundsQuery.isError && refunds.length === 0 && (
              <div className="card text-center py-12">
                <History className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
                <p className="text-[#6E7B96] text-sm">No refunds. Nothing to return.</p>
              </div>
            )}

            {!refundsQuery.isLoading && !refundsQuery.isError && refunds.length > 0 && (
              <div className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white">
                <div className="grid grid-cols-[1fr_150px_120px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4]">
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Refund</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Tujuan</span>
                  <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Amount</span>
                </div>
                {refunds.map(r => {
                  // The status is always the badge: a refund waiting on a
                  // destination is still "pending", and that is what the
                  // customer needs to see. The missing account is a separate
                  // hint in the destination column.
                  return (
                    <div key={r.id} className="grid grid-cols-[1fr_150px_120px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0">
                      <div className="min-w-0">
                        <p className="truncate font-mono text-[11.5px] font-semibold text-[#16224A]">{r.id}</p>
                        <span className="badge mt-1" style={refundBadgeStyle(r.status)}>
                          {REFUND_STATUS_LABEL[r.status]}
                        </span>
                        {r.status === "failed" && r.failure_reason && (
                          <p className="mt-1 text-[10.5px] font-semibold text-[#E05B4A]">
                            {r.failure_reason}
                          </p>
                        )}
                        {!r.has_account && r.status !== "succeeded" && r.status !== "failed" && (
                          <p className="mt-1 text-[10.5px] font-semibold text-[#8A6400]">
                            Rekening refund belum diatur
                          </p>
                        )}
                      </div>
                      <div className="text-[11.5px] font-semibold text-[#6E7B96]">
                        {r.has_account ? (
                          <>
                            <p className="text-[11px] font-extrabold text-[#3D4A66]">{channelLabel(r.channel_code)}</p>
                            <p className="font-mono text-[10.5px]">{maskedAccount(r.account_number)}</p>
                          </>
                        ) : (
                          <Link href="/dashboard/refund-account" className="text-[#2450D9] hover:underline">
                            Atur rekening
                          </Link>
                        )}
                      </div>
                      <p className="text-right text-[13px] font-extrabold tabular-nums text-[#16224A]">
                        {fmtIDR(r.amount_rupiah)}
                      </p>
                    </div>
                  );
                })}
              </div>
            )}
          </>
        )}
      </main>
    </div>
  );
}
