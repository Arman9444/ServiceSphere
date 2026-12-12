import type { Metadata } from "next";
import { ProviderVerificationView } from "@/components/provider/Verification";

export const metadata: Metadata = { title: "Verification · Provider" };

export default function ProviderVerificationPage() {
  return <ProviderVerificationView />;
}
