// Run with Node supporting native TypeScript type stripping.
import assert from "node:assert/strict";
import { performance } from "node:perf_hooks";
import { indexClips } from "../src/features/editor/core/clipIndex.ts";

const frames = Array.from({ length: 500 }, (_, i) => i * 173);
function medianMs(run) {
  const samples = [];
  for (let i = 0; i < 13; i++) {
    const start = performance.now();
    const count = run();
    assert.ok(count > 0);
    if (i >= 3) samples.push(performance.now() - start);
  }
  samples.sort((a, b) => a - b);
  return (samples[4] + samples[5]) / 2;
}
for (const n of [100, 1000, 5000, 10000]) {
  const clips = Array.from({ length: n }, (_, i) => ({
    id: String(i),
    start_ms: i * 1000,
    duration_ms: i % 31 === 0 ? 5000 : 1000,
  }));
  const start = performance.now();
  const index = indexClips(clips);
  const buildMs = performance.now() - start;
  const windows = frames.map((t) => [Math.max(0, (t * n) / 100 - 500), (t * n) / 100 + 3500]);
  const scan = (lo, hi) =>
    clips.filter((c) => c.start_ms <= hi && c.start_ms + c.duration_ms >= lo);
  for (const [lo, hi] of windows) assert.deepEqual(index.overlapping(lo, hi), scan(lo, hi));
  const scanMs = medianMs(() => windows.reduce((sum, [lo, hi]) => sum + scan(lo, hi).length, 0));
  const indexedMs = medianMs(() =>
    windows.reduce((sum, [lo, hi]) => sum + index.overlapping(lo, hi).length, 0)
  );
  console.log(
    JSON.stringify({
      clips: n,
      queries: windows.length,
      buildMs: buildMs.toFixed(3),
      scanMs: scanMs.toFixed(3),
      indexedMs: indexedMs.toFixed(3),
    })
  );
}
