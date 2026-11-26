import React, { useMemo } from "react";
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
    const pathD = useMemo(() => {
      if (!peaks || peaks.length === 0) return { d: "", w: 100 };
      const totalSrc = Math.max(1, sourceDurMs || durationMs || 1);
      const startFrac = Math.max(0, Math.min(1, sourceStartMs / totalSrc));
      const endFrac = Math.max(startFrac, Math.min(1, (sourceStartMs + durationMs) / totalSrc));
      const i0 = Math.max(0, Math.floor(startFrac * peaks.length));
      const i1 = Math.max(i0 + 1, Math.min(peaks.length, Math.ceil(endFrac * peaks.length)));
      const sliceLen = i1 - i0;
      const targetPts = Math.max(12, Math.min(sliceLen, Math.min(180, Math.ceil(widthPx / 2))));
      const step = sliceLen / targetPts;

      const coords: string[] = [`M 0 24`];
      for (let i = 0; i < targetPts; i++) {
        const s0 = i0 + Math.floor(i * step);
        const s1 = Math.max(s0 + 1, Math.min(i1, i0 + Math.floor((i + 1) * step)));
        let maxPk = 0;
        for (let j = s0; j < s1; j++) {
          if (peaks[j] > maxPk) maxPk = peaks[j];
        }
        const y = Math.max(2, 24 - maxPk * 21);
        coords.push(`L ${i.toFixed(1)} ${y.toFixed(1)}`);
      }
      coords.push(`L ${(targetPts - 1).toFixed(1)} 24 Z`);
      return { d: coords.join(" "), w: Math.max(1, targetPts - 1) };
    }, [peaks, sourceStartMs, durationMs, sourceDurMs, widthPx]);

    if (!pathD.d) return null;

    return (
      <svg
        className="editor-clip__waveform"
        viewBox={`0 0 ${pathD.w} 24`}
        preserveAspectRatio="none"
        aria-hidden="true"
      >
        <path d={pathD.d} />
      </svg>
    );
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
      const areaCoords: string[] = [kind === "in" ? "M 0 0 L 100 0" : "M 0 0 L 100 0"];
      for (let i = 0; i <= steps; i++) {
        const u = i / steps;
        const alpha = kind === "in" ? evaluateFadeCurve(curve, u) : evaluateFadeCurve(curve, 1 - u);
        const x = (u * 100).toFixed(1);
        const y = ((1 - alpha) * 100).toFixed(1);
        linePts.push(`${x},${y}`);
      }
      if (kind === "in") {
        areaCoords.length = 0;
        areaCoords.push("M 0 0");
        for (let i = 0; i <= steps; i++) {
          const u = i / steps;
          const x = (u * 100).toFixed(1);
          const y = ((1 - evaluateFadeCurve(curve, u)) * 100).toFixed(1);
          areaCoords.push(`L ${x} ${y}`);
        }
        areaCoords.push("L 0 0 Z");
      } else {
        areaCoords.length = 0;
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
