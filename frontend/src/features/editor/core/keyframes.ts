import {
  EditorKeyframeEasingValues,
  EditorKeyframePropertyValues,
  type Clip,
  type EditorClipKind,
  type EditorKeyframeEasing,
  type EditorKeyframeProperty,
  type KeyframePoint,
  type KeyframeTrack,
} from "../../../contracts/generated";

export const MAX_KEYFRAMES_PER_PROPERTY = 64;
export const KEYFRAME_TIME_TOLERANCE_MS = 20;
export const MIN_GAIN_DB = -60;
export const MAX_GAIN_DB = 12;

export interface KeyframePropertyBounds {
  min: number;
  max: number;
  allowed: boolean;
}

export interface ClipAnimatedState {
  posX: number;
  posY: number;
  scale: number;
  rotation: number;
  opacity: number;
  gainDB: number;
  textPosX: number;
  textPosY: number;
  hasTrack: (prop: EditorKeyframeProperty) => boolean;
}

const VALID_PROPERTIES = new Set<string>(EditorKeyframePropertyValues);
const VALID_EASINGS = new Set<string>(EditorKeyframeEasingValues);

function clamp(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.max(min, Math.min(max, v));
}

function compareStringCanonical(a: string, b: string): number {
  if (a < b) return -1;
  if (a > b) return 1;
  return 0;
}

/** Returns allowed value bounds for prop on clipKind (matching Go internal/domain/editor/keyframes.go). */
export function getKeyframePropertyBounds(
  prop: EditorKeyframeProperty,
  clipKind?: EditorClipKind
): KeyframePropertyBounds {
  if (!VALID_PROPERTIES.has(prop)) {
    return { min: 0, max: 0, allowed: false };
  }
  if (clipKind === "audio") {
    return prop === "gain_db"
      ? { min: MIN_GAIN_DB, max: MAX_GAIN_DB, allowed: true }
      : { min: 0, max: 0, allowed: false };
  }
  if (clipKind === "text") {
    if (prop === "pos_x" || prop === "pos_y" || prop === "opacity") {
      return { min: 0, max: 1, allowed: true };
    }
    return { min: 0, max: 0, allowed: false };
  }
  switch (prop) {
    case "pos_x":
    case "pos_y":
      return { min: -2, max: 2, allowed: true };
    case "scale":
      return { min: 0.1, max: 8.0, allowed: true };
    case "rotation":
      return { min: -360, max: 360, allowed: true };
    case "opacity":
      return { min: 0, max: 1, allowed: true };
    case "gain_db":
      if (clipKind && clipKind !== "video") {
        return { min: 0, max: 0, allowed: false };
      }
      return { min: MIN_GAIN_DB, max: MAX_GAIN_DB, allowed: true };
    default:
      return { min: 0, max: 0, allowed: false };
  }
}

/** Deep-clones a KeyframeTrack array and each track's points. */
export function cloneKeyframeTracks(tracks: readonly KeyframeTrack[] | undefined): KeyframeTrack[] {
  if (!tracks || tracks.length === 0) return [];
  return tracks.map((tr) => ({
    property: tr.property,
    points: tr.points.map((pt) => ({ ...pt })),
  }));
}

function dedupKeyframePoints(pts: KeyframePoint[]): KeyframePoint[] {
  if (pts.length <= 1) return pts;
  const out: KeyframePoint[] = [];
  for (const pt of pts) {
    if (out.length > 0 && out[out.length - 1].time_ms === pt.time_ms) {
      out[out.length - 1] = pt;
      continue;
    }
    out.push(pt);
  }
  return out;
}

