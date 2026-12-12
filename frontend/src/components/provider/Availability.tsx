"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { motion } from "motion/react";
import { ChevronLeft, ChevronRight, Copy, Plus, RotateCcw, Save, Trash2, X } from "lucide-react";
import { useMemo, useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { AvailabilityException, ProviderAvailability, ProviderProfile, WeeklyRule } from "@/lib/api/types";
import { addDaysKey, dateKeyInTz, dayParts, tzLabel, weekdayOfKey, WEEKDAYS, WEEKDAYS_SHORT } from "@/lib/format";
import { Badge } from "@/components/ui/Badge";
import { Button, IconButton } from "@/components/ui/Button";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input, Select } from "@/components/ui/Field";
import { Segmented } from "@/components/ui/Misc";
import { ErrorState, Skeleton } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { PROFILE_KEY, useProviderProfile } from "./shared";
import { cn } from "@/lib/cn";

const AVAIL_KEY = ["provider", "availability"] as const;

type Window = { start: string; end: string };
type Week = Window[][]; // index = weekday (0 = Sunday)

const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/;
const toMin = (t: string) => Number(t.slice(0, 2)) * 60 + Number(t.slice(3, 5));
const fromMin = (m: number) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;

function toWeek(rules: WeeklyRule[]): Week {
  const w: Week = Array.from({ length: 7 }, () => []);
  for (const r of rules) w[r.weekday]?.push({ start: r.start, end: r.end });
  w.forEach((d) => d.sort((a, b) => a.start.localeCompare(b.start)));
  return w;
}

function toRules(w: Week): WeeklyRule[] {
  return w.flatMap((wins, weekday) => wins.map((x) => ({ weekday, start: x.start, end: x.end })));
}

/** Returns a message per weekday with a problem (format, order, overlap). */
export function validateWeek(w: Week): Record<number, string> {
  const errs: Record<number, string> = {};
  w.forEach((wins, day) => {
    for (const x of wins) {
      if (!CLOCK.test(x.start) || !CLOCK.test(x.end)) {
        errs[day] = "Use HH:MM times.";
        return;
      }
      if (toMin(x.end) <= toMin(x.start)) {
        errs[day] = `A window ends before it starts (${x.start}–${x.end}).`;
        return;
      }
    }
    const sorted = [...wins].sort((a, b) => toMin(a.start) - toMin(b.start));
    for (let i = 1; i < sorted.length; i++) {
      if (toMin(sorted[i].start) < toMin(sorted[i - 1].end)) {
        errs[day] = `Windows overlap (${sorted[i - 1].start}–${sorted[i - 1].end} and ${sorted[i].start}–${sorted[i].end}).`;
        return;
      }
    }
  });
  return errs;
}

function weeklyHours(w: Week): number {
  return w.flat().reduce((sum, x) => (CLOCK.test(x.start) && CLOCK.test(x.end) ? sum + Math.max(0, toMin(x.end) - toMin(x.start)) : sum), 0) / 60;
}

