/**
 * Same-origin streaming proxy for Server-Sent Events.
 *
 * The generic `/api/*` rewrite is fine for JSON, but Next's built-in gzip
 * compression buffers proxied `text/event-stream` responses, so live
 * notifications and assistant tokens would arrive only when the stream ends.
 * These route handlers forward the request (cookies + CSRF header included) and
 * pipe the upstream body back with `Cache-Control: no-transform`, which the
 * compression layer honours.
 */
import { apiOrigin } from "./server";

const FORWARD_REQUEST_HEADERS = ["cookie", "accept", "accept-language", "content-type", "x-csrf-token", "idempotency-key", "last-event-id", "user-agent"];
const DROP_RESPONSE_HEADERS = new Set(["content-encoding", "content-length", "transfer-encoding", "connection", "keep-alive", "cache-control", "set-cookie"]);

export async function proxyStream(req: Request, apiPath: string): Promise<Response> {
  const headers = new Headers();
  for (const name of FORWARD_REQUEST_HEADERS) {
    const v = req.headers.get(name);
    if (v) headers.set(name, v);
  }
  const forwardedFor = req.headers.get("x-forwarded-for");
  if (forwardedFor) headers.set("x-forwarded-for", forwardedFor);

  let upstream: Response;
  try {
    upstream = await fetch(`${apiOrigin()}${apiPath}`, {
      method: req.method,
      headers,
      body: req.method === "GET" || req.method === "HEAD" ? undefined : await req.arrayBuffer(),
      signal: req.signal,
      cache: "no-store",
      redirect: "manual",
    });
  } catch {
    return Response.json({ error: { code: "api_unreachable", message: "The ServiceSphere API is not reachable right now." } }, { status: 502 });
  }

  const out = new Headers();
  upstream.headers.forEach((value, key) => {
    if (!DROP_RESPONSE_HEADERS.has(key.toLowerCase())) out.set(key, value);
  });
  for (const cookie of upstream.headers.getSetCookie()) out.append("set-cookie", cookie);
  out.set("Cache-Control", "no-cache, no-transform");
  out.set("X-Accel-Buffering", "no");
  return new Response(upstream.body, { status: upstream.status, statusText: upstream.statusText, headers: out });
}