function prepareSortedKeyframePoints(pts: readonly KeyframePoint[]): KeyframePoint[] {
  if (pts.length === 0) return [];
  let sortedAndUnique = true;
  for (let i = 1; i < pts.length; i++) {
    if (pts[i].time_ms <= pts[i - 1].time_ms) {
      sortedAndUnique = false;
      break;
    }
  }
  if (sortedAndUnique) {
    return pts.map((pt) => ({ ...pt }));
  }
  const cp = pts.map((pt) => ({ ...pt })).sort((a, b) => a.time_ms - b.time_ms);
  return dedupKeyframePoints(cp);
}

function evalKeyframeSegmentAt(
  pts: readonly KeyframePoint[],
  tMs: number
): { value: number; easing?: EditorKeyframeEasing } {
  if (tMs <= pts[0].time_ms) {
    return { value: pts[0].value, easing: pts[0].easing };
  }
  const last = pts[pts.length - 1];
  if (tMs >= last.time_ms) {
    return { value: last.value, easing: last.easing };
  }
  for (let i = 1; i < pts.length; i++) {
    const p1 = pts[i];
    if (tMs === p1.time_ms) {
      return { value: p1.value, easing: p1.easing };
    }
    if (tMs < p1.time_ms) {
      const p0 = pts[i - 1];
      const span = p1.time_ms - p0.time_ms;
      if (span <= 0) {
        return { value: p1.value, easing: p1.easing };
      }
      if (p0.easing === "hold") {
        return { value: p0.value, easing: p0.easing };
      }
      const u = (tMs - p0.time_ms) / span;
      let factor: number;
      switch (p0.easing) {
        case "ease_in":
          factor = u * u;
          break;
        case "ease_out": {
          const inv = 1 - u;
          factor = 1 - inv * inv;
          break;
        }
        case "ease_in_out":
          factor = u * u * (3 - 2 * u);
          break;
        default: // "linear" or undefined
          factor = u;
          break;
      }
      return {
        value: p0.value + (p1.value - p0.value) * factor,
        easing: p0.easing,
      };
    }
  }
  return { value: last.value, easing: last.easing };
}

/** Evaluates a single property track at clip-local tMs, returning fallback when empty. */
export function evaluateKeyframeTrack(track: KeyframeTrack, tMs: number, fallback: number): number {
  const pts = prepareSortedKeyframePoints(track.points);
  if (pts.length === 0) return fallback;
  return evalKeyframeSegmentAt(pts, tMs).value;
}

/** Evaluates prop across tracks at clip-local tMs, reporting whether an active track was found. */
export function evaluateKeyframeProperty(
  tracks: readonly KeyframeTrack[] | undefined,
  prop: EditorKeyframeProperty,
  tMs: number,
  fallback: number
): { value: number; hasTrack: boolean } {
  if (!tracks || tracks.length === 0) {
    return { value: fallback, hasTrack: false };
  }
  for (const tr of tracks) {
    if (tr.property === prop && tr.points.length > 0) {
      return { value: evaluateKeyframeTrack(tr, tMs, fallback), hasTrack: true };
    }
  }
  return { value: fallback, hasTrack: false };
}

/** Evaluates static transform + legacy zoom_move baseline at clip-local offsetMs (without keyframes). */
export function evaluateBaseTransformWithZoomMove(
  clip: Pick<Clip, "duration_ms" | "transform">,
  offsetMs: number
): { scale: number; posX: number; posY: number; rotation: number } {
  const tr = clip.transform;
  let scale = tr?.scale && tr.scale > 0 ? tr.scale : 1;
  let posX = tr?.pos_x ?? 0;
  let posY = tr?.pos_y ?? 0;
  const rotation = tr?.rotation ?? 0;

  const zm = tr?.zoom_move;
  if (zm?.enabled) {
    const u = clip.duration_ms > 0 ? clamp(offsetMs / clip.duration_ms, 0, 1) : 0;
    const sScale = zm.start_scale && zm.start_scale > 0 ? zm.start_scale : 1;
    const eScale = zm.end_scale && zm.end_scale > 0 ? zm.end_scale : sScale;
    const sx = zm.start_x ?? 0;
    const ex = zm.end_x ?? sx;
    const sy = zm.start_y ?? 0;
    const ey = zm.end_y ?? sy;
    scale *= sScale + (eScale - sScale) * u;
    posX += sx + (ex - sx) * u;
    posY += sy + (ey - sy) * u;
  }
  return { scale, posX, posY, rotation };
}

