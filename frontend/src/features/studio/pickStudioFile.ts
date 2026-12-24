import { getBridge } from "../../lib/bridge";
import { pickBrowserFiles } from "../../lib/filePicker";
import { toActionError } from "../../lib/rtClient";
import { useStudioStore } from "./useStudioStore";

export async function pickStudioFile(kind: "script" | "image") {
  const episode = useStudioStore.getState().activeEpisodeId;
  try {
    const bridge = getBridge();
    let file: File | undefined;
    if (bridge) {
      const selected = await bridge.BrowseStudioFile(kind);
      if (!selected?.length) return;
      const [name, data] = selected;
      const bytes = Uint8Array.from(atob(data), (c) => c.charCodeAt(0));
      const ext = name.split(".").pop()?.toLowerCase();
      file = new File([bytes], name, {
        type:
          kind === "script"
            ? ext === "pdf"
              ? "application/pdf"
              : "application/octet-stream"
            : "image/" + (ext === "jpg" ? "jpeg" : ext),
      });
    } else {
      file = (
        await pickBrowserFiles({
          accept:
            kind === "script"
              ? ".txt,.md,.markdown,.srt,.vtt,.fountain,.docx,.odt,.rtf,.pdf"
              : "image/*",
        })
      ).files[0];
    }
    if (episode === useStudioStore.getState().activeEpisodeId) return file;
  } catch (error) {
    if (episode === useStudioStore.getState().activeEpisodeId)
      useStudioStore.setState({ error: toActionError(error) });
  }
}
