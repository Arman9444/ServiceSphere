"use client";

import { Menu } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState } from "react";
import { homeFor } from "@/lib/auth/access";
import { useSession } from "@/lib/auth/session";
import { Logo } from "@/components/brand/Logo";
import { ButtonLink } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { NotificationBell } from "./NotificationBell";
import { UserMenu } from "./UserMenu";
import { cn } from "@/lib/cn";

const LINKS = [
  { href: "/services", label: "Find services" },
  { href: "/compare", label: "Compare" },
  { href: "/help", label: "Help" },
  { href: "/register?role=provider", label: "For providers" },
];

export function SiteHeader({ tone = "paper" }: { tone?: "paper" | "ink" }) {
  const { user, status } = useSession();
  const pathname = usePathname();
  const [open, setOpen] = useState(false);
  const dark = tone === "ink";

  return (
    <header className={cn("sticky top-0 z-40 border-b backdrop-blur-md", dark ? "border-paper/10 bg-ink/90 text-paper" : "border-line/80 bg-paper/85")}>
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:z-50 focus:rounded-full focus:bg-tangerine focus:px-4 focus:py-2 focus:text-ink">
        Skip to content
      </a>
      <div className="mx-auto flex h-16 max-w-[1240px] items-center justify-between gap-4 px-4 sm:px-6">
        <Logo tone={dark ? "paper" : "ink"} />
        <nav aria-label="Main" className="hidden items-center gap-1 md:flex">
          {LINKS.map((l) => {
            const active = pathname === l.href.split("?")[0];
            return (
              <Link
                key={l.href}
                href={l.href}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "rounded-full px-3.5 py-2 text-sm transition-colors",
                  dark ? "text-paper/80 hover:text-paper" : "text-ink/75 hover:bg-paper-2 hover:text-ink",
                  active && (dark ? "text-paper" : "bg-paper-2 text-ink"),
                )}
              >
                {l.label}
              </Link>
            );
          })}
        </nav>
        <div className="flex items-center gap-1.5">
          {status === "authenticated" && user ? (
            <>
              <NotificationBell tone={dark ? "paper" : "ink"} />
              <UserMenu user={user} tone={dark ? "paper" : "ink"} />
              <ButtonLink href={homeFor(user.role)} size="sm" variant={dark ? "signal" : "ink"} className="hidden sm:inline-flex">
                {user.role === "customer" ? "Dashboard" : user.role === "provider" ? "Workspace" : "Console"}
              </ButtonLink>
            </>
          ) : status === "loading" ? (
            <span className="h-8 w-24 rounded-full skeleton" aria-hidden />
          ) : (
            <>
              <Link href="/login" className={cn("hidden rounded-full px-3.5 py-2 text-sm font-medium sm:inline-flex", dark ? "text-paper hover:bg-paper/10" : "hover:bg-paper-2")}>
                Sign in
              </Link>
              <ButtonLink href="/register" size="sm" variant={dark ? "signal" : "ink"}>
                Get started
              </ButtonLink>
            </>
          )}
          <button
            type="button"
            onClick={() => setOpen(true)}
            aria-label="Open menu"
            className={cn("inline-flex h-10 w-10 items-center justify-center rounded-full md:hidden", dark ? "hover:bg-paper/10" : "hover:bg-paper-2")}
          >
            <Menu size={20} />
          </button>
        </div>
      </div>
      <Dialog open={open} onClose={() => setOpen(false)} title="Menu" side="right">
        <nav aria-label="Mobile" className="flex flex-col">
          {LINKS.map((l) => (
            <Link key={l.href} href={l.href} onClick={() => setOpen(false)} className="border-b border-line py-3.5 font-display text-2xl">
              {l.label}
            </Link>
          ))}
          {!user && (
            <Link href="/login" onClick={() => setOpen(false)} className="border-b border-line py-3.5 font-display text-2xl">
              Sign in
            </Link>
          )}
          {user && (
            <Link href={homeFor(user.role)} onClick={() => setOpen(false)} className="border-b border-line py-3.5 font-display text-2xl">
              {user.role === "customer" ? "Dashboard" : user.role === "provider" ? "Workspace" : "Admin console"}
            </Link>
          )}
        </nav>
      </Dialog>
    </header>
  );
}
