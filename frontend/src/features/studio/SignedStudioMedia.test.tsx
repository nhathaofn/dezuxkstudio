// @vitest-environment jsdom
import { it, vi, expect } from "vitest";
import { render } from "@testing-library/react";
import { SignedStudioImage, SignedStudioVideo } from "./SignedStudioMedia";
const state = vi.hoisted(() => ({ url: "one", signed: new Set<string>() }));
vi.mock("../../lib/hooks/useSignedMediaURL", async () => {
  const { useRef } = await import("react");
  return {
    useSignedMediaURL: (id: string | null) => {
      if (id) state.signed.add(id);
      return { url: id ? state.url : null, mediaRef: useRef(null) };
    },
  };
});
it("defers 50 offscreen image tickets", () => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    }
  );
  state.signed.clear();
  const tree = render(
    <>
      {Array.from({ length: 50 }, (_, i) => (
        <SignedStudioImage key={i} assetId={String(i)} alt="a" placeholder="-" />
      ))}
    </>
  );
  try {
    expect(state.signed.size).toBe(0);
  } finally {
    tree.unmount();
    vi.unstubAllGlobals();
  }
});
it("retains playhead across renewal and releases on unmount", () => {
  const pause = vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
  const view = () => <SignedStudioVideo lazy={false} assetId="asset" placeholder="-" />;
  const tree = render(view());
  const video = tree.container.querySelector("video")!;
  video.currentTime = 7;
  state.url = "two";
  tree.rerender(view());
  expect.soft(pause).not.toHaveBeenCalled();
  video.currentTime = 0;
  video.dispatchEvent(new Event("loadedmetadata"));
  expect.soft(video.currentTime).toBe(7);
  tree.unmount();
  expect(pause).toHaveBeenCalledTimes(1);
  vi.restoreAllMocks();
});
