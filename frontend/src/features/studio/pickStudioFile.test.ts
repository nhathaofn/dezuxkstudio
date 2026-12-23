// @vitest-environment jsdom
import { it, expect, vi } from "vitest";
import { pickStudioFile } from "./pickStudioFile";
it("uses only native Studio dialogs on desktop including repeated cancellation", async () => {
  const BrowseStudioFile = vi.fn().mockResolvedValueOnce(["a.png", "YQ=="]).mockResolvedValue(null);
  const click = vi.spyOn(HTMLInputElement.prototype, "click");
  Object.assign(window, { go: { desktop: { Bridge: { BrowseStudioFile } } } });
  try {
    expect((await pickStudioFile("image"))?.size).toBe(1);
    for (let n = 0; n < 5; n++) expect(await pickStudioFile("script")).toBeUndefined();
    expect(click).not.toHaveBeenCalled();
    expect(BrowseStudioFile).toHaveBeenCalledTimes(6);
  } finally {
    Reflect.deleteProperty(window, "go");
    click.mockRestore();
  }
});
