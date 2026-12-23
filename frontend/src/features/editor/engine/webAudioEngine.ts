import type { Track } from "../../../contracts/generated";

const MAX_PCM_BUFFERS = 8;
const MAX_PENDING_DECODES = 2;
const DECODE_RETRY_MS = 30_000;
const MAX_PCM_BYTES = 60 * 1024 * 1024;
const SCRUB_GRAIN_DURATION_SEC = 0.045;
const SCRUB_GRAIN_FADE_SEC = 0.006;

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

interface ActiveGrainSource {
  source: AudioBufferSourceNode;
  gain: GainNode;
}

/** Manages per-track GainNode (-60..+12 dB), mute/solo mixing, PCM scrub grains, and live VU meter AnalyserNodes. */
export class WebAudioEngine {
  private ctx: AudioContext | null = null;
  private masterGain: GainNode | null = null;
  private masterAnalyser: AnalyserNode | null = null;
  private masterBuf: Float32Array<ArrayBuffer> = new Float32Array(new ArrayBuffer(256 * 4));
  private trackChains = new Map<string, TrackAudioChain>();
  private trackLinearGains = new Map<string, number>();
  private elements = new Map<string, AttachedMedia>();
  private scrubLastTrigger = new Map<string, { atMs: number; targetSec: number }>();
  private scrubTimers = new Map<string, ReturnType<typeof setTimeout>>();

  private pcmBuffers = new Map<string, { buffer: AudioBuffer; byteSize: number }>();
  private pcmTotalBytes = 0;
  private decodeFailures = new Map<string, { url: string; retryAt: number }>();
  private pendingDecodes = new Map<string, AbortController>();
  private activeGrainSources = new Set<ActiveGrainSource>();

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

  private calcAudioBufferBytes(buffer: AudioBuffer): number {
    const len = Number.isFinite(buffer.length) && buffer.length > 0 ? buffer.length : 0;
    const ch =
      Number.isFinite(buffer.numberOfChannels) && buffer.numberOfChannels > 0
        ? buffer.numberOfChannels
        : 1;
    return len * ch * 4;
  }

  private touchPcmBufferLRU(mediaKey: string, buffer: AudioBuffer): void {
    const existing = this.pcmBuffers.get(mediaKey);
    if (existing) {
      this.pcmTotalBytes = Math.max(0, this.pcmTotalBytes - existing.byteSize);
      this.pcmBuffers.delete(mediaKey);
    }
    const byteSize = this.calcAudioBufferBytes(buffer);
    this.pcmBuffers.set(mediaKey, { buffer, byteSize });
    this.pcmTotalBytes += byteSize;
    while (
      this.pcmBuffers.size > MAX_PCM_BUFFERS ||
      (this.pcmTotalBytes > MAX_PCM_BYTES && this.pcmBuffers.size > 1)
    ) {
      const oldestKey = this.pcmBuffers.keys().next().value;
      if (oldestKey === undefined) break;
      const evicted = this.pcmBuffers.get(oldestKey);
      this.pcmBuffers.delete(oldestKey);
      if (evicted) {
        this.pcmTotalBytes = Math.max(0, this.pcmTotalBytes - evicted.byteSize);
      }
    }
  }

  hasPcmBuffer(mediaKey: string): boolean {
    return this.pcmBuffers.has(mediaKey);
  }

  getPcmBufferCount(): number {
    return this.pcmBuffers.size;
  }

  private isContextClosedOrMissing(): boolean {
    return !this.ctx || this.ctx.state === "closed";
  }

