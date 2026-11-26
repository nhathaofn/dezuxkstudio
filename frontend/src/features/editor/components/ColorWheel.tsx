import React, { useCallback, useEffect, useRef, useState } from "react";

interface ColorWheelProps {
  label: string;
  x: number;
  y: number;
  resetTitle?: string;
  onLiveChange?: (x: number, y: number) => void;
  onCommit: (x: number, y: number) => void;
}

function clampToUnitCircle(rawX: number, rawY: number): [number, number] {
  const len = Math.hypot(rawX, rawY);
  if (len <= 1 || len === 0) {
    return [Math.max(-1, Math.min(1, rawX)), Math.max(-1, Math.min(1, rawY))];
  }
  return [rawX / len, rawY / len];
}

export const ColorWheel: React.FC<ColorWheelProps> = ({
  label,
  x,
  y,
  resetTitle,
  onLiveChange,
  onCommit,
}) => {
  const wheelRef = useRef<HTMLDivElement>(null);
  const cleanupRef = useRef<(() => void) | null>(null);
  const [draft, setDraft] = useState<[number, number] | null>(null);

  useEffect(() => () => cleanupRef.current?.(), []);

  const readCoords = useCallback((clientX: number, clientY: number): [number, number] => {
    const el = wheelRef.current;
    if (!el) return [0, 0];
    const rect = el.getBoundingClientRect();
    const radius = Math.max(1, Math.min(rect.width, rect.height) / 2);
    const nx = (clientX - (rect.left + rect.width / 2)) / radius;
    const ny = (clientY - (rect.top + rect.height / 2)) / radius;
    return clampToUnitCircle(nx, ny);
  }, []);

  const startDrag = useCallback(
    (downEvt: React.PointerEvent<HTMLDivElement>) => {
      downEvt.preventDefault();
      cleanupRef.current?.();
      let latest = readCoords(downEvt.clientX, downEvt.clientY);
      setDraft(latest);
      onLiveChange?.(latest[0], latest[1]);

      const onMove = (mv: PointerEvent) => {
        latest = readCoords(mv.clientX, mv.clientY);
        setDraft(latest);
        onLiveChange?.(latest[0], latest[1]);
      };
      const cleanup = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onEnd);
        window.removeEventListener("pointercancel", onEnd);
        if (cleanupRef.current === cleanup) {
          cleanupRef.current = null;
        }
      };
      const onEnd = () => {
        cleanup();
        setDraft(null);
        onCommit(latest[0], latest[1]);
      };
      cleanupRef.current = cleanup;
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onEnd);
      window.addEventListener("pointercancel", onEnd);
    },
    [readCoords, onLiveChange, onCommit]
  );

  const [dispX, dispY] = clampToUnitCircle(draft?.[0] ?? x, draft?.[1] ?? y);
  const maxOffsetPx = 24;

  return (
    <div className="editor-wheel-col">
      <div
        ref={wheelRef}
        role="slider"
        tabIndex={0}
        aria-label={label}
        aria-valuemin={-100}
        aria-valuemax={100}
        aria-valuenow={Math.round(dispX * 100)}
        title={resetTitle || label}
        className="editor-wheel"
        onPointerDown={startDrag}
        onDoubleClick={() => {
          cleanupRef.current?.();
          setDraft(null);
          onLiveChange?.(0, 0);
          onCommit(0, 0);
        }}
      >
        <div className="editor-wheel__cross-h" />
        <div className="editor-wheel__cross-v" />
        <div
          className="editor-wheel__puck"
          style={{
            transform: `translate(${(dispX * maxOffsetPx).toFixed(1)}px, ${(dispY * maxOffsetPx).toFixed(1)}px)`,
          }}
        />
      </div>
      <span className="editor-wheel__label">{label}</span>
    </div>
  );
};
