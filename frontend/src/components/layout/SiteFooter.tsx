import Link from "next/link";
import { Logo } from "@/components/brand/Logo";

const COLS = [
  {
    title: "Customers",
    links: [
      { href: "/services", label: "Find a service" },
      { href: "/assistant", label: "Booking assistant" },
      { href: "/compare", label: "Compare providers" },
      { href: "/help", label: "Help & policies" },
    ],
  },
  {
    title: "Providers",
    links: [
      { href: "/register?role=provider", label: "Join as a provider" },
      { href: "/provider", label: "Provider workspace" },
      { href: "/provider/verification", label: "Verification" },
    ],
  },
  {
    title: "Account",
    links: [
      { href: "/login", label: "Sign in" },
      { href: "/register", label: "Create account" },
      { href: "/support", label: "Support tickets" },
    ],
  },
];

export function SiteFooter() {
  return (
    <footer className="on-ink bg-ink text-paper">
      <div className="mx-auto max-w-[1240px] px-4 py-14 sm:px-6">
        <div className="grid gap-10 md:grid-cols-[1.4fr_repeat(3,1fr)]">
          <div>
            <Logo tone="paper" href={null} />
            <p className="mt-4 max-w-xs font-display text-2xl leading-snug text-paper/90">
              Find services. Book smarter. <em>Experience intelligence.</em>
            </p>
            <p className="mt-4 max-w-sm text-sm text-paper/55">
              Scheduling, payments and permissions run on deterministic rules. AI helps where it genuinely helps — and is always labelled.
            </p>
          </div>
          {COLS.map((c) => (
            <div key={c.title}>
              <p className="font-mono text-[11px] uppercase tracking-[0.14em] text-paper/50">{c.title}</p>
              <ul className="mt-4 space-y-2.5">
                {c.links.map((l) => (
                  <li key={l.href}>
                    <Link href={l.href} className="text-sm text-paper/80 hover:text-tangerine">
                      {l.label}
                    </Link>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
        <div className="mt-12 flex flex-wrap items-center justify-between gap-3 border-t border-paper/10 pt-6 font-mono text-[11px] uppercase tracking-wider text-paper/45">
          <span>© {new Date().getFullYear()} ServiceSphere</span>
          <span>Prices in BDT · Times in provider time (Asia/Dhaka)</span>
        </div>
      </div>
    </footer>
  );
}
