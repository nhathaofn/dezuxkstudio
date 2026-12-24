import React, { useState } from "react";
import { Loader2, Plus, Trash2 } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import { ErrorText } from "../../components/ui/ErrorText";
import { Switch } from "../../components/ui/Switch";
import {
  NodeTypes,
  StudioAudioStrategyValues,
  StudioShotModeValues,
  StudioVideoQualityValues,
  type StudioAudioStrategy,
  type StudioGenre,
  type StudioProductionMode,
  type StudioProject,
  type StudioShotMode,
  type StudioVideoQuality,
} from "../../contracts/generated";
import { isMessageKey, useT } from "../../lib/i18n";
import { findParam, useNodeSpec } from "../workflow/useNodeSpecs";
import { StylePresetPicker } from "./StylePresetPicker";
import { useStudioStore } from "./useStudioStore";

const SCRIPT_LANGUAGES = ["vi", "en", "ja", "ko", "zh", "fr", "es", "de"] as const;
const IMAGE_RESOLUTIONS = ["1K", "2K", "4K"] as const;
const VIDEO_RESOLUTIONS = ["480p", "720p", "1080p"] as const;

export const CreateProjectDialog: React.FC<{
  onClose: () => void;
  initialAspectRatio?: string;
}> = ({ onClose, initialAspectRatio }) => {
  const t = useT();
  const scriptSpec = useNodeSpec(NodeTypes.SCRIPT_NORMALIZE);
  const shotSpec = useNodeSpec(NodeTypes.AUTHOR_SHOT_PROMPTS);
  const genreParam = findParam(scriptSpec, "genre");
  const genreOptions = (genreParam?.options ?? []) as StudioGenre[];
  const modeParam = findParam(shotSpec, "production_mode");
  const modeOptions = (modeParam?.options ?? []) as StudioProductionMode[];
  const aspectParam = findParam(scriptSpec, "aspect_ratio");
  const aspectOptions = aspectParam?.options ?? [];
  const createProject = useStudioStore((s) => s.createProject);
  const saving = useStudioStore((s) => s.saving);
  const error = useStudioStore((s) => s.error);
  const clearError = useStudioStore((s) => s.clearError);

  const [title, setTitle] = useState("");
  const [genre, setGenre] = useState("");
  const [productionMode, setProductionMode] = useState("");
  const [aspectRatio, setAspectRatio] = useState(initialAspectRatio ?? "");
  const [scriptLanguage, setScriptLanguage] = useState("vi");
  const [imageResolution, setImageResolution] = useState("1K");
  const [videoResolution, setVideoResolution] = useState("720p");
  const [videoQuality, setVideoQuality] = useState<StudioVideoQuality>("std");
  const [shotMode, setShotMode] = useState<StudioShotMode>("single");
  const [audioStrategy, setAudioStrategy] = useState<StudioAudioStrategy>("hybrid");
  const [strictProjectConfig, setStrictProjectConfig] = useState(true);
  const [stylePrompt, setStylePrompt] = useState("");
  const [autoApproveBatches, setAutoApproveBatches] = useState(false);

  const effectiveGenre = (genre || genreParam?.default || genreOptions[0] || "") as StudioGenre;
  const effectiveProductionMode = (productionMode ||
    modeParam?.default ||
    modeOptions[0] ||
    "") as StudioProductionMode;
  const effectiveAspectRatio = aspectRatio || aspectParam?.default || aspectOptions[0] || "";

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    const ok = await createProject({
      title: title.trim(),
      ...(effectiveGenre ? { genre: effectiveGenre } : {}),
      ...(effectiveProductionMode ? { production_mode: effectiveProductionMode } : {}),
      ...(effectiveAspectRatio ? { aspect_ratio: effectiveAspectRatio } : {}),
      script_language: scriptLanguage,
      default_image_resolution: imageResolution,
      default_video_resolution: videoResolution,
      default_video_quality: videoQuality,
      default_shot_mode: shotMode,
      audio_strategy: audioStrategy,
      strict_project_config: strictProjectConfig,
      style_prompt: stylePrompt.trim(),
      auto_approve_batches: autoApproveBatches,
    });
    if (ok) onClose();
  };

  return (
    <Dialog
      title={t("studio.modal.newProject")}
      onClose={onClose}
      busy={saving}
      size="lg"
      dirty={title.trim().length > 0 || stylePrompt.trim().length > 0}
      footer={(requestClose) => (
        <>
          <Button variant="ghost" onClick={requestClose} disabled={saving}>
            {t("studio.modal.cancel")}
          </Button>
          <Button
            variant="primary"
            onClick={handleSubmit}
            disabled={saving || title.trim().length === 0}
          >
            {saving ? <Loader2 size={14} className="animate-spin" /> : <Plus size={14} />}
            {t("studio.modal.create")}
          </Button>
        </>
      )}
    >
      <form className="studio-form-stack" onSubmit={handleSubmit}>
        <ErrorText error={error} onDismiss={clearError} />
        <div className="studio-settings-pair studio-settings-pair--title-aspect">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-title">
              {t("studio.modal.projectTitle")}
            </label>
            <input
              id="studio-new-title"
              className="input-control"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={t("studio.modal.projectTitlePlaceholder")}
              autoFocus
            />
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-aspect">
              {t("studio.modal.aspectRatio")}
            </label>
            <select
              id="studio-new-aspect"
              className="input-control"
              value={aspectRatio ? aspectRatio : effectiveAspectRatio}
              onChange={(e) => setAspectRatio(e.target.value)}
            >
              {aspectOptions.map((ar) => (
                <option key={ar} value={ar}>
                  {ar}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="studio-settings-pair">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-genre">
              {t("studio.modal.genre")}
            </label>
            <select
              id="studio-new-genre"
              className="input-control"
              value={effectiveGenre}
              onChange={(e) => setGenre(e.target.value)}
            >
              {genreOptions.map((g) => {
                const key = `studio.modal.genre.${g}`;
                return (
                  <option key={g} value={g}>
                    {isMessageKey(key) ? t(key) : g}
                  </option>
                );
              })}
            </select>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-mode">
              {t("studio.modal.mode")}
            </label>
            <select
              id="studio-new-mode"
              className="input-control"
              value={effectiveProductionMode}
              onChange={(e) => setProductionMode(e.target.value)}
            >
              {modeOptions.map((m) => {
                const key = `studio.modal.mode.${m}`;
                return (
                  <option key={m} value={m}>
                    {isMessageKey(key) ? t(key) : m}
                  </option>
                );
              })}
            </select>
          </div>
        </div>

        <div className="studio-settings-pair">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-lang">
              {t("studio.modal.scriptLanguage")}
            </label>
            <select
              id="studio-new-lang"
              className="input-control"
              value={scriptLanguage}
              onChange={(e) => setScriptLanguage(e.target.value)}
            >
              {SCRIPT_LANGUAGES.map((lang) => (
                <option key={lang} value={lang}>
                  {lang.toUpperCase()}
                </option>
              ))}
            </select>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-audio-strategy">
              {t("studio.modal.audioStrategy")}
            </label>
            <select
              id="studio-new-audio-strategy"
              className="input-control"
              value={audioStrategy}
              onChange={(e) => setAudioStrategy(e.target.value as StudioAudioStrategy)}
            >
              {StudioAudioStrategyValues.map((as) => {
                const key = `studio.modal.audioStrategy.${as}`;
                return (
                  <option key={as} value={as}>
                    {isMessageKey(key) ? t(key) : as}
                  </option>
                );
              })}
            </select>
          </div>
        </div>

        <div className="studio-settings-pair">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-img-res">
              {t("studio.modal.imageResolution")}
            </label>
            <select
              id="studio-new-img-res"
              className="input-control"
              value={imageResolution}
              onChange={(e) => setImageResolution(e.target.value)}
            >
              {IMAGE_RESOLUTIONS.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-vid-res">
              {t("studio.modal.videoResolution")}
            </label>
            <select
              id="studio-new-vid-res"
              className="input-control"
              value={videoResolution}
              onChange={(e) => setVideoResolution(e.target.value)}
            >
              {VIDEO_RESOLUTIONS.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="studio-settings-pair">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-vid-quality">
              {t("studio.modal.videoQuality")}
            </label>
            <select
              id="studio-new-vid-quality"
              className="input-control"
              value={videoQuality}
              onChange={(e) => setVideoQuality(e.target.value as StudioVideoQuality)}
            >
              {StudioVideoQualityValues.map((q) => {
                const key = `studio.modal.videoQuality.${q}`;
                return (
                  <option key={q} value={q}>
                    {isMessageKey(key) ? t(key) : q}
                  </option>
                );
              })}
            </select>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-new-shot-mode">
              {t("studio.modal.defaultShotMode")}
            </label>
            <select
              id="studio-new-shot-mode"
              className="input-control"
              value={shotMode}
              onChange={(e) => setShotMode(e.target.value as StudioShotMode)}
            >
              {StudioShotModeValues.map((sm) => (
                <option key={sm} value={sm}>
                  {sm}
                </option>
              ))}
            </select>
          </div>
        </div>

        <StylePresetPicker
          stylePrompt={stylePrompt}
          onChangeStylePrompt={setStylePrompt}
          disabled={saving}
          textareaId="studio-new-style"
          compact
        />

        <div className="studio-switch-row">
          <span className="field-label">{t("studio.modal.strictProjectConfig")}</span>
          <Switch
            checked={strictProjectConfig}
            onCheckedChange={setStrictProjectConfig}
            aria-label={t("studio.modal.strictProjectConfig")}
          />
        </div>

        <div className="studio-switch-row">
          <span className="field-label">{t("studio.modal.autoApprove")}</span>
          <Switch
            checked={autoApproveBatches}
            onCheckedChange={setAutoApproveBatches}
            aria-label={t("studio.modal.autoApprove")}
          />
        </div>
      </form>
    </Dialog>
  );
};

export const DeleteProjectDialog: React.FC<{
  project: StudioProject;
  onClose: () => void;
}> = ({ project, onClose }) => {
  const t = useT();
  const deleteProject = useStudioStore((s) => s.deleteProject);
  const saving = useStudioStore((s) => s.saving);
  const error = useStudioStore((s) => s.error);
  const clearError = useStudioStore((s) => s.clearError);
  const [deleteFiles, setDeleteFiles] = useState(false);

  const handleConfirm = async () => {
    const ok = await deleteProject(project.id, deleteFiles);
    if (ok) onClose();
  };

  return (
    <Dialog
      title={t("studio.sidebar.deleteProject")}
      onClose={onClose}
      busy={saving}
      size="sm"
      footer={(requestClose) => (
        <>
          <Button variant="ghost" size="sm" onClick={requestClose} disabled={saving}>
            {t("studio.modal.cancel")}
          </Button>
          <Button variant="danger" size="sm" onClick={handleConfirm} disabled={saving}>
            {saving ? <Loader2 size={14} className="animate-spin" /> : <Trash2 size={14} />}
            {t("studio.common.delete")}
          </Button>
        </>
      )}
    >
      <div className="studio-form-stack">
        <ErrorText error={error} onDismiss={clearError} />
        <p>{t("studio.sidebar.deleteConfirm", { title: project.title })}</p>
        <label className="studio-switch-row">
          <span className="field-label">{t("studio.sidebar.deleteWithFiles")}</span>
          <Switch
            checked={deleteFiles}
            onCheckedChange={setDeleteFiles}
            aria-label={t("studio.sidebar.deleteWithFiles")}
          />
        </label>
      </div>
    </Dialog>
  );
};
