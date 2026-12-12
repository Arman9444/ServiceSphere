/**
 * Formatting helpers. Money is integer poisha (100 poisha = ৳1).
 * Times are rendered in an explicit IANA timezone (providers default to Asia/Dhaka),
 * never the browser's local zone, so customers abroad still see the provider's time.
 */

export const DEFAULT_TZ = "Asia/Dhaka";

const CURRENCY_SYMBOL: Record<string, string> = { BDT: "৳", USD: "$", EUR: "€", GBP: "£" };

/** 150000 → "৳1,500"; 150050 → "৳1,500.50"; negative → "−৳1,500". */
export function formatMoney(cents: number | null | undefined, currency = "BDT"): string {
  if (cents === null || cents === undefined || Number.isNaN(cents)) return "—";
  const symbol = CURRENCY_SYMBOL[currency?.toUpperCase()] ?? `${currency} `;
  const negative = cents < 0;
  const abs = Math.abs(Math.round(cents));
  const whole = Math.floor(abs / 100);
  const frac = abs % 100;
  const wholeStr = new Intl.NumberFormat("en-US").format(whole);
  const body = frac ? `${wholeStr}.${String(frac).padStart(2, "0")}` : wholeStr;
  return `${negative ? "−" : ""}${symbol}${body}`;
}

/** Compact money for chart axes: 1_250_000 poisha → "৳12.5k". */
export function formatMoneyCompact(cents: number, currency = "BDT"): string {
  const symbol = CURRENCY_SYMBOL[currency?.toUpperCase()] ?? "";
  const units = cents / 100;
  const abs = Math.abs(units);
  if (abs >= 10_000_000) return `${symbol}${trim(units / 10_000_000)}cr`;
  if (abs >= 100_000) return `${symbol}${trim(units / 100_000)}L`;
  if (abs >= 1_000) return `${symbol}${trim(units / 1_000)}k`;
  return `${symbol}${trim(units)}`;
}

function trim(n: number): string {
  return n.toFixed(1).replace(/\.0$/, "");
}

/** Parses a user-typed taka amount ("1,500" / "1500.5") into poisha. */
export function takaToCents(input: string | number): number {
  const n = typeof input === "number" ? input : Number(String(input).replace(/[^\d.]/g, ""));
  if (!Number.isFinite(n)) return 0;
  return Math.round(n * 100);
}

export function centsToTaka(cents: number): number {
  return cents / 100;
}

export function formatNumber(n: number | null | undefined, digits = 0): string {
  if (n === null || n === undefined || Number.isNaN(n)) return "—";
  return new Intl.NumberFormat("en-US", { maximumFractionDigits: digits, minimumFractionDigits: 0 }).format(n);
}

/** 0.4213 → "42%"; pass `alreadyPercent` when the API sends 42.13. */
export function formatPercent(v: number | null | undefined, digits = 0, alreadyPercent = false): string {
  if (v === null || v === undefined || Number.isNaN(v)) return "—";
  const pct = alreadyPercent ? v : v * 100;
  return `${pct.toFixed(digits)}%`;
}

export function formatRating(v: number | null | undefined): string {
  if (!v) return "New";
  return v.toFixed(1);
}

// ───────────── time ─────────────

function fmt(iso: string | Date, tz: string, options: Intl.DateTimeFormatOptions, locale = "en-GB"): string {
  const d = typeof iso === "string" ? new Date(iso) : iso;
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(locale, { timeZone: tz || DEFAULT_TZ, ...options }).format(d);
}

/** "Tue, 15 Dec 2026" */
export function formatDate(iso: string | Date, tz = DEFAULT_TZ): string {
  return fmt(iso, tz, { weekday: "short", day: "numeric", month: "short", year: "numeric" });
}

/** "15 Dec" */
export function formatShortDate(iso: string | Date, tz = DEFAULT_TZ): string {
  return fmt(iso, tz, { day: "numeric", month: "short" });
}

/** "10:00 AM" */
export function formatTime(iso: string | Date, tz = DEFAULT_TZ): string {
  return fmt(iso, tz, { hour: "numeric", minute: "2-digit", hour12: true }, "en-US");
}

/** "Tue, 15 Dec 2026 · 10:00 AM" */
export function formatDateTime(iso: string | Date, tz = DEFAULT_TZ): string {
  return `${formatDate(iso, tz)} · ${formatTime(iso, tz)}`;
}

/** "10:00 AM – 11:30 AM" */
export function formatTimeRange(start: string, end: string, tz = DEFAULT_TZ): string {
  return `${formatTime(start, tz)} – ${formatTime(end, tz)}`;
}

