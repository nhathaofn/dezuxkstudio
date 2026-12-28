// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";

import type { AgentProviderInfo } from "../../contracts/generated";
import { AgentProviderCard } from "./AgentProviderCard";
import { useAgentStore } from "./useAgentStore";

beforeAll(() => {
  HTMLDialogElement.prototype.showModal ??= function showModal() {
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.close ??= function close() {
    this.removeAttribute("open");
  };
});

function makeProvider(overrides: Partial<AgentProviderInfo> = {}): AgentProviderInfo {
  return {
    id: "codex",
    name: "OpenAI Codex",
    executable: "codex",
    resolved_path: "C:\\Program Files\\OpenAI\\Codex\\codex.exe",
    custom_path: "",
    source: "system",
    version: "0.180.0",
    state: "disconnected",
    supported: true,
    unsupported_reason: "",
    auth_state: "authenticated",
    auth_mode: "subscription",
    account_info: "Logged in using ChatGPT",
    isolated_profile_dir: "",
    protocol_version: 0,
    agent_name: "",
    agent_version: "",
    last_error: "",
    active: false,
    busy: false,
    models: [],
    current_model: "",
    selected_model: "",
    selected_effort: "",
    revision: 1,
    installing: false,
    install_percent: 0,
    compatible_providers: ["openai"],
    ...overrides,
  };
}

describe("AgentProviderCard system logout confirmation and login dialog", () => {
  const originalLogout = useAgentStore.getState().logoutProvider;
  const originalCancel = useAgentStore.getState().cancelLogin;
  const originalLogin = useAgentStore.getState().loginProvider;

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    useAgentStore.setState({
      providers: [],
      loginPrompts: {},
      providerLinks: {},
      busyAction: false,
      logoutProvider: originalLogout,
      cancelLogin: originalCancel,
      loginProvider: originalLogin,
    });
  });

  it("asks for confirmation before running system CLI logout in subscription mode", () => {
    const logoutSpy = vi.fn().mockResolvedValue(undefined);
    useAgentStore.setState({ logoutProvider: logoutSpy });

    render(<AgentProviderCard provider={makeProvider({ auth_mode: "subscription" })} />);

    fireEvent.click(screen.getByRole("button", { name: /sign out/i }));
    expect(logoutSpy).not.toHaveBeenCalled();

    // Confirmation dialog warns that system CLI session will also be signed out.
    const dialog = screen.getByRole("dialog");
    expect(dialog.textContent).toContain("codex");
    const confirmButtons = screen.getAllByRole("button", { name: /sign out/i });
    fireEvent.click(confirmButtons[confirmButtons.length - 1]);
    expect(logoutSpy).toHaveBeenCalledWith("codex");
  });

  it("signs out immediately without system confirmation dialog in isolated api_key mode", () => {
    const logoutSpy = vi.fn().mockResolvedValue(undefined);
    useAgentStore.setState({ logoutProvider: logoutSpy });

    render(<AgentProviderCard provider={makeProvider({ auth_mode: "api_key" })} />);

    fireEvent.click(screen.getByRole("button", { name: /sign out/i }));
    expect(logoutSpy).toHaveBeenCalledWith("codex");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows waiting browser status and device-code fallback option in LoginPromptDialog", async () => {
    const cancelSpy = vi.fn().mockResolvedValue(undefined);
    const loginSpy = vi.fn().mockResolvedValue(undefined);
    useAgentStore.setState({
      cancelLogin: cancelSpy,
      loginProvider: loginSpy,
      loginPrompts: {
        codex: {
          provider_id: "codex",
          url: "https://auth.openai.com/oauth/authorize?state=1",
          code: "",
          paste_code: false,
          open_url: false,
          waiting_browser: true,
          has_alternate: true,
          method: "browser",
        },
      },
    });

    render(<AgentProviderCard provider={makeProvider({ auth_state: "unauthenticated" })} />);

    expect(screen.getByRole("status").textContent).toMatch(/browser/i);
    const altBtn = screen.getByRole("button", { name: /device code/i });
    fireEvent.click(altBtn);
    await vi.waitFor(() => {
      expect(cancelSpy).toHaveBeenCalledWith("codex");
      expect(loginSpy).toHaveBeenCalledWith("codex", "", "device");
    });
  });
});
