"use client";

import { useState } from "react";
import { FileImage, X } from "lucide-react";
import { LocalTime } from "@/components/ui/local-time";
import type { PayoutEvidenceSubmission } from "@/types";
import { SectionLabel } from "./payout-bits";

// Proof rounds an organizer submitted, newest round first. Each round keeps
// its clarification text, its 1-5 images and whatever the admin noted on it.
export function EvidenceHistory({
  submissions,
  emptyLabel = "No proof submitted yet.",
}: {
  submissions?: PayoutEvidenceSubmission[];
  emptyLabel?: string;
}) {
  const [lightbox, setLightbox] = useState<string | null>(null);
  const rows = [...(submissions ?? [])].sort((a, b) => b.round - a.round);

  return (
    <div>
      <SectionLabel>Proof submissions</SectionLabel>
      {rows.length === 0 ? (
        <p className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[#9AA6BC]">
          <FileImage className="h-3.5 w-3.5" />
          {emptyLabel}
        </p>
      ) : (
        <div className="space-y-3">
          {rows.map((sub) => (
            <div
              key={sub.id}
              className="rounded-xl border border-[#E4EAF4] bg-white px-3 py-3"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 rounded-md bg-[#E7EEFF] px-1.5 py-1 text-[9.5px] font-extrabold uppercase tracking-[0.06em] text-[#2450D9]">
                  Round {sub.round}
                </span>
                <span className="text-[10px] font-bold uppercase tracking-[0.06em] text-[#9AA6BC]">
                  <LocalTime iso={sub.submitted_at} format="datetime" />
                </span>
              </div>

              <p className="mt-2 whitespace-pre-wrap text-[12px] font-semibold leading-relaxed text-[#3D4A66]">
                {sub.clarification}
              </p>

              {sub.image_urls.length > 0 && (
                <div className="mt-2 grid grid-cols-5 gap-1.5">
                  {sub.image_urls.map((url, i) => (
                    <button
                      key={`${url}-${i}`}
                      type="button"
                      onClick={() => setLightbox(url)}
                      className="aspect-square overflow-hidden rounded-md border border-[#E4EAF4] bg-[#F6F9FC] transition-colors hover:border-[#2450D9]"
                      aria-label={`Open proof image ${i + 1}`}
                    >
                      {/* eslint-disable-next-line @next/next/no-img-element */}
                      <img
                        src={url}
                        alt={`Proof ${sub.round}.${i + 1}`}
                        className="h-full w-full object-cover"
                      />
                    </button>
                  ))}
                </div>
              )}

              {sub.admin_note && (
                <div className="mt-2 rounded-lg bg-[#FFF4CC]/50 px-2.5 py-2">
                  <p className="text-[9px] font-extrabold uppercase tracking-[0.08em] text-[#8A6400]">
                    Admin note
                  </p>
                  <p className="mt-0.5 text-[11.5px] font-semibold leading-relaxed text-[#3D4A66]">
                    {sub.admin_note}
                  </p>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {lightbox && (
        <div
          className="fixed inset-0 z-[70] flex items-center justify-center bg-[#16224A]/70 p-6 backdrop-blur-sm"
          onClick={() => setLightbox(null)}
          role="dialog"
          aria-modal="true"
          aria-label="Proof image"
        >
          <button
            type="button"
            onClick={() => setLightbox(null)}
            aria-label="Close image"
            className="absolute right-4 top-4 flex h-9 w-9 items-center justify-center rounded-full bg-white text-[#16224A] shadow-lg"
          >
            <X className="h-4 w-4" />
          </button>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src={lightbox}
            alt="Proof"
            onClick={(e) => e.stopPropagation()}
            className="max-h-full max-w-full rounded-xl bg-white object-contain shadow-2xl"
          />
        </div>
      )}
    </div>
  );
}
