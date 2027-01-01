import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { getReversePlaceQueryKey, getSearchPlacesQueryKey } from "../../api/generated";
import {
  apiTokensQuery,
  settingsQuery,
  statusQuery,
  tasksQuery,
  webUIConfigQuery,
} from "../../api/queries";
import { apiTokens, settings, status, tasks } from "../../storybook/fixtures";
import { seedQuery } from "../../test/seedQuery";
import { AdminPage } from "./AdminPage";

function Address() {
  const { pathname } = useLocation();
  return <p data-testid="address">{pathname}</p>;
}

function renderPage(path: string, missing: string[] = []) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify({ runs: [] }), { status: 200 })),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, settingsQuery().queryKey, { ...settings, missing });
  seedQuery(client, statusQuery().queryKey, status);
  seedQuery(client, tasksQuery().queryKey, tasks);
  seedQuery(client, apiTokensQuery().queryKey, { tokens: apiTokens });
  seedQuery(client, webUIConfigQuery().queryKey, {
    basemaps: [],
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "admin@example.test", admin: true },
  });

  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <Address />
        <Routes>
          <Route path="admin" element={<AdminPage />} />
          <Route path="admin/:section" element={<AdminPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );

  return client;
}

const address = () => screen.getByTestId("address").textContent;

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("AdminPage", () => {
  it("opens on the service tab, holding only that group's settings", () => {
    renderPage("/admin");

    expect(address()).toBe("/admin/service");
    expect(screen.getByRole("tab", { name: "Service" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Timezone")).toBeInTheDocument();
    expect(screen.queryByText("Wahoo application")).not.toBeInTheDocument();
  });

  it("moves to a tab's own address and shows its group", async () => {
    renderPage("/admin/service");

    await userEvent.click(screen.getByRole("tab", { name: "Integrations" }));

    expect(address()).toBe("/admin/integrations");
    expect(screen.getByText("Wahoo application")).toBeInTheDocument();
    expect(screen.queryByText("Timezone")).not.toBeInTheDocument();
  });

  it("holds the API tokens in a tab of their own", async () => {
    renderPage("/admin/service");

    await userEvent.click(screen.getByRole("tab", { name: "API tokens" }));

    expect(address()).toBe("/admin/tokens");
    expect(screen.getByRole("button", { name: "New token" })).toBeInTheDocument();
  });

  it("names and explains each alert rather than showing its task and reason", () => {
    renderPage("/admin/alerting");

    expect(screen.getByRole("heading", { name: "Write to Wahoo" })).toBeInTheDocument();
    expect(
      screen.getByRole("switch", { name: "Write to Wahoo: Wahoo could not complete the write" }),
    ).not.toBeChecked();
    expect(screen.getByText(/^Wahoo could not be reached or refused a change/)).toBeInTheDocument();
    expect(screen.queryByText("sync:target")).not.toBeInTheDocument();
  });

  it("sends a library's Wahoo switch with its section", async () => {
    renderPage("/admin/integrations");
    // The reads a save triggers never settle, so the seeded data stays on screen.
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init?: RequestInit) =>
        init?.method === "PUT"
          ? Promise.resolve(new Response(JSON.stringify(settings), { status: 200 }))
          : new Promise<Response>(() => {}),
      ),
    );

    await userEvent.click(screen.getByRole("switch", { name: "Sync VeloPlanner to Wahoo" }));
    await userEvent.click(screen.getByRole("button", { name: "Save VeloPlanner" }));

    const put = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => String(url).includes("/v1/settings/sources/veloplanner"));
    expect(JSON.parse(String(put?.[1]?.body))).toMatchObject({ read: true, syncToWahoo: false });
  });

  it("offers Wahoo sync only while a library is synced to the catalogue", async () => {
    renderPage("/admin/integrations");

    const wahoo = screen.getByRole("switch", { name: "Sync Komoot to Wahoo" });
    expect(wahoo).toHaveAttribute("aria-disabled", "true");

    await userEvent.click(screen.getByRole("switch", { name: "Sync Komoot to catalogue" }));

    expect(wahoo).not.toHaveAttribute("aria-disabled", "true");
  });

  it("holds the background tasks at /admin/tasks", () => {
    renderPage("/admin/tasks");

    expect(screen.getByRole("heading", { name: "Background tasks" })).toBeInTheDocument();
  });

  // What setup still lacks matters whichever tab is open.
  it("names what is missing above the tabs, on every tab", () => {
    renderPage("/admin/tasks", ["Wahoo client secret"]);

    expect(screen.getByText("Not finished configuring")).toBeInTheDocument();
  });

  it("sends both features when one is switched off", async () => {
    renderPage("/admin/service");
    const fetch = vi.fn((_input: RequestInfo | URL, _init?: RequestInit) => {
      return new Promise<Response>(() => {});
    });
    vi.stubGlobal("fetch", fetch);

    await userEvent.click(screen.getByRole("switch", { name: "Rides and fitness" }));
    await userEvent.click(screen.getByRole("button", { name: "Save Features" }));

    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(String(url)).toBe("/v1/settings/features");
    expect(JSON.parse(String(init?.body))).toEqual({ planner: true, rides: false });
  });

  it("forgets the places found and named once other regions are saved", async () => {
    const client = renderPage("/admin/map");
    const places = [
      getSearchPlacesQueryKey({ query: "Gießen" }),
      getReversePlaceQueryKey({ latitude: 50.5841, longitude: 8.6784 }),
    ];
    for (const key of places) {
      seedQuery(client, key, { data: {} });
    }
    const kept = client.getQueryCache().getAll().length - places.length;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) =>
        init?.method === "PUT"
          ? new Response(JSON.stringify(settings), { status: 200 })
          : new Promise<Response>(() => {}),
      ),
    );

    await userEvent.type(
      screen.getByRole("spinbutton", { name: /Rebuild the surface index every/ }),
      "1",
    );
    await userEvent.click(screen.getByRole("button", { name: "Save Enabled regions" }));

    await waitFor(() => {
      for (const key of places) {
        expect(client.getQueryState(key)).toBeUndefined();
      }
    });
    expect(client.getQueryCache().getAll()).toHaveLength(kept);
  });
});
