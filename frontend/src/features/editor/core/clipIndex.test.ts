import { it, expect } from "vitest";
import type { Clip } from "../../../contracts/generated";
import { beatsInRange } from "./timelineBeats";
import { indexClips } from "./clipIndex";

it("matches a full scan with long overlaps, equal starts, empty lanes and out of order clips", () => {
  const clips = Array.from(
    { length: 1000 },
    (_, i) =>
      ({
        id: String(i),
        start_ms: ((i * 13) % 500) * 10,
        duration_ms: i % 17 === 0 ? 9000 : 17,
      }) as Clip
  );
  const idx = indexClips(clips);
  expect(indexClips(clips)).toBe(idx);
  expect(indexClips([]).range(0, 1)).toEqual([]);
  for (let t = 0; t <= 14000; t += 137) {
    for (const end of [t, t + 1200]) {
      const matches = clips.filter((c) => c.start_ms <= end && c.start_ms + c.duration_ms >= t);
      expect(idx.overlapping(t, end)).toEqual(matches);
      expect(idx.range(t, end).map((i) => idx.sorted[i])).toEqual(
        [...matches].sort((a, b) => a.start_ms - b.start_ms)
      );
    }
  }
  expect(indexClips([...clips])).not.toBe(idx);
});

it("keeps drag sources mounted and clips the beat grid inclusively", () => {
  const idx = indexClips(
    [0, 500, 1000, 1500].map(
      (start_ms, i) => ({ id: String(i), start_ms, duration_ms: 250 }) as Clip
    )
  );
  expect(idx.visible(490, 780, new Set(["0", "1", "3", "missing"]))).toEqual([0, 1, 3]);
  expect(idx.visible(490, 780, null)).toEqual([1]);
  expect(beatsInRange([0, 10, 20, 30], 10, 20)).toEqual([10, 20]);
  expect(beatsInRange([0, 10, 20, 30], 40, 50)).toEqual([]);
});
