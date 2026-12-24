"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FileImage, ImagePlus, Loader2, Send, X } from "lucide-react";
import { api } from "@/lib/api-client";
import { toast } from "@/components/ui/toast";
import type { PayoutEvidenceSubmission } from "@/types";

const MAX_IMAGES = 5;

interface ProofUploadFormProps {
  eventID: string;
  /** The admin's clarification note, shown above the textarea as context. */
  hint?: string;
  onSubmitted?: () => void;
}

// Organizer's answer to a "needs proof" verdict: one clarification text plus
// 1-5 images, sent as multipart/form-data to /api/events/{id}/payout/proof.
export function ProofUploadForm({ eventID, hint, onSubmitted }: ProofUploadFormProps) {
  const queryClient = useQueryClient();
  const inputRef = useRef<HTMLInputElement>(null);
  const [clarification, setClarification] = useState("");
  const [images, setImages] = useState<File[]>([]);

  const previews = useMemo(
    () => images.map((file) => ({ file, url: URL.createObjectURL(file) })),
    [images],
  );

  useEffect(() => {
    return () => previews.forEach((p) => URL.revokeObjectURL(p.url));
  }, [previews]);

  const mutation = useMutation({
    mutationFn: async () => {
      const fd = new FormData();
      fd.append("clarification", clarification.trim());
      images.forEach((img) => fd.append("images", img));
      return api.postForm<PayoutEvidenceSubmission>(`/api/events/${eventID}/payout/proof`, fd);
    },
    onSuccess: () => {
      toast.success("Proof submitted for review.");
      setClarification("");
      setImages([]);
      queryClient.invalidateQueries({ queryKey: ["payoutHistory", eventID] });
      queryClient.invalidateQueries({ queryKey: ["myEvents"] });
      onSubmitted?.();
    },
    onError: (err: Error) => toast.error(err.message),
  });

  function addFiles(list: FileList | null) {
    if (!list) return;
    const incoming = Array.from(list);
    const valid = incoming.filter((f) => f.type.startsWith("image/"));
    if (valid.length !== incoming.length) {
      toast.error("Only image files can be submitted as proof.");
    }
    const combined = [...images, ...valid];
    if (combined.length > MAX_IMAGES) {
      toast.error(`At most ${MAX_IMAGES} images per submission.`);
    }
    setImages(combined.slice(0, MAX_IMAGES));
    if (inputRef.current) inputRef.current.value = "";
  }

  function removeImage(index: number) {
    setImages((prev) => prev.filter((_, i) => i !== index));
  }

  const valid = clarification.trim().length > 0 && images.length >= 1 && images.length <= MAX_IMAGES;

  return (
    <div className="rounded-xl border border-[#FFD43B] bg-[#FFFDF5] p-3.5">
      <div className="mb-2 flex items-center gap-2">
        <span className="flex h-7 w-7 items-center justify-center rounded-lg bg-[#FFF4CC] text-[#8A6400]">
          <FileImage className="h-3.5 w-3.5" />
        </span>
        <div>
          <p className="text-[13px] font-extrabold text-[#16224A]">More proof needed</p>
          <p className="text-[11px] font-semibold text-[#6E7B96]">
            Explain the situation and attach 1&ndash;{MAX_IMAGES} images.
          </p>
        </div>
      </div>

      {hint && (
        <p className="mb-2 rounded-lg bg-white/70 px-2.5 py-2 text-[11.5px] font-semibold leading-relaxed text-[#3D4A66] border border-[#E4EAF4]">
          <span className="font-extrabold text-[#8A6400]">Admin: </span>
          {hint}
        </p>
      )}

      <label className="mb-1 block text-[10px] font-extrabold uppercase tracking-[0.08em] text-[#6E7B96]">
        Clarification
      </label>
      <textarea
        value={clarification}
        onChange={(e) => setClarification(e.target.value)}
        rows={3}
        className="input-field bg-white"
        placeholder="e.g. The event ran as scheduled; here is the venue log and the stage photo…"
      />

      <div className="mt-2.5 flex items-center justify-between gap-2">
        <span className="text-[10.5px] font-bold text-[#9AA6BC]">
          {images.length}/{MAX_IMAGES} images
        </span>
        <button
          type="button"
          onClick={() => inputRef.current?.click()}
          disabled={images.length >= MAX_IMAGES}
          className="inline-flex items-center gap-1.5 rounded-lg border border-[#C9D4E8] bg-white px-2.5 py-1.5 text-[11px] font-extrabold text-[#2450D9] transition-colors hover:bg-[#F0F5FF] disabled:cursor-not-allowed disabled:opacity-40"
        >
          <ImagePlus className="h-3.5 w-3.5" />
          Add images
        </button>
        <input
          ref={inputRef}
          type="file"
          accept="image/jpeg,image/png,image/webp"
          multiple
          className="hidden"
          onChange={(e) => addFiles(e.target.files)}
        />
      </div>

      {previews.length > 0 && (
        <div className="mt-2 grid grid-cols-5 gap-1.5">
          {previews.map((p, i) => (
            <div
              key={`${p.file.name}-${i}`}
              className="group relative aspect-square overflow-hidden rounded-md border border-[#E4EAF4] bg-white"
            >
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={p.url} alt={p.file.name} className="h-full w-full object-cover" />
              <button
                type="button"
                onClick={() => removeImage(i)}
                aria-label={`Remove ${p.file.name}`}
                className="absolute right-0.5 top-0.5 flex h-4.5 w-4.5 items-center justify-center rounded-full bg-[#16224A]/80 text-white transition-colors hover:bg-[#16224A]"
              >
                <X className="h-2.5 w-2.5" />
              </button>
            </div>
          ))}
        </div>
      )}

      <button
        type="button"
        onClick={() => mutation.mutate()}
        disabled={!valid || mutation.isPending}
        className="btn-accent mt-3 w-full text-xs disabled:cursor-not-allowed"
      >
        {mutation.isPending ? (
          <>
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            Submitting…
          </>
        ) : (
          <>
            <Send className="h-3.5 w-3.5" />
            Submit proof
          </>
        )}
      </button>
      {!valid && (
        <p className="mt-1.5 text-center text-[10px] font-semibold text-[#9AA6BC]">
          Write a clarification and attach at least one image to submit.
        </p>
      )}
    </div>
  );
}
