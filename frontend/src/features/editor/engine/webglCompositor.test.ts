// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { Canvas2DFallbackRenderer, createPreviewRenderer } from "./webglCompositor";

function createUniformToken(name: string): { name: string } {
  return { name };
}

function createMockWebGL2Context() {
  const uniforms = new Map<string, { name: string }>();
  return {
    VERTEX_SHADER: 0x8b31,
    FRAGMENT_SHADER: 0x8b30,
    LINK_STATUS: 0x8b82,
    COMPILE_STATUS: 0x8b81,
    ARRAY_BUFFER: 0x8892,
    STATIC_DRAW: 0x88e4,
    FLOAT: 0x1406,
    TEXTURE_2D: 0x0de1,
    TEXTURE_WRAP_S: 0x2802,
    TEXTURE_WRAP_T: 0x2803,
    CLAMP_TO_EDGE: 0x812f,
    TEXTURE_MIN_FILTER: 0x2801,
    TEXTURE_MAG_FILTER: 0x2800,
    LINEAR: 0x2601,
    COLOR_BUFFER_BIT: 0x4000,
    BLEND: 0x0be2,
    SRC_ALPHA: 0x0302,
    ONE_MINUS_SRC_ALPHA: 0x0303,
    TEXTURE0: 0x84c0,
    TEXTURE1: 0x84c1,
    TEXTURE2: 0x84c2,
    TEXTURE_3D: 0x806f,
    TEXTURE_WRAP_R: 0x8072,
    UNPACK_ALIGNMENT: 0x0cf5,
    RGBA: 0x1908,
    UNSIGNED_BYTE: 0x1401,
    TRIANGLE_STRIP: 0x0005,
    createShader: vi.fn(() => ({})),
    shaderSource: vi.fn(),
    compileShader: vi.fn(),
    getShaderParameter: vi.fn(() => true),
    getShaderInfoLog: vi.fn(() => ""),
    deleteShader: vi.fn(),
    createProgram: vi.fn(() => ({})),
    attachShader: vi.fn(),
    linkProgram: vi.fn(),
    getProgramParameter: vi.fn(() => true),
    getProgramInfoLog: vi.fn(() => ""),
    deleteProgram: vi.fn(),
    createVertexArray: vi.fn(() => ({})),
    bindVertexArray: vi.fn(),
    deleteVertexArray: vi.fn(),
    createBuffer: vi.fn(() => ({})),
    bindBuffer: vi.fn(),
    bufferData: vi.fn(),
    deleteBuffer: vi.fn(),
    getAttribLocation: vi.fn(() => 0),
    enableVertexAttribArray: vi.fn(),
    vertexAttribPointer: vi.fn(),
    createTexture: vi.fn(() => ({})),
    bindTexture: vi.fn(),
    texParameteri: vi.fn(),
    activeTexture: vi.fn(),
    texImage2D: vi.fn(),
    texSubImage2D: vi.fn(),
    texImage3D: vi.fn(),
    pixelStorei: vi.fn(),
    deleteTexture: vi.fn(),
    getUniformLocation: vi.fn((_prog: unknown, name: string) => {
      let tok = uniforms.get(name);
      if (!tok) {
        tok = createUniformToken(name);
        uniforms.set(name, tok);
      }
      return tok;
    }),
    uniform1i: vi.fn(),
    uniform1f: vi.fn(),
    uniform2f: vi.fn(),
    uniform3f: vi.fn(),
    uniform4f: vi.fn(),
    viewport: vi.fn(),
    clearColor: vi.fn(),
    clear: vi.fn(),
    enable: vi.fn(),
    blendFunc: vi.fn(),
    useProgram: vi.fn(),
    drawArrays: vi.fn(),
    isContextLost: vi.fn(() => false),
    uniforms,
  };
}

function createSpy2DContext() {
  return {
    font: "10px sans-serif",
    fillStyle: "#000000",
    strokeStyle: "#000000",
    globalAlpha: 1,
    textAlign: "start" as CanvasTextAlign,
    textBaseline: "alphabetic" as CanvasTextBaseline,
    lineWidth: 1,
    filter: "none",
    save: vi.fn(),
    restore: vi.fn(),
    clearRect: vi.fn(),
    fillRect: vi.fn(),
    strokeText: vi.fn(),
    fillText: vi.fn(),
    measureText: vi.fn((t: string) => ({ width: t.length * 10 }) as TextMetrics),
    beginPath: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
    roundRect: vi.fn(),
    fill: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn(),
    scale: vi.fn(),
    drawImage: vi.fn(),
  } as unknown as CanvasRenderingContext2D;
}

