/**
 * The planner's map: what a press, a drag and a hover on it do to the plan.
 *
 * Nothing here saves, so the library the other tests read stays as it was;
 * saving and publishing a plan is in `mutations.spec.ts`. The demo routes these
 * plans along straight lines, so a moved waypoint always changes the distance.
 */

import type { Page } from "@playwright/test";
import { changedPixels, expect, mapRegion, settleMap, test, waypointMarker } from "./fixtures";

/** A blank plan opens on the rider's own position, far from any demo route. */
test.use({
  permissions: ["geolocation"],
  geolocation: { latitude: 48.8566, longitude: 2.3522 },
});

/** Clicks the map at a share of its width and height. */
async function clickMap(page: Page, x: number, y: number): Promise<void> {
  const box = await mapRegion(page).boundingBox();
  if (!box) {
    throw new Error("the planner's map has no bounding box");
  }
  await page.mouse.click(box.x + box.width * x, box.y + box.height * y);
}

test("a plan is drawn, reshaped and read on the map", async ({ offlinePage: page }) => {
  const rows = page.getByRole("list", { name: "Waypoints" }).getByRole("listitem");
  const summary = page.getByRole("status", { name: "Planned route summary" });
  const changesRoute = async (change: () => Promise<void>) => {
    const before = await summary.textContent();
    await change();
    await expect(summary).not.toHaveText(before ?? "");
  };

  await page.goto("/plan");
  await settleMap(page);

  await test.step("a click adds a waypoint, and a second one a route", async () => {
    await clickMap(page, 0.3, 0.7);
    await expect(waypointMarker(page, "Start waypoint")).toBeVisible();
    await clickMap(page, 0.7, 0.7);
    await expect(summary).toBeVisible();
    await settleMap(page);
    await changesRoute(() => clickMap(page, 0.5, 0.4));
    await expect(rows).toHaveCount(3);
  });

  await test.step("a click on a marker adds nothing", async () => {
    await waypointMarker(page, "Waypoint 2").click();
    await expect(rows).toHaveCount(3);
  });

  await test.step("dragging a marker moves it and routes again", async () => {
    const marker = waypointMarker(page, "Waypoint 2");
    const from = await marker.boundingBox();
    if (!from) {
      throw new Error("the waypoint's marker has no bounding box");
    }
    const centre = { x: from.x + from.width / 2, y: from.y + from.height / 2 };

    await changesRoute(async () => {
      await page.mouse.move(centre.x, centre.y);
      await page.mouse.down();
      await page.mouse.move(centre.x + 60, centre.y - 60, { steps: 5 });
      await page.mouse.up();
    });

    const to = await marker.boundingBox();
    expect((to?.x ?? 0) - from.x).toBeCloseTo(60, -1);
    await expect(rows).toHaveCount(3);
  });

  await test.step("reversing swaps the ends, and reordering redraws the line", async () => {
    const start = await waypointMarker(page, "Start waypoint").boundingBox();
    await page.getByRole("button", { name: "Reverse" }).click();
    await expect
      .poll(async () => (await waypointMarker(page, "Finish waypoint").boundingBox())?.x)
      .toBeCloseTo(start?.x ?? 0, 0);

    const before = await settleMap(page);
    await changesRoute(async () => {
      const up = page.getByRole("button", { name: "Move Finish waypoint up" });
      await up.focus();
      await up.press("Enter");
    });
    expect(await changedPixels(page, before, await settleMap(page))).toBeGreaterThan(300);
  });

  await test.step("a folded run lights its stretch above the route, after edits too", async () => {
    for (const x of [0.35, 0.4, 0.45, 0.55, 0.6, 0.65]) {
      await clickMap(page, x, 0.8);
    }
    await expect(rows.filter({ hasText: "more waypoints" })).toHaveCount(1);
    await expect(rows.filter({ hasText: /more waypoints · / })).toHaveCount(1);
    await page.mouse.move(0, 0);
    const unlit = await settleMap(page);

    await page.getByRole("button", { name: /more waypoints/ }).hover();
    // About 4,000 pixels above the route; under it, only the edges that show, about 1,300.
    await expect
      .poll(async () => changedPixels(page, unlit, await settleMap(page)))
      .toBeGreaterThan(2_500);
  });
});

test.describe("without a location", () => {
  test.use({ permissions: [] });

  test("a view chosen with the zoom button survives folding the elevation panel", async ({
    offlinePage: page,
  }) => {
    await page.route("**/v1/settings", async (route) => {
      const response = await route.fetch();
      const settings = await response.json();
      settings.surface.regions = ["europe/germany/baden-wuerttemberg"];
      await route.fulfill({ response, json: settings });
    });
    const scale = page.locator(".maplibregl-ctrl-scale");
    await page.goto("/plan");
    // The region fills the map, where a world map's scale reads thousands.
    await expect(scale).toHaveText("30 km");
    await settleMap(page);

    await page.getByRole("button", { name: "Zoom in" }).click();
    await expect(scale).not.toHaveText("30 km");
    await settleMap(page);
    const chosen = await scale.innerText();

    await page.getByRole("button", { name: "Hide the route detail" }).click();
    await settleMap(page);
    await expect(scale).toHaveText(chosen);
  });
});
