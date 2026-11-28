import { appConfig } from "../../../config/appConfig";
import { safeStorage } from "../../../lib/storage";
import type { ShortcutAction, ShortcutMap } from "./types";

export const DEFAULT_SHORTCUTS: ShortcutMap = {
  tool_select: "V",
  tool_razor: "C",
  toggle_play: "Space",
  shuttle_back: "J",
  shuttle_stop: "K",
  shuttle_forward: "L",
  step_back: "ArrowLeft",
  step_forward: "ArrowRight",
  set_in: "I",
  set_out: "O",
  add_marker: "M",
  split: "Ctrl+K",
  undo: "Ctrl+Z",
  redo: "Ctrl+Shift+Z",
  delete: "Delete",
  ripple_delete: "Shift+Delete",
  toggle_sticky: "R",
  toggle_snap: "S",
  open_command_palette: "Ctrl+P",
};

export const SHORTCUT_ORDER: ShortcutAction[] = [
  "toggle_play",
  "shuttle_back",
  "shuttle_stop",
  "shuttle_forward",
  "step_back",
  "step_forward",
  "tool_select",
  "tool_razor",
  "split",
  "undo",
  "redo",
  "delete",
  "ripple_delete",
  "set_in",
  "set_out",
  "add_marker",
  "toggle_sticky",
  "toggle_snap",
  "open_command_palette",
];

export function loadShortcuts(): ShortcutMap {
  try {
    const raw = safeStorage.get(appConfig.storageKeys.editorShortcuts);
    if (!raw) return { ...DEFAULT_SHORTCUTS };
    const parsed = JSON.parse(raw) as Partial<ShortcutMap>;
    return { ...DEFAULT_SHORTCUTS, ...parsed };
  } catch {
    return { ...DEFAULT_SHORTCUTS };
  }
}

export function saveShortcuts(map: ShortcutMap): void {
  try {
    safeStorage.set(appConfig.storageKeys.editorShortcuts, JSON.stringify(map));
  } catch {
    // ignore storage quota errors
  }
}

export function resetShortcuts(): ShortcutMap {
  const next = { ...DEFAULT_SHORTCUTS };
  saveShortcuts(next);
  return next;
}

export function eventToShortcutCombo(e: KeyboardEvent): string {
  const parts: string[] = [];
  if (e.ctrlKey || e.metaKey) parts.push("Ctrl");
  if (e.altKey) parts.push("Alt");
  if (e.shiftKey && !["Shift", "Control", "Alt", "Meta"].includes(e.key)) {
    parts.push("Shift");
  }
  let key = e.key;
  if (key === " ") key = "Space";
  else if (key.length === 1) key = key.toUpperCase();
  if (["Control", "Shift", "Alt", "Meta"].includes(key)) {
    return "";
  }
  parts.push(key);
  return parts.join("+");
}

export function matchShortcutAction(
  e: KeyboardEvent,
  shortcuts: ShortcutMap
): ShortcutAction | null {
  const combo = eventToShortcutCombo(e);
  if (!combo) return null;
  for (const act of SHORTCUT_ORDER) {
    if (shortcuts[act]?.toLowerCase() === combo.toLowerCase()) {
      return act;
    }
  }
  return null;
}

export function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  return el.isContentEditable;
}

let trailingEnterSuppressUntil = 0;

export function isTrailingEnterSubmitSuppressed(): boolean {
  return Date.now() < trailingEnterSuppressUntil;
}

export function clearTrailingEnterSubmitSuppression(): void {
  trailingEnterSuppressUntil = 0;
}

export function suppressTrailingEnterActivation(): void {
  trailingEnterSuppressUntil = Date.now() + 250;
  if (typeof window === "undefined") return;
  let cleaned = false;
  let timerId: ReturnType<typeof setTimeout> | null = null;
  const cleanup = () => {
    if (cleaned) return;
    cleaned = true;
    window.removeEventListener("keypress", onTrailingKey, true);
    window.removeEventListener("keyup", onTrailingKey, true);
    if (timerId !== null) {
      clearTimeout(timerId);
      timerId = null;
    }
  };
  const onTrailingKey = (ev: KeyboardEvent) => {
    if (ev.key !== "Enter") return;
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.type === "keyup") {
      cleanup();
    }
  };
  window.addEventListener("keypress", onTrailingKey, true);
  window.addEventListener("keyup", onTrailingKey, true);
  timerId = setTimeout(cleanup, 250);
}
