import type { Clip, ProjectDocument, Track } from "../../../contracts/generated";
import { mapTimelineOffsetToSourceMs } from "./looks";

export interface ActiveClipFrame {
  track: Track;
  clip: Clip;
  clipTimeMs: number;
  sourceTimeMs: number;
}

export function msToPx(ms: number, pxPerSec: number): number {
  return (ms / 1000) * pxPerSec;
}

export function pxToMs(px: number, pxPerSec: number): number {
  if (pxPerSec <= 0) return 0;
  return Math.max(0, Math.round((px / pxPerSec) * 1000));
}

export function frameDurationMs(fps: number): number {
  const safeFps = fps >= 1 && fps <= 120 ? fps : 30;
  return Math.max(1, Math.round(1000 / safeFps));
}

export function stepFrames(currentMs: number, fps: number, deltaFrames: number): number {
  const step = frameDurationMs(fps) * deltaFrames;
  return Math.max(0, Math.round(currentMs + step));
}

export function formatTimecode(ms: number, fps = 30): string {
  const safeMs = Math.max(0, Math.round(ms));
  const safeFps = fps >= 1 && fps <= 120 ? fps : 30;
  const totalSec = Math.floor(safeMs / 1000);
  const remMs = safeMs % 1000;
  const hrs = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  const frames = Math.min(Math.floor(safeFps) - 1, Math.floor((remMs * safeFps) / 1000));
  const pad2 = (n: number) => String(n).padStart(2, "0");
  return `${pad2(hrs)}:${pad2(mins)}:${pad2(secs)}:${pad2(frames)}`;
}

export function computeDocumentDurationMs(doc: ProjectDocument | null): number {
  if (!doc) return 0;
  let maxMs = 0;
  for (const tr of doc.tracks) {
    for (const cl of tr.clips) {
      const end = cl.start_ms + cl.duration_ms;
      if (end > maxMs) maxMs = end;
    }
  }
  return maxMs;
}

export function collectSnapTargets(
  doc: ProjectDocument | null,
  playheadMs: number,
  excludeClipIds: Set<string> = new Set(),
  extraTargets: number[] = []
): number[] {
  const targets = new Set<number>([0, Math.max(0, Math.round(playheadMs))]);
  for (const ms of extraTargets) {
    if (Number.isFinite(ms) && ms >= 0) targets.add(Math.round(ms));
  }
  if (!doc) return [...targets];
  if (doc.in_point_ms != null) targets.add(doc.in_point_ms);
  if (doc.out_point_ms != null) targets.add(doc.out_point_ms);
  for (const mk of doc.markers) {
    targets.add(mk.time_ms);
  }
  for (const tr of doc.tracks) {
    for (const cl of tr.clips) {
      if (excludeClipIds.has(cl.id)) continue;
      targets.add(cl.start_ms);
      targets.add(cl.start_ms + cl.duration_ms);
    }
  }
  return [...targets].sort((a, b) => a - b);
}

export function snapTimeMs(
  candidateMs: number,
  targets: number[],
  thresholdMs: number,
  enabled: boolean
): number {
  const safeMs = Math.max(0, Math.round(candidateMs));
  if (!enabled || targets.length === 0 || thresholdMs <= 0) {
    return safeMs;
  }
  let best = safeMs;
  let bestDist = thresholdMs + 1;
  for (const target of targets) {
    const dist = Math.abs(target - safeMs);
    if (dist < bestDist) {
      bestDist = dist;
      best = target;
    }
  }
  return best;
}

export function computeClipSourceTimeMs(clip: Clip, timelineMs: number): number {
  const offset = Math.max(0, Math.min(clip.duration_ms, timelineMs - clip.start_ms));
  return mapTimelineOffsetToSourceMs(clip, offset);
}

/** Returns visible (non-hidden) video-track clips ordered bottom-to-top at timelineMs, plus active audio clips. */
export function activeClipsAtTime(
  doc: ProjectDocument | null,
  timelineMs: number
): { visuals: ActiveClipFrame[]; audios: ActiveClipFrame[] } {
  if (!doc) return { visuals: [], audios: [] };
  const visuals: ActiveClipFrame[] = [];
  const audios: ActiveClipFrame[] = [];
  const anySolo = doc.tracks.some((tr) => tr.kind === "audio" && tr.solo);

  for (const tr of doc.tracks) {
    if (tr.kind === "video") {
      if (tr.hidden) continue;
      for (const cl of tr.clips) {
        if (timelineMs >= cl.start_ms && timelineMs < cl.start_ms + cl.duration_ms) {
          visuals.push({
            track: tr,
            clip: cl,
            clipTimeMs: timelineMs - cl.start_ms,
            sourceTimeMs: computeClipSourceTimeMs(cl, timelineMs),
          });
        }
      }
    } else if (tr.kind === "audio") {
      if (tr.muted || (anySolo && !tr.solo)) continue;
      for (const cl of tr.clips) {
        if (cl.muted || cl.freeze) continue;
        if (timelineMs >= cl.start_ms && timelineMs < cl.start_ms + cl.duration_ms) {
          audios.push({
            track: tr,
            clip: cl,
            clipTimeMs: timelineMs - cl.start_ms,
            sourceTimeMs: computeClipSourceTimeMs(cl, timelineMs),
          });
        }
      }
    }
  }
  return { visuals, audios };
}
