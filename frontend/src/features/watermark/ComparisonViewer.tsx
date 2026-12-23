import { appConfig } from "../../config/appConfig";
import React, { useCallback, useEffect, useState } from "react";
import { useShallow } from "zustand/react/shallow";
import { Loader2, AlertCircle, ZoomIn, ZoomOut, RotateCcw, X } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { useT } from "../../lib/i18n";
import { downloadMediaBlob } from "../../lib/rtClient";
import { useWatermarkStore } from "./useWatermarkStore";

import { safeRevokeObjectURL } from "./previewUrl";

interface PreviewState {
  url: string | null;
  loading: boolean;
  error: boolean;
  retry: () => void;
}

function usePreviewUrl(path: string): PreviewState {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{
    path: string;
    attempt: number;
    url: string | null;
    error: boolean;
  }>({ path: "", attempt: 0, url: null, error: false });

  const retry = useCallback(() => {
    setAttempt((n) => n + 1);
  }, []);

  const canLoad = Boolean(
    path && typeof URL !== "undefined" && typeof URL.createObjectURL === "function"
  );

  useEffect(() => {
    if (!canLoad) {
      return;
    }
    let cancelled = false;
    let activeObjUrl: string | null = null;
    void downloadMediaBlob(path)
      .then(({ blob }) => {
        if (cancelled) return;
        activeObjUrl = URL.createObjectURL(blob);
        setResult({ path, attempt, url: activeObjUrl, error: false });
      })
      .catch(() => {
        if (!cancelled) {
          setResult({ path, attempt, url: null, error: true });
        }
      });
    return () => {
      cancelled = true;
      if (activeObjUrl) {
        safeRevokeObjectURL(activeObjUrl);
        activeObjUrl = null;
      }
    };
  }, [canLoad, path, attempt]);

  if (!canLoad) {
    return { url: null, loading: false, error: false, retry };
  }
  const settled = result.path === path && result.attempt === attempt;
  return {
    url: settled ? result.url : null,
    loading: !settled,
    error: settled ? result.error : false,
    retry,
  };
}

