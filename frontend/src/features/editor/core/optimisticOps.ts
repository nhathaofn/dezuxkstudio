import type {
  CaptionBlock,
  CaptionTrack,
  Clip,
  ClipTransform,
  ColorGrade,
  EditOp,
  EditorTrackKind,
  Marker,
  MediaItem,
  ProjectDocument,
  SpeedRamp,
  TextStyle,
  Track,
} from "../../../contracts/generated";
import {
  cloneKeyframeTracks,
  normalizeKeyframeTracks,
  shiftKeyframesForTrim,
  sliceKeyframesForSplit,
} from "./keyframes";
import { mapTimelineOffsetToSourceMs } from "./looks";
import {
  clampClipDurationToSource,
  clampRollPairListDeltaMs,
  computeTrimmedSourceStartMs,
  validateClipSourceBounds,
  type RollClipPair,
} from "./timelineMath";

const DEFAULT_DUCK_DB = -12;

interface IdGen {
  next: (prefix: string) => string;
}

function compareStrings(a: string, b: string): number {
  if (a < b) return -1;
  if (a > b) return 1;
  return 0;
}

function trackAllowsClip(trackKind: EditorTrackKind, clipKind: Clip["kind"]): boolean {
  if (trackKind === "video") {
    return (
      clipKind === "video" || clipKind === "image" || clipKind === "solid" || clipKind === "text"
    );
  }
  return clipKind === "audio";
}

function shouldAffectLinked(op: EditOp): boolean {
  return !op.unlink && op.keep_linked !== false;
}

function cloneTextStyle(ts: TextStyle | undefined): TextStyle | undefined {
  if (!ts) return undefined;
  return { ...ts };
}

function cloneSpeedRamp(sr: SpeedRamp | undefined): SpeedRamp | undefined {
  if (!sr) return undefined;
  return { ...sr, points: sr.points.map((p) => ({ ...p })) };
}

function cloneGrade(g: ColorGrade | undefined): ColorGrade | undefined {
  if (!g) return undefined;
  return { ...g };
}

function cloneTransform(t: ClipTransform | undefined): ClipTransform | undefined {
  if (!t) return undefined;
  return {
    ...t,
    ...(t.zoom_move ? { zoom_move: { ...t.zoom_move } } : {}),
  };
}

function cloneClip(c: Clip): Clip {
  return {
    ...c,
    ...(c.text_style ? { text_style: cloneTextStyle(c.text_style) } : {}),
    ...(c.speed_ramp ? { speed_ramp: cloneSpeedRamp(c.speed_ramp) } : {}),
    ...(c.grade ? { grade: cloneGrade(c.grade) } : {}),
    ...(c.transform ? { transform: cloneTransform(c.transform) } : {}),
    ...(c.transition_in ? { transition_in: { ...c.transition_in } } : {}),
    ...(c.keyframes && c.keyframes.length > 0
      ? { keyframes: cloneKeyframeTracks(c.keyframes) }
      : {}),
  };
}

function cloneCaptions(cap: CaptionTrack | undefined): CaptionTrack | undefined {
  if (!cap) return undefined;
  return {
    ...cap,
    ...(cap.style ? { style: { ...cap.style } } : {}),
    ...(cap.blocks
      ? {
          blocks: cap.blocks.map((b) => ({
            ...b,
            ...(b.words ? { words: b.words.map((w) => ({ ...w })) } : {}),
          })),
        }
      : {}),
  };
}

function cloneDocument(doc: ProjectDocument): ProjectDocument {
  return {
    ...doc,
    ...(doc.media_folders ? { media_folders: [...doc.media_folders] } : {}),
    media_bin: doc.media_bin.map((m) => ({
      ...m,
      ...(m.scene_tags ? { scene_tags: [...m.scene_tags] } : {}),
    })),
    tracks: doc.tracks.map((tr) => ({
      ...tr,
      clips: tr.clips.map(cloneClip),
    })),
    markers: doc.markers.map((mk) => ({ ...mk })),
    ...(doc.captions ? { captions: cloneCaptions(doc.captions) } : {}),
  };
}

function findTrackIdx(doc: ProjectDocument, trackId: string): number {
  return doc.tracks.findIndex((tr) => tr.id === trackId);
}

function findClipLocation(
  doc: ProjectDocument,
  clipId: string
): { trackIdx: number; clipIdx: number } | null {
  for (let ti = 0; ti < doc.tracks.length; ti++) {
    const clips = doc.tracks[ti].clips;
    for (let ci = 0; ci < clips.length; ci++) {
      if (clips[ci].id === clipId) {
        return { trackIdx: ti, clipIdx: ci };
      }
    }
  }
  return null;
}

function findLinkedLocations(
  doc: ProjectDocument,
  linkId: string | undefined,
  excludeClipId: string
): { trackIdx: number; clipIdx: number }[] {
  if (!linkId) return [];
  const matches: { trackIdx: number; clipIdx: number }[] = [];
  for (let ti = 0; ti < doc.tracks.length; ti++) {
    const clips = doc.tracks[ti].clips;
    for (let ci = 0; ci < clips.length; ci++) {
      const cl = clips[ci];
      if (cl.link_id === linkId && cl.id !== excludeClipId) {
        matches.push({ trackIdx: ti, clipIdx: ci });
      }
    }
  }
  return matches;
}

function firstUnlockedTrackIdx(doc: ProjectDocument, kind: EditorTrackKind): number {
  return doc.tracks.findIndex((tr) => tr.kind === kind && !tr.locked);
}

function nextTrackId(doc: ProjectDocument, kind: EditorTrackKind): string {
  const prefix = kind === "audio" ? "a" : "v";
  const used = new Set(doc.tracks.map((tr) => tr.id));
  for (let n = 1; ; n++) {
    const cand = `${prefix}${n}`;
    if (!used.has(cand)) return cand;
  }
}

function nextTrackName(doc: ProjectDocument, kind: EditorTrackKind): string {
  const base = kind === "audio" ? "Audio" : "Video";
  const count = doc.tracks.filter((tr) => tr.kind === kind).length;
  return `${base} ${count + 1}`;
}

function ensureUnlockedAudioTrack(doc: ProjectDocument): number {
  const idx = firstUnlockedTrackIdx(doc, "audio");
  if (idx >= 0) return idx;
  if (doc.tracks.some((tr) => tr.kind === "audio")) return -1;
  const id = nextTrackId(doc, "audio");
  const name = nextTrackName(doc, "audio");
  doc.tracks.push({ id, kind: "audio", name, clips: [] });
  return doc.tracks.length - 1;
}

function uniqueClipId(
  doc: ProjectDocument,
  candidate: string | undefined,
  fallbackPrefix: string,
  idGen: IdGen
): string {
  const used = new Set<string>();
  for (const tr of doc.tracks) {
    for (const cl of tr.clips) used.add(cl.id);
  }
  const base = (candidate ?? "").trim();
  if (!base) {
    for (;;) {
      const cand = idGen.next(fallbackPrefix);
      if (!used.has(cand)) return cand;
    }
  }
  if (!used.has(base)) return base;
  for (let n = 2; ; n++) {
    const cand = `${base}-${n}`;
    if (!used.has(cand)) return cand;
  }
}

