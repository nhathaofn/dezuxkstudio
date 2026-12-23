// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Actions, NodeTypes, type EditorProjectSnapshot } from "../../contracts/generated";
import { rtClient } from "../../lib/rtClient";
import { useAgentDrawerStore } from "../agent/useAgentDrawerStore";
import { useAgentStore } from "../agent/useAgentStore";
import { useNodeSpecsStore } from "../workflow/useNodeSpecs";
import { Profiler } from "react";
import { PreviewCanvasGizmo } from "./components/PreviewCanvasGizmo";
import { SingleClipInspector } from "./components/SingleClipInspector";
import { DeferredRangeField } from "./components/InspectorFields";
import { EditorWorkspace } from "./components/EditorWorkspace";
import { editorClock } from "./engine/editorClock";
import { useEditorStore } from "./useEditorStore";

function buildSnapshot(): EditorProjectSnapshot {
  return {
    record: {
      id: "ed-dom-1",
      slug: "ed-dom-1",
      title: "DOM Test Edit",
      root_dir: "C:/workspace/editor/ed-dom-1",
      width: 1920,
      height: 1080,
      fps: 30,
      duration_ms: 5000,
      created_at: 1000,
      updated_at: 1000,
    },
    document: {
      schema_version: 1,
      revision: 3,
      width: 1920,
      height: 1080,
      fps: 30,
      media_bin: [],
      tracks: [
        {
          id: "v1",
          kind: "video",
          name: "V1",
          clips: [
            {
              id: "clip-1",
              track_id: "v1",
              kind: "solid",
              name: "Intro",
              start_ms: 0,
              duration_ms: 2000,
              solid_color: "#112233",
            },
            {
              id: "clip-2",
              track_id: "v1",
              kind: "solid",
              name: "Main",
              start_ms: 2000,
              duration_ms: 3000,
              solid_color: "#223344",
            },
          ],
        },
        {
          id: "a1",
          kind: "audio",
          name: "A1",
          clips: [],
        },
      ],
      markers: [],
      updated_at: 1000,
    },
    can_undo: true,
    can_redo: false,
    undo_label: "Add clip",
  };
}

const origSendPrompt = useAgentStore.getState().sendPrompt;