/** Evaluates all animatable clip properties at clipTimeMs combining static values, zoom_move, and keyframes. */
export function evaluateClipAnimatedState(clip: Clip, clipTimeMs: number): ClipAnimatedState {
  const isText = clip.kind === "text";
  const baseTr = evaluateBaseTransformWithZoomMove(clip, clipTimeMs);

  const scaleRes = evaluateKeyframeProperty(clip.keyframes, "scale", clipTimeMs, baseTr.scale);
  const rotRes = evaluateKeyframeProperty(clip.keyframes, "rotation", clipTimeMs, baseTr.rotation);
  const opacityRes = evaluateKeyframeProperty(
    clip.keyframes,
    "opacity",
    clipTimeMs,
    clamp(clip.opacity ?? 1, 0, 1)
  );
  const gainRes = evaluateKeyframeProperty(
    clip.keyframes,
    "gain_db",
    clipTimeMs,
    clamp(clip.gain_db ?? 0, MIN_GAIN_DB, MAX_GAIN_DB)
  );

  const staticTextX = clip.text_style?.pos_x ?? 0.5;
  const staticTextY = clip.text_style?.pos_y ?? 0.85;
  let posX = baseTr.posX;
  let posY = baseTr.posY;
  let textPosX = staticTextX;
  let textPosY = staticTextY;

  if (isText) {
    const txRes = evaluateKeyframeProperty(clip.keyframes, "pos_x", clipTimeMs, staticTextX);
    const tyRes = evaluateKeyframeProperty(clip.keyframes, "pos_y", clipTimeMs, staticTextY);
    textPosX = clamp(txRes.value, 0, 1);
    textPosY = clamp(tyRes.value, 0, 1);
  } else {
    const pxRes = evaluateKeyframeProperty(clip.keyframes, "pos_x", clipTimeMs, baseTr.posX);
    const pyRes = evaluateKeyframeProperty(clip.keyframes, "pos_y", clipTimeMs, baseTr.posY);
    posX = clamp(pxRes.value, -2, 2);
    posY = clamp(pyRes.value, -2, 2);
  }

  return {
    posX,
    posY,
    scale: clamp(scaleRes.value, 0.1, 8.0),
    rotation: clamp(rotRes.value, -360, 360),
    opacity: clamp(opacityRes.value, 0, 1),
    gainDB: clamp(gainRes.value, MIN_GAIN_DB, MAX_GAIN_DB),
    textPosX,
    textPosY,
    hasTrack: (prop: EditorKeyframeProperty) =>
      Boolean(clip.keyframes?.some((tr) => tr.property === prop && tr.points.length > 0)),
  };
}

