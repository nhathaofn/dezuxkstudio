import type { Track } from "../../../contracts/generated";

export function dbToLinear(db: number): number {
  if (!Number.isFinite(db) || db <= -60) return 0;
  const clamped = Math.min(12, Math.max(-60, db));
  return Math.pow(10, clamped / 20);
}

export function computePeakMeterDB(samples: Float32Array | Uint8Array): number {
  if (samples.length === 0) return -60;
  let peak = 0;
  if (samples instanceof Float32Array) {
    for (let i = 0; i < samples.length; i++) {
      const a = Math.abs(samples[i]);
      if (a > peak) peak = a;
    }
  } else {
    for (let i = 0; i < samples.length; i++) {
      const norm = Math.abs((samples[i] - 128) / 128);
      if (norm > peak) peak = norm;
    }
  }
  if (peak <= 0.001) return -60;
  const db = 20 * Math.log10(peak);
  return Math.max(-60, Math.min(0, db));
}

interface AttachedMedia {
  element: HTMLMediaElement;
  source: MediaElementAudioSourceNode;
  clipGain: GainNode;
  trackId: string;
}

interface TrackAudioChain {
  gain: GainNode;
  analyser: AnalyserNode;
  buf: Float32Array<ArrayBuffer>;
}

/** Manages per-track GainNode (-60..+12 dB), mute/solo mixing, and live VU meter AnalyserNodes via Web Audio API. */
export class WebAudioEngine {
  private ctx: AudioContext | null = null;
  private masterGain: GainNode | null = null;
  private masterAnalyser: AnalyserNode | null = null;
  private masterBuf: Float32Array<ArrayBuffer> = new Float32Array(new ArrayBuffer(256 * 4));
  private trackChains = new Map<string, TrackAudioChain>();
  private trackLinearGains = new Map<string, number>();
  private elements = new Map<string, AttachedMedia>();

