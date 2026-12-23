import { describe, expect, it } from "vitest";
import type { Clip, ProjectDocument, Track } from "../../../contracts/generated";
import {
  activeClipsAtTime,
  collectSnapTargets,
  computeClipSourceTimeMs,
  computeDocumentDurationMs,
  formatTimecode,
  frameDurationMs,
  msToPx,
  pxToMs,
  snapTimeMs,
  stepFrames,
} from "./timelineMath";

function makeClip(overrides: Partial<Clip> = {}): Clip {
  return {
    id: "clip-1",
    track_id: "v1",
    kind: "video",
    name: "Clip 1",
    start_ms: 0,
    duration_ms: 2000,
    source_start_ms: 0,
    opacity: 1,
    ...overrides,
  };
}

function makeDoc(tracks: Track[], extra: Partial<ProjectDocument> = {}): ProjectDocument {
  return {
    schema_version: 1,
    revision: 1,
    width: 1920,
    height: 1080,
    fps: 30,
    media_bin: [],
    tracks,
    markers: [],
    updated_at: 1,
    ...extra,
  };
}

describe("timelineMath", () => {
  it("plays embedded audio once and respects explicit silence", () => {
    const clip = makeClip({ media_id: "m", media_path: "tone.mp4" });
    const video: Track = { id: "v1", name: "V", kind: "video", clips: [clip] };
    const doc = makeDoc([video], {
      media_bin: [
        { id: "m", name: "tone", kind: "video", media_path: "tone.mp4", has_audio: true },
      ],
    });
    const ids = () => activeClipsAtTime(doc, 100).audios.map((a) => a.clip.id);
    expect(ids()).toEqual([clip.id]);
    for (const extra of [{ muted: true }, { freeze: true }, { link_id: "pair" }]) {
      video.clips = [{ ...clip, ...extra }];
      expect(ids()).toEqual([]);
    }
    video.clips = [clip];
    video.muted = true;
    expect(ids()).toEqual([]);
    video.muted = false;
    doc.media_bin[0].has_audio = false;
    expect(ids()).toEqual([]);
    doc.media_bin[0].has_audio = true;
    const audio: Track = { id: "a", name: "A", kind: "audio", solo: true, clips: [] };
    doc.tracks.push(audio);
    expect(ids()).toEqual([]);
    audio.solo = false;
    audio.clips = [{ ...clip, id: "detached", track_id: "a", kind: "audio" }];
    expect(ids()).toEqual(["detached"]);
    audio.muted = true;
    expect(ids()).toEqual([]);
  });
  it("converts between milliseconds and pixels safely", () => {
    expect(msToPx(2500, 80)).toBe(200);
    expect(pxToMs(200, 80)).toBe(2500);
    expect(pxToMs(-50, 80)).toBe(0);
    expect(pxToMs(100, 0)).toBe(0);
    expect(pxToMs(100, -10)).toBe(0);
  });

  it("computes frame durations and frame stepping clamped at zero", () => {
    expect(frameDurationMs(30)).toBe(33);
    expect(frameDurationMs(25)).toBe(40);
    expect(frameDurationMs(0)).toBe(33);

    expect(stepFrames(100, 30, 1)).toBe(133);
    expect(stepFrames(100, 30, -1)).toBe(67);
    expect(stepFrames(10, 30, -5)).toBe(0);
  });

  it("formats HH:MM:SS:FF timecodes across frame rates", () => {
    expect(formatTimecode(0, 30)).toBe("00:00:00:00");
    expect(formatTimecode(3661_500, 30)).toBe("01:01:01:15");
    expect(formatTimecode(1_250, 24)).toBe("00:00:01:06");
    expect(formatTimecode(1_500, 60)).toBe("00:00:01:30");
    expect(formatTimecode(-200, 30)).toBe("00:00:00:00");
  });

  it("computes total document duration across all tracks", () => {
    expect(computeDocumentDurationMs(null)).toBe(0);
    const doc = makeDoc([
      {
        id: "v1",
        kind: "video",
        name: "V1",
        clips: [makeClip({ id: "c1", start_ms: 500, duration_ms: 1500 })],
      },
      {
        id: "a1",
        kind: "audio",
        name: "A1",
        clips: [
          makeClip({ id: "c2", track_id: "a1", kind: "audio", start_ms: 1000, duration_ms: 4000 }),
        ],
      },
    ]);
    expect(computeDocumentDurationMs(doc)).toBe(5000);
  });

  it("collects snap targets and snaps candidates within threshold", () => {
    const doc = makeDoc(
      [
        {
          id: "v1",
          kind: "video",
          name: "V1",
          clips: [
            makeClip({ id: "c1", start_ms: 1000, duration_ms: 2000 }),
            makeClip({ id: "c2", start_ms: 5000, duration_ms: 1000 }),
          ],
        },
      ],
      {
        in_point_ms: 250,
        out_point_ms: 7500,
        markers: [{ id: "m1", time_ms: 4200, name: "Beat" }],
      }
    );

    const targets = collectSnapTargets(doc, 2400, new Set(["c2"]));
    expect(targets).toEqual([0, 250, 1000, 2400, 3000, 4200, 7500]);

    expect(snapTimeMs(2980, targets, 50, true)).toBe(3000);
    expect(snapTimeMs(2900, targets, 50, true)).toBe(2900);
    expect(snapTimeMs(2980, targets, 50, false)).toBe(2980);
    expect(snapTimeMs(-25, targets, 50, false)).toBe(0);
  });

  it("computes source timestamps for normal, reversed, and freeze clips", () => {
    const normal = makeClip({ start_ms: 1000, duration_ms: 2000, source_start_ms: 500 });
    expect(computeClipSourceTimeMs(normal, 1000)).toBe(500);
    expect(computeClipSourceTimeMs(normal, 1750)).toBe(1250);
    expect(computeClipSourceTimeMs(normal, 5000)).toBe(2500);

    const reversed = makeClip({
      start_ms: 1000,
      duration_ms: 2000,
      source_start_ms: 500,
      reversed: true,
    });
    expect(computeClipSourceTimeMs(reversed, 1000)).toBe(2500);
    expect(computeClipSourceTimeMs(reversed, 1750)).toBe(1750);
    expect(computeClipSourceTimeMs(reversed, 3000)).toBe(500);

    const freeze = makeClip({
      start_ms: 1000,
      duration_ms: 2000,
      source_start_ms: 900,
      freeze: true,
    });
    expect(computeClipSourceTimeMs(freeze, 1000)).toBe(900);
    expect(computeClipSourceTimeMs(freeze, 2500)).toBe(900);
  });

  it("filters active clips by visibility, track mute/solo, and clip mute/freeze", () => {
    const doc = makeDoc([
      {
        id: "v1",
        kind: "video",
        name: "V1",
        clips: [makeClip({ id: "cv1", start_ms: 0, duration_ms: 3000 })],
      },
      {
        id: "v2",
        kind: "video",
        name: "V2",
        hidden: true,
        clips: [makeClip({ id: "cv2", track_id: "v2", start_ms: 0, duration_ms: 3000 })],
      },
      {
        id: "a1",
        kind: "audio",
        name: "A1",
        solo: true,
        clips: [
          makeClip({ id: "ca1", track_id: "a1", kind: "audio", start_ms: 0, duration_ms: 3000 }),
          makeClip({
            id: "ca1-muted",
            track_id: "a1",
            kind: "audio",
            start_ms: 0,
            duration_ms: 3000,
            muted: true,
          }),
          makeClip({
            id: "ca1-freeze",
            track_id: "a1",
            kind: "audio",
            start_ms: 0,
            duration_ms: 3000,
            freeze: true,
          }),
        ],
      },
      {
        id: "a2",
        kind: "audio",
        name: "A2",
        clips: [
          makeClip({ id: "ca2", track_id: "a2", kind: "audio", start_ms: 0, duration_ms: 3000 }),
        ],
      },
    ]);

    const res = activeClipsAtTime(doc, 1000);
    expect(res.visuals.map((v) => v.clip.id)).toEqual(["cv1"]);
    expect(res.audios.map((a) => a.clip.id)).toEqual(["ca1"]);

    // End boundary is exclusive.
    const atEnd = activeClipsAtTime(doc, 3000);
    expect(atEnd.visuals).toEqual([]);
    expect(atEnd.audios).toEqual([]);
  });
});
