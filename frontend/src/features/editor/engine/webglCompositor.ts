import { appConfig } from "../../../config/appConfig";
import type { EffectiveTransform, ResolvedColorGrade } from "../core/looks";
import type { ParsedCubeLUT } from "./cubeLutParser";
import {
  drawCaptionLayer2D,
  drawLayerAspectFit2D,
  drawTextLayer2D,
  type PreviewLayer,
  type PreviewRenderer,
} from "./previewRenderer";

export interface PreviewRendererOptions {
  preferred?: "auto" | "webgl2" | "canvas2d";
  onContextLost?: () => void;
}

function cssFilterFromGrade(grade?: ResolvedColorGrade): string {
  if (!grade) return "none";
  const parts: string[] = [];
  if (Math.abs(grade.exposure) > 0.01) {
    parts.push(`brightness(${Math.max(0.1, Math.pow(2, grade.exposure)).toFixed(3)})`);
  }
  if (Math.abs(grade.contrast) > 0.01) {
    parts.push(`contrast(${Math.max(0.1, 1 + grade.contrast).toFixed(3)})`);
  }
  if (Math.abs(grade.saturation) > 0.01) {
    parts.push(`saturate(${Math.max(0, 1 + grade.saturation).toFixed(3)})`);
  }
  return parts.length > 0 ? parts.join(" ") : "none";
}

function transitionKindToInt(kind?: string): number {
  switch (kind) {
    case "dissolve":
      return 1;
    case "dip_black":
      return 2;
    case "dip_white":
      return 3;
    case "wipe_left":
      return 4;
    case "wipe_right":
      return 5;
    default:
      return 0;
  }
}

function drawSolidLayer2D(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  solidColor: string,
  opacity: number,
  transform?: EffectiveTransform
): void {
  if (width <= 0 || height <= 0) return;
  const cropL = transform?.cropLeft ?? 0;
  const cropR = transform?.cropRight ?? 0;
  const cropT = transform?.cropTop ?? 0;
  const cropB = transform?.cropBottom ?? 0;
  const cw = Math.max(0.05, 1 - cropL - cropR);
  const ch = Math.max(0.05, 1 - cropT - cropB);
  const sw = cw * width;
  const sh = ch * height;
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

  ctx.fillStyle = solidColor || "#000000";
  ctx.fillRect(-drawW / 2, -drawH / 2, drawW, drawH);
  ctx.restore();
}

function drawVisualLayer2D(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  layer: PreviewLayer,
  opacity: number
): void {
  ctx.save();
  if ("filter" in ctx) {
    ctx.filter = cssFilterFromGrade(layer.grade);
  }
  if (layer.kind === "solid") {
    drawSolidLayer2D(ctx, width, height, layer.solidColor || "#000000", opacity, layer.transform);
  } else if (layer.source && layer.sourceWidth && layer.sourceHeight) {
    drawLayerAspectFit2D(
      ctx,
      width,
      height,
      layer.source,
      layer.sourceWidth,
      layer.sourceHeight,
      opacity,
      layer.transform
    );
  }
  ctx.restore();
}

export class Canvas2DFallbackRenderer implements PreviewRenderer {
  readonly mode = "canvas2d" as const;
  private canvas: HTMLCanvasElement;
  private ctx: CanvasRenderingContext2D | null;
  private width = 1280;
  private height = 720;

  constructor(canvas: HTMLCanvasElement) {
    this.canvas = canvas;
    this.ctx = typeof canvas.getContext === "function" ? canvas.getContext("2d") : null;
  }

  resize(width: number, height: number): void {
    const w = Math.max(2, Math.round(width));
    const h = Math.max(2, Math.round(height));
    this.width = w;
    this.height = h;
    if (this.canvas.width !== w) this.canvas.width = w;
    if (this.canvas.height !== h) this.canvas.height = h;
  }

  render(layers: PreviewLayer[]): void {
    const ctx = this.ctx;
    if (!ctx) return;
    ctx.save();
    ctx.fillStyle = "#07080c";
    ctx.fillRect(0, 0, this.width, this.height);

    for (const layer of layers) {
      const opacity = Math.max(0, Math.min(1, layer.opacity));
      if (opacity <= 0.001) continue;

      if (layer.kind === "text" && layer.textStyle) {
        drawTextLayer2D(ctx, this.width, this.height, layer.textStyle, opacity);
      } else if (layer.kind === "caption" && layer.caption) {
        drawCaptionLayer2D(ctx, this.width, this.height, layer.caption, opacity);
      } else if (
        layer.kind === "solid" ||
        (layer.source && layer.sourceWidth && layer.sourceHeight)
      ) {
        const trans = layer.transition;
        const p = trans ? Math.max(0, Math.min(1, trans.progress)) : 1;
        if (trans && p < 0.999) {
          this.renderTransition2D(ctx, layer, opacity, trans.kind, p);
        } else {
          drawVisualLayer2D(ctx, this.width, this.height, layer, opacity);
        }
      }
    }
    ctx.restore();
  }

