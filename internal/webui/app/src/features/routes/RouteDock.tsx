/**
 * The route, drawn against distance, along the foot of the map: a profile
 * stop and a forecast stop on one rail, folding to a pill when put away.
 */

import { Tabs } from "@base-ui/react/tabs";
import {
  IconArrowDownRight,
  IconArrowUpRight,
  IconBike,
  IconCloud,
  IconInfoCircle,
  IconLayoutBottombarCollapse,
  IconMountain,
} from "@tabler/icons-react";
import type { ReactNode } from "react";
import { useState } from "react";
import type { Position } from "../../api/types";
import { SegmentedTrack } from "../../components/Segmented";
import { StartTimePicker } from "../../components/StartTimePicker";
import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
import type { Climb } from "../../lib/climbs";
import { forecastResolution } from "../../lib/forecastResolution";
import { type ForecastSample, forecastLeadHours } from "../../lib/forecastSamples";
import {
  formatAscent,
  formatClock,
  formatCount,
  formatDistance,
  formatElevation,
} from "../../lib/format";
import type { Highlight } from "../../lib/highlight";
import type { MeasureKey } from "../../lib/measures";
import { useNarrowViewport } from "../../lib/mediaQuery";
import { groundSegments, steepnessEntries } from "../../lib/mix";
import { PADDING } from "../../lib/plotAxis";
import type { DistanceWindow, Profile } from "../../lib/profile";
import { gradientSharesBySign } from "../../lib/profile";
import type { RiddenRide } from "../../lib/rideHistory";
import type { SurfaceSummary } from "../../lib/surface";
import { ClimbMarkers } from "./ClimbMarkers";
import { ClimbsList, ClimbsSidebar, ClimbsToggle } from "./ClimbsSidebar";
import { ConditionsChoices, ConditionsKey } from "./ConditionsPicker";
import { ElevationProfile, profileReadout } from "./ElevationProfile";
import { ForecastStrip } from "./ForecastStrip";
import { GroundRibbon } from "./GroundRibbon";
import { LoopWindHint } from "./LoopWindHint";
import { RouteHistory } from "./RouteHistory";

const GUTTER = { paddingLeft: PADDING.left, paddingRight: PADDING.right };

/**
 * The frame every stop shares: one line of figures across the top, a control
 * at its end where the stop has one, and the body beneath. The line is data
 * rather than a heading — a reader on the profile stop already knows it is the
 * profile; what they do not know is how high it goes.
 */
function Panel({
  line,
  lineLabel,
  control,
  info,
  gutter = true,
  children,
}: {
  line: string;
  /** Names the line for assistive tech and the e2e suite, where a plain readout is not enough. */
  lineLabel?: string;
  control?: ReactNode;
  /** What waits behind the ⓘ at the line's end: the figures a glance does not need. */
  info?: ReactNode;
  /** Whether the line sits over the chart's plotted area; off where there is no axis. */
  gutter?: boolean;
  children: ReactNode;
}) {
  const [lead, ...tail] = line.split(" · ");
  const rest = tail.length === 0 ? undefined : tail.join(" · ");
  // The wide dock has one height, so a second line of controls would lie under the chart.
  const narrow = useNarrowViewport();

  return (
    <div className="@container flex h-full flex-col gap-1.5">
      <div
        className={`flex min-h-7 items-center justify-between gap-x-3 gap-y-1 ${narrow ? "flex-wrap" : ""}`}
        style={gutter ? GUTTER : undefined}
      >
        <output
          aria-label={lineLabel}
          aria-live="polite"
          className={`text-xs text-[var(--ink-2)] tabular-nums ${narrow ? "" : "min-w-0 truncate"}`}
        >
          <span className="font-semibold text-[var(--ink)] text-base">{lead}</span>
          {rest === undefined ? null : ` · ${rest}`}
        </output>
        <div className="flex shrink-0 items-center gap-3">
          {control}
          {info === undefined ? null : (
            <Popover>
              <PopoverTrigger
                openOnHover
                delay={150}
                aria-label="More about this"
                className="grid size-7 place-items-center rounded-[9px] bg-[var(--muted)] text-[var(--ink-2)] hover:bg-[var(--rule)] hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--accent)] data-[popup-open]:bg-[var(--rule)] data-[popup-open]:text-[var(--ink)]"
              >
                <IconInfoCircle size={16} stroke={1.8} aria-hidden="true" />
              </PopoverTrigger>
              <PopoverContent align="end" className="w-auto p-3">
                {info}
              </PopoverContent>
            </Popover>
          )}
        </div>
      </div>
      {children}
    </div>
  );
}

