import type { Metadata } from "next";
import { AdminKnowledge } from "@/components/admin/knowledge/AdminKnowledge";

export const metadata: Metadata = { title: "Knowledge base · Admin" };

export default function Page() {
  return <AdminKnowledge />;
}
