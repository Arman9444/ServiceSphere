import type { Metadata } from "next";
import { AdminReviews } from "@/components/admin/reviews/AdminReviews";

export const metadata: Metadata = { title: "Reviews · Admin" };

export default function Page() {
  return <AdminReviews />;
}
