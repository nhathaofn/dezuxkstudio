// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { drawCaptionLayer2D, drawLayerAspectFit2D, drawTextLayer2D } from "./previewRenderer";

interface DrawCallRecord {
  op: string;
  args: unknown[];
  font: string;
  fillStyle: string | CanvasGradient | CanvasPattern;
  strokeStyle: string | CanvasGradient | CanvasPattern;
  globalAlpha: number;
  textAlign: CanvasTextAlign;
  textBaseline: CanvasTextBaseline;
}

interface SpyCanvas2D {
  ctx: CanvasRenderingContext2D;
  records: DrawCallRecord[];
  save: ReturnType<typeof vi.fn>;
  restore: ReturnType<typeof vi.fn>;
  fillRect: ReturnType<typeof vi.fn>;
  strokeText: ReturnType<typeof vi.fn>;
  fillText: ReturnType<typeof vi.fn>;
  measureText: ReturnType<typeof vi.fn>;
  beginPath: ReturnType<typeof vi.fn>;
  roundRect?: ReturnType<typeof vi.fn>;
  fill: ReturnType<typeof vi.fn>;
  translate: ReturnType<typeof vi.fn>;
  rotate: ReturnType<typeof vi.fn>;
  scale: ReturnType<typeof vi.fn>;
  drawImage: ReturnType<typeof vi.fn>;
}

function createSpyCanvas2D(withRoundRect = true): SpyCanvas2D {
  const records: DrawCallRecord[] = [];
  const stateStack: Array<{
    font: string;
    fillStyle: string | CanvasGradient | CanvasPattern;
    strokeStyle: string | CanvasGradient | CanvasPattern;
    globalAlpha: number;
    textAlign: CanvasTextAlign;
    textBaseline: CanvasTextBaseline;
    lineWidth: number;
  }> = [];

  const ctxObj: {
    font: string;
    fillStyle: string | CanvasGradient | CanvasPattern;
    strokeStyle: string | CanvasGradient | CanvasPattern;
    globalAlpha: number;
    textAlign: CanvasTextAlign;
    textBaseline: CanvasTextBaseline;
    lineWidth: number;
    save: ReturnType<typeof vi.fn>;
    restore: ReturnType<typeof vi.fn>;
    fillRect: ReturnType<typeof vi.fn>;
    strokeText: ReturnType<typeof vi.fn>;
    fillText: ReturnType<typeof vi.fn>;
    measureText: ReturnType<typeof vi.fn>;
    beginPath: ReturnType<typeof vi.fn>;
    roundRect?: ReturnType<typeof vi.fn>;
    fill: ReturnType<typeof vi.fn>;
    translate: ReturnType<typeof vi.fn>;
    rotate: ReturnType<typeof vi.fn>;
    scale: ReturnType<typeof vi.fn>;
    drawImage: ReturnType<typeof vi.fn>;
  } = {
    font: "10px sans-serif",
    fillStyle: "#000000",
    strokeStyle: "#000000",
    globalAlpha: 1,
    textAlign: "start",
    textBaseline: "alphabetic",
    lineWidth: 1,
    save: vi.fn(),
    restore: vi.fn(),
    fillRect: vi.fn(),
    strokeText: vi.fn(),
    fillText: vi.fn(),
    measureText: vi.fn((text: string) => ({ width: text.length * 10 }) as TextMetrics),
    beginPath: vi.fn(),
    fill: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn(),
    scale: vi.fn(),
    drawImage: vi.fn(),
  };

  const snap = (op: string, args: unknown[]) => {
    records.push({
      op,
      args,
      font: ctxObj.font,
      fillStyle: ctxObj.fillStyle,
      strokeStyle: ctxObj.strokeStyle,
      globalAlpha: ctxObj.globalAlpha,
      textAlign: ctxObj.textAlign,
      textBaseline: ctxObj.textBaseline,
    });
  };

  ctxObj.save.mockImplementation(() => {
    stateStack.push({
      font: ctxObj.font,
      fillStyle: ctxObj.fillStyle,
      strokeStyle: ctxObj.strokeStyle,
      globalAlpha: ctxObj.globalAlpha,
      textAlign: ctxObj.textAlign,
      textBaseline: ctxObj.textBaseline,
      lineWidth: ctxObj.lineWidth,
    });
  });
  ctxObj.restore.mockImplementation(() => {
    const prev = stateStack.pop();
    if (prev) Object.assign(ctxObj, prev);
  });
  ctxObj.fillRect.mockImplementation((...args: unknown[]) => snap("fillRect", args));
  ctxObj.strokeText.mockImplementation((...args: unknown[]) => snap("strokeText", args));
  ctxObj.fillText.mockImplementation((...args: unknown[]) => snap("fillText", args));
  ctxObj.beginPath.mockImplementation((...args: unknown[]) => snap("beginPath", args));
  ctxObj.fill.mockImplementation((...args: unknown[]) => snap("fill", args));
  ctxObj.translate.mockImplementation((...args: unknown[]) => snap("translate", args));
  ctxObj.rotate.mockImplementation((...args: unknown[]) => snap("rotate", args));
  ctxObj.scale.mockImplementation((...args: unknown[]) => snap("scale", args));
  ctxObj.drawImage.mockImplementation((...args: unknown[]) => snap("drawImage", args));

  if (withRoundRect) {
    ctxObj.roundRect = vi.fn((...args: unknown[]) => snap("roundRect", args));
  }

  return {
    ctx: ctxObj as unknown as CanvasRenderingContext2D,
    records,
    save: ctxObj.save,
    restore: ctxObj.restore,
    fillRect: ctxObj.fillRect,
    strokeText: ctxObj.strokeText,
    fillText: ctxObj.fillText,
    measureText: ctxObj.measureText,
    beginPath: ctxObj.beginPath,
    roundRect: ctxObj.roundRect,
    fill: ctxObj.fill,
    translate: ctxObj.translate,
    rotate: ctxObj.rotate,
    scale: ctxObj.scale,
    drawImage: ctxObj.drawImage,
  };
}

