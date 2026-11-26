import React, { useEffect, useRef, useState } from "react";
import { useInRouterContext, useNavigate } from "react-router-dom";
import { Clapperboard, Download, Film, FolderOpen, Loader2, Play } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { ErrorText } from "../../components/ui/ErrorText";
import type { EditorNavState } from "../../app/navigation";
import { Actions, NodeTypes, type StudioEpisodeDetailResult } from "../../contracts/generated";
import { isDesktop } from "../../lib/bridge";
import { useT } from "../../lib/i18n";
import { saveMediaToDevice } from "../../lib/rtClient/media";
import { rtClient, toActionError, type ActionError } from "../../lib/rtClient";
import { useConnectionStore } from "../connection/useConnectionStore";
import { useNodeSpecsStore } from "../workflow/useNodeSpecs";
import { SignedStudioVideo } from "./SignedStudioMedia";
import { useStudioStore } from "./useStudioStore";

const RouterNavigateBridge: React.FC<{
  navRef: React.MutableRefObject<((path: string, opts?: { state?: unknown }) => void) | null>;
}> = ({ navRef }) => {
  const navigate = useNavigate();
  useEffect(() => {
    navRef.current = navigate;
  }, [navigate, navRef]);
  return null;
};

export const ExportStagePanel: React.FC<{
  detail: StudioEpisodeDetailResult;
}> = ({ detail }) => {
  const t = useT();
  const inRouter = useInRouterContext();
  const navRef = useRef<((path: string, opts?: { state?: unknown }) => void) | null>(null);
  const endpoint = useConnectionStore((s) => s.endpoint);
  const specs = useNodeSpecsStore((s) => s.specs);

  const runningStage = useStudioStore((s) => s.runningStage);
  const runStage = useStudioStore((s) => s.runStage);

  const [openingEditor, setOpeningEditor] = useState(false);
  const [editorErr, setEditorErr] = useState<ActionError | null>(null);

  const videoReadyShots = detail.shots.filter((sh) => Boolean(sh.video_path));
  const concatSpec = specs?.find((sp) => sp.type === NodeTypes.VIDEO_CONCAT_BASIC);
  const hasFinalVideo = Boolean(detail.final_video_asset_id || detail.final_video_path);

  const handleOpenInEditor = async () => {
    setOpeningEditor(true);
    setEditorErr(null);
    try {
      const snap = await rtClient.request(Actions.EDITOR_OPEN_FROM_STUDIO, {
        episode_id: detail.episode.id,
      });
      const navState: EditorNavState = {
        projectId: snap.record.id,
        studioEpisodeId: detail.episode.id,
      };
      navRef.current?.("/editor", { state: navState });
    } catch (err) {
      setEditorErr(toActionError(err));
    } finally {
      setOpeningEditor(false);
    }
  };

  const handleDownload = async () => {
    if (!detail.final_video_path) return;
    await saveMediaToDevice(
      detail.final_video_path,
      undefined,
      endpoint,
      detail.final_video_asset_id || undefined
    );
  };

  const handleOpenFolder = async () => {
    if (!detail.final_video_path || !isDesktop()) return;
    try {
      await rtClient.request(Actions.SYSTEM_OPEN_FOLDER, { target: "workspace_root" });
    } catch {
      // ignore host open error
    }
  };

  return (
    <div className="studio-stage-panel">
      {inRouter && <RouterNavigateBridge navRef={navRef} />}

      <div className="studio-panel-header">
        <div>
          <h3 className="studio-panel-title">{t("studio.stage.export")}</h3>
          <p className="studio-muted-copy">{t("studio.export.subtitle")}</p>
        </div>
        <div className="studio-inline-actions">
          <Button
            variant="secondary"
            size="sm"
            disabled={runningStage !== null || videoReadyShots.length === 0}
            onClick={() => void runStage("concat_video")}
            title={concatSpec?.description}
          >
            {runningStage === "concat_video" ? (
              <Loader2 size={14} className="animate-spin" />
            ) : (
              <Play size={14} />
            )}
            <span>{t("studio.export.quickConcat")}</span>
          </Button>

          <Button
            variant="primary"
            size="sm"
            disabled={openingEditor}
            onClick={() => void handleOpenInEditor()}
          >
            {openingEditor ? (
              <Loader2 size={14} className="animate-spin" />
            ) : (
              <Clapperboard size={14} />
            )}
            <span>{t("studio.export.openInEditor")}</span>
          </Button>
        </div>
      </div>

      {editorErr && <ErrorText error={editorErr} />}

      <div className="studio-export-card">
        <div className="studio-export-preview">
          <SignedStudioVideo
            assetId={detail.final_video_asset_id}
            placeholder={t("studio.export.noVideo")}
            large
            lazy={false}
          />
        </div>

        <div className="studio-export-meta">
          <div className="studio-muted-copy">
            {t("studio.export.readyShots", {
              ready: videoReadyShots.length,
              total: detail.shots.length,
            })}
          </div>
          {hasFinalVideo && (
            <div className="studio-inline-actions">
              <Button variant="secondary" size="sm" onClick={() => void handleDownload()}>
                <Download size={14} />
                <span>{t("studio.export.download")}</span>
              </Button>
              {isDesktop() && detail.final_video_path && (
                <Button variant="ghost" size="sm" onClick={() => void handleOpenFolder()}>
                  <FolderOpen size={14} />
                  <span>{t("studio.export.openFolder")}</span>
                </Button>
              )}
            </div>
          )}
        </div>
        {detail.final_video_path && (
          <div className="studio-path-caption" title={detail.final_video_path}>
            <Film size={12} />
            <span>{detail.final_video_path}</span>
          </div>
        )}
      </div>
    </div>
  );
};
