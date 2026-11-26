import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Pause,
  Play,
  Repeat,
  SkipBack,
  SkipForward,
  Volume2,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import type { Clip } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { resolveMediaHttpUrl } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import {
  computeClipFadeAlpha,
  evaluateClipTransform,
  evaluateSpeedMultiplier,
  resolveActiveCaptionAtTime,
  resolveEffectiveGrade,
} from "../core/looks";
import {
  activeClipsAtTime,
  computeDocumentDurationMs,
  formatTimecode,
  stepFrames,
} from "../core/timelineMath";
import type { PreviewLayer, PreviewRenderer } from "../engine/previewRenderer";
import { createPreviewRenderer } from "../engine/webglCompositor";
import { editorAudioEngine } from "../engine/webAudioEngine";
import { useEditorStore } from "../useEditorStore";

export const PreviewViewer: React.FC = () => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const playheadMs = useEditorStore((s) => s.playheadMs);
  const skimMs = useEditorStore((s) => s.skimMs);
  const playing = useEditorStore((s) => s.playing);
  const shuttleRate = useEditorStore((s) => s.shuttleRate);
  const loopInOut = useEditorStore((s) => s.loopInOut);
  const toggles = useEditorStore((s) => s.toggles);
  const lutCache = useEditorStore((s) => s.lutCache);
  const ensureLUTLoaded = useEditorStore((s) => s.ensureLUTLoaded);
  const reframeGuide = useEditorStore((s) => s.reframeGuide);
  const setReframeGuide = useEditorStore((s) => s.setReframeGuide);
  const signedAssetUrls = useEditorStore((s) => s.signedAssetUrls);
  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const setPlaying = useEditorStore((s) => s.setPlaying);
  const setLoopInOut = useEditorStore((s) => s.setLoopInOut);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const rendererRef = useRef<PreviewRenderer | null>(null);
  const videoElementsRef = useRef<Map<string, HTMLVideoElement>>(new Map());
  const audioElementsRef = useRef<Map<string, HTMLAudioElement>>(new Map());
  const imageElementsRef = useRef<Map<string, HTMLImageElement>>(new Map());
  const videoCleanupRef = useRef<Map<string, () => void>>(new Map());
  const imageCleanupRef = useRef<Map<string, () => void>>(new Map());
  const reframeDragCleanupRef = useRef<(() => void) | null>(null);

  const [canvasKey, setCanvasKey] = useState(0);
  const [forceCanvas2D, setForceCanvas2D] = useState(false);
  const [mediaLoadTick, setMediaLoadTick] = useState(0);
  const [renderMode, setRenderMode] = useState<"webgl2" | "canvas2d">("canvas2d");
  const [masterVuPct, setMasterVuPct] = useState(0);

  const doc = snapshot?.document ?? null;
  const durationMs = useMemo(() => computeDocumentDurationMs(doc), [doc]);
  const effectiveTimeMs = !playing && toggles.skim && skimMs != null ? skimMs : playheadMs;

  const triggerPausedRepaint = useCallback(() => {
    const st = useEditorStore.getState();
    if (!st.playing || st.shuttleRate < 0) {
      setMediaLoadTick((n) => (n + 1) & 0x3fffffff);
    }
  }, []);

  const disposeVideoElement = useCallback((clipId: string, vid: HTMLVideoElement) => {
    videoCleanupRef.current.get(clipId)?.();
    videoCleanupRef.current.delete(clipId);
    try {
      vid.pause();
      vid.removeAttribute("src");
      vid.load();
    } catch {
      // ignore non-DOM test cleanup
    }
    editorAudioEngine.detachElement(clipId);
  }, []);

  const disposeAudioElement = useCallback((clipId: string, aud: HTMLAudioElement) => {
    try {
      aud.pause();
      aud.removeAttribute("src");
      aud.load();
    } catch {
      // ignore non-DOM test cleanup
    }
    editorAudioEngine.detachElement(clipId);
  }, []);

  const disposeImageElement = useCallback((clipId: string, img: HTMLImageElement) => {
    imageCleanupRef.current.get(clipId)?.();
    imageCleanupRef.current.delete(clipId);
    try {
      img.removeAttribute("src");
    } catch {
      // ignore
    }
  }, []);

  const resolveClipUrl = useCallback(
    (clip: Clip): string => {
      if (!snapshot) return "";
      const cacheUrls = snapshot.cache_urls?.[clip.media_id ?? ""];
      if (cacheUrls?.proxy_url) {
        return resolveMediaHttpUrl(cacheUrls.proxy_url, endpoint);
      }
      if (clip.asset_id && signedAssetUrls[clip.asset_id]) {
        return signedAssetUrls[clip.asset_id];
      }
      return "";
    },
    [snapshot, endpoint, signedAssetUrls]
  );

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const renderer = createPreviewRenderer(canvas, {
      preferred: forceCanvas2D ? "canvas2d" : "auto",
      onContextLost: () => {
        setForceCanvas2D(true);
        setCanvasKey((k) => k + 1);
      },
    });
    rendererRef.current = renderer;
    setRenderMode(renderer.mode);
    const curDoc = useEditorStore.getState().snapshot?.document;
    if (curDoc) {
      renderer.resize(curDoc.width, curDoc.height);
    }
    return () => {
      renderer.dispose();
      rendererRef.current = null;
    };
  }, [canvasKey, forceCanvas2D]);

  useEffect(() => {
    const renderer = rendererRef.current;
    if (!renderer || !doc) return;
    renderer.resize(doc.width, doc.height);
  }, [doc, canvasKey]);

  useEffect(() => {
    return () => {
      reframeDragCleanupRef.current?.();
    };
  }, []);

  const handleReframeMouseDown = useCallback(
    (downEvt: React.MouseEvent<HTMLDivElement>, boxW: number, boxH: number) => {
      reframeDragCleanupRef.current?.();
      const stageEl = downEvt.currentTarget.parentElement;
      if (!stageEl) return;
      const rect = stageEl.getBoundingClientRect();
      const startX = downEvt.clientX;
      const startY = downEvt.clientY;
      const orig = useEditorStore.getState().reframeGuide;
      const origX = orig.x;
      const origY = orig.y;
      const onMove = (mv: MouseEvent) => {
        const freeW = Math.max(1, rect.width * (1 - boxW / 100));
        const freeH = Math.max(1, rect.height * (1 - boxH / 100));
        const nx = Math.max(0, Math.min(1, origX + (mv.clientX - startX) / freeW));
        const ny = Math.max(0, Math.min(1, origY + (mv.clientY - startY) / freeH));
        setReframeGuide({ x: nx, y: ny });
      };
      const cleanup = () => {
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
        if (reframeDragCleanupRef.current === cleanup) {
          reframeDragCleanupRef.current = null;
        }
      };
      const onUp = () => {
        cleanup();
      };
      reframeDragCleanupRef.current = cleanup;
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
    },
    [setReframeGuide]
  );

  // Prune cached media elements whose clips were removed/deleted from doc.
  useEffect(() => {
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
    for (const [cid, vid] of videoElementsRef.current.entries()) {
      if (!activeVideos.has(cid)) {
        disposeVideoElement(cid, vid);
        videoElementsRef.current.delete(cid);
      }
    }
    for (const [cid, aud] of audioElementsRef.current.entries()) {
      if (!activeAudios.has(cid)) {
        disposeAudioElement(cid, aud);
        audioElementsRef.current.delete(cid);
      }
    }
    for (const [cid, img] of imageElementsRef.current.entries()) {
      if (!activeImages.has(cid)) {
        disposeImageElement(cid, img);
        imageElementsRef.current.delete(cid);
      }
    }
  }, [doc, disposeVideoElement, disposeAudioElement, disposeImageElement]);

  // Dispose cached DOM media elements and Web Audio graph on project switch / unmount.
  useEffect(() => {
    const vids = videoElementsRef.current;
    const auds = audioElementsRef.current;
    const imgs = imageElementsRef.current;
    return () => {
      for (const [cid, v] of vids.entries()) {
        disposeVideoElement(cid, v);
      }
      for (const [cid, a] of auds.entries()) {
        disposeAudioElement(cid, a);
      }
      for (const [cid, im] of imgs.entries()) {
        disposeImageElement(cid, im);
      }
      vids.clear();
      auds.clear();
      imgs.clear();
      editorAudioEngine.resetProjectGraph();
    };
  }, [snapshot?.record.id, disposeVideoElement, disposeAudioElement, disposeImageElement]);

  // Playback rAF loop + VU meter updates.
  useEffect(() => {
    if (!playing || !doc) return;
    void editorAudioEngine.resume();
    let rafId = 0;
    let lastTs = performance.now();

    const tick = (now: number) => {
      const dtMs = (now - lastTs) * (shuttleRate || 1);
      lastTs = now;
      const state = useEditorStore.getState();
      const inPt = doc.in_point_ms ?? 0;
      const outPt = doc.out_point_ms ?? durationMs;
      let nextMs = state.playheadMs + dtMs;

      if (loopInOut && outPt > inPt && nextMs >= outPt) {
        nextMs = inPt;
      } else if (nextMs >= durationMs && dtMs > 0) {
        state.setPlayheadMs(durationMs);
        state.setPlaying(false);
        return;
      } else if (nextMs <= 0 && dtMs < 0) {
        state.setPlayheadMs(0);
        state.setPlaying(false);
        return;
      }

      state.setPlayheadMs(nextMs);
      const db = editorAudioEngine.getMasterLevelDB();
      setMasterVuPct(Math.max(0, Math.min(100, ((db + 60) / 60) * 100)));
      rafId = requestAnimationFrame(tick);
    };
    rafId = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(rafId);
      setMasterVuPct(0);
    };
  }, [playing, doc, durationMs, loopInOut, shuttleRate]);

  // Composite active layers + sync audio tracks cleanly whenever effectiveTimeMs / doc changes.
  useEffect(() => {
    const renderer = rendererRef.current;
    if (!renderer || !doc) return;

    const { visuals, audios } = activeClipsAtTime(doc, effectiveTimeMs);
    const activeVideoClipIds = new Set<string>();
    const activeAudioClipIds = new Set<string>();
    const layers: PreviewLayer[] = [];

    for (const item of visuals) {
      const { clip, sourceTimeMs, clipTimeMs, track } = item;
      const opacity = (clip.opacity ?? 1) * computeClipFadeAlpha(clip, clipTimeMs);
      const transform = evaluateClipTransform(clip, clipTimeMs);
      const grade = resolveEffectiveGrade(clip.grade);
      if (clip.grade?.lut_path && !lutCache[clip.grade.lut_path]) {
        ensureLUTLoaded(clip.grade.lut_path);
      }
      const lut3D = clip.grade?.lut_path ? (lutCache[clip.grade.lut_path] ?? null) : null;

      let transition: PreviewLayer["transition"];
      if (
        clip.transition_in &&
        clip.transition_in.duration_ms > 0 &&
        clipTimeMs < clip.transition_in.duration_ms
      ) {
        const idx = track.clips.findIndex((c) => c.id === clip.id);
        const prevClip = idx > 0 ? track.clips[idx - 1] : null;
        const prevEnd = prevClip ? prevClip.start_ms + prevClip.duration_ms : -Infinity;
        if (prevClip && clip.start_ms - prevEnd >= -50 && clip.start_ms - prevEnd <= 50) {
          const prevVid = videoElementsRef.current.get(prevClip.id);
          const prevImg = imageElementsRef.current.get(prevClip.id);
          const fromSrc =
            prevVid && prevVid.videoWidth > 0 && prevVid.readyState >= 2
              ? prevVid
              : prevImg && prevImg.complete && prevImg.naturalWidth > 0
                ? prevImg
                : null;
          transition = {
            kind: clip.transition_in.kind,
            progress: Math.max(0, Math.min(1, clipTimeMs / clip.transition_in.duration_ms)),
            fromSource: fromSrc,
            fromWidth:
              prevVid && fromSrc === prevVid
                ? prevVid.videoWidth
                : prevImg && fromSrc === prevImg
                  ? prevImg.naturalWidth
                  : undefined,
            fromHeight:
              prevVid && fromSrc === prevVid
                ? prevVid.videoHeight
                : prevImg && fromSrc === prevImg
                  ? prevImg.naturalHeight
                  : undefined,
          };
        }
      }

      if (clip.kind === "solid") {
        layers.push({
          kind: "solid",
          opacity,
          solidColor: clip.solid_color || "#000000",
          transform,
          transition,
        });
      } else if (clip.kind === "text") {
        layers.push({ kind: "text", opacity, textStyle: clip.text_style ?? null });
      } else if (clip.kind === "image") {
        const url = resolveClipUrl(clip);
        let img = url ? imageElementsRef.current.get(clip.id) : undefined;
        if (url && (!img || img.getAttribute("data-url") !== url)) {
          if (img) {
            disposeImageElement(clip.id, img);
          }
          const nextImg = new Image();
          nextImg.crossOrigin = "anonymous";
          nextImg.setAttribute("data-url", url);
          const onLoad = () => triggerPausedRepaint();
          nextImg.addEventListener("load", onLoad);
          imageCleanupRef.current.set(clip.id, () => nextImg.removeEventListener("load", onLoad));
          nextImg.src = url;
          img = nextImg;
          imageElementsRef.current.set(clip.id, img);
        }
        if (img && img.complete && img.naturalWidth > 0) {
          layers.push({
            kind: "image",
            source: img,
            sourceWidth: img.naturalWidth,
            sourceHeight: img.naturalHeight,
            opacity,
            grade,
            lut3D,
            transform,
            transition,
          });
        }
      } else if (clip.kind === "video") {
        activeVideoClipIds.add(clip.id);
        const url = resolveClipUrl(clip);
        let vid = url ? videoElementsRef.current.get(clip.id) : undefined;
        if (url && (!vid || vid.getAttribute("data-url") !== url)) {
          if (vid) {
            disposeVideoElement(clip.id, vid);
          }
          const nextVid = document.createElement("video");
          nextVid.crossOrigin = "anonymous";
          nextVid.playsInline = true;
          nextVid.muted = true; // Video tracks render pixels only; audio lives on Audio tracks.
          nextVid.preload = "auto";
          nextVid.setAttribute("data-url", url);
          const onReady = () => triggerPausedRepaint();
          nextVid.addEventListener("loadeddata", onReady);
          nextVid.addEventListener("seeked", onReady);
          videoCleanupRef.current.set(clip.id, () => {
            nextVid.removeEventListener("loadeddata", onReady);
            nextVid.removeEventListener("seeked", onReady);
          });
          nextVid.src = url;
          vid = nextVid;
          videoElementsRef.current.set(clip.id, vid);
        }
        if (vid) {
          const targetSec = sourceTimeMs / 1000;
          const vidRate = evaluateSpeedMultiplier(clip, clipTimeMs) * (shuttleRate || 1);
          if (Math.abs(vid.playbackRate - Math.max(0.1, Math.min(16, vidRate))) > 0.01) {
            vid.playbackRate = Math.max(0.1, Math.min(16, vidRate));
          }
          if (playing && shuttleRate > 0 && !clip.freeze && !clip.reversed) {
            if (Math.abs(vid.currentTime - targetSec) > 0.25) {
              try {
                vid.currentTime = targetSec;
              } catch {
                // ignore seek before metadata load
              }
            }
            if (vid.paused) void vid.play().catch(() => {});
          } else {
            if (!vid.paused) vid.pause();
            if (Math.abs(vid.currentTime - targetSec) > 0.04) {
              try {
                vid.currentTime = targetSec;
              } catch {
                // ignore
              }
            }
          }
          if (vid.videoWidth > 0 && vid.readyState >= 2) {
            layers.push({
              kind: "video",
              source: vid,
              sourceWidth: vid.videoWidth,
              sourceHeight: vid.videoHeight,
              opacity,
              grade,
              lut3D,
              transform,
              transition,
            });
          }
        }
      }
    }

    const activeCaption = resolveActiveCaptionAtTime(doc.captions, effectiveTimeMs);
    if (activeCaption) {
      layers.push({ kind: "caption", opacity: 1, caption: activeCaption });
    }

    // Pause inactive video elements cleanly.
    for (const [cid, vid] of videoElementsRef.current.entries()) {
      if (!activeVideoClipIds.has(cid) && !vid.paused) {
        vid.pause();
      }
    }

    // Sync active audio elements via Web Audio Engine.
    editorAudioEngine.syncTrackMix(doc.tracks);
    for (const item of audios) {
      const { clip, track, sourceTimeMs, clipTimeMs } = item;
      activeAudioClipIds.add(clip.id);
      const url = resolveClipUrl(clip);
      if (!url) continue;
      let aud = audioElementsRef.current.get(clip.id);
      if (!aud || aud.getAttribute("data-url") !== url) {
        if (aud) {
          disposeAudioElement(clip.id, aud);
        }
        aud = document.createElement("audio");
        aud.crossOrigin = "anonymous";
        aud.preload = "auto";
        aud.setAttribute("data-url", url);
        aud.src = url;
        audioElementsRef.current.set(clip.id, aud);
      }
      const audioFade = computeClipFadeAlpha(clip, clipTimeMs);
      const audioRate = evaluateSpeedMultiplier(clip, clipTimeMs) * (shuttleRate || 1);
      editorAudioEngine.attachElement(
        clip.id,
        track.id,
        aud,
        clip.gain_db ?? 0,
        Boolean(clip.muted),
        audioFade,
        audioRate
      );
      const targetSec = sourceTimeMs / 1000;
      if (playing && shuttleRate > 0 && !clip.reversed) {
        if (Math.abs(aud.currentTime - targetSec) > 0.2) {
          try {
            aud.currentTime = targetSec;
          } catch {
            // ignore
          }
        }
        if (aud.paused) void aud.play().catch(() => {});
      } else {
        if (!aud.paused) aud.pause();
        if (
          (toggles.audioScrub || shuttleRate < 0) &&
          Math.abs(aud.currentTime - targetSec) > 0.04
        ) {
          try {
            aud.currentTime = targetSec;
          } catch {
            // ignore
          }
        }
      }
    }

    for (const [cid, aud] of audioElementsRef.current.entries()) {
      if (!activeAudioClipIds.has(cid) && !aud.paused) {
        aud.pause();
      }
    }

    renderer.render(layers);
  }, [
    doc,
    effectiveTimeMs,
    playing,
    resolveClipUrl,
    toggles.audioScrub,
    lutCache,
    ensureLUTLoaded,
    shuttleRate,
    canvasKey,
    mediaLoadTick,
    triggerPausedRepaint,
    disposeVideoElement,
    disposeAudioElement,
    disposeImageElement,
  ]);

  const fps = doc?.fps ?? 30;
  const masterVuClass =
    masterVuPct >= 90
      ? "editor-vu-bar__fill--peak"
      : masterVuPct >= 70
        ? "editor-vu-bar__fill--warn"
        : "";

  return (
    <section className="editor-pane editor-preview" aria-label={t("editor.preview.title")}>
      <div className="editor-preview__stage">
        <canvas key={canvasKey} ref={canvasRef} className="editor-preview__canvas" />
        {doc &&
          reframeGuide.enabled &&
          reframeGuide.aspectRatio !== "source" &&
          (() => {
            const [rwStr, rhStr] = reframeGuide.aspectRatio.split(":");
            const rw = Number(rwStr) || doc.width;
            const rh = Number(rhStr) || doc.height;
            const targetRatio = rw / Math.max(1, rh);
            const seqRatio = doc.width / Math.max(1, doc.height);
            const boxW = targetRatio < seqRatio ? (targetRatio / seqRatio) * 100 : 100;
            const boxH = targetRatio > seqRatio ? (seqRatio / targetRatio) * 100 : 100;
            const leftPct = reframeGuide.x * (100 - boxW);
            const topPct = reframeGuide.y * (100 - boxH);
            return (
              <div
                className="editor-reframe-overlay"
                aria-label={t("editor.preview.reframeBadge", { ratio: reframeGuide.aspectRatio })}
              >
                <div
                  className="editor-reframe-mask"
                  style={{ left: 0, top: 0, width: `${leftPct}%`, height: "100%" }}
                />
                <div
                  className="editor-reframe-mask"
                  style={{ right: 0, top: 0, width: `${100 - leftPct - boxW}%`, height: "100%" }}
                />
                <div
                  className="editor-reframe-mask"
                  style={{ left: `${leftPct}%`, top: 0, width: `${boxW}%`, height: `${topPct}%` }}
                />
                <div
                  className="editor-reframe-mask"
                  style={{
                    left: `${leftPct}%`,
                    bottom: 0,
                    width: `${boxW}%`,
                    height: `${100 - topPct - boxH}%`,
                  }}
                />
                <div
                  className="editor-reframe-box"
                  style={{
                    left: `${leftPct}%`,
                    top: `${topPct}%`,
                    width: `${boxW}%`,
                    height: `${boxH}%`,
                  }}
                  onMouseDown={(downEvt) => handleReframeMouseDown(downEvt, boxW, boxH)}
                >
                  <span className="editor-reframe-label">
                    {t("editor.preview.reframeBadge", { ratio: reframeGuide.aspectRatio })}
                  </span>
                </div>
              </div>
            );
          })()}
        <div className="editor-preview__badge-row">
          {!playing && toggles.skim && skimMs != null && (
            <span className="editor-preview__pill">{t("editor.preview.skimBadge")}</span>
          )}
          <span className="editor-preview__pill">
            {renderMode === "webgl2" ? t("editor.preview.modeWebgl2") : t("editor.preview.mode2d")}
          </span>
        </div>
      </div>

      <div className="editor-preview__transport">
        <div className="editor-preview__timecode">
          <span>{formatTimecode(effectiveTimeMs, fps)}</span>
          <span className="editor-preview__dur"> / {formatTimecode(durationMs, fps)}</span>
        </div>

        <div className="editor-preview__controls">
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              setPlaying(false);
              setPlayheadMs(0);
            }}
            title={t("editor.preview.jumpStart")}
            aria-label={t("editor.preview.jumpStart")}
          >
            <SkipBack size={14} />
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              setPlaying(false);
              setPlayheadMs(stepFrames(playheadMs, fps, -1));
            }}
            title={t("editor.preview.prevFrame")}
            aria-label={t("editor.preview.prevFrame")}
          >
            <ChevronLeft size={14} />
          </Button>
          <Button
            variant="primary"
            size="xs"
            iconOnly
            onClick={() => setPlaying(!playing)}
            title={playing ? t("editor.preview.pause") : t("editor.preview.play")}
            aria-label={playing ? t("editor.preview.pause") : t("editor.preview.play")}
          >
            {playing ? <Pause size={14} /> : <Play size={14} />}
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              setPlaying(false);
              setPlayheadMs(stepFrames(playheadMs, fps, 1));
            }}
            title={t("editor.preview.nextFrame")}
            aria-label={t("editor.preview.nextFrame")}
          >
            <ChevronRight size={14} />
          </Button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              setPlaying(false);
              setPlayheadMs(durationMs);
            }}
            title={t("editor.preview.jumpEnd")}
            aria-label={t("editor.preview.jumpEnd")}
          >
            <SkipForward size={14} />
          </Button>
          <Button
            variant={loopInOut ? "secondary" : "ghost"}
            size="xs"
            iconOnly
            onClick={() => setLoopInOut(!loopInOut)}
            title={t("editor.preview.loopInOut")}
            aria-label={t("editor.preview.loopInOut")}
          >
            <Repeat size={13} />
          </Button>
        </div>

        <div className="editor-preview__vu" title={t("editor.preview.masterVu")}>
          <Volume2 size={13} />
          <div className="editor-vu-bar">
            <div
              className={`editor-vu-bar__fill ${masterVuClass}`}
              style={{ width: `${masterVuPct}%` }}
            />
          </div>
        </div>
      </div>
    </section>
  );
};