  private renderTransition2D(
    ctx: CanvasRenderingContext2D,
    layer: PreviewLayer,
    opacity: number,
    kind: string,
    p: number
  ): void {
    const trans = layer.transition!;
    if (layer.kind !== "solid" && (!layer.source || !layer.sourceWidth || !layer.sourceHeight)) {
      return;
    }

    if (kind === "dip_black" || kind === "dip_white") {
      const mid = 0.5;
      if (p < mid && trans.fromSource && trans.fromWidth && trans.fromHeight) {
        drawLayerAspectFit2D(
          ctx,
          this.width,
          this.height,
          trans.fromSource,
          trans.fromWidth,
          trans.fromHeight,
          opacity * (1 - p / mid),
          trans.fromTransform
        );
      } else if (p >= mid) {
        drawVisualLayer2D(ctx, this.width, this.height, layer, opacity * ((p - mid) / mid));
      }
      if (kind === "dip_white") {
        ctx.save();
        ctx.fillStyle = "#ffffff";
        ctx.globalAlpha = opacity * (1 - Math.abs(p - mid) / mid);
        ctx.fillRect(0, 0, this.width, this.height);
        ctx.restore();
      }
      return;
    }

    if (trans.fromSource && trans.fromWidth && trans.fromHeight) {
      drawLayerAspectFit2D(
        ctx,
        this.width,
        this.height,
        trans.fromSource,
        trans.fromWidth,
        trans.fromHeight,
        kind === "dissolve" ? opacity * (1 - p) : opacity,
        trans.fromTransform
      );
    }

    ctx.save();
    if (kind === "wipe_left") {
      ctx.beginPath();
      ctx.rect(this.width * (1 - p), 0, this.width * p, this.height);
      ctx.clip();
    } else if (kind === "wipe_right") {
      ctx.beginPath();
      ctx.rect(0, 0, this.width * p, this.height);
      ctx.clip();
    }
    drawVisualLayer2D(
      ctx,
      this.width,
      this.height,
      layer,
      kind === "dissolve" ? opacity * p : opacity
    );
    ctx.restore();
  }

  dispose(): void {
    this.canvas.width = 0;
    this.canvas.height = 0;
    this.ctx = null;
  }
}

// Draw the outgoing clip in its own geometry and colour space. The incoming
// shader then reveals it through alpha or the uncovered part of a wipe.
function transitionLayers(layers: PreviewLayer[]): PreviewLayer[] {
  if (!layers.some((l) => l.transition?.fromTransform)) return layers;
  return layers.flatMap((layer): PreviewLayer[] => {
    const t = layer.transition;
    if (!t?.fromTransform || !t.fromSource || !t.fromWidth || !t.fromHeight) return [layer];
    const p = Math.min(1, Math.max(0, t.progress));
    const outgoing: PreviewLayer = {
      kind: "video",
      source: t.fromSource,
      sourceWidth: t.fromWidth,
      sourceHeight: t.fromHeight,
      transform: t.fromTransform,
      grade: t.fromGrade,
      lut3D: t.fromLut3D,
      opacity: layer.opacity,
    };
    if (t.kind === "dissolve")
      return [outgoing, { ...layer, transition: undefined, opacity: layer.opacity * p }];
    if (t.kind === "dip_black" || t.kind === "dip_white") {
      const solid: PreviewLayer = {
        kind: "solid",
        solidColor: t.kind === "dip_white" ? "#ffffff" : "#000000",
        opacity: layer.opacity,
      };
      return p < 0.5
        ? [outgoing, { ...solid, opacity: layer.opacity * p * 2 }]
        : [solid, { ...layer, transition: undefined, opacity: layer.opacity * (p * 2 - 1) }];
    }
    return [outgoing, { ...layer, transition: { ...t, fromSource: null } }];
  });
}

const VERT_SRC = `#version 300 es
in vec2 a_pos;
in vec2 a_uv;
uniform vec2 u_fitScale;
uniform float u_aspect;
uniform float u_zoomScale;
uniform vec2 u_posOffset;
uniform float u_rotationRad;
out vec2 v_uv;
out vec2 v_screenUv;
void main() {
  vec2 p = a_pos * u_fitScale * u_zoomScale;
  float c = cos(u_rotationRad);
  float s = sin(u_rotationRad);
  vec2 aspectPos = vec2(p.x * u_aspect, p.y);
  vec2 rotPos = vec2(aspectPos.x * c - aspectPos.y * s, aspectPos.x * s + aspectPos.y * c);
  vec2 finalPos = vec2(rotPos.x / max(0.001, u_aspect), rotPos.y) + vec2(u_posOffset.x, -u_posOffset.y);
  gl_Position = vec4(finalPos, 0.0, 1.0);
  v_uv = a_uv;
  v_screenUv = finalPos * 0.5 + 0.5;
}`;