describe("previewRenderer 2D helpers", () => {
  it("drawTextLayer2D skips empty text/dimensions and renders font_family, bold, bg_color, and multiline text", () => {
    const spy = createSpyCanvas2D();

    drawTextLayer2D(spy.ctx, 1920, 1080, { text: "   " }, 1);
    drawTextLayer2D(spy.ctx, 0, 1080, { text: "Hello" }, 1);
    expect(spy.save).not.toHaveBeenCalled();

    drawTextLayer2D(
      spy.ctx,
      1920,
      1080,
      {
        text: "Line One\nLine Two",
        font_family: "Roboto",
        bold: true,
        font_size: 54,
        color: "#00FFAA",
        bg_color: "#112233",
        pos_x: 0.5,
        pos_y: 0.25,
      },
      0.5
    );

    expect(spy.save.mock.calls.length).toBe(spy.restore.mock.calls.length);
    const bgRect = spy.records.find((r) => r.op === "fillRect");
    expect(bgRect).toBeTruthy();
    expect(bgRect?.fillStyle).toBe("#112233");
    expect(bgRect?.globalAlpha).toBeCloseTo(0.5 * 0.72, 5);

    const textFills = spy.records.filter((r) => r.op === "fillText");
    expect(textFills).toHaveLength(2);
    expect(textFills[0].font).toBe("700 54px Roboto");
    expect(textFills[0].fillStyle).toBe("#00FFAA");
    expect(textFills[0].globalAlpha).toBe(0.5);
    expect(textFills[0].args[0]).toBe("Line One");
    expect(textFills[1].args[0]).toBe("Line Two");
    expect(textFills[0].args[1]).toBe(960);

    // Non-bold fallback font family at half-height resolution.
    const spy2 = createSpyCanvas2D();
    drawTextLayer2D(spy2.ctx, 960, 540, { text: "Sub", bold: false, font_size: 42 }, 1);
    const subFill = spy2.records.find((r) => r.op === "fillText");
    expect(subFill?.font).toBe("400 21px Inter, system-ui, sans-serif");
    expect(spy2.fillRect).not.toHaveBeenCalled();
  });

  it("drawCaptionLayer2D highlights active word and uses roundRect when supported", () => {
    const spy = createSpyCanvas2D(true);

    drawCaptionLayer2D(
      spy.ctx,
      1920,
      1080,
      {
        block: {
          id: "cap-1",
          start_ms: 0,
          end_ms: 2000,
          text: "Neon rooftop",
          words: [
            { text: "Neon", start_ms: 0, end_ms: 900 },
            { text: "rooftop", start_ms: 900, end_ms: 2000 },
          ],
        },
        activeWordIndex: 1,
        style: {
          font_family: "Montserrat",
          font_size: 42,
          color: "#FFFFFF",
          highlight_color: "#FACC15",
          bg_color: "#111827",
          pos_y: 0.84,
        },
      },
      1
    );

    expect(spy.roundRect).toHaveBeenCalledTimes(1);
    expect(spy.beginPath).toHaveBeenCalledTimes(1);
    expect(spy.fill).toHaveBeenCalledTimes(1);
    expect(spy.fillRect).not.toHaveBeenCalled();

    const fills = spy.records.filter((r) => r.op === "fillText");
    expect(fills).toHaveLength(2);
    expect(fills[0].font).toBe("700 42px Montserrat");
    expect(fills[0].args[0]).toBe("Neon");
    expect(fills[0].fillStyle).toBe("#FFFFFF");
    expect(fills[1].args[0]).toBe("rooftop");
    expect(fills[1].fillStyle).toBe("#FACC15");

    // Verify cursor advances by width("Neon") + width(" ").
    const x0 = fills[0].args[1] as number;
    const x1 = fills[1].args[1] as number;
    expect(x1 - x0).toBe(40 + 10);
  });

  it("drawCaptionLayer2D falls back to fillRect when roundRect is absent and handles empty captions", () => {
    const spy = createSpyCanvas2D(false);

    drawCaptionLayer2D(
      spy.ctx,
      1280,
      720,
      {
        block: { id: "empty", start_ms: 0, end_ms: 1000, text: "   " },
        activeWordIndex: -1,
        style: {
          font_family: "Inter",
          font_size: 42,
          color: "#FFFFFF",
          highlight_color: "#FACC15",
          bg_color: "#111827",
          pos_y: 0.84,
        },
      },
      1
    );
    expect(spy.save).not.toHaveBeenCalled();

    drawCaptionLayer2D(
      spy.ctx,
      1280,
      720,
      {
        block: { id: "c2", start_ms: 0, end_ms: 1000, text: "Single line" },
        activeWordIndex: -1,
        style: {
          font_family: "Inter",
          font_size: 42,
          color: "#FFFFFF",
          highlight_color: "#FACC15",
          bg_color: "#111827",
          pos_y: 0.8,
        },
      },
      0.9
    );

    const bgRect = spy.records.find((r) => r.op === "fillRect");
    expect(bgRect).toBeTruthy();
    expect(bgRect?.fillStyle).toBe("#111827");
    expect(bgRect?.globalAlpha).toBeCloseTo(0.9 * 0.78, 5);
    const fill = spy.records.find((r) => r.op === "fillText");
    expect(fill?.args[0]).toBe("Single line");
    expect(fill?.fillStyle).toBe("#FFFFFF");
  });

  it("drawLayerAspectFit2D applies crop, aspect fit, translation, rotation, and scale", () => {
    const spy = createSpyCanvas2D();
    const src = document.createElement("canvas");

    drawLayerAspectFit2D(spy.ctx, 0, 1080, src, 1000, 1000, 1);
    drawLayerAspectFit2D(spy.ctx, 1920, 1080, src, 0, 1000, 1);
    expect(spy.drawImage).not.toHaveBeenCalled();

    drawLayerAspectFit2D(spy.ctx, 1920, 1080, src, 1000, 1000, 0.8, {
      scale: 1.5,
      posX: 0.2,
      posY: -0.1,
      rotation: 90,
      cropLeft: 0.1,
      cropRight: 0.1,
      cropTop: 0.2,
      cropBottom: 0,
    });

    expect(spy.translate).toHaveBeenCalledWith(1920 / 2 + 0.2 * 960, 1080 / 2 - 0.1 * 540);
    expect(spy.rotate).toHaveBeenCalledWith((90 * Math.PI) / 180);
    expect(spy.scale).toHaveBeenCalledWith(1.5, 1.5);
    // sw=800, sh=800, baseScale = min(1920/800, 1080/800) = 1.35 -> drawW=1080, drawH=1080
    expect(spy.drawImage).toHaveBeenCalledWith(src, 100, 200, 800, 800, -540, -540, 1080, 1080);
    expect(spy.save.mock.calls.length).toBe(spy.restore.mock.calls.length);

    // Without transform: skips rotate and scale.
    const spyPlain = createSpyCanvas2D();
    drawLayerAspectFit2D(spyPlain.ctx, 1920, 1080, src, 1920, 1080, 1);
    expect(spyPlain.rotate).not.toHaveBeenCalled();
    expect(spyPlain.scale).not.toHaveBeenCalled();
    expect(spyPlain.drawImage).toHaveBeenCalledWith(src, 0, 0, 1920, 1080, -960, -540, 1920, 1080);
  });
});
