import { NextResponse, type NextRequest } from "next/server";
import { homeFor, peekJwt, requiredRoles } from "@/lib/auth/access";

/**
 * Coarse route protection by role. The access token is decoded (not verified —
 * the Go API verifies every request) only to route people to the right area.
 *
 * - Valid-looking access token with the wrong role → redirect to that role's home.
 * - No access token and no sign of a previous session → redirect to /login?next=…
 * - No access token but a session marker (ss_csrf) → let the page load; the
 *   client gate silently calls POST /auth/refresh (the refresh cookie is scoped
 *   to /api/v1/auth, so it never reaches this proxy) and redirects if that fails.
 */
export function proxy(request: NextRequest) {
  const { pathname, search } = request.nextUrl;
  const roles = requiredRoles(pathname);
  if (!roles) return NextResponse.next();

  const access = request.cookies.get("ss_access")?.value;
  const claims = peekJwt(access);
  const fresh = claims?.exp ? claims.exp * 1000 > Date.now() : false;

  if (claims?.role && fresh) {
    if (!roles.includes(claims.role)) {
      const url = request.nextUrl.clone();
      url.pathname = homeFor(claims.role);
      url.search = "";
      return NextResponse.redirect(url);
    }
    return NextResponse.next();
  }

  if (!access && !request.cookies.get("ss_csrf")) {
    const url = request.nextUrl.clone();
    url.pathname = "/login";
    url.search = `?next=${encodeURIComponent(pathname + search)}`;
    return NextResponse.redirect(url);
  }
  return NextResponse.next();
}

export const config = {
  matcher: [
    "/admin/:path*",
    "/provider",
    "/provider/:path*",
    "/dashboard/:path*",
    "/bookings/:path*",
    "/assistant/:path*",
    "/favorites/:path*",
    "/support/:path*",
    "/notifications/:path*",
    "/settings/:path*",
    "/pay/:path*",
  ],
};
