import { describe, expect, it } from "vitest";
import { parseCubeLUT } from "./cubeLutParser";

describe("parseCubeLUT", () => {
  it("parses a valid 2x2x2 3D LUT with title and domain range into RGBA8 data", () => {
    const cube = [
      "# Sample 3D LUT",
      'TITLE "Teal & Orange"',
      "DOMAIN_MIN 0.05 0.05 0.05",
      "DOMAIN_MAX 0.95 0.95 0.95",
      "LUT_3D_SIZE 2",
      "0 0 0",
      "1 0 0",
      "0 1 0",
      "1 1 0",
      "0 0 1",
      "1 0 1",
      "0 1 1",
      "1 1 1",
    ].join("\n");

    const parsed = parseCubeLUT(cube);
    expect(parsed.title).toBe("Teal & Orange");
    expect(parsed.size).toBe(2);
    expect(parsed.domainMin).toEqual([0.05, 0.05, 0.05]);
    expect(parsed.domainMax).toEqual([0.95, 0.95, 0.95]);
    expect(parsed.data).toBeInstanceOf(Uint8Array);
    expect(parsed.data.length).toBe(2 * 2 * 2 * 4);
    expect(Array.from(parsed.data.slice(0, 8))).toEqual([0, 0, 0, 255, 255, 0, 0, 255]);
  });

  it("rejects 1D LUTs, out-of-range sizes, and mismatched entry counts", () => {
    expect(() => parseCubeLUT("LUT_1D_SIZE 4\n0 0 0")).toThrow(/1D/i);
    expect(() => parseCubeLUT("LUT_3D_SIZE 1\n0 0 0")).toThrow(/2\.\.65/);
    expect(() => parseCubeLUT("LUT_3D_SIZE 2\n0 0 0\n1 1 1")).toThrow(/Expected 8/);
  });
});
