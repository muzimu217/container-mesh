// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

import countries from '../assets/countries-50m.json' with { type: 'json' };
import {
  decodeGeometry,
  type DecodedPolygon,
  type TopoTopology,
} from '../components/topojson.ts';
import { COUNTRY_FLAGS } from './countryFlags';

export interface CountryRegion {
  flag: string;
  rings: DecodedPolygon['rings'];
  west: number;
  east: number;
  south: number;
  north: number;
}

export function buildCountryFlagIndex(): CountryRegion[] {
  return countries.objects.countries.geometries.flatMap((geometry) => {
    const flag = COUNTRY_FLAGS[geometry.id ?? ''];
    if (!flag) return [];
    return decodeGeometry(countries as unknown as TopoTopology, geometry).map(({ rings }) => {
      let west = 180;
      let east = -180;
      let south = 90;
      let north = -90;
      for (const [x, y] of rings[0]) {
        west = Math.min(west, x);
        east = Math.max(east, x);
        south = Math.min(south, y);
        north = Math.max(north, y);
      }
      return { flag, rings, west, east, south, north };
    });
  });
}
