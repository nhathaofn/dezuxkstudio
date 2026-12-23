// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render } from "@testing-library/react";

import { AgentDrawer } from "./AgentDrawer";
import { useAgentDrawerStore } from "./useAgentDrawerStore";
import { useAgentStore } from "./useAgentStore";
import { useConnectionStore } from "../connection/useConnectionStore";

describe("AgentDrawer pointer resize cleanup", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    useAgentDrawerStore.setState({ panelOpen: false, panelWidth: 420 });
    useAgentStore.setState({ providers: [] });
  });

  it("cleans up window pointer listeners when unmounted mid-resize drag", () => {
    useConnectionStore.setState({ status: "idle" });
    useAgentDrawerStore.setState({ panelOpen: true, panelWidth: 420, activeTab: "connections" });
    const removeSpy = vi.spyOn(window, "removeEventListener");

    const { container, unmount } = render(<AgentDrawer />);
    const handle = container.querySelector(".agent-drawer__resizer") as HTMLElement;
    expect(handle).toBeTruthy();

    fireEvent.pointerDown(handle, { clientX: 500 });
    fireEvent(window, new MouseEvent("pointermove", { clientX: 460 }));
    expect(useAgentDrawerStore.getState().panelWidth).toBeGreaterThanOrEqual(420);

    const widthBeforeUnmount = useAgentDrawerStore.getState().panelWidth;
    unmount();

    expect(removeSpy).toHaveBeenCalledWith("pointermove", expect.any(Function));
    expect(removeSpy).toHaveBeenCalledWith("pointerup", expect.any(Function));
    expect(removeSpy).toHaveBeenCalledWith("pointercancel", expect.any(Function));

    fireEvent(window, new MouseEvent("pointermove", { clientX: 300 }));
    expect(useAgentDrawerStore.getState().panelWidth).toBe(widthBeforeUnmount);
  });

  it("renders compact Agent Drawer header title and wrappable billing badges", () => {
    useConnectionStore.setState({ status: "connected" });
    useAgentDrawerStore.setState({ panelOpen: true, panelWidth: 360, activeTab: "chat" });
    useAgentStore.setState({
      providers: [
        {
          id: "antigravity",
          name: "Google Antigravity",
          executable: "agy",
          resolved_path: "/usr/bin/agy",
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
          models: [],
          current_model: "",
          selected_model: "",
          selected_effort: "",
          revision: 1,
          installing: false,
          install_percent: 0,
          compatible_providers: [],
        },
      ],
    });

    const { container, unmount } = render(<AgentDrawer />);
    const titleEl = container.querySelector(".agent-drawer__brand .agent-drawer__title");
    const badgesWrap = container.querySelector(".agent-drawer__badges");
    expect(titleEl?.textContent).toBe("AI Agent");
    expect(badgesWrap?.textContent).toContain("Google Antigravity");
    expect(badgesWrap?.textContent).toContain("OAuth");
    expect(badgesWrap?.textContent).not.toContain("OAuth / Subscription");
    expect(badgesWrap?.querySelector('[title="OAuth / Subscription"]')).toBeTruthy();
    unmount();
  });
});
