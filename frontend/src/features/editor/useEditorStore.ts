import { projectStores } from "../../app/projectStores";
import { create } from "zustand";
import { appConfig } from "../../config/appConfig";
import {
  Actions,
  type ActionProgress,
  type ColorGrade,
  type EditOp,
  type EditorAnalyzeMediaPayload,
  type EditorAnalyzeMediaResult,
  type EditorAutoLevelResult,
  type EditorCutToBeatPayload,
  type EditorEncoderInfo,
  type EditorExportOutput,
  type EditorExportPayload,
  type EditorImportLUTResult,
  type EditorImportMediaPayload,
  type EditorMediaCacheReadyEvent,
  type EditorMediaSearchHit,
  type EditorProjectCreatePayload,
  type EditorProjectSnapshot,
  type EditorProjectUpdatedEvent,
  type EditorDeltaEvent,
  type MediaItem,
  type ProjectRecord,
} from "../../contracts/generated";
import { ActionError, rtClient, toActionError } from "../../lib/rtClient";
import { SignedMediaSession } from "../../lib/hooks/useSignedMediaURL";
import { resolveMediaHttpUrl } from "../../lib/rtClient/media";
import { useConnectionStore } from "../connection/useConnectionStore";
import { applyOptimisticOps } from "./core/optimisticOps";
import type {
  EditorPaneSizes,
  EditorToggles,
  EditorToolMode,
  InspectorTab,
  MediaAnalysisEntry,
  ReframeGuideState,
} from "./core/types";
import { parseCubeLUT, type ParsedCubeLUT } from "./engine/cubeLutParser";
import { editorClock } from "./engine/editorClock";

interface PendingOpMutation {
  kind: "ops";
  epoch: number;
  projectId: string;
  ops: EditOp[];
  label?: string;
  resolvers: Array<(snap: EditorProjectSnapshot | null) => void>;
}

interface PendingHistoryMutation {
  kind: "history";
  epoch: number;
  projectId: string;
  redo: boolean;
  resolve: (snap: EditorProjectSnapshot | null) => void;
}

type PendingMutation = PendingOpMutation | PendingHistoryMutation;

let openSeq = 0;
let refreshSeq = 0;
let listSeq = 0;
let searchSeq = 0;
let sessionEpoch = 0;
let opQueueEpoch = 0;
let pumpIdCounter = 0;
let activePumpId: number | null = null;
let mutationRunning = false;
let committedSnapshot: EditorProjectSnapshot | null = null;
const pendingMutations: PendingMutation[] = [];

let highlightTimer: ReturnType<typeof setTimeout> | null = null;
let presenceTimer: ReturnType<typeof setTimeout> | null = null;
const pendingWaveformFetches = new Set<string>();
const assetSessions = new Map<string, SignedMediaSession>();
function disposeAssetSessions() {
  for (const session of assetSessions.values()) session.dispose();
  assetSessions.clear();
}
const pendingLutLoads = new Set<string>();

const DEFAULT_REFRAME_GUIDE: ReframeGuideState = {
  enabled: false,
  aspectRatio: "source",
  x: 0.5,
  y: 0.5,
};

function clearHighlightTimer(): void {
  if (highlightTimer) {
    clearTimeout(highlightTimer);
    highlightTimer = null;
  }
  if (presenceTimer) {
    clearTimeout(presenceTimer);
    presenceTimer = null;
  }
}

function cancelPendingMutations(): void {
  opQueueEpoch += 1;
  activePumpId = null;
  mutationRunning = false;
  while (pendingMutations.length > 0) {
    const item = pendingMutations.shift()!;
    if (item.kind === "ops") {
      for (const resolve of item.resolvers) resolve(null);
    } else {
      item.resolve(null);
    }
  }
}

function resolvePendingMutationsForEpoch(epoch: number): void {
  for (let i = pendingMutations.length - 1; i >= 0; i--) {
    const item = pendingMutations[i];
    if (item.epoch === epoch) {
      pendingMutations.splice(i, 1);
      if (item.kind === "ops") {
        for (const resolve of item.resolvers) resolve(null);
      } else {
        item.resolve(null);
      }
    }
  }
}

export interface AgentPresenceState {
  label: string;
  timeMs: number | null;
  clipIds: string[];
  revision: number;
}

export interface AgentBannerState {
  label: string;
  canUndo: boolean;
  revision: number;
}

type MediaCacheURLMap = NonNullable<EditorProjectSnapshot["cache_urls"]>;

function mergeMediaItemCacheFlags(
  incomingItem: MediaItem,
  currentItem: MediaItem | undefined
): MediaItem {
  if (!currentItem) return incomingItem;
  return {
    ...incomingItem,
    filmstrip_path: incomingItem.filmstrip_path || currentItem.filmstrip_path,
    filmstrip_cols: incomingItem.filmstrip_cols ?? currentItem.filmstrip_cols,
    filmstrip_rows: incomingItem.filmstrip_rows ?? currentItem.filmstrip_rows,
    filmstrip_frame_w: incomingItem.filmstrip_frame_w ?? currentItem.filmstrip_frame_w,
    filmstrip_frame_h: incomingItem.filmstrip_frame_h ?? currentItem.filmstrip_frame_h,
    waveform_path: incomingItem.waveform_path || currentItem.waveform_path,
    proxy_path: incomingItem.proxy_path || currentItem.proxy_path,
    beats_ready: incomingItem.beats_ready || currentItem.beats_ready,
    beats_path: incomingItem.beats_path || currentItem.beats_path,
    bpm: incomingItem.bpm ?? currentItem.bpm,
    beat_count: incomingItem.beat_count ?? currentItem.beat_count,
    transcript_ready: incomingItem.transcript_ready || currentItem.transcript_ready,
    transcript_path: incomingItem.transcript_path || currentItem.transcript_path,
  };
}

function preserveEqualRevisionMediaCache(
  incoming: EditorProjectSnapshot,
  current: EditorProjectSnapshot | null
): EditorProjectSnapshot {
  if (
    !current ||
    current.record.id !== incoming.record.id ||
    incoming.document.revision !== current.document.revision
  ) {
    return incoming;
  }
  const curById = new Map(current.document.media_bin.map((it) => [it.id, it]));
  const mergedBin = incoming.document.media_bin.map((it) =>
    mergeMediaItemCacheFlags(it, curById.get(it.id))
  );
  const mergedUrls: MediaCacheURLMap = { ...(current.cache_urls ?? {}) };
  for (const [mid, urls] of Object.entries(incoming.cache_urls ?? {})) {
    mergedUrls[mid] = { ...(mergedUrls[mid] ?? {}), ...urls };
  }
  return {
    ...incoming,
    document: { ...incoming.document, media_bin: mergedBin },
    cache_urls: mergedUrls,
  };
}

