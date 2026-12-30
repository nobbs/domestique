import { useQuery } from "@tanstack/react-query";
import { webUIConfigQuery } from "../api/queries";

/**
 * Whether recorded rides are in use, undefined until the service has said so,
 * so nothing about them flashes up on a service that has them switched off.
 */
export function useRides(): boolean | undefined {
  const { data, isPending } = useQuery(webUIConfigQuery());

  return isPending ? undefined : data?.rides !== false;
}

/** Where `/` leads: the rider's activities, or the route list where rides are switched off. */
export function useLanding(): string {
  return useRides() === false ? "/routes" : "/activities";
}
