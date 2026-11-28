export type EditorToolMode = "select" | "razor";

export type InspectorTab = "basic" | "color" | "speed" | "audio";

export interface EditorToggles {
  strip: boolean;
  snap: boolean;
  sticky: boolean;
  skim: boolean;
  audioScrub: boolean;
}

export interface EditorPaneSizes {
  libraryWidthPx: number;
  inspectorWidthPx: number;
  timelineHeightPx: number;
}

export type ShortcutAction =
  | "tool_select"
  | "tool_razor"
  | "toggle_play"
  | "shuttle_back"
  | "shuttle_stop"
  | "shuttle_forward"
  | "step_back"
  | "step_forward"
  | "set_in"
  | "set_out"
  | "add_marker"
  | "split"
  | "undo"
  | "redo"
  | "delete"
  | "ripple_delete"
  | "toggle_sticky"
  | "toggle_snap"
  | "open_command_palette";

export type ShortcutMap = Record<ShortcutAction, string>;

export interface SequencePreset {
  id: string;
  labelKey:
    | "editor.preset.landscape"
    | "editor.preset.vertical"
    | "editor.preset.square"
    | "editor.preset.uhd";
  width: number;
  height: number;
}

export const SEQUENCE_PRESETS: SequencePreset[] = [
  { id: "16:9", labelKey: "editor.preset.landscape", width: 1920, height: 1080 },
  { id: "9:16", labelKey: "editor.preset.vertical", width: 1080, height: 1920 },
  { id: "1:1", labelKey: "editor.preset.square", width: 1080, height: 1080 },
  { id: "4k", labelKey: "editor.preset.uhd", width: 3840, height: 2160 },
];

export const FPS_PRESETS = [24, 25, 30, 50, 60] as const;

export const SOLID_COLOR_PRESETS = [
  "#000000",
  "#FFFFFF",
  "#0F172A",
  "#1E3A8A",
  "#065F46",
  "#7F1D1D",
] as const;

export const ASPECT_RATIO_PRESETS = ["source", "16:9", "9:16", "1:1", "4:5", "4:3"] as const;
export type AspectRatioPreset = (typeof ASPECT_RATIO_PRESETS)[number];

export const LOUDNESS_TARGETS = ["raw", "youtube", "podcast", "broadcast", "broadcast_us"] as const;
export type LoudnessTargetPreset = (typeof LOUDNESS_TARGETS)[number];

export interface ReframeGuideState {
  enabled: boolean;
  aspectRatio: AspectRatioPreset;
  x: number;
  y: number;
}

export interface MediaAnalysisEntry {
  beats?: import("../../../contracts/generated").MediaBeatsAnalysis;
  transcript?: import("../../../contracts/generated").MediaTranscriptAnalysis;
}
