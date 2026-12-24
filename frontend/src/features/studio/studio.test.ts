import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { navRoutes } from "../../app/navigation";
import {
  Actions,
  NodeTypes,
  type ProbeMediaOutput,
  type StudioEpisodeDetailResult,
  type StudioProject,
} from "../../contracts/generated";
import { ActionError, rtClient } from "../../lib/rtClient";
import { usePreferencesStore } from "../preferences/usePreferencesStore";
import { useNodeSpecsStore } from "../workflow/useNodeSpecs";
import { StudioView } from "./StudioView";
import {
  AssetsStagePanel,
  CreateProjectDialog,
  ScriptStagePanel,
  StoryboardStagePanel,
  VideoShotsStagePanel,
} from "./StudioStages";
import { findStylePresetByPrompt, STUDIO_STYLE_PRESETS } from "./studioStyles";
import { StylePresetPicker } from "./StylePresetPicker";
import { targetVersionKey, useStudioStore } from "./useStudioStore";

vi.mock("react-router-dom", async (importOriginal) => {
  const mod = await importOriginal<typeof import("react-router-dom")>();
  return {
    ...mod,
    useNavigate: () => vi.fn(),
  };
});

const sampleProject: StudioProject = {
  id: "proj-1",
  slug: "neon-courier",
  title: "Neon Courier",
  genre: "drama",
  production_mode: "storyboard_i2v",
  aspect_ratio: "16:9",
  style_prompt: "Neo-noir anime",
  root_dir: "C:/workspace/projects/neon-courier",
  auto_approve_batches: false,
  strict_project_config: true,
  default_text_model: "",
  default_image_model: "",
  default_video_model: "",
  default_tts_model: "",
  created_at: 1,
  updated_at: 2,
};

const sampleEpisodeDetail: StudioEpisodeDetailResult = {
  project: sampleProject,
  episode: {
    id: "ep-1",
    project_id: "proj-1",
    code: "ep01",
    title: "Episode 1",
    stage: "script",
    raw_script_path: "C:/workspace/projects/neon-courier/episodes/ep01/script/raw_screenplay.txt",
    script_json_path: "",
    assets_json_path: "",
    shots_json_path: "",
    created_at: 1,
    updated_at: 2,
  },
  assets: [
    {
      id: "asset-1",
      project_id: "proj-1",
      kind: "character",
      name: "Minh",
      code_tag: "@Minh",
      description: "Courier in dark coat",
      prompt: "3-view turnaround of Minh",
      primary_asset_id: "",
      primary_path: "",
      updated_at: 2,
    },
  ],
  shots: [
    {
      id: "shot-1",
      episode_id: "ep-1",
      seq: 1,
      scene_code: "S01",
      title: "Rainy Arrival",
      shot_mode: "single",
      duration_sec: 5,
      image_prompt: "Wide shot of @Minh in rain",
      video_prompt: "Slow push in",
      narration_text: "Midnight rain fell over District 4.",
      dialogues: [],
      ref_asset_tags: ["@Minh"],
      keyframe_asset_id: "",
      keyframe_path: "",
      video_asset_id: "",
      video_path: "C:/workspace/projects/neon-courier/episodes/ep01/media/videos/shot1.mp4",
      audio_asset_id: "",
      audio_path: "",
      status: "video_ready",
      error_text: "",
      updated_at: 2,
    },
  ],
  raw_script: "Minh bước vào quán cà phê giữa đêm mưa.",
};

