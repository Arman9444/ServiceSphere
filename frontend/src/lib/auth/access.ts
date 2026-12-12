/**
 * Which roles may open which frontend areas. Shared by the Next proxy
 * (src/proxy.ts) and the client-side layout gate. The API enforces every rule
 * itself; this only keeps people out of screens they cannot use.
 */
import type { Role } from "@/lib/api/types";

interface AreaRule {
  prefix: string;
  roles: Role[];
}

/** Longest-prefix wins. `null` roles = public. */
const RULES: AreaRule[] = [
  { prefix: "/admin", roles: ["admin"] },
  { prefix: "/provider", roles: ["provider"] },
  { prefix: "/dashboard", roles: ["customer"] },
  { prefix: "/bookings", roles: ["customer"] },
  { prefix: "/assistant", roles: ["customer"] },
  { prefix: "/favorites", roles: ["customer"] },
  { prefix: "/support", roles: ["customer", "provider"] },
  { prefix: "/notifications", roles: ["customer", "provider", "admin"] },
  { prefix: "/settings", roles: ["customer", "provider", "admin"] },
  { prefix: "/pay", roles: ["customer"] },
];

function matches(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

export function requiredRoles(pathname: string): Role[] | null {
  // "/providers/..." (public profiles) must not match "/provider".
  const rule = RULES.filter((r) => matches(pathname, r.prefix)).sort((a, b) => b.prefix.length - a.prefix.length)[0];
  return rule ? rule.roles : null;
}

export function homeFor(role: Role | undefined | null): string {
  switch (role) {
    case "admin":
      return "/admin";
    case "provider":
      return "/provider";
    case "customer":
      return "/dashboard";
    default:
      return "/";
  }
}

export const ROLE_LABEL: Record<Role, string> = {
  customer: "Customer",
  provider: "Provider",
  admin: "Administrator",
};

/** Only allow same-site relative redirects after login. */
export function safeNext(next: string | null | undefined): string | null {
  if (!next) return null;
  if (!next.startsWith("/") || next.startsWith("//") || next.startsWith("/\\")) return null;
  return next;
}

/** Decodes (does NOT verify) a JWT payload — the API verifies; the proxy only routes. */
export function peekJwt(token: string | undefined): { role?: Role; exp?: number; sub?: string } | null {
  if (!token) return null;
  const part = token.split(".")[1];
  if (!part) return null;
  try {
    const b64 = part.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(part.length / 4) * 4, "=");
    const json = typeof atob === "function" ? atob(b64) : Buffer.from(b64, "base64").toString("utf8");
    return JSON.parse(json);
  } catch {
    return null;
  }
}
