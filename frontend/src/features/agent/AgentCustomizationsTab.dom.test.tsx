// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { SkillInfo, SubagentInfo } from "../../contracts/generated";
import { usePreferencesStore } from "../preferences/usePreferencesStore";
import { isValidCustomizationSlug, slugifyCustomizationName } from "./customizationSlug";
import { AgentCustomizationsTab } from "./AgentCustomizationsTab";
import { useAgentCustomizationsStore } from "./useAgentCustomizationsStore";
import { useAgentDrawerStore } from "./useAgentDrawerStore";
import { useAgentStore } from "./useAgentStore";

beforeAll(() => {
  if (typeof HTMLDialogElement !== "undefined") {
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
  }
});

const sampleSkills: SkillInfo[] = [
  {
    name: "brief-structuring",
    description: "Turn raw notes into a clean Markdown brief.",
    user_invocable: true,
    enabled: true,
    body: "# Brief Structuring\n\nSteps...",
    source_state: "managed",
    built_in: true,
    tombstoned: false,
    resources: [],
  },
  {
    name: "viral-hook",
    description: "Craft 3-second viral opening hooks for short video.",
    user_invocable: true,
    enabled: true,
    body: "# Viral Hook\n\nOpen strong.",
    source_state: "user_only",
    built_in: false,
    tombstoned: false,
    resources: ["references/examples.md"],
  },
  {
    name: "review-checklist",
    description: "Audit drafts and subtitles.",
    user_invocable: true,
    enabled: false,
    body: "# Review",
    source_state: "tombstone",
    built_in: true,
    tombstoned: true,
    resources: [],
  },
];

const sampleSubagents: SubagentInfo[] = [
  {
    name: "workspace-reviewer",
    description: "Review files in workspace.",
    skills: ["brief-structuring"],
    tools: ["workspace_read_file"],
    enabled: true,
    body: "Review carefully.",
    source_state: "managed",
    built_in: true,
    tombstoned: false,
  },
];

describe("slugifyCustomizationName", () => {
  it("normalizes Vietnamese text, spaces, underscores, and uppercase into valid slugs", () => {
    expect(slugifyCustomizationName("Viết Hook Ngắn!")).toBe("viet-hook-ngan");
    expect(slugifyCustomizationName("my_custom__skill ")).toBe("my-custom-skill");
    expect(slugifyCustomizationName("Đạo Diễn 2026")).toBe("dao-dien-2026");
    expect(isValidCustomizationSlug(slugifyCustomizationName("Viết Hook Ngắn!"))).toBe(true);
    expect(isValidCustomizationSlug("bad_slug")).toBe(false);
    expect(isValidCustomizationSlug("-leading")).toBe(false);
  });
});

