import React, { useCallback, useEffect, useMemo, useRef } from "react";
import { useInRouterContext, useLocation } from "react-router-dom";
import type { EditorNavState } from "../../app/navigation";
import { onFileDrop } from "../../lib/bridge";
import { Actions, NodeTypes } from "../../contracts/generated";
import { useT } from "../../lib/i18n";
import { rtClient } from "../../lib/rtClient";
import { useAgentScreenContext } from "../agent/screenContext";
import { useConnectionStore } from "../connection/useConnectionStore";
import { EditorLobby } from "./components/EditorLobby";
import { EditorWorkspace } from "./components/EditorWorkspace";
import { computeDocumentDurationMs } from "./core/timelineMath";
import { useEditorStore } from "./useEditorStore";
import "./EditorView.css";

const RouterLocationStateSync: React.FC<{
  onNavState: (st: EditorNavState | null, locKey: string) => void;
}> = ({ onNavState }) => {
  const loc = useLocation();
  useEffect(() => {
    onNavState((loc.state as EditorNavState | null) ?? null, loc.key);
  }, [loc.key, loc.state, onNavState]);
  return null;
};

export const EditorView: React.FC = () => {
  const t = useT();
  const inRouter = useInRouterContext();
  const connected = useConnectionStore((s) => s.status === "connected");
  const snapshot = useEditorStore((s) => s.snapshot);
  // Only subscribe to playheadMs when paused so playback ticks never re-render EditorView at 60fps.
  const pausedPlayheadMs = useEditorStore((s) => (s.playing ? null : s.playheadMs));
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const fetchProjects = useEditorStore((s) => s.fetchProjects);
  const openProject = useEditorStore((s) => s.openProject);
  const openFromStudio = useEditorStore((s) => s.openFromStudio);
  const createProject = useEditorStore((s) => s.createProject);
  const importMedia = useEditorStore((s) => s.importMedia);

  const handledNavRef = useRef<string>("");

  useEffect(() => {
    if (connected) {
      void fetchProjects();
    }
  }, [connected, fetchProjects]);

  // Native Windows drag-and-drop onto /editor window imports files into the active project bin.
  useEffect(() => {
    return onFileDrop((_x, _y, paths) => {
      if (paths.length === 0) return;
      const curId = useEditorStore.getState().activeProjectId;
      if (curId) {
        void importMedia({ project_id: curId, paths });
      }
    });
  }, [importMedia]);

  const handleNavState = useCallback(
    (navState: EditorNavState | null, locKey: string) => {
      if (!connected || !navState) return;
      const sig = JSON.stringify({ key: locKey, state: navState });
      if (handledNavRef.current === sig) return;
      handledNavRef.current = sig;

      void (async () => {
        let targetProjectId = navState.projectId || useEditorStore.getState().activeProjectId;
        if (!targetProjectId && navState.studioEpisodeId) {
          const opened = await openFromStudio(navState.studioEpisodeId);
          targetProjectId = opened?.record.id ?? null;
        } else if (navState.projectId) {
          const opened = await openProject(navState.projectId);
          targetProjectId = opened?.record.id ?? null;
        }

        if ((navState.importAssetIds?.length || navState.importPaths?.length) && !targetProjectId) {
          const created = await createProject({ title: t("editor.lobby.untitledProject") });
          targetProjectId = created?.record.id ?? null;
        }
        if (targetProjectId && (navState.importAssetIds?.length || navState.importPaths?.length)) {
          await importMedia({
            project_id: targetProjectId,
            asset_ids: navState.importAssetIds,
            paths: navState.importPaths,
          });
        }
      })();
    },
    [connected, openFromStudio, openProject, createProject, importMedia, t]
  );

  const doc = snapshot?.document ?? null;
  const mediaFiles = useMemo(
    () => (doc ? doc.media_bin.map((m) => m.media_path).filter(Boolean) : []),
    [doc]
  );
  const selectedAssetIds = useMemo(
    () => (doc ? doc.media_bin.map((m) => m.asset_id ?? "").filter(Boolean) : []),
    [doc]
  );
  const durationMs = useMemo(() => computeDocumentDurationMs(doc), [doc]);

  useAgentScreenContext({
    feature: snapshot ? NodeTypes.EDITOR_EXPORT : Actions.EDITOR_PROJECT_LIST,
    selected_files: mediaFiles,
    selected_asset_ids: selectedAssetIds,
    settings: snapshot
      ? {
          project_id: snapshot.record.id,
          project_title: snapshot.record.title,
          revision: String(snapshot.document.revision),
          ...(pausedPlayheadMs != null ? { playhead_ms: String(pausedPlayheadMs) } : {}),
          duration_ms: String(durationMs),
          ...(selectedClipIds.length > 0 ? { selected_clip_ids: selectedClipIds.join(",") } : {}),
        }
      : {},
    last_result: snapshot ? `${snapshot.record.title} rev=${snapshot.document.revision}` : "lobby",
  });

  // Ensure rtClient is referenced cleanly even when mounted in isolation.
  void rtClient;

  return (
    <div className="editor-root">
      {inRouter && <RouterLocationStateSync onNavState={handleNavState} />}
      {snapshot ? <EditorWorkspace /> : <EditorLobby />}
    </div>
  );
};

export default EditorView;
