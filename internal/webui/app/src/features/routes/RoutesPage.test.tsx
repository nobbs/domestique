import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { routesQuery, statusQuery, webUIConfigQuery } from "../../api/queries";
import type { Route } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { IDLE_STATUS } from "../../test/status";
import { RoutesPage } from "./RoutesPage";

function route(sourceRouteId: number, title: string): Route {
  return {
    provider: "veloplanner",
    sourceRouteId,
    stageOrder: 1,
    title,
    sourceRouteName: title,
    routeName: title,
    distanceMetres: 42_000,
    ascentMetres: 610,
    movingSeconds: 7200,
  } as Route;
}

/** `routes` left undefined leaves the library to the stubbed 503. */
function renderPage(routes?: Route[]) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, statusQuery().queryKey, IDLE_STATUS);
  seedQuery(client, webUIConfigQuery().queryKey, {
    basemaps: [],
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "rider@example.test", admin: false },
    rides: false,
  });
  if (routes) {
    seedQuery(client, routesQuery().queryKey, routes);
  }
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/routes"]}>
        <RoutesPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("RoutesPage", () => {
  it("lists the library by name, each row leading to its route", () => {
    renderPage([route(2, "Vosges Ridge"), route(1, "Alsace Loop")]);

    const rows = screen.getAllByRole("listitem");
    expect(rows.map((row) => row.textContent)).toEqual([
      expect.stringContaining("Alsace Loop"),
      expect.stringContaining("Vosges Ridge"),
    ]);
    expect(screen.getByRole("link", { name: /Alsace Loop/ })).toHaveAttribute(
      "href",
      "/routes/veloplanner/1/1",
    );
  });

  it("says a library with nothing in it is empty", () => {
    renderPage([]);

    expect(screen.getByText(/The library holds no routes yet/)).toBeInTheDocument();
  });

  it("says so when the library does not arrive", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("{}", { status: 503 })),
    );
    renderPage();

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the route library.");
  });
});
