import { describe, expect, it } from "vitest";
import type { Clip, KeyframeTrack } from "../../../contracts/generated";
import {
  convertZoomMoveToKeyframes,
  evaluateClipAnimatedState,
  evaluateKeyframeProperty,
  evaluateKeyframeTrack,
  findPrevNextKeyframeTime,
  getUniqueKeyframeTimes,
  MAX_KEYFRAMES_PER_PROPERTY,
  removeKeyframePoint,
  shiftKeyframesForTrim,
  shiftKeyframeTime,
  sliceKeyframesForSplit,
  upsertKeyframePoint,
} from "./keyframes";

function makeClip(overrides: Partial<Clip> = {}): Clip {
  return {
    id: "clip-1",
    track_id: "v1",
    kind: "video",
    name: "Sample",
    start_ms: 0,
    duration_ms: 4000,
    media_id: "m1",
    ...overrides,
  };
}

describe("keyframes math and operations", () => {
  it("evaluates all 5 easing curves and out-of-range clamping 1:1 with Go domain", () => {
    const mkTrack = (easing: KeyframeTrack["points"][number]["easing"]): KeyframeTrack => ({
      property: "scale",
      points: [
        { time_ms: 1000, value: 1.0, easing },
        { time_ms: 3000, value: 3.0, easing: "linear" },
      ],
    });

    // Outside bounds holds endpoint values
    expect(evaluateKeyframeTrack(mkTrack("linear"), 0, 99)).toBe(1.0);
    expect(evaluateKeyframeTrack(mkTrack("linear"), 4000, 99)).toBe(3.0);
    expect(evaluateKeyframeTrack({ property: "scale", points: [] }, 1500, 1.5)).toBe(1.5);

    // At t=1500 (u=0.25)
    expect(evaluateKeyframeTrack(mkTrack("linear"), 1500, 1)).toBeCloseTo(1.5, 6);
    expect(evaluateKeyframeTrack(mkTrack("ease_in"), 1500, 1)).toBeCloseTo(1 + 2 * 0.0625, 6);
    expect(evaluateKeyframeTrack(mkTrack("ease_out"), 1500, 1)).toBeCloseTo(
      1 + 2 * (1 - 0.75 * 0.75),
      6
    );
    expect(evaluateKeyframeTrack(mkTrack("ease_in_out"), 1500, 1)).toBeCloseTo(
      1 + 2 * (0.0625 * (3 - 0.5)),
      6
    );
    expect(evaluateKeyframeTrack(mkTrack("hold"), 1500, 1)).toBe(1.0);
    expect(evaluateKeyframeTrack(mkTrack("hold"), 2999, 1)).toBe(1.0);
    expect(evaluateKeyframeTrack(mkTrack("hold"), 3000, 1)).toBe(3.0);
  });

  it("evaluates property tracks and full animated clip state with zoom_move fallback", () => {
    const clip = makeClip({
      duration_ms: 2000,
      opacity: 0.8,
      gain_db: -3,
      transform: {
        scale: 1.0,
        pos_x: 0.1,
        pos_y: -0.2,
        rotation: 15,
        zoom_move: {
          enabled: true,
          start_scale: 1.0,
          end_scale: 2.0,
          start_x: 0,
          end_x: 0.4,
          start_y: 0,
          end_y: 0.2,
        },
      },
      keyframes: [
        {
          property: "scale",
          points: [
            { time_ms: 0, value: 3.0, easing: "linear" },
            { time_ms: 2000, value: 1.0, easing: "linear" },
          ],
        },
        {
          property: "opacity",
          points: [
            { time_ms: 0, value: 0.2, easing: "linear" },
            { time_ms: 2000, value: 1.0, easing: "linear" },
          ],
        },
      ],
    });

    const mid = evaluateClipAnimatedState(clip, 1000);
    // scale & opacity overridden by keyframes
    expect(mid.scale).toBeCloseTo(2.0, 5);
    expect(mid.opacity).toBeCloseTo(0.6, 5);
    // pos_x & pos_y keep zoom_move fallback because they have no keyframe tracks
    expect(mid.posX).toBeCloseTo(0.3, 5);
    expect(mid.posY).toBeCloseTo(-0.1, 5);
    expect(mid.rotation).toBe(15);
    expect(mid.gainDB).toBe(-3);
    expect(mid.hasTrack("scale")).toBe(true);
    expect(mid.hasTrack("pos_x")).toBe(false);

    const propRes = evaluateKeyframeProperty(clip.keyframes, "gain_db", 1000, -3);
    expect(propRes).toEqual({ value: -3, hasTrack: false });

    const textClip = makeClip({
      kind: "text",
      text_style: { text: "Hi", pos_x: 0.5, pos_y: 0.8 },
      keyframes: [
        {
          property: "pos_y",
          points: [
            { time_ms: 0, value: 0.2, easing: "linear" },
            { time_ms: 2000, value: 0.6, easing: "linear" },
          ],
        },
      ],
    });
    const textMid = evaluateClipAnimatedState(textClip, 1000);
    expect(textMid.textPosX).toBeCloseTo(0.5, 5);
    expect(textMid.textPosY).toBeCloseTo(0.4, 5);
  });

  it("upserts within 20ms tolerance, clamps bounds/duration, caps at 64 points, and removes cleanly", () => {
    let tracks: KeyframeTrack[] = [];
    tracks = upsertKeyframePoint(tracks, "opacity", 1000, 0.4, "ease_in", 3000);
    // Within 20ms tolerance updates existing point instead of inserting duplicate
    tracks = upsertKeyframePoint(tracks, "opacity", 1012, 0.9, undefined, 3000);
    expect(tracks).toHaveLength(1);
    expect(tracks[0].points).toEqual([{ time_ms: 1000, value: 0.9, easing: "ease_in" }]);

    // Out-of-bounds value and timestamp are clamped
    tracks = upsertKeyframePoint(tracks, "opacity", 5000, 2.5, "linear", 3000);
    expect(tracks[0].points[1]).toEqual({ time_ms: 3000, value: 1.0, easing: "linear" });

    // Remove within tolerance drops empty track
    tracks = removeKeyframePoint(tracks, "opacity", 1015, 20);
    expect(tracks[0].points).toHaveLength(1);
    tracks = removeKeyframePoint(tracks, "opacity", 3000, 20);
    expect(tracks).toEqual([]);

    // Enforces 64-point cap per property
    let capped: KeyframeTrack[] = [];
    for (let i = 0; i < MAX_KEYFRAMES_PER_PROPERTY + 5; i++) {
      capped = upsertKeyframePoint(capped, "pos_x", i * 50, 0.1, "linear", 10000);
    }
    expect(capped[0].points).toHaveLength(MAX_KEYFRAMES_PER_PROPERTY);
  });

  it("shifts keyframe timestamps across tracks, deduplicates collisions, and navigates prev/next", () => {
    const tracks: KeyframeTrack[] = [
      {
        property: "pos_x",
        points: [
          { time_ms: 0, value: 0, easing: "linear" },
          { time_ms: 1000, value: 0.5, easing: "ease_in" },
          { time_ms: 2000, value: 1.0, easing: "linear" },
        ],
      },
      {
        property: "opacity",
        points: [
          { time_ms: 1000, value: 0.2, easing: "hold" },
          { time_ms: 2500, value: 1.0, easing: "linear" },
        ],
      },
    ];

    expect(getUniqueKeyframeTimes(tracks)).toEqual([0, 1000, 2000, 2500]);
    expect(findPrevNextKeyframeTime(tracks, "pos_x", 1008)).toEqual({
      prev: 0,
      next: 2000,
      atCurrent: true,
    });
    expect(findPrevNextKeyframeTime(tracks, "pos_x", 1500)).toEqual({
      prev: 1000,
      next: 2000,
      atCurrent: false,
    });

    // Shifting 1000 -> 2000 collides with existing 2000 on pos_x; moved point wins
    const shifted = shiftKeyframeTime(tracks, 1000, 2000, 3000);
    expect(shifted.find((t) => t.property === "pos_x")?.points).toEqual([
      { time_ms: 0, value: 0, easing: "linear" },
      { time_ms: 2000, value: 0.5, easing: "ease_in" },
    ]);
    expect(shifted.find((t) => t.property === "opacity")?.points).toEqual([
      { time_ms: 2000, value: 0.2, easing: "hold" },
      { time_ms: 2500, value: 1.0, easing: "linear" },
    ]);
  });

  it("converts zoom_move to 2-point keyframes while preserving non-zoom tracks", () => {
    const clip = makeClip({
      duration_ms: 3000,
      transform: {
        scale: 1.2,
        pos_x: 0.1,
        pos_y: -0.1,
        zoom_move: {
          enabled: true,
          start_scale: 1.0,
          end_scale: 1.5,
          start_x: 0.0,
          end_x: 0.3,
          start_y: 0.1,
          end_y: -0.2,
        },
      },
      keyframes: [
        {
          property: "opacity",
          points: [{ time_ms: 0, value: 0.5, easing: "linear" }],
        },
        {
          property: "scale",
          points: [{ time_ms: 0, value: 2.0, easing: "linear" }],
        },
      ],
    });

    const converted = convertZoomMoveToKeyframes(clip);
    expect(converted.map((t) => t.property)).toEqual(["opacity", "pos_x", "pos_y", "scale"]);
    expect(converted.find((t) => t.property === "opacity")?.points).toEqual([
      { time_ms: 0, value: 0.5, easing: "linear" },
    ]);
    const scalePts = converted.find((t) => t.property === "scale")?.points;
    expect(scalePts?.[0].value).toBeCloseTo(1.2, 5);
    expect(scalePts?.[1].value).toBeCloseTo(1.8, 5);
    expect(scalePts?.[1].time_ms).toBe(3000);
  });

  it("slices keyframes for split and shifts keyframes for trim preserving straddling curve continuity", () => {
    const tracks: KeyframeTrack[] = [
      {
        property: "opacity",
        points: [
          { time_ms: 0, value: 0.0, easing: "ease_out" },
          { time_ms: 2000, value: 1.0, easing: "linear" },
        ],
      },
    ];
    const expectedAt1000 = evaluateKeyframeTrack(tracks[0], 1000, 1);

    const { left, right } = sliceKeyframesForSplit(tracks, 1000);
    expect(left[0].points).toEqual([
      { time_ms: 0, value: 0.0, easing: "ease_out" },
      { time_ms: 1000, value: expectedAt1000, easing: "ease_out" },
    ]);
    expect(right[0].points).toEqual([
      { time_ms: 0, value: expectedAt1000, easing: "ease_out" },
      { time_ms: 1000, value: 1.0, easing: "linear" },
    ]);

    // Trim window [500..1500] on original [0..2000] -> headDeltaMs=500, newDurMs=1000
    const expectedAt500 = evaluateKeyframeTrack(tracks[0], 500, 1);
    const expectedAt1500 = evaluateKeyframeTrack(tracks[0], 1500, 1);
    const trimmed = shiftKeyframesForTrim(tracks, 500, 1000);
    expect(trimmed[0].points).toEqual([
      { time_ms: 0, value: expectedAt500, easing: "ease_out" },
      { time_ms: 1000, value: expectedAt1500, easing: "ease_out" },
    ]);
  });
});
