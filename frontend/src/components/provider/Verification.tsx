"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BadgeCheck, Clock3, ExternalLink, FileText, ShieldX, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { VerificationDocument } from "@/lib/api/types";
import { formatBytes, formatDateTime, formatRelative } from "@/lib/format";
import { StateBadge } from "@/components/booking/Status";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Field, FormError, Select } from "@/components/ui/Field";
import { ErrorState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { PROFILE_KEY, useProviderProfile } from "./shared";
import { cn } from "@/lib/cn";

const DOC_TYPES = [
  { value: "national_id", label: "National ID (NID)" },
  { value: "trade_license", label: "Trade licence" },
  { value: "certificate", label: "Professional certificate" },
  { value: "other", label: "Other supporting document" },
];
const DOC_LABEL = Object.fromEntries(DOC_TYPES.map((d) => [d.value, d.label]));
const MAX = 5 * 1024 * 1024;
const ACCEPT = ["image/jpeg", "image/png", "application/pdf"];
const DOCS_KEY = ["provider", "verification"] as const;

const STEPS = [
  { key: "unsubmitted", title: "Upload documents", body: "An ID plus, if you have one, a trade licence or certificate." },
  { key: "pending", title: "Admin review", body: "A ServiceSphere administrator checks the documents — usually within 1–2 working days." },
  { key: "approved", title: "Go live", body: "Your active services appear in search and customers can book them." },
];

function StatusHero({ status }: { status: string }) {
  const approved = status === "approved";
  const rejected = status === "rejected";
  const pending = status === "pending";
  const Icon = approved ? BadgeCheck : rejected ? ShieldX : pending ? Clock3 : Upload;
  const current = approved ? 2 : pending ? 1 : 0;
  return (
    <div className={cn("rounded-[var(--radius-card)] border p-5 sm:p-6", approved ? "border-jade/30 bg-jade-soft/40" : rejected ? "border-brick/30 bg-brick-soft/50" : "border-line bg-paper-3")}>
      <div className="flex items-start gap-4">
        <span className={cn("inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-full", approved ? "bg-jade text-paper" : rejected ? "bg-brick text-paper" : "bg-ink text-paper")} aria-hidden>
          <Icon size={20} />
        </span>
        <div>
          <p className="eyebrow">Verification status</p>
          <h2 className="font-display text-[1.8rem] leading-tight">
            {approved ? "You’re verified" : rejected ? "Not approved yet" : pending ? "Under review" : "Not submitted"}
          </h2>
          <p className="mt-1 max-w-2xl text-sm text-ink/80">
            {approved
              ? "Customers see the verified badge on your profile and services. You can still add documents if your details change."
              : rejected
                ? "Read the reviewer’s note on the document below and upload a corrected one. Uploading re-opens the review."
                : pending
                  ? "Your documents are in the queue. Until approval your services stay hidden from search and cannot be booked."
                  : "Upload at least one identity document to start the review. Until approval your services stay hidden from search."}
          </p>
        </div>
      </div>
      <ol className="mt-5 grid gap-3 sm:grid-cols-3">
        {STEPS.map((s, i) => (
          <li key={s.key} className={cn("rounded-xl border px-3.5 py-3", i <= current && !rejected ? "border-jade/30 bg-paper" : "border-line bg-paper/60")}>
            <p className="font-mono text-[11px] text-muted">
              {String(i + 1).padStart(2, "0")} {i < current || (approved && i === current) ? "· done" : i === current && !rejected ? "· now" : ""}
            </p>
            <p className="mt-0.5 text-sm font-medium">{s.title}</p>
            <p className="mt-0.5 text-xs text-muted">{s.body}</p>
          </li>
        ))}
      </ol>
    </div>
  );
}

function UploadForm() {
  const qc = useQueryClient();
  const toast = useToast();
  const ref = useRef<HTMLInputElement>(null);
  const [docType, setDocType] = useState("national_id");
  const [file, setFile] = useState<File | null>(null);
  const [err, setErr] = useState<string | null>(null);

  const upload = useMutation({
    mutationFn: async () => {
      const form = new FormData();
      form.append("document_type", docType);
      form.append("file", file!);
      return (await api.upload<VerificationDocument>("/provider/verification", form)).data;
    },
    onSuccess: () => {
      toast.success("Document uploaded", "An administrator will review it.");
      setFile(null);
      if (ref.current) ref.current.value = "";
      qc.invalidateQueries({ queryKey: DOCS_KEY });
      qc.invalidateQueries({ queryKey: PROFILE_KEY });
    },
    onError: (e) => setErr(errorMessage(e)),
  });

  const pick = (f?: File) => {
    setErr(null);
    if (!f) return;
    if (!ACCEPT.includes(f.type)) {
      setErr("Upload a PDF, JPEG or PNG file.");
      return;
    }
    if (f.size > MAX) {
      setErr(`That file is ${formatBytes(f.size)} — the limit is 5 MB.`);
      return;
    }
    setFile(f);
  };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!file) {
          setErr("Choose a file to upload.");
          return;
        }
        upload.mutate();
      }}
      className="space-y-4"
    >
      <Field label="Document type" required>
        {(p) => (
          <Select {...p} value={docType} onChange={(e) => setDocType(e.target.value)}>
            {DOC_TYPES.map((d) => (
              <option key={d.value} value={d.value}>
                {d.label}
              </option>
            ))}
          </Select>
        )}
      </Field>
      <div>
        <p className="mb-1.5 text-[13px] font-medium">File</p>
        <button
          type="button"
          onClick={() => ref.current?.click()}
          className="flex w-full items-center gap-3 rounded-xl border border-dashed border-line-strong bg-paper px-4 py-4 text-left hover:border-jade"
        >
          <FileText size={22} className="shrink-0 text-muted" aria-hidden />
          <span className="min-w-0">
            <span className="block truncate text-sm font-medium">{file ? file.name : "Choose a PDF, JPEG or PNG"}</span>
            <span className="block text-xs text-muted">{file ? formatBytes(file.size) : "Up to 5 MB. Make sure all text is readable."}</span>
          </span>
        </button>
        <input ref={ref} type="file" accept={ACCEPT.join(",")} className="sr-only" tabIndex={-1} aria-hidden onChange={(e) => pick(e.target.files?.[0])} />
      </div>
      <FormError message={err} />
      <Button type="submit" icon={<Upload size={15} />} loading={upload.isPending} disabled={!file} className="w-full">
        Upload for review
      </Button>
      <p className="text-xs text-muted">Documents are stored privately and only visible to you and ServiceSphere administrators.</p>
    </form>
  );
}

