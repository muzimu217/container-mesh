// SPDX-License-Identifier: AGPL-3.0-or-later
import type { MeshMember } from './meshSnapshots';
import type { Translate } from '../i18n/catalog';
import { zh } from '../i18n/zh.ts';
import { COUNTRY_FLAGS } from './countryFlags';
import type { CountryRegion } from './countryFlagIndex';

type Location = Pick<MeshMember, 'geo_city' | 'geo_coord_label' | 'geo_lat' | 'geo_lng'>;
type Point = [number, number]; // longitude, latitude

// Numeric IDs in the same offline Natural Earth data that paints the globe.
const flags = COUNTRY_FLAGS;
const places: Record<string, string> = {
  '156': '中国|中國|china|北京|上海|广州|廣州|深圳|杭州|成都|南京|武汉|武漢|重庆|重慶|beijing|shanghai|guangzhou|shenzhen|hangzhou|chengdu',
  '344': '香港|中国香港|中國香港|hong kong', '446': '澳门|澳門|macau', '158': '台北|臺北|taipei|台湾|台灣|臺灣|taiwan',
  '392': '日本|japan|日本东京|日本東京|东京|東京|東京都|大阪|tokyo|osaka',
  '702': '新加坡|singapore|シンガポール', '276': '德国|德國|germany|deutschland|柏林|法兰克福|法蘭克福|德国法兰克福|德國法蘭克福|berlin|frankfurt|munich',
  '036': '澳大利亚|澳大利亞|澳洲|australia|悉尼|雪梨|墨尔本|墨爾本|sydney|melbourne|brisbane',
  '840': '美国|美國|united states|usa|纽约|紐約|洛杉矶|洛杉磯|旧金山|舊金山|西雅图|西雅圖|new york|new york city|san francisco|los angeles|seattle|chicago|ashburn',
  '756': '瑞士|瑞士苏黎世|苏黎世|蘇黎世|zurich|zürich|switzerland', '356': 'india|delhi|new delhi|mumbai|印度',
  '410': 'seoul|首尔|首爾|한국', '826': 'united kingdom|英国|英國|伦敦|倫敦', '250': 'france|巴黎', '724': 'españa|spain|马德里|馬德里|madrid',
};
const byName = new Map(Object.entries(places).flatMap(([id, names]) =>
  names.split('|').map(name => [name, flags[id]] as const)));

let index: CountryRegion[] | undefined;
let indexLoad: Promise<void> | null = null;
let indexVersion = 0;
const indexListeners = new Set<() => void>();

export function getCoordinateFlagsVersion(): number {
  return indexVersion;
}

export function subscribeCoordinateFlags(listener: () => void): () => void {
  indexListeners.add(listener);
  return () => {
    indexListeners.delete(listener);
  };
}

/** Load the country geometry index off the critical path, once, on demand. */
export function preloadCoordinateFlags(): Promise<void> {
  if (index) return Promise.resolve();
  if (!indexLoad) {
    indexLoad = import('./countryFlagIndex')
      .then(({ buildCountryFlagIndex }) => {
        index = buildCountryFlagIndex();
        indexVersion++;
        for (const listener of indexListeners) listener();
      })
      .catch(() => {
        indexLoad = null;
      });
  }
  return indexLoad;
}

// Even-odd crossing also excludes holes in country polygons.
function contains(rings: CountryRegion['rings'], x: number, y: number) {
  let inside = false;
  for (const ring of rings) {
    for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
      const [ax, ay] = ring[i], [bx, by] = ring[j];
      if ((ay > y) !== (by > y) && x < ax + (bx - ax) * (y - ay) / (by - ay)) inside = !inside;
    }
  }
  return inside;
}

function valid(lng: number, lat: number) {
  return Number.isFinite(lng) && Number.isFinite(lat) && Math.abs(lng) <= 180 && Math.abs(lat) <= 90 && (lng !== 0 || lat !== 0);
}

export function flagFromCoords(lat: number, lng: number): string {
  if (!valid(lng, lat)) return '';
  // The simplified coastline omits parts of Kowloon and Lower Manhattan.
  if (lat >= 22.25 && lat <= 22.39 && lng >= 114.1 && lng <= 114.25) return flags['344'];
  if (lat >= 40.68 && lat <= 40.8 && lng >= -74.03 && lng <= -73.95) return flags['840'];
  if (!index) return '';
  return index.find(p => lng >= p.west && lng <= p.east && lat >= p.south && lat <= p.north && contains(p.rings, lng, lat))?.flag ?? '';
}

export function hasReportedLocation({ geo_lat, geo_lng }: Pick<Location, 'geo_lat' | 'geo_lng'>) {
  return valid(geo_lng, geo_lat);
}

function coordinates(m: Location): Point | undefined {
  if (hasReportedLocation(m)) return [m.geo_lng, m.geo_lat];
  const match = m.geo_coord_label?.match(/(-?\d+(?:\.\d+)?)°\s*([NS])\s*,\s*(-?\d+(?:\.\d+)?)°\s*([EW])/i);
  if (!match) return;
  const lat = /s/i.test(match[2]) ? -Math.abs(+match[1]) : +match[1];
  const lng = /w/i.test(match[4]) ? -Math.abs(+match[3]) : +match[3];
  if (valid(lng, lat)) return [lng, lat];
}

// The cockpit reprojects labels every frame. Cache per immutable roster row
// and invalidate it when the on-demand country index arrives.
const cache = new WeakMap<Location, { version: number; flag: string }>();
export function memberFlag(m: Location): string {
  const cached = cache.get(m);
  if (cached && cached.version === indexVersion) return cached.flag;
  const point = coordinates(m);
  const matches = new Set<string>();
  for (const label of [m.geo_city, m.geo_coord_label]) {
    for (const part of (label ?? '').split(/[·,，]/)) {
      const flag = byName.get(part.trim().toLowerCase().replace(/\s*\([a-z]{3}\)$/, ''));
      if (flag) matches.add(flag);
    }
  }
  if (point) {
    const flag = flagFromCoords(point[1], point[0]);
    if (flag) matches.add(flag);
    else if (index) matches.clear();
  }
  const result = matches.size === 1 ? [...matches][0] : '';
  cache.set(m, { version: indexVersion, flag: result });
  return result;
}

export function cityLabel(m: Location, t: Translate) {
  if (!m.geo_city || m.geo_city === zh['geo.unknown']) return t('geo.unknown');
  return [memberFlag(m), m.geo_city].filter(Boolean).join(' ');
}

export function approximateTime(m: Location, now: number) {
  const point = coordinates(m);
  if (!point) return;
  const offset = Math.round(point[0] / 15);
  return { time: new Date(now + offset * 3600000).toISOString().slice(11, 16), offset: `${offset >= 0 ? '+' : ''}${offset}` };
}
