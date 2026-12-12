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

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  // Cache Components is deliberately off: almost every screen is per-user and
  // fetched client-side with React Query, and the classic dynamic model keeps
  // time-dependent UI (date strips, "today") simple. See README → "Rendering".
  cacheComponents: false,
  images: {
    remotePatterns: [
      { protocol: "http", hostname: "localhost" },
      { protocol: "https", hostname: "**" },
    ],
  },
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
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
