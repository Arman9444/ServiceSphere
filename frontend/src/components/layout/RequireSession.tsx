"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, type ReactNode } from "react";
import type { Role } from "@/lib/api/types";
import { homeFor, ROLE_LABEL } from "@/lib/auth/access";
import { useSession } from "@/lib/auth/session";
import { ButtonLink } from "@/components/ui/Button";
import { OrbitLoader } from "@/components/ui/OrbitLoader";

/**
 * Inline gate for pages that live outside the AppShell (e.g. sandbox checkout).
 * Anonymous → /login?next=…; wrong role → explanation with a way home.
 */
export function RequireSession({ roles, children }: { roles?: Role[]; children: ReactNode }) {
  const { user, status } = useSession();
  const router = useRouter();
  const pathname = usePathname();

  useEffect(() => {
    if (status === "anonymous") router.replace(`/login?next=${encodeURIComponent(pathname + (typeof window !== "undefined" ? window.location.search : ""))}`);
  }, [status, router, pathname]);

  if (status === "loading" || status === "anonymous" || !user) {
    return (
      <div className="flex min-h-[40vh] items-center justify-center gap-3 text-sm text-muted">
        <OrbitLoader size={22} label="Checking your session" /> Checking your session…
      </div>
    );
  }
  if (roles && !roles.includes(user.role)) {
    return (
      <div className="mx-auto max-w-md py-16 text-center">
        <h1 className="font-display text-3xl">Not available for {ROLE_LABEL[user.role].toLowerCase()} accounts</h1>
        <p className="mt-2 text-muted">This page is for {roles.map((r) => ROLE_LABEL[r].toLowerCase()).join(" or ")} accounts.</p>
        <ButtonLink href={homeFor(user.role)} className="mt-6">
          Go back
        </ButtonLink>
      </div>
    );
  }
  return <>{children}</>;
}
