/**
 * What a phone's width does to the pages that carry the most controls: nothing
 * runs off an edge, and nothing lies over something else. jsdom lays nothing out.
 */

import type { Locator, Page } from "@playwright/test";
import {
  expect,
  mapRegion,
  openRoute,
  paletteSearch,
  settleMap,
  test,
  waypointMarker,
} from "./fixtures";

const WIDTH = 393;
/** iPhones held sideways, and what iOS keeps free on either side of each for its camera. */
const SIDEWAYS = [
  [667, 375, 0],
  [812, 375, 50],
  [852, 393, 59],
  [932, 430, 59],
] as const;
const CLIMB_ROUTE = { provider: "veloplanner", sourceRouteId: 4102, stageOrder: 1 };

async function box(locator: Locator) {
  const found = await locator.boundingBox();
  if (!found) {
    throw new Error(`${locator} has no bounding box`);
  }
  return found;
}

async function expectWithin(locator: Locator, width: number): Promise<void> {
  const { x, width: own } = await box(locator);
  expect(x).toBeGreaterThanOrEqual(0);
  expect(x + own).toBeLessThanOrEqual(width);
}

async function withCamera(page: Page, side: number): Promise<void> {
  const session = await page.context().newCDPSession(page);
  await session.send("Emulation.setSafeAreaInsetsOverride", {
    insets: { left: side, right: side, bottom: side === 0 ? 0 : 21 },
  });
}

/** Turns on the place search, which the demo has no provider for. */
async function withPlaceSearch(page: Page): Promise<void> {
  await page.route("**/v1/webui/config", async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ response: answer, json: { ...(await answer.json()), placeNames: true } });
  });
  await page.route("**/v1/places/**", (route) => route.fulfill({ status: 404, json: {} }));
}

/** Three waypoints, so the plan turns once, at the second. */
async function placeCorner(page: Page): Promise<void> {
  await settleMap(page);
  const map = await box(mapRegion(page));
  for (const [x, y] of [
    [0.3, 0.6],
    [0.6, 0.6],
    [0.6, 0.4],
  ] as const) {
    await page.mouse.click(map.x + map.width * x, map.y + map.height * y);
  }
}

/** Neither end of the route may stand under the bar that names it. */
async function expectEndsClearOfBar(page: Page): Promise<void> {
  const bar = await box(page.locator("[data-slot=drawer-trigger]"));
  const ends = page.locator(".route-terminal");
  await expect(ends.first()).toBeVisible();
  for (const end of await ends.all()) {
    const { y, height } = await box(end);
    expect(y + height).toBeLessThanOrEqual(bar.y);
  }
}