function findMediaItemForClip(doc: ProjectDocument, cl: Clip): MediaItem | undefined {
  if (cl.media_id) {
    const byId = doc.media_bin.find((m) => m.id === cl.media_id);
    if (byId) return byId;
  }
  if (cl.asset_id) {
    const byAsset = doc.media_bin.find((m) => m.asset_id === cl.asset_id);
    if (byAsset) return byAsset;
  }
  if (cl.media_path) {
    const byPath = doc.media_bin.find((m) => m.media_path === cl.media_path);
    if (byPath) return byPath;
  }
  return undefined;
}

function setClipKeyframes(clip: Clip, nextTracks: ReturnType<typeof shiftKeyframesForTrim>): void {
  if (nextTracks.length > 0) {
    clip.keyframes = nextTracks;
  } else {
    delete clip.keyframes;
  }
}

function joinCaptionWords(words: NonNullable<CaptionBlock["words"]>): string {
  return words
    .map((w) => w.text.trim())
    .filter(Boolean)
    .join(" ");
}

function shiftCaptionsForClip(doc: ProjectDocument, clipId: string, deltaMs: number): void {
  if (!doc.captions?.blocks || deltaMs === 0 || !clipId) return;
  for (const blk of doc.captions.blocks) {
    if (blk.clip_id !== clipId) continue;
    const dur = blk.end_ms - blk.start_ms;
    blk.start_ms = Math.max(0, blk.start_ms + deltaMs);
    blk.end_ms = blk.start_ms + dur;
    if (blk.words) {
      for (const w of blk.words) {
        const wdur = w.end_ms - w.start_ms;
        w.start_ms = Math.max(blk.start_ms, w.start_ms + deltaMs);
        w.end_ms = Math.min(blk.end_ms, w.start_ms + wdur);
      }
    }
  }
}

function clampCaptionsForClip(
  doc: ProjectDocument,
  clipId: string,
  minMs: number,
  maxMs: number
): void {
  if (!doc.captions?.blocks || !clipId) return;
  const kept: CaptionBlock[] = [];
  for (const blk of doc.captions.blocks) {
    if (blk.clip_id !== clipId) {
      kept.push(blk);
      continue;
    }
    const ns = Math.max(blk.start_ms, minMs);
    const ne = Math.min(blk.end_ms, maxMs);
    if (ne <= ns) continue;
    blk.start_ms = ns;
    blk.end_ms = ne;
    if (blk.words && blk.words.length > 0) {
      const kw = blk.words
        .map((w) => ({
          ...w,
          start_ms: Math.max(w.start_ms, ns),
          end_ms: Math.min(w.end_ms, ne),
        }))
        .filter((w) => w.end_ms > w.start_ms);
      if (kw.length === 0) continue;
      blk.words = kw;
      const jt = joinCaptionWords(kw);
      if (jt) blk.text = jt;
    }
    kept.push(blk);
  }
  doc.captions.blocks = kept;
}

function splitCaptionsForClip(
  doc: ProjectDocument,
  leftClipId: string,
  rightClipId: string,
  splitMs: number,
  idGen: IdGen
): void {
  if (!doc.captions?.blocks || !leftClipId || !rightClipId) return;
  const out: CaptionBlock[] = [];
  for (const blk of doc.captions.blocks) {
    if (blk.clip_id !== leftClipId) {
      out.push(blk);
      continue;
    }
    if (blk.end_ms <= splitMs) {
      out.push(blk);
      continue;
    }
    if (blk.start_ms >= splitMs) {
      out.push({ ...blk, clip_id: rightClipId });
      continue;
    }
    const leftWords: NonNullable<CaptionBlock["words"]> = [];
    const rightWords: NonNullable<CaptionBlock["words"]> = [];
    for (const w of blk.words ?? []) {
      const mid = Math.floor((w.start_ms + w.end_ms) / 2);
      if (mid < splitMs) {
        const nw = { ...w, end_ms: Math.min(w.end_ms, splitMs) };
        if (nw.end_ms > nw.start_ms) leftWords.push(nw);
      } else {
        const nw = { ...w, start_ms: Math.max(w.start_ms, splitMs) };
        if (nw.end_ms > nw.start_ms) rightWords.push(nw);
      }
    }
    const hasWords = (blk.words?.length ?? 0) > 0;
    const leftText = (leftWords.length > 0 ? joinCaptionWords(leftWords) : "") || blk.text;
    const rightText = (rightWords.length > 0 ? joinCaptionWords(rightWords) : "") || blk.text;
    if (splitMs > blk.start_ms && (leftWords.length > 0 || !hasWords)) {
      out.push({
        id: blk.id,
        clip_id: leftClipId,
        start_ms: blk.start_ms,
        end_ms: splitMs,
        text: leftText,
        ...(hasWords ? { words: leftWords } : {}),
      });
    }
    if (blk.end_ms > splitMs && (rightWords.length > 0 || !hasWords)) {
      out.push({
        id: idGen.next("__opt_cap_"),
        clip_id: rightClipId,
        start_ms: splitMs,
        end_ms: blk.end_ms,
        text: rightText,
        ...(hasWords ? { words: rightWords } : {}),
      });
    }
  }
  doc.captions.blocks = out;
}

function removeCaptionsForDeletedClips(doc: ProjectDocument, deletedIds: Set<string>): void {
  if (!doc.captions?.blocks || deletedIds.size === 0) return;
  doc.captions.blocks = doc.captions.blocks.filter(
    (blk) => !blk.clip_id || !deletedIds.has(blk.clip_id)
  );
}

function sortTrackClips(clips: Clip[]): Clip[] {
  return clips.sort((a, b) => {
    if (a.start_ms !== b.start_ms) return a.start_ms - b.start_ms;
    if (a.duration_ms !== b.duration_ms) return a.duration_ms - b.duration_ms;
    return compareStrings(a.id, b.id);
  });
}

function insertWithRipple(
  doc: ProjectDocument,
  trackIdx: number,
  newClip: Clip,
  downstreamFromMs: number,
  rippleShiftMs: number,
  idGen: IdGen
): void {
  const tr = doc.tracks[trackIdx];
  const clip = cloneClip(newClip);
  clip.track_id = tr.id;
  if (!clip.id) {
    clip.id = uniqueClipId(doc, "", "__opt_", idGen);
  }

  const updated: Clip[] = [];
  for (const ex of tr.clips) {
    if (ex.id === clip.id) continue;
    const moved = cloneClip(ex);
    if (rippleShiftMs !== 0 && moved.start_ms >= downstreamFromMs) {
      const oldS = moved.start_ms;
      const nextS = Math.max(0, oldS + rippleShiftMs);
      if (nextS !== oldS) {
        moved.start_ms = nextS;
        shiftCaptionsForClip(doc, moved.id, nextS - oldS);
      }
    }
    updated.push(moved);
  }
  updated.push(clip);

  updated.sort((a, b) => {
    if (a.start_ms !== b.start_ms) return a.start_ms - b.start_ms;
    if (a.id === clip.id && b.id !== clip.id) return -1;
    if (b.id === clip.id && a.id !== clip.id) return 1;
    return compareStrings(a.id, b.id);
  });

  for (let i = 1; i < updated.length; i++) {
    const prevEnd = updated[i - 1].start_ms + updated[i - 1].duration_ms;
    if (updated[i].start_ms < prevEnd) {
      const pushDelta = prevEnd - updated[i].start_ms;
      updated[i].start_ms = prevEnd;
      shiftCaptionsForClip(doc, updated[i].id, pushDelta);
    }
  }
  tr.clips = updated;
}