function resolveAgentFocusTimeMs(
  doc: EditorProjectSnapshot["document"],
  affectedClipIds: string[]
): number | null {
  if (affectedClipIds.length > 0) {
    const idSet = new Set(affectedClipIds);
    for (const tr of doc.tracks) {
      for (const cl of tr.clips) {
        if (idSet.has(cl.id)) {
          return cl.start_ms;
        }
      }
    }
  }
  if (doc.markers.length > 0) {
    return doc.markers[doc.markers.length - 1].time_ms;
  }
  return null;
}

function resetPerProjectUIState() {
  sessionEpoch++;
  pendingWaveformFetches.clear();
  pendingLutLoads.clear();
  disposeAssetSessions();
  editorClock.reset({ fromStore: true });
  return {
    waveformPeaks: {},
    signedAssetUrls: {},
    lutCache: {},
    lutUrls: {},
    selectedClipIds: [] as string[],
    selectedCaptionBlockId: null,
    selectedMediaId: null,
    playheadMs: 0,
    skimMs: null,
    playing: false,
    shuttleRate: 1,
    searchQuery: "",
    searchHits: null as EditorMediaSearchHit[] | null,
    lastExportResult: null as EditorExportOutput | null,
    analysisByMedia: {} as Record<string, MediaAnalysisEntry>,
    reframeGuide: { ...DEFAULT_REFRAME_GUIDE },
    agentHighlightedClipIds: [] as string[],
    agentPresence: null as AgentPresenceState | null,
    lastAgentBanner: null as AgentBannerState | null,
  };
}

export interface RefreshActiveProjectOptions {
  preserveError?: boolean;
  preservePlayback?: boolean;
}

interface EditorState {
  projects: ProjectRecord[];
  loadingProjects: boolean;
  openingProject: boolean;
  activeProjectId: string | null;
  snapshot: EditorProjectSnapshot | null;
  saving: boolean;
  exporting: boolean;
  exportProgress: ActionProgress | null;
  lastExportResult: EditorExportOutput | null;
  encoders: EditorEncoderInfo[];
  error: ActionError | null;

  agentHighlightedClipIds: string[];
  agentPresence: AgentPresenceState | null;
  lastAgentBanner: AgentBannerState | null;
  waveformPeaks: Record<string, number[]>;
  signedAssetUrls: Record<string, string>;

  playheadMs: number;
  skimMs: number | null;
  playing: boolean;
  shuttleRate: number;
  loopInOut: boolean;
  toolMode: EditorToolMode;
  inspectorTab: InspectorTab;
  gizmoEnabled: boolean;
  toggles: EditorToggles;
  pxPerSec: number;
  trackHeight: number;
  selectedClipIds: string[];
  selectedTrackId: string | null;
  selectedMediaId: string | null;
  paneSizes: EditorPaneSizes;

  snapToBeat: boolean;
  copiedGrade: ColorGrade | null;
  analysisByMedia: Record<string, MediaAnalysisEntry>;
  lutCache: Record<string, ParsedCubeLUT>;
  lutUrls: Record<string, string>;
  selectedCaptionBlockId: string | null;
  reframeGuide: ReframeGuideState;
  analyzingMediaIds: Record<string, boolean>;
  searchQuery: string;
  searchHits: EditorMediaSearchHit[] | null;

  clearError: () => void;
  clearTransientState: () => void;
  setPlayheadMs: (ms: number) => void;
  setSkimMs: (ms: number | null) => void;
  setPlaying: (playing: boolean) => void;
  setShuttleRate: (rate: number) => void;
  setLoopInOut: (loop: boolean) => void;
  setToolMode: (mode: EditorToolMode) => void;
  setInspectorTab: (tab: InspectorTab) => void;
  setGizmoEnabled: (enabled: boolean) => void;
  dismissAgentBanner: () => void;
  toggleOption: (key: keyof EditorToggles) => void;
  setSnapToBeat: (enabled: boolean) => void;
  setPxPerSec: (pxPerSec: number) => void;
  setTrackHeight: (h: number) => void;
  selectClips: (clipIds: string[], trackId?: string | null) => void;
  selectTrack: (trackId: string | null) => void;
  selectMedia: (mediaId: string | null) => void;
  selectCaptionBlock: (blockId: string | null) => void;
  setReframeGuide: (patch: Partial<ReframeGuideState>) => void;
  setPaneSizes: (patch: Partial<EditorPaneSizes>) => void;

  fetchProjects: () => Promise<void>;
  createProject: (payload: EditorProjectCreatePayload) => Promise<EditorProjectSnapshot | null>;
  openProject: (projectId: string) => Promise<EditorProjectSnapshot | null>;
  openFromStudio: (episodeId: string) => Promise<EditorProjectSnapshot | null>;
  refreshActiveProject: (
    opts?: RefreshActiveProjectOptions
  ) => Promise<EditorProjectSnapshot | null>;
  renameProject: (projectId: string, title: string) => Promise<boolean>;
  deleteProject: (projectId: string) => Promise<boolean>;
  closeProject: () => void;

  applyOps: (ops: EditOp[], label?: string) => Promise<EditorProjectSnapshot | null>;
  undo: () => Promise<EditorProjectSnapshot | null>;
  redo: () => Promise<EditorProjectSnapshot | null>;
  importMedia: (
    payload: Omit<EditorImportMediaPayload, "project_id"> & { project_id?: string }
  ) => Promise<MediaItem[]>;
  exportProject: (
    payload: Omit<EditorExportPayload, "project_id"> & { project_id?: string }
  ) => Promise<EditorExportOutput | null>;
  detectEncoders: () => Promise<void>;

  ensureWaveformLoaded: (projectId: string, item: MediaItem, cacheUrl?: string) => void;
  ensureAssetUrl: (assetId: string) => void;

  receiveDelta: (evt: EditorDeltaEvent) => void;
  receiveProjectUpdated: (evt: EditorProjectUpdatedEvent) => void;
  receiveMediaCacheReady: (evt: EditorMediaCacheReadyEvent) => void;
  copyGrade: (grade: ColorGrade | undefined | null) => void;
  pasteGrade: (clipIds: string[], label?: string) => Promise<void>;
  importLUT: (filePath: string) => Promise<EditorImportLUTResult | null>;
  ensureLUTLoaded: (lutPath: string) => void;
  autoLevelClips: (clipIds: string[], targetLufs?: number) => Promise<EditorAutoLevelResult | null>;
  analyzeMedia: (
    params: Omit<EditorAnalyzeMediaPayload, "project_id"> & { project_id?: string }
  ) => Promise<EditorAnalyzeMediaResult | null>;
  loadProjectAnalysis: (projectId: string, mediaId?: string) => Promise<void>;
  searchMedia: (query: string) => Promise<EditorMediaSearchHit[]>;
  cutToBeat: (
    params: Omit<EditorCutToBeatPayload, "project_id"> & { project_id?: string }
  ) => Promise<EditorProjectSnapshot | null>;
  resyncAfterReconnect: () => Promise<void>;
}