describe("/studio feature MVP", () => {
  beforeEach(() => {
    vi.spyOn(React, "useSyncExternalStore").mockImplementation((_subscribe, getSnapshot) =>
      getSnapshot()
    );
    useStudioStore.setState({
      projects: [],
      projectsDir: "",
      projectDetail: null,
      episodeDetail: null,
      activeProjectId: null,
      activeEpisodeId: null,
      activeStage: "script",
      selectedAssetIds: [],
      loadingProjects: false,
      loadingEpisode: false,
      saving: false,
      runningStage: null,
      actionProgress: null,
      batchProgress: null,
      probeMap: {},
      error: null,
      lastSummary: "",
    });

    useNodeSpecsStore.setState({
      specs: [
        {
          type: NodeTypes.SCRIPT_NORMALIZE,
          provider: "tool",
          label: "Screenplay Normalizer",
          description: "Normalize screenplay",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "aspect_ratio",
              label: "Aspect Ratio",
              kind: "select",
              default: "16:9",
              options: ["16:9", "9:16"],
            },
          ],
        },
        {
          type: NodeTypes.AUTHOR_SHOT_PROMPTS,
          provider: "tool",
          label: "Shot Prompt Author",
          description: "Author shot prompts",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "shot_mode_default",
              label: "Shot Mode",
              kind: "select",
              default: "single",
              options: ["single", "r2v"],
            },
          ],
        },
        {
          type: NodeTypes.VIDEO_GENERATE,
          provider: "tool",
          label: "Video Generator",
          description: "Generate video",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "resolution",
              label: "Resolution",
              kind: "select",
              default: "720p",
              options: ["720p", "1080p"],
            },
          ],
        },
        {
          type: NodeTypes.VIDEO_CONCAT_BASIC,
          provider: "tool",
          label: "Basic Video Assembler",
          description: "Concat video",
          inputs: [],
          outputs: [],
          params: [
            { name: "resolution", label: "Resolution", kind: "text", default: "1920x1080" },
            { name: "fps", label: "FPS", kind: "integer", default: "24" },
          ],
        },
      ],
      loading: false,
      error: null,
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("registers /studio in navRoutes while preserving existing feature routes", () => {
    const paths = navRoutes.map((r) => r.path);
    expect(paths).toContain("/");
    expect(paths).toContain("/studio");
    expect(paths).toContain("/watermark");
    expect(paths).toContain("/image");
    expect(paths).toContain("/video");
    expect(paths).toContain("/tts");
  });

  it("creates projects, saves scripts, runs stages, and probes clips via studio store", async () => {
    const spy = vi.spyOn(rtClient, "request").mockImplementation((async (
      action: string,
      payload: unknown
    ) => {
      if (action === Actions.STUDIO_PROJECT_CREATE) {
        return {
          project: sampleProject,
          episodes: [sampleEpisodeDetail.episode],
          assets: sampleEpisodeDetail.assets,
          active_episode: sampleEpisodeDetail,
        };
      }
      if (action === Actions.STUDIO_EPISODE_SAVE_SCRIPT) {
        return {
          ...sampleEpisodeDetail,
          raw_script: (payload as { raw_script?: string }).raw_script ?? "",
        };
      }
      if (action === Actions.STUDIO_EPISODE_RUN_STAGE) {
        return {
          episode: sampleEpisodeDetail,
          completed_count: 1,
          failed_count: 0,
          summary: "Normalized 1 scene / 1 beat",
        };
      }
      if (action === Actions.WORKFLOW_RUN_NODE) {
        const probe: ProbeMediaOutput = {
          probe_json: "{}",
          duration_sec: 5.0,
          width: 1280,
          height: 720,
          fps: 24,
          has_audio: true,
          silent_ratio: 0.1,
          video_codec: "h264",
          audio_codec: "aac",
          format_name: "mp4",
        };
        return { output: probe };
      }
      return {};
    }) as typeof rtClient.request);

    const store = useStudioStore.getState();
    const ok = await store.createProject({ title: "Neon Courier" });
    expect(ok).toBe(true);
    expect(useStudioStore.getState().activeProjectId).toBe("proj-1");
    expect(useStudioStore.getState().activeEpisodeId).toBe("ep-1");

    await useStudioStore.getState().saveScript("Updated screenplay text");
    expect(useStudioStore.getState().episodeDetail?.raw_script).toBe("Updated screenplay text");

    await useStudioStore.getState().runStage("script_normalize");
    expect(useStudioStore.getState().lastSummary).toContain("Normalized");

    const probed = await useStudioStore.getState().probeShot(sampleEpisodeDetail.shots[0]);
    expect(probed?.duration_sec).toBe(5.0);
    expect(useStudioStore.getState().probeMap["shot-1"]?.fps).toBe(24);
    expect(spy).toHaveBeenCalled();
  });

  it("renders ArcReel 5-stage StudioView without errors", () => {
    useStudioStore.setState({
      projects: [sampleProject],
      projectDetail: {
        project: sampleProject,
        episodes: [sampleEpisodeDetail.episode],
        assets: sampleEpisodeDetail.assets,
        active_episode: sampleEpisodeDetail,
      },
      episodeDetail: sampleEpisodeDetail,
      activeProjectId: "proj-1",
      activeEpisodeId: "ep-1",
      activeStage: "script",
    });

    for (const stage of ["script", "assets", "storyboard", "video", "export"] as const) {
      useStudioStore.setState({ activeStage: stage });
      const html = renderToStaticMarkup(React.createElement(StudioView));
      expect(html).toContain("Neon Courier");
      expect(html).toContain("ep01");
    }

    usePreferencesStore.setState({ prefs: { theme: "light", language: "vi" } });
    useStudioStore.setState({
      activeStage: "script",
      runningStage: "script_normalize",
      actionProgress: {
        percent: 25,
        message: "English fallback",
        msg_key: "studio.progress.script_normalize",
        msg_params: {},
      },
    });
    const viHtml = renderToStaticMarkup(React.createElement(StudioView));
    expect(viHtml).toContain("Đang phân tích và chuẩn hóa kịch bản…");
  });

  it("reads export/stage options from workflow specs, normalizes omitted slices, translates batchProgress, and resyncs on reconnect", async () => {
    usePreferencesStore.setState({ prefs: { theme: "light", language: "vi" } });

    // Empty workflow specs: ExportStagePanel must not invent hardcoded resolution or fps options
    useNodeSpecsStore.setState({ specs: [] });
    useStudioStore.setState({
      projects: [sampleProject],
      projectDetail: {
        project: sampleProject,
        episodes: [sampleEpisodeDetail.episode],
        assets: sampleEpisodeDetail.assets,
        active_episode: sampleEpisodeDetail,
      },
      episodeDetail: sampleEpisodeDetail,
      activeProjectId: "proj-1",
      activeEpisodeId: "ep-1",
      activeStage: "export",
      runningStage: "generate_assets",
      batchProgress: {
        project_id: "proj-1",
        episode_id: "ep-1",
        stage: "generate_assets",
        status: "running",
        current: 2,
        total: 5,
        percent: 40,
        message: "raw English batch message",
        msg_key: "studio.batch.generate_assets.running",
        msg_params: { current: "2", total: "5" },
      },
    });
    const studioHtml = renderToStaticMarkup(React.createElement(StudioView));
    expect(studioHtml).toContain("40%");
    expect(studioHtml).toContain("Đang tạo ảnh tham chiếu tài sản (2/5)…");
    expect(studioHtml).not.toContain("raw English batch message");
    expect(studioHtml).toContain("Đồng bộ Ổ đĩa");
    expect(studioHtml).not.toContain("Model TTS");

    useStudioStore.setState({ projectSettingsTab: true });
    const settingsHtml = renderToStaticMarkup(React.createElement(StudioView));
    expect(settingsHtml).toContain("Cài đặt dự án");
    expect(settingsHtml).toContain("Model TTS");
    expect(settingsHtml).toContain("Model Kịch bản");
    expect(settingsHtml).toContain("Người đóng (18)");
    expect(settingsHtml).toContain("Tùy chỉnh");
    useStudioStore.setState({ projectSettingsTab: false });

    useStudioStore.setState({ activeStage: "export" });
    const exportStageHtml = renderToStaticMarkup(React.createElement(StudioView));
    expect(exportStageHtml).toContain("5. Xuất phim");
    expect(exportStageHtml).toContain("Mở trong Video Editor");
    useStudioStore.setState({ activeStage: "script" });

    // Boundary normalization + WS disconnect cleanup + reconnect resync
    useStudioStore.setState({
      saving: true,
      runningStage: "generate_videos",
      actionProgress: { percent: 50, message: "working" },
      batchProgress: {
        project_id: "proj-1",
        episode_id: "ep-1",
        stage: "generate_videos",
        status: "running",
        current: 1,
        total: 2,
        percent: 50,
        message: "working",
      },
    });
    useStudioStore.getState().clearTransientState();
    const afterClear = useStudioStore.getState();
    expect(afterClear.saving).toBe(false);
    expect(afterClear.runningStage).toBeNull();
    expect(afterClear.actionProgress).toBeNull();
    expect(afterClear.batchProgress).toBeNull();

    const resyncCalls: string[] = [];
    vi.spyOn(rtClient, "request").mockImplementation((async (action: string) => {
      resyncCalls.push(action);
      if (action === Actions.STUDIO_PROJECT_LIST) {
        return { projects: [sampleProject], projects_dir: "C:/workspace/projects" };
      }
      if (action === Actions.STUDIO_EPISODE_GET) {
        return {
          ...sampleEpisodeDetail,
          assets: undefined,
          shots: [
            {
              ...sampleEpisodeDetail.shots[0],
              dialogues: undefined,
              ref_asset_tags: undefined,
            },
          ],
          normalized_script: {
            title: "Ep 1",
            genre: "drama",
            aspect_ratio: "16:9",
            logline: "Logline",
            characters: undefined,
            scenes: [
              {
                code: "S01",
                title: "Open",
                beats: [
                  {
                    code: "B01",
                    description: "Walk",
                    duration_sec: 5,
                    asset_tags: undefined,
                    dialogues: undefined,
                    narrations: undefined,
                  },
                ],
              },
            ],
          },
        };
      }
      return {};
    }) as typeof rtClient.request);

    await useStudioStore.getState().resyncAfterReconnect();
    expect(resyncCalls).toContain(Actions.STUDIO_PROJECT_LIST);
    expect(resyncCalls).toContain(Actions.STUDIO_EPISODE_GET);
    const synced = useStudioStore.getState().episodeDetail!;
    expect(synced.assets).toEqual([]);
    expect(synced.shots[0].dialogues).toEqual([]);
    expect(synced.shots[0].ref_asset_tags).toEqual([]);
    expect(synced.normalized_script?.characters).toEqual([]);
    expect(synced.normalized_script?.scenes[0].beats[0].dialogues).toEqual([]);
  });

  it("reads CreateProjectDialog and VideoShotsStagePanel defaults strictly from workflow:specs", () => {
    usePreferencesStore.setState({ prefs: { theme: "light", language: "en" } });
    useNodeSpecsStore.setState({ specs: [] });

    const emptyDialogHtml = renderToStaticMarkup(
      React.createElement(CreateProjectDialog, { onClose: () => {} })
    );
    expect(emptyDialogHtml).not.toContain('value="drama"');
    expect(emptyDialogHtml).not.toContain('value="storyboard_i2v"');

    const emptyVideoHtml = renderToStaticMarkup(
      React.createElement(VideoShotsStagePanel, {
        detail: sampleEpisodeDetail,
        videoModel: "",
        ttsModel: "",
      })
    );
    expect(emptyVideoHtml).not.toContain("720p");

    useNodeSpecsStore.setState({
      specs: [
        {
          type: NodeTypes.SCRIPT_NORMALIZE,
          provider: "studio",
          label: "Script",
          description: "Normalize",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "genre",
              label: "Genre",
              kind: "select",
              options: ["narration", "drama"],
              default: "narration",
            },
            {
              name: "aspect_ratio",
              label: "Aspect Ratio",
              kind: "select",
              options: ["9:16", "16:9"],
              default: "9:16",
            },
          ],
        },
        {
          type: NodeTypes.AUTHOR_SHOT_PROMPTS,
          provider: "studio",
          label: "Shots",
          description: "Shots",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "production_mode",
              label: "Mode",
              kind: "select",
              options: ["r2v", "storyboard_i2v"],
              default: "r2v",
            },
          ],
        },
        {
          type: NodeTypes.VIDEO_GENERATE,
          provider: "mediagen",
          label: "Video",
          description: "Video",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "resolution",
              label: "Resolution",
              kind: "select",
              options: ["1080p", "720p"],
              default: "1080p",
            },
          ],
        },
      ],
    });

    const specDialogHtml = renderToStaticMarkup(
      React.createElement(CreateProjectDialog, { onClose: () => {} })
    );
    expect(specDialogHtml).toContain('value="narration" selected=""');
    expect(specDialogHtml).toContain('value="r2v" selected=""');
    expect(specDialogHtml).toContain('value="9:16" selected=""');

    const specVideoHtml = renderToStaticMarkup(
      React.createElement(VideoShotsStagePanel, {
        detail: sampleEpisodeDetail,
        videoModel: "",
        ttsModel: "",
      })
    );
    expect(specVideoHtml).toContain('value="1080p" selected=""');
  });

  it("handles cold-boot ERR_NOT_CONNECTED recovery, preserveEpisode events, cross-episode reset, and deleted episode resync", async () => {
    // 1. Cold-boot before WS connection sets needsInitialConnectSync
    const reqSpy = vi
      .spyOn(rtClient, "request")
      .mockRejectedValueOnce(new ActionError("ERR_NOT_CONNECTED", "offline"));
    await useStudioStore.getState().fetchProjects();
    expect(useStudioStore.getState().needsInitialConnectSync).toBe(true);
    expect(useStudioStore.getState().error?.code).toBe("ERR_NOT_CONNECTED");

    // First connect triggers fetchProjects() -> clears needsInitialConnectSync & error
    const ep2 = { ...sampleEpisodeDetail.episode, id: "ep-2", code: "ep02", title: "Episode 2" };
    reqSpy.mockImplementation((async (action: string, payload: Record<string, unknown>) => {
      if (action === Actions.STUDIO_PROJECT_LIST) {
        return { projects: [sampleProject], projects_dir: "C:/workspace/projects" };
      }
      if (action === Actions.STUDIO_PROJECT_GET) {
        return {
          project: sampleProject,
          episodes: [sampleEpisodeDetail.episode, ep2],
          assets: sampleEpisodeDetail.assets,
          active_episode: sampleEpisodeDetail,
        };
      }
      if (action === Actions.STUDIO_EPISODE_GET) {
        const id = String(payload.id);
        return {
          ...sampleEpisodeDetail,
          episode: id === "ep-2" ? ep2 : sampleEpisodeDetail.episode,
          raw_script: id === "ep-2" ? "Episode 2 remote script" : sampleEpisodeDetail.raw_script,
        };
      }
      if (action === Actions.STUDIO_VERSIONS_LIST) {
        return {
          versions: [
            {
              id: "v-sync",
              project_id: "proj-1",
              target_kind: "keyframe",
              target_id: "shot-1",
              version_num: 1,
              media_path: "kf.png",
              cost_usd: 0,
              qc_status: "pass",
              is_selected: true,
              created_at: 1,
            },
          ],
        };
      }
      return {};
    }) as typeof rtClient.request);

    await useStudioStore.getState().fetchProjects();
    expect(useStudioStore.getState().needsInitialConnectSync).toBe(false);
    expect(useStudioStore.getState().error).toBeNull();
    expect(useStudioStore.getState().activeProjectId).toBeNull();

    // Opening a saved project explicitly loads projectDetail & episodes
    await useStudioStore.getState().selectProject("proj-1");
    expect(useStudioStore.getState().activeProjectId).toBe("proj-1");

    // 2. Switch to ep-2 on storyboard stage -> cross-episode state resets
    useStudioStore.setState({
      probeMap: { "shot-1": { probe_json: "{}" } as ProbeMediaOutput },
    });
    await useStudioStore.getState().selectEpisode("ep-2");
    useStudioStore.getState().setActiveStage("storyboard");
    expect(useStudioStore.getState().probeMap).toEqual({});

    // 3. receiveProjectChanged (including workspace sync) preserves activeEpisodeId & activeStage
    useStudioStore.getState().receiveProjectChanged({ project_id: "", action: "synced" });
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
    expect(useStudioStore.getState().activeEpisodeId).toBe("ep-2");
    expect(useStudioStore.getState().activeStage).toBe("storyboard");

    // 4. ScriptStagePanel reflects updated server raw_script when no unsaved local edit exists
    const scriptHtml = renderToStaticMarkup(
      React.createElement(ScriptStagePanel, {
        detail: useStudioStore.getState().episodeDetail!,
        modelOverride: "",
      })
    );
    expect(scriptHtml).toContain("Episode 2 remote script");

    // 5. resyncAfterReconnect preserves Stage 5 export tab & refreshes open versionDrawerTarget, and handles deleted episode
    useStudioStore.setState({
      activeStage: "export",
      versionDrawerTarget: {
        projectId: "proj-1",
        episodeId: "ep-2",
        targetKind: "keyframe",
        targetId: "shot-1",
        label: "Shot 1",
        mediaPath: "kf.png",
      },
    });
    await useStudioStore.getState().resyncAfterReconnect();
    expect(useStudioStore.getState().activeStage).toBe("export");
    expect(
      useStudioStore.getState().versionsByTarget[targetVersionKey("keyframe", "shot-1")]
    ).toHaveLength(1);

    // Simulate ep-2 deleted while disconnected -> falls back to remaining episode ep-1
    reqSpy.mockImplementation((async (action: string) => {
      if (action === Actions.STUDIO_PROJECT_LIST) {
        return { projects: [sampleProject], projects_dir: "C:/workspace/projects" };
      }
      if (action === Actions.STUDIO_PROJECT_GET) {
        return {
          project: sampleProject,
          episodes: [sampleEpisodeDetail.episode],
          assets: sampleEpisodeDetail.assets,
          active_episode: sampleEpisodeDetail,
        };
      }
      return {};
    }) as typeof rtClient.request);
    await useStudioStore.getState().resyncAfterReconnect();
    expect(useStudioStore.getState().activeEpisodeId).toBe("ep-1");
  });

  it("supports syncWorkspace, per-shot runShotDubMux, runShotLipSync, and VideoShotsStagePanel post tools", async () => {
    useStudioStore.setState({
      activeProjectId: sampleProject.id,
      activeEpisodeId: sampleEpisodeDetail.episode.id,
      projectDetail: {
        project: sampleProject,
        episodes: [sampleEpisodeDetail.episode],
        assets: sampleEpisodeDetail.assets,
        active_episode: sampleEpisodeDetail,
      },
      episodeDetail: sampleEpisodeDetail,
    });

    const reqSpy = vi.spyOn(rtClient, "request").mockImplementation((async (
      action: string,
      payload?: unknown
    ) => {
      if (action === Actions.STUDIO_SYNC_WORKSPACE) {
        return {
          project: {
            project: sampleProject,
            episodes: [sampleEpisodeDetail.episode],
            assets: sampleEpisodeDetail.assets,
            active_episode: sampleEpisodeDetail,
          },
          projects: [sampleProject],
          projects_dir: "D:/studio",
        };
      }
      if (action === Actions.STUDIO_EPISODE_GET) {
        return sampleEpisodeDetail;
      }
      if (action === Actions.STUDIO_BATCH_PREFLIGHT) {
        return {
          report: "Preflight READY",
          ready: true,
          provider_id: "openai",
          model_id: "tts-1",
          capability: "tts",
          item_count: 1,
          unit: "call",
          unit_price_usd: 0.02,
          estimated_usd: 0.02,
          estimated_sec: 4,
          warnings: [],
          warning_items: [],
          blockers: [],
          blocker_items: [],
        };
      }
      if (action === Actions.STUDIO_SHOT_DUB_MUX) {
        return {
          path: "D:/out/dub_mux.mp4",
          audio_path: "D:/out/dub.mp3",
          asset_id: "asset-post-1",
          episode: sampleEpisodeDetail,
        };
      }
      if (action === Actions.STUDIO_SHOT_LIPSYNC) {
        return {
          path: "D:/out/lipsync.mp4",
          asset_id: "asset-post-2",
          episode: sampleEpisodeDetail,
        };
      }
      if (action === Actions.STUDIO_VERSIONS_LIST) {
        return { versions: [] };
      }
      if (action === Actions.WORKFLOW_RUN_NODE) {
        const req = payload as { type: string };
        return {
          output: {
            video: { localUrl: `D:/out/${req.type}.mp4`, kind: "video" },
            path: `D:/out/${req.type}.mp4`,
            audio_path: "D:/out/dub.mp3",
            asset_id: "asset-post-1",
            duration_sec: 4,
          },
        };
      }
      if (action === Actions.STUDIO_SHOT_UPSERT) {
        return {
          shot: sampleEpisodeDetail.shots[0],
          shots: sampleEpisodeDetail.shots,
        };
      }
      return {};
    }) as typeof rtClient.request);

    expect(await useStudioStore.getState().syncWorkspace()).toBe(true);
    expect(reqSpy).toHaveBeenCalledWith(Actions.STUDIO_SYNC_WORKSPACE, {
      project_id: sampleProject.id,
    });

    const shot = {
      ...sampleEpisodeDetail.shots[0],
      video_path: "D:/vid/shot1.mp4",
      audio_path: "D:/aud/shot1.mp3",
    };
    expect(
      await useStudioStore.getState().runShotDubMux({
        shot,
        overflowMode: "speed_up",
        duckOriginal: true,
        originalVolume: 0.25,
      })
    ).toBe(false);
    expect(useStudioStore.getState().pendingPreflight?.mode).toBe("dub_mux");
    expect(await useStudioStore.getState().confirmPreflight()).toBe(true);
    expect(reqSpy).toHaveBeenCalledWith(
      Actions.STUDIO_SHOT_DUB_MUX,
      expect.objectContaining({
        episode_id: shot.episode_id,
        shot_id: shot.id,
        overflow_mode: "speed_up",
        duck_original: true,
        original_volume: 0.25,
        approved: true,
      }),
      expect.any(Object)
    );

    expect(
      await useStudioStore.getState().runShotLipSync({
        shot,
        modelRef: "kling/lipsync",
        faceIndex: 1,
      })
    ).toBe(false);
    expect(useStudioStore.getState().pendingPreflight?.mode).toBe("lipsync");
    expect(await useStudioStore.getState().confirmPreflight()).toBe(true);
    expect(reqSpy).toHaveBeenCalledWith(
      Actions.STUDIO_SHOT_LIPSYNC,
      expect.objectContaining({
        episode_id: shot.episode_id,
        shot_id: shot.id,
        model_ref: "kling/lipsync",
        face_index: 1,
        approved: true,
      }),
      expect.any(Object)
    );

    const videoHtml = renderToStaticMarkup(
      React.createElement(VideoShotsStagePanel, {
        detail: sampleEpisodeDetail,
        videoModel: "",
        ttsModel: "openai/gpt-4o-mini-tts",
      })
    );
    expect(videoHtml).toContain("Dub &amp; Mux");
    expect(videoHtml).toContain("Lip-Sync");
  });

  it("renders Projects Lobby without auto-opening, hides model bars from stages, supports ArcReel style presets, stacked Script, and Master-Detail Reference Assets", () => {
    usePreferencesStore.setState({ prefs: { theme: "light", language: "vi" } });
    useStudioStore.setState({
      projects: [sampleProject],
      activeProjectId: null,
      activeEpisodeId: null,
      projectDetail: null,
      episodeDetail: null,
      projectSettingsTab: false,
      loadingProjects: false,
    });

    const lobbyHtml = renderToStaticMarkup(React.createElement(StudioView));
    expect(lobbyHtml).toContain("Dự án phim");
    expect(lobbyHtml).toContain("Neon Courier");
    expect(lobbyHtml).toContain("Mở dự án");
    expect(lobbyHtml).not.toContain("studio-stepper");

    // Stage views never render model override selectors inline
    useStudioStore.setState({
      activeProjectId: sampleProject.id,
      activeEpisodeId: sampleEpisodeDetail.episode.id,
      projectDetail: {
        project: sampleProject,
        episodes: [sampleEpisodeDetail.episode],
        assets: sampleEpisodeDetail.assets,
        active_episode: sampleEpisodeDetail,
      },
      episodeDetail: sampleEpisodeDetail,
    });

    for (const stage of ["script", "assets", "storyboard", "video"] as const) {
      useStudioStore.getState().setActiveStage(stage);
      const stageHtml = renderToStaticMarkup(React.createElement(StudioView));
      expect(stageHtml).not.toContain("studio-model-bar");
      expect(stageHtml).not.toContain("mediagen-model-");
      expect(stageHtml).not.toContain('aria-label="Cài đặt dự án"');
      expect(stageHtml).toContain("Xóa dự án");
    }

    // Stacked Script layout + updated Reference Assets button copy
    useStudioStore.getState().setActiveStage("script");
    const scriptHtml = renderToStaticMarkup(
      React.createElement(ScriptStagePanel, {
        detail: {
          ...sampleEpisodeDetail,
          normalized_script: {
            title: "Neon Courier",
            genre: "drama",
            aspect_ratio: "16:9",
            logline: "A midnight delivery.",
            characters: ["@Minh"],
            scenes: [
              {
                code: "S01",
                title: "Rainy Street",
                beats: [
                  {
                    code: "B01",
                    description: "Courier steps inside.",
                    duration_sec: 4,
                    asset_tags: ["@Minh"],
                    dialogues: [],
                    narrations: [],
                  },
                ],
              },
            ],
          },
        },
        modelOverride: "",
      })
    );
    expect(scriptHtml).toContain("studio-textarea--script");
    expect(scriptHtml).toContain("Sang bước Tham chiếu");

    const pickerHtml = renderToStaticMarkup(
      React.createElement(StylePresetPicker, {
        stylePrompt: "",
        onChangeStylePrompt: () => {},
      })
    );
    expect(pickerHtml).toContain("Cổ trang Tiên hiệp");
    expect(pickerHtml).toContain("Phim truyền hình cao cấp");

    // Reference Assets (VI & EN) uses Master-Detail split layout and zero Asset Bible copy
    const viAssetsHtml = renderToStaticMarkup(
      React.createElement(AssetsStagePanel, {
        detail: sampleEpisodeDetail,
        textModel: "",
        imageModel: "",
      })
    );
    expect(viAssetsHtml).toContain("Tài sản tham chiếu");
    expect(viAssetsHtml).toContain("Thêm tham chiếu");
    expect(viAssetsHtml).toContain("Tham chiếu (1)");
    expect(viAssetsHtml).toContain("studio-split-view--assets");
    expect(viAssetsHtml).toContain("studio-ref-card");
    expect(viAssetsHtml).not.toContain("Asset Bible");

    usePreferencesStore.setState({ prefs: { theme: "light", language: "en" } });
    const enAssetsHtml = renderToStaticMarkup(
      React.createElement(AssetsStagePanel, {
        detail: sampleEpisodeDetail,
        textModel: "",
        imageModel: "",
      })
    );
    expect(enAssetsHtml).toContain("Reference Assets");
    expect(enAssetsHtml).toContain("Add Reference");
    expect(enAssetsHtml).toContain("References (1)");
    expect(enAssetsHtml).not.toContain("Asset Bible");

    // Style presets match 36 templates, contain English-only prompts (zero CJK), and resolve by prompt
    expect(STUDIO_STYLE_PRESETS.length).toBe(36);
    for (const preset of STUDIO_STYLE_PRESETS) {
      expect(preset.prompt.trim().length).toBeGreaterThan(10);
      expect(preset.prompt).not.toMatch(/[\u4e00-\u9fff]/);
    }
    const xianxia = findStylePresetByPrompt(
      "Prestige live-action Xianxia fantasy drama style, luminous soft beauty filter, natural detailed skin texture, sculpted ethereal rim lighting, ultra-crisp HD cinematography"
    );
    expect(xianxia?.id).toBe("live_ancient_xianxia");

    // closeProject clears open workspace cleanly back to Lobby
    useStudioStore.getState().closeProject();
    expect(useStudioStore.getState().activeProjectId).toBeNull();
    expect(useStudioStore.getState().projectDetail).toBeNull();
    expect(useStudioStore.getState().episodeDetail).toBeNull();
  });

  it("renders Storyboard seed & dialogues[], blocks dual-speech Save, summarizes dialogues on VideoShotsStagePanel, and debounces silent episode refresh", async () => {
    const conflictDetail: StudioEpisodeDetailResult = {
      ...sampleEpisodeDetail,
      shots: [
        {
          ...sampleEpisodeDetail.shots[0],
          seed: 42,
          narration_text: "Voiceover text",
          dialogues: [{ speaker: "@Minh", line: "Xin chào!", emotion: "warm" }],
        },
      ],
    };

    useStudioStore.setState({
      activeProjectId: conflictDetail.project.id,
      activeEpisodeId: conflictDetail.episode.id,
      projectDetail: {
        project: conflictDetail.project,
        episodes: [conflictDetail.episode],
        assets: conflictDetail.assets,
        active_episode: conflictDetail,
      },
      episodeDetail: conflictDetail,
    });

    const sbHtml = renderToStaticMarkup(
      React.createElement(StoryboardStagePanel, {
        detail: conflictDetail,
        textModel: "",
        imageModel: "",
      })
    );
    expect(sbHtml).toContain('value="42"');
    expect(sbHtml).toContain('value="@Minh"');
    expect(sbHtml).toContain('value="Xin chào!"');
    expect(sbHtml).toContain('role="alert"');
    // Save button must be disabled when both dialogues and narration_text are non-empty
    expect(sbHtml).toMatch(/disabled=""[^>]*>.*?(?:Save|Lưu)/);
    // Delete Shot icon button renders inside shot card header beside arrow buttons
    expect(sbHtml).toMatch(/aria-label="(?:Delete|Xóa)"/);

    const vsHtml = renderToStaticMarkup(
      React.createElement(VideoShotsStagePanel, {
        detail: conflictDetail,
        videoModel: "",
        ttsModel: "",
      })
    );
    expect(vsHtml).toContain("@Minh:");
    expect(vsHtml).toContain("Xin chào!");

    // Silent selectEpisode uses refreshingEpisode without setting loadingEpisode (avoids skeleton flicker)
    let resolveFetch!: (val: unknown) => void;
    const reqSpy = vi.spyOn(rtClient, "request").mockImplementation((async (action: string) => {
      if (action === Actions.STUDIO_EPISODE_GET) {
        return new Promise((res) => {
          resolveFetch = res;
        });
      }
      return {};
    }) as typeof rtClient.request);

    const silentPromise = useStudioStore
      .getState()
      .selectEpisode(conflictDetail.episode.id, { silent: true });
    expect(useStudioStore.getState().refreshingEpisode).toBe(true);
    expect(useStudioStore.getState().loadingEpisode).toBe(false);
    expect(useStudioStore.getState().episodeDetail?.episode.id).toBe(conflictDetail.episode.id);
    resolveFetch(conflictDetail);
    await silentPromise;
    expect(useStudioStore.getState().refreshingEpisode).toBe(false);

    // Debounced receiveEpisodeUpdated coalesces bursts into 1 silent STUDIO_EPISODE_GET
    reqSpy.mockClear();
    reqSpy.mockResolvedValue(conflictDetail as never);
    vi.useFakeTimers();
    try {
      useStudioStore.getState().receiveEpisodeUpdated({
        project_id: conflictDetail.project.id,
        episode_id: conflictDetail.episode.id,
        stage: "storyboard",
        reason: "keyframes_ready",
      });
      useStudioStore.getState().receiveEpisodeUpdated({
        project_id: conflictDetail.project.id,
        episode_id: conflictDetail.episode.id,
        stage: "video",
        reason: "videos_ready",
      });
      expect(reqSpy).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(400);
      const episodeGetCalls = reqSpy.mock.calls.filter(
        ([action]) => action === Actions.STUDIO_EPISODE_GET
      );
      expect(episodeGetCalls).toHaveLength(1);
      expect(episodeGetCalls[0]?.[1]).toEqual({
        id: conflictDetail.episode.id,
      });
    } finally {
      vi.useRealTimers();
    }
  });
});
