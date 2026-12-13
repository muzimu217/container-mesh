/**
 * Where things stand on the sandbox slab, as pure functions.
 *
 * The slab is a MAP seen from above: a device that reported a location stands
 * where that location is on the map. Two things have to agree for that to be
 * true — where the device is put (labMapPosition), and where the same
 * location is painted on the slab's texture (mapCanvasPoint, read back
 * through slabWorldPoint). They are kept side by side here, with no three.js
 * and no DOM, so that a check script can run them on Node and hold the two to
 * the same answer (web/scripts/sandboxmap.check.mjs).
 */

/** Side length of the slab, in world units. The floor plane is this square. */
export const SLAB_SIZE = 42;

/**
 * The map is a 2:1 sheet and the slab is a square, so the map keeps its own
 * aspect in a band across the middle of the slab instead of stretching to
 * fill it: the band is the middle half of the slab's depth, all of its width.
 * In texture terms it starts at v = MAP_BAND_TOP and spans MAP_BAND_HEIGHT.
 */
export const MAP_BAND_TOP = 0.25;
export const MAP_BAND_HEIGHT = 0.5;

/** Half-width of the world on the slab, west→east. */
export const LAB_MAP_HALF_WIDTH = SLAB_SIZE / 2;

/** Half-depth of the world on the slab, north→south. */
export const LAB_MAP_HALF_DEPTH = (SLAB_SIZE / 2) * MAP_BAND_HEIGHT;

/** Where a device with a reported location stands on the sandbox slab. */
export function labMapPosition(lat: number, lng: number): [number, number, number] {
  return [(lng / 180) * LAB_MAP_HALF_WIDTH, 0.22, -(lat / 90) * LAB_MAP_HALF_DEPTH];
}

/** Where a location is painted on the slab's texture, in pixels of a W×H canvas. */
export function mapCanvasPoint(lat: number, lng: number, W: number, H: number): [number, number] {
  return [((lng + 180) / 360) * W, (MAP_BAND_TOP + ((90 - lat) / 180) * MAP_BAND_HEIGHT) * H];
}

/**
 * Where a pixel of the slab's texture lands on the slab, in world units. The
 * plane lies flat with north at the far edge and west on the left, so the
 * texture's u runs with x and its v runs against z.
 */
export function slabWorldPoint(px: number, py: number, W: number, H: number): [number, number] {
  return [((px / W) - 0.5) * SLAB_SIZE, ((py / H) - 0.5) * SLAB_SIZE];
}
