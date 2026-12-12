import type { Metadata } from "next";
import { AdminDisputeDetail } from "@/components/admin/disputes/AdminDisputeDetail";

export const metadata: Metadata = { title: "Dispute · Admin" };

export default async function Page({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <AdminDisputeDetail id={id} />;
}
