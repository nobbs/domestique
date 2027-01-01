import type { Activity } from "../api/types";

const PLATFORMS: Partial<Record<Activity["provider"], string>> = {
  zwift: "Zwift",
  mywhoosh: "MyWhoosh",
};

/** The indoor platform a ride was read from, or nothing for one a head unit recorded. */
export function indoorPlatform(ride: Pick<Activity, "provider">): string | undefined {
  return PLATFORMS[ride.provider];
}
