import type { Metadata } from "next";
import { Suspense } from "react";
import { AssistantView } from "@/components/assistant/AssistantView";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Booking assistant" };

export default function AssistantPage() {
  return (
    <Suspense fallback={<SkeletonRows rows={4} />}>
      <AssistantView />
    </Suspense>
  );
}
