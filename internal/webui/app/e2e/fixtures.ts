/**
 * The browser suite's harness.
 *
 * Everything a whole-page test needs that a unit test does not: a signed-in
 * page, an offline basemap, rendering that does not drift between runs, and a
 * way to wait for a WebGL map to stop moving before asserting anything about it.
 *
 * The page is the production bundle, served by `internal/webui`'s embed handler
 * in front of the real handlers and a SQLite database seeded with the synthetic
 * library in `internal/demo`. Nothing between the browser and the service
 * rewrites anything, so a Go view and its generated client drifting apart
 * surfaces here as a page failing to show what it fetched. The gate is the
 * production gate, reading the session `dev/demoapi` mints for itself at start-up.
 *
 * No test here knows a real route, and none can reach a provider: the one
 * origin the application would otherwise ask for, the basemap style, is answered
 * from `basemap.ts`. Anything else leaving the page fails the test that let it out.
 */

import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { expect, type Locator, type Page, test as playwrightTest } from "@playwright/test";
import {
  darkBasemapStyle,
  lightBasemapStyle,
  SECOND_BASEMAP_NAME,
  secondBasemapStyle,
  secondBasemapStyleUrl,
} from "./basemap";

/** Where `dev/demo.sh` leaves the session it minted, for a row in its own database. */
const SESSION_FILE =
  process.env.DOMESTIQUE_DEMO_SESSION_FILE ??
  fileURLToPath(new URL("../../../../.local/demo/session", import.meta.url));

/** The origin `dev/demo.sh` configures the service to serve its UI at. */
const BROWSER_ORIGIN = process.env.DOMESTIQUE_DEV_ORIGIN ?? "https://127.0.0.1:9";

/** The cookie the sign-in flow issues and the gate reads. */
const SESSION_COOKIE = "__Host-domestique_session";

async function sessionToken(): Promise<string> {
  const token = (await readFile(SESSION_FILE, "utf8")).trim();
  expect(token, `the demo minted a session into ${SESSION_FILE}`).not.toBe("");

  return token;
}

/**
 * Which style documents the service tells the browser to load.
 *
 * Read from the running API rather than hard-coded, so the suite intercepts
 * whatever a deployment is configured with instead of asserting the default and
 * quietly going to the network when somebody changes it.
 */
interface StyleUrls {
  light: string;
  dark: string | undefined;
  /** Every configured style, which is what the chooser's previews load. */
  others: Set<string>;
}

/**
 * Rendering that a screenshot can be compared against itself.
 *
 * Animations and transitions are already suppressed by Playwright's
 * reduced-motion setting for anything that honours the media query; this turns
 * them off for everything else as well. The font stack collapses to the
 * platform's generic families, so text metrics do not depend on which fonts the
 * machine running the suite happens to have installed. `caret-color` matters
 * because a blinking caret is a pixel that changes on its own.
 */
const DETERMINISTIC_RENDERING = `
  *, *::before, *::after {
    animation-delay: -0.0001ms !important;
    animation-duration: 0.0001ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.0001ms !important;
    transition-delay: 0s !important;
    caret-color: transparent !important;
    scroll-behavior: auto !important;
  }
  :root, body, button, input, select, textarea {
    font-family: sans-serif !important;
  }
  code, kbd, pre, samp {
    font-family: monospace !important;
  }
`;

async function styleUrls(
  page: Page,
  baseUrl: string,
  headers: Record<string, string>,
): Promise<StyleUrls> {
  const response = await page.request.get(`${baseUrl}/v1/webui/config`, { headers });
  expect(response.ok(), "the demo API serves its browser configuration").toBeTruthy();
  const payload = (await response.json()) as {
    basemaps?: { styleUrl?: string; styleUrlDark?: string }[];
  };
  // The first entry is the one a browser that has chosen nothing loads, which is
  // every browser this harness starts.
  const first = payload.basemaps?.[0];
  expect(first?.styleUrl, "the service names a basemap style").toBeTruthy();

  /*
   * Every other configured entry, because the chooser previews them: opening it
   * loads each basemap's style document to draw its thumbnail. Unstubbed, those
   * would reach the public providers and be reported as leaks — which is a real
   * thing this harness is for, and not what these tests are about.
   */
  const others = new Set<string>();
  for (const basemap of payload.basemaps ?? []) {
    for (const url of [basemap.styleUrl, basemap.styleUrlDark]) {
      if (url !== undefined && url !== "") {
        others.add(url);
      }
    }
  }

  return { light: first?.styleUrl ?? "", dark: first?.styleUrlDark, others };
}

