import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  AlertTriangle,
  Cpu,
  FolderOpen,
  Loader2,
  Palette,
  RefreshCw,
  RotateCcw,
  Save,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { Switch } from "../../components/ui/Switch";
import {
  NodeTypes,
  StudioAudioStrategyValues,
  StudioGenreValues,
  StudioProductionModeValues,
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
import { MediaModelSelect } from "../mediagen/MediaModelSelect";
import { resolvePurposeDefault } from "../mediagen/types";
import { useProvidersStore } from "../providers/useProvidersStore";
import { useSystemStore } from "../system/useSystemStore";
import { findParam, useNodeSpec } from "../workflow/useNodeSpecs";
import { StylePresetPicker } from "./StylePresetPicker";
import { useStudioStore } from "./useStudioStore";

const SCRIPT_LANGUAGES = ["vi", "en", "ja", "ko", "zh", "fr", "es", "de"] as const;
const IMAGE_RESOLUTIONS = ["1K", "2K", "4K"] as const;
const VIDEO_RESOLUTIONS = ["480p", "720p", "1080p"] as const;

export const ProjectSettingsPanel: React.FC<{
  project: StudioProject;
  busy: boolean;
  canOpenFolder: boolean;
  onRequestDelete: () => void;
}> = ({ project, busy, canOpenFolder, onRequestDelete }) => {
  const t = useT();
  const navigate = useNavigate();
  const providerDefaults = useProvidersStore((s) => s.defaults);
  const scriptSpec = useNodeSpec(NodeTypes.SCRIPT_NORMALIZE);
  const shotSpec = useNodeSpec(NodeTypes.AUTHOR_SHOT_PROMPTS);
  const genreParam = findParam(scriptSpec, "genre");
  const modeParam = findParam(shotSpec, "production_mode");
  const aspectParam = findParam(scriptSpec, "aspect_ratio");

  const genreOptions = ((genreParam?.options?.length ? genreParam.options : StudioGenreValues) ??
    StudioGenreValues) as StudioGenre[];
  const modeOptions = ((modeParam?.options?.length
    ? modeParam.options
    : StudioProductionModeValues) ?? StudioProductionModeValues) as StudioProductionMode[];
  const aspectOptions = aspectParam?.options?.length
    ? aspectParam.options
    : ["16:9", "9:16", "1:1"];

  const updateProject = useStudioStore((s) => s.updateProject);
  const syncWorkspace = useStudioStore((s) => s.syncWorkspace);
  const saving = useStudioStore((s) => s.saving);
  const openFolder = useSystemStore((s) => s.openFolder);

  const [title, setTitle] = useState(project.title);
  const [genre, setGenre] = useState<StudioGenre>(project.genre);
  const [productionMode, setProductionMode] = useState<StudioProductionMode>(
    project.production_mode
  );
  const [aspectRatio, setAspectRatio] = useState(project.aspect_ratio);
  const [scriptLanguage, setScriptLanguage] = useState(project.script_language || "vi");
  const [imageResolution, setImageResolution] = useState(project.default_image_resolution || "1K");
  const [videoResolution, setVideoResolution] = useState(
    project.default_video_resolution || "720p"
  );
  const [videoQuality, setVideoQuality] = useState<StudioVideoQuality>(
    project.default_video_quality || "std"
  );
  const [shotMode, setShotMode] = useState<StudioShotMode>(project.default_shot_mode || "single");
  const [audioStrategy, setAudioStrategy] = useState<StudioAudioStrategy>(
    project.audio_strategy || "hybrid"
  );
  const [narratorVoiceId, setNarratorVoiceId] = useState(project.narrator_voice_id || "");
  const [narratorVoiceStyle, setNarratorVoiceStyle] = useState(project.narrator_voice_style || "");
  const [strictProjectConfig, setStrictProjectConfig] = useState(
    project.strict_project_config ?? true
  );
  const [stylePrompt, setStylePrompt] = useState(project.style_prompt);
  const [autoApproveBatches, setAutoApproveBatches] = useState(project.auto_approve_batches);
  const [defaultTextModel, setDefaultTextModel] = useState(project.default_text_model);
  const [defaultImageModel, setDefaultImageModel] = useState(project.default_image_model);
  const [defaultVideoModel, setDefaultVideoModel] = useState(project.default_video_model);
  const [defaultTtsModel, setDefaultTtsModel] = useState(project.default_tts_model);

  const isDirty =
    title.trim() !== project.title ||
    genre !== project.genre ||
    productionMode !== project.production_mode ||
    aspectRatio !== project.aspect_ratio ||
    scriptLanguage !== (project.script_language || "vi") ||
    imageResolution !== (project.default_image_resolution || "1K") ||
    videoResolution !== (project.default_video_resolution || "720p") ||
    videoQuality !== (project.default_video_quality || "std") ||
    shotMode !== (project.default_shot_mode || "single") ||
    audioStrategy !== (project.audio_strategy || "hybrid") ||
    narratorVoiceId.trim() !== (project.narrator_voice_id || "") ||
    narratorVoiceStyle.trim() !== (project.narrator_voice_style || "") ||
    strictProjectConfig !== (project.strict_project_config ?? true) ||
    stylePrompt.trim() !== project.style_prompt.trim() ||
    autoApproveBatches !== project.auto_approve_batches ||
    defaultTextModel !== project.default_text_model ||
    defaultImageModel !== project.default_image_model ||
    defaultVideoModel !== project.default_video_model ||
    defaultTtsModel !== project.default_tts_model;

  const handleReset = () => {
    setTitle(project.title);
    setGenre(project.genre);
    setProductionMode(project.production_mode);
    setAspectRatio(project.aspect_ratio);
    setScriptLanguage(project.script_language || "vi");
    setImageResolution(project.default_image_resolution || "1K");
    setVideoResolution(project.default_video_resolution || "720p");
    setVideoQuality(project.default_video_quality || "std");
    setShotMode(project.default_shot_mode || "single");
    setAudioStrategy(project.audio_strategy || "hybrid");
    setNarratorVoiceId(project.narrator_voice_id || "");
    setNarratorVoiceStyle(project.narrator_voice_style || "");
    setStrictProjectConfig(project.strict_project_config ?? true);
    setStylePrompt(project.style_prompt);
    setAutoApproveBatches(project.auto_approve_batches);
    setDefaultTextModel(project.default_text_model);
    setDefaultImageModel(project.default_image_model);
    setDefaultVideoModel(project.default_video_model);
    setDefaultTtsModel(project.default_tts_model);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    await updateProject({
      id: project.id,
      title: title.trim(),
      genre,
      production_mode: productionMode,
      aspect_ratio: aspectRatio,
      script_language: scriptLanguage,
      default_image_resolution: imageResolution,
      default_video_resolution: videoResolution,
      default_video_quality: videoQuality,
      default_shot_mode: shotMode,
      audio_strategy: audioStrategy,
      narrator_voice_id: narratorVoiceId.trim(),
      narrator_voice_style: narratorVoiceStyle.trim(),
      strict_project_config: strictProjectConfig,
      style_prompt: stylePrompt.trim(),
      auto_approve_batches: autoApproveBatches,
      default_text_model: defaultTextModel,
      default_image_model: defaultImageModel,
      default_video_model: defaultVideoModel,
      default_tts_model: defaultTtsModel,
    });
  };

  return (
    <form className="studio-form-stack studio-settings-page" onSubmit={(e) => void handleSave(e)}>
      <div className="studio-stage-header">
        <h2 className="studio-stage-title">{t("studio.settings.title")}</h2>
        <div className="studio-toolbar">
          {isDirty && (
            <Button variant="ghost" size="sm" onClick={handleReset} disabled={busy}>
              <RotateCcw size={13} />
              {t("studio.modal.cancel")}
            </Button>
          )}
          <Button
            variant="primary"
            size="sm"
            type="submit"
            disabled={busy || !isDirty || title.trim().length === 0}
          >
            {saving ? <Loader2 size={13} className="animate-spin" /> : <Save size={13} />}
            {t("studio.settings.saveChanges")}
          </Button>
        </div>
      </div>

      <div className="studio-settings-top-grid">
        <Card
          icon={SlidersHorizontal}
          title={t("studio.settings.generalTitle")}
          className="card--flex-fill"
        >
          <div className="studio-settings-card-body">
            <div className="studio-settings-pair studio-settings-pair--title-aspect">
              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-title">
                  {t("studio.modal.projectTitle")}
                </label>
                <input
                  id="studio-set-title"
                  className="input-control"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder={t("studio.modal.projectTitlePlaceholder")}
                  disabled={busy}
                />
              </div>

              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-aspect">
                  {t("studio.modal.aspectRatio")}
                </label>
                <select
                  id="studio-set-aspect"
                  className="input-control"
                  value={aspectRatio}
                  onChange={(e) => setAspectRatio(e.target.value)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-genre">
                  {t("studio.modal.genre")}
                </label>
                <select
                  id="studio-set-genre"
                  className="input-control"
                  value={genre}
                  onChange={(e) => setGenre(e.target.value as StudioGenre)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-mode">
                  {t("studio.modal.mode")}
                </label>
                <select
                  id="studio-set-mode"
                  className="input-control"
                  value={productionMode}
                  onChange={(e) => setProductionMode(e.target.value as StudioProductionMode)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-lang">
                  {t("studio.modal.scriptLanguage")}
                </label>
                <select
                  id="studio-set-lang"
                  className="input-control"
                  value={scriptLanguage}
                  onChange={(e) => setScriptLanguage(e.target.value)}
                  disabled={busy}
                >
                  {SCRIPT_LANGUAGES.map((lang) => (
                    <option key={lang} value={lang}>
                      {lang.toUpperCase()}
                    </option>
                  ))}
                </select>
              </div>

              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-audio-strategy">
                  {t("studio.modal.audioStrategy")}
                </label>
                <select
                  id="studio-set-audio-strategy"
                  className="input-control"
                  value={audioStrategy}
                  onChange={(e) => setAudioStrategy(e.target.value as StudioAudioStrategy)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-img-res">
                  {t("studio.modal.imageResolution")}
                </label>
                <select
                  id="studio-set-img-res"
                  className="input-control"
                  value={imageResolution}
                  onChange={(e) => setImageResolution(e.target.value)}
                  disabled={busy}
                >
                  {IMAGE_RESOLUTIONS.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
              </div>

              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-vid-res">
                  {t("studio.modal.videoResolution")}
                </label>
                <select
                  id="studio-set-vid-res"
                  className="input-control"
                  value={videoResolution}
                  onChange={(e) => setVideoResolution(e.target.value)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-vid-quality">
                  {t("studio.modal.videoQuality")}
                </label>
                <select
                  id="studio-set-vid-quality"
                  className="input-control"
                  value={videoQuality}
                  onChange={(e) => setVideoQuality(e.target.value as StudioVideoQuality)}
                  disabled={busy}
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
                <label className="field-label" htmlFor="studio-set-shot-mode">
                  {t("studio.modal.defaultShotMode")}
                </label>
                <select
                  id="studio-set-shot-mode"
                  className="input-control"
                  value={shotMode}
                  onChange={(e) => setShotMode(e.target.value as StudioShotMode)}
                  disabled={busy}
                >
                  {StudioShotModeValues.map((sm) => (
                    <option key={sm} value={sm}>
                      {sm}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div className="studio-settings-pair">
              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-narrator-voice">
                  {t("studio.modal.narratorVoiceId")}
                </label>
                <input
                  id="studio-set-narrator-voice"
                  className="input-control"
                  value={narratorVoiceId}
                  onChange={(e) => setNarratorVoiceId(e.target.value)}
                  placeholder={t("studio.modal.narratorVoiceIdPlaceholder")}
                  disabled={busy}
                />
              </div>

              <div className="form-group">
                <label className="field-label" htmlFor="studio-set-narrator-style">
                  {t("studio.modal.narratorVoiceStyle")}
                </label>
                <input
                  id="studio-set-narrator-style"
                  className="input-control"
                  value={narratorVoiceStyle}
                  onChange={(e) => setNarratorVoiceStyle(e.target.value)}
                  placeholder={t("studio.modal.narratorVoiceStylePlaceholder")}
                  disabled={busy}
                />
              </div>
            </div>

            <div className="studio-switch-row studio-settings-switch-box">
              <span className="field-label">{t("studio.modal.strictProjectConfig")}</span>
              <Switch
                checked={strictProjectConfig}
                onCheckedChange={setStrictProjectConfig}
                aria-label={t("studio.modal.strictProjectConfig")}
                disabled={busy}
              />
            </div>

            <div className="studio-switch-row studio-settings-switch-box">
              <span className="field-label">{t("studio.modal.autoApprove")}</span>
              <Switch
                checked={autoApproveBatches}
                onCheckedChange={setAutoApproveBatches}
                aria-label={t("studio.modal.autoApprove")}
                disabled={busy}
              />
            </div>
          </div>
        </Card>

        <Card icon={Cpu} title={t("studio.settings.modelsTitle")}>
          <div className="studio-settings-card-body">
            <div className="studio-settings-model-grid">
              <MediaModelSelect
                purpose="text"
                label={t("studio.settings.defaultTextModel")}
                value={defaultTextModel}
                onChange={setDefaultTextModel}
                disabled={busy}
                hideWarning
              />
              <MediaModelSelect
                purpose="image"
                label={t("studio.settings.defaultImageModel")}
                value={defaultImageModel}
                onChange={setDefaultImageModel}
                disabled={busy}
                hideWarning
              />
              <MediaModelSelect
                purpose="video"
                label={t("studio.settings.defaultVideoModel")}
                value={defaultVideoModel}
                onChange={setDefaultVideoModel}
                disabled={busy}
                hideWarning
              />
              <MediaModelSelect
                purpose="tts"
                label={t("studio.modal.defaultTtsModel")}
                value={defaultTtsModel}
                onChange={setDefaultTtsModel}
                disabled={busy}
                hideWarning
              />
            </div>
            {providerDefaults &&
              (["text", "image", "video", "tts"] as const).some(
                (p) => (resolvePurposeDefault(providerDefaults, p)?.candidates?.length ?? 0) === 0
              ) && (
                <div className="mediagen-provider-warning" role="status">
                  <AlertTriangle size={14} className="mediagen-provider-warning__icon" />
                  <span className="mediagen-provider-warning__text">
                    {t("providers.noCandidates")}
                  </span>
                  <Button
                    variant="secondary"
                    size="xs"
                    onClick={() => navigate("/settings?tab=providers")}
                  >
                    {t("providers.configureProvider")}
                  </Button>
                </div>
              )}
          </div>
        </Card>
      </div>

      <Card icon={Palette} title={t("studio.settings.styleTitle")}>
        <StylePresetPicker
          stylePrompt={stylePrompt}
          onChangeStylePrompt={setStylePrompt}
          disabled={busy}
          textareaId="studio-set-style"
        />
      </Card>

      <Card icon={FolderOpen} title={t("studio.settings.workspaceTitle")}>
        <div className="studio-settings-workspace">
          {project.root_dir ? (
            <code className="studio-settings-path">{project.root_dir}</code>
          ) : (
            <span />
          )}
          <div className="studio-toolbar studio-settings-workspace__actions">
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void syncWorkspace(project.id)}
              disabled={busy}
            >
              <RefreshCw size={13} />
              {t("studio.sidebar.syncWorkspace")}
            </Button>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void openFolder("workspace_root")}
              disabled={!canOpenFolder || busy}
              title={!canOpenFolder ? t("system.desktopOnly") : undefined}
            >
              <FolderOpen size={13} />
              {t("studio.sidebar.openWorkspace")}
            </Button>
            <Button variant="danger" size="sm" onClick={onRequestDelete} disabled={busy}>
              <Trash2 size={13} />
              {t("studio.sidebar.deleteProject")}
            </Button>
          </div>
        </div>
      </Card>
    </form>
  );
};
