import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";
import type { ProjectDocument } from "../../../contracts/generated";
import type { PreviewRenderer } from "../engine/previewRenderer";
import { PreviewQuality } from "../engine/previewQuality";
import { editorAudioEngine } from "../engine/webAudioEngine";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";
export function usePreviewPlayback(
  playing: boolean,
  doc: ProjectDocument | null,
  durationMs: number,
  loopInOut: boolean,
  renderAtTime: (ms: number) => void,
  updateImperativeVuUI: (pct: number) => void,
  stateRef: { current: { shuttleRate: number } },
  statsRef: RefObject<HTMLSpanElement>,
  rendererRef: RefObject<PreviewRenderer | null>
) {
  const latest = useRef({ doc, durationMs, loopInOut });
  useLayoutEffect(() => {
    latest.current = { doc, durationMs, loopInOut };
  }, [doc, durationMs, loopInOut]);
  const width = doc?.width,
    height = doc?.height;
  // Dedicated 60fps playback rAF loop pushing zero React re-renders.
  useEffect(() => {
    if (!playing || !width || !height) {
      editorAudioEngine.stopScrubGrains(true);
      updateImperativeVuUI(0);
      return;
    }
    editorAudioEngine.stopScrubGrains(false);
    void editorAudioEngine.resume();
    let rafId = 0;
    let lastTs = performance.now();
    const quality = new PreviewQuality();
    const stats = statsRef.current;
    rendererRef.current?.resize(width, height);
    let sampleStart = lastTs;
    const costs: number[] = [];

    const tick = (now: number) => {
      const { doc, durationMs, loopInOut } = latest.current;
      if (!doc) return;
      const dtMs = Math.min(100, Math.max(0, now - lastTs)) * (stateRef.current.shuttleRate || 1);
      lastTs = now;
      const inPt = doc.in_point_ms ?? 0;
      const outPt = doc.out_point_ms ?? durationMs;
      let nextMs = editorClock.getPlayheadMs() + dtMs;

      if (loopInOut && outPt > inPt && nextMs >= outPt) {
        nextMs = inPt;
      } else if (nextMs >= durationMs && dtMs > 0) {
        editorClock.setPlayheadMs(durationMs, { syncStore: true });
        renderAtTime(durationMs);
        useEditorStore.getState().setPlaying(false);
        return;
      } else if (nextMs <= 0 && dtMs < 0) {
        editorClock.setPlayheadMs(0, { syncStore: true });
        renderAtTime(0);
        useEditorStore.getState().setPlaying(false);
        return;
      }

      editorClock.setPlayheadMs(nextMs, { syncStore: false });
      const start = performance.now();
      renderAtTime(nextMs);
      costs.push(performance.now() - start);
      const elapsed = now - sampleStart;
      if (elapsed >= 1000) {
        {
          costs.sort((a, b) => a - b);
          const p95 = costs[Math.ceil(costs.length * 0.95) - 1];
          const fps = (costs.length * 1000) / elapsed;
          if (quality.sample(fps, doc.fps, p95, doc.width, doc.height)) {
            rendererRef.current?.resize(doc.width * quality.scale, doc.height * quality.scale);
          }
          if (stats)
            stats.textContent =
              Math.round(quality.scale * 100) +
              "% · " +
              Math.round((costs.length * 1000) / elapsed) +
              " FPS · JS p95 " +
              p95.toFixed(1) +
              " ms";
        }
        costs.length = 0;
        sampleStart = now;
      }
      const db = editorAudioEngine.getMasterLevelDB();
      updateImperativeVuUI(((db + 60) / 60) * 100);
      rafId = requestAnimationFrame(tick);
    };
    rafId = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(rafId);
      updateImperativeVuUI(0);
    };
  }, [playing, width, height, renderAtTime, updateImperativeVuUI, stateRef, statsRef, rendererRef]);
}
