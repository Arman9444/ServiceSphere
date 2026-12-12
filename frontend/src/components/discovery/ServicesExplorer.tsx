"use client";

import { useQuery } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { Info, SlidersHorizontal, Sparkles, X } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useId, useState, type ReactNode } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import type { Category, Listing, SearchMeta } from "@/lib/api/types";
import { formatMoney, LOCATION_LABELS, takaToCents } from "@/lib/format";
import { CategoryIcon } from "@/lib/categories";
import { cn } from "@/lib/cn";
import { EngineBadge } from "@/components/ai/AI";
import { ServiceCard } from "@/components/catalog/Cards";
import { Button } from "@/components/ui/Button";
import { SectionLabel } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { Field, Input, Select } from "@/components/ui/Field";
import { Pagination, Segmented } from "@/components/ui/Misc";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton } from "@/components/ui/States";
import { useCategories } from "./hooks";
import { ProviderFallback } from "./ProviderFallback";
import { SearchBox } from "./SearchBox";
import { understoodChips } from "./understood";

const PAGE_SIZE = 12;
type Mode = "hybrid" | "keyword" | "semantic";

/**
 * Live meta adds `notice` (e.g. a relaxed category) and `relaxed` (the backend sends the list of
 * dropped filters, e.g. ["category"]; accept a boolean too in case that changes).
 */
type LiveSearchMeta = SearchMeta & { relaxed?: string[] | boolean; notice?: string };

const SORTS_WITH_Q = [
  { value: "relevance", label: "Best match" },
  { value: "rating", label: "Top rated" },
  { value: "popular", label: "Most booked" },
  { value: "price_asc", label: "Price: low to high" },
  { value: "price_desc", label: "Price: high to low" },
  { value: "newest", label: "Newest" },
];
const SORTS = SORTS_WITH_Q.filter((s) => s.value !== "relevance");

const MODE_HELP: Record<Mode, string> = {
  hybrid: "Hybrid blends exact keyword matches with meaning-based matches.",
  keyword: "Keyword only matches the words you typed (titles, tags, descriptions).",
  semantic: "Semantic matches by meaning, so “laptop gets hot” can find “overheating”.",
};

interface Filters {
  q: string;
  category: string;
  city: string;
  min_price: string;
  max_price: string;
  min_rating: string;
  location_type: string;
  sort: string;
  mode: Mode;
  /** false once the user removed an inferred chip: the backend then stops reading filters from `q`. */
  infer: string;
  page: number;
}

function readFilters(sp: URLSearchParams): Filters {
  const mode = sp.get("mode");
  return {
    q: sp.get("q") ?? "",
    category: sp.get("category") ?? "",
    city: sp.get("city") ?? "",
    min_price: sp.get("min_price") ?? "",
    max_price: sp.get("max_price") ?? "",
    min_rating: sp.get("min_rating") ?? "",
    location_type: sp.get("location_type") ?? "",
    sort: sp.get("sort") ?? "",
    mode: mode === "keyword" || mode === "semantic" ? mode : "hybrid",
    infer: sp.get("infer") === "false" ? "false" : "",
    page: Math.max(1, Number(sp.get("page")) || 1),
  };
}

