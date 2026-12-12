import type { Metadata } from "next";
import { ServiceEditor } from "@/components/provider/ServiceEditor";

export const metadata: Metadata = { title: "Edit service · Provider" };

export default async function EditServicePage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ServiceEditor id={id} />;
}
