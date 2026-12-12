"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FlaskConical } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { AdminAIOverview, EvalReport } from "@/lib/api/types";
import { formatNumber, formatShortDate } from "@/lib/format";
import { PageHeader, Panel, SectionLabel, Stat } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Field, FormError, Input, Switch } from "@/components/ui/Field";
import { EmptyState, QueryState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { EngineBadge } from "@/components/ai/AI";
import { MiniBars, TimeSeriesChart } from "@/components/charts/Charts";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, TzNote } from "@/components/admin/kit";
import { pretty } from "@/components/admin/tickets/shared";
import { cn } from "@/lib/cn";

/** Flat settings shape served by GET/PUT /admin/ai/settings (either budget field may be set). */
type AISettings = {
  features: Record<string, boolean>;
  daily_user_requests: number;
  daily_user_tokens: number;
  /** The stored limit. */
  daily_budget_usd?: number | null;
  /** Derived by the server (daily × 30); PUT prefers daily_budget_usd when both are sent. */
  monthly_budget_usd?: number | null;
};

const usd = (v: number) => `$${v < 1 ? v.toFixed(3) : v.toFixed(2)}`;
const day = (d: string) => formatShortDate(d.length === 10 ? `${d}T12:00:00+06:00` : d);

export function AdminAI() {
  const overview = useQuery({
    queryKey: ["admin", "ai", "overview"],
    queryFn: async () => (await api.get<AdminAIOverview>("/admin/ai/overview")).data,
  });

  return (
    <div className="space-y-8">
      <PageHeader
        eyebrow="Admin · Intelligence"
        title="AI insights"
        description="Which models are in use, what they cost, how often deterministic baselines answer instead, and how the offline evaluation scores."
        actions={<TzNote />}
      />
      <section>
        <SectionLabel n={1} className="mb-3">
          Usage & providers
        </SectionLabel>
        <QueryState query={overview} feature="AI usage overview" endpoint="GET /api/v1/admin/ai/overview" loading={<Skeleton className="h-72 w-full" />}>
          {(o) => <Overview o={o} />}
        </QueryState>
      </section>
      <section>
        <SectionLabel n={2} className="mb-3">
          Offline evaluation
        </SectionLabel>
        <Evaluation latestFromOverview={overview.data?.latest_eval ?? null} />
      </section>
      <section>
        <SectionLabel n={3} className="mb-3">
          Feature switches & budget
        </SectionLabel>
        <Settings />
      </section>
    </div>
  );
}

