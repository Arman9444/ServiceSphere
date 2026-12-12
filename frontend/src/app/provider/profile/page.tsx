import type { Metadata } from "next";
import { ProviderProfileView } from "@/components/provider/ProfileForm";

export const metadata: Metadata = { title: "Business profile · Provider" };

export default function ProviderProfilePage() {
  return <ProviderProfileView />;
}
