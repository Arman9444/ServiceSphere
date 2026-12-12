"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { EyeOff, MessageSquareReply } from "lucide-react";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Review, ReviewInsights } from "@/lib/api/types";
import { formatDate, formatMonth, formatRelative, titleCase } from "@/lib/format";
import { EngineBadge } from "@/components/ai/AI";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Field, FormError, Textarea } from "@/components/ui/Field";
import { Pagination, Segmented, Stars } from "@/components/ui/Misc";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { useProviderProfile, useProviderTz } from "./shared";
import { cn } from "@/lib/cn";

const PAGE_SIZE = 10;

function SentimentBadge({ s }: { s: string }) {
  const tone = s === "positive" ? "jade" : s === "negative" ? "brick" : "neutral";
  return <Badge tone={tone}>{s}</Badge>;
}

/** Topics arrive as `aspect: “evidence quote”`; split so the aspect reads as a label and the quote can wrap. */
function TopicList({ label, tone, items }: { label: string; tone: "jade" | "brick"; items: { topic: string; count: number }[] }) {
  return (
    <div>
      <p className="eyebrow mb-1.5">{label}</p>
      <ul className="space-y-1.5">
        {items.slice(0, 6).map((c, i) => {
          const idx = c.topic.indexOf(":");
          const aspect = idx > 0 ? c.topic.slice(0, idx).trim() : c.topic;
          const quote = idx > 0 ? c.topic.slice(idx + 1).trim() : "";
          return (
            <li key={`${c.topic}-${i}`} className="flex items-start gap-2 text-[13px]">
              <Badge tone={tone} className="shrink-0">
                {aspect.replace(/_/g, " ")}
              </Badge>
              {quote && <span className="min-w-0 break-words pt-0.5 text-ink/80">{quote}</span>}
              <span className="ml-auto shrink-0 pt-0.5 font-mono text-xs text-muted" aria-label={`${c.count} mentions`}>
                ×{c.count}
              </span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function InsightsSummary({ providerId }: { providerId: string }) {
  const q = useQuery({
    queryKey: ["provider", "review-insights", providerId],
    queryFn: async () => (await api.get<ReviewInsights>(`/providers/${providerId}/review-insights`)).data,
  });
  if (q.isPending) return <Skeleton className="h-64" />;
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable compact feature="Review insights" endpoint={`GET /api/v1/providers/{id}/review-insights`} />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const d = q.data;
  const total = Object.values(d.distribution ?? {}).reduce((s, n) => s + n, 0) || 1;
  const sentTotal = (d.sentiment?.positive ?? 0) + (d.sentiment?.neutral ?? 0) + (d.sentiment?.negative ?? 0) || 1;
  const aspects = d.aspects ?? [];
  const strengths = aspects.filter((a) => a.label === "strength");
  const weaknesses = aspects.filter((a) => a.label !== "strength");
  const complaints = d.top_complaints ?? [];
  const praise = d.top_praise ?? [];
  const trend = d.trend ?? [];
  const sentiment = d.sentiment ?? { positive: 0, neutral: 0, negative: 0 };
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-baseline gap-3">
          <span className="font-display text-5xl leading-none">{d.rating_avg ? d.rating_avg.toFixed(1) : "—"}</span>
          <span className="text-sm text-muted">
            <Stars value={d.rating_avg} /> <br />
            {d.rating_count} reviews
          </span>
        </div>
        <EngineBadge engine={d.engine} />
      </div>
      <ul className="space-y-1">
        {[5, 4, 3, 2, 1].map((n) => {
          const c = d.distribution?.[String(n)] ?? 0;
          return (
            <li key={n} className="flex items-center gap-2 text-xs">
              <span className="w-3 font-mono">{n}</span>
              <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-paper-2" aria-hidden>
                <span className="block h-full rounded-full bg-ochre" style={{ width: `${(c / total) * 100}%` }} />
              </span>
              <span className="w-6 text-right font-mono text-muted">{c}</span>
            </li>
          );
        })}
      </ul>
      {d.summary && <p className="border-l-2 border-tangerine/60 pl-3 text-sm leading-relaxed text-ink/85">{d.summary}</p>}
      <div>
        <p className="eyebrow mb-1.5">Sentiment</p>
        <div className="flex h-2.5 overflow-hidden rounded-full" role="img" aria-label={`${sentiment.positive} positive, ${sentiment.neutral} neutral, ${sentiment.negative} negative`}>
          <span className="bg-jade" style={{ width: `${(sentiment.positive / sentTotal) * 100}%` }} />
          <span className="bg-line-strong" style={{ width: `${(sentiment.neutral / sentTotal) * 100}%` }} />
          <span className="bg-brick" style={{ width: `${(sentiment.negative / sentTotal) * 100}%` }} />
        </div>
        <p className="mt-1 flex gap-3 font-mono text-[11px] text-muted">
          <span>{sentiment.positive} positive</span>
          <span>{sentiment.neutral} neutral</span>
          <span>{sentiment.negative} negative</span>
        </p>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <div>
          <p className="eyebrow mb-1.5 text-jade">Strengths</p>
          {strengths.length ? (
            <ul className="space-y-1 text-sm">
              {strengths.map((a) => (
                <li key={a.aspect} className="flex justify-between gap-2">
                  <span>{titleCase(a.aspect)}</span>
                  <span className="font-mono text-xs text-muted">{a.mentions} mentions</span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted">None identified yet.</p>
          )}
        </div>
        <div>
          <p className="eyebrow mb-1.5 text-brick">To improve</p>
          {weaknesses.length ? (
            <ul className="space-y-1 text-sm">
              {weaknesses.map((a) => (
                <li key={a.aspect} className="flex justify-between gap-2">
                  <span>{titleCase(a.aspect)}</span>
                  <span className="font-mono text-xs text-muted">{a.mentions} mentions</span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted">No recurring complaints.</p>
          )}
        </div>
      </div>
      {praise.length > 0 && <TopicList label="Often praised" tone="jade" items={praise} />}
      {complaints.length > 0 && <TopicList label="Most mentioned complaints" tone="brick" items={complaints} />}
      {trend.length > 1 && (
        <div>
          <p className="eyebrow mb-1.5">Monthly average rating</p>
          <ul className="flex items-end gap-1.5" aria-label="Average rating per month">
            {trend.slice(-8).map((t) => (
              <li key={t.month} className="flex flex-1 flex-col items-center gap-1" title={`${formatMonth(t.month)}: ${t.avg_rating.toFixed(2)} from ${t.count} reviews`}>
                <span className="font-mono text-[10px] text-muted">{t.avg_rating.toFixed(1)}</span>
                <span className="block w-full rounded-t bg-ochre/80" style={{ height: `${Math.max(4, (t.avg_rating / 5) * 48)}px` }} aria-hidden />
                <span className="font-mono text-[9.5px] text-muted">{formatMonth(t.month).split(" ")[0]}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

function ReviewItem({ r, tz }: { r: Review; tz: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [body, setBody] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const respond = useMutation({
    mutationFn: () => api.post(`/reviews/${r.id}/response`, { body: body.trim() }),
    onSuccess: () => {
      toast.success("Response published", "Customers will see it under the review.");
      setOpen(false);
      setBody("");
      qc.invalidateQueries({ queryKey: ["provider", "reviews"] });
    },
    onError: (e) => setErr(errorMessage(e)),
  });
  return (
    <li className={cn("rounded-xl border bg-paper px-4 py-4", r.status === "hidden" ? "border-dashed border-line-strong opacity-80" : "border-line")}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <Stars value={r.rating} />
            <span className="text-sm font-medium">{r.customer_name}</span>
            {r.status !== "published" && (
              <Badge tone={r.status === "hidden" ? "neutral" : "brick"} icon={<EyeOff size={11} aria-hidden />}>
                {r.status === "hidden" ? "Hidden by moderation" : r.status}
              </Badge>
            )}
            {(r.report_count ?? 0) > 0 && <Badge tone="ochre">Reported ×{r.report_count}</Badge>}
          </div>
          <p className="mt-0.5 text-xs text-muted">
            {r.service_title} · {formatDate(r.created_at, tz)}
          </p>
        </div>
        {r.analysis && (
          <div className="flex items-center gap-1.5">
            <SentimentBadge s={r.analysis.sentiment} />
            <EngineBadge engine={r.analysis.engine} />
          </div>
        )}
      </div>
      {r.comment ? <p className="mt-2.5 text-[15px] leading-relaxed">{r.comment}</p> : <p className="mt-2.5 text-sm text-muted">No written comment.</p>}
      {r.analysis?.aspects && r.analysis.aspects.length > 0 ? (
        <ul className="mt-2.5 flex flex-wrap gap-1.5" aria-label="Detected aspects">
          {r.analysis.aspects.map((a) => (
            <li key={a.aspect + a.sentiment}>
              <Badge tone={a.sentiment === "positive" ? "jade" : a.sentiment === "negative" ? "brick" : "outline"}>
                {titleCase(a.aspect)}
                {a.evidence ? <span className="font-normal opacity-75"> · “{a.evidence}”</span> : null}
              </Badge>
            </li>
          ))}
        </ul>
      ) : null}
      {r.provider_response ? (
        <div className="mt-3 rounded-lg border-l-2 border-jade bg-jade-soft/40 px-3 py-2">
          <p className="eyebrow">Your response{r.responded_at ? ` · ${formatRelative(r.responded_at)}` : ""}</p>
          <p className="mt-0.5 text-sm">{r.provider_response}</p>
        </div>
      ) : open ? (
        <form
          className="mt-3 space-y-2"
          onSubmit={(e) => {
            e.preventDefault();
            setErr(null);
            if (body.trim().length < 2) {
              setErr("Write a response first.");
              return;
            }
            respond.mutate();
          }}
        >
          <Field label="Public response" hint="Thank the customer, address the issue, keep it polite. You can respond once.">
            {(p) => <Textarea {...p} value={body} onChange={(e) => setBody(e.target.value)} rows={3} maxLength={1000} autoFocus />}
          </Field>
          <FormError message={err} />
          <div className="flex gap-2">
            <Button type="submit" size="sm" loading={respond.isPending}>
              Publish response
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
          </div>
        </form>
      ) : (
        <Button size="sm" variant="outline" className="mt-3" icon={<MessageSquareReply size={14} />} onClick={() => setOpen(true)}>
          Respond
        </Button>
      )}
    </li>
  );
}

export function ProviderReviewsView() {
  const profile = useProviderProfile();
  const tz = useProviderTz();
  const [page, setPage] = useState(1);
  const [filter, setFilter] = useState<"all" | "unanswered" | "low">("all");
  const list = useQuery({
    queryKey: ["provider", "reviews", page],
    queryFn: () => api.get<Review[]>("/provider/reviews", { page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const shown = (list.data?.data ?? []).filter((r) => (filter === "unanswered" ? !r.provider_response : filter === "low" ? r.rating <= 3 : true));

  return (
    <div>
      <PageHeader eyebrow="Reputation" title="Reviews" description="Every review comes from a completed booking. Respond publicly — thoughtful replies win future customers." />
      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_360px]">
        <div>
          {list.isPending ? (
            <SkeletonRows rows={4} />
          ) : list.isError ? (
            isNotImplemented(list.error) ? (
              <FeatureUnavailable feature="Reviews" endpoint="GET /api/v1/provider/reviews" />
            ) : (
              <ErrorState error={list.error} retry={() => void list.refetch()} />
            )
          ) : !list.data.data.length ? (
            <EmptyState title="No reviews yet" description="Customers can review a booking after you mark it completed." />
          ) : (
            <>
              <Segmented
                label="Filter reviews"
                size="sm"
                value={filter}
                onChange={setFilter}
                className="mb-4"
                options={[
                  { value: "all", label: "All" },
                  { value: "unanswered", label: "Not answered" },
                  { value: "low", label: "3★ and below" },
                ]}
              />
              {shown.length ? (
                <ul className="space-y-3">
                  {shown.map((r) => (
                    <ReviewItem key={r.id} r={r} tz={tz} />
                  ))}
                </ul>
              ) : (
                <EmptyState title="Nothing matches this filter on this page" className="py-8" />
              )}
              <Pagination page={page} pageSize={PAGE_SIZE} total={list.data.meta?.total} onPage={setPage} />
            </>
          )}
        </div>
        <Panel eyebrow="What customers say" title="Review insights" className="lg:sticky lg:top-20">
          {profile.data ? <InsightsSummary providerId={profile.data.id} /> : profile.isError ? <ErrorState error={profile.error} /> : <Skeleton className="h-64" />}
        </Panel>
      </div>
    </div>
  );
}
