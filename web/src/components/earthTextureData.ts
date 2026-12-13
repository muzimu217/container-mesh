/**
 * Real-geography earth texture data, replacing the procedural continent shapes.
 *
 * Data sources (both public-domain / permissively licensed, bundled offline):
 *  - countries-50m.json: world-atlas v2 TopoJSON built from Natural Earth
 *    1:50m country boundaries (Natural Earth data is public domain).
 *  - earth-blue-marble.jpg: NASA "Blue Marble" satellite mosaic (public
 *    domain, NASA Earth Observatory).
 *
 * The TopoJSON is decoded by hand (delta-encoded integer arcs + affine
 * transform, per the TopoJSON spec) so no extra runtime dependency is needed;
 * the decoder itself lives in topojson.ts, where a check script can run it.
 */

import countriesTopoJson from '../assets/countries-50m.json';
import blueMarbleUrl from '../assets/earth-blue-marble.jpg';
import { decodeTopology } from './topojson';
import type { DecodedPolygon, TopoTopology } from './topojson';

export function decodeCountryPolygons(): DecodedPolygon[] {
  return decodeTopology(countriesTopoJson as unknown as TopoTopology, 'countries');
}

export function getBlueMarbleTextureUrl(): string {
  return blueMarbleUrl;
}

// ---------------------------------------------------------------------------
// Rendering helpers used by the cockpit texture builder
// ---------------------------------------------------------------------------

/**
 * Douglas-Peucker simplification for [lng, lat] rings (planar on the
 * equirectangular projection). Keeps triangle/draw cost down on the 50m data.
 */
export function simplifyRing(
  ring: Array<[number, number]>,
  toleranceDeg: number
): Array<[number, number]> {
  if (ring.length < 4) return ring;
  const sqTol = toleranceDeg * toleranceDeg;

  const sqSegDist = (
    p: [number, number],
    a: [number, number],
    b: [number, number]
  ): number => {
    let x = a[0];
    let y = a[1];
    let dx = b[0] - x;
    let dy = b[1] - y;
    if (dx !== 0 || dy !== 0) {
      const t = ((p[0] - x) * dx + (p[1] - y) * dy) / (dx * dx + dy * dy);
      if (t > 1) {
        x = b[0];
        y = b[1];
      } else if (t > 0) {
        x += dx * t;
        y += dy * t;
      }
    }
    dx = p[0] - x;
    dy = p[1] - y;
    return dx * dx + dy * dy;
  };

  const sqDist = (a: [number, number], b: [number, number]) =>
    (a[0] - b[0]) ** 2 + (a[1] - b[1]) ** 2;

  const step = (
    first: number,
    last: number,
    sqIn: number[],
    simplified: Array<[number, number]>
  ) => {
    let maxDist = 0;
    let index = -1;
    for (let i = first + 1; i < last; i++) {
      const d = sqSegDist(ring[i], ring[first], ring[last]);
      if (d > maxDist) {
        maxDist = d;
        index = i;
      }
    }
    if (maxDist > sqTol && index > -1) {
      sqIn[index] = 1;
      step(first, index, sqIn, simplified);
      step(index, last, sqIn, simplified);
    }
  };

  const keep = new Array<number>(ring.length).fill(0);
  keep[0] = 1;
  keep[ring.length - 1] = 1;
  const tmp: Array<[number, number]> = [];
  step(0, ring.length - 1, keep, tmp);
  // Rebuild in original order from the keep marks (recursive fill above marks
  // indices in `keep`; collect them here).
  const out: Array<[number, number]> = [];
  for (let i = 0; i < ring.length; i++) {
    if (keep[i]) out.push(ring[i]);
  }
  void tmp;
  return out.length >= 4 ? out : ring;
}

export type CountryPolygons = Array<Array<Array<[number, number]>>>;

/** Decode + simplify all country polygons in one pass, ready for canvas fill. */
export function loadCountryRings(toleranceDeg = 0.08): CountryPolygons {
  const polys = decodeCountryPolygons();
  return polys.map((p) => p.rings.map((r) => simplifyRing(r, toleranceDeg)));
}

/** Load the NASA Blue Marble image as an async HTMLImageElement (bundled asset). */
export function loadBlueMarbleImage(): Promise<HTMLImageElement | null> {
  return new Promise((resolve) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => resolve(null);
    img.src = blueMarbleUrl;
  });
}
