import React, { useEffect, useRef, useState } from "react";
import { ChevronDown } from "lucide-react";
import { EditorFadeCurveValues, type EditorFadeCurve } from "../../../contracts/generated";
import { evaluateFadeCurve } from "../core/looks";

interface FadeCurvePickerProps {
  value: EditorFadeCurve;
  active?: boolean;
  ariaLabel: string;
  labelForCurve: (curve: EditorFadeCurve) => string;
  onChange: (curve: EditorFadeCurve) => void;
}

function buildCurvePolyline(curve: EditorFadeCurve): string {
  const pts: string[] = [];
  for (let i = 0; i <= 10; i++) {
    const t = i / 10;
    const val = evaluateFadeCurve(curve, t);
    const x = (t * 16).toFixed(1);
    const y = (12 - val * 10 - 1).toFixed(1);
    pts.push(`${x},${y}`);
  }
  return pts.join(" ");
}

export const FadeCurvePicker: React.FC<FadeCurvePickerProps> = ({
  value,
  active,
  ariaLabel,
  labelForCurve,
  onChange,
}) => {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
      }
    };
    window.addEventListener("mousedown", onDocDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("mousedown", onDocDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  return (
    <div ref={wrapRef} className="editor-curve-picker">
      <button
        type="button"
        className={`editor-curve-btn ${active ? "editor-curve-btn--active" : ""}`}
        aria-label={ariaLabel}
        aria-expanded={open}
        title={labelForCurve(value)}
        onClick={() => setOpen((v) => !v)}
      >
        <svg width="16" height="12" viewBox="0 0 16 12" aria-hidden="true">
          <polyline
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
            points={buildCurvePolyline(value)}
          />
        </svg>
        <ChevronDown size={10} />
      </button>

      {open && (
        <div className="editor-curve-menu" role="menu" aria-label={ariaLabel}>
          {EditorFadeCurveValues.map((fc) => (
            <button
              key={fc}
              type="button"
              role="menuitemradio"
              aria-checked={fc === value}
              className={`editor-curve-menu__item ${fc === value ? "editor-curve-menu__item--active" : ""}`}
              onClick={() => {
                onChange(fc);
                setOpen(false);
              }}
            >
              <svg width="16" height="12" viewBox="0 0 16 12" aria-hidden="true">
                <polyline
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.5"
                  points={buildCurvePolyline(fc)}
                />
              </svg>
              <span>{labelForCurve(fc)}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
