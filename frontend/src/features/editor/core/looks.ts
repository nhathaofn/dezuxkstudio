import type {
  CaptionBlock,
  CaptionStyle,
  CaptionTrack,
  Clip,
  ColorGrade,
  EditorFadeCurve,
} from "../../../contracts/generated";
import { evaluateBaseTransformWithZoomMove, evaluateKeyframeProperty } from "./keyframes";

export interface LookPreset {
  id: string;
  exposure: number;
  contrast: number;
  temperature: number;
  tint: number;
  saturation: number;
  highlights: number;
  shadows: number;
}

export const LOOK_PRESETS: readonly LookPreset[] = [
  {
    id: "none",
    exposure: 0,
    contrast: 0,
    temperature: 0,
    tint: 0,
    saturation: 0,
    highlights: 0,
    shadows: 0,
  },
  {
    id: "cinematic",
    exposure: -0.05,
    contrast: 0.22,
    temperature: -0.08,
    tint: 0.04,
    saturation: -0.1,
    highlights: -0.12,
    shadows: 0.08,
  },
  {
    id: "warm",
    exposure: 0.08,
    contrast: 0.08,
    temperature: 0.3,
    tint: 0.05,
    saturation: 0.14,
    highlights: 0.05,
    shadows: 0.05,
  },
  {
    id: "cool",
    exposure: 0,
    contrast: 0.12,
    temperature: -0.28,
    tint: -0.06,
    saturation: -0.05,
    highlights: 0.08,
    shadows: -0.05,
  },
  {
    id: "high_contrast",
    exposure: 0.05,
    contrast: 0.42,
    temperature: 0,
    tint: 0,
    saturation: 0.1,
    highlights: 0.18,
    shadows: -0.22,
  },
  {
    id: "bw",
    exposure: 0.04,
    contrast: 0.28,
    temperature: 0,
    tint: 0,
    saturation: -1.0,
    highlights: 0.1,
    shadows: -0.12,
  },
  {
    id: "film",
    exposure: -0.04,
    contrast: 0.14,
    temperature: 0.12,
    tint: -0.04,
    saturation: -0.16,
    highlights: -0.15,
    shadows: 0.14,
  },
] as const;

export interface ResolvedColorGrade {
  lookId: string;
  lutPath: string;
  lutIntensity: number;
  exposure: number;
  contrast: number;
  temperature: number;
  tint: number;
  saturation: number;
  highlights: number;
  shadows: number;
}

export interface EffectiveTransform {
  scale: number;
  posX: number;
  posY: number;
  rotation: number;
  cropTop: number;
  cropBottom: number;
  cropLeft: number;
  cropRight: number;
}

export interface SpeedRampPreset {
  id: string;
  ease: "smooth" | "linear";
  points: { time_ratio: number; speed: number }[];
}

export const SPEED_RAMP_PRESETS: readonly SpeedRampPreset[] = [
  { id: "off", ease: "smooth", points: [] },
  {
    id: "hero_ramp",
    ease: "smooth",
    points: [
      { time_ratio: 0, speed: 2.5 },
      { time_ratio: 0.35, speed: 0.45 },
      { time_ratio: 0.7, speed: 0.45 },
      { time_ratio: 1, speed: 2.5 },
    ],
  },
  {
    id: "jump_in",
    ease: "smooth",
    points: [
      { time_ratio: 0, speed: 3.0 },
      { time_ratio: 0.3, speed: 1.0 },
      { time_ratio: 1, speed: 1.0 },
    ],
  },
  {
    id: "ramp_out",
    ease: "smooth",
    points: [
      { time_ratio: 0, speed: 1.0 },
      { time_ratio: 0.65, speed: 1.0 },
      { time_ratio: 1, speed: 0.35 },
    ],
  },
] as const;

export interface ActiveCaptionFrame {
  block: CaptionBlock;
  activeWordIndex: number;
  style: Required<CaptionStyle>;
}

function clamp(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.max(min, Math.min(max, v));
}

