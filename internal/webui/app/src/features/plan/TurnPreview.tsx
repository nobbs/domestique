/** A plan's turn instructions before they are ridden: listed, one at a time on a card, and on the map. */

import {
  IconArrowBackUp,
  IconArrowBearLeft,
  IconArrowBearLeft2,
  IconArrowBearRight,
  IconArrowBearRight2,
  IconArrowRoundaboutRight,
  IconArrowSharpTurnLeft,
  IconArrowSharpTurnRight,
  IconArrowUp,
  IconChevronLeft,
  IconChevronRight,
  IconCornerUpLeft,
  IconCornerUpRight,
  IconNavigationFilled,
  IconX,
  type TablerIcon,
} from "@tabler/icons-react";
import { type Ref, useEffect, useMemo, useRef } from "react";
import { Layer, Marker, Source, useMap } from "react-map-gl/maplibre";
import type { PlanTurn, Position } from "../../api/types";
import { Button } from "../../components/Button";
import { Slider } from "../../components/Slider";
import { formatDistance } from "../../lib/format";
import { usePrefersReducedMotion } from "../../lib/mediaQuery";
import { framePadding, NO_INSETS } from "../../lib/overlayInsets";
import { rangeBounds } from "../../lib/profile";
import { useThemeColour } from "../../lib/themeColour";
import { cn } from "../../lib/utils";
import { turnPath } from "./turns";

const ICONS: Record<PlanTurn["turn"], TablerIcon> = {
  straight: IconArrowUp,
  left: IconCornerUpLeft,
  slight_left: IconArrowBearLeft,
  sharp_left: IconArrowSharpTurnLeft,
  right: IconCornerUpRight,
  slight_right: IconArrowBearRight,
  sharp_right: IconArrowSharpTurnRight,
  keep_left: IconArrowBearLeft2,
  keep_right: IconArrowBearRight2,
  u_turn: IconArrowBackUp,
  roundabout: IconArrowRoundaboutRight,
};

export function TurnIcon({ turn, size }: { turn: PlanTurn["turn"]; size: number }) {
  const Icon = ICONS[turn];

  return (
    <Icon
      aria-hidden="true"
      size={size}
      stroke={2.2}
      // Tabler has no U-turn, and its "back up" lies on its side.
      className={turn === "u_turn" ? "-rotate-90" : undefined}
    />
  );
}

const along = (metres: number) => (metres < 1 ? "Start" : formatDistance(metres));

/** Every turn in riding order; pressing one shows it on the map. */
export function TurnList({
  turns,
  selected,
  stale = false,
  onSelect,
}: {
  turns: readonly PlanTurn[];
  selected: number | null;
  /** Whether they belong to an older route than the plan's, which leaves none to show. */
  stale?: boolean;
  onSelect: (index: number, row: HTMLButtonElement) => void;
}) {
  const current = useRef<HTMLButtonElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the row to scroll to is the newly selected one.
  useEffect(() => {
    current.current?.scrollIntoView?.({ block: "nearest" });
  }, [selected]);

  return (
    <ol
      aria-label="Turns"
      className={cn("flex flex-col pb-2 transition-opacity", stale && "opacity-40 delay-200")}
    >
      {turns.map((turn, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: a turn is its place in the ride.
        <li key={index} className="[content-visibility:auto] [contain-intrinsic-height:2.75rem]">
          <button
            ref={index === selected ? current : undefined}
            type="button"
            aria-pressed={index === selected}
            // Not `disabled`, which would drop the focus of the press before.
            aria-disabled={stale}
            onClick={stale ? undefined : (event) => onSelect(index, event.currentTarget)}
            className={cn(
              "flex min-h-11 w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left text-sm",
              index === selected
                ? "bg-[color-mix(in_oklab,var(--accent)_14%,transparent)]"
                : "hover:bg-[color-mix(in_oklab,var(--ink-2)_7%,transparent)]",
            )}
          >
            <span className={index === selected ? "text-[var(--accent)]" : "text-[var(--ink-2)]"}>
              <TurnIcon turn={turn.turn} size={20} />
            </span>
            <span className="min-w-0 flex-1 break-words">{turn.text}</span>
            <span className="shrink-0 text-[var(--ink-2)] text-xs tabular-nums">
              {along(turn.distanceMetres)}
            </span>
          </button>
        </li>
      ))}
    </ol>
  );
}

