import type { Metadata } from "next";
import { ServiceForm } from "@/components/provider/ServiceForm";

export const metadata: Metadata = { title: "New service · Provider" };

export default function NewServicePage() {
  return <ServiceForm />;
}
