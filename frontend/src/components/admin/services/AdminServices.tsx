"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BadgeCheck, Pencil, Plus, Trash2 } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Category, Listing } from "@/lib/api/types";
import { formatDuration, formatNumber, formatPrice, LOCATION_LABELS } from "@/lib/format";
import { PageHeader } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Textarea } from "@/components/ui/Field";
import { Pagination, Segmented, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState, QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { StateBadge } from "@/components/booking/Status";
import { CategoryIcon } from "@/lib/categories";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, ConfirmDialog, FilterBar, FilterSelect, SearchBox, useDebounced } from "@/components/admin/kit";
import { CategoryForm } from "./CategoryForm";

const PAGE_SIZE = 20;

export function AdminServices() {
  const [tab, setTab] = useState<"listings" | "categories">("listings");
  return (
    <div>
      <PageHeader eyebrow="Admin · Catalog" title="Services & categories" description="Moderate provider listings and maintain the category tree that search relies on." />
      <Tabs
        label="Catalog sections"
        value={tab}
        onChange={setTab}
        tabs={[
          { value: "listings", label: "Listings" },
          { value: "categories", label: "Categories" },
        ]}
        className="mb-5"
      />
      {tab === "listings" ? <Listings /> : <Categories />}
    </div>
  );
}

