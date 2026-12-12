"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { Bell } from "lucide-react";
import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api/client";
import type { AppNotification } from "@/lib/api/types";
import { formatRelative } from "@/lib/format";
import { useNotificationStream } from "@/lib/notifications";
import { useToast } from "@/components/ui/Toast";
import { cn } from "@/lib/cn";

/** Live bell: unread count + latest items; listens to the SSE stream. */
export function NotificationBell({ tone = "ink" }: { tone?: "ink" | "paper" }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  const list = useQuery({
    queryKey: ["notifications", "bell"],
    queryFn: () => api.get<AppNotification[]>("/me/notifications", { page_size: 6 }),
    refetchInterval: 120_000,
  });
  const unread = Number(list.data?.meta?.unread ?? 0);

  const onItem = useCallback((n: AppNotification) => toast.info(n.title, n.body), [toast]);
  useNotificationStream(true, onItem);

  const markRead = useMutation({
    mutationFn: (id: string) => api.post(`/me/notifications/${id}/read`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["notifications"] }),
  });
  const markAll = useMutation({
    mutationFn: () => api.post(`/me/notifications/read-all`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["notifications"] }),
  });

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div ref={wrapRef} className="relative">
      <button
        type="button"
        // The name repeats the visible badge text ("9+") so speech-input users can say what they see.
        aria-label={unread ? `Notifications, ${unread > 9 ? "9+" : unread} unread` : "Notifications"}
        aria-expanded={open}
        aria-haspopup="dialog"
        onClick={() => setOpen((v) => !v)}
        className={cn(
          "relative inline-flex h-10 w-10 items-center justify-center rounded-full transition-colors",
          tone === "paper" ? "text-paper hover:bg-paper/10" : "text-ink hover:bg-paper-2",
        )}
      >
        <Bell size={19} strokeWidth={1.7} />
        {unread > 0 && (
          <span className="absolute right-1 top-1 inline-flex min-w-[18px] items-center justify-center rounded-full bg-tangerine px-1 font-mono text-[10px] font-semibold leading-[18px] text-ink">
            {unread > 9 ? "9+" : unread}
          </span>
        )}
      </button>
      <AnimatePresence>
        {open && (
          <motion.div
            role="dialog"
            aria-label="Latest notifications"
            initial={{ opacity: 0, y: -6 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4, transition: { duration: 0.12 } }}
            transition={{ duration: 0.18 }}
            className="absolute right-0 z-50 mt-2 w-[min(92vw,360px)] overflow-hidden rounded-2xl border border-line bg-paper text-ink shadow-[var(--shadow-float)]"
          >
            <div className="flex items-center justify-between border-b border-line px-4 py-3">
              <p className="font-display text-lg">Notifications</p>
              {unread > 0 && (
                <button type="button" onClick={() => markAll.mutate()} className="text-xs font-medium text-jade hover:underline">
                  Mark all read
                </button>
              )}
            </div>
            <ul className="max-h-[360px] overflow-y-auto">
              {list.isPending && <li className="px-4 py-6 text-sm text-muted">Loading…</li>}
              {list.isError && <li className="px-4 py-6 text-sm text-muted">Couldn’t load notifications.</li>}
              {list.data?.data?.length === 0 && <li className="px-4 py-6 text-sm text-muted">You’re all caught up.</li>}
              {list.data?.data?.map((n) => (
                <li key={n.id} className="border-b border-line/70 last:border-0">
                  <Link
                    href={typeof n.data?.link === "string" ? n.data.link : "/notifications"}
                    onClick={() => {
                      if (!n.read_at) markRead.mutate(n.id);
                      setOpen(false);
                    }}
                    className="flex gap-3 px-4 py-3 hover:bg-paper-2/60"
                  >
                    <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", n.read_at ? "bg-transparent" : "bg-tangerine")} aria-hidden />
                    <span className="min-w-0">
                      <span className="block text-sm font-medium">{n.title}</span>
                      <span className="line-clamp-2 block text-[13px] text-muted">{n.body}</span>
                      <span className="mt-0.5 block font-mono text-[10.5px] text-muted-2">{formatRelative(n.created_at)}</span>
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
            <Link href="/notifications" onClick={() => setOpen(false)} className="block border-t border-line px-4 py-2.5 text-center text-sm font-medium hover:bg-paper-2/60">
              View all
            </Link>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}
