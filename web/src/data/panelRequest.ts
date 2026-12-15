// SPDX-License-Identifier: AGPL-3.0-or-later

export const LIVE_POLL_MS = 5000;

export type RoomEndpoint = { baseUrl: string; token: string };
export type PanelLimit = { retryAt: number; failedToken: boolean };

// The two panel routes share a budget. Never carry credentials or a response
// body in the cooldown, including when switching away and back to a network.
const limits = new Map<string, PanelLimit>();

export function retryDeadline(header: string | null, now = Date.now()): number {
  const value = header?.trim() ?? '';
  const deadline = /^\d+$/.test(value)
    ? now + Number(value) * 1000
    : /^[a-z]{3}, /i.test(value) ? Date.parse(value) : NaN;
  return Number.isSafeInteger(deadline)
    ? Math.max(now + 1000, deadline)
    : now + LIVE_POLL_MS;
}

export function remainingSeconds(deadline: number): number {
  return Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
}

export async function panelRequest(
  room: RoomEndpoint,
  path: '/api/mesh' | `/api/probe?device=${string}`,
  signal?: AbortSignal
): Promise<Response | PanelLimit> {
  const key = room.baseUrl || globalThis.location?.origin || '';
  const pending = limits.get(key);
  if (pending && pending.retryAt > Date.now()) return pending;
  limits.delete(key);

  const res = await fetch(`${room.baseUrl}${path}`, {
    method: path === '/api/mesh' ? 'GET' : 'POST',
    headers: room.token ? { 'X-Panel-Token': room.token } : {},
    cache: 'no-store',
    signal,
  });
  if (res.status !== 429) return res;

  const retryAt = retryDeadline(res.headers.get('Retry-After'));
  const body = (await res.text().catch(() => '')).trim();
  signal?.throwIfAborted();
  const limit = { retryAt, failedToken: body === 'too many failed token attempts' };
  // The legacy probe single-flight guard is not a panel-wide IP limit.
  if (path !== '/api/mesh' && body === 'a probe is already running; wait for it to finish') {
    return limit;
  }
  // A probe can already be in flight when the roster receives its 429.
  const other = limits.get(key);
  if (other && other.retryAt > retryAt) return other;
  limits.set(key, limit);
  return limit;
}

// Recheck the deadline after a long delay: browsers cap a single timeout
// at a signed 32-bit millisecond count.
export function scheduleAt(deadline: number, run: () => void): () => void {
  let timer: number;
  function schedule() {
    const delay = deadline - Date.now();
    timer = window.setTimeout(() => {
      if (Date.now() < deadline) schedule();
      else run();
    }, Math.min(delay, 0x7fffffff));
  }
  schedule();
  return () => window.clearTimeout(timer);
}
