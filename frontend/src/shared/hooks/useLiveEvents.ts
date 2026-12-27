import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useState, useRef } from 'react';
import { getPanelBasePath, type Schemas } from '../api/client';

export type LiveEvent = Schemas['Event'];

export const statusKey = ['status'] as const;

const keep = 50;
const minBackoff = 1000;
const maxBackoff = 30000;

/**
 * Connects to /api/v1/ws while mounted. status.tick events refresh the
 * status query in place; other events are kept, newest first. The socket
 * reconnects with backoff, so a node restart heals by itself.
 */
export function useLiveEvents(
  enabled: boolean,
  receive?: (event: LiveEvent) => void,
): { events: LiveEvent[]; connected: boolean } {
  const handler = useRef(receive);
  useEffect(() => {
    handler.current = receive;
  }, [receive]);
  const qc = useQueryClient();
  const [events, setEvents] = useState<LiveEvent[]>([]);
  const [connected, setConnected] = useState(false);

  useEffect(() => {
    if (!enabled) return;
    let ws: WebSocket | null = null;
    let timer = 0;
    let backoff = minBackoff;
    let stopped = false;
    const recent = new Set<string>();

    const connect = () => {
      const replay = new Set(recent);
      const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws';
      ws = new WebSocket(`${scheme}://${window.location.host}${getPanelBasePath()}/api/v1/ws`);
      ws.onopen = () => {
        backoff = minBackoff;
        setConnected(true);
      };
      ws.onmessage = (msg: MessageEvent<string>) => {
        if (stopped || msg.currentTarget !== ws) return;
        let e: LiveEvent;
        try {
          const parsed: unknown = JSON.parse(msg.data);
          if (!parsed || typeof parsed !== 'object' || !('type' in parsed) || typeof parsed.type !== 'string')
            return;
          e = parsed as LiveEvent;
        } catch {
          return;
        }
        if (e.type === 'status.tick') {
          qc.setQueryData(statusKey, e.data);
          return;
        }
        if (replay.has(msg.data)) return;
        recent.add(msg.data);
        if (recent.size > 256) {
          const oldest = recent.values().next();
          if (!oldest.done) recent.delete(oldest.value);
        }
        handler.current?.(e);
        setEvents((prev) => [e, ...prev].slice(0, keep));
        if (e.type === 'config.applied') void qc.invalidateQueries();
      };
      ws.onclose = () => {
        setConnected(false);
        if (stopped) return;
        timer = window.setTimeout(connect, backoff);
        backoff = Math.min(backoff * 2, maxBackoff);
      };
    };
    connect();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      ws?.close();
    };
  }, [enabled, qc]);

  return { events, connected };
}
