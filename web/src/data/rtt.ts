// SPDX-License-Identifier: AGPL-3.0-or-later
import type { MeshApiResponse } from './meshSnapshots';

export const SAMPLE_LIMIT = 30;
export type RttHistory = ReadonlyMap<string, { seen: string; micros: number[] }>;

// The roster clock advances even when a member hasn't sent a new heartbeat.
export function observeRtt(previous: RttHistory, data: MeshApiResponse): RttHistory {
  if (data.is_cached || data.discovery_status !== 'connected') return previous;
  const next = new Map<string, { seen: string; micros: number[] }>();
  for (const { device_id: id, last_seen: seen, rtt_micros: rtt, online } of data.members) {
    const prior = previous.get(id);
    if (prior) next.set(id, prior);
    if (!online || typeof rtt !== 'number' || !Number.isFinite(rtt) || rtt <= 0) continue;
    if (prior && seen && prior.seen === seen && prior.micros.at(-1) === rtt) continue;
    next.set(id, { seen, micros: [...(prior?.micros ?? []), rtt].slice(-SAMPLE_LIMIT) });
  }
  return next;
}
