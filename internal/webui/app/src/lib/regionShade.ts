/** How the enabled regions are set off from the ground of one map style. */
export interface RegionShade {
  fill: string;
  opacity: number;
  /** Null for the theme's own ink. */
  line: string | null;
  /** A chosen region on the settings map; null for the theme's own accent. */
  chosen: string | null;
}

const SHADE: RegionShade = { fill: "#5b6470", opacity: 0.32, line: null, chosen: null };

/** Fiord's ground is a middling blue-grey in either theme, which the usual shade and a dark line vanish on. */
const FIORD_SHADE: RegionShade = {
  fill: "#0c101a",
  opacity: 0.5,
  line: "#eef1f7",
  chosen: "#6eadff",
};

export function regionShade(styleUrl: string): RegionShade {
  return /\/fiord\b/i.test(styleUrl) ? FIORD_SHADE : SHADE;
}
