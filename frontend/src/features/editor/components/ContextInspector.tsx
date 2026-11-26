import React, { useEffect, useRef, useState } from "react";
import {
  ClipboardPaste,
  Copy,
  FolderOpen,
  Palette,
  RotateCcw,
  Snowflake,
  Sparkles,
  Trash2,
  Unlink,
  Wand2,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import {
  EditorTransitionKindValues,
  type Clip,
  type ClipTransform,
  type ColorGrade,
  type EditorFadeCurve,
  type Track,
} from "../../../contracts/generated";
import { getBridge, isDesktop } from "../../../lib/bridge";
import { isMessageKey, useT } from "../../../lib/i18n";
import { LOOK_PRESETS, SPEED_RAMP_PRESETS } from "../core/looks";
import { computeDocumentDurationMs, formatTimecode } from "../core/timelineMath";
import { FPS_PRESETS, SOLID_COLOR_PRESETS } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";
import { ColorWheel } from "./ColorWheel";
import { FadeCurvePicker } from "./FadeCurvePicker";
import { SpeedRampEditor } from "./SpeedRampEditor";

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

const DeferredRangeField: React.FC<DeferredRangeFieldProps> = ({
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

  useEffect(() => () => windowCleanupRef.current?.(), []);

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

const DeferredColorField: React.FC<DeferredColorFieldProps> = ({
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

  useEffect(() => () => clearPending(), []);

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

const FRAME_SIZE_PRESETS = [
  { key: "uhd", w: 3840, h: 2160, label: "4K UHD (3840×2160)" },
  { key: "qhd", w: 2560, h: 1440, label: "1440p QHD (2560×1440)" },
  { key: "hd", w: 1920, h: 1080, label: "1080p HD (1920×1080)" },
  { key: "hd720", w: 1280, h: 720, label: "720p (1280×720)" },
  { key: "vert", w: 1080, h: 1920, label: "Vertical 9:16 (1080×1920)" },
  { key: "sq", w: 1080, h: 1080, label: "Square 1:1 (1080×1080)" },
] as const;

export const ContextInspector: React.FC = () => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const selectedCaptionBlockId = useEditorStore((s) => s.selectedCaptionBlockId);
  const selectCaptionBlock = useEditorStore((s) => s.selectCaptionBlock);
  const copiedGrade = useEditorStore((s) => s.copiedGrade);
  const copyGrade = useEditorStore((s) => s.copyGrade);
  const pasteGrade = useEditorStore((s) => s.pasteGrade);
  const importLUT = useEditorStore((s) => s.importLUT);
  const autoLevelClips = useEditorStore((s) => s.autoLevelClips);
  const selectClips = useEditorStore((s) => s.selectClips);
  const applyOps = useEditorStore((s) => s.applyOps);
  const [lutDraftState, setLutDraftState] = useState<{ clipId: string; text: string }>({
    clipId: "",
    text: "",
  });

  const activeClipKey = selectedClipIds[0] ?? "";
  const lutDraft = lutDraftState.clipId === activeClipKey ? lutDraftState.text : "";

  const doc = snapshot?.document;
  if (!snapshot || !doc) return null;

  if (selectedClipIds.length > 1) {
    const selectedEntries: Array<{ clip: Clip; track: Track }> = [];
    const selSet = new Set(selectedClipIds);
    for (const tr of doc.tracks) {
      for (const cl of tr.clips) {
        if (selSet.has(cl.id)) {
          selectedEntries.push({ clip: cl, track: tr });
        }
      }
    }
    if (selectedEntries.length > 1) {
      const visualEntries = selectedEntries.filter((e) => e.track.kind === "video");
      const audioGainEntries = selectedEntries.filter(
        (e) => e.clip.kind === "audio" || e.clip.kind === "video"
      );
      const speedEntries = selectedEntries.filter(
        (e) => e.clip.kind === "video" || e.clip.kind === "audio"
      );
      const firstGain = audioGainEntries[0]?.clip.gain_db ?? 0;
      const firstOpacity = Math.round((visualEntries[0]?.clip.opacity ?? 1) * 100);
      const firstSpeed = speedEntries[0]?.clip.speed ?? 1;
      const allMuted =
        audioGainEntries.length > 0 && audioGainEntries.every((e) => Boolean(e.clip.muted));
      const allBatchIds = selectedEntries.map((e) => e.clip.id);
      const batchVisualIds = visualEntries.map((e) => e.clip.id);

      return (
        <aside
          className="editor-pane editor-inspector editor-batch-inspector"
          aria-label={t("editor.inspector.batchTitle")}
          data-testid="batch-inspector"
        >
          <div className="editor-pane__header">
            <span className="editor-pane__title">{t("editor.inspector.batchTitle")}</span>
            <span className="editor-badge">
              {t("editor.inspector.batchCount", { count: selectedEntries.length })}
            </span>
          </div>

          <div className="editor-pane__scroll editor-inspector__body">
            <div className="editor-batch-inspector__list">
              {selectedEntries.slice(0, 5).map(({ clip: bClip }) => (
                <span key={bClip.id} className="editor-tag">
                  {bClip.name}
                </span>
              ))}
              {selectedEntries.length > 5 && (
                <span className="editor-tag">+{selectedEntries.length - 5}</span>
              )}
            </div>

            {visualEntries.length > 0 && (
              <div className="editor-inspector__section">
                <div className="editor-inspector__heading">
                  {t("editor.inspector.visualPlayback")}
                </div>
                <DeferredRangeField
                  resetKey={`batch-op-${allBatchIds.join(",")}`}
                  labelText={t("editor.inspector.opacity")}
                  formatValue={(pct) => `${pct}%`}
                  min={0}
                  max={100}
                  value={firstOpacity}
                  onLiveChange={(pct) => {
                    for (const ve of visualEntries) {
                      editorClock.setClipOverride(ve.clip.id, { opacity: pct / 100 });
                    }
                  }}
                  onCancelLive={() => {
                    for (const ve of visualEntries) {
                      editorClock.setClipOverride(ve.clip.id, null);
                    }
                  }}
                  onCommit={(pct) =>
                    applyOps(
                      visualEntries.map((ve) => ({
                        op: "update_clip",
                        clip_id: ve.clip.id,
                        opacity: pct / 100,
                      })),
                      t("editor.op.opacity")
                    )
                  }
                />

                {speedEntries.length > 0 && (
                  <DeferredRangeField
                    resetKey={`batch-spd-${allBatchIds.join(",")}`}
                    labelText={t("editor.inspector.speed")}
                    formatValue={(v) => `${v.toFixed(2)}×`}
                    min={0.25}
                    max={4}
                    step={0.05}
                    value={firstSpeed}
                    onCommit={(v) =>
                      applyOps(
                        speedEntries.map((se) => ({
                          op: "update_clip",
                          clip_id: se.clip.id,
                          speed: v,
                        })),
                        t("editor.op.speed")
                      )
                    }
                  />
                )}

                <div className="editor-chip-row">
                  {LOOK_PRESETS.map((preset) => (
                    <button
                      key={preset.id}
                      type="button"
                      className="editor-chip"
                      onClick={() =>
                        void applyOps(
                          visualEntries.map((ve) => ({
                            op: "update_clip",
                            clip_id: ve.clip.id,
                            grade: { ...(ve.clip.grade ?? {}), look_id: preset.id },
                          })),
                          t("editor.op.grade")
                        )
                      }
                    >
                      {t(`editor.inspector.look.${preset.id}` as never)}
                    </button>
                  ))}
                  {copiedGrade && (
                    <button
                      type="button"
                      className="editor-chip"
                      onClick={() => void pasteGrade(batchVisualIds, t("editor.op.grade"))}
                    >
                      <ClipboardPaste size={11} />
                      <span>{t("editor.inspector.pasteGrade")}</span>
                    </button>
                  )}
                </div>
              </div>
            )}

            {audioGainEntries.length > 0 && (
              <div className="editor-inspector__section">
                <div className="editor-inspector__heading">{t("editor.inspector.audio")}</div>
                <DeferredRangeField
                  resetKey={`batch-gain-${allBatchIds.join(",")}`}
                  labelText={t("editor.inspector.gainDb")}
                  formatValue={(v) => `${v > 0 ? "+" : ""}${v.toFixed(1)} dB`}
                  min={-60}
                  max={12}
                  step={0.5}
                  value={firstGain}
                  onCommit={(v) =>
                    applyOps(
                      audioGainEntries.map((ae) => ({
                        op: "update_clip",
                        clip_id: ae.clip.id,
                        gain_db: v,
                      })),
                      t("editor.op.gain")
                    )
                  }
                />
                <div className="editor-btn-row">
                  <Button
                    variant="ghost"
                    size="xs"
                    onClick={() =>
                      void applyOps(
                        audioGainEntries.map((ae) => ({
                          op: "update_clip",
                          clip_id: ae.clip.id,
                          muted: !allMuted,
                        })),
                        t("editor.op.mute")
                      )
                    }
                  >
                    <span>
                      {allMuted
                        ? t("editor.inspector.batchUnmute")
                        : t("editor.inspector.batchMute")}
                    </span>
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    onClick={() => void autoLevelClips(allBatchIds, -14)}
                  >
                    <Sparkles size={11} />
                    <span>{t("editor.inspector.autoLevelBtn")}</span>
                  </Button>
                </div>
              </div>
            )}

            <div className="editor-inspector__section">
              <div className="editor-btn-row">
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    void applyOps(
                      [
                        {
                          op: "delete_clips",
                          clip_ids: allBatchIds,
                          ripple: true,
                          keep_linked: true,
                        },
                      ],
                      t("editor.op.rippleDelete")
                    );
                    selectClips([]);
                  }}
                >
                  <Trash2 size={11} />
                  <span>{t("editor.timeline.rippleDelete")}</span>
                </Button>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    void applyOps(
                      [
                        {
                          op: "delete_clips",
                          clip_ids: allBatchIds,
                          ripple: false,
                          keep_linked: true,
                        },
                      ],
                      t("editor.op.deleteClips")
                    );
                    selectClips([]);
                  }}
                >
                  <span>{t("editor.inspector.batchDelete")}</span>
                </Button>
                <Button variant="ghost" size="xs" onClick={() => selectClips([])}>
                  <span>{t("editor.inspector.batchClearSelection")}</span>
                </Button>
              </div>
            </div>
          </div>
        </aside>
      );
    }
  }

  let selectedClip: Clip | null = null;
  let selectedTrack: Track | null = null;
  if (selectedClipIds.length > 0) {
    for (const tr of doc.tracks) {
      const found = tr.clips.find((c) => c.id === selectedClipIds[0]);
      if (found) {
        selectedClip = found;
        selectedTrack = tr;
        break;
      }
    }
  }

  const totalDurMs = computeDocumentDurationMs(doc);
  const captionTrack = doc.captions;
  const selectedCapBlock =
    selectedCaptionBlockId && captionTrack?.blocks
      ? (captionTrack.blocks.find((b) => b.id === selectedCaptionBlockId) ?? null)
      : null;

  if ((!selectedClip || !selectedTrack) && selectedCapBlock && captionTrack) {
    const capStyle = captionTrack.style ?? {};
    const updateCaptions = (patch: {
      captions_enabled?: boolean;
      caption_style?: typeof capStyle;
      caption_blocks?: typeof captionTrack.blocks;
    }) => applyOps([{ op: "update_captions", ...patch }], t("editor.op.updateCaptions"));

    return (
      <aside
        className="editor-pane editor-inspector"
        aria-label={t("editor.inspector.captionTitle")}
      >
        <div className="editor-pane__header">
          <span className="editor-pane__title">{t("editor.inspector.captionTitle")}</span>
          <span className="editor-badge">{t("editor.badge.stt")}</span>
        </div>

        <div className="editor-pane__scroll editor-inspector__body">
          <label className="editor-checkbox">
            <input
              type="checkbox"
              checked={captionTrack.enabled}
              onChange={(e) => void updateCaptions({ captions_enabled: e.target.checked })}
            />
            <span>{t("editor.inspector.captionEnabled")}</span>
          </label>

          <label className="editor-field">
            <span>{t("editor.inspector.captionText")}</span>
            <textarea
              className="editor-textarea"
              rows={3}
              key={`cap-${selectedCapBlock.id}-${selectedCapBlock.text}`}
              defaultValue={selectedCapBlock.text}
              onBlur={(e) => {
                const val = e.target.value.trim();
                if (val && val !== selectedCapBlock.text) {
                  const nextBlocks = (captionTrack.blocks ?? []).map((b) =>
                    b.id === selectedCapBlock.id ? { ...b, text: val } : b
                  );
                  void updateCaptions({ caption_blocks: nextBlocks });
                }
              }}
            />
          </label>

          <div className="editor-inspector__section">
            <div className="editor-inspector__grid">
              <label className="editor-field">
                <span>{t("editor.inspector.fontSize")}</span>
                <input
                  type="number"
                  className="editor-input"
                  min={16}
                  max={120}
                  value={capStyle.font_size ?? 42}
                  onChange={(e) =>
                    void updateCaptions({
                      caption_style: { ...capStyle, font_size: Number(e.target.value) },
                    })
                  }
                />
              </label>
              <DeferredRangeField
                resetKey={selectedCapBlock.id}
                labelText={t("editor.inspector.posY")}
                formatValue={(pct) => `${pct}%`}
                min={10}
                max={95}
                value={Math.round((capStyle.pos_y ?? 0.84) * 100)}
                onCommit={(pct) =>
                  updateCaptions({
                    caption_style: { ...capStyle, pos_y: pct / 100 },
                  })
                }
              />
            </div>
            <div className="editor-inspector__grid">
              <DeferredColorField
                resetKey={selectedCapBlock.id}
                label={t("editor.inspector.textColor")}
                value={capStyle.color || "#FFFFFF"}
                onCommit={(color) => updateCaptions({ caption_style: { ...capStyle, color } })}
              />
              <DeferredColorField
                resetKey={selectedCapBlock.id}
                label={t("editor.inspector.captionHighlight")}
                value={capStyle.highlight_color || "#FACC15"}
                onCommit={(highlight_color) =>
                  updateCaptions({ caption_style: { ...capStyle, highlight_color } })
                }
              />
            </div>
          </div>

          <Button
            variant="ghost"
            size="xs"
            onClick={() => {
              const nextBlocks = (captionTrack.blocks ?? []).filter(
                (b) => b.id !== selectedCapBlock.id
              );
              void updateCaptions({ caption_blocks: nextBlocks });
              selectCaptionBlock(null);
            }}
          >
            {t("editor.inspector.captionDelete")}
          </Button>
        </div>
      </aside>
    );
  }

  if (!selectedClip || !selectedTrack) {
    const matchedPreset =
      FRAME_SIZE_PRESETS.find((p) => p.w === doc.width && p.h === doc.height)?.key ?? "custom";
    return (
      <aside
        className="editor-pane editor-inspector"
        aria-label={t("editor.inspector.sequenceTitle")}
      >
        <div className="editor-pane__header">
          <span className="editor-pane__title">{t("editor.inspector.sequenceTitle")}</span>
        </div>

        <div className="editor-pane__scroll editor-inspector__body">
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.format")}</div>

            <label className="editor-field">
              <span>{t("editor.inspector.framePreset")}</span>
              <select
                className="editor-select"
                value={matchedPreset}
                onChange={(e) => {
                  const found = FRAME_SIZE_PRESETS.find((p) => p.key === e.target.value);
                  if (found) {
                    void applyOps(
                      [{ op: "update_sequence", width: found.w, height: found.h }],
                      t("editor.op.updateSeq")
                    );
                  }
                }}
              >
                {matchedPreset === "custom" && (
                  <option value="custom">
                    {doc.width}×{doc.height}
                  </option>
                )}
                {FRAME_SIZE_PRESETS.map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.label}
                  </option>
                ))}
              </select>
            </label>

            <div className="editor-inspector__grid">
              <label className="editor-field">
                <span>{t("editor.inspector.width")}</span>
                <input
                  type="number"
                  className="editor-input"
                  value={doc.width}
                  min={64}
                  max={16384}
                  step={2}
                  onChange={(e) => {
                    const w = Number(e.target.value);
                    if (w >= 64)
                      void applyOps(
                        [{ op: "update_sequence", width: w }],
                        t("editor.op.updateSeq")
                      );
                  }}
                />
              </label>
              <label className="editor-field">
                <span>{t("editor.inspector.height")}</span>
                <input
                  type="number"
                  className="editor-input"
                  value={doc.height}
                  min={64}
                  max={16384}
                  step={2}
                  onChange={(e) => {
                    const h = Number(e.target.value);
                    if (h >= 64)
                      void applyOps(
                        [{ op: "update_sequence", height: h }],
                        t("editor.op.updateSeq")
                      );
                  }}
                />
              </label>
            </div>

            <label className="editor-field">
              <span>{t("editor.lobby.fpsLabel")}</span>
              <select
                className="editor-select"
                value={doc.fps}
                onChange={(e) =>
                  void applyOps(
                    [{ op: "update_sequence", fps: Number(e.target.value) }],
                    t("editor.op.updateSeq")
                  )
                }
              >
                {!FPS_PRESETS.some((f) => f === doc.fps) && (
                  <option value={doc.fps}>{doc.fps} FPS</option>
                )}
                {FPS_PRESETS.map((f) => (
                  <option key={f} value={f}>
                    {f} FPS
                  </option>
                ))}
              </select>
            </label>
          </div>

          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.summary")}</div>
            <div className="editor-kv-row">
              <span>{t("editor.inspector.duration")}</span>
              <strong>{formatTimecode(totalDurMs, doc.fps)}</strong>
            </div>
            <div className="editor-kv-row">
              <span>{t("editor.inspector.tracksCount")}</span>
              <strong>{doc.tracks.length}</strong>
            </div>
            <div className="editor-kv-row">
              <span>{t("editor.inspector.markersCount")}</span>
              <strong>{doc.markers.length}</strong>
            </div>
            {(doc.in_point_ms != null || doc.out_point_ms != null) && (
              <>
                <div className="editor-kv-row">
                  <span>{t("editor.timeline.inOutRange")}</span>
                  <strong>
                    {formatTimecode(doc.in_point_ms ?? 0, doc.fps)} →{" "}
                    {formatTimecode(doc.out_point_ms ?? totalDurMs, doc.fps)}
                  </strong>
                </div>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() =>
                    void applyOps(
                      [{ op: "set_in_out", clear_in_out: true }],
                      t("editor.op.clearInOut")
                    )
                  }
                >
                  {t("editor.timeline.clearInOut")}
                </Button>
              </>
            )}
          </div>
        </div>
      </aside>
    );
  }

  const clip = selectedClip;
  const linkedAudioClip: Clip | null =
    clip.kind === "video" && clip.link_id
      ? (doc.tracks
          .filter((tr) => tr.kind === "audio")
          .flatMap((tr) => tr.clips)
          .find((c) => c.link_id === clip.link_id) ?? null)
      : null;
  const audioFadeTarget: Clip | null = selectedTrack.kind === "audio" ? clip : linkedAudioClip;
  const clipKindKey = `editor.clipKind.${clip.kind}`;

  const patchClip = (patch: Partial<Parameters<typeof applyOps>[0][number]>, label: string) =>
    applyOps([{ op: "update_clip", clip_id: clip.id, ...patch }], label);

  const patchSpecificClip = (
    clipId: string,
    patch: Partial<Parameters<typeof applyOps>[0][number]>,
    label: string
  ) => applyOps([{ op: "update_clip", clip_id: clipId, ...patch }], label);

  const curveLabel = (fc: EditorFadeCurve) => {
    const k = `editor.inspector.fadeCurve.${fc}`;
    return isMessageKey(k) ? t(k) : fc;
  };

  return (
    <aside className="editor-pane editor-inspector" aria-label={t("editor.inspector.clipTitle")}>
      <div className="editor-pane__header">
        <span className="editor-pane__title">{t("editor.inspector.clipTitle")}</span>
        <span className="editor-badge">
          {isMessageKey(clipKindKey) ? t(clipKindKey) : clip.kind}
        </span>
      </div>

      <div className="editor-pane__scroll editor-inspector__body">
        <label className="editor-field">
          <span>{t("editor.inspector.clipName")}</span>
          <input
            type="text"
            className="editor-input"
            key={`name-${clip.id}-${clip.name}`}
            defaultValue={clip.name}
            onBlur={(e) => {
              const v = e.target.value.trim();
              if (v && v !== clip.name) void patchClip({ name: v }, t("editor.op.renameClip"));
            }}
          />
        </label>

        {selectedTrack.kind === "video" && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.videoFade")}</div>
            <div className="editor-fade-row">
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.fadeInMs")}
                formatValue={(ms) => `${(ms / 1000).toFixed(2)}s`}
                min={0}
                max={Math.min(5000, clip.duration_ms)}
                step={50}
                value={clip.fade_in_ms ?? 0}
                onLiveChange={(ms) => editorClock.setClipOverride(clip.id, { fade_in_ms: ms })}
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(ms) => patchClip({ fade_in_ms: ms }, t("editor.op.transition"))}
              />
              <FadeCurvePicker
                value={(clip.fade_in_curve ?? "linear") as EditorFadeCurve}
                active={(clip.fade_in_ms ?? 0) > 0}
                ariaLabel={t("editor.inspector.fadeCurveIn")}
                labelForCurve={curveLabel}
                onChange={(fc) => void patchClip({ fade_in_curve: fc }, t("editor.op.transition"))}
              />
            </div>

            <div className="editor-fade-row">
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.fadeOutMs")}
                formatValue={(ms) => `${(ms / 1000).toFixed(2)}s`}
                min={0}
                max={Math.min(5000, clip.duration_ms)}
                step={50}
                value={clip.fade_out_ms ?? 0}
                onLiveChange={(ms) => editorClock.setClipOverride(clip.id, { fade_out_ms: ms })}
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(ms) => patchClip({ fade_out_ms: ms }, t("editor.op.transition"))}
              />
              <FadeCurvePicker
                value={(clip.fade_out_curve ?? "linear") as EditorFadeCurve}
                active={(clip.fade_out_ms ?? 0) > 0}
                ariaLabel={t("editor.inspector.fadeCurveOut")}
                labelForCurve={curveLabel}
                onChange={(fc) => void patchClip({ fade_out_curve: fc }, t("editor.op.transition"))}
              />
            </div>
          </div>
        )}

        {audioFadeTarget && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.audioFade")}</div>
            <div className="editor-fade-row">
              <DeferredRangeField
                resetKey={audioFadeTarget.id}
                labelText={t("editor.inspector.fadeInMs")}
                formatValue={(ms) => `${(ms / 1000).toFixed(2)}s`}
                min={0}
                max={Math.min(5000, audioFadeTarget.duration_ms)}
                step={50}
                value={audioFadeTarget.fade_in_ms ?? 0}
                onLiveChange={(ms) =>
                  editorClock.setClipOverride(audioFadeTarget.id, { fade_in_ms: ms })
                }
                onCancelLive={() => editorClock.setClipOverride(audioFadeTarget.id, null)}
                onCommit={(ms) =>
                  patchSpecificClip(
                    audioFadeTarget.id,
                    { fade_in_ms: ms },
                    t("editor.op.transition")
                  )
                }
              />
              <FadeCurvePicker
                value={(audioFadeTarget.fade_in_curve ?? "linear") as EditorFadeCurve}
                active={(audioFadeTarget.fade_in_ms ?? 0) > 0}
                ariaLabel={t("editor.inspector.fadeCurveIn")}
                labelForCurve={curveLabel}
                onChange={(fc) =>
                  void patchSpecificClip(
                    audioFadeTarget.id,
                    { fade_in_curve: fc },
                    t("editor.op.transition")
                  )
                }
              />
            </div>

            <div className="editor-fade-row">
              <DeferredRangeField
                resetKey={audioFadeTarget.id}
                labelText={t("editor.inspector.fadeOutMs")}
                formatValue={(ms) => `${(ms / 1000).toFixed(2)}s`}
                min={0}
                max={Math.min(5000, audioFadeTarget.duration_ms)}
                step={50}
                value={audioFadeTarget.fade_out_ms ?? 0}
                onLiveChange={(ms) =>
                  editorClock.setClipOverride(audioFadeTarget.id, { fade_out_ms: ms })
                }
                onCancelLive={() => editorClock.setClipOverride(audioFadeTarget.id, null)}
                onCommit={(ms) =>
                  patchSpecificClip(
                    audioFadeTarget.id,
                    { fade_out_ms: ms },
                    t("editor.op.transition")
                  )
                }
              />
              <FadeCurvePicker
                value={(audioFadeTarget.fade_out_curve ?? "linear") as EditorFadeCurve}
                active={(audioFadeTarget.fade_out_ms ?? 0) > 0}
                ariaLabel={t("editor.inspector.fadeCurveOut")}
                labelForCurve={curveLabel}
                onChange={(fc) =>
                  void patchSpecificClip(
                    audioFadeTarget.id,
                    { fade_out_curve: fc },
                    t("editor.op.transition")
                  )
                }
              />
            </div>

            <DeferredRangeField
              resetKey={audioFadeTarget.id}
              labelText={t("editor.inspector.gainDb")}
              formatValue={(db) => `${db.toFixed(1)}dB`}
              min={-60}
              max={12}
              step={0.5}
              value={audioFadeTarget.gain_db ?? 0}
              onLiveChange={(db) =>
                editorClock.setClipOverride(audioFadeTarget.id, { gain_db: db })
              }
              onCancelLive={() => editorClock.setClipOverride(audioFadeTarget.id, null)}
              onCommit={(db) =>
                patchSpecificClip(audioFadeTarget.id, { gain_db: db }, t("editor.op.gain"))
              }
            />

            <div className="editor-inspector__subrow">
              <label className="editor-checkbox">
                <input
                  type="checkbox"
                  checked={Boolean(audioFadeTarget.muted)}
                  onChange={(e) =>
                    void patchSpecificClip(
                      audioFadeTarget.id,
                      { muted: e.target.checked },
                      t("editor.op.mute")
                    )
                  }
                />
                <span>{t("editor.inspector.muted")}</span>
              </label>
              <Button
                variant="secondary"
                size="xs"
                onClick={() => void autoLevelClips([audioFadeTarget.id], -14)}
              >
                <Wand2 size={12} />
                <span>{t("editor.inspector.autoLevelBtn")}</span>
              </Button>
            </div>
          </div>
        )}

        {(clip.kind === "video" || clip.kind === "image") && (
          <>
            <div className="editor-inspector__section">
              <div className="editor-inspector__subrow">
                <div className="editor-inspector__heading">
                  <Palette size={12} /> <span>{t("editor.inspector.colorGrade")}</span>
                </div>
                <div className="editor-chip-row">
                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    onClick={() => copyGrade(clip.grade)}
                    title={t("editor.inspector.copyGrade")}
                    aria-label={t("editor.inspector.copyGrade")}
                  >
                    <Copy size={11} />
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    disabled={!copiedGrade}
                    onClick={() => void pasteGrade([clip.id], t("editor.op.pasteGrade"))}
                    title={t("editor.inspector.pasteGrade")}
                    aria-label={t("editor.inspector.pasteGrade")}
                  >
                    <ClipboardPaste size={11} />
                  </Button>
                  <Button
                    variant="ghost"
                    size="xs"
                    onClick={() => {
                      editorClock.setClipOverride(clip.id, null);
                      void patchClip({ clear_grade: true }, t("editor.op.grade"));
                    }}
                  >
                    {t("editor.inspector.resetGrade")}
                  </Button>
                </div>
              </div>

              <div className="editor-wheels-row" aria-label={t("editor.inspector.gradeWheels")}>
                <ColorWheel
                  label={t("editor.inspector.wheelShadows")}
                  x={clip.grade?.contrast ?? 0}
                  y={-(clip.grade?.shadows ?? 0)}
                  onLiveChange={(wx, wy) =>
                    editorClock.setClipOverride(clip.id, {
                      grade: { contrast: Number(wx.toFixed(2)), shadows: Number((-wy).toFixed(2)) },
                    })
                  }
                  onCommit={(wx, wy) => {
                    const nextGrade: ColorGrade = {
                      ...(clip.grade ?? {}),
                      contrast: Number(wx.toFixed(2)),
                      shadows: Number((-wy).toFixed(2)),
                    };
                    void patchClip({ grade: nextGrade }, t("editor.op.grade")).finally(() =>
                      editorClock.setClipOverride(clip.id, null)
                    );
                  }}
                />
                <ColorWheel
                  label={t("editor.inspector.wheelMidtones")}
                  x={clip.grade?.temperature ?? 0}
                  y={clip.grade?.tint ?? 0}
                  onLiveChange={(wx, wy) =>
                    editorClock.setClipOverride(clip.id, {
                      grade: { temperature: Number(wx.toFixed(2)), tint: Number(wy.toFixed(2)) },
                    })
                  }
                  onCommit={(wx, wy) => {
                    const nextGrade: ColorGrade = {
                      ...(clip.grade ?? {}),
                      temperature: Number(wx.toFixed(2)),
                      tint: Number(wy.toFixed(2)),
                    };
                    void patchClip({ grade: nextGrade }, t("editor.op.grade")).finally(() =>
                      editorClock.setClipOverride(clip.id, null)
                    );
                  }}
                />
                <ColorWheel
                  label={t("editor.inspector.wheelHighlights")}
                  x={(clip.grade?.exposure ?? 0) / 2}
                  y={-(clip.grade?.highlights ?? 0)}
                  onLiveChange={(wx, wy) =>
                    editorClock.setClipOverride(clip.id, {
                      grade: {
                        exposure: Number((wx * 2).toFixed(2)),
                        highlights: Number((-wy).toFixed(2)),
                      },
                    })
                  }
                  onCommit={(wx, wy) => {
                    const nextGrade: ColorGrade = {
                      ...(clip.grade ?? {}),
                      exposure: Number((wx * 2).toFixed(2)),
                      highlights: Number((-wy).toFixed(2)),
                    };
                    void patchClip({ grade: nextGrade }, t("editor.op.grade")).finally(() =>
                      editorClock.setClipOverride(clip.id, null)
                    );
                  }}
                />
              </div>

              <div
                className="editor-chip-row"
                role="group"
                aria-label={t("editor.inspector.lookPreset")}
              >
                {LOOK_PRESETS.map((preset) => {
                  const active = (clip.grade?.look_id || "none") === preset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      className={`editor-chip ${active ? "editor-chip--on" : ""}`}
                      onClick={() => {
                        const nextGrade: ColorGrade = { ...(clip.grade ?? {}), look_id: preset.id };
                        void patchClip({ grade: nextGrade }, t("editor.op.grade"));
                      }}
                    >
                      {t(`editor.inspector.look.${preset.id}` as never)}
                    </button>
                  );
                })}
              </div>

              <div className="editor-search-row">
                <input
                  type="text"
                  className="editor-input"
                  placeholder={t("editor.inspector.lutPath")}
                  aria-label={t("editor.inspector.lutPath")}
                  value={lutDraft || clip.grade?.lut_path || ""}
                  onChange={(e) =>
                    setLutDraftState({ clipId: activeClipKey, text: e.target.value })
                  }
                />
                <Button
                  variant="secondary"
                  size="xs"
                  onClick={async () => {
                    let chosen = lutDraft.trim();
                    if (!chosen && isDesktop()) {
                      const bridge = getBridge();
                      if (bridge) {
                        const files = await bridge.BrowseMediaFiles(t("editor.inspector.lutPath"));
                        if (files.length > 0) chosen = files[0];
                      }
                    }
                    if (!chosen) return;
                    const res = await importLUT(chosen);
                    if (res) {
                      setLutDraftState({ clipId: activeClipKey, text: "" });
                      void patchClip(
                        {
                          grade: {
                            ...(clip.grade ?? {}),
                            lut_path: res.lut_path,
                            lut_intensity: clip.grade?.lut_intensity ?? 1,
                          },
                        },
                        t("editor.op.grade")
                      );
                    }
                  }}
                >
                  <FolderOpen size={11} />
                  <span>{t("editor.inspector.lutImport")}</span>
                </Button>
              </div>

              {clip.grade?.lut_path && (
                <DeferredRangeField
                  resetKey={clip.id}
                  labelText={t("editor.inspector.lutIntensity")}
                  formatValue={(v) => `${Math.round(v * 100)}%`}
                  min={0}
                  max={1}
                  step={0.05}
                  value={clip.grade.lut_intensity ?? 1}
                  onLiveChange={(v) =>
                    editorClock.setClipOverride(clip.id, { grade: { lut_intensity: v } })
                  }
                  onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                  onCommit={(v) =>
                    patchClip({ grade: { ...clip.grade, lut_intensity: v } }, t("editor.op.grade"))
                  }
                />
              )}

              {(
                [
                  { key: "exposure", min: -2, max: 2, step: 0.05 },
                  { key: "contrast", min: -1, max: 1, step: 0.05 },
                  { key: "saturation", min: -1, max: 2, step: 0.05 },
                  { key: "temperature", min: -1, max: 1, step: 0.05 },
                  { key: "tint", min: -1, max: 1, step: 0.05 },
                  { key: "highlights", min: -1, max: 1, step: 0.05 },
                  { key: "shadows", min: -1, max: 1, step: 0.05 },
                ] as const
              ).map(({ key, min, max, step }) => (
                <DeferredRangeField
                  key={key}
                  resetKey={clip.id}
                  labelText={t(`editor.inspector.${key}` as never)}
                  formatValue={(v) => v.toFixed(2)}
                  min={min}
                  max={max}
                  step={step}
                  value={clip.grade?.[key] ?? 0}
                  onLiveChange={(v) =>
                    editorClock.setClipOverride(clip.id, { grade: { [key]: v } })
                  }
                  onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                  onCommit={(v) =>
                    patchClip({ grade: { ...(clip.grade ?? {}), [key]: v } }, t("editor.op.grade"))
                  }
                />
              ))}
            </div>

            <div className="editor-inspector__section">
              <div className="editor-inspector__subrow">
                <div className="editor-inspector__heading">
                  {t("editor.inspector.transformTitle")}
                </div>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    editorClock.setClipOverride(clip.id, null);
                    void patchClip({ clear_transform: true }, t("editor.op.transform"));
                  }}
                >
                  {t("editor.inspector.resetTransform")}
                </Button>
              </div>
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.scale")}
                formatValue={(v) => `${v.toFixed(2)}×`}
                min={0.1}
                max={4}
                step={0.05}
                value={clip.transform?.scale ?? 1}
                onLiveChange={(v) =>
                  editorClock.setClipOverride(clip.id, { transform: { scale: v } })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(v) =>
                  patchClip(
                    { transform: { ...(clip.transform ?? {}), scale: v } },
                    t("editor.op.transform")
                  )
                }
              />
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.rotation")}
                formatValue={(v) => `${Math.round(v)}°`}
                min={-180}
                max={180}
                step={1}
                value={clip.transform?.rotation ?? 0}
                onLiveChange={(v) =>
                  editorClock.setClipOverride(clip.id, { transform: { rotation: v } })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(v) =>
                  patchClip(
                    { transform: { ...(clip.transform ?? {}), rotation: v } },
                    t("editor.op.transform")
                  )
                }
              />
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.posX")}
                formatValue={(v) => v.toFixed(2)}
                min={-1}
                max={1}
                step={0.02}
                value={clip.transform?.pos_x ?? 0}
                onLiveChange={(v) =>
                  editorClock.setClipOverride(clip.id, { transform: { pos_x: v } })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(v) =>
                  patchClip(
                    { transform: { ...(clip.transform ?? {}), pos_x: v } },
                    t("editor.op.transform")
                  )
                }
              />
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.posY")}
                formatValue={(v) => v.toFixed(2)}
                min={-1}
                max={1}
                step={0.02}
                value={clip.transform?.pos_y ?? 0}
                onLiveChange={(v) =>
                  editorClock.setClipOverride(clip.id, { transform: { pos_y: v } })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(v) =>
                  patchClip(
                    { transform: { ...(clip.transform ?? {}), pos_y: v } },
                    t("editor.op.transform")
                  )
                }
              />
              {(
                [
                  ["cropTop", "crop_top"],
                  ["cropBottom", "crop_bottom"],
                  ["cropLeft", "crop_left"],
                  ["cropRight", "crop_right"],
                ] as const
              ).map(([labelKey, fieldKey]) => (
                <DeferredRangeField
                  key={fieldKey}
                  resetKey={clip.id}
                  labelText={t(`editor.inspector.${labelKey}` as never)}
                  formatValue={(v) => `${Math.round(v * 100)}%`}
                  min={0}
                  max={0.45}
                  step={0.01}
                  value={clip.transform?.[fieldKey] ?? 0}
                  onLiveChange={(v) =>
                    editorClock.setClipOverride(clip.id, { transform: { [fieldKey]: v } })
                  }
                  onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                  onCommit={(v) =>
                    patchClip(
                      { transform: { ...(clip.transform ?? {}), [fieldKey]: v } },
                      t("editor.op.transform")
                    )
                  }
                />
              ))}

              <label className="editor-checkbox">
                <input
                  type="checkbox"
                  checked={Boolean(clip.transform?.zoom_move?.enabled)}
                  onChange={(e) => {
                    const tr: ClipTransform = {
                      ...(clip.transform ?? {}),
                      zoom_move: e.target.checked
                        ? {
                            enabled: true,
                            start_scale: clip.transform?.zoom_move?.start_scale ?? 1,
                            end_scale: clip.transform?.zoom_move?.end_scale ?? 1.18,
                          }
                        : { enabled: false },
                    };
                    void patchClip({ transform: tr }, t("editor.op.transform"));
                  }}
                />
                <span>{t("editor.inspector.zoomMove")}</span>
              </label>

              {clip.transform?.zoom_move?.enabled && (
                <div className="editor-inspector__body">
                  <DeferredRangeField
                    resetKey={clip.id}
                    labelText={t("editor.inspector.startScale")}
                    formatValue={(v) => v.toFixed(2)}
                    min={0.5}
                    max={3}
                    step={0.05}
                    value={clip.transform.zoom_move.start_scale ?? 1}
                    onCommit={(v) =>
                      patchClip(
                        {
                          transform: {
                            ...(clip.transform ?? {}),
                            zoom_move: {
                              ...clip.transform!.zoom_move!,
                              start_scale: v,
                            },
                          },
                        },
                        t("editor.op.transform")
                      )
                    }
                  />
                  <DeferredRangeField
                    resetKey={clip.id}
                    labelText={t("editor.inspector.endScale")}
                    formatValue={(v) => v.toFixed(2)}
                    min={0.5}
                    max={3}
                    step={0.05}
                    value={clip.transform.zoom_move.end_scale ?? 1.18}
                    onCommit={(v) =>
                      patchClip(
                        {
                          transform: {
                            ...(clip.transform ?? {}),
                            zoom_move: {
                              ...clip.transform!.zoom_move!,
                              end_scale: v,
                            },
                          },
                        },
                        t("editor.op.transform")
                      )
                    }
                  />
                </div>
              )}
            </div>

            <div className="editor-inspector__section">
              <div className="editor-inspector__heading">
                <Sparkles size={12} /> <span>{t("editor.inspector.speedTitle")}</span>
              </div>
              <DeferredRangeField
                resetKey={clip.id}
                labelText={t("editor.inspector.speed")}
                formatValue={(v) => `${v.toFixed(2)}×`}
                min={0.25}
                max={4}
                step={0.05}
                value={clip.speed ?? 1}
                onCommit={(v) => patchClip({ speed: v }, t("editor.op.speed"))}
              />
              <div className="editor-chip-row">
                {SPEED_RAMP_PRESETS.map((preset) => (
                  <button
                    key={preset.id}
                    type="button"
                    className={`editor-chip ${
                      (preset.points.length === 0 && !clip.speed_ramp?.points?.length) ||
                      (clip.speed_ramp?.points?.length === preset.points.length &&
                        preset.points.length > 0)
                        ? "editor-chip--on"
                        : ""
                    }`}
                    onClick={() =>
                      patchClip(
                        preset.points.length === 0
                          ? { clear_speed_ramp: true }
                          : { speed_ramp: { ease: preset.ease, points: preset.points } },
                        t("editor.op.speed")
                      )
                    }
                  >
                    {t(`editor.inspector.speedRamp.${preset.id}` as never)}
                  </button>
                ))}
              </div>
              <SpeedRampEditor
                clip={clip}
                onCommit={(points, ease) =>
                  void patchClip({ speed_ramp: { ease, points } }, t("editor.op.speed"))
                }
              />
            </div>
          </>
        )}

        <div className="editor-inspector__section">
          <div className="editor-inspector__heading">{t("editor.inspector.visualPlayback")}</div>
          {selectedTrack.kind === "video" && (
            <DeferredRangeField
              resetKey={clip.id}
              labelText={t("editor.inspector.opacity")}
              formatValue={(pct) => `${pct}%`}
              min={0}
              max={100}
              value={Math.round((clip.opacity ?? 1) * 100)}
              onLiveChange={(pct) => editorClock.setClipOverride(clip.id, { opacity: pct / 100 })}
              onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
              onCommit={(pct) => patchClip({ opacity: pct / 100 }, t("editor.op.opacity"))}
            />
          )}

          {(clip.kind === "video" || clip.kind === "image" || clip.kind === "solid") && (
            <div className="editor-inspector__grid">
              <label className="editor-field">
                <span>{t("editor.inspector.transitionIn")}</span>
                <select
                  className="editor-select"
                  value={clip.transition_in?.kind ?? "none"}
                  onChange={(e) => {
                    const val = e.target.value;
                    if (val === "none") {
                      void patchClip({ clear_transition_in: true }, t("editor.op.transition"));
                    } else {
                      void patchClip(
                        {
                          transition_in: {
                            kind: val as (typeof EditorTransitionKindValues)[number],
                            duration_ms: clip.transition_in?.duration_ms ?? 500,
                          },
                        },
                        t("editor.op.transition")
                      );
                    }
                  }}
                >
                  <option value="none">{t("editor.inspector.transition.none")}</option>
                  {EditorTransitionKindValues.map((k) => (
                    <option key={k} value={k}>
                      {t(`editor.inspector.transition.${k}` as never)}
                    </option>
                  ))}
                </select>
              </label>
              {clip.transition_in && (
                <label className="editor-field">
                  <span>{t("editor.inspector.transitionDuration")}</span>
                  <input
                    type="number"
                    className="editor-input"
                    min={100}
                    max={4000}
                    step={50}
                    value={clip.transition_in.duration_ms}
                    onChange={(e) =>
                      void patchClip(
                        {
                          transition_in: {
                            ...clip.transition_in!,
                            duration_ms: Math.max(100, Number(e.target.value)),
                          },
                        },
                        t("editor.op.transition")
                      )
                    }
                  />
                </label>
              )}
            </div>
          )}

          {clip.kind === "video" && (
            <div className="editor-inspector__btn-row">
              <Button
                variant={clip.freeze ? "primary" : "secondary"}
                size="xs"
                onClick={() => void patchClip({ freeze: !clip.freeze }, t("editor.op.freeze"))}
              >
                <Snowflake size={12} />
                <span>{t("editor.inspector.freeze")}</span>
              </Button>
              <Button
                variant={clip.reversed ? "primary" : "secondary"}
                size="xs"
                onClick={() => void patchClip({ reversed: !clip.reversed }, t("editor.op.reverse"))}
              >
                <RotateCcw size={12} />
                <span>{t("editor.inspector.reverse")}</span>
              </Button>
              {clip.link_id && (
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() =>
                    void applyOps(
                      [{ op: "detach_audio", clip_id: clip.id }],
                      t("editor.op.detachAudio")
                    )
                  }
                >
                  <Unlink size={12} />
                  <span>{t("editor.inspector.detachAudio")}</span>
                </Button>
              )}
            </div>
          )}

          <div className="editor-inspector__grid">
            <label className="editor-field">
              <span>{t("editor.inspector.startMs")}</span>
              <input
                type="number"
                className="editor-input"
                key={`start-${clip.id}-${clip.start_ms}`}
                defaultValue={clip.start_ms}
                min={0}
                step={100}
                onBlur={(e) => {
                  const v = Math.max(0, Number(e.target.value));
                  if (Number.isFinite(v) && v !== clip.start_ms) {
                    void applyOps(
                      [{ op: "move_clip", clip_id: clip.id, start_ms: v, keep_linked: true }],
                      t("editor.op.moveClip")
                    );
                  }
                }}
              />
            </label>
            <label className="editor-field">
              <span>{t("editor.inspector.durationMs")}</span>
              <input
                type="number"
                className="editor-input"
                key={`dur-${clip.id}-${clip.duration_ms}`}
                defaultValue={clip.duration_ms}
                min={100}
                step={100}
                onBlur={(e) => {
                  const v = Math.max(100, Number(e.target.value));
                  if (Number.isFinite(v) && v !== clip.duration_ms) {
                    void applyOps(
                      [{ op: "trim_clip", clip_id: clip.id, duration_ms: v, keep_linked: true }],
                      t("editor.op.trimClip")
                    );
                  }
                }}
              />
            </label>
          </div>
        </div>

        {clip.kind === "solid" && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.solidColor")}</div>
            <div className="editor-swatches">
              {SOLID_COLOR_PRESETS.map((hex) => (
                <button
                  key={hex}
                  type="button"
                  className="editor-swatch-btn"
                  style={{ backgroundColor: hex }}
                  onClick={() => void patchClip({ solid_color: hex }, t("editor.op.solidColor"))}
                  aria-label={hex}
                />
              ))}
            </div>
            <DeferredColorField
              resetKey={clip.id}
              ariaLabel={t("editor.inspector.solidColor")}
              value={clip.solid_color || "#000000"}
              onLiveChange={(solid_color) => editorClock.setClipOverride(clip.id, { solid_color })}
              onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
              onCommit={(solid_color) => patchClip({ solid_color }, t("editor.op.solidColor"))}
            />
          </div>
        )}

        {clip.kind === "text" && clip.text_style && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.textStyle")}</div>
            <label className="editor-field">
              <span>{t("editor.inspector.textContent")}</span>
              <textarea
                className="editor-textarea"
                rows={3}
                key={`txt-${clip.id}-${clip.text_style.text}`}
                defaultValue={clip.text_style.text}
                onBlur={(e) => {
                  const val = e.target.value;
                  if (val !== clip.text_style?.text) {
                    void patchClip(
                      { text_style: { ...clip.text_style!, text: val } },
                      t("editor.op.editText")
                    );
                  }
                }}
              />
            </label>
            <div className="editor-inspector__grid">
              <label className="editor-field">
                <span>{t("editor.inspector.fontSize")}</span>
                <input
                  type="number"
                  className="editor-input"
                  value={clip.text_style.font_size ?? 42}
                  min={12}
                  max={240}
                  onChange={(e) =>
                    void patchClip(
                      { text_style: { ...clip.text_style!, font_size: Number(e.target.value) } },
                      t("editor.op.editText")
                    )
                  }
                />
              </label>
              <label className="editor-field">
                <span>{t("editor.inspector.posY")}</span>
                <input
                  type="number"
                  className="editor-input"
                  min={0}
                  max={1}
                  step={0.05}
                  value={clip.text_style.pos_y ?? 0.85}
                  onChange={(e) =>
                    void patchClip(
                      { text_style: { ...clip.text_style!, pos_y: Number(e.target.value) } },
                      t("editor.op.editText")
                    )
                  }
                />
              </label>
            </div>
            <div className="editor-inspector__grid">
              <DeferredColorField
                resetKey={clip.id}
                label={t("editor.inspector.textColor")}
                value={clip.text_style.color || "#FFFFFF"}
                onLiveChange={(color) =>
                  editorClock.setClipOverride(clip.id, {
                    text_style: { ...clip.text_style!, color },
                  })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(color) =>
                  patchClip({ text_style: { ...clip.text_style!, color } }, t("editor.op.editText"))
                }
              />
              <DeferredColorField
                resetKey={clip.id}
                label={t("editor.inspector.bgColor")}
                value={clip.text_style.bg_color || "#000000"}
                onLiveChange={(bg_color) =>
                  editorClock.setClipOverride(clip.id, {
                    text_style: { ...clip.text_style!, bg_color },
                  })
                }
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(bg_color) =>
                  patchClip(
                    { text_style: { ...clip.text_style!, bg_color } },
                    t("editor.op.editText")
                  )
                }
              />
            </div>
            <label className="editor-checkbox">
              <input
                type="checkbox"
                checked={Boolean(clip.text_style.bold)}
                onChange={(e) =>
                  void patchClip(
                    { text_style: { ...clip.text_style!, bold: e.target.checked } },
                    t("editor.op.editText")
                  )
                }
              />
              <span>{t("editor.inspector.bold")}</span>
            </label>
          </div>
        )}
      </div>
    </aside>
  );
};
