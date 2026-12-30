/**
 * One route: the map, the chart, and the two of them as one instrument.
 *
 * The interactions here are the reason this suite exists. Each of them spans a
 * real map, a real chart and the state they share, and each one ends in paint or
 * in layout, which is the part no jsdom test can see. What a control says and
 * remembers is asserted beside its component instead.
 */

import type { Locator, Page } from "@playwright/test";
import {
  callsTo,
  chooseStartTime,
  expect,
  expectGround,
  groundShot,
  mapRegion,
  openGround,
  openRoute,
  profileScrubber,
  routePanel,
  test,
} from "./fixtures";

/** A straight three-band route: the simplest ground to point at. */
const LINE_ROUTE = { provider: "veloplanner", sourceRouteId: 4101, stageOrder: 3 };
/** A hill route, whose climbs the service has worked out. */
const CLIMB_ROUTE = { provider: "veloplanner", sourceRouteId: 4101, stageOrder: 1 };
/** The loop, whose classification covers all six surface classes. */
const LOOP_ROUTE = { provider: "veloplanner", sourceRouteId: 4102, stageOrder: 1 };

function profile(page: Page): Locator {
  return profileScrubber(page).locator("..");
}

/**
 * A point on the straight route's line: its midpoint is the centre of the bounds
 * the camera fitted into the ground no panel stands on.
 */
async function pointOnLine(page: Page): Promise<{ x: number; y: number }> {
  const { x, y, width, height } = await openGround(page);

  return { x: x + width / 2, y: y + height / 2 };
}

test("a route draws its geometry, and picking a surface class repaints it", async ({
  offlinePage: page,
  apiCalls,
}) => {
  const { provider, sourceRouteId, stageOrder } = LOOP_ROUTE;
  await openRoute(page, provider, sourceRouteId, stageOrder);

  await expect(page.getByRole("region", { name: "Synthetic Kaiserstuhl Loop" })).toContainText(
    "km",
  );
  // What the map says to a reader who cannot see it.
  await expect(mapRegion(page)).toContainText("Starts and finishes");
  // The scale only has a distance to print once the camera has a zoom, so this
  // is the map reporting that it really rendered.
  await expect(page.locator(".maplibregl-ctrl-scale")).toContainText(/\d/);
  await expect(page.getByRole("img", { name: /^Elevation profile of / })).toBeVisible();
  const geometry = `/v1/providers/${provider}/sourceRoutes/${sourceRouteId}/routes/${stageOrder}/geometry`;
  expect(callsTo(apiCalls, "GET", geometry).map((call) => call.status)).toContain(200);

  const before = await groundShot(page);
  const gravel = page
    .getByRole("list", { name: "Surface classes" })
    .getByRole("button", { name: /^Gravel/ });
  await gravel.click();

  await expect(gravel).toHaveAttribute("aria-pressed", "true");
  // Picking a class also frames its first stretch in the shared zoom window.
  await expect(page.getByLabel("Elevation summary")).toContainText("km shown");
  await expectGround(page, before, { by: "more", than: 200 });

  // A second press steps along the class rather than letting go of it.
  await gravel.click();
  await expect(gravel).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Elevation summary")).toContainText("km shown");

  // Alt-click is what gives the whole route back.
  await gravel.click({ modifiers: ["Alt"] });
  await expect(gravel).toHaveAttribute("aria-pressed", "false");
  await expect(page.getByLabel("Elevation summary")).not.toContainText("km shown");
});

test("a stretch dragged on the chart or on the map zooms both, and Escape leaves it", async ({
  offlinePage: page,
}) => {
  await openRoute(page, LINE_ROUTE.provider, LINE_ROUTE.sourceRouteId, LINE_ROUTE.stageOrder);
  const chart = profile(page);
  const summary = page.getByLabel("Elevation summary");

  await test.step("on the chart", async () => {
    const box = await chart.boundingBox();
    if (!box) {
      throw new Error("the chart has no bounding box");
    }
    const y = box.y + box.height / 2;
    await page.mouse.move(box.x + box.width * 0.3, y);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.6, y, { steps: 8 });
    await page.mouse.up();

    await expect(chart).toHaveAttribute("data-zoomed", "true");
    await expect(summary).toContainText("km shown");

    await page.keyboard.press("Escape");
    await expect(chart).not.toHaveAttribute("data-zoomed", "true");
    await expect(summary).not.toContainText("km shown");
  });

  // Beginning on the line is what tells a selection from a pan.
  await test.step("on the map", async () => {
    await groundShot(page);
    const { x, y } = await pointOnLine(page);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 120, y + 40, { steps: 10 });
    await page.mouse.up();

    await expect(summary).toContainText("km shown");
    await expect(chart).toHaveAttribute("data-zoomed", "true");

    await page.keyboard.press("Escape");
    await expect(summary).not.toContainText("km shown");
  });
});