function hydrateProjectMediaSidecars(
  snap: EditorProjectSnapshot,
  store: Pick<
    EditorState,
    "ensureWaveformLoaded" | "ensureAssetUrl" | "loadProjectAnalysis" | "ensureLUTLoaded"
  >
): void {
  const pid = snap.record.id;
  let needsAnalysis = false;
  for (const item of snap.document.media_bin) {
    if (item.asset_id) {
      store.ensureAssetUrl(item.asset_id);
    }
    const urls = snap.cache_urls?.[item.id];
    if (urls?.waveform_url) {
      store.ensureWaveformLoaded(pid, item, urls.waveform_url);
    }
    if (item.beats_ready || item.transcript_ready) {
      needsAnalysis = true;
    }
  }
  if (needsAnalysis) {
    void store.loadProjectAnalysis(pid);
  }
  for (const tr of snap.document.tracks) {
    for (const cl of tr.clips) {
      if (cl.asset_id) store.ensureAssetUrl(cl.asset_id);
      if (cl.poster_asset_id) store.ensureAssetUrl(cl.poster_asset_id);
      if (cl.grade?.lut_path) store.ensureLUTLoaded(cl.grade.lut_path);
    }
  }
}

export const useEditorStore = create<EditorState>((set, get) => {
  const replayQueuedOptimisticOps = (
    baseDoc: EditorProjectSnapshot["document"],
    epoch: number,
    projectId: string
  ): EditorProjectSnapshot["document"] | null => {
    let doc = baseDoc;
    let applied = false;
    for (const m of pendingMutations) {
      if (m.epoch !== epoch || m.projectId !== projectId) continue;
      if (m.kind !== "ops") break;
      doc = applyOptimisticOps(doc, m.ops);
      applied = true;
    }
    return applied ? { ...doc, revision: baseDoc.revision } : null;
  };

  const commitSnapshotIfCurrent = (
    next: EditorProjectSnapshot,
    clearSavingIfSeq?: number,
    replayEpoch?: number
  ): boolean => {
    let applied = false;
    set((s) => {
      const projects = s.projects.some((p) => p.id === next.record.id)
        ? s.projects.map((p) => (p.id === next.record.id ? next.record : p))
        : [next.record, ...s.projects];
      const savingPatch =
        clearSavingIfSeq !== undefined && clearSavingIfSeq === openSeq && !mutationRunning
          ? { saving: false }
          : {};
      const curRev =
        committedSnapshot?.record.id === next.record.id
          ? committedSnapshot.document.revision
          : (s.snapshot?.document.revision ?? 0);
      if (s.activeProjectId !== next.record.id || next.document.revision < curRev) {
        return {
          ...savingPatch,
          projects,
        };
      }
      applied = true;
      const mergedSnap = preserveEqualRevisionMediaCache(next, committedSnapshot ?? s.snapshot);
      committedSnapshot = mergedSnap;
      const replayedDoc =
        replayEpoch !== undefined
          ? replayQueuedOptimisticOps(mergedSnap.document, replayEpoch, mergedSnap.record.id)
          : null;
      return {
        ...savingPatch,
        snapshot: replayedDoc ? { ...mergedSnap, document: replayedDoc } : mergedSnap,
        projects,
      };
    });
    return applied;
  };

  const fetchProjectsInternal = async (): Promise<ProjectRecord[] | null> => {
    const seq = ++listSeq;
    set({ loadingProjects: true, error: null });
    try {
      const res = await rtClient.request(Actions.EDITOR_PROJECT_LIST, {});
      if (seq === listSeq) {
        set({ projects: res.projects, loadingProjects: false });
      }
      return res.projects;
    } catch (err) {
      if (seq === listSeq) {
        set({ loadingProjects: false, error: toActionError(err) });
      }
      return null;
    }
  };

  const executeSingleMutation = async (item: PendingMutation): Promise<void> => {
    const resolveItem = (val: EditorProjectSnapshot | null) => {
      if (item.kind === "ops") {
        for (const r of item.resolvers) r(val);
      } else {
        item.resolve(val);
      }
    };

    if (item.epoch !== opQueueEpoch || get().activeProjectId !== item.projectId) {
      resolveItem(null);
      return;
    }

    const snap = get().snapshot;
    if (!snap || snap.record.id !== item.projectId) {
      resolveItem(null);
      return;
    }
    if (!committedSnapshot || committedSnapshot.record.id !== snap.record.id) {
      committedSnapshot = snap;
    }
    const baseSnap = committedSnapshot;

    if (item.kind === "history") {
      if (item.redo ? !baseSnap.can_redo : !baseSnap.can_undo) {
        resolveItem(null);
        return;
      }
    } else if (item.ops.length === 0) {
      resolveItem(null);
      return;
    }

    set({ saving: true, error: null });
    try {
      const next =
        item.kind === "ops"
          ? await rtClient.request(Actions.EDITOR_APPLY_OPS, {
              project_id: item.projectId,
              expected_revision: baseSnap.document.revision,
              origin: "user",
              label: item.label,
              ops: item.ops,
              skip_self_event: true,
            })
          : await rtClient.request(item.redo ? Actions.EDITOR_REDO : Actions.EDITOR_UNDO, {
              project_id: item.projectId,
              origin: "user",
              expected_revision: baseSnap.document.revision,
            });

      if (item.epoch !== opQueueEpoch) {
        resolveItem(null);
        return;
      }

      const applied = commitSnapshotIfCurrent(next, undefined, item.epoch);
      if (applied) {
        hydrateProjectMediaSidecars(next, get());
        if (item.kind === "history" && !item.redo) {
          set({ lastAgentBanner: null });
        }
      }
      resolveItem(applied ? next : null);
    } catch (err) {
      if (item.epoch !== opQueueEpoch) {
        resolveItem(null);
        return;
      }
      const ae = toActionError(err);
      const isConflict = ae instanceof ActionError && ae.code === "ERR_CONFLICT";
      if (isConflict) {
        // Advance queue epoch and flush stale pre-conflict mutations so post-conflict edits replay against refreshed state.
        opQueueEpoch += 1;
        resolvePendingMutationsForEpoch(item.epoch);
      }
      if (get().activeProjectId === item.projectId) {
        const rollbackBase =
          committedSnapshot && committedSnapshot.record.id === item.projectId
            ? committedSnapshot
            : null;
        const replayed =
          rollbackBase && !isConflict
            ? replayQueuedOptimisticOps(rollbackBase.document, item.epoch, item.projectId)
            : null;
        set({
          error: ae,
          ...(rollbackBase
            ? {
                snapshot: replayed ? { ...rollbackBase, document: replayed } : rollbackBase,
              }
            : {}),
        });
      }
      if (isConflict || (item.kind === "ops" && ae.code === "ERR_TIMEOUT")) {
        await get().refreshActiveProject({ preserveError: true, preservePlayback: true });
      }
      resolveItem(null);
    }
  };

  const pumpMutations = async (): Promise<void> => {
    if (mutationRunning) return;
    mutationRunning = true;
    const myPumpId = ++pumpIdCounter;
    activePumpId = myPumpId;
    try {
      while (pendingMutations.length > 0 && activePumpId === myPumpId) {
        const nextItem = pendingMutations.shift()!;
        await executeSingleMutation(nextItem);
      }
    } finally {
      if (activePumpId === myPumpId) {
        mutationRunning = false;
        activePumpId = null;
        set({ saving: false });
      }
    }
  };

  const resetProjectContext = () => {
    openSeq += 1;
    refreshSeq += 1;
    searchSeq += 1;
    cancelPendingMutations();
    clearHighlightTimer();
  };

  return {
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
    agentPresence: null,
    lastAgentBanner: null,
    waveformPeaks: {},
    signedAssetUrls: {},

    playheadMs: 0,
    skimMs: null,
    playing: false,
    shuttleRate: 1,
    loopInOut: false,
    toolMode: "select",
    inspectorTab: "basic",
    gizmoEnabled: true,
    toggles: {
      strip: true,
      snap: true,
      sticky: false,
      skim: true,
      audioScrub: false,
    },
    pxPerSec: 80,
    trackHeight: 64,
    selectedClipIds: [],
    selectedTrackId: null,
    selectedMediaId: null,
    paneSizes: {
      libraryWidthPx: 256,
      inspectorWidthPx: 320,
      timelineHeightPx: 340,
    },

    snapToBeat: true,
    copiedGrade: null,
    analysisByMedia: {},
    lutCache: {},
    lutUrls: {},
    selectedCaptionBlockId: null,
    reframeGuide: { ...DEFAULT_REFRAME_GUIDE },
    analyzingMediaIds: {},
    searchQuery: "",
    searchHits: null,

    clearError: () => set({ error: null }),

    clearTransientState: () => {
      sessionEpoch += 1;
      listSeq += 1;
      openSeq += 1;
      refreshSeq += 1;
      searchSeq += 1;
      cancelPendingMutations();
      pendingWaveformFetches.clear();
      disposeAssetSessions();
      pendingLutLoads.clear();
      committedSnapshot = null;
      editorClock.clearAllOverrides();
      set({
        loadingProjects: false,
        openingProject: false,
        saving: false,
        exporting: false,
        exportProgress: null,
        analyzingMediaIds: {},
        searchQuery: "",
        searchHits: null,
        agentPresence: null,
        lastAgentBanner: null,
      });
    },

    setPlayheadMs: (ms) => {
      const safe = Math.max(0, Math.round(ms));
      set({ playheadMs: safe });
    },
    setSkimMs: (ms) => {
      const safe = ms == null ? null : Math.max(0, Math.round(ms));
      set({ skimMs: safe });
    },
    setPlaying: (playing) => set({ playing, ...(playing ? {} : { shuttleRate: 1 }) }),
    setShuttleRate: (rate) => set({ shuttleRate: rate }),
    setLoopInOut: (loopInOut) => set({ loopInOut }),
    setToolMode: (toolMode) => set({ toolMode }),
    setInspectorTab: (inspectorTab) => set({ inspectorTab }),
    setGizmoEnabled: (gizmoEnabled) => set({ gizmoEnabled }),
    dismissAgentBanner: () => set({ lastAgentBanner: null }),
    toggleOption: (key) => set((s) => ({ toggles: { ...s.toggles, [key]: !s.toggles[key] } })),
    setSnapToBeat: (snapToBeat) => set({ snapToBeat }),
    setPxPerSec: (pxPerSec) => set({ pxPerSec: Math.min(400, Math.max(12, Math.round(pxPerSec))) }),
    setTrackHeight: (h) => set({ trackHeight: Math.min(140, Math.max(40, Math.round(h))) }),
    selectClips: (selectedClipIds, trackId) =>
      set((s) => ({
        selectedClipIds,
        selectedCaptionBlockId: selectedClipIds.length > 0 ? null : s.selectedCaptionBlockId,
        selectedTrackId: trackId !== undefined ? trackId : s.selectedTrackId,
      })),
    selectTrack: (selectedTrackId) => set({ selectedTrackId }),
    selectMedia: (selectedMediaId) => set({ selectedMediaId }),
    selectCaptionBlock: (selectedCaptionBlockId) =>
      set((s) => ({
        selectedCaptionBlockId,
        selectedClipIds: selectedCaptionBlockId ? [] : s.selectedClipIds,
      })),
    setReframeGuide: (patch) => set((s) => ({ reframeGuide: { ...s.reframeGuide, ...patch } })),
    setPaneSizes: (patch) => set((s) => ({ paneSizes: { ...s.paneSizes, ...patch } })),

    fetchProjects: async () => {
      await fetchProjectsInternal();
    },

    createProject: async (payload) => {
      resetProjectContext();
      const seq = openSeq;
      set({ saving: true, error: null });
      try {
        const snap = await rtClient.request(Actions.EDITOR_PROJECT_CREATE, payload);
        if (seq !== openSeq) {
          set((s) => ({
            saving: false,
            projects: [snap.record, ...s.projects.filter((p) => p.id !== snap.record.id)],
          }));
          return null;
        }
        committedSnapshot = snap;
        set((s) => ({
          projects: [snap.record, ...s.projects.filter((p) => p.id !== snap.record.id)],
          activeProjectId: snap.record.id,
          snapshot: snap,
          saving: false,
          ...resetPerProjectUIState(),
          selectedTrackId: snap.document.tracks[0]?.id ?? null,
        }));
        hydrateProjectMediaSidecars(snap, get());
        return snap;
      } catch (err) {
        if (seq === openSeq) {
          set({ saving: false, error: toActionError(err) });
        }
        return null;
      }
    },

    openProject: async (projectId) => {
      resetProjectContext();
      const seq = openSeq;
      set({ openingProject: true, error: null });
      try {
        const snap = await rtClient.request(Actions.EDITOR_PROJECT_GET, {
          project_id: projectId,
        });
        if (seq !== openSeq) return null;
        committedSnapshot = snap;
        set((s) => ({
          activeProjectId: snap.record.id,
          snapshot: snap,
          openingProject: false,
          ...resetPerProjectUIState(),
          projects: [snap.record, ...s.projects.filter((p) => p.id !== snap.record.id)],
          selectedTrackId: snap.document.tracks[0]?.id ?? null,
        }));
        hydrateProjectMediaSidecars(snap, get());
        return snap;
      } catch (err) {
        if (seq === openSeq) {
          set({ openingProject: false, error: toActionError(err) });
        }
        return null;
      }
    },

    openFromStudio: async (episodeId) => {
      resetProjectContext();
      const seq = openSeq;
      set({ openingProject: true, error: null });
      try {
        const snap = await rtClient.request(Actions.EDITOR_OPEN_FROM_STUDIO, {
          episode_id: episodeId,
        });
        if (seq !== openSeq) return null;
        committedSnapshot = snap;
        set((s) => ({
          activeProjectId: snap.record.id,
          snapshot: snap,
          openingProject: false,
          ...resetPerProjectUIState(),
          projects: [snap.record, ...s.projects.filter((p) => p.id !== snap.record.id)],
          selectedTrackId: snap.document.tracks[0]?.id ?? null,
        }));
        hydrateProjectMediaSidecars(snap, get());
        return snap;
      } catch (err) {
        if (seq === openSeq) {
          set({ openingProject: false, error: toActionError(err) });
        }
        return null;
      }
    },

    refreshActiveProject: async (opts) => {
      const pid = get().activeProjectId;
      if (!pid) return null;
      const oSeq = openSeq;
      const rSeq = ++refreshSeq;
      if (!opts?.preserveError) {
        set({ error: null });
      }
      try {
        const snap = await rtClient.request(Actions.EDITOR_PROJECT_GET, {
          project_id: pid,
        });
        if (oSeq !== openSeq || rSeq !== refreshSeq || get().activeProjectId !== pid) {
          return null;
        }
        let applied = false;
        set((s) => {
          const projects = s.projects.some((p) => p.id === snap.record.id)
            ? s.projects.map((p) => (p.id === snap.record.id ? snap.record : p))
            : [snap.record, ...s.projects];
          const curRev =
            committedSnapshot?.record.id === snap.record.id
              ? committedSnapshot.document.revision
              : (s.snapshot?.document.revision ?? 0);
          if (snap.document.revision < curRev) {
            return { projects };
          }
          applied = true;
          const mergedSnap = preserveEqualRevisionMediaCache(snap, committedSnapshot ?? s.snapshot);
          committedSnapshot = mergedSnap;
          const replayedDoc = replayQueuedOptimisticOps(
            mergedSnap.document,
            opQueueEpoch,
            mergedSnap.record.id
          );
          const trackStillExists =
            s.selectedTrackId != null &&
            mergedSnap.document.tracks.some((tr) => tr.id === s.selectedTrackId);
          return {
            snapshot: replayedDoc ? { ...mergedSnap, document: replayedDoc } : mergedSnap,
            projects,
            selectedTrackId: trackStillExists
              ? s.selectedTrackId
              : (mergedSnap.document.tracks[0]?.id ?? null),
            ...(!opts?.preservePlayback ? { playing: false, shuttleRate: 1 } : {}),
          };
        });
        if (applied) {
          hydrateProjectMediaSidecars(snap, get());
          return snap;
        }
        return null;
      } catch (err) {
        if (
          oSeq === openSeq &&
          rSeq === refreshSeq &&
          get().activeProjectId === pid &&
          !opts?.preserveError
        ) {
          set({ error: toActionError(err) });
        }
        return null;
      }
    },

    renameProject: async (projectId, title) => {
      set({ saving: true, error: null });
      try {
        const rec = await rtClient.request(Actions.EDITOR_PROJECT_RENAME, {
          project_id: projectId,
          title,
        });
        if (committedSnapshot && committedSnapshot.record.id === rec.id) {
          committedSnapshot = { ...committedSnapshot, record: rec };
        }
        set((s) => ({
          saving: false,
          projects: s.projects.map((p) => (p.id === rec.id ? rec : p)),
          snapshot:
            s.snapshot && s.snapshot.record.id === rec.id
              ? { ...s.snapshot, record: rec }
              : s.snapshot,
        }));
        return true;
      } catch (err) {
        set({ saving: false, error: toActionError(err) });
        return false;
      }
    },

    deleteProject: async (projectId) => {
      set({ saving: true, error: null });
      try {
        await rtClient.request(Actions.EDITOR_PROJECT_DELETE, { project_id: projectId });
        const wasCurrent = get().activeProjectId === projectId;
        if (wasCurrent) {
          resetProjectContext();
          committedSnapshot = null;
        }
        set((s) => {
          const isCurrent = s.activeProjectId === projectId;
          return {
            saving: false,
            projects: s.projects.filter((p) => p.id !== projectId),
            ...(isCurrent
              ? {
                  activeProjectId: null,
                  snapshot: null,
                  selectedTrackId: null,
                  ...resetPerProjectUIState(),
                }
              : {}),
          };
        });
        return true;
      } catch (err) {
        set({ saving: false, error: toActionError(err) });
        return false;
      }
    },

    closeProject: () => {
      resetProjectContext();
      committedSnapshot = null;
      set({
        activeProjectId: null,
        snapshot: null,
        openingProject: false,
        saving: false,
        selectedTrackId: null,
        ...resetPerProjectUIState(),
      });
    },

    applyOps: (ops, label) => {
      const snap = get().snapshot;
      const pid = get().activeProjectId;
      if (!snap || !pid || snap.record.id !== pid || ops.length === 0) {
        return Promise.resolve(null);
      }
      set((s) => {
        if (!s.snapshot || s.activeProjectId !== pid || s.snapshot.record.id !== pid) {
          return {};
        }
        if (
          !committedSnapshot ||
          committedSnapshot.record.id !== s.snapshot.record.id ||
          (!mutationRunning &&
            pendingMutations.length === 0 &&
            committedSnapshot.document.revision !== s.snapshot.document.revision)
        ) {
          committedSnapshot = s.snapshot;
        }
        const committedRev = committedSnapshot?.document.revision ?? s.snapshot.document.revision;
        const nextDoc = applyOptimisticOps(s.snapshot.document, ops);
        return {
          snapshot: {
            ...s.snapshot,
            document: {
              ...nextDoc,
              revision: committedRev,
            },
          },
        };
      });
      return new Promise((resolve) => {
        const tail = pendingMutations[pendingMutations.length - 1];
        if (
          mutationRunning &&
          tail &&
          tail.kind === "ops" &&
          tail.epoch === opQueueEpoch &&
          tail.projectId === pid
        ) {
          tail.ops.push(...ops);
          if (label) tail.label = label;
          tail.resolvers.push(resolve);
          return;
        }
        pendingMutations.push({
          kind: "ops",
          epoch: opQueueEpoch,
          projectId: pid,
          ops: [...ops],
          label,
          resolvers: [resolve],
        });
        void pumpMutations();
      });
    },

    undo: () => {
      const snap = get().snapshot;
      const pid = get().activeProjectId;
      if (!snap || !pid || snap.record.id !== pid || (!mutationRunning && !snap.can_undo)) {
        return Promise.resolve(null);
      }
      set({ lastAgentBanner: null });
      return new Promise((resolve) => {
        pendingMutations.push({
          kind: "history",
          epoch: opQueueEpoch,
          projectId: pid,
          redo: false,
          resolve,
        });
        void pumpMutations();
      });
    },

    redo: () => {
      const snap = get().snapshot;
      const pid = get().activeProjectId;
      if (!snap || !pid || snap.record.id !== pid || (!mutationRunning && !snap.can_redo)) {
        return Promise.resolve(null);
      }
      return new Promise((resolve) => {
        pendingMutations.push({
          kind: "history",
          epoch: opQueueEpoch,
          projectId: pid,
          redo: true,
          resolve,
        });
        void pumpMutations();
      });
    },

    importMedia: async (payload) => {
      const pid = payload.project_id ?? get().activeProjectId;
      if (!pid) return [];
      const seq = openSeq;
      set({ saving: true, error: null });
      try {
        const res = await rtClient.request(Actions.EDITOR_IMPORT_MEDIA, {
          ...payload,
          project_id: pid,
        });
        const applied = commitSnapshotIfCurrent(res.snapshot, seq, opQueueEpoch);
        if (applied) {
          hydrateProjectMediaSidecars(res.snapshot, get());
        }
        return res.added;
      } catch (err) {
        set((s) => ({
          saving: seq === openSeq && !mutationRunning ? false : s.saving,
          ...(seq === openSeq && get().activeProjectId === pid
            ? { error: toActionError(err) }
            : {}),
        }));
        return [];
      }
    },

    exportProject: async (payload) => {
      const pid = payload.project_id ?? get().activeProjectId;
      if (!pid) return null;
      const seq = openSeq;
      set({ exporting: true, exportProgress: null, error: null });
      try {
        const out = await rtClient.request(
          Actions.EDITOR_EXPORT,
          { ...payload, project_id: pid },
          {
            onProgress: (p) => {
              if (!p.heartbeat && get().activeProjectId === pid && seq === openSeq) {
                set({ exportProgress: p });
              }
            },
          }
        );
        if (get().activeProjectId === pid && seq === openSeq) {
          set({ exporting: false, exportProgress: null, lastExportResult: out });
          void get().refreshActiveProject({ preserveError: true, preservePlayback: true });
        } else {
          set({ exporting: false, exportProgress: null });
        }
        return out;
      } catch (err) {
        set({
          exporting: false,
          exportProgress: null,
          ...(get().activeProjectId === pid && seq === openSeq
            ? { error: toActionError(err) }
            : {}),
        });
        return null;
      }
    },

    detectEncoders: async () => {
      try {
        const res = await rtClient.request(Actions.EDITOR_ENCODERS, {});
        set({ encoders: res.encoders });
      } catch {
        // keep existing encoder list
      }
    },

    ensureWaveformLoaded: (projectId, item, cacheUrl) => {
      if (!cacheUrl || !item.waveform_path) return;
      const cacheKey = `${projectId}:${item.id}:${item.waveform_path}`;
      if (get().waveformPeaks[cacheKey] || pendingWaveformFetches.has(cacheKey)) return;
      const epoch = sessionEpoch;
      pendingWaveformFetches.add(cacheKey);
      const endpoint = useConnectionStore.getState().endpoint;
      const url = resolveMediaHttpUrl(cacheUrl, endpoint);
      void fetch(url)
        .then((res) => (res.ok ? res.json() : null))
        .then((data: { peaks?: number[] } | null) => {
          if (epoch !== sessionEpoch || get().activeProjectId !== projectId) return;
          if (data && Array.isArray(data.peaks)) {
            const peaks = data.peaks;
            set((s) => ({
              waveformPeaks: { ...s.waveformPeaks, [cacheKey]: peaks },
            }));
          }
        })
        .catch(() => {})
        .finally(() => {
          if (epoch === sessionEpoch) pendingWaveformFetches.delete(cacheKey);
        });
    },

    ensureAssetUrl: (assetId) => {
      const clean = assetId.trim();
      if (!clean || assetSessions.has(clean)) return;
      const session = new SignedMediaSession();
      assetSessions.set(clean, session);
      const endpoint = useConnectionStore.getState().endpoint;
      session.subscribe(({ url }) => {
        if (!url || assetSessions.get(clean) !== session) return;
        const fullUrl = resolveMediaHttpUrl(url, endpoint);
        if (get().signedAssetUrls[clean] !== fullUrl)
          set((s) => ({ signedAssetUrls: { ...s.signedAssetUrls, [clean]: fullUrl } }));
      });
      session.configure(clean, { purpose: "preview" });
    },

    receiveDelta: (evt) => {
      const state = get();
      if (state.activeProjectId !== evt.project_id) {
        set({ projects: [evt.record, ...state.projects.filter((p) => p.id !== evt.project_id)] });
        return;
      }
      const base =
        committedSnapshot?.record.id === evt.project_id ? committedSnapshot : state.snapshot;
      const doc = base?.document;
      if (doc && evt.revision <= doc.revision) return;
      const refresh = () => void state.refreshActiveProject({ preservePlayback: true });
      if (!doc || doc.revision !== evt.base_revision || evt.revision !== evt.base_revision + 1)
        return refresh();
      const tracks = doc.tracks.slice();
      const seen = new Set<string>();
      for (const patch of [evt, ...(evt.additional ?? [])]) {
        const { track_id, start, remove, clips } = patch;
        const index = tracks.findIndex((t) => t.id === track_id);
        const track = tracks[index];
        if (
          !track ||
          seen.has(track_id) ||
          !Number.isSafeInteger(start) ||
          !Number.isSafeInteger(remove) ||
          start < 0 ||
          remove < 0 ||
          start + remove > track.clips.length ||
          !Array.isArray(clips)
        )
          return refresh();
        seen.add(track_id);
        tracks[index] = {
          ...track,
          clips: track.clips.slice(0, start).concat(clips, track.clips.slice(start + remove)),
        };
      }
      state.receiveProjectUpdated({
        ...evt,
        document: {
          ...doc,
          revision: evt.revision,
          updated_at: evt.updated_at,
          tracks,
        },
      });
    },
    receiveProjectUpdated: (evt) => {
      let appliedSnap: EditorProjectSnapshot | null = null;
      const agentTimeMs =
        evt.origin === "agent"
          ? resolveAgentFocusTimeMs(evt.document, evt.affected_clip_ids)
          : null;
      set((s) => {
        const cur = s.snapshot;
        const projects = s.projects.some((p) => p.id === evt.record.id)
          ? s.projects.map((p) => (p.id === evt.record.id ? evt.record : p))
          : [evt.record, ...s.projects];
        if (s.activeProjectId !== evt.project_id || !cur || cur.record.id !== evt.project_id) {
          return { projects };
        }
        const curCommittedRev =
          committedSnapshot?.record.id === evt.project_id
            ? committedSnapshot.document.revision
            : cur.document.revision;
        if (evt.revision < curCommittedRev) {
          return { projects };
        }
        const rawNextSnap: EditorProjectSnapshot = {
          record: evt.record,
          document: evt.document,
          can_undo: evt.can_undo,
          can_redo: evt.can_redo,
          undo_label: evt.undo_label,
          redo_label: evt.redo_label,
          cache_urls: evt.cache_urls,
        };
        const nextSnap = preserveEqualRevisionMediaCache(rawNextSnap, committedSnapshot ?? cur);
        appliedSnap = nextSnap;
        committedSnapshot = nextSnap;
        const replayedDoc = replayQueuedOptimisticOps(
          nextSnap.document,
          opQueueEpoch,
          evt.project_id
        );
        return {
          snapshot: replayedDoc ? { ...nextSnap, document: replayedDoc } : nextSnap,
          projects,
          ...(evt.origin === "agent"
            ? {
                ...(evt.affected_clip_ids.length > 0
                  ? { agentHighlightedClipIds: evt.affected_clip_ids }
                  : {}),
                agentPresence: {
                  label: evt.label || "AI",
                  timeMs: agentTimeMs,
                  clipIds: evt.affected_clip_ids,
                  revision: evt.revision,
                },
                lastAgentBanner: {
                  label: evt.label || "AI Edit",
                  canUndo: evt.can_undo,
                  revision: evt.revision,
                },
              }
            : {}),
        };
      });
      if (appliedSnap) {
        hydrateProjectMediaSidecars(appliedSnap, get());
        if (evt.origin === "agent") {
          clearHighlightTimer();
          const targetPid = evt.project_id;
          highlightTimer = setTimeout(() => {
            highlightTimer = null;
            if (get().activeProjectId === targetPid) {
              set({ agentHighlightedClipIds: [] });
            }
          }, appConfig.editor.agentHighlightMs);
          presenceTimer = setTimeout(
            () => {
              presenceTimer = null;
              if (get().activeProjectId === targetPid) {
                set({ agentPresence: null });
              }
            },
            Math.max(appConfig.editor.agentHighlightMs, 3600)
          );
        }
      }
    },

    receiveMediaCacheReady: (evt) => {
      const cur = get().snapshot;
      if (!cur || cur.record.id !== evt.project_id) return;
      if (evt.revision < cur.document.revision) return;

      let missedTrackRevision = false;
      set((s) => {
        const snap = s.snapshot;
        if (!snap || snap.record.id !== evt.project_id) return {};
        if (evt.revision < snap.document.revision) return {};
        if (evt.revision > snap.document.revision) {
          missedTrackRevision = true;
        }
        const hasItem = snap.document.media_bin.some((it) => it.id === evt.media_id);
        const nextBin = hasItem
          ? snap.document.media_bin.map((it) => (it.id === evt.media_id ? evt.item : it))
          : snap.document.media_bin;
        const nextCache = { ...(snap.cache_urls ?? {}), [evt.media_id]: evt.cache_urls };
        if (
          committedSnapshot &&
          committedSnapshot.record.id === evt.project_id &&
          evt.revision >= committedSnapshot.document.revision
        ) {
          const baseHasItem = committedSnapshot.document.media_bin.some(
            (it) => it.id === evt.media_id
          );
          committedSnapshot = {
            ...committedSnapshot,
            document: {
              ...committedSnapshot.document,
              media_bin: baseHasItem
                ? committedSnapshot.document.media_bin.map((it) =>
                    it.id === evt.media_id ? evt.item : it
                  )
                : committedSnapshot.document.media_bin,
            },
            cache_urls: { ...(committedSnapshot.cache_urls ?? {}), [evt.media_id]: evt.cache_urls },
          };
        }
        return {
          snapshot: {
            ...snap,
            document: {
              ...snap.document,
              // Never advance document.revision on media-cache events so missed track revisions stay detectable.
              media_bin: nextBin,
            },
            cache_urls: nextCache,
          },
        };
      });
      if (evt.cache_urls.waveform_url) {
        get().ensureWaveformLoaded(evt.project_id, evt.item, evt.cache_urls.waveform_url);
      }
      if (missedTrackRevision) {
        void get().refreshActiveProject({ preserveError: true, preservePlayback: true });
      }
    },

    copyGrade: (grade) => {
      set({ copiedGrade: grade ? { ...grade } : null });
    },

    pasteGrade: async (clipIds, label) => {
      const copied = get().copiedGrade;
      if (!copied || clipIds.length === 0) return;
      await get().applyOps([{ op: "update_clip", clip_ids: clipIds, grade: { ...copied } }], label);
    },

    importLUT: async (filePath) => {
      const pid = get().activeProjectId;
      if (!pid || !filePath.trim()) return null;
      const epoch = sessionEpoch;
      const seq = openSeq;
      set({ error: null });
      try {
        const res = await rtClient.request(Actions.EDITOR_IMPORT_LUT, {
          project_id: pid,
          file_path: filePath.trim(),
        });
        if (res.signed_url && epoch === sessionEpoch && get().activeProjectId === pid) {
          const endpoint = useConnectionStore.getState().endpoint;
          const fullUrl = resolveMediaHttpUrl(res.signed_url, endpoint);
          set((s) => ({ lutUrls: { ...s.lutUrls, [res.lut_path]: fullUrl } }));
          try {
            const txt = await fetch(fullUrl).then((r) => (r.ok ? r.text() : ""));
            if (txt && epoch === sessionEpoch) {
              const parsed = parseCubeLUT(txt);
              set((s) => ({ lutCache: { ...s.lutCache, [res.lut_path]: parsed } }));
            }
          } catch {
            // Non-fatal in headless test environments.
          }
        }
        return res;
      } catch (err) {
        if (seq === openSeq && get().activeProjectId === pid) {
          set({ error: toActionError(err) });
        }
        return null;
      }
    },

    ensureLUTLoaded: (lutPath) => {
      const clean = lutPath.trim();
      const pid = get().activeProjectId;
      if (!clean || !pid || get().lutCache[clean] || pendingLutLoads.has(clean)) return;
      const epoch = sessionEpoch;
      pendingLutLoads.add(clean);
      void rtClient
        .request(Actions.EDITOR_IMPORT_LUT, { project_id: pid, file_path: clean })
        .then(async (res) => {
          if (!res.signed_url || epoch !== sessionEpoch) return;
          const endpoint = useConnectionStore.getState().endpoint;
          const fullUrl = resolveMediaHttpUrl(res.signed_url, endpoint);
          const txt = await fetch(fullUrl).then((r) => (r.ok ? r.text() : ""));
          if (!txt || epoch !== sessionEpoch) return;
          const parsed = parseCubeLUT(txt);
          set((s) => ({
            lutUrls: { ...s.lutUrls, [clean]: fullUrl, [res.lut_path]: fullUrl },
            lutCache: { ...s.lutCache, [clean]: parsed, [res.lut_path]: parsed },
          }));
        })
        .catch(() => {})
        .finally(() => {
          if (epoch === sessionEpoch) pendingLutLoads.delete(clean);
        });
    },

    autoLevelClips: async (clipIds, targetLufs = -14) => {
      const pid = get().activeProjectId;
      if (!pid || clipIds.length === 0) return null;
      const seq = openSeq;
      set({ saving: true, error: null });
      try {
        const res = await rtClient.request(Actions.EDITOR_AUTO_LEVEL, {
          project_id: pid,
          clip_ids: clipIds,
          target_lufs: targetLufs,
        });
        commitSnapshotIfCurrent(res.snapshot, seq, opQueueEpoch);
        return res;
      } catch (err) {
        set((s) => ({
          saving: seq === openSeq && !mutationRunning ? false : s.saving,
          ...(seq === openSeq && get().activeProjectId === pid
            ? { error: toActionError(err) }
            : {}),
        }));
        return null;
      }
    },

    analyzeMedia: async (params) => {
      const pid = params.project_id ?? get().activeProjectId;
      if (!pid) return null;
      const seq = openSeq;
      set((s) => ({
        analyzingMediaIds: { ...s.analyzingMediaIds, [params.media_id]: true },
        error: null,
      }));
      try {
        const res = await rtClient.request(Actions.EDITOR_ANALYZE_MEDIA, {
          ...params,
          project_id: pid,
        });
        let appliedSnapshot = false;
        set((s) => {
          const nextAnalyzing = { ...s.analyzingMediaIds };
          delete nextAnalyzing[params.media_id];
          const projects = s.projects.some((p) => p.id === res.snapshot.record.id)
            ? s.projects.map((p) => (p.id === res.snapshot.record.id ? res.snapshot.record : p))
            : [res.snapshot.record, ...s.projects];
          if (s.activeProjectId !== pid || seq !== openSeq) {
            return { analyzingMediaIds: nextAnalyzing, projects };
          }
          const prevEntry = s.analysisByMedia[params.media_id] ?? {};
          const nextEntry: MediaAnalysisEntry = {
            beats: res.beats ?? prevEntry.beats,
            transcript: res.transcript ?? prevEntry.transcript,
          };
          const curRev =
            committedSnapshot?.record.id === res.snapshot.record.id
              ? committedSnapshot.document.revision
              : (s.snapshot?.document.revision ?? 0);
          const canCommitSnap =
            s.activeProjectId === res.snapshot.record.id &&
            res.snapshot.document.revision >= curRev;
          let nextSnap: EditorProjectSnapshot | null = null;
          if (canCommitSnap) {
            appliedSnapshot = true;
            const mergedSnap = preserveEqualRevisionMediaCache(
              res.snapshot,
              committedSnapshot ?? s.snapshot
            );
            committedSnapshot = mergedSnap;
            const replayedDoc = replayQueuedOptimisticOps(
              mergedSnap.document,
              opQueueEpoch,
              mergedSnap.record.id
            );
            nextSnap = replayedDoc ? { ...mergedSnap, document: replayedDoc } : mergedSnap;
          }
          return {
            analyzingMediaIds: nextAnalyzing,
            analysisByMedia: { ...s.analysisByMedia, [params.media_id]: nextEntry },
            ...(nextSnap ? { snapshot: nextSnap } : {}),
            projects,
          };
        });
        if (appliedSnapshot) {
          hydrateProjectMediaSidecars(res.snapshot, get());
        }
        return res;
      } catch (err) {
        set((s) => {
          const nextAnalyzing = { ...s.analyzingMediaIds };
          delete nextAnalyzing[params.media_id];
          return {
            analyzingMediaIds: nextAnalyzing,
            ...(s.activeProjectId === pid && seq === openSeq ? { error: toActionError(err) } : {}),
          };
        });
        return null;
      }
    },

    loadProjectAnalysis: async (projectId, mediaId) => {
      const seq = openSeq;
      try {
        const res = await rtClient.request(Actions.EDITOR_GET_ANALYSIS, {
          project_id: projectId,
          ...(mediaId ? { media_id: mediaId } : {}),
        });
        if (!res.entries || res.entries.length === 0) return;
        set((s) => {
          if (seq !== openSeq || s.activeProjectId !== projectId) return {};
          const merged = { ...s.analysisByMedia };
          for (const e of res.entries) {
            merged[e.media_id] = {
              beats: e.beats ?? merged[e.media_id]?.beats,
              transcript: e.transcript ?? merged[e.media_id]?.transcript,
            };
          }
          return { analysisByMedia: merged };
        });
      } catch {
        // keep existing cached analysis map
      }
    },

    searchMedia: async (query) => {
      const pid = get().activeProjectId;
      const seq = ++searchSeq;
      const openSnap = openSeq;
      set({ searchQuery: query });
      if (!pid || !query.trim()) {
        set({ searchHits: null });
        return [];
      }
      try {
        const res = await rtClient.request(Actions.EDITOR_SEARCH_MEDIA, {
          project_id: pid,
          query: query.trim(),
        });
        if (seq !== searchSeq || openSnap !== openSeq || get().activeProjectId !== pid) {
          return [];
        }
        set({ searchHits: res.hits });
        return res.hits;
      } catch (err) {
        if (seq === searchSeq && openSnap === openSeq && get().activeProjectId === pid) {
          set({ error: toActionError(err) });
        }
        return [];
      }
    },

    cutToBeat: async (params) => {
      const pid = params.project_id ?? get().activeProjectId;
      if (!pid) return null;
      const seq = openSeq;
      set({ saving: true, error: null });
      try {
        const snap = await rtClient.request(Actions.EDITOR_CUT_TO_BEAT, {
          ...params,
          project_id: pid,
        });
        const applied = commitSnapshotIfCurrent(snap, seq, opQueueEpoch);
        if (applied) {
          hydrateProjectMediaSidecars(snap, get());
        }
        return snap;
      } catch (err) {
        set((s) => ({
          saving: seq === openSeq && !mutationRunning ? false : s.saving,
          ...(seq === openSeq && get().activeProjectId === pid
            ? { error: toActionError(err) }
            : {}),
        }));
        return null;
      }
    },

    resyncAfterReconnect: async () => {
      const activeId = get().activeProjectId;
      sessionEpoch += 1;
      pendingWaveformFetches.clear();
      disposeAssetSessions();
      pendingLutLoads.clear();
      set({ signedAssetUrls: {}, lutUrls: {} });
      const listed = await fetchProjectsInternal();
      if (!activeId) return;
      if (get().activeProjectId !== activeId) return;
      if (listed && !listed.some((p) => p.id === activeId)) {
        get().closeProject();
        return;
      }
      await get().refreshActiveProject({ preservePlayback: false });
    },
  };
});

let syncingFromClock = false;
editorClock.bindStoreSync((patch) => {
  syncingFromClock = true;
  try {
    useEditorStore.setState(patch);
  } finally {
    syncingFromClock = false;
  }
});

useEditorStore.subscribe((state, prev) => {
  if (syncingFromClock) return;
  if (state.playheadMs !== prev.playheadMs) {
    editorClock.setPlayheadMs(state.playheadMs, { fromStore: true });
  }
  if (state.skimMs !== prev.skimMs) {
    editorClock.setSkimMs(state.skimMs, { fromStore: true });
  }
});

projectStores.editor = useEditorStore;
