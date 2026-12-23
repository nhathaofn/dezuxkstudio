import type { Clip } from "../../../contracts/generated";

export interface ClockStoreSyncPatch {
  playheadMs?: number;
  skimMs?: number | null;
}

type VoidListener = () => void;

const STORE_SYNC_THROTTLE_MS = 120;

function mergeClipFields(base: Clip, patch: Partial<Clip>): Clip {
  return {
    ...base,
    ...patch,
    ...(base.grade || patch.grade
      ? { grade: { ...(base.grade ?? {}), ...(patch.grade ?? {}) } }
      : {}),
    ...(base.transform || patch.transform
      ? { transform: { ...(base.transform ?? {}), ...(patch.transform ?? {}) } }
      : {}),
    ...(base.text_style || patch.text_style
      ? {
          text_style: {
            text: "",
            ...(base.text_style ?? {}),
            ...(patch.text_style ?? {}),
          },
        }
      : {}),
  };
}

function mergePartialPatches(prev: Partial<Clip> | undefined, next: Partial<Clip>): Partial<Clip> {
  if (!prev) return { ...next };
  return {
    ...prev,
    ...next,
    ...(prev.grade || next.grade
      ? { grade: { ...(prev.grade ?? {}), ...(next.grade ?? {}) } }
      : {}),
    ...(prev.transform || next.transform
      ? { transform: { ...(prev.transform ?? {}), ...(next.transform ?? {}) } }
      : {}),
    ...(prev.text_style || next.text_style
      ? {
          text_style: {
            text: "",
            ...(prev.text_style ?? {}),
            ...(next.text_style ?? {}),
          },
        }
      : {}),
  };
}

class EditorClock {
  private playheadMs = 0;
  private skimMs: number | null = null;
  private clipOverrides = new Map<string, Partial<Clip>>();
  private trackGainOverrides = new Map<string, number>();
  private timeListeners = new Set<VoidListener>();
  private overrideListeners = new Set<VoidListener>();
  private storeSyncFn: ((patch: ClockStoreSyncPatch) => void) | null = null;
  private lastPlayheadSyncAt = 0;
  private trailingPlayheadTimer: ReturnType<typeof setTimeout> | null = null;
  private pendingPlayheadSync: number | null = null;

  bindStoreSync(fn: (patch: ClockStoreSyncPatch) => void): void {
    this.storeSyncFn = fn;
  }

  getPlayheadMs(): number {
    return this.playheadMs;
  }

  getSkimMs(): number | null {
    return this.skimMs;
  }

  getEffectiveTimeMs(playing: boolean, skimEnabled: boolean): number {
    if (!playing && skimEnabled && this.skimMs != null) {
      return this.skimMs;
    }
    return this.playheadMs;
  }

  private clearTrailingSync(): void {
    if (this.trailingPlayheadTimer) {
      clearTimeout(this.trailingPlayheadTimer);
      this.trailingPlayheadTimer = null;
    }
    this.pendingPlayheadSync = null;
  }

  private emitTime(): void {
    for (const fn of this.timeListeners) {
      fn();
    }
  }

  private emitOverrides(): void {
    for (const fn of this.overrideListeners) {
      fn();
    }
  }