test.describe("on a phone", () => {
  test.use({ viewport: { width: WIDTH, height: 659 }, hasTouch: true });

  test("a route's details keep every stop inside the drawer", async ({ offlinePage: page }) => {
    const { provider, sourceRouteId, stageOrder } = CLIMB_ROUTE;
    await openRoute(page, provider, sourceRouteId, stageOrder);
    const dock = page.getByRole("region", { name: "Route detail" });

    for (const tab of await dock.getByRole("tab").all()) {
      await expectWithin(tab, WIDTH);
    }

    await dock.getByRole("tab", { name: "Climbs" }).click();
    const climbs = dock.getByRole("tabpanel").getByRole("button");
    await expect(climbs.first()).toBeVisible();
    await expectWithin(climbs.first(), WIDTH);

    await dock.getByRole("tab", { name: "Forecast" }).click();
    const choices = dock.getByRole("group", { name: "Conditions washed along the route" });
    for (const choice of await choices.getByRole("button").all()) {
      await expectWithin(choice, WIDTH);
    }
  });

  for (const { stageOrder, sourceRouteId, width, height } of [
    { sourceRouteId: 4101, stageOrder: 1, width: WIDTH, height: 659 },
    { sourceRouteId: 4101, stageOrder: 3, width: WIDTH, height: 659 },
  ]) {
    test(`route ${sourceRouteId}/${stageOrder} starts and finishes clear of its bar at ${width} px`, async ({
      offlinePage: page,
    }) => {
      await page.setViewportSize({ width, height });
      await page.goto(`/routes/veloplanner/${sourceRouteId}/${stageOrder}`);
      await settleMap(page);
      await expectEndsClearOfBar(page);
    });
  }

  test("search shows a route's whole name", async ({ offlinePage: page }) => {
    await page.goto("/routes/veloplanner/4102/1");
    await paletteSearch(page);
    const name = page.getByText("Synthetic Rhine Traverse — Run to the border", { exact: true });
    await expect(name).toBeVisible();
    expect(await name.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);

    await name.evaluate((node) => node.replaceChildren("x".repeat(80)));
    await expectWithin(page.getByText("x".repeat(80)), WIDTH);
  });

  test("the weather message stands clear of the route's bar", async ({ offlinePage: page }) => {
    const { provider, sourceRouteId, stageOrder } = CLIMB_ROUTE;
    await page.route("**/v1/weather-grid/**", (route) => route.fulfill({ status: 500 }));
    await page.goto(`/routes/${provider}/${sourceRouteId}/${stageOrder}`);
    await settleMap(page);
    await page.getByRole("button", { name: "Show weather over the map" }).click();
    await page.getByRole("checkbox", { name: "Temperature" }).check();
    await page.keyboard.press("Escape");

    const message = await box(page.getByText("Weather could not be loaded").locator(".."));
    const bar = await box(page.locator("[data-slot=drawer-trigger]"));
    expect(message.x).toBeGreaterThanOrEqual(0);
    expect(message.x + message.width).toBeLessThanOrEqual(WIDTH);
    expect(message.y + message.height).toBeLessThanOrEqual(bar.y - 8);
  });

  test("the planner's place search leaves the map's controls free", async ({
    offlinePage: page,
  }) => {
    await withPlaceSearch(page);
    await page.goto("/plan");
    await settleMap(page);

    await expectWithin(page.getByRole("button", { name: "Search places" }), WIDTH);
    // A trial click fails where another element would take the press.
    await page.getByRole("button", { name: "Find my location" }).click({ trial: true });
    await page.getByRole("button", { name: "Avoid an area" }).click({ trial: true });

    const map = await box(mapRegion(page));
    await page.mouse.click(map.x + map.width * 0.3, map.y + map.height * 0.6);
    await expect(waypointMarker(page, "Start waypoint")).toBeVisible();
    await page.mouse.click(map.x + map.width * 0.7, map.y + map.height * 0.6);
    await expect(waypointMarker(page, "Finish waypoint")).toBeVisible();
    await page.getByRole("button", { name: "Plan a route" }).click();
    await expectWithin(page.getByRole("status", { name: "Planned route summary" }), WIDTH);
  });

  test("a turn pressed in the planner's list is shown on the map", async ({
    offlinePage: page,
  }) => {
    await page.goto("/plan");
    await placeCorner(page);
    await page.getByRole("button", { name: "Plan a route" }).click();
    await page.getByRole("button", { name: "Turn cues" }).click();
    await page.getByRole("button", { name: "Turns · 1" }).click();
    await page.getByRole("list", { name: "Turns" }).getByRole("button").click();

    const card = page.getByRole("region", { name: "Turn preview" });
    await expect(card).toContainText("onto Mill Lane");
    await expectWithin(card, WIDTH);
    const bar = await box(page.locator("[data-slot=drawer-trigger]"));
    const { y, height } = await box(card);
    expect(y + height).toBeLessThanOrEqual(bar.y);
    // Fails where the drawer still covers it.
    await card.getByRole("button", { name: "Close the turn preview" }).click({ trial: true });
    await expect(page.getByRole("list", { name: "Turns" })).toBeHidden();
    await expect(card.locator(":focus")).toHaveCount(1);

    await card.getByRole("button", { name: "Close the turn preview" }).click();
    await expect(page.getByRole("button", { name: "Plan a route" })).toBeFocused();
  });

  for (const [width, height, camera] of SIDEWAYS) {
    test(`a route's details stand beside its map at ${width} by ${height} px`, async ({
      offlinePage: page,
    }) => {
      await page.setViewportSize({ width, height });
      await withCamera(page, camera);
      await page.goto("/routes/veloplanner/4102/1");
      await settleMap(page);
      const column = page.getByRole("complementary", { name: "Route library controls" });
      const map = mapRegion(page);
      const edge = await box(column);
      expect((await box(map)).x).toBeGreaterThanOrEqual(edge.x + edge.width - 1);
      expect((await box(page.getByRole("region", { name: /Loop$/ }))).x).toBeGreaterThanOrEqual(
        camera,
      );
      await expectWithin(column.getByText("Mountainous"), edge.x + edge.width - 16);
      for (const end of await page.locator(".route-terminal").all()) {
        expect((await box(end)).x).toBeGreaterThanOrEqual(edge.x + edge.width);
        await expectWithin(end, width);
      }
      // A trial click fails where another element would take the press.
      await page.getByRole("button", { name: "Show weather over the map" }).click({ trial: true });
      await column.getByRole("tab", { name: "Climbs" }).click();
      await expect(column.getByRole("tabpanel").getByRole("button").first()).toBeVisible();

      await page.getByRole("button", { name: "Hide the panel" }).click();
      await expect(column).toBeHidden();
      await expect.poll(async () => (await box(map)).width).toBe(width);
      const show = page.getByRole("button", { name: "Show the panel" });
      expect((await box(show)).x).toBeGreaterThanOrEqual(camera);
      await show.click();
      await expect(column).toBeVisible();
    });

    test(`the planner's controls stay free beside its map at ${width} by ${height} px`, async ({
      offlinePage: page,
    }) => {
      await page.setViewportSize({ width, height });
      await withCamera(page, camera);
      await withPlaceSearch(page);
      await page.goto("/plan");
      await placeCorner(page);
      const message = page.getByText(/route updated/).locator("../..");
      await expect(message).toBeVisible();
      const over = await box(message);
      const tools = ["Undo", "Avoid an area", "Hide the panel", "Find my location"].map((name) =>
        page.getByRole("button", { name }),
      );
      for (const tool of [...tools, page.getByRole("button", { name: "Search places" })]) {
        const { x, y, width: wide, height: high } = await box(tool);
        const apart =
          x + wide <= over.x ||
          x >= over.x + over.width ||
          y + high <= over.y ||
          y >= over.y + over.height;
        expect(apart).toBe(true);
        await tool.click({ trial: true });
      }

      await page.getByRole("button", { name: "Hide the panel" }).click();
      const undo = page.getByRole("button", { name: "Undo" });
      await expect.poll(async () => (await box(undo)).x).toBeGreaterThanOrEqual(camera);
    });

    test(`a turn stands clear of its card on a phone held sideways at ${width} px`, async ({
      offlinePage: page,
    }) => {
      await page.setViewportSize({ width, height });
      await withCamera(page, camera);
      await page.goto("/plan");
      await placeCorner(page);
      await page.getByRole("button", { name: "Turn cues" }).click();
      await page.getByRole("button", { name: "Turns · 1" }).click();
      const row = page.getByRole("list", { name: "Turns" }).getByRole("button");
      await row.click();

      const card = page.getByRole("region", { name: "Turn preview" });
      const turn = page.getByRole("img", { name: "Waypoint 2", exact: true });
      const middle = async () => {
        const map = await box(mapRegion(page));
        return (await box(turn)).y + 12 - map.y - map.height / 2;
      };
      await expect.poll(middle).toBeCloseTo(-40, -0.5);
      const spot = await box(turn);
      const over = await box(card);
      expect(spot.y + spot.height).toBeLessThanOrEqual(over.y);
      const fold = await box(page.getByRole("button", { name: "Hide the panel" }));
      expect(fold.y + fold.height).toBeLessThanOrEqual(over.y);

      await card.getByRole("button", { name: "Close the turn preview" }).click();
      await expect(page.getByRole("region", { name: "Planned route" })).toBeVisible();
      await expect(row).toBeFocused();
    });
  }
});

