import { useActionFeedback } from "../../components/ui/useActionFeedback";
import React, { useState } from "react";
import { useSearchParams } from "react-router-dom";
import {
  Folder,
  FolderOpen,
  Globe,
  KeyRound,
  Monitor,
  Moon,
  RotateCcw,
  Sliders,
  Sun,
  Terminal,
  Wrench,
} from "lucide-react";
import { ThemeValues, LanguageValues, type Language, type Theme } from "../../contracts/generated";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { ErrorText } from "../../components/ui/ErrorText";
import { SegmentedControl } from "../../components/ui/SegmentedControl";
import { getBridge, isDesktop } from "../../lib/bridge";
import { toActionError, type ActionError } from "../../lib/rtClient";
import { BinariesView } from "../binaries/BinariesView";
import { ProvidersView } from "../providers/ProvidersView";
import { ConnectionCard } from "../connection/ConnectionCard";
import { DiagnosticsCard } from "../diagnostics/DiagnosticsCard";
import { LiveLogView } from "../logs/LiveLogView";
import { SystemCard } from "../system/SystemCard";
import { useSystemStore } from "../system/useSystemStore";
import { useT } from "../../lib/i18n";
import { usePreferencesStore } from "./usePreferencesStore";

const TABS = ["general", "providers", "tools", "logs"] as const;
type TabKey = (typeof TABS)[number];

