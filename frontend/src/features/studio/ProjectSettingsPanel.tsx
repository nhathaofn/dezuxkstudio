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
  StudioGenreValues,
  StudioProductionModeValues,
  type StudioGenre,
  type StudioProductionMode,
  type StudioProject,
} from "../../contracts/generated";
import { isMessageKey, useT } from "../../lib/i18n";
import { MediaModelSelect } from "../mediagen/MediaModelSelect";
import { resolvePurposeDefault } from "../mediagen/types";
import { useProvidersStore } from "../providers/useProvidersStore";
import { useSystemStore } from "../system/useSystemStore";
import { findParam, useNodeSpec } from "../workflow/useNodeSpecs";
import { StylePresetPicker } from "./StylePresetPicker";
import { useStudioStore } from "./useStudioStore";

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
