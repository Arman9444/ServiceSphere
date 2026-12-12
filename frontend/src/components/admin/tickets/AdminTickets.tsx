"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Copy } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { api } from "@/lib/api/client";
import type { Ticket } from "@/lib/api/types";
import { PageHeader } from "@/components/ui/Card";
import { Pagination } from "@/components/ui/Misc";
import { EmptyState, QueryState } from "@/components/ui/States";
import { StateBadge } from "@/components/booking/Status";
import { EngineBadge } from "@/components/ai/AI";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, FilterBar, FilterSelect, SearchBox, TzNote, useDebounced } from "@/components/admin/kit";
import { CATEGORIES, DEPARTMENTS, pretty, TICKET_STATUSES, URGENCIES, UrgencyBadge } from "./shared";

const PAGE_SIZE = 20;

export function AdminTickets() {
  const router = useRouter();
  const [status, setStatus] = useState("open");
  const [urgency, setUrgency] = useState("");
  const [category, setCategory] = useState("");
  const [department, setDepartment] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const query = useDebounced(q.trim());

  const list = useQuery({
    queryKey: ["admin", "tickets", { status, urgency, category, department, query, page }],
    queryFn: () => api.get<Ticket[]>("/admin/tickets", { status, urgency, category, department, q: query, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const set = (fn: (v: string) => void) => (v: string) => {
    fn(v);
    setPage(1);
  };

  return (
    <div>
      <PageHeader
        eyebrow="Admin · Support"
        title="Support tickets"
        description="Tickets arrive triaged (category, urgency, department) and linked to likely duplicates. Triage is a suggestion — change it freely."
        actions={<TzNote />}
      />
      <FilterBar>
        <SearchBox value={q} onChange={set(setQ)} placeholder="Reference, subject or requester" label="Search tickets" />
        <FilterSelect label="Status" value={status} onChange={set(setStatus)} options={[{ value: "", label: "Any status" }, ...TICKET_STATUSES.map((s) => ({ value: s, label: pretty(s) }))]} />
        <FilterSelect label="Urgency" value={urgency} onChange={set(setUrgency)} options={[{ value: "", label: "Any urgency" }, ...URGENCIES.map((s) => ({ value: s, label: pretty(s) }))]} />
        <FilterSelect label="Category" value={category} onChange={set(setCategory)} options={[{ value: "", label: "Any category" }, ...CATEGORIES.map((s) => ({ value: s, label: pretty(s) }))]} />
        <FilterSelect label="Department" value={department} onChange={set(setDepartment)} options={[{ value: "", label: "Any department" }, ...DEPARTMENTS.map((s) => ({ value: s, label: pretty(s) }))]} />
      </FilterBar>
      <QueryState query={list} feature="Support ticket triage" endpoint="GET /api/v1/admin/tickets">
        {(res) => (
          <>
            <DataTable
              caption="Support tickets"
              rows={res.data}
              rowKey={(t) => t.id}
              onRowClick={(t) => router.push(`/admin/tickets/${t.id}`)}
              rowLabel={(t) => `Open ticket ${t.reference}`}
              rowClassName={(t) => (t.urgency === "critical" ? "bg-brick-soft/30" : undefined)}
              empty={<EmptyState title="Inbox zero" description="No tickets match these filters." />}
              columns={[
                { key: "ref", header: "Ref", mono: true, cell: (t) => t.reference },
                {
                  key: "subject",
                  header: "Subject",
                  cell: (t) => (
                    <span className="block min-w-[220px]">
                      <span className="flex items-center gap-1.5 font-medium">
                        {t.subject}
                        {t.duplicate_of && (
                          <span title="Possible duplicate" className="text-ochre-ink">
                            <Copy size={12} aria-label="Possible duplicate" />
                          </span>
                        )}
                      </span>
                      <span className="block text-xs text-muted">{t.requester_name}</span>
                      {t.ai_summary && (
                        <span className="mt-1 flex items-start gap-1.5 text-xs text-ink/70">
                          <EngineBadge engine={t.ai_engine} className="shrink-0" />
                          <span className="line-clamp-1">{t.ai_summary}</span>
                        </span>
                      )}
                    </span>
                  ),
                },
                { key: "urgency", header: "Urgency", cell: (t) => <UrgencyBadge urgency={t.urgency} /> },
                {
                  key: "cat",
                  header: "Category · dept",
                  hideOnMobile: true,
                  cell: (t) => (
                    <span className="text-xs">
                      {pretty(t.category)}
                      <span className="block text-muted">{pretty(t.department)}</span>
                    </span>
                  ),
                },
                { key: "status", header: "Status", cell: (t) => <StateBadge value={t.status} /> },
                { key: "last", header: "Last message", hideOnMobile: true, cell: (t) => <AdminTime iso={t.last_message_at ?? t.created_at} relative /> },
              ]}
            />
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total} onPage={setPage} />
          </>
        )}
      </QueryState>
    </div>
  );
}
