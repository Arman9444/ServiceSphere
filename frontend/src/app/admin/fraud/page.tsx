import type { Metadata } from "next";
import { AdminFraud } from "@/components/admin/fraud/AdminFraud";

export const metadata: Metadata = { title: "Fraud flags · Admin" };

export default function Page() {
  return <AdminFraud />;
}
