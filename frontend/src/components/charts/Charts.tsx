"use client";

import { useReducedMotion } from "motion/react";
import { useId, useState, type ReactNode } from "react";
import {
  Area,
  Bar,
  BarChart,
  CartesianGrid,
  ComposedChart,
  Line,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { cn } from "@/lib/cn";
import { PredictedLegend } from "@/components/ai/AI";

/**
 * Chart palette (validated with the dataviz validator against paper #FBF9F4):
 * series-1 jade #1E8467, series-2 tangerine #E8592A. Their CVD separation is in
 * the 6–8 band, so series 2 always carries a secondary encoding (dashes) and a legend.
 */
export const CHART = {
  s1: "#1E8467",
  s2: "#E8592A",
  grid: "#E4DED2",
  axis: "#7B7E84",
  ink: "#0E1116",
  band: "rgba(232, 89, 42, 0.16)",
};

const axisProps = {
  tick: { fill: CHART.axis, fontSize: 11, fontFamily: "var(--font-mono)" },
  tickLine: false,
  axisLine: false,
} as const;

function TooltipBox({ title, rows }: { title: ReactNode; rows: { label: string; value: ReactNode; color?: string; dashed?: boolean }[] }) {
  return (
    <div className="min-w-[160px] rounded-xl border border-ink/10 bg-ink px-3 py-2.5 text-paper shadow-[var(--shadow-float)]">
      <p className="mb-1.5 font-mono text-[11px] text-paper/60">{title}</p>
      {rows.map((r) => (
        <p key={r.label} className="flex items-center justify-between gap-4 text-[13px]">
          <span className="inline-flex items-center gap-1.5 text-paper/80">
            {r.color && (
              <svg width="14" height="6" aria-hidden>
                <line x1="0" y1="3" x2="14" y2="3" stroke={r.color} strokeWidth="2.5" strokeDasharray={r.dashed ? "3 2" : undefined} />
              </svg>
            )}
            {r.label}
          </span>
          <span className="font-mono tabular">{r.value}</span>
        </p>
      ))}
    </div>
  );
}

/** Table fallback toggle so every chart has a non-visual reading. */
function ChartFrame({ children, table, height, className, caption }: { children: ReactNode; table: ReactNode; height: number; className?: string; caption: string }) {
  const [showTable, setShowTable] = useState(false);
  return (
    <figure className={cn("relative", className)}>
      <figcaption className="sr-only">{caption}</figcaption>
      <div className="absolute -top-1 right-0 z-10">
        <button type="button" onClick={() => setShowTable((v) => !v)} className="rounded-full px-2 py-0.5 font-mono text-[10.5px] uppercase tracking-wider text-muted hover:bg-paper-2 hover:text-ink" aria-pressed={showTable}>
          {showTable ? "Chart" : "Table"}
        </button>
      </div>
      {showTable ? <div className="max-h-[320px] overflow-auto pt-6">{table}</div> : <div style={{ height }} className="pt-5">{children}</div>}
    </figure>
  );
}

function DataTable({ head, rows }: { head: string[]; rows: ReactNode[][] }) {
  return (
    <table className="w-full text-left text-sm">
      <thead>
        <tr className="border-b border-line">
          {head.map((h) => (
            <th key={h} className="py-1.5 pr-3 font-mono text-[11px] font-normal uppercase tracking-wider text-muted">
              {h}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {rows.map((r, i) => (
          <tr key={i} className="border-b border-line/60">
            {r.map((c, j) => (
              <td key={j} className="py-1.5 pr-3 tabular">
                {c}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** Single-series area over time (revenue, GMV, spend). */
export function TimeSeriesChart({
  data,
  valueLabel,
  formatValue,
  formatX = (x) => x,
  height = 240,
  caption,
}: {
  data: { x: string; y: number }[] | null | undefined;
  valueLabel: string;
  formatValue: (v: number) => string;
  formatX?: (x: string) => string;
  height?: number;
  caption: string;
}) {
  const id = useId().replace(/:/g, "");
  const reduce = useReducedMotion();
  data = data ?? [];
  return (
    <ChartFrame
      height={height}
      caption={caption}
      table={<DataTable head={["Date", valueLabel]} rows={data.map((d) => [formatX(d.x), formatValue(d.y)])} />}
    >
      <ResponsiveContainer width="100%" height="100%">
        <ComposedChart data={data} margin={{ top: 6, right: 8, bottom: 0, left: 0 }}>
          <defs>
            <linearGradient id={`g-${id}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={CHART.s1} stopOpacity={0.22} />
              <stop offset="100%" stopColor={CHART.s1} stopOpacity={0} />
            </linearGradient>
          </defs>
          <CartesianGrid stroke={CHART.grid} vertical={false} />
          <XAxis dataKey="x" {...axisProps} tickFormatter={formatX} minTickGap={24} />
          <YAxis {...axisProps} width={56} tickFormatter={(v: number) => formatValue(v)} />
          <Tooltip
            cursor={{ stroke: CHART.ink, strokeOpacity: 0.25 }}
            content={({ active, payload, label }) =>
              active && payload?.length ? (
                <TooltipBox title={formatX(String(label))} rows={[{ label: valueLabel, value: formatValue(Number(payload[0].value)), color: CHART.s1 }]} />
              ) : null
            }
          />
          <Area type="monotone" dataKey="y" name={valueLabel} stroke={CHART.s1} strokeWidth={2} fill={`url(#g-${id})`} isAnimationActive={!reduce} activeDot={{ r: 4, stroke: "#FBF9F4", strokeWidth: 2 }} />
        </ComposedChart>
      </ResponsiveContainer>
    </ChartFrame>
  );
}

/** Two series on one axis (e.g. signups: customers vs providers). Series 2 is dashed. */
export function DualSeriesChart({
  data,
  labels,
  formatX = (x) => x,
  height = 240,
  caption,
}: {
  data: { x: string; a: number; b: number }[] | null | undefined;
  labels: [string, string];
  formatX?: (x: string) => string;
  height?: number;
  caption: string;
}) {
  const reduce = useReducedMotion();
  data = data ?? [];
  return (
    <ChartFrame
      height={height}
      caption={caption}
      table={<DataTable head={["Date", labels[0], labels[1]]} rows={data.map((d) => [formatX(d.x), d.a, d.b])} />}
    >
      <div className="mb-1 flex gap-4 text-xs text-muted">
        <span className="inline-flex items-center gap-1.5">
          <svg width="18" height="6" aria-hidden>
            <line x1="0" y1="3" x2="18" y2="3" stroke={CHART.s1} strokeWidth="2.5" />
          </svg>
          {labels[0]}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <svg width="18" height="6" aria-hidden>
            <line x1="0" y1="3" x2="18" y2="3" stroke={CHART.s2} strokeWidth="2.5" strokeDasharray="4 3" />
          </svg>
          {labels[1]}
        </span>
      </div>
      <ResponsiveContainer width="100%" height="90%">
        <ComposedChart data={data} margin={{ top: 6, right: 8, bottom: 0, left: 0 }}>
          <CartesianGrid stroke={CHART.grid} vertical={false} />
          <XAxis dataKey="x" {...axisProps} tickFormatter={formatX} minTickGap={24} />
          <YAxis {...axisProps} width={40} allowDecimals={false} />
          <Tooltip
            cursor={{ stroke: CHART.ink, strokeOpacity: 0.25 }}
            content={({ active, payload, label }) =>
              active && payload?.length ? (
                <TooltipBox
                  title={formatX(String(label))}
                  rows={[
                    { label: labels[0], value: String(payload.find((p) => p.dataKey === "a")?.value ?? "—"), color: CHART.s1 },
                    { label: labels[1], value: String(payload.find((p) => p.dataKey === "b")?.value ?? "—"), color: CHART.s2, dashed: true },
                  ]}
                />
              ) : null
            }
          />
          <Line type="monotone" dataKey="a" stroke={CHART.s1} strokeWidth={2} dot={false} isAnimationActive={!reduce} />
          <Line type="monotone" dataKey="b" stroke={CHART.s2} strokeWidth={2} strokeDasharray="5 4" dot={false} isAnimationActive={!reduce} />
        </ComposedChart>
      </ResponsiveContainer>
    </ChartFrame>
  );
}

export interface ForecastDatum {
  x: string;
  actual?: number | null;
  predicted?: number | null;
  band?: [number, number] | null;
}

/**
 * History (actual, solid jade) vs forecast (predicted, dashed tangerine + confidence band).
 * The two are never drawn in the same style.
 */
export function ForecastChart({
  data,
  valueLabel,
  formatValue,
  formatX = (x) => x,
  height = 280,
  caption,
}: {
  data: ForecastDatum[] | null | undefined;
  valueLabel: string;
  formatValue: (v: number) => string;
  formatX?: (x: string) => string;
  height?: number;
  caption: string;
}) {
  const reduce = useReducedMotion();
  data = data ?? [];
  const firstPredicted = data.find((d) => d.predicted !== null && d.predicted !== undefined)?.x;
  return (
    <div>
      <PredictedLegend className="mb-2" />
      <ChartFrame
        height={height}
        caption={caption}
        table={
          <DataTable
            head={["Week", "Actual", "Predicted", "Range"]}
            rows={data.map((d) => [
              formatX(d.x),
              d.actual !== null && d.actual !== undefined ? formatValue(d.actual) : "—",
              d.predicted !== null && d.predicted !== undefined ? formatValue(d.predicted) : "—",
              d.band ? `${formatValue(d.band[0])} – ${formatValue(d.band[1])}` : "—",
            ])}
          />
        }
      >
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={data} margin={{ top: 6, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid stroke={CHART.grid} vertical={false} />
            <XAxis dataKey="x" {...axisProps} tickFormatter={formatX} minTickGap={24} />
            <YAxis {...axisProps} width={56} tickFormatter={(v: number) => formatValue(v)} />
            <Tooltip
              cursor={{ stroke: CHART.ink, strokeOpacity: 0.25 }}
              content={({ active, payload, label }) => {
                if (!active || !payload?.length) return null;
                const d = payload[0]?.payload as ForecastDatum;
                const rows: { label: string; value: string; color?: string; dashed?: boolean }[] = [];
                if (d.actual !== null && d.actual !== undefined) rows.push({ label: `Actual ${valueLabel.toLowerCase()}`, value: formatValue(d.actual), color: CHART.s1 });
                if (d.predicted !== null && d.predicted !== undefined) rows.push({ label: "Predicted", value: formatValue(d.predicted), color: CHART.s2, dashed: true });
                if (d.band) rows.push({ label: "Likely range", value: `${formatValue(d.band[0])}–${formatValue(d.band[1])}` });
                return <TooltipBox title={formatX(String(label))} rows={rows} />;
              }}
            />
            <Area type="monotone" dataKey="band" stroke="none" fill={CHART.band} isAnimationActive={!reduce} connectNulls={false} activeDot={false} />
            <Line type="monotone" dataKey="actual" stroke={CHART.s1} strokeWidth={2.2} dot={false} isAnimationActive={!reduce} connectNulls={false} />
            <Line type="monotone" dataKey="predicted" stroke={CHART.s2} strokeWidth={2.2} strokeDasharray="6 4" dot={{ r: 2.5, fill: CHART.s2, strokeWidth: 0 }} isAnimationActive={!reduce} connectNulls={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </ChartFrame>
      {firstPredicted && <p className="mt-2 text-xs text-muted">Values from {formatX(firstPredicted)} onward are predictions, not bookings that exist.</p>}
    </div>
  );
}

/** Horizontal bar list in plain HTML (status counts, categories). */
export function BarList({
  items,
  formatValue = (v) => String(v),
  className,
}: {
  items: { label: ReactNode; value: number; hint?: ReactNode }[] | null | undefined;
  formatValue?: (v: number) => string;
  className?: string;
}) {
  items = items ?? [];
  if (!items.length) return <p className={cn("text-sm text-muted", className)}>No data yet.</p>;
  const max = Math.max(1, ...items.map((i) => i.value));
  return (
    <ul className={cn("space-y-2.5", className)}>
      {items.map((it, idx) => (
        <li key={idx} className="text-sm">
          <div className="mb-1 flex items-baseline justify-between gap-3">
            <span className="truncate text-ink">{it.label}</span>
            <span className="shrink-0 font-mono text-xs tabular text-ink">
              {formatValue(it.value)}
              {it.hint && <span className="ml-2 text-muted">{it.hint}</span>}
            </span>
          </div>
          <div className="h-2 overflow-hidden rounded-full bg-paper-2">
            <div className="h-full rounded-full bg-jade" style={{ width: `${(it.value / max) * 100}%` }} />
          </div>
        </li>
      ))}
    </ul>
  );
}

/** Small vertical bar chart (e.g. bookings per month). */
export function MiniBars({ data, formatValue, height = 180, caption }: { data: { x: string; y: number }[] | null | undefined; formatValue: (v: number) => string; height?: number; caption: string }) {
  const reduce = useReducedMotion();
  data = data ?? [];
  return (
    <ChartFrame height={height} caption={caption} table={<DataTable head={["Period", "Value"]} rows={data.map((d) => [d.x, formatValue(d.y)])} />}>
      <ResponsiveContainer width="100%" height="100%">
        <BarChart data={data} margin={{ top: 6, right: 4, bottom: 0, left: 0 }}>
          <CartesianGrid stroke={CHART.grid} vertical={false} />
          <XAxis dataKey="x" {...axisProps} />
          <YAxis {...axisProps} width={52} tickFormatter={(v: number) => formatValue(v)} />
          <Tooltip
            cursor={{ fill: "rgba(14,17,22,0.05)" }}
            content={({ active, payload, label }) =>
              active && payload?.length ? <TooltipBox title={String(label)} rows={[{ label: "Value", value: formatValue(Number(payload[0].value)), color: CHART.s1 }]} /> : null
            }
          />
          <Bar dataKey="y" fill={CHART.s1} radius={[4, 4, 0, 0]} maxBarSize={36} isAnimationActive={!reduce} />
        </BarChart>
      </ResponsiveContainer>
    </ChartFrame>
  );
}
