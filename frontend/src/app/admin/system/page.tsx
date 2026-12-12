import type { Metadata } from "next";
import { AdminSystem } from "@/components/admin/system/AdminSystem";

export const metadata: Metadata = { title: "System · Admin" };

export default function Page() {
  return <AdminSystem />;
}
