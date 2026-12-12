"use client";

import { keepPreviousData, useMutation, useQuery } from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { AlertTriangle, ArrowUpRight, Info, Lightbulb, MessageSquareText, Send } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { ForecastPoint, HistoryPoint, Insight, InsightAnswer, ProviderAnalytics, ProviderInsights, ProviderRiskModel } from "@/lib/api/types";
import { formatDate, formatDateTime, formatMoney, formatMoneyCompact, formatNumber, formatPercent, formatRelative, formatShortDate, tzLabel } from "@/lib/format";
import { EngineBadge } from "@/components/ai/AI";
import { StatusBadge } from "@/components/booking/Status";
import { ForecastChart, type ForecastDatum } from "@/components/charts/Charts";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel, Stat } from "@/components/ui/Card";
import { FormError, Input } from "@/components/ui/Field";
import { Badge } from "@/components/ui/Badge";
import { Mono, Segmented } from "@/components/ui/Misc";
import { ThinkingDots } from "@/components/ui/OrbitLoader";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton, SkeletonRows } from "@/components/ui/States";
import { PredictedTag, ProbabilityBar, TableWrap, td, th, useProviderTz } from "./shared";
import { cn } from "@/lib/cn";

/** Local view of GET /provider/analytics as the backend ships it (WAPE backtest; lists may be null from Go). */
interface Backtest {
  metric: string; // "wape"
  holdout_weeks: number;
  error: number;
  baseline: string; // "moving_average_4"
  baseline_error: number;
  beats_baseline: boolean;
}

type RiskModel = ProviderRiskModel;

/**
 * The API always sends a model card; with no trained model it is a placeholder
 * (version 0, trained_at "0001-01-01…", method "heuristic (no trained model yet)").
 */
function isTrained(m: RiskModel | null | undefined): boolean {
  if (!m || !(m.version > 0)) return false;
  if (/^heuristic/i.test(m.method ?? "")) return false;
  return !!m.trained_at && new Date(m.trained_at).getUTCFullYear() > 2000;
}

type AnalyticsPayload = Omit<ProviderAnalytics, "forecast" | "cancellation_risk" | "history"> & {
  history: HistoryPoint[] | null;
  forecast: {
    method: string;
    kind: "predicted";
    horizon_weeks: number;
    points: ForecastPoint[] | null;
    backtest?: Backtest | null;
    note?: string;
  } | null;
  cancellation_risk: ProviderAnalytics["cancellation_risk"] | null;
};

const BASELINE_LABELS: Record<string, string> = { moving_average_4: "4-week moving average" };

const titleCaseFirst = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

function buildSeries(a: AnalyticsPayload, metric: "bookings" | "revenue"): ForecastDatum[] {
  const hist: ForecastDatum[] = (a.history ?? []).map((h) => ({ x: h.week_start, actual: metric === "bookings" ? h.bookings : h.revenue_cents, predicted: null, band: null }));
  const fc: ForecastDatum[] = (a.forecast?.points ?? []).map((p) => ({
    x: p.week_start,
    actual: null,
    predicted: metric === "bookings" ? p.bookings : p.revenue_cents,
    // The API publishes an interval for bookings only; revenue is shown without a band rather than an invented one.
    band: metric === "bookings" ? [p.lower, p.upper] : null,
  }));
  return [...hist, ...fc];
}

function BacktestNote({ a }: { a: AnalyticsPayload }) {
  const bt = a.forecast?.backtest;
  if (!bt) {
    return (
      <p className="mt-3 rounded-xl border border-line bg-paper px-3.5 py-2.5 text-[13px] text-ink/85">
        <span className="font-medium">How reliable is this?</span> Not enough history yet to back-test the forecast against your past weeks — treat it as a rough guide.
      </p>
    );
  }
  const metric = (bt.metric || "error").toUpperCase();
  const baseline = BASELINE_LABELS[bt.baseline] ?? bt.baseline.replace(/_/g, " ");
  return (
    <p className="mt-3 rounded-xl border border-line bg-paper px-3.5 py-2.5 text-[13px] text-ink/85">
      <span className="font-medium">How reliable is this?</span> Backtest error ({metric}) <Mono>{formatPercent(bt.error)}</Mono> vs{" "}
      <Mono>{formatPercent(bt.baseline_error)}</Mono> for {baseline}
      {bt.holdout_weeks ? `, measured on the last ${bt.holdout_weeks} weeks you already completed` : ""}.{" "}
      {bt.beats_baseline ? "It beats the simple baseline, but treat it as a guide, not a promise." : "It does not beat the simple baseline yet — treat these numbers with caution."}
    </p>
  );
}

