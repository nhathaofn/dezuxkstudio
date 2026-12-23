import React, { useState } from "react";
import { useShallow } from "zustand/react/shallow";
import { Sparkles, Crosshair, Cpu, Film, FolderOpen, Loader2, RotateCcw } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { Dialog } from "../../components/ui/Dialog";
import { SegmentedControl } from "../../components/ui/SegmentedControl";
import { Switch } from "../../components/ui/Switch";
import { MediaInputNode } from "../../components/ui/MediaDropZone";
import { getBridge } from "../../lib/bridge";
import { isMessageKey, useT } from "../../lib/i18n";
import { mediaBasename } from "../../lib/rtClient";
import { useConnectionStore } from "../connection/useConnectionStore";
import { findParam, integerChoices, useNodeSpec } from "../workflow/useNodeSpecs";
import { VIDEO_WATERMARK_NODE, WATERMARK_NODE, useWatermarkStore } from "./useWatermarkStore";

export const WatermarkConfigCard: React.FC = () => {
  const t = useT();
  const endpointMode = useConnectionStore((s) => s.endpoint?.mode);
  const isRemoteMode = endpointMode === "browser" || endpointMode === "client";

  const [confirmInPlaceOpen, setConfirmInPlaceOpen] = useState(false);

  const {
    mediaKind,
    inputPath,
    inputPaths,
    videoInputPath,
    inPlace,
    outputDir,
    copyClean,
    preserveTree,
    workers,
    corner,
    videoMode,
    videoX,
    videoY,
    videoWidth,
    videoHeight,
    videoCropEdge,
    videoCropPx,
    loading,
    result,
    videoResult,
    setMediaKind,
    setInputPaths,
    setQueuedFiles,
    setVideoInputPath,
    setQueuedVideoFile,
    setInPlace,
    setOutputDir,
    setCopyClean,
    setPreserveTree,
    setWorkers,
    setCorner,
    setVideoMode,
    setVideoX,
    setVideoY,
    setVideoWidth,
    setVideoHeight,
    setVideoCropEdge,
    setVideoCropPx,
    removeWatermark,
    removeVideoWatermark,
    reset,
  } = useWatermarkStore(
    useShallow((s) => ({
      mediaKind: s.mediaKind,
      inputPath: s.inputPath,
      inputPaths: s.inputPaths,
      videoInputPath: s.videoInputPath,
      inPlace: s.inPlace,
      outputDir: s.outputDir,
      copyClean: s.copyClean,
      preserveTree: s.preserveTree,
      workers: s.workers,
      corner: s.corner,
      videoMode: s.videoMode,
      videoX: s.videoX,
      videoY: s.videoY,
      videoWidth: s.videoWidth,
      videoHeight: s.videoHeight,
      videoCropEdge: s.videoCropEdge,
      videoCropPx: s.videoCropPx,
      loading: s.loading,
      result: s.result,
      videoResult: s.videoResult,
      setMediaKind: s.setMediaKind,
      setInputPaths: s.setInputPaths,
      setQueuedFiles: s.setQueuedFiles,
      setVideoInputPath: s.setVideoInputPath,
      setQueuedVideoFile: s.setQueuedVideoFile,
      setInPlace: s.setInPlace,
      setOutputDir: s.setOutputDir,
      setCopyClean: s.setCopyClean,
      setPreserveTree: s.setPreserveTree,
      setWorkers: s.setWorkers,
      setCorner: s.setCorner,
      setVideoMode: s.setVideoMode,
      setVideoX: s.setVideoX,
      setVideoY: s.setVideoY,
      setVideoWidth: s.setVideoWidth,
      setVideoHeight: s.setVideoHeight,
      setVideoCropEdge: s.setVideoCropEdge,
      setVideoCropPx: s.setVideoCropPx,
      removeWatermark: s.removeWatermark,
      removeVideoWatermark: s.removeVideoWatermark,
      reset: s.reset,
    }))
  );

  // Choices, limits and defaults come from the node's spec, never from the UI.
  const spec = useNodeSpec(WATERMARK_NODE);
  const cornerParam = findParam(spec, "corner");
  const workersParam = findParam(spec, "workers");
  const cornerValue = corner ?? cornerParam?.default ?? "";
  const workersValue = workers ?? Number(workersParam?.default ?? 0);
  const workerChoices = integerChoices(workersParam);
  const cornerLabel = (option: string) => {
    const key = `watermark.corner.${option.replace(/-/g, "_")}`;
    return isMessageKey(key) ? t(key) : option;
  };

  const videoSpec = useNodeSpec(VIDEO_WATERMARK_NODE);
  const modeParam = findParam(videoSpec, "mode");
  const xParam = findParam(videoSpec, "x");
  const yParam = findParam(videoSpec, "y");
  const widthParam = findParam(videoSpec, "width");
  const heightParam = findParam(videoSpec, "height");
  const edgeParam = findParam(videoSpec, "crop_edge");
  const cropPxParam = findParam(videoSpec, "crop_px");
  const activeVideoMode = videoMode ?? modeParam?.default ?? modeParam?.options?.[0] ?? "";
  const activeCropEdge = videoCropEdge ?? edgeParam?.default ?? edgeParam?.options?.[0] ?? "";

  const parseIntOrNull = (raw: string): number | null => {
    if (raw.trim() === "") return null;
    const n = Number.parseInt(raw, 10);
    return Number.isFinite(n) ? n : null;
  };

  const handleBrowseOutputDir = async () => {
    const bridge = getBridge();
    if (bridge?.BrowseDirectory) {
      try {
        const selected = await bridge.BrowseDirectory(t("watermark.outputDir"));
        if (selected) {
          setOutputDir(selected);
        }
      } catch (err) {
        console.error("BrowseDirectory failed", err);
      }
    }
  };

  const totalFiles = inputPaths.length > 0 ? inputPaths.length : inputPath ? 1 : 0;
  const hasInputs = mediaKind === "video" ? Boolean(videoInputPath) : totalFiles > 0;
  const hasOutputs = mediaKind === "video" ? Boolean(videoResult) : Boolean(result);

  const renderOutputDirField = () =>
    isRemoteMode ? null : (
      <div className="form-group">
        <label className="field-label">{t("watermark.outputDir")}</label>
        <div className="input-action-row watermark-dir-row">
          <input
            type="text"
            placeholder={t("watermark.outputDir.placeholder")}
            value={outputDir}
            onChange={(e) => setOutputDir(e.target.value)}
            className="input-control input-control--mono"
          />
          <Button
            type="button"
            variant="secondary"
            size="sm"
            iconOnly
            onClick={handleBrowseOutputDir}
            title={t("watermark.browseFolder")}
            aria-label={t("watermark.browseFolder")}
          >
            <FolderOpen size={14} />
          </Button>
        </div>
      </div>
    );

  return (
    <Card
      icon={Sparkles}
      title={t("watermark.card.input")}
      className="card--flex-fill"
      scrollableBody
      footerSplit
      footer={
        <>
          {hasInputs || hasOutputs ? (
            <Button variant="ghost" size="sm" onClick={reset} disabled={loading}>
              <RotateCcw size={13} />
              {t("watermark.resetBtn")}
            </Button>
          ) : (
            <span />
          )}
          <Button
            variant="primary"
            size="sm"
            disabled={!hasInputs || loading}
            onClick={() =>
              void (mediaKind === "video" ? removeVideoWatermark() : removeWatermark())
            }
          >
            {loading ? (
              <>
                <Loader2 size={13} className="animate-spin" />
                {t("watermark.processing")}
              </>
            ) : (
              <>
                <Sparkles size={13} />
                {mediaKind === "video" ? t("watermark.video.startBtn") : t("watermark.startBtn")}
              </>
            )}
          </Button>
        </>
      }
    >
      <div className="watermark-config-stack">
        <SegmentedControl
          role="tablist"
          size="sm"
          fullWidth
          ariaLabel={t("watermark.title")}
          value={mediaKind}
          onChange={setMediaKind}
          options={[
            { value: "image", label: t("watermark.tab.image") },
            { value: "video", label: t("watermark.tab.video") },
          ]}
        />

        {mediaKind === "video" ? (
          <>
            <MediaInputNode
              icon={Film}
              accept="video/mp4,video/webm,video/quicktime,video/*,.mp4,.mkv,.mov,.webm"
              label={t("watermark.video.browseTitle")}
              title={t("watermark.video.dragOrClick")}
              description={t("watermark.video.dragOrClickDesc")}
              selectedCount={videoInputPath ? 1 : 0}
              selectedSummary={
                videoInputPath
                  ? t("watermark.video.selected", { name: mediaBasename(videoInputPath) })
                  : undefined
              }
              onSelected={(files, paths) => {
                if (paths && paths.length > 0) {
                  setVideoInputPath(paths[0]);
                } else if (files && files.length > 0) {
                  setQueuedVideoFile(files[0]);
                }
              }}
            />

            <div className="watermark-config-stack">
              <div className="form-group">
                <label className="field-label" htmlFor="watermark-video-mode">
                  {t("watermark.video.mode")}
                </label>
                <select
                  id="watermark-video-mode"
                  value={activeVideoMode}
                  onChange={(e) => setVideoMode(e.target.value)}
                  className="input-control"
                  disabled={!modeParam}
                >
                  {(modeParam?.options ?? []).map((opt) => {
                    const key = `watermark.video.mode.${opt}`;
                    return (
                      <option key={opt} value={opt}>
                        {isMessageKey(key) ? t(key) : opt}
                      </option>
                    );
                  })}
                </select>
              </div>

              {activeVideoMode !== "crop" ? (
                <div className="mediagen-two-col">
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-x">
                      {t("watermark.video.x")}
                    </label>
                    <input
                      id="watermark-video-x"
                      type="number"
                      className="input-control input-control--mono"
                      min={xParam?.min ?? 0}
                      max={xParam?.max}
                      placeholder={xParam?.default ?? "0"}
                      value={videoX ?? ""}
                      onChange={(e) => setVideoX(parseIntOrNull(e.target.value))}
                    />
                  </div>
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-y">
                      {t("watermark.video.y")}
                    </label>
                    <input
                      id="watermark-video-y"
                      type="number"
                      className="input-control input-control--mono"
                      min={yParam?.min ?? 0}
                      max={yParam?.max}
                      placeholder={yParam?.default ?? "0"}
                      value={videoY ?? ""}
                      onChange={(e) => setVideoY(parseIntOrNull(e.target.value))}
                    />
                  </div>
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-w">
                      {t("watermark.video.width")}
                    </label>
                    <input
                      id="watermark-video-w"
                      type="number"
                      className="input-control input-control--mono"
                      min={widthParam?.min ?? 1}
                      max={widthParam?.max}
                      placeholder={widthParam?.default ?? ""}
                      value={videoWidth ?? ""}
                      onChange={(e) => setVideoWidth(parseIntOrNull(e.target.value))}
                    />
                  </div>
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-h">
                      {t("watermark.video.height")}
                    </label>
                    <input
                      id="watermark-video-h"
                      type="number"
                      className="input-control input-control--mono"
                      min={heightParam?.min ?? 1}
                      max={heightParam?.max}
                      placeholder={heightParam?.default ?? ""}
                      value={videoHeight ?? ""}
                      onChange={(e) => setVideoHeight(parseIntOrNull(e.target.value))}
                    />
                  </div>
                </div>
              ) : (
                <div className="mediagen-two-col">
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-edge">
                      {t("watermark.video.cropEdge")}
                    </label>
                    <select
                      id="watermark-video-edge"
                      value={activeCropEdge}
                      onChange={(e) => setVideoCropEdge(e.target.value)}
                      className="input-control"
                      disabled={!edgeParam}
                    >
                      {(edgeParam?.options ?? []).map((opt) => {
                        const key = `watermark.video.cropEdge.${opt}`;
                        return (
                          <option key={opt} value={opt}>
                            {isMessageKey(key) ? t(key) : opt}
                          </option>
                        );
                      })}
                    </select>
                  </div>
                  <div className="form-group">
                    <label className="field-label" htmlFor="watermark-video-crop-px">
                      {t("watermark.video.cropPx")}
                    </label>
                    <input
                      id="watermark-video-crop-px"
                      type="number"
                      className="input-control input-control--mono"
                      min={cropPxParam?.min ?? 2}
                      max={cropPxParam?.max}
                      placeholder={cropPxParam?.default ?? ""}
                      value={videoCropPx ?? ""}
                      onChange={(e) => setVideoCropPx(parseIntOrNull(e.target.value))}
                    />
                  </div>
                </div>
              )}

              {renderOutputDirField()}
            </div>
          </>
        ) : (
          <>
            {/* Universal Media Input Node */}
            <MediaInputNode
              multiple
              label={t("watermark.browse.title")}
              title={t("watermark.dragOrClick")}
              description={t("watermark.dragOrClickDesc")}
              selectedCount={totalFiles}
              selectedSummary={
                totalFiles > 0 ? t("watermark.readyFiles", { count: totalFiles }) : undefined
              }
              onSelected={(files, paths) => {
                if (paths && paths.length > 0) {
                  setInputPaths(paths);
                } else if (files && files.length > 0) {
                  setQueuedFiles(files);
                }
              }}
            />

            {/* Config Fields */}
            <div className="watermark-config-stack">
              {/* Corner Selection */}
              <div className="form-group">
                <label className="field-label watermark-label-with-icon">
                  <Crosshair size={12} />
                  {t("watermark.corner")}
                </label>
                <select
                  value={cornerValue}
                  onChange={(e) => setCorner(e.target.value)}
                  className="input-control"
                  disabled={!cornerParam}
                >
                  {(cornerParam?.options ?? []).map((opt) => (
                    <option key={opt} value={opt}>
                      {cornerLabel(opt)}
                    </option>
                  ))}
                </select>
              </div>

              {/* Output Mode Switch */}
              <div className="form-group">
                <label className="field-label">{t("watermark.outputMode")}</label>
                <SegmentedControl
                  size="sm"
                  fullWidth
                  ariaLabel={t("watermark.outputMode")}
                  value={inPlace ? "inplace" : "copy"}
                  onChange={(val) => {
                    if (val === "copy") {
                      setInPlace(false);
                    } else if (!inPlace) {
                      setConfirmInPlaceOpen(true);
                    }
                  }}
                  options={[
                    { value: "copy", label: t("watermark.mode.copy") },
                    { value: "inplace", label: t("watermark.mode.inplace") },
                  ]}
                />
              </div>

              {/* Power-user options tucked into collapsible progressive disclosure */}
              <details className="form-disclosure">
                <summary className="form-disclosure__summary">
                  {t("common.advancedOptions")}
                </summary>
                <div className="form-disclosure__content">
                  {/* Multi-threading Workers */}
                  <div className="form-group">
                    <label className="field-label watermark-label-with-icon">
                      <Cpu size={12} />
                      {t("watermark.workers")}
                    </label>
                    <select
                      value={workersValue}
                      onChange={(e) => setWorkers(Number(e.target.value))}
                      className="input-control"
                      disabled={!workersParam}
                    >
                      {workerChoices.map((n) => (
                        <option key={n} value={n}>
                          {n === 0
                            ? t("watermark.workers.auto")
                            : t("watermark.workers.count", { count: n })}
                        </option>
                      ))}
                    </select>
                  </div>

                  {/* Output Directory Input with Folder Picker (desktop mode only) */}
                  {!inPlace && renderOutputDirField()}

                  {/* Copy Clean & Preserve Tree Options (only when not in-place) */}
                  {!inPlace && (
                    <>
                      <div className="watermark-toggle-row">
                        <span className="watermark-toggle-title">
                          {t("watermark.copyClean.label")}
                        </span>
                        <Switch
                          checked={copyClean}
                          onCheckedChange={setCopyClean}
                          aria-label={t("watermark.copyClean.label")}
                        />
                      </div>

                      <div className="watermark-toggle-row">
                        <span className="watermark-toggle-title">
                          {t("watermark.preserveTree.label")}
                        </span>
                        <Switch
                          checked={preserveTree}
                          onCheckedChange={setPreserveTree}
                          aria-label={t("watermark.preserveTree.label")}
                        />
                      </div>
                    </>
                  )}
                </div>
              </details>
            </div>
          </>
        )}
      </div>

      {confirmInPlaceOpen && (
        <Dialog
          onClose={() => setConfirmInPlaceOpen(false)}
          title={t("watermark.mode.inplaceConfirmTitle")}
          size="sm"
          footer={(requestClose) => (
            <>
              <Button variant="secondary" size="sm" onClick={requestClose}>
                {t("watermark.mode.inplaceCancelBtn")}
              </Button>
              <Button
                variant="danger"
                size="sm"
                onClick={() => {
                  setInPlace(true);
                  requestClose();
                }}
              >
                {t("watermark.mode.inplaceConfirmBtn")}
              </Button>
            </>
          )}
        >
          <p className="watermark-dialog-desc">{t("watermark.mode.inplaceConfirmBody")}</p>
        </Dialog>
      )}
    </Card>
  );
};

export default WatermarkConfigCard;
