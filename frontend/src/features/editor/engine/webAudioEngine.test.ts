// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../../../contracts/generated";
import { computePeakMeterDB, dbToLinear, WebAudioEngine } from "./webAudioEngine";

interface MockGainNode {
  gain: {
    value: number;
    setValueAtTime: ReturnType<typeof vi.fn>;
    linearRampToValueAtTime: ReturnType<typeof vi.fn>;
  };
  connect: ReturnType<typeof vi.fn>;
  disconnect: ReturnType<typeof vi.fn>;
  connectedTargets: unknown[];
}

interface MockBufferSourceNode {
  buffer: AudioBuffer | null;
  onended: (() => void) | null;
  connect: ReturnType<typeof vi.fn>;
  disconnect: ReturnType<typeof vi.fn>;
  start: ReturnType<typeof vi.fn>;
  stop: ReturnType<typeof vi.fn>;
}

interface MockAnalyserNode {
  fftSize: number;
  connect: ReturnType<typeof vi.fn>;
  disconnect: ReturnType<typeof vi.fn>;
  getFloatTimeDomainData: ReturnType<typeof vi.fn>;
  samplesToFill: number[];
}

interface MockMediaSourceNode {
  element: HTMLMediaElement;
  connect: ReturnType<typeof vi.fn>;
  disconnect: ReturnType<typeof vi.fn>;
}

interface MockAudioEnv {
  contexts: MockAudioContextInstance[];
  gainNodes: MockGainNode[];
  analyserNodes: MockAnalyserNode[];
  sourceNodes: MockMediaSourceNode[];
  bufferSourceNodes: MockBufferSourceNode[];
  AudioCtxCtor: new () => MockAudioContextInstance;
}

interface MockAudioContextInstance {
  state: AudioContextState;
  currentTime: number;
  destination: object;
  createGain: ReturnType<typeof vi.fn>;
  createAnalyser: ReturnType<typeof vi.fn>;
  createMediaElementSource: ReturnType<typeof vi.fn>;
  createBufferSource: ReturnType<typeof vi.fn>;
  decodeAudioData: ReturnType<typeof vi.fn>;
  resume: ReturnType<typeof vi.fn>;
  close: ReturnType<typeof vi.fn>;
}

function installMockAudioContext(initialState: AudioContextState = "running"): MockAudioEnv {
  const contexts: MockAudioContextInstance[] = [];
  const gainNodes: MockGainNode[] = [];
  const analyserNodes: MockAnalyserNode[] = [];
  const sourceNodes: MockMediaSourceNode[] = [];
  const bufferSourceNodes: MockBufferSourceNode[] = [];

  class MockAudioContext implements MockAudioContextInstance {
    state: AudioContextState = initialState;
    currentTime = 1.5;
    destination = {};

    createGain = vi.fn(() => {
      const connectedTargets: unknown[] = [];
      const node: MockGainNode = {
        gain: {
          value: 1,
          setValueAtTime: vi.fn(),
          linearRampToValueAtTime: vi.fn(),
        },
        connectedTargets,
        connect: vi.fn((dest: unknown) => {
          connectedTargets.push(dest);
          return dest;
        }),
        disconnect: vi.fn(() => {
          connectedTargets.length = 0;
        }),
      };
      gainNodes.push(node);
      return node;
    });

    createAnalyser = vi.fn(() => {
      const node: MockAnalyserNode = {
        fftSize: 256,
        samplesToFill: [],
        connect: vi.fn((dest: unknown) => dest),
        disconnect: vi.fn(),
        getFloatTimeDomainData: vi.fn((buf: Float32Array) => {
          buf.fill(0);
          for (let i = 0; i < Math.min(buf.length, node.samplesToFill.length); i++) {
            buf[i] = node.samplesToFill[i];
          }
        }),
      };
      analyserNodes.push(node);
      return node;
    });

    createMediaElementSource = vi.fn((element: HTMLMediaElement) => {
      const node: MockMediaSourceNode = {
        element,
        connect: vi.fn((dest: unknown) => dest),
        disconnect: vi.fn(),
      };
      sourceNodes.push(node);
      return node;
    });

    createBufferSource = vi.fn(() => {
      const node: MockBufferSourceNode = {
        buffer: null,
        onended: null,
        connect: vi.fn((dest: unknown) => dest),
        disconnect: vi.fn(),
        start: vi.fn(),
        stop: vi.fn(),
      };
      bufferSourceNodes.push(node);
      return node;
    });

    decodeAudioData = vi.fn(async (buf: ArrayBuffer) => {
      return { duration: Math.max(1, buf.byteLength / 1000) } as unknown as AudioBuffer;
    });

    resume = vi.fn(async () => {
      this.state = "running";
    });

    close = vi.fn(async () => {
      this.state = "closed";
    });

    constructor() {
      contexts.push(this);
    }
  }

  Object.defineProperty(window, "AudioContext", {
    configurable: true,
    writable: true,
    value: MockAudioContext,
  });

  return {
    contexts,
    gainNodes,
    analyserNodes,
    sourceNodes,
    bufferSourceNodes,
    AudioCtxCtor: MockAudioContext,
  };
}