function ModelCard({ model, forecastMethod }: { model: RiskModel | null; forecastMethod?: string }) {
  if (!model || !isTrained(model)) {
    return (
      <Panel eyebrow="Model card" title="How the risk scores are made">
        <p className="text-sm text-ink/85">
          <Badge tone="ochre">{model?.method ? titleCaseFirst(model.method) : "Heuristic (no trained model yet)"}</Badge>
        </p>
        <p className="mt-3 text-sm text-muted">
          No cancellation model has been trained on the platform yet, so risk scores come from simple rules. A trained model takes over automatically once one has been trained on
          enough completed and cancelled bookings. Forecast method: <Mono>{forecastMethod ?? "—"}</Mono>.
        </p>
      </Panel>
    );
  }
  const features = model.features ?? [];
  const rows: [string, string][] = [
    ["Model", model.name],
    ["Method", model.method ?? "—"],
    ["Version", `v${model.version}`],
    ["AUC", model.auc != null ? model.auc.toFixed(2) : "—"],
    ["Baseline AUC", model.baseline_auc != null ? model.baseline_auc.toFixed(2) : "—"],
    ["Training samples", formatNumber(model.samples)],
    ["Cancel rate in data", model.positive_rate != null ? formatPercent(model.positive_rate) : "—"],
    ["Trained", model.trained_at ? formatRelative(model.trained_at) : "—"],
    ["Forecast method", forecastMethod ?? "—"],
  ];
  return (
    <Panel eyebrow="Model card" title="How the risk scores are made">
      <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-3 lg:grid-cols-5">
        {rows.map(([k, v]) => (
          <div key={k}>
            <dt className="eyebrow">{k}</dt>
            <dd className="mt-1 break-words font-mono text-[13px]">{v}</dd>
          </div>
        ))}
      </dl>
      {features.length > 0 && (
        <div className="mt-4">
          <p className="eyebrow">Signals the model looks at</p>
          <ul className="mt-2 flex flex-wrap gap-1.5">
            {features.map((f) => (
              <li key={f}>
                <Badge>{f.replace(/_/g, " ")}</Badge>
              </li>
            ))}
          </ul>
        </div>
      )}
      <p className="mt-4 text-xs text-muted">
        AUC is how well the model ranks bookings that were really cancelled above ones that were not (0.5 = coin flip, 1.0 = perfect); the baseline AUC is what a naive rule achieves on the
        same data. Scores are estimates based on past patterns, not facts about a customer.
      </p>
    </Panel>
  );
}

