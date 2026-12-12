import type { Metadata } from "next";
import { ProviderReviewsView } from "@/components/provider/Reviews";

export const metadata: Metadata = { title: "Reviews · Provider" };

export default function ProviderReviewsPage() {
  return <ProviderReviewsView />;
}
