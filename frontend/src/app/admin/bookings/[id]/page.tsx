import type { Metadata } from "next";
import { AdminBookingDetail } from "@/components/admin/bookings/AdminBookingDetail";

export const metadata: Metadata = { title: "Booking · Admin" };

export default async function Page({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <AdminBookingDetail id={id} />;
}
