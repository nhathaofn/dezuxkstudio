import React, { useEffect, useRef, useState } from "react";
import type { Clip, EditOp, KeyframeTrack, ProjectDocument } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import {
  cloneKeyframeTracks,
  evaluateClipAnimatedState,
  upsertKeyframePoint,
} from "../core/keyframes";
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
  const [hovered, setHovered] = useState(false);
  const [draggingMode, setDraggingMode] = useState<"move" | "scale" | "rotate" | null>(null);
  const [snapState, setSnapState] = useState<{ x: boolean; y: boolean }>({ x: false, y: false });
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!enabled || playing || selectedClipIds.length !== 1) return;
    const bump = () => setTick((n) => (n + 1) % 1_000_000);
    const unsubTime = editorClock.subscribeTime(bump);
    const unsubOv = editorClock.subscribeOverrides(bump);
    return () => {
      unsubTime();
      unsubOv();
    };
  }, [enabled, playing, selectedClipIds.length]);

  useEffect(() => () => cleanupRef.current?.(), []);

  if (!enabled || playing) return null;

  const baseClip = findEditableClip(doc, selectedClipIds, editorClock.getPlayheadMs());
  if (!baseClip) return null;

  const merged = editorClock.mergeClipWithOverride(baseClip);
  const isText = merged.kind === "text";
  const clipTimeMs = Math.max(0, Math.round(editorClock.getPlayheadMs() - merged.start_ms));
  const anim = evaluateClipAnimatedState(merged, clipTimeMs);

  const docW = Math.max(1, doc.width || 1920);
  const docH = Math.max(1, doc.height || 1080);

  let cxPct: number;
  let cyPct: number;
  let widthPct: number;
  let heightPct: number;
  const posX = isText ? anim.textPosX : anim.posX;
  const posY = isText ? anim.textPosY : anim.posY;
  const scale = anim.scale;
  const rotation = isText ? 0 : anim.rotation;

  if (isText) {
    const fontSize = merged.text_style?.font_size ?? 42;
    const pxSize = Math.max(12, Math.round((fontSize / 1080) * docH));
    const lines = (merged.text_style?.text ?? "").split("\n");
    const maxLineLen = Math.max(...lines.map((l) => l.length), 4);
    const estW = maxLineLen * pxSize * 0.58 + pxSize * 0.9;
    const estH = lines.length * (pxSize * 1.25) + pxSize * 0.5;
    cxPct = posX * 100;
    cyPct = posY * 100;
    widthPct = clamp((estW / docW) * 100, 12, 92);
    heightPct = clamp((estH / docH) * 100, 6, 80);
  } else {
    const mediaItem = merged.media_id
      ? doc.media_bin.find((m) => m.id === merged.media_id)
      : undefined;
    const srcW = mediaItem?.width && mediaItem.width > 0 ? mediaItem.width : docW;
    const srcH = mediaItem?.height && mediaItem.height > 0 ? mediaItem.height : docH;
    const cropL = clamp(merged.transform?.crop_left ?? 0, 0, 0.9);
    const cropR = clamp(merged.transform?.crop_right ?? 0, 0, 0.9);
    const cropT = clamp(merged.transform?.crop_top ?? 0, 0, 0.9);
    const cropB = clamp(merged.transform?.crop_bottom ?? 0, 0, 0.9);
    const cropFracW = Math.max(0.05, 1 - cropL - cropR);
    const cropFracH = Math.max(0.05, 1 - cropT - cropB);

    const croppedW = srcW * cropFracW;
    const croppedH = srcH * cropFracH;
    const fitRatio = Math.min(docW / croppedW, docH / croppedH);
    const fitWPct = ((croppedW * fitRatio) / docW) * 100;
    const fitHPct = ((croppedH * fitRatio) / docH) * 100;

    cxPct = 50 + posX * 50;
    cyPct = 50 + posY * 50;
    widthPct = clamp(fitWPct * scale, 4, 240);
    heightPct = clamp(fitHPct * scale, 4, 240);
  }

  const isDefault = isText
    ? false
    : Math.abs(posX) < 0.005 &&
      Math.abs(posY) < 0.005 &&
      Math.abs(scale - 1) < 0.01 &&
      Math.abs(rotation) < 0.1;
  const isActive = hovered || draggingMode !== null;

  const boxTopPct = cyPct - heightPct / 2;
  const boxBottomPct = cyPct + heightPct / 2;
  const rotateNearTop = boxTopPct < 8;
  const rotateNearBottom = boxBottomPct > 92;
  const rotateStyle: React.CSSProperties | undefined = rotateNearTop
    ? rotateNearBottom
      ? { top: "6px", bottom: "auto" }
      : { top: "auto", bottom: "-20px" }
    : undefined;

  const beginGizmoDrag = (e: React.MouseEvent, mode: "move" | "scale" | "rotate") => {
    e.preventDefault();
    e.stopPropagation();
    const frameEl = frameRef.current;
    if (!frameEl) return;
    cleanupRef.current?.();

    const rect = frameEl.getBoundingClientRect();
    const startX = e.clientX;
    const startY = e.clientY;
    const dragClipTimeMs = Math.max(0, Math.round(editorClock.getPlayheadMs() - baseClip.start_ms));
    const startAnim = evaluateClipAnimatedState(baseClip, dragClipTimeMs);

    const origTextStyle = {
      text: baseClip.text_style?.text ?? "",
      ...baseClip.text_style,
    };
    const origPosX = isText ? startAnim.textPosX : startAnim.posX;
    const origPosY = isText ? startAnim.textPosY : startAnim.posY;
    const origScale = startAnim.scale;
    const origFontSize = baseClip.text_style?.font_size ?? 42;
    const origRot = startAnim.rotation;
    const origKeyframes = cloneKeyframeTracks(baseClip.keyframes);

    const hasPosXTrack = startAnim.hasTrack("pos_x");
    const hasPosYTrack = startAnim.hasTrack("pos_y");
    const hasScaleTrack = !isText && startAnim.hasTrack("scale");
    const hasRotTrack = !isText && startAnim.hasTrack("rotation");

    const centerClientX = rect.left + (cxPct / 100) * rect.width;
    const centerClientY = rect.top + (cyPct / 100) * rect.height;
    const startRadius = Math.max(12, Math.hypot(startX - centerClientX, startY - centerClientY));
    const startAngleDeg =
      (Math.atan2(startY - centerClientY, startX - centerClientX) * 180) / Math.PI;

    let dirty = false;
    let touchedTransform = false;
    let touchedTextStyle = false;
    let touchedKeyframes = false;
    let latestTransform = { ...(baseClip.transform ?? {}) };
    let latestTextStyle = { ...origTextStyle };
    let latestKeyframes: KeyframeTrack[] = origKeyframes;

    setDraggingMode(mode);

    const onMove = (mv: MouseEvent) => {
      dirty = true;
      if (mode === "move") {
        const dx = mv.clientX - startX;
        const dy = mv.clientY - startY;
        let snappedX = false;
        let snappedY = false;

        if (isText) {
          let nx = clamp(Math.round((origPosX + dx / Math.max(1, rect.width)) * 1000) / 1000, 0, 1);
          let ny = clamp(
            Math.round((origPosY + dy / Math.max(1, rect.height)) * 1000) / 1000,
            0,
            1
          );
          if (!mv.altKey) {
            if (Math.abs(nx - 0.5) <= 0.015) {
              nx = 0.5;
              snappedX = true;
            }
            if (Math.abs(ny - 0.5) <= 0.015) {
              ny = 0.5;
              snappedY = true;
            }
          }
          setSnapState((prev) =>
            prev.x === snappedX && prev.y === snappedY ? prev : { x: snappedX, y: snappedY }
          );

          let nextKf = origKeyframes;
          const nextText = { ...origTextStyle };
          const patch: Partial<Clip> = {};
          if (hasPosXTrack) {
            nextKf = upsertKeyframePoint(
              nextKf,
              "pos_x",
              dragClipTimeMs,
              nx,
              undefined,
              baseClip.duration_ms,
              baseClip.kind
            );
            touchedKeyframes = true;
          } else {
            nextText.pos_x = nx;
            touchedTextStyle = true;
          }
          if (hasPosYTrack) {
            nextKf = upsertKeyframePoint(
              nextKf,
              "pos_y",
              dragClipTimeMs,
              ny,
              undefined,
              baseClip.duration_ms,
              baseClip.kind
            );
            touchedKeyframes = true;
          } else {
            nextText.pos_y = ny;
            touchedTextStyle = true;
          }
          latestKeyframes = nextKf;
          latestTextStyle = nextText;
          if (touchedKeyframes) patch.keyframes = nextKf;
          if (touchedTextStyle) patch.text_style = nextText;
          editorClock.setClipOverride(baseClip.id, patch);
        } else {
          let nx = clamp(
            Math.round((origPosX + (dx / Math.max(1, rect.width)) * 2) * 1000) / 1000,
            -2,
            2
          );
          let ny = clamp(
            Math.round((origPosY + (dy / Math.max(1, rect.height)) * 2) * 1000) / 1000,
            -2,
            2
          );
          if (!mv.altKey) {
            if (Math.abs(nx) <= 0.03) {
              nx = 0;
              snappedX = true;
            }
            if (Math.abs(ny) <= 0.03) {
              ny = 0;
              snappedY = true;
            }
          }
          setSnapState((prev) =>
            prev.x === snappedX && prev.y === snappedY ? prev : { x: snappedX, y: snappedY }
          );

          let nextKf = origKeyframes;
          const nextTr = { ...(baseClip.transform ?? {}) };
          const patch: Partial<Clip> = {};
          if (hasPosXTrack) {
            nextKf = upsertKeyframePoint(
              nextKf,
              "pos_x",
              dragClipTimeMs,
              nx,
              undefined,
              baseClip.duration_ms,
              baseClip.kind
            );
            touchedKeyframes = true;
          } else {
            nextTr.pos_x = nx;
            touchedTransform = true;
          }
          if (hasPosYTrack) {
            nextKf = upsertKeyframePoint(
              nextKf,
              "pos_y",
              dragClipTimeMs,
              ny,
              undefined,
              baseClip.duration_ms,
              baseClip.kind
            );
            touchedKeyframes = true;
          } else {
            nextTr.pos_y = ny;
            touchedTransform = true;
          }
          latestKeyframes = nextKf;
          latestTransform = nextTr;
          if (touchedKeyframes) patch.keyframes = nextKf;
          if (touchedTransform) patch.transform = nextTr;
          editorClock.setClipOverride(baseClip.id, patch);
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
          touchedTextStyle = true;
          editorClock.setClipOverride(baseClip.id, { text_style: latestTextStyle });
        } else {
          const nextScale = clamp(Math.round(origScale * ratio * 100) / 100, 0.1, 8);
          if (hasScaleTrack) {
            latestKeyframes = upsertKeyframePoint(
              origKeyframes,
              "scale",
              dragClipTimeMs,
              nextScale,
              undefined,
              baseClip.duration_ms,
              baseClip.kind
            );
            touchedKeyframes = true;
            editorClock.setClipOverride(baseClip.id, { keyframes: latestKeyframes });
          } else {
            latestTransform = { ...(baseClip.transform ?? {}), scale: nextScale };
            touchedTransform = true;
            editorClock.setClipOverride(baseClip.id, { transform: latestTransform });
          }
        }
      } else if (mode === "rotate" && !isText) {
        const curAngleDeg =
          (Math.atan2(mv.clientY - centerClientY, mv.clientX - centerClientX) * 180) / Math.PI;
        let nextRot = clamp(
          Math.round((origRot + (curAngleDeg - startAngleDeg)) * 10) / 10,
          -360,
          360
        );
        if (mv.shiftKey) {
          nextRot = clamp(Math.round(nextRot / 15) * 15, -360, 360);
        }
        if (hasRotTrack) {
          latestKeyframes = upsertKeyframePoint(
            origKeyframes,
            "rotation",
            dragClipTimeMs,
            nextRot,
            undefined,
            baseClip.duration_ms,
            baseClip.kind
          );
          touchedKeyframes = true;
          editorClock.setClipOverride(baseClip.id, { keyframes: latestKeyframes });
        } else {
          latestTransform = { ...(baseClip.transform ?? {}), rotation: nextRot };
          touchedTransform = true;
          editorClock.setClipOverride(baseClip.id, { transform: latestTransform });
        }
      }
    };

    const cleanup = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      cleanupRef.current = null;
      setDraggingMode(null);
      setSnapState({ x: false, y: false });
    };

    const onUp = () => {
      cleanup();
      if (!dirty) {
        editorClock.setClipOverride(baseClip.id, null);
        return;
      }
      const patch: EditOp = {
        op: "update_clip",
        clip_id: baseClip.id,
        ...(touchedTextStyle ? { text_style: latestTextStyle } : {}),
        ...(touchedTransform ? { transform: latestTransform } : {}),
        ...(touchedKeyframes ? { keyframes: latestKeyframes } : {}),
      };
      const label =
        touchedKeyframes && !touchedTransform && !touchedTextStyle
          ? t("editor.op.keyframes")
          : t("editor.op.transform");
      void applyOps([patch], label).finally(() => editorClock.setClipOverride(baseClip.id, null));
    };

    cleanupRef.current = () => {
      cleanup();
      editorClock.setClipOverride(baseClip.id, null);
    };
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  return (
    <>
      {snapState.x && (
        <div
          className="editor-gizmo-snap-guide editor-gizmo-snap-guide--x"
          data-testid="gizmo-snap-x"
          aria-hidden="true"
        />
      )}
      {snapState.y && (
        <div
          className="editor-gizmo-snap-guide editor-gizmo-snap-guide--y"
          data-testid="gizmo-snap-y"
          aria-hidden="true"
        />
      )}
      <div
        className={`editor-canvas-gizmo ${isActive ? "editor-canvas-gizmo--active" : "editor-canvas-gizmo--idle"} ${isDefault ? "editor-canvas-gizmo--default" : ""}`}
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
        onMouseEnter={() => setHovered(true)}
        onMouseLeave={() => setHovered(false)}
        onMouseDown={(e) => beginGizmoDrag(e, "move")}
      >
        {!isText && (
          <div
            className={`editor-canvas-gizmo__rotate ${rotateNearTop ? "editor-canvas-gizmo__rotate--flipped" : ""}`}
            style={rotateStyle}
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
    </>
  );
};
