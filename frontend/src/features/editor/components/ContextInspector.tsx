import React, { useEffect, useRef, useState } from "react";
import {
  ClipboardPaste,
  Copy,
  FolderOpen,
  Palette,
  RotateCcw,
  Snowflake,
  Sparkles,
  Unlink,
  Wand2,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import {
  EditorFadeCurveValues,
  EditorTransitionKindValues,
  type Clip,
  type ClipTransform,
  type ColorGrade,
  type Track,
} from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import { getBridge, isDesktop } from "../../../lib/bridge";
import { evaluateSpeedMultiplier, LOOK_PRESETS, SPEED_RAMP_PRESETS } from "../core/looks";
import { computeDocumentDurationMs, formatTimecode } from "../core/timelineMath";
import { FPS_PRESETS, SOLID_COLOR_PRESETS } from "../core/types";
import { useEditorStore } from "../useEditorStore";

interface DeferredRangeFieldProps {
  label: (val: number) => React.ReactNode;
  value: number;
  min: number;
  max: number;
  step?: number;
  resetKey: string;
  onCommit: (next: number) => Promise<unknown> | void;
}

const DeferredRangeField: React.FC<DeferredRangeFieldProps> = ({
  label,
  value,
  min,
  max,
  step,
  resetKey,
  onCommit,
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
      return;
    }
    setDraftState({ key: resetKey, base: value, val: next, committed: true });
    Promise.resolve(onCommit(next)).finally(() => {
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
    <label className="editor-field">
      <span>{label(displayVal)}</span>
      <input
        type="range"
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
          setDraftState({ key: resetKey, base: value, val: next, committed: false });
        }}
        onPointerUp={commit}
        onBlur={commit}
        onKeyUp={commit}
      />
    </label>
  );
};

interface DeferredColorFieldProps {
  label?: React.ReactNode;
  ariaLabel?: string;
  value: string;
  resetKey: string;
  onCommit: (next: string) => Promise<unknown> | void;
}