function insertWithOverwrite(
  doc: ProjectDocument,
  trackIdx: number,
  newClip: Clip,
  idGen: IdGen
): void {
  const tr = doc.tracks[trackIdx];
  const clip = cloneClip(newClip);
  clip.track_id = tr.id;
  if (!clip.id) {
    clip.id = uniqueClipId(doc, "", "__opt_", idGen);
  }
  const newStart = clip.start_ms;
  const newEnd = clip.start_ms + clip.duration_ms;
  const updated: Clip[] = [];

  for (const ex of tr.clips) {
    if (ex.id === clip.id) continue;
    const exStart = ex.start_ms;
    const exEnd = ex.start_ms + ex.duration_ms;

    if (exEnd <= newStart || exStart >= newEnd) {
      updated.push(ex);
      continue;
    }
    // Case 1: completely covered
    if (newStart <= exStart && newEnd >= exEnd) {
      removeCaptionsForDeletedClips(doc, new Set([ex.id]));
      continue;
    }
    // Case 2: interior split
    if (exStart < newStart && exEnd > newEnd) {
      const left = cloneClip(ex);
      left.duration_ms = newStart - exStart;
      const right = cloneClip(ex);
      right.id = uniqueClipId(doc, `${ex.id}-r`, "__opt_split_", idGen);
      right.start_ms = newEnd;
      right.duration_ms = exEnd - newEnd;
      if (!ex.freeze && (ex.kind === "video" || ex.kind === "audio")) {
        if (ex.reversed) {
          left.source_start_ms = mapTimelineOffsetToSourceMs(ex, newStart - exStart);
          right.source_start_ms = ex.source_start_ms;
        } else {
          right.source_start_ms = mapTimelineOffsetToSourceMs(ex, newEnd - exStart);
        }
      }
      delete right.link_id;
      delete right.transition_in;
      setClipKeyframes(left, shiftKeyframesForTrim(ex.keyframes, 0, left.duration_ms));
      setClipKeyframes(
        right,
        shiftKeyframesForTrim(ex.keyframes, newEnd - exStart, right.duration_ms)
      );
      updated.push(left, right);
      splitCaptionsForClip(doc, ex.id, right.id, newStart, idGen);
      clampCaptionsForClip(doc, left.id, left.start_ms, left.start_ms + left.duration_ms);
      clampCaptionsForClip(doc, right.id, right.start_ms, right.start_ms + right.duration_ms);
      continue;
    }
    // Case 3: left clip's tail occluded
    if (exStart < newStart && exEnd > newStart) {
      const left = cloneClip(ex);
      left.duration_ms = newStart - exStart;
      if (!ex.freeze && (ex.kind === "video" || ex.kind === "audio") && ex.reversed) {
        left.source_start_ms = mapTimelineOffsetToSourceMs(ex, newStart - exStart);
      }
      setClipKeyframes(left, shiftKeyframesForTrim(ex.keyframes, 0, left.duration_ms));
      updated.push(left);
      clampCaptionsForClip(doc, left.id, left.start_ms, left.start_ms + left.duration_ms);
      continue;
    }
    // Case 4: right clip's head occluded
    if (exStart >= newStart && exEnd > newEnd) {
      const right = cloneClip(ex);
      const trimLeft = newEnd - exStart;
      right.start_ms = newEnd;
      right.duration_ms = exEnd - newEnd;
      if (!ex.freeze && (ex.kind === "video" || ex.kind === "audio") && !ex.reversed) {
        right.source_start_ms = mapTimelineOffsetToSourceMs(ex, trimLeft);
      }
      setClipKeyframes(right, shiftKeyframesForTrim(ex.keyframes, trimLeft, right.duration_ms));
      updated.push(right);
      clampCaptionsForClip(doc, right.id, right.start_ms, right.start_ms + right.duration_ms);
    }
  }

  updated.push(clip);
  tr.clips = sortTrackClips(updated);
}

function buildLinkedAudioClip(
  doc: ProjectDocument,
  trackId: string,
  src: Clip,
  linkId: string,
  idGen: IdGen
): Clip {
  return {
    id: uniqueClipId(doc, `${src.id}-aud`, "__opt_aud_", idGen),
    track_id: trackId,
    kind: "audio",
    ...(src.media_id ? { media_id: src.media_id } : {}),
    ...(src.asset_id ? { asset_id: src.asset_id } : {}),
    ...(src.media_path ? { media_path: src.media_path } : {}),
    ...(src.shot_id ? { shot_id: src.shot_id } : {}),
    name: src.name,
    start_ms: src.start_ms,
    duration_ms: src.duration_ms,
    ...(src.source_start_ms != null ? { source_start_ms: src.source_start_ms } : {}),
    ...(src.source_dur_ms != null ? { source_dur_ms: src.source_dur_ms } : {}),
    link_id: linkId,
    ...(src.gain_db != null ? { gain_db: src.gain_db } : {}),
    ...(src.freeze ? { freeze: src.freeze } : {}),
    ...(src.reversed ? { reversed: src.reversed } : {}),
    ...(src.speed != null ? { speed: src.speed } : {}),
    ...(src.speed_ramp ? { speed_ramp: cloneSpeedRamp(src.speed_ramp) } : {}),
    ...(src.fade_in_ms != null ? { fade_in_ms: src.fade_in_ms } : {}),
    ...(src.fade_out_ms != null ? { fade_out_ms: src.fade_out_ms } : {}),
    ...(src.fade_in_curve ? { fade_in_curve: src.fade_in_curve } : {}),
    ...(src.fade_out_curve ? { fade_out_curve: src.fade_out_curve } : {}),
  };
}

function normalizeMediaFolders(
  folders: readonly string[] | undefined,
  mediaBin: readonly MediaItem[]
): string[] | undefined {
  const seen = new Set<string>();
  const out: string[] = [];
  const add = (raw: string | undefined) => {
    const trimmed = (raw ?? "").trim();
    if (!trimmed || seen.has(trimmed)) return;
    seen.add(trimmed);
    out.push(trimmed);
  };
  for (const f of folders ?? []) add(f);
  for (const m of mediaBin) add(m.folder);
  out.sort(compareStrings);
  return out.length > 0 ? out : undefined;
}

function normalizeTrackClips(track: Track): void {
  sortTrackClips(track.clips);
  for (let i = 1; i < track.clips.length; i++) {
    const prev = track.clips[i - 1];
    const cur = track.clips[i];
    const prevEnd = prev.start_ms + prev.duration_ms;
    const overlap = prevEnd - cur.start_ms;
    if (overlap > 0 && overlap <= 1) {
      cur.start_ms = prevEnd;
    }
  }
}

