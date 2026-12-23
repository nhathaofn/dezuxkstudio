import { expect, it } from "vitest";
import { timelineBeatMarkers } from "./timelineBeats";

it("maps trimmed and repeated clips across tracks and preserves unused media markers", () => {
  const clip = { media_id: "a", start_ms: 100, source_start_ms: 20, duration_ms: 20 };
  const doc = {
    tracks: [
      { clips: [clip] },
      {
        clips: [
          { ...clip, start_ms: 120 },
          { ...clip, media_id: "other" },
        ],
      },
    ],
    media_bin: [{ id: "a" }, { id: "b" }],
  };
  const result = timelineBeatMarkers(doc, {
    a: { beats: { beats_ms: [10, 20, 30, 40, 50], bars_ms: [20, 50] } },
    b: { beats: { beats_ms: [5, 100], bars_ms: [5] } },
  });
  expect(result.beats).toEqual([5, 100, 110, 120, 130, 140]);
  expect(result.bars).toEqual(new Set([5, 100, 120]));
  expect(timelineBeatMarkers(doc, {}).beats).toEqual([]);
});