const DeferredColorField: React.FC<DeferredColorFieldProps> = ({
  label,
  ariaLabel,
  value,
  resetKey,
  onCommit,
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
      return;
    }
    setDraftState({ key: resetKey, base: value, val: next, committed: true });
    Promise.resolve(onCommit(next)).finally(() => {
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
  const applyOps = useEditorStore((s) => s.applyOps);
  const [lutDraftState, setLutDraftState] = useState<{ clipId: string; text: string }>({
    clipId: "",
    text: "",
  });

  const activeClipKey = selectedClipIds[0] ?? "";
  const lutDraft = lutDraftState.clipId === activeClipKey ? lutDraftState.text : "";

  const doc = snapshot?.document;
  if (!snapshot || !doc) return null;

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

  // Sequence Inspector when no clip is selected.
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
                min={10}
                max={95}
                value={Math.round((capStyle.pos_y ?? 0.84) * 100)}
                label={(pct) => `${t("editor.inspector.posY")} (${pct}%)`}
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
  const clipKindKey = `editor.clipKind.${clip.kind}`;
  const patchClip = (patch: Partial<Parameters<typeof applyOps>[0][number]>, label: string) =>
    applyOps([{ op: "update_clip", clip_id: clip.id, ...patch }], label);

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
              if (v && v !== clip.name) patchClip({ name: v }, t("editor.op.renameClip"));
            }}
          />
        </label>

        <div className="editor-inspector__section">
          <div className="editor-inspector__heading">{t("editor.inspector.timing")}</div>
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

        {selectedTrack.kind === "video" && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.visualPlayback")}</div>
            <DeferredRangeField
              resetKey={clip.id}
              min={0}
              max={100}
              value={Math.round((clip.opacity ?? 1) * 100)}
              label={(pct) => `${t("editor.inspector.opacity")} (${pct}%)`}
              onCommit={(pct) => patchClip({ opacity: pct / 100 }, t("editor.op.opacity"))}
            />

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
                  onClick={() =>
                    void patchClip({ reversed: !clip.reversed }, t("editor.op.reverse"))
                  }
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
          </div>
        )}

        {selectedTrack.kind === "audio" && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.audio")}</div>
            <DeferredRangeField
              resetKey={clip.id}
              min={-60}
              max={12}
              step={0.5}
              value={clip.gain_db ?? 0}
              label={(db) => `${t("editor.inspector.gainDb")} (${db.toFixed(1)} dB)`}
              onCommit={(db) => patchClip({ gain_db: db }, t("editor.op.gain"))}
            />
            <label className="editor-checkbox">
              <input
                type="checkbox"
                checked={Boolean(clip.muted)}
                onChange={(e) => void patchClip({ muted: e.target.checked }, t("editor.op.mute"))}
              />
              <span>{t("editor.inspector.muted")}</span>
            </label>
            <Button
              variant="secondary"
              size="xs"
              onClick={() => void autoLevelClips([clip.id], -14)}
            >
              <Wand2 size={12} />
              <span>{t("editor.inspector.autoLevelBtn")}</span>
            </Button>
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
                    onClick={() => void patchClip({ clear_grade: true }, t("editor.op.grade"))}
                  >
                    {t("editor.inspector.resetGrade")}
                  </Button>
                </div>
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
                  min={0}
                  max={1}
                  step={0.05}
                  value={clip.grade.lut_intensity ?? 1}
                  label={(v) => `${t("editor.inspector.lutIntensity")} (${Math.round(v * 100)}%)`}
                  onCommit={(v) =>
                    patchClip({ grade: { ...clip.grade, lut_intensity: v } }, t("editor.op.grade"))
                  }
                />
              )}

              {(
                [
                  { key: "exposure", min: -2, max: 2, step: 0.05 },
                  { key: "contrast", min: -1, max: 1, step: 0.05 },
                  { key: "temperature", min: -1, max: 1, step: 0.05 },
                  { key: "tint", min: -1, max: 1, step: 0.05 },
                  { key: "saturation", min: -1, max: 2, step: 0.05 },
                  { key: "highlights", min: -1, max: 1, step: 0.05 },
                  { key: "shadows", min: -1, max: 1, step: 0.05 },
                ] as const
              ).map(({ key, min, max, step }) => (
                <DeferredRangeField
                  key={key}
                  resetKey={clip.id}
                  min={min}
                  max={max}
                  step={step}
                  value={clip.grade?.[key] ?? 0}
                  label={(v) => `${t(`editor.inspector.${key}` as never)} (${v.toFixed(2)})`}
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
                  onClick={() =>
                    void patchClip({ clear_transform: true }, t("editor.op.transform"))
                  }
                >
                  {t("editor.inspector.resetTransform")}
                </Button>
              </div>
              <div className="editor-inspector__grid">
                <DeferredRangeField
                  resetKey={clip.id}
                  min={0.1}
                  max={4}
                  step={0.05}
                  value={clip.transform?.scale ?? 1}
                  label={(v) => `${t("editor.inspector.scale")} (${v.toFixed(2)}×)`}
                  onCommit={(v) =>
                    patchClip(
                      { transform: { ...(clip.transform ?? {}), scale: v } },
                      t("editor.op.transform")
                    )
                  }
                />
                <DeferredRangeField
                  resetKey={clip.id}
                  min={-180}
                  max={180}
                  step={1}
                  value={clip.transform?.rotation ?? 0}
                  label={(v) => `${t("editor.inspector.rotation")} (${Math.round(v)}°)`}
                  onCommit={(v) =>
                    patchClip(
                      { transform: { ...(clip.transform ?? {}), rotation: v } },
                      t("editor.op.transform")
                    )
                  }
                />
                <DeferredRangeField
                  resetKey={clip.id}
                  min={-1}
                  max={1}
                  step={0.02}
                  value={clip.transform?.pos_x ?? 0}
                  label={(v) => `${t("editor.inspector.posX")} (${v.toFixed(2)})`}
                  onCommit={(v) =>
                    patchClip(
                      { transform: { ...(clip.transform ?? {}), pos_x: v } },
                      t("editor.op.transform")
                    )
                  }
                />
                <DeferredRangeField
                  resetKey={clip.id}
                  min={-1}
                  max={1}
                  step={0.02}
                  value={clip.transform?.pos_y ?? 0}
                  label={(v) => `${t("editor.inspector.posY")} (${v.toFixed(2)})`}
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
                    min={0}
                    max={0.45}
                    step={0.01}
                    value={clip.transform?.[fieldKey] ?? 0}
                    label={(v) =>
                      `${t(`editor.inspector.${labelKey}` as never)} (${Math.round(v * 100)}%)`
                    }
                    onCommit={(v) =>
                      patchClip(
                        { transform: { ...(clip.transform ?? {}), [fieldKey]: v } },
                        t("editor.op.transform")
                      )
                    }
                  />
                ))}
              </div>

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
                <div className="editor-inspector__grid">
                  <DeferredRangeField
                    resetKey={clip.id}
                    min={0.5}
                    max={3}
                    step={0.05}
                    value={clip.transform.zoom_move.start_scale ?? 1}
                    label={(v) => `${t("editor.inspector.startScale")} (${v.toFixed(2)})`}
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
                    min={0.5}
                    max={3}
                    step={0.05}
                    value={clip.transform.zoom_move.end_scale ?? 1.18}
                    label={(v) => `${t("editor.inspector.endScale")} (${v.toFixed(2)})`}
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
                min={0.25}
                max={4}
                step={0.05}
                value={clip.speed ?? 1}
                label={(v) => `${t("editor.inspector.speed")} (${v.toFixed(2)}×)`}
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
              <svg
                className="editor-inspector__svg"
                viewBox="0 0 100 40"
                preserveAspectRatio="none"
              >
                <polyline
                  className="editor-inspector__svg-line"
                  points={Array.from({ length: 17 }, (_, i) => {
                    const ratio = i / 16;
                    const spd = evaluateSpeedMultiplier(
                      clip,
                      ratio * Math.max(1, clip.duration_ms)
                    );
                    const y = Math.max(3, Math.min(37, 37 - ((Math.min(4, spd) - 0.2) / 3.8) * 34));
                    return `${(ratio * 100).toFixed(1)},${y.toFixed(1)}`;
                  }).join(" ")}
                />
              </svg>
            </div>
          </>
        )}

        <div className="editor-inspector__section">
          <div className="editor-inspector__heading">{t("editor.inspector.transitionsFades")}</div>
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
          <div className="editor-inspector__grid">
            <label className="editor-field">
              <span>{t("editor.inspector.fadeInMs")}</span>
              <input
                type="number"
                className="editor-input"
                min={0}
                max={clip.duration_ms}
                step={50}
                value={clip.fade_in_ms ?? 0}
                onChange={(e) =>
                  void patchClip(
                    { fade_in_ms: Math.max(0, Number(e.target.value)) },
                    t("editor.op.transition")
                  )
                }
              />
            </label>
            <label className="editor-field">
              <span>{t("editor.inspector.fadeOutMs")}</span>
              <input
                type="number"
                className="editor-input"
                min={0}
                max={clip.duration_ms}
                step={50}
                value={clip.fade_out_ms ?? 0}
                onChange={(e) =>
                  void patchClip(
                    { fade_out_ms: Math.max(0, Number(e.target.value)) },
                    t("editor.op.transition")
                  )
                }
              />
            </label>
            <label className="editor-field">
              <span>{t("editor.inspector.fadeCurveIn")}</span>
              <select
                className="editor-select"
                value={clip.fade_in_curve ?? "linear"}
                onChange={(e) =>
                  void patchClip(
                    { fade_in_curve: e.target.value as (typeof EditorFadeCurveValues)[number] },
                    t("editor.op.transition")
                  )
                }
              >
                {EditorFadeCurveValues.map((fc) => (
                  <option key={fc} value={fc}>
                    {t(`editor.inspector.fadeCurve.${fc}` as never)}
                  </option>
                ))}
              </select>
            </label>
            <label className="editor-field">
              <span>{t("editor.inspector.fadeCurveOut")}</span>
              <select
                className="editor-select"
                value={clip.fade_out_curve ?? "linear"}
                onChange={(e) =>
                  void patchClip(
                    { fade_out_curve: e.target.value as (typeof EditorFadeCurveValues)[number] },
                    t("editor.op.transition")
                  )
                }
              >
                {EditorFadeCurveValues.map((fc) => (
                  <option key={fc} value={fc}>
                    {t(`editor.inspector.fadeCurve.${fc}` as never)}
                  </option>
                ))}
              </select>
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
                onCommit={(color) =>
                  patchClip({ text_style: { ...clip.text_style!, color } }, t("editor.op.editText"))
                }
              />
              <DeferredColorField
                resetKey={clip.id}
                label={t("editor.inspector.bgColor")}
                value={clip.text_style.bg_color || "#000000"}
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
