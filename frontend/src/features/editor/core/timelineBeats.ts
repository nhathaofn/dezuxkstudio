import type { Clip, MediaBeatsAnalysis } from "../../../contracts/generated";

type BeatClip = Pick<Clip, "media_id" | "source_start_ms" | "duration_ms" | "start_ms">;
type Timeline = { tracks: { clips: BeatClip[] }[]; media_bin: { id: string }[] };
type Analysis = { beats?: Pick<MediaBeatsAnalysis, "beats_ms" | "bars_ms"> | null };

export function timelineBeatMarkers(
  doc: Timeline | undefined,
  analysisByMedia: Record<string, Analysis>
) {
  const beats: number[] = [];
  const bars = new Set<number>();
  if (!doc || Object.keys(analysisByMedia).length === 0) return { beats, bars };
  const byMedia = new Map<string, BeatClip[]>();
  for (const track of doc.tracks) {
    for (const clip of track.clips) {
      const id = clip.media_id;
      if (!id || !analysisByMedia[id]?.beats?.beats_ms.length) continue;
      const group = byMedia.get(id);
      if (group) group.push(clip);
      else byMedia.set(id, [clip]);
    }
  }
  for (const item of doc.media_bin) {
    const entry = analysisByMedia[item.id]?.beats;
    if (!entry || entry.beats_ms.length === 0) continue;
    const barSet = new Set(entry.bars_ms);
    const clipsUsing = byMedia.get(item.id);
    if (!clipsUsing) {
      for (const b of entry.beats_ms) {
        beats.push(b);
        if (barSet.has(b)) bars.add(b);
      }
    } else {
      for (const cl of clipsUsing) {
        const srcStart = cl.source_start_ms ?? 0;
        const srcEnd = srcStart + cl.duration_ms;
        for (const b of entry.beats_ms) {
          if (b < srcStart || b > srcEnd) continue;
          const tlMs = cl.start_ms + (b - srcStart);
          beats.push(tlMs);
          if (barSet.has(b)) bars.add(tlMs);
        }
      }
    }
  }
  return { beats: [...new Set(beats)].sort((a, b) => a - b), bars };
}

export function beatsInRange(beats: number[], from: number, to: number) {
  let lo = 0,
    hi = beats.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (beats[mid] < from) lo = mid + 1;
    else hi = mid;
  }
  let end = lo;
  while (end < beats.length && beats[end] <= to) end++;
  return beats.slice(lo, end);
}
