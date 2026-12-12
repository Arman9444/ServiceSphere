import type { Metadata } from "next";
import { Suspense } from "react";
import { CompareView } from "@/components/discovery/CompareView";
import { OrbitLoader } from "@/components/ui/OrbitLoader";

export const metadata: Metadata = {
  title: "Compare providers",
  description: "Compare verified service providers side by side: ratings, completed jobs, experience, prices and booking rules.",
};

export default function ComparePage() {
  return (
    <Suspense
      fallback={
        <div className="flex min-h-[50vh] items-center justify-center gap-3 text-sm text-muted">
          <OrbitLoader size={22} label="Loading comparison" /> Loading comparison…
        </div>
      }
    >
      <CompareView />
    </Suspense>
  );
}
