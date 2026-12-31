/**
 * A deterministic stand-in for the MapLibre canvas, for stories that review
 * chrome and controls rather than rendered cartography.
 *
 * See `MapImplementationContext` in `MapWidget.tsx` for why this is a context
 * seam rather than a module mock: `react-map-gl/maplibre` re-exports via
 * `export *`, which Storybook's automock cannot transform.
 *
 * `useMap()` is untouched — it's the real hook from `react-map-gl/maplibre`,
 * and with no real `<Map>` mounted it reports no current map, same as it does
 * before the real map has loaded. `MapControls` and `MapViewport` already
 * handle that: buttons disabled, effects no-op. A story that needs a live map
 * instance keeps the real canvas instead.
 */

import { type ReactNode, useEffect, useRef } from "react";
import { MapImplementationContext, type MapImplementationProps } from "../components/map/MapWidget";

function FakeMap({
  children,
  mapStyle,
  onLoad,
  onIdle,
  style,
  "aria-label": ariaLabel,
}: MapImplementationProps) {
  const loaded = useRef(false);

  // `onIdle`, not just `onLoad`, fires on every run: a story whose controls
  // swap `mapStyle` needs `MapWidget` to see that style reported loaded again,
  // and it is `onIdle` that does that (see the comment on `MapWidget`'s own).
  // biome-ignore lint/correctness/useExhaustiveDependencies: mapStyle is read nowhere in the body; it is the re-run signal, not a value the effect needs.
  useEffect(() => {
    if (!loaded.current) {
      loaded.current = true;
      onLoad?.();
    }
    onIdle?.();
  }, [mapStyle, onLoad, onIdle]);

  return (
    <section
      aria-label={ariaLabel ?? "Map"}
      style={style}
      className="relative h-full w-full bg-[repeating-linear-gradient(45deg,var(--muted),var(--muted)_10px,var(--border)_10px,var(--border)_20px)]"
    >
      {children}
    </section>
  );
}

/**
 * The placeholder that never reports a style as loaded, so `MapWidget` holds
 * the layers back: a `<Source>` throws without a real map around it.
 */
function FakeMapWithoutLayers({
  onLoad: _onLoad,
  onIdle: _onIdle,
  ...props
}: MapImplementationProps) {
  return <FakeMap {...props} />;
}

/**
 * Wraps a story with the deterministic placeholder in place of the real map
 * canvas. `layers={false}` is for a map that draws a source of its own.
 */
export function ChromeMap({ children, layers = true }: { children: ReactNode; layers?: boolean }) {
  return (
    <MapImplementationContext.Provider value={layers ? FakeMap : FakeMapWithoutLayers}>
      {children}
    </MapImplementationContext.Provider>
  );
}