  /** Fetches and decodes audio PCM into a bounded LRU cache (max 8 entries, 60MB cap) for glitch-free scrub grains. */
  async decodeAudioUrl(
    mediaKey: string,
    url: string,
    durationMs?: number
  ): Promise<AudioBuffer | null> {
    if (!mediaKey || !url || typeof fetch !== "function") return null;
    const cached = this.pcmBuffers.get(mediaKey);
    if (cached) {
      this.touchPcmBufferLRU(mediaKey, cached.buffer);
      return cached.buffer;
    }
    if (this.pendingDecodes.has(mediaKey) || this.pendingDecodes.size >= MAX_PENDING_DECODES)
      return null;
    const failure = this.decodeFailures.get(mediaKey);
    if (failure?.url === url && failure.retryAt > Date.now()) return null;
    this.decodeFailures.delete(mediaKey);

    const ctx = this.ensureContext();
    if (!ctx || typeof ctx.decodeAudioData !== "function") return null;
    // AudioContext resamples decoded MP3 to its own sample rate (float32 stereo).
    if (
      durationMs !== undefined &&
      (!Number.isFinite(durationMs) ||
        durationMs <= 0 ||
        (durationMs / 1000) * (ctx.sampleRate || 48000) * 2 * 4 > MAX_PCM_BYTES)
    )
      return null;

    const ac = new AbortController();
    this.pendingDecodes.set(mediaKey, ac);
    try {
      const res = await fetch(url, { signal: ac.signal });
      if (!res.ok) return null;
      const contentLen = res.headers?.get?.("content-length");
      if (contentLen) {
        const parsedLen = Number(contentLen);
        if (Number.isFinite(parsedLen) && parsedLen > MAX_PCM_BYTES) {
          return null;
        }
      }
      const rawBuf = await res.arrayBuffer();
      if (ac.signal.aborted || rawBuf.byteLength > MAX_PCM_BYTES) {
        return null;
      }
      if (this.pendingDecodes.get(mediaKey) !== ac || this.isContextClosedOrMissing()) {
        return null;
      }
      const decoded = await ctx.decodeAudioData(rawBuf);
      if (
        ac.signal.aborted ||
        this.pendingDecodes.get(mediaKey) !== ac ||
        this.isContextClosedOrMissing()
      ) {
        return null;
      }
      if (this.calcAudioBufferBytes(decoded) > MAX_PCM_BYTES) return null;
      this.touchPcmBufferLRU(mediaKey, decoded);
      return decoded;
    } catch {
      return null;
    } finally {
      if (this.pendingDecodes.get(mediaKey) === ac) {
        this.pendingDecodes.delete(mediaKey);
        if (!this.pcmBuffers.has(mediaKey) && !ac.signal.aborted) {
          // The render loop can request the same failed decode on every frame.
          if (this.decodeFailures.size >= 64) {
            const oldest = this.decodeFailures.keys().next().value;
            if (oldest !== undefined) this.decodeFailures.delete(oldest);
          }
          this.decodeFailures.set(mediaKey, { url, retryAt: Date.now() + DECODE_RETRY_MS });
          ac.abort();
        }
      }
    }
  }