/** What an offline page may be given beyond the defaults. */
export interface OfflineOptions {
  /**
   * Collects the style documents the page really asked for, in order.
   *
   * The colour scheme decides which one the application loads, and a canvas
   * cannot be read back from JavaScript — MapLibre keeps no drawing buffer — so
   * this is how a test knows the dark basemap was chosen rather than merely that
   * the page looks different.
   */
  requested?: string[];
  /**
   * Headers added to every same-origin request.
   *
   * `Origin` is browser-managed: Chromium keeps the page's own on a request
   * whatever a route handler asks for, so a request carrying one is forwarded by
   * the harness and its answer handed back. The request is still the one the
   * shipped client composed, and the answer the one it parses.
   */
  headers?: Record<string, string>;
  /**
   * Offers an isolated extra basemap by rewriting the configuration the page
   * reads. The demo's cartographies are public styles, which this hermetic suite
   * must never fetch; this entry lets the chooser test prove its request and
   * attribution behaviour from memory instead.
   */
  secondBasemap?: boolean;
}

/**
 * Cuts a page off from everything but the service in front of it.
 *
 * The two style URLs the service names are answered from memory; every other
 * cross-origin request is refused and recorded in the returned list, so a caller
 * can fail at teardown rather than at the moment of the request — a leak is then
 * reported as itself instead of as whatever the aborted request broke.
 */
export async function installOfflineBasemap(
  page: Page,
  baseUrl: string,
  options: OfflineOptions = {},
): Promise<string[]> {
  const requested = options.requested ?? [];
  // Header names are case-insensitive on the wire and Playwright reports a
  // request's own in lower case, so a caller's spelling must not decide whether
  // an override replaces a header or arrives beside it under a second name.
  const headers = Object.fromEntries(
    Object.entries(options.headers ?? {}).map(([name, value]) => [name.toLowerCase(), value]),
  );
  const origin = new URL(baseUrl).origin;
  const styles = await styleUrls(page, baseUrl, headers);
  const secondStyle = options.secondBasemap ? secondBasemapStyleUrl(styles.light) : null;
  const leaks: string[] = [];

  await page.route("**/*", async (route) => {
    const url = route.request().url();
    if (secondStyle !== null && url === `${origin}/v1/webui/config`) {
      const answered = await route.fetch({ headers: { ...route.request().headers(), ...headers } });
      const payload = (await answered.json()) as { basemaps: unknown[] };
      // Appended rather than substituted, so the first entry stays the one every
      // other test loads and the added one is what a press has to reach for.
      payload.basemaps.push({
        name: SECOND_BASEMAP_NAME,
        styleUrl: secondStyle,
        darkCartography: true,
      });
      await route.fulfill({ contentType: "application/json", body: JSON.stringify(payload) });

      return;
    }
    if (url === secondStyle) {
      requested.push(url);
      await route.fulfill({
        contentType: "application/json",
        body: JSON.stringify(secondBasemapStyle),
      });

      return;
    }
    if (url.startsWith(origin) || url.startsWith("data:") || url.startsWith("blob:")) {
      const forwarded = { ...route.request().headers(), ...headers };
      // A browser attaches Origin to everything that is not a GET or a HEAD, and
      // it attaches its own. Requests that have to arrive with a different one
      // are made from outside the browser and their answer handed back to it.
      if (headers.origin !== undefined && "origin" in route.request().headers()) {
        await route.fulfill({ response: await route.fetch({ headers: forwarded }) });

        return;
      }
      await route.continue({ headers: forwarded });

      return;
    }
    if (url === styles.light || url === styles.dark) {
      requested.push(url);
      await route.fulfill({
        contentType: "application/json",
        body: JSON.stringify(url === styles.dark ? darkBasemapStyle : lightBasemapStyle),
      });

      return;
    }
    // A configured basemap the map itself never loaded: the chooser's preview
    // asked for it. Answered offline like the rest, and deliberately not
    // recorded — `requested` is how a test knows which ground the map went and
    // fetched, and a thumbnail is not the map.
    if (styles.others.has(url)) {
      await route.fulfill({
        contentType: "application/json",
        body: JSON.stringify(lightBasemapStyle),
      });

      return;
    }
    leaks.push(url);
    await route.abort("blockedbyclient");
  });

  return leaks;
}

