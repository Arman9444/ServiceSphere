import type { Metadata } from "next";
import { Suspense } from "react";
import { ProviderBookingsList } from "@/components/provider/BookingsList";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Bookings · Provider" };

export default function ProviderBookingsPage() {
  return (
    <Suspense fallback={<SkeletonRows rows={6} />}>
      <ProviderBookingsList />
    </Suspense>
  );
}