  detachElement(key: string): void {
    const t = this.scrubTimers.get(key);
    if (t) {
      clearTimeout(t);
      this.scrubTimers.delete(key);
    }
    this.scrubLastTrigger.delete(key);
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

  /** Plays a short throttled audible scrub grain via decoded PCM AudioBufferSourceNode (45ms + 6ms fades) or HTMLAudio fallback. */
  triggerScrubGrain(
    key: string,
    element: HTMLMediaElement,
    targetSec: number,
    mediaKey?: string
  ): void {
    if (!Number.isFinite(targetSec) || targetSec < 0) return;

    const bufKey = mediaKey || key;
    const pcmEntry = this.pcmBuffers.get(bufKey);
    const ctx = this.ctx && this.ctx.state !== "closed" ? this.ctx : null;

    if (pcmEntry && ctx && typeof ctx.createBufferSource === "function") {
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      const prev = this.scrubLastTrigger.get(key);
      if (prev && now - prev.atMs < 40 && Math.abs(targetSec - prev.targetSec) < 0.02) {
        return;
      }
      this.scrubLastTrigger.set(key, { atMs: now, targetSec });
      this.touchPcmBufferLRU(bufKey, pcmEntry.buffer);
      void this.resume();

      const oldTimer = this.scrubTimers.get(key);
      if (oldTimer) {
        clearTimeout(oldTimer);
        this.scrubTimers.delete(key);
      }

      const att = this.elements.get(key);
      const chain = att ? this.ensureTrackChain(att.trackId) : null;
      const dest: AudioNode | null = chain ? chain.gain : this.masterGain;
      if (!dest) return;

      const source = ctx.createBufferSource();
      source.buffer = pcmEntry.buffer;
      const grainGain = ctx.createGain();
      source.connect(grainGain);
      grainGain.connect(dest);

      const t0 = Number.isFinite(ctx.currentTime) ? ctx.currentTime : 0;
      const hasDur = Number.isFinite(pcmEntry.buffer.duration) && pcmEntry.buffer.duration > 0;
      const clampedOffset = hasDur
        ? Math.max(0, Math.min(Math.max(0, pcmEntry.buffer.duration - 0.001), targetSec))
        : Math.max(0, targetSec);
      const playDur = hasDur
        ? Math.min(
            SCRUB_GRAIN_DURATION_SEC,
            Math.max(0.001, pcmEntry.buffer.duration - clampedOffset)
          )
        : SCRUB_GRAIN_DURATION_SEC;

      if (
        typeof grainGain.gain.setValueAtTime === "function" &&
        typeof grainGain.gain.linearRampToValueAtTime === "function"
      ) {
        const fadeInEnd = t0 + Math.min(SCRUB_GRAIN_FADE_SEC, playDur * 0.4);
        const fadeOutStart = Math.max(fadeInEnd, t0 + playDur - SCRUB_GRAIN_FADE_SEC);
        grainGain.gain.setValueAtTime(0, t0);
        grainGain.gain.linearRampToValueAtTime(1, fadeInEnd);
        grainGain.gain.setValueAtTime(1, fadeOutStart);
        grainGain.gain.linearRampToValueAtTime(0, t0 + playDur);
      } else {
        grainGain.gain.value = 1;
      }

      const entry: ActiveGrainSource = { source, gain: grainGain };
      this.activeGrainSources.add(entry);
      source.onended = () => {
        this.activeGrainSources.delete(entry);
        try {
          source.disconnect();
          grainGain.disconnect();
        } catch {
          // ignore teardown errors
        }
      };
      try {
        source.start(t0, clampedOffset, playDur);
      } catch {
        this.activeGrainSources.delete(entry);
        try {
          source.disconnect();
          grainGain.disconnect();
        } catch {
          // ignore
        }
      }
      return;
    }

    if (element.seeking) return;
    const now = typeof performance !== "undefined" ? performance.now() : Date.now();
    const prev = this.scrubLastTrigger.get(key);
    if (prev && now - prev.atMs < 60 && Math.abs(targetSec - prev.targetSec) < 0.03) {
      return;
    }
    this.scrubLastTrigger.set(key, { atMs: now, targetSec });
    void this.resume();

    const oldTimer = this.scrubTimers.get(key);
    if (oldTimer) {
      clearTimeout(oldTimer);
      this.scrubTimers.delete(key);
    }

    try {
      if (Math.abs(element.currentTime - targetSec) > 0.02) {
        element.currentTime = targetSec;
      }
      if (element.paused && typeof element.play === "function") {
        void element.play()?.catch?.(() => {});
      }
    } catch {
      return;
    }

    const timer = setTimeout(() => {
      this.scrubTimers.delete(key);
      try {
        if (!element.paused && typeof element.pause === "function") {
          element.pause();
        }
      } catch {
        // ignore pause errors during teardown
      }
    }, 55);
    this.scrubTimers.set(key, timer);
  }

  /** Cancels active PCM scrub grains and pending HTMLAudio timers. */
  stopScrubGrains(pauseElements = true): void {
    for (const entry of this.activeGrainSources) {
      try {
        entry.source.onended = null;
        entry.source.stop();
        entry.source.disconnect();
        entry.gain.disconnect();
      } catch {
        // ignore already-stopped grain errors
      }
    }
    this.activeGrainSources.clear();

    for (const [key, timer] of this.scrubTimers.entries()) {
      clearTimeout(timer);
      if (pauseElements) {
        const att = this.elements.get(key);
        if (att && !att.element.paused && typeof att.element.pause === "function") {
          try {
            att.element.pause();
          } catch {
            // ignore
          }
        }
      }
    }
    this.scrubTimers.clear();
    this.scrubLastTrigger.clear();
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
    const safeFade = Number.isFinite(fadeAlpha) ? Math.max(0, Math.min(1, fadeAlpha)) : 1;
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

  /** Disconnects and clears all clip sources, PCM decode cache, and track buses while keeping AudioContext reusable. */
  resetProjectGraph(): void {
    this.stopScrubGrains(true);
    for (const ac of this.pendingDecodes.values()) {
      ac.abort();
    }
    this.pendingDecodes.clear();
    this.decodeFailures.clear();
    this.pcmBuffers.clear();
    this.pcmTotalBytes = 0;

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
