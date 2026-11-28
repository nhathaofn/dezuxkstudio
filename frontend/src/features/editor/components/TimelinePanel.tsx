import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Anchor,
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
  ScanLine,
  Scissors,
  Snowflake,
  Trash2,
  Undo2,
  Unlock,
  Volume2,
  X,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { appConfig } from "../../../config/appConfig";
import {
  EditorTransitionKindValues,
  type Clip,
  type EditorTransitionKind,
  type Track,
} from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import { resolveMediaHttpUrl } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { getUniqueKeyframeTimes, shiftKeyframeTime } from "../core/keyframes";
import { loadShortcuts } from "../core/shortcuts";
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
  computeDocumentDurationMs,
  computeTrimmedSourceStartMs,
  formatTimecode,
  msToPx,
  pxToMs,
  snapTimeMs,
  validateClipSourceBounds,
} from "../core/timelineMath";
import type { EditorToggles, ShortcutMap } from "../core/types";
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

function clampTrimEndDuration(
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

function clampTrimStartMs(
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

function findLinkedUnlockedClips(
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

function findLinkedRollPair(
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

const TOGGLE_ICONS: Record<keyof EditorToggles, React.ReactNode> = {
  strip: <Film size={11} />,
  snap: <Magnet size={11} />,
  sticky: <Anchor size={11} />,
  skim: <ScanLine size={11} />,
  audioScrub: <Volume2 size={11} />,
};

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
  const lastAgentBanner = useEditorStore((s) => s.lastAgentBanner);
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
  const applyOps = useEditorStore((s) => s.applyOps);
  const undo = useEditorStore((s) => s.undo);
  const dismissAgentBanner = useEditorStore((s) => s.dismissAgentBanner);

  const activeShortcuts = useMemo(() => shortcuts ?? loadShortcuts(), [shortcuts]);

  const lanesRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const snapGuideRef = useRef<HTMLDivElement>(null);
  const dragHudRef = useRef<HTMLDivElement>(null);
  const ctxMenuRef = useRef<HTMLDivElement>(null);

  const dragSessionRef = useRef<DragSession | null>(null);
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const auxDragCleanupRef = useRef<(() => void) | null>(null);
  const isDraggingRef = useRef(false);
  const suppressKfClickRef = useRef(false);

  const marqueeRef = useRef<MarqueeState | null>(null);
  const marqueeCleanupRef = useRef<(() => void) | null>(null);
  const lastAnchorClipRef = useRef<{ trackId: string; clipId: string } | null>(null);
  const justMarqueedRef = useRef(false);
  const rulerScrubCleanupRef = useRef<(() => void) | null>(null);
  const rafIdsRef = useRef<Set<number>>(new Set());

  const scheduleUiRaf = useCallback((fn: () => void) => {
    if (typeof requestAnimationFrame !== "function") {
      fn();
      return;
    }
    let id = 0;
    id = requestAnimationFrame(() => {
      rafIdsRef.current.delete(id);
      fn();
    });
    rafIdsRef.current.add(id);
  }, []);

  const [marquee, setMarquee] = useState<MarqueeState | null>(null);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const [dropPreview, setDropPreview] = useState<DropTargetPreview | null>(null);

  useEffect(() => {
    const canvasEl = canvasRef.current;
    const rafIds = rafIdsRef.current;
    return () => {
      document.body.removeAttribute("data-editor-transition-drag");
      rulerScrubCleanupRef.current?.();
      marqueeCleanupRef.current?.();
      dragCleanupRef.current?.();
      auxDragCleanupRef.current?.();
      clearDragTransforms(canvasEl);
      if (typeof cancelAnimationFrame === "function") {
        for (const id of rafIds) {
          cancelAnimationFrame(id);
        }
      }
      rafIds.clear();
    };
  }, []);

  useEffect(() => {
    const onDragEnter = (e: DragEvent) => {
      if (
        Array.from(e.dataTransfer?.types ?? []).includes("application/x-dezuxk-transition-kind")
      ) {
        document.body.setAttribute("data-editor-transition-drag", "1");
      }
    };
    const clearDragAttr = () => {
      document.body.removeAttribute("data-editor-transition-drag");
    };
    window.addEventListener("dragenter", onDragEnter);
    window.addEventListener("dragend", clearDragAttr);
    window.addEventListener("drop", clearDragAttr);
    return () => {
      window.removeEventListener("dragenter", onDragEnter);
      window.removeEventListener("dragend", clearDragAttr);
      window.removeEventListener("drop", clearDragAttr);
      clearDragAttr();
    };
  }, []);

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

      const onMove = (ev: MouseEvent) => {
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
      };

      const cleanup = () => {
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
        dragSessionRef.current = null;
        isDraggingRef.current = false;
        clearDragTransforms(canvasRef.current);
        updateSnapGuideEl(snapGuideRef.current, null);
        updateDragHudEl(dragHudRef.current, null);
        clearLaneDropHighlight();
      };

      const onUp = () => {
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
          scheduleUiRaf(() => {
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
  }, [scheduleUiRaf]);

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

  const duplicateSelected = () => {
    const targetId = selectedClipIds[0];
    if (!targetId) return;
    void applyOps(
      [{ op: "duplicate_clip", clip_id: targetId, keep_linked: true }],
      t("editor.op.duplicateClip")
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
    const sortedClips = [...tr.clips].sort((a, b) => a.start_ms - b.start_ms);
    const isMediaDropTarget = dropPreview?.trackId === tr.id;

    return (
      <div
        key={tr.id}
        data-track-id={tr.id}
        data-track-kind={tr.kind}
        className={`editor-track-lane ${laneIdx % 2 === 1 ? "editor-track-lane--alt" : ""} ${isMediaDropTarget ? "editor-track-lane--drop-target" : ""}`}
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
              scheduleUiRaf(() => {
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

        {sortedClips.map((cl, clipIdx) => {
          const leftPx = msToPx(cl.start_ms, pxPerSec);
          const widthPx = Math.max(14, msToPx(cl.duration_ms, pxPerSec));
          const visSourceStart = cl.source_start_ms ?? 0;
          const visFadeIn = cl.fade_in_ms ?? 0;
          const visFadeOut = cl.fade_out_ms ?? 0;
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
          const kfTimes = getUniqueKeyframeTimes(cl.keyframes);
          const prevClip = clipIdx > 0 ? sortedClips[clipIdx - 1] : null;
          const nextClip = clipIdx + 1 < sortedClips.length ? sortedClips[clipIdx + 1] : null;
          const prevCutGap = prevClip
            ? cl.start_ms - (prevClip.start_ms + prevClip.duration_ms)
            : Infinity;
          const nextCutGap = nextClip
            ? nextClip.start_ms - (cl.start_ms + cl.duration_ms)
            : Infinity;
          const canRollLeft = Boolean(prevClip && prevCutGap >= -1 && prevCutGap <= 1);
          const canRollRight = Boolean(nextClip && nextCutGap >= -1 && nextCutGap <= 1);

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
                  const clickIdx = sortedClips.findIndex((c) => c.id === cl.id);
                  const anchorId =
                    lastAnchorClipRef.current?.trackId === tr.id
                      ? lastAnchorClipRef.current.clipId
                      : (sortedClips.find((c) => selectedClipIds.includes(c.id))?.id ?? cl.id);
                  const anchorIdx = sortedClips.findIndex((c) => c.id === anchorId);
                  const lo = Math.min(clickIdx, anchorIdx >= 0 ? anchorIdx : clickIdx);
                  const hi = Math.max(clickIdx, anchorIdx >= 0 ? anchorIdx : clickIdx);
                  selectClips(
                    sortedClips.slice(lo, hi + 1).map((c) => c.id),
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
                  const allGroupEntries: GroupClipEntry[] = [];
                  if (activeIds.length > 1) {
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
                  const origAnchorEnd = cl.start_ms + cl.duration_ms;
                  const linkedPartners =
                    allGroupEntries.length <= 1
                      ? findLinkedUnlockedClips(doc.tracks, cl.link_id, cl.id)
                      : [];
                  const downstreamIds = tr.clips
                    .filter((c) => c.id !== cl.id && c.start_ms >= origAnchorEnd)
                    .map((c) => ({ id: c.id, origStartMs: c.start_ms }));

                  startImperativeDrag({
                    mode: "move",
                    clip: cl,
                    originTrackId: tr.id,
                    originTrackKind: tr.kind,
                    targetTrackId: tr.id,
                    origStartX: e.clientX,
                    fps: doc.fps,
                    previewStartMs: cl.start_ms,
                    previewDurMs: cl.duration_ms,
                    previewSourceStartMs: cl.source_start_ms ?? 0,
                    previewFadeMs: 0,
                    origAnchorEndMs: origAnchorEnd,
                    groupClips: allGroupEntries.length > 1 ? allGroupEntries : undefined,
                    linkedPartners,
                    downstreamIds,
                    rollDeltaMs: 0,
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
                  durationMs={cl.duration_ms}
                  sourceDurMs={cl.source_dur_ms || mediaItem?.duration_ms || cl.duration_ms}
                  widthPx={widthPx}
                  trackHeight={trackHeight}
                />
              )}

              {peaks && peaks.length > 0 && (
                <ClipWaveform
                  peaks={peaks}
                  sourceStartMs={visSourceStart}
                  durationMs={cl.duration_ms}
                  sourceDurMs={cl.source_dur_ms || mediaItem?.duration_ms || cl.duration_ms}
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
                <ClipFadeOverlay kind="in" fadeWidthPx={fadeInWidth} curve={cl.fade_in_curve} />
              )}
              {fadeOutWidth > 0 && (
                <ClipFadeOverlay kind="out" fadeWidthPx={fadeOutWidth} curve={cl.fade_out_curve} />
              )}

              {!tr.locked && toolMode === "select" && (
                <div
                  className="editor-clip__trim editor-clip__trim--left"
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    if (e.altKey && canRollLeft && prevClip) {
                      const { linkedLeft, linkedRight } = findLinkedRollPair(
                        doc.tracks,
                        tr.id,
                        prevClip,
                        cl
                      );
                      startImperativeDrag({
                        mode: "roll",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        fps: doc.fps,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: 0,
                        origAnchorEndMs: cl.start_ms + cl.duration_ms,
                        linkedPartners: [],
                        downstreamIds: [],
                        rollLeft: prevClip,
                        rollRight: cl,
                        linkedRollLeft: linkedLeft,
                        linkedRollRight: linkedRight,
                        rollDeltaMs: 0,
                      });
                      return;
                    }
                    const linkedPartners = findLinkedUnlockedClips(doc.tracks, cl.link_id, cl.id);
                    startImperativeDrag({
                      mode: "trim-start",
                      clip: cl,
                      originTrackId: tr.id,
                      originTrackKind: tr.kind,
                      targetTrackId: tr.id,
                      origStartX: e.clientX,
                      fps: doc.fps,
                      previewStartMs: cl.start_ms,
                      previewDurMs: cl.duration_ms,
                      previewSourceStartMs: cl.source_start_ms ?? 0,
                      previewFadeMs: 0,
                      origAnchorEndMs: cl.start_ms + cl.duration_ms,
                      linkedPartners,
                      downstreamIds: [],
                      rollDeltaMs: 0,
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
                    className="editor-clip__fade-handle"
                    style={{ left: `${Math.max(4, Math.min(widthPx - 12, fadeInWidth))}px` }}
                    onMouseDown={(e) => {
                      e.stopPropagation();
                      startImperativeDrag({
                        mode: "fade-in",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        fps: doc.fps,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: cl.fade_in_ms ?? 0,
                        origAnchorEndMs: cl.start_ms + cl.duration_ms,
                        linkedPartners: [],
                        downstreamIds: [],
                        rollDeltaMs: 0,
                        fadeHandleEl: e.currentTarget,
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
                    className="editor-clip__fade-handle"
                    style={{
                      right: `${Math.max(4, Math.min(widthPx - 12, fadeOutWidth))}px`,
                    }}
                    onMouseDown={(e) => {
                      e.stopPropagation();
                      startImperativeDrag({
                        mode: "fade-out",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        fps: doc.fps,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: cl.fade_out_ms ?? 0,
                        origAnchorEndMs: cl.start_ms + cl.duration_ms,
                        linkedPartners: [],
                        downstreamIds: [],
                        rollDeltaMs: 0,
                        fadeHandleEl: e.currentTarget,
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

              {kfTimes.map((tMs) => (
                <button
                  key={tMs}
                  type="button"
                  className="editor-clip__kf-diamond"
                  data-kf-time={tMs}
                  style={{ left: `${(tMs / Math.max(1, cl.duration_ms)) * 100}%` }}
                  title={t("editor.timeline.kfDiamond", {
                    time: formatTimecode(cl.start_ms + tMs, doc.fps),
                  })}
                  aria-label={t("editor.timeline.kfDiamond", {
                    time: formatTimecode(cl.start_ms + tMs, doc.fps),
                  })}
                  onClick={(e) => {
                    e.stopPropagation();
                    if (suppressKfClickRef.current) {
                      suppressKfClickRef.current = false;
                      return;
                    }
                    selectClips([cl.id], tr.id);
                    setPlayheadMs(cl.start_ms + tMs);
                  }}
                  onMouseDown={(e) => {
                    if (e.button !== 0) return;
                    e.stopPropagation();
                    if (tr.locked) return;
                    startKfDiamondDrag(e, cl, tMs, doc.fps);
                  }}
                />
              ))}

              {!tr.locked && toolMode === "select" && (
                <div
                  className="editor-clip__trim editor-clip__trim--right"
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    if (e.altKey && canRollRight && nextClip) {
                      const { linkedLeft, linkedRight } = findLinkedRollPair(
                        doc.tracks,
                        tr.id,
                        cl,
                        nextClip
                      );
                      startImperativeDrag({
                        mode: "roll",
                        clip: cl,
                        originTrackId: tr.id,
                        originTrackKind: tr.kind,
                        targetTrackId: tr.id,
                        origStartX: e.clientX,
                        fps: doc.fps,
                        previewStartMs: cl.start_ms,
                        previewDurMs: cl.duration_ms,
                        previewSourceStartMs: cl.source_start_ms ?? 0,
                        previewFadeMs: 0,
                        origAnchorEndMs: cl.start_ms + cl.duration_ms,
                        linkedPartners: [],
                        downstreamIds: [],
                        rollLeft: cl,
                        rollRight: nextClip,
                        linkedRollLeft: linkedLeft,
                        linkedRollRight: linkedRight,
                        rollDeltaMs: 0,
                      });
                      return;
                    }
                    const origAnchorEnd = cl.start_ms + cl.duration_ms;
                    const linkedPartners = findLinkedUnlockedClips(doc.tracks, cl.link_id, cl.id);
                    const downstreamIds = tr.clips
                      .filter((c) => c.id !== cl.id && c.start_ms >= origAnchorEnd)
                      .map((c) => ({ id: c.id, origStartMs: c.start_ms }));
                    startImperativeDrag({
                      mode: "trim-end",
                      clip: cl,
                      originTrackId: tr.id,
                      originTrackKind: tr.kind,
                      targetTrackId: tr.id,
                      origStartX: e.clientX,
                      fps: doc.fps,
                      previewStartMs: cl.start_ms,
                      previewDurMs: cl.duration_ms,
                      previewSourceStartMs: cl.source_start_ms ?? 0,
                      previewFadeMs: 0,
                      origAnchorEndMs: origAnchorEnd,
                      linkedPartners,
                      downstreamIds,
                      rollDeltaMs: 0,
                    });
                  }}
                />
              )}
            </div>
          );
        })}

        {tr.kind === "video" &&
          sortedClips.map((cl, clipIdx) => {
            if (cl.kind === "text") return null;
            const prevClip = clipIdx > 0 ? sortedClips[clipIdx - 1] : null;
            const gap = prevClip
              ? cl.start_ms - (prevClip.start_ms + prevClip.duration_ms)
              : Infinity;
            const showCutDrop = !tr.locked && (clipIdx === 0 || (gap >= -50 && gap <= 50));
            const cutLeftPx = msToPx(cl.start_ms, pxPerSec);
            const hasTrans = Boolean(cl.transition_in && cl.transition_in.duration_ms > 0);
            const pillW = cl.transition_in
              ? Math.max(
                  20,
                  Math.min(
                    msToPx(cl.duration_ms, pxPerSec),
                    msToPx(cl.transition_in.duration_ms, pxPerSec)
                  )
                )
              : 0;

            return (
              <React.Fragment key={`cut-${cl.id}`}>
                {showCutDrop && (
                  <div
                    className="editor-cut-dropzone"
                    data-testid={`cut-dropzone-${cl.id}`}
                    style={{ left: `${cutLeftPx}px` }}
                    title={t("editor.timeline.cutDropzone")}
                    aria-label={t("editor.timeline.cutDropzone")}
                    onDragEnter={(e) => {
                      const types = Array.from(e.dataTransfer?.types ?? []);
                      if (types.includes("application/x-dezuxk-transition-kind")) {
                        e.preventDefault();
                        e.stopPropagation();
                        e.currentTarget.classList.add("editor-cut-dropzone--active");
                      }
                    }}
                    onDragOver={(e) => {
                      const types = Array.from(e.dataTransfer?.types ?? []);
                      if (types.includes("application/x-dezuxk-transition-kind")) {
                        e.preventDefault();
                        e.stopPropagation();
                        if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
                        e.currentTarget.classList.add("editor-cut-dropzone--active");
                      }
                    }}
                    onDragLeave={(e) => {
                      e.currentTarget.classList.remove("editor-cut-dropzone--active");
                    }}
                    onDrop={(e) => {
                      document.body.removeAttribute("data-editor-transition-drag");
                      e.currentTarget.classList.remove("editor-cut-dropzone--active");
                      const kind = e.dataTransfer?.getData("application/x-dezuxk-transition-kind");
                      if (!kind) return;
                      if (!EditorTransitionKindValues.includes(kind as EditorTransitionKind))
                        return;
                      e.preventDefault();
                      e.stopPropagation();
                      void applyOps(
                        [
                          {
                            op: "update_clip",
                            clip_id: cl.id,
                            transition_in: {
                              kind: kind as EditorTransitionKind,
                              duration_ms: 500,
                            },
                          },
                        ],
                        t("editor.op.transition")
                      );
                    }}
                  />
                )}

                {hasTrans && cl.transition_in && (
                  <div
                    className="editor-cut-transition-pill"
                    data-testid={`cut-transition-pill-${cl.id}`}
                    style={{ left: `${cutLeftPx}px`, width: `${pillW}px` }}
                    onMouseDown={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      e.stopPropagation();
                      selectClips([cl.id], tr.id);
                    }}
                    title={t("editor.timeline.transitionDuration", {
                      ms: String(cl.transition_in.duration_ms),
                    })}
                  >
                    {!tr.locked && (
                      <div
                        className="editor-cut-transition-pill__handle"
                        role="slider"
                        aria-label={t("editor.timeline.transitionDuration", {
                          ms: String(cl.transition_in.duration_ms),
                        })}
                        aria-valuemin={100}
                        aria-valuemax={Math.max(100, Math.min(3000, cl.duration_ms))}
                        aria-valuenow={cl.transition_in.duration_ms}
                        onMouseDown={(e) => {
                          if (e.button !== 0) return;
                          e.stopPropagation();
                          startTransitionPillDrag(e, cl, e.currentTarget.parentElement);
                        }}
                      />
                    )}
                  </div>
                )}
              </React.Fragment>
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
            iconOnly
            onClick={splitSelectedAtPlayhead}
            title={`${t("editor.timeline.split")} (${activeShortcuts.split})`}
            aria-label={t("editor.timeline.split")}
          >
            <Scissors size={12} />
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            disabled={selectedClipIds.length === 0}
            onClick={duplicateSelected}
            title={t("editor.timeline.duplicate")}
            aria-label={t("editor.timeline.duplicate")}
          >
            <Copy size={12} />
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            disabled={selectedClipIds.length === 0}
            onClick={() => deleteSelected(false)}
            title={`${t("editor.timeline.delete")} (${activeShortcuts.delete})`}
            aria-label={t("editor.timeline.delete")}
          >
            <Trash2 size={12} />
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
                title={t(`editor.timeline.toggle.${k}`)}
                aria-label={t(`editor.timeline.toggle.${k}`)}
                aria-pressed={toggles[k]}
              >
                {TOGGLE_ICONS[k]}
                <span>{t(`editor.timeline.toggle.${k}`)}</span>
              </button>
            ))}
            <button
              type="button"
              className={`editor-chip ${snapToBeat ? "editor-chip--on" : ""}`}
              onClick={() => setSnapToBeat(!snapToBeat)}
              title={t("editor.timeline.toggle.beatSnap")}
              aria-label={t("editor.timeline.toggle.beatSnap")}
              aria-pressed={snapToBeat}
            >
              <AudioLines size={11} />
              <span>{t("editor.timeline.toggle.beatSnap")}</span>
            </button>
          </div>
        </div>

        <div className="editor-timeline__toolbar-right">
          <TimelineZoomBar
            lanesRef={lanesRef}
            canvasWidthPx={canvasWidthPx}
            totalDurMs={totalDurMs}
            pxPerSec={pxPerSec}
            onChangePxPerSec={setPxPerSec}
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
            title={t("editor.timeline.trackHeight")}
            aria-label={t("editor.timeline.trackHeight")}
          />
        </div>
      </div>

      {lastAgentBanner && (
        <div
          className="editor-agent-banner"
          data-testid="agent-undo-banner"
          role="status"
          aria-live="polite"
        >
          <span className="editor-agent-banner__label">
            {t("editor.timeline.agentUndoBanner", { label: lastAgentBanner.label })}
          </span>
          <div className="editor-agent-banner__actions">
            <Button
              variant="secondary"
              size="xs"
              disabled={!lastAgentBanner.canUndo}
              onClick={() => {
                void undo();
                dismissAgentBanner();
              }}
            >
              <Undo2 size={11} />
              <span>{t("editor.timeline.agentUndoAction")}</span>
            </Button>
            <Button
              variant="ghost"
              size="xs"
              iconOnly
              onClick={dismissAgentBanner}
              title={t("editor.timeline.dismissBanner")}
              aria-label={t("editor.timeline.dismissBanner")}
            >
              <X size={12} />
            </Button>
          </div>
        </div>
      )}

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
            if (toggles.skim && !useEditorStore.getState().playing && !isDraggingRef.current) {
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

            <div
              ref={snapGuideRef}
              className="editor-snap-guide"
              style={{ left: 0, display: "none" }}
              aria-hidden="true"
            />

            <div
              ref={dragHudRef}
              className="editor-drag-hud"
              data-testid="timeline-drag-hud"
              style={{ left: 0, top: 0, display: "none" }}
              aria-hidden="true"
            />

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