/** Pins the rendering of a page, before anything in it has run. */
export async function pinRendering(page: Page): Promise<void> {
  await page.addInitScript((css: string) => {
    const apply = () => {
      const element = document.createElement("style");
      element.setAttribute("data-test-rendering", "deterministic");
      element.textContent = css;
      document.head.append(element);
    };
    if (document.head) {
      apply();
    } else {
      document.addEventListener("DOMContentLoaded", apply, { once: true });
    }
  }, DETERMINISTIC_RENDERING);
}

/** One API request the page made, as the test can see it from outside. */
export interface ApiCall {
  method: string;
  path: string;
  status: number;
}

export const test = playwrightTest.extend<{
  /**
   * A signed-in page that cannot reach anything but the service in front of it,
   * and whose rendering does not drift between runs.
   */
  offlinePage: Page;
  /** Whether the page is offered one more basemap than the demo configures. */
  secondBasemap: boolean;
  /** The headers a request needs to pass the gate when a test makes it itself. */
  identity: Record<string, string>;
  /** The style documents the page asked for, in order. */
  basemapRequests: string[];
  /** Every `/v1` request the page made, in order, with the status it got. */
  apiCalls: ApiCall[];
}>({
  secondBasemap: [false, { option: true }],

  // Playwright reads a fixture's dependencies out of this destructuring, and these have none.
  // biome-ignore lint/correctness/noEmptyPattern: see above
  basemapRequests: async ({}, use) => {
    await use([]);
  },

  // biome-ignore lint/correctness/noEmptyPattern: see above
  apiCalls: async ({}, use) => {
    await use([]);
  },

  // biome-ignore lint/correctness/noEmptyPattern: see above
  identity: async ({}, use) => {
    await use({
      cookie: `${SESSION_COOKIE}=${await sessionToken()}`,
      // The service is configured to serve at an origin other than the loopback
      // address the suite reaches it on; only state-changing requests are checked.
      origin: BROWSER_ORIGIN,
    });
  },

  offlinePage: async (
    { page, baseURL, basemapRequests, apiCalls, identity, secondBasemap },
    use,
  ) => {
    const served = baseURL ?? "";
    // A Cookie header set on the route is dropped by the browser, so the session
    // goes into the jar. By domain rather than url: a url of http would force
    // secure off, and the __Host- prefix needs it on; 127.0.0.1 is a secure context.
    await page.context().addCookies([
      {
        name: SESSION_COOKIE,
        value: await sessionToken(),
        domain: new URL(served).hostname,
        path: "/",
        secure: true,
        httpOnly: true,
        sameSite: "Lax",
      },
    ]);
    const leaks = await installOfflineBasemap(page, served, {
      requested: basemapRequests,
      headers: identity,
      secondBasemap,
    });
    await pinRendering(page);

    page.on("response", (response) => {
      const { pathname } = new URL(response.url());
      if (pathname.startsWith("/v1/")) {
        apiCalls.push({
          method: response.request().method(),
          path: pathname,
          status: response.status(),
        });
      }
    });

    await use(page);

    expect(leaks, "no request left the page for a third-party server").toEqual([]);
  },
});

/** The calls made to one endpoint, so a test can say what it expected of it. */
export function callsTo(calls: ApiCall[], method: string, path: string): ApiCall[] {
  return calls.filter((call) => call.method === method && call.path === path);
}

export { expect };

