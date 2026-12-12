import type { NextConfig } from "next";

/**
 * The browser only ever talks to this Next.js origin. `/api/*` and `/uploads/*`
 * are rewritten to the Go API so the HttpOnly auth cookies stay first-party and
 * the double-submit CSRF cookie is readable by our own JS.
 *
 * Streaming endpoints (SSE) are NOT served by these rewrites: Next's gzip layer
 * would buffer them. They go through route handlers in src/app/api/v1/** that
 * stream the upstream body with `Cache-Control: no-transform` (the rewrites are
 * registered as `fallback`, so app routes always take precedence).
 *
 * NOTE: rewrites are resolved when `next build` runs, so API_ORIGIN must be set
 * at build time (the Dockerfile passes it as a build arg). Server components read
 * API_ORIGIN at request time (see src/lib/api/server.ts).
 */
const API_ORIGIN = (process.env.API_ORIGIN ?? "http://localhost:8080").replace(/\/$/, "");

/**
 * Content-Security-Policy for every response. Everything the browser loads is same-origin:
 * JS/CSS chunks, self-hosted next/font files, the /api and /uploads rewrites and the SSE
 * route handlers. 'unsafe-inline' is needed for Next's inline RSC/bootstrap scripts and for
 * style attributes (charts, motion); a nonce-based policy would force every page to render
 * dynamically. 'unsafe-eval' is added only for `next dev` (React's dev tooling uses eval).
 * Zod runs in jitless mode (src/lib/zod.ts) so production never attempts eval.
 */
const isDev = process.env.NODE_ENV === "development";
const CSP = [
  "default-src 'self'",
  `script-src 'self' 'unsafe-inline'${isDev ? " 'unsafe-eval'" : ""}`,
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self' data:",
  "connect-src 'self'",
  "frame-ancestors 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "object-src 'none'",
].join("; ");

const SECURITY_HEADERS = [
  { key: "Content-Security-Policy", value: CSP },
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  { key: "X-Frame-Options", value: "DENY" },
  { key: "Permissions-Policy", value: "camera=(), microphone=(), geolocation=()" },
];

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  // Cache Components is deliberately off: almost every screen is per-user and
  // fetched client-side with React Query, and the classic dynamic model keeps
  // time-dependent UI (date strips, "today") simple. See README → "Rendering".
  cacheComponents: false,
  // next/image is not used (uploads are same-origin <img>). No remote patterns, so the
  // /_next/image optimizer cannot be used to make this server fetch arbitrary URLs.
  images: { remotePatterns: [] },
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
  async headers() {
    return [{ source: "/:path*", headers: SECURITY_HEADERS }];
  },
  async rewrites() {
    // `fallback` runs after every app route (static and dynamic), so the SSE
    // route handlers under src/app/api/v1 always win over the generic proxy.
    return {
      beforeFiles: [],
      afterFiles: [],
      fallback: [
        { source: "/api/:path*", destination: `${API_ORIGIN}/api/:path*` },
        { source: "/uploads/:path*", destination: `${API_ORIGIN}/uploads/:path*` },
      ],
    };
  },
};

export default nextConfig;
