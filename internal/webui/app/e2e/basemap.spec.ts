/**
 * Choosing the ground a route's page is drawn on.
 *
 * That a radio is checked and a name announced a jsdom test already covers. What
 * only a browser can show is that pressing it makes MapLibre load the other
 * provider's style and paint it, and that the pick outlives the page.
 *
 * The harness adds one isolated style to the demo's public ones, so a choice can
 * be proven without reaching a tile provider. Opening the chooser loads every
 * configured style for its previews, so a request alone stops meaning the map
 * went and fetched it once the list is open; the painted ground still does.
 */

import { SECOND_BASEMAP_MARKER, SECOND_BASEMAP_NAME } from "./basemap";
import { changedPixels, expect, groundShot, openRoute, test } from "./fixtures";

const LOOP_ROUTE = { provider: "veloplanner", sourceRouteId: 4102, stageOrder: 1 };

/** Pixels of the ground shot, far more than the route and its markers cover. */
const MOST_OF_THE_GROUND = 50_000;

test.use({ secondBasemap: true });

test("the basemap chooser repaints the map and is remembered on the next visit", async ({
  offlinePage: page,
  basemapRequests,
}) => {
  await openRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);
  // What a reader who has chosen nothing gets: the first configured entry.
  expect(basemapRequests.some((url) => url.includes(SECOND_BASEMAP_MARKER))).toBe(false);
  const first = await groundShot(page);

  await page.getByRole("button", { name: "Choose the basemap" }).click();
  // The row, not the radio: a reader presses the picture and the name.
  await page.getByText(SECOND_BASEMAP_NAME, { exact: true }).click();
  await expect(page.getByRole("radio", { name: SECOND_BASEMAP_NAME })).toBeChecked();
  // Closed again, because each preview in the list is a map of its own.
  await page.keyboard.press("Escape");
  await expect(page.getByRole("radio", { name: SECOND_BASEMAP_NAME })).toBeHidden();
  await expect
    .poll(async () => changedPixels(page, first, await groundShot(page)))
    .toBeGreaterThan(MOST_OF_THE_GROUND);

  basemapRequests.length = 0;
  await page.reload();
  await openRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);

  // The only style asked for: a page that loaded the first entry and then
  // corrected itself would flash the wrong ground.
  expect(basemapRequests.length).toBeGreaterThan(0);
  expect(basemapRequests.every((url) => url.includes(SECOND_BASEMAP_MARKER))).toBe(true);
});
