import { indexClips } from "./clipIndex";
import type { Clip, ProjectDocument, Track } from "../../../contracts/generated";
import { evaluateSpeedMultiplier, mapTimelineOffsetToSourceMs } from "./looks";

export const MIN_ROLL_DURATION_MS = 100;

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

// Keep in sync with editor.EmbeddedAudioTracks. Explicit audio wins even when muted.
function playsEmbeddedAudio(doc: ProjectDocument, clip: Clip): boolean {
  if (clip.kind !== "video" || clip.muted || clip.freeze || clip.link_id) return false;
  const media =
    (clip.media_id && doc.media_bin.find((m) => m.id === clip.media_id)) ||
    (clip.asset_id && doc.media_bin.find((m) => m.asset_id === clip.asset_id)) ||
    (clip.media_path ? doc.media_bin.find((m) => m.media_path === clip.media_path) : undefined);
  if (!media?.has_audio) return false;
  return !doc.tracks.some(
    (track) =>
      track.kind === "audio" &&
      track.clips.some(
        (a) =>
          a.start_ms < clip.start_ms + clip.duration_ms &&
          clip.start_ms < a.start_ms + a.duration_ms &&
          ((clip.media_id && clip.media_id === a.media_id) ||
            (clip.asset_id && clip.asset_id === a.asset_id) ||
            (clip.media_path && clip.media_path === a.media_path))
      )
  );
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
      for (const cl of indexClips(tr.clips).overlapping(timelineMs, timelineMs)) {
        if (timelineMs >= cl.start_ms && timelineMs < cl.start_ms + cl.duration_ms) {
          const frame = {
            track: tr,
            clip: cl,
            clipTimeMs: timelineMs - cl.start_ms,
            sourceTimeMs: computeClipSourceTimeMs(cl, timelineMs),
          };
          visuals.push(frame);
          if (!anySolo && !tr.muted && playsEmbeddedAudio(doc, cl)) audios.push(frame);
        }
      }
    } else if (tr.kind === "audio") {
      if (tr.muted || (anySolo && !tr.solo)) continue;
      for (const cl of indexClips(tr.clips).overlapping(timelineMs, timelineMs)) {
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

/** Computes source media span consumed by durMs on clip (matching Go sourceSpanForDuration). */
export function sourceSpanForDuration(clip: Clip, durMs: number): number {
  if (durMs <= 0 || clip.freeze || (clip.kind !== "video" && clip.kind !== "audio")) {
    return 0;
  }
  return mapTimelineOffsetToSourceMs(
    {
      ...clip,
      source_start_ms: 0,
      duration_ms: durMs,
      reversed: false,
    },
    durMs
  );
}

/** Clamps clip duration_ms to remaining available source media (matching Go clampClipDurationToSource). */
export function clampClipDurationToSource(clip: Clip): number {
  const srcDur = clip.source_dur_ms ?? 0;
  const srcStart = clip.source_start_ms ?? 0;
  if (srcDur <= 0 || clip.freeze || (clip.kind !== "video" && clip.kind !== "audio")) {
    return clip.duration_ms;
  }
  const avail = srcDur - srcStart;
  if (avail <= 0) return 0;
  if (sourceSpanForDuration(clip, clip.duration_ms) <= avail) {
    return clip.duration_ms;
  }
  let lo = 1;
  let hi = clip.duration_ms;
  let best = 0;
  while (lo <= hi) {
    const mid = Math.floor(lo + (hi - lo) / 2);
    if (sourceSpanForDuration(clip, mid) <= avail) {
      best = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  return best;
}

/** Computes updated source_start_ms after trimming clip to [newStartMs, newStartMs+newDurMs]. */
export function computeTrimmedSourceStartMs(
  clip: Clip,
  newStartMs: number,
  newDurMs: number
): number {
  const oldSrcStart = clip.source_start_ms ?? 0;
  if (clip.freeze || (clip.kind !== "video" && clip.kind !== "audio")) {
    return oldSrcStart;
  }
  const oldStart = clip.start_ms;
  const oldEnd = clip.start_ms + clip.duration_ms;
  const newEnd = newStartMs + newDurMs;

  if (!clip.reversed) {
    const deltaStart = newStartMs - oldStart;
    if (deltaStart === 0) return oldSrcStart;
    if (deltaStart > 0 && deltaStart <= clip.duration_ms) {
      return mapTimelineOffsetToSourceMs(clip, deltaStart);
    }
    if (deltaStart > clip.duration_ms) {
      const endSrc = mapTimelineOffsetToSourceMs(clip, clip.duration_ms);
      const tailSpd = evaluateSpeedMultiplier(clip, clip.duration_ms);
      return endSrc + Math.round((deltaStart - clip.duration_ms) * tailSpd);
    }
    const headSpd = evaluateSpeedMultiplier(clip, 0);
    return oldSrcStart - Math.round(-deltaStart * headSpd);
  }

  const deltaEnd = newEnd - oldEnd;
  if (deltaEnd === 0) return oldSrcStart;
  if (deltaEnd < 0) {
    const offset = newEnd - oldStart;
    if (offset >= 0 && offset <= clip.duration_ms) {
      return mapTimelineOffsetToSourceMs(clip, offset);
    }
    const startSrc = mapTimelineOffsetToSourceMs(clip, 0);
    const headSpd = evaluateSpeedMultiplier(clip, clip.duration_ms);
    return startSrc + Math.round(-offset * headSpd);
  }
  const tailSpd = evaluateSpeedMultiplier(clip, 0);
  return oldSrcStart - Math.round(deltaEnd * tailSpd);
}

/** Validates newSourceStartMs and newDurMs against source_dur_ms (matching Go validateSourceBounds). */
export function validateClipSourceBounds(
  clip: Clip,
  newSourceStartMs: number,
  newDurMs: number
): boolean {
  if (newSourceStartMs < 0 || newDurMs <= 0) return false;
  const srcDur = clip.source_dur_ms ?? 0;
  if (srcDur > 0 && !clip.freeze && (clip.kind === "video" || clip.kind === "audio")) {
    const needed = sourceSpanForDuration(clip, newDurMs);
    if (newSourceStartMs + needed > srcDur) return false;
  }
  return true;
}

export interface RollClipPair {
  left: Clip;
  right: Clip;
}

function isRollPairValidAtDelta(pair: RollClipPair, deltaMs: number): boolean {
  const newLeftDur = pair.left.duration_ms + deltaMs;
  const newRightStart = pair.right.start_ms + deltaMs;
  const newRightDur = pair.right.duration_ms - deltaMs;
  if (
    newLeftDur < MIN_ROLL_DURATION_MS ||
    newRightDur < MIN_ROLL_DURATION_MS ||
    newRightStart < 0
  ) {
    return false;
  }
  const newLeftSrc = computeTrimmedSourceStartMs(pair.left, pair.left.start_ms, newLeftDur);
  if (!validateClipSourceBounds(pair.left, newLeftSrc, newLeftDur)) {
    return false;
  }
  const newRightSrc = computeTrimmedSourceStartMs(pair.right, newRightStart, newRightDur);
  if (!validateClipSourceBounds(pair.right, newRightSrc, newRightDur)) {
    return false;
  }
  return true;
}

/** Clamps a roll-edit delta_ms across all linked adjacent clip pairs respecting 100ms min duration & source bounds. */
export function clampRollPairListDeltaMs(
  pairs: readonly RollClipPair[],
  rawDeltaMs: number
): number {
  const reqDelta = Math.round(Number.isFinite(rawDeltaMs) ? rawDeltaMs : 0);
  if (reqDelta === 0 || pairs.length === 0) return 0;

  const allValid = (d: number) => pairs.every((p) => isRollPairValidAtDelta(p, d));

  if (reqDelta > 0) {
    let lo = 0;
    let hi = reqDelta;
    for (const p of pairs) {
      lo = Math.max(lo, MIN_ROLL_DURATION_MS - p.left.duration_ms);
      hi = Math.min(hi, p.right.duration_ms - MIN_ROLL_DURATION_MS);
    }
    if (lo > hi || hi <= 0) return 0;
    if (allValid(hi)) return hi;
    if (!allValid(lo)) return 0;
    let best = lo;
    while (lo <= hi) {
      const mid = Math.floor(lo + (hi - lo) / 2);
      if (allValid(mid)) {
        best = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    return best;
  }

  let lo = reqDelta;
  let hi = 0;
  for (const p of pairs) {
    lo = Math.max(lo, MIN_ROLL_DURATION_MS - p.left.duration_ms, -p.right.start_ms);
    hi = Math.min(hi, p.right.duration_ms - MIN_ROLL_DURATION_MS);
  }
  if (lo > hi || lo >= 0) return 0;
  if (allValid(lo)) return lo;
  if (!allValid(hi)) return 0;
  let best = hi;
  while (lo <= hi) {
    const mid = Math.floor(lo + (hi - lo) / 2);
    if (allValid(mid)) {
      best = mid;
      hi = mid - 1;
    } else {
      lo = mid + 1;
    }
  }
  return best;
}
