import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Clip } from "../../../contracts/generated";
import { editorClock } from "./editorClock";

function makeClip(overrides: Partial<Clip> = {}): Clip {
  return {
    id: "clip-1",
    track_id: "v1",
    kind: "video",
    name: "Shot 1",
    start_ms: 0,
    duration_ms: 3000,
    opacity: 1,
    grade: { exposure: 0.2, contrast: 0.1 },
    transform: { scale: 1, rotation: 0 },
    ...overrides,
  };
}

describe("editorClock", () => {
  beforeEach(() => {
    editorClock.reset();
    editorClock.bindStoreSync(() => {});
  });

  afterEach(() => {
    vi.useRealTimers();
    editorClock.reset();
  });

  it("notifies time subscribers imperatively and throttles store sync when syncStore is false", () => {
    vi.useFakeTimers();
    const syncSpy = vi.fn();
    editorClock.bindStoreSync(syncSpy);

    const timeEvents: number[] = [];
    const unsub = editorClock.subscribeTime(() => {
      timeEvents.push(editorClock.getPlayheadMs());
    });

    // Immediate store sync by default.
    editorClock.setPlayheadMs(1000);
    expect(syncSpy).toHaveBeenCalledWith({ playheadMs: 1000 });
    expect(timeEvents).toEqual([1000]);

    syncSpy.mockClear();

    // High-frequency 60fps updates with syncStore: false notify timeListeners immediately
    // while throttling store sync to the trailing edge.
    editorClock.setPlayheadMs(1016, { syncStore: false });
    editorClock.setPlayheadMs(1033, { syncStore: false });
    editorClock.setPlayheadMs(1050, { syncStore: false });
    expect(timeEvents).toEqual([1000, 1016, 1033, 1050]);
    expect(syncSpy).not.toHaveBeenCalled();

    vi.advanceTimersByTime(150);
    expect(syncSpy).toHaveBeenCalledTimes(1);
    expect(syncSpy).toHaveBeenCalledWith({ playheadMs: 1050 });

    // Skim overrides effectiveTimeMs only when paused & skim enabled.
    editorClock.setSkimMs(420, { syncStore: false });
    expect(editorClock.getEffectiveTimeMs(false, true)).toBe(420);
    expect(editorClock.getEffectiveTimeMs(true, true)).toBe(1050);
    expect(editorClock.getEffectiveTimeMs(false, false)).toBe(1050);

    unsub();
  });

  it("deep-merges live clip grade/transform/fade overrides and track gains cleanly", () => {
    const base = makeClip();
    const overrideSpy = vi.fn();
    const unsub = editorClock.subscribeOverrides(overrideSpy);

    editorClock.setClipOverride("clip-1", { grade: { exposure: 0.9 } });
    editorClock.setClipOverride("clip-1", { grade: { temperature: -0.4 }, opacity: 0.75 });
    editorClock.setTrackGainOverride("a1", -90);

    const merged = editorClock.mergeClipWithOverride(base);
    expect(merged.opacity).toBe(0.75);
    expect(merged.grade?.exposure).toBe(0.9);
    expect(merged.grade?.contrast).toBe(0.1);
    expect(merged.grade?.temperature).toBe(-0.4);
    expect(editorClock.getTrackGainOverride("a1")).toBe(-60);
    expect(overrideSpy).toHaveBeenCalledTimes(3);

    editorClock.clearAllOverrides();
    expect(editorClock.mergeClipWithOverride(base)).toBe(base);
    expect(editorClock.getTrackGainOverride("a1")).toBeUndefined();
    expect(overrideSpy).toHaveBeenCalledTimes(4);

    unsub();
  });
});