export function ProviderVerificationView() {
  const profile = useProviderProfile();
  const docs = useQuery({
    queryKey: DOCS_KEY,
    queryFn: async () => (await api.get<VerificationDocument[]>("/provider/verification")).data ?? [],
  });

  return (
    <div>
      <PageHeader eyebrow="Trust & safety" title="Verification" description="Verified providers carry a badge and are the only ones customers can book." />
      {profile.isPending ? <Skeleton className="h-52" /> : profile.isError ? <ErrorState error={profile.error} retry={() => void profile.refetch()} /> : <StatusHero status={profile.data.verification_status} />}

      <div className="mt-5 grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_360px]">
        <Panel eyebrow={docs.data ? `${docs.data.length} submitted` : "Submitted"} title="Your documents">
          {docs.isPending ? (
            <SkeletonRows rows={2} />
          ) : docs.isError ? (
            <ErrorState error={docs.error} retry={() => void docs.refetch()} />
          ) : !docs.data.length ? (
            <p className="text-sm text-muted">Nothing uploaded yet.</p>
          ) : (
            <ul className="divide-y divide-line">
              {docs.data.map((d) => (
                <li key={d.id} className="flex flex-wrap items-start justify-between gap-3 py-3.5">
                  <div className="flex min-w-0 items-start gap-3">
                    <FileText size={20} className="mt-0.5 shrink-0 text-muted" aria-hidden />
                    <div className="min-w-0">
                      <p className="font-medium">{DOC_LABEL[d.document_type] ?? d.document_type}</p>
                      <p className="truncate text-xs text-muted">
                        <span className="font-mono">{d.file_name}</span> · {formatBytes(d.size_bytes)} · uploaded {formatRelative(d.created_at)}
                      </p>
                      {d.review_note && (
                        <p className={cn("mt-1.5 rounded-lg px-2.5 py-1.5 text-[13px]", d.status === "rejected" ? "bg-brick-soft/70 text-brick" : "bg-paper-2 text-ink/80")}>
                          Reviewer: {d.review_note}
                        </p>
                      )}
                      {d.reviewed_at && <p className="mt-1 text-[11px] text-muted">Reviewed {formatDateTime(d.reviewed_at)}</p>}
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    <StateBadge value={d.status} />
                    <a
                      href={`/api/v1/provider/verification/${d.id}/file`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline"
                    >
                      View <ExternalLink size={13} aria-hidden />
                      <span className="sr-only">(opens in a new tab)</span>
                    </a>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <Panel eyebrow="Add a document" title="Upload">
          <UploadForm />
        </Panel>
      </div>
    </div>
  );
}
