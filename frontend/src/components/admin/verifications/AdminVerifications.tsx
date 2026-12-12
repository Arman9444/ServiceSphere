"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BadgeCheck, ExternalLink, FileText, MapPin, X } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { PendingProvider } from "@/lib/api/types";
import { formatBytes } from "@/lib/format";
import { PageHeader } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Avatar, Segmented } from "@/components/ui/Misc";
import { EmptyState, QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { StateBadge } from "@/components/booking/Status";
import { AdminTime, ConfirmDialog, label, TzNote } from "@/components/admin/kit";

type Status = "pending" | "approved" | "rejected";

export function AdminVerifications() {
  const [status, setStatus] = useState<Status>("pending");
  const [decision, setDecision] = useState<{ provider: PendingProvider; kind: "approve" | "reject" } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const qc = useQueryClient();
  const toast = useToast();

  const queue = useQuery({
    queryKey: ["admin", "verifications", status],
    queryFn: async () => (await api.get<PendingProvider[]>("/admin/verifications", { status })).data ?? [],
  });

  const decide = useMutation({
    mutationFn: ({ id, kind, note }: { id: string; kind: "approve" | "reject"; note: string }) =>
      api.post(`/admin/providers/${id}/verification`, { decision: kind, note }),
    onSuccess: (_d, v) => {
      toast.success(v.kind === "approve" ? "Provider approved" : "Verification rejected", decision?.provider.business_name);
      setDecision(null);
      qc.invalidateQueries({ queryKey: ["admin", "verifications"] });
      qc.invalidateQueries({ queryKey: ["admin", "live"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <div>
      <PageHeader
        eyebrow="Admin · Trust"
        title="Provider verification"
        description="Review identity and trade documents. Approved providers become bookable and appear in search."
        actions={<TzNote />}
      />
      <Segmented
        label="Queue"
        value={status}
        onChange={setStatus}
        options={[
          { value: "pending", label: "Pending" },
          { value: "approved", label: "Approved" },
          { value: "rejected", label: "Rejected" },
        ]}
        className="mb-5"
      />
      <QueryState
        query={queue}
        feature="Verification queue"
        loading={<SkeletonRows rows={3} />}
        isEmpty={(d) => d.length === 0}
        empty={
          <EmptyState
            title={status === "pending" ? "The queue is clear" : `No ${status} providers`}
            description={
              status === "pending"
                ? "When a provider uploads verification documents they appear here for review. Nobody is waiting right now."
                : "Nothing to show for this status."
            }
          />
        }
      >
        {(list) => (
          <ul className="grid gap-4 xl:grid-cols-2">
            {list.map((p) => (
              <li key={p.id} className="flex flex-col rounded-[var(--radius-card)] border border-line bg-paper-3">
                <div className="flex items-start gap-3 border-b border-line p-4">
                  <Avatar name={p.business_name} src={p.avatar_url} size={44} />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-display text-xl leading-tight">{p.business_name}</h2>
                      <StateBadge value={p.verification_status} />
                    </div>
                    <p className="text-sm text-muted">
                      {p.owner_name} · {p.years_experience} yrs experience
                    </p>
                    <p className="mt-1 inline-flex items-center gap-1 text-xs text-muted">
                      <MapPin size={12} aria-hidden /> {p.city}
                      {p.service_areas?.length ? ` · ${p.service_areas.join(", ")}` : ""}
                    </p>
                  </div>
                  <Link href={`/providers/${p.slug}`} className="shrink-0 text-xs font-medium text-jade underline-offset-4 hover:underline">
                    Public profile
                  </Link>
                </div>
                <div className="flex-1 space-y-3 p-4">
                  {p.bio && <p className="text-sm text-ink/85">{p.bio}</p>}
                  {p.categories?.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {p.categories.map((c) => (
                        <Badge key={c} tone="outline">
                          {c}
                        </Badge>
                      ))}
                    </div>
                  )}
                  <div>
                    <p className="eyebrow mb-2">Documents ({p.documents?.length ?? 0})</p>
                    {p.documents?.length ? (
                      <ul className="divide-y divide-line rounded-xl border border-line">
                        {p.documents.map((d) => (
                          <li key={d.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5 text-sm">
                            <FileText size={16} className="text-muted" aria-hidden />
                            <div className="min-w-0 flex-1">
                              <p className="font-medium">{label(d.document_type)}</p>
                              <p className="truncate font-mono text-[11px] text-muted">
                                {d.file_name} · {formatBytes(d.size_bytes)} · uploaded <AdminTime iso={d.created_at} relative />
                              </p>
                              {d.review_note && <p className="mt-0.5 text-xs text-ink/75">Note: {d.review_note}</p>}
                            </div>
                            <StateBadge value={d.status} />
                            <a
                              href={`/api/v1/admin/verifications/documents/${d.id}/file`}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="inline-flex items-center gap-1 rounded-full border border-line px-2.5 py-1 text-xs font-medium hover:border-ink"
                            >
                              View <ExternalLink size={12} aria-hidden />
                              <span className="sr-only">{d.file_name} (opens in a new tab)</span>
                            </a>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <p className="text-sm text-muted">No documents uploaded.</p>
                    )}
                  </div>
                </div>
                {status !== "approved" && (
                  <div className="flex flex-wrap justify-end gap-2 border-t border-line p-3">
                    {status === "pending" && (
                      <Button
                        variant="outline"
                        size="sm"
                        icon={<X size={14} />}
                        onClick={() => {
                          setError(null);
                          setDecision({ provider: p, kind: "reject" });
                        }}
                      >
                        Reject
                      </Button>
                    )}
                    <Button
                      size="sm"
                      icon={<BadgeCheck size={15} />}
                      onClick={() => {
                        setError(null);
                        setDecision({ provider: p, kind: "approve" });
                      }}
                    >
                      Approve
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
      </QueryState>
      <ConfirmDialog
        open={Boolean(decision)}
        onClose={() => setDecision(null)}
        title={decision?.kind === "approve" ? `Approve ${decision.provider.business_name}?` : `Reject ${decision?.provider.business_name}?`}
        description="The provider is notified of the decision."
        confirmLabel={decision?.kind === "approve" ? "Approve provider" : "Reject verification"}
        variant={decision?.kind === "approve" ? "primary" : "danger"}
        noteLabel={decision?.kind === "approve" ? "Note (optional)" : "Reason shown to the provider"}
        noteMin={decision?.kind === "reject" ? 5 : 0}
        pending={decide.isPending}
        error={error}
        onConfirm={(note) => decision && decide.mutate({ id: decision.provider.id, kind: decision.kind, note })}
      >
        <p className="rounded-xl border border-line bg-paper-2/60 p-3 text-sm text-ink/85">
          {decision?.kind === "approve"
            ? "Approval marks the provider verified: their active services become bookable and visible in search. Confirm that the documents match the business and owner."
            : "Rejection keeps the provider's services hidden. Explain what is missing so they can resubmit."}
        </p>
      </ConfirmDialog>
    </div>
  );
}
