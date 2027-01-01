/**
 * What the map's furniture may know of the weather overlays' fetches, read off
 * the shared query cache so no overlay has to hand its state up.
 */

import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";

/** `useViewportGrid` keys every query `${something}-grid`. */
export function isGridQuery(queryKey: readonly unknown[]): boolean {
  const [key] = queryKey;

  return typeof key === "string" && key.endsWith("-grid");
}

/** Queries an overlay is reading now; one switched off keeps its failure in the cache but no reader. */
const FAILED = {
  type: "active",
  predicate: (query: { queryKey: readonly unknown[]; state: { status: string } }) =>
    isGridQuery(query.queryKey) && query.state.status === "error",
} as const;

/** Whether an overlay switched on right now failed to load, and how to ask again. */
export function useGridFailure(): { failed: boolean; retry: () => void } {
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const subscribe = useCallback((changed: () => void) => cache.subscribe(changed), [cache]);
  const failed = useSyncExternalStore(subscribe, () => cache.findAll(FAILED).length > 0);
  const retry = useCallback(() => void client.refetchQueries(FAILED), [client]);

  return { failed, retry };
}
