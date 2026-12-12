import type { Metadata } from "next";
import { Suspense } from "react";
import { BookingsList } from "@/components/customer/BookingsList";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Bookings" };

export default function BookingsPage() {
  return (
    <Suspense fallback={<SkeletonRows rows={6} />}>
      <BookingsList />
    </Suspense>
  );
}