/*
 * The reason the tooltip exists: folding the profile away is exactly when a
 * reader wants the map to itself, and before this it left a hover with a dot
 * and no numbers at all.
 */
test("hovering the route labels the position while the profile is folded away", async ({
  offlinePage: page,
}) => {
  await openRoute(page, LINE_ROUTE.provider, LINE_ROUTE.sourceRouteId, LINE_ROUTE.stageOrder);

  // Folded from the keyboard below, so the mouse itself never leaves the map: a
  // click would move it to the button and report the `mouseout` this survives.
  const { x, y } = await pointOnLine(page);
  await page.mouse.move(x, y);
  // Proof the point really is on the line, before the readout it would have
  // shown this on is folded away.
  await expect(profileScrubber(page)).toHaveAttribute("aria-valuetext", /percent/);

  const collapse = page.getByRole("button", { name: "Hide the route detail" });
  await collapse.focus();
  await collapse.press("Enter");
  await expect(page.getByRole("img", { name: /^Elevation profile of / })).toBeHidden();

  // How far along, how high, how steep — the distance still to ride is the bar
  // under them rather than a second figure beside them.
  const tooltip = page.locator(".route-position-tooltip");
  await expect(tooltip).toBeVisible();
  await expect(tooltip).toContainText(/\d/);
  await expect(tooltip).toContainText("%");
  // The stage's one classified band, named from the same styles the key uses.
  await expect(tooltip).toContainText("Asphalt");

  // Moving onto the panel takes the pointer off the map, the same way leaving
  // the canvas through `mouseout` does.
  const foldedPanel = await routePanel(page).boundingBox();
  expect(foldedPanel).not.toBeNull();
  if (foldedPanel) {
    await page.mouse.move(
      foldedPanel.x + foldedPanel.width / 2,
      foldedPanel.y + foldedPanel.height / 2,
    );
  }
  await expect(tooltip).toBeHidden();
});

/*
 * The strip once shipped measuring nothing, drawing itself at the fallback width
 * and stretching that over the card, which reads as a strip until you notice the
 * rain sitting a kilometre from the climb it falls on.
 */
test("the dock lists the climbs until they are folded, and plots the forecast at the profile's width", async ({
  offlinePage: page,
  apiCalls,
}) => {
  const { provider, sourceRouteId, stageOrder } = CLIMB_ROUTE;
  await chooseStartTime(page);
  await openRoute(page, provider, sourceRouteId, stageOrder);

  const dock = page.getByRole("region", { name: "Route detail" });
  const fold = dock.getByRole("button", { name: /^Hide \d+ climbs?$/ });
  await expect(fold).toBeVisible();
  await expect(dock.getByRole("listitem").first()).toContainText(/\d/);
  const answered = `/v1/providers/${provider}/sourceRoutes/${sourceRouteId}/routes/${stageOrder}/climbs`;
  expect(callsTo(apiCalls, "GET", answered).map((call) => call.status)).toContain(200);

  // Folded, the climbs give the profile the whole dock, which the strip always has.
  await fold.click();
  await expect(dock.getByRole("listitem")).toHaveCount(0);
  const chart = await page.getByRole("img", { name: /^Elevation profile of / }).boundingBox();
  await page.getByRole("tab", { name: "Forecast" }).click();
  const strip = page.getByRole("group", { name: /^Forecast along the way/ });
  await expect(strip).toBeVisible();

  expect(chart?.width).toBeGreaterThan(0);
  expect(Math.round((await strip.boundingBox())?.width ?? 0)).toBe(Math.round(chart?.width ?? -1));
});