export const ComparisonViewer: React.FC<{
  beforePath: string;
  afterPath: string;
  title: string;
  onClose: () => void;
}> = ({ beforePath, afterPath, title, onClose }) => {
  const t = useT();
  const {
    comparisonZoom,
    comparisonPan,
    comparisonSliderPos,
    setComparisonZoom,
    setComparisonPan,
    setComparisonSliderPos,
  } = useWatermarkStore(
    useShallow((s) => ({
      comparisonZoom: s.comparisonZoom,
      comparisonPan: s.comparisonPan,
      comparisonSliderPos: s.comparisonSliderPos,
      setComparisonZoom: s.setComparisonZoom,
      setComparisonPan: s.setComparisonPan,
      setComparisonSliderPos: s.setComparisonSliderPos,
    }))
  );

  const [isPanning, setIsPanning] = useState(false);
  const [dragStart, setDragStart] = useState<{ x: number; y: number } | null>(null);

  const beforeState = usePreviewUrl(beforePath);
  const afterState = usePreviewUrl(afterPath);
  const beforeUrl = beforeState.url;
  const afterUrl = afterState.url;

  const { zoomMin, zoomMax, zoomStep } = appConfig.ui.watermarkCompare;

  const handleZoomIn = () => {
    setComparisonZoom((z) => Math.min(zoomMax, +(z + zoomStep).toFixed(2)));
  };

  const handleZoomOut = () => {
    setComparisonZoom((z) => Math.max(zoomMin, +(z - zoomStep).toFixed(2)));
  };

  const handleZoomReset = () => {
    setComparisonZoom(1.0);
    setComparisonPan({ x: 0, y: 0 });
  };

  const handleMouseDown = (e: React.MouseEvent) => {
    if (e.button !== 0) return;
    setIsPanning(true);
    setDragStart({ x: e.clientX - comparisonPan.x, y: e.clientY - comparisonPan.y });
  };

  const handleMouseMove = (e: React.MouseEvent) => {
    if (!isPanning || !dragStart) return;
    setComparisonPan({
      x: Math.round(e.clientX - dragStart.x),
      y: Math.round(e.clientY - dragStart.y),
    });
  };

  const handleMouseUp = () => {
    setIsPanning(false);
    setDragStart(null);
  };

  return (
    <div className="watermark-comparison-viewer compare-viewer">
      {/* Header with Title and Close Button */}
      <div className="compare-viewer__header">
        <span className="watermark-file-path compare-viewer__title" title={title}>
          {title}
        </span>
        <Button
          variant="ghost"
          size="xs"
          iconOnly
          onClick={onClose}
          aria-label={t("watermark.comparison.close")}
          title={t("watermark.comparison.close")}
        >
          <X size={14} />
        </Button>
      </div>

      {/* Zoom and Pan Toolbar */}
      <div className="compare-viewer__toolbar">
        <div className="compare-viewer__zoom-group">
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={handleZoomOut}
            disabled={comparisonZoom <= zoomMin}
            aria-label={t("watermark.comparison.zoomOut")}
            title={t("watermark.comparison.zoomOut")}
          >
            <ZoomOut size={13} />
          </Button>
          <span className="compare-viewer__zoom-pct">{Math.round(comparisonZoom * 100)}%</span>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={handleZoomIn}
            disabled={comparisonZoom >= zoomMax}
            aria-label={t("watermark.comparison.zoomIn")}
            title={t("watermark.comparison.zoomIn")}
          >
            <ZoomIn size={13} />
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={handleZoomReset}
            aria-label={t("watermark.comparison.zoomReset")}
            title={t("watermark.comparison.zoomReset")}
          >
            <RotateCcw size={12} />
          </Button>
        </div>

        <div className="compare-viewer__slider-group">
          <span className="muted-text">{t("watermark.comparison.before")}</span>
          <input
            type="range"
            min={0}
            max={100}
            value={comparisonSliderPos}
            onChange={(e) => setComparisonSliderPos(Number(e.target.value))}
            aria-label={t("watermark.comparison.slider")}
            className="compare-viewer__range"
          />
          <span className="muted-text">{t("watermark.comparison.after")}</span>
        </div>
      </div>

      {/* Interactive Image Viewport */}
      <div
        onMouseDown={handleMouseDown}
        onMouseMove={handleMouseMove}
        onMouseUp={handleMouseUp}
        onMouseLeave={handleMouseUp}
        className={`compare-viewer__viewport ${isPanning ? "compare-viewer__viewport--panning" : ""}`}
      >
        <div
          className={`compare-viewer__stage ${isPanning ? "compare-viewer__stage--panning" : ""}`}
          style={{
            transform: `scale(${comparisonZoom}) translate(${comparisonPan.x}px, ${comparisonPan.y}px)`,
          }}
        >
          {/* After image (base layer) */}
          {afterUrl ? (
            <img
              src={afterUrl}
              alt={t("watermark.comparison.after")}
              className="compare-viewer__img compare-viewer__img--after"
            />
          ) : afterState.error ? (
            <div className="compare-viewer__state compare-viewer__state--error">
              <AlertCircle size={18} className="compare-viewer__error-icon" />
              <span className="muted-text">{t("watermark.preview.error")}</span>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => {
                  afterState.retry();
                  beforeState.retry();
                }}
              >
                {t("watermark.preview.retry")}
              </Button>
            </div>
          ) : (
            <div className="compare-viewer__state">
              <Loader2 size={16} className="animate-spin" />
            </div>
          )}

          {/* Before image (clipped overlay) */}
          {beforeUrl && (
            <div
              className="compare-viewer__before-overlay"
              style={{ clipPath: `inset(0 ${100 - comparisonSliderPos}% 0 0)` }}
            >
              <img
                src={beforeUrl}
                alt={t("watermark.comparison.before")}
                className="compare-viewer__img"
              />
            </div>
          )}

          {/* Split divider line */}
          <div className="compare-viewer__divider" style={{ left: `${comparisonSliderPos}%` }} />
        </div>
      </div>
    </div>
  );
};
