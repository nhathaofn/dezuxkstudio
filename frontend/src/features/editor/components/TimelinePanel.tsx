import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AudioLines,
  Bookmark,
  Copy,
  Eye,
  EyeOff,
  Film,
  Link2,
  Lock,
  Magnet,
  Maximize2,
  MousePointer,
  Plus,
  RotateCcw,
  Scissors,
  Snowflake,
  Trash2,
  Unlock,
  Zap,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { appConfig } from "../../../config/appConfig";
import type { Clip, Track } from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import { resolveMediaHttpUrl } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { loadShortcuts } from "../core/shortcuts";
import {
  collectSnapTargets,
  computeDocumentDurationMs,
  formatTimecode,
  msToPx,
  pxToMs,
  snapTimeMs,
} from "../core/timelineMath";
import type { ShortcutMap } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { editorAudioEngine } from "../engine/webAudioEngine";
import { useEditorStore } from "../useEditorStore";
import { ClipFadeOverlay, ClipFilmstrip, ClipWaveform } from "./ClipMediaCanvas";
import { TimelineZoomBar } from "./TimelineZoomBar";

interface GroupClipEntry {
  id: string;
  trackId: string;
  origStartMs: number;
  origDurMs: number;
  hasLinkedPartnerInGroup: boolean;
}

interface DragState {
  mode: "move" | "trim-start" | "trim-end" | "fade-in" | "fade-out";
  clip: Clip;
  originTrackId: string;
  originTrackKind: "video" | "audio";
  targetTrackId: string;
  origStartX: number;
  previewStartMs: number;
  previewDurMs: number;
  previewSourceStartMs: number;
  previewFadeMs: number;
  snapLineMs: number | null;
  rippleDeltaMs?: number;
  origAnchorEndMs?: number;
  groupClips?: GroupClipEntry[];
}

interface MarqueeState {
  active: boolean;
  startX: number;
  startY: number;
  curX: number;
  curY: number;
  additive: boolean;
  baseIds: string[];
}

interface ContextMenuState {
  x: number;
  y: number;
  clip: Clip;
  track: Track;
}

interface DropTargetPreview {
  trackId: string;
  startMs: number;
  durationMs: number;
}

const TimelinePlayheadOverlay: React.FC<{
  pxPerSec: number;
  lanesRef: React.RefObject<HTMLDivElement | null>;
}> = React.memo(({ pxPerSec, lanesRef }) => {
  const playing = useEditorStore((s) => s.playing);
  const elRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const syncPosition = (autoFollow: boolean) => {
      const el = elRef.current;
      if (!el) return;
      const px = msToPx(editorClock.getPlayheadMs(), pxPerSec);
      el.style.transform = `translate3d(${px.toFixed(1)}px, 0, 0)`;
      if (autoFollow && playing && lanesRef.current) {
        const scroller = lanesRef.current;
        const left = scroller.scrollLeft;
        const viewW = scroller.clientWidth;
        if (viewW > 0 && (px > left + viewW - 36 || px < left)) {
          scroller.scrollLeft = Math.max(0, px - viewW * 0.25);
        }
      }
    };
    syncPosition(false);
    return editorClock.subscribeTime(() => syncPosition(true));
  }, [pxPerSec, playing, lanesRef]);

  return (
    <div ref={elRef} className="editor-playhead">
      <div className="editor-playhead__head" />
    </div>
  );
});

const TimelineSkimOverlay: React.FC<{ pxPerSec: number }> = React.memo(({ pxPerSec }) => {
  const playing = useEditorStore((s) => s.playing);
  const skimEnabled = useEditorStore((s) => s.toggles.skim);
  const elRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const update = () => {
      const el = elRef.current;
      if (!el) return;
      const skim = editorClock.getSkimMs();
      if (!playing && skimEnabled && skim != null) {
        el.style.display = "block";
        el.style.transform = `translate3d(${msToPx(skim, pxPerSec).toFixed(1)}px, 0, 0)`;
      } else {
        el.style.display = "none";
      }
    };
    update();
    return editorClock.subscribeTime(update);
  }, [pxPerSec, playing, skimEnabled]);

  return <div ref={elRef} className="editor-skimhead" aria-hidden="true" />;
});

const TimelineTimecodeReadout: React.FC<{ fps: number }> = React.memo(({ fps }) => {
  const spanRef = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    const sync = () => {
      if (spanRef.current) {
        spanRef.current.textContent = formatTimecode(editorClock.getPlayheadMs(), fps);
      }
    };
    sync();
    return editorClock.subscribeTime(sync);
  }, [fps]);

  return (
    <div className="editor-ruler-corner">
      <span ref={spanRef}>{formatTimecode(editorClock.getPlayheadMs(), fps)}</span>
    </div>
  );
});

const TrackVuMeter: React.FC<{ trackId: string; title: string }> = React.memo(
  ({ trackId, title }) => {
    const playing = useEditorStore((s) => s.playing);
    const [vuPct, setVuPct] = useState(0);

    useEffect(() => {
      if (!playing) return;
      const id = setInterval(() => {
        const db = editorAudioEngine.getTrackLevelDB(trackId);
        setVuPct(Math.max(0, Math.min(100, ((db + 60) / 60) * 100)));
      }, appConfig.editor.vuPollIntervalMs);
      return () => {
        clearInterval(id);
      };
    }, [playing, trackId]);

    const displayVuPct = playing ? vuPct : 0;
    const levelClass =
      displayVuPct >= 90
        ? "editor-level-meter__fill--peak"
        : displayVuPct >= 70
          ? "editor-level-meter__fill--warn"
          : "";

    return (
      <div className="editor-level-meter" title={title} aria-label={title}>
        <div
          className={`editor-level-meter__fill ${levelClass}`}
          style={{ height: `${displayVuPct}%` }}
        />
      </div>
    );
  }
);

const TrackGainPill: React.FC<{
  trackId: string;
  gainDb: number;
  title: string;
  opLabel: string;
  onCommit: (trackId: string, nextGainDb: number, opLabel: string) => Promise<unknown>;
}> = React.memo(({ trackId, gainDb, title, opLabel, onCommit }) => {
  const [draftState, setDraftState] = useState<{
    key: string;
    base: number;
    val: number;
    committed: boolean;
  } | null>(null);
  const dirtyRef = useRef(false);
  const latestRef = useRef(gainDb);
  const windowCleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    windowCleanupRef.current?.();
    dirtyRef.current = false;
    latestRef.current = gainDb;
  }, [trackId, gainDb]);

  useEffect(() => () => windowCleanupRef.current?.(), []);

  const commit = () => {
    windowCleanupRef.current?.();
    if (!dirtyRef.current) return;
    dirtyRef.current = false;
    const next = latestRef.current;
    if (next === gainDb) {
      setDraftState(null);
      editorClock.setTrackGainOverride(trackId, null);
      return;
    }
    setDraftState({ key: trackId, base: gainDb, val: next, committed: true });
    Promise.resolve(onCommit(trackId, next, opLabel)).finally(() => {
      editorClock.setTrackGainOverride(trackId, null);
      setDraftState((cur) => (cur && !cur.committed ? cur : null));
    });
  };

  const displayVal =
    draftState &&
    draftState.key === trackId &&
    (!draftState.committed || draftState.base === gainDb)
      ? draftState.val
      : gainDb;

  return (
    <label className="editor-gain-pill" title={title}>
      <span>{displayVal.toFixed(0)}</span>
      <input
        type="range"
        className="editor-range"
        min={-60}
        max={12}
        step={1}
        value={displayVal}
        aria-label={title}
        onPointerDown={() => {
          windowCleanupRef.current?.();
          const onEnd = () => commit();
          const cleanup = () => {
            window.removeEventListener("pointerup", onEnd);
            window.removeEventListener("mouseup", onEnd);
            if (windowCleanupRef.current === cleanup) {
              windowCleanupRef.current = null;
            }
          };
          windowCleanupRef.current = cleanup;
          window.addEventListener("pointerup", onEnd, { once: true });
          window.addEventListener("mouseup", onEnd, { once: true });
        }}
        onChange={(e) => {
          const next = Number(e.target.value);
          latestRef.current = next;
          dirtyRef.current = true;
          setDraftState({ key: trackId, base: gainDb, val: next, committed: false });
          editorClock.setTrackGainOverride(trackId, next);
        }}
        onPointerUp={commit}
        onBlur={commit}
        onKeyUp={commit}
      />
    </label>
  );
});

