import type { Metadata } from "next";
import { AdminTickets } from "@/components/admin/tickets/AdminTickets";

export const metadata: Metadata = { title: "Support tickets · Admin" };

export default function Page() {
  return <AdminTickets />;
}
