import React, { useEffect, useRef, useState } from "react";
import { ArrowLeft, Download, Keyboard, Redo2, Undo2 } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { ErrorText } from "../../../components/ui/ErrorText";
import { useT } from "../../../lib/i18n";
import { loadShortcuts, matchShortcutAction, isEditableTarget } from "../core/shortcuts";
import { stepFrames } from "../core/timelineMath";
import type { ShortcutMap } from "../core/types";
import { useEditorStore } from "../useEditorStore";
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

  const [showExport, setShowExport] = useState(false);
  const [showShortcuts, setShowShortcuts] = useState(false);
  const [shortcuts, setShortcuts] = useState<ShortcutMap>(() => loadShortcuts());

  const splitCleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    return () => {
      splitCleanupRef.current?.();
    };
  }, []);

  // Global keyboard shortcuts when focus is not inside text inputs or modals.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        showExport ||
        showShortcuts ||
        document.querySelector('[role="dialog"][aria-modal="true"], dialog[open]')
      ) {
        return;
      }
      if (isEditableTarget(e.target)) return;
      const action = matchShortcutAction(e, shortcuts);
      if (!action) return;
      e.preventDefault();
      const st = useEditorStore.getState();
      const fps = st.snapshot?.document.fps ?? 30;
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
          st.setPlayheadMs(stepFrames(st.playheadMs, fps, -1));
          break;
        case "step_forward":
          st.setPlaying(false);
          st.setPlayheadMs(stepFrames(st.playheadMs, fps, 1));
          break;
        case "set_in":
          void st.applyOps(
            [{ op: "set_in_out", in_point_ms: st.playheadMs }],
            t("editor.op.setIn")
          );
          break;
        case "set_out":
          void st.applyOps(
            [{ op: "set_in_out", out_point_ms: st.playheadMs }],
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
                  time_ms: st.playheadMs,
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
              [{ op: "split_clip", clip_id: cid, split_time_ms: st.playheadMs, keep_linked: true }],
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
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [shortcuts, t, showExport, showShortcuts]);

  if (!snapshot) return null;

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
          libraryWidthPx: Math.min(480, Math.max(180, origLib + (ev.clientX - startX))),
        });
      } else if (axis === "inspector") {
        setPaneSizes({
          inspectorWidthPx: Math.min(480, Math.max(200, origInsp - (ev.clientX - startX))),
        });
      } else {
        setPaneSizes({
          timelineHeightPx: Math.min(520, Math.max(180, origTl - (ev.clientY - startY))),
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
    <div className="editor-workspace">
      <header className="editor-topbar">
        <div className="editor-topbar__left">
          <Button variant="ghost" size="xs" onClick={closeProject}>
            <ArrowLeft size={14} />
            <span>{t("editor.workspace.backToLobby")}</span>
          </Button>
          <span className="editor-topbar__title">{snapshot.record.title}</span>
          <span className="editor-badge">
            {snapshot.document.width}x{snapshot.document.height} · {snapshot.document.fps}fps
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
            onClick={() => setShowShortcuts(true)}
            title={t("editor.shortcuts.title")}
            aria-label={t("editor.shortcuts.title")}
          >
            <Keyboard size={14} />
          </Button>

          <Button variant="primary" size="xs" onClick={() => setShowExport(true)}>
            <Download size={13} />
            <span>{t("editor.export.button")}</span>
          </Button>
        </div>
      </header>

      {error && (
        <div className="editor-error-banner">
          <ErrorText error={error} onDismiss={clearError} />
        </div>
      )}

      <div className="editor-workspace__upper">
        <div className="editor-slot" style={{ width: `${paneSizes.libraryWidthPx}px` }}>
          <MediaLibraryPanel />
        </div>
        <div
          className="editor-splitter editor-splitter--v"
          onMouseDown={(e) => startSplitResize("library", e)}
          role="separator"
          aria-orientation="vertical"
        />
        <div className="editor-slot editor-slot--center">
          <PreviewViewer />
        </div>
        <div
          className="editor-splitter editor-splitter--v"
          onMouseDown={(e) => startSplitResize("inspector", e)}
          role="separator"
          aria-orientation="vertical"
        />
        <div className="editor-slot" style={{ width: `${paneSizes.inspectorWidthPx}px` }}>
          <ContextInspector />
        </div>
      </div>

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

      {showExport && <ExportDialog onClose={() => setShowExport(false)} />}
      {showShortcuts && (
        <ShortcutsDialog onClose={() => setShowShortcuts(false)} onUpdated={setShortcuts} />
      )}
    </div>
  );
};
