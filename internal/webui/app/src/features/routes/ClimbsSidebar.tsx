/**
 * The route's climbs, beside the chart that draws them.
 *
 * They belong on the same axis as everything else the dock holds: a climb is a
 * stretch of the route, and the column that says where it starts is only
 * meaningful against a distance the chart is already showing. `ClimbMarkers`
 * brackets each one across the ground it covers a few pixels away, so the
 * shape and its figures are finally in the same place.
 *
 * Beside rather than under, which is the whole reason this shape works. Under
 * the chart the table competes with the profile for the dock's height and
 * pushes the forecast off the foot; beside it, it costs width the full-width
 * dock has and height it does not.
 *
 * Folded it keeps its count, a chip on the panel's own top line rather than a
 * column of its own — what a reader folding this away wants back is the
 * chart's width rather than the memory of where the control went.
 *
 * Climb data and nothing else. Everything the forecast knows about a col is
 * drawn along the band below — tile by tile, at every reading rather than only
 * at the seven a climb happens to fall on — and a weather figure repeated here
 * was the same reading in a worse place.
 */

import { IconStairs } from "@tabler/icons-react";
import type { Climb } from "../../lib/climbs";
import { formatAscent, formatClimbTime, formatDistance, formatGradient } from "../../lib/format";
import { useElementHeight } from "../../lib/useElementHeight";

/**
 * The row's columns: ordinal, length, average and steepest gradient, ascent, the
 * rider's best and last times, and where it starts. Fixed tracks, so a figure sits
 * under the one above it. The chart's own line needs the width first: a window under
 * 75rem drops the last time, and one under 60rem the steepest gradient as well.
 */
const ROW_COLUMNS =
  "grid justify-between gap-2 grid-cols-[0.75rem_3.25rem_2.25rem_3.25rem_3rem_3.25rem] min-[60rem]:grid-cols-[0.75rem_3.25rem_2.25rem_2.25rem_3.25rem_3rem_3.25rem] min-[75rem]:grid-cols-[0.75rem_3.25rem_2.5rem_2.5rem_3.25rem_3rem_3rem_3.5rem]";
const ROW_HEIGHT = 28;
/** The list's own `mt-1`, which `clientHeight` on the header above it does not include. */
const LIST_GAP = 4;

/**
 * How many whole rows fit below the header, snapped down rather than up — a
 * fractional row left over would be the very row this whole feature exists to
 * avoid showing cut in half.
 */
export function rowsToShow(
  fixedHeight: boolean,
  sectionHeight: number,
  headerHeight: number,
): number | null {
  return fixedHeight && sectionHeight > 0
    ? Math.max(1, Math.floor((sectionHeight - headerHeight - LIST_GAP) / ROW_HEIGHT))
    : null;
}

/**
 * The one way to open or fold the sidebar, wherever it sits: the same count,
 * the same look, whichever state it names.
 */
