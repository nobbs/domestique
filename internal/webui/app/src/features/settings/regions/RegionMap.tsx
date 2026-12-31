/**
 * The regions on a map, each switched on and off by a click. Germany's states
 * are always drawn; anywhere else appears once it has been searched for.
 */

import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Layer, Source } from "react-map-gl/maplibre";
import { regionBordersQuery, webUIConfigQuery } from "../../../api/queries";
import type { BoundingBox, RegionBorder } from "../../../api/types";
import { MapViewport } from "../../../components/map/MapViewport";
import { MapWidget } from "../../../components/map/MapWidget";
import { basemapFor, useBasemapChoice, usePrefersDarkScheme } from "../../../lib/basemap";
import { regionShade } from "../../../lib/regionShade";
import { resolvesDark, useThemeChoice } from "../../../lib/theme";
import { useThemeColour } from "../../../lib/themeColour";
import { covers, GERMAN_STATES, GERMANY, press, region } from "./model";

/** The regions the map asks for whatever is chosen, so that choosing one of them loads nothing. */
export const HOME_REGIONS: string[] = [GERMANY, ...GERMAN_STATES.map((state) => state.slug)];

const HOME_BOUNDS: BoundingBox = [5.7, 47.2, 15.1, 55.1];

/** How many regions the service answers borders for at once. */
const MOST_BORDERS = 100;

/**
 * What the map draws: the states, and every chosen region. The larger comes
 * first, so that a region lies over the one that contains it and takes the click.
 */
export function drawnRegions(borders: RegionBorder[], value: readonly string[]) {
  const drawn = borders
    .filter((border) => border.region !== GERMANY || value.includes(GERMANY))
    .sort((a, b) => a.region.split("/").length - b.region.split("/").length);

  return {
    type: "FeatureCollection" as const,
    features: drawn.map((border) => ({
      type: "Feature" as const,
      properties: {
        slug: border.region,
        enabled: value.some((held) => held === border.region || covers(held, border.region)),
      },
      geometry: { type: "MultiPolygon" as const, coordinates: border.polygons },
    })),
  };
}

export function RegionMap({
  value,
  onChange,
}: {
  value: string[];
  onChange: (value: string[]) => void;
}) {
  const config = useQuery(webUIConfigQuery());
  const [themeChoice] = useThemeChoice();
  const [basemapChoice] = useBasemapChoice();
  const dark = resolvesDark(themeChoice, usePrefersDarkScheme());
  const basemap = config.data ? basemapFor(config.data, dark, basemapChoice) : null;
  const abroad = value
    .filter((slug) => region(slug) && !HOME_REGIONS.includes(slug))
    .slice(0, MOST_BORDERS);
  const home = useQuery(regionBordersQuery(HOME_REGIONS));
  const others = useQuery({ ...regionBordersQuery(abroad), enabled: abroad.length > 0 });
  const drawn = useMemo(
    () => drawnRegions([...(home.data ?? []), ...(others.data ?? [])], value),
    [home.data, others.data, value],
  );
  const shade = regionShade(basemap?.styleUrl ?? "");
  const themeAccent = useThemeColour("--accent", "#2f6fdb");
  const themeInk = useThemeColour("--ink-2", "#6e6d6a");
  const accent = shade.chosen ?? themeAccent;
  const ink = shade.line ?? themeInk;

  if (!basemap?.styleUrl) {
    return null;
  }

  return (
    <div className="h-[460px] overflow-hidden rounded-lg border border-[var(--rule)]">
      <MapWidget
        styleUrl={basemap.styleUrl}
        ariaLabel="Enabled regions map"
        interactiveLayerIds={["regions-fill"]}
        cursor="pointer"
        onClick={(event) => {
          const slug: unknown = event.features?.[0]?.properties?.slug;
          if (typeof slug === "string") {
            onChange(press(value, slug));
          }
        }}
      >
        <MapViewport bounds={HOME_BOUNDS} maxZoom={12} />
        <Source id="regions" type="geojson" data={drawn}>
          <Layer
            id="regions-fill"
            type="fill"
            paint={{
              "fill-color": accent,
              "fill-opacity": ["case", ["get", "enabled"], 0.35, 0],
            }}
          />
          <Layer
            id="regions-line"
            type="line"
            paint={{
              "line-color": ["case", ["get", "enabled"], accent, ink],
              "line-width": ["case", ["get", "enabled"], 1.8, 0.8],
            }}
          />
        </Source>
      </MapWidget>
    </div>
  );
}
