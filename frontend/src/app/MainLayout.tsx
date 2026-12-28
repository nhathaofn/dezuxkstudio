import React, { Suspense, useEffect, useRef } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { RouterNavigateBridge } from "../components/RouterNavigateBridge";
import { LoadingSkeleton } from "../components/ui/LoadingSkeleton";
import { useAgentDrawerStore } from "../features/agent/useAgentDrawerStore";
import { setAgentUINavigator } from "../features/agent/uiController";
import { useMediaLibraryStore } from "../features/media/useMediaLibraryStore";
import { useScreenContextStore } from "../features/agent/screenContext";
import { useT } from "../lib/i18n";
import { navRoutes, settingsRoute } from "./navigation";
import { useConnectionStore } from "../features/connection/useConnectionStore";
import { usePreferencesStore } from "../features/preferences/usePreferencesStore";
import { WorkspaceOnboardingDialog } from "../features/preferences/WorkspaceOnboardingDialog";
import { useSystemStore } from "../features/system/useSystemStore";
import { AppHeader } from "./AppHeader";
import { GlobalCommandPalette } from "./GlobalCommandPalette";
import { StatusBanner } from "./StatusBanner";
import { ToastHost } from "../components/ui/ToastHost";
import { appConfig } from "../config/appConfig";

const AgentDrawer = React.lazy(async () => ({
  default: (await import("../features/agent/AgentDrawer")).AgentDrawer,
}));

const MediaLibraryDrawer = React.lazy(async () => ({
  default: (await import("../features/media/MediaLibraryDrawer")).MediaLibraryDrawer,
}));

export const MainLayout: React.FC = () => {
  const showAgentDrawer = useAgentDrawerStore((s) => s.panelOpen);
  const showMediaLibraryDrawer = useMediaLibraryStore((s) => s.drawerOpen);
  const { pathname } = useLocation();
  const connected = useConnectionStore((s) => s.status === "connected");
  const sysMode = useSystemStore((s) => s.info?.mode);
  const prefsLoaded = usePreferencesStore((s) => s.loaded);
  const onboardingCompleted = usePreferencesStore((s) => s.prefs.onboarding_completed);
  const showOnboarding = connected && sysMode === "desktop" && prefsLoaded && !onboardingCompleted;
  const screenContext = useScreenContextStore((s) => s.context);
  const t = useT();
  const navRef = useRef<((path: string, opts?: { state?: unknown }) => void) | null>(null);

  useEffect(() => {
    setAgentUINavigator((path, opts) => navRef.current?.(path, opts));
    return () => setAgentUINavigator(null);
  }, []);

  // Keep the right-hand drawers mutually exclusive so workspace content keeps breathing room.
  useEffect(() => {
    const unsubAgent = useAgentDrawerStore.subscribe((state, prev) => {
      if (state.panelOpen && !prev.panelOpen) {
        useMediaLibraryStore.getState().closeDrawer();
      }
    });
    const unsubMedia = useMediaLibraryStore.subscribe((state, prev) => {
      if (state.drawerOpen && !prev.drawerOpen) {
        useAgentDrawerStore.getState().closePanel();
      }
    });
    return () => {
      unsubAgent();
      unsubMedia();
    };
  }, []);

  // Tell the agent what the user is looking at: route, screen name, and whatever the screen published
  // (loaded files, current settings, last result). Debounced so typing in a field does not spam the backend.
  useEffect(() => {
    if (!connected) return;
    const route = [...navRoutes, settingsRoute].find((r) => r.path === pathname);
    const handle = window.setTimeout(() => {
      void useAgentDrawerStore.getState().setUIContext({
        route: pathname,
        note: "",
        screen: route ? t(route.label) : undefined,
        ...(screenContext ?? {}),
      });
    }, appConfig.ui.screenContextDebounceMs);
    return () => window.clearTimeout(handle);
  }, [pathname, connected, screenContext, t]);

  return (
    <div className="app-layout">
      <RouterNavigateBridge navRef={navRef} />
      <AppHeader />
      <div className="app-workspace">
        <main
          className={pathname === "/editor" ? "app-content app-content--full-bleed" : "app-content"}
        >
          <StatusBanner />
          <Suspense fallback={<LoadingSkeleton />}>
            <Outlet />
          </Suspense>
        </main>
        {showAgentDrawer && (
          <Suspense fallback={null}>
            <AgentDrawer />
          </Suspense>
        )}
        {showMediaLibraryDrawer && (
          <Suspense fallback={null}>
            <MediaLibraryDrawer />
          </Suspense>
        )}
        {showOnboarding && <WorkspaceOnboardingDialog />}
      </div>
      <GlobalCommandPalette />
      <ToastHost />
    </div>
  );
};
