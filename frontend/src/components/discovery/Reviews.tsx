"use client";

import { useMutation, useQuery } from "@tanstack/react-query";
import { Flag, MessageSquareReply } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Review, ReviewInsights } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { formatDate, formatMonth, formatPercent, titleCase } from "@/lib/format";
import { cn } from "@/lib/cn";
import { EngineBadge } from "@/components/ai/AI";
import { MiniBars } from "@/components/charts/Charts";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Textarea } from "@/components/ui/Field";
import { Pagination, Stars } from "@/components/ui/Misc";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";

type ReviewSort = "recent" | "rating_high" | "rating_low";
const PAGE_SIZE = 6;

/** Reviews for a service (sortable) or a provider. Section 2 endpoints. */
export function ReviewsList({ kind, id, showService }: { kind: "service" | "provider"; id: string; showService?: boolean }) {
  const [sort, setSort] = useState<ReviewSort>("recent");
  const [page, setPage] = useState(1);
  const path = kind === "service" ? `/services/${id}/reviews` : `/providers/${id}/reviews`;
  const q = useQuery({
    queryKey: ["reviews", kind, id, sort, page],
    queryFn: () => api.get<Review[]>(path, { sort: kind === "service" ? sort : undefined, page, page_size: PAGE_SIZE }),
    placeholderData: (prev) => prev,
  });
  const [reporting, setReporting] = useState<Review | null>(null);

  if (q.isPending) return <SkeletonRows rows={3} />;
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Reviews" endpoint={`GET /api/v1${path}`} compact />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const reviews = q.data.data ?? [];

  return (
    <div>
      {kind === "service" && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <p className="font-mono text-xs text-muted">{q.data.meta?.total ?? reviews.length} reviews</p>
          <label className="flex items-center gap-2 text-sm">
            <span className="text-muted">Sort</span>
            <select
              value={sort}
              onChange={(e) => {
                setSort(e.target.value as ReviewSort);
                setPage(1);
              }}
              className="rounded-full border border-line bg-paper-3 px-3 py-1.5 text-sm"
            >
              <option value="recent">Most recent</option>
              <option value="rating_high">Highest rated</option>
              <option value="rating_low">Lowest rated</option>
            </select>
          </label>
        </div>
      )}
      {!reviews.length ? (
        <EmptyState title="No reviews yet" description="Reviews appear after completed bookings." />
      ) : (
        <ul className={cn("divide-y divide-line border-y border-line", q.isFetching && "opacity-60")}>
          {reviews.map((r) => (
            <ReviewItem key={r.id} review={r} showService={showService} onReport={() => setReporting(r)} />
          ))}
        </ul>
      )}
      <Pagination page={page} pageSize={PAGE_SIZE} total={q.data.meta?.total} onPage={setPage} />
      <ReportDialog review={reporting} onClose={() => setReporting(null)} />
    </div>
  );
}

function ReviewItem({ review: r, showService, onReport }: { review: Review; showService?: boolean; onReport: () => void }) {
  const { user } = useSession();
  const pathname = usePathname();
  const aspects = r.analysis?.aspects ?? [];
  return (
    <li className="py-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-2.5">
            <Stars value={r.rating} />
            <span className="text-sm font-medium">{r.customer_name}</span>
          </div>
          <p className="mt-0.5 font-mono text-[11px] text-muted">
            {formatDate(r.created_at)}
            {showService && r.service_title ? ` · ${r.service_title}` : ""}
          </p>
        </div>
        {user ? (
          <button type="button" onClick={onReport} className="inline-flex items-center gap-1 rounded-full px-2 py-1 text-xs text-muted hover:bg-paper-2 hover:text-ink">
            <Flag size={12} aria-hidden /> Report
          </button>
        ) : (
          <Link href={`/login?next=${encodeURIComponent(pathname)}`} className="text-xs text-muted hover:text-ink">
            Sign in to report
          </Link>
        )}
      </div>
      {r.comment && <p className="mt-2.5 max-w-2xl text-[15px] leading-relaxed text-ink/90">{r.comment}</p>}
      {aspects.length > 0 && (
        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          {aspects.map((a) => (
            <Badge key={`${a.aspect}-${a.evidence ?? ""}`} tone={a.sentiment === "positive" ? "jade" : a.sentiment === "negative" ? "brick" : "neutral"}>
              {titleCase(a.aspect)} {a.sentiment === "positive" ? "+" : a.sentiment === "negative" ? "−" : "·"}
            </Badge>
          ))}
          <EngineBadge engine={r.analysis?.engine} />
        </div>
      )}
      {r.provider_response && (
        <div className="mt-3 max-w-2xl rounded-xl border-l-2 border-jade bg-jade-soft/40 px-4 py-3">
          <p className="flex items-center gap-1.5 text-xs font-medium text-jade-deep">
            <MessageSquareReply size={13} aria-hidden /> Response from {r.provider_name}
            {r.responded_at && <span className="font-mono font-normal text-muted">· {formatDate(r.responded_at)}</span>}
          </p>
          <p className="mt-1 text-sm text-ink/85">{r.provider_response}</p>
        </div>
      )}
    </li>
  );
}

