import { build } from "vite";
import { readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
const out = await build({
  configFile: false,
  logLevel: "error",
  build: {
    write: false,
    lib: {
      entry: resolve("src/features/editor/engine/webglCompositor.ts"),
      name: "Preview",
      formats: ["iife"],
    },
  },
});
const video = process.argv[3] ? (await readFile(process.argv[3])).toString("base64") : "";
await writeFile(
  process.argv[2],
  `window.layerProbe=${JSON.stringify(process.env.DZX_LAYER_PROBE || "")};window.testVideo="${video}";` +
    [out].flat()[0].output[0].code +
    "\n(" +
    run.toString() +
    ")();"
);

function run() {
  window.addEventListener("load", async () => {
    const finish = (value) => window.runtime.EventsEmit("result", JSON.stringify(value));
    try {
      const width = window.benchWidth,
        height = (width * 9) / 16;
      const canvas = document.getElementById("preview");
      const renderer = Preview.createPreviewRenderer(canvas);
      if (renderer.mode !== "webgl2") throw Error("WebGL2 unavailable");
      const gl = canvas.getContext("webgl2"),
        debug = gl.getExtension("WEBGL_debug_renderer_info");
      const gpu = debug ? gl.getParameter(debug.UNMASKED_RENDERER_WEBGL) : "unknown";
      renderer.resize(width, height);
      const src = document.createElement("canvas");
      src.width = 1920;
      src.height = 1080;
      const ctx = src.getContext("2d");
      const layers = [
        { kind: "video", source: src, sourceWidth: 1920, sourceHeight: 1080, opacity: 1 },
        {
          kind: "caption",
          opacity: 1,
          caption: {
            block: { id: "test", start_ms: 0, end_ms: 60000, text: "DezuxkStudio · WebView2" },
            activeWordIndex: 0,
            style: {
              font_family: "Arial",
              font_size: 48,
              color: "#FFFFFF",
              bg_color: "#111111",
              pos_y: 0.75,
            },
          },
        },
      ];
      const uploads = { calls: 0, bytes: 0 };
      if (window.layerProbe) {
        if (window.layerProbe === "multi") {
          const extra = structuredClone(layers[1]);
          extra.caption.block.id = "extra";
          extra.caption.block.text = "Dòng phụ đề thứ hai";
          extra.caption.style.pos_y = 0.25;
          layers.push(extra);
        }
        for (const name of ["texImage2D", "texSubImage2D"]) {
          const upload = gl[name].bind(gl);
          gl[name] = (...args) => {
            const source = args[args.length - 1];
            if (source instanceof HTMLCanvasElement || source instanceof HTMLVideoElement) {
              uploads.calls++;
              uploads.bytes +=
                4 * (source.videoWidth || source.width) * (source.videoHeight || source.height);
            }
            return upload(...args);
          };
        }
      }
      let video;
      if (window.testVideo) {
        video = document.createElement("video");
        video.muted = true;
        video.loop = true;
        video.src = "data:video/mp4;base64," + window.testVideo;
        await video.play();
        layers[0].source = video;
      }
      const start = performance.now();
      let prev = 0,
        frames = 0,
        elapsed = 0;
      const deltas = [];
      while (performance.now() - start < window.benchSeconds * 1000) {
        const now = await new Promise((resolveFrame) => requestAnimationFrame(resolveFrame));
        if (!video) {
          ctx.fillStyle = "#14223a";
          ctx.fillRect(0, 0, 1920, 1080);
          ctx.fillStyle = "#48b8ce";
          ctx.fillRect((now / 4) % 1920, 200, 240, 620);
        }
        renderer.render(layers);
        if (now - start > 2000 && prev) {
          // Bound storage even for an eight-hour run.
          deltas[frames % 60000] = now - prev;
          elapsed += now - prev;
          frames++;
        }
        prev = now;
      }
      if (gl.isContextLost() || gl.getError() !== gl.NO_ERROR || !deltas.length)
        throw Error("WebGL frame validation failed");
      const fps = (1000 * frames) / elapsed;
      deltas.sort((a, b) => a - b);
      const quality = video?.getVideoPlaybackQuality();
      if (video && (!quality.totalVideoFrames || video.error)) throw Error("Decode failed");
      video?.pause();
      let probe;
      if (window.layerProbe) {
        const { calls, bytes } = uploads;
        ctx.fillStyle = "#4e596b";
        ctx.fillRect(0, 0, 1920, 1080);
        layers[0].source = src;
        renderer.render(layers);
        const pixels = new Uint8Array(width * height * 4);
        gl.readPixels(0, 0, width, height, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
        if (gl.getError() !== gl.NO_ERROR) throw Error("pixel read failed");
        let hash = 2166136261;
        for (const value of pixels) hash = Math.imul(hash ^ value, 16777619);
        probe = {
          mode: window.layerProbe,
          calls,
          bytes,
          frameChecksum: hash >>> 0,
          attrs: gl.getContextAttributes(),
        };
      }
      renderer.dispose();
      finish({
        gpu,
        probe,
        width,
        height,
        videoFrames: quality?.totalVideoFrames,
        droppedVideoFrames: quality?.droppedVideoFrames,
        frames,
        fps,
        p95ms: deltas[Math.ceil(0.95 * deltas.length) - 1],
        ua: navigator.userAgent,
      });
    } catch (error) {
      finish({ error: String(error) });
    }
  });
}
