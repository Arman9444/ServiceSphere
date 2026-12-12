/**
 * Minimal Server-Sent Events parser for fetch() streams (EventSource cannot POST).
 * Follows the WHATWG event-stream rules that matter here:
 * - lines end in LF, CRLF or CR (a CR at the very end of a chunk waits for the next chunk);
 * - a blank line dispatches the event; `:` lines are comments/heartbeats;
 * - `data:` lines accumulate (joined with "\n"); one leading space after the colon is dropped;
 * - events without data are not dispatched; the default event name is "message".
 */
export interface SSEMessage {
  event: string;
  data: string;
  id?: string;
}

export function createSSEParser(onMessage: (msg: SSEMessage) => void) {
  let buffer = "";
  let eventName = "";
  let dataLines: string[] = [];
  let lastId: string | undefined;

  const dispatch = () => {
    if (dataLines.length) onMessage({ event: eventName || "message", data: dataLines.join("\n"), id: lastId });
    eventName = "";
    dataLines = [];
  };

  const processLine = (line: string) => {
    if (line === "") {
      dispatch();
      return;
    }
    if (line.startsWith(":")) return; // comment / heartbeat
    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    switch (field) {
      case "event":
        eventName = value;
        break;
      case "data":
        dataLines.push(value);
        break;
      case "id":
        if (!value.includes("\0")) lastId = value;
        break;
      default:
        break; // "retry" and unknown fields are ignored
    }
  };

  return {
    push(chunk: string) {
      buffer += chunk;
      for (;;) {
        const match = /\r\n|\r|\n/.exec(buffer);
        if (!match) break;
        // A lone CR at the end may be the first half of CRLF split across chunks.
        if (match[0] === "\r" && match.index === buffer.length - 1) break;
        const line = buffer.slice(0, match.index);
        buffer = buffer.slice(match.index + match[0].length);
        processLine(line);
      }
    },
    /** Flush at end of stream (dispatches a final event even without a trailing blank line). */
    end() {
      if (buffer.length) {
        const rest = buffer.replace(/\r$/, "");
        buffer = "";
        processLine(rest);
      }
      dispatch();
    },
  };
}

/** Reads a fetch Response body as SSE, calling `onMessage` per event. */
export async function readSSE(res: Response, onMessage: (msg: SSEMessage) => void, signal?: AbortSignal): Promise<void> {
  if (!res.body) return;
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  const parser = createSSEParser(onMessage);
  try {
    for (;;) {
      if (signal?.aborted) break;
      const { done, value } = await reader.read();
      if (done) break;
      parser.push(decoder.decode(value, { stream: true }));
    }
    parser.push(decoder.decode());
    parser.end();
  } finally {
    reader.releaseLock();
  }
}
