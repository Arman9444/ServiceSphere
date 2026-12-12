import { Badge, Dot } from "@/components/ui/Badge";
import type { Urgency } from "@/lib/api/types";

export const TICKET_STATUSES = ["open", "pending", "resolved", "closed"] as const;
export const URGENCIES: Urgency[] = ["low", "medium", "high", "critical"];
export const CATEGORIES = ["booking", "payment", "refund", "account", "technical", "provider_conduct", "safety", "other"] as const;
export const DEPARTMENTS = ["general", "billing", "operations", "trust_safety", "technical"] as const;

export function pretty(s: string | null | undefined): string {
  if (!s) return "—";
  const t = s.replace(/_/g, " ");
  return t[0].toUpperCase() + t.slice(1);
}

export function UrgencyBadge({ urgency }: { urgency: string }) {
  switch (urgency) {
    case "critical":
      return (
        <Badge tone="brick" icon={<Dot tone="brick" pulse />}>
          Critical
        </Badge>
      );
    case "high":
      return <Badge tone="tangerine">High</Badge>;
    case "medium":
      return <Badge tone="ochre">Medium</Badge>;
    case "low":
      return <Badge tone="neutral">Low</Badge>;
    default:
      return <Badge>{pretty(urgency)}</Badge>;
  }
}
