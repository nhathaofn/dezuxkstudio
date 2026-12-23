import type { EditorTransitionKind, TextStyle } from "../../../contracts/generated";
import type { ActiveCaptionFrame, EffectiveTransform, ResolvedColorGrade } from "../core/looks";
import type { ParsedCubeLUT } from "./cubeLutParser";

export interface PreviewTransitionLayer {
  kind: EditorTransitionKind;
  progress: number;
  fromSource?: Exclude<CanvasImageSource, SVGImageElement> | null;
  fromWidth?: number;
  fromHeight?: number;
  fromTransform?: EffectiveTransform;
  fromGrade?: ResolvedColorGrade;
  fromLut3D?: ParsedCubeLUT | null;
}

export interface PreviewLayer {
  kind: "video" | "image" | "solid" | "text" | "caption";
  source?: Exclude<CanvasImageSource, SVGImageElement> | null;
  sourceWidth?: number;
  sourceHeight?: number;
  opacity: number;
  solidColor?: string;
  textStyle?: TextStyle | null;
  caption?: ActiveCaptionFrame | null;
  grade?: ResolvedColorGrade;
  lut3D?: ParsedCubeLUT | null;
  transform?: EffectiveTransform;
  transition?: PreviewTransitionLayer;
}

export interface PreviewRenderer {
  readonly mode: "webgl2" | "canvas2d";
  resize(width: number, height: number): void;
  render(layers: PreviewLayer[]): void;
  clearLutCache?(): void;
  dispose(): void;
}

export function drawTextLayer2D(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  style: TextStyle,
  opacity: number
): void {
  const text = style.text?.trim();
  if (!text || width <= 0 || height <= 0) return;

  ctx.save();
  ctx.globalAlpha = Math.max(0, Math.min(1, opacity));

  const pxSize = Math.max(12, Math.round(((style.font_size || 42) / 1080) * height));
  const fontWeight = style.bold ? "700" : "400";
  const fontFamily = style.font_family?.trim() || "Inter, system-ui, sans-serif";
  ctx.font = `${fontWeight} ${pxSize}px ${fontFamily}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";

  const pxNorm = (style.pos_x ?? 0.5) * width;
  const pyNorm = (style.pos_y ?? 0.85) * height;

  const lines = text.split("\n");
  const lineH = pxSize * 1.25;
  const padX = Math.round(pxSize * 0.45);
  const padY = Math.round(pxSize * 0.25);
  const maxW = Math.max(...lines.map((l) => ctx.measureText(l).width), 40);
  const blockW = maxW + padX * 2;
  const blockH = lines.length * lineH + padY * 2;

  if (style.bg_color) {
    ctx.save();
    ctx.fillStyle = style.bg_color;
    ctx.globalAlpha = Math.max(0, Math.min(1, opacity * 0.72));
    const rx = pxNorm - blockW / 2;
    const ry = pyNorm - blockH / 2;
    ctx.fillRect(rx, ry, blockW, blockH);
    ctx.restore();
  }

  ctx.fillStyle = style.color || "#ffffff";
  ctx.strokeStyle = "#000000";
  ctx.lineWidth = Math.max(2, pxSize * 0.08);
  const startY = pyNorm - ((lines.length - 1) * lineH) / 2;
  lines.forEach((line, i) => {
    const y = startY + i * lineH;
    ctx.strokeText(line, pxNorm, y);
    ctx.fillText(line, pxNorm, y);
  });

  ctx.restore();
}

export function drawCaptionLayer2D(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  caption: ActiveCaptionFrame,
  opacity = 1
): void {
  const { block, activeWordIndex, style } = caption;
  const words = block.words ?? [];
  const rawText = block.text?.trim();
  if ((!rawText && words.length === 0) || width <= 0 || height <= 0) return;

  ctx.save();
  ctx.globalAlpha = Math.max(0, Math.min(1, opacity));

  const pxSize = Math.max(14, Math.round(((style.font_size || 42) / 1080) * height));
  ctx.font = `700 ${pxSize}px ${style.font_family || "Inter, system-ui, sans-serif"}`;
  ctx.textBaseline = "middle";

  const centerX = width * 0.5;
  const centerY = (style.pos_y ?? 0.84) * height;
  const padX = Math.round(pxSize * 0.55);
  const padY = Math.round(pxSize * 0.3);

  const tokens =
    words.length > 0
      ? words.map((w, i) => ({ text: w.text, active: i === activeWordIndex }))
      : [{ text: rawText || "", active: false }];

  const spaceW = ctx.measureText(" ").width;
  const tokenWidths = tokens.map((tok) => ctx.measureText(tok.text).width);
  const totalW =
    tokenWidths.reduce((sum, w) => sum + w, 0) + Math.max(0, tokens.length - 1) * spaceW;

  const pillW = totalW + padX * 2;
  const pillH = pxSize * 1.3 + padY * 2;
  const rx = centerX - pillW / 2;
  const ry = centerY - pillH / 2;

  if (style.bg_color) {
    ctx.save();
    ctx.fillStyle = style.bg_color;
    ctx.globalAlpha = Math.max(0, Math.min(1, opacity * 0.78));
    if (typeof ctx.roundRect === "function") {
      ctx.beginPath();
      ctx.roundRect(rx, ry, pillW, pillH, Math.round(pxSize * 0.28));
      ctx.fill();
    } else {
      ctx.fillRect(rx, ry, pillW, pillH);
    }
    ctx.restore();
  }

  ctx.textAlign = "left";
  ctx.strokeStyle = "#000000";
  ctx.lineWidth = Math.max(2, pxSize * 0.09);

  let cursorX = centerX - totalW / 2;
  tokens.forEach((tok, i) => {
    ctx.fillStyle = tok.active ? style.highlight_color || "#FACC15" : style.color || "#FFFFFF";
    ctx.strokeText(tok.text, cursorX, centerY);
    ctx.fillText(tok.text, cursorX, centerY);
    cursorX += tokenWidths[i] + spaceW;
  });

  ctx.restore();
}

export function drawLayerAspectFit2D(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  source: CanvasImageSource,
  srcW: number,
  srcH: number,
  opacity: number,
  transform?: EffectiveTransform
): void {
  if (width <= 0 || height <= 0 || srcW <= 0 || srcH <= 0) return;

  const cropL = transform?.cropLeft ?? 0;
  const cropR = transform?.cropRight ?? 0;
  const cropT = transform?.cropTop ?? 0;
  const cropB = transform?.cropBottom ?? 0;
  const cw = Math.max(0.05, 1 - cropL - cropR);
  const ch = Math.max(0.05, 1 - cropT - cropB);
  const sx = cropL * srcW;
  const sy = cropT * srcH;
  const sw = cw * srcW;
  const sh = ch * srcH;

  const baseScale = Math.min(width / sw, height / sh);
  const drawW = sw * baseScale;
  const drawH = sh * baseScale;

  ctx.save();
  ctx.globalAlpha = Math.max(0, Math.min(1, opacity));
  const trScale = transform?.scale ?? 1;
  const tx = (transform?.posX ?? 0) * (width * 0.5);
  const ty = (transform?.posY ?? 0) * (height * 0.5);
  const rotRad = ((transform?.rotation ?? 0) * Math.PI) / 180;

  ctx.translate(width / 2 + tx, height / 2 + ty);
  if (rotRad !== 0) ctx.rotate(rotRad);
  if (trScale !== 1) ctx.scale(trScale, trScale);

  ctx.drawImage(source, sx, sy, sw, sh, -drawW / 2, -drawH / 2, drawW, drawH);
  ctx.restore();
}