  /** Updates playhead time; set syncStore=false during 60fps loops to throttle React store writes. */
  setPlayheadMs(ms: number, opts?: { syncStore?: boolean; fromStore?: boolean }): void {
    const safe = Math.max(0, Math.round(Number.isFinite(ms) ? ms : 0));
    const changed = safe !== this.playheadMs;
    this.playheadMs = safe;
    if (changed) {
      this.emitTime();
    }

    if (opts?.fromStore) {
      this.clearTrailingSync();
      return;
    }

    if (!this.storeSyncFn) return;
    if (opts?.syncStore !== false) {
      this.clearTrailingSync();
      this.lastPlayheadSyncAt = performance.now();
      this.storeSyncFn({ playheadMs: safe });
      return;
    }

    const now = performance.now();
    if (now - this.lastPlayheadSyncAt >= STORE_SYNC_THROTTLE_MS) {
      this.clearTrailingSync();
      this.lastPlayheadSyncAt = now;
      this.storeSyncFn({ playheadMs: safe });
    } else {
      this.pendingPlayheadSync = safe;
      if (!this.trailingPlayheadTimer) {
        const delay = Math.max(16, STORE_SYNC_THROTTLE_MS - (now - this.lastPlayheadSyncAt));
        this.trailingPlayheadTimer = setTimeout(() => {
          this.trailingPlayheadTimer = null;
          const pending = this.pendingPlayheadSync;
          this.pendingPlayheadSync = null;
          if (pending != null && this.storeSyncFn) {
            this.lastPlayheadSyncAt = performance.now();
            this.storeSyncFn({ playheadMs: pending });
          }
        }, delay);
      }
    }
  }

  setSkimMs(ms: number | null, opts?: { syncStore?: boolean; fromStore?: boolean }): void {
    const safe = ms == null ? null : Math.max(0, Math.round(Number.isFinite(ms) ? ms : 0));
    if (safe === this.skimMs) return;
    this.skimMs = safe;
    this.emitTime();
    if (!opts?.fromStore && opts?.syncStore && this.storeSyncFn) {
      this.storeSyncFn({ skimMs: safe });
    }
  }

  setClipOverride(clipId: string, patch: Partial<Clip> | null): void {
    if (!clipId) return;
    if (patch == null) {
      if (this.clipOverrides.delete(clipId)) {
        this.emitOverrides();
      }
      return;
    }
    const merged = mergePartialPatches(this.clipOverrides.get(clipId), patch);
    this.clipOverrides.set(clipId, merged);
    this.emitOverrides();
  }

  getClipOverride(clipId: string): Partial<Clip> | undefined {
    return this.clipOverrides.get(clipId);
  }

  mergeClipWithOverride(clip: Clip): Clip {
    const ov = this.clipOverrides.get(clip.id);
    if (!ov) return clip;
    return mergeClipFields(clip, ov);
  }

  setTrackGainOverride(trackId: string, gainDb: number | null): void {
    if (!trackId) return;
    if (gainDb == null || !Number.isFinite(gainDb)) {
      if (this.trackGainOverrides.delete(trackId)) {
        this.emitOverrides();
      }
      return;
    }
    const clamped = Math.max(-60, Math.min(12, gainDb));
    if (this.trackGainOverrides.get(trackId) === clamped) return;
    this.trackGainOverrides.set(trackId, clamped);
    this.emitOverrides();
  }

  getTrackGainOverride(trackId: string): number | undefined {
    return this.trackGainOverrides.get(trackId);
  }

  clearAllOverrides(): void {
    const hadAny = this.clipOverrides.size > 0 || this.trackGainOverrides.size > 0;
    this.clipOverrides.clear();
    this.trackGainOverrides.clear();
    if (hadAny) {
      this.emitOverrides();
    }
  }

  reset(opts?: { fromStore?: boolean }): void {
    this.clearTrailingSync();
    this.clipOverrides.clear();
    this.trackGainOverrides.clear();
    const hadTime = this.playheadMs !== 0 || this.skimMs !== null;
    this.playheadMs = 0;
    this.skimMs = null;
    if (hadTime) {
      this.emitTime();
    }
    if (!opts?.fromStore && this.storeSyncFn) {
      this.storeSyncFn({ playheadMs: 0, skimMs: null });
    }
  }

  subscribeTime(fn: VoidListener): () => void {
    this.timeListeners.add(fn);
    return () => {
      this.timeListeners.delete(fn);
    };
  }

  subscribeOverrides(fn: VoidListener): () => void {
    this.overrideListeners.add(fn);
    return () => {
      this.overrideListeners.delete(fn);
    };
  }
}

export const editorClock = new EditorClock();
