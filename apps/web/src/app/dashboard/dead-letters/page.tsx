"use client";
import Link from "next/link";
import { useState } from "react";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Inbox,
  Loader2,
  RefreshCw,
  RotateCcw,
  XCircle,
} from "lucide-react";
import {
  dlqApi,
  type DeadLetter,
  type DeadLetterStatus,
} from "@/lib/admin-api";
import { DashboardSidebar } from "@/components/layout/sidebar";
import { useAuth } from "@/lib/auth-context";
import { toast } from "@/components/ui/toast";
import { fmtDateTime } from "@/lib/format";

const LIMIT = 25;

const STATUS_LABEL: Record<DeadLetterStatus, string> = {
  pending: "Menunggu",
  replayed: "Sudah di-replay",
  ignored: "Diabaikan",
};

const STATUS_BADGE: Record<DeadLetterStatus, string> = {
  pending: "badge-yellow",
  replayed: "badge-green",
  ignored: "badge-ink",
};

// Replaying these topics makes a service send another email. The backend
// allows it, so the page has to slow the operator down.
const SIDE_EFFECT_TOPICS = new Set([
  "ticket.issued",
  "event.cancelled",
  "refund.completed",
]);

type ConfirmAction = "replay" | "ignore" | null;

// Admin DLQ queue: every message that exhausted its retries, stored by the
// dlq-service. Replay publishes the stored payload back to its origin topic.
export default function DeadLettersPage() {
  const { user, hydrated, isAdmin } = useAuth();
  const queryClient = useQueryClient();

  const [status, setStatus] = useState<DeadLetterStatus | "">("pending");
  const [service, setService] = useState("");
  const [originTopic, setOriginTopic] = useState("");
  const [originDraft, setOriginDraft] = useState("");
  const [offset, setOffset] = useState(0);
  const [selectedID, setSelectedID] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<ConfirmAction>(null);

  const listQuery = useQuery({
    queryKey: ["deadLetters", status, service, originTopic, offset],
    queryFn: () =>
      dlqApi.list({
        status,
        service,
        origin_topic: originTopic,
        limit: LIMIT,
        offset,
      }),
    enabled: !!user && isAdmin,
    refetchInterval: 15000,
  });
  const rows = listQuery.data ?? [];

  const detailQuery = useQuery({
    queryKey: ["deadLetter", selectedID],
    queryFn: () => dlqApi.get(selectedID!),
    enabled: !!selectedID,
  });

  const selected = detailQuery.data ?? rows.find((r) => r.id === selectedID) ?? null;
  const risky = !!selected && SIDE_EFFECT_TOPICS.has(selected.origin_topic);

  const replayMutation = useMutation({
    mutationFn: (id: string) => dlqApi.replay(id),
    onSuccess: (dl) => {
      toast.success(`Dikirim ulang ke ${dl.origin_topic}`);
      setConfirm(null);
      queryClient.invalidateQueries({ queryKey: ["deadLetters"] });
      queryClient.invalidateQueries({ queryKey: ["deadLetter", dl.id] });
    },
    onError: (err: Error & { status?: number }) => {
      setConfirm(null);
      if (err.status === 409) {
        toast.info("Dead letter ini sudah diproses");
      } else {
        toast.error(err.message);
      }
    },
  });

  const ignoreMutation = useMutation({
    mutationFn: (id: string) => dlqApi.ignore(id),
    onSuccess: () => {
      toast.success("Dead letter diabaikan");
      setConfirm(null);
      queryClient.invalidateQueries({ queryKey: ["deadLetters"] });
      if (selectedID) {
        queryClient.invalidateQueries({ queryKey: ["deadLetter", selectedID] });
      }
    },
    onError: (err: Error & { status?: number }) => {
      setConfirm(null);
      if (err.status === 409) {
        toast.info("Dead letter ini sudah diproses");
      } else {
        toast.error(err.message);
      }
    },
  });

  function resetPage() {
    setOffset(0);
    setSelectedID(null);
    setConfirm(null);
  }

  function open(row: DeadLetter) {
    setSelectedID(row.id);
    setConfirm(null);
  }

  if (!hydrated) return null;
  if (!user) return null;
  if (!isAdmin) {
    return (
      <div className="max-w-2xl mx-auto py-20 text-center">
        <p className="text-[15px] font-bold text-[#16224A] mb-2">Halaman khusus admin</p>
        <p className="text-sm text-[#6E7B96] mb-4">Akun kamu tidak punya akses ke halaman ini.</p>
        <Link href="/dashboard" className="text-[#2450D9] text-sm font-bold hover:underline">
          Kembali ke dashboard &rarr;
        </Link>
      </div>
    );
  }

  return (
    <div className="max-w-6xl mx-auto flex flex-col lg:flex-row gap-8 items-start">
      <DashboardSidebar />

      <div className="flex-1 w-full min-w-0">
        <div className="flex items-start justify-between gap-3 mb-2">
          <h1 className="font-[family-name:var(--font-display)] text-4xl text-[#16224A]">
            Dead letters
          </h1>
          <button
            onClick={() => listQuery.refetch()}
            disabled={listQuery.isFetching}
            className="btn-outline text-xs px-3 py-1.5 inline-flex items-center gap-1.5"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${listQuery.isFetching ? "animate-spin" : ""}`} />
            Refresh
          </button>
        </div>
        <p className="text-[15px] text-[#6E7B96] mb-6">
          Pesan yang gagal diproses setelah semua percobaan. Replay mengirim ulang
          isi yang tersimpan ke topik asalnya.
        </p>

        <div className="card p-3 mb-5 flex flex-wrap items-end gap-3">
          <label className="flex flex-col gap-1">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Status
            </span>
            <select
              value={status}
              onChange={(e) => {
                setStatus(e.target.value as DeadLetterStatus | "");
                resetPage();
              }}
              className="input-field h-9 text-[13px] font-semibold"
            >
              <option value="">Semua</option>
              <option value="pending">Menunggu</option>
              <option value="replayed">Sudah di-replay</option>
              <option value="ignored">Diabaikan</option>
            </select>
          </label>

          <label className="flex flex-col gap-1">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Service
            </span>
            <select
              value={service}
              onChange={(e) => {
                setService(e.target.value);
                resetPage();
              }}
              className="input-field h-9 text-[13px] font-semibold"
            >
              <option value="">Semua</option>
              <option value="payment">payment</option>
              <option value="ticketing">ticketing</option>
              <option value="mail">mail</option>
            </select>
          </label>

          <label className="flex flex-col gap-1 min-w-[220px] flex-1">
            <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
              Topik asal
            </span>
            <input
              value={originDraft}
              onChange={(e) => setOriginDraft(e.target.value)}
              onBlur={() => {
                if (originDraft !== originTopic) {
                  setOriginTopic(originDraft);
                  resetPage();
                }
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  setOriginTopic(originDraft);
                  resetPage();
                }
              }}
              placeholder="payment.completed"
              className="input-field h-9 text-[13px] font-semibold"
            />
          </label>

          <button
            onClick={() => {
              setStatus("");
              setService("");
              setOriginTopic("");
              setOriginDraft("");
              resetPage();
            }}
            className="btn-outline h-9 text-xs px-3 py-1.5"
          >
            Reset
          </button>
        </div>

        {listQuery.isLoading && (
          <div className="card text-center py-10">
            <Loader2 className="w-5 h-5 text-[#C9D4E8] animate-spin mx-auto mb-2" />
            <p className="text-[#6E7B96] text-sm">Memuat dead letter...</p>
          </div>
        )}

        {listQuery.isError && (
          <div className="card text-center py-10">
            <p className="text-[#E05B4A] text-sm font-semibold">Gagal memuat dead letter</p>
            <button
              onClick={() => listQuery.refetch()}
              className="mt-2 text-[#2450D9] text-sm font-bold hover:underline"
            >
              Coba lagi
            </button>
          </div>
        )}

        {!listQuery.isLoading && !listQuery.isError && rows.length === 0 && (
          <div className="card text-center py-12">
            <Inbox className="w-8 h-8 text-[#C9D4E8] mx-auto mb-3" />
            <p className="text-[#6E7B96] text-sm">Tidak ada dead letter di filter ini</p>
          </div>
        )}

        {!listQuery.isLoading && !listQuery.isError && rows.length > 0 && (
          <div className="rounded-xl border border-[#E4EAF4] overflow-hidden bg-white">
            <div className="overflow-x-auto">
              <div className="grid grid-cols-[120px_1.2fr_1fr_70px_110px_70px] gap-3 items-center px-4 py-2.5 bg-[#F6F9FC] border-b border-[#E4EAF4] min-w-[760px]">
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Waktu</span>
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Asal</span>
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Error</span>
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Coba</span>
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">Status</span>
                <span className="text-[9.5px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] text-right">Aksi</span>
              </div>

              {rows.map((row) => (
                <div
                  key={row.id}
                  onClick={() => open(row)}
                  className={`grid grid-cols-[120px_1.2fr_1fr_70px_110px_70px] gap-3 items-center px-4 py-3.5 border-b border-[#E4EAF4] last:border-b-0 cursor-pointer min-w-[760px] hover:bg-[#FBFCFE] ${
                    selectedID === row.id ? "bg-[#F6F9FC]" : ""
                  }`}
                >
                  <span className="text-[11px] font-semibold text-[#6E7B96]">
                    {fmtDateTime(row.created_at)}
                  </span>

                  <div className="min-w-0">
                    <p className="truncate text-[12.5px] font-bold text-[#16224A]">
                      {row.origin_topic}
                    </p>
                    <p className="truncate text-[11px] font-semibold text-[#6E7B96]">
                      {row.service} · key {row.key || "—"}
                    </p>
                  </div>

                  <p className="truncate text-[11.5px] font-semibold text-[#B3362A]" title={row.error}>
                    {row.error || "—"}
                  </p>

                  <span className="text-right text-[12px] font-extrabold tabular-nums text-[#16224A]">
                    {row.attempts}
                  </span>

                  <span className={`badge justify-self-start ${STATUS_BADGE[row.status]}`}>
                    {STATUS_LABEL[row.status]}
                  </span>

                  <div className="flex justify-end">
                    <span className="text-[11px] font-bold text-[#2450D9]">Lihat</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {!listQuery.isLoading && !listQuery.isError && rows.length > 0 && (
          <div className="flex items-center justify-between mt-3 px-1">
            <p className="text-[11px] font-semibold text-[#9AA6BC]">
              Menampilkan {rows.length} baris
            </p>
            <div className="flex gap-2">
              <button
                onClick={() => {
                  setOffset(Math.max(0, offset - LIMIT));
                  setSelectedID(null);
                }}
                disabled={offset === 0}
                className="btn-outline text-xs px-3 py-1.5 disabled:opacity-40"
              >
                Sebelumnya
              </button>
              <button
                onClick={() => {
                  setOffset(offset + LIMIT);
                  setSelectedID(null);
                }}
                disabled={rows.length < LIMIT}
                className="btn-outline text-xs px-3 py-1.5 disabled:opacity-40"
              >
                Berikutnya
              </button>
            </div>
          </div>
        )}

        {selected && (
          <section className="card p-5 mt-6">
            <div className="flex items-start justify-between gap-3 mb-4">
              <div className="min-w-0">
                <p className="text-[10px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC]">
                  Detail dead letter
                </p>
                <h2 className="text-[16px] font-extrabold text-[#16224A] truncate">
                  {selected.origin_topic}
                </h2>
              </div>
              <div className="flex items-center gap-2">
                <span className={`badge ${STATUS_BADGE[selected.status]}`}>
                  {STATUS_LABEL[selected.status]}
                </span>
                <button
                  onClick={() => {
                    setSelectedID(null);
                    setConfirm(null);
                  }}
                  className="text-[11px] font-bold text-[#6E7B96] hover:text-[#16224A]"
                >
                  Tutup
                </button>
              </div>
            </div>

            <dl className="grid sm:grid-cols-[150px_1fr] gap-x-4 gap-y-2 text-[12px] mb-4">
              <dt className="font-bold text-[#9AA6BC]">Service</dt>
              <dd className="font-semibold text-[#16224A]">{selected.service}</dd>

              <dt className="font-bold text-[#9AA6BC]">Asal</dt>
              <dd className="font-semibold text-[#16224A] break-all">
                {selected.origin_topic} · partition {selected.origin_partition} · offset{" "}
                {selected.origin_offset}
              </dd>

              <dt className="font-bold text-[#9AA6BC]">DLQ</dt>
              <dd className="font-semibold text-[#16224A] break-all">
                {selected.dlq_topic} · partition {selected.dlq_partition} · offset{" "}
                {selected.dlq_offset}
              </dd>

              <dt className="font-bold text-[#9AA6BC]">Key</dt>
              <dd className="font-mono text-[11.5px] font-semibold text-[#16224A] break-all">
                {selected.key || "—"}
              </dd>

              <dt className="font-bold text-[#9AA6BC]">Percobaan</dt>
              <dd className="font-semibold text-[#16224A]">{selected.attempts}</dd>

              <dt className="font-bold text-[#9AA6BC]">Gagal pertama</dt>
              <dd className="font-semibold text-[#16224A]">
                {fmtDateTime(selected.first_failed_at)}
              </dd>

              {selected.replayed_at && (
                <>
                  <dt className="font-bold text-[#9AA6BC]">Terakhir replay</dt>
                  <dd className="font-semibold text-[#16224A]">
                    {fmtDateTime(selected.replayed_at)} · {selected.replayed_by || "admin"} ·{" "}
                    {selected.replay_count}x
                  </dd>
                </>
              )}
            </dl>

            {selected.error && (
              <div className="rounded-lg border border-[#F3C7C1] bg-[#FFF6F4] p-3 mb-4">
                <p className="text-[10px] font-extrabold uppercase tracking-[0.11em] text-[#B3362A] mb-1">
                  Error terakhir
                </p>
                <p className="text-[12px] font-semibold text-[#B3362A] break-words">
                  {selected.error}
                </p>
              </div>
            )}

            <div className="mb-4">
              <p className="text-[10px] font-extrabold uppercase tracking-[0.11em] text-[#9AA6BC] mb-1">
                Isi pesan
              </p>
              <pre className="max-h-64 overflow-auto rounded-lg border border-[#E4EAF4] bg-[#FBFCFE] p-3 text-[11.5px] leading-relaxed text-[#16224A]">
                {prettyPayload(selected.payload)}
              </pre>
            </div>

            {selected.status === "pending" && (
              <>
                {confirm === null && (
                  <div className="flex flex-wrap gap-2">
                    <button
                      onClick={() => setConfirm("replay")}
                      className="btn-accent text-xs px-3 py-1.5 inline-flex items-center gap-1.5"
                    >
                      <RotateCcw className="w-3.5 h-3.5" />
                      Replay
                    </button>
                    <button
                      onClick={() => setConfirm("ignore")}
                      className="btn-outline text-xs px-3 py-1.5 inline-flex items-center gap-1.5"
                    >
                      <XCircle className="w-3.5 h-3.5" />
                      Abaikan
                    </button>
                  </div>
                )}

                {confirm === "replay" && (
                  <div className="rounded-xl border border-[#FFD43B] bg-[#FFF9E6] p-3">
                    <p className="text-[12px] font-semibold text-[#8A6400]">
                      Kirim ulang pesan ini ke{" "}
                      <span className="font-extrabold">{selected.origin_topic}</span>?
                    </p>
                    {risky && (
                      <p className="mt-1 text-[11.5px] font-semibold text-[#B3362A]">
                        <AlertTriangle className="w-3.5 h-3.5 inline -mt-0.5 mr-1" />
                        Topik ini memicu email, jadi customer bisa menerima email duplikat.
                      </p>
                    )}
                    <div className="flex gap-2 mt-2.5">
                      <button
                        onClick={() => replayMutation.mutate(selected.id)}
                        disabled={replayMutation.isPending}
                        className="btn-accent text-xs px-3 py-1.5"
                      >
                        {replayMutation.isPending ? "Mengirim..." : "Ya, replay"}
                      </button>
                      <button
                        onClick={() => setConfirm(null)}
                        className="btn-outline text-xs px-3 py-1.5"
                      >
                        Batal
                      </button>
                    </div>
                  </div>
                )}

                {confirm === "ignore" && (
                  <div className="rounded-xl border border-[#E4EAF4] bg-[#F6F9FC] p-3">
                    <p className="text-[12px] font-semibold text-[#16224A]">
                      Tandai dead letter ini diabaikan? Pesannya tetap tersimpan di Kafka
                      sampai masa simpannya habis.
                    </p>
                    <div className="flex gap-2 mt-2.5">
                      <button
                        onClick={() => ignoreMutation.mutate(selected.id)}
                        disabled={ignoreMutation.isPending}
                        className="btn-accent text-xs px-3 py-1.5"
                      >
                        {ignoreMutation.isPending ? "Menyimpan..." : "Ya, abaikan"}
                      </button>
                      <button
                        onClick={() => setConfirm(null)}
                        className="btn-outline text-xs px-3 py-1.5"
                      >
                        Batal
                      </button>
                    </div>
                  </div>
                )}
              </>
            )}
          </section>
        )}
      </div>
    </div>
  );
}

function prettyPayload(payload?: string): string {
  if (!payload) return "—";
  try {
    return JSON.stringify(JSON.parse(payload), null, 2);
  } catch {
    return payload;
  }
}