function applyAddClip(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const toAdd = [...(op.clips ?? []), ...(op.clip ? [op.clip] : [])];
  for (const rawClip of toAdd) {
    const cl = cloneClip(rawClip);
    cl.id = uniqueClipId(work, cl.id, "__opt_", idGen);
    if (!cl.kind) continue;

    const targetTrackId = (op.track_id ?? "").trim() || (cl.track_id ?? "").trim();
    let ti: number;
    if (targetTrackId) {
      ti = findTrackIdx(work, targetTrackId);
      if (ti < 0 || work.tracks[ti].locked) continue;
      if (!trackAllowsClip(work.tracks[ti].kind, cl.kind)) continue;
    } else {
      const wantKind: EditorTrackKind = cl.kind === "audio" ? "audio" : "video";
      ti = firstUnlockedTrackIdx(work, wantKind);
      if (ti < 0) {
        if (wantKind === "audio") {
          ti = ensureUnlockedAudioTrack(work);
        }
        if (ti < 0) continue;
      }
    }

    let shouldCreateLinkedAudio =
      Boolean(op.linked_audio) &&
      cl.kind === "video" &&
      Boolean(cl.media_path || cl.asset_id || cl.media_id);
    if (shouldCreateLinkedAudio) {
      const item = findMediaItemForClip(work, cl);
      if (item && item.has_audio === false) {
        shouldCreateLinkedAudio = false;
      }
    }
    if (shouldCreateLinkedAudio) {
      const ati = ensureUnlockedAudioTrack(work);
      if (ati >= 0) {
        const linkId = cl.link_id || idGen.next("__opt_link_");
        cl.link_id = linkId;
        cl.muted = true;
        const audioClip = buildLinkedAudioClip(work, work.tracks[ati].id, cl, linkId, idGen);
        insertWithOverwrite(work, ti, cl, idGen);
        insertWithOverwrite(work, ati, audioClip, idGen);
        continue;
      }
    }
    insertWithOverwrite(work, ti, cl, idGen);
  }
}

function applyMoveClip(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const clipId = (op.clip_id ?? "").trim();
  const loc = findClipLocation(work, clipId);
  if (!loc || work.tracks[loc.trackIdx].locked) return;

  const cl = cloneClip(work.tracks[loc.trackIdx].clips[loc.clipIdx]);
  const oldStart = cl.start_ms;
  const newStart = op.start_ms != null ? op.start_ms : oldStart + (op.delta_ms ?? 0);
  if (newStart < 0) return;
  const delta = newStart - oldStart;

  let destTrackIdx = loc.trackIdx;
  const dstId = (op.target_track_id ?? "").trim();
  if (dstId && dstId !== work.tracks[loc.trackIdx].id) {
    destTrackIdx = findTrackIdx(work, dstId);
    if (
      destTrackIdx < 0 ||
      work.tracks[destTrackIdx].locked ||
      !trackAllowsClip(work.tracks[destTrackIdx].kind, cl.kind)
    ) {
      return;
    }
  }

  const linkedUpdates: { trackIdx: number; clip: Clip }[] = [];
  if (shouldAffectLinked(op) && cl.link_id) {
    for (const pLoc of findLinkedLocations(work, cl.link_id, cl.id)) {
      if (work.tracks[pLoc.trackIdx].locked) return;
      const partner = cloneClip(work.tracks[pLoc.trackIdx].clips[pLoc.clipIdx]);
      if (partner.start_ms + delta < 0) return;
      partner.start_ms += delta;
      linkedUpdates.push({ trackIdx: pLoc.trackIdx, clip: partner });
    }
  }
  if (op.unlink) {
    delete cl.link_id;
  }

  const oldDur = cl.duration_ms;
  work.tracks[loc.trackIdx].clips.splice(loc.clipIdx, 1);
  cl.start_ms = newStart;

  if (op.ripple) {
    if (destTrackIdx === loc.trackIdx) {
      insertWithRipple(work, destTrackIdx, cl, oldStart + oldDur, delta, idGen);
    } else {
      for (const ex of work.tracks[loc.trackIdx].clips) {
        if (ex.start_ms >= oldStart + oldDur) {
          const oldS = ex.start_ms;
          const nextS = Math.max(0, oldS - oldDur);
          if (nextS !== oldS) {
            ex.start_ms = nextS;
            shiftCaptionsForClip(work, ex.id, nextS - oldS);
          }
        }
      }
      insertWithRipple(work, destTrackIdx, cl, newStart, cl.duration_ms, idGen);
    }
  } else {
    insertWithOverwrite(work, destTrackIdx, cl, idGen);
  }
  shiftCaptionsForClip(work, cl.id, delta);

  for (const lu of linkedUpdates) {
    const curLoc = findClipLocation(work, lu.clip.id);
    const oldPartnerStart = curLoc
      ? work.tracks[curLoc.trackIdx].clips[curLoc.clipIdx].start_ms
      : lu.clip.start_ms - delta;
    if (curLoc) {
      work.tracks[curLoc.trackIdx].clips.splice(curLoc.clipIdx, 1);
    }
    if (op.ripple) {
      insertWithRipple(
        work,
        lu.trackIdx,
        lu.clip,
        oldPartnerStart + lu.clip.duration_ms,
        delta,
        idGen
      );
    } else {
      insertWithOverwrite(work, lu.trackIdx, lu.clip, idGen);
    }
    shiftCaptionsForClip(work, lu.clip.id, delta);
  }
}

