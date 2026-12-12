import type { Metadata } from "next";
import { AdminAI } from "@/components/admin/ai/AdminAI";

export const metadata: Metadata = { title: "AI insights · Admin" };

export default function Page() {
  return <AdminAI />;
}
