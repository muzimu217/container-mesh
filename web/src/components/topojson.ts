/**
 * Minimal TopoJSON decoding (spec: https://github.com/topojson/topojson-specification).
 *
 * Pure and dependency-free on purpose: the product imports it for the globe,
 * and a check script runs it on Node against the bundled data
 * (web/scripts/topojson.check.mjs). It must not import the data file itself —
 * Node loads JSON only with an import attribute, and the caller already has it.
 */

export interface TopoTransform {
  scale: [number, number];
  translate: [number, number];
}

export interface TopoTopology {
  type: 'Topology';
  transform?: TopoTransform;
  arcs: number[][][];
  objects: Record<string, unknown>;
}

export interface DecodedPolygon {
  /** One ring = list of [lng, lat]. First ring exterior, rest holes. */
  rings: Array<Array<[number, number]>>;
}

// Decode a TopoJSON arc into absolute coordinates. Arcs are delta-encoded
// quantized integers; with no transform they are already in degrees.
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

// Resolve a possibly-reversed arc reference.
//
// A negative index is the ONE'S COMPLEMENT of the arc it names: -1 is arc 0
// reversed, -5 is arc 4. It is not a sign to drop. Reading it as the absolute
// value takes the NEXT arc every time a ring walks a border backwards, and
// stitches a stranger into the ring: the map then shows dozens of straight
// chords across the oceans, where coastlines should be.
function resolveArc(topo: TopoTopology, index: number): Array<[number, number]> {
  const pts = decodeArc(topo, index < 0 ? ~index : index);
  return index < 0 ? pts.slice().reverse() : pts;
}

// Stitch the arc list of one ring into a continuous closed coordinate ring.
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

// Decode a Polygon/MultiPolygon geometry into a list of polygons.
export function decodeGeometry(topo: TopoTopology, geom: any): DecodedPolygon[] {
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

/** Decode every polygon of one named object of the topology. */
export function decodeTopology(topo: TopoTopology, objectName: string): DecodedPolygon[] {
  const polys: DecodedPolygon[] = [];
  const object = topo.objects[objectName] as any;
  const geometries: any[] = object ? object.geometries ?? [object] : [];
  for (const g of geometries) {
    polys.push(...decodeGeometry(topo, g));
  }
  return polys;
}
