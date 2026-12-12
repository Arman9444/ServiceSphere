"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Eye, EyeOff, Flag, MessageSquareReply } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Review } from "@/lib/api/types";
import { PageHeader } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Pagination, Stars, Tabs } from "@/components/ui/Misc";
import { EmptyState, QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { EngineBadge } from "@/components/ai/AI";
import { StateBadge } from "@/components/booking/Status";
import { AdminTime, ConfirmDialog, TzNote } from "@/components/admin/kit";
import { cn } from "@/lib/cn";

type Filter = "all" | "reported" | "flagged" | "hidden" | "published";
const PAGE_SIZE = 20;

type ReviewWithNote = Review & { moderation_note?: string | null; analysis: (Review["analysis"] & { summary?: string; model?: string }) | null };

function sentimentTone(s: string) {
  return s === "positive" ? "jade" : s === "negative" ? "brick" : "neutral";
}

export function AdminReviews() {
  const qc = useQueryClient();
  const toast = useToast();
  const [filter, setFilter] = useState<Filter>("reported");
  const [page, setPage] = useState(1);
  const [target, setTarget] = useState<{ review: ReviewWithNote; to: "hidden" | "published" } | null>(null);
  const [error, setError] = useState<string | null>(null);

  const query = filter === "reported" ? { reported: "true" } : filter === "all" ? {} : { status: filter };
  const list = useQuery({
    queryKey: ["admin", "reviews", { filter, page }],
    queryFn: () => api.get<ReviewWithNote[]>("/admin/reviews", { ...query, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const moderate = useMutation({
    mutationFn: ({ id, status, note }: { id: string; status: "hidden" | "published"; note: string }) => api.patch(`/admin/reviews/${id}/moderation`, { status, note }),
    onSuccess: (_d, v) => {
      toast.success(v.status === "hidden" ? "Review hidden" : "Review published");
      setTarget(null);
      qc.invalidateQueries({ queryKey: ["admin", "reviews"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <div>
      <PageHeader
        eyebrow="Admin · Trust"
        title="Review moderation"
        description="Reported and flagged reviews first. Hiding removes a review from public pages and ratings; it never deletes it."
        actions={<TzNote />}
      />
      <Tabs
        label="Review filter"
        value={filter}
        onChange={(f) => {
          setFilter(f);
          setPage(1);
        }}
        tabs={[
          { value: "reported", label: "Reported" },
          { value: "flagged", label: "Flagged" },
          { value: "hidden", label: "Hidden" },
          { value: "published", label: "Published" },
          { value: "all", label: "All" },
        ]}
        className="mb-4"
      />
      <QueryState
        query={list}
        feature="Review moderation"
        endpoint="GET /api/v1/admin/reviews"
        loading={<SkeletonRows rows={4} />}
        isEmpty={(r) => !r.data?.length}
        empty={
          <EmptyState
            title={filter === "reported" ? "No reported reviews" : filter === "flagged" ? "No flagged reviews" : "No reviews here"}
            description={filter === "reported" ? "When customers or providers report a review it lands here for a decision." : "Nothing matches this filter."}
          />
        }
      >
        {(res) => (
          <>
            <p className="mb-3 font-mono text-xs text-muted">{res.meta?.total ?? res.data.length} reviews</p>
            <ul className="space-y-3">
              {res.data.map((r) => (
                <li key={r.id} className={cn("rounded-[var(--radius-card)] border bg-paper-3 p-4", r.status === "hidden" ? "border-dashed border-line-strong opacity-90" : "border-line")}>
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <Stars value={r.rating} />
                        <StateBadge value={r.status} />
                        {r.report_count ? (
                          <Badge tone="brick" icon={<Flag size={11} aria-hidden />}>
                            {r.report_count} report{r.report_count > 1 ? "s" : ""}
                          </Badge>
                        ) : null}
                        {r.analysis?.is_complaint && <Badge tone="ochre">Complaint</Badge>}
                      </div>
                      <p className="mt-1 text-sm text-muted">
                        <span className="text-ink">{r.customer_name}</span> on{" "}
                        <Link href={`/services/${r.service_id}`} className="hover:text-jade hover:underline" target="_blank" rel="noopener noreferrer">
                          {r.service_title}
                        </Link>{" "}
                        · {r.provider_name} · <AdminTime iso={r.created_at} relative />
                      </p>
                    </div>
                    <div className="flex gap-2">
                      {r.status !== "hidden" ? (
                        <Button
                          size="sm"
                          variant="outline"
                          icon={<EyeOff size={14} />}
                          onClick={() => {
                            setError(null);
                            setTarget({ review: r, to: "hidden" });
                          }}
                        >
                          Hide
                        </Button>
                      ) : null}
                      {r.status !== "published" ? (
                        <Button
                          size="sm"
                          icon={<Eye size={14} />}
                          onClick={() => {
                            setError(null);
                            setTarget({ review: r, to: "published" });
                          }}
                        >
                          Publish
                        </Button>
                      ) : null}
                    </div>
                  </div>
                  <blockquote className="mt-3 border-l-2 border-line-strong pl-3 text-[15px] leading-relaxed">{r.comment || <span className="text-muted">No written comment.</span>}</blockquote>
                  {r.provider_response && (
                    <p className="mt-3 flex gap-2 rounded-lg bg-paper-2/60 px-3 py-2 text-sm">
                      <MessageSquareReply size={15} className="mt-0.5 shrink-0 text-muted" aria-hidden />
                      <span>
                        <span className="font-medium">Provider:</span> {r.provider_response}
                      </span>
                    </p>
                  )}
                  {r.moderation_note && <p className="mt-2 text-xs text-muted">Moderation note: “{r.moderation_note}”</p>}
                  {r.analysis ? (
                    <div className="mt-3 rounded-xl border border-line bg-paper px-3 py-2.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="eyebrow">Analysis</span>
                        <EngineBadge engine={r.analysis.engine} />
                        <Badge tone={sentimentTone(r.analysis.sentiment)}>{r.analysis.sentiment}</Badge>
                        <span className="font-mono text-[11px] text-muted">score {r.analysis.score.toFixed(2)}</span>
                      </div>
                      {r.analysis.summary && <p className="mt-1.5 text-sm text-ink/85">{r.analysis.summary}</p>}
                      {r.analysis.aspects?.length > 0 && (
                        <ul className="mt-2 flex flex-wrap gap-1.5">
                          {r.analysis.aspects.map((a, i) => (
                            <li key={`${a.aspect}-${i}`} title={a.evidence}>
                              <Badge tone={sentimentTone(a.sentiment)}>
                                {a.aspect} {a.score > 0 ? "+" : ""}
                                {a.score.toFixed(2)}
                              </Badge>
                            </li>
                          ))}
                        </ul>
                      )}
                    </div>
                  ) : (
                    <p className="mt-3 text-xs text-muted">Not analysed yet — the analyzer job runs in the background.</p>
                  )}
                </li>
              ))}
            </ul>
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total} onPage={setPage} />
          </>
        )}
      </QueryState>
      <ConfirmDialog
        open={Boolean(target)}
        onClose={() => setTarget(null)}
        title={target?.to === "hidden" ? "Hide this review?" : "Publish this review?"}
        description={target ? `${target.review.customer_name} · ${target.review.service_title}` : undefined}
        confirmLabel={target?.to === "hidden" ? "Hide review" : "Publish review"}
        variant={target?.to === "hidden" ? "danger" : "primary"}
        noteLabel={target?.to === "hidden" ? "Reason for hiding" : "Note"}
        noteMin={target?.to === "hidden" ? 3 : 0}
        pending={moderate.isPending}
        error={error}
        onConfirm={(note) => target && moderate.mutate({ id: target.review.id, status: target.to, note })}
      >
        <p className="text-sm text-ink/85">
          {target?.to === "hidden"
            ? "Hidden reviews are removed from public pages and from the provider's rating. The customer and provider can still see that it was moderated."
            : "Published reviews count towards the provider's rating and appear on public pages."}
        </p>
      </ConfirmDialog>
    </div>
  );
}
