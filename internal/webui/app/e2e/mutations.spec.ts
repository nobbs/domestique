/**
 * The requests that change something, through the gates that guard them.
 *
 * Each one is a state-changing route, so each one has to satisfy the identity
 * gate and the origin check before it reaches a handler at all — and unlike a
 * handler test, the request here is composed by the shipped client and sent by a
 * real browser. What the service stored afterwards is read back the way a reader
 * would: from the page.
 */

import type { Page } from "@playwright/test";
import {
  callsTo,
  expect,
  mapRegion,
  openRoute,
  openSync,
  settleMap,
  test,
  waypointMarker,
} from "./fixtures";

const LINE_ROUTE = { provider: "veloplanner", sourceRouteId: 4101, stageOrder: 1 };
const SOURCE_SWITCH = "Hourly: Read from VeloPlanner";
const STALE_AFTER = "Call the library stale after (hours)";

/** The admin page's service tab, once the service has answered what it is set to. */
async function openSettings(page: Page): Promise<void> {
  await page.goto("/admin/service");
  await expect(page.getByRole("heading", { level: 3, name: "Sync" })).toBeVisible();
}

test("changing the schedule is stored and read back", async ({ offlinePage: page, apiCalls }) => {
  await openSync(page);

  const switchControl = page.getByRole("switch", { name: SOURCE_SWITCH });
  await expect(switchControl).toBeVisible();
  const wasScheduled = await switchControl.isChecked();

  await switchControl.click();

  // The service answers with what it stored, and the client parses that answer
  // rather than assuming the request went through.
  await expect(switchControl).toBeChecked({ checked: !wasScheduled });
  const put = callsTo(apiCalls, "PUT", "/v1/tasks/sync%3Asource/schedule");
  expect(put.map((call) => call.status)).toEqual([200]);

  // A reload proves the change reached SQLite instead of only the page's cache.
  await page.reload();
  await expect(page.getByRole("switch", { name: SOURCE_SWITCH })).toBeChecked({
    checked: !wasScheduled,
  });

  await page.getByRole("switch", { name: SOURCE_SWITCH }).click();
  await expect(page.getByRole("switch", { name: SOURCE_SWITCH })).toBeChecked({
    checked: wasScheduled,
  });
});

/**
 * The settings page, which is the one page that writes to the service's own
 * configuration. What proves it is a `reload()`: the page's cache is discarded
 * with it, so a value that survives came back from SQLite.
 *
 * One section is saved, and it is the only section written: the other cards
 * hold their own edits and their own buttons.
 */
test("changing a setting is stored and read back", async ({ offlinePage: page, apiCalls }) => {
  await openSettings(page);

  const hours = page.getByLabel(STALE_AFTER);
  const before = await hours.inputValue();
  const after = String(Number(before) + 1);

  await hours.fill(after);
  await page.getByRole("button", { name: "Save Sync" }).click();

  await expect(page.getByText(/^Saved\./)).toBeVisible();
  expect(callsTo(apiCalls, "PUT", "/v1/settings/sync").map((call) => call.status)).toEqual([200]);
  expect(callsTo(apiCalls, "PUT", "/v1/settings/surface")).toHaveLength(0);

  await page.reload();
  await expect(page.getByLabel(STALE_AFTER)).toHaveValue(after);

  await page.getByLabel(STALE_AFTER).fill(before);
  await page.getByRole("button", { name: "Save Sync" }).click();
  await expect(page.getByText(/^Saved\./)).toBeVisible();
});

test("asking for a run now is accepted", async ({ offlinePage: page, apiCalls }) => {
  await openSync(page);

  await page.getByRole("button", { name: "Run now: Read from VeloPlanner" }).click();

  // 202 and no body: the client is told the work was taken on, not that it
  // finished. The demo's run re-seeds the synthetic library, so nothing is
  // fetched from anywhere and the run it reports is a real one.
  await expect(async () => {
    expect(
      callsTo(apiCalls, "POST", "/v1/tasks/sync%3Asource/run").map((call) => call.status),
    ).toEqual([202]);
  }).toPass();
  // The card is still the one the status view drives, and it did not fall into an
  // error state over a response with nothing in it to parse.
  await expect(page.getByText("That run could not be started.")).toHaveCount(0);
  await expect(page.getByRole("region", { name: "Now" })).toBeVisible();
});

