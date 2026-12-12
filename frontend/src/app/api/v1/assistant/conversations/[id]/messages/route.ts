import { proxyStream } from "@/lib/api/stream-proxy";

// Assistant replies stream as SSE when the client sends `Accept: text/event-stream`.
export const dynamic = "force-dynamic";

export async function POST(req: Request, { params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return proxyStream(req, `/api/v1/assistant/conversations/${encodeURIComponent(id)}/messages`);
}
