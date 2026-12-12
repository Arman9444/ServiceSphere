import type { Metadata } from "next";
import { AdminDisputes } from "@/components/admin/disputes/AdminDisputes";

export const metadata: Metadata = { title: "Disputes · Admin" };

export default function Page() {
  return <AdminDisputes />;
}
