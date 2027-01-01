/**
 * Regenerates the table that puts ICON-D2's own triangles on a regular grid.
 *
 * Open-Meteo publishes the model as one row of cells in the order DWD numbers
 * them, and where each lies only in a separate 3 MB file. The table names the
 * nearest cell for every point of the grid in `src/api/iconD2Grid.ts`.
 *
 * Run by hand — `node scripts/icon-d2-cells.mjs` — and commit what it writes.
 * It changes only when DWD moves the model to another grid, which the reader
 * notices by the number of cells.
 */

import { writeFile } from "node:fs/promises";
import process from "node:process";
import { gzipSync } from "node:zlib";
import { LruBlockCache, OmDataType, OmHttpBackendPool } from "@openmeteo/file-reader";

const COORDINATES =
  "https://openmeteo.s3.amazonaws.com/data/dwd_icon_d2_native/static/coordinates.om";
const OUTPUT = new URL("../src/api/iconD2Cells.bin", import.meta.url);

// Both as in src/api/iconD2Grid.ts.
const GRID = { lonMin: -3.94, latMin: 43.18, dx: 0.02, dy: 0.02, nx: 1215, ny: 746 };
const CELLS = 542_040;

/** A point further than this from every cell centre lies outside the model. */
const REACH_KM = 2;
const KM_PER_DEGREE = 111.2;
/** Search buckets, in degrees; wider than the reach in both directions. */
const BUCKET = 0.04;

async function readCentres() {
  const pool = new OmHttpBackendPool();

  return pool.withReader(COORDINATES, new LruBlockCache(256 * 1024, 64), (root) =>
    Promise.all(
      ["lat", "lon"].map(async (name) => {
        const variable = await root.getChildByName(name);
        const size = variable.getDimensions().join("x");
        if (size !== `1x${CELLS}`) {
          throw new Error(`${name} is ${size}, not 1x${CELLS}: the model moved to another grid`);
        }

        return variable.read({
          type: OmDataType.FloatArray,
          ranges: [
            { start: 0, end: 1 },
            { start: 0, end: CELLS },
          ],
        });
      }),
    ),
  );
}

function nearestCells(lat, lon) {
  const bucket = (degrees) => Math.floor(degrees / BUCKET);
  const key = (row, column) => row * 10_000 + column;
  const buckets = new Map();
  for (let cell = 0; cell < CELLS; cell++) {
    const at = key(bucket(lat[cell]), bucket(lon[cell]));
    const held = buckets.get(at);
    held ? held.push(cell) : buckets.set(at, [cell]);
  }

  const cells = new Int32Array(GRID.nx * GRID.ny).fill(-1);
  for (let iy = 0; iy < GRID.ny; iy++) {
    const latitude = GRID.latMin + iy * GRID.dy;
    const cosLat = Math.cos((latitude * Math.PI) / 180);
    for (let ix = 0; ix < GRID.nx; ix++) {
      const longitude = GRID.lonMin + ix * GRID.dx;
      let best = (REACH_KM / KM_PER_DEGREE) ** 2;
      // Stepped by index: grid points lie on bucket edges, where adding a
      // bucket's width to the coordinate can round past the neighbour.
      for (const down of [-1, 0, 1]) {
        for (const across of [-1, 0, 1]) {
          const near = key(bucket(latitude) + down, bucket(longitude) + across);
          for (const cell of buckets.get(near) ?? []) {
            const distance =
              (lat[cell] - latitude) ** 2 + ((lon[cell] - longitude) * cosLat) ** 2;
            if (distance < best) {
              best = distance;
              cells[iy * GRID.nx + ix] = cell;
            }
          }
        }
      }
    }
  }

  return cells;
}

/** Zigzagged differences along each row, as three byte planes: what `decodeCells` undoes. */
function encode(cells) {
  const planes = new Uint8Array(cells.length * 3);
  for (let at = 0; at < cells.length; at++) {
    const difference = cells[at] - (at % GRID.nx === 0 ? 0 : cells[at - 1]);
    const zigzag = (difference << 1) ^ (difference >> 31);
    for (let plane = 0; plane < 3; plane++) {
      planes[plane * cells.length + at] = zigzag >>> (8 * plane);
    }
  }

  return gzipSync(planes, { level: 9 });
}

const [lat, lon] = await readCentres();
const cells = nearestCells(lat, lon);
const inside = cells.reduce((count, cell) => count + (cell >= 0 ? 1 : 0), 0);
const file = encode(cells);
await writeFile(OUTPUT, file);
process.stdout.write(`${inside} of ${cells.length} points inside the model, ${file.length} bytes\n`);