describe("webglCompositor", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("falls back to Canvas2DFallbackRenderer in jsdom when webgl2 context is null", () => {
    const canvas = document.createElement("canvas");
    const spy2d = createSpy2DContext();
    vi.spyOn(canvas, "getContext").mockImplementation((kind: string) => {
      if (kind === "webgl2") return null;
      if (kind === "2d") return spy2d;
      return null;
    });

    const renderer = createPreviewRenderer(canvas);
    expect(renderer).toBeInstanceOf(Canvas2DFallbackRenderer);
    expect(renderer.mode).toBe("canvas2d");

    renderer.resize(640, 360);
    expect(canvas.width).toBe(640);
    expect(canvas.height).toBe(360);

    renderer.render([{ kind: "solid", opacity: 1, solidColor: "#112233" }]);
    expect(spy2d.fillRect).toHaveBeenCalledWith(0, 0, 640, 360);
    expect(spy2d.fillRect).toHaveBeenCalledWith(-320, -180, 640, 360);
    renderer.dispose();
  });

  it("handles webglcontextlost via onContextLost without calling getContext('2d') and rebuilds GL resources on webglcontextrestored", () => {
    const canvas = document.createElement("canvas");
    const mockGL = createMockWebGL2Context();
    const getContextSpy = vi.spyOn(canvas, "getContext").mockImplementation((kind: string) => {
      if (kind === "webgl2") return mockGL as unknown as WebGL2RenderingContext;
      return null;
    });
    const onContextLost = vi.fn();

    const renderer = createPreviewRenderer(canvas, { preferred: "webgl2", onContextLost });
    expect(renderer.mode).toBe("webgl2");
    expect(mockGL.createProgram).toHaveBeenCalledTimes(1);

    const lostEvent = new Event("webglcontextlost", { cancelable: true });
    canvas.dispatchEvent(lostEvent);

    expect(lostEvent.defaultPrevented).toBe(true);
    expect(onContextLost).toHaveBeenCalledTimes(1);
    expect(renderer.mode).toBe("canvas2d");

    // Rendering while context is lost must be a safe no-op and must NOT touch getContext("2d") on the WebGL2 canvas.
    renderer.render([{ kind: "solid", opacity: 1, solidColor: "#112233" }]);
    expect(mockGL.drawArrays).not.toHaveBeenCalled();
    expect(getContextSpy).not.toHaveBeenCalledWith("2d");
    expect(getContextSpy).not.toHaveBeenCalledWith("2d", expect.anything());

    // Restoring context clears lost state and rebuilds GL resources via initGLResources.
    canvas.dispatchEvent(new Event("webglcontextrestored"));
    expect(renderer.mode).toBe("webgl2");
    expect(mockGL.createProgram).toHaveBeenCalledTimes(2);
    expect(mockGL.createVertexArray).toHaveBeenCalledTimes(2);
    expect(mockGL.createBuffer).toHaveBeenCalledTimes(2);

    renderer.render([{ kind: "solid", opacity: 1, solidColor: "#112233" }]);
    expect(mockGL.drawArrays).toHaveBeenCalledTimes(1);

    // If restore fails to recreate program, it falls back cleanly and invokes onContextLost again.
    canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
    mockGL.createProgram.mockReturnValueOnce(null as unknown as object);
    canvas.dispatchEvent(new Event("webglcontextrestored"));
    expect(renderer.mode).toBe("canvas2d");
    expect(onContextLost).toHaveBeenCalledTimes(3);

    renderer.dispose();
    expect(mockGL.deleteProgram).toHaveBeenCalled();
    expect(canvas.width).toBe(0);
    expect(canvas.height).toBe(0);
  });

  it("negates CW rotation in u_rotationRad and renders solid clips with transform, grade, and transition", () => {
    const canvas = document.createElement("canvas");
    const mockGL = createMockWebGL2Context();
    vi.spyOn(canvas, "getContext").mockImplementation((kind: string) => {
      if (kind === "webgl2") return mockGL as unknown as WebGL2RenderingContext;
      return null;
    });

    const renderer = createPreviewRenderer(canvas, "webgl2");
    renderer.resize(1280, 720);
    const fromCanvas = document.createElement("canvas");

    renderer.render([
      {
        kind: "solid",
        opacity: 0.85,
        solidColor: "#336699",
        transform: {
          scale: 1.5,
          posX: 0.25,
          posY: -0.5,
          rotation: 90,
          cropLeft: 0.1,
          cropRight: 0.1,
          cropTop: 0.05,
          cropBottom: 0.05,
        },
        grade: {
          lookId: "cinematic",
          lutPath: "",
          lutIntensity: 0,
          exposure: 0.5,
          contrast: 0.2,
          temperature: 0.1,
          tint: -0.1,
          saturation: 0.3,
          highlights: 0.15,
          shadows: -0.2,
        },
        transition: {
          kind: "wipe_left",
          progress: 0.6,
          fromSource: fromCanvas,
        },
      },
    ]);

    const u = mockGL.uniforms;
    expect(mockGL.uniform1i).toHaveBeenCalledWith(u.get("u_isSolid"), 1);
    expect(mockGL.uniform3f).toHaveBeenCalledWith(
      u.get("u_solidColor"),
      0x33 / 255,
      0x66 / 255,
      0x99 / 255
    );
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_opacity"), 0.85);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_zoomScale"), 1.5);
    expect(mockGL.uniform2f).toHaveBeenCalledWith(u.get("u_posOffset"), 0.25, -0.5);
    // WebGL clip space negates CW degrees to match Canvas2D/FFmpeg.
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_rotationRad"), -Math.PI / 2);
    expect(mockGL.uniform4f).toHaveBeenCalledWith(u.get("u_crop"), 0.1, 0.05, 0.1, 0.05);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_exposure"), 0.5);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_contrast"), 0.2);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_temperature"), 0.1);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_tint"), -0.1);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_saturation"), 0.3);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_highlights"), 0.15);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_shadows"), -0.2);
    expect(mockGL.uniform1i).toHaveBeenCalledWith(u.get("u_transKind"), 4);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(u.get("u_transProgress"), 0.6);
    expect(mockGL.uniform1i).toHaveBeenCalledWith(u.get("u_hasFromTex"), 1);
    expect(mockGL.texImage2D).toHaveBeenCalledWith(
      mockGL.TEXTURE_2D,
      0,
      mockGL.RGBA,
      mockGL.RGBA,
      mockGL.UNSIGNED_BYTE,
      fromCanvas
    );
    expect(mockGL.drawArrays).toHaveBeenCalledWith(mockGL.TRIANGLE_STRIP, 0, 4);

    renderer.dispose();
  });

  it("uploads 3D LUT texture, renders captions via textCanvas, and zeroes textCanvas on dispose", () => {
    const canvas = document.createElement("canvas");
    const mockGL = createMockWebGL2Context();
    const textSpy2D = createSpy2DContext();
    const createdTextCanvases: HTMLCanvasElement[] = [];

    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation(((tagName: string) => {
      const el = origCreateElement(tagName);
      if (tagName.toLowerCase() === "canvas") {
        createdTextCanvases.push(el as HTMLCanvasElement);
        vi.spyOn(el as HTMLCanvasElement, "getContext").mockImplementation((kind: string) => {
          if (kind === "2d") return textSpy2D;
          return null;
        });
      }
      return el;
    }) as typeof document.createElement);

    vi.spyOn(canvas, "getContext").mockImplementation((kind: string) => {
      if (kind === "webgl2") return mockGL as unknown as WebGL2RenderingContext;
      return null;
    });

    const onContextLost = vi.fn();
    const renderer = createPreviewRenderer(canvas, { preferred: "webgl2", onContextLost });
    expect(renderer.mode).toBe("webgl2");
    renderer.resize(1280, 720);

    const lut = {
      title: "Test LUT",
      size: 2,
      domainMin: [0, 0, 0] as [number, number, number],
      domainMax: [1, 1, 1] as [number, number, number],
      data: new Uint8Array(2 * 2 * 2 * 4).fill(255),
    };
    const imgEl = origCreateElement("canvas");
    const layers: Parameters<typeof renderer.render>[0] = [
      {
        kind: "video",
        source: imgEl,
        sourceWidth: 640,
        sourceHeight: 360,
        opacity: 1,
        transform: {
          scale: 1,
          posX: 0,
          posY: 0,
          rotation: -45,
          cropTop: 0,
          cropBottom: 0,
          cropLeft: 0,
          cropRight: 0,
        },
        grade: {
          lookId: "cinematic",
          lutPath: "test.cube",
          lutIntensity: 0.75,
          exposure: 0.2,
          contrast: 0.1,
          temperature: 0.05,
          tint: 0,
          saturation: 0.1,
          highlights: 0,
          shadows: 0,
        },
        lut3D: lut,
        transition: {
          kind: "dissolve",
          progress: 0.4,
          fromSource: imgEl,
        },
      },
      {
        kind: "caption",
        opacity: 1,
        caption: {
          block: { id: "c1", start_ms: 0, end_ms: 1000, text: "Hello" },
          activeWordIndex: 0,
          style: {
            font_family: "Inter",
            font_size: 42,
            color: "#FFFFFF",
            highlight_color: "#FACC15",
            bg_color: "#111827",
            pos_y: 0.84,
          },
        },
      },
    ];
    renderer.render(layers);

    expect(mockGL.texImage3D).toHaveBeenCalledTimes(2);
    expect(mockGL.uniform1f).toHaveBeenCalledWith(
      mockGL.uniforms.get("u_rotationRad"),
      Math.PI / 4
    );
    expect(mockGL.drawArrays).toHaveBeenCalledTimes(2);
    expect(textSpy2D.fillText).toHaveBeenCalled();

    expect(createdTextCanvases).toHaveLength(1);
    const textCanvas = createdTextCanvases[0];
    expect(textCanvas.width).toBe(1280);
    expect(textCanvas.height).toBe(720);
    mockGL.texImage2D.mockClear();
    renderer.render(layers);
    expect(mockGL.texImage2D.mock.calls.some((args) => args.includes(textCanvas))).toBe(false);
    const two = [
      layers[1],
      {
        ...layers[1],
        caption: { ...layers[1].caption!, block: { ...layers[1].caption!.block, text: "second" } },
      },
    ];
    renderer.render(two);
    mockGL.texImage2D.mockClear();
    mockGL.texSubImage2D.mockClear();
    renderer.render(two);
    expect(mockGL.texImage2D).not.toHaveBeenCalled();
    expect(mockGL.texSubImage2D).not.toHaveBeenCalled();
    renderer.resize(640, 360);
    renderer.render(layers);
    expect(mockGL.texImage2D.mock.calls.some((args) => args.includes(textCanvas))).toBe(true);

    renderer.dispose();
    expect(textCanvas.width).toBe(0);
    expect(textCanvas.height).toBe(0);
    expect(mockGL.deleteTexture).toHaveBeenCalled();
    expect(mockGL.deleteBuffer).toHaveBeenCalled();
    expect(mockGL.deleteVertexArray).toHaveBeenCalled();
    expect(mockGL.deleteProgram).toHaveBeenCalled();
    expect(canvas.width).toBe(0);
    expect(canvas.height).toBe(0);

    // Listeners were removed on dispose.
    canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
    expect(onContextLost).not.toHaveBeenCalled();
  });
});