export function ClimbsToggle({
  climbs,
  open,
  onOpenChange,
}: {
  climbs: Climb[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const count = climbCount(climbs);
  if (count === null) {
    return null;
  }

  return (
    <button
      type="button"
      aria-expanded={open}
      aria-label={`${open ? "Hide" : "Show"} ${count}`}
      onClick={() => onOpenChange(!open)}
      className="flex items-center gap-1 rounded-[9px] bg-[var(--muted)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink-2)] hover:bg-[var(--rule)] hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--accent)] aria-expanded:bg-[var(--panel)] aria-expanded:text-[var(--ink)] aria-expanded:shadow-[var(--shadow)]"
    >
      <IconStairs size={13} stroke={2} aria-hidden="true" />
      {count}
    </button>
  );
}

function climbCount(climbs: Climb[]): string | null {
  return climbs.length === 0
    ? null
    : `${climbs.length} ${climbs.length === 1 ? "climb" : "climbs"}`;
}

export function ClimbsSidebar({
  climbs,
  onSelect,
  fixedHeight = false,
}: {
  climbs: Climb[];
  /** Opens the shared map/chart window on one climb, as the brackets do. */
  onSelect: (climb: Climb) => void;
  /**
   * Snaps the list to a whole number of rows rather than letting a partial
   * one show at the foot — for a caller (the rail dock) that stretches this
   * to a fixed height rather than letting it size to its own content.
   */
  fixedHeight?: boolean;
}) {
  const { ref: sectionRef, height: sectionHeight } = useElementHeight<HTMLElement>();
  const { ref: headerRef, height: headerHeight } = useElementHeight<HTMLDivElement>();
  // A route with no climbs has no sidebar: an empty column beside the chart
  // spends width saying that a flat route is flat.
  if (climbs.length === 0) {
    return null;
  }
  const rows = rowsToShow(fixedHeight, sectionHeight, headerHeight);

  return (
    <section
      ref={sectionRef}
      className="w-80 min-[60rem]:w-[24rem] min-[75rem]:w-[28rem] shrink-0 self-stretch border-l border-[var(--rule)] pl-3"
    >
      <div ref={headerRef}>
        {/*
         * Outside the scroller, so the names stay put while the climbs move
         * under them — a header that scrolls away is a header that is absent
         * exactly when a reader has lost track of which column is which.
         */}
        <div
          className={`${ROW_COLUMNS} mt-1 px-1.5 text-[10px] leading-none text-[var(--ink-2)]`}
          aria-hidden="true"
        >
          <span />
          <span className="text-right">Length</span>
          <span className="text-right">Avg</span>
          <span className="hidden text-right min-[60rem]:block">Max</span>
          <span className="text-right">Ascent</span>
          <span className="text-right">Best</span>
          <span className="hidden text-right min-[75rem]:block">Last</span>
          <span className="text-right">Starts</span>
        </div>
      </div>
      {/*
       * `snap-mandatory` rather than `proximity`: this list is short and its
       * rows are uniform, so there is never a reading where landing between two
       * of them is what the reader meant. Fixed height snaps to whole rows so
       * the fixed-height rail panel never shows a row cut in half; otherwise it
       * scrolls against whatever height the chart beside it came to.
       */}
      <ol
        className="mt-1 max-h-full snap-y snap-mandatory overflow-y-auto"
        style={rows === null ? undefined : { height: rows * ROW_HEIGHT }}
      >
        {climbs.map((climb, index) => (
          <li key={climb.startMetres} className="snap-start" style={{ height: ROW_HEIGHT }}>
            <button
              type="button"
              onClick={() => onSelect(climb)}
              className={`${ROW_COLUMNS} size-full items-center rounded-lg px-1.5 text-left hover:bg-[var(--base)] focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--accent)]`}
            >
              <span className="text-right text-xs font-semibold tabular-nums">
                {/* The ordinal the chart's own bracket carries. */}
                {index + 1}
              </span>
              <span className="text-right text-xs tabular-nums">
                {formatDistance(climb.distanceMetres)}
              </span>
              <span className="text-right text-xs tabular-nums">
                {formatGradient(climb.averageGradePercent)}
              </span>
              <span className="hidden text-right text-xs text-[var(--ink-2)] tabular-nums min-[60rem]:block">
                {formatGradient(climb.maxGradePercent)}
              </span>
              <span className="text-right text-xs text-[var(--ink-2)] tabular-nums">
                {formatAscent(climb.ascentMetres)}
              </span>
              {/*
               * The rider's own quickest and most recent time over this climb.
               * Empty for a climb they have not ridden, which is most of them
               * for most riders: an em dash would be a figure-shaped thing
               * where there is no figure.
               */}
              <span className="text-right text-[11px] text-[var(--ink-2)] tabular-nums">
                {climbTimes(climb)?.best}
              </span>
              <span className="hidden text-right text-[11px] text-[var(--ink-2)] tabular-nums min-[75rem]:block">
                {climbTimes(climb)?.last}
              </span>
              <span className="truncate text-right text-[11px] text-[var(--ink-2)] tabular-nums">
                {/* No "from": the column is called Starts. */}
                {formatDistance(climb.startMetres)}
              </span>
            </button>
          </li>
        ))}
      </ol>
    </section>
  );
}

/**
 * The rider's quickest time over a climb and their most recent, or nothing at
 * all for a climb they have not ridden — which is most of them for most
 * riders. An em dash would be a figure-shaped thing where there is no figure.
 *
 * The attempts arrive quickest first, so the best is the head; the last is
 * whichever was ridden most recently, which that order says nothing about.
 */
function climbTimes(climb: Climb): { best: string; last: string } | null {
  const best = climb.attempts[0];
  if (best === undefined) {
    return null;
  }
  const last = climb.attempts.reduce((latest, one) =>
    Date.parse(one.riddenAt) > Date.parse(latest.riddenAt) ? one : latest,
  );

  return { best: formatClimbTime(best.seconds), last: formatClimbTime(last.seconds) };
}

/** The climbs on a phone, where they have a stop of their own: two lines a climb. */
export function ClimbsList({
  climbs,
  onSelect,
}: {
  climbs: Climb[];
  onSelect: (climb: Climb) => void;
}) {
  return (
    <ol className="divide-y divide-[var(--rule)]">
      {climbs.map((climb, index) => {
        const times = climbTimes(climb);
        return (
          <li key={climb.startMetres}>
            <button
              type="button"
              onClick={() => onSelect(climb)}
              className="flex w-full items-center gap-3 py-2.5 text-left tabular-nums"
            >
              <span className="grid size-7 shrink-0 place-items-center rounded-full bg-[var(--muted)] font-semibold text-sm">
                {index + 1}
              </span>
              <span className="grid min-w-0 flex-1 gap-0.5">
                <span className="flex justify-between gap-2 text-sm">
                  <span className="font-medium">
                    {formatDistance(climb.distanceMetres)} at{" "}
                    {formatGradient(climb.averageGradePercent)}
                  </span>
                  <span className="font-medium">{formatAscent(climb.ascentMetres)}</span>
                </span>
                <span className="flex justify-between gap-2 text-[var(--ink-2)] text-xs">
                  <span>
                    from {formatDistance(climb.startMetres)} · max{" "}
                    {formatGradient(climb.maxGradePercent)}
                  </span>
                  {times ? (
                    <span>
                      best {times.best} · last {times.last}
                    </span>
                  ) : null}
                </span>
              </span>
            </button>
          </li>
        );
      })}
    </ol>
  );
}
