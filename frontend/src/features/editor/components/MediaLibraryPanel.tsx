import React, { useEffect, useState } from "react";
import {
  AudioLines,
  Captions,
  Clapperboard,
  Film,
  FolderPlus,
  Image as ImageIcon,
  LayoutGrid,
  List,
  MoreHorizontal,
  Music,
  Pencil,
  Plus,
  Search,
  Sparkles,
  Square,
  Type,
  X,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import {
  Actions,
  EditorTransitionKindValues,
  NodeTypes,
  type MediaAssetItem,
  type MediaItem,
  type StudioShot,
} from "../../../contracts/generated";
import { getBridge, isDesktop } from "../../../lib/bridge";
import { isMessageKey, useT } from "../../../lib/i18n";
import { rtClient } from "../../../lib/rtClient";
import { listMediaAssets, resolveMediaHttpUrl, uploadMediaFile } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { findParam, useNodeSpec } from "../../workflow/useNodeSpecs";
import { computeDocumentDurationMs } from "../core/timelineMath";
import { SOLID_COLOR_PRESETS } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";

type LibTab = "bin" | "transitions" | "generators" | "library" | "studio";

function formatBadgeDuration(ms?: number): string {
  if (!ms || ms <= 0) return "";
  const totalSec = Math.round(ms / 1000);
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return `${mins}:${String(secs).padStart(2, "0")}`;
}

export const MediaLibraryPanel: React.FC = () => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const selectedTrackId = useEditorStore((s) => s.selectedTrackId);
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const signedAssetUrls = useEditorStore((s) => s.signedAssetUrls);
  const importMedia = useEditorStore((s) => s.importMedia);
  const applyOps = useEditorStore((s) => s.applyOps);
  const analyzeMedia = useEditorStore((s) => s.analyzeMedia);
  const analyzingMediaIds = useEditorStore((s) => s.analyzingMediaIds);
  const searchQuery = useEditorStore((s) => s.searchQuery);
  const searchHits = useEditorStore((s) => s.searchHits);
  const searchMedia = useEditorStore((s) => s.searchMedia);
  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const analyzeSpec = useNodeSpec(NodeTypes.EDITOR_ANALYZE);
  const engineParam = findParam(analyzeSpec, "engine");
  const sttEngineOptions = engineParam?.options?.length
    ? engineParam.options
    : ["auto", "provider", "whisper_cpp"];
  const defaultSttEngine = engineParam?.default || sttEngineOptions[0] || "auto";

  const [tab, setTab] = useState<LibTab>("bin");
  const [viewMode, setViewMode] = useState<"grid" | "list">("grid");
  const [expandedMediaId, setExpandedMediaId] = useState<string | null>(null);
  const [selectedFolder, setSelectedFolder] = useState<string>("all");
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderDraft, setNewFolderDraft] = useState("");
  const [renamingFolder, setRenamingFolder] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState("");
  const [dropFolderTarget, setDropFolderTarget] = useState<string | null>(null);
  const [hoverScrub, setHoverScrub] = useState<{
    mediaId: string;
    ratio: number;
    frameIndex: number;
    timeSec: number;
  } | null>(null);
  const [globalAssets, setGlobalAssets] = useState<MediaAssetItem[]>([]);
  const [studioShots, setStudioShots] = useState<StudioShot[]>([]);
  const [sttEngineOverride, setSttEngineOverride] = useState<string | null>(null);
  const sttEngine =
    sttEngineOverride && sttEngineOptions.includes(sttEngineOverride)
      ? sttEngineOverride
      : defaultSttEngine;

  const doc = snapshot?.document;
  const linkedEpisodeId = snapshot?.record.studio_episode_id || "";

  useEffect(() => {
    if (tab !== "library") return;
    let cancelled = false;
    void listMediaAssets({ limit: 80 })
      .then((res) => {
        if (!cancelled) setGlobalAssets(res.assets ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [tab]);

  useEffect(() => {
    if (!linkedEpisodeId || tab !== "studio") return;
    let cancelled = false;
    void rtClient
      .request(Actions.STUDIO_EPISODE_GET, { id: linkedEpisodeId })
      .then((res) => {
        if (!cancelled) setStudioShots(res.shots ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [linkedEpisodeId, tab]);

  if (!snapshot || !doc) return null;

  const targetVideoTrackId = () => {
    const sel = doc.tracks.find((tr) => tr.id === selectedTrackId && tr.kind === "video");
    return sel?.id ?? doc.tracks.find((tr) => tr.kind === "video")?.id ?? "v1";
  };

  const targetAudioTrackId = () => {
    const sel = doc.tracks.find((tr) => tr.id === selectedTrackId && tr.kind === "audio");
    return sel?.id ?? doc.tracks.find((tr) => tr.kind === "audio")?.id ?? "a1";
  };

  const handleImportFilesDesktop = async () => {
    const bridge = getBridge();
    if (!bridge) return;
    const files = await bridge.BrowseMediaFiles(t("editor.library.pickMedia"));
    if (files.length > 0) {
      await importMedia({ paths: files });
    }
  };

  const handleUploadInput = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const fileList = e.target.files;
    if (!fileList || fileList.length === 0) return;
    const uploadedPaths: string[] = [];
    for (const f of Array.from(fileList)) {
      try {
        const up = await uploadMediaFile(f, endpoint);
        if (up.path) uploadedPaths.push(up.path);
      } catch {
        // ignore individual upload failures
      }
    }
    if (uploadedPaths.length > 0) {
      await importMedia({ paths: uploadedPaths });
    }
    e.target.value = "";
  };

  const addMediaItemToTimeline = async (item: MediaItem) => {
    const dur = item.duration_ms && item.duration_ms > 0 ? item.duration_ms : 5000;
    const trackId = item.kind === "audio" ? targetAudioTrackId() : targetVideoTrackId();
    const startMs = Math.max(0, editorClock.getPlayheadMs());
    await applyOps(
      [
        {
          op: "add_clip",
          track_id: trackId,
          linked_audio: item.kind === "video" && Boolean(item.has_audio),
          clip: {
            id: "",
            track_id: trackId,
            kind: item.kind,
            media_id: item.id,
            asset_id: item.asset_id,
            media_path: item.media_path,
            name: item.name,
            start_ms: startMs,
            duration_ms: dur,
            source_start_ms: 0,
            source_dur_ms: item.duration_ms || dur,
          },
        },
      ],
      t("editor.op.addClip")
    );
  };

  const addSolidClip = async (color: string) => {
    const trackId = targetVideoTrackId();
    const startMs = Math.max(0, editorClock.getPlayheadMs());
    await applyOps(
      [
        {
          op: "add_clip",
          track_id: trackId,
          clip: {
            id: "",
            track_id: trackId,
            kind: "solid",
            name: `${t("editor.generator.solid")} ${color}`,
            start_ms: startMs,
            duration_ms: 3000,
            solid_color: color,
          },
        },
      ],
      t("editor.op.addSolid")
    );
  };

  const addTextClip = async (
    presetName: string,
    defaultText: string,
    posY: number,
    fontSize: number
  ) => {
    const videoTracks = doc.tracks.filter((tr) => tr.kind === "video");
    const overlayTrack =
      (videoTracks.length > 0 ? videoTracks[videoTracks.length - 1].id : undefined) ??
      targetVideoTrackId();
    const startMs = Math.max(0, editorClock.getPlayheadMs());
    await applyOps(
      [
        {
          op: "add_clip",
          track_id: overlayTrack,
          clip: {
            id: "",
            track_id: overlayTrack,
            kind: "text",
            name: presetName,
            start_ms: startMs,
            duration_ms: 3000,
            text_style: {
              text: defaultText,
              font_size: fontSize,
              bold: true,
              color: "#FFFFFF",
              bg_color: "#000000",
              pos_x: 0.5,
              pos_y: posY,
            },
          },
        },
      ],
      t("editor.op.addText")
    );
  };

  const handleFolderDrop = (e: React.DragEvent, targetFolder: string) => {
    setDropFolderTarget(null);
    const mediaId = e.dataTransfer?.getData("application/x-dezuxk-media-id");
    if (!mediaId) return;
    e.preventDefault();
    const item = doc.media_bin.find((m) => m.id === mediaId);
    if (!item || (item.folder?.trim() || "") === targetFolder) return;
    void applyOps(
      [{ op: "update_media_meta", media_id: mediaId, folder: targetFolder }],
      t("editor.op.updateMedia")
    );
  };

  const renderItemDetails = (item: MediaItem, showCompactMeta: boolean) => {
    const busy = Boolean(analyzingMediaIds[item.id]);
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
  };

  return (
    <aside className="editor-pane editor-library" aria-label={t("editor.library.title")}>
      <div className="editor-pane__header">
        <span className="editor-pane__title">{t("editor.library.title")}</span>
        <div className="editor-pane__header-actions">
          <button
            type="button"
            className={`editor-icon-btn ${viewMode === "grid" ? "editor-icon-btn--active" : ""}`}
            onClick={() => setViewMode("grid")}
            title={t("editor.library.viewGrid")}
            aria-label={t("editor.library.viewGrid")}
          >
            <LayoutGrid size={12} />
          </button>
          <button
            type="button"
            className={`editor-icon-btn ${viewMode === "list" ? "editor-icon-btn--active" : ""}`}
            onClick={() => setViewMode("list")}
            title={t("editor.library.viewList")}
            aria-label={t("editor.library.viewList")}
          >
            <List size={12} />
          </button>
          {isDesktop() ? (
            <Button variant="secondary" size="xs" onClick={() => void handleImportFilesDesktop()}>
              <FolderPlus size={12} />
              <span>{t("editor.library.import")}</span>
            </Button>
          ) : (
            <label className="editor-upload-btn">
              <FolderPlus size={12} />
              <span>{t("editor.library.import")}</span>
              <input
                type="file"
                multiple
                accept="video/*,audio/*,image/*"
                onChange={(e) => void handleUploadInput(e)}
                hidden
              />
            </label>
          )}
        </div>
      </div>

      <div className="editor-tabs">
        <button
          type="button"
          className={`editor-tab ${tab === "bin" ? "editor-tab--active" : ""}`}
          onClick={() => setTab("bin")}
        >
          {t("editor.library.tabBin")} ({doc.media_bin.length})
        </button>
        <button
          type="button"
          className={`editor-tab ${tab === "transitions" ? "editor-tab--active" : ""}`}
          data-testid="library-tab-transitions"
          onClick={() => setTab("transitions")}
        >
          {t("editor.library.tabTransitions")}
        </button>
        <button
          type="button"
          className={`editor-tab ${tab === "generators" ? "editor-tab--active" : ""}`}
          onClick={() => setTab("generators")}
        >
          {t("editor.library.tabGenerators")}
        </button>
        <button
          type="button"
          className={`editor-tab ${tab === "library" ? "editor-tab--active" : ""}`}
          onClick={() => setTab("library")}
        >
          {t("editor.library.tabGlobal")}
        </button>
        {linkedEpisodeId && (
          <button
            type="button"
            className={`editor-tab ${tab === "studio" ? "editor-tab--active" : ""}`}
            onClick={() => setTab("studio")}
          >
            {t("editor.library.tabStudio")}
          </button>
        )}
      </div>

      <div className="editor-pane__scroll">
        {tab === "bin" && (
          <div className="editor-media-list">
            <div className="editor-search-row">
              <Search size={13} />
              <input
                type="search"
                className="editor-input"
                placeholder={t("editor.library.searchPlaceholder")}
                aria-label={t("editor.library.searchPlaceholder")}
                value={searchQuery}
                onChange={(e) => void searchMedia(e.target.value)}
              />
            </div>

            {(() => {
              const folderSet = new Set<string>();
              for (const f of doc.media_folders ?? []) {
                const trimmed = f.trim();
                if (trimmed) folderSet.add(trimmed);
              }
              for (const m of doc.media_bin) {
                const f = m.folder?.trim() || "";
                if (f) folderSet.add(f);
              }
              const folders = Array.from(folderSet).sort((a, b) => a.localeCompare(b));
              const effectiveSelectedFolder =
                selectedFolder === "all" ||
                selectedFolder === "__unfiled__" ||
                folders.includes(selectedFolder)
                  ? selectedFolder
                  : "all";

              const hitMap = new Map((searchHits ?? []).map((h) => [h.media_id, h]));
              const searchFiltered =
                searchQuery.trim() && searchHits
                  ? doc.media_bin.filter((it) => hitMap.has(it.id))
                  : doc.media_bin;
              const visibleItems = searchFiltered.filter((it) => {
                const f = it.folder?.trim() || "";
                if (effectiveSelectedFolder === "all") return true;
                if (effectiveSelectedFolder === "__unfiled__") return f === "";
                return f === effectiveSelectedFolder;
              });

              const folderBar = (
                <>
                  <div className="editor-media-folders" data-testid="media-folder-bar">
                    <button
                      type="button"
                      className={`editor-chip ${effectiveSelectedFolder === "all" ? "editor-chip--on" : ""}`}
                      onClick={() => setSelectedFolder("all")}
                    >
                      {t("editor.library.folderAll")}
                    </button>
                    {folders.length > 0 && (
                      <button
                        type="button"
                        className={`editor-chip ${effectiveSelectedFolder === "__unfiled__" ? "editor-chip--on" : ""} ${dropFolderTarget === "" ? "editor-media-folder-chip--drop" : ""}`}
                        onClick={() => setSelectedFolder("__unfiled__")}
                        onDragOver={(e) => {
                          if (e.dataTransfer?.types?.includes("application/x-dezuxk-media-id")) {
                            e.preventDefault();
                            e.dataTransfer.dropEffect = "move";
                            if (dropFolderTarget !== "") setDropFolderTarget("");
                          }
                        }}
                        onDragLeave={() => {
                          if (dropFolderTarget === "") setDropFolderTarget(null);
                        }}
                        onDrop={(e) => handleFolderDrop(e, "")}
                      >
                        {t("editor.library.folderUnfiled")}
                      </button>
                    )}
                    {folders.map((folderName) =>
                      renamingFolder === folderName ? (
                        <form
                          key={folderName}
                          className="editor-media-folders__create"
                          onSubmit={(e) => {
                            e.preventDefault();
                            const nextName = renameDraft.trim();
                            if (nextName && nextName !== folderName) {
                              void applyOps(
                                [
                                  {
                                    op: "manage_media_folders",
                                    folder_action: "rename",
                                    folder_name: folderName,
                                    new_folder_name: nextName,
                                  },
                                ],
                                t("editor.op.manageFolders")
                              );
                              if (selectedFolder === folderName) {
                                setSelectedFolder(nextName);
                              }
                            }
                            setRenamingFolder(null);
                            setRenameDraft("");
                          }}
                        >
                          <input
                            type="text"
                            className="editor-input editor-media-folders__input"
                            data-testid={`folder-rename-input-${folderName}`}
                            value={renameDraft}
                            autoFocus
                            aria-label={t("editor.library.renameFolder")}
                            onChange={(e) => setRenameDraft(e.target.value)}
                            onBlur={() => {
                              setRenamingFolder(null);
                              setRenameDraft("");
                            }}
                            onKeyDown={(e) => {
                              if (e.key === "Escape") {
                                e.preventDefault();
                                setRenamingFolder(null);
                                setRenameDraft("");
                              }
                            }}
                          />
                        </form>
                      ) : (
                        <div
                          key={folderName}
                          className={`editor-media-folder-chip ${dropFolderTarget === folderName ? "editor-media-folder-chip--drop" : ""}`}
                          onDragOver={(e) => {
                            if (e.dataTransfer?.types?.includes("application/x-dezuxk-media-id")) {
                              e.preventDefault();
                              e.dataTransfer.dropEffect = "move";
                              if (dropFolderTarget !== folderName) setDropFolderTarget(folderName);
                            }
                          }}
                          onDragLeave={(e) => {
                            if (
                              !e.currentTarget.contains(e.relatedTarget as Node | null) &&
                              dropFolderTarget === folderName
                            ) {
                              setDropFolderTarget(null);
                            }
                          }}
                          onDrop={(e) => handleFolderDrop(e, folderName)}
                        >
                          <button
                            type="button"
                            className={`editor-chip ${effectiveSelectedFolder === folderName ? "editor-chip--on" : ""}`}
                            onClick={() => setSelectedFolder(folderName)}
                          >
                            {folderName}
                          </button>
                          <button
                            type="button"
                            className="editor-media-folder-chip__action"
                            data-testid={`folder-rename-${folderName}`}
                            title={t("editor.library.renameFolder")}
                            aria-label={t("editor.library.renameFolder")}
                            onClick={() => {
                              setRenamingFolder(folderName);
                              setRenameDraft(folderName);
                            }}
                          >
                            <Pencil size={10} />
                          </button>
                          <button
                            type="button"
                            className="editor-media-folder-chip__action"
                            data-testid={`folder-delete-${folderName}`}
                            title={t("editor.library.deleteFolder")}
                            aria-label={t("editor.library.deleteFolder")}
                            onClick={() => {
                              void applyOps(
                                [
                                  {
                                    op: "manage_media_folders",
                                    folder_action: "delete",
                                    folder_name: folderName,
                                  },
                                ],
                                t("editor.op.manageFolders")
                              );
                              if (selectedFolder === folderName) {
                                setSelectedFolder("all");
                              }
                              if (renamingFolder === folderName) {
                                setRenamingFolder(null);
                              }
                            }}
                          >
                            <X size={10} />
                          </button>
                        </div>
                      )
                    )}
                    {creatingFolder ? (
                      <form
                        className="editor-media-folders__create"
                        onSubmit={(e) => {
                          e.preventDefault();
                          const trimmed = newFolderDraft.trim();
                          if (trimmed) {
                            void applyOps(
                              [
                                {
                                  op: "manage_media_folders",
                                  folder_action: "add",
                                  folder_name: trimmed,
                                },
                              ],
                              t("editor.op.manageFolders")
                            );
                            setSelectedFolder(trimmed);
                          }
                          setNewFolderDraft("");
                          setCreatingFolder(false);
                        }}
                      >
                        <input
                          type="text"
                          className="editor-input editor-media-folders__input"
                          value={newFolderDraft}
                          autoFocus
                          placeholder={t("editor.library.newFolderPlaceholder")}
                          aria-label={t("editor.library.newFolderPlaceholder")}
                          onChange={(e) => setNewFolderDraft(e.target.value)}
                          onBlur={() => {
                            if (!newFolderDraft.trim()) setCreatingFolder(false);
                          }}
                          onKeyDown={(e) => {
                            if (e.key === "Escape") {
                              e.preventDefault();
                              setNewFolderDraft("");
                              setCreatingFolder(false);
                            }
                          }}
                        />
                      </form>
                    ) : (
                      <button
                        type="button"
                        className="editor-chip"
                        onClick={() => {
                          setCreatingFolder(true);
                          setNewFolderDraft("");
                        }}
                      >
                        + {t("editor.library.newFolder")}
                      </button>
                    )}
                  </div>
                  {folders.length > 0 && doc.media_bin.length > 0 && (
                    <div className="editor-media-folders__hint">
                      {t("editor.library.dropToFolderHint")}
                    </div>
                  )}
                </>
              );

              if (doc.media_bin.length === 0) {
                return (
                  <>
                    {folderBar}
                    <div className="editor-pane__empty">{t("editor.library.emptyBin")}</div>
                  </>
                );
              }

              if (viewMode === "grid") {
                return (
                  <>
                    {folderBar}
                    <datalist id="editor-media-folder-options">
                      {folders.map((fn) => (
                        <option key={fn} value={fn} />
                      ))}
                    </datalist>
                    {visibleItems.length === 0 ? (
                      <div className="editor-pane__empty">{t("editor.library.folderEmpty")}</div>
                    ) : (
                      <div className="editor-media-grid">
                        {visibleItems.map((item) => {
                          const hit = hitMap.get(item.id);
                          const cacheUrls = snapshot.cache_urls?.[item.id];
                          const stripUrl = cacheUrls?.filmstrip_url
                            ? resolveMediaHttpUrl(cacheUrls.filmstrip_url, endpoint)
                            : "";
                          const imgUrl =
                            item.kind === "image" && item.asset_id && signedAssetUrls[item.asset_id]
                              ? signedAssetUrls[item.asset_id]
                              : "";
                          const cols = Math.max(1, item.filmstrip_cols || 4);
                          const rows = Math.max(1, item.filmstrip_rows || 1);
                          const totalFrames = Math.max(1, cols * rows);
                          const isScrubbing = hoverScrub?.mediaId === item.id;
                          const activeFrame = isScrubbing ? hoverScrub.frameIndex : 0;
                          const colIdx = activeFrame % cols;
                          const rowIdx = Math.floor(activeFrame / cols);
                          const bgPosX = cols > 1 ? (colIdx / (cols - 1)) * 100 : 0;
                          const bgPosY = rows > 1 ? (rowIdx / (rows - 1)) * 100 : 0;
                          const isExpanded = expandedMediaId === item.id;
                          const durLabel =
                            isScrubbing && item.duration_ms
                              ? formatBadgeDuration(hoverScrub.timeSec * 1000)
                              : formatBadgeDuration(item.duration_ms);

                          return (
                            <React.Fragment key={item.id}>
                              <div
                                className="editor-media-tile"
                                draggable
                                onDragStart={(e) => {
                                  e.dataTransfer.setData("application/x-dezuxk-media-id", item.id);
                                  e.dataTransfer.effectAllowed = "copyMove";
                                }}
                                onDoubleClick={() => void addMediaItemToTimeline(item)}
                              >
                                <div
                                  className="editor-media-tile__thumb"
                                  style={
                                    stripUrl
                                      ? {
                                          backgroundImage: `url("${stripUrl}")`,
                                          backgroundSize: `${cols * 100}% ${rows * 100}%`,
                                          backgroundPosition: `${bgPosX.toFixed(2)}% ${bgPosY.toFixed(2)}%`,
                                        }
                                      : undefined
                                  }
                                  onMouseMove={(e) => {
                                    if (!stripUrl || totalFrames <= 1) return;
                                    const rect = e.currentTarget.getBoundingClientRect();
                                    const ratio = Math.max(
                                      0,
                                      Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width))
                                    );
                                    const frameIndex = Math.min(
                                      totalFrames - 1,
                                      Math.floor(ratio * totalFrames)
                                    );
                                    const timeSec = ((item.duration_ms ?? 0) / 1000) * ratio;
                                    setHoverScrub({
                                      mediaId: item.id,
                                      ratio,
                                      frameIndex,
                                      timeSec,
                                    });
                                  }}
                                  onMouseLeave={() => {
                                    setHoverScrub((cur) => (cur?.mediaId === item.id ? null : cur));
                                  }}
                                >
                                  {imgUrl ? (
                                    <img
                                      src={imgUrl}
                                      alt={item.name}
                                      className="editor-media-tile__img"
                                      draggable={false}
                                    />
                                  ) : !stripUrl ? (
                                    item.kind === "video" ? (
                                      <Film size={20} />
                                    ) : item.kind === "audio" ? (
                                      <Music size={20} />
                                    ) : (
                                      <ImageIcon size={20} />
                                    )
                                  ) : null}

                                  {isScrubbing && (
                                    <div
                                      className="editor-media-tile__scrub-bar"
                                      style={{
                                        transform: `scaleX(${hoverScrub.ratio.toFixed(4)})`,
                                      }}
                                      aria-hidden="true"
                                    />
                                  )}

                                  {durLabel && (
                                    <span className="editor-media-tile__dur">{durLabel}</span>
                                  )}

                                  <div className="editor-media-tile__actions">
                                    <button
                                      type="button"
                                      className="editor-media-tile__action-btn"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        void addMediaItemToTimeline(item);
                                      }}
                                      title={t("editor.library.insertClip")}
                                      aria-label={t("editor.library.insertClip")}
                                    >
                                      <Plus size={12} />
                                    </button>
                                    <button
                                      type="button"
                                      className="editor-media-tile__action-btn"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setExpandedMediaId((cur) =>
                                          cur === item.id ? null : item.id
                                        );
                                      }}
                                      title={t("editor.library.moreActions")}
                                      aria-label={t("editor.library.moreActions")}
                                    >
                                      <MoreHorizontal size={12} />
                                    </button>
                                  </div>
                                </div>

                                <div className="editor-media-tile__footer">
                                  <span className="editor-media-tile__name" title={item.name}>
                                    {item.name}
                                  </span>
                                  <span className="editor-media-tile__dots">
                                    {item.beats_ready && (
                                      <span
                                        className="editor-dot editor-dot--beat"
                                        title={t("editor.library.detectBeats")}
                                      />
                                    )}
                                    {item.transcript_ready && (
                                      <span
                                        className="editor-dot editor-dot--stt"
                                        title={t("editor.library.captionedBadge")}
                                      />
                                    )}
                                    {item.scene_tags && item.scene_tags.length > 0 && (
                                      <span
                                        className="editor-dot"
                                        title={item.scene_tags.join(", ")}
                                      />
                                    )}
                                  </span>
                                </div>
                              </div>

                              {(isExpanded || (hit && hit.match_fields.length > 0)) && (
                                <div className="editor-media-tile__drawer">
                                  {hit && hit.match_fields.length > 0 && (
                                    <div className="editor-tag-list">
                                      {hit.match_fields.map((mf) => (
                                        <span key={mf} className="editor-tag">
                                          {t(`editor.library.matchField.${mf}` as never)}
                                        </span>
                                      ))}
                                      {hit.transcript_matches?.map((tm) => (
                                        <button
                                          key={tm.block_id}
                                          type="button"
                                          className="editor-tag editor-tag--clickable"
                                          onClick={() => setPlayheadMs(tm.start_ms)}
                                          title={tm.text}
                                        >
                                          {(tm.start_ms / 1000).toFixed(1)}s
                                        </button>
                                      ))}
                                    </div>
                                  )}
                                  {isExpanded && renderItemDetails(item, true)}
                                </div>
                              )}
                            </React.Fragment>
                          );
                        })}
                      </div>
                    )}
                  </>
                );
              }

              return (
                <>
                  {folderBar}
                  <datalist id="editor-media-folder-options">
                    {folders.map((fn) => (
                      <option key={fn} value={fn} />
                    ))}
                  </datalist>
                  {visibleItems.length === 0 ? (
                    <div className="editor-pane__empty">{t("editor.library.folderEmpty")}</div>
                  ) : (
                    visibleItems.map((item) => {
                      const hit = hitMap.get(item.id);
                      const kindKey = `editor.clipKind.${item.kind}`;
                      return (
                        <div
                          key={item.id}
                          className="editor-media-card"
                          draggable
                          onDragStart={(e) => {
                            e.dataTransfer.setData("application/x-dezuxk-media-id", item.id);
                            e.dataTransfer.effectAllowed = "copyMove";
                          }}
                          onDoubleClick={() => void addMediaItemToTimeline(item)}
                        >
                          <div className="editor-media-card__top">
                            <span className="editor-media-row__icon">
                              {item.kind === "video" ? (
                                <Film size={14} />
                              ) : item.kind === "audio" ? (
                                <Music size={14} />
                              ) : (
                                <ImageIcon size={14} />
                              )}
                            </span>
                            <div className="editor-media-row__info">
                              <div className="editor-media-row__name" title={item.name}>
                                {item.name}
                              </div>
                              <div className="editor-media-row__meta">
                                <span>{isMessageKey(kindKey) ? t(kindKey) : item.kind}</span>
                                {item.duration_ms ? (
                                  <span>{(item.duration_ms / 1000).toFixed(1)}s</span>
                                ) : null}
                                {item.proxy_path ? (
                                  <span>{t("editor.library.proxyBadge")}</span>
                                ) : null}
                                {item.beats_ready && item.bpm ? (
                                  <span>
                                    {t("editor.library.bpmBadge", { bpm: Math.round(item.bpm) })}
                                  </span>
                                ) : null}
                                {item.transcript_ready ? (
                                  <span>{t("editor.library.captionedBadge")}</span>
                                ) : null}
                              </div>
                            </div>
                            <Button
                              variant="ghost"
                              size="xs"
                              iconOnly
                              onClick={() => void addMediaItemToTimeline(item)}
                              title={t("editor.library.insertClip")}
                              aria-label={t("editor.library.insertClip")}
                            >
                              <Plus size={13} />
                            </Button>
                          </div>

                          {hit && hit.match_fields.length > 0 && (
                            <div className="editor-tag-list">
                              {hit.match_fields.map((mf) => (
                                <span key={mf} className="editor-tag">
                                  {t(`editor.library.matchField.${mf}` as never)}
                                </span>
                              ))}
                              {hit.transcript_matches?.map((tm) => (
                                <button
                                  key={tm.block_id}
                                  type="button"
                                  className="editor-tag editor-tag--clickable"
                                  onClick={() => setPlayheadMs(tm.start_ms)}
                                  title={tm.text}
                                >
                                  {(tm.start_ms / 1000).toFixed(1)}s
                                </button>
                              ))}
                            </div>
                          )}

                          {renderItemDetails(item, false)}
                        </div>
                      );
                    })
                  )}
                </>
              );
            })()}
          </div>
        )}

        {tab === "transitions" && (
          <div className="editor-transitions">
            <div className="editor-transitions__hint">{t("editor.library.transitionDragHint")}</div>
            <div className="editor-transitions-grid">
              {EditorTransitionKindValues.map((kind) => {
                const labelKey = `editor.inspector.transition.${kind}`;
                const label = isMessageKey(labelKey) ? t(labelKey) : kind;
                return (
                  <div
                    key={kind}
                    className="editor-transition-card"
                    data-testid={`transition-card-${kind}`}
                    draggable
                    onDragStart={(e) => {
                      document.body.setAttribute("data-editor-transition-drag", "1");
                      e.dataTransfer.setData("application/x-dezuxk-transition-kind", kind);
                      e.dataTransfer.effectAllowed = "copy";
                    }}
                    onDragEnd={() => {
                      document.body.removeAttribute("data-editor-transition-drag");
                    }}
                    onDoubleClick={() => {
                      const targetId = selectedClipIds[0];
                      if (!targetId) return;
                      const found = doc.tracks
                        .flatMap((tr) => tr.clips)
                        .find((cl) => cl.id === targetId);
                      if (!found || found.kind === "audio" || found.kind === "text") return;
                      void applyOps(
                        [
                          {
                            op: "update_clip",
                            clip_id: found.id,
                            transition_in: { kind, duration_ms: 500 },
                          },
                        ],
                        t("editor.op.transition")
                      );
                    }}
                  >
                    <div
                      className={`editor-transition-card__preview editor-transition-card__preview--${kind}`}
                      aria-hidden="true"
                    />
                    <span className="editor-transition-card__label">{label}</span>
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {tab === "library" && (
          <div className="editor-media-list">
            {globalAssets.map((asset) => {
              const assetKindKey = `editor.clipKind.${asset.kind}`;
              return (
                <div key={asset.id} className="editor-media-row">
                  <span className="editor-media-row__icon">
                    {asset.kind === "audio" ? (
                      <Music size={14} />
                    ) : asset.kind === "image" ? (
                      <ImageIcon size={14} />
                    ) : (
                      <Film size={14} />
                    )}
                  </span>
                  <div className="editor-media-row__info">
                    <div className="editor-media-row__name">
                      {asset.file_path.split(/[\\/]/).pop()}
                    </div>
                    <div className="editor-media-row__meta">
                      <span>{isMessageKey(assetKindKey) ? t(assetKindKey) : asset.kind}</span>
                      {asset.duration_sec ? <span>{asset.duration_sec.toFixed(1)}s</span> : null}
                    </div>
                  </div>
                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    onClick={() => void importMedia({ asset_ids: [asset.id] })}
                    title={t("editor.library.addToBin")}
                    aria-label={t("editor.library.addToBin")}
                  >
                    <Plus size={13} />
                  </Button>
                </div>
              );
            })}
          </div>
        )}

        {tab === "studio" && (
          <div className="editor-media-list">
            {studioShots.map((sh) => {
              const path = sh.video_path || sh.keyframe_path;
              const assetId = sh.video_asset_id || sh.keyframe_asset_id;
              return (
                <div key={sh.id} className="editor-media-row">
                  <span className="editor-media-row__icon">
                    <Clapperboard size={14} />
                  </span>
                  <div className="editor-media-row__info">
                    <div className="editor-media-row__name">
                      #{sh.seq} {sh.title}
                    </div>
                    <div className="editor-media-row__meta">
                      <span>{sh.duration_sec}s</span>
                      {sh.video_path ? (
                        <span>{t("editor.library.videoReadyBadge")}</span>
                      ) : sh.keyframe_path ? (
                        <span>{t("editor.library.keyframeBadge")}</span>
                      ) : null}
                    </div>
                  </div>
                  {path && (
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() =>
                        void importMedia({
                          ...(assetId ? { asset_ids: [assetId] } : { paths: [path] }),
                        })
                      }
                      title={t("editor.library.addToBin")}
                      aria-label={t("editor.library.addToBin")}
                    >
                      <Plus size={13} />
                    </Button>
                  )}
                </div>
              );
            })}
          </div>
        )}

        {tab === "generators" && (
          <div className="editor-generators">
            <div className="editor-generators__group">
              <div className="editor-generators__label">
                <Type size={13} />
                <span>{t("editor.generator.textPresets")}</span>
              </div>
              <Button
                variant="secondary"
                size="xs"
                onClick={() =>
                  void addTextClip(
                    t("editor.generator.titleClip"),
                    t("editor.generator.sampleTitle"),
                    0.5,
                    64
                  )
                }
              >
                <Plus size={12} />
                <span>{t("editor.generator.titleClip")}</span>
              </Button>
              <Button
                variant="secondary"
                size="xs"
                onClick={() =>
                  void addTextClip(
                    t("editor.generator.subtitleClip"),
                    t("editor.generator.sampleSubtitle"),
                    0.86,
                    42
                  )
                }
              >
                <Plus size={12} />
                <span>{t("editor.generator.subtitleClip")}</span>
              </Button>
            </div>

            <div className="editor-generators__group">
              <div className="editor-generators__label">
                <Square size={13} />
                <span>{t("editor.generator.solidColors")}</span>
              </div>
              <div className="editor-swatches">
                {SOLID_COLOR_PRESETS.map((hex) => (
                  <button
                    key={hex}
                    type="button"
                    className="editor-swatch-btn"
                    style={{ backgroundColor: hex }}
                    onClick={() => void addSolidClip(hex)}
                    title={`${t("editor.generator.solid")} ${hex}`}
                    aria-label={`${t("editor.generator.solid")} ${hex}`}
                  />
                ))}
              </div>
            </div>

            <div className="editor-generators__hint">
              {t("editor.generator.hint", {
                dur: (computeDocumentDurationMs(doc) / 1000).toFixed(1),
              })}
            </div>
          </div>
        )}
      </div>
    </aside>
  );
};