/** UTC offset of a zone at a moment, e.g. "GMT+6". */
export function tzOffsetLabel(tz = DEFAULT_TZ, at: Date = new Date()): string {
  const parts = new Intl.DateTimeFormat("en-US", { timeZone: tz, timeZoneName: "short" }).formatToParts(at);
  return parts.find((p) => p.type === "timeZoneName")?.value ?? tz;
}

/** "Dhaka time (GMT+6)" — used next to every schedule. */
export function tzLabel(tz = DEFAULT_TZ): string {
  const city = tz.split("/").pop()?.replace(/_/g, " ") ?? tz;
  return `${city} time (${tzOffsetLabel(tz)})`;
}

/** Calendar date (YYYY-MM-DD) of an instant in a zone. */
export function dateKeyInTz(at: Date | string, tz = DEFAULT_TZ): string {
  const d = typeof at === "string" ? new Date(at) : at;
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone: tz, year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(d);
  const get = (t: string) => parts.find((p) => p.type === t)?.value ?? "00";
  return `${get("year")}-${get("month")}-${get("day")}`;
}

/** Adds days to a YYYY-MM-DD key (calendar arithmetic, timezone-free). */
export function addDaysKey(key: string, days: number): string {
  const [y, m, d] = key.split("-").map(Number);
  const dt = new Date(Date.UTC(y, m - 1, d + days));
  return dt.toISOString().slice(0, 10);
}

/** Weekday index (0 = Sunday) of a YYYY-MM-DD key. */
export function weekdayOfKey(key: string): number {
  const [y, m, d] = key.split("-").map(Number);
  return new Date(Date.UTC(y, m - 1, d)).getUTCDay();
}

/** Label pieces for a date-strip cell from a YYYY-MM-DD key. */
export function dayParts(key: string): { weekday: string; day: string; month: string } {
  const [y, m, d] = key.split("-").map(Number);
  const dt = new Date(Date.UTC(y, m - 1, d, 12));
  return {
    weekday: new Intl.DateTimeFormat("en-GB", { weekday: "short", timeZone: "UTC" }).format(dt),
    day: String(d),
    month: new Intl.DateTimeFormat("en-GB", { month: "short", timeZone: "UTC" }).format(dt),
  };
}

export const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"] as const;
export const WEEKDAYS_SHORT = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;

/** "in 3 days", "2 hours ago", "just now" */
export function formatRelative(iso: string | Date, now: Date = new Date()): string {
  const d = typeof iso === "string" ? new Date(iso) : iso;
  const diff = d.getTime() - now.getTime();
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
  const min = 60_000;
  const hr = 60 * min;
  const day = 24 * hr;
  if (abs < min) return "just now";
  if (abs < hr) return rtf.format(Math.round(diff / min), "minute");
  if (abs < day) return rtf.format(Math.round(diff / hr), "hour");
  if (abs < 30 * day) return rtf.format(Math.round(diff / day), "day");
  if (abs < 365 * day) return rtf.format(Math.round(diff / (30 * day)), "month");
  return rtf.format(Math.round(diff / (365 * day)), "year");
}

/** "1 h 30 min" */
export function formatDuration(minutes: number): string {
  if (!minutes) return "—";
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (!h) return `${m} min`;
  if (!m) return `${h} h`;
  return `${h} h ${m} min`;
}

/** "2026-08" → "Aug 2026" */
export function formatMonth(month: string): string {
  const [y, m] = month.split("-").map(Number);
  if (!y || !m) return month;
  return new Intl.DateTimeFormat("en-GB", { month: "short", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(y, m - 1, 15)));
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function initials(name: string): string {
  return (
    name
      .split(/\s+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase())
      .join("") || "·"
  );
}

export const LOCATION_LABELS: Record<string, string> = {
  on_site: "At your place",
  in_store: "At the provider's shop",
  remote: "Online / remote",
};

export const PRICE_TYPE_LABELS: Record<string, string> = {
  fixed: "Fixed price",
  starting_at: "Starting at",
  hourly: "Per hour",
};

/** "৳1,500", "from ৳1,500", "৳800 / hr" */
export function formatPrice(cents: number, priceType: string, currency = "BDT"): string {
  const m = formatMoney(cents, currency);
  if (priceType === "starting_at") return `from ${m}`;
  if (priceType === "hourly") return `${m} / hr`;
  return m;
}

export function titleCase(s: string): string {
  return s.replace(/[_-]+/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
}
