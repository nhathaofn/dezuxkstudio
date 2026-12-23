import { frameMove } from "./frameMove";
import { clampTrimEndDuration, clampTrimStartMs } from "./timelineEdits";
import React, { useCallback, useEffect, useRef, useState } from "react";
import { type Clip } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { shiftKeyframeTime } from "../core/keyframes";
import { timelineBeatMarkers } from "../core/timelineBeats";
import {
  applyKeyframeDiamondDrag,
  clearDragTransforms,
  clearKeyframeDiamondDrag,
  computeRollDeltaMs,
  scheduleDragTransforms,
  updateDragHudEl,
  updateSnapGuideEl,
  type ClipTransformEdit,
} from "../core/timelineDrag";
import {
  collectSnapTargets,
  computeTrimmedSourceStartMs,
  formatTimecode,
  msToPx,
  pxToMs,
  snapTimeMs,
} from "../core/timelineMath";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";

export interface GroupClipEntry {
  id: string;
  trackId: string;
  origStartMs: number;
  origDurMs: number;
  hasLinkedPartnerInGroup: boolean;
}

interface DragSession {
  mode: "move" | "trim-start" | "trim-end" | "roll" | "fade-in" | "fade-out";
  clip: Clip;
  originTrackId: string;
  originTrackKind: "video" | "audio";
  targetTrackId: string;
  origStartX: number;
  fps: number;
  previewStartMs: number;
  previewDurMs: number;
  previewSourceStartMs: number;
  previewFadeMs: number;
  origAnchorEndMs: number;
  groupClips?: GroupClipEntry[];
  linkedPartners: Clip[];
  downstreamIds: { id: string; origStartMs: number }[];
  rollLeft?: Clip;
  rollRight?: Clip;
  linkedRollLeft?: Clip;
  linkedRollRight?: Clip;
  rollDeltaMs: number;
  fadeHandleEl?: HTMLElement | null;
  origFadeHandleOffset?: string;
}

