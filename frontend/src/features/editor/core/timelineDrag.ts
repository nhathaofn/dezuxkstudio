import type { Clip } from "../../../contracts/generated";
import { clampRollPairListDeltaMs, type RollClipPair } from "./timelineMath";

export interface ClipTransformEdit {
  clipId: string;
  dxPx: number;
  widthPx?: number;
}

const savedOriginalWidths = new WeakMap<HTMLElement, string>();
const pendingDragRafs = new WeakMap<
  HTMLElement,
  { rafId: number; edits: readonly ClipTransformEdit[] }
>();

function escapeAttrSelectorValue(value: string): string {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") {
    return CSS.escape(value);
  }
  return value.replace(/["\\]/g, "\\$&");
}

function findClipElements(containerEl: HTMLElement, clipId: string): NodeListOf<HTMLElement> {
  const safeId = escapeAttrSelectorValue(clipId);
  return containerEl.querySelectorAll<HTMLElement>(`[data-clip-id="${safeId}"]`);
}

function applySingleClipEdit(el: HTMLElement, dxPx: number, widthPx?: number): void {
  const safeDx = Number.isFinite(dxPx) ? Math.round(dxPx * 100) / 100 : 0;
  el.style.transform = `translate3d(${safeDx}px, 0, 0)`;
  if (widthPx !== undefined && Number.isFinite(widthPx)) {
    if (!savedOriginalWidths.has(el)) {
      savedOriginalWidths.set(el, el.style.width);
    }
    el.style.width = `${Math.max(1, Math.round(widthPx * 100) / 100)}px`;
  }
}

function clearSingleClipTransform(el: HTMLElement): void {
  el.style.transform = "";
  if (savedOriginalWidths.has(el)) {
    el.style.width = savedOriginalWidths.get(el) ?? "";
    savedOriginalWidths.delete(el);
  }
}

/** Synchronously applies 60fps translate3d and optional width overrides onto [data-clip-id] DOM nodes. */
export function applyDragTransforms(
  containerEl: HTMLElement | null,
  edits: readonly ClipTransformEdit[]
): void {
  if (!containerEl || edits.length === 0) return;
  for (const edit of edits) {
    const nodes = findClipElements(containerEl, edit.clipId);
    for (const node of nodes) {
      applySingleClipEdit(node, edit.dxPx, edit.widthPx);
    }
  }
}

/** Coalesces drag transform DOM writes to one requestAnimationFrame per frame for 60fps drags. */
export function scheduleDragTransforms(
  containerEl: HTMLElement | null,
  edits: readonly ClipTransformEdit[]
): void {
  if (!containerEl) return;
  if (typeof requestAnimationFrame !== "function") {
    applyDragTransforms(containerEl, edits);
    return;
  }
  const existing = pendingDragRafs.get(containerEl);
  if (existing) {
    existing.edits = edits;
    return;
  }
  const state = { rafId: 0, edits };
  state.rafId = requestAnimationFrame(() => {
    const latest = pendingDragRafs.get(containerEl);
    pendingDragRafs.delete(containerEl);
    if (latest) {
      applyDragTransforms(containerEl, latest.edits);
    }
  });
  pendingDragRafs.set(containerEl, state);
}

/** Cancels any pending rAF drag writes and restores [data-clip-id] DOM transforms & pre-drag widths. */
export function clearDragTransforms(
  containerEl: HTMLElement | null,
  clipIds?: readonly string[]
): void {
  if (!containerEl) return;
  const pending = pendingDragRafs.get(containerEl);
  if (pending) {
    if (typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(pending.rafId);
    }
    pendingDragRafs.delete(containerEl);
  }
  if (clipIds && clipIds.length > 0) {
    for (const id of clipIds) {
      for (const node of findClipElements(containerEl, id)) {
        clearSingleClipTransform(node);
      }
    }
    return;
  }
  const all = containerEl.querySelectorAll<HTMLElement>("[data-clip-id]");
  for (const node of all) {
    clearSingleClipTransform(node);
  }
}

/** Imperatively positions or hides the vertical timeline snap guide element (expects CSS left: 0). */
export function updateSnapGuideEl(el: HTMLElement | null, leftPx: number | null): void {
  if (!el) return;
  if (leftPx == null || !Number.isFinite(leftPx)) {
    el.style.display = "none";
    el.style.transform = "";
    return;
  }
  const x = Math.round(leftPx * 100) / 100;
  el.style.display = "";
  el.style.transform = `translate3d(${x}px, 0, 0)`;
}

/** Imperatively updates the floating timeline drag HUD text and position with zero React re-renders. */
export function updateDragHudEl(
  el: HTMLElement | null,
  text: string | null,
  leftPx?: number,
  topPx?: number
): void {
  if (!el) return;
  if (text == null) {
    el.style.display = "none";
    el.style.transform = "";
    return;
  }
  el.style.display = "";
  el.textContent = text;
  if (leftPx !== undefined && Number.isFinite(leftPx)) {
    const x = Math.round(leftPx * 100) / 100;
    const y = topPx !== undefined && Number.isFinite(topPx) ? Math.round(topPx * 100) / 100 : 0;
    el.style.transform = `translate3d(${x}px, ${y}px, 0)`;
  }
}

/** Computes clamped roll-edit delta (ms) enforcing 100ms min clip duration and source bounds on main + linked clips. */
export function computeRollDeltaMs(
  leftClip: Clip,
  rightClip: Clip,
  rawDeltaMs: number,
  linkedLeft?: Clip,
  linkedRight?: Clip
): number {
  const mainGap = rightClip.start_ms - (leftClip.start_ms + leftClip.duration_ms);
  if (mainGap < -1 || mainGap > 1) return 0;

  const pairs: RollClipPair[] = [{ left: leftClip, right: rightClip }];
  if (linkedLeft && linkedRight) {
    const linkedGap = linkedRight.start_ms - (linkedLeft.start_ms + linkedLeft.duration_ms);
    if (linkedGap >= -1 && linkedGap <= 1) {
      pairs.push({ left: linkedLeft, right: linkedRight });
    }
  }
  return clampRollPairListDeltaMs(pairs, rawDeltaMs);
}

/** Imperatively translates a keyframe diamond wrapper horizontally during 60fps dragging. */
export function applyKeyframeDiamondDrag(el: HTMLElement | null, dxPx: number): void {
  if (!el) return;
  const safeDx = Number.isFinite(dxPx) ? Math.round(dxPx * 100) / 100 : 0;
  el.style.transform = `translate3d(${safeDx}px, 0, 0)`;
}

/** Clears imperative horizontal drag translation from a keyframe diamond wrapper. */
export function clearKeyframeDiamondDrag(el: HTMLElement | null): void {
  if (!el) return;
  el.style.transform = "";
}