function createFakeMediaElement(initialRate = 1): HTMLMediaElement {
  return {
    volume: 1,
    playbackRate: initialRate,
    preservesPitch: false,
  } as unknown as HTMLMediaElement;
}

describe("WebAudioEngine", () => {
  const origAudioContext = window.AudioContext;

  beforeEach(() => {
    vi.restoreAllMocks();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      writable: true,
      value: origAudioContext,
    });
  });

  it("dbToLinear converts decibels and clamps [-60..+12]", () => {
    expect(dbToLinear(-60)).toBe(0);
    expect(dbToLinear(-90)).toBe(0);
    expect(dbToLinear(Number.NaN)).toBe(0);
    expect(dbToLinear(Number.NEGATIVE_INFINITY)).toBe(0);
    expect(dbToLinear(0)).toBeCloseTo(1, 6);
    expect(dbToLinear(-20)).toBeCloseTo(0.1, 6);
    expect(dbToLinear(6)).toBeCloseTo(Math.pow(10, 6 / 20), 6);
    expect(dbToLinear(12)).toBeCloseTo(Math.pow(10, 12 / 20), 6);
    expect(dbToLinear(30)).toBeCloseTo(dbToLinear(12), 6);
  });

  it("computePeakMeterDB handles Float32Array and Uint8Array samples and silence floor", () => {
    expect(computePeakMeterDB(new Float32Array(0))).toBe(-60);
    expect(computePeakMeterDB(new Uint8Array(0))).toBe(-60);

    expect(computePeakMeterDB(new Float32Array([0, 0.0005, -0.0009]))).toBe(-60);
    expect(computePeakMeterDB(new Float32Array([0, -0.5, 0.25]))).toBeCloseTo(
      20 * Math.log10(0.5),
      5
    );
    expect(computePeakMeterDB(new Float32Array([1.4, -2.0]))).toBe(0);

    expect(computePeakMeterDB(new Uint8Array([128, 128]))).toBe(-60);
    expect(computePeakMeterDB(new Uint8Array([128, 192]))).toBeCloseTo(20 * Math.log10(0.5), 5);
    expect(computePeakMeterDB(new Uint8Array([128, 255]))).toBeCloseTo(
      20 * Math.log10(127 / 128),
      5
    );
    expect(computePeakMeterDB(new Uint8Array([0, 128]))).toBe(0);
  });

  it("attaches, updates, re-routes, replaces element under same key, and detaches cleanly", () => {
    const env = installMockAudioContext();
    const engine = new WebAudioEngine();
    const el1 = createFakeMediaElement();
    const el2 = createFakeMediaElement();

    engine.attachElement("clip-1", "a1", el1, -6, false, 0.5, 1.5);

    expect(env.contexts).toHaveLength(1);
    expect(el1.preservesPitch).toBe(true);
    expect(el1.playbackRate).toBe(1.5);
    expect(env.sourceNodes).toHaveLength(1);
    expect(env.sourceNodes[0].element).toBe(el1);

    // gainNodes: [0]=masterGain, [1]=track a1 gain, [2]=clip-1 gain
    const clip1Gain = env.gainNodes[2];
    expect(clip1Gain.gain.value).toBeCloseTo(dbToLinear(-6) * 0.5, 6);
    expect(env.sourceNodes[0].connect).toHaveBeenCalledWith(clip1Gain);
    expect(clip1Gain.connect).toHaveBeenCalledWith(env.gainNodes[1]);

    // Same key & same element -> updates gain and clamps playbackRate without creating a new source.
    engine.attachElement("clip-1", "a1", el1, 0, true, 1, 99);
    expect(env.sourceNodes).toHaveLength(1);
    expect(clip1Gain.gain.value).toBe(0);
    expect(el1.playbackRate).toBe(16);

    // Same key & same element moved to another track -> disconnects clipGain and reconnects to track a2.
    engine.attachElement("clip-1", "a2", el1, 0, false, 1, 1);
    expect(env.sourceNodes).toHaveLength(1);
    expect(clip1Gain.disconnect).toHaveBeenCalledTimes(1);
    const trackA2Gain = env.gainNodes[3];
    expect(clip1Gain.connect).toHaveBeenLastCalledWith(trackA2Gain);

    // Replacing element under same key (existing.element !== element) disconnects old source & creates new one.
    engine.attachElement("clip-1", "a2", el2, 0, false, 0.75, 0.01);
    expect(env.sourceNodes[0].disconnect).toHaveBeenCalledTimes(1);
    expect(clip1Gain.disconnect).toHaveBeenCalledTimes(2);
    expect(env.sourceNodes).toHaveLength(2);
    expect(env.sourceNodes[1].element).toBe(el2);
    const clip1GainNew = env.gainNodes[4];
    expect(clip1GainNew.gain.value).toBeCloseTo(0.75, 6);
    expect(el2.playbackRate).toBe(0.1);
    expect(env.sourceNodes[1].connect).toHaveBeenCalledWith(clip1GainNew);
    expect(clip1GainNew.connect).toHaveBeenCalledWith(trackA2Gain);

    // detachElement disconnects and removes; detaching missing key is a no-op.
    engine.detachElement("clip-1");
    expect(env.sourceNodes[1].disconnect).toHaveBeenCalledTimes(1);
    expect(clip1GainNew.disconnect).toHaveBeenCalledTimes(1);
    engine.detachElement("missing-key");

    engine.dispose();
  });

  it("enforces syncTrackMix solo/mute precedence and ignores video tracks", () => {
    const env = installMockAudioContext();
    const engine = new WebAudioEngine();
    const el1 = createFakeMediaElement();
    const el2 = createFakeMediaElement();
    const el3 = createFakeMediaElement();

    engine.attachElement("c1", "a1", el1);
    engine.attachElement("c2", "a2", el2);
    engine.attachElement("c3", "a3", el3);

    const gainA1 = env.gainNodes[1];
    const gainA2 = env.gainNodes[3];
    const gainA3 = env.gainNodes[5];

    const baseTracks: Track[] = [
      { id: "v1", kind: "video", name: "V1", muted: false, solo: true, gain_db: -6, clips: [] },
      { id: "a1", kind: "audio", name: "A1", muted: false, solo: false, gain_db: 0, clips: [] },
      { id: "a2", kind: "audio", name: "A2", muted: true, solo: false, gain_db: 3, clips: [] },
      { id: "a3", kind: "audio", name: "A3", muted: false, solo: false, gain_db: -6, clips: [] },
    ];

    engine.syncTrackMix(baseTracks);
    expect(gainA1.gain.value).toBeCloseTo(1, 6);
    expect(gainA2.gain.value).toBe(0);
    expect(gainA3.gain.value).toBeCloseTo(dbToLinear(-6), 6);

    engine.syncTrackMix([
      baseTracks[0],
      baseTracks[1],
      { ...baseTracks[2], solo: true, muted: true },
      { ...baseTracks[3], solo: true, muted: false, gain_db: 6 },
    ]);
    expect(gainA1.gain.value).toBe(0);
    expect(gainA2.gain.value).toBe(0);
    expect(gainA3.gain.value).toBeCloseTo(dbToLinear(6), 6);

    engine.syncTrackMix([
      { id: "a4", kind: "audio", name: "A4", muted: false, solo: false, gain_db: -12, clips: [] },
    ]);
    const el4 = createFakeMediaElement();
    engine.attachElement("c4", "a4", el4);
    const gainA4 = env.gainNodes[7];
    expect(gainA4.gain.value).toBeCloseTo(dbToLinear(-12), 6);

    engine.dispose();
  });

  it("reads track and master peak meters, resumes suspended context, resets project graph without closing context, and disposes", async () => {
    const env = installMockAudioContext("suspended");
    const engine = new WebAudioEngine();

    expect(engine.getMasterLevelDB()).toBe(-60);
    expect(engine.getTrackLevelDB("a1")).toBe(-60);

    await engine.resume();
    expect(env.contexts).toHaveLength(1);
    expect(env.contexts[0].resume).toHaveBeenCalledTimes(1);
    expect(env.contexts[0].state).toBe("running");

    const el = createFakeMediaElement();
    engine.attachElement("c1", "a1", el);

    env.analyserNodes[0].samplesToFill = [0, 0.5, -0.25];
    env.analyserNodes[1].samplesToFill = [0.25, -0.1];

    expect(engine.getMasterLevelDB()).toBeCloseTo(20 * Math.log10(0.5), 5);
    expect(engine.getTrackLevelDB("a1")).toBeCloseTo(20 * Math.log10(0.25), 5);

    engine.resetProjectGraph();
    expect(env.sourceNodes[0].disconnect).toHaveBeenCalled();
    expect(env.gainNodes[1].disconnect).toHaveBeenCalled();
    expect(env.analyserNodes[1].disconnect).toHaveBeenCalled();
    expect(env.contexts[0].close).not.toHaveBeenCalled();
    expect(engine.getTrackLevelDB("a1")).toBe(-60);

    const elNext = createFakeMediaElement();
    engine.attachElement("c2", "a1", elNext);
    expect(env.contexts).toHaveLength(1);

    engine.dispose();
    expect(env.contexts[0].close).toHaveBeenCalledTimes(1);
    expect(engine.getMasterLevelDB()).toBe(-60);
  });

  it("throttles HTMLAudio fallback scrub grains and pauses element cleanly after 55ms or stopScrubGrains", () => {
    vi.useFakeTimers();
    installMockAudioContext("running");
    const engine = new WebAudioEngine();
    const el = createFakeMediaElement() as HTMLMediaElement & {
      currentTime: number;
      paused: boolean;
      seeking: boolean;
    };
    el.currentTime = 0;
    el.paused = true;
    el.seeking = false;
    el.play = vi.fn(async () => {
      el.paused = false;
    });
    el.pause = vi.fn(() => {
      el.paused = true;
    });

    engine.attachElement("scrub-1", "a1", el);
    engine.triggerScrubGrain("scrub-1", el, 1.25);
    expect(el.currentTime).toBe(1.25);
    expect(el.play).toHaveBeenCalledTimes(1);

    engine.triggerScrubGrain("scrub-1", el, 1.26);
    expect(el.play).toHaveBeenCalledTimes(1);

    el.paused = false;
    vi.advanceTimersByTime(60);
    expect(el.pause).toHaveBeenCalledTimes(1);

    el.paused = true;
    engine.triggerScrubGrain("scrub-1", el, 2.5);
    el.paused = false;
    engine.stopScrubGrains(false);
    vi.advanceTimersByTime(60);
    expect(el.pause).toHaveBeenCalledTimes(1);

    engine.dispose();
    vi.useRealTimers();
  });

  it("decodes PCM buffers with LRU 8-entry eviction, 60MB cap, abort on reset, and 45ms + 6ms fade scrub grains", async () => {
    const env = installMockAudioContext("running");
    const engine = new WebAudioEngine();
    const fetchMock = vi.fn<typeof fetch>(
      async () =>
        ({
          ok: true,
          headers: new Headers({ "content-length": "4000" }),
          arrayBuffer: async () => new ArrayBuffer(4000),
        }) as unknown as Response
    );
    vi.stubGlobal("fetch", fetchMock);
    expect
      .soft(await engine.decodeAudioUrl("long-mp3", "http://localhost/long.mp3", 1800000))
      .toBeNull();
    expect.soft(fetchMock).not.toHaveBeenCalled();

    // Decode 9 distinct keys -> LRU caps at 8 and evicts oldest ("m-0")
    for (let i = 0; i < 9; i++) {
      const buf = await engine.decodeAudioUrl(`m-${i}`, `http://localhost/m-${i}.mp3`);
      expect(buf).not.toBeNull();
    }
    expect(engine.getPcmBufferCount()).toBe(8);
    expect(engine.hasPcmBuffer("m-0")).toBe(false);
    expect(engine.hasPcmBuffer("m-8")).toBe(true);

    // Touch "m-1" via cached lookup so "m-2" becomes oldest, then decode "m-9"
    await engine.decodeAudioUrl("m-1", "http://localhost/m-1.mp3");
    await engine.decodeAudioUrl("m-9", "http://localhost/m-9.mp3");
    expect(engine.hasPcmBuffer("m-1")).toBe(true);
    expect(engine.hasPcmBuffer("m-2")).toBe(false);

    // 60MB Content-Length guard rejects oversized payloads before arrayBuffer()
    fetchMock.mockResolvedValueOnce({
      ok: true,
      headers: new Headers({ "content-length": String(61 * 1024 * 1024) }),
      arrayBuffer: async () => new ArrayBuffer(10),
    } as unknown as Response);
    expect(await engine.decodeAudioUrl("too-big-hdr", "http://localhost/big.wav")).toBeNull();
    expect(engine.hasPcmBuffer("too-big-hdr")).toBe(false);
    const fetchCount = fetchMock.mock.calls.length;
    await engine.decodeAudioUrl("too-big-hdr", "http://localhost/big.wav");
    expect(fetchMock).toHaveBeenCalledTimes(fetchCount);

    // 60MB decoded ArrayBuffer byteLength guard
    fetchMock.mockResolvedValueOnce({
      ok: true,
      headers: new Headers(),
      arrayBuffer: async () => ({ byteLength: 61 * 1024 * 1024 }) as ArrayBuffer,
    } as unknown as Response);
    expect(await engine.decodeAudioUrl("too-big-buf", "http://localhost/big2.wav")).toBeNull();

    // Trigger PCM scrub grain -> spawns AudioBufferSourceNode with 45ms duration & 6ms fade-in/out
    const el = createFakeMediaElement() as HTMLMediaElement & {
      currentTime: number;
      paused: boolean;
      seeking: boolean;
    };
    el.seeking = false;
    el.play = vi.fn(async () => {});
    engine.attachElement("clip-1", "a1", el);
    engine.triggerScrubGrain("clip-1", el, 1.2, "m-8");

    expect(el.play).not.toHaveBeenCalled();
    expect(env.bufferSourceNodes).toHaveLength(1);
    const grainSrc = env.bufferSourceNodes[0];
    expect(grainSrc.start).toHaveBeenCalledWith(1.5, 1.2, 0.045);

    const grainGain = env.gainNodes[env.gainNodes.length - 1];
    expect(grainGain.gain.setValueAtTime).toHaveBeenNthCalledWith(1, 0, 1.5);
    expect(grainGain.gain.linearRampToValueAtTime).toHaveBeenNthCalledWith(1, 1, 1.506);
    expect(grainGain.gain.setValueAtTime).toHaveBeenNthCalledWith(2, 1, 1.5 + 0.039);
    expect(grainGain.gain.linearRampToValueAtTime).toHaveBeenNthCalledWith(2, 0, 1.545);

    // stopScrubGrains stops & disconnects active AudioBufferSourceNodes
    engine.stopScrubGrains(true);
    expect(grainSrc.stop).toHaveBeenCalledTimes(1);
    expect(grainSrc.disconnect).toHaveBeenCalledTimes(1);

    // In-flight decode aborted cleanly by resetProjectGraph()
    let capturedSignal: AbortSignal | null | undefined;
    let resolveFetch!: (v: Response) => void;
    fetchMock.mockImplementationOnce((_input: string | URL | Request, init?: RequestInit) => {
      capturedSignal = init?.signal;
      return new Promise<Response>((res) => {
        resolveFetch = res;
      });
    });
    const pendingDecode = engine.decodeAudioUrl("m-abort", "http://localhost/abort.mp3");
    expect(capturedSignal?.aborted).toBe(false);
    engine.resetProjectGraph();
    expect(capturedSignal?.aborted).toBe(true);
    expect(engine.getPcmBufferCount()).toBe(0);
    resolveFetch({
      ok: true,
      headers: new Headers(),
      arrayBuffer: async () => new ArrayBuffer(1024),
    } as unknown as Response);
    expect(await pendingDecode).toBeNull();
    expect(engine.hasPcmBuffer("m-abort")).toBe(false);

    // Decoded PCM byte budget (60 MiB) evicts oldest cached entry even when count <= 8.
    const bigDecodeCtx = env.contexts[0];
    bigDecodeCtx.decodeAudioData.mockImplementationOnce(
      async () =>
        ({
          duration: 100,
          length: 10_000_000,
          numberOfChannels: 1,
        }) as unknown as AudioBuffer
    );
    fetchMock.mockResolvedValueOnce({
      ok: true,
      headers: new Headers(),
      arrayBuffer: async () => new ArrayBuffer(1024),
    } as unknown as Response);
    await engine.decodeAudioUrl("m-huge-1", "http://localhost/h1.mp3");
    expect(engine.hasPcmBuffer("m-huge-1")).toBe(true);

    bigDecodeCtx.decodeAudioData.mockImplementationOnce(
      async () =>
        ({
          duration: 100,
          length: 10_000_000,
          numberOfChannels: 1,
        }) as unknown as AudioBuffer
    );
    fetchMock.mockResolvedValueOnce({
      ok: true,
      headers: new Headers(),
      arrayBuffer: async () => new ArrayBuffer(1024),
    } as unknown as Response);
    await engine.decodeAudioUrl("m-huge-2", "http://localhost/h2.mp3");
    expect(engine.hasPcmBuffer("m-huge-2")).toBe(true);
    expect(engine.hasPcmBuffer("m-huge-1")).toBe(false);
    bigDecodeCtx.decodeAudioData.mockImplementationOnce(
      async () => ({ length: 10_000_000, numberOfChannels: 2 }) as AudioBuffer
    );
    fetchMock.mockResolvedValueOnce({
      ok: true,
      headers: new Headers(),
      arrayBuffer: async () => new ArrayBuffer(20),
    } as Response);
    expect(await engine.decodeAudioUrl("over-budget", "http://localhost/huge.mp3")).toBeNull();
    expect(engine.hasPcmBuffer("m-huge-2")).toBe(true);

    engine.dispose();
  });
});
