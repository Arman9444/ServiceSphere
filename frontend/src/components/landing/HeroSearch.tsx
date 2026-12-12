"use client";

import { ArrowRight, Search } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";

const EXAMPLES = [
  { text: "AC not cooling in Mirpur under 2000 taka", lang: "en" },
  { text: "Laptop gets very hot and shuts down", lang: "en" },
  { text: "কাল বিকেলে ইলেকট্রিশিয়ান দরকার", lang: "bn" },
] as const;

/** Natural-language search: describe the problem, not the category. */
export function HeroSearch() {
  const router = useRouter();
  const [q, setQ] = useState("");

  const go = (query: string) => {
    const trimmed = query.trim();
    router.push(trimmed ? `/services?q=${encodeURIComponent(trimmed)}` : "/services");
  };

  return (
    <div>
      <form
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          go(q);
        }}
        className="group flex items-center gap-2 rounded-full border border-ink bg-paper-3 p-1.5 pl-5 shadow-[var(--shadow-lift)] focus-within:ring-2 focus-within:ring-tangerine/50"
      >
        <Search size={18} className="shrink-0 text-muted" aria-hidden />
        <label htmlFor="hero-q" className="sr-only">
          Describe what you need
        </label>
        <input
          id="hero-q"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Describe the problem — “my AC is noisy and not cooling”"
          className="min-w-0 flex-1 bg-transparent py-2.5 text-[15px] text-ink placeholder:text-muted-2 focus:outline-none"
          autoComplete="off"
        />
        <button type="submit" className="inline-flex h-11 shrink-0 items-center gap-2 rounded-full bg-ink px-5 text-sm font-medium text-paper transition-colors hover:bg-jade">
          {/* Visible from `sm`; below that the icon stays and the label is for screen readers only. */}
          <span className="sr-only sm:not-sr-only">Find providers</span>
          <ArrowRight size={16} aria-hidden />
        </button>
      </form>
      <div className="mt-4 flex flex-wrap items-center gap-2">
        <span className="eyebrow mr-1">Try</span>
        {EXAMPLES.map((ex) => (
          <button
            key={ex.text}
            type="button"
            lang={ex.lang}
            onClick={() => go(ex.text)}
            className={`rounded-full border border-line bg-paper-3/80 px-3 py-1.5 text-[13px] text-ink/80 transition-colors hover:border-ink hover:text-ink ${ex.lang === "bn" ? "font-bangla" : ""}`}
          >
            {ex.text}
          </button>
        ))}
      </div>
    </div>
  );
}
