/**
 * The MapLibre canvas that every map in the application is built on.
 *
 * What it is handed arrives in two parts, because a change of style asks
 * something different of each. Layers cannot outlive the style holding them,
 * so they wait for it and are built again when it is replaced. Furniture is
 * DOM standing beside the canvas and is never taken down at all.
 */

import {
  type ComponentType,
  type CSSProperties,
  createContext,
  type ReactNode,
  useContext,
  useState,
} from "react";
import type {
  MapLayerMouseEvent,
  StyleSpecification,
  ViewStateChangeEvent,
} from "react-map-gl/maplibre";
import { Map as MapLibre } from "react-map-gl/maplibre";
import "maplibre-gl/dist/maplibre-gl.css";
// Configures the shared worker pool; without it this map renders no tiles.
import "../../lib/maplibre";

/**
 * Either fetched (a real basemap) or inline (a world ride's blank style,
 * built with no request the Content-Security-Policy would have to admit).
 */
export type MapStyle = string | StyleSpecification;

/** What `MapWidget` hands whichever canvas implementation it renders. */
export interface MapImplementationProps {
  mapStyle: MapStyle;
  onLoad?: () => void;
  onIdle?: () => void;
  style?: CSSProperties;
  "aria-label"?: string;
  attributionControl?: false;
  interactiveLayerIds?: string[];
  cursor?: string;
  onClick?: (event: MapLayerMouseEvent) => void;
  onMouseMove?: (event: MapLayerMouseEvent) => void;
  onMouseOut?: () => void;
  children?: ReactNode;
}

/**
 * The canvas `MapWidget` renders, real MapLibre unless a story overrides it.
 *
 * Live tiles and WebGL rasterization make the real canvas non-deterministic
 * across runs, so no capture of a story that mounts it is stable. Storybook
 * cannot mock `react-map-gl/maplibre` itself — its entry file re-exports
 * everything via `export *`, a shape Storybook's automock explicitly refuses
 * to transform — so the seam lives here instead: `ChromeMap` in
 * `src/storybook/mapMock.tsx` provides a deterministic placeholder through
 * this context for the stories that opt in via that decorator; every other
 * consumer (the app itself, and stories reviewing real route geometry) gets
 * the real canvas untouched.
 */
export const MapImplementationContext = createContext<ComponentType<MapImplementationProps> | null>(
  null,
);

/**
 * The real canvas, wrapped rather than handed to the context directly: MapLibre's
 * export is a `ForwardRefExoticComponent`, not the plain `ComponentType` the context
 * expects. Forwarding `MapImplementationProps` through a typed function fits the
 * default implementation to the context type without a cast — so a prop the two
 * share but disagree on the type of is still caught at compile time, the way a
 * plain `unknown` cast to `ComponentType` would not catch it.
 */
function RealMap(props: MapImplementationProps) {
  return <MapLibre {...props} />;
}

export interface MapWidgetProps {
  /** The cartography to load. The map never chooses a style for its caller. */
  styleUrl: MapStyle;
  /**
   * Anything the style has a say over: sources, layers, and the camera that
   * frames them. Held back until the style has loaded, and mounted again from
   * scratch when a new one replaces it, because none of it can be added to a
   * style that is not there.
   */
  children?: ReactNode;
  /**
   * Controls, overlays, and the rest of the furniture around the map.
   *
   * Mounted with the map and left alone through every change of style. It is
   * ordinary DOM that owes the cartography nothing, and holding it back with
   * the layers made the whole corner of the map blink each time a reader
   * chose a different basemap.
   */
  furniture?: ReactNode;
  /** A useful name for the map's canvas. */
  ariaLabel?: string;
  /** The MapLibre layers that can answer pointer events. */
  interactiveLayerIds?: string[];
  cursor?: string;
  onClick?: (event: MapLayerMouseEvent) => void;
  onMouseMove?: (event: MapLayerMouseEvent) => void;
  onMouseOut?: () => void;
  onMouseDown?: (event: MapLayerMouseEvent) => void;
  /** The camera starting to move; only a reader's own gesture or button press carries an `originalEvent`. */
  onMoveStart?: (event: ViewStateChangeEvent) => void;
}

export function MapWidget({
  styleUrl,
  children,
  furniture,
  ariaLabel = "Map",
  interactiveLayerIds = [],
  cursor = "",
  onClick,
  onMouseMove,
  onMouseOut,
  onMouseDown,
  onMoveStart,
}: MapWidgetProps) {
  const [loadedStyleUrl, setLoadedStyleUrl] = useState<MapStyle | null>(null);
  const MapComponent = useContext(MapImplementationContext) ?? RealMap;

  return (
    <div className="route-map">
      <MapComponent
        mapStyle={styleUrl}
        onLoad={() => setLoadedStyleUrl(styleUrl)}
        // `idle`, not `styledata`. Changing the basemap fires `styledata` several
        // times and the only one reporting `isStyleLoaded()` describes the style
        // being replaced, so a swap that missed that accidental true left the
        // routes gone for good. `idle` is the first moment the layers can be added.
        onIdle={() => setLoadedStyleUrl(styleUrl)}
        style={{ width: "100%", height: "100%" }}
        aria-label={ariaLabel}
        attributionControl={false}
        interactiveLayerIds={interactiveLayerIds}
        cursor={cursor}
        {...(onClick ? { onClick } : {})}
        {...(onMouseMove ? { onMouseMove } : {})}
        {...(onMouseOut ? { onMouseOut } : {})}
        {...(onMouseDown ? { onMouseDown } : {})}
        {...(onMoveStart ? { onMoveStart } : {})}
      >
        {furniture}
        {loadedStyleUrl === styleUrl ? children : null}
      </MapComponent>
    </div>
  );
}
