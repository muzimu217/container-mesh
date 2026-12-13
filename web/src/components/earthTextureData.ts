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
 * transform, per the TopoJSON spec) so no extra runtime dependency is needed.
 */

import countriesTopoJson from '../assets/countries-50m.json';
import blueMarbleUrl from '../assets/earth-blue-marble.jpg';

// ---------------------------------------------------------------------------
// Minimal TopoJSON decoding (spec: https://github.com/topojson/topojson-specification)
// ---------------------------------------------------------------------------

interface TopoTransform {
  scale: [number, number];
  translate: [number, number];
}

interface TopoTopology {
  type: 'Topology';
  transform?: TopoTransform;
  arcs: number[][][];
  objects: Record<string, unknown>;
}

interface DecodedPolygon {
  /** One ring = list of [lng, lat]. First ring exterior, rest holes. */
  rings: Array<Array<[number, number]>>;
}

/**
 * Decode a TopoJSON arc into absolute coordinates. Arcs are delta-encoded
 * quantized integers; with no transform they are already in degrees.
 */
function decodeArc(topo: TopoTopology, arcIndex: number): Array<[number, number]> {
  const raw = topo.arcs[arcIndex];
  const t = topo.transform;
  let x = 0;
  let y = 0;
  const out: Array<[number, number]> = [];
  for (const p of raw) {
    if (t) {
      x += p[0];
      y += p[1];
      out.push([x * t.scale[0] + t.translate[0], y * t.scale[1] + t.translate[1]]);
    } else {
      x += p[0];
      y += p[1];
      out.push([x, y]);
    }
  }
  return out;
}

/** Resolve a possibly-reversed arc reference (negative index = reversed arc). */
function resolveArc(topo: TopoTopology, index: number): Array<[number, number]> {
  const pts = decodeArc(topo, Math.abs(index));
  return index < 0 ? pts.slice().reverse() : pts;
}

/** Stitch the arc list of one ring into a continuous closed coordinate ring. */
function stitchRing(topo: TopoTopology, arcIdxs: number[]): Array<[number, number]> {
  const ring: Array<[number, number]> = [];
  for (const idx of arcIdxs) {
    const pts = resolveArc(topo, idx);
    // Skip the duplicated join point between consecutive arcs.
    for (let i = ring.length > 0 ? 1 : 0; i < pts.length; i++) {
      ring.push(pts[i]);
    }
  }
  return ring;
}

/** Decode a Polygon/MultiPolygon geometry into a list of polygons. */
function decodeGeometry(topo: TopoTopology, geom: any): DecodedPolygon[] {
  if (!geom) return [];
  switch (geom.type) {
    case 'Polygon':
      return [{ rings: geom.arcs.map((a: number[]) => stitchRing(topo, a)) }];
    case 'MultiPolygon':
      return geom.arcs.map((poly: number[][]) => ({
        rings: poly.map((a: number[]) => stitchRing(topo, a)),
      }));
    default:
      return [];
  }
}

export function decodeCountryPolygons(): DecodedPolygon[] {
  const topo = countriesTopoJson as unknown as TopoTopology;
  const geometries = (topo.objects.countries as any).geometries as any[];
  const polys: DecodedPolygon[] = [];
  for (const g of geometries) {
    polys.push(...decodeGeometry(topo, g));
  }
  return polys;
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