function applyTrimClip(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const clipId = (op.clip_id ?? "").trim();
  const loc = findClipLocation(work, clipId);
  if (!loc || work.tracks[loc.trackIdx].locked) return;

  const cl = cloneClip(work.tracks[loc.trackIdx].clips[loc.clipIdx]);
  const oldStart = cl.start_ms;
  const oldDur = cl.duration_ms;
  const oldSrcStart = cl.source_start_ms ?? 0;

  const newStart = op.start_ms != null ? op.start_ms : oldStart;
  if (newStart < 0) return;
  const newDur =
    op.duration_ms != null
      ? op.duration_ms
      : op.start_ms != null
        ? oldStart + oldDur - newStart
        : oldDur;
  const newSrcStart =
    op.source_start_ms != null
      ? op.source_start_ms
      : computeTrimmedSourceStartMs(cl, newStart, newDur);
  if (!validateClipSourceBounds(cl, newSrcStart, newDur)) return;

  const linkedUpdates: { trackIdx: number; clip: Clip }[] = [];
  if (shouldAffectLinked(op) && cl.link_id) {
    const startDelta = newStart - oldStart;
    const durDelta = newDur - oldDur;
    const srcDelta = newSrcStart - oldSrcStart;
    for (const pLoc of findLinkedLocations(work, cl.link_id, cl.id)) {
      if (work.tracks[pLoc.trackIdx].locked) return;
      const partner = cloneClip(work.tracks[pLoc.trackIdx].clips[pLoc.clipIdx]);
      const pStart = partner.start_ms + startDelta;
      const pDur = partner.duration_ms + durDelta;
      const pSrc =
        op.source_start_ms != null
          ? !partner.freeze && (partner.kind === "video" || partner.kind === "audio")
            ? (partner.source_start_ms ?? 0) + srcDelta
            : (partner.source_start_ms ?? 0)
          : computeTrimmedSourceStartMs(partner, pStart, pDur);
      if (pStart < 0 || !validateClipSourceBounds(partner, pSrc, pDur)) return;
      partner.start_ms = pStart;
      partner.duration_ms = pDur;
      partner.source_start_ms = pSrc;
      setClipKeyframes(partner, shiftKeyframesForTrim(partner.keyframes, startDelta, pDur));
      linkedUpdates.push({ trackIdx: pLoc.trackIdx, clip: partner });
    }
  }
  if (op.unlink) {
    delete cl.link_id;
  }
  setClipKeyframes(cl, shiftKeyframesForTrim(cl.keyframes, newStart - oldStart, newDur));

  if (op.ripple) {
    let trimmedStart = newStart;
    if (op.start_ms != null && newStart > oldStart && newDur < oldDur) {
      trimmedStart = oldStart;
    }
    const oldEnd = oldStart + oldDur;
    const endDelta = trimmedStart + newDur - oldEnd;
    work.tracks[loc.trackIdx].clips.splice(loc.clipIdx, 1);
    cl.start_ms = trimmedStart;
    cl.duration_ms = newDur;
    cl.source_start_ms = newSrcStart;
    insertWithRipple(work, loc.trackIdx, cl, oldEnd, endDelta, idGen);
    if (trimmedStart !== oldStart) {
      shiftCaptionsForClip(work, cl.id, trimmedStart - oldStart);
    }
    clampCaptionsForClip(work, cl.id, cl.start_ms, cl.start_ms + cl.duration_ms);

    for (const lu of linkedUpdates) {
      const curLoc = findClipLocation(work, lu.clip.id);
      let pOldStart = lu.clip.start_ms;
      let pOldDur = lu.clip.duration_ms;
      if (curLoc) {
        const existing = work.tracks[curLoc.trackIdx].clips[curLoc.clipIdx];
        pOldStart = existing.start_ms;
        pOldDur = existing.duration_ms;
        work.tracks[curLoc.trackIdx].clips.splice(curLoc.clipIdx, 1);
      }
      if (op.start_ms != null && lu.clip.start_ms > pOldStart && lu.clip.duration_ms < pOldDur) {
        lu.clip.start_ms = pOldStart;
      }
      const pOldEnd = pOldStart + pOldDur;
      const pEndDelta = lu.clip.start_ms + lu.clip.duration_ms - pOldEnd;
      insertWithRipple(work, lu.trackIdx, lu.clip, pOldEnd, pEndDelta, idGen);
      if (lu.clip.start_ms !== pOldStart) {
        shiftCaptionsForClip(work, lu.clip.id, lu.clip.start_ms - pOldStart);
      }
      clampCaptionsForClip(
        work,
        lu.clip.id,
        lu.clip.start_ms,
        lu.clip.start_ms + lu.clip.duration_ms
      );
    }
  } else {
    work.tracks[loc.trackIdx].clips.splice(loc.clipIdx, 1);
    cl.start_ms = newStart;
    cl.duration_ms = newDur;
    cl.source_start_ms = newSrcStart;
    insertWithOverwrite(work, loc.trackIdx, cl, idGen);
    clampCaptionsForClip(work, cl.id, cl.start_ms, cl.start_ms + cl.duration_ms);

    for (const lu of linkedUpdates) {
      const curLoc = findClipLocation(work, lu.clip.id);
      if (curLoc) {
        work.tracks[curLoc.trackIdx].clips.splice(curLoc.clipIdx, 1);
      }
      insertWithOverwrite(work, lu.trackIdx, lu.clip, idGen);
      clampCaptionsForClip(
        work,
        lu.clip.id,
        lu.clip.start_ms,
        lu.clip.start_ms + lu.clip.duration_ms
      );
    }
  }
}

function applyRollEdit(work: ProjectDocument, op: EditOp): void {
  const leftId = (op.left_clip_id ?? "").trim();
  const rightId = (op.right_clip_id ?? "").trim();
  if (!leftId || !rightId || leftId === rightId) return;

  const lLoc = findClipLocation(work, leftId);
  const rLoc = findClipLocation(work, rightId);
  if (!lLoc || !rLoc || lLoc.trackIdx !== rLoc.trackIdx) return;
  if (work.tracks[lLoc.trackIdx].locked) return;

  const left = work.tracks[lLoc.trackIdx].clips[lLoc.clipIdx];
  const right = work.tracks[rLoc.trackIdx].clips[rLoc.clipIdx];
  const gap = right.start_ms - (left.start_ms + left.duration_ms);
  if (gap < -1 || gap > 1) return;

  const pairs: { trackIdx: number; leftIdx: number; rightIdx: number }[] = [
    { trackIdx: lLoc.trackIdx, leftIdx: lLoc.clipIdx, rightIdx: rLoc.clipIdx },
  ];
  if (shouldAffectLinked(op) && left.link_id && right.link_id) {
    const lPartners = findLinkedLocations(work, left.link_id, left.id);
    const rPartners = findLinkedLocations(work, right.link_id, right.id);
    for (const pl of lPartners) {
      for (const pr of rPartners) {
        if (
          pl.trackIdx !== pr.trackIdx ||
          pl.trackIdx === lLoc.trackIdx ||
          pl.clipIdx === pr.clipIdx
        ) {
          continue;
        }
        const pTrack = work.tracks[pl.trackIdx];
        const pLeft = pTrack.clips[pl.clipIdx];
        const pRight = pTrack.clips[pr.clipIdx];
        const pGap = pRight.start_ms - (pLeft.start_ms + pLeft.duration_ms);
        if (pGap < -1 || pGap > 1) continue;
        if (pTrack.locked) return;
        pairs.push({ trackIdx: pl.trackIdx, leftIdx: pl.clipIdx, rightIdx: pr.clipIdx });
      }
    }
  }

  if (op.unlink) {
    delete left.link_id;
    delete right.link_id;
  }

  const pairClips: RollClipPair[] = pairs.map((p) => ({
    left: work.tracks[p.trackIdx].clips[p.leftIdx],
    right: work.tracks[p.trackIdx].clips[p.rightIdx],
  }));
  const delta = clampRollPairListDeltaMs(pairClips, op.delta_ms ?? 0);
  if (delta === 0) return;

  for (const p of pairs) {
    const leftPtr = work.tracks[p.trackIdx].clips[p.leftIdx];
    const rightPtr = work.tracks[p.trackIdx].clips[p.rightIdx];
    const leftOrig = cloneClip(leftPtr);
    const rightOrig = cloneClip(rightPtr);

    const newLeftDur = leftOrig.duration_ms + delta;
    const newLeftSrc = computeTrimmedSourceStartMs(leftOrig, leftOrig.start_ms, newLeftDur);
    const newRightStart = rightOrig.start_ms + delta;
    const newRightDur = rightOrig.duration_ms - delta;
    const newRightSrc = computeTrimmedSourceStartMs(rightOrig, newRightStart, newRightDur);

    leftPtr.duration_ms = newLeftDur;
    leftPtr.source_start_ms = newLeftSrc;
    setClipKeyframes(leftPtr, shiftKeyframesForTrim(leftOrig.keyframes, 0, newLeftDur));

    rightPtr.start_ms = newRightStart;
    rightPtr.duration_ms = newRightDur;
    rightPtr.source_start_ms = newRightSrc;
    setClipKeyframes(rightPtr, shiftKeyframesForTrim(rightOrig.keyframes, delta, newRightDur));

    clampCaptionsForClip(
      work,
      leftPtr.id,
      leftPtr.start_ms,
      leftPtr.start_ms + leftPtr.duration_ms
    );
    clampCaptionsForClip(
      work,
      rightPtr.id,
      rightPtr.start_ms,
      rightPtr.start_ms + rightPtr.duration_ms
    );
  }
}