function Listings() {
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [page, setPage] = useState(1);
  const [target, setTarget] = useState<Listing | null>(null);
  const query = useDebounced(q.trim());

  const list = useQuery({
    queryKey: ["admin", "services", { query, status, page }],
    queryFn: () => api.get<Listing[]>("/admin/services", { q: query, status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  return (
    <>
      <FilterBar>
        <SearchBox
          value={q}
          onChange={(v) => {
            setQ(v);
            setPage(1);
          }}
          placeholder="Title or provider"
          label="Search services"
        />
        <FilterSelect
          label="Status"
          value={status}
          onChange={(v) => {
            setStatus(v);
            setPage(1);
          }}
          options={[
            { value: "", label: "Any status" },
            { value: "active", label: "Active" },
            { value: "draft", label: "Draft" },
            { value: "paused", label: "Paused" },
            { value: "suspended", label: "Suspended" },
          ]}
        />
      </FilterBar>
      {list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : (
        <>
          <DataTable
            caption="Service listings"
            loading={list.isPending}
            rows={list.data?.data}
            rowKey={(s) => s.id}
            empty={<EmptyState title="No listings match" description="Adjust the search or status filter." />}
            columns={[
              {
                key: "title",
                header: "Service",
                cell: (s) => (
                  <span className="block min-w-[200px]">
                    <Link href={`/services/${s.slug}`} className="font-medium hover:text-jade hover:underline" target="_blank" rel="noopener noreferrer">
                      {s.title}
                    </Link>
                    <span className="flex items-center gap-1 text-xs text-muted">
                      {s.provider_name}
                      {s.provider_verified && <BadgeCheck size={12} className="text-jade" aria-label="Verified provider" />}
                    </span>
                  </span>
                ),
              },
              { key: "category", header: "Category", cell: (s) => <span className="text-sm">{s.category_name}</span> },
              { key: "price", header: "Price", align: "right", mono: true, cell: (s) => formatPrice(s.price_cents, s.price_type, s.currency) },
              { key: "dur", header: "Duration", hideOnMobile: true, cell: (s) => <span className="text-xs text-muted">{formatDuration(s.duration_minutes)}</span> },
              { key: "loc", header: "Where", hideOnMobile: true, cell: (s) => <span className="text-xs text-muted">{LOCATION_LABELS[s.location_type] ?? s.location_type}</span> },
              {
                key: "status",
                header: "Status",
                cell: (s) => (
                  <span className="flex flex-col items-start gap-1">
                    <StateBadge value={s.status} />
                    {s.moderation_note && <span className="max-w-[220px] text-xs text-brick">“{s.moderation_note}”</span>}
                  </span>
                ),
              },
              { key: "bookings", header: "Bookings", align: "right", mono: true, hideOnMobile: true, cell: (s) => formatNumber(s.booking_count) },
              { key: "updated", header: "Updated", hideOnMobile: true, cell: (s) => <AdminTime iso={s.updated_at} relative /> },
              {
                key: "act",
                header: <span className="sr-only">Actions</span>,
                align: "right",
                cell: (s) => (
                  <Button size="sm" variant="outline" onClick={() => setTarget(s)}>
                    Moderate
                  </Button>
                ),
              },
            ]}
          />
          <Pagination page={page} pageSize={PAGE_SIZE} total={list.data?.meta?.total} onPage={setPage} />
        </>
      )}
      <ModerateDialog listing={target} onClose={() => setTarget(null)} />
    </>
  );
}

type ModStatus = "active" | "paused" | "suspended";

function ModerateDialog({ listing, onClose }: { listing: Listing | null; onClose: () => void }) {
  return (
    <Dialog open={Boolean(listing)} onClose={onClose} title="Moderate listing" description={listing ? `${listing.title} · ${listing.provider_name}` : undefined}>
      {listing && <ModerateBody listing={listing} onClose={onClose} />}
    </Dialog>
  );
}

function ModerateBody({ listing, onClose }: { listing: Listing; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [status, setStatus] = useState<ModStatus>(listing.status === "suspended" ? "active" : "suspended");
  const [note, setNote] = useState(listing.moderation_note ?? "");
  const [error, setError] = useState<string | null>(null);
  const needsNote = status === "suspended";

  const mutation = useMutation({
    mutationFn: () => api.patch(`/admin/services/${listing.id}/moderation`, { status, note: note.trim() }),
    onSuccess: () => {
      toast.success("Listing updated", `${listing.title} → ${status}`);
      qc.invalidateQueries({ queryKey: ["admin", "services"] });
      onClose();
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        mutation.mutate();
      }}
    >
      <div className="flex items-center gap-2 text-sm">
        Current status <StateBadge value={listing.status} />
      </div>
      <div>
        <p className="mb-2 text-[13px] font-medium">New status</p>
        <Segmented
          label="New status"
          value={status}
          onChange={setStatus}
          options={[
            { value: "active", label: "Active" },
            { value: "paused", label: "Paused" },
            { value: "suspended", label: "Suspended" },
          ]}
        />
        <p className="mt-2 text-xs text-muted">
          {status === "suspended"
            ? "Suspended listings disappear from search and cannot be booked. Only an admin can lift a suspension; the provider is notified with your note."
            : status === "paused"
              ? "Paused listings are hidden from search; the provider can resume them."
              : "Active listings are visible and bookable (if the provider is verified)."}
        </p>
      </div>
      <Field label="Moderation note" required={needsNote} hint={needsNote ? "At least 5 characters. Shown to the provider and stored in the audit log." : "Optional."}>
        {(p) => <Textarea {...p} rows={3} maxLength={1000} value={note} onChange={(e) => setNote(e.target.value)} />}
      </Field>
      <FormError message={error} />
      <div className="flex justify-end gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" variant={status === "suspended" ? "danger" : "primary"} loading={mutation.isPending} disabled={needsNote && note.trim().length < 5}>
          Apply
        </Button>
      </div>
    </form>
  );
}

function Categories() {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<Category | "new" | null>(null);
  const [deleting, setDeleting] = useState<Category | null>(null);
  const [error, setError] = useState<string | null>(null);

  const cats = useQuery({
    queryKey: ["admin", "categories"],
    // Admin list includes inactive categories; service_count counts every listing, not only public ones.
    queryFn: async () => (await api.get<Category[]>("/admin/categories")).data ?? [],
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/admin/categories/${id}`),
    onSuccess: () => {
      toast.success("Category deleted", deleting?.name);
      setDeleting(null);
      qc.invalidateQueries({ queryKey: ["admin", "categories"] });
      qc.invalidateQueries({ queryKey: ["categories"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-xl text-sm text-muted">Keywords feed keyword and semantic search (“AC not cooling” → AC Repair). Inactive categories stay listed here but are hidden from customers and providers.</p>
        <Button icon={<Plus size={15} />} onClick={() => setEditing("new")}>
          New category
        </Button>
      </div>
      <QueryState query={cats} feature="Categories" loading={<SkeletonRows rows={5} />}>
        {(list) => (
          <DataTable
            caption="Categories"
            rows={list}
            rowKey={(c) => c.id}
            empty={<EmptyState title="No categories yet" />}
            columns={[
              {
                key: "name",
                header: "Category",
                cell: (c) => (
                  <span className="flex items-center gap-2.5">
                    <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-ink text-paper">
                      <CategoryIcon name={c.icon} size={15} />
                    </span>
                    <span>
                      <span className="block font-medium">{c.name}</span>
                      <span lang="bn" className="font-bangla block text-xs text-muted">
                        {c.name_bn || "—"}
                      </span>
                    </span>
                  </span>
                ),
              },
              { key: "slug", header: "Slug", mono: true, cell: (c) => c.slug },
              {
                key: "kw",
                header: "Keywords",
                hideOnMobile: true,
                cell: (c) => (
                  <span className="font-bangla line-clamp-2 max-w-[280px] text-xs text-muted">{c.keywords.join(", ") || "—"}</span>
                ),
              },
              { key: "count", header: "Services", align: "right", mono: true, cell: (c) => formatNumber(c.service_count) },
              { key: "order", header: "Order", align: "right", mono: true, hideOnMobile: true, cell: (c) => c.sort_order },
              { key: "active", header: "Status", cell: (c) => <Badge tone={c.is_active ? "jade" : "neutral"}>{c.is_active ? "Active" : "Inactive"}</Badge> },
              {
                key: "act",
                header: <span className="sr-only">Actions</span>,
                align: "right",
                cell: (c) => (
                  <span className="inline-flex gap-1">
                    <Button size="sm" variant="ghost" icon={<Pencil size={14} />} onClick={() => setEditing(c)} aria-label={`Edit ${c.name}`}>
                      Edit
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      icon={<Trash2 size={14} />}
                      onClick={() => {
                        setError(null);
                        setDeleting(c);
                      }}
                      aria-label={`Delete ${c.name}`}
                    >
                      Delete
                    </Button>
                  </span>
                ),
              },
            ]}
          />
        )}
      </QueryState>
      <Dialog open={editing !== null} onClose={() => setEditing(null)} title={editing === "new" ? "New category" : `Edit ${editing?.name ?? ""}`} size="lg">
        {editing !== null && <CategoryForm category={editing === "new" ? null : editing} categories={cats.data ?? []} onDone={() => setEditing(null)} />}
      </Dialog>
      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={`Delete “${deleting?.name}”?`}
        confirmLabel="Delete category"
        variant="danger"
        noteLabel={null}
        pending={remove.isPending}
        error={error}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      >
        <p className="text-sm text-ink/85">
          {deleting?.service_count
            ? `${deleting.service_count} service listing(s) use this category. The API will refuse the deletion while listings still reference it — move them, or mark the category inactive instead.`
            : "No service listings use this category. This cannot be undone."}
        </p>
      </ConfirmDialog>
    </>
  );
}
