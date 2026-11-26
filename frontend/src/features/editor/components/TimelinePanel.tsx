import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AudioLines,
  Bookmark,
  Copy,
  Eye,
  EyeOff,
  Film,
  Headphones,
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
  Volume2,
  VolumeX,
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
import { editorAudioEngine } from "../engine/webAudioEngine";
import { useEditorStore } from "../useEditorStore";

interface DragState {
  mode: "move" | "trim-start" | "trim-end";
  clip: Clip;
  origStartX: number;
  previewStartMs: number;
  previewDurMs: number;
  previewSourceStartMs: number;
}

interface ContextMenuState {
  x: number;
  y: number;
  clip: Clip;
  track: Track;
}

const TimelinePlayheadOverlay: React.FC<{ pxPerSec: number }> = React.memo(({ pxPerSec }) => {
  const playheadMs = useEditorStore((s) => s.playheadMs);
  return (
    <div className="editor-playhead" style={{ left: `${msToPx(playheadMs, pxPerSec)}px` }}>
      <div className="editor-playhead__head" />
    </div>
  );
});

const TimelineTimecodeReadout: React.FC<{ fps: number }> = React.memo(({ fps }) => {
  const playheadMs = useEditorStore((s) => s.playheadMs);
  return (
    <div className="editor-ruler-corner">
      <span>{formatTimecode(playheadMs, fps)}</span>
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
      return;
    }
    setDraftState({ key: trackId, base: gainDb, val: next, committed: true });
    Promise.resolve(onCommit(trackId, next, opLabel)).finally(() => {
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
      <span>{displayVal.toFixed(0)}dB</span>
      <input
        type="range"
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
  const playing = useEditorStore((s) => s.playing);
  const toolMode = useEditorStore((s) => s.toolMode);
  const toggles = useEditorStore((s) => s.toggles);
  const pxPerSec = useEditorStore((s) => s.pxPerSec);
  const trackHeight = useEditorStore((s) => s.trackHeight);
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const selectedTrackId = useEditorStore((s) => s.selectedTrackId);
  const agentHighlightedClipIds = useEditorStore((s) => s.agentHighlightedClipIds);
  const waveformPeaks = useEditorStore((s) => s.waveformPeaks);
  const snapToBeat = useEditorStore((s) => s.snapToBeat);
  const analysisByMedia = useEditorStore((s) => s.analysisByMedia);
  const selectedCaptionBlockId = useEditorStore((s) => s.selectedCaptionBlockId);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const setSkimMs = useEditorStore((s) => s.setSkimMs);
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
  const ctxMenuRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<DragState | null>(null);
  const [drag, setDrag] = useState<DragState | null>(null);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const isDragging = drag !== null;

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

  // Global drag listeners for optimistic move & trim preview -> single CAS op on mouseup.
  useEffect(() => {
    if (!isDragging) return;
    const initDrag = dragRef.current;
    if (!initDrag) return;
    const initState = useEditorStore.getState();
    const initDoc = initState.snapshot?.document ?? null;
    const snapTargets = collectSnapTargets(
      initDoc,
      initState.playheadMs,
      new Set([initDrag.clip.id]),
      initState.snapToBeat ? timelineBeatsRef.current.beats : []
    );

    const onMove = (ev: MouseEvent) => {
      const cur = dragRef.current;
      if (!cur) return;
      const st = useEditorStore.getState();
      const snapThresholdMs = pxToMs(10, st.pxPerSec);
      const rawSignedDelta = Math.round(((ev.clientX - cur.origStartX) / st.pxPerSec) * 1000);
      let nextDrag: DragState;
      if (cur.mode === "move") {
        const snapped = snapTimeMs(
          cur.clip.start_ms + rawSignedDelta,
          snapTargets,
          snapThresholdMs,
          st.toggles.snap
        );
        nextDrag = { ...cur, previewStartMs: Math.max(0, snapped) };
      } else if (cur.mode === "trim-end") {
        const nextDur = Math.max(100, cur.clip.duration_ms + rawSignedDelta);
        const maxDur =
          cur.clip.source_dur_ms && cur.clip.source_dur_ms > 0 && !cur.clip.freeze
            ? cur.clip.source_dur_ms - (cur.clip.source_start_ms ?? 0)
            : nextDur;
        nextDrag = { ...cur, previewDurMs: Math.max(100, Math.min(maxDur, nextDur)) };
      } else {
        const clampedDelta = Math.min(cur.clip.duration_ms - 100, rawSignedDelta);
        const origSrc = cur.clip.source_start_ms ?? 0;
        const nextSrc = Math.max(0, origSrc + clampedDelta);
        const actualDelta = nextSrc - origSrc;
        nextDrag = {
          ...cur,
          previewSourceStartMs: nextSrc,
          previewStartMs: Math.max(0, cur.clip.start_ms + actualDelta),
          previewDurMs: Math.max(100, cur.clip.duration_ms - actualDelta),
        };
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
      if (!clipStillExists) return;

      if (finished.mode === "move") {
        if (finished.previewStartMs !== finished.clip.start_ms) {
          void st.applyOps(
            [
              {
                op: "move_clip",
                clip_id: finished.clip.id,
                start_ms: finished.previewStartMs,
                keep_linked: true,
              },
            ],
            t("editor.op.moveClip")
          );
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

  const audioTracks = doc.tracks.filter((tr) => tr.kind === "audio");

  const splitSelectedAtPlayhead = () => {
    const curPlayheadMs = useEditorStore.getState().playheadMs;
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

  // Generate ruler tick marks cleanly every 1s / 5s / 10s depending on zoom.
  const tickIntervalMs = pxPerSec >= 100 ? 1000 : pxPerSec >= 35 ? 2000 : 5000;
  const ticks: number[] = [];
  for (let ms = 0; ms <= totalDurMs; ms += tickIntervalMs) {
    ticks.push(ms);
  }

  return (
    <section
      className="editor-pane editor-timeline"
      aria-label={t("editor.timeline.title")}
      onClick={() => ctxMenu && setCtxMenu(null)}
    >
      <div className="editor-timeline__toolbar">
        <div className="editor-tool-group">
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
        </div>

        <div className="editor-tool-group">
          <Button
            variant="ghost"
            size="xs"
            onClick={() =>
              void applyOps(
                [{ op: "set_in_out", in_point_ms: useEditorStore.getState().playheadMs }],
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
                [{ op: "set_in_out", out_point_ms: useEditorStore.getState().playheadMs }],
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
              const curPlayheadMs = useEditorStore.getState().playheadMs;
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
        </div>

        <div className="editor-tool-group">
          <Button
            variant="ghost"
            size="xs"
            onClick={() =>
              void applyOps([{ op: "add_track", track_kind: "video" }], t("editor.op.addTrack"))
            }
            title={t("editor.timeline.addVideoTrackTitle")}
            aria-label={t("editor.timeline.addVideoTrackTitle")}
          >
            <Plus size={12} />
            <span>{t("editor.timeline.addVideoTrack")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            onClick={() =>
              void applyOps([{ op: "add_track", track_kind: "audio" }], t("editor.op.addTrack"))
            }
            title={t("editor.timeline.addAudioTrackTitle")}
            aria-label={t("editor.timeline.addAudioTrackTitle")}
          >
            <Plus size={12} />
            <span>{t("editor.timeline.addAudioTrack")}</span>
          </Button>
          <input
            type="range"
            className="editor-zoom-slider"
            min={12}
            max={300}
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
            className="editor-height-slider"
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
          {doc.tracks.map((tr) => (
            <div key={tr.id} className="editor-track-header" style={{ height: `${trackHeight}px` }}>
              <div className="editor-track-header__top">
                <button
                  type="button"
                  className="editor-track-header__name"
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
                        {tr.muted ? <VolumeX size={12} /> : <Volume2 size={12} />}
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
                        <Headphones size={12} />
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
                    {tr.locked ? <Lock size={12} /> : <Unlock size={12} />}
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
          ))}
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
            if (toggles.skim && !playing) {
              setSkimMs(timeFromPointer(e.clientX));
            }
          }}
          onMouseLeave={() => setSkimMs(null)}
        >
          <div className="editor-lanes-canvas" style={{ width: `${canvasWidthPx}px` }}>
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
            <div
              className="editor-ruler"
              onMouseDown={(e) => {
                setPlayheadMs(timeFromPointer(e.clientX));
              }}
            >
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

            {doc.tracks.map((tr) => (
              <div
                key={tr.id}
                className="editor-track-lane"
                style={{ height: `${trackHeight}px` }}
                onClick={(e) => {
                  if (e.target === e.currentTarget) {
                    selectClips([], tr.id);
                    setPlayheadMs(timeFromPointer(e.clientX));
                  }
                }}
              >
                {tr.clips.map((cl) => {
                  const isClipDragging = drag && drag.clip.id === cl.id;
                  const visStart = isClipDragging ? drag.previewStartMs : cl.start_ms;
                  const visDur = isClipDragging ? drag.previewDurMs : cl.duration_ms;
                  const leftPx = msToPx(visStart, pxPerSec);
                  const widthPx = Math.max(14, msToPx(visDur, pxPerSec));
                  const selected = selectedClipIds.includes(cl.id);
                  const agentHi = agentHighlightedClipIds.includes(cl.id);
                  const mediaItem = cl.media_id
                    ? doc.media_bin.find((m) => m.id === cl.media_id)
                    : undefined;
                  const cacheUrls = cl.media_id ? snapshot.cache_urls?.[cl.media_id] : undefined;
                  const waveKey = mediaItem?.waveform_path
                    ? `${snapshot.record.id}:${mediaItem.id}:${mediaItem.waveform_path}`
                    : "";
                  const peaks = waveKey ? waveformPeaks[waveKey] : undefined;
                  const stripUrl =
                    toggles.strip && cacheUrls?.filmstrip_url
                      ? resolveMediaHttpUrl(cacheUrls.filmstrip_url, endpoint)
                      : "";

                  return (
                    <div
                      key={cl.id}
                      data-clip-id={cl.id}
                      className={`editor-clip editor-clip--${cl.kind} ${selected ? "editor-clip--selected" : ""} ${agentHi ? "editor-clip--agent-highlight" : ""}`}
                      style={{
                        left: `${leftPx}px`,
                        width: `${widthPx}px`,
                        ...(stripUrl ? { backgroundImage: `url("${stripUrl}")` } : {}),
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
                        selectClips([cl.id], tr.id);
                        if (!tr.locked) {
                          beginDrag({
                            mode: "move",
                            clip: cl,
                            origStartX: e.clientX,
                            previewStartMs: cl.start_ms,
                            previewDurMs: cl.duration_ms,
                            previewSourceStartMs: cl.source_start_ms ?? 0,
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
                      {!tr.locked && toolMode === "select" && (
                        <div
                          className="editor-clip__trim editor-clip__trim--left"
                          onMouseDown={(e) => {
                            e.stopPropagation();
                            beginDrag({
                              mode: "trim-start",
                              clip: cl,
                              origStartX: e.clientX,
                              previewStartMs: cl.start_ms,
                              previewDurMs: cl.duration_ms,
                              previewSourceStartMs: cl.source_start_ms ?? 0,
                            });
                          }}
                        />
                      )}

                      {peaks && peaks.length > 0 && (
                        <svg
                          className="editor-clip__waveform"
                          viewBox={`0 0 ${peaks.length} 24`}
                          preserveAspectRatio="none"
                        >
                          {peaks.map((pk, idx) => {
                            const h = Math.max(1, pk * 22);
                            return (
                              <rect key={idx} x={idx} y={12 - h / 2} width={0.85} height={h} />
                            );
                          })}
                        </svg>
                      )}

                      {(cl.fade_in_ms ?? 0) > 0 && (
                        <div
                          className="editor-clip__fade editor-clip__fade--in"
                          style={{
                            width: `${Math.min(widthPx, msToPx(cl.fade_in_ms ?? 0, pxPerSec))}px`,
                          }}
                        />
                      )}
                      {(cl.fade_out_ms ?? 0) > 0 && (
                        <div
                          className="editor-clip__fade editor-clip__fade--out"
                          style={{
                            width: `${Math.min(widthPx, msToPx(cl.fade_out_ms ?? 0, pxPerSec))}px`,
                          }}
                        />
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
                      </div>

                      {!tr.locked && toolMode === "select" && (
                        <div
                          className="editor-clip__trim editor-clip__trim--right"
                          onMouseDown={(e) => {
                            e.stopPropagation();
                            beginDrag({
                              mode: "trim-end",
                              clip: cl,
                              origStartX: e.clientX,
                              previewStartMs: cl.start_ms,
                              previewDurMs: cl.duration_ms,
                              previewSourceStartMs: cl.source_start_ms ?? 0,
                            });
                          }}
                        />
                      )}
                    </div>
                  );
                })}
              </div>
            ))}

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

            <TimelinePlayheadOverlay pxPerSec={pxPerSec} />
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
