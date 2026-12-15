// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Live roster access.
//
// The prototype fetched a mock endpoint and fell back to canned scenarios
// when it failed. In the product there is one source of truth: the
// discovery node's GET /api/mesh. This module owns the two things the
// prototype got wrong:
//
//   - a failed fetch must NOT paint demo data. It keeps the last good
//     roster and marks it stale, because a dashboard that can invent
//     numbers is a dashboard that lies;
//   - the data endpoint is protected by the panel token, which the
//     keyring (see ./keyring) supplies per network entry — one panel page
//     reads several anchors, each with its own credential, and the token
//     never travels in a URL.

import type { MeshApiResponse, MeshMember } from './meshSnapshots';
import { zh, type Dict } from '../i18n/zh.ts';
import { LIVE_POLL_MS, panelRequest, remainingSeconds, type PanelLimit, type RoomEndpoint } from './panelRequest.ts';

export { LIVE_POLL_MS, type RoomEndpoint };

/**
 * Known error conditions are reported as i18n dictionary keys (the
 * `data.*` partition in ../i18n/zh.ts). This module has no React context,
 * so the caller renders them through t(). Anything else passes the raw
 * message through unchanged — t() returns unknown keys verbatim, so
 * pass-through errors survive the same rendering path.
 */
type LiveErrorKey = keyof Dict;

/** 401: the node refused this panel credential. */
const ERR_TOKEN_REJECTED: LiveErrorKey = 'data.errCredentialRejected';
/** Browser-level network failure while reaching the access point. */
const ERR_UNREACHABLE: LiveErrorKey = 'data.errUnreachable';

/**
 * Formatted fallback display name for a member that never announced
 * --display-name: CITY-XXXXXX when it reported a city, XXXXXX otherwise.
 * The full device ID stays available in tooltips / detail views.
 */
export function shortDisplayName(member: Pick<MeshMember, 'device_id' | 'geo_city'>): string {
  const short = member.device_id.slice(0, 6).toUpperCase();
  const city = member.geo_city && member.geo_city !== zh['geo.unknown'] ? member.geo_city : '';
  return city ? `${city.toUpperCase()}-${short}` : short;
}

/** The name to SHOW for a member: announced name first, short ID fallback. */
export function memberDisplayName(member: Pick<MeshMember, 'device_id' | 'geo_city' | 'display_name'>): string {
  return member.display_name || shortDisplayName(member);
}

export type LiveState = {
  data: MeshApiResponse | null;
  loading: boolean;
  stale: boolean;
  /** True when the node refused the token; the UI asks for it. */
  needsToken: boolean;
  error: string | null;
};

/**
 * Fetch the live roster for ONE network entry.
 *
 * `previous` is the last good payload of the SAME entry (the caller resets
 * it on a switch, so a stale answer can never dress up as the new
 * network's data). Throttling preserves the last discovery status: it is
 * an HTTP response, not evidence that the discovery node went away.
 */
export async function fetchLiveRoster(
  previous: MeshApiResponse | null,
  room: RoomEndpoint,
  signal?: AbortSignal
): Promise<{ data: MeshApiResponse; needsToken: boolean; error: string | null; limit?: PanelLimit }> {
  try {
    const res = await panelRequest(room, '/api/mesh', signal);
    if ('retryAt' in res) {
      return {
        data: {
          ...(previous ?? staleCopy(null)),
          discovery_status: previous?.discovery_status ?? 'connected',
          is_cached: !!previous,
          retry_in_seconds: remainingSeconds(res.retryAt),
        },
        needsToken: res.failedToken,
        error: null,
        limit: res,
      };
    }
    if (res.status === 401) {
      return {
        data: { ...staleCopy(previous), retry_in_seconds: null },
        needsToken: true,
        error: ERR_TOKEN_REJECTED,
      };
    }
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}`);
    }
    const data = (await res.json()) as MeshApiResponse;
    // Server-side names are already normalized (announced name first,
    // CITY-XXXXXX short ID fallback). Guard the client against an older
    // anchor that still emits the bare device ID as display_name.
    data.members = data.members.map((m) =>
      m.display_name === m.device_id ? { ...m, display_name: '' } : m
    );
    return { data, needsToken: false, error: null };
  } catch (err) {
    signal?.throwIfAborted();
    // 跨网络取数时，浏览器对不可达地址只给一句裸的 "Failed to fetch"。
    // 说人话，但不编造具体原因。
    const msg =
      err instanceof TypeError
        ? ERR_UNREACHABLE
        : err instanceof Error
        ? err.message
        : String(err);
    return {
      data: staleCopy(previous),
      needsToken: false,
      error: msg,
    };
  }
}

/** Mark a roster as cached without inventing anything. */
function staleCopy(previous: MeshApiResponse | null): MeshApiResponse {
  if (!previous) {
    return {
      account_id: '',
      network_name: '',
      roster_version: 0,
      generated_at: '',
      discovery_status: 'disconnected_cached',
      is_cached: true,
      last_sync_at: '',
      retry_in_seconds: Math.round(LIVE_POLL_MS / 1000),
      zones: [],
      members: [],
    };
  }
  return {
    ...previous,
    discovery_status: 'disconnected_cached',
    is_cached: true,
    retry_in_seconds: Math.round(LIVE_POLL_MS / 1000),
  };
}