it("renders outgoing geometry and grade separately during a dissolve", () => {
  const canvas = document.createElement("canvas");
  const gl = createMockWebGL2Context();
  vi.spyOn(canvas, "getContext").mockImplementation(() => gl as unknown as WebGL2RenderingContext);
  const renderer = createPreviewRenderer(canvas, "webgl2");
  renderer.resize(640, 360);
  renderer.render([
    {
      kind: "solid",
      opacity: 1,
      transition: {
        kind: "dissolve",
        progress: 0.4,
        fromSource: document.createElement("canvas"),
        fromWidth: 640,
        fromHeight: 360,
        fromTransform: {
          scale: 1,
          posX: 0.4,
          posY: 0,
          rotation: 0,
          cropTop: 0,
          cropBottom: 0,
          cropLeft: 0,
          cropRight: 0,
        },
        fromGrade: {
          lookId: "",
          lutPath: "",
          lutIntensity: 0,
          exposure: 0.45,
          contrast: 0,
          saturation: 0,
          tint: 0,
          temperature: 0,
          shadows: 0,
          highlights: 0,
        },
      },
    },
  ]);
  expect(gl.uniform2f).toHaveBeenCalledWith(gl.uniforms.get("u_posOffset"), 0.4, 0);
  expect(gl.uniform1f).toHaveBeenCalledWith(gl.uniforms.get("u_exposure"), 0.45);
  expect(gl.drawArrays).toHaveBeenCalledTimes(2);
  renderer.dispose();
});
