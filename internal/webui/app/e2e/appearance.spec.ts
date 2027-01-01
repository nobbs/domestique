/**
 * How the page looks: the colour scheme it follows, and a viewport narrow enough
 * to make it choose.
 *
 * Both are decisions the UI makes in CSS and in the basemap it loads, and neither
 * survives a jsdom test: `prefers-color-scheme` there is whatever the harness
 * stubs, and a layout with no layout engine behind it has no columns to count.
 */

import type { Page } from "@playwright/test";
import {
  expect,
  expectGround,
  followAccount,
  groundShot,
  mapRegion,
  openRoute,
  openWorkspace,
  profileScrubber,
  test,
  visitRoute,
} from "./fixtures";

const LOOP_ROUTE = { provider: "veloplanner", sourceRouteId: 4102, stageOrder: 1 };

/** `--base` in the light palette, from the custom properties in index.css. */
const LIGHT_SURFACE = "rgb(244, 243, 240)";
/** The dark one, which the same file switches to at the media query. */
const DARK_SURFACE = "rgb(28, 27, 25)";

/** Pixels of the ground shot, far more than the route and its markers cover. */
const MOST_OF_THE_GROUND = 50_000;

function backgroundOfBody(page: Page): Promise<string> {
  return page.evaluate(() => getComputedStyle(document.body).backgroundColor);
}

test("the page and its map follow the system's colour scheme until the reader picks one", async ({
  offlinePage: page,
  basemapRequests,
}) => {
  const askedForDark = () => basemapRequests.some((url) => url.includes("dark"));
  await openRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);

  expect(await backgroundOfBody(page)).toBe(LIGHT_SURFACE);
  expect(basemapRequests.length).toBeGreaterThan(0);
  expect(askedForDark()).toBe(false);
  const light = await groundShot(page);

  await test.step("the system turns dark", async () => {
    await page.emulateMedia({ colorScheme: "dark" });

    await expect.poll(() => backgroundOfBody(page)).toBe(DARK_SURFACE);
    // The basemap cannot follow the media query in CSS: the dark one is another
    // document, and the ground it paints is most of the map.
    await expect.poll(askedForDark).toBe(true);
    await expectGround(page, light, { by: "more", than: MOST_OF_THE_GROUND });
  });

  await test.step("a pick outranks the system", async () => {
    await page.emulateMedia({ colorScheme: "light" });
    await expect.poll(() => backgroundOfBody(page)).toBe(LIGHT_SURFACE);
    await expectGround(page, light, { by: "fewer", than: MOST_OF_THE_GROUND });

    // The toggle steps from system to light to dark.
    await page.getByRole("button", { name: /^Theme: / }).click();
    await page.getByRole("button", { name: /^Theme: / }).click();
    await expect.poll(() => backgroundOfBody(page)).toBe(DARK_SURFACE);
    await expectGround(page, light, { by: "more", than: MOST_OF_THE_GROUND });
  });

  await test.step("and holds on another page and after a reload", async () => {
    await followAccount(page);
    await expect(
      page.getByRole("button", { name: "Theme: dark. Switch to system." }),
    ).toBeVisible();
    expect(await backgroundOfBody(page)).toBe(DARK_SURFACE);

    await page.reload();
    await expect.poll(() => backgroundOfBody(page)).toBe(DARK_SURFACE);
  });
});

test.describe("on a narrow viewport", () => {
  test.use({ viewport: { width: 375, height: 667 } });

  test("the route's panel becomes a drawer over a map that keeps the page", async ({
    offlinePage: page,
  }) => {
    await visitRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);

    // The destinations fold into a menu so that this one keeps its place.
    await expect(page.getByRole("button", { name: /^Theme: / })).toBeInViewport({ ratio: 1 });

    await openWorkspace(page);
    const drawer = page.getByRole("dialog", { name: "Route details" });
    await expect(drawer).toBeVisible();
    const panel = await drawer.boundingBox();
    const map = await mapRegion(page).boundingBox();
    expect(panel?.width).toBeLessThan(384);
    expect((panel?.x ?? 0) + (panel?.width ?? 0)).toBeLessThanOrEqual(375);
    expect(map?.width).toBeLessThanOrEqual(375);
    expect(map?.height).toBeGreaterThan(120);
    await expect(page.getByRole("img", { name: /^Elevation profile of / })).toBeVisible();
    await expect(profileScrubber(page)).toBeVisible();

    // The drawer is registry output and asks for `select-text` on its content.
    // index.css overrules it, and what wins is decided by the cascade.
    const content = page.locator('[data-slot="drawer-content"]');
    expect(await content.evaluate((node) => getComputedStyle(node).userSelect)).toBe("none");
  });

  test("every admin tab fits, and the open one shows its name", async ({ offlinePage: page }) => {
    await page.goto("/admin/tokens");
    const tabs = page.getByRole("tablist", { name: "Admin sections" }).getByRole("tab");
    await expect(tabs).toHaveCount(6);
    for (const tab of await tabs.all()) {
      await expect(tab).toBeInViewport({ ratio: 1 });
    }
    const width = async (name: string) =>
      (await page.getByRole("tab", { name }).boundingBox())?.width ?? 0;
    expect(await width("API tokens")).toBeGreaterThan(80);
    expect(await width("Tasks")).toBeLessThan(50);
  });
});