function applySplitClip(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const clipId = (op.clip_id ?? "").trim();
  if (op.split_time_ms == null) return;
  const splitMs = op.split_time_ms;
  const loc = findClipLocation(work, clipId);
  if (!loc || work.tracks[loc.trackIdx].locked) return;

  const orig = work.tracks[loc.trackIdx].clips[loc.clipIdx];
  if (splitMs <= orig.start_ms || splitMs >= orig.start_ms + orig.duration_ms) return;

  const affectLinked = shouldAffectLinked(op) && Boolean(orig.link_id);
  const newRightLinkId = affectLinked ? idGen.next("__opt_link_") : "";

  const partnerTargets: { trackIdx: number; clipId: string }[] = [];
  if (affectLinked) {
    for (const pLoc of findLinkedLocations(work, orig.link_id, orig.id)) {
      if (work.tracks[pLoc.trackIdx].locked) return;
      partnerTargets.push({
        trackIdx: pLoc.trackIdx,
        clipId: work.tracks[pLoc.trackIdx].clips[pLoc.clipIdx].id,
      });
    }
  }

  const splitOne = (trackIdx: number, targetClipId: string, rightLink: string) => {
    const found = findClipLocation(work, targetClipId);
    if (!found) return;
    const c = work.tracks[trackIdx].clips[found.clipIdx];
    if (splitMs <= c.start_ms || splitMs >= c.start_ms + c.duration_ms) return;

    const leftDur = splitMs - c.start_ms;
    const rightDur = c.start_ms + c.duration_ms - splitMs;

    const left = cloneClip(c);
    left.duration_ms = leftDur;
    if (op.unlink) {
      delete left.link_id;
    }

    const right = cloneClip(c);
    right.id = uniqueClipId(work, "", "__opt_split_", idGen);
    right.start_ms = splitMs;
    right.duration_ms = rightDur;
    if (rightLink) {
      right.link_id = rightLink;
    } else {
      delete right.link_id;
    }
    delete right.transition_in;

    if (!c.freeze && (c.kind === "video" || c.kind === "audio")) {
      const splitSrc = mapTimelineOffsetToSourceMs(c, leftDur);
      if (c.reversed) {
        left.source_start_ms = splitSrc;
        right.source_start_ms = c.source_start_ms ?? 0;
      } else {
        right.source_start_ms = splitSrc;
      }
    }

    const { left: leftKfs, right: rightKfs } = sliceKeyframesForSplit(c.keyframes, leftDur);
    setClipKeyframes(left, leftKfs);
    setClipKeyframes(right, rightKfs);

    work.tracks[trackIdx].clips[found.clipIdx] = left;
    work.tracks[trackIdx].clips.push(right);
    sortTrackClips(work.tracks[trackIdx].clips);
    splitCaptionsForClip(work, left.id, right.id, splitMs, idGen);
  };

  splitOne(loc.trackIdx, orig.id, newRightLinkId);
  for (const pt of partnerTargets) {
    splitOne(pt.trackIdx, pt.clipId, newRightLinkId);
  }
}

function applyDeleteClips(work: ProjectDocument, op: EditOp): void {
  const targetSet = new Set<string>();
  if (op.clip_id?.trim()) targetSet.add(op.clip_id.trim());
  for (const cid of op.clip_ids ?? []) {
    if (cid.trim()) targetSet.add(cid.trim());
  }
  if (targetSet.size === 0) return;

  if (shouldAffectLinked(op)) {
    const linkIds: string[] = [];
    for (const tr of work.tracks) {
      for (const cl of tr.clips) {
        if (targetSet.has(cl.id) && cl.link_id) linkIds.push(cl.link_id);
      }
    }
    if (linkIds.length > 0) {
      const linkSet = new Set(linkIds);
      for (const tr of work.tracks) {
        for (const cl of tr.clips) {
          if (cl.link_id && linkSet.has(cl.link_id)) targetSet.add(cl.id);
        }
      }
    }
  }

  // Validate no targeted clip sits on a locked track before mutating.
  for (const tr of work.tracks) {
    if (tr.locked && tr.clips.some((cl) => targetSet.has(cl.id))) {
      return;
    }
  }

  for (const tr of work.tracks) {
    const deletedSpans: Clip[] = [];
    const kept: Clip[] = [];
    for (const cl of tr.clips) {
      if (targetSet.has(cl.id)) {
        deletedSpans.push(cl);
      } else {
        kept.push(cl);
      }
    }
    if (deletedSpans.length === 0) continue;
    if (op.ripple) {
      deletedSpans.sort((a, b) => b.start_ms - a.start_ms);
      for (const del of deletedSpans) {
        for (const k of kept) {
          if (k.start_ms > del.start_ms) {
            const oldStart = k.start_ms;
            const newStart = Math.max(0, oldStart - del.duration_ms);
            k.start_ms = newStart;
            shiftCaptionsForClip(work, k.id, newStart - oldStart);
          }
        }
      }
    }
    tr.clips = kept;
  }
  removeCaptionsForDeletedClips(work, targetSet);
}

function applyDuplicateClip(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const clipId = (op.clip_id ?? "").trim();
  const loc = findClipLocation(work, clipId);
  if (!loc || work.tracks[loc.trackIdx].locked) return;

  const orig = work.tracks[loc.trackIdx].clips[loc.clipIdx];
  const dupStart = op.start_ms != null ? op.start_ms : orig.start_ms + orig.duration_ms;
  if (dupStart < 0) return;
  const delta = dupStart - orig.start_ms;

  const affectLinked = shouldAffectLinked(op) && Boolean(orig.link_id);
  const newLink = affectLinked ? idGen.next("__opt_link_") : "";
  const partners: { trackIdx: number; clip: Clip }[] = [];

  if (affectLinked) {
    for (const pLoc of findLinkedLocations(work, orig.link_id, orig.id)) {
      if (work.tracks[pLoc.trackIdx].locked) return;
      const p = cloneClip(work.tracks[pLoc.trackIdx].clips[pLoc.clipIdx]);
      if (p.start_ms + delta < 0) return;
      p.id = uniqueClipId(work, `${p.id}-copy`, "__opt_dup_", idGen);
      p.start_ms += delta;
      p.link_id = newLink;
      partners.push({ trackIdx: pLoc.trackIdx, clip: p });
    }
  }

  const dup = cloneClip(orig);
  dup.id = uniqueClipId(work, `${orig.id}-copy`, "__opt_dup_", idGen);
  dup.start_ms = dupStart;
  if (newLink) {
    dup.link_id = newLink;
  } else {
    delete dup.link_id;
  }

  insertWithOverwrite(work, loc.trackIdx, dup, idGen);
  for (const pt of partners) {
    insertWithOverwrite(work, pt.trackIdx, pt.clip, idGen);
  }
}

