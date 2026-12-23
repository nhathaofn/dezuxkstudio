import React from "react";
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
import { SystemCard } from "./SystemCard";
import { UpdateCard } from "./UpdateCard";
import { useSystemStore } from "./useSystemStore";

interface ShortcutItem {
  to: string;
  icon: LucideIcon;
  titleKey: MessageKey;
  descKey: MessageKey;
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
  },
  {
    to: "/image",
    icon: ImageIcon,
    titleKey: "overview.action.image",
    descKey: "overview.action.imageDesc",
  },
  {
    to: "/video",
    icon: Film,
    titleKey: "overview.action.video",
    descKey: "overview.action.videoDesc",
  },
  {
    to: "/tts",
    icon: Volume2,
    titleKey: "overview.action.tts",
    descKey: "overview.action.ttsDesc",
  },
];

const SYSTEM_SHORTCUTS: readonly ShortcutItem[] = [
  {
    to: "/settings?tab=providers",
    icon: KeyRound,
    titleKey: "overview.action.providers",
    descKey: "overview.action.providersDesc",
  },
  {
    to: "/settings?tab=tools",
    icon: Wrench,
    titleKey: "overview.action.tools",
    descKey: "overview.action.toolsDesc",
  },
  {
    to: "/settings?tab=logs",
    icon: Terminal,
    titleKey: "overview.action.logs",
    descKey: "overview.action.logsDesc",
  },
  {
    to: "/settings?tab=general",
    icon: Settings,
    titleKey: "overview.action.settings",
    descKey: "overview.action.settingsDesc",
  },
];

export const OverviewView: React.FC = () => {
  const t = useT();
  const navigate = useNavigate();
  const build = useSystemStore((s) => s.info?.build);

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
              {QUICK_TOOLS.map(({ to, icon: Icon, titleKey, descKey }) => (
                <button
                  key={to}
                  type="button"
                  className="dashboard-utility-card"
                  onClick={() => navigate(to)}
                >
                  <span className="dashboard-utility-icon" aria-hidden="true">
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
              {SYSTEM_SHORTCUTS.map(({ to, icon: Icon, titleKey, descKey }) => (
                <button
                  key={to}
                  type="button"
                  className="dashboard-utility-card"
                  onClick={() => navigate(to)}
                >
                  <span className="dashboard-utility-icon" aria-hidden="true">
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
          <SystemCard />
          <UpdateCard />
        </aside>
      </div>
    </div>
  );
};

export default OverviewView;
