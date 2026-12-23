import { frameMove } from "./frameMove";
import { useTimelineDrag, type GroupClipEntry } from "./useTimelineDrag";
import { findLinkedUnlockedClips, findLinkedRollPair } from "./timelineEdits";
import {
  TimelinePlayheadOverlay,
  TimelineSkimOverlay,
  TimelineTimecodeReadout,
  TrackVuMeter,
  TrackGainPill,
} from "./TimelineControls";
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
import {
  EditorTransitionKindValues,
  type Clip,
  type EditorTransitionKind,
  type Track,
} from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import { resolveMediaHttpUrl } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { getUniqueKeyframeTimes } from "../core/keyframes";
import { indexClips } from "../core/clipIndex";
import { useLaneWindow } from "./useLaneWindow";
import { timelineBeatMarkers, beatsInRange } from "../core/timelineBeats";
import { loadShortcuts } from "../core/shortcuts";
import {
  collectSnapTargets,
  computeDocumentDurationMs,
  formatTimecode,
  msToPx,
  pxToMs,
  snapTimeMs,
} from "../core/timelineMath";
import type { EditorToggles, ShortcutMap } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";
import { ClipFadeOverlay, ClipFilmstrip, ClipWaveform } from "./ClipMediaCanvas";
import { TimelineZoomBar } from "./TimelineZoomBar";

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

const TOGGLE_ICONS: Record<keyof EditorToggles, React.ReactNode> = {
  strip: <Film size={11} />,
  snap: <Magnet size={11} />,
  sticky: <Anchor size={11} />,
  skim: <ScanLine size={11} />,
  audioScrub: <Volume2 size={11} />,
};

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

  const ctxMenuRef = useRef<HTMLDivElement>(null);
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
    const rafIds = rafIdsRef.current;
    return () => {
      document.body.removeAttribute("data-editor-transition-drag");
      rulerScrubCleanupRef.current?.();
      marqueeCleanupRef.current?.();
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
  const totalDurMs = useMemo(
    () => Math.max(15000, computeDocumentDurationMs(doc ?? null) + 4000),
    [doc]
  );
  const canvasWidthPx = Math.max(720, Math.ceil(msToPx(totalDurMs, pxPerSec)));
  const timelineBeats = useMemo(
    () => timelineBeatMarkers(doc, analysisByMedia),
    [doc, analysisByMedia]
  );
  const {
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
  } = useTimelineDrag(timelineBeats, scheduleUiRaf);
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
  }, [lanesRef, scheduleUiRaf]);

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

  const laneWindow = useLaneWindow(lanesRef, snapshot?.record.id);
  const bin = doc?.media_bin;
  const mediaById = useMemo(() => new Map(bin?.map((item) => [item.id, item])), [bin]);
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
  const fromMs = pxToMs(laneWindow.left, pxPerSec);
  const toMs = pxToMs(laneWindow.right, pxPerSec);
  const visibleBeats = beatsInRange(timelineBeats.beats, fromMs, toMs);
  const firstTick = Math.floor(fromMs / tickIntervalMs) * tickIntervalMs;
  for (let ms = firstTick; ms <= Math.min(totalDurMs, toMs); ms += tickIntervalMs) {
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
    const index = indexClips(tr.clips);
    const sortedClips = index.sorted;
    // Keep original indices for transitions, roll edits and shift-selection.
    const left = marquee
      ? Math.min(marquee.startX, marquee.curX, laneWindow.left)
      : laneWindow.left;
    const right = marquee
      ? Math.max(marquee.startX, marquee.curX, laneWindow.right)
      : laneWindow.right;
    const visible = index.visible(
      pxToMs(left - 20, pxPerSec),
      pxToMs(right + 20, pxPerSec),
      dragIds
    );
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

          const { onMove, flush, cancel } = frameMove((mv: MouseEvent) => {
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
          });
          const cleanup = () => {
            cancel();
            window.removeEventListener("mousemove", onMove);
            window.removeEventListener("mouseup", onUp);
            if (marqueeCleanupRef.current === cleanup) {
              marqueeCleanupRef.current = null;
            }
          };

          const onUp = () => {
            flush();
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

        {visible.map((clipIdx) => {
          const cl = sortedClips[clipIdx];
          const leftPx = msToPx(cl.start_ms, pxPerSec);
          const widthPx = Math.max(14, msToPx(cl.duration_ms, pxPerSec));
          const visSourceStart = cl.source_start_ms ?? 0;
          const visFadeIn = cl.fade_in_ms ?? 0;
          const visFadeOut = cl.fade_out_ms ?? 0;
          const selected = selectedClipIds.includes(cl.id);
          const agentHi = agentHighlightedClipIds.includes(cl.id);
          const mediaItem = cl.media_id ? mediaById.get(cl.media_id) : undefined;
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
          visible.map((clipIdx) => {
            const cl = sortedClips[clipIdx];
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
                {visibleBeats.map((bMs) => (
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
