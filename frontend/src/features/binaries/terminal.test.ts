import { it, expect, vi } from "vitest";
import { useBinariesStore } from "./useBinariesStore";
it("ends progress for successful and failed agent downloads", () => {
  const fetchBinaries = vi.fn();
  useBinariesStore.setState({ fetchBinaries });
  for (const failed of [true, false]) {
    const p = {
      id: "ffmpeg" as const,
      percent: 45,
      total_bytes: 100,
      downloaded_bytes: 45,
      resumed_from_bytes: 0,
      is_resume: false,
    };
    const store = useBinariesStore.getState();
    store.receiveBinaryProgress(p);
    expect(useBinariesStore.getState().activeProgress.ffmpeg).toBeTruthy();
    store.receiveBinaryProgress({ ...p, percent: failed ? 45 : 100, finished: true, failed });
    expect.soft(useBinariesStore.getState().activeProgress.ffmpeg).toBeNull();
  }
  expect(fetchBinaries).toHaveBeenCalledTimes(1);
});
