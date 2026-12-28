// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentProviderInfo } from "../../contracts/generated";
import { AgentModelPicker } from "./AgentModelPicker";
import { useAgentStore } from "./useAgentStore";

function makeProvider(overrides: Partial<AgentProviderInfo> = {}): AgentProviderInfo {
  return {
    id: "antigravity",
    name: "Google Antigravity",
    executable: "agy",
    resolved_path: "C:/bin/agy.exe",
    custom_path: "",
    source: "managed",
    version: "1.0.0",
    state: "connected",
    supported: true,
    unsupported_reason: "",
    auth_state: "authenticated",
    account_info: "",
    isolated_profile_dir: "",
    protocol_version: 1,
    agent_name: "Antigravity",
    agent_version: "1.0.0",
    last_error: "",
    active: true,
    busy: false,
    models: [
      { id: "neon-high", name: "Gemini Neon (High)" },
      { id: "neon-xhigh", name: "Gemini Neon (XHigh)" },
      { id: "neon-med", name: "Gemini Neon (Medium)" },
      { id: "neon-low", name: "Gemini Neon (Low)" },
      { id: "carbon-med", name: "Gemini Carbon (Medium)" },
      { id: "carbon-high", name: "Gemini Carbon (High)" },
      { id: "helium-high", name: "Gemini Helium (High)" },
      { id: "hydrogen-low", name: "Gemini Hydrogen (Low)" },
      { id: "orch-neon", name: "Orchestrator (Neon)" },
      { id: "orch-carbon", name: "Orchestrator (Carbon)" },
      { id: "opus-low", name: "Claude Opus 5.5 (Low)" },
      { id: "opus-med", name: "Claude Opus 5.5 (Medium)" },
    ],
    current_model: "helium-high",
    selected_model: "",
    selected_effort: "",
    revision: 1,
    installing: false,
    install_percent: 0,
    ...overrides,
  };
}

const fetchQuotaMock = vi.fn().mockResolvedValue(undefined);

beforeEach(() => {
  fetchQuotaMock.mockClear();
  useAgentStore.setState({
    quotas: {
      antigravity: {
        provider_id: "antigravity",
        available: true,
        buckets: [
          {
            id: "gemini-5h",
            label: "Five Hour Limit Remaining",
            window: "5h",
            remaining_fraction: 0.7,
            reset_time: "2099-01-01T00:00:00Z",
          },
          {
            id: "gemini-weekly",
            label: "Weekly Limit Remaining",
            window: "weekly",
            remaining_fraction: 0.91,
            reset_time: "2099-01-05T00:00:00Z",
          },
        ],
      },
    },
    loadingQuotas: {},
    fetchQuota: fetchQuotaMock,
  });
});

afterEach(() => {
  cleanup();
});

describe("AgentModelPicker", () => {
  it("shows running model on trigger, replaces default row with 2 quota bars, and groups model families", () => {
    const onChange = vi.fn();
    render(<AgentModelPicker provider={makeProvider()} onChange={onChange} />);

    const trigger = screen.getByRole("button", { name: "Model" });
    expect(trigger.textContent).toContain("Gemini Helium");
    expect(trigger.textContent).toContain("High");

    fireEvent.click(trigger);
    expect(screen.getByRole("dialog", { name: "Model" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /^Default/i })).toBeNull();
    expect(screen.getByText("5-hour")).toBeTruthy();
    expect(screen.getByText("70%")).toBeTruthy();
    expect(screen.getByText("Weekly")).toBeTruthy();
    expect(screen.getByText("91%")).toBeTruthy();
    expect(screen.getAllByRole("progressbar")).toHaveLength(2);
    expect(fetchQuotaMock).toHaveBeenCalledWith("antigravity");

    // Refresh button requests uncached quota refresh.
    fireEvent.click(screen.getByRole("button", { name: "Refresh quota" }));
    expect(fetchQuotaMock).toHaveBeenCalledWith("antigravity", true);

    expect(screen.getByText("Gemini Neon")).toBeTruthy();
    expect(screen.queryByText("Orchestrator (Neon)")).toBeNull();
    expect(screen.queryByText("Orchestrator (Carbon)")).toBeNull();
    expect(screen.queryByText("Claude Opus 5.5")).toBeNull();

    // Click the XHigh pill inside Gemini Neon's row directly.
    const xhighPill = screen.getByTitle("Gemini Neon (XHigh)");
    fireEvent.click(xhighPill);
    expect(onChange).toHaveBeenCalledWith("neon-xhigh", "");
    expect(screen.queryByRole("dialog", { name: "Model" })).toBeNull();
  });

  it("preserves current effort tier when switching model families via row click", () => {
    const onChange = vi.fn();
    render(
      <AgentModelPicker
        provider={makeProvider({ selected_model: "neon-high" })}
        onChange={onChange}
      />
    );

    const trigger = screen.getByRole("button", { name: "Model" });
    expect(trigger.textContent).toContain("Gemini Neon");
    expect(trigger.textContent).toContain("High");

    fireEvent.click(trigger);
    fireEvent.click(screen.getByRole("option", { name: /Gemini Carbon/i }));
    expect(onChange).toHaveBeenCalledWith("carbon-high", "");
  });

  it("filters models with search input and closes on Escape", () => {
    const onChange = vi.fn();
    const manyGeminiModels = [
      { id: "neon-high", name: "Gemini Neon (High)" },
      { id: "carbon-med", name: "Gemini Carbon (Medium)" },
      { id: "helium-high", name: "Gemini Helium (High)" },
      { id: "hydrogen-low", name: "Gemini Hydrogen (Low)" },
      { id: "argon-med", name: "Gemini Argon (Medium)" },
      { id: "krypton-high", name: "Gemini Krypton (High)" },
    ];
    render(
      <AgentModelPicker provider={makeProvider({ models: manyGeminiModels })} onChange={onChange} />
    );

    fireEvent.click(screen.getByRole("button", { name: "Model" }));
    const search = screen.getByPlaceholderText(/Search models/i);
    fireEvent.change(search, { target: { value: "helium" } });

    expect(screen.getByRole("option", { name: /Gemini Helium/i })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /Gemini Neon/i })).toBeNull();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Model" })).toBeNull();
  });

  it("renders inline effort pills directly on Codex/Claude rows for one-click selection", () => {
    const onChange = vi.fn();
    const codexProvider = makeProvider({
      id: "codex",
      name: "Codex",
      models: [
        {
          id: "gpt-5",
          name: "GPT-5",
          efforts: ["low", "medium", "high"],
          default_effort: "medium",
        },
        {
          id: "gpt-5-mini",
          name: "GPT-5 Mini",
          efforts: ["low", "medium", "high"],
          default_effort: "medium",
        },
      ],
      selected_model: "gpt-5",
      selected_effort: "medium",
      current_model: "gpt-5",
    });

    render(<AgentModelPicker provider={codexProvider} onChange={onChange} />);

    const trigger = screen.getByRole("button", { name: "Model" });
    expect(trigger.textContent).toContain("GPT-5");
    expect(trigger.textContent).toContain("Med");

    fireEvent.click(trigger);
    // One-click switch to both a different model AND effort directly from its row.
    fireEvent.click(screen.getByTitle("GPT-5 Mini (high)"));
    expect(onChange).toHaveBeenCalledWith("gpt-5-mini", "high");
  });
});