/** One turn at a time over the map, with the ride's length to scrub along. */
export function TurnCard({
  turns,
  index,
  onSelect,
  onClose,
  ref,
}: {
  turns: readonly PlanTurn[];
  index: number;
  onSelect: (index: number) => void;
  onClose: () => void;
  ref?: Ref<HTMLElement>;
}) {
  const turn = turns[index];
  if (!turn) {
    return null;
  }
  const next = turns[index + 1];

  return (
    <section
      ref={ref}
      tabIndex={-1}
      aria-label="Turn preview"
      className="flex outline-none flex-col gap-2 rounded-2xl bg-[var(--panel)] p-3 shadow-[var(--shadow)] ring-1 ring-[var(--rule)] ring-inset sideways:gap-1 sideways:p-2"
    >
      <div className="flex items-center gap-3">
        <span className="grid size-14 shrink-0 place-items-center rounded-xl bg-[var(--accent)] text-white">
          <TurnIcon turn={turn.turn} size={34} />
        </span>
        <div className="min-w-0 flex-1" aria-live="polite">
          <p className="font-semibold text-base leading-tight sideways:line-clamp-2">{turn.text}</p>
          <p className="mt-0.5 text-[var(--ink-2)] text-xs tabular-nums">
            {along(turn.distanceMetres)}
            {next
              ? ` · next in ${formatDistance(next.distanceMetres - turn.distanceMetres)}`
              : " · last turn"}
          </p>
        </div>
        <Button
          variant="ghost"
          icon={<IconX stroke={1.8} />}
          aria-label="Close the turn preview"
          className="self-start"
          onClick={onClose}
        />
      </div>
      {turns.length > 1 ? (
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            icon={<IconChevronLeft stroke={2} />}
            aria-label="Previous turn"
            disabled={index === 0}
            onClick={() => onSelect(index - 1)}
          />
          <Slider
            aria-label="Turn"
            min={1}
            max={turns.length}
            value={index + 1}
            onValueChange={(value) =>
              onSelect((Array.isArray(value) ? (value[0] ?? 1) : value) - 1)
            }
          />
          <span className="shrink-0 text-[var(--ink-2)] text-xs tabular-nums">
            {index + 1} / {turns.length}
          </span>
          <Button
            variant="outline"
            icon={<IconChevronRight stroke={2} />}
            aria-label="Next turn"
            disabled={index === turns.length - 1}
            onClick={() => onSelect(index + 1)}
          />
        </div>
      ) : null}
    </section>
  );
}

const TURN_ZOOM = 16.5;

/**
 * Brings a shown turn into view with the map turned so the rider comes from below, as on a head
 * unit, and frames the whole plan, north up, each time `left` counts a turn left again.
 */
export function TurnCamera({
  line,
  turn,
  left,
  offset,
}: {
  line: Position[];
  turn: PlanTurn | undefined;
  left: number;
  offset: [number, number];
}) {
  const { current: map } = useMap();
  const duration = usePrefersReducedMotion() ? 0 : 500;
  useEffect(() => {
    if (map && turn) {
      map.easeTo({
        center: [turn.longitude, turn.latitude],
        zoom: TURN_ZOOM,
        bearing: turnPath(line, turn.distanceMetres)?.arriving ?? 0,
        offset,
        duration,
      });
    }
  }, [map, turn, line, offset, duration]);

  // A new basemap mounts this again, which leaves no turn.
  const framed = useRef(left);
  useEffect(() => {
    if (!map || framed.current === left) {
      return;
    }
    framed.current = left;
    const bounds = rangeBounds(line, { startIndex: 0, endIndex: line.length - 1 });
    if (bounds) {
      const { clientWidth, clientHeight } = map.getContainer();
      // The strip under the map may have come back with this very render.
      map.resize();
      map.fitBounds([bounds[0], bounds[1], bounds[2], bounds[3]], {
        bearing: 0,
        padding: framePadding(56, NO_INSETS, clientWidth, clientHeight),
        duration,
        linear: true,
      });
    }
  }, [map, line, left, duration]);

  return null;
}

/** Every turn as a dot, and the shown one as the way it is ridden. */
export function TurnsOnMap({
  line,
  turns,
  shown,
}: {
  line: Position[];
  turns: readonly PlanTurn[];
  shown: PlanTurn | undefined;
}) {
  const accent = useThemeColour("--accent", "#2f6fdb");
  const panel = useThemeColour("--panel", "#ffffff");
  const ink = useThemeColour("--ink", "#1c2126");
  const path = useMemo(() => (shown ? turnPath(line, shown.distanceMetres) : null), [line, shown]);
  const dots = useMemo(
    () => ({
      type: "Feature" as const,
      properties: {},
      geometry: {
        type: "MultiPoint" as const,
        coordinates: turns.map(({ longitude, latitude }) => [longitude, latitude]),
      },
    }),
    [turns],
  );
  const end = path?.line.at(-1);

  return (
    <>
      <Source id="plan-turns" type="geojson" data={dots}>
        <Layer
          id="plan-turns-dot"
          type="circle"
          paint={{
            "circle-radius": ["interpolate", ["linear"], ["zoom"], 10, 2.5, 15, 5],
            "circle-color": panel,
            "circle-stroke-color": ink,
            "circle-stroke-width": 1.5,
          }}
        />
      </Source>
      {path && end ? (
        <>
          <Source
            id="plan-turn-path"
            type="geojson"
            data={{
              type: "Feature",
              properties: {},
              geometry: { type: "LineString", coordinates: path.line },
            }}
          >
            <Layer
              id="plan-turn-path-casing"
              type="line"
              layout={{ "line-cap": "round", "line-join": "round" }}
              paint={{ "line-color": panel, "line-width": 13 }}
            />
            <Layer
              id="plan-turn-path-line"
              type="line"
              layout={{ "line-cap": "round", "line-join": "round" }}
              paint={{ "line-color": accent, "line-width": 8 }}
            />
          </Source>
          <Marker
            longitude={end[0]}
            latitude={end[1]}
            rotation={path.leaving}
            rotationAlignment="map"
            className="pointer-events-none"
          >
            <IconNavigationFilled
              aria-hidden="true"
              size={28}
              className="text-[var(--accent)] [paint-order:stroke] [stroke-width:2] [stroke:var(--panel)]"
            />
          </Marker>
        </>
      ) : null}
    </>
  );
}
