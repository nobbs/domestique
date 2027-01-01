/**
 * Location and zoom controls placed over a MapWidget.
 *
 * Anything else the corner should hold comes in as children and stacks under
 * the zoom pair — the basemap chooser does. It arrives that way rather than as
 * props because what a reader may choose as the ground is the map's business
 * and not these two controls'.
 *
 * The zoom pair is hidden from a coarse pointer, which has pinching instead;
 * the rule for it is `.map-zoom` in `index.css`.
 */

import { IconCurrentLocation, IconMinus, IconPlus } from "@tabler/icons-react";
import { type MouseEvent, type ReactNode, useState } from "react";
import { Marker, useMap } from "react-map-gl/maplibre";
import { ButtonGroup } from "@/components/ui/button-group";
import { LOCATION_ZOOM } from "../../lib/startupLocation";
import { Button } from "../Button";
import { CompassButton } from "./CompassButton";
import { LocationPin } from "./LocationPin";

export function MapControls({
  children,
  hideLocate = false,
}: {
  children?: ReactNode;
  /** Omits the geolocate button, for a canvas with no real GPS to find. */
  hideLocate?: boolean;
}) {
  const { current: map } = useMap();
  const [location, setLocation] = useState<{ longitude: number; latitude: number } | null>(null);
  const geolocationAvailable = typeof navigator !== "undefined" && "geolocation" in navigator;

  // A press is the reader moving the map as much as a drag is, so each move says
  // which event it answers, as MapLibre's own gestures do.
  const locate = (event: MouseEvent) => {
    if (!geolocationAvailable || !map) {
      return;
    }

    navigator.geolocation.getCurrentPosition(({ coords }) => {
      setLocation({ longitude: coords.longitude, latitude: coords.latitude });
      map.flyTo(
        {
          center: [coords.longitude, coords.latitude],
          zoom: Math.max(map.getZoom(), LOCATION_ZOOM),
        },
        { originalEvent: event.nativeEvent },
      );
    });
  };

  return (
    <>
      {location ? (
        // Nothing to press here, so a click lands on the map beneath it.
        <Marker
          longitude={location.longitude}
          latitude={location.latitude}
          anchor="bottom"
          className="pointer-events-none"
        >
          <LocationPin />
        </Marker>
      ) : null}
      {/* Only where the corner is: the controls themselves are the application's own. */}
      <div className="map-controls">
        {hideLocate ? null : (
          <Button
            variant="panel"
            icon={<IconCurrentLocation stroke={2} />}
            onClick={locate}
            disabled={!geolocationAvailable || !map}
            aria-label="Find my location"
            title="Find my location"
          />
        )}
        {/*
         * The frame belongs to the group rather than to each button: one edge,
         * one radius, one shadow, and a rule between the buttons instead of
         * around them. It is a ring rather than a border because a border
         * would be laid out as well as drawn, and these buttons are 32 pixels
         * wide including their own edges — a group adding two more would stand
         * two wider than the single button above it.
         */}
        <ButtonGroup
          orientation="vertical"
          className="map-zoom divide-y divide-[var(--rule)] rounded-[9px] bg-[var(--panel)] shadow-[var(--shadow)] ring-1 ring-[var(--rule)] ring-inset [&>*:not(:first-child)]:rounded-t-none [&>*:not(:last-child)]:rounded-b-none"
        >
          <Button
            variant="ghost"
            icon={<IconPlus stroke={2} />}
            onClick={(event) => map?.zoomIn({}, { originalEvent: event.nativeEvent })}
            disabled={!map}
            aria-label="Zoom in"
            title="Zoom in"
          />
          <Button
            variant="ghost"
            icon={<IconMinus stroke={2} />}
            onClick={(event) => map?.zoomOut({}, { originalEvent: event.nativeEvent })}
            disabled={!map}
            aria-label="Zoom out"
            title="Zoom out"
          />
        </ButtonGroup>
        {/* Not inside the zoom group: that pair hides from a coarse pointer,
            and touch is exactly where twist-rotation lives. */}
        <CompassButton />
        {children}
      </div>
    </>
  );
}
