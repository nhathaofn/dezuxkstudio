import { create } from "zustand";
import {
  Actions,
  NodeTypes,
  type AgentUICommandAckPayload,
  type AgentUICommandEvent,
  type StudioEpisodeStage,
} from "../../contracts/generated";
import { rtClient } from "../../lib/rtClient";
import { projectStores } from "../../app/projectStores";
import { useNodeSpecsStore } from "../workflow/useNodeSpecs";
import { useWatermarkStore } from "../watermark/useWatermarkStore";
import { useImageGenStore, useTTSGenStore, useVideoGenStore } from "../mediagen/useMediaGenStores";
import { fromLocalPath } from "../mediagen/types";

export const ALLOWED_UI_ROUTES = new Set<string>([
  "/",
  "/studio",
  "/editor",
  "/watermark",
  "/image",
  "/video",
  "/tts",
  "/settings",
]);

const FEATURE_ROUTES: Record<string, string> = {
  [NodeTypes.WATERMARK_REMOVER]: "/watermark",
  [NodeTypes.VIDEO_WATERMARK_REMOVE]: "/watermark",
  [NodeTypes.IMAGE_GENERATE]: "/image",
  [NodeTypes.VIDEO_GENERATE]: "/video",
  [NodeTypes.TTS_GENERATE]: "/tts",
  [NodeTypes.EDITOR_EXPORT]: "/editor",
  [NodeTypes.SCRIPT_NORMALIZE]: "/studio",
  [NodeTypes.EXTRACT_ASSETS]: "/studio",
  [NodeTypes.AUTHOR_SHOT_PROMPTS]: "/studio",
};

type NavigateFn = (path: string, opts?: { state?: unknown }) => void;

let activeNavigator: NavigateFn | null = null;

export function setAgentUINavigator(nav: NavigateFn | null): void {
  activeNavigator = nav;
}

export interface AgentUIHighlightState {
  studioTargetKind: "asset" | "shot" | null;
  studioTargetIds: string[];
  studioFocusSeq: number;
  studioClearDraftSeq: number;
  highlightedTool: string | null;
  toolHighlightSeq: number;

  setStudioFocus: (kind: "asset" | "shot" | null, ids: string[]) => void;
  clearStudioHighlight: (id?: string) => void;
  bumpClearDraft: () => void;
  pulseToolHighlight: (feature: string) => void;
  clearToolHighlight: () => void;
}

export const useAgentUIHighlightStore = create<AgentUIHighlightState>((set) => ({
  studioTargetKind: null,
  studioTargetIds: [],
  studioFocusSeq: 0,
  studioClearDraftSeq: 0,
  highlightedTool: null,
  toolHighlightSeq: 0,

  setStudioFocus: (kind, ids) =>
    set((s) => ({
      studioTargetKind: kind,
      studioTargetIds: ids,
      studioFocusSeq: s.studioFocusSeq + 1,
    })),

  clearStudioHighlight: (id) =>
    set((s) => {
      if (!id) return { studioTargetKind: null, studioTargetIds: [] };
      const next = s.studioTargetIds.filter((x) => x !== id);
      return {
        studioTargetIds: next,
        studioTargetKind: next.length === 0 ? null : s.studioTargetKind,
      };
    }),

  bumpClearDraft: () => set((s) => ({ studioClearDraftSeq: s.studioClearDraftSeq + 1 })),

  pulseToolHighlight: (feature) =>
    set((s) => ({ highlightedTool: feature, toolHighlightSeq: s.toolHighlightSeq + 1 })),

  clearToolHighlight: () => set({ highlightedTool: null }),
}));

export interface ApplyFieldsResult {
  applied: string[];
  skipped: string[];
  message?: string;
}

export interface AgentUIAdapter {
  setFields?: (fields: Record<string, unknown>, files: string[]) => ApplyFieldsResult;
  triggerRun?: () => Promise<string | void> | string | void;
}

const customAdapters = new Map<string, AgentUIAdapter>();

/** Optional screen-level override/registration for custom UI controls. */
export function registerAgentUIAdapter(feature: string, adapter: AgentUIAdapter): () => void {
  customAdapters.set(feature, adapter);
  return () => {
    if (customAdapters.get(feature) === adapter) {
      customAdapters.delete(feature);
    }
  };
}

