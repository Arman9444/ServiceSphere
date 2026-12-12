"use client";

import {
  BadgeCheck,
  Bell,
  BookOpen,
  Bot,
  BrainCircuit,
  Briefcase,
  CalendarCheck,
  CalendarClock,
  ChartNoAxesCombined,
  CreditCard,
  FileWarning,
  Heart,
  LayoutDashboard,
  LifeBuoy,
  Menu,
  MessageSquareText,
  Scale,
  Search,
  ServerCog,
  Settings,
  ShieldAlert,
  Star,
  Store,
  Users,
  Wallet,
  Wrench,
  type LucideIcon,
} from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import type { Role } from "@/lib/api/types";
import { homeFor, requiredRoles, ROLE_LABEL } from "@/lib/auth/access";
import { useSession } from "@/lib/auth/session";
import { LogoMark, Wordmark } from "@/components/brand/Logo";
import { ButtonLink } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { OrbitLoader } from "@/components/ui/OrbitLoader";
import { NotificationBell } from "./NotificationBell";
import { UserMenu } from "./UserMenu";
import { cn } from "@/lib/cn";

interface NavItem {
  href: string;
  label: string;
  icon: LucideIcon;
  exact?: boolean;
}

interface NavConfig {
  primary: NavItem[];
  secondary: NavItem[];
  mobile: NavItem[]; // up to 4 items in the bottom bar; the rest live in the drawer
}

const NAV: Record<Role, NavConfig> = {
  customer: {
    primary: [
      { href: "/dashboard", label: "Dashboard", icon: LayoutDashboard },
      { href: "/services", label: "Find services", icon: Search },
      { href: "/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/assistant", label: "Assistant", icon: Bot },
      { href: "/favorites", label: "Favourites", icon: Heart },
    ],
    secondary: [
      { href: "/notifications", label: "Notifications", icon: Bell },
      { href: "/support", label: "Support", icon: LifeBuoy },
      { href: "/settings", label: "Settings", icon: Settings },
    ],
    mobile: [
      { href: "/dashboard", label: "Home", icon: LayoutDashboard },
      { href: "/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/assistant", label: "Assistant", icon: Bot },
      { href: "/services", label: "Search", icon: Search },
    ],
  },
  provider: {
    primary: [
      { href: "/provider", label: "Overview", icon: LayoutDashboard, exact: true },
      { href: "/provider/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/provider/services", label: "Services", icon: Wrench },
      { href: "/provider/availability", label: "Availability", icon: CalendarClock },
      { href: "/provider/analytics", label: "Analytics", icon: ChartNoAxesCombined },
      { href: "/provider/reviews", label: "Reviews", icon: Star },
      { href: "/provider/earnings", label: "Earnings", icon: Wallet },
    ],
    secondary: [
      { href: "/provider/profile", label: "Business profile", icon: Store },
      { href: "/provider/verification", label: "Verification", icon: BadgeCheck },
      { href: "/notifications", label: "Notifications", icon: Bell },
      { href: "/support", label: "Support", icon: LifeBuoy },
      { href: "/settings", label: "Settings", icon: Settings },
    ],
    mobile: [
      { href: "/provider", label: "Overview", icon: LayoutDashboard, exact: true },
      { href: "/provider/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/provider/services", label: "Services", icon: Wrench },
      { href: "/provider/analytics", label: "Analytics", icon: ChartNoAxesCombined },
    ],
  },
  admin: {
    primary: [
      { href: "/admin", label: "Overview", icon: LayoutDashboard, exact: true },
      { href: "/admin/users", label: "Users", icon: Users },
      { href: "/admin/verifications", label: "Verifications", icon: BadgeCheck },
      { href: "/admin/services", label: "Services", icon: Briefcase },
      { href: "/admin/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/admin/payments", label: "Payments", icon: CreditCard },
      { href: "/admin/disputes", label: "Disputes", icon: Scale },
      { href: "/admin/tickets", label: "Tickets", icon: MessageSquareText },
      { href: "/admin/reviews", label: "Reviews", icon: Star },
      { href: "/admin/fraud", label: "Fraud flags", icon: ShieldAlert },
    ],
    secondary: [
      { href: "/admin/ai", label: "AI insights", icon: BrainCircuit },
      { href: "/admin/knowledge", label: "Knowledge base", icon: BookOpen },
      { href: "/admin/system", label: "System", icon: ServerCog },
      { href: "/notifications", label: "Notifications", icon: Bell },
      { href: "/settings", label: "Settings", icon: Settings },
    ],
    mobile: [
      { href: "/admin", label: "Overview", icon: LayoutDashboard, exact: true },
      { href: "/admin/bookings", label: "Bookings", icon: CalendarCheck },
      { href: "/admin/tickets", label: "Tickets", icon: MessageSquareText },
      { href: "/admin/fraud", label: "Fraud", icon: FileWarning },
    ],
  },
};

function isActive(pathname: string, item: NavItem) {
  if (item.exact) return pathname === item.href;
  return pathname === item.href || pathname.startsWith(`${item.href}/`);
}