/** Opens the route's Drawer when the page is being viewed on a narrow screen. */
export async function openWorkspace(page: Page): Promise<void> {
  const browse = page.getByRole("button", { name: "Browse routes" });
  if (await browse.isVisible()) {
    await browse.click();
  }
}

/** Opens the search palette from the menu bar's Search button, and returns its field. */
export async function paletteSearch(page: Page): Promise<Locator> {
  await page.getByRole("button", { name: "Search" }).click();

  return page.getByRole("searchbox", { name: "Search the route library" });
}

/**
 * One route's page, with the map settled and nothing opened over it. The
 * network must go quiet first: the dock arriving re-frames the camera.
 */
export async function visitRoute(
  page: Page,
  provider: string,
  sourceRouteId: number,
  stageOrder: number,
): Promise<void> {
  await page.goto(`/routes/${provider}/${sourceRouteId}/${stageOrder}`);
  await page.waitForLoadState("networkidle");
  await settleMap(page);
}

/** One route's page with its panel showing: in a Drawer on a narrow screen. */
export async function openRoute(
  page: Page,
  provider: string,
  sourceRouteId: number,
  stageOrder: number,
): Promise<void> {
  await visitRoute(page, provider, sourceRouteId, stageOrder);
  const close = page.getByRole("button", { name: "Close the route" });
  const browse = page.getByRole("button", { name: "Browse routes" });
  await expect(close.or(browse)).toBeVisible();
  await openWorkspace(page);
  await expect(close).toBeVisible();
}

/** Account, reached the way a reader does: through the session menu at the bar's end. */
export async function followAccount(page: Page): Promise<void> {
  await page.getByRole("button", { name: /^Signed in as/ }).click();
  await page.getByRole("menuitem", { name: /^Account/ }).click();
}

