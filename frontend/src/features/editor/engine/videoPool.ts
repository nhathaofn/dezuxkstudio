import type { Clip, ProjectDocument } from "../../../contracts/generated";
import { mapTimelineOffsetToSourceMs } from "../core/looks";
import { editorAudioEngine } from "./webAudioEngine";

export interface EditorVideoPoolOptions {
  maxVideoDecoders?: number;
  onFrameReady?: () => void;
}

interface FilmstripCacheEntry {
  img: HTMLImageElement;
  loaded: boolean;
}

interface ClipLastFrameEntry {
  canvas: HTMLCanvasElement;
  width: number;
  height: number;
  timeSec: number;
}

/**
 * Manages HTMLVideoElement/HTMLAudioElement/HTMLImageElement pooling outside React render cycles
 * with LRU bounding, lookahead pre-warming across upcoming cuts, coalesced non-blocking seeks,
 * and zero-flash last-frame / filmstrip fallbacks during scrubbing.
 */
export class EditorVideoPool {
  private readonly maxVideoDecoders: number;
  private onFrameReady?: () => void;

  private videos = new Map<string, HTMLVideoElement>();
  private videoUrls = new Map<string, string>();
  private videoCleanup = new Map<string, () => void>();
  private decodedVideoClips = new Set<string>();
  private pendingSeekSec = new Map<string, number>();
  private lastFrames = new Map<string, ClipLastFrameEntry>();

  private audios = new Map<string, HTMLAudioElement>();
  private audioUrls = new Map<string, string>();

  private images = new Map<string, HTMLImageElement>();
  private imageUrls = new Map<string, string>();
  private imageCleanup = new Map<string, () => void>();

  private filmstrips = new Map<string, FilmstripCacheEntry>();
  private filmstripScratch: HTMLCanvasElement | null = null;
  private activePinnedVideoIds = new Set<string>();

  constructor(options?: EditorVideoPoolOptions) {
    this.maxVideoDecoders = Math.max(2, options?.maxVideoDecoders ?? 10);
    this.onFrameReady = options?.onFrameReady;
  }

  setOnFrameReady(cb?: () => void): void {
    this.onFrameReady = cb;
  }

  markActiveVideoIds(ids: Set<string>): void {
    this.activePinnedVideoIds = new Set(ids);
  }

  getVideo(clipId: string): HTMLVideoElement | undefined {
    return this.videos.get(clipId);
  }

  getImage(clipId: string): HTMLImageElement | undefined {
    return this.images.get(clipId);
  }

  getAudio(clipId: string): HTMLAudioElement | undefined {
    return this.audios.get(clipId);
  }

  getActiveVideoCount(): number {
    return this.videos.size;
  }

  private touchVideoLRU(clipId: string): void {
    const vid = this.videos.get(clipId);
    if (!vid) return;
    this.videos.delete(clipId);
    this.videos.set(clipId, vid);
  }

  private evictVideosIfNeeded(protectedId?: string): void {
    if (this.videos.size <= this.maxVideoDecoders) return;
    for (const cid of this.videos.keys()) {
      if (this.videos.size <= this.maxVideoDecoders) break;
      if (cid === protectedId || this.activePinnedVideoIds.has(cid)) continue;
      this.disposeVideo(cid);
    }
    // If still above cap due to all entries being pinned, evict oldest non-protected entry.
    for (const cid of this.videos.keys()) {
      if (this.videos.size <= this.maxVideoDecoders) break;
      if (cid === protectedId) continue;
      this.disposeVideo(cid);
    }
  }

