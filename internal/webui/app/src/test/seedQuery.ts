import type { QueryClient, QueryKey } from "@tanstack/react-query";

/**
 * Seeds the cache with a bare payload. A generated key is typed for the whole
 * response envelope, while every query's `select` also accepts the payload.
 */
export function seedQuery(client: QueryClient, queryKey: QueryKey, payload: unknown): void {
  client.setQueryData(queryKey, payload);
}