function Overview({ o }: { o: AdminAIOverview }) {
  const sentiment = o.review_sentiment ?? { positive: 0, neutral: 0, negative: 0 };
  const sentimentTotal = sentiment.positive + sentiment.neutral + sentiment.negative;
  const usageSeries = o.usage_series ?? [];
  const byFeature = o.by_feature ?? [];
  const topAspects = o.top_aspects ?? [];
  const chatOff = !o.providers.chat || o.providers.chat === "none";
  // The live server reports embeddings as "<provider>:<model>", e.g. "local:hash-concepts-v1".
  const [embProvider, ...embModelParts] = (o.providers.embeddings || "").split(":");
  const embModel = embModelParts.join(":");
  const embLocal = embProvider === "local";
  return (
    <div className="space-y-4">
      <div className="grid gap-3 md:grid-cols-2">
        <div className={cn("rounded-[var(--radius-card)] border p-4", chatOff ? "border-line bg-paper-2/60" : "border-tangerine/40 bg-paper-3")}>
          <p className="eyebrow">Chat / generation model</p>
          <p className="mt-1 font-display text-3xl">{chatOff ? "None configured" : pretty(o.providers.chat)}</p>
          {!chatOff && o.providers.model && <p className="mt-0.5 font-mono text-xs text-muted">{o.providers.model}</p>}
          <p className="mt-1 text-sm text-muted">
            {chatOff
              ? "No language-model key is set, so every AI feature answers with deterministic baselines. The UI labels those answers “Smart rules”."
              : "Language-model answers are labelled “AI”. When the model fails, times out or exceeds budget, the baseline answers instead (counted as fallbacks)."}
          </p>
        </div>
        <div className="rounded-[var(--radius-card)] border border-line bg-paper-3 p-4">
          <p className="eyebrow">Embeddings (semantic search, RAG)</p>
          <p className="mt-1 font-display text-3xl">{embProvider ? pretty(embProvider) : "—"}</p>
          {embModel && <p className="mt-0.5 font-mono text-xs text-muted">{embModel}</p>}
          <p className="mt-1 text-sm text-muted">
            {embLocal ? "Computed locally — no text leaves the server for embeddings." : "Embeddings are computed by the external provider."}
            {o.providers.pgvector !== undefined && (o.providers.pgvector ? " Vectors are indexed with pgvector." : " The pgvector extension is not enabled on this database.")}
          </p>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-5">
        <Stat label="Model requests today" value={formatNumber(o.usage_today.requests)} hint="Answered by the language model" />
        <Stat label="Tokens today" value={formatNumber(o.usage_today.tokens)} />
        <Stat label="Cost today" value={usd(o.usage_today.cost_usd)} tone="tangerine" />
        <Link href="/admin/fraud" className="rounded-[var(--radius-card)] hover:outline hover:outline-1 hover:outline-ink">
          <Stat label="Open fraud flags" value={formatNumber(o.open_fraud_flags)} tone={o.open_fraud_flags ? "brick" : "default"} className="h-full" />
        </Link>
        <Stat label="Customers at churn risk" value={formatNumber(o.churn_at_risk)} tone="ochre" hint="Predicted, across providers" />
      </div>

      <div className="grid gap-4 xl:grid-cols-2">
        <Panel title="Model requests per day" eyebrow="All AI features, last 14 days">
          {usageSeries.length ? (
            <TimeSeriesChart data={usageSeries.map((p) => ({ x: p.date, y: p.requests }))} valueLabel="Requests" formatValue={(v) => formatNumber(v)} formatX={day} caption="AI requests per day" />
          ) : (
            <p className="text-sm text-muted">No AI requests recorded yet.</p>
          )}
        </Panel>
        <Panel title="Cost per day" eyebrow="USD, as reported by the provider">
          {usageSeries.length ? (
            <TimeSeriesChart data={usageSeries.map((p) => ({ x: p.date, y: p.cost_usd }))} valueLabel="Cost" formatValue={usd} formatX={day} caption="AI cost in US dollars per day" />
          ) : (
            <p className="text-sm text-muted">No cost recorded.</p>
          )}
        </Panel>
      </div>
      {usageSeries.some((p) => p.fallbacks > 0) && (
        <Panel title="Smart-rules answers per day" eyebrow="Baseline answers, including model fallbacks (failure, timeout, budget)">
          <MiniBars data={usageSeries.map((p) => ({ x: day(p.date), y: p.fallbacks }))} formatValue={(v) => formatNumber(v)} caption="Daily count of requests answered by deterministic baselines" />
        </Panel>
      )}

      <Panel title="By feature" eyebrow="Model vs smart-rules answers" bodyClassName="p-0">
        <DataTable
          className="rounded-none border-0"
          caption="AI requests by feature"
          rows={byFeature}
          rowKey={(f) => f.feature}
          empty={<p className="p-5 text-sm text-muted">No feature usage yet.</p>}
          columns={[
            { key: "feature", header: "Feature", cell: (f) => <span className="font-medium">{pretty(f.feature)}</span> },
            { key: "requests", header: "Requests", align: "right", mono: true, cell: (f) => formatNumber(f.requests) },
            {
              key: "split",
              header: "AI vs Smart rules",
              cell: (f) => {
                const total = Math.max(1, f.llm + f.baseline);
                return (
                  <span className="flex min-w-[180px] items-center gap-2">
                    <span className="flex h-2 flex-1 overflow-hidden rounded-full bg-paper-2" role="img" aria-label={`${f.llm} model answers, ${f.baseline} baseline answers`}>
                      <span className="h-full bg-tangerine" style={{ width: `${(f.llm / total) * 100}%` }} />
                      <span className="h-full bg-ink/60" style={{ width: `${(f.baseline / total) * 100}%`, marginLeft: f.llm && f.baseline ? 2 : 0 }} />
                    </span>
                    <span className="font-mono text-[11px] text-muted">
                      {f.llm}/{f.baseline}
                    </span>
                  </span>
                );
              },
            },
            {
              key: "errors",
              header: "Errors",
              align: "right",
              cell: (f) => (f.errors ? <Badge tone="brick">{f.errors}</Badge> : <span className="font-mono text-xs text-muted">0</span>),
            },
          ]}
        />
        <div className="flex flex-wrap gap-4 border-t border-line px-5 py-2.5 text-xs text-muted">
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2 w-4 rounded-sm bg-tangerine" aria-hidden /> AI (language model)
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2 w-4 rounded-sm bg-ink/60" aria-hidden /> Smart rules (baseline)
          </span>
        </div>
      </Panel>

      <div className="grid gap-4 xl:grid-cols-2">
        <Panel title="Review sentiment" eyebrow="All analysed reviews">
          {sentimentTotal ? (
            <div className="space-y-3">
              <div className="flex h-3 overflow-hidden rounded-full" role="img" aria-label={`Positive ${sentiment.positive}, neutral ${sentiment.neutral}, negative ${sentiment.negative}`}>
                <span className="bg-jade" style={{ width: `${(sentiment.positive / sentimentTotal) * 100}%` }} />
                <span className="ml-0.5 bg-line-strong" style={{ width: `${(sentiment.neutral / sentimentTotal) * 100}%` }} />
                <span className="ml-0.5 bg-brick" style={{ width: `${(sentiment.negative / sentimentTotal) * 100}%` }} />
              </div>
              <dl className="grid grid-cols-3 gap-2 text-sm">
                {(
                  [
                    ["Positive", sentiment.positive, "bg-jade"],
                    ["Neutral", sentiment.neutral, "bg-line-strong"],
                    ["Negative", sentiment.negative, "bg-brick"],
                  ] as const
                ).map(([l, v, c]) => (
                  <div key={l}>
                    <dt className="flex items-center gap-1.5 text-xs text-muted">
                      <span className={cn("h-2 w-2 rounded-full", c)} aria-hidden />
                      {l}
                    </dt>
                    <dd className="font-mono tabular">
                      {formatNumber(v)} <span className="text-xs text-muted">({Math.round((v / sentimentTotal) * 100)}%)</span>
                    </dd>
                  </div>
                ))}
              </dl>
            </div>
          ) : (
            <p className="text-sm text-muted">No analysed reviews yet.</p>
          )}
        </Panel>
        <Panel title="Aspects customers mention" eyebrow="Average sentiment per aspect (−1 … +1)">
          {topAspects.length ? (
            <ul className="space-y-2">
              {topAspects.map((a) => {
                const pct = Math.min(1, Math.abs(a.score)) * 50;
                return (
                  <li key={a.aspect} className="grid grid-cols-[130px_1fr_48px] items-center gap-3 text-sm">
                    <span className="truncate">
                      {pretty(a.aspect)}
                      {a.mentions != null && <span className="ml-1.5 font-mono text-[11px] text-muted">×{formatNumber(a.mentions)}</span>}
                    </span>
                    <span className="relative h-2 rounded-full bg-paper-2" aria-hidden>
                      <span className="absolute inset-y-0 left-1/2 w-px bg-line-strong" />
                      <span
                        className={cn("absolute inset-y-0 rounded-full", a.score >= 0 ? "bg-jade" : "bg-brick")}
                        style={a.score >= 0 ? { left: "50%", width: `${pct}%` } : { right: "50%", width: `${pct}%` }}
                      />
                    </span>
                    <span className="text-right font-mono text-xs tabular">
                      {a.score > 0 ? "+" : ""}
                      {a.score.toFixed(2)}
                    </span>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="text-sm text-muted">No aspect data yet.</p>
          )}
        </Panel>
      </div>
    </div>
  );
}


/**
 * Shape served by GET/POST /admin/ai/eval. `status: "skipped"` means every case
 * was skipped for missing data — the server sets `pass: true` for it, but it
 * measured nothing, so the UI shows "Not evaluated", never "Passed".
 */
type EvalSuiteStatus = "pass" | "fail" | "skipped";
type EvalSuite = {
  name: string;
  engine?: string;
  cases: number;
  passed: number;
  skipped?: number;
  metric: string;
  value: number;
  threshold?: number;
  pass?: boolean;
  status?: EvalSuiteStatus;
  failures?: string[];
};
type EvalRun = {
  id: string;
  ran_at: string;
  engine: string;
  suites: EvalSuite[];
  passed?: boolean;
  duration?: string;
};

function suiteStatus(s: EvalSuite): EvalSuiteStatus {
  if (s.status === "pass" || s.status === "fail" || s.status === "skipped") return s.status;
  if (s.cases > 0 && (s.skipped ?? 0) >= s.cases) return "skipped";
  if (typeof s.pass === "boolean") return s.pass ? "pass" : "fail";
  return s.passed >= s.cases ? "pass" : "fail";
}

const SUITE_BADGE: Record<EvalSuiteStatus, { tone: "jade" | "brick" | "neutral"; text: string }> = {
  pass: { tone: "jade", text: "Passed" },
  fail: { tone: "brick", text: "Failed" },
  skipped: { tone: "neutral", text: "Not evaluated" },
};

const isInfo = (line: string) => line.trimStart().startsWith("(info)");

function Evaluation({ latestFromOverview }: { latestFromOverview: EvalReport | null }) {
  const qc = useQueryClient();
  const toast = useToast();
  const latest = useQuery({
    queryKey: ["admin", "ai", "eval"],
    queryFn: async () => (await api.get<EvalRun | null>("/admin/ai/eval")).data ?? null,
  });
  const run = useMutation({
    mutationFn: async () => (await api.post<EvalRun>("/admin/ai/eval")).data,
    onSuccess: (r) => {
      if (r) {
        const counts = r.suites.reduce((acc, s) => ({ ...acc, [suiteStatus(s)]: (acc[suiteStatus(s)] ?? 0) + 1 }), {} as Partial<Record<EvalSuiteStatus, number>>);
        const parts = [`${counts.pass ?? 0} passed`, counts.fail ? `${counts.fail} failed` : null, counts.skipped ? `${counts.skipped} not evaluated` : null].filter(Boolean);
        toast.success("Evaluation finished", parts.join(" · "));
      } else {
        toast.success("Evaluation finished");
      }
      qc.setQueryData(["admin", "ai", "eval"], r);
      qc.invalidateQueries({ queryKey: ["admin", "ai", "overview"] });
    },
    onError: (e) => toast.error("Evaluation failed", errorMessage(e)),
  });

  return (
    <Panel
      title="Evaluation report"
      eyebrow="Fixed test cases for search, triage, sentiment, RAG…"
      actions={
        <Button size="sm" variant="ink" icon={<FlaskConical size={14} />} loading={run.isPending} onClick={() => run.mutate()} disabled={latest.isError}>
          Run evaluation
        </Button>
      }
    >
      <QueryState query={latest} feature="The AI evaluation suite" endpoint="GET /api/v1/admin/ai/eval" loading={<SkeletonRows rows={3} />}>
        {(report) => {
          const r = report ?? (latestFromOverview as EvalRun | null);
          if (!r) return <EmptyState title="No evaluation yet" description="Run the suite to measure each AI feature against its fixed test cases." />;
          return <EvalReportView r={r} />;
        }}
      </QueryState>
    </Panel>
  );
}

function EvalReportView({ r }: { r: EvalRun }) {
  const statuses = r.suites.map(suiteStatus);
  const failed = statuses.filter((s) => s === "fail").length;
  const skipped = statuses.filter((s) => s === "skipped").length;
  const evaluated = statuses.length - skipped;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        {failed ? (
          <Badge tone="brick">
            {failed} of {evaluated} evaluated suites failed
          </Badge>
        ) : evaluated ? (
          <Badge tone="jade">All {evaluated} evaluated suites passed</Badge>
        ) : (
          <Badge tone="neutral">Nothing evaluated</Badge>
        )}
        {skipped > 0 && <Badge tone="neutral">{skipped} not evaluated — data missing</Badge>}
        <EngineBadge engine={r.engine} />
        <span className="text-muted">
          Ran <AdminTime iso={r.ran_at} />
          {r.duration ? ` · took ${r.duration}` : ""}
        </span>
      </div>

      <ul className="divide-y divide-line overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-3">
        {r.suites.map((s) => {
          const st = suiteStatus(s);
          const badge = SUITE_BADGE[st];
          const skippedCases = s.skipped ?? 0;
          const scored = Math.max(0, s.cases - skippedCases);
          const failures = s.failures ?? [];
          const real = failures.filter((f) => !isInfo(f));
          return (
            <li key={s.name} className={cn("px-4 py-3", st === "skipped" && "bg-paper-2/50")}>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                <span className={cn("min-w-[160px] flex-1 font-medium", st === "skipped" && "text-muted")}>{pretty(s.name)}</span>
                <Badge tone={badge.tone}>{badge.text}</Badge>
                {s.engine && <EngineBadge engine={s.engine} />}
                <span className="font-mono text-xs tabular text-muted">
                  {st === "skipped" ? (
                    <>
                      0/{s.cases} scored · {skippedCases} skipped
                    </>
                  ) : (
                    <>
                      {s.passed}/{scored} passed{skippedCases ? ` · ${skippedCases} skipped` : ""}
                    </>
                  )}
                </span>
                <span className="font-mono text-xs tabular">
                  <span className="text-muted">{s.metric} </span>
                  {st === "skipped" ? (
                    <span className="text-muted">—</span>
                  ) : (
                    <span className={st === "fail" ? "text-brick" : "text-ink"}>{Number.isInteger(s.value) ? s.value : s.value.toFixed(3)}</span>
                  )}
                  {typeof s.threshold === "number" && s.threshold > 0 && <span className="text-muted"> / needs ≥ {s.threshold}</span>}
                </span>
              </div>
              {failures.length > 0 && (
                <details className="group mt-2" open={st === "fail" && real.length <= 3}>
                  <summary className="cursor-pointer select-none text-xs text-muted hover:text-ink">
                    {real.length ? `${real.length} failing case${real.length === 1 ? "" : "s"}` : "Notes"}
                    {real.length > 0 && failures.length > real.length ? ` · ${failures.length - real.length} note${failures.length - real.length === 1 ? "" : "s"}` : ""}
                  </summary>
                  <ul className="mt-1.5 space-y-1 border-l-2 border-line pl-3">
                    {failures.map((f, i) =>
                      isInfo(f) ? (
                        <li key={i} className="text-xs italic text-muted">
                          {f.trimStart().replace(/^\(info\)\s*/, "")}
                        </li>
                      ) : (
                        <li key={i} className="font-mono text-[11px] leading-relaxed text-brick">
                          {f}
                        </li>
                      ),
                    )}
                  </ul>
                </details>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Settings() {
  const settings = useQuery({
    queryKey: ["admin", "ai", "settings"],
    queryFn: async () => (await api.get<AISettings>("/admin/ai/settings")).data,
  });
  return (
    <QueryState query={settings} feature="AI settings" endpoint="GET /api/v1/admin/ai/settings" loading={<SkeletonRows rows={3} />}>
      {(s) => <SettingsForm key={JSON.stringify(s)} initial={s} />}
    </QueryState>
  );
}


// Switches whose "off" means something other than "no language model".
const FEATURE_HINTS: Record<string, string> = {
  search: "Off: keyword search only (no semantic matching).",
  recommendations: "Off: popular services only (no personalisation).",
};

function SettingsForm({ initial }: { initial: AISettings }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [features, setFeatures] = useState<Record<string, boolean>>(initial.features ?? {});
  const [requests, setRequests] = useState(String(initial.daily_user_requests ?? ""));
  const [tokens, setTokens] = useState(String(initial.daily_user_tokens ?? ""));
  const [dailyBudget, setDailyBudget] = useState(initial.daily_budget_usd == null ? "" : String(initial.daily_budget_usd));
  const [error, setError] = useState<string | null>(null);

  const save = useMutation({
    mutationFn: () =>
      api.put("/admin/ai/settings", {
        features,
        daily_user_requests: Number(requests),
        daily_user_tokens: Number(tokens),
        ...(dailyBudget.trim() !== "" ? { daily_budget_usd: Number(dailyBudget) } : {}),
      }),
    onSuccess: () => {
      toast.success("AI settings saved");
      qc.invalidateQueries({ queryKey: ["admin", "ai"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <Panel title="Settings" eyebrow="Switching a feature off makes it use smart rules only">
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          setError(null);
          save.mutate();
        }}
      >
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {Object.keys(features).length === 0 && <p className="text-sm text-muted">The server reported no switchable features.</p>}
          {Object.entries(features).map(([k, v]) => (
            <div key={k} className="rounded-xl border border-line bg-paper px-3 py-2.5">
              <Switch checked={v} onChange={(next) => setFeatures((f) => ({ ...f, [k]: next }))} label={pretty(k)} />
              {FEATURE_HINTS[k] && <p className="mt-1 text-xs text-muted">{FEATURE_HINTS[k]}</p>}
            </div>
          ))}
        </div>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Daily requests per user" hint="Rate limit across AI features.">
            {(p) => <Input {...p} type="number" min={0} value={requests} onChange={(e) => setRequests(e.target.value)} className="font-mono" />}
          </Field>
          <Field label="Daily tokens per user">
            {(p) => <Input {...p} type="number" min={0} value={tokens} onChange={(e) => setTokens(e.target.value)} className="font-mono" />}
          </Field>
          <Field
            label="Daily budget (USD)"
            hint={`Platform-wide, 0–10,000. ≈ ${usd(Number(dailyBudget || 0) * 30)} per month. Over budget → smart-rules answers until the server’s day rolls over.`}
          >
            {(p) => <Input {...p} type="number" min={0} step="0.01" value={dailyBudget} onChange={(e) => setDailyBudget(e.target.value)} className="font-mono" />}
          </Field>
        </div>
        <FormError message={error} />
        <div className="flex justify-end">
          <Button type="submit" loading={save.isPending}>
            Save settings
          </Button>
        </div>
      </form>
    </Panel>
  );
}
