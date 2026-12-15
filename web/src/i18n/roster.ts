// SPDX-License-Identifier: AGPL-3.0-or-later
import type { MeshApiResponse } from '../data/meshSnapshots';
import type { TKey, Translate } from './catalog';
import { zh } from './zh';

// Only match the relay's stock phrases. Names, custom diagnostics and the
// original payload used by the poller must survive a locale change verbatim.
const phrases = new Map((Object.keys(zh) as TKey[])
  .filter(key => key.startsWith('server.'))
  .map(key => [zh[key], key]));

export function localizeRoster(data: MeshApiResponse, t: Translate): MeshApiResponse {
  function phrase(value: string) {
    const key = phrases.get(value);
    if (key) return t(key);
    for (const pattern of ['server.all', 'server.announced'] as const) {
      const [start, end] = zh[pattern].split('{count}');
      if (!value?.startsWith(start) || !value.endsWith(end)) continue;
      const count = value.slice(start.length, -end.length);
      if (/^\d+(?:\/\d+)?$/.test(count)) return t(pattern, { count });
    }
    return value;
  }
  return {
    ...data,
    zones: data.zones.map(zone => ({
      ...zone,
      zone_name: phrase(zone.zone_name),
      environment_type: phrase(zone.environment_type),
      geo_coord_label: phrase(zone.geo_coord_label),
    })),
    members: data.members.map(member => ({
      ...member,
      geo_coord_label: phrase(member.geo_coord_label),
      nat_type_label: phrase(member.nat_type_label),
      active_comm_summary: phrase(member.active_comm_summary),
      diagnostic_reason: member.diagnostic_reason?.startsWith(zh['server.offlineSince'])
        ? `${t('server.offlineSince')} ${member.last_seen || t('detail.unknown')}`
        : phrase(member.diagnostic_reason),
      diagnostic_suggestion: phrase(member.diagnostic_suggestion),
    })),
    teams: data.teams?.map(team => ({
      ...team,
      geo_summary: team.geo_summary === zh['geo.unknown'] ? t('geo.unknown') : team.geo_summary,
    })),
  };
}