const FRAG_SRC = `#version 300 es
precision highp float;
precision highp sampler3D;
uniform sampler2D u_tex;
uniform sampler2D u_fromTex;
uniform sampler3D u_lutTex;
uniform int u_isSolid;
uniform vec3 u_solidColor;
uniform float u_opacity;
uniform vec4 u_crop;
uniform float u_exposure;
uniform float u_contrast;
uniform float u_temperature;
uniform float u_tint;
uniform float u_saturation;
uniform float u_highlights;
uniform float u_shadows;
uniform int u_hasLut;
uniform float u_lutIntensity;
uniform float u_lutSize;
uniform vec3 u_lutMin;
uniform vec3 u_lutMax;
uniform int u_transKind;
uniform float u_transProgress;
uniform int u_hasFromTex;
in vec2 v_uv;
in vec2 v_screenUv;
out vec4 outColor;

vec3 applyGrade(vec3 c) {
  c *= pow(2.0, u_exposure);
  c.r += u_temperature * 0.14;
  c.b -= u_temperature * 0.14;
  c.g -= u_tint * 0.10;
  c = (c - 0.5) * (1.0 + u_contrast) + 0.5;
  float lum = dot(clamp(c, 0.0, 1.0), vec3(0.2126, 0.7152, 0.0722));
  float hiMask = smoothstep(0.5, 1.0, lum);
  float shMask = 1.0 - smoothstep(0.0, 0.5, lum);
  c += u_highlights * 0.25 * hiMask;
  c += u_shadows * 0.25 * shMask;
  lum = dot(c, vec3(0.2126, 0.7152, 0.0722));
  c = mix(vec3(lum), c, max(0.0, 1.0 + u_saturation));
  c = clamp(c, 0.0, 1.0);
  if (u_hasLut == 1 && u_lutIntensity > 0.001 && u_lutSize >= 2.0) {
    vec3 norm = clamp((c - u_lutMin) / max(u_lutMax - u_lutMin, vec3(0.0001)), 0.0, 1.0);
    vec3 lutCoord = (norm * (u_lutSize - 1.0) + 0.5) / u_lutSize;
    vec3 lutCol = texture(u_lutTex, lutCoord).rgb;
    c = mix(c, lutCol, u_lutIntensity);
  }
  return c;
}

void main() {
  vec4 cur;
  if (u_isSolid == 1) {
    cur = vec4(applyGrade(u_solidColor), 1.0);
  } else {
    float cw = max(0.05, 1.0 - u_crop.x - u_crop.z);
    float ch = max(0.05, 1.0 - u_crop.y - u_crop.w);
    vec2 uv = vec2(u_crop.x + v_uv.x * cw, u_crop.y + v_uv.y * ch);
    cur = texture(u_tex, uv);
    cur.rgb = applyGrade(cur.rgb);
  }

  if (u_transKind > 0) {
    float p = clamp(u_transProgress, 0.0, 1.0);
    vec4 fromCol = u_hasFromTex == 1 ? texture(u_fromTex, v_uv) : vec4(0.0, 0.0, 0.0, cur.a);
    if (u_transKind == 1) {
      cur = mix(fromCol, cur, p);
    } else if (u_transKind == 2) {
      vec3 dip = p < 0.5 ? mix(fromCol.rgb, vec3(0.0), p * 2.0) : mix(vec3(0.0), cur.rgb, (p - 0.5) * 2.0);
      cur = vec4(dip, cur.a);
    } else if (u_transKind == 3) {
      vec3 dip = p < 0.5 ? mix(fromCol.rgb, vec3(1.0), p * 2.0) : mix(vec3(1.0), cur.rgb, (p - 0.5) * 2.0);
      cur = vec4(dip, cur.a);
    } else if (u_transKind == 4) {
      if(v_screenUv.x < (1.0 - p)) { if(u_hasFromTex == 0) discard; cur = fromCol; }
    } else if (u_transKind == 5) {
      if(v_screenUv.x > p) { if(u_hasFromTex == 0) discard; cur = fromCol; }
    }
  }
  outColor = vec4(cur.rgb, cur.a * u_opacity);
}`;

function parseHexRGB(hex: string): [number, number, number] {
  const clean = hex.replace("#", "").trim();
  if (clean.length === 3) {
    const r = Number.parseInt(clean[0] + clean[0], 16) || 0;
    const g = Number.parseInt(clean[1] + clean[1], 16) || 0;
    const b = Number.parseInt(clean[2] + clean[2], 16) || 0;
    return [r / 255, g / 255, b / 255];
  }
  if (clean.length === 6) {
    const r = Number.parseInt(clean.slice(0, 2), 16) || 0;
    const g = Number.parseInt(clean.slice(2, 4), 16) || 0;
    const b = Number.parseInt(clean.slice(4, 6), 16) || 0;
    return [r / 255, g / 255, b / 255];
  }
  return [0, 0, 0];
}

