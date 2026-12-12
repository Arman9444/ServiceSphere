import type { Metadata } from "next";
import { SandboxCheckout } from "@/components/discovery/SandboxCheckout";
import { RequireSession } from "@/components/layout/RequireSession";

export const metadata: Metadata = {
  title: "Sandbox payment",
  robots: { index: false, follow: false },
};

export default async function SandboxPayPage({ params }: { params: Promise<{ session: string }> }) {
  const { session } = await params;
  return (
    <RequireSession roles={["customer"]}>
      <SandboxCheckout sessionId={session} />
    </RequireSession>
  );
}
