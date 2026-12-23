import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { appConfig } from "../../config/appConfig";
import {
  Actions,
  type EditorMediaCacheReadyEvent,
  type EditorProjectSnapshot,
  type EditorProjectUpdatedEvent,
  type MediaItem,
  type ProjectRecord,
} from "../../contracts/generated";
import { ActionError, rtClient } from "../../lib/rtClient";
import { useConnectionStore } from "../connection/useConnectionStore";
import { resolveEffectiveGrade } from "./core/looks";
import { useEditorStore } from "./useEditorStore";

function makeRecord(id: string, title = `Project ${id}`): ProjectRecord {
  return {
    id,
    slug: id,
    title,
    root_dir: `C:/workspace/editor/${id}`,
    width: 1920,
    height: 1080,
    fps: 30,
    duration_ms: 5000,
    created_at: 1000,
    updated_at: 1000,
  };
}

function makeMedia(id: string, overrides: Partial<MediaItem> = {}): MediaItem {
  return {
    id,
    media_path: `C:/workspace/media/${id}.mp4`,
    name: `${id}.mp4`,
    kind: "video",
    duration_ms: 5000,
    has_audio: true,
    ...overrides,
  };
}

function makeSnapshot(
  id: string,
  revision: number,
  overrides: Partial<EditorProjectSnapshot> = {}
): EditorProjectSnapshot {
  const record = makeRecord(id);
  return {
    record,
    document: {
      schema_version: 1,
      revision,
      width: 1920,
      height: 1080,
      fps: 30,
      media_bin: [makeMedia("m-1")],
      tracks: [
        {
          id: "v1",
          kind: "video",
          name: "V1",
          clips: [
            {
              id: "clip-1",
              track_id: "v1",
              kind: "solid",
              name: "Intro",
              start_ms: 0,
              duration_ms: 2000,
              solid_color: "#112233",
            },
          ],
        },
        { id: "a1", kind: "audio", name: "A1", clips: [] },
      ],
      markers: [],
      updated_at: 1000,
    },
    can_undo: true,
    can_redo: false,
    undo_label: "Add clip",
    ...overrides,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function resetStore() {
  useEditorStore.getState().clearTransientState();
  useEditorStore.setState({
    projects: [],
    loadingProjects: false,
    openingProject: false,
    activeProjectId: null,
    snapshot: null,
    saving: false,
    exporting: false,
    exportProgress: null,
    lastExportResult: null,
    encoders: [],
    error: null,
    agentHighlightedClipIds: [],
    lastAgentBanner: null,
    inspectorTab: "basic",
    gizmoEnabled: true,
    waveformPeaks: {},
    signedAssetUrls: {},
    playheadMs: 0,
    skimMs: null,
    playing: false,
    shuttleRate: 1,
    loopInOut: false,
    copiedGrade: null,
    analysisByMedia: {},
    lutCache: {},
    lutUrls: {},
    analyzingMediaIds: {},
    searchQuery: "",
    searchHits: null,
  });
}

describe("useEditorStore", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    useConnectionStore.setState({ endpoint: null });
    resetStore();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    resetStore();
  });

  it("rejects out-of-order openProject responses via openSeq", async () => {
    const d1 = deferred<EditorProjectSnapshot>();
    const d2 = deferred<EditorProjectSnapshot>();

    vi.spyOn(rtClient, "request").mockImplementation((action, payload) => {
      if (action === Actions.EDITOR_PROJECT_GET) {
        const pid = (payload as { project_id: string }).project_id;
        return (pid === "p1" ? d1.promise : d2.promise) as never;
      }
      return Promise.resolve({}) as never;
    });

    const p1 = useEditorStore.getState().openProject("p1");
    const p2 = useEditorStore.getState().openProject("p2");

    const snap2 = makeSnapshot("p2", 4);
    d2.resolve(snap2);
    expect(await p2).toEqual(snap2);
    expect(useEditorStore.getState().activeProjectId).toBe("p2");
    expect(useEditorStore.getState().openingProject).toBe(false);

    // Late resolution and late rejection for stale p1 must not overwrite p2 or error.
    d1.resolve(makeSnapshot("p1", 99));
    expect(await p1).toBeNull();
    expect(useEditorStore.getState().activeProjectId).toBe("p2");
    expect(useEditorStore.getState().snapshot?.record.id).toBe("p2");

    // Also test late failure of superseded openProject call.
    const d3 = deferred<EditorProjectSnapshot>();
    const d4 = deferred<EditorProjectSnapshot>();
    vi.spyOn(rtClient, "request").mockImplementation((_action, payload) => {
      const pid = (payload as { project_id: string }).project_id;
      return (pid === "p3" ? d3.promise : d4.promise) as never;
    });
    const p3 = useEditorStore.getState().openProject("p3");
    const p4 = useEditorStore.getState().openProject("p4");
    d4.resolve(makeSnapshot("p4", 2));
    await p4;
    d3.reject(new ActionError("ERR_NOT_FOUND", "stale missing"));
    expect(await p3).toBeNull();
    expect(useEditorStore.getState().error).toBeNull();
    expect(useEditorStore.getState().activeProjectId).toBe("p4");
  });

  it("rejects out-of-order searchMedia responses via searchSeq and openSeq", async () => {
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: makeSnapshot("p1", 1),
    });

    const s1 = deferred<{ hits: { media_id: string; name: string; match_fields: string[] }[] }>();
    const s2 = deferred<{ hits: { media_id: string; name: string; match_fields: string[] }[] }>();

    vi.spyOn(rtClient, "request").mockImplementation((action, payload) => {
      if (action === Actions.EDITOR_SEARCH_MEDIA) {
        const q = (payload as { query: string }).query;
        return (q === "old" ? s1.promise : s2.promise) as never;
      }
      return Promise.resolve({}) as never;
    });

    const first = useEditorStore.getState().searchMedia("old");
    const second = useEditorStore.getState().searchMedia("new");

    const newHits = [{ media_id: "m-2", name: "new.mp4", match_fields: ["name"] }];
    s2.resolve({ hits: newHits });
    expect(await second).toEqual(newHits);
    expect(useEditorStore.getState().searchHits).toEqual(newHits);

    // Stale first response must be dropped.
    s1.resolve({ hits: [{ media_id: "m-1", name: "old.mp4", match_fields: ["name"] }] });
    expect(await first).toEqual([]);
    expect(useEditorStore.getState().searchHits).toEqual(newHits);

    // Blank query clears searchHits.
    expect(await useEditorStore.getState().searchMedia("   ")).toEqual([]);
    expect(useEditorStore.getState().searchHits).toBeNull();
  });

  it("serializes applyOps queue so queued ops coalesce and read latest revision", async () => {
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: makeSnapshot("p1", 3),
    });

    const op1Def = deferred<EditorProjectSnapshot>();
    const op2Def = deferred<EditorProjectSnapshot>();
    const undoDef = deferred<EditorProjectSnapshot>();
    const calls: { action: string; payload: unknown }[] = [];

    vi.spyOn(rtClient, "request").mockImplementation((action, payload) => {
      calls.push({ action, payload });
      if (action === Actions.EDITOR_UNDO) return undoDef.promise as never;
      return (calls.length === 1 ? op1Def.promise : op2Def.promise) as never;
    });

    const p1 = useEditorStore
      .getState()
      .applyOps([{ op: "update_clip", clip_id: "clip-1", name: "Step 1" }], "Rename 1");
    const p2 = useEditorStore
      .getState()
      .applyOps([{ op: "update_clip", clip_id: "clip-1", opacity: 0.5 }], "Opacity");
    const p3 = useEditorStore
      .getState()
      .applyOps([{ op: "update_clip", clip_id: "clip-1", solid_color: "#abcdef" }], "Color");
    const pUndo = useEditorStore.getState().undo();

    // Only the first op should be in-flight before it resolves.
    expect(calls).toHaveLength(1);
    expect(calls[0].payload).toMatchObject({
      project_id: "p1",
      expected_revision: 3,
      ops: [{ op: "update_clip", clip_id: "clip-1", name: "Step 1" }],
    });
    expect(useEditorStore.getState().saving).toBe(true);

    const rev4 = makeSnapshot("p1", 4);
    op1Def.resolve(rev4);
    expect(await p1).toEqual(rev4);

    // Wait for pumpMutations to dispatch coalesced op2+op3 with revision 4.
    await vi.waitFor(() => expect(calls).toHaveLength(2));
    expect(calls[1].action).toBe(Actions.EDITOR_APPLY_OPS);
    expect(calls[1].payload).toMatchObject({
      project_id: "p1",
      expected_revision: 4,
      label: "Color",
      ops: [
        { op: "update_clip", clip_id: "clip-1", opacity: 0.5 },
        { op: "update_clip", clip_id: "clip-1", solid_color: "#abcdef" },
      ],
    });

    const rev5 = makeSnapshot("p1", 5);
    op2Def.resolve(rev5);
    expect(await p2).toEqual(rev5);
    expect(await p3).toEqual(rev5);

    // Queued undo runs next with latest revision 5.
    await vi.waitFor(() => expect(calls).toHaveLength(3));
    expect(calls[2]).toEqual({
      action: Actions.EDITOR_UNDO,
      payload: { project_id: "p1", origin: "user", expected_revision: 5 },
    });

    const rev6 = makeSnapshot("p1", 6, { can_undo: false, can_redo: true });
    undoDef.resolve(rev6);
    expect(await pUndo).toEqual(rev6);
    await vi.waitFor(() => expect(useEditorStore.getState().saving).toBe(false));
  });

  it("recovers from ERR_CONFLICT by dropping queued ops and refreshing while preserving error and playback", async () => {
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: makeSnapshot("p1", 3),
      playing: true,
      shuttleRate: 2,
    });

    const op1Def = deferred<EditorProjectSnapshot>();
    const refreshedSnap = makeSnapshot("p1", 7);
    const calls: string[] = [];

    vi.spyOn(rtClient, "request").mockImplementation((action) => {
      calls.push(action);
      if (action === Actions.EDITOR_APPLY_OPS) return op1Def.promise as never;
      if (action === Actions.EDITOR_PROJECT_GET) return Promise.resolve(refreshedSnap) as never;
      return Promise.resolve({}) as never;
    });

    const p1 = useEditorStore.getState().applyOps([{ op: "close_gaps" }], "Close gaps");
    const queued = useEditorStore.getState().applyOps([{ op: "add_track", track_kind: "video" }]);

    op1Def.reject(new ActionError("ERR_CONFLICT", "revision conflict"));

    expect(await p1).toBeNull();
    expect(await queued).toBeNull();

    expect(calls).toEqual([Actions.EDITOR_APPLY_OPS, Actions.EDITOR_PROJECT_GET]);
    const state = useEditorStore.getState();
    expect(state.snapshot?.document.revision).toBe(7);
    expect(state.error).toBeInstanceOf(ActionError);
    expect(state.error?.code).toBe("ERR_CONFLICT");
    expect(state.playing).toBe(true);
    expect(state.shuttleRate).toBe(2);
    expect(state.saving).toBe(false);
  });

  it("guards receiveProjectUpdated against stale revisions and cleans up highlight timers", () => {
    vi.useFakeTimers();
    const baseSnap = makeSnapshot("p1", 5);
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: baseSnap,
      projects: [baseSnap.record],
    });

    const makeEvt = (
      revision: number,
      origin: "user" | "agent",
      affectedClipIds: string[],
      projectId = "p1"
    ): EditorProjectUpdatedEvent => {
      const next = makeSnapshot(projectId, revision);
      return {
        project_id: projectId,
        revision,
        origin,
        label: "Edit",
        affected_clip_ids: affectedClipIds,
        can_undo: next.can_undo,
        can_redo: next.can_redo,
        document: next.document,
        record: next.record,
      };
    };

    // Stale revision (< 5) is ignored for active snapshot.
    useEditorStore.getState().receiveProjectUpdated(makeEvt(4, "agent", ["clip-1"]));
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(5);
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual([]);

    // Different project_id does not overwrite active snapshot.
    useEditorStore.getState().receiveProjectUpdated(makeEvt(9, "agent", ["clip-1"], "p-other"));
    expect(useEditorStore.getState().snapshot?.record.id).toBe("p1");
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual([]);

    // Agent update at rev 6 highlights clip-1 and starts highlight timer.
    useEditorStore.getState().receiveProjectUpdated(makeEvt(6, "agent", ["clip-1"]));
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(6);
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual(["clip-1"]);

    // Advance partway, then trigger another agent highlight -> previous timer must be cleared.
    vi.advanceTimersByTime(appConfig.editor.agentHighlightMs - 200);
    useEditorStore.getState().receiveProjectUpdated(makeEvt(7, "agent", ["clip-2"]));
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual(["clip-2"]);

    // Advancing 500ms would have expired timer #1, but timer #2 must still keep clip-2 highlighted.
    vi.advanceTimersByTime(500);
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual(["clip-2"]);

    // Completing remaining duration clears highlights.
    vi.advanceTimersByTime(appConfig.editor.agentHighlightMs);
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual([]);

    // Closing project cancels active highlight timer cleanly.
    useEditorStore.getState().receiveProjectUpdated(makeEvt(8, "agent", ["clip-1"]));
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual(["clip-1"]);
    useEditorStore.getState().closeProject();
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual([]);
    vi.advanceTimersByTime(appConfig.editor.agentHighlightMs * 2);
    expect(useEditorStore.getState().agentHighlightedClipIds).toEqual([]);
  });

  it("handles receiveMediaCacheReady revision checks without advancing document.revision", async () => {
    const snap = makeSnapshot("p1", 4);
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ peaks: [0.1, 0.8, 0.4] }),
    });
    vi.stubGlobal("fetch", fetchMock);

    const refreshed = makeSnapshot("p1", 6);
    const reqSpy = vi.spyOn(rtClient, "request").mockResolvedValue(refreshed as never);

    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: snap,
    });

    const updatedItem = makeMedia("m-1", { waveform_path: "waveforms/m-1.peaks.json" });

    // Stale revision (< 4) is ignored.
    const staleEvt: EditorMediaCacheReadyEvent = {
      project_id: "p1",
      media_id: "m-1",
      revision: 3,
      item: updatedItem,
      cache_urls: { waveform_url: "/api/editor/cache/waveforms/m-1.peaks.json" },
    };
    useEditorStore.getState().receiveMediaCacheReady(staleEvt);
    expect(useEditorStore.getState().snapshot?.document.media_bin[0].waveform_path).toBeUndefined();
    expect(reqSpy).not.toHaveBeenCalled();

    // Equal revision (4) updates media item and cache_urls without bumping revision or refreshing.
    const sameEvt: EditorMediaCacheReadyEvent = {
      ...staleEvt,
      revision: 4,
    };
    useEditorStore.getState().receiveMediaCacheReady(sameEvt);
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(4);
    expect(useEditorStore.getState().snapshot?.document.media_bin[0].waveform_path).toBe(
      "waveforms/m-1.peaks.json"
    );
    expect(useEditorStore.getState().snapshot?.cache_urls?.["m-1"]?.waveform_url).toBe(
      "/api/editor/cache/waveforms/m-1.peaks.json"
    );
    expect(reqSpy).not.toHaveBeenCalled();

    // Delayed editor:project_updated at the same revision (4) must preserve already-received cache metadata/URLs.
    useEditorStore.getState().receiveProjectUpdated({
      project_id: "p1",
      revision: 4,
      origin: "user",
      label: "Update",
      affected_clip_ids: [],
      record: snap.record,
      document: makeSnapshot("p1", 4).document,
      can_undo: false,
      can_redo: false,
      cache_urls: {},
    });
    expect(useEditorStore.getState().snapshot?.document.media_bin[0].waveform_path).toBe(
      "waveforms/m-1.peaks.json"
    );
    expect(useEditorStore.getState().snapshot?.cache_urls?.["m-1"]?.waveform_url).toBe(
      "/api/editor/cache/waveforms/m-1.peaks.json"
    );

    await vi.waitFor(() => {
      expect(useEditorStore.getState().waveformPeaks["p1:m-1:waveforms/m-1.peaks.json"]).toEqual([
        0.1, 0.8, 0.4,
      ]);
    });

    // Higher revision (6 > 4) keeps document.revision at 4 locally and triggers refreshActiveProject.
    const newerItem = makeMedia("m-1", {
      waveform_path: "waveforms/m-1.peaks.json",
      proxy_path: "proxies/m-1.mp4",
    });
    useEditorStore.getState().receiveMediaCacheReady({
      project_id: "p1",
      media_id: "m-1",
      revision: 6,
      item: newerItem,
      cache_urls: { proxy_url: "/api/editor/cache/proxies/m-1.mp4" },
    });

    await vi.waitFor(() => {
      expect(reqSpy).toHaveBeenCalledWith(Actions.EDITOR_PROJECT_GET, { project_id: "p1" });
    });
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(6);
  });

  it("clearTransientState resets pending flags, drops queued mutations, and invalidates in-flight requests", async () => {
    const openDef = deferred<EditorProjectSnapshot>();
    const listDef = deferred<{ projects: ProjectRecord[] }>();
    const opDef = deferred<EditorProjectSnapshot>();

    vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_PROJECT_GET) return openDef.promise as never;
      if (action === Actions.EDITOR_PROJECT_LIST) return listDef.promise as never;
      if (action === Actions.EDITOR_APPLY_OPS) return opDef.promise as never;
      return Promise.resolve({}) as never;
    });

    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: makeSnapshot("p1", 2),
      exporting: true,
      exportProgress: {
        message: "Rendering",
        percent: 50,
      },
      analyzingMediaIds: { "m-1": true },
    });

    const listPromise = useEditorStore.getState().fetchProjects();
    const op1Promise = useEditorStore.getState().applyOps([{ op: "close_gaps" }]);
    const op2Promise = useEditorStore
      .getState()
      .applyOps([{ op: "add_track", track_kind: "video" }]);
    const openPromise = useEditorStore.getState().openProject("p2");

    useEditorStore.getState().clearTransientState();

    const cleared = useEditorStore.getState();
    expect(cleared.loadingProjects).toBe(false);
    expect(cleared.openingProject).toBe(false);
    expect(cleared.saving).toBe(false);
    expect(cleared.exporting).toBe(false);
    expect(cleared.exportProgress).toBeNull();
    expect(cleared.analyzingMediaIds).toEqual({});

    expect(await op2Promise).toBeNull();

    // Late resolutions after clearTransientState must not overwrite store state.
    opDef.resolve(makeSnapshot("p1", 10));
    expect(await op1Promise).toBeNull();
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(2);

    openDef.resolve(makeSnapshot("p2", 1));
    expect(await openPromise).toBeNull();
    expect(useEditorStore.getState().activeProjectId).toBe("p1");

    listDef.resolve({ projects: [makeRecord("p-stale")] });
    await listPromise;
    expect(useEditorStore.getState().projects).toEqual([]);
  });

  it("resyncAfterReconnect clears signed/LUT URLs, closes deleted projects, and refreshes surviving projects", async () => {
    const snap = makeSnapshot("p1", 3);
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: snap,
      projects: [snap.record],
      signedAssetUrls: { "asset-1": "http://localhost/signed/1" },
      lutUrls: { "film.cube": "http://localhost/lut/film" },
      playing: true,
      shuttleRate: 2,
    });

    // Case 1: Active project missing from server project list -> closeProject() & skip EDITOR_PROJECT_GET.
    const reqSpy = vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_PROJECT_LIST) {
        return Promise.resolve({ projects: [makeRecord("p-other")] }) as never;
      }
      return Promise.resolve({}) as never;
    });

    await useEditorStore.getState().resyncAfterReconnect();

    expect(useEditorStore.getState().signedAssetUrls).toEqual({});
    expect(useEditorStore.getState().lutUrls).toEqual({});
    expect(useEditorStore.getState().activeProjectId).toBeNull();
    expect(useEditorStore.getState().snapshot).toBeNull();
    expect(reqSpy).toHaveBeenCalledTimes(1);
    expect(reqSpy).toHaveBeenCalledWith(Actions.EDITOR_PROJECT_LIST, {});

    // Case 2: Active project still exists -> clear URLs and refreshActiveProject({ preservePlayback: false }).
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: snap,
      signedAssetUrls: { "asset-2": "http://localhost/signed/2" },
      lutUrls: { "warm.cube": "http://localhost/lut/warm" },
      playing: true,
      shuttleRate: 4,
    });
    const refreshed = makeSnapshot("p1", 5);
    reqSpy.mockImplementation((action) => {
      if (action === Actions.EDITOR_PROJECT_LIST) {
        return Promise.resolve({ projects: [refreshed.record] }) as never;
      }
      if (action === Actions.EDITOR_PROJECT_GET) {
        return Promise.resolve(refreshed) as never;
      }
      return Promise.resolve({}) as never;
    });

    await useEditorStore.getState().resyncAfterReconnect();

    expect(useEditorStore.getState().signedAssetUrls).toEqual({});
    expect(useEditorStore.getState().lutUrls).toEqual({});
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(5);
    expect(useEditorStore.getState().playing).toBe(false);
    expect(useEditorStore.getState().shuttleRate).toBe(1);
  });

  it("copyGrade / pasteGrade preserves explicit lut_intensity == 0", async () => {
    const snap = makeSnapshot("p1", 2);
    const updated = makeSnapshot("p1", 3);
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: snap,
    });

    const reqSpy = vi.spyOn(rtClient, "request").mockResolvedValue(updated as never);

    // No-op when copiedGrade is null or clipIds is empty.
    await useEditorStore.getState().pasteGrade(["clip-1"]);
    expect(reqSpy).not.toHaveBeenCalled();

    useEditorStore.getState().copyGrade({
      look_id: "cinematic",
      lut_path: "luts/warm.cube",
      lut_intensity: 0,
      exposure: 0.25,
    });
    expect(useEditorStore.getState().copiedGrade).toEqual({
      look_id: "cinematic",
      lut_path: "luts/warm.cube",
      lut_intensity: 0,
      exposure: 0.25,
    });

    // Verify resolveEffectiveGrade also preserves explicit 0 instead of defaulting to 1.
    expect(
      resolveEffectiveGrade({ lut_path: "luts/warm.cube", lut_intensity: 0 }).lutIntensity
    ).toBe(0);
    expect(resolveEffectiveGrade({ lut_path: "luts/warm.cube" }).lutIntensity).toBe(1);

    await useEditorStore.getState().pasteGrade([], "Paste grade");
    expect(reqSpy).not.toHaveBeenCalled();

    await useEditorStore.getState().pasteGrade(["clip-1", "clip-2"], "Paste grade");
    expect(reqSpy).toHaveBeenCalledWith(Actions.EDITOR_APPLY_OPS, {
      skip_self_event: true,
      project_id: "p1",
      expected_revision: 2,
      origin: "user",
      label: "Paste grade",
      ops: [
        {
          op: "update_clip",
          clip_ids: ["clip-1", "clip-2"],
          grade: {
            look_id: "cinematic",
            lut_path: "luts/warm.cube",
            lut_intensity: 0,
            exposure: 0.25,
          },
        },
      ],
    });

    useEditorStore.getState().copyGrade(null);
    expect(useEditorStore.getState().copiedGrade).toBeNull();
  });

  it("applies optimistic UI synchronously before RPC resolves, syncs on resolve, and rolls back on error or ERR_CONFLICT", async () => {
    const initialSnap = makeSnapshot("p1", 3);
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: initialSnap,
    });

    const op1Def = deferred<EditorProjectSnapshot>();
    const op2Def = deferred<EditorProjectSnapshot>();
    let callIdx = 0;
    vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_APPLY_OPS) {
        callIdx += 1;
        return (callIdx === 1 ? op1Def.promise : op2Def.promise) as never;
      }
      if (action === Actions.EDITOR_PROJECT_GET) {
        return Promise.resolve(makeSnapshot("p1", 9)) as never;
      }
      return Promise.resolve({}) as never;
    });

    // Synchronous optimistic update happens immediately before RPC resolves, keeping revision at 3.
    const p1 = useEditorStore
      .getState()
      .applyOps([{ op: "move_clip", clip_id: "clip-1", start_ms: 1500 }], "Move clip");
    const optState = useEditorStore.getState();
    expect(optState.snapshot?.document.tracks[0].clips[0].start_ms).toBe(1500);
    expect(optState.snapshot?.document.revision).toBe(3);

    // Server resolves with authoritative snapshot at revision 4.
    const serverRev4 = makeSnapshot("p1", 4);
    serverRev4.document.tracks[0].clips[0].start_ms = 1600;
    op1Def.resolve(serverRev4);
    expect(await p1).toEqual(serverRev4);
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(4);
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].start_ms).toBe(1600);

    // Generic error rolls back optimistic mutation cleanly to committedSnapshot (rev 4, start_ms 1600).
    const p2 = useEditorStore
      .getState()
      .applyOps([{ op: "update_clip", clip_id: "clip-1", name: "Bad Name" }]);
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].name).toBe("Bad Name");

    op2Def.reject(new ActionError("ERR_VALIDATION", "invalid name"));
    expect(await p2).toBeNull();
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].name).toBe("Intro");
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].start_ms).toBe(1600);
    expect(useEditorStore.getState().error?.code).toBe("ERR_VALIDATION");

    // ERR_CONFLICT rolls back to committedSnapshot immediately before refreshActiveProject settles.
    const conflictDef = deferred<EditorProjectSnapshot>();
    const refreshDef = deferred<EditorProjectSnapshot>();
    vi.spyOn(rtClient, "request").mockImplementation((action) => {
      if (action === Actions.EDITOR_APPLY_OPS) return conflictDef.promise as never;
      if (action === Actions.EDITOR_PROJECT_GET) return refreshDef.promise as never;
      return Promise.resolve({}) as never;
    });

    const p3 = useEditorStore
      .getState()
      .applyOps([{ op: "update_clip", clip_id: "clip-1", name: "Stale Optimistic" }]);
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].name).toBe(
      "Stale Optimistic"
    );

    conflictDef.reject(new ActionError("ERR_CONFLICT", "conflict"));
    // Wait for rollback before refresh resolves.
    await vi.waitFor(() => {
      expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].name).toBe("Intro");
    });

    refreshDef.resolve(makeSnapshot("p1", 9));
    expect(await p3).toBeNull();
    expect(useEditorStore.getState().snapshot?.document.revision).toBe(9);
  });

  it("applies one remote clip splice and resyncs when a revision is missing", async () => {
    const snap = makeSnapshot("remote", 5);
    useEditorStore.setState({ activeProjectId: "remote", snapshot: snap, projects: [snap.record] });
    const track = snap.document.tracks[0];
    const evt = {
      base_revision: 5,
      revision: 6,
      updated_at: 9,
      track_id: track.id,
      start: 0,
      remove: 1,
      clips: [{ ...track.clips[0], name: "Updated" }],
      project_id: "remote",
      record: snap.record,
      origin: "user" as const,
      label: "rename",
      affected_clip_ids: [track.clips[0].id],
      can_undo: true,
      can_redo: false,
    };
    const second = { ...track, id: "secondary", clips: [] };
    snap.document.tracks.push(second);
    useEditorStore.getState().receiveDelta({
      ...evt,
      additional: [
        {
          track_id: second.id,
          start: 0,
          remove: 0,
          clips: [{ ...track.clips[0], id: "copy", track_id: second.id }],
        },
      ],
    });
    expect(useEditorStore.getState().snapshot?.document.tracks.slice(-1)[0]?.clips[0].id).toBe(
      "copy"
    );
    expect(second.clips).toHaveLength(0);
    expect(useEditorStore.getState().snapshot?.document.tracks[0].clips[0].name).toBe("Updated");
    expect(snap.document.tracks[0].clips[0].name).not.toBe("Updated");
    const req = vi
      .spyOn(rtClient, "request")
      .mockResolvedValueOnce(makeSnapshot("remote", 8) as never);
    useEditorStore.getState().receiveDelta({ ...evt, base_revision: 7, revision: 8 });
    await vi.waitFor(() => expect(useEditorStore.getState().snapshot?.document.revision).toBe(8));
    expect(req.mock.calls[0][0]).toBe(Actions.EDITOR_PROJECT_GET);
  });

  it("populates and dismisses lastAgentBanner on agent updates, undo, and UI tab/gizmo toggles", async () => {
    const snap = makeSnapshot("p1", 5);
    useEditorStore.setState({
      activeProjectId: "p1",
      snapshot: snap,
      projects: [snap.record],
    });

    expect(useEditorStore.getState().inspectorTab).toBe("basic");
    expect(useEditorStore.getState().gizmoEnabled).toBe(true);
    useEditorStore.getState().setInspectorTab("color");
    useEditorStore.getState().setGizmoEnabled(false);
    expect(useEditorStore.getState().inspectorTab).toBe("color");
    expect(useEditorStore.getState().gizmoEnabled).toBe(false);

    const agentEvt: EditorProjectUpdatedEvent = {
      project_id: "p1",
      revision: 6,
      origin: "agent",
      label: "",
      affected_clip_ids: ["clip-1"],
      can_undo: true,
      can_redo: false,
      document: makeSnapshot("p1", 6).document,
      record: snap.record,
    };
    useEditorStore.getState().receiveProjectUpdated(agentEvt);
    expect(useEditorStore.getState().lastAgentBanner).toEqual({
      label: "AI Edit",
      canUndo: true,
      revision: 6,
    });

    useEditorStore.getState().dismissAgentBanner();
    expect(useEditorStore.getState().lastAgentBanner).toBeNull();

    // Repopulate with explicit label, then clear via user undo
    useEditorStore.getState().receiveProjectUpdated({
      ...agentEvt,
      revision: 7,
      label: "Auto-cut beats",
      document: makeSnapshot("p1", 7).document,
    });
    expect(useEditorStore.getState().lastAgentBanner).toEqual({
      label: "Auto-cut beats",
      canUndo: true,
      revision: 7,
    });

    const undoneSnap = makeSnapshot("p1", 8, { can_undo: false, can_redo: true });
    vi.spyOn(rtClient, "request").mockResolvedValue(undoneSnap as never);
    await useEditorStore.getState().undo();
    expect(useEditorStore.getState().lastAgentBanner).toBeNull();
  });
});

it("clears project media caches on close", () => {
  useEditorStore.setState({
    signedAssetUrls: { old: "old" },
    lutUrls: { lut: "url" },
    waveformPeaks: { wave: [1] },
  });
  useEditorStore.getState().closeProject();
  expect(useEditorStore.getState()).toMatchObject({
    signedAssetUrls: {},
    lutUrls: {},
    waveformPeaks: {},
  });
  for (const map of [
    useEditorStore.getState().signedAssetUrls,
    useEditorStore.getState().lutUrls,
    useEditorStore.getState().waveformPeaks,
  ])
    expect(Object.keys(map)).toHaveLength(0);
});