export function ServicesExplorer() {
  const sp = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const reduce = useReducedMotion();
  const f = readFilters(new URLSearchParams(sp.toString()));
  const categories = useCategories();
  const [filtersOpen, setFiltersOpen] = useState(false);

  const update = (patch: Partial<Record<keyof Filters, string | number | null>>, opts: { keepPage?: boolean } = {}) => {
    const next = new URLSearchParams(sp.toString());
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === "" || v === undefined || (k === "mode" && v === "hybrid")) next.delete(k);
      else next.set(k, String(v));
    }
    if (!opts.keepPage && !("page" in patch)) next.delete("page");
    const s = next.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
  };

  const sort = f.sort || (f.q ? "relevance" : "popular");
  const apiQuery = {
    q: f.q || undefined,
    category: f.category || undefined,
    city: f.city || undefined,
    min_price_cents: f.min_price ? takaToCents(f.min_price) : undefined,
    max_price_cents: f.max_price ? takaToCents(f.max_price) : undefined,
    min_rating: f.min_rating || undefined,
    location_type: f.location_type || undefined,
    sort: !f.q && sort === "relevance" ? undefined : sort,
    mode: f.mode,
    infer: f.q && f.infer === "false" ? "false" : undefined,
    page: f.page,
    page_size: PAGE_SIZE,
  };

  const results = useQuery({
    queryKey: ["services", "search", apiQuery],
    queryFn: () => api.get<Listing[]>("/services", apiQuery),
    placeholderData: (prev) => prev,
  });
  const meta = results.data?.meta as LiveSearchMeta | undefined;
  const relaxed = Array.isArray(meta?.relaxed) ? meta.relaxed : meta?.relaxed ? ["filters"] : [];
  const chips = understoodChips(meta?.understood, categories.data);
  const terms = Array.isArray(meta?.understood?.terms) ? (meta?.understood?.terms as string[]) : [];
  const unavailable = results.isError && isNotImplemented(results.error);
  const activeCount = [f.category, f.city, f.min_price, f.max_price, f.min_rating, f.location_type].filter(Boolean).length;

  /**
   * Removing an inferred chip: turn inference off (`infer=false`) so the backend stops re-reading
   * filters from `q`, pin the chips the user kept as explicit filters, clear the removed one, and
   * tidy the phrase out of the search text where we can find it.
   */
  const removeChip = (key: string) => {
    const chip = chips.find((c) => c.key === key);
    const u = meta?.understood;
    if (!chip || !u) return;
    const patch: Partial<Record<keyof Filters, string | null>> = { infer: "false" };
    const keep = (param: keyof Filters, value: string | undefined) => {
      if (value && !f[param]) patch[param] = value;
    };
    for (const c of chips) {
      if (c.key === key) continue;
      if (c.key === "category") keep("category", typeof u.category === "string" ? u.category : undefined);
      if (c.key === "city") keep("city", typeof u.city === "string" ? u.city : undefined);
      if (c.key === "max" && typeof u.max_price_cents === "number") keep("max_price", String(u.max_price_cents / 100));
      if (c.key === "min" && typeof u.min_price_cents === "number") keep("min_price", String(u.min_price_cents / 100));
      if (c.key === "rating" && typeof u.min_rating === "number") keep("min_rating", String(u.min_rating));
      if (c.key === "loc" && typeof u.location_type === "string") keep("location_type", u.location_type);
    }
    for (const c of chip.clears) patch[c as keyof Filters] = null;
    const nextQ = chip.strip(f.q);
    if (nextQ) patch.q = nextQ;
    update(patch);
  };

  const filterForm = (
    <FilterForm
      key={[f.city, f.min_price, f.max_price].join("|")}
      f={f}
      categories={categories.data}
      onChange={(patch) => update(patch)}
      onClear={() => update({ category: null, city: null, min_price: null, max_price: null, min_rating: null, location_type: null })}
    />
  );

  return (
    <div className="mx-auto max-w-[1240px] px-4 pb-20 pt-10 sm:px-6">
      <header className="grid gap-6 border-b border-line pb-8 lg:grid-cols-[1.1fr_1fr] lg:items-end">
        <div>
          <SectionLabel n="01">Discover</SectionLabel>
          <h1 className="mt-3 font-display text-display-lg text-ink">
            Describe the problem.
            <br />
            <em className="text-jade">We’ll find who fixes it.</em>
          </h1>
        </div>
        <p className="max-w-md text-[15px] text-muted lg:justify-self-end">
          Type it the way you’d say it — in English or বাংলা. Search reads the place, budget and kind of job from your words and shows you why each result matched.
        </p>
      </header>

      <div className="mt-8 space-y-4">
        <SearchBox
          initialQuery={f.q}
          onSubmit={(q) => update({ q, sort: null, infer: null })}
          onPickCategory={(slug) => update({ category: slug })}
        />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-3">
            <Segmented<Mode>
              label="Search mode"
              size="sm"
              value={f.mode}
              onChange={(m) => update({ mode: m })}
              options={[
                { value: "hybrid", label: "Hybrid" },
                { value: "keyword", label: "Keyword" },
                { value: "semantic", label: "Semantic" },
              ]}
            />
            <span className="hidden text-xs text-muted md:inline">{MODE_HELP[f.mode]}</span>
          </div>
          {meta?.engine && (
            <span className="inline-flex items-center gap-2 text-xs text-muted">
              Ranking by <EngineBadge engine={meta.engine} />
            </span>
          )}
        </div>

        {(chips.length > 0 || terms.length > 0) && (
          <div className="rounded-2xl border border-line bg-paper-3 px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="eyebrow mr-1 inline-flex items-center gap-1.5">
                Understood from your words
                <span title="These filters were inferred from your search text. Removing one stops auto-detection and keeps the others as regular filters." className="inline-flex text-muted">
                  <Info size={13} aria-hidden />
                  <span className="sr-only">These filters were inferred from your search text. Removing one stops auto-detection and keeps the others as regular filters.</span>
                </span>
              </span>
              {chips.map((c) => (
                <motion.span
                  key={c.key}
                  layout={!reduce}
                  initial={reduce ? false : { opacity: 0, scale: 0.92 }}
                  animate={{ opacity: 1, scale: 1 }}
                  className="inline-flex items-center gap-1 rounded-full border border-jade/30 bg-jade-soft py-1 pl-3 pr-1 text-[13px] text-jade-deep"
                >
                  {c.label}
                  <button type="button" onClick={() => removeChip(c.key)} aria-label={`Remove ${c.label}`} className="rounded-full p-1 hover:bg-jade/15">
                    <X size={12} aria-hidden />
                  </button>
                </motion.span>
              ))}
              {terms.length > 0 && (
                <span className="font-mono text-[11px] text-muted">
                  terms: {terms.join(" · ")}
                </span>
              )}
            </div>
          </div>
        )}

        {f.q && f.infer === "false" && (
          <p className="flex flex-wrap items-center gap-2 text-xs text-muted">
            Filters are no longer read from your wording; the ones you kept are in the filter panel.
            <button type="button" onClick={() => update({ infer: null })} className="inline-flex items-center gap-1 font-medium text-jade-deep underline-offset-2 hover:underline">
              <Sparkles size={12} aria-hidden />
              Read filters from my words again
            </button>
          </p>
        )}

        {(meta?.notice || relaxed.length > 0) && (
          <div role="status" className="flex items-start gap-2.5 rounded-2xl border border-ochre/40 bg-ochre-soft px-4 py-3 text-sm text-ochre-ink">
            <Info size={16} aria-hidden className="mt-0.5 shrink-0" />
            <p>
              {meta?.notice ?? "Nothing matched every filter read from your words, so some were loosened. Showing the closest matches."}
              {relaxed.length > 0 && <span className="ml-2 font-mono text-[11px] opacity-80">relaxed: {relaxed.join(", ")}</span>}
            </p>
          </div>
        )}
      </div>

      <div className="mt-8 grid gap-8 lg:grid-cols-[250px_minmax(0,1fr)]">
        <aside aria-label="Filters" className="hidden lg:block">
          <div className="sticky top-24">{filterForm}</div>
        </aside>

        <section aria-labelledby="results-title" className="min-w-0">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <h2 id="results-title" className="font-display text-2xl">
              {f.q ? (
                <>
                  Results for <em>“{f.q}”</em>
                </>
              ) : (
                "All services"
              )}
            </h2>
            <div className="flex items-center gap-2">
              <Button variant="outline" size="sm" className="lg:hidden" icon={<SlidersHorizontal size={14} />} onClick={() => setFiltersOpen(true)}>
                Filters{activeCount ? ` · ${activeCount}` : ""}
              </Button>
              <label className="sr-only" htmlFor="sort-select">
                Sort
              </label>
              <Select id="sort-select" value={sort} onChange={(e) => update({ sort: e.target.value })} className="h-9 w-[190px] text-sm">
                {(f.q ? SORTS_WITH_Q : SORTS).map((s) => (
                  <option key={s.value} value={s.value}>
                    {s.label}
                  </option>
                ))}
              </Select>
            </div>
          </div>

          <div aria-live="polite" aria-busy={results.isFetching}>
            {results.isPending ? (
              <ResultsSkeleton />
            ) : unavailable ? (
              <>
                <FeatureUnavailable feature="Service search" endpoint="GET /api/v1/services" compact />
                <ProviderFallback key={[f.q, f.city, f.category, f.min_rating, sort].join("|")} q={f.q} city={f.city} category={f.category} minRating={f.min_rating} sort={sort} />
              </>
            ) : results.isError ? (
              <ErrorState error={results.error} retry={() => void results.refetch()} />
            ) : !results.data.data?.length ? (
              <EmptyState
                title="Nothing matches yet"
                description="Try fewer words, switch to semantic mode, or remove a filter."
                action={
                  activeCount > 0 ? (
                    <Button variant="outline" onClick={() => update({ category: null, city: null, min_price: null, max_price: null, min_rating: null, location_type: null })}>
                      Clear filters
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              <>
                <p className={cn("mb-4 font-mono text-xs text-muted transition-opacity", results.isFetching && "opacity-50")}>
                  {meta?.total ?? results.data.data.length} services{meta?.mode ? ` · ${meta.mode} search` : ""}
                </p>
                <ul className={cn("grid gap-4 sm:grid-cols-2 xl:grid-cols-3", results.isFetching && "opacity-70")}>
                  {results.data.data.map((l, i) => (
                    <motion.li
                      key={l.id}
                      initial={reduce ? false : { opacity: 0, y: 12 }}
                      animate={{ opacity: 1, y: 0 }}
                      transition={{ delay: reduce ? 0 : Math.min(i, 8) * 0.04, duration: 0.35 }}
                      className="flex"
                    >
                      <div className="flex w-full flex-col">
                        <ServiceCard listing={l} reasons={l.relevance?.reasons} />
                      </div>
                    </motion.li>
                  ))}
                </ul>
                <Pagination page={f.page} pageSize={PAGE_SIZE} total={meta?.total} onPage={(p) => update({ page: p }, { keepPage: true })} />
              </>
            )}
          </div>
        </section>
      </div>

      <Dialog
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        title="Filters"
        side="right"
        footer={
          <Button onClick={() => setFiltersOpen(false)} className="w-full">
            Show results
          </Button>
        }
      >
        {filterForm}
      </Dialog>
    </div>
  );
}

function ResultsSkeleton() {
  return (
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3" role="status" aria-label="Loading results">
      {Array.from({ length: 6 }).map((_, i) => (
        <div key={i} className="overflow-hidden rounded-[var(--radius-card)] border border-line">
          <Skeleton className="aspect-[16/9] rounded-none" />
          <div className="space-y-2 p-4">
            <Skeleton className="h-3 w-1/3" />
            <Skeleton className="h-5 w-4/5" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        </div>
      ))}
    </div>
  );
}

function FilterGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="border-t border-line pt-4">
      <legend className="eyebrow mb-2.5">{title}</legend>
      {children}
    </fieldset>
  );
}

