import React, { useEffect, useRef, useState } from "react";
import type { Clip, ProjectDocument } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { editorClock } from "../engine/editorClock";
import { useEditorStore } from "../useEditorStore";

export interface PreviewCanvasGizmoProps {
  doc: ProjectDocument;
  frameRef: React.RefObject<HTMLDivElement | null>;
  enabled: boolean;
}

function clamp(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.max(min, Math.min(max, v));
}

function findEditableClip(
  doc: ProjectDocument,
  selectedClipIds: string[],
  timeMs: number
): Clip | null {
  if (selectedClipIds.length !== 1) return null;
  const targetId = selectedClipIds[0];
  for (const tr of doc.tracks) {
    if (tr.kind !== "video") continue;
    const clip = tr.clips.find((c) => c.id === targetId);
    if (clip && timeMs >= clip.start_ms && timeMs < clip.start_ms + clip.duration_ms) {
      return clip;
    }
  }
  return null;
}

export const PreviewCanvasGizmo: React.FC<PreviewCanvasGizmoProps> = ({
  doc,
  frameRef,
  enabled,
}) => {
  const t = useT();
  const playing = useEditorStore((s) => s.playing);
  const selectedClipIds = useEditorStore((s) => s.selectedClipIds);
  const applyOps = useEditorStore((s) => s.applyOps);

  const [, setTick] = useState(0);
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    const bump = () => setTick((n) => (n + 1) % 1_000_000);
    const unsubTime = editorClock.subscribeTime(bump);
    const unsubOv = editorClock.subscribeOverrides(bump);
    return () => {
      unsubTime();
      unsubOv();
    };
  }, []);

  useEffect(() => () => cleanupRef.current?.(), []);

  if (!enabled || playing) return null;

  const baseClip = findEditableClip(doc, selectedClipIds, editorClock.getPlayheadMs());
  if (!baseClip) return null;

  const merged = editorClock.mergeClipWithOverride(baseClip);
  const isText = merged.kind === "text";

  const cxPct = isText
    ? (merged.text_style?.pos_x ?? 0.5) * 100
    : 50 + (merged.transform?.pos_x ?? 0) * 50;
  const cyPct = isText
    ? (merged.text_style?.pos_y ?? 0.85) * 100
    : 50 + (merged.transform?.pos_y ?? 0) * 50;
  const scale = merged.transform?.scale ?? 1;
  const rotation = isText ? 0 : (merged.transform?.rotation ?? 0);

  const fontSize = merged.text_style?.font_size ?? 42;
  const widthPct = isText
    ? clamp((fontSize / 1080) * 100 * 6, 18, 82)
    : clamp(scale * 100, 10, 180);
  const heightPct = isText
    ? clamp((fontSize / 1080) * 100 * 1.9, 8, 42)
    : clamp(scale * 100, 10, 180);

  const beginGizmoDrag = (e: React.MouseEvent, mode: "move" | "scale" | "rotate") => {
    e.preventDefault();
    e.stopPropagation();
    const frameEl = frameRef.current;
    if (!frameEl) return;
    cleanupRef.current?.();

    const rect = frameEl.getBoundingClientRect();
    const startX = e.clientX;
    const startY = e.clientY;

    const origTextStyle = {
      text: baseClip.text_style?.text ?? "",
      ...baseClip.text_style,
    };
    const origPosX = isText
      ? (baseClip.text_style?.pos_x ?? 0.5)
      : (baseClip.transform?.pos_x ?? 0);
    const origPosY = isText
      ? (baseClip.text_style?.pos_y ?? 0.85)
      : (baseClip.transform?.pos_y ?? 0);
    const origScale = baseClip.transform?.scale ?? 1;
    const origFontSize = baseClip.text_style?.font_size ?? 42;
    const origRot = baseClip.transform?.rotation ?? 0;

    const centerClientX = rect.left + (cxPct / 100) * rect.width;
    const centerClientY = rect.top + (cyPct / 100) * rect.height;
    const startRadius = Math.max(12, Math.hypot(startX - centerClientX, startY - centerClientY));
    const startAngleDeg =
      (Math.atan2(startY - centerClientY, startX - centerClientX) * 180) / Math.PI;

    let dirty = false;
    let latestTransform = { ...(baseClip.transform ?? {}) };
    let latestTextStyle = { ...origTextStyle };

    const onMove = (mv: MouseEvent) => {
      dirty = true;
      if (mode === "move") {
        const dx = mv.clientX - startX;
        const dy = mv.clientY - startY;
        if (isText) {
          const nx = clamp(
            Math.round((origPosX + dx / Math.max(1, rect.width)) * 1000) / 1000,
            0,
            1
          );
          const ny = clamp(
            Math.round((origPosY + dy / Math.max(1, rect.height)) * 1000) / 1000,
            0,
            1
          );
          latestTextStyle = { ...origTextStyle, pos_x: nx, pos_y: ny };
          editorClock.setClipOverride(baseClip.id, { text_style: latestTextStyle });
        } else {
          const nx = clamp(
            Math.round((origPosX + (dx / Math.max(1, rect.width)) * 2) * 1000) / 1000,
            -2,
            2
          );
          const ny = clamp(
            Math.round((origPosY + (dy / Math.max(1, rect.height)) * 2) * 1000) / 1000,
            -2,
            2
          );
          latestTransform = { ...(baseClip.transform ?? {}), pos_x: nx, pos_y: ny };
          editorClock.setClipOverride(baseClip.id, { transform: latestTransform });
        }
      } else if (mode === "scale") {
        const curRadius = Math.max(
          6,
          Math.hypot(mv.clientX - centerClientX, mv.clientY - centerClientY)
        );
        const ratio = curRadius / startRadius;
        if (isText) {
          const nextSize = clamp(Math.round(origFontSize * ratio), 12, 160);
          latestTextStyle = { ...origTextStyle, font_size: nextSize };
          editorClock.setClipOverride(baseClip.id, { text_style: latestTextStyle });
        } else {
          const nextScale = clamp(Math.round(origScale * ratio * 100) / 100, 0.1, 4);
          latestTransform = { ...(baseClip.transform ?? {}), scale: nextScale };
          editorClock.setClipOverride(baseClip.id, { transform: latestTransform });
        }
      } else if (mode === "rotate" && !isText) {
        const curAngleDeg =
          (Math.atan2(mv.clientY - centerClientY, mv.clientX - centerClientX) * 180) / Math.PI;
        let nextRot = Math.round((origRot + (curAngleDeg - startAngleDeg)) * 10) / 10;
        if (mv.shiftKey) {
          nextRot = Math.round(nextRot / 15) * 15;
        }
        latestTransform = { ...(baseClip.transform ?? {}), rotation: nextRot };
        editorClock.setClipOverride(baseClip.id, { transform: latestTransform });
      }
    };

    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      if (cleanupRef.current === cleanup) cleanupRef.current = null;
    };

    const onUp = () => {
      cleanup();
      if (!dirty) {
        editorClock.setClipOverride(baseClip.id, null);
        return;
      }
      const patch = isText
        ? { op: "update_clip" as const, clip_id: baseClip.id, text_style: latestTextStyle }
        : { op: "update_clip" as const, clip_id: baseClip.id, transform: latestTransform };
      void applyOps([patch], t("editor.op.transform")).finally(() =>
        editorClock.setClipOverride(baseClip.id, null)
      );
    };

    cleanupRef.current = cleanup;
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  return (
    <div
      className="editor-canvas-gizmo"
      data-testid="preview-canvas-gizmo"
      role="region"
      aria-label={t("editor.preview.transformGizmo")}
      style={{
        left: `${cxPct}%`,
        top: `${cyPct}%`,
        width: `${widthPct}%`,
        height: `${heightPct}%`,
        transform: `translate(-50%, -50%) rotate(${rotation}deg)`,
      }}
      onMouseDown={(e) => beginGizmoDrag(e, "move")}
    >
      {!isText && (
        <div
          className="editor-canvas-gizmo__rotate"
          role="slider"
          aria-label={t("editor.inspector.rotation")}
          aria-valuemin={-360}
          aria-valuemax={360}
          aria-valuenow={Math.round(rotation)}
          onMouseDown={(e) => beginGizmoDrag(e, "rotate")}
        />
      )}
      <div
        className="editor-canvas-gizmo__handle editor-canvas-gizmo__handle--nw"
        onMouseDown={(e) => beginGizmoDrag(e, "scale")}
      />
      <div
        className="editor-canvas-gizmo__handle editor-canvas-gizmo__handle--ne"
        onMouseDown={(e) => beginGizmoDrag(e, "scale")}
      />
      <div
        className="editor-canvas-gizmo__handle editor-canvas-gizmo__handle--sw"
        onMouseDown={(e) => beginGizmoDrag(e, "scale")}
      />
      <div
        className="editor-canvas-gizmo__handle editor-canvas-gizmo__handle--se"
        onMouseDown={(e) => beginGizmoDrag(e, "scale")}
      />
    </div>
  );
};
