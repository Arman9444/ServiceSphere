"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { api } from "@/lib/api/client";
import type { AppNotification } from "@/lib/api/types";

/**
 * Subscribes to GET /me/notifications/stream (Server-Sent Events, same origin
 * via the rewrite). On each `notification` event the list/count queries are
 * refreshed and `onItem` fires (for a toast). EventSource gives up on a 401, so
 * we refresh the session once and reconnect with backoff.
 */
export function useNotificationStream(enabled: boolean, onItem?: (n: AppNotification) => void) {
  const qc = useQueryClient();
  const cb = useRef(onItem);
  useEffect(() => {
    cb.current = onItem;
  }, [onItem]);

  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    let es: EventSource | null = null;
    let stopped = false;
    let attempt = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const connect = () => {
      if (stopped) return;
      es = new EventSource("/api/v1/me/notifications/stream");
      es.addEventListener("open", () => {
        attempt = 0;
      });
      es.addEventListener("notification", (ev) => {
        try {
          const item = JSON.parse((ev as MessageEvent).data) as AppNotification;
          cb.current?.(item);
        } catch {
          /* ignore malformed event */
        }
        qc.invalidateQueries({ queryKey: ["notifications"] });
        if (/booking/i.test((ev as MessageEvent).data ?? "")) qc.invalidateQueries({ queryKey: ["bookings"] });
      });
      es.addEventListener("error", () => {
        if (!es || es.readyState !== EventSource.CLOSED) return; // browser is retrying by itself
        es.close();
        attempt += 1;
        const delay = Math.min(30_000, 1000 * 2 ** attempt);
        timer = setTimeout(async () => {
          await api.refresh().catch(() => false);
          connect();
        }, delay);
      });
    };

    connect();
    return () => {
      stopped = true;
      if (timer) clearTimeout(timer);
      es?.close();
    };
  }, [enabled, qc]);
}
