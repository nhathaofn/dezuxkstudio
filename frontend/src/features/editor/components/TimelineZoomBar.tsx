import React, { useCallback, useEffect, useRef, useState } from "react";
import { useT } from "../../../lib/i18n";
import { msToPx, pxToMs } from "../core/timelineMath";

const MIN_PX_PER_SEC = 12;
const MAX_PX_PER_SEC = 400;

export interface TimelineZoomBarProps {
  lanesRef: React.RefObject<HTMLDivElement | null>;
  canvasWidthPx: number;
  totalDurMs: number;
  pxPerSec: number;
  onChangePxPerSec: (nextPx: number) => void;
}

interface ViewportFrac {
  leftPct: number;
  widthPct: number;
}

export const TimelineZoomBar: React.FC<TimelineZoomBarProps> = ({
  lanesRef,
  canvasWidthPx,
  totalDurMs,
  pxPerSec,
  onChangePxPerSec,
}) => {
  const t = useT();
  const trackRef = useRef<HTMLDivElement>(null);
  const cleanupDragRef = useRef<(() => void) | null>(null);
  const scrollRafRef = useRef<number | null>(null);
  const [thumb, setThumb] = useState<ViewportFrac>({ leftPct: 0, widthPct: 100 });

  const syncFromScroller = useCallback(() => {
    const scroller = lanesRef.current;
    if (!scroller) return;
    const clientW = Math.max(1, scroller.clientWidth);
    const totalW = Math.max(scroller.scrollWidth, canvasWidthPx, clientW);
    const maxScroll = Math.max(0, totalW - clientW);
    const scrollL = Math.max(0, Math.min(maxScroll, scroller.scrollLeft));
    const widthPct = Math.max(4, Math.min(100, (clientW / totalW) * 100));
    const leftPct = Math.max(0, Math.min(100 - widthPct, (scrollL / totalW) * 100));
    setThumb((prev) =>
      Math.abs(prev.leftPct - leftPct) < 0.05 && Math.abs(prev.widthPct - widthPct) < 0.05
        ? prev
        : { leftPct, widthPct }
    );
  }, [lanesRef, canvasWidthPx]);

  useEffect(() => {
    syncFromScroller();
  }, [syncFromScroller, totalDurMs, pxPerSec]);

  useEffect(() => {
    const scroller = lanesRef.current;
    if (!scroller) return;
    const onScroll = () => syncFromScroller();
    scroller.addEventListener("scroll", onScroll, { passive: true });
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(() => syncFromScroller());
      ro.observe(scroller);
    }
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      ro?.disconnect();
    };
  }, [lanesRef, syncFromScroller]);

  useEffect(
    () => () => {
      cleanupDragRef.current?.();
      if (scrollRafRef.current !== null && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(scrollRafRef.current);
        scrollRafRef.current = null;
      }
    },
    []
  );

  const startDrag = (e: React.MouseEvent, mode: "pan" | "left" | "right") => {
    e.preventDefault();
    e.stopPropagation();
    const scroller = lanesRef.current;
    const trackEl = trackRef.current;
    if (!scroller || !trackEl) return;
    cleanupDragRef.current?.();

    const startX = e.clientX;
    const trackRect = trackEl.getBoundingClientRect();
    const barW = Math.max(1, trackRect.width);
    const viewW = Math.max(1, scroller.clientWidth);
    const origScrollLeft = scroller.scrollLeft;
    const origPx = pxPerSec;
    const origTotalW = Math.max(scroller.scrollWidth, canvasWidthPx, viewW);
    const anchorStartMs = pxToMs(origScrollLeft, origPx);
    const anchorEndMs = pxToMs(origScrollLeft + viewW, origPx);
    const origSpanMs = Math.max(200, anchorEndMs - anchorStartMs);
    const totalTimelineMs = Math.max(origSpanMs, pxToMs(origTotalW, origPx), totalDurMs);

    const onMove = (mv: MouseEvent) => {
      const dxPx = mv.clientX - startX;
      if (mode === "pan") {
        const deltaScroll = (dxPx / barW) * origTotalW;
        const maxScroll = Math.max(0, origTotalW - viewW);
        scroller.scrollLeft = Math.max(0, Math.min(maxScroll, origScrollLeft + deltaScroll));
        return;
      }

      const scheduleScroll = (leftPx: number) => {
        if (scrollRafRef.current !== null && typeof cancelAnimationFrame === "function") {
          cancelAnimationFrame(scrollRafRef.current);
        }
        scrollRafRef.current = requestAnimationFrame(() => {
          scrollRafRef.current = null;
          if (lanesRef.current) {
            lanesRef.current.scrollLeft = Math.max(0, leftPx);
          }
        });
      };

      const deltaMs = (dxPx / barW) * totalTimelineMs;
      if (mode === "right") {
        const nextSpanMs = Math.max(200, origSpanMs + deltaMs);
        const rawPx = (viewW * 1000) / nextSpanMs;
        const nextPx = Math.max(MIN_PX_PER_SEC, Math.min(MAX_PX_PER_SEC, Math.round(rawPx)));
        onChangePxPerSec(nextPx);
        scheduleScroll(msToPx(anchorStartMs, nextPx));
      } else {
        const nextSpanMs = Math.max(200, origSpanMs - deltaMs);
        const rawPx = (viewW * 1000) / nextSpanMs;
        const nextPx = Math.max(MIN_PX_PER_SEC, Math.min(MAX_PX_PER_SEC, Math.round(rawPx)));
        onChangePxPerSec(nextPx);
        scheduleScroll(msToPx(anchorEndMs, nextPx) - viewW);
      }
    };

    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", cleanup);
      if (cleanupDragRef.current === cleanup) {
        cleanupDragRef.current = null;
      }
    };

    cleanupDragRef.current = cleanup;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", cleanup);
  };

  return (
    <div
      className="editor-zoombar"
      role="group"
      aria-label={t("editor.timeline.zoomBar")}
      data-testid="timeline-zoombar"
    >
      <div
        ref={trackRef}
        className="editor-zoombar__track"
        onMouseDown={(e) => {
          if (e.target !== e.currentTarget) return;
          const scroller = lanesRef.current;
          const trackEl = trackRef.current;
          if (!scroller || !trackEl) return;
          const rect = trackEl.getBoundingClientRect();
          const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width)));
          const totalW = Math.max(scroller.scrollWidth, canvasWidthPx, scroller.clientWidth);
          const targetLeft = frac * totalW - scroller.clientWidth / 2;
          scroller.scrollLeft = Math.max(0, Math.min(totalW - scroller.clientWidth, targetLeft));
        }}
        onDoubleClick={() => {
          const scroller = lanesRef.current;
          const viewW = scroller ? Math.max(320, scroller.clientWidth - 40) : 720;
          const fitPx = Math.max(
            MIN_PX_PER_SEC,
            Math.min(MAX_PX_PER_SEC, Math.round((viewW * 1000) / Math.max(1000, totalDurMs)))
          );
          onChangePxPerSec(fitPx);
          if (scroller) scroller.scrollLeft = 0;
        }}
      >
        <div
          className="editor-zoombar__thumb"
          style={{ left: `${thumb.leftPct}%`, width: `${thumb.widthPct}%` }}
          onMouseDown={(e) => startDrag(e, "pan")}
          title={t("editor.timeline.zoomBarPan")}
        >
          <div
            className="editor-zoombar__handle editor-zoombar__handle--left"
            role="slider"
            aria-label={t("editor.timeline.zoomBarLeft")}
            aria-valuemin={MIN_PX_PER_SEC}
            aria-valuemax={MAX_PX_PER_SEC}
            aria-valuenow={pxPerSec}
            onMouseDown={(e) => startDrag(e, "left")}
          />
          <div
            className="editor-zoombar__handle editor-zoombar__handle--right"
            role="slider"
            aria-label={t("editor.timeline.zoomBarRight")}
            aria-valuemin={MIN_PX_PER_SEC}
            aria-valuemax={MAX_PX_PER_SEC}
            aria-valuenow={pxPerSec}
            onMouseDown={(e) => startDrag(e, "right")}
          />
        </div>
      </div>
    </div>
  );
};
