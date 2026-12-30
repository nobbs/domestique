import { defineConfig, devices, type ReporterDescription } from "@playwright/test";

/**
 * The browser suite: the whole page, in a real browser, over the synthetic demo
 * library.
 *
 * It exists because two things the UI is mostly made of cannot be observed by the
 * Vitest suites — MapLibre needs WebGL, and the interactions that matter here
 * (scrubbing a chart, dragging a stretch out of a map, following a link into a
 * route) span components rather than living inside one. This is not a second home
 * for logic tests: anything a unit test can reach belongs there, where it runs in
 * a second and needs no browser.
 *
 * `webServer` is `mise run demo`'s own script without its dev server: `dev/demoapi`
 * serving the invented library in `internal/demo`, and the production bundle in
 * front of it, behind the identity gate, cache headers and content security
 * policy a deployment applies. One stack, and the one that ships.
 *
 * Opening a route and settling its map is what a test here costs, so a test walks
 * one page through everything it has to show rather than opening it again.
 *
 * Everything about the environment that a rendered pixel depends on is pinned
 * below — viewport, scale factor, colour scheme, locale, time zone and motion —
 * because a page that renders differently between two runs cannot be asserted
 * about at all. No screenshot is stored in the repository: the suite compares a
 * page against itself within a run, and writes images, traces and a report under
 * `.playwright/` only when something failed.
 */
/** Where the Go service answers; `dev/demo.sh` takes the port from the same variable. */
const SERVICE_URL = `http://127.0.0.1:${process.env.DOMESTIQUE_DEMO_PORT ?? "8082"}`;

/**
 * What narrates the run: `list` in a terminal, `github` on a runner.
 *
 * `github` is the only built-in reporter that emits `::error` workflow commands,
 * which GitHub renders as inline annotations on the pull request's Files-changed
 * view, at the file and line the assertion failed on. It narrates the run as
 * `list` does besides, so nothing is lost in the Actions log by swapping one for
 * the other. The documented caveat — that a matrix strategy multiplies each
 * annotation by the number of legs — does not apply: this suite runs under no
 * matrix.
 */
const progressReporter: ReporterDescription = process.env.CI ? ["github"] : ["list"];

export default defineConfig({
  testDir: "./e2e",
  // One per core of the hosted runner: what a worker costs is the browser
  // painting a map in software.
  workers: 4,
  forbidOnly: !!process.env.CI,
  // A flaky browser test that passes on the second attempt is a browser test that
  // reports nothing. Failures here are meant to be reproducible.
  retries: 0,
  // Three times what the slowest test takes alone: a runner, or a machine shared
  // with another run, paints the maps in software at a fraction of the pace.
  timeout: 120_000,
  // Name up to ten files over 15 s: Playwright's own threshold is five minutes,
  // which never named the files behind a 2-3x swing in the suite's wall clock.
  reportSlowTests: { max: 10, threshold: 15_000 },
  expect: { timeout: 15_000 },
  // Gitignored, and at the repository root beside the coverage reports, so that
  // one place holds everything a run leaves behind for a human to look at.
  outputDir: "../../../.playwright/results",
  // The JUnit report goes beside the Vitest one rather than under .playwright/,
  // which holds what a failed run leaves for a human to look at. CI uploads both
  // under the `ui` flag; see the test-results block in .github/workflows/ci.yml.
  reporter: [
    progressReporter,
    ["html", { outputFolder: "../../../.playwright/report", open: "never" }],
    ["junit", { outputFile: "../../../.test-results/ui/browser.xml" }],
  ],
  // `mutations` toggles the schedule and re-seeds the whole library, so it waits
  // for everything that only reads and then runs one test at a time.
  projects: [
    {
      name: "reads",
      testIgnore: "**/mutations.spec.ts",
      fullyParallel: true,
    },
    {
      name: "mutations",
      testMatch: "**/mutations.spec.ts",
      dependencies: ["reads"],
    },
  ],
  use: {
    ...devices["Desktop Chrome"],
    baseURL: SERVICE_URL,
    viewport: { width: 1280, height: 900 },
    deviceScaleFactor: 1,
    colorScheme: "light",
    // Not a top-level test option in this version, so it goes through the context
    // options the fixtures' pages are built from.
    contextOptions: { reducedMotion: "reduce" },
    locale: "en-GB",
    timezoneId: "UTC",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "off",
    launchOptions: {
      // MapLibre needs a WebGL context, and a headless container has no GPU:
      // ANGLE's software rasteriser provides one. Hinting is disabled because
      // hinted glyphs differ between machines, which is exactly the kind of
      // difference a comparison here must not pick up.
      args: [
        "--use-gl=angle",
        "--use-angle=swiftshader",
        "--enable-unsafe-swiftshader",
        "--font-render-hinting=none",
      ],
    },
  },
  webServer: {
    command: "./dev/demo.sh --bundle-only",
    cwd: "../../..",
    url: `${SERVICE_URL}/healthz`,
    // Never a demo that is already running: it serves whatever bundle its last
    // build left embedded, and the suite would pass or fail on that one.
    reuseExistingServer: false,
    // A cold run is the Vite production build plus the Go build.
    timeout: 300_000,
    stdout: "pipe",
    stderr: "pipe",
  },
});
