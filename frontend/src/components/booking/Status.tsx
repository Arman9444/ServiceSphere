import { Badge, Dot, type Tone } from "@/components/ui/Badge";
import type { BookingStatus } from "@/lib/api/types";

export const STATUS_META: Record<BookingStatus, { label: string; tone: Tone; dot: "jade" | "tangerine" | "ochre" | "brick" | "muted"; live?: boolean }> = {
  pending: { label: "Pending", tone: "ochre", dot: "ochre", live: true },
  accepted: { label: "Accepted · awaiting payment", tone: "tangerine", dot: "tangerine", live: true },
  confirmed: { label: "Confirmed", tone: "jade", dot: "jade" },
  in_progress: { label: "In progress", tone: "tangerine", dot: "tangerine", live: true },
  completed: { label: "Completed", tone: "ink", dot: "jade" },
  rejected: { label: "Rejected", tone: "brick", dot: "brick" },
  cancelled: { label: "Cancelled", tone: "neutral", dot: "muted" },
  expired: { label: "Expired", tone: "neutral", dot: "muted" },
  disputed: { label: "Disputed", tone: "brick", dot: "brick", live: true },
};

export function statusLabel(s: string): string {
  return STATUS_META[s as BookingStatus]?.label ?? s.replace(/_/g, " ");
}

export function StatusBadge({ status, short }: { status: string; short?: boolean }) {
  const meta = STATUS_META[status as BookingStatus];
  if (!meta) return <Badge>{status}</Badge>;
  const label = short ? meta.label.split(" · ")[0] : meta.label;
  return (
    <Badge tone={meta.tone} icon={<Dot tone={meta.dot === "jade" && meta.tone === "ink" ? "jade" : meta.dot} pulse={meta.live} />}>
      {label}
    </Badge>
  );
}

/** Generic status pill for payments, refunds, tickets, disputes, flags, documents… */
export function StateBadge({ value }: { value: string | null | undefined }) {
  if (!value) return <Badge tone="outline">—</Badge>;
  const v = value.toLowerCase();
  let tone: Tone = "neutral";
  if (["succeeded", "approved", "active", "published", "resolved", "resolved_refund", "confirmed", "done", "executed", "paid", "refunded"].includes(v)) tone = "jade";
  else if (["pending", "processing", "open", "under_review", "requires_review", "running", "medium"].includes(v)) tone = "ochre";
  else if (["failed", "rejected", "suspended", "dead", "hidden", "high", "critical", "flagged"].includes(v)) tone = "brick";
  else if (["low", "dismissed", "closed", "resolved_no_refund", "draft", "paused", "unverified"].includes(v)) tone = "neutral";
  return <Badge tone={tone}>{value.replace(/_/g, " ")}</Badge>;
}
