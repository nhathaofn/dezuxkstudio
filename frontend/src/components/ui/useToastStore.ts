import { create } from "zustand";

export type ToastKind = "info" | "success" | "warning" | "error";

export interface ToastAction {
  label: string;
  onClick: () => void;
}

export interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
  action?: ToastAction;
}

export interface ShowToastOptions {
  kind?: ToastKind;
  message: string;
  action?: ToastAction;
  durationMs?: number;
}

interface ToastState {
  items: ToastItem[];
  show: (opts: ShowToastOptions) => number;
  dismiss: (id: number) => void;
  clear: () => void;
}

const MAX_TOASTS = 4;
const DEFAULT_DURATION_MS = 3800;

let nextToastId = 1;
const timers = new Map<number, ReturnType<typeof setTimeout>>();

function clearTimer(id: number): void {
  const timer = timers.get(id);
  if (timer) {
    clearTimeout(timer);
    timers.delete(id);
  }
}

export const useToastStore = create<ToastState>((set, get) => ({
  items: [],

  show: ({ kind = "info", message, action, durationMs = DEFAULT_DURATION_MS }) => {
    const id = nextToastId++;
    const item: ToastItem = { id, kind, message, action };

    set((state) => {
      const next = [...state.items, item];
      if (next.length > MAX_TOASTS) {
        const dropped = next.splice(0, next.length - MAX_TOASTS);
        for (const d of dropped) clearTimer(d.id);
      }
      return { items: next };
    });

    if (durationMs > 0) {
      const handle = setTimeout(() => {
        timers.delete(id);
        get().dismiss(id);
      }, durationMs);
      timers.set(id, handle);
    }

    return id;
  },

  dismiss: (id) => {
    clearTimer(id);
    set((state) => ({
      items: state.items.filter((t) => t.id !== id),
    }));
  },

  clear: () => {
    for (const timer of timers.values()) clearTimeout(timer);
    timers.clear();
    set({ items: [] });
  },
}));

export const toast = {
  info: (message: string, opts?: Omit<ShowToastOptions, "kind" | "message">) =>
    useToastStore.getState().show({ kind: "info", message, ...opts }),
  success: (message: string, opts?: Omit<ShowToastOptions, "kind" | "message">) =>
    useToastStore.getState().show({ kind: "success", message, ...opts }),
  warning: (message: string, opts?: Omit<ShowToastOptions, "kind" | "message">) =>
    useToastStore.getState().show({ kind: "warning", message, ...opts }),
  error: (message: string, opts?: Omit<ShowToastOptions, "kind" | "message">) =>
    useToastStore.getState().show({ kind: "error", message, ...opts }),
};
