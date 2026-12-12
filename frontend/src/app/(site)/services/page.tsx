import type { Metadata } from "next";
import { Suspense } from "react";
import { ServicesExplorer } from "@/components/discovery/ServicesExplorer";
import { OrbitLoader } from "@/components/ui/OrbitLoader";

export const metadata: Metadata = {
  title: "Find services",
  description: "Describe your problem in plain words and find verified service providers with real availability and prices in taka.",
};

export default function ServicesPage() {
  return (
    <Suspense
      fallback={
        <div className="flex min-h-[50vh] items-center justify-center gap-3 text-sm text-muted">
          <OrbitLoader size={22} label="Loading search" /> Loading search…
        </div>
      }
    >
      <ServicesExplorer />
    </Suspense>
  );
}
