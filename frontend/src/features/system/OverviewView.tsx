import React, { useEffect, useMemo } from "react";
import { useNavigate } from "react-router-dom";
import {
  ArrowRight,
  Clapperboard,
  Film,
  Image as ImageIcon,
  KeyRound,
  Scissors,
  Settings,
  Sliders,
  Sparkles,
  Terminal,
  Volume2,
  Wrench,
  type LucideIcon,
} from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { useT, type MessageKey } from "../../lib/i18n";
import { useAgentStore } from "../agent/useAgentStore";
import { useBinariesStore } from "../binaries/useBinariesStore";
import { useConnectionStore } from "../connection/useConnectionStore";
import { useEditorStore } from "../editor/useEditorStore";
import { useStudioStore } from "../studio/useStudioStore";
import { SystemCard } from "./SystemCard";
import { UpdateCard } from "./UpdateCard";
import { useSystemStore } from "./useSystemStore";

interface ShortcutItem {
  to: string;
  icon: LucideIcon;
  titleKey: MessageKey;
  descKey: MessageKey;
  tone?: "watermark" | "image" | "video" | "tts" | "tools" | "logs" | "settings";
}

interface RecentProjectItem {
  id: string;
  kind: "studio" | "editor";
  title: string;
  meta: string;
  updatedAt: number;
}

const WORKSPACES: readonly ShortcutItem[] = [
  {
    to: "/studio",
    icon: Clapperboard,
    titleKey: "overview.action.studio",
    descKey: "overview.action.studioDesc",
  },
  {
    to: "/editor",
    icon: Scissors,
    titleKey: "overview.action.editor",
    descKey: "overview.action.editorDesc",
  },
];

const QUICK_TOOLS: readonly ShortcutItem[] = [
  {
    to: "/watermark",
    icon: Sparkles,
    titleKey: "overview.action.watermark",
    descKey: "overview.action.watermarkDesc",
    tone: "watermark",
  },
  {
    to: "/image",
    icon: ImageIcon,
    titleKey: "overview.action.image",
    descKey: "overview.action.imageDesc",
    tone: "image",
  },
  {
    to: "/video",
    icon: Film,
    titleKey: "overview.action.video",
    descKey: "overview.action.videoDesc",
    tone: "video",
  },
  {
    to: "/tts",
    icon: Volume2,
    titleKey: "overview.action.tts",
    descKey: "overview.action.ttsDesc",
    tone: "tts",
  },
];

const SYSTEM_SHORTCUTS: readonly ShortcutItem[] = [
  {
    to: "/settings?tab=providers",
    icon: KeyRound,
    titleKey: "overview.action.providers",
    descKey: "overview.action.providersDesc",
    tone: "settings",
  },
  {
    to: "/settings?tab=tools",
    icon: Wrench,
    titleKey: "overview.action.tools",
    descKey: "overview.action.toolsDesc",
    tone: "tools",
  },
  {
    to: "/settings?tab=logs",
    icon: Terminal,
    titleKey: "overview.action.logs",
    descKey: "overview.action.logsDesc",
    tone: "logs",
  },
  {
    to: "/settings?tab=general",
    icon: Settings,
    titleKey: "overview.action.settings",
    descKey: "overview.action.settingsDesc",
    tone: "settings",
  },
];

function parseUpdatedAt(value: unknown): number {
  if (typeof value === "number") return value > 1e12 ? Math.floor(value / 1000) : value;
  if (typeof value === "string") {
    const parsed = Date.parse(value);
    return Number.isNaN(parsed) ? 0 : Math.floor(parsed / 1000);
  }
  return 0;
}

