// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { StudioEpisodeDetailResult } from "../../contracts/generated";
import { openAgentChatWithPrompt } from "../agent/screenContext";
import { CreateProjectDialog } from "./ProjectDialogs";
import { ScriptStagePanel } from "./ScriptStagePanel";
import { useStudioStore } from "./useStudioStore";

vi.mock("../agent/screenContext", async (importOriginal) => {
  const mod = await importOriginal<typeof import("../agent/screenContext")>();
  return {
    ...mod,
    openAgentChatWithPrompt: vi.fn(),
  };
});

const baseDetail: StudioEpisodeDetailResult = {
  project: {
    id: "proj-dir-ui",
    slug: "director-ui",
    title: "Director UI Film",
    genre: "drama",
    production_mode: "storyboard_i2v",
    aspect_ratio: "16:9",
    style_prompt: "Neo-noir anime",
    root_dir: "C:/workspace/projects/director-ui",
    auto_approve_batches: false,
    strict_project_config: true,
    script_language: "vi",
    default_image_resolution: "1K",
    default_video_resolution: "720p",
    default_video_quality: "std",
    default_shot_mode: "single",
    audio_strategy: "hybrid",
    default_text_model: "",
    default_image_model: "",
    default_video_model: "",
    default_tts_model: "",
    created_at: 1,
    updated_at: 1,
  },
  episode: {
    id: "ep-dir-ui",
    project_id: "proj-dir-ui",
    code: "ep01",
    title: "Episode 1",
    stage: "script",
    raw_script_path: "",
    script_json_path: "",
    assets_json_path: "",
    shots_json_path: "",
    created_at: 1,
    updated_at: 1,
  },
  raw_script: "INT. GA TÀU - ĐÊM. An đứng dưới mưa.",
  assets: [],
  shots: [],
};

beforeEach(() => {
  vi.clearAllMocks();
  if (!HTMLDialogElement.prototype.showModal) {
    HTMLDialogElement.prototype.showModal = function showModal() {
      this.setAttribute("open", "");
    };
  }
  if (!HTMLDialogElement.prototype.close) {
    HTMLDialogElement.prototype.close = function close() {
      this.removeAttribute("open");
    };
  }
});

afterEach(() => {
  cleanup();
});

describe("Studio Director Pipeline UI controls", () => {
  it("triggers /film-director in Agent Chat from ScriptStagePanel", async () => {
    const saveScriptMock = vi.fn().mockResolvedValue(true);
    useStudioStore.setState({
      episodeDetail: baseDetail,
      runningStage: null,
      saving: false,
      saveScript: saveScriptMock,
    });

    render(<ScriptStagePanel detail={baseDetail} modelOverride="" />);

    const directorBtn = screen.getByRole("button", { name: /Direct with AI Director/i });
    fireEvent.click(directorBtn);

    await waitFor(() => {
      expect(openAgentChatWithPrompt).toHaveBeenCalledTimes(1);
    });
    const sentPrompt = vi.mocked(openAgentChatWithPrompt).mock.calls[0]?.[0] ?? "";
    expect(sentPrompt).toContain("/film-director");
    expect(sentPrompt).toContain("ep-dir-ui");
    expect(sentPrompt).toContain("proj-dir-ui");
  });

  it("submits full Project Config Authority fields from CreateProjectDialog", async () => {
    const createProjectMock = vi.fn().mockResolvedValue(true);
    const onClose = vi.fn();
    useStudioStore.setState({
      saving: false,
      createProject: createProjectMock,
    });

    render(<CreateProjectDialog onClose={onClose} />);

    fireEvent.change(screen.getByLabelText(/Project Title/i), {
      target: { value: "Midnight Courier" },
    });
    fireEvent.change(screen.getByLabelText(/Script Language/i), {
      target: { value: "en" },
    });
    fireEvent.change(screen.getByLabelText(/Audio Strategy/i), {
      target: { value: "tts_dub" },
    });
    fireEvent.change(screen.getByLabelText(/Image Resolution/i), {
      target: { value: "2K" },
    });
    fireEvent.change(screen.getByLabelText(/Video Resolution/i), {
      target: { value: "1080p" },
    });
    fireEvent.change(screen.getByLabelText(/Video Quality/i), {
      target: { value: "pro" },
    });
    fireEvent.change(screen.getByLabelText(/Default Shot Mode/i), {
      target: { value: "r2v" },
    });

    fireEvent.click(screen.getByRole("button", { name: /Create Project/i }));

    await waitFor(() => {
      expect(createProjectMock).toHaveBeenCalledTimes(1);
    });
    expect(createProjectMock).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "Midnight Courier",
        script_language: "en",
        audio_strategy: "tts_dub",
        default_image_resolution: "2K",
        default_video_resolution: "1080p",
        default_video_quality: "pro",
        default_shot_mode: "r2v",
        strict_project_config: true,
      })
    );
  });
});