  private ensureContext(): AudioContext | null {
    if (this.ctx && this.ctx.state !== "closed") return this.ctx;
    if (this.ctx?.state === "closed") {
      this.ctx = null;
      this.masterGain = null;
      this.masterAnalyser = null;
    }
    if (typeof window === "undefined") return null;
    const AudioCtx =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) return null;
    try {
      const ctx = new AudioCtx();
      const masterGain = ctx.createGain();
      const masterAnalyser = ctx.createAnalyser();
      masterAnalyser.fftSize = 256;
      masterGain.connect(masterAnalyser);
      masterAnalyser.connect(ctx.destination);
      this.ctx = ctx;
      this.masterGain = masterGain;
      this.masterAnalyser = masterAnalyser;
      return ctx;
    } catch {
      return null;
    }
  }

  private ensureTrackChain(trackId: string): TrackAudioChain | null {
    const ctx = this.ensureContext();
    if (!ctx || !this.masterGain) return null;
    const existing = this.trackChains.get(trackId);
    if (existing) return existing;
    const gain = ctx.createGain();
    gain.gain.value = this.trackLinearGains.get(trackId) ?? 1;
    const analyser = ctx.createAnalyser();
    analyser.fftSize = 256;
    gain.connect(analyser);
    analyser.connect(this.masterGain);
    const chain: TrackAudioChain = {
      gain,
      analyser,
      buf: new Float32Array(new ArrayBuffer(analyser.fftSize * 4)),
    };
    this.trackChains.set(trackId, chain);
    return chain;
  }

  detachElement(key: string): void {
    const existing = this.elements.get(key);
    if (!existing) return;
    try {
      existing.source.disconnect();
      existing.clipGain.disconnect();
    } catch {
      // ignore disconnect errors during teardown
    }
    this.elements.delete(key);
  }

  attachElement(
    key: string,
    trackId: string,
    element: HTMLMediaElement,
    clipGainDB = 0,
    clipMuted = false,
    fadeAlpha = 1,
    playbackRate = 1
  ): void {
    const safeFade = Math.max(0, Math.min(1, fadeAlpha));
    const linearGain = clipMuted ? 0 : dbToLinear(clipGainDB) * safeFade;
    const clampedRate = Math.max(
      0.1,
      Math.min(16, Number.isFinite(playbackRate) ? playbackRate : 1)
    );
    if ("preservesPitch" in element) {
      element.preservesPitch = true;
    }
    if (Math.abs(element.playbackRate - clampedRate) > 0.01) {
      element.playbackRate = clampedRate;
    }

    const existing = this.elements.get(key);
    if (existing) {
      if (existing.element === element) {
        if (existing.trackId !== trackId) {
          const nextChain = this.ensureTrackChain(trackId);
          if (nextChain) {
            existing.clipGain.disconnect();
            existing.clipGain.connect(nextChain.gain);
            existing.trackId = trackId;
          }
        }
        existing.clipGain.gain.value = linearGain;
        return;
      }
      this.detachElement(key);
    }

    const ctx = this.ensureContext();
    const chain = this.ensureTrackChain(trackId);
    if (!ctx || !chain) {
      element.volume = Math.min(1, linearGain);
      return;
    }

    try {
      const source = ctx.createMediaElementSource(element);
      const clipGain = ctx.createGain();
      clipGain.gain.value = linearGain;
      source.connect(clipGain);
      clipGain.connect(chain.gain);
      this.elements.set(key, { element, source, clipGain, trackId });
    } catch {
      // Element already wired or AudioContext unsupported in test environment.
      element.volume = Math.min(1, linearGain);
    }
  }

  syncTrackMix(tracks: Track[]): void {
    const anySolo = tracks.some((tr) => tr.kind === "audio" && tr.solo);
    for (const tr of tracks) {
      if (tr.kind !== "audio") continue;
      const audible = !tr.muted && (!anySolo || Boolean(tr.solo));
      const linear = audible ? dbToLinear(tr.gain_db ?? 0) : 0;
      this.trackLinearGains.set(tr.id, linear);
      const chain = this.trackChains.get(tr.id);
      if (chain) {
        chain.gain.gain.value = linear;
      }
    }
  }

  getTrackLevelDB(trackId: string): number {
    const chain = this.trackChains.get(trackId);
    if (!chain) return -60;
    if (typeof chain.analyser.getFloatTimeDomainData === "function") {
      chain.analyser.getFloatTimeDomainData(chain.buf);
      return computePeakMeterDB(chain.buf);
    }
    return -60;
  }

  getMasterLevelDB(): number {
    if (!this.masterAnalyser) return -60;
    if (typeof this.masterAnalyser.getFloatTimeDomainData === "function") {
      this.masterAnalyser.getFloatTimeDomainData(this.masterBuf);
      return computePeakMeterDB(this.masterBuf);
    }
    return -60;
  }

  async resume(): Promise<void> {
    const ctx = this.ensureContext();
    if (ctx && ctx.state === "suspended") {
      try {
        await ctx.resume();
      } catch {
        // ignore autoplay policy block
      }
    }
  }

  /** Disconnects and clears all clip sources and track buses while keeping AudioContext reusable across projects. */
  resetProjectGraph(): void {
    for (const att of this.elements.values()) {
      try {
        att.source.disconnect();
        att.clipGain.disconnect();
      } catch {
        // ignore
      }
    }
    this.elements.clear();
    for (const chain of this.trackChains.values()) {
      try {
        chain.gain.disconnect();
        chain.analyser.disconnect();
      } catch {
        // ignore
      }
    }
    this.trackChains.clear();
    this.trackLinearGains.clear();
  }

  dispose(): void {
    this.resetProjectGraph();
    if (this.ctx) {
      void this.ctx.close();
      this.ctx = null;
    }
    this.masterGain = null;
    this.masterAnalyser = null;
  }
}

export const editorAudioEngine = new WebAudioEngine();