function WeeklyEditor({ initial, tz }: { initial: WeeklyRule[]; tz: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [week, setWeek] = useState<Week>(() => toWeek(initial));
  const [serverErr, setServerErr] = useState<string | null>(null);
  const original = useMemo(() => JSON.stringify(toRules(toWeek(initial))), [initial]);
  const dirty = JSON.stringify(toRules(week)) !== original;
  const errs = validateWeek(week);
  const hasErrors = Object.keys(errs).length > 0;

  const save = useMutation({
    mutationFn: async () => (await api.put<{ rules: WeeklyRule[] }>("/provider/availability", { rules: toRules(week) })).data,
    onSuccess: (d) => {
      toast.success("Weekly hours saved", "New slots are calculated from these hours immediately.");
      qc.setQueryData<ProviderAvailability>(AVAIL_KEY, (old) => ({ ...(old ?? { exceptions: [] }), rules: d.rules }));
      setWeek(toWeek(d.rules));
    },
    onError: (e) => setServerErr(errorMessage(e)),
  });

  const setDay = (day: number, wins: Window[]) => setWeek((w) => w.map((d, i) => (i === day ? wins : d)));
  const addWindow = (day: number) => {
    const wins = week[day];
    const last = wins[wins.length - 1];
    const startM = last && CLOCK.test(last.end) ? Math.min(toMin(last.end) + 60, 22 * 60) : 9 * 60;
    const endM = Math.min(startM + 4 * 60, 23 * 60 + 45);
    setDay(day, [...wins, { start: fromMin(startM), end: fromMin(Math.max(endM, startM + 15)) }]);
  };

  return (
    <Panel
      id="weekly"
      eyebrow={`${weeklyHours(week).toFixed(1)} hours / week · ${tzLabel(tz)}`}
      title="Weekly working hours"
      actions={
        <>
          {dirty && (
            <Button variant="ghost" size="sm" icon={<RotateCcw size={14} />} onClick={() => setWeek(toWeek(initial))}>
              Reset
            </Button>
          )}
          <Button size="sm" icon={<Save size={14} />} disabled={!dirty || hasErrors} loading={save.isPending} onClick={() => {
            setServerErr(null);
            save.mutate();
          }}>
            Save hours
          </Button>
        </>
      }
    >
      <p className="mb-4 text-sm text-muted">Customers can only book slots inside these windows. Add a break by splitting a day into two windows.</p>
      <ul className="divide-y divide-line">
        {WEEKDAYS.map((name, day) => {
          const wins = week[day];
          return (
            <li key={name} className="grid gap-3 py-3.5 sm:grid-cols-[130px_1fr_auto] sm:items-start">
              <div className="flex items-center justify-between sm:block">
                <p className="font-medium">{name}</p>
                <p className={cn("text-xs", wins.length ? "text-jade" : "text-muted")}>{wins.length ? `${wins.length} window${wins.length > 1 ? "s" : ""}` : "Closed"}</p>
              </div>
              <div className="space-y-2">
                {wins.length === 0 && <p className="pt-2 text-sm text-muted">Closed — no bookings on {name}s.</p>}
                {wins.map((x, i) => (
                  <motion.div key={i} layout initial={{ opacity: 0, x: -4 }} animate={{ opacity: 1, x: 0 }} className="flex flex-wrap items-center gap-2">
                    <label className="sr-only" htmlFor={`d${day}-w${i}-s`}>
                      {name} window {i + 1} start
                    </label>
                    <Input
                      id={`d${day}-w${i}-s`}
                      type="time"
                      step={900}
                      value={x.start}
                      onChange={(e) => setDay(day, wins.map((w, j) => (j === i ? { ...w, start: e.target.value } : w)))}
                      className="h-10 w-[8.5rem] font-mono"
                      aria-invalid={Boolean(errs[day])}
                    />
                    <span className="text-muted" aria-hidden>
                      –
                    </span>
                    <label className="sr-only" htmlFor={`d${day}-w${i}-e`}>
                      {name} window {i + 1} end
                    </label>
                    <Input
                      id={`d${day}-w${i}-e`}
                      type="time"
                      step={900}
                      value={x.end}
                      onChange={(e) => setDay(day, wins.map((w, j) => (j === i ? { ...w, end: e.target.value } : w)))}
                      className="h-10 w-[8.5rem] font-mono"
                      aria-invalid={Boolean(errs[day])}
                    />
                    <IconButton label={`Remove ${name} window ${i + 1}`} onClick={() => setDay(day, wins.filter((_, j) => j !== i))} className="hover:text-brick">
                      <X size={16} />
                    </IconButton>
                  </motion.div>
                ))}
                {errs[day] && (
                  <p className="text-xs font-medium text-brick" role="alert">
                    {errs[day]}
                  </p>
                )}
              </div>
              <div className="flex gap-1 sm:justify-end">
                <Button variant="ghost" size="sm" icon={<Plus size={14} />} onClick={() => addWindow(day)} disabled={wins.length >= 6}>
                  Window
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  icon={<Copy size={14} />}
                  onClick={() => {
                    setWeek((w) => w.map((d, i) => (i === day ? d : wins.map((x) => ({ ...x })))));
                    toast.info(`Copied ${name}’s hours to every day`, "Remember to save.");
                  }}
                  title={`Copy ${name}'s hours to all other days`}
                >
                  <span className="sr-only sm:not-sr-only">Copy to all</span>
                </Button>
              </div>
            </li>
          );
        })}
      </ul>
      <FormError message={serverErr} />
    </Panel>
  );
}

function monthKeys(year: number, month: number) {
  const first = `${year}-${String(month).padStart(2, "0")}-01`;
  const days = new Date(Date.UTC(year, month, 0)).getUTCDate();
  return { first, days, offset: weekdayOfKey(first) };
}

function ExceptionsCalendar({ exceptions, rules, tz }: { exceptions: AvailabilityException[]; rules: WeeklyRule[]; tz: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [today] = useState(() => dateKeyInTz(new Date(), tz));
  const [cursor, setCursor] = useState(() => ({ y: Number(today.slice(0, 4)), m: Number(today.slice(5, 7)) }));
  const [form, setForm] = useState<{ date: string; kind: "unavailable" | "custom_hours"; start: string; end: string; reason: string } | null>(null);
  const [formErr, setFormErr] = useState<string | null>(null);

  const byDate = useMemo(() => new Map(exceptions.map((e) => [e.date, e])), [exceptions]);
  const openDays = useMemo(() => new Set(rules.map((r) => r.weekday)), [rules]);
  const { first, days, offset } = monthKeys(cursor.y, cursor.m);
  const monthLabel = new Intl.DateTimeFormat("en-GB", { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(cursor.y, cursor.m - 1, 15)));
  const shift = (d: number) => setCursor(({ y, m }) => (m + d < 1 ? { y: y - 1, m: 12 } : m + d > 12 ? { y: y + 1, m: 1 } : { y, m: m + d }));

  const add = useMutation({
    mutationFn: async () => {
      const f = form!;
      return (
        await api.post<AvailabilityException>("/provider/availability/exceptions", {
          date: f.date,
          kind: f.kind,
          start: f.kind === "custom_hours" ? f.start : undefined,
          end: f.kind === "custom_hours" ? f.end : undefined,
          reason: f.reason.trim(),
        })
      ).data;
    },
    onSuccess: () => {
      toast.success("Exception saved", form ? dayParts(form.date).day + " " + dayParts(form.date).month : undefined);
      setForm(null);
      qc.invalidateQueries({ queryKey: AVAIL_KEY });
    },
    onError: (e) => setFormErr(errorMessage(e)),
  });
  const del = useMutation({
    mutationFn: (id: string) => api.del(`/provider/availability/exceptions/${id}`),
    onSuccess: () => {
      toast.success("Exception removed");
      qc.invalidateQueries({ queryKey: AVAIL_KEY });
    },
    onError: (e) => toast.error("Couldn’t remove it", errorMessage(e)),
  });

  const openForm = (date: string) => {
    const existing = byDate.get(date);
    setFormErr(null);
    setForm({
      date,
      kind: existing?.kind ?? "unavailable",
      start: existing?.start ?? "10:00",
      end: existing?.end ?? "14:00",
      reason: existing?.reason ?? "",
    });
  };

  const submit = () => {
    if (!form) return;
    setFormErr(null);
    if (!/^\d{4}-\d{2}-\d{2}$/.test(form.date)) return setFormErr("Pick a date.");
    if (form.kind === "custom_hours" && (!CLOCK.test(form.start) || !CLOCK.test(form.end) || toMin(form.end) <= toMin(form.start))) {
      return setFormErr("Custom hours need a start before the end.");
    }
    add.mutate();
  };

  const upcoming = exceptions.filter((e) => e.date >= today);

  return (
    <Panel
      id="exceptions"
      eyebrow="Holidays & special days"
      title="Exceptions"
      actions={
        <Button size="sm" variant="outline" icon={<Plus size={14} />} onClick={() => openForm(today)}>
          Add exception
        </Button>
      }
    >
      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,0.9fr)]">
        <div>
          <div className="mb-3 flex items-center justify-between">
            <IconButton label="Previous month" onClick={() => shift(-1)}>
              <ChevronLeft size={18} />
            </IconButton>
            <p className="font-display text-xl" aria-live="polite">
              {monthLabel}
            </p>
            <IconButton label="Next month" onClick={() => shift(1)}>
              <ChevronRight size={18} />
            </IconButton>
          </div>
          <div className="grid grid-cols-7 gap-1 text-center" role="grid" aria-label={`Calendar for ${monthLabel}`}>
            {WEEKDAYS_SHORT.map((d) => (
              <div key={d} role="columnheader" className="pb-1 font-mono text-[10px] uppercase tracking-wider text-muted">
                {d}
              </div>
            ))}
            {Array.from({ length: offset }).map((_, i) => (
              <div key={`pad-${i}`} aria-hidden />
            ))}
            {Array.from({ length: days }).map((_, i) => {
              const key = addDaysKey(first, i);
              const ex = byDate.get(key);
              const past = key < today;
              const open = openDays.has(weekdayOfKey(key));
              const label = `${dayParts(key).day} ${dayParts(key).month}${ex ? (ex.kind === "unavailable" ? ", day off" : `, custom hours ${ex.start}–${ex.end}`) : open ? ", regular hours" : ", closed"}`;
              return (
                <button
                  key={key}
                  type="button"
                  role="gridcell"
                  disabled={past}
                  onClick={() => openForm(key)}
                  aria-label={label}
                  title={ex?.reason || undefined}
                  className={cn(
                    "relative flex aspect-square flex-col items-center justify-center rounded-lg border text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-40",
                    ex?.kind === "unavailable"
                      ? "border-brick/40 bg-brick-soft text-brick-ink"
                      : ex?.kind === "custom_hours"
                        ? "border-ochre/50 bg-ochre-soft text-ochre-ink"
                        : open
                          ? "border-line bg-paper hover:border-jade"
                          : "border-transparent bg-paper-2/60 text-muted hover:border-line-strong",
                    key === today && "ring-2 ring-tangerine ring-offset-1 ring-offset-paper-3",
                  )}
                >
                  <span className="tabular">{Number(key.slice(8))}</span>
                  {ex && <span className="font-mono text-[8.5px] uppercase leading-none">{ex.kind === "unavailable" ? "off" : "custom"}</span>}
                </button>
              );
            })}
          </div>
          <div className="mt-3 flex flex-wrap gap-3 text-xs text-muted">
            <span className="inline-flex items-center gap-1.5">
              <span className="h-3 w-3 rounded border border-line bg-paper" aria-hidden /> Regular hours
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-3 w-3 rounded bg-paper-2" aria-hidden /> Closed weekday
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-3 w-3 rounded bg-brick-soft ring-1 ring-brick/40" aria-hidden /> Day off
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-3 w-3 rounded bg-ochre-soft ring-1 ring-ochre/50" aria-hidden /> Custom hours
            </span>
          </div>
        </div>
        <div>
          <p className="eyebrow mb-2">Upcoming exceptions</p>
          {upcoming.length === 0 ? (
            <p className="text-sm text-muted">None. Pick a date on the calendar to add a holiday or special hours.</p>
          ) : (
            <ul className="divide-y divide-line rounded-xl border border-line bg-paper">
              {upcoming.map((e) => {
                const p = dayParts(e.date);
                return (
                  <li key={e.id} className="flex items-center gap-3 px-3.5 py-2.5">
                    <div className="w-12 text-center">
                      <p className="font-mono text-[10px] uppercase text-muted">{p.weekday}</p>
                      <p className="font-display text-xl leading-none">{p.day}</p>
                      <p className="text-[10.5px] text-muted">{p.month}</p>
                    </div>
                    <div className="min-w-0 flex-1">
                      {e.kind === "unavailable" ? <Badge tone="brick">Day off</Badge> : <Badge tone="ochre">{`${e.start}–${e.end}`}</Badge>}
                      {e.reason && <p className="mt-1 truncate text-[13px] text-ink/80">{e.reason}</p>}
                    </div>
                    <IconButton label={`Remove exception on ${e.date}`} onClick={() => del.mutate(e.id)} disabled={del.isPending} className="hover:text-brick">
                      <Trash2 size={15} />
                    </IconButton>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </div>

      <Dialog
        open={Boolean(form)}
        onClose={() => setForm(null)}
        title={form && byDate.has(form.date) ? "Edit exception" : "Add exception"}
        description={`Dates and times are in ${tzLabel(tz)}. Existing bookings are not cancelled automatically.`}
        footer={
          <>
            <Button variant="ghost" onClick={() => setForm(null)}>
              Cancel
            </Button>
            <Button loading={add.isPending} onClick={submit}>
              Save
            </Button>
          </>
        }
      >
        {form && (
          <div className="space-y-4">
            <Field label="Date" required>
              {(p) => <Input {...p} type="date" min={today} value={form.date} onChange={(e) => setForm({ ...form, date: e.target.value })} />}
            </Field>
            <Segmented
              label="Type"
              value={form.kind}
              onChange={(kind) => setForm({ ...form, kind })}
              options={[
                { value: "unavailable", label: "Day off" },
                { value: "custom_hours", label: "Custom hours" },
              ]}
            />
            {form.kind === "custom_hours" && (
              <div className="grid grid-cols-2 gap-3">
                <Field label="Opens">
                  {(p) => <Input {...p} type="time" step={900} value={form.start} onChange={(e) => setForm({ ...form, start: e.target.value })} className="font-mono" />}
                </Field>
                <Field label="Closes">
                  {(p) => <Input {...p} type="time" step={900} value={form.end} onChange={(e) => setForm({ ...form, end: e.target.value })} className="font-mono" />}
                </Field>
              </div>
            )}
            <Field label="Reason" hint="Optional, only you see it (e.g. Eid holiday).">
              {(p) => <Input {...p} value={form.reason} maxLength={200} onChange={(e) => setForm({ ...form, reason: e.target.value })} />}
            </Field>
            <FormError message={formErr} />
          </div>
        )}
      </Dialog>
    </Panel>
  );
}

const NOTICE_OPTIONS = [0, 30, 60, 120, 180, 360, 720, 1440, 2880, 4320, 10080];
function noticeLabel(m: number) {
  if (m === 0) return "No minimum";
  if (m < 60) return `${m} minutes`;
  if (m < 1440) return `${m / 60} hour${m === 60 ? "" : "s"}`;
  return `${m / 1440} day${m === 1440 ? "" : "s"}`;
}

function BookingSettings({ profile }: { profile: ProviderProfile }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [interval, setSlotInterval] = useState(String(profile.slot_interval_minutes) as "15" | "30" | "60");
  const [notice, setNotice] = useState(String(profile.min_notice_minutes));
  const [horizon, setHorizon] = useState(String(profile.booking_horizon_days));
  const [err, setErr] = useState<string | null>(null);
  const horizonNum = Number(horizon);
  const horizonValid = Number.isInteger(horizonNum) && horizonNum >= 1 && horizonNum <= 365;
  const dirty =
    interval !== String(profile.slot_interval_minutes) || notice !== String(profile.min_notice_minutes) || horizon !== String(profile.booking_horizon_days);
  const noticeOptions = NOTICE_OPTIONS.includes(profile.min_notice_minutes) ? NOTICE_OPTIONS : [...NOTICE_OPTIONS, profile.min_notice_minutes].sort((a, b) => a - b);

  const save = useMutation({
    mutationFn: async () =>
      (
        await api.patch<ProviderProfile>("/provider/profile", {
          slot_interval_minutes: Number(interval),
          min_notice_minutes: Number(notice),
          booking_horizon_days: horizonNum,
        })
      ).data,
    onSuccess: (p) => {
      toast.success("Booking rules saved");
      qc.setQueryData(PROFILE_KEY, p);
    },
    onError: (e) => setErr(errorMessage(e)),
  });

  return (
    <Panel
      eyebrow="Slot rules"
      title="How customers can book"
      actions={
        <Button size="sm" icon={<Save size={14} />} disabled={!dirty || !horizonValid} loading={save.isPending} onClick={() => {
            setErr(null);
            save.mutate();
          }}>
          Save
        </Button>
      }
    >
      <div className="space-y-5">
        <div>
          <p className="mb-2 text-[13px] font-medium">Slot interval</p>
          <Segmented
            label="Slot interval"
            value={interval}
            onChange={setSlotInterval}
            options={[
              { value: "15", label: "15 min" },
              { value: "30", label: "30 min" },
              { value: "60", label: "60 min" },
            ]}
          />
          <p className="mt-1.5 text-xs text-muted">How often start times are offered (e.g. 09:00, 09:30…).</p>
        </div>
        <Field label="Minimum notice" hint="How far ahead a customer must book.">
          {(p) => (
            <Select {...p} value={notice} onChange={(e) => setNotice(e.target.value)}>
              {noticeOptions.map((m) => (
                <option key={m} value={String(m)}>
                  {noticeLabel(m)}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Booking horizon (days)" hint="How far into the future customers can book (1–365)." error={horizonValid ? undefined : "Enter a whole number from 1 to 365."}>
          {(p) => <Input {...p} type="number" min={1} max={365} inputMode="numeric" value={horizon} onChange={(e) => setHorizon(e.target.value)} />}
        </Field>
        <FormError message={err} />
      </div>
    </Panel>
  );
}

export function ProviderAvailabilityView() {
  const profile = useProviderProfile();
  const avail = useQuery({
    queryKey: AVAIL_KEY,
    queryFn: async () => (await api.get<ProviderAvailability>("/provider/availability")).data,
  });
  const tz = profile.data?.timezone || "Asia/Dhaka";

  return (
    <div>
      <PageHeader eyebrow="Availability" title="When you work" description={`Weekly hours, days off and booking rules. Everything here is in ${tzLabel(tz)}.`} />
      {avail.isPending ? (
        <div className="grid gap-5 xl:grid-cols-[1.5fr_1fr]">
          <Skeleton className="h-[520px]" />
          <Skeleton className="h-[320px]" />
        </div>
      ) : avail.isError ? (
        <ErrorState error={avail.error} retry={() => void avail.refetch()} />
      ) : (
        <div className="space-y-5">
          <div className="grid items-start gap-5 xl:grid-cols-[1.5fr_1fr]">
            <WeeklyEditor initial={avail.data.rules ?? []} tz={tz} />
            {profile.isPending ? (
              <Skeleton className="h-[320px]" />
            ) : profile.isError ? (
              <ErrorState error={profile.error} retry={() => void profile.refetch()} />
            ) : (
              <BookingSettings key={profile.data.slot_interval_minutes + "-" + profile.data.min_notice_minutes + "-" + profile.data.booking_horizon_days} profile={profile.data} />
            )}
          </div>
          <ExceptionsCalendar exceptions={avail.data.exceptions ?? []} rules={avail.data.rules ?? []} tz={tz} />
        </div>
      )}
    </div>
  );
}
