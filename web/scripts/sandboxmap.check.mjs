#!/usr/bin/env node
// Checks that the sandbox slab's devices stand on the ground their location
// names. Runs on Node's own TypeScript support: no test runner, no bundler.
//
//   node web/scripts/sandboxmap.check.mjs
//
// The slab is a map. A device is placed by labMapPosition(), and the map
// under it is painted by mapCanvasPoint() onto a texture that the floor plane
// shows. For each location the two have to give the same point on the slab —
// and a degree of longitude and a degree of latitude have to cover the same
// distance, or the continents are stretched.
//
// THE MUTATION THAT MAKES THIS RED: in sandboxMap.ts spread the map over the
// whole canvas (mapCanvasPoint without the band) and keep the devices at
// ±13 / ±8 world units. That is what the slab did before this check existed:
// the 2:1 map filled a 42×42 square while the devices used a 26×16 frame, so
// the device labelled Frankfurt stood on the Sahara and the one labelled
// Sydney stood in the Indian Ocean.
import { SLAB_SIZE, labMapPosition, mapCanvasPoint, slabWorldPoint } from '../src/components/sandboxMap.ts';

let failed = 0;
const fail = (what, detail) => {
  failed++;
  console.log(`FAIL ${what}: ${detail}`);
};

// The canvas is square because the slab is; the map keeps its own aspect.
const W = 2048;
const H = 2048;

const places = [
  ['Shenzhen', 22.54, 114.06],
  ['Frankfurt', 50.11, 8.68],
  ['São Paulo', -23.55, -46.63],
  ['New York', 40.71, -74.01],
  ['Sydney', -33.87, 151.21],
  ['the equator and the prime meridian', 0, 0],
  ['the north-east corner', 89.9, 179.9],
  ['the south-west corner', -89.9, -179.9],
];

for (const [name, lat, lng] of places) {
  const [px, py] = mapCanvasPoint(lat, lng, W, H);
  const [wx, wz] = slabWorldPoint(px, py, W, H);
  const [dx, , dz] = labMapPosition(lat, lng);
  const gap = Math.max(Math.abs(wx - dx), Math.abs(wz - dz));
  if (gap > 1e-9) {
    fail(`the map and the device disagree at ${name}`, `map (${wx.toFixed(3)}, ${wz.toFixed(3)}) vs device (${dx.toFixed(3)}, ${dz.toFixed(3)}), ${gap.toFixed(3)} units apart`);
  }
}

// Ten degrees are ten degrees: the same distance east-west and north-south.
const perTenLng = labMapPosition(0, 10)[0] - labMapPosition(0, 0)[0];
const perTenLat = labMapPosition(0, 0)[2] - labMapPosition(10, 0)[2];
if (Math.abs(perTenLng - perTenLat) > 1e-9) {
  fail('ten degrees of longitude and latitude cover different distances', `${perTenLng.toFixed(4)} vs ${perTenLat.toFixed(4)} units`);
}

const pxPerTenLng = mapCanvasPoint(0, 10, W, H)[0] - mapCanvasPoint(0, 0, W, H)[0];
const pxPerTenLat = mapCanvasPoint(0, 0, W, H)[1] - mapCanvasPoint(10, 0, W, H)[1];
if (Math.abs(pxPerTenLng - pxPerTenLat) > 1e-9) {
  fail('the map is painted stretched', `${pxPerTenLng.toFixed(2)} px per 10° of longitude vs ${pxPerTenLat.toFixed(2)} px per 10° of latitude`);
}

// The whole slab is covered: a corner of the texture is a corner of the slab.
const [cx, cz] = slabWorldPoint(0, 0, W, H);
if (Math.abs(cx + SLAB_SIZE / 2) > 1e-9 || Math.abs(cz + SLAB_SIZE / 2) > 1e-9) {
  fail('the texture does not cover the slab', `pixel (0,0) lands at (${cx}, ${cz})`);
}

if (failed) {
  console.log(`sandbox map: ${failed} check(s) failed`);
  process.exit(1);
}
console.log(`sandbox map: devices and floor agree at ${places.length} places; 10° = ${perTenLng.toFixed(4)} units both ways`);