/** Normalizes, clamps, deduplicates, and canonically sorts keyframe tracks (matching Go validation). */
export function normalizeKeyframeTracks(
  tracks: readonly KeyframeTrack[] | undefined,
  clipKind: EditorClipKind,
  durationMs: number
): KeyframeTrack[] {
  if (!tracks || tracks.length === 0 || durationMs < 0) return [];
  const dur = Math.max(0, Math.round(durationMs));
  const byProp = new Map<EditorKeyframeProperty, KeyframePoint[]>();

  for (const rawTrack of tracks) {
    const prop = rawTrack.property;
    const bounds = getKeyframePropertyBounds(prop, clipKind);
    if (!bounds.allowed) continue;
    const bucket = byProp.get(prop) ?? [];
    for (const rawPt of rawTrack.points) {
      if (!Number.isFinite(rawPt.value)) continue;
      const easing = rawPt.easing && VALID_EASINGS.has(rawPt.easing) ? rawPt.easing : undefined;
      const tMs = clamp(Math.round(rawPt.time_ms), 0, dur);
      const val = clamp(rawPt.value, bounds.min, bounds.max);
      bucket.push(easing ? { time_ms: tMs, value: val, easing } : { time_ms: tMs, value: val });
    }
    byProp.set(prop, bucket);
  }

  const out: KeyframeTrack[] = [];
  for (const [prop, rawPts] of byProp.entries()) {
    if (rawPts.length === 0) continue;
    const sorted = rawPts.sort((a, b) => a.time_ms - b.time_ms);
    const deduped = dedupKeyframePoints(sorted).slice(0, MAX_KEYFRAMES_PER_PROPERTY);
    if (deduped.length > 0) {
      out.push({ property: prop, points: deduped });
    }
  }
  out.sort((a, b) => compareStringCanonical(a.property, b.property));
  return out;
}

/** Inserts or updates a keyframe point within 20ms tolerance, keeping points sorted and capped at 64. */
export function upsertKeyframePoint(
  tracks: readonly KeyframeTrack[] | undefined,
  prop: EditorKeyframeProperty,
  timeMs: number,
  value: number,
  easing?: EditorKeyframeEasing,
  durationMs?: number,
  clipKind?: EditorClipKind
): KeyframeTrack[] {
  const bounds = getKeyframePropertyBounds(prop, clipKind);
  if (!bounds.allowed) return cloneKeyframeTracks(tracks);

  const safeTime = Math.round(Number.isFinite(timeMs) ? timeMs : 0);
  const clampedTime =
    durationMs != null && Number.isFinite(durationMs) && durationMs >= 0
      ? clamp(safeTime, 0, Math.round(durationMs))
      : Math.max(0, safeTime);
  const clampedValue = clamp(Number.isFinite(value) ? value : bounds.min, bounds.min, bounds.max);
  const safeEasing = easing && VALID_EASINGS.has(easing) ? easing : undefined;

  const out = cloneKeyframeTracks(tracks);
  const targetIdx = out.findIndex((tr) => tr.property === prop);
  if (targetIdx < 0) {
    out.push({
      property: prop,
      points: [{ time_ms: clampedTime, value: clampedValue, easing: safeEasing ?? "linear" }],
    });
    out.sort((a, b) => compareStringCanonical(a.property, b.property));
    return out;
  }

  const pts = prepareSortedKeyframePoints(out[targetIdx].points);
  let bestIdx = -1;
  let bestDist = KEYFRAME_TIME_TOLERANCE_MS + 1;
  for (let i = 0; i < pts.length; i++) {
    const dist = Math.abs(pts[i].time_ms - clampedTime);
    if (dist <= KEYFRAME_TIME_TOLERANCE_MS && dist < bestDist) {
      bestDist = dist;
      bestIdx = i;
    }
  }

  if (bestIdx >= 0) {
    pts[bestIdx] = {
      time_ms: pts[bestIdx].time_ms,
      value: clampedValue,
      easing: safeEasing ?? pts[bestIdx].easing ?? "linear",
    };
  } else {
    if (pts.length >= MAX_KEYFRAMES_PER_PROPERTY) {
      return cloneKeyframeTracks(tracks);
    }
    pts.push({
      time_ms: clampedTime,
      value: clampedValue,
      easing: safeEasing ?? "linear",
    });
    pts.sort((a, b) => a.time_ms - b.time_ms);
  }

  out[targetIdx] = { property: prop, points: dedupKeyframePoints(pts) };
  out.sort((a, b) => compareStringCanonical(a.property, b.property));
  return out;
}