export class WebGL2Renderer implements PreviewRenderer {
  get mode(): "webgl2" | "canvas2d" {
    return this.contextLost ? "canvas2d" : "webgl2";
  }
  private canvas: HTMLCanvasElement;
  private gl: WebGL2RenderingContext;
  private onContextLostCallback?: () => void;
  private program: WebGLProgram | null = null;
  private vao: WebGLVertexArrayObject | null = null;
  private vbo: WebGLBuffer | null = null;
  private tex: WebGLTexture | null = null;
  private fromTex: WebGLTexture | null = null;
  private dummyLutTex: WebGLTexture | null = null;
  private lutTextures = new Map<ParsedCubeLUT, WebGLTexture>();
  private textCanvas: HTMLCanvasElement | null = null;
  private overlays: { key: string; texture: WebGLTexture; width: number; height: number }[] = [];
  private clearOverlays(keep = 0) {
    for (const slot of this.overlays.splice(keep))
      if (!this.contextLost) this.gl.deleteTexture(slot.texture);
  }
  private lastVideo: HTMLVideoElement | null = null;
  private frameHandle: number | null = null;
  private uploadedAt = 0;
  private forgetVideo() {
    if (this.frameHandle !== null) this.lastVideo?.cancelVideoFrameCallback?.(this.frameHandle);
    this.lastVideo = null;
    this.frameHandle = null;
  }
  private texW = 0;
  private texH = 0;
  private fromTexW = 0;
  private fromTexH = 0;
  private contextLost = false;
  private width = 1280;
  private height = 720;

  private uFitScale: WebGLUniformLocation | null = null;
  private uAspect: WebGLUniformLocation | null = null;
  private uZoomScale: WebGLUniformLocation | null = null;
  private uPosOffset: WebGLUniformLocation | null = null;
  private uRotationRad: WebGLUniformLocation | null = null;
  private uTex: WebGLUniformLocation | null = null;
  private uFromTex: WebGLUniformLocation | null = null;
  private uLutTex: WebGLUniformLocation | null = null;
  private uIsSolid: WebGLUniformLocation | null = null;
  private uSolidColor: WebGLUniformLocation | null = null;
  private uOpacity: WebGLUniformLocation | null = null;
  private uCrop: WebGLUniformLocation | null = null;
  private uExposure: WebGLUniformLocation | null = null;
  private uContrast: WebGLUniformLocation | null = null;
  private uTemperature: WebGLUniformLocation | null = null;
  private uTint: WebGLUniformLocation | null = null;
  private uSaturation: WebGLUniformLocation | null = null;
  private uHighlights: WebGLUniformLocation | null = null;
  private uShadows: WebGLUniformLocation | null = null;
  private uHasLut: WebGLUniformLocation | null = null;
  private uLutIntensity: WebGLUniformLocation | null = null;
  private uLutSize: WebGLUniformLocation | null = null;
  private uLutMin: WebGLUniformLocation | null = null;
  private uLutMax: WebGLUniformLocation | null = null;
  private uTransKind: WebGLUniformLocation | null = null;
  private uTransProgress: WebGLUniformLocation | null = null;
  private uHasFromTex: WebGLUniformLocation | null = null;

  private onContextLost = (e: Event) => {
    e.preventDefault();
    this.contextLost = true;
    this.lutTextures.clear();
    this.onContextLostCallback?.();
  };

  private onContextRestored = () => {
    this.contextLost = false;
    this.lutTextures.clear();
    try {
      this.initGLResources();
    } catch {
      this.contextLost = true;
      this.onContextLostCallback?.();
    }
  };

  constructor(
    canvas: HTMLCanvasElement,
    gl: WebGL2RenderingContext,
    options?: Pick<PreviewRendererOptions, "onContextLost"> | (() => void)
  ) {
    this.canvas = canvas;
    this.gl = gl;
    this.onContextLostCallback = typeof options === "function" ? options : options?.onContextLost;
    try {
      this.initGLResources();
    } catch (err) {
      this.dispose();
      throw err;
    }
    canvas.addEventListener("webglcontextlost", this.onContextLost);
    canvas.addEventListener("webglcontextrestored", this.onContextRestored);
  }

  private initGLResources(): void {
    const gl = this.gl;
    const vs = compileShader(gl, gl.VERTEX_SHADER, VERT_SRC);
    let fs: WebGLShader | undefined;
    let prog: WebGLProgram | null = null;
    try {
      fs = compileShader(gl, gl.FRAGMENT_SHADER, FRAG_SRC);
      prog = gl.createProgram();
      if (!prog) throw new Error("Failed to create WebGL2 program");
      gl.attachShader(prog, vs);
      gl.attachShader(prog, fs);
      gl.linkProgram(prog);
    } catch (err) {
      if (prog) gl.deleteProgram(prog);
      throw err;
    } finally {
      gl.deleteShader(vs);
      if (fs) gl.deleteShader(fs);
    }
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      const msg = gl.getProgramInfoLog(prog) || "WebGL2 link failed";
      gl.deleteProgram(prog);
      throw new Error(msg);
    }
    this.program = prog;

