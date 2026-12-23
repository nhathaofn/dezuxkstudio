import type React from "react";
import {
  Clapperboard,
  Film,
  Image as ImageIcon,
  LayoutDashboard,
  Scissors,
  Sparkles,
  Volume2,
  type LucideIcon,
} from "lucide-react";
import type { MessageKey } from "../lib/i18n";

export interface EditorNavState {
  projectId?: string;
  importAssetIds?: string[];
  importPaths?: string[];
  studioEpisodeId?: string;
}

export interface NavRoute {
  path: string;
  label: MessageKey;
  icon: LucideIcon;
  /** Visual grouping in the top header bar. */
  group?: "workspace" | "tool";
  /** Code-split page module; its default export is the page component. */
  load: () => Promise<{ default: React.ComponentType }>;
}

/** Single route table: drives both the router and the header navigation. */
export const navRoutes: NavRoute[] = [
  {
    path: "/",
    label: "nav.overview",
    icon: LayoutDashboard,
    group: "workspace",
    load: () => import("../features/system/OverviewView"),
  },
  {
    path: "/studio",
    label: "nav.studio",
    icon: Clapperboard,
    group: "workspace",
    load: () => import("../features/studio/StudioView"),
  },
  {
    path: "/editor",
    label: "nav.editor",
    icon: Scissors,
    group: "workspace",
    load: () => import("../features/editor/EditorView"),
  },
  {
    path: "/watermark",
    label: "nav.watermark",
    icon: Sparkles,
    group: "tool",
    load: () => import("../features/watermark/WatermarkView"),
  },
  {
    path: "/image",
    label: "nav.image",
    icon: ImageIcon,
    group: "tool",
    load: () => import("../features/mediagen/ImageGenView"),
  },
  {
    path: "/video",
    label: "nav.video",
    icon: Film,
    group: "tool",
    load: () => import("../features/mediagen/VideoGenView"),
  },
  {
    path: "/tts",
    label: "nav.tts",
    icon: Volume2,
    group: "tool",
    load: () => import("../features/mediagen/TTSGenView"),
  },
];

export const settingsRoute: Omit<NavRoute, "icon"> = {
  path: "/settings",
  label: "header.settings",
  load: () => import("../features/preferences/SettingsView"),
};

/** State payload passed when performing 1-click cross-actions into /watermark */
export interface WatermarkNavState {
  asset_id?: string;
  path?: string;
}