function NavList({ items, pathname, onNavigate }: { items: NavItem[]; pathname: string; onNavigate?: () => void }) {
  return (
    <ul className="space-y-0.5">
      {items.map((item) => {
        const active = isActive(pathname, item);
        const Icon = item.icon;
        return (
          <li key={item.href}>
            <Link
              href={item.href}
              onClick={onNavigate}
              aria-current={active ? "page" : undefined}
              className={cn(
                "group relative flex items-center gap-3 rounded-xl px-3 py-2 text-[14px] transition-colors",
                active ? "bg-ink text-paper" : "text-ink/75 hover:bg-paper-2 hover:text-ink",
              )}
            >
              <Icon size={17} strokeWidth={1.7} aria-hidden className={active ? "text-tangerine" : ""} />
              {item.label}
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

/** Client-side gate: session via GET /auth/me + role check (the proxy did a coarse check first). */
function useGate(pathname: string) {
  const { user, status } = useSession();
  const router = useRouter();
  const roles = requiredRoles(pathname);
  const allowed = !roles || (user ? roles.includes(user.role) : false);

  useEffect(() => {
    if (status === "anonymous") {
      router.replace(`/login?next=${encodeURIComponent(pathname)}`);
    }
  }, [status, router, pathname]);

  return { user, status, allowed };
}

export function AppShell({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const { user, status, allowed } = useGate(pathname);
  const [drawer, setDrawer] = useState(false);

  if (status === "loading" || status === "anonymous" || !user) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-paper">
        <div className="flex flex-col items-center gap-3 text-sm text-muted">
          <OrbitLoader size={28} label="Checking your session" />
          {status === "error" ? "We couldn’t reach the API. Retrying…" : "Checking your session…"}
        </div>
      </div>
    );
  }

  const nav = NAV[user.role];

  if (!allowed) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-paper px-6">
        <div className="max-w-md text-center">
          <LogoMark size={44} className="mx-auto" />
          <h1 className="mt-5 font-display text-4xl">This area isn’t part of your account</h1>
          <p className="mt-2 text-muted">
            You’re signed in as a {ROLE_LABEL[user.role].toLowerCase()}. This page is for {requiredRoles(pathname)?.map((r) => ROLE_LABEL[r].toLowerCase()).join(" or ")} accounts.
          </p>
          <ButtonLink href={homeFor(user.role)} className="mt-6">
            Go to my {user.role === "customer" ? "dashboard" : user.role === "provider" ? "workspace" : "console"}
          </ButtonLink>
        </div>
      </div>
    );
  }

  const areaLabel = user.role === "customer" ? "My ServiceSphere" : user.role === "provider" ? "Provider workspace" : "Admin console";

  return (
    <div className="min-h-dvh bg-paper lg:grid lg:grid-cols-[248px_1fr]">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-50 focus:rounded-full focus:bg-tangerine focus:px-4 focus:py-2 focus:text-ink">
        Skip to content
      </a>
      {/* Desktop sidebar */}
      <aside className="sticky top-0 hidden h-dvh flex-col border-r border-line bg-paper-3/60 lg:flex">
        <div className="px-5 pb-4 pt-5">
          <Link href="/" className="inline-flex items-center gap-2 rounded-md" aria-label="ServiceSphere home">
            <LogoMark size={26} />
            <Wordmark className="text-[1.35rem]" />
          </Link>
          <p className="eyebrow mt-3">{areaLabel}</p>
        </div>
        <nav aria-label={areaLabel} className="flex-1 overflow-y-auto px-3 pb-6">
          <NavList items={nav.primary} pathname={pathname} />
          <div className="mx-3 my-4 h-px bg-line" />
          <NavList items={nav.secondary} pathname={pathname} />
        </nav>
        <div className="border-t border-line px-5 py-3 font-mono text-[10.5px] uppercase tracking-wider text-muted-2">ServiceSphere · BDT · Asia/Dhaka</div>
      </aside>

      <div className="flex min-w-0 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-3 border-b border-line bg-paper/90 px-4 backdrop-blur-md sm:px-6">
          <div className="flex items-center gap-2 lg:hidden">
            <button type="button" onClick={() => setDrawer(true)} aria-label="Open navigation" className="-ml-2 inline-flex h-10 w-10 items-center justify-center rounded-full hover:bg-paper-2">
              <Menu size={20} />
            </button>
            <Link href="/" aria-label="ServiceSphere home" className="inline-flex items-center gap-1.5">
              <LogoMark size={24} />
              <Wordmark className="text-[1.2rem]" />
            </Link>
          </div>
          <p className="hidden font-mono text-[11px] uppercase tracking-[0.14em] text-muted lg:block">{areaLabel}</p>
          <div className="flex items-center gap-1">
            <NotificationBell />
            <UserMenu user={user} />
          </div>
        </header>
        <main id="main" className="mx-auto w-full max-w-[1200px] flex-1 px-4 pb-28 pt-6 sm:px-6 lg:pb-12 lg:pt-8">
          {children}
        </main>
      </div>

      {/* Mobile bottom nav */}
      <nav aria-label="Quick navigation" className="fixed inset-x-0 bottom-0 z-30 border-t border-line bg-paper/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-md lg:hidden">
        <ul className="grid grid-cols-5">
          {nav.mobile.map((item) => {
            const active = isActive(pathname, item);
            const Icon = item.icon;
            return (
              <li key={item.href}>
                <Link
                  href={item.href}
                  aria-current={active ? "page" : undefined}
                  className={cn("flex flex-col items-center gap-0.5 py-2.5 text-[11px]", active ? "text-ink" : "text-muted")}
                >
                  <Icon size={19} strokeWidth={1.7} className={active ? "text-jade" : ""} aria-hidden />
                  {item.label}
                </Link>
              </li>
            );
          })}
          <li>
            <button type="button" onClick={() => setDrawer(true)} className="flex w-full flex-col items-center gap-0.5 py-2.5 text-[11px] text-muted">
              <Menu size={19} strokeWidth={1.7} aria-hidden />
              More
            </button>
          </li>
        </ul>
      </nav>

      <Dialog open={drawer} onClose={() => setDrawer(false)} title={areaLabel} side="left">
        <NavList items={nav.primary} pathname={pathname} onNavigate={() => setDrawer(false)} />
        <div className="mx-3 my-4 h-px bg-line" />
        <NavList items={nav.secondary} pathname={pathname} onNavigate={() => setDrawer(false)} />
      </Dialog>
    </div>
  );
}