    const verts = new Float32Array([-1, -1, 0, 1, 1, -1, 1, 1, -1, 1, 0, 0, 1, 1, 1, 0]);
    this.vao = gl.createVertexArray();
    this.vbo = gl.createBuffer();
    gl.bindVertexArray(this.vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, this.vbo);
    gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);

    const aPos = gl.getAttribLocation(prog, "a_pos");
    const aUv = gl.getAttribLocation(prog, "a_uv");
    gl.enableVertexAttribArray(aPos);
    gl.vertexAttribPointer(aPos, 2, gl.FLOAT, false, 16, 0);
    gl.enableVertexAttribArray(aUv);
    gl.vertexAttribPointer(aUv, 2, gl.FLOAT, false, 16, 8);
    gl.bindVertexArray(null);

    this.tex = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.tex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);

    this.fromTex = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.fromTex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texImage2D(
      gl.TEXTURE_2D,
      0,
      gl.RGBA,
      1,
      1,
      0,
      gl.RGBA,
      gl.UNSIGNED_BYTE,
      new Uint8Array([0, 0, 0, 255])
    );
    this.forgetVideo();
    this.texW = 0;
    this.texH = 0;
    this.fromTexW = 1;
    this.fromTexH = 1;
    this.overlays = [];

    if (gl.TEXTURE_3D && typeof gl.texImage3D === "function") {
      this.dummyLutTex = gl.createTexture();
      gl.bindTexture(gl.TEXTURE_3D, this.dummyLutTex);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_R, gl.CLAMP_TO_EDGE);
      gl.texImage3D(
        gl.TEXTURE_3D,
        0,
        gl.RGBA,
        1,
        1,
        1,
        0,
        gl.RGBA,
        gl.UNSIGNED_BYTE,
        new Uint8Array([128, 128, 128, 255])
      );
    } else {
      this.dummyLutTex = null;
    }

    this.uFitScale = gl.getUniformLocation(prog, "u_fitScale");
    this.uAspect = gl.getUniformLocation(prog, "u_aspect");
    this.uZoomScale = gl.getUniformLocation(prog, "u_zoomScale");
    this.uPosOffset = gl.getUniformLocation(prog, "u_posOffset");
    this.uRotationRad = gl.getUniformLocation(prog, "u_rotationRad");
    this.uTex = gl.getUniformLocation(prog, "u_tex");
    this.uFromTex = gl.getUniformLocation(prog, "u_fromTex");
    this.uLutTex = gl.getUniformLocation(prog, "u_lutTex");
    this.uIsSolid = gl.getUniformLocation(prog, "u_isSolid");
    this.uSolidColor = gl.getUniformLocation(prog, "u_solidColor");
    this.uOpacity = gl.getUniformLocation(prog, "u_opacity");
    this.uCrop = gl.getUniformLocation(prog, "u_crop");
    this.uExposure = gl.getUniformLocation(prog, "u_exposure");
    this.uContrast = gl.getUniformLocation(prog, "u_contrast");
    this.uTemperature = gl.getUniformLocation(prog, "u_temperature");
    this.uTint = gl.getUniformLocation(prog, "u_tint");
    this.uSaturation = gl.getUniformLocation(prog, "u_saturation");
    this.uHighlights = gl.getUniformLocation(prog, "u_highlights");
    this.uShadows = gl.getUniformLocation(prog, "u_shadows");
    this.uHasLut = gl.getUniformLocation(prog, "u_hasLut");
    this.uLutIntensity = gl.getUniformLocation(prog, "u_lutIntensity");
    this.uLutSize = gl.getUniformLocation(prog, "u_lutSize");
    this.uLutMin = gl.getUniformLocation(prog, "u_lutMin");
    this.uLutMax = gl.getUniformLocation(prog, "u_lutMax");
    this.uTransKind = gl.getUniformLocation(prog, "u_transKind");
    this.uTransProgress = gl.getUniformLocation(prog, "u_transProgress");
    this.uHasFromTex = gl.getUniformLocation(prog, "u_hasFromTex");
  }

  resize(width: number, height: number): void {
    const w = Math.max(2, Math.round(width));
    const h = Math.max(2, Math.round(height));
    this.width = w;
    this.height = h;
    if (this.canvas.width !== w) this.canvas.width = w;
    if (this.canvas.height !== h) this.canvas.height = h;
  }

  clearLutCache(): void {
    if (!this.contextLost && !this.gl.isContextLost?.()) {
      for (const tex3d of this.lutTextures.values()) {
        this.gl.deleteTexture(tex3d);
      }
    }
    this.lutTextures.clear();
  }

  private getOrUploadLutTexture(lut: ParsedCubeLUT): WebGLTexture | null {
    const cached = this.lutTextures.get(lut);
    if (cached) {
      this.lutTextures.delete(lut);
      this.lutTextures.set(lut, cached);
      return cached;
    }
    const gl = this.gl;
    if (!gl.TEXTURE_3D || typeof gl.texImage3D !== "function") return null;

    const maxEntries = Math.max(1, appConfig.editor.lutCacheMaxEntries);
    while (this.lutTextures.size >= maxEntries) {
      const oldest = this.lutTextures.entries().next();
      if (oldest.done) break;
      const [oldestKey, oldestTex] = oldest.value;
      this.lutTextures.delete(oldestKey);
      gl.deleteTexture(oldestTex);
    }

    const tex3d = gl.createTexture();
    if (!tex3d) return null;
    gl.bindTexture(gl.TEXTURE_3D, tex3d);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_R, gl.CLAMP_TO_EDGE);
    gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
    gl.texImage3D(
      gl.TEXTURE_3D,
      0,
      gl.RGBA,
      lut.size,
      lut.size,
      lut.size,
      0,
      gl.RGBA,
      gl.UNSIGNED_BYTE,
      lut.data
    );
    this.lutTextures.set(lut, tex3d);
    return tex3d;
  }

  private applyUniformDefaults(
    gl: WebGL2RenderingContext,
    grade?: ResolvedColorGrade,
    transform?: EffectiveTransform,
    lut?: ParsedCubeLUT | null
  ): void {
    gl.uniform1f(this.uAspect, this.width / Math.max(1, this.height));
    gl.uniform1f(this.uZoomScale, transform?.scale ?? 1);
    gl.uniform2f(this.uPosOffset, transform?.posX ?? 0, transform?.posY ?? 0);
    // WebGL clip space has +Y up so positive rotation is CCW; negate to match CW Canvas2D & FFmpeg.
    gl.uniform1f(this.uRotationRad, -((transform?.rotation ?? 0) * Math.PI) / 180);
    gl.uniform4f(
      this.uCrop,
      transform?.cropLeft ?? 0,
      transform?.cropTop ?? 0,
      transform?.cropRight ?? 0,
      transform?.cropBottom ?? 0
    );
    gl.uniform1f(this.uExposure, grade?.exposure ?? 0);
    gl.uniform1f(this.uContrast, grade?.contrast ?? 0);
    gl.uniform1f(this.uTemperature, grade?.temperature ?? 0);
    gl.uniform1f(this.uTint, grade?.tint ?? 0);
    gl.uniform1f(this.uSaturation, grade?.saturation ?? 0);
    gl.uniform1f(this.uHighlights, grade?.highlights ?? 0);
    gl.uniform1f(this.uShadows, grade?.shadows ?? 0);

    gl.activeTexture?.(gl.TEXTURE2);
    if (lut && grade && grade.lutIntensity > 0.001 && gl.TEXTURE_3D) {
      const lutTex = this.getOrUploadLutTexture(lut) ?? this.dummyLutTex;
      if (lutTex) gl.bindTexture(gl.TEXTURE_3D, lutTex);
      gl.uniform1i(this.uHasLut, lutTex ? 1 : 0);
      gl.uniform1f(this.uLutIntensity, grade.lutIntensity);
      gl.uniform1f(this.uLutSize, lut.size);
      gl.uniform3f?.(this.uLutMin, lut.domainMin[0], lut.domainMin[1], lut.domainMin[2]);
      gl.uniform3f?.(this.uLutMax, lut.domainMax[0], lut.domainMax[1], lut.domainMax[2]);
    } else {
      if (this.dummyLutTex && gl.TEXTURE_3D) {
        gl.bindTexture(gl.TEXTURE_3D, this.dummyLutTex);
      }
      gl.uniform1i(this.uHasLut, 0);
      gl.uniform1f(this.uLutIntensity, 0);
      gl.uniform1f(this.uLutSize, 1);
      gl.uniform3f?.(this.uLutMin, 0, 0, 0);
      gl.uniform3f?.(this.uLutMax, 1, 1, 1);
    }
    gl.activeTexture?.(gl.TEXTURE0);
  }

  private configureVisualUniforms(
    gl: WebGL2RenderingContext,
    layer: PreviewLayer,
    srcW: number,
    srcH: number,
    opacity: number,
    isSolid: boolean
  ): void {
    const tr = layer.transform;
    const cropW = Math.max(0.05, 1 - (tr?.cropLeft ?? 0) - (tr?.cropRight ?? 0));
    const cropH = Math.max(0.05, 1 - (tr?.cropTop ?? 0) - (tr?.cropBottom ?? 0));
    const targetAspect = this.width / Math.max(1, this.height);
    const srcAspect = (srcW * cropW) / Math.max(1, srcH * cropH);
    let sx = 1;
    let sy = 1;
    if (srcAspect > targetAspect) {
      sy = targetAspect / srcAspect;
    } else {
      sx = srcAspect / targetAspect;
    }

    gl.uniform1i(this.uIsSolid, isSolid ? 1 : 0);
    gl.uniform2f(this.uFitScale, sx, sy);
    gl.uniform1f(this.uOpacity, opacity);

    const trans = layer.transition;
    const transInt = transitionKindToInt(trans?.kind);
    gl.uniform1i(this.uTransKind, transInt);
    gl.uniform1f(this.uTransProgress, trans ? Math.max(0, Math.min(1, trans.progress)) : 1);
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, this.fromTex);
    if (transInt > 0 && trans?.fromSource) {
      const fw = trans.fromWidth ?? 0;
      const fh = trans.fromHeight ?? 0;
      if (
        fw > 0 &&
        fh > 0 &&
        fw === this.fromTexW &&
        fh === this.fromTexH &&
        typeof gl.texSubImage2D === "function"
      ) {
        gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, trans.fromSource);
      } else {
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, trans.fromSource);
        this.fromTexW = fw;
        this.fromTexH = fh;
      }
      gl.uniform1i(this.uHasFromTex, 1);
    } else {
      gl.uniform1i(this.uHasFromTex, 0);
    }

    this.applyUniformDefaults(gl, layer.grade, tr, layer.lut3D);
  }

  render(layers: PreviewLayer[]): void {
    if (this.contextLost || !this.program) {
      return;
    }
    const gl = this.gl;
    gl.viewport(0, 0, this.width, this.height);
    gl.clearColor(0.027, 0.031, 0.047, 1.0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);

    gl.useProgram(this.program);
    gl.bindVertexArray(this.vao);
    gl.uniform1i(this.uTex, 0);
    gl.uniform1i(this.uFromTex, 1);
    gl.uniform1i(this.uLutTex, 2);

    let overlayIndex = 0;
    for (const layer of transitionLayers(layers)) {
      const opacity = Math.max(0, Math.min(1, layer.opacity));
      if (opacity <= 0.001) continue;

      if (layer.kind === "solid") {
        const [r, g, b] = parseHexRGB(layer.solidColor || "#000000");
        gl.uniform3f?.(this.uSolidColor, r, g, b);
        this.configureVisualUniforms(
          gl,
          layer,
          layer.sourceWidth || this.width,
          layer.sourceHeight || this.height,
          opacity,
          true
        );
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
      } else if (
        (layer.kind === "text" && layer.textStyle) ||
        (layer.kind === "caption" && layer.caption)
      ) {
        if (!this.textCanvas) {
          this.textCanvas = document.createElement("canvas");
        }
        const cap = layer.kind === "caption" ? layer.caption : null;
        const h = this.height;
        const key = JSON.stringify([this.width, this.height, cap ?? layer.textStyle]);
        const index = Math.min(overlayIndex++, 3);
        let slot = this.overlays[index];
        gl.uniform1i(this.uIsSolid, 0);
        gl.uniform2f(this.uFitScale, 1, 1);
        gl.uniform1f(this.uOpacity, opacity);
        gl.uniform1i(this.uTransKind, 0);
        gl.uniform1i(this.uHasFromTex, 0);
        this.applyUniformDefaults(gl);

        gl.activeTexture(gl.TEXTURE0);
        if (!slot) {
          const texture = gl.createTexture();
          if (!texture) continue;
          slot = { texture, key: "", width: 0, height: 0 };
          this.overlays[index] = slot;
          gl.bindTexture(gl.TEXTURE_2D, texture);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
        } else gl.bindTexture(gl.TEXTURE_2D, slot.texture);
        if (slot.key !== key) {
          const canvas = this.textCanvas;
          if (canvas.width !== this.width) canvas.width = this.width;
          if (canvas.height !== h) canvas.height = h;
          const tctx = canvas.getContext("2d");
          if (!tctx) continue;
          tctx.clearRect(0, 0, this.width, h);
          if (cap) {
            tctx.save();

            drawCaptionLayer2D(tctx, this.width, this.height, cap, 1);
            tctx.restore();
          } else if (layer.textStyle)
            drawTextLayer2D(tctx, this.width, this.height, layer.textStyle, 1);
          if (
            slot.width === this.width &&
            slot.height === h &&
            typeof gl.texSubImage2D === "function"
          ) {
            gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, canvas);
          } else {
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, canvas);
            slot.width = this.width;
            slot.height = h;
          }
          slot.key = key;
        }
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
      } else if (layer.source && layer.sourceWidth && layer.sourceHeight) {
        this.configureVisualUniforms(
          gl,
          layer,
          layer.sourceWidth,
          layer.sourceHeight,
          opacity,
          false
        );
        gl.activeTexture(gl.TEXTURE0);
        gl.bindTexture(gl.TEXTURE_2D, this.tex);
        const video = layer.source instanceof HTMLVideoElement ? layer.source : null;
        // Only retain a playing frame until the decoder signals new pixels.
        // Quality counters can stay unchanged across multiple presented frames.
        if (this.lastVideo !== video || video?.paused || video?.seeking) this.forgetVideo();
        if (
          video &&
          this.frameHandle !== null &&
          Math.abs(video.currentTime - this.uploadedAt) < 0.04 &&
          this.texW === layer.sourceWidth &&
          this.texH === layer.sourceHeight
        ) {
          gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
          continue;
        }
        if (
          video &&
          !video.paused &&
          !video.seeking &&
          typeof video.requestVideoFrameCallback === "function"
        ) {
          this.lastVideo = video;
          this.uploadedAt = video.currentTime;
          if (this.frameHandle === null) {
            const handle = video.requestVideoFrameCallback(() => {
              if (this.lastVideo === video && this.frameHandle === handle) this.frameHandle = null;
            });
            this.frameHandle = handle;
          }
        }
        if (
          this.texW === layer.sourceWidth &&
          this.texH === layer.sourceHeight &&
          typeof gl.texSubImage2D === "function"
        ) {
          gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, layer.source);
        } else {
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, layer.source);
          this.texW = layer.sourceWidth;
          this.texH = layer.sourceHeight;
        }
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
      }
    }
    if (!layers.some((l) => l.source === this.lastVideo)) this.forgetVideo();
    this.clearOverlays(overlayIndex);
    gl.bindVertexArray(null);
  }

  dispose(): void {
    this.canvas.width = 0;
    this.canvas.height = 0;
    this.canvas.removeEventListener("webglcontextlost", this.onContextLost);
    this.canvas.removeEventListener("webglcontextrestored", this.onContextRestored);
    if (this.textCanvas) {
      this.textCanvas.width = 0;
      this.textCanvas.height = 0;
      this.textCanvas = null;
    }
    const gl = this.gl;
    if (this.tex) {
      gl.deleteTexture(this.tex);
      this.tex = null;
    }
    this.clearOverlays();
    if (this.fromTex) {
      gl.deleteTexture(this.fromTex);
      this.fromTex = null;
    }
    if (this.dummyLutTex) {
      gl.deleteTexture(this.dummyLutTex);
      this.dummyLutTex = null;
    }
    for (const tex3d of this.lutTextures.values()) {
      gl.deleteTexture(tex3d);
    }
    this.lutTextures.clear();
    if (this.vbo) {
      gl.deleteBuffer(this.vbo);
      this.vbo = null;
    }
    if (this.vao) {
      gl.deleteVertexArray(this.vao);
      this.vao = null;
    }
    if (this.program) {
      gl.deleteProgram(this.program);
      this.program = null;
    }

    this.forgetVideo();
    this.texW = 0;
    this.texH = 0;
    this.fromTexW = 0;
    this.fromTexH = 0;
  }
}

