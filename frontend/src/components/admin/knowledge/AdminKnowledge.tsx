"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FilePlus2, Lock, Pencil, RefreshCw, SearchCode, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import { PageHeader, Panel, SectionLabel } from "@/components/ui/Card";
import { Badge, type Tone as BadgeTone } from "@/components/ui/Badge";
import { Button, IconButton } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { Pagination } from "@/components/ui/Misc";
import { ErrorState, QueryState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, ConfirmDialog, Meter, TzNote } from "@/components/admin/kit";

/** Served by GET /admin/knowledge/documents (list) — `content` only on GET /{id}. */
type KnowledgeDoc = {
  id: string;
  title: string;
  source: string;
  visibility: Visibility;
  status: "pending" | "indexed" | "failed";
  chunk_count: number;
  error?: string | null;
  builtin: boolean;
  content?: string;
  created_at: string;
  updated_at: string;
};
type Visibility = "public" | "customer" | "provider" | "admin";

type Passage = {
  chunk_id: string;
  document_id: string;
  title: string;
  source: string;
  heading: string;
  content: string;
  visibility: string;
  score: number;
  keyword_match: boolean;
  similarity: number;
};

const VISIBILITY: { value: Visibility; label: string; hint: string }[] = [
  { value: "public", label: "Public", hint: "Anyone, including guests" },
  { value: "customer", label: "Customers", hint: "Signed-in customers (and admins)" },
  { value: "provider", label: "Providers", hint: "Signed-in providers (and admins)" },
  { value: "admin", label: "Admins only", hint: "Internal policy and runbooks" },
];
const VIS_TONE: Record<string, BadgeTone> = { public: "jade", customer: "neutral", provider: "ochre", admin: "ink" };
const STATUS_TONE: Record<string, BadgeTone> = { indexed: "jade", pending: "ochre", failed: "brick" };
const PAGE_SIZE = 50;

