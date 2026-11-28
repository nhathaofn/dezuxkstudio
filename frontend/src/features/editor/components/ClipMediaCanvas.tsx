import React, { useCallback, useEffect, useMemo, useRef } from "react";
import type { EditorFadeCurve } from "../../../contracts/generated";
import { evaluateFadeCurve } from "../core/looks";

interface ClipFilmstripProps {
  stripUrl: string;
  cols: number;
  rows: number;
  sourceStartMs: number;
  durationMs: number;
  sourceDurMs: number;
  widthPx: number;
  trackHeight: number;
}

export const ClipFilmstrip: React.FC<ClipFilmstripProps> = React.memo(
  ({ stripUrl, cols, rows, sourceStartMs, durationMs, sourceDurMs, widthPx, trackHeight }) => {
    const tiles = useMemo(() => {
      if (!stripUrl || widthPx < 16) return [];
      const tileW = Math.max(28, Math.min(72, Math.round(trackHeight * 1.45)));
      const count = Math.max(1, Math.min(24, Math.ceil(widthPx / tileW)));
      const safeCols = Math.max(1, cols);
      const safeRows = Math.max(1, rows);
      const totalCells = safeCols * safeRows;
      const totalSrc = Math.max(1, sourceDurMs || durationMs || 1000);
      const out: { key: number; posX: number; posY: number; bgSize: string }[] = [];
      const bgSize = `${safeCols * 100}% ${safeRows * 100}%`;

      for (let i = 0; i < count; i++) {
        const frac = count === 1 ? 0.5 : i / (count - 1);
        const srcMs = sourceStartMs + frac * durationMs;
        const globalFrac = Math.max(0, Math.min(0.9999, srcMs / totalSrc));
        const cell = Math.floor(globalFrac * totalCells);
        const col = cell % safeCols;
        const row = Math.floor(cell / safeCols);
        const posX = safeCols > 1 ? (col / (safeCols - 1)) * 100 : 0;
        const posY = safeRows > 1 ? (row / (safeRows - 1)) * 100 : 0;
        out.push({ key: i, posX, posY, bgSize });
      }
      return out;
    }, [stripUrl, cols, rows, sourceStartMs, durationMs, sourceDurMs, widthPx, trackHeight]);

    if (!stripUrl || tiles.length === 0) return null;

    return (
      <div className="editor-clip__strip" aria-hidden="true">
        {tiles.map((tile) => (
          <div
            key={tile.key}
            className="editor-clip__strip-tile"
            style={{
              backgroundImage: `url("${stripUrl}")`,
              backgroundSize: tile.bgSize,
              backgroundPosition: `${tile.posX.toFixed(2)}% ${tile.posY.toFixed(2)}%`,
            }}
          />
        ))}
      </div>
    );
  }
);

interface ClipWaveformProps {
  peaks: number[];
  sourceStartMs: number;
  durationMs: number;
  sourceDurMs: number;
  widthPx: number;
}

