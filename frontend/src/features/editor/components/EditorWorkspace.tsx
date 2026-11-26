import React, { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Command, Download, Keyboard, Redo2, Undo2 } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { ErrorText } from "../../../components/ui/ErrorText";
import { getBridge, isDesktop } from "../../../lib/bridge";
import { useT } from "../../../lib/i18n";
import { uploadMediaFile } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { isEditableTarget, loadShortcuts, matchShortcutAction } from "../core/shortcuts";
import { stepFrames } from "../core/timelineMath";
import type { ShortcutMap } from "../core/types";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";
import { CommandPalette, type CommandPaletteItem } from "./CommandPalette";
import { ContextInspector } from "./ContextInspector";
import { ExportDialog } from "./ExportDialog";
import { MagicPopover } from "./MagicPopover";
import { MediaLibraryPanel } from "./MediaLibraryPanel";
import { PreviewViewer } from "./PreviewViewer";
import { ShortcutsDialog } from "./ShortcutsDialog";
import { TimelinePanel } from "./TimelinePanel";

export const EditorWorkspace: React.FC = () => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const paneSizes = useEditorStore((s) => s.paneSizes);
  const error = useEditorStore((s) => s.error);
  const clearError = useEditorStore((s) => s.clearError);
  const closeProject = useEditorStore((s) => s.closeProject);
  const undo = useEditorStore((s) => s.undo);
  const redo = useEditorStore((s) => s.redo);
  const setPaneSizes = useEditorStore((s) => s.setPaneSizes);
  const importMedia = useEditorStore((s) => s.importMedia);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const [showExport, setShowExport] = useState(false);
  const [showShortcuts, setShowShortcuts] = useState(false);
  const [showPalette, setShowPalette] = useState(false);
  const [viewerOnly, setViewerOnly] = useState(false);
  const [dropActive, setDropActive] = useState(false);
  const [shortcuts, setShortcuts] = useState<ShortcutMap>(() => loadShortcuts());

  const splitCleanupRef = useRef<(() => void) | null>(null);
  const quickFileRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    return () => {
      splitCleanupRef.current?.();
    };
  }, []);

  // Global keyboard shortcuts when focus is not inside text inputs or modals.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        (e.ctrlKey || e.metaKey) &&
        e.key.toLowerCase() === "p" &&
        !showExport &&
        !showShortcuts
      ) {
        e.preventDefault();
        setShowPalette((v) => !v);
        return;
      }
      if (
        showExport ||
        showShortcuts ||
        showPalette ||
        document.querySelector('[role="dialog"][aria-modal="true"], dialog[open]')
      ) {
        return;
      }
      if (e.key === "Escape" && viewerOnly) {
        e.preventDefault();
        setViewerOnly(false);
        return;
      }
      if (isEditableTarget(e.target)) return;

      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "i") {
        e.preventDefault();
        if (isDesktop()) {
          const bridge = getBridge();
          if (bridge) {
            void bridge.BrowseMediaFiles(t("editor.library.pickMedia")).then((files) => {
              if (files.length > 0) {
                void importMedia({ paths: files });
              }
            });
          }
        } else {
          quickFileRef.current?.click();
        }
        return;
      }

      const action = matchShortcutAction(e, shortcuts);
      if (!action) return;
      e.preventDefault();
      const st = useEditorStore.getState();
      const fps = st.snapshot?.document.fps ?? 30;
      const curPlayheadMs = editorClock.getPlayheadMs();
      switch (action) {
        case "tool_select":
          st.setToolMode("select");
          break;
        case "tool_razor":
          st.setToolMode("razor");
          break;
        case "toggle_play":
          st.setPlaying(!st.playing);
          break;
        case "shuttle_back":
          st.setShuttleRate(
            st.playing && st.shuttleRate < 0 ? Math.max(-4, st.shuttleRate * 2) : -1
          );
          st.setPlaying(true);
          break;
        case "shuttle_stop":
          st.setPlaying(false);
          break;
        case "shuttle_forward":
          st.setShuttleRate(st.playing && st.shuttleRate > 0 ? Math.min(4, st.shuttleRate * 2) : 1);
          st.setPlaying(true);
          break;
        case "step_back":
          st.setPlaying(false);
          st.setPlayheadMs(stepFrames(curPlayheadMs, fps, -1));
          break;
        case "step_forward":
          st.setPlaying(false);
          st.setPlayheadMs(stepFrames(curPlayheadMs, fps, 1));
          break;
        case "set_in":
          void st.applyOps(
            [{ op: "set_in_out", in_point_ms: curPlayheadMs }],
            t("editor.op.setIn")
          );
          break;
        case "set_out":
          void st.applyOps(
            [{ op: "set_in_out", out_point_ms: curPlayheadMs }],
            t("editor.op.setOut")
          );
          break;
        case "add_marker":
          void st.applyOps(
            [
              {
                op: "add_marker",
                marker: {
                  id: "",
                  time_ms: curPlayheadMs,
                  name: t("editor.timeline.defaultMarkerName"),
                },
              },
            ],
            t("editor.op.addMarker")
          );
          break;
        case "split": {
          const cid = st.selectedClipIds[0];
          if (cid) {
            void st.applyOps(
              [{ op: "split_clip", clip_id: cid, split_time_ms: curPlayheadMs, keep_linked: true }],
              t("editor.op.splitClip")
            );
          }
          break;
        }
        case "undo":
          void st.undo();
          break;
        case "redo":
          void st.redo();
          break;
        case "delete":
          if (st.selectedClipIds.length > 0) {
            void st.applyOps(
              [
                {
                  op: "delete_clips",
                  clip_ids: st.selectedClipIds,
                  ripple: false,
                  keep_linked: true,
                },
              ],
              t("editor.op.deleteClips")
            );
            st.selectClips([]);
          }
          break;
        case "ripple_delete":
          if (st.selectedClipIds.length > 0) {
            void st.applyOps(
              [
                {
                  op: "delete_clips",
                  clip_ids: st.selectedClipIds,
                  ripple: true,
                  keep_linked: true,
                },
              ],
              t("editor.op.rippleDelete")
            );
            st.selectClips([]);
          }
          break;
        case "toggle_sticky":
          st.toggleOption("sticky");
          break;
        case "toggle_snap":
          st.toggleOption("snap");
          break;
        case "open_command_palette":
          setShowPalette((v) => !v);
          break;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [shortcuts, t, showExport, showShortcuts, showPalette, viewerOnly, importMedia]);

  const commandItems = useMemo<CommandPaletteItem[]>(() => {
    if (!snapshot) return [];
    const st = useEditorStore.getState();
    const doc = snapshot.document;
    const fps = doc.fps || 30;
    const curMs = editorClock.getPlayheadMs();
    const selectedId = st.selectedClipIds[0];
    const hasSel = st.selectedClipIds.length > 0;
    const hasMedia = doc.media_bin.length > 0;
    return [
      {
        id: "play-pause",
        category: t("editor.commandPalette.catPlayback"),
        label: st.playing ? t("editor.preview.pause") : t("editor.preview.play"),
        shortcut: shortcuts.toggle_play,
        keywords: "play pause transport",
        onRun: () => useEditorStore.getState().setPlaying(!useEditorStore.getState().playing),
      },
      {
        id: "step-back",
        category: t("editor.commandPalette.catPlayback"),
        label: t("editor.preview.prevFrame"),
        shortcut: shortcuts.step_back,
        onRun: () => {
          useEditorStore.getState().setPlaying(false);
          useEditorStore.getState().setPlayheadMs(stepFrames(curMs, fps, -1));
        },
      },
      {
        id: "step-forward",
        category: t("editor.commandPalette.catPlayback"),
        label: t("editor.preview.nextFrame"),
        shortcut: shortcuts.step_forward,
        onRun: () => {
          useEditorStore.getState().setPlaying(false);
          useEditorStore.getState().setPlayheadMs(stepFrames(curMs, fps, 1));
        },
      },
      {
        id: "set-in",
        category: t("editor.commandPalette.catPlayback"),
        label: t("editor.op.setIn"),
        shortcut: shortcuts.set_in,
        onRun: () =>
          void useEditorStore
            .getState()
            .applyOps([{ op: "set_in_out", in_point_ms: curMs }], t("editor.op.setIn")),
      },
      {
        id: "set-out",
        category: t("editor.commandPalette.catPlayback"),
        label: t("editor.op.setOut"),
        shortcut: shortcuts.set_out,
        onRun: () =>
          void useEditorStore
            .getState()
            .applyOps([{ op: "set_in_out", out_point_ms: curMs }], t("editor.op.setOut")),
      },
      {
        id: "add-marker",
        category: t("editor.commandPalette.catTimeline"),
        label: t("editor.timeline.addMarker"),
        shortcut: shortcuts.add_marker,
        onRun: () =>
          void useEditorStore.getState().applyOps(
            [
              {
                op: "add_marker",
                marker: {
                  id: "",
                  time_ms: curMs,
                  name: t("editor.timeline.defaultMarkerName"),
                },
              },
            ],
            t("editor.op.addMarker")
          ),
      },
      {
        id: "split-clip",
        category: t("editor.commandPalette.catEdit"),
        label: t("editor.timeline.split"),
        shortcut: shortcuts.split,
        disabled: !selectedId,
        onRun: () => {
          const cid = useEditorStore.getState().selectedClipIds[0];
          if (cid) {
            void useEditorStore.getState().applyOps(
              [
                {
                  op: "split_clip",
                  clip_id: cid,
                  split_time_ms: editorClock.getPlayheadMs(),
                  keep_linked: true,
                },
              ],
              t("editor.op.splitClip")
            );
          }
        },
      },
      {
        id: "ripple-delete",
        category: t("editor.commandPalette.catEdit"),
        label: t("editor.timeline.rippleDelete"),
        shortcut: shortcuts.ripple_delete,
        disabled: !hasSel,
        onRun: () => {
          const ids = useEditorStore.getState().selectedClipIds;
          if (ids.length > 0) {
            void useEditorStore
              .getState()
              .applyOps(
                [{ op: "delete_clips", clip_ids: ids, ripple: true, keep_linked: true }],
                t("editor.op.rippleDelete")
              );
            useEditorStore.getState().selectClips([]);
          }
        },
      },
      {
        id: "undo",
        category: t("editor.commandPalette.catEdit"),
        label: t("editor.workspace.undo"),
        shortcut: shortcuts.undo,
        disabled: !snapshot.can_undo,
        onRun: () => void useEditorStore.getState().undo(),
      },
      {
        id: "redo",
        category: t("editor.commandPalette.catEdit"),
        label: t("editor.workspace.redo"),
        shortcut: shortcuts.redo,
        disabled: !snapshot.can_redo,
        onRun: () => void useEditorStore.getState().redo(),
      },
      {
        id: "toggle-sticky",
        category: t("editor.commandPalette.catTimeline"),
        label: t("editor.timeline.toggle.sticky"),
        shortcut: shortcuts.toggle_sticky,
        onRun: () => useEditorStore.getState().toggleOption("sticky"),
      },
      {
        id: "toggle-snap",
        category: t("editor.commandPalette.catTimeline"),
        label: t("editor.timeline.toggle.snap"),
        shortcut: shortcuts.toggle_snap,
        onRun: () => useEditorStore.getState().toggleOption("snap"),
      },
      {
        id: "toggle-razor",
        category: t("editor.commandPalette.catTimeline"),
        label: t("editor.timeline.toolRazor"),
        shortcut: shortcuts.tool_razor,
        onRun: () => {
          const curTool = useEditorStore.getState().toolMode;
          useEditorStore.getState().setToolMode(curTool === "razor" ? "select" : "razor");
        },
      },
      {
        id: "auto-level",
        category: t("editor.commandPalette.catMagic"),
        label: t("editor.inspector.autoLevelBtn"),
        disabled: !hasSel,
        onRun: () => {
          const ids = useEditorStore.getState().selectedClipIds;
          if (ids.length > 0) {
            void useEditorStore.getState().autoLevelClips(ids, -14);
          }
        },
      },
      {
        id: "cut-to-beat",
        category: t("editor.commandPalette.catMagic"),
        label: t("editor.timeline.cutToBeat"),
        disabled: !hasMedia,
        onRun: () => void useEditorStore.getState().cutToBeat({}),
      },
      {
        id: "export",
        category: t("editor.commandPalette.catProject"),
        label: t("editor.export.button"),
        keywords: "render mp4 webm mov mp3 wav",
        onRun: () => setShowExport(true),
      },
      {
        id: "shortcuts",
        category: t("editor.commandPalette.catProject"),
        label: t("editor.shortcuts.title"),
        onRun: () => setShowShortcuts(true),
      },
    ];
  }, [snapshot, shortcuts, t]);

  if (!snapshot) return null;

  const uploadDroppedOrSelectedFiles = async (fileList: FileList | null) => {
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
  };

  const startSplitResize = (axis: "library" | "inspector" | "timeline", e: React.MouseEvent) => {
    e.preventDefault();
    splitCleanupRef.current?.();
    const startX = e.clientX;
    const startY = e.clientY;
    const {
      libraryWidthPx: origLib,
      inspectorWidthPx: origInsp,
      timelineHeightPx: origTl,
    } = useEditorStore.getState().paneSizes;

    const onMove = (ev: MouseEvent) => {
      if (axis === "library") {
        setPaneSizes({
          libraryWidthPx: Math.min(440, Math.max(190, origLib + (ev.clientX - startX))),
        });
      } else if (axis === "inspector") {
        setPaneSizes({
          inspectorWidthPx: Math.min(460, Math.max(220, origInsp - (ev.clientX - startX))),
        });
      } else {
        setPaneSizes({
          timelineHeightPx: Math.min(540, Math.max(180, origTl - (ev.clientY - startY))),
        });
      }
    };
    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      if (splitCleanupRef.current === cleanup) {
        splitCleanupRef.current = null;
      }
    };
    const onUp = () => {
      cleanup();
    };
    splitCleanupRef.current = cleanup;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  return (
    <div
      className={`editor-workspace ${dropActive ? "editor-workspace--drop-active" : ""}`}
      onDragOver={(e) => {
        if (
          e.dataTransfer?.types?.includes("Files") &&
          !e.dataTransfer.types.includes("application/x-dezuxk-media-id")
        ) {
          e.preventDefault();
          setDropActive(true);
        }
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) {
          setDropActive(false);
        }
      }}
      onDrop={(e) => {
        setDropActive(false);
        if (
          e.dataTransfer?.files?.length &&
          !e.dataTransfer.types.includes("application/x-dezuxk-media-id")
        ) {
          e.preventDefault();
          void uploadDroppedOrSelectedFiles(e.dataTransfer.files);
        }
      }}
    >
      <input
        ref={quickFileRef}
        type="file"
        multiple
        accept="video/*,audio/*,image/*"
        hidden
        onChange={(e) => {
          void uploadDroppedOrSelectedFiles(e.target.files);
          e.target.value = "";
        }}
      />

      <header className="editor-topbar">
        <div className="editor-topbar__left">
          <Button variant="ghost" size="xs" onClick={closeProject}>
            <ArrowLeft size={14} />
            <span>{t("editor.workspace.backToLobby")}</span>
          </Button>
          <span className="editor-topbar__title">{snapshot.record.title}</span>
          <span className="editor-badge">
            {snapshot.document.width}×{snapshot.document.height} · {snapshot.document.fps}fps
          </span>
        </div>

        <div className="editor-topbar__right">
          <Button
            variant="ghost"
            size="xs"
            disabled={!snapshot.can_undo}
            onClick={() => void undo()}
            title={
              snapshot.undo_label
                ? `${t("editor.workspace.undo")}: ${snapshot.undo_label}`
                : t("editor.workspace.undo")
            }
          >
            <Undo2 size={13} />
            <span>{t("editor.workspace.undo")}</span>
          </Button>
          <Button
            variant="ghost"
            size="xs"
            disabled={!snapshot.can_redo}
            onClick={() => void redo()}
            title={
              snapshot.redo_label
                ? `${t("editor.workspace.redo")}: ${snapshot.redo_label}`
                : t("editor.workspace.redo")
            }
          >
            <Redo2 size={13} />
            <span>{t("editor.workspace.redo")}</span>
          </Button>

          <MagicPopover />

          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => setShowPalette(true)}
            title={t("editor.commandPalette.title")}
            aria-label={t("editor.commandPalette.title")}
          >
            <Command size={14} />
          </Button>

          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => setShowShortcuts(true)}
            title={t("editor.shortcuts.title")}
            aria-label={t("editor.shortcuts.title")}
          >
            <Keyboard size={14} />
          </Button>

          <button type="button" className="editor-export-btn" onClick={() => setShowExport(true)}>
            <Download size={12} />
            <span>{t("editor.export.button")}</span>
          </button>
        </div>
      </header>

      {error && (
        <div className="editor-error-banner">
          <ErrorText error={error} onDismiss={clearError} />
        </div>
      )}

      <div className="editor-workspace__upper">
        {!viewerOnly && (
          <>
            <div className="editor-slot" style={{ width: `${paneSizes.libraryWidthPx}px` }}>
              <MediaLibraryPanel />
            </div>
            <div
              className="editor-splitter editor-splitter--v"
              onMouseDown={(e) => startSplitResize("library", e)}
              role="separator"
              aria-orientation="vertical"
            />
          </>
        )}

        <div className="editor-slot editor-slot--center">
          <PreviewViewer
            viewerOnly={viewerOnly}
            onToggleViewerOnly={() => setViewerOnly((v) => !v)}
          />
        </div>

        {!viewerOnly && (
          <>
            <div
              className="editor-splitter editor-splitter--v"
              onMouseDown={(e) => startSplitResize("inspector", e)}
              role="separator"
              aria-orientation="vertical"
            />
            <div className="editor-slot" style={{ width: `${paneSizes.inspectorWidthPx}px` }}>
              <ContextInspector />
            </div>
          </>
        )}
      </div>

      {!viewerOnly && (
        <>
          <div
            className="editor-splitter editor-splitter--h"
            onMouseDown={(e) => startSplitResize("timeline", e)}
            role="separator"
            aria-orientation="horizontal"
          />
          <div
            className="editor-workspace__lower"
            style={{ height: `${paneSizes.timelineHeightPx}px` }}
          >
            <TimelinePanel shortcuts={shortcuts} />
          </div>
        </>
      )}

      <CommandPalette
        open={showPalette}
        items={commandItems}
        onClose={() => setShowPalette(false)}
      />
      {showExport && <ExportDialog onClose={() => setShowExport(false)} />}
      {showShortcuts && (
        <ShortcutsDialog onClose={() => setShowShortcuts(false)} onUpdated={setShortcuts} />
      )}
    </div>
  );
};