export function AdminKnowledge() {
  const qc = useQueryClient();
  const toast = useToast();
  const [page, setPage] = useState(1);
  const [editing, setEditing] = useState<KnowledgeDoc | "new" | null>(null);
  const [deleting, setDeleting] = useState<KnowledgeDoc | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);

  const docs = useQuery({
    queryKey: ["admin", "knowledge", "documents", page],
    queryFn: () => api.get<KnowledgeDoc[]>("/admin/knowledge/documents", { page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const invalidate = () => qc.invalidateQueries({ queryKey: ["admin", "knowledge"] });

  const reindexOne = useMutation({
    mutationFn: (d: KnowledgeDoc) => api.post<KnowledgeDoc>(`/admin/knowledge/documents/${d.id}/reindex`),
    onSuccess: (_r, d) => {
      toast.success("Re-indexed", d.title);
      invalidate();
    },
    onError: (e) => toast.error("Re-index failed", errorMessage(e)),
  });
  const reindexAll = useMutation({
    mutationFn: () => api.post("/admin/knowledge/reindex"),
    onSuccess: () => {
      setConfirmAll(false);
      toast.info("Re-indexing started", "Documents return to “indexed” as each finishes. Refresh in a minute.");
      invalidate();
    },
  });
  const remove = useMutation({
    mutationFn: (d: KnowledgeDoc) => api.del(`/admin/knowledge/documents/${d.id}`),
    onSuccess: () => {
      toast.success("Document deleted");
      setDeleting(null);
      invalidate();
    },
  });

  const total = docs.data?.meta?.total ?? docs.data?.data?.length ?? 0;
  const rows = docs.data?.data ?? [];
  const counts = rows.reduce(
    (acc, d) => {
      acc[d.status] = (acc[d.status] ?? 0) + 1;
      acc.chunks += d.chunk_count ?? 0;
      return acc;
    },
    { chunks: 0 } as Record<string, number>,
  );

  return (
    <div className="space-y-8">
      <PageHeader
        eyebrow="Admin · Assistant knowledge"
        title="Knowledge base"
        description="Documents the help assistant retrieves from. Each is split into chunks and embedded; visibility decides which roles can ever see a chunk. Built-in documents come from the repository and are read-only here."
        actions={
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" icon={<RefreshCw size={15} />} onClick={() => setConfirmAll(true)} disabled={docs.isError}>
              Re-index all
            </Button>
            <Button icon={<FilePlus2 size={15} />} onClick={() => setEditing("new")} disabled={docs.isError}>
              New document
            </Button>
          </div>
        }
      />

      <section>
        <SectionLabel n={1} className="mb-3">
          Documents
        </SectionLabel>
        <QueryState
          query={docs}
          feature="The knowledge-base manager"
          endpoint="GET /api/v1/admin/knowledge/documents"
          loading={<SkeletonRows rows={6} />}
        >
          {() => (
            <div className="space-y-3">
              <p className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted">
                <span>
                  <span className="font-mono text-ink">{total}</span> documents
                </span>
                <span>
                  <span className="font-mono text-ink">{counts.indexed ?? 0}</span> indexed on this page
                </span>
                {counts.pending ? (
                  <span>
                    <span className="font-mono text-ochre-ink">{counts.pending}</span> pending
                  </span>
                ) : null}
                {counts.failed ? (
                  <span>
                    <span className="font-mono text-brick">{counts.failed}</span> failed
                  </span>
                ) : null}
                <span>
                  <span className="font-mono text-ink">{counts.chunks}</span> chunks
                </span>
                <TzNote />
              </p>
              <DataTable
                caption="Knowledge documents"
                rows={rows}
                rowKey={(d) => d.id}
                empty={<p className="p-6 text-sm text-muted">No documents yet. Create one to teach the assistant your policies.</p>}
                columns={[
                  {
                    key: "title",
                    header: "Document",
                    cell: (d) => (
                      <span className="flex min-w-[200px] flex-col gap-0.5">
                        <span className="flex items-center gap-1.5 font-medium">
                          {d.builtin && <Lock size={12} className="shrink-0 text-muted" aria-label="Built-in, read-only" />}
                          {d.title}
                        </span>
                        <span className="truncate font-mono text-[11px] text-muted">{d.source}</span>
                      </span>
                    ),
                  },
                  { key: "vis", header: "Visible to", cell: (d) => <Badge tone={VIS_TONE[d.visibility] ?? "neutral"}>{VISIBILITY.find((v) => v.value === d.visibility)?.label ?? d.visibility}</Badge> },
                  {
                    key: "status",
                    header: "Index",
                    cell: (d) => (
                      <span className="flex flex-col gap-0.5">
                        <span className="flex items-center gap-1.5">
                          <Badge tone={STATUS_TONE[d.status] ?? "neutral"}>{d.status}</Badge>
                          <span className="font-mono text-xs text-muted">{d.chunk_count} chunks</span>
                        </span>
                        {d.error && <span className="max-w-[260px] text-xs text-brick">{d.error}</span>}
                      </span>
                    ),
                  },
                  { key: "updated", header: "Updated", hideOnMobile: true, cell: (d) => <AdminTime iso={d.updated_at} relative /> },
                  {
                    key: "actions",
                    header: <span className="sr-only">Actions</span>,
                    align: "right",
                    cell: (d) => (
                      <span className="inline-flex gap-1">
                        <IconButton
                          label={`Re-index ${d.title}`}
                          onClick={() => reindexOne.mutate(d)}
                          disabled={reindexOne.isPending && reindexOne.variables?.id === d.id}
                        >
                          <RefreshCw size={14} className={reindexOne.isPending && reindexOne.variables?.id === d.id ? "animate-spin motion-reduce:animate-none" : undefined} />
                        </IconButton>
                        <IconButton label={d.builtin ? `View ${d.title}` : `Edit ${d.title}`} onClick={() => setEditing(d)}>
                          <Pencil size={14} />
                        </IconButton>
                        <IconButton
                          label={d.builtin ? `${d.title} is built-in and cannot be deleted` : `Delete ${d.title}`}
                          disabled={d.builtin}
                          onClick={() => setDeleting(d)}
                        >
                          <Trash2 size={14} />
                        </IconButton>
                      </span>
                    ),
                  },
                ]}
              />
              <Pagination page={page} pageSize={PAGE_SIZE} total={total} onPage={setPage} />
            </div>
          )}
        </QueryState>
      </section>

      {!docs.isError && (
        <section>
          <SectionLabel n={2} className="mb-3">
            Retrieval debugger
          </SectionLabel>
          <RetrievalDebugger />
        </section>
      )}

      <Dialog
        open={editing !== null}
        onClose={() => setEditing(null)}
        size="xl"
        title={editing === "new" ? "New knowledge document" : editing?.builtin ? editing.title : `Edit “${editing?.title ?? ""}”`}
        description={
          editing && editing !== "new" && editing.builtin
            ? "Built-in document — managed in the repository (knowledge/docs) and re-synced on start-up. Read-only here."
            : "Saving re-chunks and re-embeds the document. Markdown headings become retrieval sections."
        }
      >
        {editing !== null && <DocumentEditor key={editing === "new" ? "new" : editing.id} doc={editing === "new" ? null : editing} onDone={() => setEditing(null)} />}
      </Dialog>

      <ConfirmDialog
        open={deleting !== null}
        onClose={() => {
          setDeleting(null);
          remove.reset();
        }}
        title="Delete document?"
        description={deleting ? `“${deleting.title}” and its ${deleting.chunk_count} chunks will be removed. The assistant stops citing it immediately.` : undefined}
        confirmLabel="Delete document"
        variant="danger"
        noteLabel={null}
        pending={remove.isPending}
        error={remove.error ? errorMessage(remove.error) : null}
        onConfirm={() => deleting && remove.mutate(deleting)}
      />

      <ConfirmDialog
        open={confirmAll}
        onClose={() => {
          setConfirmAll(false);
          reindexAll.reset();
        }}
        title="Re-index every document?"
        description="All documents are re-chunked and re-embedded in the background. The assistant keeps answering from existing chunks until each document finishes."
        confirmLabel="Start re-index"
        noteLabel={null}
        pending={reindexAll.isPending}
        error={reindexAll.error ? errorMessage(reindexAll.error) : null}
        onConfirm={() => reindexAll.mutate()}
      />
    </div>
  );
}

const schema = z.object({
  title: z.string().trim().min(3, "At least 3 characters").max(200, "At most 200 characters"),
  visibility: z.enum(["public", "customer", "provider", "admin"]),
  content: z.string().trim().min(20, "At least 20 characters").max(200_000, "At most 200,000 characters"),
});
type Values = z.infer<typeof schema>;
const FIELDS = ["title", "visibility", "content"] as const;

function DocumentEditor({ doc, onDone }: { doc: KnowledgeDoc | null; onDone: () => void }) {
  const full = useQuery({
    queryKey: ["admin", "knowledge", "document", doc?.id],
    queryFn: async () => (await api.get<KnowledgeDoc>(`/admin/knowledge/documents/${doc!.id}`)).data,
    enabled: Boolean(doc),
  });
  if (!doc) return <DocumentForm doc={null} onDone={onDone} />;
  if (full.isPending) return <Skeleton className="h-80 w-full" />;
  if (full.isError) return <ErrorState error={full.error} retry={() => full.refetch()} title="Could not load the document" />;
  return <DocumentForm doc={full.data} onDone={onDone} />;
}

function DocumentForm({ doc, onDone }: { doc: KnowledgeDoc | null; onDone: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const readOnly = Boolean(doc?.builtin);
  const {
    register,
    handleSubmit,
    setError,
    formState: { errors },
  } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { title: doc?.title ?? "", visibility: doc?.visibility ?? "public", content: doc?.content ?? "" },
  });

  const save = useMutation({
    mutationFn: (v: Values) => (doc ? api.put<KnowledgeDoc>(`/admin/knowledge/documents/${doc.id}`, v) : api.post<KnowledgeDoc>("/admin/knowledge/documents", v)),
    onSuccess: (r) => {
      const d = r.data;
      toast.success(doc ? "Document updated" : "Document created", d ? `${d.status} · ${d.chunk_count} chunks` : undefined);
      qc.invalidateQueries({ queryKey: ["admin", "knowledge"] });
      onDone();
    },
    onError: (e) => setFormError(applyApiErrors(e, setError, FIELDS)),
  });

  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={handleSubmit((v) => {
        setFormError(null);
        save.mutate(v);
      })}
    >
      <div className="grid gap-4 sm:grid-cols-[1fr_220px]">
        <Field label="Title" required error={errors.title?.message}>
          {(p) => <Input {...p} {...register("title")} readOnly={readOnly} />}
        </Field>
        <Field label="Visible to" required error={errors.visibility?.message}>
          {(p) => (
            <Select {...p} {...register("visibility")} disabled={readOnly}>
              {VISIBILITY.map((v) => (
                <option key={v.value} value={v.value}>
                  {v.label} — {v.hint}
                </option>
              ))}
            </Select>
          )}
        </Field>
      </div>
      {doc && (
        <p className="font-mono text-[11px] text-muted">
          Source {doc.source} · {doc.chunk_count} chunks · updated <AdminTime iso={doc.updated_at} />
        </p>
      )}
      <Field label="Content (Markdown)" required error={errors.content?.message} hint={readOnly ? undefined : "Use ## headings for sections — each section is retrieved and cited on its own."}>
        {(p) => <Textarea {...p} {...register("content")} rows={16} readOnly={readOnly} className="font-mono text-[13px] leading-relaxed" />}
      </Field>
      <FormError message={formError} />
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onDone}>
          {readOnly ? "Close" : "Cancel"}
        </Button>
        {!readOnly && (
          <Button type="submit" loading={save.isPending}>
            {doc ? "Save & re-index" : "Create & index"}
          </Button>
        )}
      </div>
    </form>
  );
}

