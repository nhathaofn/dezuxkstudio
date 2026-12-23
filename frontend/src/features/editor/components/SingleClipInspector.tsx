import React, { useState, useSyncExternalStore } from "react";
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
  EditorTransitionKindValues,
  type Clip,
  type ClipTransform,
  type ColorGrade,
  type EditorFadeCurve,
  type ProjectDocument,
  type Track,
} from "../../../contracts/generated";
import { getBridge, isDesktop } from "../../../lib/bridge";
import { isMessageKey, useT } from "../../../lib/i18n";
import {
  convertZoomMoveToKeyframes,
  evaluateClipAnimatedState,
  getUniqueKeyframeTimes,
} from "../core/keyframes";
import { LOOK_PRESETS, SPEED_RAMP_PRESETS } from "../core/looks";
import { SOLID_COLOR_PRESETS, type InspectorTab } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";
import { ColorWheel } from "./ColorWheel";
import { FadeCurvePicker } from "./FadeCurvePicker";
import { SpeedRampEditor } from "./SpeedRampEditor";

import { DeferredRangeField, DeferredColorField, KeyframedRangeField } from "./InspectorFields";
function getValidInspectorTabs(kind: Clip["kind"]): InspectorTab[] {
  switch (kind) {
    case "video":
      return ["basic", "color", "speed", "audio"];
    case "image":
    case "solid":
      return ["basic", "color"];
    case "text":
      return ["basic"];
    case "audio":
      return ["audio", "speed"];
    default:
      return ["basic"];
  }
}

const ignoreClock = () => () => {};
const subscribeClockTime = (cb: () => void) => editorClock.subscribeTime(cb);
const getClockPlayheadMs = () => editorClock.getPlayheadMs();

interface SingleClipInspectorProps {
  clip: Clip;
  track: Track;
  doc: ProjectDocument;
}

