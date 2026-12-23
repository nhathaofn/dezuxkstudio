import React, { useEffect, useRef, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import {
  EditorKeyframeEasingValues,
  type Clip,
  type EditorKeyframeEasing,
  type EditorKeyframeProperty,
  type KeyframePoint,
  type KeyframeTrack,
} from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import {
  findPrevNextKeyframeTime,
  KEYFRAME_TIME_TOLERANCE_MS,
  removeKeyframePoint,
  upsertKeyframePoint,
} from "../core/keyframes";
import { editorClock } from "../engine/editorClock";

interface DeferredRangeFieldProps {
  labelText: string;
  formatValue: (val: number) => string;
  ariaLabel?: string;
  value: number;
  min: number;
  max: number;
  step?: number;
  resetKey: string;
  onLiveChange?: (next: number) => void;
  onCommit: (next: number) => Promise<unknown> | void;
  onCancelLive?: () => void;
}

export const DeferredRangeField: React.FC<DeferredRangeFieldProps> = ({
  labelText,
  formatValue,
  ariaLabel,
  value,
  min,
  max,
  step,
  resetKey,
  onLiveChange,
  onCommit,
  onCancelLive,
}) => {
  const [draftState, setDraftState] = useState<{
    key: string;
    base: number;
    val: number;
    committed: boolean;
  } | null>(null);
  const dirtyRef = useRef(false);
  const latestRef = useRef(value);
  const windowCleanupRef = useRef<(() => void) | null>(null);
  const liveGenRef = useRef(0);

  useEffect(() => {
    windowCleanupRef.current?.();
    dirtyRef.current = false;
    latestRef.current = value;
  }, [resetKey, value]);

  const cancelLiveRef = useRef(onCancelLive);
  useEffect(
    () => () => {
      windowCleanupRef.current?.();
      if (dirtyRef.current) cancelLiveRef.current?.();
    },
    []
  );

  const commit = () => {
    windowCleanupRef.current?.();
    if (!dirtyRef.current) return;
    dirtyRef.current = false;
    const next = latestRef.current;
    if (next === value) {
      setDraftState(null);
      onCancelLive?.();
      return;
    }
    const gen = ++liveGenRef.current;
    setDraftState({ key: resetKey, base: value, val: next, committed: true });
    Promise.resolve(onCommit(next)).finally(() => {
      if (liveGenRef.current === gen) {
        onCancelLive?.();
      }
      setDraftState((cur) => (cur && !cur.committed ? cur : null));
    });
  };

  const displayVal =
    draftState &&
    draftState.key === resetKey &&
    (!draftState.committed || draftState.base === value)
      ? draftState.val
      : value;

  return (
    <label className="editor-slider-row">
      <span className="editor-slider-row__label">{labelText}</span>
      <input
        type="range"
        className="editor-range"
        aria-label={ariaLabel || labelText}
        min={min}
        max={max}
        step={step}
        value={displayVal}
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
          cancelLiveRef.current = onCancelLive;
          latestRef.current = next;
          dirtyRef.current = true;
          liveGenRef.current += 1;
          setDraftState({ key: resetKey, base: value, val: next, committed: false });
          onLiveChange?.(next);
        }}
        onPointerUp={commit}
        onBlur={commit}
        onKeyUp={commit}
      />
      <span className="editor-slider-row__val">{formatValue(displayVal)}</span>
    </label>
  );
};

interface DeferredColorFieldProps {
  label?: React.ReactNode;
  ariaLabel?: string;
  value: string;
  resetKey: string;
  onLiveChange?: (next: string) => void;
  onCommit: (next: string) => Promise<unknown> | void;
  onCancelLive?: () => void;
}