test("the climbs table fits its dock on a laptop", async ({ offlinePage: page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const { provider, sourceRouteId, stageOrder } = CLIMB_ROUTE;
  await openRoute(page, provider, sourceRouteId, stageOrder);
  const dock = page.getByRole("region", { name: "Route detail" });
  const edge = await box(dock);

  for (const column of ["Best", "Last", "Starts"]) {
    await expectWithin(dock.getByText(column, { exact: true }), edge.x + edge.width);
  }
  const clipped = await dock
    .getByRole("listitem")
    .locator("span")
    .evaluateAll((cells) => cells.filter((cell) => cell.scrollWidth > cell.clientWidth).length);
  expect(clipped).toBe(0);
});

for (const width of [834, 960]) {
  test(`the climbs table leaves the chart's buttons free at ${width} px`, async ({
    offlinePage: page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const { provider, sourceRouteId, stageOrder } = CLIMB_ROUTE;
    await openRoute(page, provider, sourceRouteId, stageOrder);
    const dock = page.getByRole("region", { name: "Route detail" });

    // A trial click fails where the chart would take the press.
    await dock.getByRole("button", { name: /climbs/i }).click({ trial: true });
    await dock.getByRole("button", { name: "More about this" }).click({ trial: true });
    await expectWithin(dock.getByText("Starts", { exact: true }), (await box(dock)).x + width);
  });
}
