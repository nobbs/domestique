import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { statusQuery, webUIConfigQuery } from "../../api/queries";
import type { Status, TargetStatus, WebUIConfig } from "../../api/types";
import { stubPendingFetch } from "../../test/network";
import { seedQuery } from "../../test/seedQuery";
import { TargetConvergenceCard } from "./TargetConvergenceCard";

afterEach(() => {
  vi.unstubAllGlobals();
});

function target(overrides: Partial<TargetStatus> = {}): TargetStatus {
  return {
    id: "rider-a",
    authorisation: "authorized",
    convergence: "current",
    routes: { current: 4, pending: 0, withheld: 0 },
    lastRun: { completedAt: "2026-08-18T06:00:00Z", result: "succeeded" },
    ...overrides,
  };
}

function status(converged: boolean, targets: TargetStatus[]): Status {
  return {
    ready: true,
    converged,
    targets,
    sync: {
      state: "idle",
      sourceRoutes: 4,
      created: 0,
      updated: 0,
      deleted: 0,
      phases: {},
      surface: { classified: 0, total: 0, incomplete: 0, enrichmentFailures: 0 },
    },
  };
}

// Admin by default: most of these tests are about the fleet-view mechanics
// themselves, which is what an admin sees; the non-admin cases pass false.
function config(admin = true): WebUIConfig {
  return {
    basemaps: [
      { name: "Streets", styleUrl: "https://tiles.example/style", darkCartography: false },
    ],
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "rider@example.test", admin },
  };
}

function renderConvergence(value: Status, configValue: WebUIConfig = config()) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
      mutations: { retry: false },
    },
  });
  seedQuery(client, statusQuery().queryKey, value);
  seedQuery(client, webUIConfigQuery().queryKey, configValue);

  return render(
    <QueryClientProvider client={client}>
      <TargetConvergenceCard />
    </QueryClientProvider>,
  );
}

