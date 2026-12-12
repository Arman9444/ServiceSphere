import Link from "next/link";
import { ArrowRight, BadgeCheck, BookOpenCheck, Bot, CalendarCheck2, ChartSpline, CreditCard, MessageSquareQuote, Search, ShieldCheck, Star } from "lucide-react";
import { OrbitSphere } from "@/components/brand/OrbitSphere";
import { HeroSearch } from "@/components/landing/HeroSearch";
import { Reveal } from "@/components/discovery/Reveal";
import { ProviderCard, ServiceCard } from "@/components/catalog/Cards";
import { ButtonLink } from "@/components/ui/Button";
import { SectionLabel } from "@/components/ui/Card";
import { FeatureUnavailable } from "@/components/ui/States";
import { EngineBadge } from "@/components/ai/AI";
import { CategoryIcon } from "@/lib/categories";
import { serverApi } from "@/lib/api/server";
import type { Category, Listing, ProviderProfile } from "@/lib/api/types";

/** Landing data refreshes every minute (ISR); everything shown comes from the API. */
export const revalidate = 60;

interface MetaInfo {
  name?: string;
  payment_gateway?: string;
  ai?: { provider?: string; model?: string; embeddings?: string };
}

const STEPS = [
  { icon: Search, title: "Describe the problem", body: "Write it the way you would say it — in English or বাংলা. Search reads intent, area and budget, and shows what it understood so you can correct it." },
  { icon: BadgeCheck, title: "Compare verified providers", body: "Every provider is verified by a person before they appear. Ratings, completed jobs and review insights sit side by side." },
  { icon: CalendarCheck2, title: "Pick a real slot", body: "Free times are computed from the provider’s working hours, days off and existing bookings — no phone tag, no double bookings." },
  { icon: CreditCard, title: "Pay after they accept", body: "Your request goes to the provider first. You pay only once they accept, and the cancellation policy is shown before you cancel." },
  { icon: Star, title: "Review the work", body: "One review per completed booking. Feedback is summarised into strengths and weaknesses so the next customer decides faster." },
];

const AI_FEATURES = [
  { icon: Search, title: "Search that understands problems", body: "“Laptop gets hot and shuts down” finds laptop cooling repair. Results explain why they matched." },
  { icon: Bot, title: "A booking assistant that asks first", body: "It can search, check slots and prepare a booking — but nothing is created or cancelled until you press Confirm." },
  { icon: MessageSquareQuote, title: "Review insights", body: "Hundreds of reviews condensed into aspects like punctuality or quality, with the quotes behind them." },
  { icon: ChartSpline, title: "Forecasts, clearly marked", body: "Providers see demand forecasts drawn as dashed predictions with a confidence band — never mixed with actual bookings." },
  { icon: BookOpenCheck, title: "Answers with sources", body: "Policy questions are answered from the help centre with numbered citations, or it says the policy doesn’t cover it." },
  { icon: ShieldCheck, title: "People make the calls", body: "Fraud signals, disputes and refunds are reviewed by an administrator. AI drafts and advises; it doesn’t decide." },
];