export const TimelinePanel: React.FC<{ shortcuts?: ShortcutMap }> = ({ shortcuts }) => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const toolMode = useEditorStore((s) => s.toolMode);
  const toggles = useEditorStore((s) => s.toggles);
  const pxPerSec = useEditorStore((s) => s.pxPerSec);
  const trackHeight = useEditorStore((s) => s.trackHeight);
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const selectedTrackId = useEditorStore((s) => s.selectedTrackId);
  const agentHighlightedClipIds = useEditorStore((s) => s.agentHighlightedClipIds);
  const agentPresence = useEditorStore((s) => s.agentPresence);
  const waveformPeaks = useEditorStore((s) => s.waveformPeaks);
  const snapToBeat = useEditorStore((s) => s.snapToBeat);
  const analysisByMedia = useEditorStore((s) => s.analysisByMedia);
  const selectedCaptionBlockId = useEditorStore((s) => s.selectedCaptionBlockId);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const setToolMode = useEditorStore((s) => s.setToolMode);
  const toggleOption = useEditorStore((s) => s.toggleOption);
  const setSnapToBeat = useEditorStore((s) => s.setSnapToBeat);
  const setPxPerSec = useEditorStore((s) => s.setPxPerSec);
  const setTrackHeight = useEditorStore((s) => s.setTrackHeight);
  const selectClips = useEditorStore((s) => s.selectClips);
  const selectTrack = useEditorStore((s) => s.selectTrack);
  const selectCaptionBlock = useEditorStore((s) => s.selectCaptionBlock);
  const cutToBeat = useEditorStore((s) => s.cutToBeat);
  const applyOps = useEditorStore((s) => s.applyOps);

  const activeShortcuts = useMemo(() => shortcuts ?? loadShortcuts(), [shortcuts]);

  const lanesRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const ctxMenuRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<DragState | null>(null);
  const marqueeRef = useRef<MarqueeState | null>(null);
  const marqueeCleanupRef = useRef<(() => void) | null>(null);
  const lastAnchorClipRef = useRef<{ trackId: string; clipId: string } | null>(null);
  const justMarqueedRef = useRef(false);
  const rulerScrubCleanupRef = useRef<(() => void) | null>(null);
  const [drag, setDrag] = useState<DragState | null>(null);
  const [marquee, setMarquee] = useState<MarqueeState | null>(null);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const [dropPreview, setDropPreview] = useState<DropTargetPreview | null>(null);
  const isDragging = drag !== null;

  useEffect(
    () => () => {
      rulerScrubCleanupRef.current?.();
      marqueeCleanupRef.current?.();
    },
    []
  );

  const doc = snapshot?.document;
  const timelineBeats = useMemo(() => {
    const beats: number[] = [];
    const bars = new Set<number>();
    if (!doc) return { beats, bars };
    for (const item of doc.media_bin) {
      const entry = analysisByMedia[item.id]?.beats;
      if (!entry || entry.beats_ms.length === 0) continue;
      const barSet = new Set(entry.bars_ms);
      const clipsUsing = doc.tracks.flatMap((tr) =>
        tr.clips.filter((cl) => cl.media_id === item.id)
      );
      if (clipsUsing.length === 0) {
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
  }, [doc, analysisByMedia]);
  const timelineBeatsRef = useRef(timelineBeats);
  useEffect(() => {
    timelineBeatsRef.current = timelineBeats;
  }, [timelineBeats]);

  const totalDurMs = useMemo(
    () => Math.max(15000, computeDocumentDurationMs(doc ?? null) + 4000),
    [doc]
  );
  const canvasWidthPx = Math.max(720, Math.ceil(msToPx(totalDurMs, pxPerSec)));

  const beginDrag = useCallback((next: DragState) => {
    dragRef.current = next;
    setDrag(next);
  }, []);

  // Native non-passive wheel listener for smooth Ctrl/Cmd+Wheel cursor zoom and Shift+Wheel scroll.
  useEffect(() => {
    const el = lanesRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey) {
        e.preventDefault();
        const st = useEditorStore.getState();
        const rect = el.getBoundingClientRect();
        const offsetX = e.clientX - rect.left;
        const tAtCursor = pxToMs(offsetX + el.scrollLeft, st.pxPerSec);
        const factor = e.deltaY < 0 ? 1.15 : 1 / 1.15;
        const nextPx = Math.min(400, Math.max(12, Math.round(st.pxPerSec * factor)));
        if (nextPx !== st.pxPerSec) {
          st.setPxPerSec(nextPx);
          requestAnimationFrame(() => {
            if (lanesRef.current) {
              lanesRef.current.scrollLeft = Math.max(0, msToPx(tAtCursor, nextPx) - offsetX);
            }
          });
        }
        return;
      }
      if (e.shiftKey && Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
        e.preventDefault();
        el.scrollLeft += e.deltaY;
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, []);

  // Global drag listeners for optimistic 60fps move, trim, cross-track drop, and fade handles.
  useEffect(() => {
    if (!isDragging) return;
    const initDrag = dragRef.current;
    if (!initDrag) return;
    const initState = useEditorStore.getState();
    const initDoc = initState.snapshot?.document ?? null;
    const excludedIds = new Set(
      initDrag.groupClips ? initDrag.groupClips.map((g) => g.id) : [initDrag.clip.id]
    );
    const snapTargets = collectSnapTargets(
      initDoc,
      editorClock.getPlayheadMs(),
      excludedIds,
      initState.snapToBeat ? timelineBeatsRef.current.beats : []
    );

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

    const onMove = (ev: MouseEvent) => {
      const cur = dragRef.current;
      if (!cur) return;
      const st = useEditorStore.getState();
      const snapThresholdMs = pxToMs(10, st.pxPerSec);
      const rawSignedDelta = Math.round(((ev.clientX - cur.origStartX) / st.pxPerSec) * 1000);
      const origAnchorEnd = cur.origAnchorEndMs ?? cur.clip.start_ms + cur.clip.duration_ms;
      let nextDrag: DragState;

      if (cur.mode === "move") {
        const isGroupMove = Boolean(cur.groupClips && cur.groupClips.length > 1);
        const minGroupStart =
          isGroupMove && cur.groupClips
            ? Math.min(...cur.groupClips.map((g) => g.origStartMs))
            : cur.clip.start_ms;
        const clampedGroupDelta = isGroupMove
          ? Math.max(-minGroupStart, rawSignedDelta)
          : rawSignedDelta;
        const rawStart = Math.max(0, cur.clip.start_ms + clampedGroupDelta);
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
        if (isGroupMove && cur.groupClips) {
          const deltaFromSnap = finalStart - cur.clip.start_ms;
          const safeDelta = Math.max(-minGroupStart, deltaFromSnap);
          finalStart = cur.clip.start_ms + safeDelta;
        }
        const nextTrackId = isGroupMove
          ? cur.originTrackId
          : resolveHoveredTrackId(ev.clientY, cur.targetTrackId, cur.originTrackKind);
        const newEnd = Math.max(0, finalStart) + cur.clip.duration_ms;
        const rippleShift =
          !isGroupMove && st.toggles.sticky && nextTrackId === cur.originTrackId
            ? newEnd > origAnchorEnd
              ? newEnd - origAnchorEnd
              : 0
            : 0;
        nextDrag = {
          ...cur,
          targetTrackId: nextTrackId,
          previewStartMs: Math.max(0, finalStart),
          snapLineMs: snapLine,
          origAnchorEndMs: origAnchorEnd,
          rippleDeltaMs: rippleShift,
        };
      } else if (cur.mode === "trim-end") {
        const nextDur = Math.max(100, cur.clip.duration_ms + rawSignedDelta);
        const maxDur =
          cur.clip.source_dur_ms && cur.clip.source_dur_ms > 0 && !cur.clip.freeze
            ? cur.clip.source_dur_ms - (cur.clip.source_start_ms ?? 0)
            : nextDur;
        const clampedDur = Math.max(100, Math.min(maxDur, nextDur));
        const rippleShift = st.toggles.sticky ? cur.clip.start_ms + clampedDur - origAnchorEnd : 0;
        nextDrag = {
          ...cur,
          previewDurMs: clampedDur,
          snapLineMs: null,
          origAnchorEndMs: origAnchorEnd,
          rippleDeltaMs: rippleShift,
        };
      } else if (cur.mode === "trim-start") {
        const clampedDelta = Math.min(cur.clip.duration_ms - 100, rawSignedDelta);
        const origSrc = cur.clip.source_start_ms ?? 0;
        const nextSrc = Math.max(0, origSrc + clampedDelta);
        const actualDelta = nextSrc - origSrc;
        const nextStart = Math.max(0, cur.clip.start_ms + actualDelta);
        const nextDur = Math.max(100, cur.clip.duration_ms - actualDelta);
        const rippleShift = st.toggles.sticky ? nextStart + nextDur - origAnchorEnd : 0;
        nextDrag = {
          ...cur,
          previewSourceStartMs: nextSrc,
          previewStartMs: nextStart,
          previewDurMs: nextDur,
          snapLineMs: null,
          origAnchorEndMs: origAnchorEnd,
          rippleDeltaMs: rippleShift,
        };
      } else {
        const maxFade = Math.min(5000, cur.clip.duration_ms);
        const origFade =
          cur.mode === "fade-in" ? (cur.clip.fade_in_ms ?? 0) : (cur.clip.fade_out_ms ?? 0);
        const deltaFade = cur.mode === "fade-in" ? rawSignedDelta : -rawSignedDelta;
        const nextFade = Math.max(
          0,
          Math.min(maxFade, Math.round((origFade + deltaFade) / 10) * 10)
        );
        editorClock.setClipOverride(
          cur.clip.id,
          cur.mode === "fade-in" ? { fade_in_ms: nextFade } : { fade_out_ms: nextFade }
        );
        nextDrag = { ...cur, previewFadeMs: nextFade, snapLineMs: null };
      }
      dragRef.current = nextDrag;
      setDrag(nextDrag);
    };

    const onUp = () => {
      const finished = dragRef.current;
      dragRef.current = null;
      setDrag(null);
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

    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
    return () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
    };
  }, [isDragging, t]);

  // Close clip context menu on Escape and clamp within viewport bounds.
  useEffect(() => {
    if (!ctxMenu) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setCtxMenu(null);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    const menuEl = ctxMenuRef.current;
    if (menuEl && typeof window !== "undefined") {
      const rect = menuEl.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        const nextX = Math.max(8, Math.min(ctxMenu.x, window.innerWidth - rect.width - 8));
        const nextY = Math.max(8, Math.min(ctxMenu.y, window.innerHeight - rect.height - 8));
        if (nextX !== ctxMenu.x) menuEl.style.left = `${nextX}px`;
        if (nextY !== ctxMenu.y) menuEl.style.top = `${nextY}px`;
      }
    }
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [ctxMenu]);

  const commitTrackGain = useCallback(
    (trackId: string, nextGainDb: number, opLabel: string) =>
      applyOps([{ op: "update_track", track_id: trackId, track_gain_db: nextGainDb }], opLabel),
    [applyOps]
  );

  if (!snapshot || !doc) return null;

  // Match Editroom zone stacking: topmost overlay video track on top down to V1 above divider; A1..An below.
  const videoTracksTopDown = [...doc.tracks.filter((tr) => tr.kind === "video")].reverse();
  const audioTracks = doc.tracks.filter((tr) => tr.kind === "audio");

  const splitSelectedAtPlayhead = () => {
    const curPlayheadMs = editorClock.getPlayheadMs();
    const targetId =
      selectedClipIds[0] ??
      doc.tracks
        .flatMap((tr) => tr.clips)
        .find((c) => curPlayheadMs > c.start_ms && curPlayheadMs < c.start_ms + c.duration_ms)?.id;
    if (!targetId) return;
    void applyOps(
      [{ op: "split_clip", clip_id: targetId, split_time_ms: curPlayheadMs, keep_linked: true }],
      t("editor.op.splitClip")
    );
  };

  const deleteSelected = (ripple: boolean) => {
    if (selectedClipIds.length === 0) return;
    void applyOps(
      [{ op: "delete_clips", clip_ids: selectedClipIds, ripple, keep_linked: true }],
      ripple ? t("editor.op.rippleDelete") : t("editor.op.deleteClips")
    );
    selectClips([]);
  };

  const zoomToFit = () => {
    const contentDur = Math.max(2000, computeDocumentDurationMs(doc));
    const elWidth = lanesRef.current?.clientWidth || 800;
    const fit = Math.floor(((elWidth - 40) / contentDur) * 1000);
    setPxPerSec(fit);
  };

  const timeFromPointer = (clientX: number): number => {
    const rect = lanesRef.current?.getBoundingClientRect();
    if (!rect) return 0;
    const x = clientX - rect.left + (lanesRef.current?.scrollLeft ?? 0);
    return pxToMs(x, pxPerSec);
  };

  const startRulerScrub = (downEvt: React.MouseEvent<HTMLDivElement>) => {
    downEvt.preventDefault();
    rulerScrubCleanupRef.current?.();
    const initialMs = timeFromPointer(downEvt.clientX);
    if (useEditorStore.getState().playing) {
      useEditorStore.getState().setPlaying(false);
    }
    setPlayheadMs(initialMs);

    const onMove = (mv: MouseEvent) => {
      editorClock.setPlayheadMs(timeFromPointer(mv.clientX), { syncStore: false });
    };
    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      if (rulerScrubCleanupRef.current === cleanup) {
        rulerScrubCleanupRef.current = null;
      }
    };
    const onUp = (upEvt: MouseEvent) => {
      cleanup();
      setPlayheadMs(timeFromPointer(upEvt.clientX));
    };
    rulerScrubCleanupRef.current = cleanup;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const tickIntervalMs = pxPerSec >= 100 ? 1000 : pxPerSec >= 35 ? 2000 : 5000;
  const ticks: number[] = [];
  for (let ms = 0; ms <= totalDurMs; ms += tickIntervalMs) {
    ticks.push(ms);
  }

  const renderTrackHeaderRow = (tr: Track) => {
    const isSelTrack = selectedTrackId === tr.id;
    return (
      <div key={tr.id} className="editor-track-header" style={{ height: `${trackHeight}px` }}>
        <div className="editor-track-header__top">
          <button
            type="button"
            className={`editor-track-header__name ${isSelTrack ? "editor-track-header__name--selected" : ""}`}
            onClick={() => selectTrack(tr.id)}
          >
            {tr.name}
          </button>
          <div className="editor-track-header__icons">
            {tr.kind === "video" && (
              <button
                type="button"
                className={`editor-icon-btn ${tr.hidden ? "editor-icon-btn--active" : ""}`}
                onClick={() =>
                  void applyOps(
                    [{ op: "update_track", track_id: tr.id, track_hidden: !tr.hidden }],
                    t("editor.op.updateTrack")
                  )
                }
                title={t("editor.track.hide")}
                aria-label={t("editor.track.hide")}
              >
                {tr.hidden ? <EyeOff size={12} /> : <Eye size={12} />}
              </button>
            )}
            {tr.kind === "audio" && (
              <>
                <button
                  type="button"
                  className={`editor-icon-btn ${tr.muted ? "editor-icon-btn--active" : ""}`}
                  onClick={() =>
                    void applyOps(
                      [{ op: "update_track", track_id: tr.id, track_muted: !tr.muted }],
                      t("editor.op.updateTrack")
                    )
                  }
                  title={t("editor.track.mute")}
                  aria-label={t("editor.track.mute")}
                >
                  M
                </button>
                <button
                  type="button"
                  className={`editor-icon-btn ${tr.solo ? "editor-icon-btn--active" : ""}`}
                  onClick={() =>
                    void applyOps(
                      [{ op: "update_track", track_id: tr.id, track_solo: !tr.solo }],
                      t("editor.op.updateTrack")
                    )
                  }
                  title={t("editor.track.solo")}
                  aria-label={t("editor.track.solo")}
                >
                  S
                </button>
              </>
            )}
            <button
              type="button"
              className={`editor-icon-btn ${tr.locked ? "editor-icon-btn--active" : ""}`}
              onClick={() =>
                void applyOps(
                  [{ op: "update_track", track_id: tr.id, track_locked: !tr.locked }],
                  t("editor.op.updateTrack")
                )
              }
              title={t("editor.track.lock")}
              aria-label={t("editor.track.lock")}
            >
              {tr.locked ? <Lock size={11} /> : <Unlock size={11} />}
            </button>
          </div>
        </div>

        {tr.kind === "audio" && (
          <div className="editor-track-header__audio">
            <TrackGainPill
              trackId={tr.id}
              gainDb={tr.gain_db ?? 0}
              title={t("editor.track.gainDb")}
              opLabel={t("editor.op.updateTrack")}
              onCommit={commitTrackGain}
            />

            {audioTracks.length > 1 && (
              <select
                className="editor-duck-select"
                value={tr.duck_under_track_id || ""}
                onChange={(e) =>
                  void applyOps(
                    [
                      {
                        op: "update_track",
                        track_id: tr.id,
                        duck_under_track_id: e.target.value,
                        duck_db: e.target.value ? -8 : 0,
                      },
                    ],
                    t("editor.op.updateTrack")
                  )
                }
                title={t("editor.track.duckUnder")}
                aria-label={t("editor.track.duckUnder")}
              >
                <option value="">{t("editor.track.noDuck")}</option>
                {audioTracks
                  .filter((other) => other.id !== tr.id)
                  .map((other) => (
                    <option key={other.id} value={other.id}>
                      ↳ {other.name}
                    </option>
                  ))}
              </select>
            )}

            <TrackVuMeter trackId={tr.id} title={t("editor.track.vuMeter")} />
          </div>
        )}
      </div>
    );
  };

  const renderTrackLane = (tr: Track, laneIdx: number) => {
    const isGroupMove = Boolean(
      drag && drag.mode === "move" && drag.groupClips && drag.groupClips.length > 1
    );
    const dragDeltaMs = drag ? drag.previewStartMs - drag.clip.start_ms : 0;

    // Clips belonging visually to this lane: own clips (except moved away) + cross-track dragged clip targeting this track.
    const visibleClips: Clip[] = [];
    for (const cl of tr.clips) {
      if (
        !isGroupMove &&
        drag &&
        drag.mode === "move" &&
        drag.clip.id === cl.id &&
        drag.targetTrackId !== tr.id
      ) {
        continue;
      }
      visibleClips.push(cl);
    }
    if (
      !isGroupMove &&
      drag &&
      drag.mode === "move" &&
      drag.targetTrackId === tr.id &&
      drag.originTrackId !== tr.id
    ) {
      visibleClips.push(drag.clip);
    }

    const isCrossDropTarget =
      (!isGroupMove &&
        drag &&
        drag.mode === "move" &&
        drag.targetTrackId === tr.id &&
        drag.originTrackId !== tr.id) ||
      dropPreview?.trackId === tr.id;

    return (
      <div
        key={tr.id}
        data-track-id={tr.id}
        data-track-kind={tr.kind}
        className={`editor-track-lane ${laneIdx % 2 === 1 ? "editor-track-lane--alt" : ""} ${isCrossDropTarget ? "editor-track-lane--drop-target" : ""}`}
        style={{ height: `${trackHeight}px` }}
        onMouseDown={(e) => {
          if (e.button !== 0 || e.target !== e.currentTarget || toolMode !== "select") return;
          const canvasEl = canvasRef.current;
          if (!canvasEl) return;
          marqueeCleanupRef.current?.();
          const rect = canvasEl.getBoundingClientRect();
          const startX = e.clientX - rect.left;
          const startY = e.clientY - rect.top;
          const baseIds = useEditorStore.getState().selectedClipIds;
          marqueeRef.current = {
            active: false,
            startX,
            startY,
            curX: startX,
            curY: startY,
            additive: e.ctrlKey || e.metaKey || e.shiftKey,
            baseIds,
          };

          const onMove = (mv: MouseEvent) => {
            const cur = marqueeRef.current;
            const cEl = canvasRef.current;
            if (!cur || !cEl) return;
            const r = cEl.getBoundingClientRect();
            const curX = mv.clientX - r.left;
            const curY = mv.clientY - r.top;
            const movedEnough = cur.active || Math.hypot(curX - cur.startX, curY - cur.startY) >= 4;
            const nextMarquee: MarqueeState = { ...cur, active: movedEnough, curX, curY };
            marqueeRef.current = nextMarquee;
            if (!movedEnough) return;

            setMarquee(nextMarquee);
            const leftClient = r.left + Math.min(cur.startX, curX);
            const rightClient = r.left + Math.max(cur.startX, curX);
            const topClient = r.top + Math.min(cur.startY, curY);
            const bottomClient = r.top + Math.max(cur.startY, curY);
            const hits: string[] = [];
            for (const el of cEl.querySelectorAll<HTMLElement>("[data-clip-id]")) {
              const cr = el.getBoundingClientRect();
              const overlaps = !(
                cr.right < leftClient ||
                cr.left > rightClient ||
                cr.bottom < topClient ||
                cr.top > bottomClient
              );
              if (overlaps) {
                const cid = el.getAttribute("data-clip-id");
                if (cid) hits.push(cid);
              }
            }
            const nextSel = cur.additive ? Array.from(new Set([...cur.baseIds, ...hits])) : hits;
            selectClips(nextSel, tr.id);
          };

          const cleanup = () => {
            window.removeEventListener("mousemove", onMove);
            window.removeEventListener("mouseup", onUp);
            if (marqueeCleanupRef.current === cleanup) {
              marqueeCleanupRef.current = null;
            }
          };

          const onUp = () => {
            const cur = marqueeRef.current;
            marqueeRef.current = null;
            setMarquee(null);
            cleanup();
            if (cur?.active) {
              justMarqueedRef.current = true;
              requestAnimationFrame(() => {
                justMarqueedRef.current = false;
              });
            }
          };

          marqueeCleanupRef.current = cleanup;
          window.addEventListener("mousemove", onMove);
          window.addEventListener("mouseup", onUp);
        }}
        onClick={(e) => {
          if (justMarqueedRef.current) {
            justMarqueedRef.current = false;
            return;
          }
          if (e.target === e.currentTarget) {
            selectClips([], tr.id);
            setPlayheadMs(timeFromPointer(e.clientX));
          }
        }}
        onDragOver={(e) => {
          if (e.dataTransfer?.types?.includes("application/x-dezuxk-media-id")) {
            e.preventDefault();
            const rawMs = timeFromPointer(e.clientX);
            const targets = collectSnapTargets(
              doc,
              editorClock.getPlayheadMs(),
              new Set(),
              snapToBeat ? timelineBeats.beats : []
            );
            const snapped = snapTimeMs(rawMs, targets, pxToMs(10, pxPerSec), toggles.snap);
            setDropPreview({ trackId: tr.id, startMs: snapped, durationMs: 4000 });
          }
        }}
        onDragLeave={() => {
          setDropPreview((cur) => (cur?.trackId === tr.id ? null : cur));
        }}
        onDrop={(e) => {
          setDropPreview(null);
          const mediaId = e.dataTransfer?.getData("application/x-dezuxk-media-id");
          if (!mediaId) return;
          e.preventDefault();
          const item = doc.media_bin.find((m) => m.id === mediaId);
          if (!item) return;
          const compatible = item.kind === "audio" ? tr.kind === "audio" : tr.kind === "video";
          const targetTrackId = compatible
            ? tr.id
            : (doc.tracks.find((k) => k.kind === (item.kind === "audio" ? "audio" : "video"))?.id ??
              tr.id);
          const rawMs = timeFromPointer(e.clientX);
          const targets = collectSnapTargets(
            doc,
            editorClock.getPlayheadMs(),
            new Set(),
            snapToBeat ? timelineBeats.beats : []
          );
          const snapped = snapTimeMs(rawMs, targets, pxToMs(10, pxPerSec), toggles.snap);
          const dur = item.duration_ms && item.duration_ms > 0 ? item.duration_ms : 5000;
          void applyOps(
            [
              {
                op: "add_clip",
                track_id: targetTrackId,
                linked_audio: item.kind === "video" && Boolean(item.has_audio),
                clip: {
                  id: "",
                  track_id: targetTrackId,
                  kind: item.kind,
                  media_id: item.id,
                  asset_id: item.asset_id,
                  media_path: item.media_path,
                  name: item.name,
                  start_ms: snapped,
                  duration_ms: dur,
                  source_start_ms: 0,
                  source_dur_ms: item.duration_ms || dur,
                },
              },
            ],
            t("editor.op.addClip")
          );
        }}
      >
        {dropPreview && dropPreview.trackId === tr.id && (
          <div
            className="editor-drop-ghost"
            style={{
              left: `${msToPx(dropPreview.startMs, pxPerSec)}px`,
              width: `${Math.max(24, msToPx(dropPreview.durationMs, pxPerSec))}px`,
            }}
          />
        )}

        {visibleClips.map((cl) => {
          const isClipDragging = Boolean(drag && drag.clip.id === cl.id);
          const isGroupMemberDragging = Boolean(
            isGroupMove && !isClipDragging && drag?.groupClips?.some((g) => g.id === cl.id)
          );
          const isRipplePreviewed = Boolean(
            !isClipDragging &&
            !isGroupMemberDragging &&
            drag &&
            drag.rippleDeltaMs &&
            toggles.sticky &&
            tr.id === drag.targetTrackId &&
            cl.start_ms >= (drag.origAnchorEndMs ?? drag.clip.start_ms + drag.clip.duration_ms)
          );
          const visStart = isClipDragging
            ? drag!.previewStartMs
            : isGroupMemberDragging
              ? Math.max(0, cl.start_ms + dragDeltaMs)
              : isRipplePreviewed
                ? Math.max(0, cl.start_ms + (drag!.rippleDeltaMs ?? 0))
                : cl.start_ms;
          const visDur = isClipDragging ? drag!.previewDurMs : cl.duration_ms;
          const visSourceStart = isClipDragging
            ? drag!.previewSourceStartMs
            : (cl.source_start_ms ?? 0);
          const visFadeIn =
            isClipDragging && drag!.mode === "fade-in" ? drag!.previewFadeMs : (cl.fade_in_ms ?? 0);
          const visFadeOut =
            isClipDragging && drag!.mode === "fade-out"
              ? drag!.previewFadeMs
              : (cl.fade_out_ms ?? 0);
          const leftPx = msToPx(visStart, pxPerSec);
          const widthPx = Math.max(14, msToPx(visDur, pxPerSec));
          const selected = selectedClipIds.includes(cl.id);
          const agentHi = agentHighlightedClipIds.includes(cl.id);
          const mediaItem = cl.media_id
            ? doc.media_bin.find((m) => m.id === cl.media_id)
            : undefined;
          const cacheUrls = cl.media_id ? snapshot.cache_urls?.[cl.media_id] : undefined;
          const isAudioClip = tr.kind === "audio" || cl.kind === "audio";
          const waveKey = mediaItem?.waveform_path
            ? `${snapshot.record.id}:${mediaItem.id}:${mediaItem.waveform_path}`
            : "";
          const peaks = isAudioClip && waveKey ? waveformPeaks[waveKey] : undefined;
          const stripUrl =
            !isAudioClip &&
            tr.kind === "video" &&
            cl.kind === "video" &&
            toggles.strip &&
            cacheUrls?.filmstrip_url
              ? resolveMediaHttpUrl(cacheUrls.filmstrip_url, endpoint)
              : "";
          const fadeInWidth = Math.min(widthPx, msToPx(visFadeIn, pxPerSec));
          const fadeOutWidth = Math.min(widthPx, msToPx(visFadeOut, pxPerSec));

          return (
            <div
              key={cl.id}
              data-clip-id={cl.id}
              className={`editor-clip editor-clip--${cl.kind} ${selected ? "editor-clip--selected" : ""} ${agentHi ? "editor-clip--agent-highlight" : ""}`}
              style={{
                left: `${leftPx}px`,
                width: `${widthPx}px`,
              }}
              onMouseDown={(e) => {
                e.stopPropagation();
                if (toolMode === "razor") {
                  const cutMs = timeFromPointer(e.clientX);
                  if (cutMs > cl.start_ms && cutMs < cl.start_ms + cl.duration_ms) {
                    void applyOps(
                      [
                        {
                          op: "split_clip",
                          clip_id: cl.id,
                          split_time_ms: cutMs,
                          keep_linked: true,
                        },
                      ],
                      t("editor.op.splitClip")
                    );
                  }
                  return;
                }
                if (e.ctrlKey || e.metaKey) {
                  const nextIds = selectedClipIds.includes(cl.id)
                    ? selectedClipIds.filter((id) => id !== cl.id)
                    : [...selectedClipIds, cl.id];
                  selectClips(nextIds, tr.id);
                  lastAnchorClipRef.current = { trackId: tr.id, clipId: cl.id };
                  return;
                }
                if (e.shiftKey) {
                  const sorted = [...tr.clips].sort((a, b) => a.start_ms - b.start_ms);
                  const clickIdx = sorted.findIndex((c) => c.id === cl.id);
                  const anchorId =
                    lastAnchorClipRef.current?.trackId === tr.id
                      ? lastAnchorClipRef.current.clipId
                      : (sorted.find((c) => selectedClipIds.includes(c.id))?.id ?? cl.id);
                  const anchorIdx = sorted.findIndex((c) => c.id === anchorId);
                  const lo = Math.min(clickIdx, anchorIdx >= 0 ? anchorIdx : clickIdx);
                  const hi = Math.max(clickIdx, anchorIdx >= 0 ? anchorIdx : clickIdx);
                  selectClips(
                    sorted.slice(lo, hi + 1).map((c) => c.id),
                    tr.id
                  );
                  return;
                }

                const keepGroup = selectedClipIds.includes(cl.id) && selectedClipIds.length > 1;
                const activeIds = keepGroup ? selectedClipIds : [cl.id];
                if (!keepGroup) {
                  selectClips([cl.id], tr.id);
                }
                lastAnchorClipRef.current = { trackId: tr.id, clipId: cl.id };

                if (!tr.locked) {
                  const activeSet = new Set(activeIds);
                  const linkIdsInGroup = new Set<string>();
                  const allGroupEntries: GroupClipEntry[] = [];
                  if (activeIds.length > 1) {
                    for (const trackItem of doc.tracks) {
                      for (const clipItem of trackItem.clips) {
                        if (activeSet.has(clipItem.id) && clipItem.link_id) {
                          if (linkIdsInGroup.has(clipItem.link_id)) {
                            // second clip in link group found
                          }
                          linkIdsInGroup.add(clipItem.link_id);
                        }
                      }
                    }
                    const linkCounts = new Map<string, number>();
                    for (const trackItem of doc.tracks) {
                      for (const clipItem of trackItem.clips) {
                        if (activeSet.has(clipItem.id) && clipItem.link_id) {
                          linkCounts.set(
                            clipItem.link_id,
                            (linkCounts.get(clipItem.link_id) ?? 0) + 1
                          );
                        }
                      }
                    }
                    for (const trackItem of doc.tracks) {
                      for (const clipItem of trackItem.clips) {
                        if (activeSet.has(clipItem.id)) {
                          allGroupEntries.push({
                            id: clipItem.id,
                            trackId: trackItem.id,
                            origStartMs: clipItem.start_ms,
                            origDurMs: clipItem.duration_ms,
                            hasLinkedPartnerInGroup: Boolean(
                              clipItem.link_id && (linkCounts.get(clipItem.link_id) ?? 0) > 1
                            ),
                          });
                        }
                      }
                    }
                  }
                  beginDrag({
                    mode: "move",
                    clip: cl,
                    originTrackId: tr.id,
                    originTrackKind: tr.kind,
                    targetTrackId: tr.id,
                    origStartX: e.clientX,
                    previewStartMs: cl.start_ms,
                    previewDurMs: cl.duration_ms,
                    previewSourceStartMs: cl.source_start_ms ?? 0,
                    previewFadeMs: 0,
                    snapLineMs: null,
                    origAnchorEndMs: cl.start_ms + cl.duration_ms,
                    groupClips: allGroupEntries.length > 1 ? allGroupEntries : undefined,
                  });
                }
              }}
              onContextMenu={(e) => {
                e.preventDefault();
                selectClips([cl.id], tr.id);
                const winW = typeof window !== "undefined" ? window.innerWidth : 1280;
                const winH = typeof window !== "undefined" ? window.innerHeight : 720;
                setCtxMenu({
                  x: Math.max(8, Math.min(e.clientX, winW - 200)),
                  y: Math.max(8, Math.min(e.clientY, winH - 220)),
                  clip: cl,
                  track: tr,
                });
              }}
            >
              {stripUrl && (
                <ClipFilmstrip
                  stripUrl={stripUrl}
                  cols={mediaItem?.filmstrip_cols || 4}
                  rows={mediaItem?.filmstrip_rows || 1}
                  sourceStartMs={visSourceStart}
                  durationMs={visDur}
                  sourceDurMs={cl.source_dur_ms || mediaItem?.duration_ms || visDur}
                  widthPx={widthPx}
                  trackHeight={trackHeight}
                />
              )}

              {peaks && peaks.length > 0 && (
                <ClipWaveform
                  peaks={peaks}
                  sourceStartMs={visSourceStart}
                  durationMs={visDur}
                  sourceDurMs={cl.source_dur_ms || mediaItem?.duration_ms || visDur}
                  widthPx={widthPx}
                />
              )}

              {cl.transition_in && cl.transition_in.duration_ms > 0 && (
                <div
                  className="editor-clip__transition-hatch"
                  style={{
                    width: `${Math.min(widthPx, msToPx(cl.transition_in.duration_ms, pxPerSec))}px`,
                  }}
                  aria-hidden="true"
                />
              )}

              {fadeInWidth > 0 && (
                <ClipFadeOverlay
                  kind="in"
                  fadeWidthPx={fadeInWidth}
                  curve={cl.fade_in_curve}
                  active={Boolean(isClipDragging && drag?.mode === "fade-in")}
                />
              )}
              {fadeOutWidth > 0 && (
                <ClipFadeOverlay
                  kind="out"
                  fadeWidthPx={fadeOutWidth}
                  curve={cl.fade_out_curve}
                  active={Boolean(isClipDragging && drag?.mode === "fade-out")}
                />
              )}

              {!tr.locked && toolMode === "select" && (
                <div
                  className="editor-clip__trim editor-clip__trim--left"
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    beginDrag({
                      mode: "trim-start",
                      clip: cl,
                      originTrackId: tr.id,
                      originTrackKind: tr.kind,
                      targetTrackId: tr.id,
                      origStartX: e.clientX,
                      previewStartMs: cl.start_ms,
                      previewDurMs: cl.duration_ms,
                      previewSourceStartMs: cl.source_start_ms ?? 0,
                      previewFadeMs: 0,
                      snapLineMs: null,
                    });
                  }}
                />
              )}

              {!tr.locked && toolMode === "select" && widthPx >= 36 && (
                <>
                  <div
                    role="slider"
                    aria-label={t("editor.timeline.fadeInHandle")}
                    aria-valuemin={0}
                    aria-valuemax={Math.min(5000, cl.duration_ms)}
                    aria-valuenow={visFadeIn}
                    title={t("editor.timeline.fadeInHandle")}
                    className={`editor-clip__fade-handle ${isClipDragging && drag?.mode === "fade-in" ? "editor-clip__fade-handle--active" : ""}`}
                    style={{ left: `${Math.max(4, Math.min(widthPx - 12, fadeInWidth))}px` }}
                    onMouseDown={(e) => {
                      e.stopPropagation();
                      beginDrag({
                        mode: "fade-in",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: cl.fade_in_ms ?? 0,
                        snapLineMs: null,
                      });
                    }}
                  />
                  <div
                    role="slider"
                    aria-label={t("editor.timeline.fadeOutHandle")}
                    aria-valuemin={0}
                    aria-valuemax={Math.min(5000, cl.duration_ms)}
                    aria-valuenow={visFadeOut}
                    title={t("editor.timeline.fadeOutHandle")}
                    className={`editor-clip__fade-handle ${isClipDragging && drag?.mode === "fade-out" ? "editor-clip__fade-handle--active" : ""}`}
                    style={{
                      right: `${Math.max(4, Math.min(widthPx - 12, fadeOutWidth))}px`,
                    }}
                    onMouseDown={(e) => {
                      e.stopPropagation();
                      beginDrag({
                        mode: "fade-out",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: cl.fade_out_ms ?? 0,
                        snapLineMs: null,
                      });
                    }}
                  />
                </>
              )}

              <div className="editor-clip__label">
                {cl.transition_in && (
                  <span className="editor-clip__trans-badge">
                    {isMessageKey(`editor.inspector.transition.${cl.transition_in.kind}`)
                      ? t(`editor.inspector.transition.${cl.transition_in.kind}`)
                      : cl.transition_in.kind}
                  </span>
                )}
                {cl.link_id && <Link2 size={10} />}
                {cl.freeze && <Snowflake size={10} />}
                {cl.reversed && <RotateCcw size={10} />}
                <span>{cl.name}</span>
                {tr.kind === "audio" && (cl.gain_db ?? 0) !== 0 && (
                  <span className="editor-clip__meta-badge">{(cl.gain_db ?? 0).toFixed(1)}dB</span>
                )}
              </div>

              {!tr.locked && toolMode === "select" && (
                <div
                  className="editor-clip__trim editor-clip__trim--right"
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    beginDrag({
                      mode: "trim-end",
                      clip: cl,
                      originTrackId: tr.id,
                      originTrackKind: tr.kind,
                      targetTrackId: tr.id,
                      origStartX: e.clientX,
                      previewStartMs: cl.start_ms,
                      previewDurMs: cl.duration_ms,
                      previewSourceStartMs: cl.source_start_ms ?? 0,
                      previewFadeMs: 0,
                      snapLineMs: null,
                    });
                  }}
                />
              )}
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <section
      className="editor-pane editor-timeline"
      aria-label={t("editor.timeline.title")}
      onClick={() => ctxMenu && setCtxMenu(null)}
    >
      <div className="editor-timeline__toolbar">
        <div className="editor-tool-group">
          <div className="editor-segmented">
            <Button
              variant={toolMode === "select" ? "primary" : "ghost"}
              size="xs"
              onClick={() => setToolMode("select")}
              title={`${t("editor.timeline.toolSelect")} (${activeShortcuts.tool_select})`}
              aria-label={t("editor.timeline.toolSelect")}
            >
              <MousePointer size={12} />
              <span>{activeShortcuts.tool_select}</span>
            </Button>
            <Button
              variant={toolMode === "razor" ? "primary" : "ghost"}
              size="xs"
              onClick={() => setToolMode("razor")}
              title={`${t("editor.timeline.toolRazor")} (${activeShortcuts.tool_razor})`}
              aria-label={t("editor.timeline.toolRazor")}
            >
              <Scissors size={12} />
              <span>{activeShortcuts.tool_razor}</span>
            </Button>
          </div>
          <Button
            variant="ghost"
            size="xs"
            onClick={splitSelectedAtPlayhead}
            title={`${t("editor.timeline.split")} (${activeShortcuts.split})`}
          >
            <Scissors size={12} />
            <span>{t("editor.timeline.split")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            disabled={selectedClipIds.length === 0}
            onClick={() => deleteSelected(false)}
            title={`${t("editor.timeline.delete")} (${activeShortcuts.delete})`}
          >
            <Trash2 size={12} />
            <span>{t("editor.timeline.delete")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            disabled={selectedClipIds.length === 0}
            onClick={() => deleteSelected(true)}
            title={`${t("editor.timeline.rippleDelete")} (${activeShortcuts.ripple_delete})`}
          >
            <span>{t("editor.timeline.rippleDelete")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            onClick={() => void applyOps([{ op: "close_gaps" }], t("editor.op.closeGaps"))}
          >
            <span>{t("editor.timeline.closeGaps")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            onClick={() =>
              void applyOps(
                [{ op: "set_in_out", in_point_ms: editorClock.getPlayheadMs() }],
                t("editor.op.setIn")
              )
            }
            title={`${t("editor.op.setIn")} (${activeShortcuts.set_in})`}
          >
            {t("editor.timeline.setIn")}
          </Button>
          <Button
            variant="ghost"
            size="xs"
            onClick={() =>
              void applyOps(
                [{ op: "set_in_out", out_point_ms: editorClock.getPlayheadMs() }],
                t("editor.op.setOut")
              )
            }
            title={`${t("editor.op.setOut")} (${activeShortcuts.set_out})`}
          >
            {t("editor.timeline.setOut")}
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              const curPlayheadMs = editorClock.getPlayheadMs();
              void applyOps(
                [
                  {
                    op: "add_marker",
                    marker: {
                      id: "",
                      time_ms: curPlayheadMs,
                      name: t("editor.timeline.markerName", {
                        time: formatTimecode(curPlayheadMs, doc.fps),
                      }),
                    },
                  },
                ],
                t("editor.op.addMarker")
              );
            }}
            title={`${t("editor.timeline.addMarker")} (${activeShortcuts.add_marker})`}
            aria-label={t("editor.timeline.addMarker")}
          >
            <Bookmark size={12} />
          </Button>
        </div>

        <div className="editor-chip-group">
          <div className="editor-segmented">
            {(["strip", "snap", "sticky", "skim", "audioScrub"] as const).map((k) => (
              <button
                key={k}
                type="button"
                className={`editor-chip ${toggles[k] ? "editor-chip--on" : ""}`}
                onClick={() => toggleOption(k)}
              >
                {k === "snap" && <Magnet size={11} />}
                <span>{t(`editor.timeline.toggle.${k}`)}</span>
              </button>
            ))}
            <button
              type="button"
              className={`editor-chip ${snapToBeat ? "editor-chip--on" : ""}`}
              onClick={() => setSnapToBeat(!snapToBeat)}
            >
              <AudioLines size={11} />
              <span>{t("editor.timeline.toggle.beatSnap")}</span>
            </button>
          </div>

          <Button
            variant="ghost"
            size="xs"
            disabled={timelineBeats.beats.length === 0}
            onClick={() =>
              void cutToBeat({
                target_track_id: selectedTrackId ?? undefined,
                every_n_beats: 1,
              })
            }
          >
            <Zap size={12} />
            <span>{t("editor.timeline.cutToBeat")}</span>
          </Button>

          <input
            type="range"
            className="editor-range editor-zoom-slider"
            min={12}
            max={400}
            value={pxPerSec}
            onChange={(e) => setPxPerSec(Number(e.target.value))}
            aria-label={t("editor.timeline.zoom")}
          />
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={zoomToFit}
            title={t("editor.timeline.zoomFit")}
            aria-label={t("editor.timeline.zoomFit")}
          >
            <Maximize2 size={12} />
          </Button>
          <input
            type="range"
            className="editor-range editor-height-slider"
            min={44}
            max={120}
            value={trackHeight}
            onChange={(e) => setTrackHeight(Number(e.target.value))}
            aria-label={t("editor.timeline.trackHeight")}
          />
        </div>
      </div>

      <div className="editor-timeline__body">
        <div className="editor-track-headers">
          <TimelineTimecodeReadout fps={doc.fps} />

          <div className="editor-zone-action">
            <button
              type="button"
              className="editor-zone-btn"
              onClick={() =>
                void applyOps([{ op: "add_track", track_kind: "video" }], t("editor.op.addTrack"))
              }
              title={t("editor.timeline.addVideoTrackTitle")}
              aria-label={t("editor.timeline.addVideoTrackTitle")}
            >
              <Plus size={11} />
              <span>{t("editor.timeline.addVideoTrack")}</span>
            </button>
          </div>

          {videoTracksTopDown.map(renderTrackHeaderRow)}

          <div className="editor-zone-divider" aria-hidden="true" />

          {audioTracks.map(renderTrackHeaderRow)}

          <div className="editor-zone-action">
            <button
              type="button"
              className="editor-zone-btn"
              onClick={() =>
                void applyOps([{ op: "add_track", track_kind: "audio" }], t("editor.op.addTrack"))
              }
              title={t("editor.timeline.addAudioTrackTitle")}
              aria-label={t("editor.timeline.addAudioTrackTitle")}
            >
              <Plus size={11} />
              <span>{t("editor.timeline.addAudioTrack")}</span>
            </button>
          </div>

          {(doc.captions?.blocks?.length ?? 0) > 0 && (
            <div
              className="editor-track-header"
              style={{ height: `${Math.max(40, Math.round(trackHeight * 0.72))}px` }}
            >
              <div className="editor-track-header__top">
                <span className="editor-track-header__name">
                  {t("editor.timeline.captionsTrack")}
                </span>
              </div>
            </div>
          )}
        </div>

        <div
          ref={lanesRef}
          className={`editor-lanes-scroll ${toolMode === "razor" ? "editor-lanes-scroll--razor" : ""}`}
          onMouseMove={(e) => {
            if (toggles.skim && !useEditorStore.getState().playing && !isDragging) {
              editorClock.setSkimMs(timeFromPointer(e.clientX), { syncStore: false });
            }
          }}
          onMouseLeave={() => editorClock.setSkimMs(null, { syncStore: false })}
        >
          <div
            ref={canvasRef}
            className="editor-lanes-canvas"
            style={{ width: `${canvasWidthPx}px` }}
          >
            {timelineBeats.beats.length > 0 && (
              <div className="editor-beat-grid" aria-hidden="true">
                {timelineBeats.beats.map((bMs) => (
                  <div
                    key={bMs}
                    className={`editor-beat-line ${timelineBeats.bars.has(bMs) ? "editor-beat-line--bar" : ""}`}
                    style={{ left: `${msToPx(bMs, pxPerSec)}px` }}
                  />
                ))}
              </div>
            )}

            <div className="editor-ruler" onMouseDown={startRulerScrub}>
              {(doc.in_point_ms != null || doc.out_point_ms != null) && (
                <div
                  className="editor-ruler__inout"
                  style={{
                    left: `${msToPx(doc.in_point_ms ?? 0, pxPerSec)}px`,
                    width: `${Math.max(
                      4,
                      msToPx((doc.out_point_ms ?? totalDurMs) - (doc.in_point_ms ?? 0), pxPerSec)
                    )}px`,
                  }}
                />
              )}

              {ticks.map((ms) => (
                <div
                  key={ms}
                  className="editor-ruler__tick"
                  style={{ left: `${msToPx(ms, pxPerSec)}px` }}
                >
                  <span>{(ms / 1000).toFixed(0)}s</span>
                </div>
              ))}

              {doc.markers.map((mk) => (
                <button
                  key={mk.id}
                  type="button"
                  className="editor-ruler__marker"
                  style={{ left: `${msToPx(mk.time_ms, pxPerSec)}px` }}
                  title={mk.name}
                  aria-label={mk.name}
                  onMouseDown={(e) => e.stopPropagation()}
                  onClick={(e) => {
                    e.stopPropagation();
                    setPlayheadMs(mk.time_ms);
                  }}
                  onDoubleClick={(e) => {
                    e.stopPropagation();
                    void applyOps(
                      [{ op: "delete_marker", marker_id: mk.id }],
                      t("editor.op.deleteMarker")
                    );
                  }}
                />
              ))}
            </div>

            <div className="editor-zone-spacer-lane" aria-hidden="true" />

            {videoTracksTopDown.map((tr, i) => renderTrackLane(tr, i))}

            <div className="editor-zone-divider-lane" aria-hidden="true" />

            {audioTracks.map((tr, i) => renderTrackLane(tr, i))}

            <div className="editor-zone-spacer-lane" aria-hidden="true" />

            {(doc.captions?.blocks?.length ?? 0) > 0 && (
              <div
                className="editor-track-lane editor-track-lane--captions"
                style={{ height: `${Math.max(40, Math.round(trackHeight * 0.72))}px` }}
              >
                {doc.captions?.blocks?.map((blk) => {
                  const blkLeft = msToPx(blk.start_ms, pxPerSec);
                  const blkWidth = Math.max(12, msToPx(blk.end_ms - blk.start_ms, pxPerSec));
                  const isSel = selectedCaptionBlockId === blk.id;
                  return (
                    <div
                      key={blk.id}
                      role="button"
                      tabIndex={0}
                      className={`editor-clip editor-clip--caption ${isSel ? "editor-clip--selected" : ""}`}
                      style={{ left: `${blkLeft}px`, width: `${blkWidth}px` }}
                      onClick={(e) => {
                        e.stopPropagation();
                        selectCaptionBlock(blk.id);
                        setPlayheadMs(blk.start_ms);
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          selectCaptionBlock(blk.id);
                          setPlayheadMs(blk.start_ms);
                        }
                      }}
                    >
                      <div className="editor-clip__label">
                        <span>{blk.text}</span>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}

            {drag && drag.snapLineMs != null && (
              <div
                className="editor-snap-guide"
                style={{ left: `${msToPx(drag.snapLineMs, pxPerSec)}px` }}
                aria-hidden="true"
              />
            )}

            {marquee && marquee.active && (
              <div
                className="editor-marquee-box"
                data-testid="timeline-marquee-box"
                style={{
                  left: `${Math.min(marquee.startX, marquee.curX)}px`,
                  top: `${Math.min(marquee.startY, marquee.curY)}px`,
                  width: `${Math.abs(marquee.curX - marquee.startX)}px`,
                  height: `${Math.abs(marquee.curY - marquee.startY)}px`,
                }}
                aria-hidden="true"
              />
            )}

            {agentPresence && (
              <div
                className="editor-agent-cursor"
                data-testid="agent-live-cursor"
                style={{ left: `${msToPx(agentPresence.timeMs ?? 0, pxPerSec)}px` }}
                aria-live="polite"
              >
                <div className="editor-agent-cursor__pill">
                  <span className="editor-agent-cursor__dot" />
                  <span>{agentPresence.label}</span>
                </div>
                <div className="editor-agent-cursor__line" />
              </div>
            )}

            <TimelineSkimOverlay pxPerSec={pxPerSec} />
            <TimelinePlayheadOverlay pxPerSec={pxPerSec} lanesRef={lanesRef} />
          </div>
        </div>
      </div>

      <TimelineZoomBar
        lanesRef={lanesRef}
        canvasWidthPx={canvasWidthPx}
        totalDurMs={totalDurMs}
        pxPerSec={pxPerSec}
        onChangePxPerSec={setPxPerSec}
      />

      {ctxMenu && (
        <div
          ref={ctxMenuRef}
          role="menu"
          className="editor-context-menu"
          style={{ left: `${ctxMenu.x}px`, top: `${ctxMenu.y}px` }}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            role="menuitem"
            className="editor-context-menu__item"
            onClick={() => {
              setCtxMenu(null);
              splitSelectedAtPlayhead();
            }}
          >
            <Scissors size={12} />
            <span>{t("editor.timeline.split")}</span>
          </button>
          <button
            type="button"
            role="menuitem"
            className="editor-context-menu__item"
            onClick={() => {
              setCtxMenu(null);
              void applyOps(
                [{ op: "duplicate_clip", clip_id: ctxMenu.clip.id, keep_linked: true }],
                t("editor.op.duplicateClip")
              );
            }}
          >
            <Copy size={12} />
            <span>{t("editor.timeline.duplicate")}</span>
          </button>
          {ctxMenu.clip.kind === "video" && (
            <>
              <button
                type="button"
                role="menuitem"
                className="editor-context-menu__item"
                onClick={() => {
                  setCtxMenu(null);
                  void applyOps(
                    [{ op: "detach_audio", clip_id: ctxMenu.clip.id }],
                    t("editor.op.detachAudio")
                  );
                }}
              >
                <Film size={12} />
                <span>{t("editor.inspector.detachAudio")}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="editor-context-menu__item"
                onClick={() => {
                  setCtxMenu(null);
                  void applyOps(
                    [{ op: "update_clip", clip_id: ctxMenu.clip.id, freeze: !ctxMenu.clip.freeze }],
                    t("editor.op.freeze")
                  );
                }}
              >
                <Snowflake size={12} />
                <span>{t("editor.inspector.freeze")}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="editor-context-menu__item"
                onClick={() => {
                  setCtxMenu(null);
                  void applyOps(
                    [
                      {
                        op: "update_clip",
                        clip_id: ctxMenu.clip.id,
                        reversed: !ctxMenu.clip.reversed,
                      },
                    ],
                    t("editor.op.reverse")
                  );
                }}
              >
                <RotateCcw size={12} />
                <span>{t("editor.inspector.reverse")}</span>
              </button>
            </>
          )}
          <button
            type="button"
            role="menuitem"
            className="editor-context-menu__item editor-context-menu__item--danger"
            onClick={() => {
              setCtxMenu(null);
              void applyOps(
                [
                  {
                    op: "delete_clips",
                    clip_ids: [ctxMenu.clip.id],
                    ripple: true,
                    keep_linked: true,
                  },
                ],
                t("editor.op.rippleDelete")
              );
            }}
          >
            <Trash2 size={12} />
            <span>{t("editor.timeline.rippleDelete")}</span>
          </button>
        </div>
      )}
    </section>
  );
};
