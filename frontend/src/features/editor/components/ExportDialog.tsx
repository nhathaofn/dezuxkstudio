import React, { useEffect, useId, useRef, useState } from "react";
import { Download, Film, FolderOpen, Loader2, X } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { ErrorText } from "../../../components/ui/ErrorText";
import {
  Actions,
  EditorExportEncoderValues,
  EditorExportQualityValues,
  EditorLoudnessTargetValues,
  NodeTypes,
  type EditorExportEncoder,
  type EditorExportQuality,
  type EditorLoudnessTarget,
} from "../../../contracts/generated";
import { isDesktop } from "../../../lib/bridge";
import { isMessageKey, translateServerMessage, useT } from "../../../lib/i18n";
import { rtClient } from "../../../lib/rtClient";
import { findParam, useNodeSpec } from "../../workflow/useNodeSpecs";
import { formatTimecode } from "../core/timelineMath";
import {
  ASPECT_RATIO_PRESETS,
  FPS_PRESETS,
  SEQUENCE_PRESETS,
  type AspectRatioPreset,
} from "../core/types";
import { useEditorStore } from "../useEditorStore";

export const ExportDialog: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const t = useT();
  const titleId = useId();
  const modalRef = useRef<HTMLDivElement>(null);
  const snapshot = useEditorStore((s) => s.snapshot);
  const encoders = useEditorStore((s) => s.encoders);
  const exporting = useEditorStore((s) => s.exporting);
  const exportProgress = useEditorStore((s) => s.exportProgress);
  const lastExportResult = useEditorStore((s) => s.lastExportResult);
  const error = useEditorStore((s) => s.error);
  const detectEncoders = useEditorStore((s) => s.detectEncoders);
  const exportProject = useEditorStore((s) => s.exportProject);
  const reframeGuide = useEditorStore((s) => s.reframeGuide);
  const setReframeGuide = useEditorStore((s) => s.setReframeGuide);

  const exportSpec = useNodeSpec(NodeTypes.EDITOR_EXPORT);
  const encoderParam = findParam(exportSpec, "encoder");
  const qualityParam = findParam(exportSpec, "quality");
  const loudnessParam = findParam(exportSpec, "loudness_target");
  const aspectParam = findParam(exportSpec, "aspect_ratio");
  const overwriteParam = findParam(exportSpec, "overwrite");

  const encoderOptions = encoderParam?.options?.length
    ? encoderParam.options
    : [...EditorExportEncoderValues];
  const qualityOptions = qualityParam?.options?.length
    ? qualityParam.options
    : [...EditorExportQualityValues];
  const loudnessOptions = loudnessParam?.options?.length
    ? loudnessParam.options
    : [...EditorLoudnessTargetValues];
  const aspectOptions = aspectParam?.options?.length
    ? aspectParam.options
    : [...ASPECT_RATIO_PRESETS];

  const defaultEncoder = encoderParam?.default || "auto";
  const defaultQuality = qualityParam?.default || "balanced";
  const defaultLoudness = loudnessParam?.default || "raw";
  const defaultAspect = aspectParam?.default || "source";
  const defaultOverwrite = overwriteParam?.default === "true";

  const doc = snapshot?.document;
  const [encoderOverride, setEncoderOverride] = useState<string | null>(null);
  const [qualityOverride, setQualityOverride] = useState<string | null>(null);
  const [resolution, setResolution] = useState<string>(
    doc ? `${doc.width}x${doc.height}` : "1920x1080"
  );
  const [fps, setFps] = useState<number>(doc?.fps ?? 30);
  const [loudnessOverride, setLoudnessOverride] = useState<string | null>(null);
  const [aspectOverride, setAspectOverride] = useState<string | null>(null);
  const [overwriteOverride, setOverwriteOverride] = useState<boolean | null>(null);
  const [useInOutRange, setUseInOutRange] = useState<boolean>(
    doc?.in_point_ms != null || doc?.out_point_ms != null
  );
  const [outputName, setOutputName] = useState<string>(
    snapshot ? `${snapshot.record.slug}.mp4` : "export.mp4"
  );

  const encoder =
    encoderOverride && encoderOptions.includes(encoderOverride) ? encoderOverride : defaultEncoder;
  const quality =
    qualityOverride && qualityOptions.includes(qualityOverride) ? qualityOverride : defaultQuality;
  const loudnessTarget =
    loudnessOverride && loudnessOptions.includes(loudnessOverride)
      ? loudnessOverride
      : defaultLoudness;
  const aspectRatio =
    aspectOverride && aspectOptions.includes(aspectOverride) ? aspectOverride : defaultAspect;
  const overwrite = overwriteOverride ?? defaultOverwrite;

  useEffect(() => {
    void detectEncoders();
    return () => {
      setReframeGuide({ enabled: false });
    };
  }, [detectEncoders, setReframeGuide]);

  useEffect(() => {
    const prevFocus = document.activeElement;
    const firstEl = modalRef.current?.querySelector<HTMLElement>(
      'input:not(:disabled), select:not(:disabled), button:not(:disabled), [tabindex="0"]'
    );
    firstEl?.focus();
    return () => {
      if (prevFocus instanceof HTMLElement && prevFocus.isConnected) {
        prevFocus.focus();
      }
    };
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !exporting) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [exporting, onClose]);

  if (!snapshot || !doc) return null;

  const seqResolution = `${doc.width}x${doc.height}`;
  const hasPresetResolution = SEQUENCE_PRESETS.some(
    (p) => `${p.width}x${p.height}` === seqResolution
  );
  const hasPresetFps = FPS_PRESETS.some((f) => f === doc.fps);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    await exportProject({
      project_id: snapshot.record.id,
      output_name: outputName.trim() || undefined,
      encoder: encoder as EditorExportEncoder,
      quality: quality as EditorExportQuality,
      ...(aspectRatio === "source" ? { resolution } : {}),
      fps,
      loudness_target: loudnessTarget as EditorLoudnessTarget,
      use_in_out_range: useInOutRange,
      overwrite,
      ...(aspectRatio !== "source"
        ? {
            aspect_ratio: aspectRatio,
            reframe_x: reframeGuide.x * 2 - 1,
            reframe_y: reframeGuide.y * 2 - 1,
          }
        : {}),
      ...(useInOutRange
        ? {
            in_point_ms: doc.in_point_ms ?? 0,
            out_point_ms: doc.out_point_ms ?? undefined,
          }
        : {}),
    });
  };

  const handleOpenFolder = async () => {
    if (!lastExportResult?.output_path || !isDesktop()) return;
    try {
      await rtClient.request(Actions.SYSTEM_OPEN_FOLDER, { target: "workspace_root" });
    } catch {
      // ignore
    }
  };

  const handleModalKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== "Tab" || !modalRef.current) return;
    const items = Array.from(
      modalRef.current.querySelectorAll<HTMLElement>(
        'button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex="0"]'
      )
    );
    const first = items[0];
    const last = items[items.length - 1];
    if (!first || !last) return;
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  };

  const progressMsg = exportProgress
    ? (translateServerMessage(t, exportProgress.msg_key, exportProgress.msg_params) ??
      exportProgress.message)
    : "";

  return (
    <div
      className="editor-modal-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget && !exporting) onClose();
      }}
    >
      <div
        ref={modalRef}
        className="editor-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={handleModalKeyDown}
      >
        <div className="editor-modal__header">
          <h2 id={titleId} className="editor-modal__title">
            <Film size={16} />
            <span>{t("editor.export.title")}</span>
          </h2>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            disabled={exporting}
            onClick={onClose}
            aria-label={t("dialog.close")}
          >
            <X size={14} />
          </Button>
        </div>

        <form className="editor-modal__body" onSubmit={(e) => void handleSubmit(e)}>
          <label className="editor-field">
            <span>{t("editor.export.fileName")}</span>
            <input
              type="text"
              className="editor-input"
              value={outputName}
              onChange={(e) => setOutputName(e.target.value)}
            />
          </label>

          <div className="editor-modal__grid">
            <label className="editor-field">
              <span>{t("editor.export.encoder")}</span>
              <select
                className="editor-select"
                value={encoder}
                onChange={(e) => setEncoderOverride(e.target.value)}
              >
                {encoderOptions.map((enc) => {
                  const info = encoders.find((eInfo) => eInfo.id === enc);
                  const label =
                    enc === "auto"
                      ? t("editor.export.encoderAuto")
                      : info
                        ? `${info.label}${info.available ? "" : ` (${t("editor.export.unavailable")})`}`
                        : enc;
                  return (
                    <option key={enc} value={enc}>
                      {label}
                    </option>
                  );
                })}
              </select>
            </label>

            <label className="editor-field">
              <span>{t("editor.export.quality")}</span>
              <select
                className="editor-select"
                value={quality}
                onChange={(e) => setQualityOverride(e.target.value)}
              >
                {qualityOptions.map((q) => {
                  const qKey = `editor.export.quality.${q}`;
                  return (
                    <option key={q} value={q}>
                      {isMessageKey(qKey) ? t(qKey) : q}
                    </option>
                  );
                })}
              </select>
            </label>

            <label className="editor-field">
              <span>{t("editor.export.resolution")}</span>
              <select
                className="editor-select"
                value={resolution}
                onChange={(e) => setResolution(e.target.value)}
              >
                {!hasPresetResolution && (
                  <option value={seqResolution}>
                    {seqResolution} ({t("editor.export.resolutionCustom")})
                  </option>
                )}
                {SEQUENCE_PRESETS.map((p) => (
                  <option key={p.id} value={`${p.width}x${p.height}`}>
                    {p.width}x{p.height} ({t(p.labelKey)})
                  </option>
                ))}
              </select>
            </label>

            <label className="editor-field">
              <span>{t("editor.lobby.fpsLabel")}</span>
              <select
                className="editor-select"
                value={fps}
                onChange={(e) => setFps(Number(e.target.value))}
              >
                {!hasPresetFps && <option value={doc.fps}>{doc.fps} FPS</option>}
                {FPS_PRESETS.map((f) => (
                  <option key={f} value={f}>
                    {f} FPS
                  </option>
                ))}
              </select>
            </label>

            <label className="editor-field">
              <span>{t("editor.export.aspectRatio")}</span>
              <select
                className="editor-select"
                value={aspectRatio}
                onChange={(e) => {
                  const nextAr = e.target.value;
                  setAspectOverride(nextAr);
                  const preset = ASPECT_RATIO_PRESETS.includes(nextAr as AspectRatioPreset)
                    ? (nextAr as AspectRatioPreset)
                    : "source";
                  setReframeGuide({
                    aspectRatio: preset,
                    enabled: nextAr !== "source",
                  });
                }}
              >
                {aspectOptions.map((ar) => (
                  <option key={ar} value={ar}>
                    {ar === "source"
                      ? t("editor.export.aspectSource", { w: doc.width, h: doc.height })
                      : ar}
                  </option>
                ))}
              </select>
            </label>

            <label className="editor-field">
              <span>{t("editor.export.loudness")}</span>
              <select
                className="editor-select"
                value={loudnessTarget}
                onChange={(e) => setLoudnessOverride(e.target.value)}
              >
                {loudnessOptions.map((lt) => {
                  const ltKey = `editor.export.loudness.${lt}`;
                  return (
                    <option key={lt} value={lt}>
                      {isMessageKey(ltKey) ? t(ltKey) : lt}
                    </option>
                  );
                })}
              </select>
            </label>
          </div>

          {aspectRatio !== "source" && (
            <div className="editor-inspector__section">
              <label className="editor-checkbox">
                <input
                  type="checkbox"
                  checked={reframeGuide.enabled}
                  onChange={(e) => setReframeGuide({ enabled: e.target.checked })}
                />
                <span>{t("editor.export.reframeGuide")}</span>
              </label>
              <div className="editor-modal__grid">
                <label className="editor-field">
                  <span>
                    {t("editor.export.reframeX", { pct: Math.round(reframeGuide.x * 100) })}
                  </span>
                  <input
                    type="range"
                    min={0}
                    max={100}
                    value={Math.round(reframeGuide.x * 100)}
                    onChange={(e) => setReframeGuide({ x: Number(e.target.value) / 100 })}
                  />
                </label>
                <label className="editor-field">
                  <span>
                    {t("editor.export.reframeY", { pct: Math.round(reframeGuide.y * 100) })}
                  </span>
                  <input
                    type="range"
                    min={0}
                    max={100}
                    value={Math.round(reframeGuide.y * 100)}
                    onChange={(e) => setReframeGuide({ y: Number(e.target.value) / 100 })}
                  />
                </label>
              </div>
            </div>
          )}

          {(doc.in_point_ms != null || doc.out_point_ms != null) && (
            <label className="editor-checkbox">
              <input
                type="checkbox"
                checked={useInOutRange}
                onChange={(e) => setUseInOutRange(e.target.checked)}
              />
              <span>
                {t("editor.export.rangeOnly", {
                  inTime: formatTimecode(doc.in_point_ms ?? 0, doc.fps),
                  outTime: formatTimecode(doc.out_point_ms ?? snapshot.record.duration_ms, doc.fps),
                })}
              </span>
            </label>
          )}

          <label className="editor-checkbox">
            <input
              type="checkbox"
              checked={overwrite}
              onChange={(e) => setOverwriteOverride(e.target.checked)}
            />
            <span>{t("editor.export.overwrite")}</span>
          </label>

          {exporting && (
            <div className="editor-progress-box">
              <div className="editor-progress-box__text">
                <Loader2 size={14} className="animate-spin" />
                <span>{progressMsg || t("editor.export.rendering")}</span>
                <span>{Math.round(exportProgress?.percent ?? 0)}%</span>
              </div>
              <progress
                className="editor-progress-bar"
                max={100}
                value={exportProgress?.percent ?? 0}
              />
            </div>
          )}

          {lastExportResult && !exporting && (
            <div className="editor-export-result">
              <div>
                <strong>{t("editor.export.done")}</strong> — {lastExportResult.encoder_used} (
                {lastExportResult.duration_sec.toFixed(1)}s)
              </div>
              <div className="editor-export-result__path">{lastExportResult.output_path}</div>
              {isDesktop() && (
                <Button
                  type="button"
                  variant="secondary"
                  size="xs"
                  onClick={() => void handleOpenFolder()}
                >
                  <FolderOpen size={12} />
                  <span>{t("studio.export.openFolder")}</span>
                </Button>
              )}
            </div>
          )}

          <ErrorText error={error} />

          <div className="editor-modal__footer">
            <Button type="button" variant="ghost" size="sm" disabled={exporting} onClick={onClose}>
              {t("dialog.close")}
            </Button>
            <Button type="submit" variant="primary" size="sm" disabled={exporting}>
              {exporting ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />}
              <span>{t("editor.export.start")}</span>
            </Button>
          </div>
        </form>
      </div>
    </div>
  );
};
