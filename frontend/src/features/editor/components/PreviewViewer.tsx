import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Maximize2,
  Minimize2,
  Move,
  Pause,
  Play,
  Repeat,
  SkipBack,
  SkipForward,
  Volume2,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import type { Clip, Track } from "../../../contracts/generated";
import { useT } from "../../../lib/i18n";
import { resolveMediaHttpUrl } from "../../../lib/rtClient/media";
import { useConnectionStore } from "../../connection/useConnectionStore";
import { evaluateClipAnimatedState } from "../core/keyframes";
import {
  computeClipFadeAlpha,
  evaluateClipOpacity,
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
import { editorClock } from "../engine/editorClock";
import type { PreviewLayer, PreviewRenderer } from "../engine/previewRenderer";
import { EditorVideoPool } from "../engine/videoPool";
import { createPreviewRenderer } from "../engine/webglCompositor";
import { editorAudioEngine } from "../engine/webAudioEngine";
import { useEditorStore } from "../useEditorStore";
import { PreviewCanvasGizmo } from "./PreviewCanvasGizmo";

export interface PreviewViewerProps {
  viewerOnly?: boolean;
  onToggleViewerOnly?: () => void;
}

function parseTimecodeInput(raw: string, fps: number): number | null {
  const clean = raw.trim();
  if (!clean) return null;
  if (/^\d+(?:\.\d+)?$/.test(clean)) {
    const sec = Number(clean);
    return Number.isFinite(sec) ? Math.max(0, Math.round(sec * 1000)) : null;
  }
  const parts = clean.split(":").map((p) => Number(p));
  if (parts.some((n) => !Number.isFinite(n) || n < 0)) return null;
  if (parts.length === 4) {
    const [hh, mm, ss, ff] = parts;
    const fDur = 1000 / Math.max(1, fps);
    return Math.round((hh * 3600 + mm * 60 + ss) * 1000 + ff * fDur);
  }
  if (parts.length === 3) {
    const [mm, ss, ff] = parts;
    const fDur = 1000 / Math.max(1, fps);
    return Math.round((mm * 60 + ss) * 1000 + ff * fDur);
  }
  if (parts.length === 2) {
    const [mm, ss] = parts;
    return Math.round((mm * 60 + ss) * 1000);
  }
  return null;
}

export const PreviewViewer: React.FC<PreviewViewerProps> = ({
  viewerOnly = false,
  onToggleViewerOnly,
}) => {
  const t = useT();
  const snapshot = useEditorStore((s) => s.snapshot);
  const playing = useEditorStore((s) => s.playing);
  const shuttleRate = useEditorStore((s) => s.shuttleRate);
  const loopInOut = useEditorStore((s) => s.loopInOut);
  const toggles = useEditorStore((s) => s.toggles);
  const lutCache = useEditorStore((s) => s.lutCache);
  const ensureLUTLoaded = useEditorStore((s) => s.ensureLUTLoaded);
  const reframeGuide = useEditorStore((s) => s.reframeGuide);
  const setReframeGuide = useEditorStore((s) => s.setReframeGuide);
  const signedAssetUrls = useEditorStore((s) => s.signedAssetUrls);
  const gizmoEnabled = useEditorStore((s) => s.gizmoEnabled);
  const setGizmoEnabled = useEditorStore((s) => s.setGizmoEnabled);
  const setPlayheadMs = useEditorStore((s) => s.setPlayheadMs);
  const setPlaying = useEditorStore((s) => s.setPlaying);
  const setLoopInOut = useEditorStore((s) => s.setLoopInOut);
  const endpoint = useConnectionStore((s) => s.endpoint);

  const canvasRef = useRef<HTMLCanvasElement>(null);
  const frameRef = useRef<HTMLDivElement>(null);
  const rendererRef = useRef<PreviewRenderer | null>(null);
  const poolRef = useRef<EditorVideoPool | null>(null);
  const renderScheduledRef = useRef<number | null>(null);
  const timecodeSpanRef = useRef<HTMLSpanElement>(null);
  const skimBadgeRef = useRef<HTMLSpanElement>(null);
  const vuFillRef = useRef<HTMLDivElement>(null);
  const lastAudioScrubMsRef = useRef<number | null>(null);
  const reframeDragCleanupRef = useRef<(() => void) | null>(null);

  const [canvasKey, setCanvasKey] = useState(0);
  const [forceCanvas2D, setForceCanvas2D] = useState(false);
  const [renderMode, setRenderMode] = useState<"webgl2" | "canvas2d">("canvas2d");
  const [editingTc, setEditingTc] = useState(false);
  const [tcDraft, setTcDraft] = useState("");

  const doc = snapshot?.document ?? null;
  const durationMs = useMemo(() => computeDocumentDurationMs(doc), [doc]);
  const totalClipCount = useMemo(
    () => (doc ? doc.tracks.reduce((acc, tr) => acc + tr.clips.length, 0) : 0),
    [doc]
  );

  const stateRef = useRef({
    snapshot,
    playing,
    shuttleRate,
    loopInOut,
    toggles,
    lutCache,
    signedAssetUrls,
    endpoint,
    ensureLUTLoaded,
    durationMs,
  });

  useEffect(() => {
    stateRef.current = {
      snapshot,
      playing,
      shuttleRate,
      loopInOut,
      toggles,
      lutCache,
      signedAssetUrls,
      endpoint,
      ensureLUTLoaded,
      durationMs,
    };
  });

  const resolveClipUrlFromState = useCallback((clip: Clip): string => {
    const s = stateRef.current;
    if (!s.snapshot) return "";
    const cacheUrls = s.snapshot.cache_urls?.[clip.media_id ?? ""];
    if (cacheUrls?.proxy_url) {
      return resolveMediaHttpUrl(cacheUrls.proxy_url, s.endpoint);
    }
    if (clip.asset_id && s.signedAssetUrls[clip.asset_id]) {
      return s.signedAssetUrls[clip.asset_id];
    }
    return "";
  }, []);

  const updateImperativeTimeUI = useCallback(() => {
    const s = stateRef.current;
    const fps = s.snapshot?.document.fps ?? 30;
    const skimVal = editorClock.getSkimMs();
    const isSkimming = !s.playing && s.toggles.skim && skimVal != null;
    const effMs = editorClock.getEffectiveTimeMs(s.playing, s.toggles.skim);

    if (timecodeSpanRef.current) {
      timecodeSpanRef.current.textContent = formatTimecode(effMs, fps);
    }
    if (skimBadgeRef.current) {
      skimBadgeRef.current.classList.toggle("editor-preview__pill--hidden", !isSkimming);
    }
  }, []);

  const updateImperativeVuUI = useCallback((pct: number) => {
    const fill = vuFillRef.current;
    if (!fill) return;
    const clamped = Math.max(0, Math.min(100, pct));
    fill.style.transform = `scaleX(${(clamped / 100).toFixed(3)})`;
    fill.classList.toggle("editor-vu-bar__fill--peak", clamped >= 90);
    fill.classList.toggle("editor-vu-bar__fill--warn", clamped >= 70 && clamped < 90);
  }, []);

  const scheduleRenderRef = useRef<() => void>(() => {});

  const getPool = useCallback((): EditorVideoPool => {
    if (!poolRef.current) {
      poolRef.current = new EditorVideoPool({
        onFrameReady: () => scheduleRenderRef.current(),
      });
    }
    return poolRef.current;
  }, []);

  const renderAtTime = useCallback(
    (explicitTimeMs?: number) => {
      const renderer = rendererRef.current;
      const pool = getPool();
      const s = stateRef.current;
      const curDoc = s.snapshot?.document;
      if (!renderer || !curDoc) return;

      const skimVal = editorClock.getSkimMs();
      const isSkimming = !s.playing && s.toggles.skim && skimVal != null;
      const effectiveTimeMs =
        explicitTimeMs ?? editorClock.getEffectiveTimeMs(s.playing, s.toggles.skim);

      pool.prewarmAround(curDoc, effectiveTimeMs, resolveClipUrlFromState);

      const { visuals, audios } = activeClipsAtTime(curDoc, effectiveTimeMs);
      const activeVideoClipIds = new Set<string>();
      const activeAudioClipIds = new Set<string>();
      const layers: PreviewLayer[] = [];

      for (const item of visuals) {
        const mergedClip = editorClock.mergeClipWithOverride(item.clip);
        const { sourceTimeMs, clipTimeMs, track } = item;
        const anim = evaluateClipAnimatedState(mergedClip, clipTimeMs);
        const opacity = evaluateClipOpacity(mergedClip, clipTimeMs);
        const transform = evaluateClipTransform(mergedClip, clipTimeMs);
        const grade = resolveEffectiveGrade(mergedClip.grade);
        if (mergedClip.grade?.lut_path && !s.lutCache[mergedClip.grade.lut_path]) {
          s.ensureLUTLoaded(mergedClip.grade.lut_path);
        }
        const lut3D = mergedClip.grade?.lut_path
          ? (s.lutCache[mergedClip.grade.lut_path] ?? null)
          : null;

        let transition: PreviewLayer["transition"];
        if (
          mergedClip.transition_in &&
          mergedClip.transition_in.duration_ms > 0 &&
          clipTimeMs < mergedClip.transition_in.duration_ms
        ) {
          const idx = track.clips.findIndex((c) => c.id === mergedClip.id);
          const prevClip = idx > 0 ? track.clips[idx - 1] : null;
          const prevEnd = prevClip ? prevClip.start_ms + prevClip.duration_ms : -Infinity;
          if (
            prevClip &&
            mergedClip.start_ms - prevEnd >= -50 &&
            mergedClip.start_ms - prevEnd <= 50
          ) {
            const prevVid = pool.getVideo(prevClip.id);
            const prevImg = pool.getImage(prevClip.id);
            const prevMediaItem = prevClip.media_id
              ? curDoc.media_bin.find((m) => m.id === prevClip.media_id)
              : undefined;
            const prevStripUrl = prevClip.media_id
              ? s.snapshot?.cache_urls?.[prevClip.media_id]?.filmstrip_url
              : undefined;
            const resolvedPrevStrip = prevStripUrl
              ? resolveMediaHttpUrl(prevStripUrl, s.endpoint)
              : "";
            const prevResolved =
              prevClip.kind === "video"
                ? pool.resolveVideoDrawSource(
                    prevClip,
                    prevVid,
                    Math.max(0, prevClip.source_dur_ms || prevClip.duration_ms),
                    resolvedPrevStrip,
                    prevMediaItem?.filmstrip_cols,
                    prevMediaItem?.filmstrip_rows,
                    prevMediaItem?.filmstrip_frame_w,
                    prevMediaItem?.filmstrip_frame_h
                  )
                : prevImg && prevImg.complete && prevImg.naturalWidth > 0
                  ? { source: prevImg, width: prevImg.naturalWidth, height: prevImg.naturalHeight }
                  : null;
            transition = {
              kind: mergedClip.transition_in.kind,
              progress: Math.max(0, Math.min(1, clipTimeMs / mergedClip.transition_in.duration_ms)),
              fromSource: prevResolved?.source ?? null,
              fromWidth: prevResolved?.width,
              fromHeight: prevResolved?.height,
            };
          }
        }

        if (mergedClip.kind === "solid") {
          layers.push({
            kind: "solid",
            opacity,
            solidColor: mergedClip.solid_color || "#000000",
            transform,
            transition,
          });
        } else if (mergedClip.kind === "text") {
          const textStyle = mergedClip.text_style
            ? {
                ...mergedClip.text_style,
                pos_x: anim.textPosX,
                pos_y: anim.textPosY,
              }
            : null;
          layers.push({ kind: "text", opacity, textStyle });
        } else if (mergedClip.kind === "image") {
          const url = resolveClipUrlFromState(mergedClip);
          const img = url ? pool.acquireImage(mergedClip.id, url) : undefined;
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
        } else if (mergedClip.kind === "video") {
          activeVideoClipIds.add(mergedClip.id);
          const url = resolveClipUrlFromState(mergedClip);
          const vid = url ? pool.acquireVideo(mergedClip.id, url) : undefined;
          if (vid) {
            const targetSec = sourceTimeMs / 1000;
            const vidRate = evaluateSpeedMultiplier(mergedClip, clipTimeMs) * (s.shuttleRate || 1);
            const clampedRate = Math.max(0.1, Math.min(16, vidRate));
            if (Math.abs(vid.playbackRate - clampedRate) > 0.01) {
              vid.playbackRate = clampedRate;
            }
            if (s.playing && s.shuttleRate > 0 && !mergedClip.freeze && !mergedClip.reversed) {
              if (!vid.seeking && Math.abs(vid.currentTime - targetSec) > 0.2) {
                pool.seekVideo(mergedClip.id, vid, targetSec, false);
              }
              if (vid.paused) void vid.play().catch(() => {});
            } else {
              if (!vid.paused) vid.pause();
              pool.seekVideo(mergedClip.id, vid, targetSec, isSkimming);
            }

            const mediaItem = mergedClip.media_id
              ? curDoc.media_bin.find((m) => m.id === mergedClip.media_id)
              : undefined;
            const cacheUrls = mergedClip.media_id
              ? s.snapshot?.cache_urls?.[mergedClip.media_id]
              : undefined;
            const stripUrl = cacheUrls?.filmstrip_url
              ? resolveMediaHttpUrl(cacheUrls.filmstrip_url, s.endpoint)
              : "";
            const drawSrc = pool.resolveVideoDrawSource(
              mergedClip,
              vid,
              sourceTimeMs,
              stripUrl,
              mediaItem?.filmstrip_cols,
              mediaItem?.filmstrip_rows,
              mediaItem?.filmstrip_frame_w,
              mediaItem?.filmstrip_frame_h
            );
            if (drawSrc) {
              layers.push({
                kind: "video",
                source: drawSrc.source,
                sourceWidth: drawSrc.width,
                sourceHeight: drawSrc.height,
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

      pool.markActiveVideoIds(activeVideoClipIds);

      const activeCaption = resolveActiveCaptionAtTime(curDoc.captions, effectiveTimeMs);
      if (activeCaption) {
        layers.push({ kind: "caption", opacity: 1, caption: activeCaption });
      }

      const mixTracks: Track[] = curDoc.tracks.map((tr) => {
        if (tr.kind !== "audio") return tr;
        const ovGain = editorClock.getTrackGainOverride(tr.id);
        return ovGain === undefined ? tr : { ...tr, gain_db: ovGain };
      });
      editorAudioEngine.syncTrackMix(mixTracks);
      const prevScrubMs = lastAudioScrubMsRef.current;
      const hasMovedForScrub =
        !s.playing && prevScrubMs !== null && Math.abs(effectiveTimeMs - prevScrubMs) >= 1;
      lastAudioScrubMsRef.current = s.playing ? null : effectiveTimeMs;

      for (const item of audios) {
        const mergedClip = editorClock.mergeClipWithOverride(item.clip);
        const { track, sourceTimeMs, clipTimeMs } = item;
        activeAudioClipIds.add(mergedClip.id);
        const url = resolveClipUrlFromState(mergedClip);
        if (!url) continue;
        const aud = pool.acquireAudio(mergedClip.id, url);
        const anim = evaluateClipAnimatedState(mergedClip, clipTimeMs);
        const audioFade = computeClipFadeAlpha(mergedClip, clipTimeMs);
        const audioRate = evaluateSpeedMultiplier(mergedClip, clipTimeMs) * (s.shuttleRate || 1);
        editorAudioEngine.attachElement(
          mergedClip.id,
          track.id,
          aud,
          anim.gainDB,
          Boolean(mergedClip.muted),
          audioFade,
          audioRate
        );
        const mediaKey = mergedClip.media_id || mergedClip.id;
        if (s.toggles.audioScrub && !editorAudioEngine.hasPcmBuffer(mediaKey)) {
          void editorAudioEngine.decodeAudioUrl(mediaKey, url);
        }
        const targetSec = sourceTimeMs / 1000;
        if (s.playing && s.shuttleRate > 0 && !mergedClip.reversed) {
          if (!aud.seeking && Math.abs(aud.currentTime - targetSec) > 0.075) {
            try {
              aud.currentTime = targetSec;
            } catch {
              // ignore seek before metadata load
            }
          }
          if (aud.paused) void aud.play().catch(() => {});
        } else if (
          !s.playing &&
          s.toggles.audioScrub &&
          !mergedClip.muted &&
          !mergedClip.reversed
        ) {
          if (!aud.seeking) {
            if (hasMovedForScrub) {
              editorAudioEngine.triggerScrubGrain(mergedClip.id, aud, targetSec, mediaKey);
            } else if (Math.abs(aud.currentTime - targetSec) > 0.04) {
              try {
                aud.currentTime = targetSec;
              } catch {
                // ignore
              }
            }
          }
        } else {
          if (!aud.paused) aud.pause();
          if (s.shuttleRate < 0 && !aud.seeking) {
            if (Math.abs(aud.currentTime - targetSec) > 0.04) {
              try {
                aud.currentTime = targetSec;
              } catch {
                // ignore
              }
            }
          }
        }
      }

      pool.pauseInactive(activeVideoClipIds, activeAudioClipIds);
      renderer.render(layers);
    },
    [resolveClipUrlFromState, getPool]
  );

  const scheduleRender = useCallback(() => {
    if (renderScheduledRef.current !== null) return;
    renderScheduledRef.current = requestAnimationFrame(() => {
      renderScheduledRef.current = null;
      renderAtTime();
    });
  }, [renderAtTime]);

  useEffect(() => {
    scheduleRenderRef.current = scheduleRender;
    getPool().setOnFrameReady(scheduleRender);
  }, [scheduleRender, getPool]);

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
    scheduleRender();
    return () => {
      if (renderScheduledRef.current !== null) {
        cancelAnimationFrame(renderScheduledRef.current);
        renderScheduledRef.current = null;
      }
      renderer.dispose();
      rendererRef.current = null;
    };
  }, [canvasKey, forceCanvas2D, scheduleRender]);

  useEffect(() => {
    const pool = poolRef.current;
    return () => {
      reframeDragCleanupRef.current?.();
      if (renderScheduledRef.current !== null) {
        cancelAnimationFrame(renderScheduledRef.current);
        renderScheduledRef.current = null;
      }
      pool?.disposeAll();
      editorAudioEngine.resetProjectGraph();
    };
  }, [snapshot?.record.id]);

  // Pre-decode active audio & media-bin PCM buffers whenever audio scrub is enabled.
  useEffect(() => {
    if (!doc || !toggles.audioScrub) return;
    for (const tr of doc.tracks) {
      if (tr.kind !== "audio") continue;
      for (const cl of tr.clips) {
        const mediaKey = cl.media_id || cl.id;
        if (editorAudioEngine.hasPcmBuffer(mediaKey)) continue;
        const url = resolveClipUrlFromState(cl);
        if (url) {
          void editorAudioEngine.decodeAudioUrl(mediaKey, url);
        }
      }
    }
    for (const item of doc.media_bin) {
      if (item.kind !== "audio" && !item.has_audio) continue;
      if (editorAudioEngine.hasPcmBuffer(item.id)) continue;
      const proxyUrl = snapshot?.cache_urls?.[item.id]?.proxy_url;
      const url = proxyUrl
        ? resolveMediaHttpUrl(proxyUrl, endpoint)
        : item.asset_id && signedAssetUrls[item.asset_id]
          ? signedAssetUrls[item.asset_id]
          : "";
      if (url) {
        void editorAudioEngine.decodeAudioUrl(item.id, url);
      }
    }
  }, [doc, snapshot, toggles.audioScrub, endpoint, signedAssetUrls, resolveClipUrlFromState]);

  useEffect(() => {
    if (!doc) return;
    poolRef.current?.pruneToDocument(doc);
    rendererRef.current?.resize(doc.width, doc.height);
    updateImperativeTimeUI();
    scheduleRender();
  }, [
    doc,
    lutCache,
    signedAssetUrls,
    toggles.skim,
    toggles.audioScrub,
    playing,
    shuttleRate,
    updateImperativeTimeUI,
    scheduleRender,
  ]);

  useEffect(() => {
    if (playing) {
      editorAudioEngine.stopScrubGrains(false);
    } else if (!toggles.audioScrub) {
      editorAudioEngine.stopScrubGrains(true);
    }
  }, [playing, toggles.audioScrub]);

  useEffect(() => {
    const unsubTime = editorClock.subscribeTime(() => {
      updateImperativeTimeUI();
      if (!stateRef.current.playing) {
        scheduleRender();
      }
    });
    const unsubOverrides = editorClock.subscribeOverrides(() => {
      scheduleRender();
    });
    updateImperativeTimeUI();
    return () => {
      unsubTime();
      unsubOverrides();
      editorAudioEngine.stopScrubGrains(true);
    };
  }, [updateImperativeTimeUI, scheduleRender]);

  // Dedicated 60fps playback rAF loop pushing zero React re-renders.
  useEffect(() => {
    if (!playing || !doc) {
      editorAudioEngine.stopScrubGrains(true);
      updateImperativeVuUI(0);
      return;
    }
    editorAudioEngine.stopScrubGrains(false);
    void editorAudioEngine.resume();
    let rafId = 0;
    let lastTs = performance.now();

    const tick = (now: number) => {
      const dtMs = (now - lastTs) * (stateRef.current.shuttleRate || 1);
      lastTs = now;
      const inPt = doc.in_point_ms ?? 0;
      const outPt = doc.out_point_ms ?? durationMs;
      let nextMs = editorClock.getPlayheadMs() + dtMs;

      if (loopInOut && outPt > inPt && nextMs >= outPt) {
        nextMs = inPt;
      } else if (nextMs >= durationMs && dtMs > 0) {
        editorClock.setPlayheadMs(durationMs, { syncStore: true });
        renderAtTime(durationMs);
        useEditorStore.getState().setPlaying(false);
        return;
      } else if (nextMs <= 0 && dtMs < 0) {
        editorClock.setPlayheadMs(0, { syncStore: true });
        renderAtTime(0);
        useEditorStore.getState().setPlaying(false);
        return;
      }

      editorClock.setPlayheadMs(nextMs, { syncStore: false });
      renderAtTime(nextMs);
      const db = editorAudioEngine.getMasterLevelDB();
      updateImperativeVuUI(((db + 60) / 60) * 100);
      rafId = requestAnimationFrame(tick);
    };
    rafId = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(rafId);
      updateImperativeVuUI(0);
    };
  }, [playing, doc, durationMs, loopInOut, renderAtTime, updateImperativeVuUI]);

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

  const fps = doc?.fps ?? 30;
  const initialEffMs = editorClock.getEffectiveTimeMs(playing, toggles.skim);

  const commitTimecodeEdit = () => {
    setEditingTc(false);
    const parsed = parseTimecodeInput(tcDraft, fps);
    if (parsed !== null) {
      const clamped = durationMs > 0 ? Math.min(durationMs, parsed) : parsed;
      setPlayheadMs(clamped);
    }
  };

  return (
    <section className="editor-pane editor-preview" aria-label={t("editor.preview.title")}>
      <div className="editor-preview__stage">
        <div ref={frameRef} className="editor-preview__frame">
          <canvas
            key={canvasKey}
            ref={canvasRef}
            className="editor-preview__canvas"
            data-render-mode={renderMode}
          />

          {doc && totalClipCount === 0 && (
            <div className="editor-preview__empty">
              <div className="editor-preview__empty-title">
                {t("editor.preview.emptyDropTitle")}
              </div>
              <div className="editor-preview__empty-hint">{t("editor.preview.emptyDropHint")}</div>
            </div>
          )}

          {doc && (!reframeGuide.enabled || reframeGuide.aspectRatio === "source") && (
            <PreviewCanvasGizmo doc={doc} frameRef={frameRef} enabled={gizmoEnabled} />
          )}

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
                    style={{
                      left: `${leftPct}%`,
                      top: 0,
                      width: `${boxW}%`,
                      height: `${topPct}%`,
                    }}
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
        </div>

        <div className="editor-preview__badge-row">
          <span
            ref={skimBadgeRef}
            className={`editor-preview__pill ${!playing && toggles.skim && editorClock.getSkimMs() != null ? "" : "editor-preview__pill--hidden"}`}
          >
            {t("editor.preview.skimBadge")}
          </span>
        </div>
      </div>

      <div className="editor-preview__transport">
        <div className="editor-preview__timecode">
          {editingTc ? (
            <input
              type="text"
              className="editor-timecode-input"
              aria-label={t("editor.preview.editTimecode")}
              value={tcDraft}
              autoFocus
              onChange={(e) => setTcDraft(e.target.value)}
              onBlur={commitTimecodeEdit}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  commitTimecodeEdit();
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  setEditingTc(false);
                }
              }}
            />
          ) : (
            <button
              type="button"
              className="editor-timecode-btn"
              title={t("editor.preview.editTimecode")}
              onClick={() => {
                setPlaying(false);
                setTcDraft(formatTimecode(editorClock.getPlayheadMs(), fps));
                setEditingTc(true);
              }}
            >
              <span ref={timecodeSpanRef}>{formatTimecode(initialEffMs, fps)}</span>
            </button>
          )}
          <span className="editor-preview__dur">/ {formatTimecode(durationMs, fps)}</span>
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
              setPlayheadMs(stepFrames(editorClock.getPlayheadMs(), fps, -1));
            }}
            title={t("editor.preview.prevFrame")}
            aria-label={t("editor.preview.prevFrame")}
          >
            <ChevronLeft size={14} />
          </Button>
          <button
            type="button"
            className="editor-play-btn"
            onClick={() => setPlaying(!playing)}
            title={playing ? t("editor.preview.pause") : t("editor.preview.play")}
            aria-label={playing ? t("editor.preview.pause") : t("editor.preview.play")}
          >
            {playing ? <Pause size={16} /> : <Play size={16} />}
          </button>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={() => {
              setPlaying(false);
              setPlayheadMs(stepFrames(editorClock.getPlayheadMs(), fps, 1));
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
        </div>

        <div className="editor-preview__right-controls">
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

          <div className="editor-preview__vu" title={t("editor.preview.masterVu")}>
            <Volume2 size={13} />
            <div className="editor-vu-bar">
              <div ref={vuFillRef} className="editor-vu-bar__fill" />
            </div>
          </div>

          <span className="editor-preview__fit-pill">{t("editor.preview.fit")}</span>

          <Button
            variant={gizmoEnabled ? "secondary" : "ghost"}
            size="xs"
            iconOnly
            onClick={() => setGizmoEnabled(!gizmoEnabled)}
            title={t("editor.preview.transformGizmo")}
            aria-label={t("editor.preview.transformGizmo")}
          >
            <Move size={13} />
          </Button>

          {onToggleViewerOnly && (
            <Button
              variant={viewerOnly ? "secondary" : "ghost"}
              size="xs"
              iconOnly
              onClick={onToggleViewerOnly}
              title={
                viewerOnly ? t("editor.preview.exitViewerOnly") : t("editor.preview.viewerOnly")
              }
              aria-label={
                viewerOnly ? t("editor.preview.exitViewerOnly") : t("editor.preview.viewerOnly")
              }
            >
              {viewerOnly ? <Minimize2 size={13} /> : <Maximize2 size={13} />}
            </Button>
          )}
        </div>
      </div>
    </section>
  );
};