  acquireVideo(clipId: string, url: string): HTMLVideoElement {
    const existing = this.videos.get(clipId);
    if (existing && this.videoUrls.get(clipId) === url) {
      this.touchVideoLRU(clipId);
      return existing;
    }
    if (existing) {
      this.disposeVideo(clipId);
    }

    const vid = document.createElement("video");
    vid.crossOrigin = "anonymous";
    vid.playsInline = true;
    vid.muted = true; // Video tracks render pixels only; audio routes through Audio tracks.
    vid.preload = "auto";
    vid.setAttribute("data-url", url);

    const flushQueuedSeekOrNotify = () => {
      if (vid.videoWidth > 0 && vid.readyState >= 2) {
        this.decodedVideoClips.add(clipId);
      }
      const queued = this.pendingSeekSec.get(clipId);
      if (queued != null && !vid.seeking && vid.readyState >= 1) {
        this.pendingSeekSec.delete(clipId);
        if (Math.abs(vid.currentTime - queued) > 0.03) {
          try {
            vid.currentTime = queued;
            if (vid.videoWidth > 0 && vid.readyState >= 2) {
              this.onFrameReady?.();
            }
            return;
          } catch {
            // ignore seek error before metadata ready
          }
        }
      }
      this.onFrameReady?.();
    };

    const onLoadedMetadata = () => flushQueuedSeekOrNotify();
    const onLoadedData = () => flushQueuedSeekOrNotify();
    const onCanPlay = () => flushQueuedSeekOrNotify();
    const onSeeked = () => flushQueuedSeekOrNotify();
    vid.addEventListener("loadedmetadata", onLoadedMetadata);
    vid.addEventListener("loadeddata", onLoadedData);
    vid.addEventListener("canplay", onCanPlay);
    vid.addEventListener("seeked", onSeeked);

    this.videoCleanup.set(clipId, () => {
      vid.removeEventListener("loadedmetadata", onLoadedMetadata);
      vid.removeEventListener("loadeddata", onLoadedData);
      vid.removeEventListener("canplay", onCanPlay);
      vid.removeEventListener("seeked", onSeeked);
    });

    this.videos.set(clipId, vid);
    this.videoUrls.set(clipId, url);
    vid.src = url;
    this.evictVideosIfNeeded(clipId);
    return vid;
  }

  acquireAudio(clipId: string, url: string): HTMLAudioElement {
    const existing = this.audios.get(clipId);
    if (existing && this.audioUrls.get(clipId) === url) {
      return existing;
    }
    if (existing) {
      this.disposeAudio(clipId);
    }
    const aud = document.createElement("audio");
    aud.crossOrigin = "anonymous";
    aud.preload = "auto";
    aud.setAttribute("data-url", url);
    aud.src = url;
    this.audios.set(clipId, aud);
    this.audioUrls.set(clipId, url);
    return aud;
  }

  acquireImage(clipId: string, url: string): HTMLImageElement {
    const existing = this.images.get(clipId);
    if (existing && this.imageUrls.get(clipId) === url) {
      return existing;
    }
    if (existing) {
      this.disposeImage(clipId);
    }
    const img = new Image();
    img.crossOrigin = "anonymous";
    img.setAttribute("data-url", url);
    const onLoad = () => this.onFrameReady?.();
    img.addEventListener("load", onLoad);
    this.imageCleanup.set(clipId, () => img.removeEventListener("load", onLoad));
    this.images.set(clipId, img);
    this.imageUrls.set(clipId, url);
    img.src = url;
    return img;
  }

  /**
   * Issues a non-blocking, coalesced seek. While vid.seeking is true (or metadata isn't ready yet),
   * records pendingSeekSec so rapid ruler/skim drags never stall the decoder queue.
   */
  seekVideo(clipId: string, vid: HTMLVideoElement, targetSec: number, fastMode = false): void {
    const safeSec = Math.max(0, Number.isFinite(targetSec) ? targetSec : 0);
    if (vid.seeking || vid.readyState < 1) {
      this.pendingSeekSec.set(clipId, safeSec);
      return;
    }
    if (Math.abs(vid.currentTime - safeSec) <= 0.04) {
      this.pendingSeekSec.delete(clipId);
      return;
    }
    this.pendingSeekSec.delete(clipId);
    try {
      if (
        fastMode &&
        Math.abs(vid.currentTime - safeSec) > 0.25 &&
        typeof (vid as HTMLVideoElement & { fastSeek?: (t: number) => void }).fastSeek ===
          "function"
      ) {
        (vid as HTMLVideoElement & { fastSeek: (t: number) => void }).fastSeek(safeSec);
      } else {
        vid.currentTime = safeSec;
      }
    } catch {
      // ignore seek errors before metadata finishes loading
    }
  }

  /** Captures the latest live video frame so subsequent seeks can hold it instead of flashing black. */
  captureLastFrame(clipId: string, vid: HTMLVideoElement): void {
    if (vid.videoWidth <= 0 || vid.videoHeight <= 0 || vid.readyState < 2) return;
    if (typeof document === "undefined") return;
    let entry = this.lastFrames.get(clipId);
    if (entry && Math.abs(entry.timeSec - vid.currentTime) < 0.005) {
      return;
    }
    if (!entry) {
      entry = {
        canvas: document.createElement("canvas"),
        width: vid.videoWidth,
        height: vid.videoHeight,
        timeSec: vid.currentTime,
      };
      this.lastFrames.set(clipId, entry);
    }
    if (entry.canvas.width !== vid.videoWidth || entry.canvas.height !== vid.videoHeight) {
      entry.canvas.width = vid.videoWidth;
      entry.canvas.height = vid.videoHeight;
    }
    const ctx = entry.canvas.getContext?.("2d");
    if (!ctx) return;
    try {
      ctx.drawImage(vid, 0, 0, vid.videoWidth, vid.videoHeight);
      entry.width = vid.videoWidth;
      entry.height = vid.videoHeight;
      entry.timeSec = vid.currentTime;
    } catch {
      // ignore tainted or unready video draw errors
    }
  }

