/**
 * ICON-D2's own triangles, laid on a regular grid.
 *
 * Open-Meteo publishes the model as one row of cells in DWD's numbering, which
 * neither the raster nor the particles can sample. The bundled table, made by
 * `scripts/icon-d2-cells.mjs`, names the nearest cell for each grid point.
 */

import cellsUrl from "./iconD2Cells.bin?url";

/** The regular grid the model is read onto; about the model's own 2 km spacing. */
export const GRID = {
  lonMin: -3.94,
  latMin: 43.18,
  dx: 0.02,
  dy: 0.02,
  nx: 1215,
  ny: 746,
} as const;

/** Cells in the model's row. Another number means DWD changed the grid, and the table is void. */
export const MODEL_CELLS = 542_040;

/** Undoes the script's encoding: zigzagged differences along each row, in three byte planes. */
export function decodeCells(planes: Uint8Array, nx: number): Int32Array {
  const count = planes.length / 3;
  const cells = new Int32Array(count);
  for (let at = 0; at < count; at++) {
    const zigzag =
      (planes[at] ?? 0) | ((planes[count + at] ?? 0) << 8) | ((planes[2 * count + at] ?? 0) << 16);
    const difference = (zigzag >>> 1) ^ -(zigzag & 1);
    cells[at] = difference + (at % nx === 0 ? 0 : (cells[at - 1] ?? 0));
  }

  return cells;
}

async function fetchCells(): Promise<Int32Array> {
  const response = await fetch(cellsUrl);
  if (!response.ok || !response.body) {
    throw new Error(`the grid table answered ${response.status}`);
  }
  const planes = await new Response(
    response.body.pipeThrough(new DecompressionStream("gzip")),
  ).arrayBuffer();
  if (planes.byteLength !== GRID.nx * GRID.ny * 3) {
    throw new Error("the grid table has the wrong size");
  }

  return decodeCells(new Uint8Array(planes), GRID.nx);
}

let held: Promise<Int32Array> | null = null;

/** The model cell nearest each grid point, row-major from the south-west; -1 outside the model. */
export function gridCells(): Promise<Int32Array> {
  if (!held) {
    held = fetchCells();
    // A failed download is forgotten, so the next read tries again.
    held.catch(() => {
      held = null;
    });
  }

  return held;
}