export const ClipWaveform: React.FC<ClipWaveformProps> = React.memo(
  ({ peaks, sourceStartMs, durationMs, sourceDurMs, widthPx }) => {
    const canvasRef = useRef<HTMLCanvasElement | null>(null);

    const draw = useCallback(() => {
      const canvas = canvasRef.current;
      if (!canvas || !peaks || peaks.length === 0) return;

      const rect = canvas.getBoundingClientRect();
      const cssW = rect.width > 0 ? rect.width : Math.max(1, widthPx);
      const cssH = rect.height > 0 ? rect.height : 40;
      const dpr =
        typeof window !== "undefined" && window.devicePixelRatio > 0 ? window.devicePixelRatio : 1;
      const bufW = Math.max(1, Math.round(cssW * dpr));
      const bufH = Math.max(1, Math.round(cssH * dpr));
      if (canvas.width !== bufW) canvas.width = bufW;
      if (canvas.height !== bufH) canvas.height = bufH;

      const ctx = typeof canvas.getContext === "function" ? canvas.getContext("2d") : null;
      if (!ctx) return;

      ctx.save();
      ctx.clearRect(0, 0, bufW, bufH);

      let waveColor = "rgba(148, 163, 184, 0.5)";
      if (typeof window !== "undefined" && typeof getComputedStyle === "function") {
        const resolved = getComputedStyle(canvas).getPropertyValue("--editor-waveform").trim();
        if (resolved) waveColor = resolved;
      }
      ctx.fillStyle = waveColor;

      const totalSrc = Math.max(1, sourceDurMs || durationMs || 1);
      const startFrac = Math.max(0, Math.min(1, sourceStartMs / totalSrc));
      const endFrac = Math.max(startFrac, Math.min(1, (sourceStartMs + durationMs) / totalSrc));
      const i0 = Math.max(0, Math.floor(startFrac * peaks.length));
      const i1 = Math.max(i0 + 1, Math.min(peaks.length, Math.ceil(endFrac * peaks.length)));
      const sliceLen = i1 - i0;

      const barPitchCss = 3;
      const barCount = Math.max(1, Math.floor(cssW / barPitchCss));
      const pitchPx = bufW / barCount;
      const barWidthPx = Math.min(
        Math.max(1, Math.round(2 * dpr)),
        Math.max(1, Math.floor(pitchPx))
      );
      const midY = bufH / 2;
      const maxHalfH = Math.max(1, midY - Math.max(1, Math.round(2 * dpr)));

      for (let b = 0; b < barCount; b++) {
        const p0 = i0 + Math.floor((b / barCount) * sliceLen);
        const p1 = Math.max(p0 + 1, Math.min(i1, i0 + Math.floor(((b + 1) / barCount) * sliceLen)));
        let maxPk = 0;
        for (let j = p0; j < p1; j++) {
          const val = peaks[j] ?? 0;
          if (val > maxPk) maxPk = val;
        }
        const amp = Math.max(0, Math.min(1, maxPk));
        const halfH = Math.max(0.5 * dpr, amp * maxHalfH);
        const x = Math.round(b * pitchPx);
        const y = Math.round(midY - halfH);
        const h = Math.max(1, Math.round(halfH * 2));
        ctx.fillRect(x, y, barWidthPx, h);
      }

      ctx.restore();
    }, [peaks, sourceStartMs, durationMs, sourceDurMs, widthPx]);

    useEffect(() => {
      draw();
    }, [draw]);

    useEffect(() => {
      const canvas = canvasRef.current;
      if (!canvas || typeof ResizeObserver === "undefined") return;
      const ro = new ResizeObserver(() => {
        draw();
      });
      ro.observe(canvas);
      return () => ro.disconnect();
    }, [draw]);

    if (!peaks || peaks.length === 0) return null;

    return <canvas ref={canvasRef} className="editor-clip__waveform" aria-hidden="true" />;
  }
);

interface ClipFadeOverlayProps {
  kind: "in" | "out";
  fadeWidthPx: number;
  curve?: EditorFadeCurve | string;
  active?: boolean;
}

export const ClipFadeOverlay: React.FC<ClipFadeOverlayProps> = React.memo(
  ({ kind, fadeWidthPx, curve, active }) => {
    const { areaPath, strokePts } = useMemo(() => {
      const steps = 10;
      const linePts: string[] = [];
      const areaCoords: string[] = [];
      for (let i = 0; i <= steps; i++) {
        const u = i / steps;
        const alpha = kind === "in" ? evaluateFadeCurve(curve, u) : evaluateFadeCurve(curve, 1 - u);
        const x = (u * 100).toFixed(1);
        const y = ((1 - alpha) * 100).toFixed(1);
        linePts.push(`${x},${y}`);
      }
      if (kind === "in") {
        areaCoords.push("M 0 0");
        for (let i = 0; i <= steps; i++) {
          const u = i / steps;
          const x = (u * 100).toFixed(1);
          const y = ((1 - evaluateFadeCurve(curve, u)) * 100).toFixed(1);
          areaCoords.push(`L ${x} ${y}`);
        }
        areaCoords.push("L 0 0 Z");
      } else {
        areaCoords.push("M 100 0");
        for (let i = steps; i >= 0; i--) {
          const u = i / steps;
          const x = (u * 100).toFixed(1);
          const y = ((1 - evaluateFadeCurve(curve, 1 - u)) * 100).toFixed(1);
          areaCoords.push(`L ${x} ${y}`);
        }
        areaCoords.push("L 100 0 Z");
      }
      return { areaPath: areaCoords.join(" "), strokePts: linePts.join(" ") };
    }, [kind, curve]);

    if (fadeWidthPx <= 0) return null;

    return (
      <div
        className={`editor-clip__fade editor-clip__fade--${kind}`}
        style={{ width: `${fadeWidthPx}px` }}
        aria-hidden="true"
      >
        <svg className="editor-clip__fade-svg" viewBox="0 0 100 100" preserveAspectRatio="none">
          <path className="editor-clip__fade-area" d={areaPath} />
          <polyline
            className={`editor-clip__fade-stroke ${active ? "editor-clip__fade-stroke--active" : ""}`}
            points={strokePts}
          />
        </svg>
      </div>
    );
  }
);