  /**
   * Resolves the best zero-flash source for a video clip:
   * live video if ready >= 2, held last decoded frame if seeking/loading, or cached filmstrip sprite frame.
   */
  resolveVideoDrawSource(
    clip: Clip,
    vid: HTMLVideoElement | undefined,
    sourceTimeMs: number,
    filmstripUrl?: string,
    cols?: number,
    rows?: number,
    tileW?: number,
    tileH?: number
  ): {
    source: Exclude<CanvasImageSource, SVGImageElement>;
    width: number;
    height: number;
  } | null {
    if (vid && vid.videoWidth > 0 && vid.readyState >= 2) {
      this.captureLastFrame(clip.id, vid);
      return { source: vid, width: vid.videoWidth, height: vid.videoHeight };
    }
    const held = this.lastFrames.get(clip.id);
    if (held && held.width > 0 && held.height > 0 && this.decodedVideoClips.has(clip.id)) {
      return { source: held.canvas, width: held.width, height: held.height };
    }
    if (filmstripUrl) {
      const stripFallback = this.renderFilmstripFallbackFrame(
        clip,
        sourceTimeMs,
        filmstripUrl,
        cols ?? 4,
        rows ?? 1,
        tileW ?? 160,
        tileH ?? 90
      );
      if (stripFallback) return stripFallback;
    }
    return null;
  }

  private getFilmstripEntry(url: string): FilmstripCacheEntry {
    const existing = this.filmstrips.get(url);
    if (existing) return existing;
    const img = new Image();
    img.crossOrigin = "anonymous";
    const entry: FilmstripCacheEntry = { img, loaded: false };
    img.addEventListener("load", () => {
      entry.loaded = img.naturalWidth > 0 && img.naturalHeight > 0;
      if (entry.loaded) {
        this.onFrameReady?.();
      }
    });
    this.filmstrips.set(url, entry);
    // Isolate CORS image requests from non-CORS CSS backgroundImage cache entries in Chromium.
    const corsUrl = url.includes("?") ? `${url}&cors=1` : `${url}?cors=1`;
    img.src = corsUrl;
    return entry;
  }

  private renderFilmstripFallbackFrame(
    clip: Clip,
    sourceTimeMs: number,
    filmstripUrl: string,
    cols: number,
    rows: number,
    tileW: number,
    tileH: number
  ): { source: HTMLCanvasElement; width: number; height: number } | null {
    if (typeof document === "undefined") return null;
    const entry = this.getFilmstripEntry(filmstripUrl);
    if (!entry.loaded || entry.img.naturalWidth <= 0 || entry.img.naturalHeight <= 0) {
      return null;
    }
    const safeCols = Math.max(1, cols);
    const safeRows = Math.max(1, rows);
    const totalFrames = safeCols * safeRows;
    const srcDur = Math.max(1, clip.source_dur_ms || clip.duration_ms || 1000);
    const frac = Math.max(0, Math.min(0.9999, sourceTimeMs / srcDur));
    const idx = Math.floor(frac * totalFrames);
    const col = idx % safeCols;
    const row = Math.floor(idx / safeCols);
    const cellW = entry.img.naturalWidth / safeCols;
    const cellH = entry.img.naturalHeight / safeRows;
    const outW = Math.max(2, Math.round(tileW || cellW));
    const outH = Math.max(2, Math.round(tileH || cellH));

    if (!this.filmstripScratch) {
      this.filmstripScratch = document.createElement("canvas");
    }
    if (this.filmstripScratch.width !== outW || this.filmstripScratch.height !== outH) {
      this.filmstripScratch.width = outW;
      this.filmstripScratch.height = outH;
    }
    const ctx = this.filmstripScratch.getContext?.("2d");
    if (!ctx) return null;
    try {
      ctx.clearRect(0, 0, outW, outH);
      ctx.drawImage(entry.img, col * cellW, row * cellH, cellW, cellH, 0, 0, outW, outH);
      return { source: this.filmstripScratch, width: outW, height: outH };
    } catch {
      return null;
    }
  }

