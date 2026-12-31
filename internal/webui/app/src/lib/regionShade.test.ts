import { describe, expect, it } from "vitest";
import { regionShade } from "./regionShade";

describe("regionShade", () => {
  it("shades Fiord darker, under a light line, and every other style alike", () => {
    const usual = regionShade("https://tiles.openfreemap.org/styles/bright");
    const fiord = regionShade("https://tiles.openfreemap.org/styles/fiord");

    expect(regionShade("https://tiles.openfreemap.org/styles/dark")).toEqual(usual);
    expect(usual.line).toBeNull();
    expect(fiord.line).not.toBeNull();
    expect(usual.chosen).toBeNull();
    expect(fiord.chosen).not.toBeNull();
    expect(fiord.fill).not.toBe(usual.fill);
  });
});