export default async function HomePage() {
  const [categories, services, meta] = await Promise.all([
    serverApi<Category[]>("/categories", { revalidate: 300 }),
    serverApi<Listing[]>("/services", { query: { sort: "popular", page_size: 6 }, revalidate: 60 }),
    serverApi<MetaInfo>("/meta", { revalidate: 60 }),
  ]);
  const providers = services.ok ? null : await serverApi<ProviderProfile[]>("/providers", { query: { sort: "rating", page_size: 6 }, revalidate: 60 });

  const activeCategories = categories.ok ? (categories.data ?? []).filter((c) => c.is_active) : [];
  const aiProvider = meta.ok ? meta.data?.ai?.provider : undefined;
  const engine = aiProvider && aiProvider !== "none" ? "llm" : "baseline";

  return (
    <>
      {/* ───────────── Hero ───────────── */}
      <section className="relative overflow-hidden border-b border-line">
        <div className="paper-grain pointer-events-none absolute inset-0 opacity-60" aria-hidden />
        <div className="relative mx-auto grid max-w-[1240px] items-center gap-6 px-4 pb-14 pt-10 sm:px-6 lg:grid-cols-[1.05fr_0.95fr] lg:gap-10 lg:pb-20 lg:pt-16">
          <div>
            <SectionLabel n={1}>The intelligent service network · Dhaka</SectionLabel>
            <h1 className="mt-5 font-display text-display-xl text-ink">
              Find services.
              <br />
              Book smarter.
              <br />
              <em className="text-jade">Experience intelligence.</em>
            </h1>
            <p className="mt-6 max-w-xl text-[17px] leading-relaxed text-ink/75">
              Describe the problem — AC, wiring, a leaking pipe, a laptop that overheats — and ServiceSphere routes your request to verified providers with real free time.
            </p>
            <div className="mt-8 max-w-xl">
              <HeroSearch />
            </div>
          </div>
          <div className="relative mx-auto w-full max-w-[560px]">
            <OrbitSphere className="h-auto w-full" />
            <p className="absolute bottom-2 left-1/2 -translate-x-1/2 whitespace-nowrap font-mono text-[10.5px] uppercase tracking-[0.16em] text-muted">
              Requests travel the orbit to the right provider
            </p>
          </div>
        </div>
      </section>

      {/* ───────────── Categories ───────────── */}
      <section className="mx-auto max-w-[1240px] px-4 py-16 sm:px-6 lg:py-20" aria-labelledby="cat-title">
        <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
          <div>
            <SectionLabel n={2}>Discover</SectionLabel>
            <h2 id="cat-title" className="mt-3 font-display text-display-md">
              What needs fixing today?
            </h2>
          </div>
          <Link href="/services" className="inline-flex items-center gap-1.5 text-sm font-medium text-ink hover:text-jade">
            All services <ArrowRight size={15} aria-hidden />
          </Link>
        </div>
        {categories.ok ? (
          <ul className="grid grid-cols-2 gap-px overflow-hidden rounded-[var(--radius-card)] border border-line bg-line sm:grid-cols-3 lg:grid-cols-4">
            {activeCategories.map((c, i) => (
              <Reveal as="li" key={c.id} delay={Math.min(i, 8) * 0.03} className="bg-paper">
                <Link href={`/services?category=${encodeURIComponent(c.slug)}`} className="group flex h-full flex-col gap-3 p-5 transition-colors hover:bg-paper-3">
                  <span className="inline-flex h-10 w-10 items-center justify-center rounded-full border border-ink/80 text-ink transition-colors group-hover:border-jade group-hover:bg-jade group-hover:text-paper">
                    <CategoryIcon name={c.icon} size={18} />
                  </span>
                  <span>
                    <span className="block font-display text-xl leading-tight">{c.name}</span>
                    {c.name_bn && (
                      <span lang="bn" className="font-bangla text-sm text-muted">
                        {c.name_bn}
                      </span>
                    )}
                  </span>
                  <span className="mt-auto font-mono text-[11px] uppercase tracking-wider text-muted">
                    {c.service_count ? `${c.service_count} service${c.service_count === 1 ? "" : "s"}` : "Coming soon"}
                  </span>
                </Link>
              </Reveal>
            ))}
          </ul>
        ) : (
          <FeatureUnavailable feature="The category list" endpoint="GET /api/v1/categories" compact />
        )}
      </section>

      {/* ───────────── How it works ───────────── */}
      <section className="border-y border-line bg-paper-2/50" aria-labelledby="how-title">
        <div className="mx-auto max-w-[1240px] px-4 py-16 sm:px-6 lg:py-20">
          <div className="grid gap-10 lg:grid-cols-[0.8fr_1.2fr]">
            <div>
              <SectionLabel n={3}>How it works</SectionLabel>
              <h2 id="how-title" className="mt-3 font-display text-display-md">
                From a sentence to a confirmed appointment.
              </h2>
              <p className="mt-4 max-w-md text-ink/70">
                Scheduling, payments and permissions run on deterministic rules. Each step is something you can see and undo before money moves.
              </p>
            </div>
            <ol className="divide-y divide-line border-y border-line">
              {STEPS.map((s, i) => (
                <Reveal as="li" key={s.title} delay={i * 0.06} className="grid grid-cols-[auto_1fr] gap-5 py-5">
                  <span className="font-mono text-sm text-muted">{String(i + 1).padStart(2, "0")}</span>
                  <div className="flex gap-4">
                    <s.icon size={20} className="mt-1 shrink-0 text-jade" aria-hidden strokeWidth={1.6} />
                    <div>
                      <h3 className="font-display text-2xl leading-tight">{s.title}</h3>
                      <p className="mt-1 text-[15px] text-ink/70">{s.body}</p>
                    </div>
                  </div>
                </Reveal>
              ))}
            </ol>
          </div>
        </div>
      </section>

      {/* ───────────── Popular services ───────────── */}
      <section className="mx-auto max-w-[1240px] px-4 py-16 sm:px-6 lg:py-20" aria-labelledby="popular-title">
        <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
          <div>
            <SectionLabel n={4}>{services.ok ? "Popular right now" : "Top-rated providers"}</SectionLabel>
            <h2 id="popular-title" className="mt-3 font-display text-display-md">
              {services.ok ? "Booked most by your neighbours." : "Trusted by customers in Dhaka."}
            </h2>
          </div>
          <Link href="/services" className="inline-flex items-center gap-1.5 text-sm font-medium text-ink hover:text-jade">
            Explore <ArrowRight size={15} aria-hidden />
          </Link>
        </div>
        {services.ok && services.data?.length ? (
          <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
            {services.data.map((l, i) => (
              <Reveal key={l.id} delay={i * 0.05}>
                <ServiceCard listing={l} />
              </Reveal>
            ))}
          </div>
        ) : providers?.ok && providers.data?.length ? (
          <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
            {providers.data.map((p, i) => (
              <Reveal key={p.id} delay={i * 0.05}>
                <ProviderCard provider={p} />
              </Reveal>
            ))}
          </div>
        ) : (
          <FeatureUnavailable feature="Service listings" endpoint="GET /api/v1/services" />
        )}
      </section>

      {/* ───────────── AI, honestly ───────────── */}
      <section className="on-ink bg-ink text-paper" aria-labelledby="ai-title">
        <div className="mx-auto max-w-[1240px] px-4 py-16 sm:px-6 lg:py-24">
          <div className="grid gap-10 lg:grid-cols-[0.9fr_1.1fr]">
            <div>
              <SectionLabel n={5} tone="paper">
                Intelligence, labelled
              </SectionLabel>
              <h2 id="ai-title" className="mt-3 font-display text-display-md">
                AI where it helps.
                <br />
                <em className="text-tangerine">Rules where it matters.</em>
              </h2>
              <p className="mt-5 max-w-md text-paper/70">
                Every AI result carries a badge. <EngineBadge engine="llm" className="mx-1 align-middle" /> means a language model wrote it;{" "}
                <EngineBadge engine="baseline" className="mx-1 align-middle bg-paper/10! text-paper/80!" /> means deterministic rules produced it. The product works fully on rules alone.
              </p>
              <div className="mt-6 rounded-2xl border border-paper/15 p-4">
                <p className="font-mono text-[11px] uppercase tracking-[0.14em] text-paper/50">This server right now</p>
                {meta.ok ? (
                  <p className="mt-2 text-sm text-paper/85">
                    {engine === "llm" ? (
                      <>
                        Language model connected (<span className="font-mono">{meta.data?.ai?.provider}</span>). Features fall back to rules if it is unavailable.
                      </>
                    ) : (
                      <>No language model is configured, so AI features run on deterministic “smart rules” baselines and are labelled that way.</>
                    )}
                    {meta.data?.payment_gateway === "sandbox" && <> Payments use the sandbox gateway — no real money moves.</>}
                  </p>
                ) : (
                  <p className="mt-2 text-sm text-paper/60">Server status is unavailable right now.</p>
                )}
              </div>
            </div>
            <ul className="grid gap-px overflow-hidden rounded-[var(--radius-card)] border border-paper/10 bg-paper/10 sm:grid-cols-2">
              {AI_FEATURES.map((f, i) => (
                <Reveal as="li" key={f.title} delay={i * 0.05} className="bg-ink p-6">
                  <f.icon size={20} className="text-tangerine" aria-hidden strokeWidth={1.6} />
                  <h3 className="mt-4 font-display text-[1.45rem] leading-tight">{f.title}</h3>
                  <p className="mt-2 text-sm text-paper/65">{f.body}</p>
                </Reveal>
              ))}
            </ul>
          </div>
        </div>
      </section>

      {/* ───────────── Provider CTA ───────────── */}
      <section className="mx-auto max-w-[1240px] px-4 py-16 sm:px-6 lg:py-24" aria-labelledby="pro-title">
        <div className="grid items-center gap-10 rounded-[24px] border border-line bg-paper-3 p-6 sm:p-10 lg:grid-cols-[1.1fr_0.9fr]">
          <div>
            <SectionLabel n={6}>For providers</SectionLabel>
            <h2 id="pro-title" className="mt-3 font-display text-display-md">
              Run your service business <em>on the sphere.</em>
            </h2>
            <p className="mt-4 max-w-lg text-ink/70">
              Set weekly hours and days off once; customers only ever see real free slots. Accept requests, get paid through the platform, and see what customers praise or complain about.
            </p>
            <div className="mt-7 flex flex-wrap gap-3">
              <ButtonLink href="/register?role=provider" size="lg" variant="ink">
                Join as a provider
              </ButtonLink>
              <ButtonLink href="/login" size="lg" variant="outline">
                Provider sign in
              </ButtonLink>
            </div>
          </div>
          <ul className="space-y-3 text-[15px]">
            {[
              "Calendar with weekly hours, exceptions and lead time",
              "Earnings, payouts and platform fees in one ledger",
              "Draft service descriptions with AI — you review before saving",
              "Demand forecasts and cancellation-risk signals, labelled as predictions",
              "Verification handled by a person, not an algorithm",
            ].map((t) => (
              <li key={t} className="flex items-start gap-3 border-b border-line pb-3 last:border-0">
                <span className="mt-2 h-1.5 w-1.5 shrink-0 rounded-full bg-tangerine" aria-hidden />
                {t}
              </li>
            ))}
          </ul>
        </div>
      </section>
    </>
  );
}
