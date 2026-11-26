import React, { useEffect, useMemo, useRef, useState } from "react";
import type { Clip, SpeedRampPoint } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { evaluateSpeedMultiplier } from "../core/looks";

export interface SpeedRampEditorProps {
  clip: Clip;
  onPreviewPoints?: (points: SpeedRampPoint[], ease: "linear" | "smooth") => void;
  onCancelPreview?: () => void;
  onCommit: (points: SpeedRampPoint[], ease: "linear" | "smooth") => void;
}

const MIN_SPEED = 0.25;
const MAX_SPEED = 4.0;
const MIN_POINT_GAP = 0.03;

function clampSpeed(v: number): number {
  return Math.max(MIN_SPEED, Math.min(MAX_SPEED, Math.round(v * 20) / 20));
}

function speedToY(speed: number): number {
  return Math.max(3, Math.min(37, 37 - ((Math.min(MAX_SPEED, speed) - 0.2) / 3.8) * 34));
}

function yToSpeed(yPct: number): number {
  const clampedY = Math.max(3, Math.min(37, yPct));
  return clampSpeed(0.2 + ((37 - clampedY) / 34) * 3.8);
}

function normalizePoints(clip: Clip): SpeedRampPoint[] {
  const raw = clip.speed_ramp?.points;
  if (raw && raw.length >= 2) {
    const sorted = [...raw]
      .map((p) => ({
        time_ratio: Math.max(0, Math.min(1, p.time_ratio)),
        speed: clampSpeed(p.speed),
      }))
      .sort((a, b) => a.time_ratio - b.time_ratio);
    sorted[0] = { ...sorted[0], time_ratio: 0 };
    sorted[sorted.length - 1] = { ...sorted[sorted.length - 1], time_ratio: 1 };
    return sorted;
  }
  const base = clampSpeed(clip.speed ?? 1);
  return [
    { time_ratio: 0, speed: base },
    { time_ratio: 1, speed: base },
  ];
}

