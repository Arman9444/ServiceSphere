"use client";

import { useQuery } from "@tanstack/react-query";
import { ArrowRight, History, Search, Store, Tag, Wrench } from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { api } from "@/lib/api/client";
import type { SearchHistoryItem, SearchSuggest } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { cn } from "@/lib/cn";
import { useDebounced } from "./hooks";

type Option =
  | { kind: "service"; key: string; label: string; slug: string }
  | { kind: "category"; key: string; label: string; slug: string }
  | { kind: "provider"; key: string; label: string; slug: string }
  | { kind: "recent"; key: string; label: string };

const GROUP_LABEL: Record<Option["kind"], string> = {
  recent: "Recent searches",
  service: "Services",
  category: "Categories",
  provider: "Providers",
};

const ICON: Record<Option["kind"], ReactNode> = {
  recent: <History size={15} aria-hidden />,
  service: <Wrench size={15} aria-hidden />,
  category: <Tag size={15} aria-hidden />,
  provider: <Store size={15} aria-hidden />,
};

/**
 * Natural-language search with suggest-as-you-type (GET /search/suggest) and
 * recent searches (GET /me/search-history). WAI-ARIA combobox pattern:
 * arrow keys move the active option, Enter picks it (or submits the text).
 */
export function SearchBox({
  initialQuery,
  onSubmit,
  onPickCategory,
  placeholder = "Describe the problem — e.g. “AC not cooling in Mirpur under 2000 taka”",
  size = "lg",
}: {
  initialQuery: string;
  onSubmit: (q: string) => void;
  onPickCategory?: (slug: string) => void;
  placeholder?: string;
  size?: "md" | "lg";
}) {
  const router = useRouter();
  const { user } = useSession();
  const [value, setValue] = useState(initialQuery);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const listId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  // Keep the box in sync when the URL query changes (back/forward, chip removal).
  const [lastInitial, setLastInitial] = useState(initialQuery);
  if (initialQuery !== lastInitial) {
    setLastInitial(initialQuery);
    setValue(initialQuery);
  }

  const term = useDebounced(value.trim(), 200);
  const suggest = useQuery({
    queryKey: ["search-suggest", term],
    queryFn: async () => (await api.get<SearchSuggest>("/search/suggest", { q: term })).data,
    enabled: open && term.length >= 2,
    staleTime: 60_000,
  });
  const history = useQuery({
    queryKey: ["search-history"],
    queryFn: async () => (await api.get<SearchHistoryItem[]>("/me/search-history")).data ?? [],
    enabled: open && Boolean(user),
    staleTime: 60_000,
  });

  const options: Option[] = useMemo(() => {
    if (value.trim().length < 2) {
      const seen = new Set<string>();
      return (history.data ?? [])
        .filter((h) => (seen.has(h.query) ? false : (seen.add(h.query), true)))
        .slice(0, 6)
        .map((h) => ({ kind: "recent" as const, key: `r-${h.query}`, label: h.query }));
    }
    const d = suggest.data;
    if (!d || suggest.isError) return [];
    return [
      ...(d.services ?? []).slice(0, 5).map((s) => ({ kind: "service" as const, key: `s-${s.id}`, label: s.title, slug: s.slug })),
      ...(d.categories ?? []).slice(0, 3).map((c) => ({ kind: "category" as const, key: `c-${c.slug}`, label: c.name, slug: c.slug })),
      ...(d.providers ?? []).slice(0, 3).map((p) => ({ kind: "provider" as const, key: `p-${p.slug}`, label: p.business_name, slug: p.slug })),
    ];
  }, [value, history.data, suggest.data, suggest.isError]);

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, [open]);

  const pick = (o: Option) => {
    setOpen(false);
    setActive(-1);
    switch (o.kind) {
      case "service":
        router.push(`/services/${o.slug}`);
        break;
      case "provider":
        router.push(`/providers/${o.slug}`);
        break;
      case "category":
        if (onPickCategory) onPickCategory(o.slug);
        else router.push(`/services?category=${o.slug}`);
        break;
      case "recent":
        setValue(o.label);
        onSubmit(o.label);
        break;
    }
  };

  const showList = open && options.length > 0;
  const activeId = showList && active >= 0 ? `${listId}-opt-${active}` : undefined;

  return (
    <div ref={wrapRef} className="relative">
      <form
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          if (showList && active >= 0) {
            pick(options[active]);
            return;
          }
          setOpen(false);
          onSubmit(value.trim());
        }}
        className={cn(
          "flex items-center gap-2 rounded-full border border-ink/80 bg-paper-3 pl-5 pr-1.5 shadow-[var(--shadow-lift)] transition-shadow focus-within:shadow-[0_0_0_4px_rgb(31_111_91/0.18)]",
          size === "lg" ? "h-16" : "h-12",
        )}
      >
        <Search size={size === "lg" ? 20 : 17} className="shrink-0 text-muted" aria-hidden />
        <label htmlFor={`${listId}-input`} className="sr-only">
          Search services
        </label>
        <input
          ref={inputRef}
          id={`${listId}-input`}
          type="search"
          role="combobox"
          aria-expanded={showList}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={activeId}
          autoComplete="off"
          value={value}
          placeholder={placeholder}
          onChange={(e) => {
            setValue(e.target.value);
            setOpen(true);
            setActive(-1);
          }}
          onFocus={() => setOpen(true)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setOpen(true);
              setActive((a) => (options.length ? (a + 1) % options.length : -1));
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((a) => (options.length ? (a <= 0 ? options.length - 1 : a - 1) : -1));
            } else if (e.key === "Escape") {
              setOpen(false);
              setActive(-1);
            }
          }}
          className={cn(
            "min-w-0 flex-1 bg-transparent text-ink placeholder:text-muted-2 focus:outline-none [&::-webkit-search-cancel-button]:hidden",
            size === "lg" ? "text-[17px]" : "text-[15px]",
          )}
        />
        <button
          type="submit"
          className={cn(
            "inline-flex shrink-0 items-center gap-2 rounded-full bg-ink font-medium text-paper transition-colors hover:bg-jade",
            size === "lg" ? "h-12 px-5" : "h-9 px-4 text-sm",
          )}
        >
          {/* Visible from `sm`; below that only the icon shows and the label is for screen readers. */}
          <span className="sr-only sm:not-sr-only">Search</span>
          <ArrowRight size={16} aria-hidden />
        </button>
      </form>

      <ul
        id={listId}
        role="listbox"
        aria-label="Search suggestions"
        hidden={!showList}
        className="absolute inset-x-0 top-full z-30 mt-2 max-h-[380px] overflow-y-auto rounded-2xl border border-line bg-paper py-2 shadow-[var(--shadow-float)]"
      >
        {options.map((o, i) => {
          const header = i === 0 || options[i - 1].kind !== o.kind ? GROUP_LABEL[o.kind] : null;
          return (
            <li key={o.key} role="presentation">
              {header && <p className="eyebrow px-4 pb-1 pt-2">{header}</p>}
              <div
                id={`${listId}-opt-${i}`}
                role="option"
                aria-selected={i === active}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => pick(o)}
                onMouseEnter={() => setActive(i)}
                className={cn("flex cursor-pointer items-center gap-3 px-4 py-2 text-sm", i === active ? "bg-paper-2 text-ink" : "text-ink/85")}
              >
                <span className="text-muted">{ICON[o.kind]}</span>
                <span className="truncate">{o.label}</span>
              </div>
            </li>
          );
        })}
      </ul>
      <p className="sr-only" aria-live="polite">
        {showList ? `${options.length} suggestions available` : ""}
      </p>
    </div>
  );
}
