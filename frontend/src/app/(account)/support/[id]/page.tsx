import type { Metadata } from "next";
import { Suspense } from "react";
import { TicketDetail } from "@/components/customer/Support";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Support ticket" };

export default async function TicketPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return (
    <Suspense fallback={<SkeletonRows rows={4} />}>
      <TicketDetail id={id} />
    </Suspense>
  );
}
