import React, { useEffect, useState } from "react";
import {
  ArrowLeft,
  CheckCircle2,
  Clapperboard,
  FileText,
  Film,
  FolderOpen,
  Layers,
  LayoutGrid,
  PanelLeftClose,
  PanelLeftOpen,
  Play,
  Plus,
  RefreshCw,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { ActionMenu } from "../../components/ui/ActionMenu";
import { Button } from "../../components/ui/Button";
import { ErrorText } from "../../components/ui/ErrorText";
import { LoadingSkeleton } from "../../components/ui/LoadingSkeleton";
import { appConfig } from "../../config/appConfig";
import {
  NodeTypes,
  StudioEpisodeStageValues,
  type StudioEpisodeStage,
  type StudioProject,
} from "../../contracts/generated";
import { isDesktop } from "../../lib/bridge";
import { translateServerMessage, useT } from "../../lib/i18n";
import { useAgentScreenContext } from "../agent/screenContext";
import { useAgentDrawerStore } from "../agent/useAgentDrawerStore";
import { useAgentStore } from "../agent/useAgentStore";
import { useMediaLibraryStore } from "../media/useMediaLibraryStore";
import { useSystemStore } from "../system/useSystemStore";
import { ProjectSettingsPanel } from "./ProjectSettingsPanel";
import { ProjectsLobby } from "./ProjectsLobby";
import {
  StudioGridSplitterModal,
  StudioMaskEditorModal,
  StudioPreflightDialog,
  StudioVersionDrawer,
} from "./StudioPhase2Modals";
import { StudioQueueCostDrawer } from "./StudioQueueCostDrawer";
import { formatUSD } from "./studioFormatters";
import {
  AssetsStagePanel,
  CreateProjectDialog,
  DeleteProjectDialog,
  ExportStagePanel,
  ScriptStagePanel,
  StoryboardStagePanel,
  VideoShotsStagePanel,
} from "./StudioStages";
import { useStudioStore } from "./useStudioStore";
import "./StudioView.css";

function stageNodeType(stage: StudioEpisodeStage): string {
  switch (stage) {
    case "script":
      return NodeTypes.SCRIPT_NORMALIZE;
    case "assets":
      return NodeTypes.EXTRACT_ASSETS;
    case "storyboard":
      return NodeTypes.AUTHOR_SHOT_PROMPTS;
    case "video":
      return NodeTypes.VIDEO_GENERATE;
    case "export":
      return NodeTypes.VIDEO_CONCAT_BASIC;
  }
}

function stageIcon(stage: StudioEpisodeStage) {
  switch (stage) {
    case "script":
      return FileText;
    case "assets":
      return Layers;
    case "storyboard":
      return LayoutGrid;
    case "video":
      return Film;
    case "export":
      return SlidersHorizontal;
  }
}

export const StudioView: React.FC = () => {
  const t = useT();
  const projects = useStudioStore((s) => s.projects);
  const projectDetail = useStudioStore((s) => s.projectDetail);
  const episodeDetail = useStudioStore((s) => s.episodeDetail);
  const activeProjectId = useStudioStore((s) => s.activeProjectId);
  const activeEpisodeId = useStudioStore((s) => s.activeEpisodeId);
  const activeStage = useStudioStore((s) => s.activeStage);
  const projectSettingsTab = useStudioStore((s) => s.projectSettingsTab);
  const selectedAssetIds = useStudioStore((s) => s.selectedAssetIds);
  const loadingProjects = useStudioStore((s) => s.loadingProjects);
  const loadingEpisode = useStudioStore((s) => s.loadingEpisode);
  const refreshingEpisode = useStudioStore((s) => s.refreshingEpisode);
  const saving = useStudioStore((s) => s.saving);
  const runningStage = useStudioStore((s) => s.runningStage);
  const actionProgress = useStudioStore((s) => s.actionProgress);
  const batchProgress = useStudioStore((s) => s.batchProgress);
  const error = useStudioStore((s) => s.error);
  const lastSummary = useStudioStore((s) => s.lastSummary);
  const showQueue = useStudioStore((s) => s.queueDrawerOpen);
  const showVersions = useStudioStore((s) => !!s.versionDrawerTarget);
  const enqueueNotice = useStudioStore((s) => s.enqueueNotice);
  const setActiveStage = useStudioStore((s) => s.setActiveStage);
  const setProjectSettingsTab = useStudioStore((s) => s.setProjectSettingsTab);
  const jobs = useStudioStore((s) => s.jobs);
  const costSummary = useStudioStore((s) => s.costSummary);
  const openQueueDrawer = useStudioStore((s) => s.openQueueDrawer);
  const fetchProjects = useStudioStore((s) => s.fetchProjects);
  const selectProject = useStudioStore((s) => s.selectProject);
  const closeProject = useStudioStore((s) => s.closeProject);
  const selectEpisode = useStudioStore((s) => s.selectEpisode);
  const createEpisode = useStudioStore((s) => s.createEpisode);
  const syncWorkspace = useStudioStore((s) => s.syncWorkspace);
  const clearError = useStudioStore((s) => s.clearError);
  const clearEnqueueNotice = useStudioStore((s) => s.clearEnqueueNotice);

  const approvals = useAgentStore((s) => s.approvals);
  const resolveApproval = useAgentStore((s) => s.resolveApproval);
  const studioApprovals = (approvals ?? []).filter((a) => a.tool.startsWith("studio_"));
  const activeJobsCount = (jobs ?? []).filter(
    (j) => j.status === "queued" || j.status === "submitted" || j.status === "polling"
  ).length;

  const openFolder = useSystemStore((s) => s.openFolder);
  const sysMode = useSystemStore((s) => s.info?.mode);
  const canOpenFolder = isDesktop() && sysMode !== "server" && sysMode !== "client";

  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [showCreateDialog, setShowCreateDialog] = useState(false);
  const [createPresetRatio, setCreatePresetRatio] = useState<string | undefined>(undefined);
  const [deleteTarget, setDeleteTarget] = useState<StudioProject | null>(null);

  useEffect(() => {
    void fetchProjects();
  }, [fetchProjects]);

  useEffect(() => {
    const collapseIfNarrow = () => {
      if (typeof window !== "undefined" && window.innerWidth <= 1360) {
        setSidebarCollapsed(true);
      }
    };
    const unsubAgent = useAgentDrawerStore.subscribe((state, prev) => {
      if (state.panelOpen && !prev.panelOpen) collapseIfNarrow();
    });
    const unsubMedia = useMediaLibraryStore.subscribe((state, prev) => {
      if (state.drawerOpen && !prev.drawerOpen) collapseIfNarrow();
    });
    return () => {
      unsubAgent();
      unsubMedia();
    };
  }, []);

  const activeProj = episodeDetail?.project ?? projectDetail?.project ?? null;
  const activeEp = episodeDetail?.episode ?? null;
  const textModel = activeProj?.default_text_model ?? "";
  const imageModel = activeProj?.default_image_model ?? "";
  const videoModel = activeProj?.default_video_model ?? "";
  const ttsModel = activeProj?.default_tts_model ?? "";

  const selectedFiles: string[] = [];
  const pushUniqueFile = (p?: string) => {
    const trimmed = p?.trim();
    if (trimmed && !selectedFiles.includes(trimmed)) {
      selectedFiles.push(trimmed);
    }
  };
  const contextAssetIds: string[] = [];
  const pushUniqueAsset = (id?: string) => {
    const trimmed = id?.trim();
    if (trimmed && !contextAssetIds.includes(trimmed)) {
      contextAssetIds.push(trimmed);
    }
  };

  if (episodeDetail) {
    if (episodeDetail.final_video_path) {
      pushUniqueFile(episodeDetail.final_video_path);
      pushUniqueAsset(episodeDetail.final_video_asset_id);
    }
    for (const a of episodeDetail.assets) {
      if (selectedAssetIds.includes(a.id)) {
        pushUniqueFile(a.primary_path);
        pushUniqueAsset(a.primary_asset_id);
      }
    }
    if (selectedFiles.length === 0 && activeEp?.script_json_path) {
      pushUniqueFile(activeEp.script_json_path);
    }
  }

  const effectiveLastResult = runningStage ? `running: ${runningStage}` : lastSummary;

  useAgentScreenContext({
    feature: projectSettingsTab ? "" : stageNodeType(activeStage),
    selected_files: selectedFiles,
    selected_asset_ids: contextAssetIds,
    settings: {
      ...(activeProj
        ? {
            project_id: activeProj.id,
            project_title: activeProj.title,
            genre: activeProj.genre,
            production_mode: activeProj.production_mode,
            aspect_ratio: activeProj.aspect_ratio,
            script_language: activeProj.script_language || "vi",
            default_image_resolution: activeProj.default_image_resolution || "1K",
            default_video_resolution: activeProj.default_video_resolution || "720p",
            default_video_quality: activeProj.default_video_quality || "std",
            default_shot_mode: activeProj.default_shot_mode || "single",
            audio_strategy: activeProj.audio_strategy || "hybrid",
            strict_project_config: String(activeProj.strict_project_config ?? true),
            auto_approve_batches: String(activeProj.auto_approve_batches),
            ...(activeProj.default_text_model
              ? { default_text_model: activeProj.default_text_model }
              : {}),
            ...(activeProj.default_image_model
              ? { default_image_model: activeProj.default_image_model }
              : {}),
            ...(activeProj.default_video_model
              ? { default_video_model: activeProj.default_video_model }
              : {}),
            ...(activeProj.default_tts_model
              ? { default_tts_model: activeProj.default_tts_model }
              : {}),
          }
        : {}),
      ...(activeEp ? { episode_id: activeEp.id, episode_code: activeEp.code } : {}),
      ...(episodeDetail
        ? {
            asset_count: String(episodeDetail.assets.length),
            shot_count: String(episodeDetail.shots.length),
            raw_script_chars: String((episodeDetail.raw_script ?? "").trim().length),
          }
        : {}),
      stage: activeStage,
      ...(selectedAssetIds.length > 0 ? { selected_asset_ids: selectedAssetIds.join(",") } : {}),
    },
    last_result: effectiveLastResult,
  });

  const progressPct =
    batchProgress?.percent ??
    actionProgress?.percent ??
    (runningStage ? appConfig.studio.ui.initialStageProgressPct : 0);

  const translatedActionMsg = actionProgress
    ? (translateServerMessage(t, actionProgress.msg_key, actionProgress.msg_params) ??
      actionProgress.message)
    : "";

  const progressLabel = batchProgress
    ? (translateServerMessage(t, batchProgress.msg_key, batchProgress.msg_params) ??
      t("studio.common.batchProgress", {
        stage: batchProgress.stage,
        current: batchProgress.current,
        total: batchProgress.total,
        message: batchProgress.message,
      }))
    : translatedActionMsg || t("studio.common.running");

  if (!activeProjectId) {
    return (
      <div className="studio-lobby-shell">
        <ProjectsLobby
          onCreateProject={(presetAspectRatio) => {
            setCreatePresetRatio(presetAspectRatio);
            setShowCreateDialog(true);
          }}
          onRequestDeleteProject={(proj) => setDeleteTarget(proj)}
        />
        {showCreateDialog && (
          <CreateProjectDialog
            initialAspectRatio={createPresetRatio}
            onClose={() => {
              setShowCreateDialog(false);
              setCreatePresetRatio(undefined);
            }}
          />
        )}
        {deleteTarget && (
          <DeleteProjectDialog project={deleteTarget} onClose={() => setDeleteTarget(null)} />
        )}
      </div>
    );
  }

  return (
    <div className={`studio-layout${sidebarCollapsed ? " studio-layout--collapsed" : ""}`}>
      <aside className={`studio-sidebar${sidebarCollapsed ? " studio-sidebar--collapsed" : ""}`}>
        {sidebarCollapsed ? (
          <>
            <Button
              variant="ghost"
              size="sm"
              iconOnly
              onClick={() => closeProject()}
              title={t("studio.sidebar.backToProjects")}
              aria-label={t("studio.sidebar.backToProjects")}
            >
              <ArrowLeft size={14} />
            </Button>

            <Button
              variant="primary"
              size="sm"
              iconOnly
              onClick={() => setShowCreateDialog(true)}
              title={t("studio.sidebar.newProject")}
              aria-label={t("studio.sidebar.newProject")}
            >
              <Plus size={14} />
            </Button>

            {activeProj && projectDetail && (
              <nav className="studio-rail-stages" aria-label={t("studio.sidebar.stages")}>
                {StudioEpisodeStageValues.map((stage) => {
                  const Icon = stageIcon(stage);
                  return (
                    <button
                      key={stage}
                      type="button"
                      className={`studio-rail-btn${activeStage === stage && !projectSettingsTab ? " studio-rail-btn--active" : ""}`}
                      onClick={() => setActiveStage(stage)}
                      title={t(`studio.stage.${stage}`)}
                      aria-label={t(`studio.stage.${stage}`)}
                    >
                      <Icon size={16} />
                    </button>
                  );
                })}
                <button
                  type="button"
                  className={`studio-rail-btn${projectSettingsTab ? " studio-rail-btn--active" : ""}`}
                  onClick={() => setProjectSettingsTab(true)}
                  title={t("studio.sidebar.settings")}
                  aria-label={t("studio.sidebar.settings")}
                >
                  <Settings2 size={16} />
                </button>
              </nav>
            )}

            <div className="studio-sidebar-spacer" />

            <div className="studio-sidebar-footer">
              <Button
                variant="ghost"
                size="sm"
                iconOnly
                onClick={() => setSidebarCollapsed(false)}
                title={t("studio.sidebar.expand")}
                aria-label={t("studio.sidebar.expand")}
              >
                <PanelLeftOpen size={15} />
              </Button>
            </div>
          </>
        ) : (
          <>
            <div className="studio-sidebar-section">
              <Button
                variant="ghost"
                size="sm"
                className="studio-back-btn"
                onClick={() => closeProject()}
              >
                <ArrowLeft size={14} />
                <span>{t("studio.sidebar.backToProjects")}</span>
              </Button>
              <div className="studio-sidebar-header">
                <span className="studio-sidebar-title">{t("studio.sidebar.projects")}</span>
              </div>
              <div className="input-action-row">
                <select
                  className="input-control"
                  value={activeProjectId ?? ""}
                  onChange={(e) => e.target.value && void selectProject(e.target.value)}
                  disabled={loadingProjects || projects.length === 0}
                  aria-label={t("studio.sidebar.projects")}
                >
                  {projects.length === 0 ? (
                    <option value="">{t("studio.sidebar.noProjects")}</option>
                  ) : (
                    projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.title} ({p.aspect_ratio})
                      </option>
                    ))
                  )}
                </select>
                <Button
                  variant="primary"
                  size="sm"
                  iconOnly
                  onClick={() => setShowCreateDialog(true)}
                  title={t("studio.sidebar.newProject")}
                  aria-label={t("studio.sidebar.newProject")}
                >
                  <Plus size={14} />
                </Button>
              </div>
            </div>

            {activeProj && projectDetail && (
              <>
                <div className="studio-sidebar-section">
                  <div className="studio-sidebar-header">
                    <span className="studio-sidebar-title">{t("studio.sidebar.episodes")}</span>
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() =>
                        void createEpisode(
                          activeProj.id,
                          t("studio.sidebar.episodeDefaultTitle", {
                            num: projectDetail.episodes.length + 1,
                          })
                        )
                      }
                      disabled={saving}
                      title={t("studio.sidebar.newEpisode")}
                      aria-label={t("studio.sidebar.newEpisode")}
                    >
                      <Plus size={12} />
                    </Button>
                  </div>
                  <select
                    className="input-control"
                    value={activeEpisodeId ?? ""}
                    onChange={(e) => e.target.value && void selectEpisode(e.target.value)}
                    disabled={loadingEpisode}
                    aria-label={t("studio.sidebar.episodes")}
                  >
                    {(projectDetail.episodes ?? []).map((ep) => (
                      <option key={ep.id} value={ep.id}>
                        {ep.code} — {ep.title}
                      </option>
                    ))}
                  </select>
                </div>

                <div className="studio-sidebar-section">
                  <span className="studio-sidebar-title">{t("studio.sidebar.stages")}</span>
                  <nav className="studio-stepper" aria-label={t("studio.sidebar.stages")}>
                    {StudioEpisodeStageValues.map((stage) => {
                      const Icon = stageIcon(stage);
                      return (
                        <button
                          key={stage}
                          type="button"
                          className={`studio-step-btn ${
                            activeStage === stage && !projectSettingsTab
                              ? "studio-step-btn--active"
                              : ""
                          }`}
                          onClick={() => setActiveStage(stage)}
                        >
                          <span className="studio-step-btn__label">
                            <Icon size={14} />
                            <span>{t(`studio.stage.${stage}`)}</span>
                          </span>
                          {activeEp?.stage === stage && <CheckCircle2 size={13} />}
                        </button>
                      );
                    })}
                  </nav>
                </div>

                <div className="studio-sidebar-section studio-sidebar-section--separated">
                  <button
                    type="button"
                    className={`studio-step-btn ${projectSettingsTab ? "studio-step-btn--active" : ""}`}
                    onClick={() => setProjectSettingsTab(true)}
                  >
                    <span className="studio-step-btn__label">
                      <Settings2 size={14} />
                      <span>{t("studio.sidebar.settings")}</span>
                    </span>
                  </button>
                </div>
              </>
            )}

            <div className="studio-sidebar-spacer" />

            <div className="studio-sidebar-footer">
              <Button
                variant="ghost"
                size="sm"
                iconOnly
                onClick={() => setSidebarCollapsed(true)}
                title={t("studio.sidebar.collapse")}
                aria-label={t("studio.sidebar.collapse")}
              >
                <PanelLeftClose size={15} />
              </Button>
            </div>
          </>
        )}
      </aside>

      <section className="studio-main">
        <header className="studio-header">
          <div className="studio-header-row">
            <div className="studio-header-title-group">
              <Clapperboard size={17} className="studio-header-icon" />
              <div className="studio-header-text">
                <h1 className="studio-project-title">
                  {activeProj ? activeProj.title : t("studio.title")}
                </h1>
                <span className="studio-header-meta">
                  {activeProj
                    ? [
                        activeEp ? `${activeEp.code} — ${activeEp.title}` : null,
                        t(`studio.modal.genre.${activeProj.genre}`),
                        t(`studio.modal.mode.${activeProj.production_mode}`),
                        activeProj.aspect_ratio,
                      ]
                        .filter(Boolean)
                        .join(" · ")
                    : t("studio.subtitle")}
                </span>
              </div>
            </div>

            <div className="studio-header-actions">
              {activeProj && (
                <>
                  <Button
                    variant={studioApprovals.length > 0 ? "primary" : "secondary"}
                    size="sm"
                    onClick={() => openQueueDrawer(true)}
                  >
                    {studioApprovals.length > 0 ? <ShieldAlert size={13} /> : <Play size={13} />}
                    {t("studio.queue.button")}
                    {activeJobsCount > 0 ? ` (${activeJobsCount})` : ""}
                  </Button>
                  <span
                    className={`studio-cost-pill ${
                      activeProj.auto_approve_batches ? "studio-badge--ok" : "studio-badge--warn"
                    }`}
                    title={t("studio.cost.title")}
                  >
                    {activeProj.auto_approve_batches ? (
                      <ShieldCheck size={12} />
                    ) : (
                      <ShieldAlert size={12} />
                    )}
                    {formatUSD(
                      costSummary?.actual_total_usd ?? 0,
                      appConfig.studio.ui.summaryUsdDigits,
                      costSummary?.currency
                    )}
                  </span>
                  <ActionMenu label={t("studio.common.moreActions")}>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void syncWorkspace(activeProj.id)}
                      disabled={saving || runningStage !== null}
                    >
                      <RefreshCw size={13} />
                      {t("studio.sidebar.syncWorkspace")}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void openFolder("workspace_root")}
                      disabled={!canOpenFolder}
                      title={!canOpenFolder ? t("system.desktopOnly") : undefined}
                    >
                      <FolderOpen size={13} />
                      {t("studio.sidebar.openWorkspace")}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="text-danger"
                      onClick={() => setDeleteTarget(activeProj)}
                      disabled={saving || runningStage !== null}
                    >
                      <Trash2 size={13} />
                      {t("studio.sidebar.deleteProject")}
                    </Button>
                  </ActionMenu>
                </>
              )}
              <Button
                variant="ghost"
                size="sm"
                iconOnly
                onClick={() =>
                  activeEpisodeId ? void selectEpisode(activeEpisodeId) : void fetchProjects()
                }
                disabled={loadingEpisode || refreshingEpisode || loadingProjects}
                title={t("studio.common.refresh")}
                aria-label={t("studio.common.refresh")}
              >
                <RefreshCw
                  size={13}
                  className={
                    loadingEpisode || refreshingEpisode || loadingProjects ? "animate-spin" : ""
                  }
                />
              </Button>
            </div>
          </div>
        </header>

        {error && <ErrorText error={error} onDismiss={clearError} />}

        {enqueueNotice && (
          <div className="studio-notice studio-item-head" role="status">
            <span>{enqueueNotice}</span>
            <div className="studio-toolbar">
              <Button
                size="xs"
                variant="secondary"
                onClick={() => {
                  clearEnqueueNotice();
                  openQueueDrawer(true);
                }}
              >
                {t("studio.queue.viewQueue")}
              </Button>
              <Button size="xs" variant="ghost" onClick={clearEnqueueNotice}>
                {t("dialog.close")}
              </Button>
            </div>
          </div>
        )}

        {studioApprovals.length > 0 && (
          <div className="studio-approval-bar studio-approval-bar--inline">
            <div>
              <strong>{t("studio.approval.pendingTitle")}</strong>
              <div className="studio-field-hint">{studioApprovals[0].summary}</div>
            </div>
            <div className="studio-phase2-meta-grid">
              <Button
                size="sm"
                variant="primary"
                onClick={() => void resolveApproval(studioApprovals[0].id, true)}
              >
                <ShieldCheck size={13} />
                {t("studio.approval.approve")}
              </Button>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => void resolveApproval(studioApprovals[0].id, false)}
              >
                {t("studio.approval.reject")}
              </Button>
            </div>
          </div>
        )}

        {(runningStage !== null || batchProgress !== null) && (
          <div className="studio-progress-banner">
            <div className="studio-item-head">
              <span>{progressLabel}</span>
              <span>{Math.round(progressPct)}%</span>
            </div>
            <div className="studio-progress-track">
              <div
                className="studio-progress-fill"
                style={{
                  width: `${Math.max(appConfig.studio.ui.minProgressFillPct, Math.min(100, progressPct))}%`,
                }}
              />
            </div>
          </div>
        )}

        <div className="studio-stage-scroll">
          {loadingProjects && !projectDetail ? (
            <LoadingSkeleton />
          ) : projectSettingsTab && activeProj ? (
            <ProjectSettingsPanel
              key={activeProj.id}
              project={activeProj}
              busy={saving || runningStage !== null}
              canOpenFolder={canOpenFolder}
              onRequestDelete={() => setDeleteTarget(activeProj)}
            />
          ) : loadingEpisode && !episodeDetail ? (
            <LoadingSkeleton />
          ) : !episodeDetail ? (
            <div className="studio-empty-state">
              <Clapperboard size={36} />
              <h2>{t("studio.empty.title")}</h2>
              <p>{t("studio.empty.desc")}</p>
              <Button variant="primary" onClick={() => setShowCreateDialog(true)}>
                <Plus size={15} />
                {t("studio.sidebar.newProject")}
              </Button>
            </div>
          ) : activeStage === "script" ? (
            <ScriptStagePanel
              key={episodeDetail.episode.id}
              detail={episodeDetail}
              modelOverride={textModel}
            />
          ) : activeStage === "assets" ? (
            <AssetsStagePanel
              detail={episodeDetail}
              textModel={textModel}
              imageModel={imageModel}
            />
          ) : activeStage === "storyboard" ? (
            <StoryboardStagePanel
              detail={episodeDetail}
              textModel={textModel}
              imageModel={imageModel}
            />
          ) : activeStage === "video" ? (
            <VideoShotsStagePanel
              detail={episodeDetail}
              videoModel={videoModel}
              ttsModel={ttsModel}
            />
          ) : (
            <ExportStagePanel key={episodeDetail.episode.id} detail={episodeDetail} />
          )}
        </div>
      </section>

      {showCreateDialog && <CreateProjectDialog onClose={() => setShowCreateDialog(false)} />}
      {deleteTarget && (
        <DeleteProjectDialog project={deleteTarget} onClose={() => setDeleteTarget(null)} />
      )}
      {showQueue && <StudioQueueCostDrawer />}
      {showVersions && <StudioVersionDrawer />}
      <StudioGridSplitterModal />
      <StudioMaskEditorModal />
      <StudioPreflightDialog />
    </div>
  );
};

export default StudioView;
