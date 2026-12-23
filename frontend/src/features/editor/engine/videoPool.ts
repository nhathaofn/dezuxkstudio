import { indexClips } from "../core/clipIndex";
import type { Clip, ProjectDocument } from "../../../contracts/generated";
import { mapTimelineOffsetToSourceMs } from "../core/looks";
import { editorAudioEngine } from "./webAudioEngine";

const FRAME_BUCKET_MS = 250;
const MAX_FRAME_BUCKETS_PER_CLIP = 24;
// Budget for RGBA seek previews only. Live video retains source resolution.
const FRAME_CACHE_BYTES_PER_CLIP = 32 * 1024 * 1024;
const MAX_NEAREST_BUCKET_DISTANCE = 4;
const MAX_FILMSTRIPS = 24;
const MAX_IDLE_IMAGES = 8;
const MAX_IDLE_AUDIO = 4;

type CachedFrameEntry = ImageBitmap | HTMLCanvasElement;

type VideoWithRVFC = Omit<
  HTMLVideoElement,
  "requestVideoFrameCallback" | "cancelVideoFrameCallback"
> & {
  requestVideoFrameCallback?: (cb: () => void) => number;
  cancelVideoFrameCallback?: (handle: number) => void;
};

export interface EditorVideoPoolOptions {
  maxVideoDecoders?: number;
  onFrameReady?: () => void;
}

interface FilmstripCacheEntry {
  img: HTMLImageElement;
  loaded: boolean;
  onLoad: () => void;
}

interface ClipLastFrameEntry {
  canvas: HTMLCanvasElement;
  width: number;
  height: number;
  timeSec: number;
}

function closeCachedFrame(entry: CachedFrameEntry): void {
  if (typeof (entry as ImageBitmap).close === "function") {
    try {
      (entry as ImageBitmap).close();
    } catch {
      // ignore close errors
    }
    return;
  }
  if ("width" in entry) {
    (entry as HTMLCanvasElement).width = 0;
    (entry as HTMLCanvasElement).height = 0;
  }
}

/**
 * Manages HTMLVideoElement/HTMLAudioElement/HTMLImageElement pooling outside React render cycles
 * with LRU bounding, requestVideoFrameCallback scheduling, bounded frame bitmap caching,
 * lookahead pre-warming across upcoming cuts, coalesced non-blocking seeks,
 * and zero-flash last-frame / filmstrip fallbacks during scrubbing.
 */
export class EditorVideoPool {
  private readonly maxVideoDecoders: number;
  private onFrameReady?: () => void;

  private videos = new Map<string, HTMLVideoElement>();
  private videoUrls = new Map<string, string>();
  private videoCleanup = new Map<string, () => void>();
  private rvfcHandles = new Map<string, number>();
  private decodedVideoClips = new Set<string>();
  private pendingSeekSec = new Map<string, number>();
  private lastFrames = new Map<string, ClipLastFrameEntry>();
  private frameBitmapCache = new Map<string, Map<number, CachedFrameEntry>>();

  private audios = new Map<string, HTMLAudioElement>();
  private audioUrls = new Map<string, string>();

