import type { Category, SearchUnderstood } from "@/lib/api/types";
import { formatMoney, LOCATION_LABELS } from "@/lib/format";

/** One removable chip for a filter the search engine inferred from free text. */
export interface UnderstoodChip {
  key: string;
  label: string;
  /** URL params to clear in addition to rewriting q. */
  clears: string[];
  /** Rewrites q without the phrase that produced this filter (best effort). */
  strip: (q: string) => string;
}

const esc = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

function tidy(q: string): string {
  return q
    .replace(/\s{2,}/g, " ")
    .replace(/\s+([,.!?])/g, "$1")
    .replace(/([,;])(\s*[,;])+/g, "$1")
    .replace(/^[\s,;]+|[\s,;]+$/g, "")
    .replace(/^(in|at|near|for|under|below)$/i, "")
    .trim();
}

export function stripPlace(q: string, place: string): string {
  const re = new RegExp(`\\b(?:in|at|near|around|from)?\\s*${esc(place)}\\b`, "gi");
  return tidy(q.replace(re, " "));
}

const MONEY = String.raw`(?:৳|tk\.?|taka|bdt)?\s*[\d,]+(?:\.\d+)?\s*(?:k\b)?\s*(?:৳|tk\.?|taka|bdt|টাকা)?`;

export function stripMaxPrice(q: string): string {
  const re = new RegExp(String.raw`\b(?:under|below|less than|within|max(?:imum)?|up ?to|upto|not more than|budget(?: of)?)\s*${MONEY}`, "gi");
  return tidy(q.replace(re, " "));
}

export function stripMinPrice(q: string): string {
  const re = new RegExp(String.raw`\b(?:over|above|more than|at least|min(?:imum)?|from)\s*${MONEY}`, "gi");
  return tidy(q.replace(re, " "));
}

export function stripRating(q: string): string {
  return tidy(
    q
      .replace(/\b(?:rated|rating)\s*(?:of\s*)?\d(?:\.\d)?\s*(?:\+|stars?|★)?(?:\s*(?:and up|or more|or above|\+))?/gi, " ")
      .replace(/\b\d(?:\.\d)?\s*(?:\+\s*)?(?:stars?|★)\+?(?:\s*(?:and up|or more|or above))?/gi, " "),
  );
}

export function stripLocation(q: string): string {
  return tidy(q.replace(/\b(?:online|remote(?:ly)?|video call|at (?:my )?home|home visit|in[- ]store|at (?:the |their )?shop)\b/gi, " "));
}

export function stripCategory(q: string, category: Category | undefined): string {
  if (!category) return q;
  const words = [...(category.keywords ?? []), category.name, category.name_bn].filter(Boolean).sort((a, b) => b.length - a.length);
  let out = q;
  for (const w of words) {
    out = out.replace(new RegExp(`(^|[^\\p{L}\\p{N}])${esc(w)}(?=$|[^\\p{L}\\p{N}])`, "giu"), "$1 ");
  }
  return tidy(out);
}

/** Builds chips from `meta.understood` (ignores non-filter keys like terms/concepts/language). */
export function understoodChips(u: SearchUnderstood | null | undefined, categories: Category[] | undefined): UnderstoodChip[] {
  if (!u) return [];
  const chips: UnderstoodChip[] = [];
  if (typeof u.category === "string" && u.category) {
    const cat = categories?.find((c) => c.slug === u.category);
    chips.push({ key: "category", label: cat?.name ?? u.category, clears: ["category"], strip: (q) => stripCategory(q, cat) });
  }
  const area = typeof u.area === "string" ? u.area : undefined;
  if (area) chips.push({ key: "area", label: `Area: ${area}`, clears: [], strip: (q) => stripPlace(q, area) });
  if (typeof u.city === "string" && u.city) {
    const city = u.city;
    chips.push({ key: "city", label: `City: ${city}`, clears: ["city"], strip: (q) => stripPlace(area ? stripPlace(q, area) : q, city) });
  }
  if (typeof u.max_price_cents === "number") chips.push({ key: "max", label: `Up to ${formatMoney(u.max_price_cents)}`, clears: ["max_price"], strip: stripMaxPrice });
  if (typeof u.min_price_cents === "number") chips.push({ key: "min", label: `From ${formatMoney(u.min_price_cents)}`, clears: ["min_price"], strip: stripMinPrice });
  if (typeof u.min_rating === "number" && u.min_rating > 0) chips.push({ key: "rating", label: `${u.min_rating}★ and up`, clears: ["min_rating"], strip: stripRating });
  if (typeof u.location_type === "string" && u.location_type) {
    chips.push({ key: "loc", label: LOCATION_LABELS[u.location_type] ?? u.location_type, clears: ["location_type"], strip: stripLocation });
  }
  return chips;
}