export function useTimelineDrag(
  timelineBeats: ReturnType<typeof timelineBeatMarkers>,
  scheduleUiRaf: (fn: () => void) => void
) {
  const t = useT();
  const lanesRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const snapGuideRef = useRef<HTMLDivElement>(null);
  const dragHudRef = useRef<HTMLDivElement>(null);

  const [dragIds, setDragIds] = useState<ReadonlySet<string> | null>(null);
  const dragSessionRef = useRef<DragSession | null>(null);
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const auxDragCleanupRef = useRef<(() => void) | null>(null);
  const isDraggingRef = useRef(false);
  const suppressKfClickRef = useRef(false);

  useEffect(() => {
    const canvasEl = canvasRef.current;
    return () => {
      dragCleanupRef.current?.();
      auxDragCleanupRef.current?.();
      clearDragTransforms(canvasEl);
    };
  }, []);
  const timelineBeatsRef = useRef(timelineBeats);
  useEffect(() => {
    timelineBeatsRef.current = timelineBeats;
  }, [timelineBeats]);

  const startImperativeDrag = useCallback(
    (session: DragSession) => {
      dragCleanupRef.current?.();
      auxDragCleanupRef.current?.();

      const initState = useEditorStore.getState();
      const initDoc = initState.snapshot?.document ?? null;
      const excludedIds = new Set(
        session.groupClips ? session.groupClips.map((g) => g.id) : [session.clip.id]
      );
      const snapTargets = collectSnapTargets(
        initDoc,
        editorClock.getPlayheadMs(),
        excludedIds,
        initState.snapToBeat ? timelineBeatsRef.current.beats : []
      );

      setDragIds(excludedIds);
      dragSessionRef.current = session;
      isDraggingRef.current = true;
      if (session.fadeHandleEl) {
        session.origFadeHandleOffset =
          session.mode === "fade-in"
            ? session.fadeHandleEl.style.left
            : session.fadeHandleEl.style.right;
        session.fadeHandleEl.classList.add("editor-clip__fade-handle--active");
      }

      const resolveHoveredTrackId = (clientY: number, fallbackId: string, kind: string): string => {
        const container = lanesRef.current;
        if (!container) return fallbackId;
        const laneEls = container.querySelectorAll<HTMLElement>(
          `.editor-track-lane[data-track-kind="${kind}"]`
        );
        for (const lane of laneEls) {
          const r = lane.getBoundingClientRect();
          if (clientY >= r.top && clientY <= r.bottom) {
            const tid = lane.getAttribute("data-track-id");
            if (tid) return tid;
          }
        }
        return fallbackId;
      };

      const clearLaneDropHighlight = () => {
        const container = lanesRef.current;
        if (!container) return;
        for (const el of container.querySelectorAll<HTMLElement>(
          ".editor-track-lane--drop-target"
        )) {
          el.classList.remove("editor-track-lane--drop-target");
        }
      };

      const { onMove, flush, cancel } = frameMove((ev: MouseEvent) => {
        const cur = dragSessionRef.current;
        if (!cur) return;
        const st = useEditorStore.getState();
        const canvasEl = canvasRef.current;
        const cRect = canvasEl?.getBoundingClientRect();
        const hudX = cRect
          ? Math.max(4, ev.clientX - cRect.left + 12)
          : Math.max(4, ev.clientX + 12);
        const hudY = cRect ? Math.max(4, ev.clientY - cRect.top - 24) : 12;
        const snapThresholdMs = pxToMs(10, st.pxPerSec);
        const rawSignedDelta = Math.round(((ev.clientX - cur.origStartX) / st.pxPerSec) * 1000);

        if (cur.mode === "move") {
          const isGroupMove = Boolean(cur.groupClips && cur.groupClips.length > 1);
          const minGroupStart =
            isGroupMove && cur.groupClips
              ? Math.min(...cur.groupClips.map((g) => g.origStartMs))
              : cur.clip.start_ms;
          const minLinkedStart =
            !isGroupMove && cur.linkedPartners.length > 0
              ? Math.min(cur.clip.start_ms, ...cur.linkedPartners.map((p) => p.start_ms))
              : cur.clip.start_ms;
          const minAllowedDelta = isGroupMove ? -minGroupStart : -minLinkedStart;
          const clampedDelta = Math.max(minAllowedDelta, rawSignedDelta);
          const rawStart = Math.max(0, cur.clip.start_ms + clampedDelta);
          const snappedStart = snapTimeMs(rawStart, snapTargets, snapThresholdMs, st.toggles.snap);
          let finalStart = snappedStart;
          let snapLine: number | null = snappedStart !== rawStart ? snappedStart : null;
          if (snapLine === null && st.toggles.snap) {
            const rawEnd = rawStart + cur.clip.duration_ms;
            const snappedEnd = snapTimeMs(rawEnd, snapTargets, snapThresholdMs, true);
            if (snappedEnd !== rawEnd && snappedEnd >= cur.clip.duration_ms) {
              finalStart = snappedEnd - cur.clip.duration_ms;
              snapLine = snappedEnd;
            }
          }
          const deltaFromSnap = Math.max(minAllowedDelta, finalStart - cur.clip.start_ms);
          finalStart = Math.max(0, cur.clip.start_ms + deltaFromSnap);
          if (snapLine !== null && finalStart !== snappedStart && snapLine === snappedStart) {
            snapLine = null;
          }

          const nextTrackId = isGroupMove
            ? cur.originTrackId
            : resolveHoveredTrackId(ev.clientY, cur.targetTrackId, cur.originTrackKind);
          const newEnd = finalStart + cur.clip.duration_ms;
          const rippleShift =
            !isGroupMove && st.toggles.sticky && nextTrackId === cur.originTrackId
              ? newEnd > cur.origAnchorEndMs
                ? newEnd - cur.origAnchorEndMs
                : 0
              : 0;

          cur.targetTrackId = nextTrackId;
          cur.previewStartMs = finalStart;

          const dxPx = msToPx(finalStart - cur.clip.start_ms, st.pxPerSec);
          const edits: ClipTransformEdit[] = [];
          if (isGroupMove && cur.groupClips) {
            for (const g of cur.groupClips) {
              edits.push({ clipId: g.id, dxPx });
            }
          } else {
            edits.push({ clipId: cur.clip.id, dxPx });
            for (const lp of cur.linkedPartners) {
              edits.push({ clipId: lp.id, dxPx });
            }
            if (rippleShift !== 0) {
              const rPx = msToPx(rippleShift, st.pxPerSec);
              for (const d of cur.downstreamIds) {
                edits.push({ clipId: d.id, dxPx: rPx });
              }
            }
          }

          const container = lanesRef.current;
          if (container) {
            for (const lane of container.querySelectorAll<HTMLElement>(".editor-track-lane")) {
              const tid = lane.getAttribute("data-track-id");
              lane.classList.toggle(
                "editor-track-lane--drop-target",
                Boolean(!isGroupMove && tid === nextTrackId && nextTrackId !== cur.originTrackId)
              );
            }
          }

          scheduleDragTransforms(canvasEl, edits);
          updateSnapGuideEl(
            snapGuideRef.current,
            snapLine != null ? msToPx(snapLine, st.pxPerSec) : null
          );
          updateDragHudEl(dragHudRef.current, formatTimecode(finalStart, cur.fps), hudX, hudY);
        } else if (cur.mode === "trim-end") {
          const rawEnd = Math.max(
            cur.clip.start_ms + 100,
            cur.clip.start_ms + cur.clip.duration_ms + rawSignedDelta
          );
          const snappedEnd = snapTimeMs(rawEnd, snapTargets, snapThresholdMs, st.toggles.snap);
          const desiredDur = Math.max(100, snappedEnd - cur.clip.start_ms);
          const clampedDur = clampTrimEndDuration(cur.clip, desiredDur, cur.linkedPartners);
          const snapLine =
            st.toggles.snap &&
            snappedEnd !== rawEnd &&
            cur.clip.start_ms + clampedDur === snappedEnd
              ? snappedEnd
              : null;

          cur.previewDurMs = clampedDur;
          cur.previewSourceStartMs = computeTrimmedSourceStartMs(
            cur.clip,
            cur.clip.start_ms,
            clampedDur
          );

          const durDelta = clampedDur - cur.clip.duration_ms;
          const edits: ClipTransformEdit[] = [
            {
              clipId: cur.clip.id,
              dxPx: 0,
              widthPx: Math.max(14, msToPx(clampedDur, st.pxPerSec)),
            },
          ];
          for (const lp of cur.linkedPartners) {
            edits.push({
              clipId: lp.id,
              dxPx: 0,
              widthPx: Math.max(14, msToPx(lp.duration_ms + durDelta, st.pxPerSec)),
            });
          }
          if (st.toggles.sticky && durDelta !== 0) {
            const rPx = msToPx(durDelta, st.pxPerSec);
            for (const d of cur.downstreamIds) {
              edits.push({ clipId: d.id, dxPx: rPx });
            }
          }

          scheduleDragTransforms(canvasEl, edits);
          updateSnapGuideEl(
            snapGuideRef.current,
            snapLine != null ? msToPx(snapLine, st.pxPerSec) : null
          );
          updateDragHudEl(
            dragHudRef.current,
            `${formatTimecode(cur.clip.start_ms + clampedDur, cur.fps)} (${clampedDur}ms)`,
            hudX,
            hudY
          );
        } else if (cur.mode === "trim-start") {
          const rawStart = Math.max(0, cur.clip.start_ms + rawSignedDelta);
          const snappedStart = snapTimeMs(rawStart, snapTargets, snapThresholdMs, st.toggles.snap);
          const nextStart = clampTrimStartMs(cur.clip, snappedStart, cur.linkedPartners);
          const nextDur = cur.origAnchorEndMs - nextStart;
          const nextSrc = computeTrimmedSourceStartMs(cur.clip, nextStart, nextDur);
          const snapLine =
            st.toggles.snap && snappedStart !== rawStart && nextStart === snappedStart
              ? snappedStart
              : null;

          cur.previewStartMs = nextStart;
          cur.previewDurMs = nextDur;
          cur.previewSourceStartMs = nextSrc;

          const startDelta = nextStart - cur.clip.start_ms;
          const durDelta = nextDur - cur.clip.duration_ms;
          const dxPx = msToPx(startDelta, st.pxPerSec);
          const edits: ClipTransformEdit[] = [
            {
              clipId: cur.clip.id,
              dxPx,
              widthPx: Math.max(14, msToPx(nextDur, st.pxPerSec)),
            },
          ];
          for (const lp of cur.linkedPartners) {
            edits.push({
              clipId: lp.id,
              dxPx,
              widthPx: Math.max(14, msToPx(lp.duration_ms + durDelta, st.pxPerSec)),
            });
          }

          scheduleDragTransforms(canvasEl, edits);
          updateSnapGuideEl(
            snapGuideRef.current,
            snapLine != null ? msToPx(snapLine, st.pxPerSec) : null
          );
          updateDragHudEl(
            dragHudRef.current,
            `${formatTimecode(nextStart, cur.fps)} (${nextDur}ms)`,
            hudX,
            hudY
          );
        } else if (cur.mode === "roll" && cur.rollLeft && cur.rollRight) {
          const delta = computeRollDeltaMs(
            cur.rollLeft,
            cur.rollRight,
            rawSignedDelta,
            cur.linkedRollLeft,
            cur.linkedRollRight
          );
          cur.rollDeltaMs = delta;
          const edits: ClipTransformEdit[] = [
            {
              clipId: cur.rollLeft.id,
              dxPx: 0,
              widthPx: Math.max(14, msToPx(cur.rollLeft.duration_ms + delta, st.pxPerSec)),
            },
            {
              clipId: cur.rollRight.id,
              dxPx: msToPx(delta, st.pxPerSec),
              widthPx: Math.max(14, msToPx(cur.rollRight.duration_ms - delta, st.pxPerSec)),
            },
          ];
          if (cur.linkedRollLeft && cur.linkedRollRight) {
            edits.push(
              {
                clipId: cur.linkedRollLeft.id,
                dxPx: 0,
                widthPx: Math.max(14, msToPx(cur.linkedRollLeft.duration_ms + delta, st.pxPerSec)),
              },
              {
                clipId: cur.linkedRollRight.id,
                dxPx: msToPx(delta, st.pxPerSec),
                widthPx: Math.max(14, msToPx(cur.linkedRollRight.duration_ms - delta, st.pxPerSec)),
              }
            );
          }

          scheduleDragTransforms(canvasEl, edits);
          updateSnapGuideEl(
            snapGuideRef.current,
            msToPx(cur.rollRight.start_ms + delta, st.pxPerSec)
          );
          const deltaStr = `${delta >= 0 ? "+" : ""}${delta}ms`;
          updateDragHudEl(
            dragHudRef.current,
            t("editor.timeline.rollEditHud", { delta: deltaStr }),
            hudX,
            hudY
          );
        } else {
          const maxFade = Math.min(5000, cur.clip.duration_ms);
          const origFade =
            cur.mode === "fade-in" ? (cur.clip.fade_in_ms ?? 0) : (cur.clip.fade_out_ms ?? 0);
          const deltaFade = cur.mode === "fade-in" ? rawSignedDelta : -rawSignedDelta;
          const nextFade = Math.max(
            0,
            Math.min(maxFade, Math.round((origFade + deltaFade) / 10) * 10)
          );
          cur.previewFadeMs = nextFade;
          editorClock.setClipOverride(
            cur.clip.id,
            cur.mode === "fade-in" ? { fade_in_ms: nextFade } : { fade_out_ms: nextFade }
          );
          if (cur.fadeHandleEl) {
            const clipW = Math.max(14, msToPx(cur.clip.duration_ms, st.pxPerSec));
            const fadePx = Math.min(clipW, msToPx(nextFade, st.pxPerSec));
            const clampedPx = Math.max(4, Math.min(clipW - 12, fadePx));
            if (cur.mode === "fade-in") {
              cur.fadeHandleEl.style.left = `${clampedPx}px`;
            } else {
              cur.fadeHandleEl.style.right = `${clampedPx}px`;
            }
          }
          updateDragHudEl(dragHudRef.current, `${nextFade}ms`, hudX, hudY);
        }
      });
      const cleanup = () => {
        cancel();
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
        if (dragCleanupRef.current === cleanup) {
          dragCleanupRef.current = null;
        }
        const active = dragSessionRef.current;
        if (active?.fadeHandleEl) {
          active.fadeHandleEl.classList.remove("editor-clip__fade-handle--active");
          if (active.origFadeHandleOffset !== undefined) {
            if (active.mode === "fade-in") {
              active.fadeHandleEl.style.left = active.origFadeHandleOffset;
            } else if (active.mode === "fade-out") {
              active.fadeHandleEl.style.right = active.origFadeHandleOffset;
            }
          }
        }
        setDragIds(null);
        dragSessionRef.current = null;
        isDraggingRef.current = false;
        clearDragTransforms(canvasRef.current);
        updateSnapGuideEl(snapGuideRef.current, null);
        updateDragHudEl(dragHudRef.current, null);
        clearLaneDropHighlight();
      };

      const onUp = () => {
        flush();
        const finished = dragSessionRef.current;
        cleanup();
        if (!finished) return;
        const st = useEditorStore.getState();
        const clipStillExists = Boolean(
          st.snapshot?.document.tracks.some((tr) => tr.clips.some((c) => c.id === finished.clip.id))
        );
        if (!clipStillExists) {
          editorClock.setClipOverride(finished.clip.id, null);
          return;
        }

        if (finished.mode === "move") {
          const deltaMs = finished.previewStartMs - finished.clip.start_ms;
          if (finished.groupClips && finished.groupClips.length > 1) {
            if (deltaMs !== 0) {
              const ordered = [...finished.groupClips].sort((a, b) =>
                deltaMs > 0 ? b.origStartMs - a.origStartMs : a.origStartMs - b.origStartMs
              );
              const ops = ordered.map((g) => ({
                op: "move_clip" as const,
                clip_id: g.id,
                start_ms: Math.max(0, g.origStartMs + deltaMs),
                keep_linked: !g.hasLinkedPartnerInGroup,
              }));
              void st.applyOps(ops, t("editor.op.moveClip"));
            }
            return;
          }
          const movedTime = finished.previewStartMs !== finished.clip.start_ms;
          const movedTrack = finished.targetTrackId !== finished.originTrackId;
          if (movedTime || movedTrack) {
            void st.applyOps(
              [
                {
                  op: "move_clip",
                  clip_id: finished.clip.id,
                  start_ms: finished.previewStartMs,
                  ...(movedTrack ? { target_track_id: finished.targetTrackId } : {}),
                  keep_linked: true,
                  ...(st.toggles.sticky ? { ripple: true } : {}),
                },
              ],
              t("editor.op.moveClip")
            );
          }
        } else if (finished.mode === "roll") {
          if (finished.rollLeft && finished.rollRight && finished.rollDeltaMs !== 0) {
            void st.applyOps(
              [
                {
                  op: "roll_edit",
                  left_clip_id: finished.rollLeft.id,
                  right_clip_id: finished.rollRight.id,
                  delta_ms: finished.rollDeltaMs,
                  keep_linked: true,
                },
              ],
              t("editor.op.rollEdit")
            );
          }
        } else if (finished.mode === "fade-in" || finished.mode === "fade-out") {
          const origFade =
            finished.mode === "fade-in"
              ? (finished.clip.fade_in_ms ?? 0)
              : (finished.clip.fade_out_ms ?? 0);
          if (finished.previewFadeMs !== origFade) {
            void st
              .applyOps(
                [
                  {
                    op: "update_clip",
                    clip_id: finished.clip.id,
                    ...(finished.mode === "fade-in"
                      ? { fade_in_ms: finished.previewFadeMs }
                      : { fade_out_ms: finished.previewFadeMs }),
                  },
                ],
                t("editor.op.transition")
              )
              .finally(() => editorClock.setClipOverride(finished.clip.id, null));
          } else {
            editorClock.setClipOverride(finished.clip.id, null);
          }
        } else {
          if (
            finished.previewDurMs !== finished.clip.duration_ms ||
            finished.previewSourceStartMs !== (finished.clip.source_start_ms ?? 0) ||
            finished.previewStartMs !== finished.clip.start_ms
          ) {
            void st.applyOps(
              [
                {
                  op: "trim_clip",
                  clip_id: finished.clip.id,
                  start_ms: finished.previewStartMs,
                  duration_ms: finished.previewDurMs,
                  source_start_ms: finished.previewSourceStartMs,
                  keep_linked: true,
                  ...(st.toggles.sticky ? { ripple: true } : {}),
                },
              ],
              t("editor.op.trimClip")
            );
          }
        }
      };

      dragCleanupRef.current = cleanup;
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
    },
    [t]
  );

  const startKfDiamondDrag = useCallback(
    (downEvt: React.MouseEvent<HTMLElement>, clip: Clip, origTMs: number, fps: number) => {
      auxDragCleanupRef.current?.();
      const diamondEl = downEvt.currentTarget;
      const startX = downEvt.clientX;
      const origPxPerSec = useEditorStore.getState().pxPerSec;
      let latestTMs = origTMs;
      let didMove = false;

      const onMove = (mv: MouseEvent) => {
        const dxPx = mv.clientX - startX;
        if (Math.abs(dxPx) >= 2) didMove = true;
        const deltaMs = Math.round((dxPx / Math.max(1, origPxPerSec)) * 1000);
        latestTMs = Math.max(0, Math.min(clip.duration_ms, origTMs + deltaMs));
        const clampedDxPx = msToPx(latestTMs - origTMs, origPxPerSec);
        applyKeyframeDiamondDrag(diamondEl, clampedDxPx);

        const cRect = canvasRef.current?.getBoundingClientRect();
        const hudX = cRect
          ? Math.max(4, mv.clientX - cRect.left + 12)
          : Math.max(4, mv.clientX + 12);
        const hudY = cRect ? Math.max(4, mv.clientY - cRect.top - 24) : 12;
        updateDragHudEl(
          dragHudRef.current,
          formatTimecode(clip.start_ms + latestTMs, fps),
          hudX,
          hudY
        );
      };

      const cleanup = () => {
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
        if (auxDragCleanupRef.current === cleanup) {
          auxDragCleanupRef.current = null;
        }
        clearKeyframeDiamondDrag(diamondEl);
        updateDragHudEl(dragHudRef.current, null);
      };

      const onUp = () => {
        cleanup();
        if (didMove && latestTMs !== origTMs) {
          suppressKfClickRef.current = true;
          scheduleUiRaf(() => {
            suppressKfClickRef.current = false;
          });
          const nextKfs = shiftKeyframeTime(clip.keyframes, origTMs, latestTMs, clip.duration_ms);
          void useEditorStore
            .getState()
            .applyOps(
              [{ op: "update_clip", clip_id: clip.id, keyframes: nextKfs }],
              t("editor.op.keyframes")
            );
        }
      };

      auxDragCleanupRef.current = cleanup;
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
    },
    [t, scheduleUiRaf]
  );

  const startTransitionPillDrag = useCallback(
    (downEvt: React.MouseEvent<HTMLElement>, clip: Clip, pillEl: HTMLElement | null) => {
      if (!clip.transition_in) return;
      auxDragCleanupRef.current?.();
      const startX = downEvt.clientX;
      const origDurMs = clip.transition_in.duration_ms;
      const kind = clip.transition_in.kind;
      const maxDurMs = Math.max(100, Math.min(3000, clip.duration_ms));
      const origWidthStyle = pillEl ? pillEl.style.width : "";
      let latestDurMs = origDurMs;

      const onMove = (mv: MouseEvent) => {
        const curPxPerSec = useEditorStore.getState().pxPerSec;
        const deltaMs = Math.round(((mv.clientX - startX) / Math.max(1, curPxPerSec)) * 1000);
        latestDurMs = Math.max(100, Math.min(maxDurMs, origDurMs + deltaMs));
        if (pillEl) {
          const clipW = Math.max(20, msToPx(clip.duration_ms, curPxPerSec));
          const nextW = Math.max(20, Math.min(clipW, msToPx(latestDurMs, curPxPerSec)));
          pillEl.style.width = `${nextW}px`;
        }
        editorClock.setClipOverride(clip.id, {
          transition_in: { kind, duration_ms: latestDurMs },
        });
        const cRect = canvasRef.current?.getBoundingClientRect();
        const hudX = cRect
          ? Math.max(4, mv.clientX - cRect.left + 12)
          : Math.max(4, mv.clientX + 12);
        const hudY = cRect ? Math.max(4, mv.clientY - cRect.top - 24) : 12;
        updateDragHudEl(
          dragHudRef.current,
          t("editor.timeline.transitionDuration", { ms: String(latestDurMs) }),
          hudX,
          hudY
        );
      };

      const cleanup = () => {
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
        if (auxDragCleanupRef.current === cleanup) {
          auxDragCleanupRef.current = null;
        }
        if (pillEl) pillEl.style.width = origWidthStyle;
        updateDragHudEl(dragHudRef.current, null);
      };

      const onUp = () => {
        cleanup();
        if (latestDurMs !== origDurMs) {
          void useEditorStore
            .getState()
            .applyOps(
              [
                {
                  op: "update_clip",
                  clip_id: clip.id,
                  transition_in: { kind, duration_ms: latestDurMs },
                },
              ],
              t("editor.op.transition")
            )
            .finally(() => editorClock.setClipOverride(clip.id, null));
        } else {
          editorClock.setClipOverride(clip.id, null);
        }
      };

      auxDragCleanupRef.current = cleanup;
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
    },
    [t]
  );

  // Native non-passive wheel listener for smooth Ctrl/Cmd+Wheel cursor zoom and Shift+Wheel scroll.

  return {
    lanesRef,
    canvasRef,
    snapGuideRef,
    dragHudRef,
    dragIds,
    isDraggingRef,
    suppressKfClickRef,
    startImperativeDrag,
    startKfDiamondDrag,
    startTransitionPillDrag,
  };
}
