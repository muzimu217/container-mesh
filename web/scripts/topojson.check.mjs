#!/usr/bin/env node
// Checks the globe's TopoJSON decoder. Runs on Node's own TypeScript support:
// no test runner, no bundler.
//
//   node web/scripts/topojson.check.mjs
//
// Two things are checked, and they fail for different reasons:
//
//   1. a hand-built topology whose expected corners are written out below, so
//      the rule for a negative arc index is pinned on its own;
//   2. the bundled country data: every ring has to close. A ring stitched from
//      the wrong arcs ends somewhere else than where it started.
//
// THE MUTATION THAT MAKES THIS RED: in resolveArc (topojson.ts) read a
// negative index as `Math.abs(index)` instead of `~index`. That is what the
// decoder did before this check existed: every border a ring walks backwards
// took the arc after it, the fixture's second ring grew the wrong corner, and
// on the real data hundreds of rings were left open — the globe showed dozens
// of straight chords across the oceans where coastlines should have been.
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { decodeTopology } from '../src/components/topojson.ts';

const here = dirname(fileURLToPath(import.meta.url));
let failed = 0;

const fail = (what, detail) => {
  failed++;
  console.log(`  ✗ ${what}: ${detail}`);
};

// -- 1. the rule ------------------------------------------------------------
//
// Two countries sharing the edge P0-P1 (arc 0). The first walks it forwards;
// the second starts at P1 and walks the same arc BACKWARDS, which TopoJSON
// writes as -1 — the one's complement of 0.
const fixture = {
  type: 'Topology',
  arcs: [
    [[0, 0], [10, 0]],    // 0: P0 -> P1
    [[10, 0], [0, 10]],   // 1: P1 -> P2
    [[10, 10], [-10, 0]], // 2: P2 -> P3
    [[0, 10], [0, -10]],  // 3: P3 -> P0
    [[0, 0], [-8, 0]],    // 4: P0 -> X
    [[-8, 0], [0, 8]],    // 5: X -> Y
    [[-8, 8], [18, -8]],  // 6: Y -> P1
  ],
  objects: {
    countries: {
      type: 'GeometryCollection',
      geometries: [
        { type: 'Polygon', arcs: [[0, 1, 2, 3]] },
        { type: 'Polygon', arcs: [[-1, 4, 5, 6]] },
      ],
    },
  },
};

const fixtureRings = decodeTopology(fixture, 'countries').map((p) => p.rings[0]);
const expected = [
  [[0, 0], [10, 0], [10, 10], [0, 10], [0, 0]],
  [[10, 0], [0, 0], [-8, 0], [-8, 8], [10, 0]],
];
if (JSON.stringify(fixtureRings) !== JSON.stringify(expected)) {
  fail('a reversed arc reference', `decoded ${JSON.stringify(fixtureRings)}, want ${JSON.stringify(expected)}`);
} else {
  console.log('  ✓ a reversed arc reference names the one\'s complement of its arc');
}

// -- 2. the bundled data ----------------------------------------------------
const dataPath = join(here, '..', 'src', 'assets', 'countries-50m.json');
const topo = JSON.parse(readFileSync(dataPath, 'utf8'));
const polygons = decodeTopology(topo, 'countries');

let rings = 0;
let open = 0;
let firstOpen = '';
for (const polygon of polygons) {
  for (const ring of polygon.rings) {
    rings++;
    const [first, last] = [ring[0], ring[ring.length - 1]];
    if (!first || !last || first[0] !== last[0] || first[1] !== last[1]) {
      open++;
      if (!firstOpen) firstOpen = `${polygon.rings.indexOf(ring)}th ring of a polygon: starts ${JSON.stringify(first)}, ends ${JSON.stringify(last)}`;
    }
  }
}

if (polygons.length < 100) {
  fail('the country data', `decoded ${polygons.length} polygons; a world atlas has hundreds`);
} else if (rings === 0) {
  fail('the country data', 'decoded no rings at all');
} else if (open > 0) {
  fail('every ring closes', `${open} of ${rings} rings do not close (first: ${firstOpen})`);
} else {
  console.log(`  ✓ every ring closes: ${polygons.length} polygons, ${rings} rings`);
}

if (failed > 0) {
  console.log(`topojson check: ${failed} failed`);
  process.exit(1);
}
console.log('topojson check: ok');