/** Account's sync tab, once the service has answered what it is doing. */
export async function openSync(page: Page): Promise<void> {
  await page.goto("/account/sync");
  await expect(page.getByRole("heading", { level: 1, name: "Account" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Now" })).toBeVisible();
}

/** The map's own element, which carries the map's accessible name. */
export function mapRegion(page: Page): Locator {
  return page.locator(".route-map");
}

/** A waypoint's marker on the planner's map, by the name its place in the plan gives it. */
export function waypointMarker(page: Page, name: string): Locator {
  return mapRegion(page).getByRole("img", { name, exact: true });
}

/**
 * Waits until the map has stopped changing.
 *
 * MapLibre paints asynchronously and eases into its initial bounds, so there is
 * no single event after which the canvas is final — `load` fires while the
 * camera is still moving. Screenshotting until two consecutive frames match is
 * the honest way to wait for "settled", and it is what makes the comparisons in
 * this suite reproducible rather than a race against an animation.
 *
 * Returns the settled image, so a caller that wants to compare two states does
 * not have to take a third screenshot to get one.
 *
 * "The same as one of the last two" rather than "the same as the last one",
 * because a settled canvas does not always read back the same bytes twice. On
 * a runner drawing through a software rasteriser, a map that has stopped moving
 * alternates between two renderings of the one scene — measured at four
 * hundredths of a pixel of total difference across the whole region, with no
 * pixel differing by even one percent. Nothing is moving; the two are the same
 * picture drawn twice.
 *
 * Demanding byte equality of consecutive frames therefore never succeeded there
 * however long it waited, and a map that is genuinely still moving does not
 * return to a frame it has already drawn, so this still fails for the thing the
 * check exists to catch.
 */
export async function settleMap(page: Page): Promise<Buffer> {
  const region = mapRegion(page);
  await expect(region).toBeVisible();
  await expect(page.locator(".maplibregl-canvas")).toBeVisible();

  return settled(page, () => region.screenshot());
}

async function settled(page: Page, shoot: () => Promise<Buffer>, attempts = 20): Promise<Buffer> {
  const recent = [await shoot()];
  for (let attempt = 0; attempt < attempts; attempt += 1) {
    await page.waitForTimeout(250);
    const current = await shoot();
    if (recent.some((frame) => current.equals(frame))) {
      return current;
    }
    recent.unshift(current);
    recent.length = Math.min(recent.length, 2);
  }

  throw new Error(`the map never stopped repainting over ${attempts + 1} frames`);
}

/** The open route's panel, which has no accessible name shared by every route. */
export function routePanel(page: Page): Locator {
  return page.getByRole("button", { name: "Close the route" }).locator("xpath=ancestor::section");
}

/** A part of the page, in CSS pixels. */
interface Area {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** The part of an open route's map that neither the panel nor the dock stands on. */
export async function openGround(page: Page): Promise<Area> {
  const map = await mapRegion(page).boundingBox();
  const panel = await routePanel(page).boundingBox();
  const dock = await page.getByRole("region", { name: "Route detail" }).boundingBox();
  if (!map || !panel || !dock) {
    throw new Error("the route's map, panel or dock has no bounding box");
  }
  const left = panel.x + panel.width;

  return { x: left, y: map.y, width: map.x + map.width - left, height: dock.y - map.y };
}

/**
 * The open ground's middle, which holds the map's own paint and no control: a
 * screenshot is the composited page, so a control changing would read as paint.
 */
export async function groundShot(page: Page): Promise<Buffer> {
  const { x, y, width, height } = await openGround(page);
  const clip = {
    x: x + width * 0.2,
    y: y + height * 0.2,
    width: width * 0.6,
    height: height * 0.6,
  };

  return settled(page, () => page.screenshot({ clip }));
}

/**
 * Waits until the ground differs from an earlier shot by more than so many
 * pixels, or by fewer. Longer than an ordinary expectation, because each look
 * waits for the map to settle, which a loaded machine draws out.
 */
export async function expectGround(
  page: Page,
  before: Buffer,
  changed: { by: "more" | "fewer"; than: number },
): Promise<void> {
  const poll = expect.poll(async () => changedPixels(page, before, await groundShot(page)), {
    timeout: 45_000,
  });
  await (changed.by === "more"
    ? poll.toBeGreaterThan(changed.than)
    : poll.toBeLessThan(changed.than));
}

/**
 * How many pixels two screenshots differ at, decoded in the page itself.
 *
 * A count rather than an equality, and with a threshold: a settled map drawn
 * through a software rasteriser does not read back the same bytes twice, so
 * comparing buffers reports a still picture as a moving one.
 */
export async function changedPixels(page: Page, before: Buffer, after: Buffer): Promise<number> {
  return page.evaluate(
    async ([first, second]) => {
      const decode = async (base64: string) => {
        // Not a fetch of a data: URL, which the service's content security policy refuses.
        const bytes = Uint8Array.from(atob(base64), (character) => character.charCodeAt(0));
        const bitmap = await createImageBitmap(new Blob([bytes], { type: "image/png" }));
        const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
        const context = canvas.getContext("2d");
        if (!context) {
          throw new Error("no 2d context to compare frames in");
        }
        context.drawImage(bitmap, 0, 0);

        return context.getImageData(0, 0, bitmap.width, bitmap.height).data;
      };
      const one = await decode(first ?? "");
      const two = await decode(second ?? "");
      let changed = 0;
      for (let index = 0; index < one.length; index += 4) {
        const difference =
          Math.abs((one[index] ?? 0) - (two[index] ?? 0)) +
          Math.abs((one[index + 1] ?? 0) - (two[index + 1] ?? 0)) +
          Math.abs((one[index + 2] ?? 0) - (two[index + 2] ?? 0));
        // Well above the rasteriser's own frame-to-frame noise, which never
        // reaches one percent of a channel.
        if (difference > 12) {
          changed += 1;
        }
      }

      return changed;
    },
    [before.toString("base64"), after.toString("base64")],
  );
}

/** A departure two hours out, stored where `useStartTime` reads it. */
export async function chooseStartTime(page: Page): Promise<void> {
  const soon = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
  await page.addInitScript(
    (at) => window.localStorage.setItem("domestique.start-time", at as string),
    soon,
  );
}

/** The elevation chart's scrubber, which is also its keyboard control. */
export function profileScrubber(page: Page): Locator {
  // Named: the stage panel's stopping-allowance slider is a slider too.
  return page.getByRole("slider", { name: /^Position along / });
}
