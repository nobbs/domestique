import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { regionBordersQuery, webUIConfigQuery } from "../../../api/queries";
import { seedQuery } from "../../../test/seedQuery";

const pressed = vi.hoisted(() => ({ slug: "" }));

vi.mock("../../../components/map/MapWidget", () => ({
  MapWidget: ({
    ariaLabel,
    children,
    onClick,
  }: {
    ariaLabel: string;
    children: ReactNode;
    onClick: (event: unknown) => void;
  }) => (
    <button
      type="button"
      aria-label={ariaLabel}
      onClick={() =>
        onClick({ features: pressed.slug ? [{ properties: { slug: pressed.slug } }] : [] })
      }
    >
      {children}
    </button>
  ),
}));
vi.mock("../../../components/map/MapViewport", () => ({ MapViewport: () => null }));
vi.mock("react-map-gl/maplibre", () => ({
  Source: ({ data }: { data: unknown }) => (
    <span data-testid="regions" data-geometry={JSON.stringify(data)} />
  ),
  Layer: () => null,
}));

const { RegionPicker } = await import("./RegionPicker");
const { drawnRegions } = await import("./RegionMap");
const { HOME_REGIONS } = await import("./model");

const border = (region: string) => ({ region, polygons: [] });
const HESSEN = "europe/germany/hessen";

function Held({ initial }: { initial: string[] }) {
  const [value, setValue] = useState(initial);
  return <RegionPicker value={value} onChange={setValue} />;
}

function show(initial: string[], abroad: string[] = []) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, webUIConfigQuery().queryKey, {
    basemaps: [{ name: "Streets", styleUrl: "https://tiles.example/style.json" }],
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "admin@example.test", admin: true },
  });
  seedQuery(client, regionBordersQuery(HOME_REGIONS).queryKey, {
    borders: HOME_REGIONS.map(border),
  });
  if (abroad.length > 0) {
    seedQuery(client, regionBordersQuery(abroad).queryKey, { borders: abroad.map(border) });
  }
  return render(
    <QueryClientProvider client={client}>
      <Held initial={initial} />
    </QueryClientProvider>,
  );
}

const press = (slug: string) => {
  pressed.slug = slug;
  fireEvent.click(screen.getByRole("button", { name: "Enabled regions map" }));
};
const chosen = () =>
  within(screen.queryByRole("list", { name: "Selected regions" }) ?? document.createElement("ul"))
    .queryAllByRole("listitem")
    .map((item) => item.firstElementChild?.getAttribute("title"));

describe("RegionPicker", () => {
  it("switches a region on and off by a press on the map", () => {
    show([]);
    press(HESSEN);
    expect(chosen()).toEqual([HESSEN]);
    press("");
    expect(chosen()).toEqual([HESSEN]);
    press(HESSEN);
    expect(chosen()).toEqual([]);
    expect(screen.getByText(/nothing is limited/)).toBeInTheDocument();
  });

  it("says that a click on a state switches off the whole country it is on through", () => {
    show(["europe/germany"]);
    expect(screen.getByText(/switches all of Germany off/)).toBeInTheDocument();
    press(HESSEN);
    expect(chosen()).toEqual([]);
    expect(screen.queryByText(/switches all of/)).toBeNull();
  });

  it("finds a region by name, adds it, and draws it", () => {
    show([HESSEN], ["europe/luxembourg"]);
    expect(screen.queryByRole("list", { name: "Matching regions" })).toBeNull();

    fireEvent.change(screen.getByRole("textbox"), { target: { value: "Luxembourg" } });
    const matches = within(screen.getByRole("list", { name: "Matching regions" }));
    fireEvent.click(matches.getByText("europe/luxembourg"));

    expect(chosen()).toEqual([HESSEN, "europe/luxembourg"]);
    expect(screen.getByRole("textbox")).toHaveValue("");
    expect(screen.getByTestId("regions").dataset.geometry).toContain("europe/luxembourg");
  });

  it("removes a region by its chip", () => {
    show([HESSEN]);
    fireEvent.click(screen.getByRole("button", { name: /^Remove Hessen/ }));

    expect(chosen()).toEqual([]);
  });
});

describe("RegionPicker without its borders", () => {
  const showFailing = (initial: string[], home: boolean) => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(client, webUIConfigQuery().queryKey, {
      basemaps: [{ name: "Streets", styleUrl: "https://tiles.example/style.json" }],
      sourceBaseUrls: {},
      timezone: "Europe/Berlin",
      identity: { display: "admin@example.test", admin: true },
    });
    if (home) {
      seedQuery(client, regionBordersQuery(HOME_REGIONS).queryKey, {
        borders: HOME_REGIONS.map(border),
      });
    }
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ error: {} }), { status: 503 })),
    );
    render(
      <QueryClientProvider client={client}>
        <Held initial={initial} />
      </QueryClientProvider>,
    );
  };
  afterEach(() => vi.unstubAllGlobals());

  it("says the map cannot be used, and points to the search, which still works", async () => {
    showFailing([], false);

    expect(await screen.findByRole("alert")).toHaveTextContent(/Search for a region by name/);
    expect(screen.queryByText(/Click a region on the map/)).toBeNull();

    fireEvent.change(screen.getByRole("textbox", { name: "Search for a region" }), {
      target: { value: "Hessen" },
    });
    fireEvent.click(screen.getByText(HESSEN));
    expect(chosen()).toEqual([HESSEN]);
  });

  it("says so when only the regions outside Germany are missing", async () => {
    showFailing(["europe/luxembourg"], true);

    expect(await screen.findByRole("alert")).toHaveTextContent(/They are still enabled/);
    expect(screen.getByText(/Click a region on the map/)).toBeInTheDocument();
  });
});

describe("drawnRegions", () => {
  const slugs = (value: string[]) =>
    drawnRegions([border("europe/germany/bayern"), border("europe/germany")], value).features.map(
      ({ properties }) => [properties.slug, properties.enabled],
    );

  it("draws the country only while it is chosen, under its states, which are then on", () => {
    expect(slugs([])).toEqual([["europe/germany/bayern", false]]);
    expect(slugs(["europe/germany"])).toEqual([
      ["europe/germany", true],
      ["europe/germany/bayern", true],
    ]);
  });
});
