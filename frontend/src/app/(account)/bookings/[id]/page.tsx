import type { Metadata } from "next";
import { Suspense } from "react";
import { BookingDetail } from "@/components/customer/BookingDetail";
import { SkeletonRows } from "@/components/ui/States";

export const metadata: Metadata = { title: "Booking" };

export default async function BookingPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return (
    <Suspense fallback={<SkeletonRows rows={5} />}>
      <BookingDetail id={id} />
    </Suspense>
  );
}
