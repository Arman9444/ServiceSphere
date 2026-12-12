import type { Metadata } from "next";
import { ProviderServicesList } from "@/components/provider/ServicesList";

export const metadata: Metadata = { title: "Services · Provider" };

export default function ProviderServicesPage() {
  return <ProviderServicesList />;
}
