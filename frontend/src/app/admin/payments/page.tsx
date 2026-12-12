import type { Metadata } from "next";
import { Suspense } from "react";
import { AdminPayments } from "@/components/admin/payments/AdminPayments";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Payments & refunds · Admin" };

export default function Page() {
  return (
    <Suspense fallback={<SkeletonRows rows={6} />}>
      <AdminPayments />
    </Suspense>
  );
}
