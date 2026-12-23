import { describe, expect, it } from "vitest";
import type { ProjectDocument } from "../../../contracts/generated";
import { applyOptimisticOps } from "./optimisticOps";

function makeDoc(): ProjectDocument {
  return {
    schema_version: 2,
    revision: 7,
    width: 1920,
    height: 1080,
    fps: 30,
    media_folders: ["B-Roll"],
    media_bin: [
      {
        id: "m1",
        media_path: "C:/media/v1.mp4",
        name: "v1.mp4",
        folder: "B-Roll",
        kind: "video",
        duration_ms: 10000,
        has_audio: true,
      },
      {
        id: "m2",
        media_path: "C:/media/v2.mp4",
        name: "v2.mp4",
        kind: "video",
        duration_ms: 8000,
        has_audio: true,
      },
    ],
    tracks: [
      {
        id: "v1",
        kind: "video",
        name: "Video 1",
        clips: [
          {
            id: "c1",
            track_id: "v1",
            kind: "video",
            media_id: "m1",
            name: "Shot 1",
            start_ms: 0,
            duration_ms: 3000,
            source_start_ms: 1000,
            source_dur_ms: 10000,
            link_id: "L1",
            keyframes: [
              {
                property: "opacity",
                points: [
                  { time_ms: 0, value: 0.0, easing: "linear" },
                  { time_ms: 3000, value: 1.0, easing: "linear" },
                ],
              },
            ],
          },
          {
            id: "c2",
            track_id: "v1",
            kind: "video",
            media_id: "m2",
            name: "Shot 2",
            start_ms: 3000,
            duration_ms: 3000,
            source_start_ms: 500,
            source_dur_ms: 8000,
            link_id: "L2",
          },
        ],
      },
      {
        id: "a1",
        kind: "audio",
        name: "Audio 1",
        clips: [
          {
            id: "a-c1",
            track_id: "a1",
            kind: "audio",
            media_id: "m1",
            name: "Shot 1 Audio",
            start_ms: 0,
            duration_ms: 3000,
            source_start_ms: 1000,
            source_dur_ms: 10000,
            link_id: "L1",
          },
          {
            id: "a-c2",
            track_id: "a1",
            kind: "audio",
            media_id: "m2",
            name: "Shot 2 Audio",
            start_ms: 3000,
            duration_ms: 3000,
            source_start_ms: 500,
            source_dur_ms: 8000,
            link_id: "L2",
          },
        ],
      },
    ],
    markers: [{ id: "mk1", time_ms: 1500, name: "Beat", color: "#ff0" }],
    updated_at: 100,
  };
}