describe("EditorWorkspace DOM behavior", () => {
  it("profiles clock subscriptions during playback and paused edits", () => {
    const doc = buildSnapshot().document;
    const track = doc.tracks[0],
      clip = track.clips[0];
    for (const mode of ["static", "keyframed", "paused", "disabled", "no-selection"]) {
      const selected = mode !== "no-selection";
      const playing = mode === "static" || mode === "keyframed";
      useEditorStore.setState({ selectedClipIds: selected ? [clip.id] : [], playing });
      const counts: Record<string, number> = { inspector: 0, gizmo: 0 };
      const ms: Record<string, number> = { inspector: 0, gizmo: 0 };
      const record = (id: string, phase: string, cost: number) => {
        if (phase !== "mount") {
          counts[id]++;
          ms[id] += cost;
        }
      };
      const view = render(
        <>
          <Profiler id="gizmo" onRender={record}>
            <PreviewCanvasGizmo
              doc={doc}
              enabled={mode !== "disabled"}
              frameRef={{ current: null }}
            />
          </Profiler>
          {selected && (
            <Profiler id="inspector" onRender={record}>
              <SingleClipInspector
                clip={
                  mode === "keyframed"
                    ? {
                        ...clip,
                        keyframes: [
                          {
                            property: "opacity",
                            points: [
                              { time_ms: 0, value: 0 },
                              { time_ms: 1500, value: 1 },
                            ],
                          },
                        ],
                      }
                    : clip
                }
                track={track}
                doc={doc}
              />
            </Profiler>
          )}
        </>
      );
      for (let n = 1; n <= 30; n++)
        act(() => editorClock.setPlayheadMs(n * 40, { fromStore: true }));
      console.log(mode, counts, ms);
      if (mode === "static") expect.soft(counts.inspector).toBe(0);
      if (mode === "keyframed") expect.soft(counts.inspector).toBeGreaterThan(0);
      if (mode === "paused") expect.soft(counts.gizmo).toBeGreaterThan(0);
      else expect.soft(counts.gizmo).toBe(0);
      view.unmount();
    }
  });
  it("cancels slider override on unmount", () => {
    const cancel = vi.fn();
    const view = render(
      <DeferredRangeField
        labelText="test slider"
        formatValue={String}
        value={1}
        min={0}
        max={10}
        resetKey="test"
        onCommit={vi.fn()}
        onCancelLive={cancel}
      />
    );
    fireEvent.change(view.getByRole("slider"), { target: { value: "4" } });
    view.unmount();
    expect(cancel).toHaveBeenCalledOnce();
  });
  beforeEach(() => {
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
    useNodeSpecsStore.setState({ specs: [], loading: false, error: null });
    useAgentDrawerStore.setState({
      panelOpen: false,
      activeTab: "connections",
      chatView: "history",
    });
    useAgentStore.setState({
      prompt: "",
      sending: false,
      sendPrompt: origSendPrompt,
    });
    useEditorStore.setState({
      activeProjectId: "ed-dom-1",
      snapshot: buildSnapshot(),
      selectedClipIds: [],
      selectedTrackId: null,
      agentHighlightedClipIds: [],
      agentPresence: null,
      lastAgentBanner: null,
      inspectorTab: "basic",
      gizmoEnabled: true,
      searchQuery: "",
      searchHits: null,
      playheadMs: 1200,
      playing: false,
      shuttleRate: 1,
      toolMode: "select",
      saving: false,
      exporting: false,
      lastExportResult: null,
      reframeGuide: { enabled: false, aspectRatio: "source", x: 0.5, y: 0.5 },
      error: null,
    });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    useEditorStore.getState().clearTransientState();
    useAgentStore.setState({
      prompt: "",
      sending: false,
      sendPrompt: origSendPrompt,
    });
    useEditorStore.setState({
      activeProjectId: null,
      snapshot: null,
      selectedClipIds: [],
      selectedTrackId: null,
      agentHighlightedClipIds: [],
      agentPresence: null,
      lastAgentBanner: null,
      inspectorTab: "basic",
      gizmoEnabled: true,
      playheadMs: 0,
      playing: false,
      shuttleRate: 1,
      toolMode: "select",
      saving: false,
      exporting: false,
      lastExportResult: null,
      reframeGuide: { enabled: false, aspectRatio: "source", x: 0.5, y: 0.5 },
      error: null,
    });
  });

  it("mounts only nearby timeline clips and keeps selection across scroll", () => {
    const snapshot = buildSnapshot();
    const tr = snapshot.document.tracks[0];
    const source = tr.clips[0];
    tr.clips = Array.from({ length: 1000 }, (_, i) => ({
      ...source,
      id: "block-" + i,
      start_ms: i * 1000,
      duration_ms: 1000,
    }));
    snapshot.record.duration_ms = 1_000_000;
    const oldScale = useEditorStore.getState().pxPerSec;
    useEditorStore.setState({ snapshot, pxPerSec: 100, selectedClipIds: ["block-0"] });
    const { container, unmount } = render(<EditorWorkspace />);
    const lanes = container.querySelector<HTMLDivElement>(".editor-lanes-scroll")!;
    expect(lanes.querySelectorAll("[data-clip-id]").length).toBeLessThan(40);
    expect(lanes.querySelector('[data-clip-id="block-0"]')).toBeTruthy();
    expect(lanes.querySelector('[data-clip-id="block-500"]')).toBeNull();
    fireEvent.scroll(lanes, { target: { scrollLeft: 50000 } });
    expect(lanes.querySelector('[data-clip-id="block-0"]')).toBeNull();
    expect(lanes.querySelector('[data-clip-id="block-500"]')).toBeTruthy();
    expect(useEditorStore.getState().selectedClipIds).toEqual(["block-0"]);
    fireEvent.scroll(lanes, { target: { scrollLeft: 0 } });
    expect(lanes.querySelector('[data-clip-id="block-0"]')).toBeTruthy();
    unmount();
    useEditorStore.setState({ pxPerSec: oldScale });
  });

  it("switches ContextInspector from Sequence to Clip Inspector when a clip is selected", () => {
    const { container, queryByDisplayValue, getByDisplayValue } = render(<EditorWorkspace />);

    const inspector = container.querySelector("aside.editor-inspector");
    expect(inspector).toBeTruthy();
    const sequenceTitle = inspector?.querySelector(".editor-pane__title")?.textContent ?? "";
    expect(sequenceTitle.length).toBeGreaterThan(0);
    expect(queryByDisplayValue("Intro")).toBeNull();

    act(() => {
      useEditorStore.setState({ selectedClipIds: ["clip-1"], selectedTrackId: "v1" });
    });

    const clipInspector = container.querySelector("aside.editor-inspector");
    const clipTitle = clipInspector?.querySelector(".editor-pane__title")?.textContent ?? "";
    expect(clipTitle).not.toBe(sequenceTitle);
    expect(getByDisplayValue("Intro")).toBeTruthy();
  });

  it("opens MagicPopover, suggests @playhead and @clip-1, and inserts selected mention", () => {
    const { container } = render(<EditorWorkspace />);

    const pill = container.querySelector(".editor-magic-pill") as HTMLButtonElement;
    expect(pill).toBeTruthy();
    fireEvent.click(pill);

    const popover = container.querySelector("form.editor-magic-popover");
    expect(popover).toBeTruthy();

    const textarea = container.querySelector(
      "textarea.editor-magic-popover__input"
    ) as HTMLTextAreaElement;
    expect(textarea).toBeTruthy();

    fireEvent.change(textarea, { target: { value: "Trim @" } });

    const mentionsList = container.querySelector(".editor-magic-mentions");
    expect(mentionsList).toBeTruthy();
    expect(mentionsList?.textContent).toContain("@playhead");
    expect(mentionsList?.textContent).toContain("clip-1");

    const mentionButtons = Array.from(
      container.querySelectorAll<HTMLButtonElement>(".editor-magic-mention-item")
    );
    const clipBtn = mentionButtons.find((btn) => btn.textContent?.includes("clip-1"));
    expect(clipBtn).toBeTruthy();
    fireEvent.click(clipBtn!);

    expect(textarea.value).toContain("@clip-1");
  });

  it("MagicPopover handleSend formats editor context, opens AgentDrawer, and invokes useAgentStore.sendPrompt", async () => {
    const sendPromptMock = vi.fn().mockResolvedValue(undefined);
    useAgentStore.setState({ sendPrompt: sendPromptMock });
    useEditorStore.setState({
      selectedClipIds: ["clip-1", "clip-2"],
      playheadMs: 1200,
    });

    const { container } = render(<EditorWorkspace />);

    const pill = container.querySelector(".editor-magic-pill") as HTMLButtonElement;
    fireEvent.click(pill);

    const form = container.querySelector("form.editor-magic-popover") as HTMLFormElement;
    const textarea = container.querySelector(
      "textarea.editor-magic-popover__input"
    ) as HTMLTextAreaElement;

    // Whitespace-only input does not submit.
    fireEvent.change(textarea, { target: { value: "   " } });
    fireEvent.submit(form);
    expect(sendPromptMock).not.toHaveBeenCalled();

    fireEvent.change(textarea, { target: { value: "Trim intro cleanly" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(sendPromptMock).toHaveBeenCalledTimes(1);
    });

    const drawer = useAgentDrawerStore.getState();
    expect(drawer.panelOpen).toBe(true);
    expect(drawer.activeTab).toBe("chat");
    expect(drawer.chatView).toBe("chat");

    expect(useAgentStore.getState().prompt).toBe(
      'Trim intro cleanly\n\n[Video Editor Context: project_id=ed-dom-1, revision=3, playhead_ms=1200 (00:00:01:06), selected_clip_ids=clip-1,clip-2]\n(Use editor_* MCP tools directly on project_id="ed-dom-1".)'
    );
    expect(container.querySelector("form.editor-magic-popover")).toBeNull();
  });

  it("applies agent-highlight class only to highlighted clips and dispatches EDITOR_UNDO / EDITOR_REDO with expected_revision", async () => {
    const snap = buildSnapshot();
    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_UNDO) {
        return Promise.resolve({
          ...snap,
          document: { ...snap.document, revision: 4 },
          can_undo: false,
          can_redo: true,
          redo_label: "Add clip",
        }) as never;
      }
      if (action === Actions.EDITOR_REDO) {
        return Promise.resolve({
          ...snap,
          document: { ...snap.document, revision: 5 },
          can_undo: true,
          can_redo: false,
        }) as never;
      }
      return Promise.resolve(snap) as never;
    });

    const { container } = render(<EditorWorkspace />);

    act(() => {
      useEditorStore.setState({ agentHighlightedClipIds: ["clip-2"] });
    });

    const clip1El = container.querySelector('[data-clip-id="clip-1"]');
    const clip2El = container.querySelector('[data-clip-id="clip-2"]');
    expect(clip1El).toBeTruthy();
    expect(clip2El).toBeTruthy();
    expect(clip1El?.classList.contains("editor-clip--agent-highlight")).toBe(false);
    expect(clip2El?.classList.contains("editor-clip--agent-highlight")).toBe(true);

    const topButtons = container.querySelectorAll<HTMLButtonElement>(
      ".editor-topbar__right button"
    );
    const undoBtn = topButtons[0];
    const redoBtn = topButtons[1];
    expect(undoBtn).toBeTruthy();
    expect(redoBtn).toBeTruthy();
    expect(undoBtn.disabled).toBe(false);
    expect(redoBtn.disabled).toBe(true);

    fireEvent.click(undoBtn);

    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(Actions.EDITOR_UNDO, {
        project_id: snap.record.id,
        origin: "user",
        expected_revision: 3,
      });
    });

    await waitFor(() => {
      expect(redoBtn.disabled).toBe(false);
    });

    fireEvent.click(redoBtn);

    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(Actions.EDITOR_REDO, {
        project_id: snap.record.id,
        origin: "user",
        expected_revision: 4,
      });
    });
  });

  it("blocks global window shortcuts when ShortcutsDialog or ExportDialog is open", () => {
    const requestSpy = vi.spyOn(rtClient, "request").mockResolvedValue({ encoders: [] } as never);
    useEditorStore.setState({ selectedClipIds: ["clip-1"] });

    const { container } = render(<EditorWorkspace />);

    // Baseline: shortcuts work when no modal is open.
    fireEvent.keyDown(window, { key: " " });
    expect(useEditorStore.getState().playing).toBe(true);
    fireEvent.keyDown(window, { key: "c" });
    expect(useEditorStore.getState().toolMode).toBe("razor");

    // Open ShortcutsDialog -> global shortcuts must be blocked.
    const shortcutsBtn = container.querySelector(
      '.editor-topbar__right button[aria-label="Keyboard Shortcuts"]'
    ) as HTMLButtonElement | null;
    expect(shortcutsBtn).toBeTruthy();
    fireEvent.click(shortcutsBtn!);
    expect(container.querySelector('[role="dialog"][aria-modal="true"]')).toBeTruthy();

    fireEvent.keyDown(window, { key: " " });
    fireEvent.keyDown(window, { key: "v" });
    fireEvent.keyDown(window, { key: "Delete" });
    expect(useEditorStore.getState().playing).toBe(true);
    expect(useEditorStore.getState().toolMode).toBe("razor");
    expect(requestSpy).not.toHaveBeenCalledWith(Actions.EDITOR_APPLY_OPS, expect.anything());

    // Escape closes ShortcutsDialog -> shortcuts resume.
    fireEvent.keyDown(window, { key: "Escape" });
    expect(container.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull();

    // Open ExportDialog -> global shortcuts must also be blocked.
    const exportBtn = Array.from(container.querySelectorAll(".editor-topbar__right button")).find(
      (b) => /export|xuất/i.test(b.textContent ?? "")
    ) as HTMLButtonElement | undefined;
    expect(exportBtn).toBeTruthy();
    fireEvent.click(exportBtn!);
    expect(container.querySelector(".editor-modal")).toBeTruthy();

    fireEvent.keyDown(window, { key: " " });
    fireEvent.keyDown(window, { key: "v" });
    fireEvent.keyDown(window, { key: "j" });
    fireEvent.keyDown(window, { key: "Delete" });
    expect(useEditorStore.getState().playing).toBe(true);
    expect(useEditorStore.getState().toolMode).toBe("razor");
    expect(useEditorStore.getState().shuttleRate).toBe(1);
    expect(requestSpy).not.toHaveBeenCalledWith(Actions.EDITOR_APPLY_OPS, expect.anything());
  });

  it("renders beat grid, captions track, Grade/Transform inspector, Smart Search, and Reframe/Loudness export", async () => {
    const snap = buildSnapshot();
    snap.document.media_bin = [
      {
        id: "m-1",
        media_path: "C:/workspace/clip.mp4",
        name: "rooftop_neon.mp4",
        kind: "video",
        duration_ms: 5000,
        has_audio: true,
        beats_ready: true,
        transcript_ready: true,
        bpm: 120,
        scene_tags: ["cyberpunk", "night"],
      },
    ];
    snap.document.tracks[0].clips[0] = {
      ...snap.document.tracks[0].clips[0],
      kind: "video",
      media_id: "m-1",
      media_path: "C:/workspace/clip.mp4",
      fade_in_ms: 400,
      transition_in: { kind: "dissolve", duration_ms: 500 },
    };
    snap.document.captions = {
      enabled: true,
      blocks: [{ id: "cap-1", start_ms: 200, end_ms: 1800, text: "Neon rooftop cut" }],
    };

    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_SEARCH_MEDIA) {
        return Promise.resolve({
          hits: [
            {
              media_id: "m-1",
              name: "rooftop_neon.mp4",
              match_fields: ["transcript"],
              transcript_matches: [
                { block_id: "cap-1", start_ms: 500, end_ms: 1500, text: "Neon rooftop cut" },
              ],
            },
          ],
        }) as never;
      }
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_EXPORT) {
        return Promise.resolve({
          output_path: "out.mp4",
          encoder_used: "libx264",
          width: 1080,
          height: 1920,
          duration_sec: 5,
        }) as never;
      }
      return Promise.resolve(snap) as never;
    });

    act(() => {
      useEditorStore.setState({
        snapshot: snap,
        analysisByMedia: {
          "m-1": {
            beats: {
              bpm: 120,
              confidence: 0.9,
              duration_ms: 5000,
              beats_ms: [500, 1000, 1500],
              bars_ms: [500],
            },
          },
        },
      });
    });

    const { container } = render(<EditorWorkspace />);

    // Beat grid lines, Fade overlay, Transition badge & Captions track row render
    expect(container.querySelectorAll(".editor-beat-line").length).toBeGreaterThanOrEqual(3);
    expect(container.querySelector(".editor-clip__fade--in")).toBeTruthy();
    expect(container.querySelector(".editor-clip__trans-badge")).toBeTruthy();
    const capBlock = container.querySelector(".editor-clip--caption") as HTMLElement;
    expect(capBlock).toBeTruthy();
    fireEvent.click(capBlock);
    expect(container.querySelector(".editor-inspector .editor-badge")?.textContent).toBe("STT");

    // Select video clip -> switch to Speed tab -> speed ramp SVG curve renders
    act(() => {
      useEditorStore.getState().selectClips(["clip-1"], "v1");
    });
    const speedTabBtn = container.querySelector(
      '[data-testid="inspector-tabs"] [data-tab="speed"]'
    ) as HTMLButtonElement;
    expect(speedTabBtn).toBeTruthy();
    fireEvent.click(speedTabBtn);
    expect(container.querySelector(".editor-inspector__svg")).toBeTruthy();

    // Smart search in Media Library triggers EDITOR_SEARCH_MEDIA and renders clickable timestamp pill
    const searchInput = container.querySelector(
      '.editor-media-list input[type="search"]'
    ) as HTMLInputElement;
    expect(searchInput).toBeTruthy();
    fireEvent.change(searchInput, { target: { value: "Neon" } });
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(Actions.EDITOR_SEARCH_MEDIA, {
        project_id: snap.record.id,
        query: "Neon",
      });
    });
    await waitFor(() => {
      expect(container.querySelector(".editor-tag--clickable")?.textContent).toBe("0.5s");
    });

    // Open Export dialog, choose 9:16 + youtube, submit & verify Reframe / Loudness / InOut / Overwrite payload
    const exportBtn = Array.from(container.querySelectorAll(".editor-topbar__right button")).find(
      (b) => /export|xuất/i.test(b.textContent ?? "")
    ) as HTMLButtonElement | undefined;
    expect(exportBtn).toBeTruthy();
    fireEvent.click(exportBtn!);
    const modal = container.querySelector(".editor-modal");
    expect(modal).toBeTruthy();
    const selects = modal!.querySelectorAll("select");
    // Selects order in modal: encoder [0], quality [1], resolution [2], fps [3], aspectRatio [4], loudness [5]
    fireEvent.change(selects[4], { target: { value: "9:16" } });
    fireEvent.change(selects[5], { target: { value: "youtube" } });
    expect(container.querySelector(".editor-reframe-overlay")).toBeTruthy();
    fireEvent.submit(modal!.querySelector("form")!);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_EXPORT,
        expect.objectContaining({
          aspect_ratio: "9:16",
          loudness_target: "youtube",
          use_in_out_range: false,
          reframe_x: 0,
          reframe_y: 0,
          overwrite: false,
        }),
        expect.anything()
      );
    });
  });

  it("toggles In/Out range, overwrite, and reframe guide controls mapping [0..100]% to [-1..1]", async () => {
    const snap = buildSnapshot();
    snap.document.in_point_ms = 500;
    snap.document.out_point_ms = 3500;
    useEditorStore.setState({ snapshot: snap });

    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_EXPORT) {
        return Promise.resolve({
          output_path: "out.mp4",
          encoder_used: "libx264",
          width: 1080,
          height: 1920,
          duration_sec: 3,
        }) as never;
      }
      return Promise.resolve(snap) as never;
    });

    const { container } = render(<EditorWorkspace />);

    const exportBtn = Array.from(container.querySelectorAll(".editor-topbar__right button")).find(
      (b) => /export|xuất/i.test(b.textContent ?? "")
    ) as HTMLButtonElement;
    fireEvent.click(exportBtn);

    const modal = container.querySelector(".editor-modal")!;
    const aspectSelect = modal.querySelectorAll("select")[4];
    fireEvent.change(aspectSelect, { target: { value: "9:16" } });
    expect(container.querySelector(".editor-reframe-overlay")).toBeTruthy();

    // Checkboxes inside ExportDialog when 9:16 + In/Out exist:
    // [0] Show interactive reframe guide, [1] Export In/Out range only, [2] Overwrite existing file
    const checkboxes = modal.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    expect(checkboxes).toHaveLength(3);
    expect(checkboxes[0].checked).toBe(true);
    expect(checkboxes[1].checked).toBe(true);
    expect(checkboxes[2].checked).toBe(false);

    // Toggle interactive reframe guide off and back on.
    fireEvent.click(checkboxes[0]);
    expect(container.querySelector(".editor-reframe-overlay")).toBeNull();
    fireEvent.click(checkboxes[0]);
    expect(container.querySelector(".editor-reframe-overlay")).toBeTruthy();

    // Adjust Focus X / Focus Y sliders (75% -> 0.5, 25% -> -0.5) and enable overwrite.
    const sliders = modal.querySelectorAll<HTMLInputElement>('input[type="range"]');
    expect(sliders).toHaveLength(2);
    fireEvent.change(sliders[0], { target: { value: "75" } });
    fireEvent.change(sliders[1], { target: { value: "25" } });
    fireEvent.click(checkboxes[2]);

    expect(useEditorStore.getState().reframeGuide).toEqual({
      enabled: true,
      aspectRatio: "9:16",
      x: 0.75,
      y: 0.25,
    });

    fireEvent.submit(modal.querySelector("form")!);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_EXPORT,
        expect.objectContaining({
          aspect_ratio: "9:16",
          reframe_x: 0.5,
          reframe_y: -0.5,
          use_in_out_range: true,
          in_point_ms: 500,
          out_point_ms: 3500,
          overwrite: true,
        }),
        expect.anything()
      );
    });

    // Uncheck In/Out range and push sliders to extremes [0, 100] -> [-1, 1].
    fireEvent.click(checkboxes[1]);
    fireEvent.change(sliders[0], { target: { value: "0" } });
    fireEvent.change(sliders[1], { target: { value: "100" } });

    fireEvent.submit(modal.querySelector("form")!);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_EXPORT,
        expect.objectContaining({
          aspect_ratio: "9:16",
          reframe_x: -1,
          reframe_y: 1,
          use_in_out_range: false,
          overwrite: true,
        }),
        expect.anything()
      );
    });
    const lastExportCall = [...requestSpy.mock.calls]
      .reverse()
      .find(([action]) => action === Actions.EDITOR_EXPORT);
    expect(lastExportCall?.[1]).not.toHaveProperty("in_point_ms");
    expect(lastExportCall?.[1]).not.toHaveProperty("out_point_ms");

    // Closing dialog disables reframe guide overlay.
    fireEvent.keyDown(window, { key: "Escape" });
    expect(useEditorStore.getState().reframeGuide.enabled).toBe(false);
    expect(container.querySelector(".editor-reframe-overlay")).toBeNull();
  });

  it("supports Editroom 2-col media grid/list toggle, 3-way color wheels live preview, ruler drag scrub, and cross-track clip move", async () => {
    const snap = buildSnapshot();
    snap.document.tracks.unshift({
      id: "v2",
      kind: "video",
      name: "V2",
      clips: [],
    });
    snap.document.tracks[1].clips[0] = {
      ...snap.document.tracks[1].clips[0],
      kind: "video",
      media_id: "m-1",
      media_path: "C:/workspace/clip.mp4",
    };
    snap.document.media_bin = [
      {
        id: "m-1",
        media_path: "C:/workspace/clip.mp4",
        name: "nyc-trip-1.mp4",
        kind: "video",
        duration_ms: 5000,
        has_audio: true,
      },
    ];
    useEditorStore.setState({ snapshot: snap, selectedClipIds: ["clip-1"], selectedTrackId: "v1" });

    const requestSpy = vi.spyOn(rtClient, "request").mockResolvedValue(snap as never);
    const { container } = render(<EditorWorkspace />);

    // 1. Media Library defaults to 2-column thumbnail grid and switches to detailed list mode cleanly.
    expect(container.querySelector(".editor-media-grid .editor-media-tile")).toBeTruthy();
    const listToggleBtn = container.querySelector(
      'button[aria-label="List view"]'
    ) as HTMLButtonElement | null;
    expect(listToggleBtn).toBeTruthy();
    fireEvent.click(listToggleBtn!);
    expect(container.querySelector(".editor-media-card")).toBeTruthy();

    // 2. ContextInspector Color tab shows Editroom 3-way Color Wheels with live preview override.
    const colorTabBtn = container.querySelector(
      '[data-testid="inspector-tabs"] [data-tab="color"]'
    ) as HTMLButtonElement;
    expect(colorTabBtn).toBeTruthy();
    fireEvent.click(colorTabBtn);
    const wheels = container.querySelectorAll<HTMLElement>('.editor-wheels-row [role="slider"]');
    expect(wheels).toHaveLength(3);
    vi.spyOn(wheels[0], "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 68,
      height: 68,
      right: 68,
      bottom: 68,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.pointerDown(wheels[0], { clientX: 51, clientY: 17 });
    expect(editorClock.getClipOverride("clip-1")?.grade).toBeTruthy();
    fireEvent.pointerUp(window);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: expect.arrayContaining([
            expect.objectContaining({ op: "update_clip", clip_id: "clip-1" }),
          ]),
        })
      );
    });

    // 3. Ruler click-and-drag smoothly updates editorClock playheadMs and commits on mouseup.
    const ruler = container.querySelector(".editor-ruler") as HTMLDivElement;
    const lanesScroller = container.querySelector(".editor-lanes-scroll") as HTMLDivElement;
    vi.spyOn(lanesScroller, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 800,
      height: 200,
      right: 800,
      bottom: 200,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.mouseDown(ruler, { clientX: 80 });
    expect(editorClock.getPlayheadMs()).toBe(1000);
    fireEvent.mouseMove(window, { clientX: 240 });
    expect(editorClock.getPlayheadMs()).toBe(3000);
    fireEvent.mouseUp(window, { clientX: 240 });
    expect(useEditorStore.getState().playheadMs).toBe(3000);

    // 4. Cross-track drag from v1 clip to v2 lane sends target_track_id in move_clip op.
    const v2Lane = container.querySelector('.editor-track-lane[data-track-id="v2"]') as HTMLElement;
    expect(v2Lane).toBeTruthy();
    vi.spyOn(v2Lane, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 100,
      width: 800,
      height: 64,
      right: 800,
      bottom: 164,
      x: 0,
      y: 100,
      toJSON: () => ({}),
    });
    requestSpy.mockClear();
    const clipEl = container.querySelector('[data-clip-id="clip-1"]') as HTMLElement;
    fireEvent.mouseDown(clipEl, { clientX: 100, clientY: 200 });
    for (let x = 120; x <= 180; x++) fireEvent.mouseMove(window, { clientX: x, clientY: 130 });
    fireEvent.mouseUp(window);
    expect(vi.mocked(v2Lane.getBoundingClientRect).mock.calls.length).toBeLessThanOrEqual(2);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            expect.objectContaining({
              op: "move_clip",
              clip_id: "clip-1",
              target_track_id: "v2",
            }),
          ],
        })
      );
    });
  });

  it("opens Command Palette with Ctrl+P, filters commands, and launches Export dialog", () => {
    const { container } = render(<EditorWorkspace />);

    fireEvent.keyDown(window, { key: "p", ctrlKey: true });
    const palette = container.querySelector('[data-testid="command-palette"]');
    expect(palette).toBeTruthy();

    const search = palette!.querySelector("input") as HTMLInputElement;
    fireEvent.change(search, { target: { value: "Export" } });
    const options = palette!.querySelectorAll('[role="option"]');
    expect(options.length).toBeGreaterThanOrEqual(1);
    expect(options[0].textContent).toMatch(/export/i);

    fireEvent.keyDown(window, { key: "Enter" });
    expect(container.querySelector('[data-testid="command-palette"]')).toBeNull();
    expect(container.querySelector(".editor-modal")).toBeTruthy();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(container.querySelector(".editor-modal")).toBeNull();

    // Opening via Ctrl+P again and closing with Escape
    fireEvent.keyDown(window, { key: "p", ctrlKey: true });
    expect(container.querySelector('[data-testid="command-palette"]')).toBeTruthy();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(container.querySelector('[data-testid="command-palette"]')).toBeNull();
  });

  it("reads Format and Upscale dynamically in ExportDialog, auto-syncs filename extension, and disables video options for audio-only", async () => {
    const snap = buildSnapshot();
    useEditorStore.setState({ snapshot: snap });
    useNodeSpecsStore.setState({
      specs: [
        {
          type: NodeTypes.EDITOR_EXPORT,
          provider: "editor",
          label: "Export",
          description: "Export",
          inputs: [],
          outputs: [],
          params: [
            {
              name: "format",
              label: "Format",
              kind: "select",
              options: ["mp4_h264", "webm_vp9", "mov_prores", "audio_mp3", "audio_wav"],
              default: "mp4_h264",
            },
            {
              name: "upscale",
              label: "Upscale",
              kind: "select",
              options: ["none", "1080p", "4k"],
              default: "none",
            },
          ],
        },
      ],
    });

    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_EXPORT) {
        return Promise.resolve({
          output_path: "ed-dom-1.mp3",
          encoder_used: "libmp3lame",
          width: 0,
          height: 0,
          duration_sec: 5,
        }) as never;
      }
      return Promise.resolve(snap) as never;
    });

    const { container } = render(<EditorWorkspace />);
    const exportBtn = Array.from(container.querySelectorAll(".editor-topbar__right button")).find(
      (b) => /export|xuất/i.test(b.textContent ?? "")
    ) as HTMLButtonElement;
    fireEvent.click(exportBtn);

    const modal = container.querySelector(".editor-modal")!;
    const selects = modal.querySelectorAll<HTMLSelectElement>("select");
    expect(selects.length).toBeGreaterThanOrEqual(8);
    expect(selects[6].options).toHaveLength(5);
    expect(selects[7].options).toHaveLength(3);

    fireEvent.change(selects[6], { target: { value: "audio_mp3" } });
    const nameInput = modal.querySelector('input[type="text"]') as HTMLInputElement;
    expect(nameInput.value).toBe("ed-dom-1.mp3");
    expect(selects[0].disabled).toBe(true);
    expect(selects[2].disabled).toBe(true);
    expect(selects[3].disabled).toBe(true);
    expect(selects[4].disabled).toBe(true);
    expect(selects[7].disabled).toBe(true);

    fireEvent.submit(modal.querySelector("form")!);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_EXPORT,
        expect.objectContaining({
          format: "audio_mp3",
          output_name: "ed-dom-1.mp3",
        }),
        expect.anything()
      );
    });
  });

  it("supports Ctrl+Click multi-clip selection and Batch Inspector actions", async () => {
    const snap = buildSnapshot();
    snap.document.tracks[0].clips[0] = {
      ...snap.document.tracks[0].clips[0],
      kind: "video",
      media_path: "C:/workspace/a.mp4",
    };
    snap.document.tracks[0].clips[1] = {
      ...snap.document.tracks[0].clips[1],
      kind: "video",
      media_path: "C:/workspace/b.mp4",
    };
    useEditorStore.setState({ snapshot: snap, selectedClipIds: ["clip-1"], selectedTrackId: "v1" });
    const requestSpy = vi.spyOn(rtClient, "request").mockResolvedValue(snap as never);

    const { container } = render(<EditorWorkspace />);
    const clip2El = container.querySelector('[data-clip-id="clip-2"]') as HTMLElement;
    expect(clip2El).toBeTruthy();

    fireEvent.mouseDown(clip2El, { ctrlKey: true });
    expect(useEditorStore.getState().selectedClipIds).toEqual(["clip-1", "clip-2"]);

    const batchInspector = container.querySelector('[data-testid="batch-inspector"]');
    expect(batchInspector).toBeTruthy();
    expect(batchInspector!.textContent).toContain("2 selected");

    const muteBtn = Array.from(batchInspector!.querySelectorAll("button")).find((b) =>
      /mute all/i.test(b.textContent ?? "")
    ) as HTMLButtonElement | undefined;
    expect(muteBtn).toBeTruthy();
    fireEvent.click(muteBtn!);

    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: expect.arrayContaining([
            expect.objectContaining({ op: "update_clip", clip_id: "clip-1", muted: true }),
            expect.objectContaining({ op: "update_clip", clip_id: "clip-2", muted: true }),
          ]),
        })
      );
    });
  });

  it("filters Media Library by virtual folders, creates a folder inline, and scrubs filmstrip tiles on hover", () => {
    const snap = buildSnapshot();
    snap.document.media_bin = [
      {
        id: "m-1",
        media_path: "C:/workspace/broll.mp4",
        name: "broll_shot.mp4",
        kind: "video",
        folder: "B-Roll",
        duration_ms: 4000,
        filmstrip_cols: 4,
        filmstrip_rows: 1,
      },
      {
        id: "m-2",
        media_path: "C:/workspace/intro.mp4",
        name: "intro_talking.mp4",
        kind: "video",
        duration_ms: 3000,
      },
    ];
    snap.cache_urls = {
      "m-1": { filmstrip_url: "/api/media/strip_m1.jpg" },
    };
    useEditorStore.setState({ snapshot: snap });

    const { container } = render(<EditorWorkspace />);
    const folderBar = container.querySelector('[data-testid="media-folder-bar"]');
    expect(folderBar).toBeTruthy();
    expect(folderBar!.textContent).toContain("B-Roll");

    // Initially All shows both tiles
    expect(container.querySelectorAll(".editor-media-tile")).toHaveLength(2);

    // Filter to B-Roll
    const bRollBtn = Array.from(folderBar!.querySelectorAll("button")).find(
      (b) => b.textContent === "B-Roll"
    ) as HTMLButtonElement;
    fireEvent.click(bRollBtn);
    expect(container.querySelectorAll(".editor-media-tile")).toHaveLength(1);

    // Create a new folder inline
    const addFolderBtn = Array.from(folderBar!.querySelectorAll("button")).find((b) =>
      /\+ folder/i.test(b.textContent ?? "")
    ) as HTMLButtonElement;
    fireEvent.click(addFolderBtn);
    const folderInput = folderBar!.querySelector("input") as HTMLInputElement;
    fireEvent.change(folderInput, { target: { value: "Interviews" } });
    fireEvent.submit(folderInput.closest("form")!);
    expect(folderBar!.textContent).toContain("Interviews");
    expect(container.querySelectorAll(".editor-media-tile")).toHaveLength(0);

    // Switch back to All and test filmstrip hover-scrub on m-1
    const allBtn = Array.from(folderBar!.querySelectorAll("button")).find(
      (b) => b.textContent === "All"
    ) as HTMLButtonElement;
    fireEvent.click(allBtn);

    const thumbs = container.querySelectorAll<HTMLElement>(".editor-media-tile__thumb");
    const stripThumb = thumbs[0];
    vi.spyOn(stripThumb, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 100,
      height: 56,
      right: 100,
      bottom: 56,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.mouseMove(stripThumb, { clientX: 80, clientY: 20 });
    expect(stripThumb.querySelector(".editor-media-tile__scrub-bar")).toBeTruthy();
    expect(stripThumb.style.backgroundPosition).not.toBe("0% 0%");
    fireEvent.mouseLeave(stripThumb);
    expect(stripThumb.querySelector(".editor-media-tile__scrub-bar")).toBeNull();
  });

  it("renders interactive SpeedRampEditor, TimelineZoomBar, PreviewCanvasGizmo toggle, and live agentPresence cursor", async () => {
    const snap = buildSnapshot();
    snap.document.tracks[0].clips[0] = {
      ...snap.document.tracks[0].clips[0],
      kind: "video",
      media_id: "m-1",
      media_path: "C:/workspace/clip.mp4",
    };
    snap.document.media_bin = [
      {
        id: "m-1",
        media_path: "C:/workspace/clip.mp4",
        name: "clip.mp4",
        kind: "video",
        duration_ms: 5000,
      },
    ];
    useEditorStore.setState({
      snapshot: snap,
      selectedClipIds: ["clip-1"],
      selectedTrackId: "v1",
      playheadMs: 500,
      agentPresence: {
        label: "Cut Beat",
        timeMs: 1500,
        clipIds: ["clip-1"],
        revision: 4,
      },
    });
    const requestSpy = vi.spyOn(rtClient, "request").mockResolvedValue(snap as never);

    const { container } = render(<EditorWorkspace />);

    expect(container.querySelector('[data-testid="timeline-zoombar"]')).toBeTruthy();
    const agentCursor = container.querySelector('[data-testid="agent-live-cursor"]');
    expect(agentCursor).toBeTruthy();
    expect(agentCursor!.textContent).toContain("Cut Beat");

    expect(container.querySelector('[data-testid="preview-canvas-gizmo"]')).toBeTruthy();
    const gizmoToggle = container.querySelector(
      '.editor-preview__right-controls button[aria-label="Toggle Canvas Transform Gizmo"]'
    ) as HTMLButtonElement;
    expect(gizmoToggle).toBeTruthy();
    fireEvent.click(gizmoToggle);
    expect(container.querySelector('[data-testid="preview-canvas-gizmo"]')).toBeNull();

    const speedTab = container.querySelector(
      '[data-testid="inspector-tabs"] [data-tab="speed"]'
    ) as HTMLButtonElement;
    expect(speedTab).toBeTruthy();
    fireEvent.click(speedTab);
    const rampRoot = container.querySelector('[data-testid="speed-ramp-editor"]');
    expect(rampRoot).toBeTruthy();
    const svg = rampRoot!.querySelector("svg.editor-inspector__svg") as SVGSVGElement;
    expect(svg).toBeTruthy();
    expect(svg.querySelector("polyline")).toBeTruthy();

    vi.spyOn(svg, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 100,
      height: 40,
      right: 100,
      bottom: 40,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.click(svg, { clientX: 50, clientY: 10 });

    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            expect.objectContaining({
              op: "update_clip",
              clip_id: "clip-1",
              speed_ramp: expect.objectContaining({
                points: expect.arrayContaining([expect.objectContaining({ time_ratio: 0.5 })]),
              }),
            }),
          ],
        })
      );
    });
  });

  it("removes WebGL2/2D pill badge, supports 4 Inspector tabs, keyframe ◆ toggle & timeline diamond, and Zoom-Move conversion", async () => {
    const snap = buildSnapshot();
    snap.document.tracks[0].clips[0] = {
      ...snap.document.tracks[0].clips[0],
      kind: "video",
      media_id: "m-1",
      media_path: "C:/workspace/clip.mp4",
      transform: {
        scale: 1,
        zoom_move: {
          enabled: true,
          start_scale: 1,
          end_scale: 1.25,
          start_x: 0,
          start_y: 0,
          end_x: 0.1,
          end_y: 0,
        },
      },
    };
    useEditorStore.setState({
      snapshot: snap,
      selectedClipIds: ["clip-1"],
      selectedTrackId: "v1",
      playheadMs: 600,
    });
    let currentSnap = snap;
    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action, payload) => {
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_APPLY_OPS) {
        const ops = (payload as { ops?: Array<{ clip_id?: string; keyframes?: unknown[] }> })?.ops;
        const first = ops?.[0];
        if (first?.keyframes) {
          currentSnap = {
            ...currentSnap,
            document: {
              ...currentSnap.document,
              revision: currentSnap.document.revision + 1,
              tracks: currentSnap.document.tracks.map((tr) => ({
                ...tr,
                clips: tr.clips.map((cl) =>
                  cl.id === first.clip_id
                    ? { ...cl, keyframes: first.keyframes as typeof cl.keyframes }
                    : cl
                ),
              })),
            },
          };
        }
      }
      return Promise.resolve(currentSnap) as never;
    });

    const { container } = render(<EditorWorkspace />);

    // Preview keeps data-render-mode on canvas without WebGL2/2D pill badge text
    expect(
      container.querySelector(".editor-preview__canvas")?.getAttribute("data-render-mode")
    ).toBeTruthy();
    expect(container.querySelector(".editor-preview__badge-row")?.textContent).not.toMatch(
      /webgl2/i
    );

    // 4 Inspector tabs exist for video clip
    const tabBtns = container.querySelectorAll('[data-testid="inspector-tabs"] [role="tab"]');
    expect(tabBtns).toHaveLength(4);
    expect(Array.from(tabBtns).map((b) => b.getAttribute("data-tab"))).toEqual([
      "basic",
      "color",
      "speed",
      "audio",
    ]);

    // Toggle Scale keyframe at playhead 600ms -> renders timeline keyframe diamond
    const kfToggle = container.querySelector(
      '[data-testid="kf-toggle-scale"]'
    ) as HTMLButtonElement;
    expect(kfToggle).toBeTruthy();
    fireEvent.click(kfToggle);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            expect.objectContaining({
              op: "update_clip",
              clip_id: "clip-1",
              keyframes: expect.arrayContaining([
                expect.objectContaining({
                  property: "scale",
                  points: [expect.objectContaining({ time_ms: 600 })],
                }),
              ]),
            }),
          ],
        })
      );
    });
    expect(container.querySelector('.editor-clip__kf-diamond[data-kf-time="600"]')).toBeTruthy();

    // Convert Zoom-Move to Keyframes button dispatches update_clip with keyframes and zoom_move disabled
    const convertBtn = container.querySelector(
      ".editor-inspector__convert-kf-btn"
    ) as HTMLButtonElement;
    expect(convertBtn).toBeTruthy();
    fireEvent.click(convertBtn);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            expect.objectContaining({
              op: "update_clip",
              clip_id: "clip-1",
              keyframes: expect.arrayContaining([
                expect.objectContaining({ property: "scale" }),
                expect.objectContaining({ property: "pos_x" }),
                expect.objectContaining({ property: "pos_y" }),
              ]),
              transform: expect.objectContaining({
                zoom_move: expect.objectContaining({ enabled: false }),
              }),
            }),
          ],
        })
      );
    });
  });

  it("drags Transition onto cut-point dropzone, manages persistent Media Folders, renders Agent Undo banner & Gizmo snap guides, and runs Command Palette Enter on input", async () => {
    const snap = buildSnapshot();
    snap.document.media_folders = ["B-Roll"];
    snap.document.tracks[0].clips[0] = {
      ...snap.document.tracks[0].clips[0],
      kind: "video",
      media_path: "C:/workspace/a.mp4",
      transform: { scale: 1, pos_x: 0.02, pos_y: 0.01 },
    };
    snap.document.tracks[0].clips[1] = {
      ...snap.document.tracks[0].clips[1],
      kind: "video",
      media_path: "C:/workspace/b.mp4",
    };
    useEditorStore.setState({
      snapshot: snap,
      selectedClipIds: ["clip-1"],
      selectedTrackId: "v1",
      playheadMs: 500,
      lastAgentBanner: { label: "Trim clip", canUndo: true, revision: 3 },
    });

    const requestSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_ENCODERS) {
        return Promise.resolve({ encoders: [] }) as never;
      }
      if (action === Actions.EDITOR_UNDO) {
        return Promise.resolve({
          ...snap,
          document: { ...snap.document, revision: 4 },
          can_undo: false,
        }) as never;
      }
      return Promise.resolve({
        ...snap,
        document: { ...snap.document, revision: 4 },
      }) as never;
    });

    const { container } = render(<EditorWorkspace />);

    // 1. Agent Undo Banner triggers EDITOR_UNDO on 1-tap Undo click
    const banner = container.querySelector('[data-testid="agent-undo-banner"]');
    expect(banner).toBeTruthy();
    const undoBannerBtn = banner!.querySelector("button") as HTMLButtonElement;
    fireEvent.click(undoBannerBtn);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(Actions.EDITOR_UNDO, {
        project_id: snap.record.id,
        origin: "user",
        expected_revision: 3,
      });
    });

    // 2. Dragging Transition from Transitions tab onto cut-dropzone-clip-2 applies dissolve transition
    const transitionsTabBtn = container.querySelector(
      '.editor-library [role="tab"][data-tab="transitions"], .editor-library .editor-tab:nth-child(2)'
    ) as HTMLButtonElement;
    expect(transitionsTabBtn).toBeTruthy();
    fireEvent.click(transitionsTabBtn);
    const dissolveCard = container.querySelector(
      '[data-testid="transition-card-dissolve"]'
    ) as HTMLElement;
    expect(dissolveCard).toBeTruthy();

    const cutDrop = container.querySelector('[data-testid="cut-dropzone-clip-2"]') as HTMLElement;
    expect(cutDrop).toBeTruthy();
    const dt = {
      types: ["application/x-dezuxk-transition-kind"],
      dropEffect: "none",
      getData: (k: string) => (k === "application/x-dezuxk-transition-kind" ? "dissolve" : ""),
      setData: vi.fn(),
    };
    fireEvent.dragOver(cutDrop, { dataTransfer: dt });
    expect(cutDrop.classList.contains("editor-cut-dropzone--active")).toBe(true);
    fireEvent.drop(cutDrop, { dataTransfer: dt });
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            expect.objectContaining({
              op: "update_clip",
              clip_id: "clip-2",
              transition_in: { kind: "dissolve", duration_ms: 500 },
            }),
          ],
        })
      );
    });

    // 3. Persistent Media Folders: Rename & Delete emit manage_media_folders
    const binTabBtn = container.querySelector(
      ".editor-library .editor-tab:first-child"
    ) as HTMLButtonElement;
    fireEvent.click(binTabBtn);
    const renameBtn = container.querySelector(
      '[data-testid="folder-rename-B-Roll"]'
    ) as HTMLButtonElement;
    expect(renameBtn).toBeTruthy();
    fireEvent.click(renameBtn);
    const renameInput = container.querySelector(
      '[data-testid="folder-rename-input-B-Roll"]'
    ) as HTMLInputElement;
    fireEvent.change(renameInput, { target: { value: "A-Roll" } });
    fireEvent.submit(renameInput.closest("form")!);
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(
        Actions.EDITOR_APPLY_OPS,
        expect.objectContaining({
          ops: [
            {
              op: "manage_media_folders",
              folder_action: "rename",
              folder_name: "B-Roll",
              new_folder_name: "A-Roll",
            },
          ],
        })
      );
    });

    // 4. Smart Gizmo shows center snap guides when dragged near center (0, 0)
    const stageFrame = container.querySelector(".editor-preview__frame") as HTMLElement;
    vi.spyOn(stageFrame, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      width: 400,
      height: 225,
      right: 400,
      bottom: 225,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    const gizmo = container.querySelector('[data-testid="preview-canvas-gizmo"]') as HTMLElement;
    expect(gizmo).toBeTruthy();
    fireEvent.mouseDown(gizmo, { clientX: 204, clientY: 113 });
    fireEvent.mouseMove(window, { clientX: 200, clientY: 112 });
    expect(container.querySelector('[data-testid="gizmo-snap-x"]')).toBeTruthy();
    expect(container.querySelector('[data-testid="gizmo-snap-y"]')).toBeTruthy();
    fireEvent.mouseUp(window);

    // 5. Command Palette Enter handled directly on <input> launches Export modal
    fireEvent.keyDown(window, { key: "p", ctrlKey: true });
    const paletteInput = container.querySelector(
      '[data-testid="command-palette"] input'
    ) as HTMLInputElement;
    expect(paletteInput).toBeTruthy();
    fireEvent.change(paletteInput, { target: { value: "Export" } });
    fireEvent.keyDown(paletteInput, { key: "Enter" });
    expect(container.querySelector('[data-testid="command-palette"]')).toBeNull();
    expect(container.querySelector(".editor-modal")).toBeTruthy();
    await waitFor(() => {
      expect(requestSpy).toHaveBeenCalledWith(Actions.EDITOR_ENCODERS, {});
    });
  });
});
