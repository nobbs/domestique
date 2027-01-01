/**
 * The pages a reader meets around the route, read from the service's own views.
 *
 * Each test names the request it depends on, so a view and its generated client
 * drifting apart fails here with the endpoint it happened on.
 */

import { BASEMAP_ATTRIBUTION_TEXT } from "./basemap";
import { callsTo, expect, followAccount, openSync, paletteSearch, test } from "./fixtures";

/** A geometry the seeded library does not contain. */
const ABSENT_GEOMETRY = "/v1/providers/veloplanner/sourceRoutes/9999/routes/1/geometry";

test("the service serves a bundle the browser can boot", async ({ offlinePage: page }) => {
  const entry = page.waitForResponse(/\/assets\/index-[^/]+\.js$/);
  const document = await page.goto("/");

  expect(document?.status()).toBe(200);
  const headers = document?.headers() ?? {};
  // A bundle that only works without a content security policy works everywhere
  // except in production.
  expect(headers["content-security-policy"], "the document carries the policy").toBeTruthy();
  expect(headers["cache-control"]).toContain("no-cache");
  expect(headers["x-content-type-options"]).toBe("nosniff");

  // The application mounted, which means the hashed module the document names was
  // served, parsed and run by the embed handler's file server.
  await expect(page.getByRole("heading", { level: 1, name: "Activities" })).toBeVisible();
  const asset = await page.locator("script[type='module']").first().getAttribute("src");
  expect(asset).toMatch(/^\/assets\/.+\.js$/);
  expect((await entry).headers()["content-encoding"], "the script is sent compressed").toBe("br");

  // A contract cutover replaces field names in place, so deployment verification
  // must include the browser request that discards its prior bundle.
  await page.reload({ waitUntil: "networkidle" });
  await expect(page.getByRole("heading", { level: 1, name: "Activities" })).toBeVisible();
});

test("the palette searches the library without telling the service what for", async ({
  offlinePage: page,
  apiCalls,
}) => {
  await page.goto("/activities");
  const search = await paletteSearch(page);
  await expect(page.getByText(/of 7 routes/)).toBeVisible();
  const asked: string[] = [];
  page.on("request", (request) => asked.push(request.url()));

  await search.fill("kaiserstuhl");

  const option = page.getByRole("option");
  await expect(option).toHaveCount(1);
  await expect(option).toContainText("Synthetic Kaiserstuhl Loop");
  // The figure comes from `distanceMetres`, so the generated model matched.
  await expect(option).toContainText("km");
  expect(callsTo(apiCalls, "GET", "/v1/routes").map((call) => call.status)).toContain(200);
  expect(callsTo(apiCalls, "GET", "/v1/webui/config").map((call) => call.status)).toContain(200);
  // Narrowing happens over the listing the page already holds, which is what
  // keeps route names out of an access log.
  expect(asked.filter((url) => url.toLowerCase().includes("kaiserstuhl"))).toEqual([]);

  // The document turns text selection off, and a field has to keep it. Triple
  // click rather than `selectText`, which passes whatever the stylesheet says.
  await search.click({ clickCount: 3 });
  const selected = await search.evaluate((field: HTMLInputElement) =>
    field.value.slice(field.selectionStart ?? 0, field.selectionEnd ?? 0),
  );
  expect(selected).toBe("kaiserstuhl");
});

test("the status and the history drive the account's sync tab", async ({
  offlinePage: page,
  apiCalls,
}) => {
  await page.goto("/activities");
  await followAccount(page);

  await expect(page).toHaveURL(/\/account\/sync$/);
  // Both configured slots, the schedule and the run control: the whole status view.
  await expect(page.getByText("rider-b", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Run now: Read from VeloPlanner" })).toBeVisible();
  await expect(page.getByLabel("Hourly: Read from VeloPlanner")).toBeVisible();
  await expect(page.getByRole("region", { name: "What the targets hold" })).toBeVisible();
  await expect(page.getByRole("region", { name: "What has happened" })).toContainText(/\d/);
  expect(callsTo(apiCalls, "GET", "/v1/status").map((call) => call.status)).toContain(200);
  expect(callsTo(apiCalls, "GET", "/v1/sync/runs").map((call) => call.status)).toContain(200);
});

test("the account's data sources credit the basemap in words alone", async ({
  offlinePage: page,
}) => {
  await openSync(page);
  await page.getByRole("tab", { name: "Data sources" }).click();

  // Read out of the style document the page fetched: the provider's words
  // arrive, and the link it wrapped them in does not.
  const credit = page.getByText(BASEMAP_ATTRIBUTION_TEXT);
  await expect(credit).toHaveText(BASEMAP_ATTRIBUTION_TEXT);
  await expect(credit.locator("a")).toHaveCount(0);

  // A demo is a local build, so the link is the repository rather than a commit.
  const build = page.getByRole("link", { name: "a development build" });
  await expect(build).toHaveAttribute("href", /github\.com\/nobbs\/domestique$/);
  await expect(build).toHaveAttribute("rel", /noreferrer/);

  // What a double click leaves behind is decided by the layout engine, so the
  // rule that prose is not selectable has no answer in jsdom.
  await page.getByText("Forecasts wind and rain along a ride").dblclick();
  expect(await page.evaluate(() => window.getSelection()?.toString() ?? "")).toBe("");
});

test("a route the library does not hold is reported safely", async ({
  offlinePage: page,
  apiCalls,
  identity,
}) => {
  await page.goto("/?route=veloplanner%2F9999%2F1");

  // Answered from the listing the page already has, with a sentence rather than
  // a code, a stack, or a blank map.
  await expect(page.getByText("No route at that address.")).toBeVisible();
  expect(callsTo(apiCalls, "GET", ABSENT_GEOMETRY)).toEqual([]);

  const envelope = await page.request.get(ABSENT_GEOMETRY, { headers: identity });
  expect(envelope.status()).toBe(404);
  expect(await envelope.json()).toEqual({
    error: { code: "not_found", message: expect.any(String) },
  });
});