/** Removes the closest keyframe point for prop within toleranceMs, dropping the track if empty. */
export function removeKeyframePoint(
  tracks: readonly KeyframeTrack[] | undefined,
  prop: EditorKeyframeProperty,
  timeMs: number,
  toleranceMs = KEYFRAME_TIME_TOLERANCE_MS
): KeyframeTrack[] {
  if (!tracks || tracks.length === 0) return [];
  const targetMs = Math.round(Number.isFinite(timeMs) ? timeMs : 0);
  const tol = Math.max(0, toleranceMs);
  const out: KeyframeTrack[] = [];

  for (const tr of tracks) {
    if (tr.property !== prop) {
      out.push({ property: tr.property, points: tr.points.map((pt) => ({ ...pt })) });
      continue;
    }
    const pts = prepareSortedKeyframePoints(tr.points);
    let bestIdx = -1;
    let bestDist = tol + 1;
    for (let i = 0; i < pts.length; i++) {
      const dist = Math.abs(pts[i].time_ms - targetMs);
      if (dist <= tol && dist < bestDist) {
        bestDist = dist;
        bestIdx = i;
      }
    }
    const nextPts = bestIdx >= 0 ? pts.filter((_, i) => i !== bestIdx) : pts;
    if (nextPts.length > 0) {
      out.push({ property: tr.property, points: nextPts });
    }
  }

  return out;
}

/** Moves points matching oldTimeMs (within toleranceMs) across all tracks to newTimeMs, clamped & deduped. */
export function shiftKeyframeTime(
  tracks: readonly KeyframeTrack[] | undefined,
  oldTimeMs: number,
  newTimeMs: number,
  durationMs: number,
  toleranceMs = KEYFRAME_TIME_TOLERANCE_MS
): KeyframeTrack[] {
  if (!tracks || tracks.length === 0) return [];
  const oldTarget = Math.round(Number.isFinite(oldTimeMs) ? oldTimeMs : 0);
  const dur = Math.max(0, Math.round(Number.isFinite(durationMs) ? durationMs : 0));
  const newTarget = clamp(Math.round(Number.isFinite(newTimeMs) ? newTimeMs : 0), 0, dur);
  const tol = Math.max(0, toleranceMs);

  return tracks
    .map((tr) => {
      const pts = prepareSortedKeyframePoints(tr.points);
      let bestIdx = -1;
      let bestDist = tol + 1;
      for (let i = 0; i < pts.length; i++) {
        const dist = Math.abs(pts[i].time_ms - oldTarget);
        if (dist <= tol && dist < bestDist) {
          bestDist = dist;
          bestIdx = i;
        }
      }
      if (bestIdx < 0) {
        return { property: tr.property, points: pts };
      }

      const movedPt: KeyframePoint = { ...pts[bestIdx], time_ms: newTarget };
      // Keep non-moved points first so the moved point overwrites any collision at newTarget.
      const remaining = pts.filter((_, i) => i !== bestIdx && pts[i].time_ms !== newTarget);
      remaining.push(movedPt);
      remaining.sort((a, b) => a.time_ms - b.time_ms);
      return { property: tr.property, points: dedupKeyframePoints(remaining) };
    })
    .filter((tr) => tr.points.length > 0);
}

/** Returns sorted unique keyframe timestamps across all tracks on a clip. */
export function getUniqueKeyframeTimes(tracks: readonly KeyframeTrack[] | undefined): number[] {
  if (!tracks || tracks.length === 0) return [];
  const set = new Set<number>();
  for (const tr of tracks) {
    for (const pt of tr.points) {
      set.add(pt.time_ms);
    }
  }
  return [...set].sort((a, b) => a - b);
}