  /** Pre-warms decoders for upcoming video/image clips within [timeMs - 500, timeMs + 3500]. */
  prewarmAround(
    doc: ProjectDocument | null,
    timeMs: number,
    resolveUrl: (clip: Clip) => string,
    windowBeforeMs = 500,
    windowAfterMs = 3500
  ): void {
    if (!doc) return;
    const lo = Math.max(0, timeMs - windowBeforeMs);
    const hi = timeMs + windowAfterMs;
    for (const tr of doc.tracks) {
      if (tr.kind !== "video" || tr.hidden) continue;
      for (const cl of tr.clips) {
        const end = cl.start_ms + cl.duration_ms;
        if (end < lo || cl.start_ms > hi) continue;
        // Skip clips already active right under the playhead; render loop handles them.
        if (timeMs >= cl.start_ms && timeMs < end) continue;
        const url = resolveUrl(cl);
        if (!url) continue;
        if (cl.kind === "image") {
          this.acquireImage(cl.id, url);
        } else if (cl.kind === "video") {
          const vid = this.acquireVideo(cl.id, url);
          const initSourceMs = mapTimelineOffsetToSourceMs(cl, 0);
          this.seekVideo(cl.id, vid, initSourceMs / 1000, false);
        }
      }
    }
  }

  pauseInactive(activeVideoIds: Set<string>, activeAudioIds: Set<string>): void {
    for (const [cid, vid] of this.videos.entries()) {
      if (!activeVideoIds.has(cid) && !vid.paused) {
        vid.pause();
      }
    }
    for (const [cid, aud] of this.audios.entries()) {
      if (!activeAudioIds.has(cid) && !aud.paused) {
        aud.pause();
      }
    }
  }

  pruneToDocument(doc: ProjectDocument | null): void {
    if (!doc) return;
    const activeVideos = new Set<string>();
    const activeAudios = new Set<string>();
    const activeImages = new Set<string>();
    for (const tr of doc.tracks) {
      for (const cl of tr.clips) {
        if (cl.kind === "video") activeVideos.add(cl.id);
        else if (cl.kind === "audio") activeAudios.add(cl.id);
        else if (cl.kind === "image") activeImages.add(cl.id);
      }
    }
    for (const cid of [...this.videos.keys()]) {
      if (!activeVideos.has(cid)) this.disposeVideo(cid);
    }
    for (const cid of [...this.audios.keys()]) {
      if (!activeAudios.has(cid)) this.disposeAudio(cid);
    }
    for (const cid of [...this.images.keys()]) {
      if (!activeImages.has(cid)) this.disposeImage(cid);
    }
  }

  disposeVideo(clipId: string): void {
    this.videoCleanup.get(clipId)?.();
    this.videoCleanup.delete(clipId);
    const vid = this.videos.get(clipId);
    if (vid) {
      try {
        vid.pause();
        vid.removeAttribute("src");
        vid.load();
      } catch {
        // ignore jsdom/non-DOM teardown errors
      }
      this.videos.delete(clipId);
    }
    this.videoUrls.delete(clipId);
    this.decodedVideoClips.delete(clipId);
    this.pendingSeekSec.delete(clipId);
    const held = this.lastFrames.get(clipId);
    if (held) {
      held.canvas.width = 0;
      held.canvas.height = 0;
      this.lastFrames.delete(clipId);
    }
    editorAudioEngine.detachElement(clipId);
  }

  disposeAudio(clipId: string): void {
    const aud = this.audios.get(clipId);
    if (aud) {
      try {
        aud.pause();
        aud.removeAttribute("src");
        aud.load();
      } catch {
        // ignore jsdom teardown errors
      }
      this.audios.delete(clipId);
    }
    this.audioUrls.delete(clipId);
    editorAudioEngine.detachElement(clipId);
  }

  disposeImage(clipId: string): void {
    this.imageCleanup.get(clipId)?.();
    this.imageCleanup.delete(clipId);
    const img = this.images.get(clipId);
    if (img) {
      try {
        img.removeAttribute("src");
      } catch {
        // ignore
      }
      this.images.delete(clipId);
    }
    this.imageUrls.delete(clipId);
  }

  disposeAll(): void {
    for (const cid of [...this.videos.keys()]) {
      this.disposeVideo(cid);
    }
    for (const cid of [...this.audios.keys()]) {
      this.disposeAudio(cid);
    }
    for (const cid of [...this.images.keys()]) {
      this.disposeImage(cid);
    }
    for (const entry of this.filmstrips.values()) {
      try {
        entry.img.removeAttribute("src");
      } catch {
        // ignore
      }
    }
    this.filmstrips.clear();
    if (this.filmstripScratch) {
      this.filmstripScratch.width = 0;
      this.filmstripScratch.height = 0;
      this.filmstripScratch = null;
    }
    this.activePinnedVideoIds.clear();
  }
}