function FilterForm({
  f,
  categories,
  onChange,
  onClear,
}: {
  f: Filters;
  categories: Category[] | undefined;
  onChange: (patch: Partial<Record<keyof Filters, string | null>>) => void;
  onClear: () => void;
}) {
  const uid = useId();
  const [city, setCity] = useState(f.city);
  const [min, setMin] = useState(f.min_price);
  const [max, setMax] = useState(f.max_price);
  const commitText = () => {
    if (city !== f.city || min !== f.min_price || max !== f.max_price) onChange({ city: city.trim() || null, min_price: min || null, max_price: max || null });
  };

  return (
    <div className="space-y-4 text-sm">
      <div className="flex items-center justify-between">
        <p className="font-display text-xl">Refine</p>
        <button type="button" onClick={onClear} className="text-xs font-medium text-jade hover:underline">
          Clear all
        </button>
      </div>

      <FilterGroup title="Category">
        <ul className="space-y-0.5">
          <li>
            <button
              type="button"
              aria-pressed={!f.category}
              onClick={() => onChange({ category: null })}
              className={cn("flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left", !f.category ? "bg-ink text-paper" : "hover:bg-paper-2")}
            >
              All categories
            </button>
          </li>
          {(categories ?? []).map((c) => {
            const active = f.category === c.slug;
            return (
              <li key={c.id}>
                <button
                  type="button"
                  aria-pressed={active}
                  onClick={() => onChange({ category: active ? null : c.slug })}
                  className={cn("flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left", active ? "bg-ink text-paper" : "hover:bg-paper-2")}
                >
                  <CategoryIcon name={c.icon} size={15} className={active ? "text-tangerine" : "text-muted"} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate">{c.name}</span>
                    <span lang="bn" className={cn("block truncate font-bangla text-[12px]", active ? "text-paper/70" : "text-muted")}>
                      {c.name_bn}
                    </span>
                  </span>
                  <span className={cn("font-mono text-[10.5px]", active ? "text-paper/60" : "text-muted-2")}>{c.service_count}</span>
                </button>
              </li>
            );
          })}
        </ul>
      </FilterGroup>

      <FilterGroup title="City">
        <Field label="City" srLabel>
          {(p) => (
            <Input
              {...p}
              value={city}
              placeholder="e.g. Dhaka"
              list={`${uid}-cities`}
              onChange={(e) => setCity(e.target.value)}
              onBlur={commitText}
              onKeyDown={(e) => e.key === "Enter" && commitText()}
              className="h-10"
            />
          )}
        </Field>
        <datalist id={`${uid}-cities`}>
          {["Dhaka", "Chattogram", "Sylhet", "Khulna", "Rajshahi"].map((c) => (
            <option key={c} value={c} />
          ))}
        </datalist>
      </FilterGroup>

      <FilterGroup title="Price (৳)">
        <div className="grid grid-cols-2 gap-2">
          <Field label="Minimum price in taka" srLabel>
            {(p) => (
              <Input {...p} inputMode="numeric" value={min} placeholder="Min" onChange={(e) => setMin(e.target.value.replace(/[^\d]/g, ""))} onBlur={commitText} onKeyDown={(e) => e.key === "Enter" && commitText()} className="h-10" />
            )}
          </Field>
          <Field label="Maximum price in taka" srLabel>
            {(p) => (
              <Input {...p} inputMode="numeric" value={max} placeholder="Max" onChange={(e) => setMax(e.target.value.replace(/[^\d]/g, ""))} onBlur={commitText} onKeyDown={(e) => e.key === "Enter" && commitText()} className="h-10" />
            )}
          </Field>
        </div>
        {(f.min_price || f.max_price) && (
          <p className="mt-1.5 font-mono text-[11px] text-muted">
            {f.min_price ? formatMoney(takaToCents(f.min_price)) : "৳0"} – {f.max_price ? formatMoney(takaToCents(f.max_price)) : "any"}
          </p>
        )}
      </FilterGroup>

      <FilterGroup title="Rating">
        <div className="flex flex-wrap gap-1.5">
          {[
            { v: "", l: "Any" },
            { v: "3", l: "3★+" },
            { v: "4", l: "4★+" },
          ].map((o) => (
            <button
              key={o.l}
              type="button"
              aria-pressed={f.min_rating === o.v}
              onClick={() => onChange({ min_rating: o.v || null })}
              className={cn("rounded-full border px-3 py-1 text-[13px]", f.min_rating === o.v ? "border-ink bg-ink text-paper" : "border-line hover:border-ink")}
            >
              {o.l}
            </button>
          ))}
        </div>
      </FilterGroup>

      <FilterGroup title="Where">
        <div className="space-y-1">
          {[{ v: "", l: "Anywhere" }, ...Object.entries(LOCATION_LABELS).map(([v, l]) => ({ v, l }))].map((o) => (
            <label key={o.v || "any"} className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-paper-2">
              <input type="radio" name={`${uid}-location_type`} className="accent-jade" checked={f.location_type === o.v} onChange={() => onChange({ location_type: o.v || null })} />
              {o.l}
            </label>
          ))}
        </div>
      </FilterGroup>
    </div>
  );
}
