import { proxyStream } from "@/lib/api/stream-proxy";

// Live notification stream (SSE) — see src/lib/api/stream-proxy.ts for why this is not a plain rewrite.
export const dynamic = "force-dynamic";

export function GET(req: Request) {
  return proxyStream(req, "/api/v1/me/notifications/stream");
}
