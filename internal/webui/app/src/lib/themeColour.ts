import { useMemo } from "react";

/** MapLibre paint properties take literal colours, not CSS custom properties. */
export function useThemeColour(property: string, fallback: string): string {
  return useMemo(() => {
    if (typeof document === "undefined") {
      return fallback;
    }
    const value = getComputedStyle(document.documentElement).getPropertyValue(property).trim();

    return value || fallback;
  }, [property, fallback]);
}
