import { batchChatEvents } from "../features/agent/batchChatEvents";
import { setRenderPressure } from "../features/editor/engine/previewQuality";
import { Events, NativeEvents } from "../contracts/generated";
import { useAgentCustomizationsStore } from "../features/agent/useAgentCustomizationsStore";
import { handleAgentUICommand } from "../features/agent/uiController";
import { useAgentStore } from "../features/agent/useAgentStore";
import { useBinariesStore } from "../features/binaries/useBinariesStore";
import { useProvidersStore } from "../features/providers/useProvidersStore";
import { useConnectionStore } from "../features/connection/useConnectionStore";
import { uiLog } from "../features/logs/useLogStore";
import { useMediaLibraryStore } from "../features/media/useMediaLibraryStore";
import { usePreferencesStore } from "../features/preferences/usePreferencesStore";
import { useSystemStore } from "../features/system/useSystemStore";
import { projectStores } from "./projectStores";

import { useNodeSpecsStore } from "../features/workflow/useNodeSpecs";
import { onNativeEvent } from "../lib/bridge";
import { ActionError, rtClient } from "../lib/rtClient";

let started = false;

/**
 * Wires app-wide subscriptions exactly once (safe under React StrictMode) and
 * starts the connection. Feature data is (re)loaded on every successful connect.
 */
export function bootstrap(): void {
  if (started) return;
  started = true;

  onNativeEvent(NativeEvents.APP_FATAL, (body) => {
    useConnectionStore.getState().setFatal(ActionError.fromBody(body));
  });

  rtClient.on(Events.PREFERENCES_UPDATED, (p) => usePreferencesStore.getState().receive(p));
  rtClient.on(Events.PROVIDERS_CHANGED, (p) => {
    useProvidersStore.getState().receive(p);
    void useAgentStore.getState().fetchProviderLinks();
  });
  rtClient.on(Events.AGENT_STATUS_CHANGED, (p) => useAgentStore.getState().receiveStatus(p));
  rtClient.on(Events.AGENT_LOGIN_PROMPT, (p) => useAgentStore.getState().receiveLoginPrompt(p));
  const chat = batchChatEvents((p) => useAgentStore.getState().receiveChatEvent(p));
  rtClient.on(Events.AGENT_CHAT_EVENT, chat.receive);
  rtClient.on(Events.AGENT_APPROVALS, (p) =>
    useAgentStore.getState().receiveApprovals(p.approvals)
  );
  rtClient.on(Events.AGENT_CUSTOMIZATIONS_CHANGED, (p) =>
    useAgentCustomizationsStore.getState().receiveCustomizations(p)
  );
  rtClient.on(Events.AGENT_UI_COMMAND, (cmd) => {
    void handleAgentUICommand(cmd);
  });
  rtClient.on(Events.STUDIO_PROJECT_CHANGED, (p) =>
    projectStores.studio?.getState().receiveProjectChanged(p)
  );
  rtClient.on(Events.STUDIO_EPISODE_UPDATED, (p) =>
    projectStores.studio?.getState().receiveEpisodeUpdated(p)
  );
  rtClient.on(Events.STUDIO_BATCH_PROGRESS, (p) =>
    projectStores.studio?.getState().receiveBatchProgress(p)
  );
  rtClient.on(Events.STUDIO_QUEUE_UPDATED, (p) =>
    projectStores.studio?.getState().receiveQueueUpdated(p)
  );
  rtClient.on(Events.STUDIO_COST_UPDATED, (p) =>
    projectStores.studio?.getState().receiveCostUpdated(p)
  );
  rtClient.on(Events.SYSTEM_RENDER_PRESSURE, setRenderPressure);
  rtClient.on(Events.EDITOR_DELTA, (p) => projectStores.editor?.getState().receiveDelta(p));
  rtClient.on(Events.EDITOR_PROJECT_UPDATED, (p) =>
    projectStores.editor?.getState().receiveProjectUpdated(p)
  );
  rtClient.on(Events.EDITOR_MEDIA_CACHE_READY, (p) =>
    projectStores.editor?.getState().receiveMediaCacheReady(p)
  );
  rtClient.on(Events.MEDIA_ASSETS_CHANGED, () =>
    useMediaLibraryStore.getState().receiveAssetsChanged()
  );
  rtClient.on(Events.BINARIES_PROGRESS, (bp) =>
    useBinariesStore.getState().receiveBinaryProgress(bp)
  );
  let lastProgressLine = "";
  let progressFlushTimer: ReturnType<typeof setTimeout> | null = null;
  rtClient.on(Events.ACTION_PROGRESS, (p) => {
    // Heartbeats only keep a request alive; coalesce non-heartbeat updates to avoid spamming uiLog.
    if (p.heartbeat) return;
    lastProgressLine = `progress ${Math.round(p.percent)}% ${p.message}`;
    if (progressFlushTimer !== null) return;
    progressFlushTimer = setTimeout(() => {
      progressFlushTimer = null;
      if (lastProgressLine) {
        uiLog.info(lastProgressLine);
        lastProgressLine = "";
      }
    }, 150);
  });

  let firstConnect = true;
  rtClient.onStatus((status) => {
    useConnectionStore.setState(status === "connected" ? { status } : { status, latencyMs: null });
    uiLog.info(`connection: ${status}`);
    if (status !== "connected") {
      chat.flush();
      setRenderPressure(false);
      projectStores.studio?.getState().clearTransientState();
      projectStores.editor?.getState().clearTransientState();
      return;
    }
    void usePreferencesStore.getState().load();
    void useSystemStore.getState().loadInfo();
    // A screen opened before the socket was up (or on a different server) gets fresh node specs.
    void useNodeSpecsStore.getState().load(true);
    void useBinariesStore.getState().fetchBinaries();
    void useProvidersStore.getState().list();
    void useProvidersStore.getState().fetchDefaults();
    void useAgentStore.getState().fetchProviders();
    void useAgentStore.getState().fetchProviderLinks();
    void useAgentStore.getState().fetchHistory();
    void useAgentStore.getState().fetchApprovals();

    void useAgentCustomizationsStore.getState().fetchCustomizations();
    if (!firstConnect) {
      void projectStores.studio?.getState().resyncAfterReconnect();
      void projectStores.editor?.getState().resyncAfterReconnect();
    } else if (projectStores.studio?.getState().needsInitialConnectSync) {
      void projectStores.studio?.getState().fetchProjects();
    }
    if (firstConnect && useConnectionStore.getState().endpoint?.checkUpdatesOnStartup) {
      void useSystemStore.getState().checkUpdate();
    }
    firstConnect = false;
  });

  void useConnectionStore.getState().connect();
}
