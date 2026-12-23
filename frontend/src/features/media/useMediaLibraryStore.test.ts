import { it, expect, vi } from "vitest";
import { useMediaLibraryStore as store } from "./useMediaLibraryStore";
import { listMediaAssets } from "../../lib/rtClient/media";
vi.mock("../../lib/rtClient/media", () => ({
  listMediaAssets: vi.fn(),
  deleteMediaAsset: vi.fn(),
}));
it("coalesces search and ignores stale pages", async () => {
  vi.useFakeTimers();
  try {
    const list = vi.mocked(listMediaAssets);
    type Page = Awaited<ReturnType<typeof listMediaAssets>>;
    let resolve!: (value: Page) => void;
    const stale = new Promise<Page>((res) => {
      resolve = res;
    });
    list.mockReturnValueOnce(stale).mockResolvedValue({ assets: [], total: 2 });
    const old = store.getState().fetchAssets();
    for (const q of ["a", "ab", "abc"]) store.getState().setSearchQuery(q);
    await vi.advanceTimersByTimeAsync(300);
    resolve({ assets: [], total: 1 });
    await old;
    expect.soft(list).toHaveBeenCalledTimes(2);
    expect(store.getState().total).toBe(2);
  } finally {
    vi.useRealTimers();
  }
});
