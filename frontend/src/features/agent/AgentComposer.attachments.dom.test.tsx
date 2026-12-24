// @vitest-environment jsdom
import React from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentProviderInfo, AgentStageAttachmentResult } from "../../contracts/generated";
import { AgentComposer } from "./AgentComposer";
import { formatAttachedFilesBlock } from "./agentChatSlice";

const mockProvider: AgentProviderInfo = {
  id: "codex",
  name: "Codex",
  executable: "codex",
  resolved_path: "C:/bin/codex.exe",
  custom_path: "",
  source: "system",
  version: "1.0.0",
  state: "connected",
  supported: true,
  unsupported_reason: "",
  auth_state: "authenticated",
  account_info: "",
  isolated_profile_dir: "",
  protocol_version: 1,
  agent_name: "Codex",
  agent_version: "1.0.0",
  last_error: "",
  active: true,
  busy: false,
  models: [],
  current_model: "gpt-5",
  selected_model: "gpt-5",
  selected_effort: "",
  revision: 1,
  installing: false,
  install_percent: 0,
};

const scriptAttachment: AgentStageAttachmentResult = {
  path: "C:/workspace/attachments/ep01.docx",
  name: "ep01.docx",
  kind: "script",
  format: "docx",
  size_bytes: 4096,
  chars: 1420,
  preview: "CẢNH 1 - SÂN GA MƯA",
};

const imageAttachment: AgentStageAttachmentResult = {
  path: "C:/workspace/attachments/ref.png",
  name: "ref.png",
  kind: "image",
  format: "png",
  size_bytes: 2048,
  chars: 0,
  preview: "",
};

afterEach(() => {
  cleanup();
});

describe("AgentComposer attachments and formatting", () => {
  it("renders staged attachment chips, attach button, and removes chips cleanly", () => {
    const onRemove = vi.fn();
    const onAttach = vi.fn();

    render(
      <AgentComposer
        connectedToCore
        activeProvider={mockProvider}
        convOwner={mockProvider}
        wrongProvider={false}
        wrongProviderDismissed={false}
        convOwnerName="Codex"
        approvals={[]}
        prompt=""
        attachments={[scriptAttachment, imageAttachment]}
        stagingAttachment={false}
        sending={false}
        busyAction={false}
        canSend
        slashSkills={[]}
        activeSlashIdx={0}
        inputRef={React.createRef()}
        onDismissWrongProvider={vi.fn()}
        onSwitchProvider={vi.fn()}
        onNewChat={vi.fn()}
        onResolveApproval={vi.fn()}
        onPromptChange={vi.fn()}
        onKeyDown={vi.fn()}
        onInsertSlashSkill={vi.fn()}
        onAttachClick={onAttach}
        onRemoveAttachment={onRemove}
        onSend={vi.fn()}
        onCancel={vi.fn()}
      />
    );

    expect(screen.getByText("ep01.docx")).toBeTruthy();
    expect(screen.getByText("ref.png")).toBeTruthy();
    expect(screen.getByText(/1420/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: /Attach file/i }));
    expect(onAttach).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: /Remove ep01\.docx/i }));
    expect(onRemove).toHaveBeenCalledWith(scriptAttachment.path);
  });

  it("formats script and image attachments into [attached_file] context blocks", () => {
    const block = formatAttachedFilesBlock([scriptAttachment, imageAttachment]);
    expect(block).toContain('[attached_file name="ep01.docx"');
    expect(block).toContain('kind="script"');
    expect(block).toContain(scriptAttachment.path);
    expect(block).toContain("CẢNH 1 - SÂN GA MƯA");
    expect(block).toContain("[/attached_file]");
    expect(block).toContain('[attached_file name="ref.png"');
    expect(block).toContain('kind="image"');
  });
});