describe("applyOptimisticOps", () => {
  it("never mutates input doc and preserves revision", () => {
    const doc = makeDoc();
    const frozenSnapshot = JSON.stringify(doc);

    const next = applyOptimisticOps(doc, [
      { op: "move_clip", clip_id: "c1", delta_ms: 500 },
      { op: "update_clip", clip_id: "c2", opacity: 0.4, clear_keyframes: true },
    ]);

    expect(JSON.stringify(doc)).toBe(frozenSnapshot);
    expect(next.revision).toBe(7);
  });

  it("handles add_clip with deterministic __opt_ id and occlusion overwrite", () => {
    const doc = makeDoc();
    const next = applyOptimisticOps(doc, [
      {
        op: "add_clip",
        track_id: "v1",
        clip: {
          id: "",
          track_id: "v1",
          kind: "solid",
          name: "Overlay",
          start_ms: 1000,
          duration_ms: 1000,
          solid_color: "#ffffff",
        },
      },
    ]);

    const v1Clips = next.tracks[0].clips;
    expect(v1Clips.map((c) => c.id)).toEqual(["c1", "__opt_1", "c1-r", "c2"]);
    expect(v1Clips[0].duration_ms).toBe(1000);
    expect(v1Clips[2].start_ms).toBe(2000);
    expect(v1Clips[2].duration_ms).toBe(1000);
    // Split interior preserves opacity keyframes across c1 and c1-r
    expect(v1Clips[0].keyframes?.[0].points).toEqual([
      { time_ms: 0, value: 0, easing: "linear" },
      { time_ms: 1000, value: 1 / 3, easing: "linear" },
    ]);
    expect(v1Clips[2].keyframes?.[0].points[0].value).toBeCloseTo(2 / 3, 4);
  });

  it("moves, ripples, and trims linked clips with keyframe shifting", () => {
    const doc = makeDoc();
    const moved = applyOptimisticOps(doc, [
      { op: "move_clip", clip_id: "c1", start_ms: 500, ripple: true, keep_linked: true },
    ]);
    expect(moved.tracks[0].clips.map((c) => [c.id, c.start_ms])).toEqual([
      ["c1", 500],
      ["c2", 3500],
    ]);
    expect(moved.tracks[1].clips.map((c) => [c.id, c.start_ms])).toEqual([
      ["a-c1", 500],
      ["a-c2", 3500],
    ]);

    // Trim head of c1 by +1500ms -> start=1500, duration=1500, opacity keyframe shifted cleanly
    const trimmed = applyOptimisticOps(doc, [
      { op: "trim_clip", clip_id: "c1", start_ms: 1500, keep_linked: true },
    ]);
    const tc1 = trimmed.tracks[0].clips[0];
    expect(tc1.start_ms).toBe(1500);
    expect(tc1.duration_ms).toBe(1500);
    expect(tc1.source_start_ms).toBe(2500);
    expect(tc1.keyframes?.[0].points).toEqual([
      { time_ms: 0, value: 0.5, easing: "linear" },
      { time_ms: 1500, value: 1.0, easing: "linear" },
    ]);
    expect(trimmed.tracks[1].clips[0].start_ms).toBe(1500);
    expect(trimmed.tracks[1].clips[0].duration_ms).toBe(1500);
  });

  it("applies roll_edit across linked tracks with 100ms min duration and source clamping", () => {
    const doc = makeDoc();
    // Request huge +5000ms roll: right clip (c2) has duration 3000ms -> max roll is 2900ms (leaving 100ms)
    const rolled = applyOptimisticOps(doc, [
      {
        op: "roll_edit",
        left_clip_id: "c1",
        right_clip_id: "c2",
        delta_ms: 5000,
        keep_linked: true,
      },
    ]);
    expect(rolled.tracks[0].clips[0].duration_ms).toBe(5900);
    expect(rolled.tracks[0].clips[1].start_ms).toBe(5900);
    expect(rolled.tracks[0].clips[1].duration_ms).toBe(100);
    expect(rolled.tracks[1].clips[0].duration_ms).toBe(5900);
    expect(rolled.tracks[1].clips[1].duration_ms).toBe(100);

    // Request -1000ms roll: right clip (c2) has source_start_ms 500 -> clamped to -500ms
    const rolledLeft = applyOptimisticOps(doc, [
      { op: "roll_edit", left_clip_id: "c1", right_clip_id: "c2", delta_ms: -1000 },
    ]);
    expect(rolledLeft.tracks[0].clips[0].duration_ms).toBe(2500);
    expect(rolledLeft.tracks[0].clips[1].start_ms).toBe(2500);
    expect(rolledLeft.tracks[0].clips[1].duration_ms).toBe(3500);
    expect(rolledLeft.tracks[0].clips[1].source_start_ms).toBe(0);
  });

  it("splits clips with the server part id and slices keyframes", () => {
    const doc = makeDoc();
    const split = applyOptimisticOps(doc, [
      { op: "split_clip", clip_id: "c1", split_time_ms: 1500, keep_linked: true },
    ]);
    const vClips = split.tracks[0].clips;
    expect(vClips[0].id).toBe("c1");
    expect(vClips[0].duration_ms).toBe(1500);
    expect(vClips[1].id).toBe("c1-part");
    expect(vClips[1].start_ms).toBe(1500);
    expect(vClips[1].duration_ms).toBe(1500);
    expect(vClips[1].source_start_ms).toBe(2500);
    expect(vClips[0].keyframes?.[0].points[1].value).toBeCloseTo(0.5, 5);
    expect(vClips[1].keyframes?.[0].points[0].value).toBeCloseTo(0.5, 5);
    // Linked audio split gets matching new link_id
    expect(vClips[1].link_id).toBeTruthy();
    expect(split.tracks[1].clips[1].link_id).toBe(vClips[1].link_id);
  });

  it("handles update_clip fields, delete_clips ripple, duplicate_clip, and close_gaps", () => {
    const doc = makeDoc();
    const updated = applyOptimisticOps(doc, [
      {
        op: "update_clip",
        clip_ids: ["c1", "c2"],
        gain_db: -6,
        grade: { look_id: "cinematic", exposure: 0.2 },
        transition_in: { kind: "dissolve", duration_ms: 400 },
        fade_in_ms: 200,
        fade_out_ms: 300,
        fade_in_curve: "ease_in",
        fade_out_curve: "ease_out",
        speed: 2,
      },
    ]);
    expect(updated.tracks[0].clips[0].gain_db).toBe(-6);
    expect(updated.tracks[0].clips[0].grade?.look_id).toBe("cinematic");
    expect(updated.tracks[0].clips[1].transition_in?.kind).toBe("dissolve");
    expect(updated.tracks[0].clips[0].speed).toBe(2);

    const cleared = applyOptimisticOps(updated, [
      {
        op: "update_clip",
        clip_id: "c1",
        clear_grade: true,
        clear_transition_in: true,
        clear_keyframes: true,
      },
    ]);
    expect(cleared.tracks[0].clips[0].grade).toBeUndefined();
    expect(cleared.tracks[0].clips[0].transition_in).toBeUndefined();
    expect(cleared.tracks[0].clips[0].keyframes).toBeUndefined();

    // Ripple delete c1 pulls c2 (and linked a-c2) to 0
    const deleted = applyOptimisticOps(doc, [
      { op: "delete_clips", clip_id: "c1", ripple: true, keep_linked: true },
    ]);
    expect(deleted.tracks[0].clips.map((c) => [c.id, c.start_ms])).toEqual([["c2", 0]]);
    expect(deleted.tracks[1].clips.map((c) => [c.id, c.start_ms])).toEqual([["a-c2", 0]]);

    const duped = applyOptimisticOps(doc, [{ op: "duplicate_clip", clip_id: "c2" }]);
    expect(duped.tracks[0].clips.map((c) => c.id)).toContain("c2-copy");

    const gapped = applyOptimisticOps(doc, [
      { op: "move_clip", clip_id: "c2", start_ms: 5000 },
      { op: "close_gaps", track_id: "v1" },
    ]);
    expect(gapped.tracks[0].clips[1].start_ms).toBe(3000);
  });

  it("handles tracks, markers, in/out, media folders, sequence, captions, and remove_media", () => {
    const doc = makeDoc();
    const res = applyOptimisticOps(doc, [
      { op: "add_track", track_kind: "video", track_name: "Overlay" },
      { op: "update_track", track_id: "a1", track_muted: true, track_gain_db: -9 },
      { op: "add_marker", marker: { id: "", time_ms: 500, name: "Intro" } },
      { op: "delete_marker", marker_id: "mk1" },
      { op: "set_in_out", in_point_ms: 200, out_point_ms: 4000 },
      { op: "manage_media_folders", folder_action: "add", folder_name: "Music" },
      {
        op: "manage_media_folders",
        folder_action: "rename",
        folder_name: "B-Roll",
        new_folder_name: "Footage",
      },
      { op: "update_media_meta", media_id: "m2", folder: "Music", notes: "Main" },
      { op: "update_sequence", width: 1080, height: 1920, fps: 60 },
      {
        op: "update_captions",
        captions_enabled: true,
        caption_blocks: [{ id: "", start_ms: 0, end_ms: 1000, text: "Hi" }],
      },
    ]);

    expect(res.tracks.map((t) => t.id)).toEqual(["v1", "v2", "a1"]);
    expect(res.tracks[2].muted).toBe(true);
    expect(res.tracks[2].gain_db).toBe(-9);
    expect(res.markers).toHaveLength(1);
    expect(res.markers[0].name).toBe("Intro");
    expect(res.in_point_ms).toBe(200);
    expect(res.out_point_ms).toBe(4000);
    expect(res.media_folders).toEqual(["Footage", "Music"]);
    expect(res.media_bin[0].folder).toBe("Footage");
    expect(res.media_bin[1].folder).toBe("Music");
    expect(res.media_bin[1].notes).toBe("Main");
    expect(res.width).toBe(1080);
    expect(res.height).toBe(1920);
    expect(res.fps).toBe(60);
    expect(res.captions?.blocks?.[0].id).toMatch(/^__opt_cap_/);

    // Delete folder clears media_bin[].folder; reorder & delete track; remove unused media
    const cleaned = applyOptimisticOps(res, [
      { op: "manage_media_folders", folder_action: "delete", folder_name: "Footage" },
      { op: "reorder_tracks", track_order: ["v2", "v1", "a1"] },
      { op: "delete_track", track_id: "v2" },
      { op: "delete_clips", clip_id: "c2" },
      { op: "remove_media", media_id: "m2" },
      { op: "set_in_out", clear_in_out: true },
    ]);
    expect(cleaned.media_bin.some((m) => m.id === "m2")).toBe(false);
    expect(cleaned.media_bin[0].folder).toBeUndefined();
    expect(cleaned.tracks.map((t) => t.id)).toEqual(["v1", "a1"]);
    expect(cleaned.in_point_ms).toBeUndefined();
    expect(cleaned.out_point_ms).toBeUndefined();
  });
});

it("addresses a split part in the next edit with the same id as Go", () => {
  const doc = makeDoc();
  const result = applyOptimisticOps(doc, [
    { op: "split_clip", clip_id: "c1", split_time_ms: 1500, keep_linked: true },
    { op: "delete_clips", clip_id: "c1-part", keep_linked: true },
  ]);
  expect(result.tracks[0].clips.map((c) => c.id)).toEqual(["c1", "c2"]);
});
it("treats omitted has_audio as false like Go omitempty", () => {
  const doc = makeDoc();
  delete doc.media_bin[0].has_audio;
  doc.tracks[1].clips = [];
  const cl = doc.tracks[0].clips[0];
  delete cl.link_id;
  const result = applyOptimisticOps(doc, [{ op: "detach_audio", clip_id: "c1" }]);
  expect(result.tracks[1].clips).toHaveLength(0);
});
