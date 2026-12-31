import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { webUIConfigQuery } from "../../api/queries";
import type { WebUIConfig } from "../../api/types";
import {
  basemapAttributionQuery,
  type Credit,
  parseCredits,
  uniqueCredits,
} from "../../lib/attribution";
import { seedQuery } from "../../test/seedQuery";
import { DataSources } from "./DataSources";

function config(basemaps: WebUIConfig["basemaps"], planning = false): WebUIConfig {
  return {
    basemaps,
    planning,
    sourceBaseUrls: {},
    timezone: "Europe/Berlin",
    identity: { display: "rider@example.test" },
  } as WebUIConfig;
}

function show(
  basemaps: WebUIConfig["basemaps"],
  credits: Record<string, Credit[]> = {},
  planning = false,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, webUIConfigQuery().queryKey, config(basemaps, planning));
  for (const basemap of basemaps) {
    seedQuery(
      client,
      basemapAttributionQuery(basemap.styleUrl, basemap.styleUrlDark).queryKey,
      credits[basemap.styleUrl] ?? [],
    );
  }
  render(
    <QueryClientProvider client={client}>
      <DataSources />
    </QueryClientProvider>,
  );
}

const STREETS = {
  name: "Streets",
  styleUrl: "https://tiles.test/streets.json",
  darkCartography: false,
};
const SATELLITE = {
  name: "Satellite",
  styleUrl: "https://imagery.test/satellite.json",
  darkCartography: true,
};

describe("DataSources", () => {
  it("credits the surface and weather data whatever is configured", async () => {
    show([]);

    await waitFor(() => {
      expect(screen.getByRole("link", { name: "Geofabrik" })).toHaveAttribute(
        "href",
        "https://www.geofabrik.de/",
      );
    });
    expect(screen.getByRole("link", { name: "Open-Meteo.com" })).toHaveAttribute(
      "href",
      "https://open-meteo.com/",
    );
  });

  it("credits every configured basemap's provider", async () => {
    show([STREETS, SATELLITE], {
      [STREETS.styleUrl]: [{ text: "© Demo Cartography" }],
      [SATELLITE.styleUrl]: [{ text: "© Demo Imagery" }],
    });

    await waitFor(() => {
      expect(screen.getByText(/© Demo Cartography/)).toBeInTheDocument();
    });
    expect(screen.getByText(/© Demo Imagery/)).toBeInTheDocument();
  });

  it("says one provider's credit once, however many basemaps carry it", async () => {
    show([STREETS, SATELLITE], {
      [STREETS.styleUrl]: [{ text: "© One Provider" }],
      [SATELLITE.styleUrl]: [{ text: "© One Provider" }],
    });

    await waitFor(() => {
      expect(screen.getAllByText("© One Provider")).toHaveLength(1);
    });
  });

  it("leaves out a basemap whose style declares nothing", async () => {
    show([STREETS, SATELLITE], {
      [STREETS.styleUrl]: [{ text: "© Demo Cartography" }],
      [SATELLITE.styleUrl]: [],
    });

    await waitFor(() => {
      expect(screen.getByText("© Demo Cartography")).toBeInTheDocument();
    });
  });

  // This card is the only place any credit is shown, so a provider that cannot
  // be read must not take the others with it.
  it("keeps the rest when one basemap's credit could not be read", async () => {
    show([STREETS, SATELLITE], { [SATELLITE.styleUrl]: [{ text: "© Demo Imagery" }] });

    await waitFor(() => {
      expect(screen.getByText(/© Demo Imagery/)).toBeInTheDocument();
    });
    expect(screen.getByText("ODbL")).toBeInTheDocument();
    expect(screen.getByText(/Open-Meteo/)).toBeInTheDocument();
  });

  it("credits the routing engine only where the planner exists", async () => {
    show([], {}, true);

    await waitFor(() => {
      expect(screen.getByRole("link", { name: "BRouter" })).toBeInTheDocument();
    });
    expect(screen.getByRole("link", { name: "Bikerouter" })).toBeInTheDocument();
  });

  it("leaves routing out without the planner", async () => {
    show([]);

    await waitFor(() => {
      expect(screen.getByText("ODbL")).toBeInTheDocument();
    });
    expect(screen.queryByText("BRouter")).not.toBeInTheDocument();
  });
});

describe("parseCredits", () => {
  it("counts credits leading to one place once", () => {
    const osm = "https://www.openstreetmap.org/copyright";
    expect(
      uniqueCredits([
        { text: "OpenStreetMap", href: osm },
        { text: "© OpenStreetMap contributors", href: osm },
      ]),
    ).toEqual([{ text: "OpenStreetMap", href: osm }]);
  });

  it("reads one credit per link, keeping only web links", () => {
    expect(
      parseCredits(
        '<a href="https://openfreemap.org">OpenFreeMap</a> <a href="javascript:alert(1)">&copy; Evil</a> Data from x',
      ),
    ).toEqual([{ text: "OpenFreeMap", href: "https://openfreemap.org" }, { text: "© Evil" }]);
  });

  it("keeps a credit that links nothing as its text", () => {
    expect(parseCredits("&copy;  Plain  Tiles")).toEqual([{ text: "© Plain Tiles" }]);
  });
});