function compileShader(gl: WebGL2RenderingContext, type: number, src: string): WebGLShader {
  const sh = gl.createShader(type);
  if (!sh) throw new Error("Failed to allocate WebGL2 shader");
  gl.shaderSource(sh, src);
  gl.compileShader(sh);
  if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
    const msg = gl.getShaderInfoLog(sh) || "WebGL2 compile error";
    gl.deleteShader(sh);
    throw new Error(msg);
  }
  return sh;
}

/** Creates a WebGL2 compositor when available, automatically falling back to Canvas 2D on jsdom or GPU-less systems. */
export function createPreviewRenderer(
  canvas: HTMLCanvasElement,
  preferredOrOptions: "auto" | "webgl2" | "canvas2d" | PreviewRendererOptions = "auto",
  maybeOptions?: Omit<PreviewRendererOptions, "preferred">
): PreviewRenderer {
  const preferred =
    typeof preferredOrOptions === "string"
      ? preferredOrOptions
      : (preferredOrOptions.preferred ?? "auto");
  const onContextLost =
    typeof preferredOrOptions === "string"
      ? maybeOptions?.onContextLost
      : preferredOrOptions.onContextLost;

  if (preferred !== "canvas2d" && typeof canvas.getContext === "function") {
    try {
      const gl = canvas.getContext("webgl2", {
        alpha: false,
        antialias: true,
        depth: false,
        preserveDrawingBuffer: false,
      });
      if (gl && typeof gl.createProgram === "function") {
        return new WebGL2Renderer(canvas, gl, { onContextLost });
      }
    } catch {
      // A canvas with a WebGL context cannot also acquire 2D. Ask the viewer to remount it.
      onContextLost?.();
    }
  }
  return new Canvas2DFallbackRenderer(canvas);
}
