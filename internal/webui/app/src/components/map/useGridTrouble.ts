/**
 * What the map's furniture may know of the weather overlays' fetches, read off
 * the shared query cache so no overlay has to hand its state up.
 */

import { type Query, useQueryClient } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";

/** `useViewportGrid` keys every query `${something}-grid`. */
export function isGridQuery(queryKey: readonly unknown[]): boolean {
  const [key] = queryKey;

  return typeof key === "string" && key.endsWith("-grid");
}

/** Why an overlay has nothing to draw; `retrying` is a failure being asked about again. */
export type GridTrouble = "failed" | "retrying" | "offline";

function troubleOf({ state }: Query): GridTrouble | null {
  if (state.status === "error") {
    return "failed";
  }
  if (state.status !== "pending") {
    return null;
  }
  if (state.fetchStatus === "paused") {
    return "offline";
  }

  // A repeat clears the error itself, but not the count of them.
  return state.fetchStatus === "fetching" && state.errorUpdateCount > 0 ? "retrying" : null;
}

/** Queries an overlay is reading now; one switched off keeps its state in the cache but no reader. */
const READ_NOW = {
  type: "active",
  predicate: (query: Query) => isGridQuery(query.queryKey),
} as const;

/** The worst trouble any overlay switched on right now has, and how to ask again. */
export function useGridTrouble(): { trouble: GridTrouble | null; retry: () => void } {
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const subscribe = useCallback((changed: () => void) => cache.subscribe(changed), [cache]);
  const trouble = useSyncExternalStore(subscribe, () => {
    const troubles = cache.findAll(READ_NOW).map(troubleOf);

    return (
      (["failed", "retrying", "offline"] as const).find((one) => troubles.includes(one)) ?? null
    );
  });
  const retry = useCallback(
    () =>
      void client.refetchQueries({
        type: "active",
        predicate: (query) => isGridQuery(query.queryKey) && troubleOf(query) === "failed",
      }),
    [client],
  );

  return { trouble, retry };
}
