import { AudioLines, Captions, Sparkles } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { type MediaItem } from "../../../contracts/generated";
import { isMessageKey, useT } from "../../../lib/i18n";
import { useEditorStore } from "../useEditorStore";

export function MediaItemDetails({
  item,
  showCompactMeta,
  sttEngine,
  sttEngineOptions,
  setSttEngineOverride,
}: {
  item: MediaItem;
  showCompactMeta: boolean;
  sttEngine: string;
  sttEngineOptions: readonly string[];
  setSttEngineOverride: (engine: string) => void;
}) {
  const t = useT();
  const applyOps = useEditorStore((s) => s.applyOps);
  const analyzeMedia = useEditorStore((s) => s.analyzeMedia);
  const busy = useEditorStore((s) => Boolean(s.analyzingMediaIds[item.id]));

  return (
    <>
      {showCompactMeta && (
        <div className="editor-media-row__meta">
          {item.proxy_path ? <span>{t("editor.library.proxyBadge")}</span> : null}
          {item.beats_ready && item.bpm ? (
            <span>{t("editor.library.bpmBadge", { bpm: Math.round(item.bpm) })}</span>
          ) : null}
          {item.transcript_ready ? <span>{t("editor.library.captionedBadge")}</span> : null}
        </div>
      )}

      {item.scene_tags && item.scene_tags.length > 0 && (
        <div className="editor-tag-list">
          {item.scene_tags.map((tag) => (
            <span key={tag} className="editor-tag">
              {tag}
            </span>
          ))}
        </div>
      )}

      <input
        type="text"
        className="editor-notes-input"
        placeholder={t("editor.library.notesPlaceholder")}
        aria-label={t("editor.library.notesPlaceholder")}
        key={`notes-${item.id}-${item.notes ?? ""}`}
        defaultValue={item.notes ?? ""}
        onBlur={(e) => {
          const next = e.target.value.trim();
          if (next !== (item.notes ?? "")) {
            void applyOps(
              [{ op: "update_media_meta", media_id: item.id, notes: next }],
              t("editor.op.updateMedia")
            );
          }
        }}
      />

      <input
        type="text"
        list="editor-media-folder-options"
        className="editor-notes-input"
        placeholder={t("editor.library.folderPlaceholder")}
        aria-label={t("editor.library.folderPlaceholder")}
        key={`folder-${item.id}-${item.folder ?? ""}`}
        defaultValue={item.folder ?? ""}
        onBlur={(e) => {
          const next = e.target.value.trim();
          if (next !== (item.folder ?? "")) {
            void applyOps(
              [{ op: "update_media_meta", media_id: item.id, folder: next }],
              t("editor.op.updateMedia")
            );
          }
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.currentTarget.blur();
          }
        }}
      />

      <div className="editor-media-card__actions">
        {(item.kind === "audio" || (item.kind === "video" && item.has_audio)) && (
          <>
            <Button
              variant="ghost"
              size="xs"
              disabled={busy}
              onClick={() =>
                void analyzeMedia({
                  media_id: item.id,
                  mode: "beats",
                  apply_markers: true,
                })
              }
            >
              <AudioLines size={11} />
              <span>{t("editor.library.detectBeats")}</span>
            </Button>
            <select
              className="editor-select"
              value={sttEngine}
              onChange={(e) => setSttEngineOverride(e.target.value)}
              aria-label={t("editor.library.sttEngineLabel")}
            >
              {sttEngineOptions.map((opt) => {
                const optKey = `editor.library.sttEngine.${opt}`;
                return (
                  <option key={opt} value={opt}>
                    {isMessageKey(optKey) ? t(optKey) : opt}
                  </option>
                );
              })}
            </select>
            <Button
              variant="ghost"
              size="xs"
              disabled={busy}
              onClick={() =>
                void analyzeMedia({
                  media_id: item.id,
                  mode: "transcript",
                  engine: sttEngine,
                  apply_captions: true,
                })
              }
            >
              <Captions size={11} />
              <span>{t("editor.library.transcribe")}</span>
            </Button>
          </>
        )}
        {(item.kind === "video" || item.kind === "image") && (
          <Button
            variant="ghost"
            size="xs"
            disabled={busy}
            onClick={() => void analyzeMedia({ media_id: item.id, mode: "scene_tags" })}
          >
            <Sparkles size={11} />
            <span>{t("editor.library.tagScene")}</span>
          </Button>
        )}
      </div>
    </>
  );
}
