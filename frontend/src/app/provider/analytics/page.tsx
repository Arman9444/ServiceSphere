import type { Metadata } from "next";
import { ProviderAnalyticsView } from "@/components/provider/Analytics";

export const metadata: Metadata = { title: "Analytics · Provider" };

export default function ProviderAnalyticsPage() {
  return <ProviderAnalyticsView />;
}