function RetrievalDebugger() {
  const [query, setQuery] = useState("");
  const [role, setRole] = useState("customer");
  const search = useMutation({
    mutationFn: async (v: { query: string; role: string }) => (await api.post<{ passages: Passage[]; coverage: number }>("/admin/knowledge/search", v)).data,
  });
  const result = search.data;

  return (
    <Panel title="What would the assistant see?" eyebrow="Raw retrieval for a question, as a given role" actions={<SearchCode size={16} className="text-muted" aria-hidden />}>
      <form
        className="flex flex-col gap-3 sm:flex-row sm:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          if (query.trim().length >= 2) search.mutate({ query: query.trim(), role });
        }}
      >
        <Field label="Question" className="flex-1">
          {(p) => <Input {...p} value={query} onChange={(e) => setQuery(e.target.value)} placeholder="e.g. How do refunds work if the provider cancels?" />}
        </Field>
        <Field label="Ask as" className="sm:w-44">
          {(p) => (
            <Select {...p} value={role} onChange={(e) => setRole(e.target.value)}>
              <option value="guest">Guest (public only)</option>
              <option value="customer">Customer</option>
              <option value="provider">Provider</option>
              <option value="admin">Admin</option>
            </Select>
          )}
        </Field>
        <Button type="submit" variant="ink" loading={search.isPending} disabled={query.trim().length < 2}>
          Retrieve
        </Button>
      </form>
      {search.isError && <ErrorState className="mt-4" error={search.error} title="Retrieval failed" />}
      {result && (
        <div className="mt-5 space-y-3">
          <div className="flex flex-wrap items-center gap-3 text-sm">
            <span className="text-muted">Query-term coverage</span>
            <Meter value={result.coverage} tone={result.coverage >= 0.6 ? "jade" : result.coverage >= 0.3 ? "ochre" : "brick"} label="Query-term coverage" />
            <span className="text-xs text-muted">Low coverage means the assistant should say it doesn’t know.</span>
          </div>
          {(result.passages ?? []).length === 0 ? (
            <p className="text-sm text-muted">No passages visible to this role match the question.</p>
          ) : (
            <ol className="space-y-2">
              {(result.passages ?? []).map((p, i) => (
                <li key={p.chunk_id} className="rounded-xl border border-line bg-paper p-3">
                  <div className="flex flex-wrap items-center gap-2 text-xs">
                    <span className="font-mono text-muted">#{i + 1}</span>
                    <span className="font-medium text-ink">{p.title}</span>
                    {p.heading && <span className="text-muted">› {p.heading}</span>}
                    <Badge tone={VIS_TONE[p.visibility] ?? "neutral"}>{p.visibility}</Badge>
                    {p.keyword_match && <Badge tone="outline">keyword match</Badge>}
                    <span className="ml-auto font-mono text-muted">
                      score {p.score.toFixed(3)} · sim {p.similarity.toFixed(3)}
                    </span>
                  </div>
                  <p className="mt-1.5 line-clamp-4 whitespace-pre-line text-sm text-ink/80">{p.content}</p>
                </li>
              ))}
            </ol>
          )}
        </div>
      )}
    </Panel>
  );
}