/** Finds previous/next keyframe timestamps and whether timeMs currently sits on a keyframe. */
export function findPrevNextKeyframeTime(
  tracks: readonly KeyframeTrack[] | undefined,
  prop: EditorKeyframeProperty | null | undefined,
  timeMs: number,
  toleranceMs = KEYFRAME_TIME_TOLERANCE_MS
): { prev: number | null; next: number | null; atCurrent: boolean } {
  if (!tracks || tracks.length === 0) {
    return { prev: null, next: null, atCurrent: false };
  }
  let times: number[];
  if (prop) {
    const tr = tracks.find((t) => t.property === prop);
    times = tr ? prepareSortedKeyframePoints(tr.points).map((pt) => pt.time_ms) : [];
  } else {
    times = getUniqueKeyframeTimes(tracks);
  }
  if (times.length === 0) {
    return { prev: null, next: null, atCurrent: false };
  }

  const t = Math.round(Number.isFinite(timeMs) ? timeMs : 0);
  let currentKt: number | null = null;
  let bestDist = toleranceMs + 1;
  for (const kt of times) {
    const dist = Math.abs(kt - t);
    if (dist <= toleranceMs && dist < bestDist) {
      bestDist = dist;
      currentKt = kt;
    }
  }

  const pivot = currentKt ?? t;
  let prev: number | null = null;
  let next: number | null = null;
  for (const kt of times) {
    if (kt < pivot) prev = kt;
    else if (kt > pivot && next === null) {
      next = kt;
      break;
    }
  }
  return { prev, next, atCurrent: currentKt !== null };
}

/** Converts legacy clip.transform.zoom_move into 2-point keyframe tracks, preserving non-zoom tracks. */
export function convertZoomMoveToKeyframes(clip: Clip): KeyframeTrack[] {
  const existing = cloneKeyframeTracks(clip.keyframes);
  const zm = clip.transform?.zoom_move;
  if (!zm?.enabled) {
    return existing;
  }

  const preserved = existing.filter(
    (tr) => tr.property !== "scale" && tr.property !== "pos_x" && tr.property !== "pos_y"
  );

  const dur = Math.max(0, Math.round(clip.duration_ms));
  const tr = clip.transform;
  const baseScale = tr?.scale && tr.scale > 0 ? tr.scale : 1;
  const baseX = tr?.pos_x ?? 0;
  const baseY = tr?.pos_y ?? 0;

  const sScale = zm.start_scale && zm.start_scale > 0 ? zm.start_scale : 1;
  const eScale = zm.end_scale && zm.end_scale > 0 ? zm.end_scale : sScale;
  const sx = zm.start_x ?? 0;
  const ex = zm.end_x ?? sx;
  const sy = zm.start_y ?? 0;
  const ey = zm.end_y ?? sy;

  const makePoints = (v0: number, v1: number, min: number, max: number): KeyframePoint[] => {
    const c0 = clamp(v0, min, max);
    const c1 = clamp(v1, min, max);
    if (dur <= 0) {
      return [{ time_ms: 0, value: c0, easing: "linear" }];
    }
    return [
      { time_ms: 0, value: c0, easing: "linear" },
      { time_ms: dur, value: c1, easing: "linear" },
    ];
  };

  const posXBounds = getKeyframePropertyBounds("pos_x", clip.kind);
  const posYBounds = getKeyframePropertyBounds("pos_y", clip.kind);
  const scaleBounds = getKeyframePropertyBounds("scale", clip.kind);

  const generated: KeyframeTrack[] = [...preserved];
  if (posXBounds.allowed) {
    generated.push({
      property: "pos_x",
      points: makePoints(baseX + sx, baseX + ex, posXBounds.min, posXBounds.max),
    });
  }
  if (posYBounds.allowed) {
    generated.push({
      property: "pos_y",
      points: makePoints(baseY + sy, baseY + ey, posYBounds.min, posYBounds.max),
    });
  }
  if (scaleBounds.allowed) {
    generated.push({
      property: "scale",
      points: makePoints(baseScale * sScale, baseScale * eScale, scaleBounds.min, scaleBounds.max),
    });
  }

  generated.sort((a, b) => compareStringCanonical(a.property, b.property));
  return generated;
}

