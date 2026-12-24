import React, { useEffect, useMemo } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  CommandPalette,
  type CommandPaletteItem,
} from "../features/editor/components/CommandPalette";
import { useAgentDrawerStore } from "../features/agent/useAgentDrawerStore";
import { useMediaLibraryStore } from "../features/media/useMediaLibraryStore";
import { usePreferencesStore } from "../features/preferences/usePreferencesStore";
import { useStudioStore } from "../features/studio/useStudioStore";
import { useEditorStore } from "../features/editor/useEditorStore";
import { toast } from "../components/ui/useToastStore";
import { useT } from "../lib/i18n";
import { navRoutes } from "./navigation";
import { useCommandPaletteStore } from "./useCommandPaletteStore";

export const GlobalCommandPalette: React.FC = () => {
  const t = useT();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const open = useCommandPaletteStore((s) => s.open);
  const setOpen = useCommandPaletteStore((s) => s.setOpen);
  const toggle = useCommandPaletteStore((s) => s.toggle);

  const theme = usePreferencesStore((s) => s.prefs.theme);
  const language = usePreferencesStore((s) => s.prefs.language);
  const updatePrefs = usePreferencesStore((s) => s.update);
  const studioProjects = useStudioStore((s) => s.projects);
  const editorProjects = useEditorStore((s) => s.projects);
  const hasOpenEditorProject = useEditorStore((s) => Boolean(s.snapshot));

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
      if (e.key.toLowerCase() !== "k") return;

      // Inside an open Editor timeline, Ctrl+K belongs to the Editor palette;
      // Ctrl+Shift+K always opens the global app palette.
      if (pathname === "/editor" && hasOpenEditorProject && !e.shiftKey) return;

      e.preventDefault();
      toggle();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [pathname, hasOpenEditorProject, toggle]);

  const items = useMemo<CommandPaletteItem[]>(() => {
    const catNav = t("palette.catNavigate");
    const catPref = t("palette.catPreferences");
    const catPanel = t("palette.catPanels");
    const catRecent = t("palette.catRecent");

    const list: CommandPaletteItem[] = [
      ...navRoutes.map((route) => ({
        id: `nav:${route.path}`,
        category: catNav,
        label: t(route.label),
        keywords: `go open route ${route.path}`,
        onRun: () => navigate(route.path),
      })),
      {
        id: "nav:settings:general",
        category: catNav,
        label: `${t("header.settings")} — ${t("settings.tabs.general")}`,
        keywords: "settings general theme language workspace",
        onRun: () => navigate("/settings?tab=general"),
      },
      {
        id: "nav:settings:providers",
        category: catNav,
        label: `${t("header.settings")} — ${t("settings.tabs.providers")}`,
        keywords: "settings providers api key models openai gemini",
        onRun: () => navigate("/settings?tab=providers"),
      },
      {
        id: "nav:settings:tools",
        category: catNav,
        label: `${t("header.settings")} — ${t("settings.tabs.tools")}`,
        keywords: "settings binaries tools ffmpeg whisper",
        onRun: () => navigate("/settings?tab=tools"),
      },
      {
        id: "nav:settings:logs",
        category: catNav,
        label: `${t("header.settings")} — ${t("settings.tabs.logs")}`,
        keywords: "settings logs console diagnostics",
        onRun: () => navigate("/settings?tab=logs"),
      },
      {
        id: "panel:agent",
        category: catPanel,
        label: t("agent.title"),
        keywords: "agent assistant chat drawer bot",
        onRun: () => useAgentDrawerStore.getState().togglePanel(),
      },
      {
        id: "panel:media",
        category: catPanel,
        label: t("media.library.title"),
        keywords: "media library assets drawer files",
        onRun: () => useMediaLibraryStore.getState().toggleDrawer(),
      },
      {
        id: "pref:theme-light",
        category: catPref,
        label: `${t("settings.theme.title")}: ${t("theme.light")}`,
        keywords: "theme light mode bright",
        disabled: theme === "light",
        onRun: () => {
          void updatePrefs({ theme: "light" });
          toast.success(t("palette.toastTheme", { theme: t("theme.light") }));
        },
      },
      {
        id: "pref:theme-dark",
        category: catPref,
        label: `${t("settings.theme.title")}: ${t("theme.dark")}`,
        keywords: "theme dark mode night",
        disabled: theme === "dark",
        onRun: () => {
          void updatePrefs({ theme: "dark" });
          toast.success(t("palette.toastTheme", { theme: t("theme.dark") }));
        },
      },
      {
        id: "pref:lang-vi",
        category: catPref,
        label: `${t("settings.language.title")}: ${t("language.vi")}`,
        keywords: "language vietnamese tieng viet",
        disabled: language === "vi",
        onRun: () => {
          void updatePrefs({ language: "vi" });
          toast.success(t("palette.toastLanguage", { lang: t("language.vi") }));
        },
      },
      {
        id: "pref:lang-en",
        category: catPref,
        label: `${t("settings.language.title")}: ${t("language.en")}`,
        keywords: "language english",
        disabled: language === "en",
        onRun: () => {
          void updatePrefs({ language: "en" });
          toast.success(t("palette.toastLanguage", { lang: t("language.en") }));
        },
      },
    ];

    for (const proj of studioProjects.slice(0, 5)) {
      list.push({
        id: `studio:${proj.id}`,
        category: catRecent,
        label: `Studio: ${proj.title}`,
        keywords: `studio project ${proj.title} ${proj.genre}`,
        onRun: () => {
          navigate("/studio");
          void useStudioStore.getState().selectProject(proj.id);
        },
      });
    }

    for (const proj of editorProjects.slice(0, 5)) {
      list.push({
        id: `editor:${proj.id}`,
        category: catRecent,
        label: `Editor: ${proj.title}`,
        keywords: `editor project video ${proj.title}`,
        onRun: () => {
          navigate("/editor");
          void useEditorStore.getState().openProject(proj.id);
        },
      });
    }

    return list;
  }, [t, navigate, theme, language, updatePrefs, studioProjects, editorProjects]);

  return <CommandPalette open={open} items={items} onClose={() => setOpen(false)} />;
};