export const DeferredColorField: React.FC<DeferredColorFieldProps> = ({
  label,
  ariaLabel,
  value,
  resetKey,
  onLiveChange,
  onCommit,
  onCancelLive,
}) => {
  const [draftState, setDraftState] = useState<{
    key: string;
    base: string;
    val: string;
    committed: boolean;
  } | null>(null);
  const dirtyRef = useRef(false);
  const latestRef = useRef(value);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clearPending = () => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => {
    clearPending();
    dirtyRef.current = false;
    latestRef.current = value;
  }, [resetKey, value]);

  const cancelLiveRef = useRef(onCancelLive);
  useEffect(
    () => () => {
      clearPending();
      if (dirtyRef.current) cancelLiveRef.current?.();
    },
    []
  );

  const flush = () => {
    clearPending();
    if (!dirtyRef.current) return;
    dirtyRef.current = false;
    const next = latestRef.current;
    if (next === value) {
      setDraftState(null);
      onCancelLive?.();
      return;
    }
    setDraftState({ key: resetKey, base: value, val: next, committed: true });
    Promise.resolve(onCommit(next)).finally(() => {
      onCancelLive?.();
      setDraftState((cur) => (cur && !cur.committed ? cur : null));
    });
  };

  const displayVal =
    draftState &&
    draftState.key === resetKey &&
    (!draftState.committed || draftState.base === value)
      ? draftState.val
      : value;

  const inputEl = (
    <input
      type="color"
      className="editor-color-input"
      aria-label={ariaLabel}
      value={displayVal}
      onChange={(e) => {
        const next = e.target.value;
        cancelLiveRef.current = onCancelLive;
        latestRef.current = next;
        dirtyRef.current = true;
        setDraftState({ key: resetKey, base: value, val: next, committed: false });
        onLiveChange?.(next);
        clearPending();
        timerRef.current = setTimeout(() => {
          timerRef.current = null;
          flush();
        }, 180);
      }}
      onBlur={flush}
    />
  );

  if (!label) return inputEl;

  return (
    <label className="editor-field">
      <span>{label}</span>
      {inputEl}
    </label>
  );
};

function getTrackReferencePoint(
  track: KeyframeTrack | undefined,
  clipTimeMs: number
): KeyframePoint | null {
  if (!track || track.points.length === 0) return null;
  const sorted = [...track.points].sort((a, b) => a.time_ms - b.time_ms);
  let closest: KeyframePoint | null = null;
  let bestDist = KEYFRAME_TIME_TOLERANCE_MS + 1;
  for (const pt of sorted) {
    const dist = Math.abs(pt.time_ms - clipTimeMs);
    if (dist <= KEYFRAME_TIME_TOLERANCE_MS && dist < bestDist) {
      bestDist = dist;
      closest = pt;
    }
  }
  if (closest) return closest;
  let prevPt = sorted[0];
  for (const pt of sorted) {
    if (pt.time_ms <= clipTimeMs) prevPt = pt;
    else break;
  }
  return prevPt;
}

interface KeyframedRangeFieldProps {
  clip: Clip;
  prop: EditorKeyframeProperty;
  clipTimeMs: number;
  labelText: string;
  formatValue: (val: number) => string;
  min: number;
  max: number;
  step?: number;
  sliderValue: number;
  animatedValue: number;
  hasTrack: boolean;
  onStaticLiveChange: (sliderVal: number) => void;
  onStaticCommit: (sliderVal: number) => Promise<unknown> | void;
  toKeyframeValue?: (sliderVal: number) => number;
  onJumpToClipTime: (targetClipTimeMs: number) => void;
  onCommitKeyframes: (tracks: KeyframeTrack[]) => Promise<unknown> | void;
}

