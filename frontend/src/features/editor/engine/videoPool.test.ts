// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { EditorVideoPool } from "./videoPool";
import { editorAudioEngine } from "./webAudioEngine";

describe("EditorVideoPool", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("releases idle images and audio while keeping the active clips", () => {
    vi.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
    const pool = new EditorVideoPool();
    for (let i = 0; i < 15; i++) {
      pool.acquireAudio("a" + i, "audio" + i);
      pool.acquireImage("i" + i, "image" + i);
    }
    pool.prewarmAround({ tracks: [] }, 0, () => "");
    const img = pool.getImage("i0");
    pool.pauseInactive(new Set(), new Set(["a0"]));
    expect(pool.getAudio("a0")).toBeDefined();
    expect(pool.getAudio("a1")).toBeUndefined();
    expect(pool.getImage("i0")).toBe(img);
    expect(pool.getImage("i1")).toBeUndefined();
    pool.disposeAll();
  });

  it("coalesces rapid seeks while vid.seeking is true and flushes latest target on seeked", () => {
    const onFrameReady = vi.fn();
    const pool = new EditorVideoPool({ onFrameReady });
    const vid = pool.acquireVideo("c1", "http://localhost/video1.mp4");

    let seeking = true;
    let readyState = 1;
    let curTime = 0;
    Object.defineProperty(vid, "seeking", { get: () => seeking, configurable: true });
    Object.defineProperty(vid, "readyState", { get: () => readyState, configurable: true });
    Object.defineProperty(vid, "currentTime", {
      get: () => curTime,
      set: (v: number) => {
        curTime = v;
      },
      configurable: true,
    });

    // While seeking is true, rapid scrubs must queue without hammering vid.currentTime.
    pool.seekVideo("c1", vid, 1.2, false);
    pool.seekVideo("c1", vid, 2.8, false);
    pool.seekVideo("c1", vid, 4.4, false);
    expect(curTime).toBe(0);

    // Once seek finishes, only the latest queued seek (4.4s) is executed.
    seeking = false;
    vid.dispatchEvent(new Event("seeked"));
    expect(curTime).toBe(4.4);
    expect(onFrameReady).not.toHaveBeenCalled();

    // Next seeked after settling triggers onFrameReady.
    readyState = 4;
    vid.dispatchEvent(new Event("seeked"));
    expect(onFrameReady).toHaveBeenCalledTimes(1);

    // Fast-scrub mode uses fastSeek when delta exceeds threshold.
    const fastSeek = vi.fn((t: number) => {
      curTime = t;
    });
    (vid as HTMLVideoElement & { fastSeek?: (t: number) => void }).fastSeek = fastSeek;
    pool.seekVideo("c1", vid, 7.2, true);
    expect(fastSeek).toHaveBeenCalledWith(7.2);

    pool.disposeAll();
  });

  it("enforces bounded LRU decoder cap while protecting active pinned clips and cleaning audio engine", () => {
    const detachSpy = vi.spyOn(editorAudioEngine, "detachElement");
    const pool = new EditorVideoPool({ maxVideoDecoders: 2 });

    pool.acquireVideo("c1", "http://localhost/1.mp4");
    pool.markActiveVideoIds(new Set(["c1"]));
    pool.acquireVideo("c2", "http://localhost/2.mp4");
    pool.acquireVideo("c3", "http://localhost/3.mp4");

    // c1 was pinned active, so c2 (oldest unpinned) must have been evicted to stay within cap=2.
    expect(pool.getActiveVideoCount()).toBe(2);
    expect(pool.getVideo("c1")).toBeTruthy();
    expect(pool.getVideo("c2")).toBeUndefined();
    expect(pool.getVideo("c3")).toBeTruthy();
    expect(detachSpy).toHaveBeenCalledWith("c2");

    pool.disposeAll();
    expect(pool.getActiveVideoCount()).toBe(0);
    expect(detachSpy).toHaveBeenCalledWith("c1");
    expect(detachSpy).toHaveBeenCalledWith("c3");
  });

  it("flushes queued seek on loadedmetadata after route remount and isolates CORS filmstrip URL", () => {
    const onFrameReady = vi.fn();
    const pool = new EditorVideoPool({ onFrameReady });
    const vid = pool.acquireVideo("remount-1", "http://localhost/clip.mp4");

    const seeking = false;
    let readyState = 0;
    let curTime = 0;
    Object.defineProperty(vid, "seeking", { get: () => seeking, configurable: true });
    Object.defineProperty(vid, "readyState", { get: () => readyState, configurable: true });
    Object.defineProperty(vid, "currentTime", {
      get: () => curTime,
      set: (v: number) => {
        curTime = v;
      },
      configurable: true,
    });

    // Seek queued before metadata arrives does not move currentTime yet.
    pool.seekVideo("remount-1", vid, 3.0, false);
    expect(curTime).toBe(0);

    // When loadedmetadata arrives with readyState >= 1, queued seek fires immediately.
    readyState = 1;
    vid.dispatchEvent(new Event("loadedmetadata"));
    expect(curTime).toBe(3.0);

    // Filmstrip fallback URL appends &cors=1 so Chromium won't reuse non-CORS CSS cache.
    const createdImages: HTMLImageElement[] = [];
    const OrigImage = globalThis.Image;
    vi.stubGlobal(
      "Image",
      class extends OrigImage {
        constructor() {
          super();
          createdImages.push(this);
        }
      }
    );
    pool.resolveVideoDrawSource(
      {
        id: "remount-1",
        track_id: "v1",
        kind: "video",
        name: "clip.mp4",
        start_ms: 0,
        duration_ms: 5000,
      },
      vid,
      1000,
      "http://127.0.0.1:18422/api/editor/cache?project_id=p1&kind=filmstrips&file=f.jpg&ticket=abc",
      4,
      1,
      160,
      90
    );
    expect(createdImages.length).toBe(1);
    expect(createdImages[0].crossOrigin).toBe("anonymous");
    expect(createdImages[0].src).toContain("&cors=1");

    vi.unstubAllGlobals();
    pool.disposeAll();
  });

  it("schedules and cancels requestVideoFrameCallback and enforces 24-bucket LRU ImageBitmap close lifecycle", async () => {
    const onFrameReady = vi.fn();
    const pool = new EditorVideoPool({ onFrameReady });

    let nextHandle = 100;
    const rVFCCallbacks = new Map<number, () => void>();
    const cancelSpy = vi.fn((handle: number) => {
      rVFCCallbacks.delete(handle);
    });

    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag: string) => {
      const el = origCreateElement(tag);
      if (tag === "video") {
        Object.defineProperty(el, "requestVideoFrameCallback", {
          configurable: true,
          value: (cb: () => void) => {
            const h = ++nextHandle;
            rVFCCallbacks.set(h, cb);
            return h;
          },
        });
        Object.defineProperty(el, "cancelVideoFrameCallback", {
          configurable: true,
          value: cancelSpy,
        });
      }
      if (tag === "canvas") {
        Object.defineProperty(el, "getContext", {
          configurable: true,
          value: () => ({ drawImage: vi.fn() }),
        });
      }
      return el;
    });

    const closedBitmaps: ReturnType<typeof vi.fn>[] = [];
    vi.stubGlobal(
      "createImageBitmap",
      vi.fn(async (src: HTMLCanvasElement) => {
        const close = vi.fn();
        closedBitmaps.push(close);
        return {
          width: src.width || 320,
          height: src.height || 180,
          close,
        } as unknown as ImageBitmap;
      })
    );

    const vid = pool.acquireVideo("bmp-1", "http://localhost/bmp.mp4");
    let seeking = false;
    let paused = false;
    Object.defineProperty(vid, "videoWidth", { get: () => 320, configurable: true });
    Object.defineProperty(vid, "videoHeight", { get: () => 180, configurable: true });
    Object.defineProperty(vid, "readyState", { get: () => 4, configurable: true });
    Object.defineProperty(vid, "seeking", { get: () => seeking, configurable: true });
    Object.defineProperty(vid, "paused", { get: () => paused, configurable: true });

    // rVFC callback fires onFrameReady and reschedules while playing
    expect(rVFCCallbacks.size).toBe(1);
    const firstHandle = [...rVFCCallbacks.keys()][0];
    rVFCCallbacks.get(firstHandle)?.();
    rVFCCallbacks.delete(firstHandle);
    expect(onFrameReady).toHaveBeenCalledTimes(1);
    expect(rVFCCallbacks.size).toBe(1);

    // Populate 26 distinct 250ms buckets -> LRU caps at 24 and closes evicted bitmaps
    const clip = {
      id: "bmp-1",
      track_id: "v1",
      kind: "video" as const,
      name: "bmp.mp4",
      start_ms: 0,
      duration_ms: 10000,
    };
    for (let i = 0; i < 26; i++) {
      pool.resolveVideoDrawSource(clip, vid, i * 250);
    }
    // Wait for async createImageBitmap upgrades on the remaining 24 entries
    await new Promise((r) => setTimeout(r, 0));
    expect(closedBitmaps.length).toBe(26);
    // First 2 canvases were evicted synchronously before ImageBitmap resolved, so their upgraded bitmaps closed immediately
    expect(closedBitmaps[0]).toHaveBeenCalledTimes(1);
    expect(closedBitmaps[1]).toHaveBeenCalledTimes(1);

    // While seeking, cached bucket is returned directly instead of null or filmstrip
    seeking = true;
    paused = true;
    const seekHit = pool.resolveVideoDrawSource(clip, vid, 25 * 250 + 50);
    expect(seekHit).not.toBeNull();
    expect(seekHit?.width).toBe(320);

    // One UHD frame fits in the per-clip byte budget. Two must evict the first.
    seeking = false;
    Object.defineProperty(vid, "videoWidth", { get: () => 3840, configurable: true });
    Object.defineProperty(vid, "videoHeight", { get: () => 2160, configurable: true });
    pool.captureFrameBucket("bmp-1", vid, 7000);
    pool.captureFrameBucket("bmp-1", vid, 7250);
    await new Promise((r) => setTimeout(r, 0));
    expect(closedBitmaps[26]).toHaveBeenCalledTimes(1);
    expect(closedBitmaps[27]).not.toHaveBeenCalled();

    // disposeVideo cancels active rVFC handle and closes all remaining cached bitmaps
    const activeHandle = [...rVFCCallbacks.keys()][0];
    pool.disposeVideo("bmp-1");
    expect(cancelSpy).toHaveBeenCalledWith(activeHandle);
    for (const closeFn of closedBitmaps) {
      expect(closeFn).toHaveBeenCalledTimes(1);
    }

    vi.unstubAllGlobals();
    pool.disposeAll();
  });
});

it("prewarms the outgoing trimmed clip at its last source frame", () => {
  vi.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
  const pool = new EditorVideoPool();
  const seek = vi.spyOn(pool, "seekVideo");
  pool.prewarmAround(
    {
      tracks: [
        {
          id: "t",
          kind: "video",
          name: "v",
          clips: [
            {
              id: "v",
              track_id: "t",
              name: "v",
              kind: "video",
              start_ms: 0,
              duration_ms: 1000,
              source_start_ms: 3000,
              speed: 2,
            },
          ],
        },
      ],
    },
    1100,
    () => "video"
  );
  expect(seek).toHaveBeenCalledWith("v", expect.anything(), 4.998, false);
  pool.disposeAll();
  vi.restoreAllMocks();
});
