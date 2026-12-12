import type { Metadata } from "next";
import { AdminTicketDetail } from "@/components/admin/tickets/AdminTicketDetail";

export const metadata: Metadata = { title: "Ticket · Admin" };

export default async function Page({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <AdminTicketDetail id={id} />;
}
