"use client";

import { AnimatePresence, motion } from "motion/react";
import { ChevronDown, LayoutDashboard, LogOut, Settings } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import type { AuthUser } from "@/lib/api/types";
import { homeFor, ROLE_LABEL } from "@/lib/auth/access";
import { useSignOut } from "@/lib/auth/session";
import { Avatar } from "@/components/ui/Misc";
import { cn } from "@/lib/cn";

export function UserMenu({ user, tone = "ink" }: { user: AuthUser; tone?: "ink" | "paper" }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const signOut = useSignOut();
  const router = useRouter();

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => ref.current && !ref.current.contains(e.target as Node) && setOpen(false);
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className={cn("inline-flex items-center gap-2 rounded-full py-1 pl-1 pr-2 transition-colors", tone === "paper" ? "text-paper hover:bg-paper/10" : "hover:bg-paper-2")}
      >
        <Avatar name={user.full_name} src={user.avatar_url} size={32} />
        {/* Name from content (no aria-label) so it always contains the visible first name;
            below `md` only the avatar shows, so the name is read from the sr-only text. */}
        <span className="sr-only">Account menu, </span>
        <span className="sr-only md:hidden">{user.full_name}</span>
        <span className="hidden max-w-[120px] truncate text-sm font-medium md:inline">{user.full_name.split(" ")[0]}</span>
        <ChevronDown size={14} aria-hidden />
      </button>
      <AnimatePresence>
        {open && (
          <motion.div
            role="menu"
            initial={{ opacity: 0, y: -6 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4, transition: { duration: 0.12 } }}
            className="absolute right-0 z-50 mt-2 w-60 overflow-hidden rounded-2xl border border-line bg-paper text-ink shadow-[var(--shadow-float)]"
          >
            <div className="border-b border-line px-4 py-3">
              <p className="truncate text-sm font-medium">{user.full_name}</p>
              <p className="truncate text-xs text-muted">{user.email}</p>
              <p className="eyebrow mt-1.5">{ROLE_LABEL[user.role]}</p>
            </div>
            <Link role="menuitem" href={homeFor(user.role)} onClick={() => setOpen(false)} className="flex items-center gap-2.5 px-4 py-2.5 text-sm hover:bg-paper-2">
              <LayoutDashboard size={16} aria-hidden /> {user.role === "customer" ? "Dashboard" : user.role === "provider" ? "Workspace" : "Admin console"}
            </Link>
            <Link role="menuitem" href="/settings" onClick={() => setOpen(false)} className="flex items-center gap-2.5 px-4 py-2.5 text-sm hover:bg-paper-2">
              <Settings size={16} aria-hidden /> Settings
            </Link>
            <button
              role="menuitem"
              type="button"
              onClick={async () => {
                setOpen(false);
                await signOut();
                router.push("/");
              }}
              className="flex w-full items-center gap-2.5 border-t border-line px-4 py-2.5 text-left text-sm hover:bg-paper-2"
            >
              <LogOut size={16} aria-hidden /> Sign out
            </button>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}