function ReportDialog({ review, onClose }: { review: Review | null; onClose: () => void }) {
  const [reason, setReason] = useState("");
  const toast = useToast();
  const m = useMutation({
    mutationFn: () => api.post(`/reviews/${review!.id}/report`, { reason: reason.trim() }),
    onSuccess: () => {
      toast.success("Report sent", "A moderator will review it. Thank you.");
      setReason("");
      onClose();
    },
  });
  return (
    <Dialog
      open={Boolean(review)}
      onClose={onClose}
      title="Report this review"
      description="Tell moderators what’s wrong (spam, abuse, not a real customer…)."
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="danger" loading={m.isPending} disabled={reason.trim().length < 3} onClick={() => m.mutate()}>
            Send report
          </Button>
        </>
      }
    >
      <Field label="Reason" required>
        {(p) => <Textarea {...p} rows={3} maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />}
      </Field>
      {m.isError && <FormError message={isNotImplemented(m.error) ? "Reporting is not available on this server yet." : errorMessage(m.error)} />}
    </Dialog>
  );
}

/** AI review insights for a provider (GET /providers/{id}/review-insights). */
export function ReviewInsightsPanel({ providerId, compact }: { providerId: string; compact?: boolean }) {
  const q = useQuery({
    queryKey: ["review-insights", providerId],
    queryFn: async () => (await api.get<ReviewInsights>(`/providers/${providerId}/review-insights`)).data,
  });

  if (q.isPending) return <Skeleton className="h-48" />;
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Review insights" endpoint={`GET /api/v1/providers/${providerId}/review-insights`} compact />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const d = q.data;
  if (!d || !d.rating_count) return <EmptyState title="No review insights yet" description="Insights appear once customers have left reviews." />;

  // Labels come from the API (strength | weakness | neutral); neutral aspects are listed separately.
  const strengths = (d.aspects ?? []).filter((a) => a.label === "strength").sort((a, b) => b.score - a.score);
  const weaknesses = (d.aspects ?? []).filter((a) => a.label === "weakness").sort((a, b) => a.score - b.score);
  const neutral = (d.aspects ?? []).filter((a) => a.label !== "strength" && a.label !== "weakness");
  const total = Math.max(1, d.sentiment.positive + d.sentiment.neutral + d.sentiment.negative);
  const maxDist = Math.max(1, ...Object.values(d.distribution ?? {}));

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="max-w-2xl">
          <p className="eyebrow mb-2 flex items-center gap-2">
            What customers say <EngineBadge engine={d.engine} />
          </p>
          <p className="font-display text-[1.6rem] leading-snug text-ink">{d.summary}</p>
          <p className="mt-2 text-xs text-muted">
            Summarised from {d.rating_count} published reviews{d.generated_at ? ` · updated ${formatDate(d.generated_at)}` : ""}. {d.engine === "llm" ? "Written by a language model." : "Produced by deterministic text rules, not a language model."}
          </p>
        </div>
        <div className="text-right">
          <p className="font-display text-5xl leading-none">{d.rating_avg.toFixed(1)}</p>
          <Stars value={d.rating_avg} className="mt-1" />
        </div>
      </div>

      <div className={cn("grid gap-6", !compact && "md:grid-cols-2")}>
        <div>
          <p className="eyebrow mb-2">Rating distribution</p>
          <ul className="space-y-1.5">
            {["5", "4", "3", "2", "1"].map((k) => (
              <li key={k} className="grid grid-cols-[24px_1fr_32px] items-center gap-2 text-xs">
                <span className="font-mono">{k}★</span>
                <span className="h-2 overflow-hidden rounded-full bg-paper-2">
                  <span className="block h-full rounded-full bg-ochre" style={{ width: `${((d.distribution?.[k] ?? 0) / maxDist) * 100}%` }} />
                </span>
                <span className="text-right font-mono text-muted">{d.distribution?.[k] ?? 0}</span>
              </li>
            ))}
          </ul>
        </div>
        <div>
          <p className="eyebrow mb-2">Sentiment</p>
          <div className="flex h-3 gap-[2px] overflow-hidden rounded-full" role="img" aria-label={`Positive ${d.sentiment.positive}, neutral ${d.sentiment.neutral}, negative ${d.sentiment.negative}`}>
            {d.sentiment.positive > 0 && <span className="bg-jade" style={{ width: `${(d.sentiment.positive / total) * 100}%` }} />}
            {d.sentiment.neutral > 0 && <span className="bg-line-strong" style={{ width: `${(d.sentiment.neutral / total) * 100}%` }} />}
            {d.sentiment.negative > 0 && <span className="bg-brick" style={{ width: `${(d.sentiment.negative / total) * 100}%` }} />}
          </div>
          <dl className="mt-2 flex flex-wrap gap-4 text-xs">
            <div className="flex items-center gap-1.5">
              <span className="h-2 w-2 rounded-full bg-jade" aria-hidden />
              <dt className="text-muted">Positive</dt>
              <dd className="font-mono">{formatPercent(d.sentiment.positive / total)}</dd>
            </div>
            <div className="flex items-center gap-1.5">
              <span className="h-2 w-2 rounded-full bg-line-strong" aria-hidden />
              <dt className="text-muted">Neutral</dt>
              <dd className="font-mono">{formatPercent(d.sentiment.neutral / total)}</dd>
            </div>
            <div className="flex items-center gap-1.5">
              <span className="h-2 w-2 rounded-full bg-brick" aria-hidden />
              <dt className="text-muted">Negative</dt>
              <dd className="font-mono">{formatPercent(d.sentiment.negative / total)}</dd>
            </div>
          </dl>
        </div>
      </div>

      <div className="grid gap-6 md:grid-cols-2">
        <AspectList title="Strengths" tone="jade" items={strengths} empty="No clear strengths mentioned yet." />
        <AspectList title="Weaknesses" tone="brick" items={weaknesses} empty="No recurring weaknesses mentioned." />
      </div>
      {neutral.length > 0 && (
        <p className="text-xs text-muted">
          Also mentioned, without a clear lean: {neutral.map((a) => `${titleCase(a.aspect)} (${a.mentions})`).join(", ")}
        </p>
      )}

      {(Boolean(d.top_praise?.length) || Boolean(d.top_complaints?.length)) && (
        <div className="grid gap-6 md:grid-cols-2">
          <TopicList title="Often praised" items={d.top_praise} />
          <TopicList title="Common complaints" items={d.top_complaints} empty="No recurring complaints." />
        </div>
      )}

      {!compact && d.trend?.length > 1 && (
        <div>
          <p className="eyebrow mb-1">Average rating by month</p>
          <MiniBars
            caption="Average rating by month"
            height={170}
            data={d.trend.map((t) => ({ x: formatMonth(t.month), y: t.avg_rating }))}
            formatValue={(v) => v.toFixed(1)}
          />
        </div>
      )}
    </div>
  );
}