export function resolveEffectiveGrade(grade?: ColorGrade | null): ResolvedColorGrade {
  const lutPath = grade?.lut_path?.trim() || "";
  const base: ResolvedColorGrade = {
    lookId: grade?.look_id || "none",
    lutPath,
    lutIntensity: grade?.lut_intensity ?? (lutPath ? 1 : 0),
    exposure: grade?.exposure ?? 0,
    contrast: grade?.contrast ?? 0,
    temperature: grade?.temperature ?? 0,
    tint: grade?.tint ?? 0,
    saturation: grade?.saturation ?? 0,
    highlights: grade?.highlights ?? 0,
    shadows: grade?.shadows ?? 0,
  };
  if (base.lookId && base.lookId !== "none") {
    const preset = LOOK_PRESETS.find((p) => p.id === base.lookId);
    if (preset) {
      base.exposure += preset.exposure;
      base.contrast += preset.contrast;
      base.temperature += preset.temperature;
      base.tint += preset.tint;
      base.saturation += preset.saturation;
      base.highlights += preset.highlights;
      base.shadows += preset.shadows;
    }
  }
  base.exposure = clamp(base.exposure, -3, 3);
  base.contrast = clamp(base.contrast, -1, 1);
  base.temperature = clamp(base.temperature, -1, 1);
  base.tint = clamp(base.tint, -1, 1);
  base.saturation = clamp(base.saturation, -1, 2);
  base.highlights = clamp(base.highlights, -1, 1);
  base.shadows = clamp(base.shadows, -1, 1);
  base.lutIntensity = clamp(base.lutIntensity, 0, 1);
  return base;
}

export function evaluateFadeCurve(
  curve: EditorFadeCurve | string | undefined,
  rawT: number
): number {
  const t = clamp(rawT, 0, 1);
  switch (curve) {
    case "ease_in":
      return t * t;
    case "ease_out":
      return 1 - (1 - t) * (1 - t);
    case "smooth":
    case "s_curve":
      return t * t * (3 - 2 * t);
    case "exponential":
      return (Math.exp(3 * t) - 1) / (Math.exp(3) - 1);
    case "logarithmic":
      return Math.log1p(t * (Math.E - 1));
    case "linear":
    default:
      return t;
  }
}

export function computeClipFadeAlpha(
  clip: Pick<
    Clip,
    "duration_ms" | "fade_in_ms" | "fade_out_ms" | "fade_in_curve" | "fade_out_curve"
  >,
  offsetMs: number
): number {
  const dur = Math.max(0, clip.duration_ms);
  if (dur <= 0) return 1;
  const off = clamp(offsetMs, 0, dur);
  let alpha = 1;
  const fadeIn = Math.max(0, clip.fade_in_ms ?? 0);
  if (fadeIn > 0 && off < fadeIn) {
    alpha *= evaluateFadeCurve(clip.fade_in_curve, off / fadeIn);
  }
  const fadeOut = Math.max(0, clip.fade_out_ms ?? 0);
  if (fadeOut > 0 && off > dur - fadeOut) {
    alpha *= evaluateFadeCurve(clip.fade_out_curve, (dur - off) / fadeOut);
  }
  return clamp(alpha, 0, 1);
}

export function evaluateClipTransform(
  clip: Pick<Clip, "duration_ms" | "transform" | "keyframes">,
  offsetMs: number
): EffectiveTransform {
  const tr = clip.transform;
  const fallback = evaluateBaseTransformWithZoomMove(clip, offsetMs);
  const scaleKf = evaluateKeyframeProperty(clip.keyframes, "scale", offsetMs, fallback.scale);
  const posXKf = evaluateKeyframeProperty(clip.keyframes, "pos_x", offsetMs, fallback.posX);
  const posYKf = evaluateKeyframeProperty(clip.keyframes, "pos_y", offsetMs, fallback.posY);
  const rotKf = evaluateKeyframeProperty(clip.keyframes, "rotation", offsetMs, fallback.rotation);

  return {
    scale: scaleKf.hasTrack ? clamp(scaleKf.value, 0.1, 8.0) : fallback.scale,
    posX: posXKf.hasTrack ? clamp(posXKf.value, -2, 2) : fallback.posX,
    posY: posYKf.hasTrack ? clamp(posYKf.value, -2, 2) : fallback.posY,
    rotation: rotKf.hasTrack ? clamp(rotKf.value, -360, 360) : fallback.rotation,
    cropTop: clamp(tr?.crop_top ?? 0, 0, 0.9),
    cropBottom: clamp(tr?.crop_bottom ?? 0, 0, 0.9),
    cropLeft: clamp(tr?.crop_left ?? 0, 0, 0.9),
    cropRight: clamp(tr?.crop_right ?? 0, 0, 0.9),
  };
}