function applyUpdateClip(work: ProjectDocument, op: EditOp): void {
  const targetIds: string[] = [];
  if (op.clip_id?.trim()) targetIds.push(op.clip_id.trim());
  for (const cid of op.clip_ids ?? []) {
    if (cid.trim()) targetIds.push(cid.trim());
  }
  for (const cid of targetIds) {
    const loc = findClipLocation(work, cid);
    if (!loc || work.tracks[loc.trackIdx].locked) continue;
    const cl = work.tracks[loc.trackIdx].clips[loc.clipIdx];

    if (op.name !== undefined) cl.name = op.name.trim();
    if (op.gain_db !== undefined) cl.gain_db = op.gain_db;
    if (op.muted !== undefined) cl.muted = op.muted;
    if (op.opacity !== undefined) cl.opacity = op.opacity;
    if (op.freeze !== undefined) cl.freeze = op.freeze;
    if (op.reversed !== undefined) cl.reversed = op.reversed;
    if (op.solid_color !== undefined) cl.solid_color = op.solid_color.trim();
    if (op.text_style !== undefined) cl.text_style = cloneTextStyle(op.text_style);
    if (op.speed !== undefined) cl.speed = op.speed;
    if (op.clear_speed_ramp) {
      delete cl.speed_ramp;
    } else if (op.speed_ramp !== undefined) {
      cl.speed_ramp = cloneSpeedRamp(op.speed_ramp);
    }
    if (op.fade_in_ms !== undefined) cl.fade_in_ms = Math.max(0, op.fade_in_ms);
    if (op.fade_out_ms !== undefined) cl.fade_out_ms = Math.max(0, op.fade_out_ms);
    if (op.fade_in_curve !== undefined) cl.fade_in_curve = op.fade_in_curve;
    if (op.fade_out_curve !== undefined) cl.fade_out_curve = op.fade_out_curve;
    if (op.clear_grade) {
      delete cl.grade;
    } else if (op.grade !== undefined) {
      cl.grade = cloneGrade(op.grade);
    }
    if (op.clear_transform) {
      delete cl.transform;
    } else if (op.transform !== undefined) {
      cl.transform = cloneTransform(op.transform);
    }
    if (op.clear_transition_in) {
      delete cl.transition_in;
    } else if (op.transition_in !== undefined) {
      cl.transition_in = { ...op.transition_in };
    }
    if (op.captioned !== undefined) cl.captioned = op.captioned;
    if (op.unlink) delete cl.link_id;

    if (
      op.speed !== undefined ||
      op.speed_ramp !== undefined ||
      op.clear_speed_ramp ||
      op.freeze !== undefined ||
      op.reversed !== undefined
    ) {
      const maxDur = clampClipDurationToSource(cl);
      if (maxDur > 0 && maxDur < cl.duration_ms) {
        cl.duration_ms = maxDur;
        setClipKeyframes(cl, shiftKeyframesForTrim(cl.keyframes, 0, maxDur));
        clampCaptionsForClip(work, cl.id, cl.start_ms, cl.start_ms + cl.duration_ms);
      }
    }

    if (op.clear_keyframes) {
      delete cl.keyframes;
    } else if (op.keyframes !== undefined) {
      setClipKeyframes(cl, normalizeKeyframeTracks(op.keyframes, cl.kind, cl.duration_ms));
    }
  }
}

function applyDetachAudio(work: ProjectDocument, op: EditOp, idGen: IdGen): void {
  const clipId = (op.clip_id ?? "").trim();
  const loc = findClipLocation(work, clipId);
  if (!loc || work.tracks[loc.trackIdx].locked) return;
  const cl = work.tracks[loc.trackIdx].clips[loc.clipIdx];

  if (cl.link_id) {
    const lid = cl.link_id;
    for (const tr of work.tracks) {
      if (tr.locked && tr.clips.some((c) => c.link_id === lid)) return;
    }
    for (const tr of work.tracks) {
      for (const c of tr.clips) {
        if (c.link_id === lid) delete c.link_id;
      }
    }
    return;
  }

  if (cl.kind === "video" && !cl.muted) {
    const item = findMediaItemForClip(work, cl);
    if (item && item.has_audio === false) return;
    const ati = ensureUnlockedAudioTrack(work);
    if (ati < 0) return;
    const audioClip = buildLinkedAudioClip(work, work.tracks[ati].id, cl, "", idGen);
    cl.muted = true;
    insertWithOverwrite(work, ati, audioClip, idGen);
  }
}

function closeTrackGaps(work: ProjectDocument, trackIdx: number): void {
  let cursor = 0;
  for (const cl of work.tracks[trackIdx].clips) {
    const oldStart = cl.start_ms;
    if (oldStart !== cursor) {
      cl.start_ms = cursor;
      shiftCaptionsForClip(work, cl.id, cursor - oldStart);
    }
    cursor += cl.duration_ms;
  }
}

function applyManageMediaFolders(work: ProjectDocument, op: EditOp): void {
  const action = (op.folder_action ?? "").trim();
  const name = (op.folder_name ?? "").trim();
  const folders = work.media_folders ?? [];
  switch (action) {
    case "add": {
      if (!name) return;
      if (!folders.includes(name)) folders.push(name);
      work.media_folders = normalizeMediaFolders(folders, work.media_bin);
      break;
    }
    case "rename": {
      const newName = (op.new_folder_name ?? "").trim();
      if (!name || !newName) return;
      const renamedFolders = folders.map((f) => (f.trim() === name ? newName : f));
      for (const m of work.media_bin) {
        if ((m.folder ?? "").trim() === name) {
          m.folder = newName;
        }
      }
      work.media_folders = normalizeMediaFolders(renamedFolders, work.media_bin);
      break;
    }
    case "delete": {
      if (!name) return;
      const kept = folders.filter((f) => f.trim() !== name);
      for (const m of work.media_bin) {
        if ((m.folder ?? "").trim() === name) {
          delete m.folder;
        }
      }
      work.media_folders = normalizeMediaFolders(kept, work.media_bin);
      break;
    }
  }
}

/**
 * Purely applies an array of EditOp mutations onto a ProjectDocument clone for instant 0ms Optimistic UI.
 * Never mutates input doc or op payloads, and preserves doc.revision.
 */
