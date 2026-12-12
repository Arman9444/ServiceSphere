"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, CheckCheck } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import type { AppNotification } from "@/lib/api/types";
import { formatDateTime, formatRelative } from "@/lib/format";
import { Button } from "@/components/ui/Button";
import { PageHeader } from "@/components/ui/Card";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState, SkeletonRows } from "@/components/ui/States";
import { cn } from "@/lib/cn";

const PAGE_SIZE = 20;

function typeLabel(type: string): string {
  const [area, event] = type.split(".");
  return event ? `${area} · ${event.replace(/_/g, " ")}` : type;
}

export function NotificationsView() {
  const qc = useQueryClient();
  const [tab, setTab] = useState<"all" | "unread">("all");
  const [page, setPage] = useState(1);

  const q = useQuery({
    queryKey: ["notifications", "page", tab, page],
    queryFn: () => api.get<AppNotification[]>("/me/notifications", { unread: tab === "unread" ? true : undefined, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });
  const unread = Number(q.data?.meta?.unread ?? 0);
  const items = q.data?.data ?? [];

  const markRead = useMutation({
    mutationFn: (id: string) => api.post(`/me/notifications/${id}/read`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["notifications"] }),
  });
  const markAll = useMutation({
    mutationFn: () => api.post("/me/notifications/read-all"),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["notifications"] }),
  });

  return (
    <div>
      <PageHeader
        eyebrow="Inbox"
        title="Notifications"
        description="Booking updates, payments and messages. New ones arrive live."
        actions={
          <Button variant="outline" size="sm" icon={<CheckCheck size={15} />} disabled={!unread} loading={markAll.isPending} onClick={() => markAll.mutate()}>
            Mark all read
          </Button>
        }
      />
      <Tabs
        label="Filter notifications"
        value={tab}
        onChange={(v) => {
          setTab(v);
          setPage(1);
        }}
        tabs={[
          { value: "all", label: "All", count: tab === "all" ? Number(q.data?.meta?.total ?? 0) || undefined : undefined },
          { value: "unread", label: "Unread", count: unread },
        ]}
        className="mb-4"
      />
      {q.isPending ? (
        <SkeletonRows rows={6} />
      ) : q.isError ? (
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      ) : !items.length ? (
        <EmptyState title={tab === "unread" ? "No unread notifications" : "No notifications yet"} description="We’ll let you know when something changes on a booking." />
      ) : (
        <>
          <ul className="divide-y divide-line rounded-[var(--radius-card)] border border-line bg-paper-3/60" aria-live="polite">
            {items.map((n) => {
              const link = typeof n.data?.link === "string" ? n.data.link : null;
              return (
                <li key={n.id} className={cn("flex gap-4 px-4 py-4 sm:px-5", !n.read_at && "bg-tangerine-soft/20")}>
                  <span className={cn("mt-2 h-2 w-2 shrink-0 rounded-full", n.read_at ? "bg-line-strong" : "bg-tangerine")} aria-label={n.read_at ? "Read" : "Unread"} />
                  <div className="min-w-0 flex-1">
                    <p className="eyebrow">{typeLabel(n.type)}</p>
                    <p className="mt-0.5 font-medium">{n.title}</p>
                    <p className="mt-0.5 text-sm text-ink/75">{n.body}</p>
                    <p className="mt-1.5 font-mono text-[11px] text-muted" title={formatDateTime(n.created_at)}>
                      {formatRelative(n.created_at)}
                    </p>
                  </div>
                  <div className="flex shrink-0 flex-col items-end gap-2">
                    {link && (
                      <Link
                        href={link}
                        onClick={() => !n.read_at && markRead.mutate(n.id)}
                        className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline"
                      >
                        Open <ArrowUpRight size={14} aria-hidden />
                      </Link>
                    )}
                    {!n.read_at && (
                      <button type="button" onClick={() => markRead.mutate(n.id)} className="text-xs text-muted underline-offset-4 hover:text-ink hover:underline">
                        Mark read
                      </button>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
          <Pagination page={page} pageSize={PAGE_SIZE} total={Number(q.data?.meta?.total ?? 0)} onPage={setPage} />
        </>
      )}
    </div>
  );
}