export function evaluateClipOpacity(
  clip: Pick<
    Clip,
    | "duration_ms"
    | "opacity"
    | "fade_in_ms"
    | "fade_out_ms"
    | "fade_in_curve"
    | "fade_out_curve"
    | "keyframes"
  >,
  offsetMs: number
): number {
  const staticOpacity = clamp(clip.opacity ?? 1, 0, 1);
  const opacityKf = evaluateKeyframeProperty(clip.keyframes, "opacity", offsetMs, staticOpacity);
  const baseOpacity = clamp(opacityKf.value, 0, 1);
  return clamp(baseOpacity * computeClipFadeAlpha(clip, offsetMs), 0, 1);
}

export function evaluateSpeedMultiplier(
  clip: Pick<Clip, "speed" | "speed_ramp" | "duration_ms">,
  offsetMs: number
): number {
  const base = clip.speed && clip.speed > 0 ? clamp(clip.speed, 0.1, 16) : 1;
  const ramp = clip.speed_ramp;
  const pts = ramp?.points ?? [];
  if (pts.length === 0) return base;
  if (pts.length === 1) return clamp(pts[0].speed, 0.1, 16);
  const ratio = clip.duration_ms > 0 ? clamp(offsetMs / clip.duration_ms, 0, 1) : 0;
  if (ratio <= pts[0].time_ratio) return clamp(pts[0].speed, 0.1, 16);
  const last = pts[pts.length - 1];
  if (ratio >= last.time_ratio) return clamp(last.speed, 0.1, 16);
  for (let i = 1; i < pts.length; i++) {
    const p0 = pts[i - 1];
    const p1 = pts[i];
    if (ratio <= p1.time_ratio) {
      const span = p1.time_ratio - p0.time_ratio;
      if (span <= 1e-6) return clamp(p1.speed, 0.1, 16);
      let u = (ratio - p0.time_ratio) / span;
      if (!ramp?.ease || ramp.ease === "smooth") {
        u = u * u * (3 - 2 * u);
      }
      return clamp(p0.speed + (p1.speed - p0.speed) * u, 0.1, 16);
    }
  }
  return base;
}

export function mapTimelineOffsetToSourceMs(
  clip: Pick<
    Clip,
    "freeze" | "reversed" | "duration_ms" | "source_start_ms" | "speed" | "speed_ramp"
  >,
  clipTimeMs: number
): number {
  const srcStart = clip.source_start_ms ?? 0;
  if (clip.freeze || clip.duration_ms <= 0) {
    return srcStart;
  }
  let t = clamp(clipTimeMs, 0, clip.duration_ms);
  if (clip.reversed) {
    t = clip.duration_ms - t;
  }
  const pts = clip.speed_ramp?.points ?? [];
  if (pts.length === 0) {
    const spd = clip.speed && clip.speed > 0 ? clamp(clip.speed, 0.1, 16) : 1;
    return srcStart + Math.round(t * spd);
  }
  const steps = 16;
  const dt = t / steps;
  let acc = 0;
  for (let i = 0; i < steps; i++) {
    const midTime = ((i + 0.5) / steps) * t;
    acc += evaluateSpeedMultiplier(clip, midTime) * dt;
  }
  return srcStart + Math.round(acc);
}

export function resolveActiveCaptionAtTime(
  captions: CaptionTrack | undefined,
  timeMs: number
): ActiveCaptionFrame | null {
  if (!captions?.enabled || !captions.blocks || captions.blocks.length === 0) {
    return null;
  }
  const block = captions.blocks.find((b) => timeMs >= b.start_ms && timeMs < b.end_ms);
  if (!block) return null;
  const words = block.words ?? [];
  const activeWordIndex = words.findIndex((w) => timeMs >= w.start_ms && timeMs < w.end_ms);
  const style: Required<CaptionStyle> = {
    font_family: captions.style?.font_family || "Inter, system-ui, sans-serif",
    font_size:
      captions.style?.font_size && captions.style.font_size > 0 ? captions.style.font_size : 42,
    color: captions.style?.color || "#FFFFFF",
    highlight_color: captions.style?.highlight_color || "#FACC15",
    bg_color: captions.style?.bg_color || "#111827",
    pos_y:
      captions.style?.pos_y && captions.style.pos_y > 0
        ? clamp(captions.style.pos_y, 0.05, 0.95)
        : 0.84,
  };
  return { block, activeWordIndex, style };
}
