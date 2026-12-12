import type { Metadata } from "next";
import { Suspense } from "react";
import { AdminBookings } from "@/components/admin/bookings/AdminBookings";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Bookings · Admin" };

export default function Page() {
  return (
    <Suspense fallback={<SkeletonRows rows={6} />}>
      <AdminBookings />
    </Suspense>
  );
}
