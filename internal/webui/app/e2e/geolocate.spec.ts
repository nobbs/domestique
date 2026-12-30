/**
 * The locate button: jumping the camera to where the reader is.
 *
 * jsdom has no Geolocation API and no camera to fly, so what proves the button
 * works, that a route page never asks on its own, and that a denial is honest,
 * needs a real browser. A canvas cannot be read back, so a screenshot of the
 * ground between the controls is the evidence that the camera moved.
 */

import type { Page } from "@playwright/test";
import { changedPixels, expect, groundShot, openRoute, settleMap, test } from "./fixtures";

// The demo library sits near 48.40N 8.10E; Paris is nowhere close, so a jump
// to it reads unmistakably in a screenshot diff.
const READER_POSITION = { latitude: 48.8566, longitude: 2.3522 };

/** A route the demo library holds, for a link that lands on it. */
const LOOP_ROUTE = { provider: "veloplanner", sourceRouteId: 4102, stageOrder: 1 };

function locateButton(page: Page) {
  return page.getByRole("button", { name: "Find my location" });
}

/** Records every `getCurrentPosition`/`watchPosition` call the page makes, in order. */
async function trackGeolocationCalls(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const calls: string[] = [];
    (window as unknown as { __geoCalls: string[] }).__geoCalls = calls;
    const real = navigator.geolocation;
    for (const name of ["getCurrentPosition", "watchPosition"] as const) {
      const original = real[name].bind(real);
      // @ts-expect-error monkey-patching a DOM API for the harness alone
      real[name] = (...args: unknown[]) => {
        calls.push(name);
        // @ts-expect-error see above
        return original(...args);
      };
    }
  });
}

function geolocationCalls(page: Page): Promise<string[]> {
  return page.evaluate(() => (window as unknown as { __geoCalls: string[] }).__geoCalls);
}

test.describe("granted", () => {
  test.use({ permissions: ["geolocation"], geolocation: READER_POSITION });

  // Opened on a route rather than the library, which frames the granted position
  // itself as it opens: from there the button has nowhere to jump.
  test("a press asks once and jumps the camera there, and opening the page asks nothing", async ({
    offlinePage: page,
  }) => {
    await trackGeolocationCalls(page);
    await openRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);
    expect(await geolocationCalls(page)).toEqual([]);
    const before = await groundShot(page);

    await locateButton(page).click();

    await expect(page.getByRole("img", { name: "Your location" })).toBeVisible();
    // The route left the view with the camera, whose line alone is this many pixels.
    await expect
      .poll(async () => changedPixels(page, before, await groundShot(page)))
      .toBeGreaterThan(500);
    // One position, never a continuous watch.
    expect(await geolocationCalls(page)).toEqual(["getCurrentPosition"]);
  });
});

// The pin and the camera flight are set in the same answer, so no pin means no
// flight; a pixel comparison here flaked on the route page's late repaints.
test("denying permission places no pin and raises no error", async ({ offlinePage: page }) => {
  await openRoute(page, LOOP_ROUTE.provider, LOOP_ROUTE.sourceRouteId, LOOP_ROUTE.stageOrder);

  // No permission was granted, so Chromium answers the request as denied
  // without a dialog — the same answer a reader who says no gets.
  await locateButton(page).click();
  await settleMap(page);

  await expect(page.getByRole("img", { name: "Your location" })).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});