export const KeyframedRangeField: React.FC<KeyframedRangeFieldProps> = ({
  clip,
  prop,
  clipTimeMs,
  labelText,
  formatValue,
  min,
  max,
  step,
  sliderValue,
  animatedValue,
  hasTrack,
  onStaticLiveChange,
  onStaticCommit,
  toKeyframeValue,
  onJumpToClipTime,
  onCommitKeyframes,
}) => {
  const t = useT();
  const track = clip.keyframes?.find((tr) => tr.property === prop);
  const nav = findPrevNextKeyframeTime(clip.keyframes, prop, clipTimeMs);
  const refPt = getTrackReferencePoint(track, clipTimeMs);
  const currentEasing: EditorKeyframeEasing = refPt?.easing ?? "linear";
  const convertVal = toKeyframeValue ?? ((v: number) => v);

  return (
    <div className="editor-kf-field">
      <div className="editor-kf-field__row">
        <DeferredRangeField
          resetKey={`${clip.id}-${prop}`}
          labelText={labelText}
          formatValue={formatValue}
          min={min}
          max={max}
          step={step}
          value={sliderValue}
          onLiveChange={(next) => {
            if (hasTrack) {
              const baseTracks = editorClock.getClipOverride(clip.id)?.keyframes ?? clip.keyframes;
              const nextTracks = upsertKeyframePoint(
                baseTracks,
                prop,
                clipTimeMs,
                convertVal(next),
                currentEasing,
                clip.duration_ms,
                clip.kind
              );
              editorClock.setClipOverride(clip.id, { keyframes: nextTracks });
            } else {
              onStaticLiveChange(next);
            }
          }}
          onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
          onCommit={(next) => {
            if (hasTrack) {
              const nextTracks = upsertKeyframePoint(
                clip.keyframes,
                prop,
                clipTimeMs,
                convertVal(next),
                currentEasing,
                clip.duration_ms,
                clip.kind
              );
              return onCommitKeyframes(nextTracks);
            }
            return onStaticCommit(next);
          }}
        />
        <div className="editor-kf-controls" data-testid={`kf-controls-${prop}`}>
          <button
            type="button"
            className="editor-kf-btn"
            disabled={nav.prev == null}
            onClick={() => nav.prev != null && onJumpToClipTime(nav.prev)}
            title={t("editor.inspector.kfPrev")}
            aria-label={`${labelText}: ${t("editor.inspector.kfPrev")}`}
            data-testid={`kf-prev-${prop}`}
          >
            <ChevronLeft size={11} />
          </button>
          <button
            type="button"
            className={`editor-kf-diamond-btn ${nav.atCurrent ? "editor-kf-diamond-btn--active" : ""}`}
            onClick={() => {
              const nextTracks = nav.atCurrent
                ? removeKeyframePoint(clip.keyframes, prop, clipTimeMs)
                : upsertKeyframePoint(
                    clip.keyframes,
                    prop,
                    Math.max(
                      0,
                      Math.min(
                        clip.duration_ms,
                        Math.round(editorClock.getPlayheadMs() - clip.start_ms)
                      )
                    ),
                    animatedValue,
                    currentEasing,
                    clip.duration_ms,
                    clip.kind
                  );
              void onCommitKeyframes(nextTracks);
            }}
            title={t("editor.inspector.kfToggle")}
            aria-label={`${labelText}: ${t("editor.inspector.kfToggle")}`}
            aria-pressed={nav.atCurrent}
            data-testid={`kf-toggle-${prop}`}
          >
            <span aria-hidden="true">◆</span>
          </button>
          <button
            type="button"
            className="editor-kf-btn"
            disabled={nav.next == null}
            onClick={() => nav.next != null && onJumpToClipTime(nav.next)}
            title={t("editor.inspector.kfNext")}
            aria-label={`${labelText}: ${t("editor.inspector.kfNext")}`}
            data-testid={`kf-next-${prop}`}
          >
            <ChevronRight size={11} />
          </button>
        </div>
      </div>
      {hasTrack && refPt && (
        <div className="editor-kf-ease-row">
          <span className="editor-kf-ease-row__label">{t("editor.inspector.kfEasing")}</span>
          <select
            className="editor-kf-ease-select"
            aria-label={`${labelText}: ${t("editor.inspector.kfEasing")}`}
            title={t("editor.inspector.kfEasing")}
            data-testid={`kf-ease-${prop}`}
            value={currentEasing}
            onChange={(e) => {
              const nextEase = e.target.value as EditorKeyframeEasing;
              const nextTracks = upsertKeyframePoint(
                clip.keyframes,
                prop,
                refPt.time_ms,
                refPt.value,
                nextEase,
                clip.duration_ms,
                clip.kind
              );
              void onCommitKeyframes(nextTracks);
            }}
          >
            {EditorKeyframeEasingValues.map((ease) => {
              const easeKey = `editor.inspector.kfEase.${ease}`;
              return (
                <option key={ease} value={ease}>
                  {isMessageKey(easeKey) ? t(easeKey) : ease}
                </option>
              );
            })}
          </select>
        </div>
      )}
    </div>
  );
};
