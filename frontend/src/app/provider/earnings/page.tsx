import type { Metadata } from "next";
import { ProviderEarningsView } from "@/components/provider/Earnings";

export const metadata: Metadata = { title: "Earnings · Provider" };

export default function ProviderEarningsPage() {
  return <ProviderEarningsView />;
}