function AspectList({ title, tone, items, empty }: { title: string; tone: "jade" | "brick"; items: ReviewInsights["aspects"]; empty: string }) {
  return (
    <div>
      <p className="eyebrow mb-2">{title}</p>
      {!items.length ? (
        <p className="text-sm text-muted">{empty}</p>
      ) : (
        <ul className="space-y-2">
          {items.map((a) => (
            <li key={a.aspect} className="text-sm">
              <div className="mb-1 flex items-baseline justify-between gap-2">
                <span>{titleCase(a.aspect)}</span>
                <span className="font-mono text-[11px] text-muted">
                  {a.score > 0 ? "+" : ""}
                  {a.score.toFixed(2)} · {a.mentions} mentions
                </span>
              </div>
              <span className="block h-1.5 overflow-hidden rounded-full bg-paper-2">
                <span className={cn("block h-full rounded-full", tone === "jade" ? "bg-jade" : "bg-brick")} style={{ width: `${Math.min(100, Math.abs(a.score) * 100)}%` }} />
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function TopicList({ title, items, empty = "Nothing yet." }: { title: string; items: { topic: string; count: number }[] | null; empty?: string }) {
  return (
    <div>
      <p className="eyebrow mb-2">{title}</p>
      {!items?.length ? (
        <p className="text-sm text-muted">{empty}</p>
      ) : (
        <ul className="space-y-1.5">
          {items.map((t) => {
            const i = t.topic.indexOf(":");
            const aspect = i > 0 ? t.topic.slice(0, i).trim() : null;
            const quote = i > 0 ? t.topic.slice(i + 1).trim() : t.topic;
            return (
              <li key={t.topic} className="rounded-xl border border-line bg-paper px-3 py-2 text-sm">
                {aspect && <span className="eyebrow mr-2">{titleCase(aspect)}</span>}
                <span className="text-ink/85">{quote}</span>
                <span className="ml-2 font-mono text-[11px] text-muted">×{t.count}</span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
