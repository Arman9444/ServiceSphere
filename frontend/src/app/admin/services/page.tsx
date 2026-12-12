import type { Metadata } from "next";
import { AdminServices } from "@/components/admin/services/AdminServices";

export const metadata: Metadata = { title: "Services · Admin" };

export default function Page() {
  return <AdminServices />;
}