describe("TargetConvergenceCard", () => {
  it("reports each target's own state", () => {
    renderConvergence(
      status(false, [
        target(),
        target({
          id: "rider-b",
          convergence: "failed",
          routes: { current: 3, pending: 1, withheld: 0 },
          lastRun: {
            completedAt: "2026-08-18T06:00:04Z",
            result: "failed",
            failure: "destination",
          },
        }),
      ]),
    );

    expect(screen.getByText("rider-a")).toBeInTheDocument();
    expect(screen.getByText(/^All 4 routes · written /)).toBeInTheDocument();
    expect(screen.getByText(/^3 of 4 routes · written /)).toBeInTheDocument();
    // The wire words are gone: an operator is told what happened and what to do,
    // not handed the category the notification would have carried.
    expect(screen.queryByText(/failed \(destination\)/)).not.toBeInTheDocument();
    expect(screen.getByText(/Did not finish/)).toBeInTheDocument();
    expect(screen.getByText(/a Wahoo operation did not complete/)).toBeInTheDocument();
  });

  it("reads a target as in sync when only a library kept off Wahoo is missing", () => {
    renderConvergence(status(true, [target({ routes: { current: 4, pending: 0, withheld: 3 } })]));

    expect(screen.getByText(/^All 4 routes · 3 kept off Wahoo · written /)).toBeInTheDocument();
    expect(screen.queryByText("Behind")).not.toBeInTheDocument();
  });

  // "All 4 routes" is a claim about the target. Whether a head unit has
  // fetched those routes is not something the service can see, and the card
  // must not be readable as though it were.
  it("says this is the target and not the device", () => {
    renderConvergence(status(true, [target()]));

    expect(screen.getByText(/not what a head unit has downloaded/)).toBeInTheDocument();
  });

  // The quota is Wahoo's own live reading, not a guess this page fabricates
  // before the service has ever spoken to Wahoo. Saying so is the point: an
  // absent quota must not be readable as a healthy one.
  it("says no quota has been observed rather than staying silent", () => {
    renderConvergence(status(true, [target()]));

    expect(screen.queryByText(/requests left/)).not.toBeInTheDocument();
    expect(screen.getByText(/No request has reported Wahoo's quota yet\./)).toBeInTheDocument();
  });

  it("reports the live Wahoo quota once observed, and when it was read", () => {
    const value = status(true, [target()]);
    value.sync.wahooRateLimit = {
      remaining: 187,
      resetsAt: "2026-08-23T12:00:00Z",
      observedAt: "2026-08-23T11:55:00Z",
    };
    renderConvergence(value);

    expect(
      screen.getByText(/Wahoo has 187 requests left, shared by every target here\./),
    ).toBeInTheDocument();
    expect(screen.getByText(/Resets /)).toBeInTheDocument();
    expect(screen.getByText(/Observed /)).toBeInTheDocument();
  });

  it("says a target is waiting to be connected rather than merely behind", () => {
    renderConvergence(
      status(false, [
        target({
          authorisation: "not_authorized",
          convergence: "unauthorized",
          routes: { current: 0, pending: 4, withheld: 0 },
        }),
      ]),
    );

    expect(screen.getByText("Not connected")).toBeInTheDocument();
    expect(screen.getByText(/has never been connected to Wahoo/)).toBeInTheDocument();
    // The counts are not repeated beside it: a target that cannot be written
    // to at all has nothing to say about how far behind it is.
    expect(screen.queryByText(/routes/)).not.toBeInTheDocument();
  });

  /*
   * The point of the whole section, for an operator who has just deployed: the
   * flow that fixes an unconnected target is a redirect, and until now the
   * page named no way to it at all.
   */
  it.each([
    ["not_authorized", "Connect rider-a"],
    ["needs_reauthorization", "Reconnect rider-a"],
  ])("offers the protected flow for a %s target", (authorisation, name) => {
    renderConvergence(
      status(false, [
        target({
          authorisation,
          convergence: "unauthorized",
          routes: { current: 0, pending: 4, withheld: 0 },
        }),
      ]),
    );

    // The slot is in the link text because two targets sit in this list.
    const connect = screen.getByRole("link", { name });
    // The service's own protected route, reached by leaving the application:
    // the flow goes to Wahoo and comes back, so it cannot be a client-side one.
    expect(connect).toHaveAttribute("href", "/oauth/wahoo/start/rider-a");
  });

  it("separates a target Wahoo rejected from one never connected", () => {
    renderConvergence(
      status(false, [
        target({
          authorisation: "needs_reauthorization",
          convergence: "unauthorized",
          routes: { current: 4, pending: 0, withheld: 0 },
          lastRun: {
            completedAt: "2026-08-18T06:00:04Z",
            result: "failed",
            failure: "authorization",
          },
        }),
      ]),
    );

    expect(screen.getByText("Reconnect needed")).toBeInTheDocument();
    expect(screen.getByText(/Wahoo stopped accepting/)).toBeInTheDocument();
    // Nothing about a rejected authorisation costs the operator any data, and a
    // page that leaves that unsaid invites a panicked re-run.
    expect(screen.getByText(/Nothing was deleted and nothing has been lost/)).toBeInTheDocument();
  });

  /*
   * A second flow invalidates the first, so a target midway through
   * connecting must be told to finish the one it has rather than handed a
   * control that quietly destroys it.
   */
  it("offers nothing to press while a connection is in flight", () => {
    renderConvergence(
      status(false, [
        target({
          authorisation: "pending",
          convergence: "unauthorized",
          routes: { current: 0, pending: 4, withheld: 0 },
        }),
      ]),
    );

    expect(screen.getByText("Connecting")).toBeInTheDocument();
    expect(screen.getByText(/A connection was started and has not come back/)).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(screen.queryByText("Not connected")).not.toBeInTheDocument();
  });

  it("asks the operator to look when it does not recognise the state", () => {
    renderConvergence(
      status(false, [
        target({ authorisation: "revoked_by_operator", convergence: "unauthorized" }),
      ]),
    );

    expect(screen.getByText("Connection state unknown")).toBeInTheDocument();
    expect(screen.getByText(/may be older than the service/)).toBeInTheDocument();
    // Starting a flow against a state this build cannot explain is a guess, and
    // one that would invalidate whatever flow is already running.
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  /*
   * The service reduces every unsuccessful run to `failed` in its one word, so
   * a target held by a deletion gate arrives here looking exactly like a
   * target that broke. It is the opposite situation: nothing was removed, and
   * running it again changes nothing until the operator decides it should.
   */
  it.each([
    ["deletion_limit", /more owned routes than the configured maximum/],
    ["empty_source", /came back empty after previously holding routes/],
  ])("reads a %s gate as held rather than as a fault", (failure, explanation) => {
    renderConvergence(
      status(false, [
        target({
          convergence: "failed",
          routes: { current: 4, pending: 2, withheld: 0 },
          lastRun: { completedAt: "2026-08-18T06:00:04Z", result: "blocked", failure },
        }),
      ]),
    );

    expect(screen.getByText(/^Held by a safety gate · /)).toBeInTheDocument();
    expect(screen.queryByText(/^Did not finish · /)).not.toBeInTheDocument();
    expect(screen.getByText(explanation)).toBeInTheDocument();
    expect(screen.getByText(/Nothing was deleted/)).toBeInTheDocument();
  });

  it("keeps a genuine fault reading as one", () => {
    renderConvergence(
      status(false, [
        target({
          convergence: "failed",
          lastRun: { completedAt: "2026-08-18T06:00:04Z", result: "failed", failure: "state" },
        }),
      ]),
    );

    expect(screen.getByText(/^Did not finish · /)).toBeInTheDocument();
    expect(screen.queryByText(/^Held by a safety gate · /)).not.toBeInTheDocument();
  });

  // The action names the target it reconciles, not a physical device: a
  // operator reading two rows must be able to tell which one a press affects.
  it("offers to reconcile a connected target by name", () => {
    renderConvergence(status(true, [target(), target({ id: "rider-b" })]));

    expect(screen.getByRole("button", { name: "Reconcile now: rider-a" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reconcile now: rider-b" })).toBeInTheDocument();
  });

  // A target that cannot be written to has nothing here worth reconciling:
  // the connect or reconnect flow is the only action offered instead.
  it.each(["not_authorized", "pending", "needs_reauthorization"])(
    "offers no reconcile action for a %s target",
    (authorisation) => {
      renderConvergence(status(false, [target({ authorisation, convergence: "unauthorized" })]));

      expect(screen.queryByRole("button", { name: /^Reconcile now/ })).not.toBeInTheDocument();
    },
  );

  it("triggers exactly the pressed target's reconciliation", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") {
        return new Response(JSON.stringify({ status: "accepted" }), { status: 202 });
      }

      return new Response(JSON.stringify(status(true, [target(), target({ id: "rider-b" })])), {
        status: 200,
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderConvergence(status(true, [target(), target({ id: "rider-b" })]));

    await userEvent.click(screen.getByRole("button", { name: "Reconcile now: rider-b" }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((call) => call[0] === "/v1/tasks/sync%3Atarget/run/rider-b"),
      ).toBe(true),
    );
    expect(
      fetchMock.mock.calls.some((call) => call[0] === "/v1/tasks/sync%3Atarget/run/rider-a"),
    ).toBe(false);
  });

  // sync:clear is admin-only on the wire even over the caller's own target,
  // unlike sync:target — so the control that starts it follows the same rule.
  it("offers the delete control only to an admin", () => {
    renderConvergence(status(true, [target()]), config(true));

    expect(screen.getByRole("button", { name: "Delete all routes…" })).toBeInTheDocument();
  });

  it("hides the delete control from a non-admin", () => {
    renderConvergence(status(true, [target()]), config(false));

    expect(screen.queryByRole("button", { name: "Delete all routes…" })).not.toBeInTheDocument();
  });

  // Deleting everything a target holds must not be one click away, and the
  // one thing a stray click cannot produce is the target's own name.
  it("will not delete a target's routes until its name is typed", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") {
        return new Response(JSON.stringify({ status: "accepted" }), { status: 202 });
      }

      return new Response(JSON.stringify(status(true, [target()])), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderConvergence(status(true, [target()]));

    await userEvent.click(screen.getByRole("button", { name: "Delete all routes…" }));

    const confirm = screen.getByRole("button", {
      name: "Delete every Domestique route from rider-a",
    });
    expect(confirm).toBeDisabled();

    // The wrong name is not enough, however plausible it looks.
    await userEvent.type(screen.getByLabelText(/Type/), "rider-b");
    expect(confirm).toBeDisabled();

    await userEvent.clear(screen.getByLabelText(/Type/));
    await userEvent.type(screen.getByLabelText(/Type/), "rider-a");
    expect(confirm).toBeEnabled();

    await userEvent.click(confirm);
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((call) => call[0] === "/v1/tasks/sync%3Aclear/run/rider-a"),
      ).toBe(true),
    );
  });

  it("says what clearing a target will and will not touch", async () => {
    renderConvergence(status(true, [target()]));

    await userEvent.click(screen.getByRole("button", { name: "Delete all routes…" }));

    // Both halves matter: what goes, and what is left alone. An operator
    // reaching for this is already worried about the second.
    expect(screen.getByText(/Routes you made\s+yourself are left alone/)).toBeInTheDocument();
    expect(screen.getByText(/The next sync puts these back/)).toBeInTheDocument();
  });

  it("abandons a clear that is cancelled", async () => {
    const fetchMock = vi.fn(
      async (_input: RequestInfo | URL, _init?: RequestInit) =>
        new Response(JSON.stringify(status(true, [target()])), { status: 200 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderConvergence(status(true, [target()]));

    await userEvent.click(screen.getByRole("button", { name: "Delete all routes…" }));
    await userEvent.type(screen.getByLabelText(/Type/), "rider-a");
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));

    expect(screen.getByRole("button", { name: "Delete all routes…" })).toBeInTheDocument();
    expect(fetchMock.mock.calls.some((call) => String(call[0]).includes("sync%3Aclear"))).toBe(
      false,
    );

    // Reopening starts from empty rather than from what was typed before.
    await userEvent.click(screen.getByRole("button", { name: "Delete all routes…" }));
    expect(screen.getByLabelText(/Type/)).toHaveValue("");
  });

  // A refused reconciliation is worth showing: the operator pressed something
  // and nothing happened.
  it("reports a rejected reconciliation", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: {
                code: "task_in_progress",
                message:
                  "the task is already running, or something it needs is held by another run",
              },
            }),
            { status: 409 },
          ),
      ),
    );
    renderConvergence(status(true, [target()]));

    await userEvent.click(screen.getByRole("button", { name: "Reconcile now: rider-a" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "the task is already running, or something it needs is held by another run",
    );
  });

  // A rider with no target yet has one way to get one, and it needs no target
  // identifier: the browser is never told its own subject.
  it("offers a non-admin the self-service connect flow when they have no target", () => {
    renderConvergence(status(true, []), config(false));

    const connect = screen.getByRole("link", { name: "Connect it" });
    expect(connect).toHaveAttribute("href", "/oauth/wahoo/start");
  });

  // An admin sees every rider's target, so an empty list means none exist yet
  // rather than that this caller's own is missing — the self-service prompt
  // would be misleading here.
  it("tells an admin no target has connected yet, without the self-service prompt", () => {
    renderConvergence(status(true, []), config(true));

    expect(screen.getByText("No target has connected yet.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Connect it" })).not.toBeInTheDocument();
  });

  // Owner is admin-only on the wire; when it is present the row says whose
  // target this is, so an admin reading a list of many can tell them apart.
  // Which empty state to show depends on identity.admin, so a still-loading
  // config must not be read as "not admin" — that would flash the wrong
  // state at an admin for a moment.
  it("shows a loading state rather than guessing while identity is still loading", () => {
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
        mutations: { retry: false },
      },
    });
    seedQuery(client, statusQuery().queryKey, status(true, []));
    // webUIConfigQuery is deliberately left unseeded, and its request left
    // unanswered, which is what a still-loading identity is.
    stubPendingFetch();

    render(
      <QueryClientProvider client={client}>
        <TargetConvergenceCard />
      </QueryClientProvider>,
    );

    expect(screen.getByRole("status", { name: "Loading targets" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Connect it" })).not.toBeInTheDocument();
    expect(screen.queryByText("No target has connected yet.")).not.toBeInTheDocument();
  });

  // A failed identity read must not be read as "not admin" either: that would
  // show a non-admin rider's self-service prompt to an admin whose own
  // config request happened to fail.
  it("reports an error rather than guessing when identity fails to load", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("failure", { status: 500 })),
    );
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
        mutations: { retry: false },
      },
    });
    seedQuery(client, statusQuery().queryKey, status(true, []));
    // webUIConfigQuery is deliberately left unseeded, so it fetches and fails.

    render(
      <QueryClientProvider client={client}>
        <TargetConvergenceCard />
      </QueryClientProvider>,
    );

    expect(await screen.findByText(/did not say who is signed in/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Connect it" })).not.toBeInTheDocument();
    expect(screen.queryByText("No target has connected yet.")).not.toBeInTheDocument();
  });

  it("calls the caller's own target theirs and another rider's by nickname", () => {
    renderConvergence(
      status(true, [
        target({ owner: "rider-a", own: true, ownerNickname: "Ry" }),
        target({ id: "rider-b", owner: "rider-b", ownerNickname: "Bee" }),
      ]),
    );

    expect(screen.getByText("You")).toBeInTheDocument();
    expect(screen.getByText("Bee")).toBeInTheDocument();
    expect(screen.queryByText(/rider-[ab]/)).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Reconcile now: your Wahoo account" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Reconcile now: Bee's Wahoo account" }),
    ).toBeInTheDocument();
  });

  it("tells an unnamed rider's target apart by its id", () => {
    renderConvergence(status(true, [target({ owner: "rider-a" })]));

    expect(screen.getByText("Unnamed")).toBeInTheDocument();
    expect(screen.getByText("rider-a")).toBeInTheDocument();
  });

  // A target without an owner is nobody's, so an admin must not read it as theirs.
  it("does not call an ownerless target the admin's own", () => {
    renderConvergence(status(true, [target()]));

    expect(screen.queryByText("You")).not.toBeInTheDocument();
    expect(screen.getByText("rider-a")).toBeInTheDocument();
  });

  it("calls the only target a non-admin is sent theirs", () => {
    renderConvergence(status(true, [target()]), config(false));

    expect(screen.getByText("You")).toBeInTheDocument();
    expect(screen.queryByText("rider-a")).not.toBeInTheDocument();
  });

  it("names the rider whose routes a deletion would take, and still asks for the id", async () => {
    renderConvergence(status(true, [target({ owner: "rider-a", ownerNickname: "Bee" })]));

    await userEvent.click(screen.getByRole("button", { name: "Delete all routes…" }));

    expect(
      screen.getByText("Delete Domestique routes from Bee's Wahoo account?"),
    ).toBeInTheDocument();
    const confirm = screen.getByRole("button", {
      name: "Delete every Domestique route from Bee's Wahoo account",
    });
    await userEvent.type(screen.getByLabelText(/Type/), "Bee");
    expect(confirm).toBeDisabled();
    await userEvent.clear(screen.getByLabelText(/Type/));
    await userEvent.type(screen.getByLabelText(/Type/), "rider-a");
    expect(confirm).toBeEnabled();
  });
});