export const OverviewView: React.FC = () => {
  const t = useT();
  const navigate = useNavigate();
  const connected = useConnectionStore((s) => s.status === "connected");
  const build = useSystemStore((s) => s.info?.build);

  const studioProjects = useStudioStore((s) => s.projects);
  const studioJobs = useStudioStore((s) => s.jobs);
  const editorProjects = useEditorStore((s) => s.projects);
  const providers = useAgentStore((s) => s.providers);
  const binaries = useBinariesStore((s) => s.binaries);

  useEffect(() => {
    if (!connected) return;
    if (useStudioStore.getState().projects.length === 0) {
      void useStudioStore.getState().fetchProjects();
    }
    if (useEditorStore.getState().projects.length === 0) {
      void useEditorStore.getState().fetchProjects();
    }
    if (useBinariesStore.getState().binaries.length === 0) {
      void useBinariesStore.getState().fetchBinaries();
    }
  }, [connected]);

  const recentProjects = useMemo<RecentProjectItem[]>(() => {
    const merged: RecentProjectItem[] = [
      ...studioProjects.map((p) => ({
        id: p.id,
        kind: "studio" as const,
        title: p.title,
        meta: `Studio · ${p.aspect_ratio}`,
        updatedAt: parseUpdatedAt(p.updated_at),
      })),
      ...editorProjects.map((p) => ({
        id: p.id,
        kind: "editor" as const,
        title: p.title,
        meta: `Editor · ${p.width}×${p.height} · ${p.fps} FPS`,
        updatedAt: parseUpdatedAt(p.updated_at),
      })),
    ];
    merged.sort((a, b) => b.updatedAt - a.updatedAt);
    return merged.slice(0, 4);
  }, [studioProjects, editorProjects]);

  const activeProvidersCount = providers.filter((p) => p.active).length;
  const activeJobsCount = studioJobs.filter(
    (j) => j.status === "queued" || j.status === "submitted" || j.status === "polling"
  ).length;
  const readyBinaries = binaries.filter((b) => b.status === "available").length;
  const totalBinaries = binaries.length;

  const handleOpenRecent = (item: RecentProjectItem) => {
    if (item.kind === "studio") {
      navigate("/studio");
      void useStudioStore.getState().selectProject(item.id);
    } else {
      navigate("/editor");
      void useEditorStore.getState().openProject(item.id);
    }
  };

  return (
    <div className="dashboard-layout dashboard-layout--centered">
      <header className="workspace-page-header">
        <div className="workspace-page-header__title-group">
          <h1 className="workspace-page-header__title">{t("overview.welcome")}</h1>
        </div>
        {build && (
          <div className="workspace-page-header__meta">
            <Badge>{`v${build.version} · ${build.os}/${build.arch}`}</Badge>
          </div>
        )}
      </header>

      <div className="overview-bento">
        <section className="overview-shortcuts-section" aria-label={t("overview.quickActions")}>
          {recentProjects.length > 0 && (
            <div className="overview-section">
              <div className="overview-section-header">
                <h2 className="overview-section-title">
                  <Clapperboard size={13} />
                  {t("overview.recentSection")}
                </h2>
              </div>
              <div className="overview-recent-grid">
                {recentProjects.map((item) => {
                  const Icon = item.kind === "studio" ? Clapperboard : Scissors;
                  return (
                    <button
                      key={`${item.kind}:${item.id}`}
                      type="button"
                      className="overview-recent-card"
                      onClick={() => handleOpenRecent(item)}
                    >
                      <span
                        className={`dashboard-utility-icon${item.kind === "studio" ? " overview-icon--video" : " overview-icon--tools"}`}
                        aria-hidden="true"
                      >
                        <Icon size={14} />
                      </span>
                      <div className="dashboard-utility-body">
                        <h3 className="dashboard-utility-title truncate">{item.title}</h3>
                        <p className="dashboard-utility-desc">{item.meta}</p>
                      </div>
                      <ArrowRight
                        size={14}
                        className="dashboard-utility-arrow"
                        aria-hidden="true"
                      />
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          <div className="overview-section">
            <div className="overview-section-header">
              <h2 className="overview-section-title">
                <Clapperboard size={13} />
                {t("overview.workspaceSection")}
              </h2>
            </div>
            <div className="dashboard-grid">
              {WORKSPACES.map(({ to, icon: Icon, titleKey, descKey }) => (
                <button
                  key={to}
                  type="button"
                  className="dashboard-action-card"
                  onClick={() => navigate(to)}
                >
                  <div className="dashboard-action-card__main">
                    <span className="dashboard-action-icon" aria-hidden="true">
                      <Icon size={18} />
                    </span>
                    <div className="dashboard-action-body">
                      <h3 className="dashboard-action-title">{t(titleKey)}</h3>
                      <p className="dashboard-action-desc">{t(descKey)}</p>
                    </div>
                  </div>
                  <ArrowRight size={15} className="dashboard-action-arrow" aria-hidden="true" />
                </button>
              ))}
            </div>
          </div>

          <div className="overview-section">
            <div className="overview-section-header">
              <h2 className="overview-section-title">
                <Sparkles size={13} />
                {t("overview.studioSection")}
              </h2>
            </div>
            <div className="dashboard-utilities-grid">
              {QUICK_TOOLS.map(({ to, icon: Icon, titleKey, descKey, tone }) => (
                <button
                  key={to}
                  type="button"
                  className="dashboard-utility-card"
                  onClick={() => navigate(to)}
                >
                  <span
                    className={`dashboard-utility-icon${tone ? ` overview-icon--${tone}` : ""}`}
                    aria-hidden="true"
                  >
                    <Icon size={15} />
                  </span>
                  <div className="dashboard-utility-body">
                    <h3 className="dashboard-utility-title">{t(titleKey)}</h3>
                    <p className="dashboard-utility-desc">{t(descKey)}</p>
                  </div>
                  <ArrowRight size={14} className="dashboard-utility-arrow" aria-hidden="true" />
                </button>
              ))}
            </div>
          </div>

          <div className="overview-section">
            <div className="overview-section-header">
              <h2 className="overview-section-title">
                <Sliders size={13} />
                {t("overview.systemSection")}
              </h2>
            </div>
            <div className="dashboard-utilities-grid">
              {SYSTEM_SHORTCUTS.map(({ to, icon: Icon, titleKey, descKey, tone }) => (
                <button
                  key={to}
                  type="button"
                  className="dashboard-utility-card"
                  onClick={() => navigate(to)}
                >
                  <span
                    className={`dashboard-utility-icon${tone ? ` overview-icon--${tone}` : ""}`}
                    aria-hidden="true"
                  >
                    <Icon size={15} />
                  </span>
                  <div className="dashboard-utility-body">
                    <h3 className="dashboard-utility-title">{t(titleKey)}</h3>
                    <p className="dashboard-utility-desc">{t(descKey)}</p>
                  </div>
                  <ArrowRight size={14} className="dashboard-utility-arrow" aria-hidden="true" />
                </button>
              ))}
            </div>
          </div>
        </section>

        <aside className="overview-side-stack">
          <div className="system-card overview-readiness-card">
            <div className="card-header-row">
              <div className="card-title">
                <Sliders size={15} className="card-title__icon" aria-hidden="true" />
                <h2>{t("overview.readiness.title")}</h2>
              </div>
            </div>
            <div className="overview-readiness-list">
              <button
                type="button"
                className="overview-readiness-row"
                onClick={() => navigate("/settings?tab=providers")}
              >
                <span className="overview-readiness-label">
                  {t("overview.readiness.providers")}
                </span>
                <span
                  className={`overview-readiness-value${activeProvidersCount > 0 ? " is-ok" : " is-warn"}`}
                >
                  {activeProvidersCount > 0
                    ? t("overview.readiness.providersReady", { count: activeProvidersCount })
                    : t("overview.readiness.providersMissing")}
                </span>
              </button>
              <button
                type="button"
                className="overview-readiness-row"
                onClick={() => navigate("/studio")}
              >
                <span className="overview-readiness-label">{t("overview.readiness.queue")}</span>
                <span
                  className={`overview-readiness-value${activeJobsCount > 0 ? " is-accent" : ""}`}
                >
                  {activeJobsCount > 0
                    ? t("overview.readiness.queueActive", { count: activeJobsCount })
                    : t("overview.readiness.queueIdle")}
                </span>
              </button>
              <button
                type="button"
                className="overview-readiness-row"
                onClick={() => navigate("/settings?tab=tools")}
              >
                <span className="overview-readiness-label">{t("overview.readiness.binaries")}</span>
                <span
                  className={`overview-readiness-value${totalBinaries > 0 && readyBinaries === totalBinaries ? " is-ok" : totalBinaries > 0 ? " is-warn" : ""}`}
                >
                  {totalBinaries > 0
                    ? t("overview.readiness.binariesReady", {
                        ready: readyBinaries,
                        total: totalBinaries,
                      })
                    : t("overview.readiness.binariesMissing")}
                </span>
              </button>
            </div>
          </div>

          <SystemCard />
          <UpdateCard />
        </aside>
      </div>
    </div>
  );
};

export default OverviewView;