export const SpeedRampEditor: React.FC<SpeedRampEditorProps> = ({
  clip,
  onPreviewPoints,
  onCancelPreview,
  onCommit,
}) => {
  const t = useT();
  const svgRef = useRef<SVGSVGElement>(null);
  const cleanupRef = useRef<(() => void) | null>(null);

  const committedPoints = useMemo(() => normalizePoints(clip), [clip]);
  const committedEase: "linear" | "smooth" =
    clip.speed_ramp?.ease === "linear" ? "linear" : "smooth";

  const [draft, setDraft] = useState<{
    clipId: string;
    points: SpeedRampPoint[];
    ease: "linear" | "smooth";
  } | null>(null);
  const [draggingIdx, setDraggingIdx] = useState<number | null>(null);

  useEffect(() => () => cleanupRef.current?.(), []);

  const points = draft && draft.clipId === clip.id ? draft.points : committedPoints;
  const ease = draft && draft.clipId === clip.id ? draft.ease : committedEase;

  const previewClip: Clip = useMemo(
    () => ({
      ...clip,
      speed_ramp: { ease, points },
    }),
    [clip, ease, points]
  );

  const polylinePoints = useMemo(
    () =>
      Array.from({ length: 25 }, (_, i) => {
        const ratio = i / 24;
        const spd = evaluateSpeedMultiplier(previewClip, ratio * Math.max(1, clip.duration_ms));
        return `${(ratio * 100).toFixed(1)},${speedToY(spd).toFixed(1)}`;
      }).join(" "),
    [previewClip, clip.duration_ms]
  );

  const clientToSvgCoords = (clientX: number, clientY: number) => {
    const svg = svgRef.current;
    if (!svg) return { ratio: 0.5, speed: 1 };
    const rect = svg.getBoundingClientRect();
    const xPct = ((clientX - rect.left) / Math.max(1, rect.width)) * 100;
    const yPct = ((clientY - rect.top) / Math.max(1, rect.height)) * 40;
    return {
      ratio: Math.max(0, Math.min(1, Math.round((xPct / 100) * 100) / 100)),
      speed: yToSpeed(yPct),
    };
  };

  const handlePointMouseDown = (e: React.MouseEvent<SVGCircleElement>, idx: number) => {
    e.preventDefault();
    e.stopPropagation();
    cleanupRef.current?.();
    setDraggingIdx(idx);

    let latestPoints = points;
    const onMove = (mv: MouseEvent) => {
      const { ratio, speed } = clientToSvgCoords(mv.clientX, mv.clientY);
      const next = latestPoints.map((p, i) => {
        if (i !== idx) return p;
        let nextRatio: number;
        if (idx === 0) {
          nextRatio = 0;
        } else if (idx === latestPoints.length - 1) {
          nextRatio = 1;
        } else {
          const minR = latestPoints[idx - 1].time_ratio + MIN_POINT_GAP;
          const maxR = latestPoints[idx + 1].time_ratio - MIN_POINT_GAP;
          nextRatio = Math.max(minR, Math.min(maxR, ratio));
        }
        return { time_ratio: nextRatio, speed };
      });
      latestPoints = next;
      setDraft({ clipId: clip.id, points: next, ease });
      onPreviewPoints?.(next, ease);
    };

    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      if (cleanupRef.current === cleanup) cleanupRef.current = null;
      setDraggingIdx(null);
    };

    const onUp = () => {
      cleanup();
      onCancelPreview?.();
      onCommit(latestPoints, ease);
      setDraft(null);
    };

    cleanupRef.current = cleanup;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const handleSvgClick = (e: React.MouseEvent<SVGSVGElement>) => {
    if ((e.target as Element)?.tagName?.toLowerCase() === "circle") return;
    const { ratio, speed } = clientToSvgCoords(e.clientX, e.clientY);
    if (ratio <= MIN_POINT_GAP || ratio >= 1 - MIN_POINT_GAP) return;
    if (points.some((p) => Math.abs(p.time_ratio - ratio) < MIN_POINT_GAP)) return;
    const next = [...points, { time_ratio: ratio, speed }].sort(
      (a, b) => a.time_ratio - b.time_ratio
    );
    onCommit(next, ease);
  };

  const baselineY = speedToY(1);

  return (
    <div className="editor-speedramp" data-testid="speed-ramp-editor">
      <svg
        ref={svgRef}
        className="editor-inspector__svg editor-speedramp__svg"
        viewBox="0 0 100 40"
        preserveAspectRatio="none"
        role="img"
        aria-label={t("editor.inspector.speedRampCurve")}
        onClick={handleSvgClick}
      >
        <line
          x1="0"
          y1={baselineY}
          x2="100"
          y2={baselineY}
          className="editor-speedramp__baseline"
        />
        <polyline className="editor-inspector__svg-line" points={polylinePoints} />
        {points.map((pt, idx) => {
          const cx = pt.time_ratio * 100;
          const cy = speedToY(pt.speed);
          const isEndpoint = idx === 0 || idx === points.length - 1;
          return (
            <circle
              key={`${idx}-${isEndpoint ? "end" : "mid"}`}
              cx={cx}
              cy={cy}
              r={draggingIdx === idx ? 2.6 : 2.0}
              className={`editor-speedramp__pt ${draggingIdx === idx ? "editor-speedramp__pt--active" : ""}`}
              onMouseDown={(e) => handlePointMouseDown(e, idx)}
              onDoubleClick={(e) => {
                e.stopPropagation();
                if (isEndpoint || points.length <= 2) return;
                const next = points.filter((_, i) => i !== idx);
                onCommit(next, ease);
              }}
            >
              <title>{`${Math.round(pt.time_ratio * 100)}% • ${pt.speed.toFixed(2)}x`}</title>
            </circle>
          );
        })}
      </svg>

      <div className="editor-speedramp__meta">
        <button
          type="button"
          className={`editor-chip ${ease === "smooth" ? "editor-chip--on" : ""}`}
          onClick={() => onCommit(points, ease === "smooth" ? "linear" : "smooth")}
        >
          {ease === "smooth"
            ? t("editor.inspector.speedRamp.easeSmooth")
            : t("editor.inspector.speedRamp.easeLinear")}
        </button>
        <span className="editor-inspector__sub">{t("editor.inspector.speedRamp.hint")}</span>
      </div>
    </div>
  );
};