export const SettingsView: React.FC = () => {
  const t = useT();
  const [searchParams, setSearchParams] = useSearchParams();

  const theme = usePreferencesStore((s) => s.prefs.theme);
  const language = usePreferencesStore((s) => s.prefs.language);
  const workspaceRootPref = usePreferencesStore((s) => s.prefs.workspace_root);
  const update = usePreferencesStore((s) => s.update);
  const { run: runAction, feedback } = useActionFeedback();
  const prefError = usePreferencesStore((s) => s.error);
  const sysMode = useSystemStore((s) => s.info?.mode);
  const activeWorkspaceRoot = useSystemStore((s) => s.info?.paths?.workspace_root ?? "");
  const openFolder = useSystemStore((s) => s.openFolder);

  const [workspaceError, setWorkspaceError] = useState<ActionError | null>(null);
  const activeWorkspaceError = workspaceError ?? prefError;

  const isDesktopApp = isDesktop() && sysMode === "desktop";
  const isCustomRoot = Boolean(workspaceRootPref && workspaceRootPref.trim() !== "");

  const handleChangeWorkspaceRoot = async () => {
    const bridge = getBridge();
    if (!bridge?.BrowseDirectory) return;
    setWorkspaceError(null);
    try {
      const chosen = await bridge.BrowseDirectory(t("settings.workspaceRoot.browseTitle"));
      if (chosen) {
        await update({ workspace_root: chosen });
      }
    } catch (err) {
      const actionErr = toActionError(err);
      setWorkspaceError(actionErr);
      console.error("Browse workspace root failed:", err);
    }
  };

  const handleResetDefaultWorkspaceRoot = async () => {
    setWorkspaceError(null);
    try {
      await update({ workspace_root: "" });
    } catch (err) {
      const actionErr = toActionError(err);
      setWorkspaceError(actionErr);
      console.error("Reset workspace root failed:", err);
    }
  };

  const handleOpenWorkspaceRoot = async () => {
    setWorkspaceError(null);
    const err = await openFolder("workspace_root");
    if (err) {
      setWorkspaceError(err);
    }
  };

  const rawTab = searchParams.get("tab");
  const effectiveTab: TabKey =
    rawTab && TABS.includes(rawTab as TabKey) ? (rawTab as TabKey) : "general";

  const setTab = (tab: TabKey) => {
    setSearchParams((previous) => {
      const next = new URLSearchParams(previous);
      next.set("tab", tab);
      return next;
    });
  };

  return (
    <div
      className={`settings-layout${effectiveTab === "providers" ? " settings-layout--wide" : ""}`}
    >
      {/* Header & Internal Navigation Tabs */}
      <div className="settings-header-row">
        <h1 className="settings-title">{t("settings.title")}</h1>

        <SegmentedControl
          size="sm"
          role="tablist"
          ariaLabel={t("settings.nav.ariaLabel")}
          value={effectiveTab}
          onChange={setTab}
          options={[
            {
              value: "general" as const,
              icon: <Sliders size={14} />,
              label: t("settings.tabs.general"),
            },
            {
              value: "providers" as const,
              icon: <KeyRound size={14} />,
              label: t("settings.tabs.providers"),
            },
            {
              value: "tools" as const,
              icon: <Wrench size={14} />,
              label: t("settings.tabs.tools"),
            },
            {
              value: "logs" as const,
              icon: <Terminal size={14} />,
              label: t("settings.tabs.logs"),
            },
          ]}
        />
      </div>

      {/* Tab Content */}
      <div className="settings-content">
        {feedback}
        {effectiveTab === "general" && (
          <div className="scrollable-pane">
            <div className="settings-general-grid">
              {/* Left column: Preferences + Core Connection */}
              <div className="settings-general-col">
                <Card icon={Sliders} title={t("settings.tabs.general")}>
                  <div className="settings-rows-list">
                    {/* Theme row */}
                    <div className="settings-row">
                      <div className="settings-row-info">
                        <span className="settings-row-title">{t("settings.theme.title")}</span>
                      </div>
                      <SegmentedControl
                        size="sm"
                        ariaLabel={t("settings.theme.title")}
                        value={theme}
                        onChange={(nextTheme) =>
                          void runAction(() => update({ theme: nextTheme as Theme }), {
                            successMessage: t("palette.toastTheme", {
                              theme: t(`theme.${nextTheme}`),
                            }),
                          })
                        }
                        options={ThemeValues.map((themeOption) => {
                          const Icon =
                            themeOption === "light" ? Sun : themeOption === "dark" ? Moon : Monitor;
                          return {
                            value: themeOption as Theme,
                            icon: <Icon size={13} />,
                            label: t(`theme.${themeOption}`),
                          };
                        })}
                      />
                    </div>

                    {/* Language row */}
                    <div className="settings-row">
                      <div className="settings-row-info">
                        <span className="settings-row-title">{t("settings.language.title")}</span>
                      </div>
                      <SegmentedControl
                        size="sm"
                        ariaLabel={t("settings.language.title")}
                        value={language}
                        onChange={(nextLang) =>
                          void runAction(() => update({ language: nextLang as Language }), {
                            successMessage: t("palette.toastLanguage", {
                              lang: t(`language.${nextLang}`),
                            }),
                          })
                        }
                        options={LanguageValues.map((langOption) => ({
                          value: langOption as Language,
                          icon: <Globe size={13} />,
                          label: t(`language.${langOption}`),
                        }))}
                      />
                    </div>

                    {/* Workspace Root row */}
                    <div className="settings-row settings-row--workspace">
                      <div className="settings-row-info settings-row-info--workspace">
                        <span className="settings-row-title">
                          {t("settings.workspaceRoot.title")}
                        </span>
                      </div>
                      <div className="settings-workspace-controls">
                        <div className="settings-workspace-path-row">
                          <span
                            className="truncate settings-workspace-path"
                            title={activeWorkspaceRoot}
                          >
                            {activeWorkspaceRoot || t("settings.workspaceRoot.notSet")}
                          </span>
                          <Badge className={isCustomRoot ? "agent-badge-online" : ""}>
                            {isCustomRoot
                              ? t("settings.workspaceRoot.custom")
                              : t("settings.workspaceRoot.default")}
                          </Badge>
                        </div>
                        <div
                          className="row row--wrap"
                          title={!isDesktopApp ? t("system.desktopOnly") : undefined}
                        >
                          <Button
                            size="sm"
                            variant="secondary"
                            onClick={() => void handleOpenWorkspaceRoot()}
                            disabled={!isDesktopApp}
                          >
                            <Folder size={13} />
                            {t("settings.workspaceRoot.open")}
                          </Button>
                          <Button
                            size="sm"
                            variant="secondary"
                            onClick={() => void handleChangeWorkspaceRoot()}
                            disabled={!isDesktopApp}
                          >
                            <FolderOpen size={13} />
                            {t("settings.workspaceRoot.change")}
                          </Button>
                          {isCustomRoot && (
                            <Button
                              size="sm"
                              variant="secondary"
                              onClick={() => void handleResetDefaultWorkspaceRoot()}
                              disabled={!isDesktopApp}
                            >
                              <RotateCcw size={13} />
                              {t("settings.workspaceRoot.useDefault")}
                            </Button>
                          )}
                        </div>
                        {activeWorkspaceError && (
                          <div className="settings-workspace-error">
                            <ErrorText error={activeWorkspaceError} />
                          </div>
                        )}
                      </div>
                    </div>
                  </div>
                </Card>

                <ConnectionCard />
              </div>

              {/* Right column: System Runtime + Diagnostics */}
              <div className="settings-general-col">
                <SystemCard />
                <DiagnosticsCard />
              </div>
            </div>
          </div>
        )}

        {effectiveTab === "tools" && <BinariesView />}
        {effectiveTab === "providers" && <ProvidersView />}

        {effectiveTab === "logs" && <LiveLogView />}
      </div>
    </div>
  );
};

export default SettingsView;