test("asking for one route to be redone is accepted", async ({ offlinePage: page, apiCalls }) => {
  await openRoute(page, LINE_ROUTE.provider, LINE_ROUTE.sourceRouteId, LINE_ROUTE.stageOrder);

  // Behind the panel's overflow: reprocessing is a rare action, and a row of
  // the card spent on it is a row not spent on the route.
  await page.getByRole("button", { name: "More about this route" }).click();
  // A menu item, not a button: the overflow is a real menu now, and its items
  // answer to the menu's own role.
  await page.getByRole("menuitem", { name: "Reprocess" }).click();

  await expect(page.getByText(/Queued\./)).toBeVisible();
  expect(
    callsTo(
      apiCalls,
      "POST",
      `/v1/providers/${LINE_ROUTE.provider}/sourceRoutes/${LINE_ROUTE.sourceRouteId}/routes/${LINE_ROUTE.stageOrder}/reprocess`,
    ).map((call) => call.status),
  ).toEqual([202]);
});

test("a plan is saved, published to the library, edited again and deleted", async ({
  offlinePage: page,
  identity,
}) => {
  const save = page.getByRole("button", { name: "Save", exact: true });

  await page.goto("/plan");
  await settleMap(page);
  await mapRegion(page).click({ position: { x: 300, y: 300 } });
  await expect(waypointMarker(page, "Start waypoint")).toBeVisible();
  await mapRegion(page).click({ position: { x: 420, y: 300 } });
  await expect(waypointMarker(page, "Finish waypoint")).toBeVisible();
  await page.getByLabel("Plan name").fill("Browser suite plan");
  await save.click();
  await expect(page).toHaveURL(/\/plan\/\d+$/);
  const planURL = page.url();

  await page.getByRole("button", { name: "Published" }).click();
  await save.click();
  await expect(page.getByRole("link", { name: "View the route" })).toBeVisible();
  // The demo puts a published plan in the library when its synchronisation runs.
  const run = await page.request.post("/v1/tasks/sync%3Asource/run", { headers: identity });
  expect(run.status()).toBe(202);
  await expect(async () => {
    await page.goto(planURL.replace(/plan\/(\d+)$/, "routes/local/$1/1"));
    await expect(page.getByText("Browser suite plan").first()).toBeVisible({ timeout: 3_000 });
  }).toPass();

  // Opened afresh, so what it shows came back from SQLite.
  await page.goto(planURL);
  await expect(page.getByLabel("Plan name")).toHaveValue("Browser suite plan");
  await page.getByRole("button", { name: "Close loop" }).click();
  await save.click();
  await expect(save).toBeDisabled();
  await page.reload();
  await expect(page.getByRole("list", { name: "Waypoints" }).getByRole("listitem")).toHaveCount(3);

  await page.getByRole("button", { name: "Plans" }).click();
  await page.getByRole("menuitem", { name: /Delete this plan/ }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: /Delete/ })
    .click();
  await expect(page).toHaveURL(/\/plan$/);
});

test("a state-changing request without the configured origin is refused", async ({
  offlinePage: page,
  identity,
}) => {
  // The gate the browser satisfies implicitly, asserted explicitly: the same
  // identity, the same route, a different origin. This is the one request in the
  // suite that is meant to fail, and it fails at the provenance check rather than
  // at the handler.
  const refused = await page.request.post("/v1/tasks/sync%3Asource/run", {
    headers: { ...identity, origin: "https://elsewhere.example.test" },
  });

  expect(refused.status()).toBe(403);
  expect(await refused.json()).toEqual({
    error: { code: "forbidden", message: expect.any(String) },
  });
});
