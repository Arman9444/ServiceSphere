"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BadgeCheck, ShieldOff, ShieldCheck } from "lucide-react";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { AdminUser, UserProfile } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { ROLE_LABEL } from "@/lib/auth/access";
import { formatNumber } from "@/lib/format";
import { PageHeader, DefinitionList } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Avatar, Pagination } from "@/components/ui/Misc";
import { EmptyState, ErrorState, QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { StateBadge } from "@/components/booking/Status";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, ConfirmDialog, FilterBar, FilterSelect, SearchBox, TzNote, useDebounced } from "@/components/admin/kit";

const PAGE_SIZE = 20;

export function AdminUsers() {
  const [q, setQ] = useState("");
  const [role, setRole] = useState("");
  const [status, setStatus] = useState("");
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<AdminUser | null>(null);
  const query = useDebounced(q.trim());

  const list = useQuery({
    queryKey: ["admin", "users", { query, role, status, page }],
    queryFn: () => api.get<AdminUser[]>("/admin/users", { q: query, role, status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const reset = (fn: () => void) => {
    fn();
    setPage(1);
  };

  return (
    <div>
      <PageHeader eyebrow="Admin · People" title="Users" description="Search accounts, review activity and suspend or reactivate access. Every change is audited." actions={<TzNote />} />
      <FilterBar>
        <SearchBox value={q} onChange={(v) => reset(() => setQ(v))} placeholder="Name or email" label="Search users" />
        <FilterSelect
          label="Role"
          value={role}
          onChange={(v) => reset(() => setRole(v))}
          options={[
            { value: "", label: "All roles" },
            { value: "customer", label: "Customers" },
            { value: "provider", label: "Providers" },
            { value: "admin", label: "Admins" },
          ]}
        />
        <FilterSelect
          label="Status"
          value={status}
          onChange={(v) => reset(() => setStatus(v))}
          options={[
            { value: "", label: "Any status" },
            { value: "active", label: "Active" },
            { value: "suspended", label: "Suspended" },
            { value: "deleted", label: "Deleted" },
          ]}
        />
      </FilterBar>
      {list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : (
        <>
          <DataTable
            caption="Users"
            loading={list.isPending}
            rows={list.data?.data}
            rowKey={(u) => u.id}
            onRowClick={setSelected}
            rowLabel={(u) => `Open ${u.full_name}`}
            empty={<EmptyState title="No users match" description="Try a different name, email or filter." />}
            columns={[
              {
                key: "name",
                header: "User",
                cell: (u) => (
                  <span className="flex items-center gap-2.5">
                    <Avatar name={u.full_name} size={30} />
                    <span className="min-w-0">
                      <span className="flex items-center gap-1 font-medium">
                        {u.full_name}
                        {u.email_verified && <BadgeCheck size={13} className="text-jade" aria-label="Email verified" />}
                      </span>
                      <span className="block truncate text-xs text-muted">{u.email}</span>
                    </span>
                  </span>
                ),
              },
              { key: "role", header: "Role", cell: (u) => <Badge tone={u.role === "admin" ? "ink" : u.role === "provider" ? "jade" : "outline"}>{ROLE_LABEL[u.role] ?? u.role}</Badge> },
              { key: "status", header: "Status", cell: (u) => <StateBadge value={u.status} /> },
              { key: "bookings", header: "Bookings", align: "right", mono: true, cell: (u) => formatNumber(u.booking_count) },
              {
                key: "flags",
                header: "Open flags",
                align: "right",
                cell: (u) => (u.open_flags ? <Badge tone="brick">{u.open_flags}</Badge> : <span className="font-mono text-xs text-muted">0</span>),
              },
              { key: "login", header: "Last sign-in", hideOnMobile: true, cell: (u) => <AdminTime iso={u.last_login_at} relative /> },
              { key: "joined", header: "Joined", hideOnMobile: true, cell: (u) => <AdminTime iso={u.created_at} relative /> },
            ]}
          />
          <Pagination page={page} pageSize={PAGE_SIZE} total={list.data?.meta?.total} onPage={setPage} />
        </>
      )}
      <UserDialog user={selected} onClose={() => setSelected(null)} />
    </div>
  );
}

function UserDialog({ user, onClose }: { user: AdminUser | null; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { user: me } = useSession();
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const detail = useQuery({
    queryKey: ["admin", "user", user?.id],
    queryFn: async () => (await api.get<UserProfile>(`/admin/users/${user!.id}`)).data,
    enabled: Boolean(user),
  });

  const target = detail.data?.status ?? user?.status;
  const nextStatus = target === "suspended" ? "active" : "suspended";

  const mutation = useMutation({
    mutationFn: (reason: string) => api.patch(`/admin/users/${user!.id}/status`, { status: nextStatus, reason }),
    onSuccess: () => {
      toast.success(nextStatus === "suspended" ? "Account suspended" : "Account reactivated", user?.email);
      setConfirm(false);
      qc.invalidateQueries({ queryKey: ["admin", "users"] });
      qc.invalidateQueries({ queryKey: ["admin", "user", user?.id] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  const canChange = user && user.role !== "admin" && user.id !== me?.id && target !== "deleted";

  return (
    <>
      <Dialog
        open={Boolean(user)}
        onClose={onClose}
        title={user?.full_name ?? ""}
        description={user?.email}
        footer={
          canChange ? (
            <Button
              variant={nextStatus === "suspended" ? "danger" : "primary"}
              icon={nextStatus === "suspended" ? <ShieldOff size={15} /> : <ShieldCheck size={15} />}
              onClick={() => {
                setError(null);
                setConfirm(true);
              }}
            >
              {nextStatus === "suspended" ? "Suspend account" : "Reactivate account"}
            </Button>
          ) : (
            <p className="text-xs text-muted">{user?.role === "admin" ? "Administrator accounts cannot be suspended from the console." : target === "deleted" ? "Deleted accounts are anonymised and cannot be changed." : null}</p>
          )
        }
      >
        {user && (
          <QueryState query={detail} feature="User detail" loading={<SkeletonRows rows={3} />}>
            {(p) => (
              <div className="space-y-4">
                <div className="flex flex-wrap gap-2">
                  <Badge tone={p.role === "admin" ? "ink" : p.role === "provider" ? "jade" : "outline"}>{ROLE_LABEL[p.role] ?? p.role}</Badge>
                  <StateBadge value={p.status} />
                  <Badge tone={p.email_verified ? "jade" : "ochre"}>{p.email_verified ? "Email verified" : "Email unverified"}</Badge>
                </div>
                <DefinitionList
                  items={[
                    { label: "User ID", value: <span className="font-mono text-xs">{p.id}</span> },
                    { label: "Phone", value: p.phone || "—" },
                    { label: "City", value: p.city || "—" },
                    { label: "Address", value: p.address || "—" },
                    { label: "Language", value: p.preferred_language === "bn" ? "বাংলা (Bangla)" : "English" },
                    { label: "Bookings", value: <span className="font-mono">{formatNumber(user.booking_count)}</span> },
                    { label: "Open fraud flags", value: <span className="font-mono">{formatNumber(user.open_flags)}</span> },
                    { label: "Last sign-in", value: <AdminTime iso={user.last_login_at} /> },
                    { label: "Joined", value: <AdminTime iso={p.created_at} /> },
                    ...(p.provider_id ? [{ label: "Provider profile", value: <span className="font-mono text-xs">{p.provider_id}</span> }] : []),
                  ]}
                />
              </div>
            )}
          </QueryState>
        )}
      </Dialog>
      <ConfirmDialog
        open={confirm}
        onClose={() => setConfirm(false)}
        title={nextStatus === "suspended" ? `Suspend ${user?.full_name}?` : `Reactivate ${user?.full_name}?`}
        description={user?.email}
        confirmLabel={nextStatus === "suspended" ? "Suspend account" : "Reactivate account"}
        variant={nextStatus === "suspended" ? "danger" : "primary"}
        noteLabel="Reason"
        noteMin={3}
        notePlaceholder={nextStatus === "suspended" ? "e.g. Confirmed fraud flag FF-… after review" : "e.g. Appeal accepted"}
        pending={mutation.isPending}
        error={error}
        onConfirm={(reason) => mutation.mutate(reason)}
      >
        <p className="rounded-xl border border-line bg-paper-2/60 p-3 text-sm text-ink/85">
          {nextStatus === "suspended"
            ? "Suspension signs the user out everywhere and blocks new sign-ins and bookings until reactivated. The reason is written to the audit log."
            : "Reactivation restores sign-in. The reason is written to the audit log."}
        </p>
      </ConfirmDialog>
    </>
  );
}
