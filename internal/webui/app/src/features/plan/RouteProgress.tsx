/** Says when the planner's route is being recalculated, and what the answer changed once it is current. */

import { IconCheck } from "@tabler/icons-react";
import { useEffect, useState } from "react";
import type { PlanProfile, PlanRoutePreview } from "../../api/types";
import { Spinner } from "../../components/ui/spinner";
import { formatDistance } from "../../lib/format";

/** What a new route changed against the one it replaced. */
export interface RouteChange {
  /** No route stood before this one. */
  first: boolean;
  /** The new route runs exactly where the old one did. */
  same: boolean;
  metres: number;
  ascentMetres: number;
}

export type RouteProgressState = { phase: "updating" } | { phase: "updated"; change: RouteChange };

/** An answer faster than this shows no spinner, so a quick router does not flicker. */
export const PROGRESS_DELAY_MS = 500;
/** How long the finished state stays. */
export const PROGRESS_DONE_MS = 4_000;

export function routeChange(before: PlanRoutePreview | null, after: PlanRoutePreview): RouteChange {
  return {
    first: before === null,
    same:
      before !== null &&
      JSON.stringify(before.geometry.coordinates) === JSON.stringify(after.geometry.coordinates),
    metres: after.distanceMetres - (before?.distanceMetres ?? 0),
    ascentMetres: after.ascentMetres - (before?.ascentMetres ?? 0),
  };
}

/** What to show while the route is `outdated`, or for the `change` its answer then brought. */
export function useRouteProgress(
  outdated: boolean,
  change: RouteChange | null,
): RouteProgressState | null {
  const [shown, setShown] = useState<RouteProgressState | null>(null);

  useEffect(() => {
    if (outdated) {
      // The old message must not outlive its route, but the spinner still waits.
      setShown(null);
      const timer = window.setTimeout(() => setShown({ phase: "updating" }), PROGRESS_DELAY_MS);
      return () => window.clearTimeout(timer);
    }
    if (!change) {
      setShown(null);
      return;
    }
    setShown({ phase: "updated", change });
    const timer = window.setTimeout(() => setShown(null), PROGRESS_DONE_MS);
    return () => window.clearTimeout(timer);
  }, [outdated, change]);

  return shown;
}

const PROFILE_NAMES: Record<PlanProfile, string> = {
  trekking: "Trekking",
  fastbike: "Road",
  gravel: "Gravel",
};

/** Smaller differences are routing noise, not worth a figure. */
const MIN_METRES = 50;
const MIN_ASCENT_METRES = 5;

/** Whether a new route is longer, shorter, higher or lower enough to say so. */
export function changesFigures({ metres, ascentMetres }: RouteChange): boolean {
  return Math.abs(metres) >= MIN_METRES || Math.abs(ascentMetres) >= MIN_ASCENT_METRES;
}

/** The difference in words, or "" when a changed route is as long and as high as before. */
export function changeText({ first, same, metres, ascentMetres }: RouteChange): string {
  if (first) {
    return "";
  }
  if (same) {
    return "same as before";
  }
  return [
    Math.abs(metres) < MIN_METRES
      ? ""
      : `${formatDistance(Math.abs(metres))} ${metres > 0 ? "longer" : "shorter"}`,
    Math.abs(ascentMetres) < MIN_ASCENT_METRES
      ? ""
      : `${Math.round(Math.abs(ascentMetres))} m ${ascentMetres > 0 ? "more" : "less"} climb`,
  ]
    .filter(Boolean)
    .join(" · ");
}

/** The bar over the map, where the busy engine's bar takes over from it. */
export function RouteProgressBar({
  progress,
  profile,
}: {
  progress: RouteProgressState;
  profile: PlanProfile;
}) {
  const done = progress.phase === "updated";
  const detail = done ? changeText(progress.change) : "";

  return (
    <div className="-translate-x-1/2 pointer-events-none absolute top-16 left-1/2 z-30 flex w-max max-w-[calc(100%-1.5rem)] items-center gap-2 rounded-full bg-[var(--panel)] py-1.5 pr-4 pl-3 shadow-[var(--shadow)] max-md:top-auto max-md:bottom-20 sideways:top-auto sideways:bottom-[calc(0.75rem+env(safe-area-inset-bottom))]">
      <span aria-hidden="true" className="contents">
        {done ? (
          <IconCheck size={14} stroke={2.5} className="shrink-0 text-[var(--good)]" />
        ) : (
          <Spinner className="size-3.5 shrink-0 text-[var(--accent)]" />
        )}
      </span>
      <p role="status" className="py-1.5 text-xs tabular-nums">
        <span className="font-medium">
          {done
            ? `${PROFILE_NAMES[profile]} route updated`
            : `Calculating ${PROFILE_NAMES[profile].toLowerCase()} route…`}
        </span>
        {detail ? (
          <span className="text-[var(--ink-2)] max-md:block">
            <span className="max-md:hidden"> · </span>
            {detail}
          </span>
        ) : null}
      </p>
    </div>
  );
}
