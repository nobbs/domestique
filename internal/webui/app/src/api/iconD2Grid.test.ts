// @vitest-environment node

import { readFile } from "node:fs/promises";
import path from "node:path";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { decodeCells, GRID, MODEL_CELLS } from "./iconD2Grid";

describe("decodeCells", () => {
  it("undoes the differences along each row, starting every row afresh", () => {
    // Two rows of two: [-1, 70000], [5, 3], as zigzagged differences.
    const zigzag = [1, 140_002, 10, 3];
    const planes = Uint8Array.from([0, 8, 16].flatMap((shift) => zigzag.map((z) => z >> shift)));

    expect(Array.from(decodeCells(planes, 2))).toEqual([-1, 70_000, 5, 3]);
  });
});

describe("gridCells", () => {
  const fetchMock = vi.fn<() => Promise<Response>>();
  let gridCells: typeof import("./iconD2Grid").gridCells;

  beforeEach(async () => {
    vi.resetModules();
    fetchMock.mockReset();
    vi.stubGlobal("fetch", fetchMock);
    ({ gridCells } = await import("./iconD2Grid"));
  });

  const table = async () => new Response(await readFile(path.resolve("src/api/iconD2Cells.bin")));

  it("reads the bundled table, every cell of it one the model has", async () => {
    fetchMock.mockImplementation(table);
    const cells = await gridCells();

    expect(cells).toHaveLength(GRID.nx * GRID.ny);
    expect(cells.every((cell) => cell >= -1 && cell < MODEL_CELLS)).toBe(true);
    // Frankfurt lies inside the model, the grid's south-west corner does not.
    const ix = Math.round((8.68 - GRID.lonMin) / GRID.dx);
    const iy = Math.round((50.11 - GRID.latMin) / GRID.dy);
    expect(cells[iy * GRID.nx + ix]).toBeGreaterThanOrEqual(0);
  });

  it("has no hole inside the model: no empty point between four that have a cell", async () => {
    fetchMock.mockImplementation(table);
    const cells = await gridCells();
    const around = [-1, 1, -GRID.nx, GRID.nx];
    const holes = cells.filter(
      (cell, at) => cell < 0 && around.every((step) => (cells[at + step] ?? -1) >= 0),
    );

    expect(holes).toHaveLength(0);
  });

  it("downloads the table once, and again only after a failure", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 503 }));
    await expect(gridCells()).rejects.toThrow(/503/);

    fetchMock.mockImplementation(table);
    await gridCells();
    await gridCells();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
