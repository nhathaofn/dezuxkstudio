import React from "react";
import { ClipboardPaste, Sparkles, Trash2 } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { type Clip, type Track } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { LOOK_PRESETS } from "../core/looks";
import { computeDocumentDurationMs, formatTimecode } from "../core/timelineMath";
import { FPS_PRESETS } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";

import { DeferredRangeField, DeferredColorField } from "./InspectorFields";
import { SingleClipInspector } from "./SingleClipInspector";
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
  const pasteGrade = useEditorStore((s) => s.pasteGrade);
  const autoLevelClips = useEditorStore((s) => s.autoLevelClips);
  const selectClips = useEditorStore((s) => s.selectClips);
  const applyOps = useEditorStore((s) => s.applyOps);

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
                <div className="editor-inspector__btn-row">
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
              <div className="editor-inspector__btn-row">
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

  return <SingleClipInspector clip={selectedClip} track={selectedTrack} doc={doc} />;
};
