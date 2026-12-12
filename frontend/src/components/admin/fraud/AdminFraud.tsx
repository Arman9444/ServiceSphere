"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Radar, ShieldAlert, X } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { FraudFlag } from "@/lib/api/types";
import { PageHeader } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { AdvisoryNotice } from "@/components/ai/AI";
import { StateBadge } from "@/components/booking/Status";
import { AdminTime, ConfirmDialog, FilterBar, FilterSelect, KeyValue, Meter, TzNote } from "@/components/admin/kit";
import { cn } from "@/lib/cn";
import { pretty } from "@/components/admin/tickets/shared";

const PAGE_SIZE = 20;

function subjectHref(f: FraudFlag): string | null {
  switch (f.subject_type) {
    case "user":
      return `/admin/users`;
    case "provider":
      return `/admin/verifications`;
    case "review":
      return `/admin/reviews`;
    case "payment":
      return `/admin/payments`;
    default:
      return null;
  }
}

export function AdminFraud() {
  const qc = useQueryClient();
  const toast = useToast();
  const [status, setStatus] = useState<"open" | "dismissed" | "confirmed">("open");
  const [severity, setSeverity] = useState("");
  const [page, setPage] = useState(1);
  const [decision, setDecision] = useState<{ flag: FraudFlag; to: "dismissed" | "confirmed" } | null>(null);
  const [error, setError] = useState<string | null>(null);

  const list = useQuery({
    queryKey: ["admin", "fraud", { status, severity, page }],
    queryFn: () => api.get<FraudFlag[]>("/admin/fraud/flags", { status, severity, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const decide = useMutation({
    mutationFn: ({ id, to, note }: { id: string; to: "dismissed" | "confirmed"; note: string }) => api.patch(`/admin/fraud/flags/${id}`, { status: to, note }),
    onSuccess: (_d, v) => {
      toast.success(v.to === "confirmed" ? "Flag confirmed" : "Flag dismissed", "Recorded in the audit log.");
      setDecision(null);
      qc.invalidateQueries({ queryKey: ["admin", "fraud"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  const scan = useMutation({
    mutationFn: async () => (await api.post<{ job_id: string | number }>("/admin/fraud/scan")).data,
    onSuccess: (d) => toast.success("Scan queued", d?.job_id !== undefined ? `Job ${d.job_id} — new flags appear when it finishes.` : "New flags appear when it finishes."),
    onError: (e) => toast.error("Could not start a scan", errorMessage(e)),
  });

  return (
    <div>
      <PageHeader
        eyebrow="Admin · Trust & safety"
        title="Fraud & anomaly flags"
        description="Rules and anomaly detection raise signals with the evidence behind them. You decide what they mean."
        actions={
          <>
            <TzNote />
            <Button variant="outline" size="sm" icon={<Radar size={15} />} loading={scan.isPending} onClick={() => scan.mutate()}>
              Run scan
            </Button>
          </>
        }
      />
      <div className="mb-5 flex items-start gap-3 rounded-[var(--radius-card)] border border-ink bg-ink px-4 py-3.5 text-paper">
        <ShieldAlert size={18} className="mt-0.5 shrink-0 text-tangerine" aria-hidden />
        <p className="text-sm">
          <strong className="font-semibold">Flags are signals for human review. ServiceSphere never bans automatically.</strong>{" "}
          <span className="text-paper/70">Confirming a flag records your judgement; any suspension is a separate, explicit action on the user.</span>
        </p>
      </div>
      <Tabs
        label="Flag status"
        value={status}
        onChange={(s) => {
          setStatus(s);
          setPage(1);
        }}
        tabs={[
          { value: "open", label: "Open" },
          { value: "confirmed", label: "Confirmed" },
          { value: "dismissed", label: "Dismissed" },
        ]}
        className="mb-4"
      />
      <FilterBar>
        <FilterSelect
          label="Severity"
          value={severity}
          onChange={(v) => {
            setSeverity(v);
            setPage(1);
          }}
          options={[
            { value: "", label: "Any severity" },
            { value: "high", label: "High" },
            { value: "medium", label: "Medium" },
            { value: "low", label: "Low" },
          ]}
        />
      </FilterBar>
      <QueryState
        query={list}
        feature="Fraud & anomaly detection"
        endpoint="GET /api/v1/admin/fraud/flags"
        loading={<SkeletonRows rows={4} />}
        isEmpty={(r) => !r.data?.length}
        empty={<EmptyState title={status === "open" ? "No open flags" : `No ${status} flags`} description="Run a scan to re-check recent activity." />}
      >
        {(res) => (
          <>
            <ul className="space-y-3">
              {res.data.map((f) => {
                const href = subjectHref(f);
                return (
                  <li
                    key={f.id}
                    className={cn(
                      "rounded-[var(--radius-card)] border bg-paper-3 p-4",
                      f.severity === "high" ? "border-brick/40" : f.severity === "medium" ? "border-ochre/50" : "border-line",
                    )}
                  >
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge tone={f.severity === "high" ? "brick" : f.severity === "medium" ? "ochre" : "neutral"}>{pretty(f.severity)} severity</Badge>
                          <Badge tone="outline" mono>
                            {f.subject_type}
                          </Badge>
                          <StateBadge value={f.status} />
                        </div>
                        <h2 className="mt-1.5 font-display text-xl leading-tight">{f.subject_label || f.subject_id}</h2>
                        <p className="font-mono text-[11.5px] text-muted">
                          rule {f.rule} · raised <AdminTime iso={f.created_at} relative />
                        </p>
                      </div>
                      <div className="flex flex-col items-end gap-2">
                        <Meter value={f.score} tone={f.severity === "high" ? "brick" : "ochre"} label="Anomaly score" />
                        {f.status === "open" && (
                          <div className="flex gap-2">
                            <Button
                              size="sm"
                              variant="outline"
                              icon={<X size={14} />}
                              onClick={() => {
                                setError(null);
                                setDecision({ flag: f, to: "dismissed" });
                              }}
                            >
                              Dismiss
                            </Button>
                            <Button
                              size="sm"
                              variant="ink"
                              icon={<Check size={14} />}
                              onClick={() => {
                                setError(null);
                                setDecision({ flag: f, to: "confirmed" });
                              }}
                            >
                              Confirm
                            </Button>
                          </div>
                        )}
                      </div>
                    </div>
                    <div className="mt-3 grid gap-3 md:grid-cols-2">
                      <div>
                        <p className="eyebrow mb-1">Why it was flagged</p>
                        <p className="text-sm leading-relaxed">{f.details?.explanation || "No explanation provided."}</p>
                      </div>
                      <div>
                        <p className="eyebrow mb-1">Evidence</p>
                        <div className="text-sm">
                          <KeyValue value={f.details?.evidence ?? []} />
                        </div>
                      </div>
                    </div>
                    {f.review_note && (
                      <p className="mt-3 border-t border-line pt-2 text-xs text-muted">
                        Reviewer note: “{f.review_note}” · <AdminTime iso={f.reviewed_at} />
                      </p>
                    )}
                    {href && (
                      <Link href={href} className="mt-2 inline-block text-xs font-medium text-jade hover:underline">
                        Go to {f.subject_type} records →
                      </Link>
                    )}
                  </li>
                );
              })}
            </ul>
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total} onPage={setPage} />
          </>
        )}
      </QueryState>
      <ConfirmDialog
        open={Boolean(decision)}
        onClose={() => setDecision(null)}
        title={decision?.to === "confirmed" ? "Confirm this flag?" : "Dismiss this flag?"}
        description={decision ? `${decision.flag.subject_label || decision.flag.subject_id} · ${decision.flag.rule}` : undefined}
        confirmLabel={decision?.to === "confirmed" ? "Confirm flag" : "Dismiss flag"}
        variant={decision?.to === "confirmed" ? "ink" : "primary"}
        noteLabel="Review note"
        noteMin={3}
        pending={decide.isPending}
        error={error}
        onConfirm={(note) => decision && decide.mutate({ id: decision.flag.id, to: decision.to, note })}
      >
        <AdvisoryNotice>
          {decision?.to === "confirmed"
            ? "Confirming records that you agree the activity is suspicious. It does not suspend anyone — do that separately from Users if warranted."
            : "Dismissing records that the signal was a false positive. The same rule can raise it again if the pattern repeats."}
        </AdvisoryNotice>
      </ConfirmDialog>
    </div>
  );
}
