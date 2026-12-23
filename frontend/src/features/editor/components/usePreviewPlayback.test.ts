// @vitest-environment jsdom
import { renderHook } from "@testing-library/react";
import { vi, it, expect } from "vitest";
import { usePreviewPlayback } from "./usePreviewPlayback";
import type { ProjectDocument } from "../../../contracts/generated";
vi.mock("../engine/webAudioEngine", () => ({
  editorAudioEngine: { resume: vi.fn(), stopScrubGrains: vi.fn(), getMasterLevelDB: () => -60 },
}));
vi.mock("../useEditorStore", () => ({
  useEditorStore: { getState: () => ({ setPlaying: vi.fn() }) },
}));
vi.mock("../engine/editorClock", () => ({
  editorClock: { getPlayheadMs: () => 0, setPlayheadMs: vi.fn() },
}));
it("keeps playback quality across edits and bounds the first frame after suspension", () => {
  const raf = vi.spyOn(window, "requestAnimationFrame").mockReturnValue(42);
  const cancel = vi.spyOn(window, "cancelAnimationFrame").mockImplementation(() => {});
  const render = vi.fn(),
    vu = vi.fn(),
    state = { current: { shuttleRate: 1 } },
    stats = { current: null },
    renderer = { current: null };
  const hook = renderHook(
    ({ revision }) =>
      usePreviewPlayback(
        true,
        { revision, width: 320, height: 180, fps: 25 } as ProjectDocument,
        60000,
        false,
        render,
        vu,
        state,
        stats,
        renderer
      ),
    { initialProps: { revision: 1 } }
  );
  try {
    hook.rerender({ revision: 2 });
    expect.soft(cancel).not.toHaveBeenCalled();
    raf.mock.calls[raf.mock.calls.length - 1][0](performance.now() + 5000);
    expect(render.mock.calls[0][0]).toBeLessThanOrEqual(100);
  } finally {
    hook.unmount();
    vi.restoreAllMocks();
  }
});
