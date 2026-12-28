import { beforeEach, describe, expect, it, vi } from "vitest";
import { NodeTypes } from "../../contracts/generated";
import { projectStores } from "../../app/projectStores";
import { useWatermarkStore } from "../watermark/useWatermarkStore";
import { useImageGenStore, useTTSGenStore, useVideoGenStore } from "../mediagen/useMediaGenStores";
import {
  applyAgentUICommand,
  setAgentUINavigator,
  useAgentUIHighlightStore,
} from "./uiController";

describe("applyAgentUICommand", () => {
  const navSpy = vi.fn();

  beforeEach(() => {
    navSpy.mockReset();
    setAgentUINavigator(navSpy);
    useWatermarkStore.getState().reset();
    useImageGenStore.getState().reset();
    useVideoGenStore.getState().reset();
    useTTSGenStore.getState().reset();
    useAgentUIHighlightStore.setState({
      studioTargetKind: null,
      studioTargetIds: [],
      studioFocusSeq: 0,
      studioClearDraftSeq: 0,
      highlightedTool: null,
      toolHighlightSeq: 0,
    });
    projectStores.studio = undefined;
    projectStores.editor = undefined;
  });

  it("navigates to allowed routes and rejects unknown routes", async () => {
    const ok = await applyAgentUICommand({
      request_id: "r1",
      action: "navigate",
      route: "/watermark",
    });
    expect(ok.ok).toBe(true);
    expect(navSpy).toHaveBeenCalledWith("/watermark", undefined);

    const bad = await applyAgentUICommand({
      request_id: "r2",
      action: "navigate",
      route: "/unknown",
    });
    expect(bad.ok).toBe(false);
    expect(navSpy).toHaveBeenCalledTimes(1);
  });

  it("populates Watermark fields and trusted files visibly in the store", async () => {
    const ack = await applyAgentUICommand({
      request_id: "r3",
      action: "set_fields",
      feature: NodeTypes.WATERMARK_REMOVER,
      route: "/watermark",
      files: ["C:/media/a.png", "C:/media/b.png"],
      fields: { corner: "top-left", workers: 8, inplace: false },
      highlight: true,
    });

    expect(ack.ok).toBe(true);
    expect(navSpy).toHaveBeenCalledWith("/watermark", undefined);
    const st = useWatermarkStore.getState();
    expect(st.mediaKind).toBe("image");
    expect(st.inputPaths).toEqual(["C:/media/a.png", "C:/media/b.png"]);
    expect(st.corner).toBe("top-left");
    expect(st.workers).toBe(8);
    expect(useAgentUIHighlightStore.getState().highlightedTool).toBe(NodeTypes.WATERMARK_REMOVER);
  });

  it("populates Image/Video/TTS stores cleanly", async () => {
    await applyAgentUICommand({
      request_id: "r4",
      action: "set_fields",
      feature: NodeTypes.IMAGE_GENERATE,
      files: ["C:/media/ref.png"],
      fields: { prompt: "Cinematic rain", aspect_ratio: "16:9", resolution: "2K" },
    });
    expect(useImageGenStore.getState().prompt).toBe("Cinematic rain");
    expect(useImageGenStore.getState().refs).toHaveLength(1);
    expect(useImageGenStore.getState().aspectRatio).toBe("16:9");

    await applyAgentUICommand({
      request_id: "r5",
      action: "set_fields",
      feature: NodeTypes.VIDEO_GENERATE,
      fields: { prompt: "Slow pan", duration_sec: 5, generate_audio: true },
    });
    expect(useVideoGenStore.getState().duration).toBe(5);
    expect(useVideoGenStore.getState().generateAudio).toBe(true);

    await applyAgentUICommand({
      request_id: "r6",
      action: "set_fields",
      feature: NodeTypes.TTS_GENERATE,
      fields: { text: "Xin chào", voice: "alloy", speed: "1.1" },
    });
    expect(useTTSGenStore.getState().text).toBe("Xin chào");
    expect(useTTSGenStore.getState().voice).toBe("alloy");
    expect(useTTSGenStore.getState().speed).toBe("1.1");
  });

  it("focuses /studio project, episode, stage, force reload, and highlights cards", async () => {
    const selectProject = vi.fn().mockResolvedValue(undefined);
    const selectEpisode = vi.fn().mockResolvedValue(undefined);
    const setActiveStage = vi.fn();
    const setProjectSettingsTab = vi.fn();
    const openQueueDrawer = vi.fn();
    const openVersionDrawer = vi.fn();

    projectStores.studio = {
      getState: () => ({
        activeProjectId: "other-proj",
        activeEpisodeId: "other-ep",
        selectProject,
        selectEpisode,
        setActiveStage,
        setProjectSettingsTab,
        openQueueDrawer,
        openVersionDrawer,
      }),
    } as unknown as typeof projectStores.studio;

    const ack = await applyAgentUICommand({
      request_id: "r7",
      action: "studio_focus",
      route: "/studio",
      studio: {
        project_id: "proj-1",
        episode_id: "ep-1",
        stage: "storyboard",
        target_kind: "shot",
        target_ids: ["shot-1", "shot-2"],
        drawer: "queue",
        force_reload: true,
      },
      highlight: true,
    });

    expect(ack.ok).toBe(true);
    expect(navSpy).toHaveBeenCalledWith("/studio", undefined);
    expect(selectProject).toHaveBeenCalledWith("proj-1", { preserveEpisode: false });
    expect(selectEpisode).toHaveBeenCalledWith("ep-1", { preserveStage: true, silent: false });
    expect(setActiveStage).toHaveBeenCalledWith("storyboard");
    expect(openQueueDrawer).toHaveBeenCalledWith(true);
    expect(useAgentUIHighlightStore.getState().studioTargetKind).toBe("shot");
    expect(useAgentUIHighlightStore.getState().studioTargetIds).toEqual(["shot-1", "shot-2"]);
    expect(useAgentUIHighlightStore.getState().studioClearDraftSeq).toBe(1);
  });

  it("focuses /editor project, selects clips, and seeks playhead", async () => {
    const openProject = vi.fn().mockResolvedValue(null);
    const selectClips = vi.fn();
    const setPlayheadMs = vi.fn();

    projectStores.editor = {
      getState: () => ({
        activeProjectId: "",
        openProject,
        openFromStudio: vi.fn(),
        selectClips,
        setPlayheadMs,
      }),
    } as unknown as typeof projectStores.editor;

    const ack = await applyAgentUICommand({
      request_id: "r8",
      action: "editor_focus",
      route: "/editor",
      editor: {
        project_id: "ed-1",
        select_clip_ids: ["c1", "c2"],
        playhead_ms: 4200,
      },
    });

    expect(ack.ok).toBe(true);
    expect(navSpy).toHaveBeenCalledWith("/editor", undefined);
    expect(openProject).toHaveBeenCalledWith("ed-1");
    expect(selectClips).toHaveBeenCalledWith(["c1", "c2"]);
    expect(setPlayheadMs).toHaveBeenCalledWith(4200);
  });
});
