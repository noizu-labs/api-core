// observer.ts — contract-0.3 section 5: request observer hooks.
// Owns: addObserver plus the internal emitStart/emitStop used by
// resolveRequestIdentity (start) and envelopeResponse/respond (stop).
// Works with: nothing (no node:* imports); state is module-level.
// Invariant: a throwing (or rejecting) observer is swallowed; stop fires at
// most once per request id.

export interface RequestStartEvent {
  event: "start";
  request_id: string;
  parent_id: string | null;
  trace_id: string;
  method: string;
  path: string;
  received_at: string;
}

export interface RequestStopEvent extends Omit<RequestStartEvent, "event"> {
  event: "stop";
  status: number;
  outcome: string;
  kind: string;
  duration_ms: number;
  /** Issue codes in order. */
  codes: string[];
}

export type RequestEvent = RequestStartEvent | RequestStopEvent;
export type Observer = (event: RequestEvent) => void;

const observers = new Set<Observer>();
const MAX_TRACKED = 4096;
const pending = new Map<string, RequestStartEvent>();
const stopped = new Set<string>();

/** Subscribe to request start/stop events. Returns an unsubscribe function. */
export function addObserver(fn: Observer): () => void {
  observers.add(fn);
  return () => {
    observers.delete(fn);
  };
}

function dispatch(event: RequestEvent): void {
  for (const fn of [...observers]) {
    try {
      const r: unknown = fn(event);
      if (r !== null && typeof r === "object" && typeof (r as { catch?: unknown }).catch === "function") {
        (r as Promise<unknown>).catch(() => undefined);
      }
    } catch {
      // observers must never break a response
    }
  }
}

function bound<T>(c: Set<T> | Map<T, unknown>): void {
  while (c.size > MAX_TRACKED) {
    const oldest = c.keys().next();
    if (oldest.done) return;
    c.delete(oldest.value);
  }
}

/** @internal Fired by resolveRequestIdentity. */
export function emitStart(fields: Omit<RequestStartEvent, "event">): void {
  if (observers.size === 0) return;
  const event: RequestStartEvent = { event: "start", ...fields };
  pending.set(fields.request_id, event);
  bound(pending);
  dispatch(event);
}

/** @internal Fired once per request by envelopeResponse/respond. `fallback` fills start fields when no start was seen. */
export function emitStop(
  requestId: string,
  stop: { status: number; outcome: string; kind: string; codes: string[]; durationMs: number },
  fallback: Omit<RequestStartEvent, "event" | "request_id">,
): void {
  if (observers.size === 0 || requestId === "" || stopped.has(requestId)) return;
  stopped.add(requestId);
  bound(stopped);
  const start = pending.get(requestId);
  pending.delete(requestId);
  const base = start ?? { event: "start" as const, request_id: requestId, ...fallback };
  const elapsed = start ? Date.now() - Date.parse(start.received_at) : Number.NaN;
  const durationMs = Number.isFinite(elapsed) ? Math.max(0, elapsed) : stop.durationMs;
  dispatch({
    ...base,
    event: "stop",
    status: stop.status,
    outcome: stop.outcome,
    kind: stop.kind,
    duration_ms: durationMs,
    codes: stop.codes,
  });
}
