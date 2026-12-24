// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EditorNavState } from "../../app/navigation";
import {
  Actions,
  type EditorProjectSnapshot,
  type StudioEpisodeDetailResult,
} from "../../contracts/generated";
import { ActionError, rtClient } from "../../lib/rtClient";
import { useConnectionStore } from "../connection/useConnectionStore";
import { useNodeSpecsStore } from "../workflow/useNodeSpecs";
import { ExportStagePanel } from "./ExportStagePanel";
import { useStudioStore } from "./useStudioStore";

const { saveMediaToDeviceMock, isDesktopMock } = vi.hoisted(() => ({
  saveMediaToDeviceMock: vi.fn(),
  isDesktopMock: vi.fn(() => false),
}));

vi.mock("../../lib/rtClient/media", async () => {
  const actual = await vi.importActual<typeof import("../../lib/rtClient/media")>(
    "../../lib/rtClient/media"
  );
  return {
    ...actual,
    saveMediaToDevice: saveMediaToDeviceMock,
  };
});

vi.mock("../../lib/bridge", async () => {
  const actual = await vi.importActual<typeof import("../../lib/bridge")>("../../lib/bridge");
  return {
    ...actual,
    isDesktop: isDesktopMock,
  };
});

function buildDetail(
  overrides: Partial<StudioEpisodeDetailResult> = {}
): StudioEpisodeDetailResult {
  return {
    project: {
      id: "proj-1",
      slug: "proj-1",
      title: "Studio Film",
      genre: "narration",
      production_mode: "storyboard_i2v",
      aspect_ratio: "16:9",
      style_prompt: "Cinematic",
      root_dir: "C:/workspace/projects/proj-1",
      auto_approve_batches: true,
      strict_project_config: true,
      default_text_model: "",
      default_image_model: "",
      default_video_model: "",
      default_tts_model: "",
      created_at: 1,
      updated_at: 1,
    },
    episode: {
      id: "ep-1",
      project_id: "proj-1",
      code: "ep01",
      title: "Episode 1",
      stage: "export",
      raw_script_path: "",
      script_json_path: "",
      assets_json_path: "",
      shots_json_path: "",
      created_at: 1,
      updated_at: 1,
    },
    raw_script: "",
    assets: [],
    shots: [
      {
        id: "sh-1",
        episode_id: "ep-1",
        seq: 1,
        scene_code: "sc01",
        title: "Shot 1",
        shot_mode: "single",
        duration_sec: 4,
        image_prompt: "",
        video_prompt: "",
        narration_text: "",
        dialogues: [],
        ref_asset_tags: [],
        keyframe_asset_id: "",
        keyframe_path: "",
        video_asset_id: "",
        video_path: "C:/workspace/projects/proj-1/shot1.mp4",
        audio_asset_id: "",
        audio_path: "",
        status: "video_ready",
        error_text: "",
        updated_at: 1,
      },
      {
        id: "sh-2",
        episode_id: "ep-1",
        seq: 2,
        scene_code: "sc01",
        title: "Shot 2",
        shot_mode: "single",
        duration_sec: 4,
        image_prompt: "",
        video_prompt: "",
        narration_text: "",
        dialogues: [],
        ref_asset_tags: [],
        keyframe_asset_id: "",
        keyframe_path: "",
        video_asset_id: "",
        video_path: "",
        audio_asset_id: "",
        audio_path: "",
        status: "pending",
        error_text: "",
        updated_at: 1,
      },
    ],
    ...overrides,
  };
}

const EditorRouteProbe: React.FC = () => {
  const loc = useLocation();
  return (
    <div data-testid="editor-route" data-state={JSON.stringify(loc.state)}>
      {loc.pathname}
    </div>
  );
};

const origRunStage = useStudioStore.getState().runStage;

