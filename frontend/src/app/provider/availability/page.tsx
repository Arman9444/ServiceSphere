import type { Metadata } from "next";
import { ProviderAvailabilityView } from "@/components/provider/Availability";

export const metadata: Metadata = { title: "Availability · Provider" };

export default function ProviderAvailabilityPage() {
  return <ProviderAvailabilityView />;
}