function asString(v: unknown): string | undefined {
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return undefined;
}

function asBool(v: unknown): boolean | undefined {
  if (typeof v === "boolean") return v;
  if (typeof v === "string") {
    const norm = v.trim().toLowerCase();
    if (norm === "true" || norm === "1" || norm === "yes") return true;
    if (norm === "false" || norm === "0" || norm === "no") return false;
  }
  return undefined;
}

function asNumber(v: unknown): number | undefined {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  if (typeof v === "string" && v.trim() !== "") {
    const n = Number(v);
    if (Number.isFinite(n)) return n;
  }
  return undefined;
}

function asStringList(v: unknown): string[] | undefined {
  if (typeof v === "string" && v.trim() !== "") return [v.trim()];
  if (Array.isArray(v)) {
    const out = v.filter((x): x is string => typeof x === "string" && x.trim() !== "").map((s) => s.trim());
    return out.length > 0 ? out : undefined;
  }
  return undefined;
}

function applyWatermarkImageFields(
  fields: Record<string, unknown>,
  files: string[]
): ApplyFieldsResult {
  const st = useWatermarkStore.getState();
  const applied: string[] = [];
  const skipped: string[] = [];

  st.setMediaKind("image");
  if (files.length === 1) {
    st.setInputPath(files[0]);
    st.setInputPaths([]);
    applied.push("input_path");
  } else if (files.length > 1) {
    st.setInputPath("");
    st.setInputPaths(files);
    applied.push("input_paths");
  }

  for (const [k, v] of Object.entries(fields)) {
    switch (k) {
      case "input_path":
      case "path": {
        const s = asString(v);
        if (s !== undefined) {
          st.setInputPath(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "input_paths":
      case "paths": {
        const list = asStringList(v);
        if (list) {
          st.setInputPaths(list);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "inplace": {
        const b = asBool(v);
        if (b !== undefined) {
          st.setInPlace(b);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "output_dir": {
        const s = asString(v);
        if (s !== undefined) {
          st.setOutputDir(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "copy_clean": {
        const b = asBool(v);
        if (b !== undefined) {
          st.setCopyClean(b);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "preserve_tree": {
        const b = asBool(v);
        if (b !== undefined) {
          st.setPreserveTree(b);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "workers": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setWorkers(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "corner": {
        const s = asString(v);
        if (s !== undefined) {
          st.setCorner(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      default:
        skipped.push(k);
    }
  }
  return { applied, skipped };
}

function applyWatermarkVideoFields(
  fields: Record<string, unknown>,
  files: string[]
): ApplyFieldsResult {
  const st = useWatermarkStore.getState();
  const applied: string[] = [];
  const skipped: string[] = [];

  st.setMediaKind("video");
  if (files.length > 0) {
    st.setVideoInputPath(files[0]);
    applied.push("video_input_path");
  }

  for (const [k, v] of Object.entries(fields)) {
    switch (k) {
      case "video_input_path":
      case "video_path":
      case "input_path":
      case "path": {
        const s = asString(v);
        if (s !== undefined) {
          st.setVideoInputPath(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "mode": {
        const s = asString(v);
        if (s !== undefined) {
          st.setVideoMode(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "x": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setVideoX(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "y": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setVideoY(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "width": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setVideoWidth(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "height": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setVideoHeight(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "crop_edge": {
        const s = asString(v);
        if (s !== undefined) {
          st.setVideoCropEdge(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "crop_px": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setVideoCropPx(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "output_dir": {
        const s = asString(v);
        if (s !== undefined) {
          st.setOutputDir(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      default:
        skipped.push(k);
    }
  }
  return { applied, skipped };
}

function applyImageGenFields(
  fields: Record<string, unknown>,
  files: string[]
): ApplyFieldsResult {
  const st = useImageGenStore.getState();
  const applied: string[] = [];
  const skipped: string[] = [];

  if (files.length > 0) {
    st.clearRefs();
    st.addRefs(files.map(fromLocalPath));
    applied.push("refs");
  }

  for (const [k, v] of Object.entries(fields)) {
    switch (k) {
      case "prompt": {
        const s = asString(v);
        if (s !== undefined) {
          st.setPrompt(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "model": {
        const s = asString(v);
        if (s !== undefined) {
          st.setModel(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "aspect_ratio": {
        const s = asString(v);
        if (s !== undefined) {
          st.setAspectRatio(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "resolution": {
        const s = asString(v);
        if (s !== undefined) {
          st.setResolution(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "seed": {
        const s = asString(v);
        if (s !== undefined) {
          st.setSeed(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "output_dir": {
        const s = asString(v);
        if (s !== undefined) {
          st.setOutputDir(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "refs":
      case "reference_images": {
        const list = asStringList(v);
        if (list) {
          st.clearRefs();
          st.addRefs(list.map(fromLocalPath));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      default:
        skipped.push(k);
    }
  }
  return { applied, skipped };
}

function applyVideoGenFields(
  fields: Record<string, unknown>,
  files: string[]
): ApplyFieldsResult {
  const st = useVideoGenStore.getState();
  const applied: string[] = [];
  const skipped: string[] = [];

  if (files.length > 0) {
    useVideoGenStore.setState({ refs: files.map(fromLocalPath), error: null });
    applied.push("refs");
  }

  for (const [k, v] of Object.entries(fields)) {
    switch (k) {
      case "prompt": {
        const s = asString(v);
        if (s !== undefined) {
          st.setPrompt(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "model": {
        const s = asString(v);
        if (s !== undefined) {
          st.setModel(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "aspect_ratio": {
        const s = asString(v);
        if (s !== undefined) {
          st.setAspectRatio(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "resolution": {
        const s = asString(v);
        if (s !== undefined) {
          st.setResolution(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "duration":
      case "duration_sec": {
        const n = asNumber(v);
        if (n !== undefined) {
          st.setDuration(Math.round(n));
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "generate_audio": {
        const b = asBool(v);
        if (b !== undefined) {
          st.setGenerateAudio(b);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "seed": {
        const s = asString(v);
        if (s !== undefined) {
          st.setSeed(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "output_dir": {
        const s = asString(v);
        if (s !== undefined) {
          st.setOutputDir(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "start_image": {
        const s = asString(v);
        if (s !== undefined) {
          st.setStartImage(s ? fromLocalPath(s) : null);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "end_image": {
        const s = asString(v);
        if (s !== undefined) {
          st.setEndImage(s ? fromLocalPath(s) : null);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "refs":
      case "reference_images": {
        const list = asStringList(v);
        if (list) {
          useVideoGenStore.setState({ refs: list.map(fromLocalPath), error: null });
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      default:
        skipped.push(k);
    }
  }
  return { applied, skipped };
}

function applyTTSGenFields(fields: Record<string, unknown>): ApplyFieldsResult {
  const st = useTTSGenStore.getState();
  const applied: string[] = [];
  const skipped: string[] = [];

  for (const [k, v] of Object.entries(fields)) {
    switch (k) {
      case "text":
      case "prompt": {
        const s = asString(v);
        if (s !== undefined) {
          st.setText(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "model": {
        const s = asString(v);
        if (s !== undefined) {
          st.setModel(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "voice": {
        const s = asString(v);
        if (s !== undefined) {
          st.setVoice(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "format": {
        const s = asString(v);
        if (s !== undefined) {
          st.setFormat(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "speed": {
        const s = asString(v);
        if (s !== undefined) {
          st.setSpeed(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "language": {
        const s = asString(v);
        if (s !== undefined) {
          st.setLanguage(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      case "output_dir": {
        const s = asString(v);
        if (s !== undefined) {
          st.setOutputDir(s);
          applied.push(k);
        } else skipped.push(k);
        break;
      }
      default:
        skipped.push(k);
    }
  }
  return { applied, skipped };
}

function getDefaultAdapter(feature: string): AgentUIAdapter | null {
  switch (feature) {
    case NodeTypes.WATERMARK_REMOVER:
      return {
        setFields: applyWatermarkImageFields,
        triggerRun: () => {
          const st = useWatermarkStore.getState();
          st.setMediaKind("image");
          void st.removeWatermark();
          return "Started watermark removal in UI.";
        },
      };
    case NodeTypes.VIDEO_WATERMARK_REMOVE:
      return {
        setFields: applyWatermarkVideoFields,
        triggerRun: () => {
          const st = useWatermarkStore.getState();
          st.setMediaKind("video");
          void st.removeVideoWatermark();
          return "Started video watermark removal in UI.";
        },
      };
    case NodeTypes.IMAGE_GENERATE:
      return {
        setFields: applyImageGenFields,
        triggerRun: () => {
          const spec = useNodeSpecsStore.getState().specs?.find((s) => s.type === NodeTypes.IMAGE_GENERATE);
          void useImageGenStore.getState().generate(spec);
          return "Started image generation in UI.";
        },
      };
    case NodeTypes.VIDEO_GENERATE:
      return {
        setFields: applyVideoGenFields,
        triggerRun: () => {
          const spec = useNodeSpecsStore.getState().specs?.find((s) => s.type === NodeTypes.VIDEO_GENERATE);
          void useVideoGenStore.getState().generate(spec);
          return "Started video generation in UI.";
        },
      };
    case NodeTypes.TTS_GENERATE:
      return {
        setFields: (fields) => applyTTSGenFields(fields),
        triggerRun: () => {
          const spec = useNodeSpecsStore.getState().specs?.find((s) => s.type === NodeTypes.TTS_GENERATE);
          void useTTSGenStore.getState().generate(spec);
          return "Started speech generation in UI.";
        },
      };
    default:
      return null;
  }
}

function navigateTo(route: string, state?: Record<string, unknown>): boolean {
  if (!ALLOWED_UI_ROUTES.has(route) || !activeNavigator) return false;
  let target = route;
  if (route === "/settings" && state && typeof state.tab === "string" && state.tab.trim() !== "") {
    target = `/settings?tab=${encodeURIComponent(state.tab.trim())}`;
  }
  activeNavigator(target, state ? { state } : undefined);
  return true;
}

async function getStudioStore() {
  if (projectStores.studio) return projectStores.studio;
  const mod = await import("../studio/useStudioStore");
  return mod.useStudioStore;
}

async function getEditorStore() {
  if (projectStores.editor) return projectStores.editor;
  const mod = await import("../editor/useEditorStore");
  return mod.useEditorStore;
}

/** Applies a backend AgentUICommandEvent to the active React/Zustand UI and returns its ack payload. */
export async function applyAgentUICommand(
  cmd: AgentUICommandEvent
): Promise<AgentUICommandAckPayload> {
  const baseAck = (ok: boolean, extra?: Partial<AgentUICommandAckPayload>): AgentUICommandAckPayload => ({
    request_id: cmd.request_id,
    ok,
    route: cmd.route,
    feature: cmd.feature,
    ...extra,
  });

  try {
    switch (cmd.action) {
      case "navigate": {
        const route = cmd.route || "";
        if (!ALLOWED_UI_ROUTES.has(route)) {
          return baseAck(false, { error: `Unsupported route: ${route}` });
        }
        if (route === "/watermark" && cmd.state && typeof cmd.state.media_kind === "string") {
          const mk = cmd.state.media_kind.toLowerCase();
          if (mk === "image" || mk === "video") {
            useWatermarkStore.getState().setMediaKind(mk);
          }
        }
        const ok = navigateTo(route, cmd.state);
        return baseAck(ok, ok ? { message: `Switched view to ${route}.` } : { error: "Router navigator is not ready." });
      }

      case "set_fields": {
        const feature = cmd.feature || "";
        const route = cmd.route || FEATURE_ROUTES[feature] || "";
        const adapter = customAdapters.get(feature) ?? getDefaultAdapter(feature);
        if (!adapter?.setFields) {
          return baseAck(false, { error: `No UI form adapter registered for ${feature}` });
        }
        if (route) navigateTo(route);
        const res = adapter.setFields(cmd.fields ?? {}, cmd.files ?? []);
        if (cmd.highlight) {
          useAgentUIHighlightStore.getState().pulseToolHighlight(feature);
        }
        return baseAck(true, {
          route,
          feature,
          applied_fields: res.applied,
          skipped_fields: res.skipped,
          message: res.message ?? `Updated ${feature} fields on ${route}.`,
        });
      }

      case "trigger_run": {
        const feature = cmd.feature || "";
        const route = cmd.route || FEATURE_ROUTES[feature] || "";
        const adapter = customAdapters.get(feature) ?? getDefaultAdapter(feature);
        if (!adapter?.triggerRun) {
          return baseAck(false, { error: `No UI run handler registered for ${feature}` });
        }
        if (route) navigateTo(route);
        const msg = await adapter.triggerRun();
        return baseAck(true, {
          route,
          feature,
          message: typeof msg === "string" && msg ? msg : `Triggered ${feature} on ${route}.`,
        });
      }

      case "studio_focus": {
        const focus = cmd.studio;
        navigateTo("/studio");
        const studioStore = await getStudioStore();
        const st = studioStore.getState();

        if (focus?.project_id) {
          const sameProj = st.activeProjectId === focus.project_id;
          if (!sameProj || focus.force_reload) {
            await studioStore.getState().selectProject(focus.project_id, {
              preserveEpisode: sameProj && (!focus.episode_id || focus.episode_id === st.activeEpisodeId),
            });
          }
        }
        if (focus?.episode_id) {
          const curEp = studioStore.getState().activeEpisodeId;
          if (curEp !== focus.episode_id || focus.force_reload) {
            await studioStore.getState().selectEpisode(focus.episode_id, {
              preserveStage: Boolean(focus.stage),
              silent: false,
            });
          }
        }
        if (focus?.force_reload) {
          useAgentUIHighlightStore.getState().bumpClearDraft();
        }
        if (focus?.stage) {
          if (focus.stage === "settings") {
            studioStore.getState().setProjectSettingsTab(true);
          } else {
            studioStore.getState().setActiveStage(focus.stage as StudioEpisodeStage);
          }
        }
        if (focus?.drawer === "queue") {
          studioStore.getState().openQueueDrawer(true);
        } else if (focus?.drawer === "none") {
          studioStore.getState().openQueueDrawer(false);
          studioStore.getState().openVersionDrawer(null);
        }

        const ids = [
          ...(focus?.target_id ? [focus.target_id] : []),
          ...(focus?.target_ids ?? []),
        ].filter(Boolean);
        if (ids.length > 0 && (focus?.target_kind === "asset" || focus?.target_kind === "shot")) {
          useAgentUIHighlightStore.getState().setStudioFocus(focus.target_kind, ids);
        } else if (focus?.force_reload) {
          useAgentUIHighlightStore.getState().clearStudioHighlight();
        }

        return baseAck(true, {
          route: "/studio",
          message: `Focused /studio${focus?.stage ? ` (${focus.stage})` : ""}.`,
        });
      }

      case "editor_focus": {
        const focus = cmd.editor;
        navigateTo("/editor");
        const editorStore = await getEditorStore();
        const st = editorStore.getState();

        if (focus?.project_id) {
          if (st.activeProjectId !== focus.project_id) {
            await editorStore.getState().openProject(focus.project_id);
          }
        } else if (focus?.episode_id) {
          await editorStore.getState().openFromStudio(focus.episode_id);
        }
        if (focus?.select_clip_ids && focus.select_clip_ids.length > 0) {
          editorStore.getState().selectClips(focus.select_clip_ids);
        }
        if (focus?.playhead_ms !== undefined && focus.playhead_ms !== null) {
          editorStore.getState().setPlayheadMs(focus.playhead_ms);
        }
        return baseAck(true, {
          route: "/editor",
          message: "Focused /editor timeline.",
        });
      }

      default:
        return baseAck(false, { error: `Unknown UI command action: ${cmd.action}` });
    }
  } catch (err) {
    return baseAck(false, { error: err instanceof Error ? err.message : String(err) });
  }
}

/** Handles incoming EventAgentUICommand events and acknowledges them back to the backend. */
export async function handleAgentUICommand(cmd: AgentUICommandEvent): Promise<void> {
  const ack = await applyAgentUICommand(cmd);
  try {
    await rtClient.request(Actions.AGENT_UI_COMMAND_ACK, ack);
  } catch {
    // Socket may have disconnected mid-command.
  }
}
