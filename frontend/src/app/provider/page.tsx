import type { Metadata } from "next";
import { ProviderDashboardView } from "@/components/provider/Dashboard";

export const metadata: Metadata = { title: "Provider workspace" };

export default function ProviderHomePage() {
  return <ProviderDashboardView />;
}