/**
 * The steepness bands as a table, climbing and descending apart: how much of
 * the route goes up steeply is a different fact from how much comes down it.
 */
function SteepnessTable({
  coordinates,
  distanceMetres,
}: {
  coordinates: Position[];
  distanceMetres: number;
}) {
  const rows = steepnessEntries(gradientSharesBySign(coordinates), distanceMetres);
  const cell = "px-2 py-1 text-right text-xs tabular-nums";

  return (
    <table className="border-collapse">
      <thead>
        <tr className="border-b border-[var(--rule)] text-[10px] tracking-[0.06em] text-[var(--ink-2)] uppercase">
          <th scope="col" className="px-2 py-1 text-left font-semibold">
            Steepness
          </th>
          <th scope="col" className="px-2 py-1 text-right font-semibold">
            <span className="inline-flex items-center gap-0.5">
              Up <IconArrowUpRight size={11} stroke={2} aria-hidden="true" />
            </span>
          </th>
          <th scope="col" className="px-2 py-1 text-right font-semibold">
            <span className="inline-flex items-center gap-0.5">
              Down <IconArrowDownRight size={11} stroke={2} aria-hidden="true" />
            </span>
          </th>
        </tr>
      </thead>
      <tbody>
        {rows.map((row) => (
          <tr key={row.label}>
            <th
              scope="row"
              className="flex items-center gap-1.5 px-2 py-1 text-left text-xs font-normal"
            >
              <span
                aria-hidden="true"
                className="size-2.5 rounded-xs"
                style={{ backgroundColor: row.colour }}
              />
              {row.label}
            </th>
            <td className={cell}>
              {row.climbingMetres < 1 ? "–" : formatDistance(row.climbingMetres)}
            </td>
            <td className={`${cell} text-[var(--ink-2)]`}>
              {row.descendingMetres < 1 ? "–" : formatDistance(row.descendingMetres)}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export interface RouteDockProps {
  title: string;
  /** Already restricted to the stretch on show, when there is a zoom. */
  profile: Profile | null;
  /** The whole route's length, which the ribbon and the strip are laid along. */
  distanceMetres: number;
  /** The whole route's total climb, for the profile stop's resting line. */
  ascentMetres: number;
  surface: SurfaceSummary | null;
  climbs: Climb[];
  /** Opens the shared map/chart window on one climb, as the brackets do. */
  onSelectClimb: (climb: Climb) => void;
  /** The route's own geometry, which the strip's wind reading and the steepness table are measured against. */
  coordinates: Position[];
  samples: ForecastSample[];
  startAt: Date | null;
  onStartAtChange: (next: Date | null) => void;
  /** The ride's predicted moving time, which the departure's horizon depends on. */
  movingSeconds?: number | undefined;
  activeMetres: number | null;
  onActiveChange: (metres: number | null) => void;
  zoomWindow: DistanceWindow | null;
  onZoomChange: (window: DistanceWindow | null) => void;
  highlight: Highlight | null;
  onHighlightChange: (highlight: Highlight | null) => void;
  /** The forecast measure the map is washed in, and null for none. */
  measure: MeasureKey | null;
  onMeasureChange: (measure: MeasureKey | null) => void;
  /** The rider's own rides of this route, newest first. Empty hides the stop. */
  rides: RiddenRide[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

function ProfileStop({
  profile,
  title,
  distanceMetres,
  ascentMetres,
  surface,
  climbs,
  onSelectClimb,
  coordinates,
  activeMetres,
  onActiveChange,
  zoomWindow,
  onZoomChange,
  highlight,
  onHighlightChange,
  climbsOpen,
  onClimbsOpenChange,
}: Pick<
  RouteDockProps,
  | "profile"
  | "title"
  | "distanceMetres"
  | "ascentMetres"
  | "surface"
  | "climbs"
  | "onSelectClimb"
  | "coordinates"
  | "activeMetres"
  | "onActiveChange"
  | "zoomWindow"
  | "onZoomChange"
  | "highlight"
  | "onHighlightChange"
> & { climbsOpen: boolean; onClimbsOpenChange: (open: boolean) => void }) {
  const narrow = useNarrowViewport();
  const shown = zoomWindow ?? { startMetres: 0, endMetres: distanceMetres };
  const line = (() => {
    if (activeMetres !== null && profile) {
      return profileReadout({ profile, surface, activeMetres });
    }
    if (zoomWindow) {
      return `${formatDistance(zoomWindow.startMetres)}–${formatDistance(zoomWindow.endMetres)} shown · Escape returns`;
    }
    if (!profile) {
      return "";
    }
    const range = ` · ${formatElevation(profile.minElevationMetres)}–${formatElevation(profile.maxElevationMetres)}`;
    return `${formatDistance(distanceMetres)} · ${formatAscent(ascentMetres)} up${range}`;
  })();

  return (
    <div className={narrow ? "grid gap-3" : "flex h-full items-stretch gap-3"}>
      <div className="min-w-0 flex-1">
        <Panel
          line={line}
          lineLabel="Elevation summary"
          gutter={false}
          control={
            <div className="flex items-center gap-2">
              {zoomWindow && onZoomChange ? (
                <button
                  type="button"
                  aria-keyshortcuts="Escape"
                  onClick={() => onZoomChange(null)}
                  className="rounded-[9px] bg-[var(--muted)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink-2)] hover:bg-[var(--rule)] hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--accent)]"
                >
                  Whole route
                </button>
              ) : null}
              {narrow ? null : (
                <ClimbsToggle climbs={climbs} open={climbsOpen} onOpenChange={onClimbsOpenChange} />
              )}
            </div>
          }
          info={<SteepnessTable coordinates={coordinates} distanceMetres={distanceMetres} />}
        >
          {/*
           * `min-w-0`: a grid item's default min-width is its content's, and the
           * chart's own explicit pixel width would hold this open above the
           * climbs sidebar rather than shrinking back when it reopens.
           */}
          <div className="relative min-w-0">
            <ElevationProfile
              profile={profile}
              title={title}
              surface={surface}
              activeMetres={activeMetres}
              onActiveChange={onActiveChange}
              zoomWindow={zoomWindow}
              onZoomChange={onZoomChange}
              highlight={highlight}
              caption={false}
              zoomBack={false}
            />
            <ClimbMarkers
              climbs={climbs}
              startMetres={shown.startMetres}
              endMetres={shown.endMetres}
              onSelect={onActiveChange}
            />
          </div>
          <div style={GUTTER}>
            <GroundRibbon
              segments={groundSegments(surface, shown)}
              surface={surface}
              window={shown}
              thin
              unmarked={["asphalt"]}
              labelled
              highlight={highlight}
              onHighlightChange={onHighlightChange}
            />
          </div>
        </Panel>
      </div>
      {climbsOpen && !narrow ? (
        <ClimbsSidebar climbs={climbs} onSelect={onSelectClimb} fixedHeight />
      ) : null}
    </div>
  );
}

function ForecastStop({
  distanceMetres,
  coordinates,
  samples,
  startAt,
  onStartAtChange,
  movingSeconds,
  zoomWindow,
  measure,
  onMeasureChange,
}: Pick<
  RouteDockProps,
  | "distanceMetres"
  | "coordinates"
  | "samples"
  | "startAt"
  | "onStartAtChange"
  | "movingSeconds"
  | "zoomWindow"
  | "measure"
  | "onMeasureChange"
>) {
  const shown = zoomWindow ?? { startMetres: 0, endMetres: distanceMetres };
  const back = samples[samples.length - 1]?.arrivalAt;
  const narrow = useNarrowViewport();

  return (
    <Panel
      gutter={false}
      line={`Forecast${back === undefined ? "" : ` · back ${formatClock(back)}`}`}
      control={<LoopWindHint samples={samples} coordinates={coordinates} />}
      info={
        samples.length === 0 ? undefined : (
          <p className="max-w-64 text-xs text-[var(--ink-2)]">
            {forecastResolution(forecastLeadHours(samples)).sentence}
          </p>
        )
      }
    >
      <div className={narrow ? "h-24" : "min-h-0 flex-1"}>
        <ForecastStrip
          samples={samples}
          coordinates={coordinates}
          startMetres={shown.startMetres}
          endMetres={shown.endMetres}
          inset={false}
          caption={false}
          fill
        />
      </div>
      <ConditionsKey measure={measure} samples={samples} />
      {/* Pinned to the panel's own foot rather than following the key up
          against the strip, so the departure and the wash choice stay put
          however tall the key beside them gets. */}
      <div
        className={narrow ? "grid gap-3" : "mt-auto flex flex-wrap items-end justify-between gap-3"}
      >
        <StartTimePicker
          value={startAt}
          onChange={onStartAtChange}
          movingSeconds={movingSeconds}
          inline
        />
        <ConditionsChoices
          measure={measure}
          onMeasureChange={onMeasureChange}
          samples={samples}
          movingSeconds={movingSeconds}
        />
      </div>
    </Panel>
  );
}

/* A segment of the rail: quiet until it is the stop being read. */
const RAIL_TAB =
  "relative z-10 flex w-14 flex-col items-center gap-0.5 rounded-[9px] px-1 py-1.5 text-[10px] leading-none text-[var(--ink-2)] transition-colors duration-200 hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--accent)] data-[active]:font-semibold data-[active]:text-[var(--ink)]";

/* The hide control stands alone under the pill, so it keeps a plain hover instead. */
const RAIL_HIDE =
  "flex w-14 flex-col items-center gap-0.5 rounded-md px-1 py-1.5 text-[10px] leading-none text-[var(--ink-2)] hover:bg-[var(--base)] hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--accent)]";

/** A stop on the rail, open or folded — matches the `Tabs.Tab` values below. */
type Stop = "profile" | "climbs" | "forecast" | "rides";

/* A stop on a phone, where the tabs run across the top at full width. */
const PHONE_TAB =
  "relative z-10 flex h-9 flex-1 items-center justify-center gap-1.5 rounded-[9px] text-[var(--ink-2)] text-sm data-[active]:font-semibold data-[active]:text-[var(--ink)]";

/** What this route has been ridden, newest first. Reached only for a route with
 * rides: the rail leaves the stop out entirely for one nobody has ridden. */
function RidesStop({ rides }: Pick<RouteDockProps, "rides">) {
  return (
    <Panel gutter={false} line={`Ridden ${formatCount(rides.length, "time")}`}>
      <RouteHistory rides={rides} />
    </Panel>
  );
}

const FOLDED_CONTROL =
  "flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs text-[var(--ink-2)] hover:bg-[var(--base)] hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--accent)]";

export function RouteDock({
  title,
  profile,
  distanceMetres,
  ascentMetres,
  surface,
  climbs,
  onSelectClimb,
  coordinates,
  samples,
  startAt,
  onStartAtChange,
  movingSeconds,
  activeMetres,
  onActiveChange,
  zoomWindow,
  onZoomChange,
  highlight,
  onHighlightChange,
  measure,
  onMeasureChange,
  rides,
  open,
  onOpenChange,
}: RouteDockProps) {
  const back = samples[samples.length - 1]?.arrivalAt;
  const narrow = useNarrowViewport();
  const [climbsOpen, setClimbsOpen] = useState(true);
  // The stop shown while open, and the one Show reopens on — kept across folds.
  const [stop, setStop] = useState<Stop>("profile");
  // A rail that lost the rides stop under it — the next route was ridden by
  // nobody — falls back rather than showing a panel with no tab.
  // Climbs are a stop only on a phone; on a wide screen they stand beside the chart.
  const gone =
    (stop === "rides" && rides.length === 0) ||
    (stop === "climbs" && (!narrow || climbs.length === 0));
  const shownStop = gone ? "profile" : stop;

  // In a phone's drawer there is no map to give the room back to, so it never folds.
  if (!open && !narrow) {
    const stops: Array<{
      label: string;
      name: string;
      icon: ReactNode;
      stop: Stop;
      count: string | null;
    }> = [
      {
        label: "Profile",
        name: "Show the profile",
        icon: <IconMountain size={15} stroke={2} aria-hidden="true" />,
        stop: "profile",
        count: climbs.length === 0 ? null : String(climbs.length),
      },
      {
        label: "Forecast",
        name: "Show the forecast",
        icon: <IconCloud size={15} stroke={2} aria-hidden="true" />,
        stop: "forecast",
        count: back === undefined ? null : formatClock(back),
      },
      ...(rides.length === 0
        ? []
        : [
            {
              label: "Rides",
              name: "Show the ride history",
              icon: <IconBike size={15} stroke={2} aria-hidden="true" />,
              stop: "rides" as const,
              count: String(rides.length),
            },
          ]),
    ];

    return (
      <div
        role="group"
        aria-label="Route detail, folded"
        className="flex w-fit items-center gap-0.5 rounded-xl bg-[var(--panel)] p-1.5 shadow-[var(--shadow)]"
      >
        {stops.map((entry) => (
          <button
            key={entry.stop}
            type="button"
            aria-label={entry.count === null ? entry.name : `${entry.name}, ${entry.count}`}
            onClick={() => {
              setStop(entry.stop);
              onOpenChange(true);
            }}
            className={FOLDED_CONTROL}
          >
            {entry.icon}
            {entry.label}
            {entry.count === null ? null : (
              <span className="rounded-[9px] bg-[var(--rule)] px-1.5 py-px text-[10px] text-[var(--ink)] tabular-nums">
                {entry.count}
              </span>
            )}
          </button>
        ))}
      </div>
    );
  }

  const profileStop = (
    <ProfileStop
      profile={profile}
      title={title}
      distanceMetres={distanceMetres}
      ascentMetres={ascentMetres}
      surface={surface}
      climbs={climbs}
      onSelectClimb={onSelectClimb}
      coordinates={coordinates}
      activeMetres={activeMetres}
      onActiveChange={onActiveChange}
      zoomWindow={zoomWindow}
      onZoomChange={onZoomChange}
      highlight={highlight}
      onHighlightChange={onHighlightChange}
      climbsOpen={climbsOpen}
      onClimbsOpenChange={setClimbsOpen}
    />
  );
  if (narrow) {
    const tabs = [
      { key: "profile", label: "Profile" },
      ...(climbs.length === 0 ? [] : [{ key: "climbs", label: "Climbs" }]),
      { key: "forecast", label: "Forecast" },
      ...(rides.length === 0 ? [] : [{ key: "rides", label: "Rides" }]),
    ];

    return (
      <section
        aria-label="Route detail"
        className="mt-3 rounded-xl bg-[var(--panel)] p-3 shadow-[var(--shadow)]"
      >
        <Tabs.Root value={shownStop} onValueChange={(value) => setStop(value as Stop)}>
          <SegmentedTrack active={shownStop} className="mb-3 flex w-full">
            <Tabs.List className="contents">
              {tabs.map((tab) => (
                <Tabs.Tab
                  key={tab.key}
                  value={tab.key}
                  data-segment={tab.key}
                  className={PHONE_TAB}
                >
                  {tab.label}
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </SegmentedTrack>
          <Tabs.Panel value="profile">{profileStop}</Tabs.Panel>
          {climbs.length === 0 ? null : (
            <Tabs.Panel value="climbs">
              <ClimbsList
                climbs={climbs}
                onSelect={(climb) => {
                  onSelectClimb(climb);
                  setStop("profile");
                }}
              />
            </Tabs.Panel>
          )}
          <Tabs.Panel value="forecast">
            <ForecastStop
              distanceMetres={distanceMetres}
              coordinates={coordinates}
              samples={samples}
              startAt={startAt}
              onStartAtChange={onStartAtChange}
              movingSeconds={movingSeconds}
              zoomWindow={zoomWindow}
              measure={measure}
              onMeasureChange={onMeasureChange}
            />
          </Tabs.Panel>
          {rides.length === 0 ? null : (
            <Tabs.Panel value="rides">
              <RidesStop rides={rides} />
            </Tabs.Panel>
          )}
        </Tabs.Root>
      </section>
    );
  }

  return (
    <section
      aria-label="Route detail"
      className="relative w-full rounded-xl bg-[var(--panel)] p-4 shadow-[var(--shadow)]"
    >
      <Tabs.Root
        value={shownStop}
        onValueChange={(value) => setStop(value as Stop)}
        orientation="vertical"
        className="flex gap-3"
      >
        <div className="flex shrink-0 flex-col border-r border-[var(--rule)] pr-2">
          <SegmentedTrack active={shownStop} orientation="vertical">
            <Tabs.List className="contents">
              <Tabs.Tab value="profile" data-segment="profile" className={RAIL_TAB}>
                <IconMountain size={15} stroke={2} aria-hidden="true" />
                Profile
              </Tabs.Tab>
              <Tabs.Tab value="forecast" data-segment="forecast" className={RAIL_TAB}>
                <IconCloud size={15} stroke={2} aria-hidden="true" />
                Forecast
              </Tabs.Tab>
              {rides.length === 0 ? null : (
                <Tabs.Tab value="rides" data-segment="rides" className={RAIL_TAB}>
                  <IconBike size={15} stroke={2} aria-hidden="true" />
                  Rides
                </Tabs.Tab>
              )}
            </Tabs.List>
          </SegmentedTrack>
          <button
            type="button"
            aria-expanded
            aria-label="Hide the route detail"
            onClick={() => onOpenChange(false)}
            className={`${RAIL_HIDE} mt-auto`}
          >
            <IconLayoutBottombarCollapse size={15} stroke={2} aria-hidden="true" />
            Hide
          </button>
        </div>
        {/* One height for every stop, so switching never moves the map's foot. */}
        <div className="h-52 min-w-0 flex-1 [&>[role=tabpanel]]:h-full">
          <Tabs.Panel value="profile" className="min-w-0">
            {profileStop}
          </Tabs.Panel>
          <Tabs.Panel value="forecast" className="min-w-0">
            <ForecastStop
              distanceMetres={distanceMetres}
              coordinates={coordinates}
              samples={samples}
              startAt={startAt}
              onStartAtChange={onStartAtChange}
              movingSeconds={movingSeconds}
              zoomWindow={zoomWindow}
              measure={measure}
              onMeasureChange={onMeasureChange}
            />
          </Tabs.Panel>
          {rides.length === 0 ? null : (
            <Tabs.Panel value="rides" className="min-w-0">
              <RidesStop rides={rides} />
            </Tabs.Panel>
          )}
        </div>
      </Tabs.Root>
    </section>
  );
}