/** Splits clip-local keyframes at splitOffsetMs, inserting boundary points to preserve curve continuity. */
export function sliceKeyframesForSplit(
  tracks: readonly KeyframeTrack[] | undefined,
  splitOffsetMs: number
): { left: KeyframeTrack[]; right: KeyframeTrack[] } {
  if (!tracks || tracks.length === 0) {
    return { left: [], right: [] };
  }
  const left: KeyframeTrack[] = [];
  const right: KeyframeTrack[] = [];

  for (const tr of tracks) {
    const pts = prepareSortedKeyframePoints(tr.points);
    if (pts.length === 0) continue;

    const leftPts: KeyframePoint[] = [];
    const rightPts: KeyframePoint[] = [];
    let hasExact = false;

    for (const pt of pts) {
      if (pt.time_ms === splitOffsetMs) {
        hasExact = true;
      }
      if (pt.time_ms <= splitOffsetMs) {
        leftPts.push({ ...pt });
      }
      if (pt.time_ms >= splitOffsetMs) {
        rightPts.push({ ...pt, time_ms: pt.time_ms - splitOffsetMs });
      }
    }

    if (
      !hasExact &&
      splitOffsetMs > pts[0].time_ms &&
      splitOffsetMs < pts[pts.length - 1].time_ms
    ) {
      const { value, easing } = evalKeyframeSegmentAt(pts, splitOffsetMs);
      leftPts.push({
        time_ms: splitOffsetMs,
        value,
        ...(easing ? { easing } : {}),
      });
      rightPts.unshift({
        time_ms: 0,
        value,
        ...(easing ? { easing } : {}),
      });
    }

    if (leftPts.length > 0) {
      left.push({ property: tr.property, points: leftPts });
    }
    if (rightPts.length > 0) {
      right.push({ property: tr.property, points: rightPts });
    }
  }

  return { left, right };
}

/** Trims keyframes to [headDeltaMs, headDeltaMs+newDurMs], inserting straddling boundary points and shifting by -headDeltaMs. */
export function shiftKeyframesForTrim(
  tracks: readonly KeyframeTrack[] | undefined,
  headDeltaMs: number,
  newDurMs: number
): KeyframeTrack[] {
  if (!tracks || tracks.length === 0 || newDurMs < 0) {
    return [];
  }
  const winStart = headDeltaMs;
  const winEnd = headDeltaMs + newDurMs;
  const out: KeyframeTrack[] = [];

  for (const tr of tracks) {
    const pts = prepareSortedKeyframePoints(tr.points);
    if (pts.length === 0) continue;

    const kept: KeyframePoint[] = [];
    let hasWinStart = false;
    let hasWinEnd = false;

    for (const pt of pts) {
      if (pt.time_ms === winStart) hasWinStart = true;
      if (pt.time_ms === winEnd) hasWinEnd = true;
      if (pt.time_ms >= winStart && pt.time_ms <= winEnd) {
        kept.push({ ...pt, time_ms: pt.time_ms - headDeltaMs });
      }
    }

    if (!hasWinStart && winStart > pts[0].time_ms && winStart < pts[pts.length - 1].time_ms) {
      const { value, easing } = evalKeyframeSegmentAt(pts, winStart);
      kept.push({
        time_ms: 0,
        value,
        ...(easing ? { easing } : {}),
      });
    }
    if (
      winEnd > winStart &&
      !hasWinEnd &&
      winEnd > pts[0].time_ms &&
      winEnd < pts[pts.length - 1].time_ms
    ) {
      const { value, easing } = evalKeyframeSegmentAt(pts, winEnd);
      kept.push({
        time_ms: newDurMs,
        value,
        ...(easing ? { easing } : {}),
      });
    }

    if (kept.length === 0) continue;
    kept.sort((a, b) => a.time_ms - b.time_ms);
    out.push({ property: tr.property, points: dedupKeyframePoints(kept) });
  }

  return out;
}
