/**
 * The ride map's own furniture, without a canvas: the expand toggle it adds
 * beside the zoom pair, which `ActivityPage.test.tsx` mocks away.
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { webUIConfigQuery } from "../../api/queries";
import type { ActivityTrackRoads, WebUIConfig } from "../../api/types";
import { ChromeMap } from "../../storybook/mapMock";
import { stubPendingFetch } from "../../test/network";
import { seedQuery } from "../../test/seedQuery";
import { ActivityMap } from "./ActivityMap";

// The overlay draws the recorded track itself, and a world's own artwork is a
// source and a layer of its own — both need a real MapLibre instance this
// test never mounts. Only the furniture around them is in question, and where
// the artwork's corners were placed.
vi.mock("../routes/RouteOverlay", () => ({ RouteOverlay: () => null }));
const artwork = vi.hoisted(() => ({ coordinates: null as unknown, data: null as unknown }));
vi.mock("react-map-gl/maplibre", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-map-gl/maplibre")>()),
  Source: (props: { coordinates?: unknown; data?: unknown }) => {
    artwork.coordinates = props.coordinates;
    artwork.data = props.data;

    return null;
  },
  Layer: () => null,
}));

// What the camera was actually asked to frame: `MapViewport`'s own effects
// need a live map instance this test never mounts, so the prop it would have
// acted on is captured here instead.
const framed = vi.hoisted(() => ({ bounds: null as unknown }));
vi.mock("../../components/map/MapViewport", () => ({
  MapViewport: (props: { bounds: unknown }) => {
    framed.bounds = props.bounds;

    return null;
  },
}));

const CONFIG: WebUIConfig = {
  basemaps: [
    { name: "Streets", styleUrl: "https://example.test/style.json", darkCartography: false },
  ],
  sourceBaseUrls: {},
  timezone: "Europe/Berlin",
  identity: { display: "rider@example.test", admin: false },
};

const WORLD = {
  id: 9,
  name: "Makuri Islands",
  mapUrl: "/v1/zwift/worlds/9/map",
  bounds: { north: -1, west: 10, south: -2, east: 11 },
  imageQuarterTurns: 0,
};

function show(
  expanded: boolean,
  onExpandedChange = vi.fn(),
  world?: typeof WORLD,
  virtual = false,
  roads?: ActivityTrackRoads,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, webUIConfigQuery().queryKey, CONFIG);

  render(
    <QueryClientProvider client={client}>
      <ChromeMap>
        <ActivityMap
          coordinates={[]}
          world={world ?? null}
          virtual={virtual}
          roads={roads}
          bounds={[8.4, 49, 8.6, 49.2]}
          profile={null}
          activeMetres={null}
          onActiveChange={() => {}}
          expanded={expanded}
          onExpandedChange={onExpandedChange}
        />
      </ChromeMap>
    </QueryClientProvider>,
  );

  return onExpandedChange;
}

describe("ActivityMap's expand toggle", () => {
  it("draws nothing outdoors until the basemap config has answered", () => {
    stubPendingFetch();
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });

    const { container } = render(
      <QueryClientProvider client={client}>
        <ChromeMap>
          <ActivityMap
            coordinates={[]}
            world={null}
            bounds={[8.4, 49, 8.6, 49.2]}
            profile={null}
            activeMetres={null}
            onActiveChange={() => {}}
            expanded={false}
            onExpandedChange={() => {}}
          />
        </ChromeMap>
      </QueryClientProvider>,
    );

    expect(container).toBeEmptyDOMElement();
  });

  it("offers to expand when collapsed", () => {
    show(false);

    expect(screen.getByRole("button", { name: "Expand map" })).toBeInTheDocument();
  });

  it("offers to collapse when expanded, and reports a press", async () => {
    const user = userEvent.setup();
    const onExpandedChange = show(true);

    await user.click(screen.getByRole("button", { name: "Collapse map" }));

    expect(onExpandedChange).toHaveBeenCalledWith(false);
  });
});

// A ride in a virtual world is drawn over that world's own artwork: its
// coordinates are not the ground's, so no basemap could be true under them.
describe("ActivityMap in a virtual world", () => {
  it("labels the canvas for the world instead of a basemap, and keeps the toggle", async () => {
    const onExpandedChange = show(false, vi.fn(), WORLD);

    expect(
      screen.getByRole("region", { name: "Recorded track in Makuri Islands" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Recorded track" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Expand map" }));
    expect(onExpandedChange).toHaveBeenCalledWith(true);
  });

  it("offers no geolocate button: a world has nothing real to find", () => {
    show(false, vi.fn(), WORLD);

    expect(screen.queryByRole("button", { name: "Find my location" })).not.toBeInTheDocument();
  });

  // The world's own bounds are the whole island, which is what places its
  // artwork — framing the camera to them too zoomed every ride out to the
  // island regardless of how short it was, however far it sat from centre.
  it("frames the camera to the ride's own track, not the whole world", () => {
    show(false, vi.fn(), WORLD);

    expect(framed.bounds).toEqual([8.4, 49, 8.6, 49.2]);
  });

  // Zwift publishes the newer worlds' artwork a quarter turn from the frame
  // their coordinates are quoted in. Turning it is a cyclic shift of the four
  // corners an image source names, clockwise: the image's top-left corner is
  // handed the box corner that ends up there once the artwork stands upright.
  it("places the artwork's corners square with the world when it needs no turn", () => {
    show(false, vi.fn(), WORLD);

    expect(artwork.coordinates).toEqual([
      [10, -1],
      [11, -1],
      [11, -2],
      [10, -2],
    ]);
  });

  it("shifts the artwork's corners by the turns the world carries", () => {
    show(false, vi.fn(), { ...WORLD, imageQuarterTurns: 3 });

    expect(artwork.coordinates).toEqual([
      [10, -2],
      [10, -1],
      [11, -1],
      [11, -2],
    ]);
  });
});

// MyWhoosh publishes no map, so its rides are drawn on a plain background:
// over a basemap the line would claim ground it never touched.
describe("ActivityMap in a world without a map", () => {
  it("draws no basemap and no artwork, and offers no geolocate button", () => {
    artwork.coordinates = null;
    show(false, vi.fn(), undefined, true);

    expect(
      screen.getByRole("region", { name: "Recorded track in a virtual world" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Recorded track" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Find my location" })).not.toBeInTheDocument();
    expect(artwork.coordinates).toBeNull();
    expect(framed.bounds).toEqual([8.4, 49, 8.6, 49.2]);
  });

  it("draws the world's roads beneath the ride where they are known", () => {
    const lines: [number, number][][] = [
      [
        [8.4, 49],
        [8.5, 49.1],
      ],
    ];
    show(false, vi.fn(), undefined, true, { world: "Arabia", lines });

    expect(screen.getByRole("region", { name: "Recorded track in Arabia" })).toBeInTheDocument();
    expect(artwork.data).toMatchObject({
      geometry: { type: "MultiLineString", coordinates: lines },
    });
  });
});