  private frameImages = new Set<string>();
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
    const img = this.images.get(clipId);
    if (img) this.frameImages.add(clipId);
    return img;
  }

  getAudio(clipId: string): HTMLAudioElement | undefined {
    return this.audios.get(clipId);
  }

  getActiveVideoCount(): number {
    return this.videos.size;
  }

  private scheduleRVFC(clipId: string, vid: HTMLVideoElement): void {
    const rVFC = (vid as VideoWithRVFC).requestVideoFrameCallback;
    if (typeof rVFC !== "function" || this.rvfcHandles.has(clipId)) return;
    try {
      const handle = rVFC.call(vid, () => {
        this.rvfcHandles.delete(clipId);
        if (this.videos.get(clipId) !== vid) return;
        if (vid.videoWidth > 0 && vid.readyState >= 2) {
          this.decodedVideoClips.add(clipId);
        }
        this.onFrameReady?.();
        if (!vid.paused || vid.seeking) {
          this.scheduleRVFC(clipId, vid);
        }
      });
      this.rvfcHandles.set(clipId, handle);
    } catch {
      // ignore rVFC scheduling failures in headless/unready video elements
    }
  }

  private cancelRVFC(clipId: string, vid?: HTMLVideoElement): void {
    const handle = this.rvfcHandles.get(clipId);
    if (handle === undefined) return;
    this.rvfcHandles.delete(clipId);
    const target = vid ?? this.videos.get(clipId);
    const cancel = (target as VideoWithRVFC | undefined)?.cancelVideoFrameCallback;
    if (target && typeof cancel === "function") {
      try {
        cancel.call(target, handle);
      } catch {
        // ignore cancel errors
      }
    }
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
    const onLoadedData = () => {
      this.scheduleRVFC(clipId, vid);
      flushQueuedSeekOrNotify();
    };
    const onCanPlay = () => flushQueuedSeekOrNotify();
    const onSeeked = () => flushQueuedSeekOrNotify();
    const onPlay = () => this.scheduleRVFC(clipId, vid);
    const onSeeking = () => this.scheduleRVFC(clipId, vid);

    vid.addEventListener("loadedmetadata", onLoadedMetadata);
    vid.addEventListener("loadeddata", onLoadedData);
    vid.addEventListener("canplay", onCanPlay);
    vid.addEventListener("seeked", onSeeked);
    vid.addEventListener("play", onPlay);
    vid.addEventListener("seeking", onSeeking);

    this.videoCleanup.set(clipId, () => {
      vid.removeEventListener("loadedmetadata", onLoadedMetadata);
      vid.removeEventListener("loadeddata", onLoadedData);
      vid.removeEventListener("canplay", onCanPlay);
      vid.removeEventListener("seeked", onSeeked);
      vid.removeEventListener("play", onPlay);
      vid.removeEventListener("seeking", onSeeking);
    });

    this.videos.set(clipId, vid);
    this.videoUrls.set(clipId, url);
    vid.src = url;
    this.scheduleRVFC(clipId, vid);
    this.evictVideosIfNeeded(clipId);
    return vid;
  }

  acquireAudio(clipId: string, url: string): HTMLAudioElement {
    const existing = this.audios.get(clipId);
    if (existing && this.audioUrls.get(clipId) === url) {
      this.audios.delete(clipId);
      this.audios.set(clipId, existing);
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
    this.frameImages.add(clipId);
    const existing = this.images.get(clipId);
    if (existing && this.imageUrls.get(clipId) === url) {
      this.images.delete(clipId);
      this.images.set(clipId, existing);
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
    this.scheduleRVFC(clipId, vid);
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

  /** Lazily captures a decoded video frame into a 250ms-bucketed per-clip LRU bitmap cache (max 24 entries). */
  captureFrameBucket(clipId: string, vid: HTMLVideoElement, sourceTimeMs: number): void {
    if (vid.seeking || vid.videoWidth <= 0 || vid.videoHeight <= 0 || vid.readyState < 2) return;
    if (typeof document === "undefined") return;

    const bytes = vid.videoWidth * vid.videoHeight * 4;
    if (bytes > FRAME_CACHE_BYTES_PER_CLIP) return;
    const bucket = Math.floor(
      Math.max(0, Number.isFinite(sourceTimeMs) ? sourceTimeMs : 0) / FRAME_BUCKET_MS
    );
    let clipCache = this.frameBitmapCache.get(clipId);
    if (!clipCache) {
      clipCache = new Map<number, CachedFrameEntry>();
      this.frameBitmapCache.set(clipId, clipCache);
    }
    const existing = clipCache.get(bucket);
    if (existing) {
      clipCache.delete(bucket);
      clipCache.set(bucket, existing);
      return;
    }

    const canvas = document.createElement("canvas");
    canvas.width = vid.videoWidth;
    canvas.height = vid.videoHeight;
    const ctx = canvas.getContext?.("2d");
    if (!ctx) return;
    try {
      ctx.drawImage(vid, 0, 0, vid.videoWidth, vid.videoHeight);
    } catch {
      return;
    }

    let used = 0;
    for (const frame of clipCache.values()) used += frame.width * frame.height * 4;
    while (
      clipCache.size >= MAX_FRAME_BUCKETS_PER_CLIP ||
      used + bytes > FRAME_CACHE_BYTES_PER_CLIP
    ) {
      const oldestKey = clipCache.keys().next().value;
      if (oldestKey === undefined) break;
      const evicted = clipCache.get(oldestKey);
      clipCache.delete(oldestKey);
      if (evicted) {
        used -= evicted.width * evicted.height * 4;
        closeCachedFrame(evicted);
      }
    }
    clipCache.set(bucket, canvas);

    if (typeof createImageBitmap === "function") {
      void createImageBitmap(canvas)
        .then((bmp) => {
          const activeCache = this.frameBitmapCache.get(clipId);
          if (
            this.videos.get(clipId) !== vid ||
            !activeCache ||
            activeCache.get(bucket) !== canvas
          ) {
            closeCachedFrame(bmp);
            return;
          }
          activeCache.set(bucket, bmp);
          canvas.width = 0;
          canvas.height = 0;
        })
        .catch(() => {
          // keep synchronous canvas fallback on ImageBitmap creation failure
        });
    }
  }

  private lookupCachedFrameBucket(
    clipId: string,
    sourceTimeMs: number
  ): { source: Exclude<CanvasImageSource, SVGImageElement>; width: number; height: number } | null {
    const clipCache = this.frameBitmapCache.get(clipId);
    if (!clipCache || clipCache.size === 0) return null;

    const targetBucket = Math.floor(
      Math.max(0, Number.isFinite(sourceTimeMs) ? sourceTimeMs : 0) / FRAME_BUCKET_MS
    );
    let matchedKey: number | null = null;
    if (clipCache.has(targetBucket)) {
      matchedKey = targetBucket;
    } else {
      let bestDist = MAX_NEAREST_BUCKET_DISTANCE + 1;
      for (const b of clipCache.keys()) {
        const dist = Math.abs(b - targetBucket);
        if (dist < bestDist) {
          bestDist = dist;
          matchedKey = b;
        }
      }
    }
    if (matchedKey === null) return null;

    const entry = clipCache.get(matchedKey);
    if (!entry || entry.width <= 0 || entry.height <= 0) return null;
    clipCache.delete(matchedKey);
    clipCache.set(matchedKey, entry);
    return { source: entry, width: entry.width, height: entry.height };
  }

  /**
   * Resolves the best zero-flash source for a video clip:
   * live video if ready >= 2 & not seeking, cached frame bitmap bucket, held last decoded frame, or filmstrip sprite.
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
    if (vid && !vid.seeking && vid.videoWidth > 0 && vid.readyState >= 2) {
      this.decodedVideoClips.add(clip.id);
      this.captureLastFrame(clip.id, vid);
      this.captureFrameBucket(clip.id, vid, sourceTimeMs);
      return { source: vid, width: vid.videoWidth, height: vid.videoHeight };
    }
    const cachedBucket = this.lookupCachedFrameBucket(clip.id, sourceTimeMs);
    if (cachedBucket) {
      return cachedBucket;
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
    if (vid && vid.videoWidth > 0 && vid.readyState >= 2) {
      return { source: vid, width: vid.videoWidth, height: vid.videoHeight };
    }
    return null;
  }

  private evictFilmstrip(url: string): void {
    const entry = this.filmstrips.get(url);
    if (!entry) return;
    try {
      entry.img.removeEventListener("load", entry.onLoad);
      entry.img.removeAttribute("src");
    } catch {
      // ignore
    }
    this.filmstrips.delete(url);
  }

  private getFilmstripEntry(url: string): FilmstripCacheEntry {
    const existing = this.filmstrips.get(url);
    if (existing) {
      this.filmstrips.delete(url);
      this.filmstrips.set(url, existing);
      return existing;
    }
    while (this.filmstrips.size >= MAX_FILMSTRIPS) {
      const oldestUrl = this.filmstrips.keys().next().value;
      if (!oldestUrl) break;
      this.evictFilmstrip(oldestUrl);
    }
    const img = new Image();
    img.crossOrigin = "anonymous";
    const entry: FilmstripCacheEntry = {
      img,
      loaded: false,
      onLoad: () => {
        entry.loaded = img.naturalWidth > 0 && img.naturalHeight > 0;
        if (entry.loaded) {
          this.onFrameReady?.();
        }
      },
    };
    img.addEventListener("load", entry.onLoad);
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
    doc: Pick<ProjectDocument, "tracks"> | null,
    timeMs: number,
    resolveUrl: (clip: Clip) => string,
    windowBeforeMs = 500,
    windowAfterMs = 3500
  ): void {
    if (!doc) return;
    this.frameImages.clear();
    const lo = Math.max(0, timeMs - windowBeforeMs);
    const hi = timeMs + windowAfterMs;
    for (const tr of doc.tracks) {
      if (tr.kind !== "video" || tr.hidden) continue;
      for (const cl of indexClips(tr.clips).overlapping(lo, hi)) {
        const end = cl.start_ms + cl.duration_ms;
        // Skip clips already active right under the playhead; render loop handles them.
        if (timeMs >= cl.start_ms && timeMs < end) continue;
        const url = resolveUrl(cl);
        if (!url) continue;
        if (cl.kind === "image") {
          this.acquireImage(cl.id, url);
        } else if (cl.kind === "video") {
          const vid = this.acquireVideo(cl.id, url);
          const initSourceMs = mapTimelineOffsetToSourceMs(
            cl,
            timeMs >= end ? Math.max(0, cl.duration_ms - 1) : 0
          );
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
    // Keep currently visible, transitioning and prewarmed images. Bound only idle elements.
    for (const cid of this.images.keys()) {
      if (this.images.size <= this.frameImages.size + MAX_IDLE_IMAGES) break;
      if (!this.frameImages.has(cid)) this.disposeImage(cid);
    }
    for (const [cid, aud] of this.audios) {
      if (activeAudioIds.has(cid)) continue;
      if (this.audios.size > activeAudioIds.size + MAX_IDLE_AUDIO) this.disposeAudio(cid);
      else if (!aud.paused) aud.pause();
    }
  }

  pruneToDocument(doc: ProjectDocument | null): void {
    if (!doc) return;
    const activeVideos = new Set<string>();
    const activeAudios = new Set<string>();
    const activeImages = new Set<string>();
    for (const tr of doc.tracks) {
      for (const cl of tr.clips) {
        if (cl.kind === "video") {
          activeVideos.add(cl.id);
          if (!cl.muted && !cl.link_id && !cl.freeze) activeAudios.add(cl.id);
        } else if (cl.kind === "audio") activeAudios.add(cl.id);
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

  private clearClipFrameBitmapCache(clipId: string): void {
    const clipCache = this.frameBitmapCache.get(clipId);
    if (!clipCache) return;
    for (const entry of clipCache.values()) {
      closeCachedFrame(entry);
    }
    clipCache.clear();
    this.frameBitmapCache.delete(clipId);
  }

  disposeVideo(clipId: string): void {
    const vid = this.videos.get(clipId);
    this.cancelRVFC(clipId, vid);
    this.videoCleanup.get(clipId)?.();
    this.videoCleanup.delete(clipId);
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
    this.clearClipFrameBitmapCache(clipId);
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
    for (const cid of [...this.frameBitmapCache.keys()]) {
      this.clearClipFrameBitmapCache(cid);
    }
    for (const cid of [...this.audios.keys()]) {
      this.disposeAudio(cid);
    }
    for (const cid of [...this.images.keys()]) {
      this.disposeImage(cid);
    }
    for (const url of [...this.filmstrips.keys()]) {
      this.evictFilmstrip(url);
    }
    if (this.filmstripScratch) {
      this.filmstripScratch.width = 0;
      this.filmstripScratch.height = 0;
      this.filmstripScratch = null;
    }
    this.activePinnedVideoIds.clear();
    this.frameImages.clear();
  }
}