describe("AgentCustomizationsTab", () => {
  const saveSkillMock = vi.fn().mockResolvedValue(true);
  const deleteSkillMock = vi.fn().mockResolvedValue(undefined);
  const restoreSkillMock = vi.fn().mockResolvedValue(undefined);
  const saveSubagentMock = vi.fn().mockResolvedValue(true);
  const deleteSubagentMock = vi.fn().mockResolvedValue(undefined);
  const restoreSubagentMock = vi.fn().mockResolvedValue(undefined);
  const reloadMock = vi.fn().mockResolvedValue(undefined);

  beforeEach(() => {
    vi.clearAllMocks();
    usePreferencesStore.setState({
      prefs: {
        theme: "light",
        language: "en",
        workspace_root: "",
        onboarding_completed: true,
        agent_skip_trusted_approval: false,
      },
      loaded: true,
    });
    useAgentDrawerStore.setState({ activeTab: "customizations", chatView: "chat" });
    useAgentStore.setState({ prompt: "", providers: [] });
    useAgentCustomizationsStore.setState({
      customizationsDir: "C:/data/agent-customizations",
      skills: sampleSkills,
      subagents: sampleSubagents,
      availableSubagentTools: ["workspace_read_file", "workspace_search_text"],
      loadingCustomizations: false,
      error: null,
      saveSkill: saveSkillMock,
      deleteSkill: deleteSkillMock,
      restoreSkill: restoreSkillMock,
      saveSubagent: saveSubagentMock,
      deleteSubagent: deleteSubagentMock,
      restoreSubagent: restoreSubagentMock,
      reloadCustomizations: reloadMock,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it("filters by search query, keeps tombstones collapsed at bottom, and restores built-ins", async () => {
    render(<AgentCustomizationsTab coreConnected canEdit />);

    expect(screen.getByText("brief-structuring")).toBeTruthy();
    expect(screen.getByText("viral-hook")).toBeTruthy();
    expect(screen.getByText("workspace-reviewer")).toBeTruthy();
    // Tombstoned item is grouped in the removed built-ins footer
    expect(screen.getByText("Removed built-ins (1)")).toBeTruthy();

    const search = screen.getByPlaceholderText("Search skills, subagents...");
    fireEvent.change(search, { target: { value: "viral" } });
    expect(screen.getByText("viral-hook")).toBeTruthy();
    expect(screen.queryByText("brief-structuring")).toBeNull();
    expect(screen.queryByText("workspace-reviewer")).toBeNull();

    // Clear search and restore the tombstoned built-in
    fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
    fireEvent.click(screen.getByText("Removed built-ins (1)"));
    fireEvent.click(screen.getByRole("button", { name: "Restore built-in" }));
    await waitFor(() => {
      expect(restoreSkillMock).toHaveBeenCalledWith("review-checklist");
    });
  });

  it("creates a new skill via modal dialog with automatic slug normalization", async () => {
    render(<AgentCustomizationsTab coreConnected canEdit />);

    fireEvent.click(screen.getByRole("button", { name: "Skill" }));
    expect(screen.getByText("New Skill")).toBeTruthy();

    const nameInput = screen.getByPlaceholderText("e.g. script-polisher");
    const descInput = screen.getByPlaceholderText(
      "When should the agent automatically apply this skill?"
    );
    const bodyInput = screen.getByLabelText("Markdown instructions");

    fireEvent.change(nameInput, { target: { value: "Viết Kịch Bản!" } });
    fireEvent.change(descInput, { target: { value: "Write structured Vietnamese scripts" } });
    fireEvent.change(bodyInput, { target: { value: "## Steps\n1. Draft outline" } });

    expect(screen.getByText("Will be saved as: viet-kich-ban")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(saveSkillMock).toHaveBeenCalledWith({
        name: "viet-kich-ban",
        description: "Write structured Vietnamese scripts",
        user_invocable: true,
        enabled: true,
        body: "## Steps\n1. Draft outline",
      });
    });
  });

  it("toggles enabled switch, confirms delete, and launches /skill directly in chat", async () => {
    render(<AgentCustomizationsTab coreConnected canEdit />);

    // Quick /skill button switches to Chat tab and prefills /viral-hook
    fireEvent.click(screen.getByRole("button", { name: "Use /viral-hook in chat" }));
    expect(useAgentDrawerStore.getState().activeTab).toBe("chat");
    expect(useAgentStore.getState().prompt).toBe("/viral-hook ");

    // Toggle switch disables the first skill
    const switches = screen.getAllByRole("switch");
    fireEvent.click(switches[0]);
    await waitFor(() => {
      expect(saveSkillMock).toHaveBeenCalledWith(
        expect.objectContaining({ name: "brief-structuring", enabled: false })
      );
    });

    // Delete asks for confirmation before deleting
    const deleteButtons = screen.getAllByRole("button", { name: "Delete" });
    fireEvent.click(deleteButtons[1]); // viral-hook
    expect(screen.getByText('Delete skill "viral-hook"?')).toBeTruthy();
    expect(deleteSkillMock).not.toHaveBeenCalled();

    // Confirm deletion inside modal
    const modalDeleteButtons = screen.getAllByRole("button", { name: "Delete" });
    fireEvent.click(modalDeleteButtons[modalDeleteButtons.length - 1]);
    await waitFor(() => {
      expect(deleteSkillMock).toHaveBeenCalledWith("viral-hook");
    });
  });
});
