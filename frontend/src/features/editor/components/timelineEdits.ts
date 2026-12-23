import { type Clip, type Track } from "../../../contracts/generated";
import { computeTrimmedSourceStartMs, validateClipSourceBounds } from "../core/timelineMath";

export function clampTrimEndDuration(
  clip: Clip,
  desiredDurMs: number,
  linkedPartners: readonly Clip[]
): number {
  const minDur = 100;
  let hi = Math.max(minDur, Math.round(desiredDurMs));
  const check = (d: number): boolean => {
    if (d < minDur) return false;
    const srcStart = computeTrimmedSourceStartMs(clip, clip.start_ms, d);
    if (!validateClipSourceBounds(clip, srcStart, d)) return false;
    const durDelta = d - clip.duration_ms;
    for (const p of linkedPartners) {
      const pDur = p.duration_ms + durDelta;
      if (pDur < minDur) return false;
      const pSrc = computeTrimmedSourceStartMs(p, p.start_ms, pDur);
      if (!validateClipSourceBounds(p, pSrc, pDur)) return false;
    }
    return true;
  };
  if (check(hi)) return hi;
  if (!check(minDur)) return clip.duration_ms;
  let lo = minDur;
  let best = minDur;
  while (lo <= hi) {
    const mid = Math.floor(lo + (hi - lo) / 2);
    if (check(mid)) {
      best = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  return best;
}

export function clampTrimStartMs(
  clip: Clip,
  desiredStartMs: number,
  linkedPartners: readonly Clip[]
): number {
  const minDur = 100;
  const origEnd = clip.start_ms + clip.duration_ms;
  const maxStart = origEnd - minDur;
  let cand = Math.max(0, Math.min(maxStart, Math.round(desiredStartMs)));
  for (const p of linkedPartners) {
    const minDelta = -p.start_ms;
    const maxDelta = p.duration_ms - minDur;
    const delta = cand - clip.start_ms;
    if (delta < minDelta) cand = clip.start_ms + minDelta;
    if (delta > maxDelta) cand = clip.start_ms + maxDelta;
  }
  const check = (s: number): boolean => {
    if (s < 0 || s > maxStart) return false;
    const d = origEnd - s;
    if (d < minDur) return false;
    const srcStart = computeTrimmedSourceStartMs(clip, s, d);
    if (!validateClipSourceBounds(clip, srcStart, d)) return false;
    const startDelta = s - clip.start_ms;
    const durDelta = d - clip.duration_ms;
    for (const p of linkedPartners) {
      const pStart = p.start_ms + startDelta;
      const pDur = p.duration_ms + durDelta;
      if (pStart < 0 || pDur < minDur) return false;
      const pSrc = computeTrimmedSourceStartMs(p, pStart, pDur);
      if (!validateClipSourceBounds(p, pSrc, pDur)) return false;
    }
    return true;
  };
  if (check(cand)) return cand;
  if (!check(clip.start_ms)) return clip.start_ms;
  let bad = cand;
  let good = clip.start_ms;
  while (Math.abs(good - bad) > 1) {
    const mid = Math.floor((good + bad) / 2);
    if (check(mid)) {
      good = mid;
    } else {
      bad = mid;
    }
  }
  return good;
}

export function findLinkedUnlockedClips(
  tracks: readonly Track[],
  linkId: string | undefined,
  excludeId: string
): Clip[] {
  if (!linkId) return [];
  const matches: Clip[] = [];
  for (const tr of tracks) {
    if (tr.locked) continue;
    for (const c of tr.clips) {
      if (c.link_id === linkId && c.id !== excludeId) {
        matches.push(c);
      }
    }
  }
  return matches;
}

export function findLinkedRollPair(
  tracks: readonly Track[],
  originTrackId: string,
  leftClip: Clip,
  rightClip: Clip
): { linkedLeft?: Clip; linkedRight?: Clip } {
  if (!leftClip.link_id || !rightClip.link_id) return {};
  for (const tr of tracks) {
    if (tr.id === originTrackId || tr.locked) continue;
    const pLeft = tr.clips.find((c) => c.link_id === leftClip.link_id && c.id !== leftClip.id);
    const pRight = tr.clips.find((c) => c.link_id === rightClip.link_id && c.id !== rightClip.id);
    if (pLeft && pRight && pLeft.id !== pRight.id) {
      const gap = pRight.start_ms - (pLeft.start_ms + pLeft.duration_ms);
      if (gap >= -1 && gap <= 1) {
        return { linkedLeft: pLeft, linkedRight: pRight };
      }
    }
  }
  return {};
}