describe("ExportStagePanel DOM behavior", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    saveMediaToDeviceMock.mockReset().mockResolvedValue(undefined);
    isDesktopMock.mockReset().mockReturnValue(false);
    useConnectionStore.setState({
      endpoint: {
        url: "ws://127.0.0.1:9999/ws",
        source: "bridge",
        mode: "desktop",
        token: "",
        actionTimeoutMs: 10000,
        longActionTimeoutMs: 60000,
        pingIntervalMs: 15000,
        checkUpdatesOnStartup: false,
      },
    });
    useNodeSpecsStore.setState({ specs: [], loading: false, error: null });
    useStudioStore.setState({
      runningStage: null,
      runStage: origRunStage,
    });
  });

  afterEach(() => {
    cleanup();
    useStudioStore.setState({
      runningStage: null,
      runStage: origRunStage,
    });
  });

  it("opens episode in Video Editor via Actions.EDITOR_OPEN_FROM_STUDIO and navigates to /editor with EditorNavState", async () => {
    let resolveOpen!: (snap: EditorProjectSnapshot) => void;
    const openPromise = new Promise<EditorProjectSnapshot>((res) => {
      resolveOpen = res;
    });
    const reqSpy = vi.spyOn(rtClient, "request").mockReturnValue(openPromise as never);

    render(
      <MemoryRouter initialEntries={["/studio"]}>
        <Routes>
          <Route path="/studio" element={<ExportStagePanel detail={buildDetail()} />} />
          <Route path="/editor" element={<EditorRouteProbe />} />
        </Routes>
      </MemoryRouter>
    );

    const openBtn = screen.getByRole("button", {
      name: /open in video editor/i,
    }) as HTMLButtonElement;
    expect(openBtn.disabled).toBe(false);
    fireEvent.click(openBtn);

    expect(openBtn.disabled).toBe(true);
    expect(reqSpy).toHaveBeenCalledWith(Actions.EDITOR_OPEN_FROM_STUDIO, {
      episode_id: "ep-1",
    });

    resolveOpen({
      record: {
        id: "ed-proj-1",
        slug: "ed-proj-1",
        title: "Studio Film",
        root_dir: "C:/workspace/editor/ed-proj-1",
        width: 1920,
        height: 1080,
        fps: 30,
        duration_ms: 4000,
        created_at: 1,
        updated_at: 1,
      },
      document: {
        schema_version: 1,
        revision: 1,
        width: 1920,
        height: 1080,
        fps: 30,
        media_bin: [],
        tracks: [],
        markers: [],
        updated_at: 1,
      },
      can_undo: false,
      can_redo: false,
    });

    const probe = await screen.findByTestId("editor-route");
    expect(probe.textContent).toBe("/editor");
    const navState = JSON.parse(probe.getAttribute("data-state") || "{}") as EditorNavState;
    expect(navState).toEqual({
      projectId: "ed-proj-1",
      studioEpisodeId: "ep-1",
    });
  });

  it("renders error alert when Open in Editor fails", async () => {
    vi.spyOn(rtClient, "request").mockRejectedValue(
      new ActionError("ERR_NOT_FOUND", "episode missing")
    );

    render(
      <MemoryRouter initialEntries={["/studio"]}>
        <ExportStagePanel detail={buildDetail()} />
      </MemoryRouter>
    );

    const openBtn = screen.getByRole("button", {
      name: /open in video editor/i,
    }) as HTMLButtonElement;
    fireEvent.click(openBtn);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("episode missing");
    expect(openBtn.disabled).toBe(false);
  });

  it("handles Quick Concat button enabled/disabled states and triggers runStage('concat_video')", () => {
    const runStageMock = vi.fn().mockResolvedValue(true);
    useStudioStore.setState({ runStage: runStageMock, runningStage: null });

    // No video-ready shots -> disabled.
    const emptyDetail = buildDetail({
      shots: [
        {
          ...buildDetail().shots[1],
          id: "sh-empty",
          video_path: "",
        },
      ],
    });
    const { rerender } = render(<ExportStagePanel detail={emptyDetail} />);
    const concatBtn = screen.getByRole("button", { name: /quick export/i }) as HTMLButtonElement;
    expect(concatBtn.disabled).toBe(true);

    // Ready shot + runningStage !== null -> disabled.
    useStudioStore.setState({ runningStage: "concat_video" });
    rerender(<ExportStagePanel detail={buildDetail()} />);
    expect(concatBtn.disabled).toBe(true);

    // Ready shot + runningStage === null -> enabled and triggers runStage("concat_video").
    useStudioStore.setState({ runningStage: null });
    rerender(<ExportStagePanel detail={buildDetail()} />);
    expect(concatBtn.disabled).toBe(false);
    fireEvent.click(concatBtn);
    expect(runStageMock).toHaveBeenCalledWith("concat_video");
  });

  it("renders exported result preview, download action, and desktop open folder action", async () => {
    isDesktopMock.mockReturnValue(true);
    const reqSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.MEDIA_SIGN_URL) {
        return Promise.resolve({
          asset_id: "asset-final-1",
          url: "/api/media/stream?ticket=abc",
          ticket: "abc",
          expires_at: Math.floor(Date.now() / 1000) + 300,
          purpose: "preview",
        }) as never;
      }
      if (action === Actions.SYSTEM_OPEN_FOLDER) {
        return Promise.resolve({}) as never;
      }
      return Promise.resolve({}) as never;
    });

    const detail = buildDetail({
      final_video_asset_id: "asset-final-1",
      final_video_path: "C:/workspace/projects/proj-1/final.mp4",
    });

    const { container, rerender } = render(<ExportStagePanel detail={detail} />);

    expect(screen.getByText("1/2 shots with video ready")).toBeTruthy();
    expect(screen.getByText("C:/workspace/projects/proj-1/final.mp4")).toBeTruthy();

    await waitFor(() => {
      const videoEl = container.querySelector("video.studio-media-video--large");
      expect(videoEl).toBeTruthy();
      expect(videoEl?.getAttribute("src")).toContain("/api/media/stream?ticket=abc");
    });

    const downloadBtn = screen.getByRole("button", { name: /download mp4/i });
    fireEvent.click(downloadBtn);
    await waitFor(() => {
      expect(saveMediaToDeviceMock).toHaveBeenCalledWith(
        "C:/workspace/projects/proj-1/final.mp4",
        undefined,
        useConnectionStore.getState().endpoint,
        "asset-final-1"
      );
    });

    const openFolderBtn = screen.getByRole("button", { name: /open folder/i });
    fireEvent.click(openFolderBtn);
    await waitFor(() => {
      expect(reqSpy).toHaveBeenCalledWith(Actions.SYSTEM_OPEN_FOLDER, {
        target: "workspace_root",
      });
    });

    // Browser mode hides Open Folder button; missing video hides Download button and shows placeholder.
    isDesktopMock.mockReturnValue(false);
    rerender(
      <ExportStagePanel
        detail={buildDetail({ final_video_asset_id: undefined, final_video_path: undefined })}
      />
    );
    expect(screen.queryByRole("button", { name: /open folder/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /download mp4/i })).toBeNull();
    expect(screen.getByText("No exported episode video yet")).toBeTruthy();
  });
});
