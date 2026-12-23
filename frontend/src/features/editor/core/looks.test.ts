import { describe, expect, it } from "vitest";
import { EditorFadeCurveValues } from "../../../contracts/generated";
import {
  computeClipFadeAlpha,
  evaluateClipOpacity,
  evaluateClipTransform,
  evaluateFadeCurve,
  evaluateSpeedMultiplier,
  mapTimelineOffsetToSourceMs,
  resolveActiveCaptionAtTime,
  resolveEffectiveGrade,
} from "./looks";

describe("editor looks, curves, motion, speed ramp, and captions", () => {
  it("merges Look presets with manual grade sliders and clamps bounds", () => {
    const resolved = resolveEffectiveGrade({
      look_id: "cinematic",
      exposure: 0.25,
      saturation: 2.5,
      lut_path: "look.cube",
    });
    expect(resolved.exposure).toBeCloseTo(0.2, 5);
    expect(resolved.contrast).toBeCloseTo(0.22, 5);
    expect(resolved.saturation).toBe(2); // clamped max
    expect(resolved.lutIntensity).toBe(1);
  });

  it("evaluates all 7 fade curves monotonically between 0 and 1", () => {
    for (const curve of EditorFadeCurveValues) {
      expect(evaluateFadeCurve(curve, 0)).toBeCloseTo(0, 5);
      expect(evaluateFadeCurve(curve, 1)).toBeCloseTo(1, 5);
      const mid = evaluateFadeCurve(curve, 0.5);
      expect(mid).toBeGreaterThan(0);
      expect(mid).toBeLessThan(1);
    }

    const alphaIn = computeClipFadeAlpha(
      {
        duration_ms: 4000,
        fade_in_ms: 1000,
        fade_out_ms: 1000,
        fade_in_curve: "linear",
        fade_out_curve: "linear",
      },
      250
    );
    expect(alphaIn).toBeCloseTo(0.25, 5);
    const alphaOut = computeClipFadeAlpha(
      {
        duration_ms: 4000,
        fade_in_ms: 1000,
        fade_out_ms: 1000,
        fade_in_curve: "linear",
        fade_out_curve: "linear",
      },
      3750
    );
    expect(alphaOut).toBeCloseTo(0.25, 5);
  });

  it("interpolates animated ZoomMove pan/scale across clip duration", () => {
    const mid = evaluateClipTransform(
      {
        duration_ms: 2000,
        transform: {
          scale: 1.2,
          pos_x: 0.1,
          zoom_move: {
            enabled: true,
            start_scale: 1.0,
            end_scale: 1.5,
            start_x: 0,
            end_x: 0.2,
            start_y: 0,
            end_y: -0.1,
          },
        },
      },
      1000
    );
    expect(mid.scale).toBeCloseTo(1.2 * 1.25, 4);
    expect(mid.posX).toBeCloseTo(0.2, 4);
    expect(mid.posY).toBeCloseTo(-0.05, 4);
  });

  it("overrides transform properties with keyframes while preserving zoom_move on unkeyframed axes and evaluates keyframed opacity", () => {
    const tr = evaluateClipTransform(
      {
        duration_ms: 2000,
        transform: {
          scale: 1.0,
          pos_x: 0,
          zoom_move: {
            enabled: true,
            start_scale: 1.0,
            end_scale: 2.0,
            start_x: 0,
            end_x: 0.4,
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
            property: "rotation",
            points: [
              { time_ms: 0, value: 0, easing: "linear" },
              { time_ms: 2000, value: 90, easing: "linear" },
            ],
          },
        ],
      },
      1000
    );
    expect(tr.scale).toBeCloseTo(2.0, 4);
    expect(tr.rotation).toBeCloseTo(45, 4);
    expect(tr.posX).toBeCloseTo(0.2, 4); // falls back to zoom_move

    const opacity = evaluateClipOpacity(
      {
        duration_ms: 2000,
        opacity: 0.5,
        fade_in_ms: 1000,
        fade_in_curve: "linear",
        keyframes: [
          {
            property: "opacity",
            points: [
              { time_ms: 0, value: 0.4, easing: "linear" },
              { time_ms: 2000, value: 0.8, easing: "linear" },
            ],
          },
        ],
      },
      500
    );
    // Keyframed opacity at 500ms = 0.5, fade_in at 500/1000 = 0.5 => 0.25
    expect(opacity).toBeCloseTo(0.25, 5);
  });

  it("integrates keyframed SpeedRamp into source frame offset cleanly", () => {
    const clip = {
      freeze: false,
      reversed: false,
      duration_ms: 4000,
      source_start_ms: 500,
      speed_ramp: {
        ease: "linear",
        points: [
          { time_ratio: 0, speed: 1.0 },
          { time_ratio: 1, speed: 3.0 },
        ],
      },
    };
    expect(evaluateSpeedMultiplier(clip, 2000)).toBeCloseTo(2.0, 4);
    // Average speed across 0..4000ms for linear 1->3 ramp is 2.0x => +8000ms source span
    expect(mapTimelineOffsetToSourceMs(clip, 4000)).toBeGreaterThan(8450);
    expect(mapTimelineOffsetToSourceMs(clip, 4000)).toBeLessThan(8550);
  });

  it("resolves active caption block and karaoke activeWordIndex", () => {
    const active = resolveActiveCaptionAtTime(
      {
        enabled: true,
        style: { font_size: 48, highlight_color: "#FF0000" },
        blocks: [
          {
            id: "cap-1",
            start_ms: 1000,
            end_ms: 2500,
            text: "Hello world",
            words: [
              { text: "Hello", start_ms: 1000, end_ms: 1500 },
              { text: "world", start_ms: 1500, end_ms: 2500 },
            ],
          },
        ],
      },
      1750
    );
    expect(active).not.toBeNull();
    expect(active?.activeWordIndex).toBe(1);
    expect(active?.style.highlight_color).toBe("#FF0000");
    expect(resolveActiveCaptionAtTime({ enabled: false, blocks: [] }, 1750)).toBeNull();
  });
});
