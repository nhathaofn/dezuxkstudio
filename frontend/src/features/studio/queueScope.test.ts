import { it, expect, vi } from "vitest";
import { useStudioStore } from "./useStudioStore";
import { rtClient } from "../../lib/rtClient";

it("ignores queue results after an episode switch", async () => {
  const prev = useStudioStore.getState();
  const request = vi
    .spyOn(rtClient, "request")
    .mockResolvedValueOnce({ jobs: [{ id: "stale" }] } as never);
  try {
    useStudioStore.setState({ activeProjectId: "p", activeEpisodeId: "a", jobs: [] });
    const pending = prev.fetchQueue("p", "a");
    useStudioStore.setState({ activeEpisodeId: "b" });
    await pending;
    expect(useStudioStore.getState().jobs).toEqual([]);
  } finally {
    request.mockRestore();
    useStudioStore.setState(prev);
  }
});
