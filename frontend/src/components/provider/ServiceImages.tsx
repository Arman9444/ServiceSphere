"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Trash2, Upload } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Listing, ListingImage } from "@/lib/api/types";
import { formatBytes } from "@/lib/format";
import { Button, IconButton } from "@/components/ui/Button";
import { Panel } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input } from "@/components/ui/Field";
import { useToast } from "@/components/ui/Toast";
import { SERVICES_KEY } from "./ServicesList";

const MAX_BYTES = 5 * 1024 * 1024;
const MAX_IMAGES = 8;
const TYPES = ["image/jpeg", "image/png", "image/webp"];

/** Upload / delete service photos (POST|DELETE /provider/services/{id}/images). */
export function ServiceImages({ listing }: { listing: Listing }) {
  const qc = useQueryClient();
  const toast = useToast();
  const inputRef = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [alt, setAlt] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [toDelete, setToDelete] = useState<ListingImage | null>(null);
  const images = listing.images ?? [];
  const full = images.length >= MAX_IMAGES;

  useEffect(() => {
    if (!file) return;
    const url = URL.createObjectURL(file);
    // eslint-disable-next-line react-hooks/set-state-in-effect -- object URL must be created and revoked alongside the file
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [file]);

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["provider", "service", listing.id] });
    qc.invalidateQueries({ queryKey: SERVICES_KEY });
  };

  const upload = useMutation({
    mutationFn: async () => {
      const form = new FormData();
      form.append("file", file!);
      form.append("alt_text", alt.trim());
      return (await api.upload<ListingImage>(`/provider/services/${listing.id}/images`, form)).data;
    },
    onSuccess: () => {
      toast.success("Photo added");
      setFile(null);
      setPreview(null);
      setAlt("");
      if (inputRef.current) inputRef.current.value = "";
      refresh();
    },
    onError: (e) => setErr(errorMessage(e)),
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/provider/services/${listing.id}/images/${id}`),
    onSuccess: () => {
      toast.success("Photo removed");
      setToDelete(null);
      refresh();
    },
    onError: (e) => toast.error("Couldn’t remove the photo", errorMessage(e)),
  });

  const pick = (f: File | undefined) => {
    setErr(null);
    if (!f) return;
    if (!TYPES.includes(f.type)) return setErr("Use a JPEG, PNG or WebP image.");
    if (f.size > MAX_BYTES) return setErr(`That file is ${formatBytes(f.size)} — the limit is 5 MB.`);
    setFile(f);
  };

  return (
    <Panel eyebrow={`${images.length}/${MAX_IMAGES} photos`} title="Photos" id="photos">
      {images.length > 0 ? (
        <ul className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {images.map((img, i) => (
            <li key={img.id} className="group relative overflow-hidden rounded-xl border border-line bg-paper-2">
              {/* eslint-disable-next-line @next/next/no-img-element -- served through the /uploads rewrite */}
              <img src={img.url} alt={img.alt_text || listing.title} className="aspect-[4/3] w-full object-cover" />
              {i === 0 && <span className="absolute left-2 top-2 rounded-full bg-ink/80 px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider text-paper">Cover</span>}
              <div className="flex items-center justify-between gap-1 px-2 py-1.5">
                <p className="truncate text-xs text-muted" title={img.alt_text}>
                  {img.alt_text || <span className="text-brick">No alt text</span>}
                </p>
                <IconButton label="Delete photo" onClick={() => setToDelete(img)} className="h-7 w-7 hover:text-brick">
                  <Trash2 size={14} />
                </IconButton>
              </div>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted">No photos yet. Real photos of your work or workshop build trust — the first photo is used as the cover.</p>
      )}

      {!full ? (
        <form
          className="mt-5 grid gap-4 border-t border-line pt-5 sm:grid-cols-[180px_1fr]"
          onSubmit={(e) => {
            e.preventDefault();
            setErr(null);
            if (!file) return setErr("Choose a photo first.");
            if (alt.trim().length < 3) return setErr("Describe the photo in a few words (alt text) for people using screen readers.");
            upload.mutate();
          }}
        >
          <button
            type="button"
            onClick={() => inputRef.current?.click()}
            className="flex aspect-[4/3] items-center justify-center overflow-hidden rounded-xl border border-dashed border-line-strong bg-paper hover:border-jade"
            aria-label={file ? `Change photo (${file.name})` : "Choose a photo"}
          >
            {preview ? (
              // eslint-disable-next-line @next/next/no-img-element -- local object URL preview
              <img src={preview} alt="" className="h-full w-full object-cover" />
            ) : (
              <span className="flex flex-col items-center gap-1 text-xs text-muted">
                <ImagePlus size={22} aria-hidden /> JPEG, PNG, WebP · ≤5 MB
              </span>
            )}
          </button>
          <input ref={inputRef} type="file" accept={TYPES.join(",")} className="sr-only" tabIndex={-1} onChange={(e) => pick(e.target.files?.[0])} aria-hidden />
          <div className="flex flex-col gap-3">
            <Field label="Alt text" required hint="What the photo shows, e.g. “Technician cleaning a split AC indoor unit”.">
              {(p) => <Input {...p} value={alt} onChange={(e) => setAlt(e.target.value)} maxLength={200} />}
            </Field>
            {file && <p className="font-mono text-[11px] text-muted">{file.name} · {formatBytes(file.size)}</p>}
            <FormError message={err} />
            <div>
              <Button type="submit" variant="ink" icon={<Upload size={15} />} loading={upload.isPending} disabled={!file}>
                Upload photo
              </Button>
            </div>
          </div>
        </form>
      ) : (
        <p className="mt-4 text-sm text-muted">You’ve reached the limit of {MAX_IMAGES} photos. Delete one to add another.</p>
      )}

      <Dialog
        open={Boolean(toDelete)}
        onClose={() => setToDelete(null)}
        title="Delete this photo?"
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setToDelete(null)}>
              Keep
            </Button>
            <Button variant="danger" loading={remove.isPending} onClick={() => toDelete && remove.mutate(toDelete.id)}>
              Delete
            </Button>
          </>
        }
      >
        {toDelete && (
          // eslint-disable-next-line @next/next/no-img-element -- served through the /uploads rewrite
          <img src={toDelete.url} alt={toDelete.alt_text} className="max-h-60 w-full rounded-xl object-cover" />
        )}
      </Dialog>
    </Panel>
  );
}
