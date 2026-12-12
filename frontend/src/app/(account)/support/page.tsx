import type { Metadata } from "next";
import { Suspense } from "react";
import { SupportList } from "@/components/customer/Support";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Support" };

export default function SupportPage() {
  return (
    <Suspense fallback={<SkeletonRows rows={4} />}>
      <SupportList />
    </Suspense>
  );
}
