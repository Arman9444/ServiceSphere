import type { Metadata } from "next";
import { AdminVerifications } from "@/components/admin/verifications/AdminVerifications";

export const metadata: Metadata = { title: "Verifications · Admin" };

export default function Page() {
  return <AdminVerifications />;
}