function ForecastBlock({ weeks }: { weeks: number }) {
  const tz = useProviderTz();
  const q = useQuery({
    queryKey: ["provider", "analytics", weeks],
    queryFn: async () => (await api.get<AnalyticsPayload>("/provider/analytics", { weeks })).data,
    placeholderData: keepPreviousData,
  });

  if (q.isPending) {
    return (
      <div className="space-y-5">
        <Skeleton className="h-[360px]" />
        <Skeleton className="h-[360px]" />
      </div>
    );
  }
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Analytics, forecasts and risk scores" endpoint="GET /api/v1/provider/analytics?weeks=26" />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const a = q.data;
  const next = a.forecast?.points?.[0];
  const horizonBookings = (a.forecast?.points ?? []).reduce((s, p) => s + p.bookings, 0);
  const horizonRevenue = (a.forecast?.points ?? []).reduce((s, p) => s + p.revenue_cents, 0);
  const history = a.history ?? [];
  const lastActual = history[history.length - 1];
  const cancellation = a.cancellation_risk ?? [];
  const churn = a.churn_risk ?? [];
  const performance = a.service_performance ?? [];
  const trained = isTrained(a.model);

  return (
    <div className="space-y-5">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label="Last full week · actual" value={lastActual ? formatNumber(lastActual.bookings) : "—"} hint={lastActual ? `${formatMoney(lastActual.revenue_cents)} gross · week of ${formatShortDate(lastActual.week_start)}` : "No history yet"} tone="jade" />
        <Stat
          label={
            <span className="inline-flex items-center gap-1.5">
              Next week <PredictedTag />
            </span>
          }
          value={next ? `≈${formatNumber(next.bookings, 1)}` : "—"}
          hint={next ? `likely ${formatNumber(next.lower, 1)}–${formatNumber(next.upper, 1)} bookings` : undefined}
          tone="tangerine"
        />
        <Stat
          label={
            <span className="inline-flex items-center gap-1.5">
              Next {a.forecast?.horizon_weeks ?? 0} weeks <PredictedTag />
            </span>
          }
          value={`≈${formatNumber(horizonBookings, 0)}`}
          hint="bookings in total"
          tone="tangerine"
        />
        <Stat
          label={
            <span className="inline-flex items-center gap-1.5">
              Revenue outlook <PredictedTag />
            </span>
          }
          value={`≈${formatMoneyCompact(horizonRevenue)}`}
          hint={`over ${a.forecast?.horizon_weeks ?? 0} weeks`}
          tone="tangerine"
        />
      </div>

      <Panel eyebrow={`Weekly bookings · method ${a.forecast?.method ?? "—"}`} title="Bookings: actual vs predicted">
        <ForecastChart
          data={buildSeries(a, "bookings")}
          valueLabel="Bookings"
          formatValue={(v) => formatNumber(v, 1)}
          formatX={(x) => formatShortDate(x)}
          caption="Weekly bookings: solid line is actual history, dashed line is the forecast with a shaded likely range"
        />
        <BacktestNote a={a} />
        {a.forecast?.note && (
          <p className="mt-2 flex items-start gap-1.5 text-xs text-muted">
            <Info size={13} className="mt-px shrink-0" aria-hidden /> {a.forecast.note}
          </p>
        )}
      </Panel>

      <Panel eyebrow="Weekly revenue" title="Revenue: actual vs predicted">
        <ForecastChart
          data={buildSeries(a, "revenue")}
          valueLabel="Revenue"
          formatValue={(v) => formatMoneyCompact(v)}
          formatX={(x) => formatShortDate(x)}
          caption="Weekly revenue: solid line is actual, dashed line is predicted"
        />
        <p className="mt-2 text-xs text-muted">
          Revenue here is the booking price of completed jobs, before the platform fee. The API publishes a likely range for bookings only, so no band is drawn for revenue.
        </p>
      </Panel>

      <div className="grid items-start gap-5 xl:grid-cols-2">
        <Panel
          eyebrow="Upcoming bookings that may be cancelled"
          title="Cancellation risk"
          actions={
            trained && a.model ? (
              <Badge tone="jade">Trained model · v{a.model.version}</Badge>
            ) : (
              <Badge tone="ochre">Heuristic (no trained model yet)</Badge>
            )
          }
        >
          {!cancellation.length ? (
            <p className="text-sm text-muted">No upcoming bookings flagged.</p>
          ) : (
            <TableWrap label="Cancellation risk">
              <table className="w-full min-w-[620px]">
                <thead>
                  <tr className="border-b border-line">
                    <th className={th}>Booking</th>
                    <th className={th}>Starts</th>
                    <th className={th}>Status</th>
                    <th className={th}>Risk</th>
                    <th className={th}>Why</th>
                  </tr>
                </thead>
                <tbody>
                  {cancellation.map((r) => (
                    <tr key={r.booking_id} className="border-b border-line/60">
                      <td className={td}>
                        <Link href={`/provider/bookings/${r.booking_id}`} className="inline-flex items-center gap-1 font-mono text-[13px] text-jade hover:underline">
                          {r.reference} <ArrowUpRight size={12} aria-hidden />
                        </Link>
                      </td>
                      <td className={cn(td, "whitespace-nowrap font-mono text-[13px]")}>{formatDateTime(r.starts_at, tz)}</td>
                      <td className={td}>{r.status ? <StatusBadge status={r.status} short /> : "—"}</td>
                      <td className={td}>
                        <ProbabilityBar value={r.probability} label={`${Math.round(r.probability * 100)} percent predicted chance of cancellation`} />
                      </td>
                      <td className={cn(td, "text-[13px] text-ink/80")}>
                        <ul className="list-disc space-y-0.5 pl-4">
                          {(r.factors ?? []).map((f) => (
                            <li key={f}>{f}</li>
                          ))}
                        </ul>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          <p className="mt-3 text-xs text-muted">
            {trained
              ? "Probabilities are model predictions"
              : "No model has been trained on your history yet, so these scores come from simple rules (lead time, customer history)"}{" "}
            ({tzLabel(tz)}). Consider a friendly reminder — never cancel on a customer because of a score.
          </p>
        </Panel>

        <Panel eyebrow="Regulars who have gone quiet" title="Churn risk">
          {!churn.length ? (
            <p className="text-sm text-muted">No repeat customers at risk right now.</p>
          ) : (
            <ul className="divide-y divide-line">
              {churn.map((c) => (
                <li key={c.customer_name + c.last_booking_at} className="flex flex-wrap items-start justify-between gap-3 py-3">
                  <div className="min-w-0">
                    <p className="font-medium">{c.customer_name}</p>
                    <p className="text-xs text-muted">
                      {c.bookings} booking{c.bookings === 1 ? "" : "s"} · last {formatRelative(c.last_booking_at)} ({formatDate(c.last_booking_at, tz)})
                    </p>
                    <p className="mt-1 text-[13px] text-ink/80">{c.reason}</p>
                  </div>
                  <ProbabilityBar value={c.probability} label={`${Math.round(c.probability * 100)} percent predicted churn probability`} />
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>

      <Panel eyebrow={`Last ${weeks} weeks · actual`} title="Service performance">
        {!performance.length ? (
          <p className="text-sm text-muted">No bookings in this period.</p>
        ) : (
          <>
          <TableWrap label="Service performance">
            <table className="w-full min-w-[560px]">
              <thead>
                <tr className="border-b border-line">
                  <th className={th}>Service</th>
                  <th className={cn(th, "text-right")}>Completed</th>
                  <th className={cn(th, "text-right")}>Net earned</th>
                  <th className={cn(th, "text-right")}>Cancelled</th>
                  <th className={cn(th, "text-right")}>Rating (all time)</th>
                </tr>
              </thead>
              <tbody>
                {performance.map((s) => (
                  <tr key={s.service_id} className="border-b border-line/60">
                    <td className={td}>
                      <Link href={`/provider/services/${s.service_id}`} className="hover:text-jade">
                        {s.title}
                      </Link>
                    </td>
                    <td className={cn(td, "text-right font-mono tabular")}>{s.bookings}</td>
                    <td className={cn(td, "text-right font-mono tabular")}>{formatMoney(s.revenue_cents)}</td>
                    <td className={cn(td, "text-right font-mono tabular", s.cancellation_rate > 0.2 && "text-brick")}>{formatPercent(s.cancellation_rate)}</td>
                    <td className={cn(td, "text-right font-mono tabular")}>{s.rating_avg ? s.rating_avg.toFixed(2) : "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <p className="mt-2 text-xs text-muted">Completed jobs and earnings after the platform fee, for bookings that started in this window.</p>
          </>
        )}
      </Panel>

      <ModelCard model={a.model} forecastMethod={a.forecast?.method} />
    </div>
  );
}

const KIND_STYLE: Record<Insight["kind"], { icon: typeof Lightbulb; tone: string; label: string }> = {
  opportunity: { icon: Lightbulb, tone: "border-jade/30 bg-jade-soft/50 text-jade-deep", label: "Opportunity" },
  risk: { icon: AlertTriangle, tone: "border-brick/30 bg-brick-soft/60 text-brick", label: "Risk" },
  info: { icon: Info, tone: "border-line-strong bg-paper-2 text-ink", label: "Info" },
};

/** Insight values are raw: `*_rate` is a 0–1 fraction, `*_pct` already a percent, `*_cents`/`*_revenue` money in poisha. */
function formatInsightValue(metric: string, value: unknown): string {
  if (typeof value !== "number") return value == null ? "—" : String(value);
  if (metric.endsWith("_rate")) return formatPercent(value);
  if (metric.endsWith("_pct")) return `${value > 0 ? "+" : ""}${formatPercent(value, 0, true)}`;
  if (metric.endsWith("_cents") || metric.endsWith("_revenue")) return formatMoney(value);
  return formatNumber(value, Number.isInteger(value) ? 0 : 2);
}

function InsightsList() {
  const q = useQuery({
    queryKey: ["provider", "insights"],
    queryFn: async () => (await api.get<ProviderInsights>("/provider/insights")).data,
  });
  if (q.isPending) return <SkeletonRows rows={3} />;
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable compact feature="Business insights" endpoint="GET /api/v1/provider/insights" />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const d = q.data;
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center gap-2 text-xs text-muted">
        <EngineBadge engine={d.engine} /> Generated {d.generated_at ? formatRelative(d.generated_at) : "recently"} from your own bookings and reviews.
      </div>
      {!(d.insights ?? []).length ? (
        <EmptyState title="No insights yet" description="Insights appear once you have a few weeks of bookings." className="py-8" />
      ) : (
        <ul className="space-y-3">
          {(d.insights ?? []).map((ins, i) => {
            const st = KIND_STYLE[ins.kind] ?? KIND_STYLE.info;
            const Icon = st.icon;
            return (
              <motion.li
                key={ins.title + i}
                initial={{ opacity: 0, y: 6 }}
                whileInView={{ opacity: 1, y: 0 }}
                viewport={{ once: true }}
                transition={{ delay: i * 0.05 }}
                className="rounded-xl border border-line bg-paper px-4 py-3.5"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <p className="flex items-start gap-2 font-medium">
                    <span className={cn("mt-0.5 inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border", st.tone)} aria-hidden>
                      <Icon size={13} />
                    </span>
                    <span>
                      <span className="sr-only">{st.label}: </span>
                      {ins.title}
                    </span>
                  </p>
                  {ins.metric && (
                    <span className="rounded-full border border-line px-2 py-0.5 font-mono text-[11px]">
                      {ins.metric.replace(/_/g, " ")}: {formatInsightValue(ins.metric, ins.value)}
                    </span>
                  )}
                </div>
                <p className="mt-1.5 pl-8 text-sm text-ink/80">{ins.detail}</p>
                {(ins.evidence ?? []).length > 0 && (
                  <ul className="mt-2 space-y-0.5 pl-8 text-[13px] text-muted">
                    {ins.evidence.map((e) => (
                      <li key={e} className="before:mr-1.5 before:content-['—']">
                        {e}
                      </li>
                    ))}
                  </ul>
                )}
              </motion.li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

const EXAMPLES = ["Which service earned the most last month?", "What day of the week am I busiest?", "How many bookings were cancelled in the last 30 days?", "What do customers complain about most?"];

function AskYourData() {
  const [question, setQuestion] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const ask = useMutation({
    mutationFn: async (q: string) => (await api.post<InsightAnswer>("/provider/insights/ask", { question: q })).data,
  });
  const submit = (q: string) => {
    const v = q.trim();
    setErr(null);
    if (v.length < 4) {
      setErr("Ask a full question.");
      return;
    }
    setQuestion(v);
    ask.mutate(v);
  };
  return (
    <div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit(question);
        }}
        className="flex flex-col gap-2 sm:flex-row"
      >
        <label htmlFor="ask-data" className="sr-only">
          Ask a question about your business data
        </label>
        <Input id="ask-data" value={question} onChange={(e) => setQuestion(e.target.value)} placeholder="e.g. Which service has the most cancellations?" maxLength={300} />
        <Button type="submit" variant="ink" icon={<Send size={15} />} loading={ask.isPending} className="shrink-0">
          Ask
        </Button>
      </form>
      <div className="mt-2 flex flex-wrap gap-1.5">
        {EXAMPLES.map((ex) => (
          <button key={ex} type="button" onClick={() => submit(ex)} className="rounded-full border border-line bg-paper px-3 py-1 text-xs text-ink/80 hover:border-ink">
            {ex}
          </button>
        ))}
      </div>
      <FormError message={err} />
      <div aria-live="polite" className="mt-4">
        {ask.isPending && <ThinkingDots label="Looking through your bookings" />}
        {ask.isError &&
          (isNotImplemented(ask.error) ? (
            <FeatureUnavailable compact feature="“Ask your data”" endpoint="POST /api/v1/provider/insights/ask" />
          ) : (
            <FormError message={errorMessage(ask.error)} />
          ))}
        <AnimatePresence>
          {ask.data && !ask.isPending && (
            <motion.div initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} className="rounded-xl border border-line bg-paper px-4 py-4">
              <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                <p className="eyebrow">Answer</p>
                <EngineBadge engine={ask.data.engine} />
              </div>
              <p className="whitespace-pre-line text-[15px] leading-relaxed">{ask.data.answer}</p>
              {(ask.data.facts ?? []).length > 0 && (
                <dl className="mt-3 grid gap-2 border-t border-line pt-3 sm:grid-cols-2">
                  {(ask.data.facts ?? []).map((f) => (
                    <div key={f.label} className="flex items-baseline justify-between gap-3 text-sm">
                      <dt className="text-muted">{f.label}</dt>
                      <dd className="font-mono tabular">{String(f.value)}</dd>
                    </div>
                  ))}
                </dl>
              )}
              {(ask.data.tools_used ?? []).length > 0 && (
                <p className="mt-3 flex flex-wrap items-center gap-1.5 text-xs text-muted">
                  Queried:
                  {(ask.data.tools_used ?? []).map((t) => (
                    <span key={t} className="rounded-full border border-line px-2 py-0.5 font-mono text-[10.5px]">
                      {t}
                    </span>
                  ))}
                </p>
              )}
              <p className="mt-2 text-xs text-muted">Answers only use your own business data. Double-check figures before acting on them.</p>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
}

export function ProviderAnalyticsView() {
  const [weeks, setWeeks] = useState<"12" | "26" | "52">("26");
  return (
    <div>
      <PageHeader
        eyebrow="Analytics"
        title={
          <>
            What happened, and what <em className="italic">might</em> happen
          </>
        }
        description="Solid lines are your real bookings. Dashed lines and shaded bands are predictions — they are estimates, not bookings that exist."
        actions={
          <Segmented
            label="History window"
            size="sm"
            value={weeks}
            onChange={setWeeks}
            options={[
              { value: "12", label: "12 wk" },
              { value: "26", label: "26 wk" },
              { value: "52", label: "52 wk" },
            ]}
          />
        }
      />
      <ForecastBlock weeks={Number(weeks)} />
      <div className="mt-5 grid items-start gap-5 xl:grid-cols-[1.1fr_1fr]">
        <Panel eyebrow="Generated from your data" title="Insights">
          <InsightsList />
        </Panel>
        <Panel
          eyebrow={
            <span className="inline-flex items-center gap-1.5">
              <MessageSquareText size={12} aria-hidden /> BI assistant
            </span>
          }
          title="Ask your data"
        >
          <AskYourData />
        </Panel>
      </div>
    </div>
  );
}