export const SingleClipInspector: React.FC<SingleClipInspectorProps> = ({ clip, track, doc }) => {
  const t = useT();
  const inspectorTab = useEditorStore((s) => s.inspectorTab);
  const setInspectorTab = useEditorStore((s) => s.setInspectorTab);
  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const copiedGrade = useEditorStore((s) => s.copiedGrade);
  const copyGrade = useEditorStore((s) => s.copyGrade);
  const pasteGrade = useEditorStore((s) => s.pasteGrade);
  const importLUT = useEditorStore((s) => s.importLUT);
  const autoLevelClips = useEditorStore((s) => s.autoLevelClips);
  const applyOps = useEditorStore((s) => s.applyOps);

  const playing = useEditorStore((s) => s.playing);

  const [lutDraftState, setLutDraftState] = useState<{ clipId: string; text: string }>({
    clipId: "",
    text: "",
  });
  const lutDraft = lutDraftState.clipId === clip.id ? lutDraftState.text : "";

  const validTabs = getValidInspectorTabs(clip.kind);
  const activeTab: InspectorTab = validTabs.includes(inspectorTab) ? inspectorTab : validTabs[0];

  const linkedAudioClip: Clip | null =
    clip.kind === "video" && clip.link_id
      ? (doc.tracks
          .filter((tr) => tr.kind === "audio")
          .flatMap((tr) => tr.clips)
          .find((c) => c.link_id === clip.link_id) ?? null)
      : null;
  const audioFadeTarget: Clip | null =
    track.kind === "audio" ? clip : (linkedAudioClip ?? (clip.kind === "video" ? clip : null));

  const mediaItem = clip.media_id ? doc.media_bin.find((m) => m.id === clip.media_id) : undefined;
  const canDetachAudio =
    clip.kind === "video" &&
    (Boolean(clip.link_id) || (!clip.muted && mediaItem?.has_audio !== false));

  const live = !playing || clip.keyframes?.length || linkedAudioClip?.keyframes?.length;
  const playheadMs = useSyncExternalStore(
    live ? subscribeClockTime : ignoreClock,
    getClockPlayheadMs,
    getClockPlayheadMs
  );
  const clipTimeMs = Math.max(
    0,
    Math.min(clip.duration_ms, Math.round(playheadMs - clip.start_ms))
  );
  const anim = evaluateClipAnimatedState(clip, clipTimeMs);
  const audioClipTimeMs = audioFadeTarget
    ? Math.max(
        0,
        Math.min(audioFadeTarget.duration_ms, Math.round(playheadMs - audioFadeTarget.start_ms))
      )
    : 0;
  const audioAnim = audioFadeTarget
    ? evaluateClipAnimatedState(audioFadeTarget, audioClipTimeMs)
    : null;

  const totalKfCount = getUniqueKeyframeTimes(clip.keyframes).length;
  const clipKindKey = `editor.clipKind.${clip.kind}`;
  const isVisual = clip.kind === "video" || clip.kind === "image" || clip.kind === "solid";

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
        <div className="editor-pane__header-actions">
          {totalKfCount > 0 && (
            <span className="editor-badge editor-inspector__kf-badge">
              {t("editor.inspector.kfActiveCount", { count: totalKfCount })}
            </span>
          )}
          <span className="editor-badge">
            {isMessageKey(clipKindKey) ? t(clipKindKey) : clip.kind}
          </span>
        </div>
      </div>

      <div className="editor-inspector__tabs" role="tablist" data-testid="inspector-tabs">
        {validTabs.map((tabId) => {
          const isSelected = activeTab === tabId;
          const labelKey =
            tabId === "basic"
              ? "editor.inspector.tabBasic"
              : tabId === "color"
                ? "editor.inspector.tabColor"
                : tabId === "speed"
                  ? "editor.inspector.tabSpeed"
                  : "editor.inspector.tabAudio";
          return (
            <button
              key={tabId}
              type="button"
              role="tab"
              aria-selected={isSelected}
              data-tab={tabId}
              className={`editor-inspector__tab ${isSelected ? "editor-inspector__tab--active" : ""}`}
              onClick={() => setInspectorTab(tabId)}
            >
              {t(labelKey)}
            </button>
          );
        })}
      </div>

      <div className="editor-pane__scroll editor-inspector__body">
        {activeTab === "basic" && (
          <>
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
                          [
                            {
                              op: "trim_clip",
                              clip_id: clip.id,
                              duration_ms: v,
                              keep_linked: true,
                            },
                          ],
                          t("editor.op.trimClip")
                        );
                      }
                    }}
                  />
                </label>
              </div>
              {track.kind === "video" && (
                <KeyframedRangeField
                  clip={clip}
                  prop="opacity"
                  clipTimeMs={clipTimeMs}
                  labelText={t("editor.inspector.opacity")}
                  formatValue={(pct) => `${pct}%`}
                  min={0}
                  max={100}
                  sliderValue={Math.round(anim.opacity * 100)}
                  animatedValue={anim.opacity}
                  hasTrack={anim.hasTrack("opacity")}
                  toKeyframeValue={(pct) => pct / 100}
                  onStaticLiveChange={(pct) =>
                    editorClock.setClipOverride(clip.id, { opacity: pct / 100 })
                  }
                  onStaticCommit={(pct) =>
                    patchClip({ opacity: pct / 100 }, t("editor.op.opacity"))
                  }
                  onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                  onCommitKeyframes={(keyframes) =>
                    patchClip({ keyframes }, t("editor.op.keyframes"))
                  }
                />
              )}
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
                      onClick={() =>
                        void patchClip({ solid_color: hex }, t("editor.op.solidColor"))
                      }
                      aria-label={hex}
                    />
                  ))}
                </div>
                <DeferredColorField
                  resetKey={clip.id}
                  ariaLabel={t("editor.inspector.solidColor")}
                  value={clip.solid_color || "#000000"}
                  onLiveChange={(solid_color) =>
                    editorClock.setClipOverride(clip.id, { solid_color })
                  }
                  onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                  onCommit={(solid_color) => patchClip({ solid_color }, t("editor.op.solidColor"))}
                />
              </div>
            )}

            {clip.kind === "text" &&
              (() => {
                const textStyle = clip.text_style ?? { text: "" };
                return (
                  <div className="editor-inspector__section">
                    <div className="editor-inspector__heading">
                      {t("editor.inspector.textStyle")}
                    </div>
                    <label className="editor-field">
                      <span>{t("editor.inspector.textContent")}</span>
                      <textarea
                        className="editor-textarea"
                        rows={3}
                        key={`txt-${clip.id}-${textStyle.text}`}
                        defaultValue={textStyle.text}
                        onBlur={(e) => {
                          const val = e.target.value;
                          if (val !== textStyle.text) {
                            void patchClip(
                              { text_style: { ...textStyle, text: val } },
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
                          value={textStyle.font_size ?? 42}
                          min={12}
                          max={240}
                          onChange={(e) =>
                            void patchClip(
                              { text_style: { ...textStyle, font_size: Number(e.target.value) } },
                              t("editor.op.editText")
                            )
                          }
                        />
                      </label>
                      <label className="editor-checkbox">
                        <input
                          type="checkbox"
                          checked={Boolean(textStyle.bold)}
                          onChange={(e) =>
                            void patchClip(
                              { text_style: { ...textStyle, bold: e.target.checked } },
                              t("editor.op.editText")
                            )
                          }
                        />
                        <span>{t("editor.inspector.bold")}</span>
                      </label>
                    </div>
                    <KeyframedRangeField
                      clip={clip}
                      prop="pos_x"
                      clipTimeMs={clipTimeMs}
                      labelText={t("editor.inspector.posX")}
                      formatValue={(v) => `${Math.round(v * 100)}%`}
                      min={0}
                      max={1}
                      step={0.01}
                      sliderValue={anim.textPosX}
                      animatedValue={anim.textPosX}
                      hasTrack={anim.hasTrack("pos_x")}
                      onStaticLiveChange={(v) =>
                        editorClock.setClipOverride(clip.id, {
                          text_style: { ...textStyle, pos_x: v },
                        })
                      }
                      onStaticCommit={(v) =>
                        patchClip(
                          { text_style: { ...textStyle, pos_x: v } },
                          t("editor.op.editText")
                        )
                      }
                      onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                      onCommitKeyframes={(keyframes) =>
                        patchClip({ keyframes }, t("editor.op.keyframes"))
                      }
                    />
                    <KeyframedRangeField
                      clip={clip}
                      prop="pos_y"
                      clipTimeMs={clipTimeMs}
                      labelText={t("editor.inspector.posY")}
                      formatValue={(v) => `${Math.round(v * 100)}%`}
                      min={0}
                      max={1}
                      step={0.01}
                      sliderValue={anim.textPosY}
                      animatedValue={anim.textPosY}
                      hasTrack={anim.hasTrack("pos_y")}
                      onStaticLiveChange={(v) =>
                        editorClock.setClipOverride(clip.id, {
                          text_style: { ...textStyle, pos_y: v },
                        })
                      }
                      onStaticCommit={(v) =>
                        patchClip(
                          { text_style: { ...textStyle, pos_y: v } },
                          t("editor.op.editText")
                        )
                      }
                      onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                      onCommitKeyframes={(keyframes) =>
                        patchClip({ keyframes }, t("editor.op.keyframes"))
                      }
                    />
                    <div className="editor-inspector__grid">
                      <DeferredColorField
                        resetKey={clip.id}
                        label={t("editor.inspector.textColor")}
                        value={textStyle.color || "#FFFFFF"}
                        onLiveChange={(color) =>
                          editorClock.setClipOverride(clip.id, {
                            text_style: { ...textStyle, color },
                          })
                        }
                        onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                        onCommit={(color) =>
                          patchClip(
                            { text_style: { ...textStyle, color } },
                            t("editor.op.editText")
                          )
                        }
                      />
                      <DeferredColorField
                        resetKey={clip.id}
                        label={t("editor.inspector.bgColor")}
                        value={textStyle.bg_color || "#000000"}
                        onLiveChange={(bg_color) =>
                          editorClock.setClipOverride(clip.id, {
                            text_style: { ...textStyle, bg_color },
                          })
                        }
                        onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                        onCommit={(bg_color) =>
                          patchClip(
                            { text_style: { ...textStyle, bg_color } },
                            t("editor.op.editText")
                          )
                        }
                      />
                    </div>
                  </div>
                );
              })()}

            {isVisual && (
              <>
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
                  <KeyframedRangeField
                    clip={clip}
                    prop="scale"
                    clipTimeMs={clipTimeMs}
                    labelText={t("editor.inspector.scale")}
                    formatValue={(v) => `${v.toFixed(2)}×`}
                    min={0.1}
                    max={4}
                    step={0.05}
                    sliderValue={anim.scale}
                    animatedValue={anim.scale}
                    hasTrack={anim.hasTrack("scale")}
                    onStaticLiveChange={(v) =>
                      editorClock.setClipOverride(clip.id, { transform: { scale: v } })
                    }
                    onStaticCommit={(v) =>
                      patchClip(
                        { transform: { ...(clip.transform ?? {}), scale: v } },
                        t("editor.op.transform")
                      )
                    }
                    onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                    onCommitKeyframes={(keyframes) =>
                      patchClip({ keyframes }, t("editor.op.keyframes"))
                    }
                  />
                  <KeyframedRangeField
                    clip={clip}
                    prop="pos_x"
                    clipTimeMs={clipTimeMs}
                    labelText={t("editor.inspector.posX")}
                    formatValue={(v) => v.toFixed(2)}
                    min={-1}
                    max={1}
                    step={0.02}
                    sliderValue={anim.posX}
                    animatedValue={anim.posX}
                    hasTrack={anim.hasTrack("pos_x")}
                    onStaticLiveChange={(v) =>
                      editorClock.setClipOverride(clip.id, { transform: { pos_x: v } })
                    }
                    onStaticCommit={(v) =>
                      patchClip(
                        { transform: { ...(clip.transform ?? {}), pos_x: v } },
                        t("editor.op.transform")
                      )
                    }
                    onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                    onCommitKeyframes={(keyframes) =>
                      patchClip({ keyframes }, t("editor.op.keyframes"))
                    }
                  />
                  <KeyframedRangeField
                    clip={clip}
                    prop="pos_y"
                    clipTimeMs={clipTimeMs}
                    labelText={t("editor.inspector.posY")}
                    formatValue={(v) => v.toFixed(2)}
                    min={-1}
                    max={1}
                    step={0.02}
                    sliderValue={anim.posY}
                    animatedValue={anim.posY}
                    hasTrack={anim.hasTrack("pos_y")}
                    onStaticLiveChange={(v) =>
                      editorClock.setClipOverride(clip.id, { transform: { pos_y: v } })
                    }
                    onStaticCommit={(v) =>
                      patchClip(
                        { transform: { ...(clip.transform ?? {}), pos_y: v } },
                        t("editor.op.transform")
                      )
                    }
                    onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                    onCommitKeyframes={(keyframes) =>
                      patchClip({ keyframes }, t("editor.op.keyframes"))
                    }
                  />
                  <KeyframedRangeField
                    clip={clip}
                    prop="rotation"
                    clipTimeMs={clipTimeMs}
                    labelText={t("editor.inspector.rotation")}
                    formatValue={(v) => `${Math.round(v)}°`}
                    min={-180}
                    max={180}
                    step={1}
                    sliderValue={anim.rotation}
                    animatedValue={anim.rotation}
                    hasTrack={anim.hasTrack("rotation")}
                    onStaticLiveChange={(v) =>
                      editorClock.setClipOverride(clip.id, { transform: { rotation: v } })
                    }
                    onStaticCommit={(v) =>
                      patchClip(
                        { transform: { ...(clip.transform ?? {}), rotation: v } },
                        t("editor.op.transform")
                      )
                    }
                    onJumpToClipTime={(targetMs) => setPlayheadMs(clip.start_ms + targetMs)}
                    onCommitKeyframes={(keyframes) =>
                      patchClip({ keyframes }, t("editor.op.keyframes"))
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
                      <Button
                        variant="secondary"
                        size="xs"
                        className="editor-inspector__convert-kf-btn"
                        data-testid="convert-zoom-move-btn"
                        onClick={() => {
                          const nextTracks = convertZoomMoveToKeyframes(clip);
                          const nextTransform: ClipTransform = {
                            ...(clip.transform ?? {}),
                            zoom_move: { enabled: false },
                          };
                          void patchClip(
                            { keyframes: nextTracks, transform: nextTransform },
                            t("editor.op.keyframes")
                          );
                        }}
                      >
                        <Sparkles size={11} />
                        <span>{t("editor.inspector.convertZoomMove")}</span>
                      </Button>
                    </div>
                  )}
                </div>

                <div className="editor-inspector__section">
                  <div className="editor-inspector__heading">
                    {t("editor.inspector.transitionsFades")}
                  </div>
                  <div className="editor-inspector__grid">
                    <label className="editor-field">
                      <span>{t("editor.inspector.transitionIn")}</span>
                      <select
                        className="editor-select"
                        value={clip.transition_in?.kind ?? "none"}
                        onChange={(e) => {
                          const val = e.target.value;
                          if (val === "none") {
                            void patchClip(
                              { clear_transition_in: true },
                              t("editor.op.transition")
                            );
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

                  <div className="editor-fade-row">
                    <DeferredRangeField
                      resetKey={clip.id}
                      labelText={t("editor.inspector.fadeInMs")}
                      formatValue={(ms) => `${(ms / 1000).toFixed(2)}s`}
                      min={0}
                      max={Math.min(5000, clip.duration_ms)}
                      step={50}
                      value={clip.fade_in_ms ?? 0}
                      onLiveChange={(ms) =>
                        editorClock.setClipOverride(clip.id, { fade_in_ms: ms })
                      }
                      onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                      onCommit={(ms) => patchClip({ fade_in_ms: ms }, t("editor.op.transition"))}
                    />
                    <FadeCurvePicker
                      value={(clip.fade_in_curve ?? "linear") as EditorFadeCurve}
                      active={(clip.fade_in_ms ?? 0) > 0}
                      ariaLabel={t("editor.inspector.fadeCurveIn")}
                      labelForCurve={curveLabel}
                      onChange={(fc) =>
                        void patchClip({ fade_in_curve: fc }, t("editor.op.transition"))
                      }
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
                      onLiveChange={(ms) =>
                        editorClock.setClipOverride(clip.id, { fade_out_ms: ms })
                      }
                      onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                      onCommit={(ms) => patchClip({ fade_out_ms: ms }, t("editor.op.transition"))}
                    />
                    <FadeCurvePicker
                      value={(clip.fade_out_curve ?? "linear") as EditorFadeCurve}
                      active={(clip.fade_out_ms ?? 0) > 0}
                      ariaLabel={t("editor.inspector.fadeCurveOut")}
                      labelForCurve={curveLabel}
                      onChange={(fc) =>
                        void patchClip({ fade_out_curve: fc }, t("editor.op.transition"))
                      }
                    />
                  </div>
                </div>
              </>
            )}
          </>
        )}

        {activeTab === "color" && isVisual && (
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
                onChange={(e) => setLutDraftState({ clipId: clip.id, text: e.target.value })}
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
                    setLutDraftState({ clipId: clip.id, text: "" });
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
                onLiveChange={(v) => editorClock.setClipOverride(clip.id, { grade: { [key]: v } })}
                onCancelLive={() => editorClock.setClipOverride(clip.id, null)}
                onCommit={(v) =>
                  patchClip({ grade: { ...(clip.grade ?? {}), [key]: v } }, t("editor.op.grade"))
                }
              />
            ))}
          </div>
        )}

        {activeTab === "speed" && (clip.kind === "video" || clip.kind === "audio") && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">
              <Sparkles size={12} /> <span>{t("editor.inspector.speedTitle")}</span>
            </div>

            <div className="editor-inspector__btn-row">
              {clip.kind === "video" && (
                <Button
                  variant={clip.freeze ? "primary" : "secondary"}
                  size="xs"
                  onClick={() => void patchClip({ freeze: !clip.freeze }, t("editor.op.freeze"))}
                >
                  <Snowflake size={12} />
                  <span>{t("editor.inspector.freeze")}</span>
                </Button>
              )}
              <Button
                variant={clip.reversed ? "primary" : "secondary"}
                size="xs"
                onClick={() => void patchClip({ reversed: !clip.reversed }, t("editor.op.reverse"))}
              >
                <RotateCcw size={12} />
                <span>{t("editor.inspector.reverse")}</span>
              </Button>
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
        )}

        {activeTab === "audio" && audioFadeTarget && audioAnim && (
          <div className="editor-inspector__section">
            <div className="editor-inspector__heading">{t("editor.inspector.audio")}</div>

            <KeyframedRangeField
              clip={audioFadeTarget}
              prop="gain_db"
              clipTimeMs={audioClipTimeMs}
              labelText={t("editor.inspector.gainDb")}
              formatValue={(db) => `${db.toFixed(1)}dB`}
              min={-60}
              max={12}
              step={0.5}
              sliderValue={audioAnim.gainDB}
              animatedValue={audioAnim.gainDB}
              hasTrack={audioAnim.hasTrack("gain_db")}
              onStaticLiveChange={(db) =>
                editorClock.setClipOverride(audioFadeTarget.id, { gain_db: db })
              }
              onStaticCommit={(db) =>
                patchSpecificClip(audioFadeTarget.id, { gain_db: db }, t("editor.op.gain"))
              }
              onJumpToClipTime={(targetMs) => setPlayheadMs(audioFadeTarget.start_ms + targetMs)}
              onCommitKeyframes={(keyframes) =>
                patchSpecificClip(audioFadeTarget.id, { keyframes }, t("editor.op.keyframes"))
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
              <div className="editor-inspector__btn-row">
                {canDetachAudio && (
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
          </div>
        )}
      </div>
    </aside>
  );
};
