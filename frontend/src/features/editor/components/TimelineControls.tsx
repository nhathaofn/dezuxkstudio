import React, { useEffect, useRef, useState } from "react";
import { appConfig } from "../../../config/appConfig";
import { formatTimecode, msToPx } from "../core/timelineMath";
import { editorClock } from "../engine/editorClock";
import { editorAudioEngine } from "../engine/webAudioEngine";
import { useEditorStore } from "../useEditorStore";

export const TimelinePlayheadOverlay: React.FC<{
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

export const TimelineSkimOverlay: React.FC<{ pxPerSec: number }> = React.memo(({ pxPerSec }) => {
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

export const TimelineTimecodeReadout: React.FC<{ fps: number }> = React.memo(({ fps }) => {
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

export const TrackVuMeter: React.FC<{ trackId: string; title: string }> = React.memo(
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

export const TrackGainPill: React.FC<{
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