export function applyOptimisticOps(doc: ProjectDocument, ops: readonly EditOp[]): ProjectDocument {
  if (!ops || ops.length === 0) {
    return cloneDocument(doc);
  }
  const work = cloneDocument(doc);
  let seq = 0;
  const idGen: IdGen = {
    next: (prefix: string) => `${prefix}${++seq}`,
  };

  for (const op of ops) {
    switch (op.op) {
      case "add_clip":
        applyAddClip(work, op, idGen);
        break;

      case "move_clip":
        applyMoveClip(work, op, idGen);
        break;

      case "trim_clip":
        applyTrimClip(work, op, idGen);
        break;

      case "roll_edit":
        applyRollEdit(work, op);
        break;

      case "split_clip":
        applySplitClip(work, op, idGen);
        break;

      case "delete_clips":
        applyDeleteClips(work, op);
        break;

      case "duplicate_clip":
        applyDuplicateClip(work, op, idGen);
        break;

      case "update_clip":
        applyUpdateClip(work, op);
        break;

      case "detach_audio":
        applyDetachAudio(work, op, idGen);
        break;

      case "close_gaps": {
        const tid = (op.track_id ?? "").trim();
        if (tid) {
          const ti = findTrackIdx(work, tid);
          if (ti >= 0 && !work.tracks[ti].locked) closeTrackGaps(work, ti);
        } else {
          for (let ti = 0; ti < work.tracks.length; ti++) {
            if (!work.tracks[ti].locked) closeTrackGaps(work, ti);
          }
        }
        break;
      }

      case "add_track": {
        if (op.track_kind !== "video" && op.track_kind !== "audio") break;
        const candId = (op.track_id ?? "").trim();
        const id =
          candId && findTrackIdx(work, candId) < 0 ? candId : nextTrackId(work, op.track_kind);
        const name = (op.track_name ?? "").trim() || nextTrackName(work, op.track_kind);
        const tr: Track = { id, kind: op.track_kind, name, clips: [] };
        if (op.track_kind === "video") {
          const firstAudioIdx = work.tracks.findIndex((t) => t.kind === "audio");
          if (firstAudioIdx >= 0) {
            work.tracks.splice(firstAudioIdx, 0, tr);
          } else {
            work.tracks.push(tr);
          }
        } else {
          work.tracks.push(tr);
        }
        break;
      }

      case "update_track": {
        const tid = (op.track_id ?? "").trim();
        const ti = findTrackIdx(work, tid);
        if (ti < 0) break;
        const tr = work.tracks[ti];
        if (op.track_name !== undefined) tr.name = op.track_name.trim();
        if (op.track_hidden !== undefined) tr.hidden = op.track_hidden;
        if (op.track_muted !== undefined) tr.muted = op.track_muted;
        if (op.track_solo !== undefined) tr.solo = op.track_solo;
        if (op.track_locked !== undefined) tr.locked = op.track_locked;
        if (op.track_gain_db !== undefined) tr.gain_db = op.track_gain_db;
        if (op.duck_under_track_id !== undefined) {
          const duId = op.duck_under_track_id.trim();
          if (!duId || (duId !== tr.id && findTrackIdx(work, duId) >= 0)) {
            tr.duck_under_track_id = duId;
            if (duId && (tr.duck_db == null || tr.duck_db === 0) && op.duck_db == null) {
              tr.duck_db = DEFAULT_DUCK_DB;
            }
          }
        }
        if (op.duck_db !== undefined) tr.duck_db = op.duck_db;
        break;
      }

      case "delete_track": {
        const tid = (op.track_id ?? "").trim();
        const ti = findTrackIdx(work, tid);
        if (ti < 0 || work.tracks[ti].locked || work.tracks.length <= 1) break;
        const deletedIds = new Set(work.tracks[ti].clips.map((c) => c.id));
        work.tracks.splice(ti, 1);
        removeCaptionsForDeletedClips(work, deletedIds);
        for (const tr of work.tracks) {
          if (tr.duck_under_track_id === tid) {
            tr.duck_under_track_id = "";
          }
        }
        break;
      }

      case "reorder_tracks": {
        const order = op.track_order ?? [];
        if (order.length !== work.tracks.length) break;
        const byId = new Map(work.tracks.map((tr) => [tr.id, tr]));
        const seen = new Set<string>();
        const reordered: Track[] = [];
        let valid = true;
        for (const id of order) {
          const tr = byId.get(id);
          if (!tr || seen.has(id)) {
            valid = false;
            break;
          }
          seen.add(id);
          reordered.push(tr);
        }
        if (valid) work.tracks = reordered;
        break;
      }

      case "add_marker": {
        if (!op.marker) break;
        const mk: Marker = {
          ...op.marker,
          id: op.marker.id.trim() || idGen.next("__opt_mk_"),
          name: op.marker.name.trim(),
          ...(op.marker.color ? { color: op.marker.color.trim() } : {}),
        };
        const idx = work.markers.findIndex((m) => m.id === mk.id);
        if (idx >= 0) {
          work.markers[idx] = mk;
        } else {
          work.markers.push(mk);
        }
        work.markers.sort((a, b) =>
          a.time_ms !== b.time_ms ? a.time_ms - b.time_ms : compareStrings(a.id, b.id)
        );
        break;
      }

      case "delete_marker": {
        const mid = (op.marker_id ?? "").trim();
        if (!mid) break;
        work.markers = work.markers.filter((m) => m.id !== mid);
        break;
      }

      case "set_in_out": {
        if (op.clear_in_out) {
          delete work.in_point_ms;
          delete work.out_point_ms;
        } else {
          if (op.in_point_ms !== undefined) {
            if (op.in_point_ms < 0) delete work.in_point_ms;
            else work.in_point_ms = op.in_point_ms;
          }
          if (op.out_point_ms !== undefined) {
            if (op.out_point_ms < 0) delete work.out_point_ms;
            else work.out_point_ms = op.out_point_ms;
          }
        }
        break;
      }

      case "update_sequence": {
        if (op.width !== undefined && op.width >= 64) work.width = op.width;
        if (op.height !== undefined && op.height >= 64) work.height = op.height;
        if (op.fps !== undefined && op.fps >= 1 && op.fps <= 120) work.fps = op.fps;
        break;
      }

      case "update_captions": {
        if (op.captions) {
          const nextCap = cloneCaptions(op.captions)!;
          nextCap.blocks = (nextCap.blocks ?? []).map((b) => ({
            ...b,
            id: b.id.trim() || idGen.next("__opt_cap_"),
          }));
          work.captions = nextCap;
          break;
        }
        if (!work.captions) {
          work.captions = { enabled: true };
        }
        if (op.captions_enabled !== undefined) work.captions.enabled = op.captions_enabled;
        if (op.caption_style !== undefined) work.captions.style = { ...op.caption_style };
        if (op.caption_blocks !== undefined) {
          work.captions.blocks = op.caption_blocks.map((b) => ({
            ...b,
            id: b.id.trim() || idGen.next("__opt_cap_"),
            ...(b.words ? { words: b.words.map((w) => ({ ...w })) } : {}),
          }));
        }
        break;
      }

      case "remove_media": {
        const mid = (op.media_id ?? "").trim();
        if (!mid) break;
        const used = work.tracks.some((tr) => tr.clips.some((cl) => cl.media_id === mid));
        if (!used) {
          work.media_bin = work.media_bin.filter((m) => m.id !== mid);
        }
        break;
      }

      case "update_media_meta": {
        const mid = (op.media_id ?? "").trim();
        const item = work.media_bin.find((m) => m.id === mid);
        if (!item) break;
        if (op.name !== undefined) item.name = op.name.trim();
        if (op.folder !== undefined) item.folder = op.folder.trim();
        if (op.notes !== undefined) item.notes = op.notes.trim();
        if (op.scene_tags !== undefined) item.scene_tags = [...op.scene_tags];
        if (op.beats_ready !== undefined) item.beats_ready = op.beats_ready;
        if (op.transcript_ready !== undefined) item.transcript_ready = op.transcript_ready;
        if (op.beats_path !== undefined) item.beats_path = op.beats_path.trim();
        if (op.transcript_path !== undefined) item.transcript_path = op.transcript_path.trim();
        if (op.bpm !== undefined) item.bpm = op.bpm;
        if (op.beat_count !== undefined) item.beat_count = op.beat_count;
        work.media_folders = normalizeMediaFolders(work.media_folders, work.media_bin);
        break;
      }

      case "manage_media_folders":
        applyManageMediaFolders(work, op);
        break;
    }
  }

  for (const tr of work.tracks) {
    normalizeTrackClips(tr);
  }
  const normalizedFolders = normalizeMediaFolders(work.media_folders, work.media_bin);
  if (normalizedFolders) {
    work.media_folders = normalizedFolders;
  } else {
    delete work.media_folders;
  }

  return work;
}
