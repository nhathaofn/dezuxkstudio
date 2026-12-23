import React, { useEffect } from "react";
import { useInRouterContext, useLocation } from "react-router-dom";
import { useShallow } from "zustand/react/shallow";
import { Sparkles, X } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Badge } from "../../components/ui/Badge";
import { describeError, useT } from "../../lib/i18n";
import { useAgentScreenContext } from "../agent/screenContext";
import {
  VIDEO_WATERMARK_NODE,
  WATERMARK_NODE,
  useWatermarkStore,
  type WatermarkNodeResult,
} from "./useWatermarkStore";
import { WatermarkConfigCard } from "./WatermarkConfigCard";
import { WatermarkResultsCard } from "./WatermarkResultsCard";

/**
 * Handles incoming navigation parameters (e.g. 1-click cross action from MediaGen or MediaLibrary).
 * Safely isolated to avoid router context errors in standalone test harnesses.
 */
const WatermarkNavigationListener: React.FC = () => {
  const location = useLocation();
  const setInputPath = useWatermarkStore((s) => s.setInputPath);

  useEffect(() => {
    const state = location.state as { asset_id?: string; path?: string } | null;
    const searchParams = new URLSearchParams(location.search);
    const incomingAssetId = state?.asset_id || searchParams.get("asset_id");
    const incomingPath = state?.path || searchParams.get("path");
    const target = incomingPath || incomingAssetId;
    if (target) {
      setInputPath(target);
    }
  }, [location.state, location.search, setInputPath]);

  return null;
};

export const WatermarkView: React.FC = () => {
  useEffect(() => {
    const state = useWatermarkStore.getState();
    state.queuedFiles.forEach((file, i) => {
      const key = state.queuedObjectKeys[i];
      if (key && !state.objectUrls[key]) state.createTrackedObjectURL(key, file);
    });
    if (state.queuedVideoFile && !state.objectUrls["video:queued"])
      state.createTrackedObjectURL("video:queued", state.queuedVideoFile);
    return () => useWatermarkStore.getState().revokeAllObjectURLs();
  }, []);
  const t = useT();
  const inRouter = useInRouterContext();

  const {
    mediaKind,
    inputPath,
    inputPaths,
    videoInputPath,
    loading,
    result,
    videoResult,
    error,
    inPlace,
    outputDir,
    workers,
    corner,
    videoMode,
    dismissError,
  } = useWatermarkStore(
    useShallow((s) => ({
      mediaKind: s.mediaKind,
      inputPath: s.inputPath,
      inputPaths: s.inputPaths,
      videoInputPath: s.videoInputPath,
      loading: s.loading,
      result: s.result,
      videoResult: s.videoResult,
      error: s.error,
      inPlace: s.inPlace,
      outputDir: s.outputDir,
      workers: s.workers,
      corner: s.corner,
      videoMode: s.videoMode,
      dismissError: s.dismissError,
    }))
  );

  // Let the agent see this screen: loaded images/video, current settings, last run.
  useAgentScreenContext({
    feature: mediaKind === "video" ? VIDEO_WATERMARK_NODE : WATERMARK_NODE,
    selected_files:
      mediaKind === "video"
        ? videoInputPath
          ? [videoInputPath]
          : []
        : inputPaths.length > 0
          ? inputPaths
          : inputPath
            ? [inputPath]
            : [],
    settings:
      mediaKind === "video"
        ? {
            ...(videoMode ? { mode: videoMode } : {}),
            output_dir: outputDir,
          }
        : {
            ...(corner !== null ? { corner } : {}),
            ...(workers !== null ? { workers: String(workers) } : {}),
            inplace: String(inPlace),
            output_dir: outputDir,
          },
    last_result: loading
      ? "running…"
      : error
        ? `error: ${error.message}`
        : mediaKind === "video"
          ? (videoResult?.path ?? "")
          : summarizeResult(result),
  });

  return (
    <div className="dashboard-layout watermark-layout">
      {inRouter && <WatermarkNavigationListener />}

      {/* Compact Workspace Header */}
      <header className="workspace-page-header">
        <div className="workspace-page-header__title-group">
          <span className="watermark-hero-icon" aria-hidden="true">
            <Sparkles size={16} />
          </span>
          <h1 className="workspace-page-header__title">{t("watermark.title")}</h1>
        </div>

        <div className="workspace-page-header__meta">
          <Badge>{t("watermark.badge.model")}</Badge>
          <Badge>{t("watermark.badge.multiThreaded")}</Badge>
        </div>
      </header>

      {error && (
        <div className="alert-box watermark-alert-banner" role="alert">
          <div className="watermark-alert-banner__content">{describeError(t, error)}</div>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={dismissError}
            aria-label={t("mediaoutput.dismissError")}
            title={t("mediaoutput.dismissError")}
          >
            <X size={14} />
          </Button>
        </div>
      )}

      {/* Main 2-Column Responsive Workspace */}
      <div className="watermark-grid">
        <WatermarkConfigCard />
        <WatermarkResultsCard />
      </div>
    </div>
  );
};

export default WatermarkView;

function summarizeResult(result: WatermarkNodeResult | null): string {
  if (!result) return "";
  const items = result.results ?? [];
  const failed = items.filter((r) => r.error).length;
  const outputs = items.filter((r) => r.detected && r.out_path).map((r) => r.out_path);
  const parts = [
    `${result.detected_count ?? 0}/${result.total_count ?? items.length} images had a watermark and were cleaned`,
  ];
  if (failed > 0) parts.push(`${failed} failed`);
  if (outputs.length > 0) {
    parts.push(`outputs: ${outputs.slice(0, 5).join(", ")}${outputs.length > 5 ? ", …" : ""}`);
  }
  return parts.join("; ");
}
