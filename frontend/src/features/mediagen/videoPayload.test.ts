import { expect, it, vi } from "vitest";
import { rtClient } from "../../lib/rtClient";
import { useVideoGenStore } from "./useMediaGenStores";
it("submits the model options rendered by VideoGenView", async () => {
  const req = vi.spyOn(rtClient, "request").mockResolvedValue({} as never);
  useVideoGenStore.setState({ resolution: "stale", duration: null, prompt: "demo" });
  await useVideoGenStore.getState().generate(undefined, { resolution: "720p", duration: 5 });
  expect(req.mock.calls[0][1]).toMatchObject({ input: { resolution: "720p", duration: 5 } });
  req.mockRestore();
});
