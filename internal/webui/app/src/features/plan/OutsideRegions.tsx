import { useMemo } from "react";
import { Layer, Marker, Source } from "react-map-gl/maplibre";
import type { RegionBorder } from "../../api/types";
import { regionShade } from "../../lib/regionShade";
import { outsideShape } from "../../lib/regions";
import { useThemeColour } from "../../lib/themeColour";

/**
 * Everything outside the enabled regions, greyed out under the plan. It stays
 * mounted while the borders load: a layer mounted later would draw over the plan.
 */
export function OutsideShade({
  borders,
  styleUrl,
}: {
  borders: RegionBorder[] | null;
  styleUrl: string;
}) {
  const shade = regionShade(styleUrl);
  const ink = useThemeColour("--ink-2", "#6e6d6a");
  const shape = useMemo(() => (borders ? outsideShape(borders) : null), [borders]);
  const area = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: { type: "MultiPolygon" as const, coordinates: shape?.area ?? [] },
    }),
    [shape],
  );
  const border = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: { type: "MultiLineString" as const, coordinates: shape?.border ?? [] },
    }),
    [shape],
  );

  return (
    <>
      <Source id="plan-outside" type="geojson" data={area}>
        <Layer
          id="plan-outside-fill"
          type="fill"
          paint={{ "fill-color": shade.fill, "fill-opacity": shade.opacity }}
        />
      </Source>
      <Source id="plan-region-border" type="geojson" data={border}>
        <Layer
          id="plan-region-border-line"
          type="line"
          paint={{ "line-color": shade.line ?? ink, "line-width": 1.5, "line-dasharray": [3, 2] }}
        />
      </Source>
    </>
  );
}

/** Says at the point itself why no waypoint landed there. A press goes through it to the map. */
export function RefusedPoint({
  longitude,
  latitude,
  reason,
}: {
  longitude: number;
  latitude: number;
  reason: string;
}) {
  return (
    <Marker
      longitude={longitude}
      latitude={latitude}
      anchor="bottom"
      style={{ pointerEvents: "none" }}
    >
      <p
        role="alert"
        className="mb-1 rounded-lg border border-[var(--alert)] bg-[var(--panel)] px-2.5 py-1.5 font-sans text-[var(--alert)] text-xs shadow"
      >
        {reason}
      </p>
    </Marker>
  );
}
