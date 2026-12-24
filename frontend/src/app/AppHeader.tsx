import React from "react";
import { NavLink } from "react-router-dom";
import { Bot, FolderArchive, Search, Settings } from "lucide-react";
import { useAgentDrawerStore } from "../features/agent/useAgentDrawerStore";
import { useAgentStore } from "../features/agent/useAgentStore";
import { useMediaLibraryStore } from "../features/media/useMediaLibraryStore";
import { Button } from "../components/ui/Button";
import { StatusIndicator } from "../features/connection/StatusIndicator";
import { useSystemStore } from "../features/system/useSystemStore";
import { useT } from "../lib/i18n";
import { navRoutes, settingsRoute } from "./navigation";
import { useCommandPaletteStore } from "./useCommandPaletteStore";

export const AppHeader: React.FC = () => {
  const t = useT();
  const build = useSystemStore((s) => s.info?.build);
  const agentOpen = useAgentDrawerStore((s) => s.panelOpen);
  const toggleAgentPanel = useAgentDrawerStore((s) => s.togglePanel);
  const agentOnline = useAgentStore((s) => s.providers.some((p) => p.active));
  const mediaOpen = useMediaLibraryStore((s) => s.drawerOpen);
  const toggleMediaDrawer = useMediaLibraryStore((s) => s.toggleDrawer);
  const openPalette = useCommandPaletteStore((s) => s.setOpen);

  return (
    <header className="app-header">
      <div className="app-header-inner">
        <div className="header-left">
          <span className="logo">{build?.product_name ?? document.title}</span>
          <nav className="header-nav" aria-label={t("header.nav.ariaLabel")}>
            {navRoutes.map(({ path, label, icon: Icon, group }, idx) => {
              const prevGroup = idx > 0 ? navRoutes[idx - 1].group : group;
              const showDivider = prevGroup !== group;
              return (
                <React.Fragment key={path}>
                  {showDivider && <span className="header-nav-divider" aria-hidden="true" />}
                  <NavLink
                    to={path}
                    end
                    title={t(label)}
                    aria-label={t(label)}
                    className={({ isActive }) => `header-nav-link${isActive ? " is-active" : ""}`}
                  >
                    <Icon size={15} className="header-nav-link__icon" />
                    <span className="header-nav-link__label">{t(label)}</span>
                  </NavLink>
                </React.Fragment>
              );
            })}
          </nav>
        </div>
        <div className="header-right">
          <button
            type="button"
            className="header-cmdk-btn"
            onClick={() => openPalette(true)}
            title={t("palette.triggerTitle")}
            aria-label={t("palette.triggerTitle")}
          >
            <Search size={13} aria-hidden="true" />
            <span className="header-cmdk-btn__label">{t("palette.triggerLabel")}</span>
            <kbd className="header-cmdk-btn__kbd">Ctrl K</kbd>
          </button>
          <StatusIndicator />
          <Button
            variant={mediaOpen ? "soft" : "ghost"}
            size="sm"
            iconOnly
            onClick={toggleMediaDrawer}
            title={t("media.library.title")}
            aria-label={t("media.library.title")}
            aria-expanded={mediaOpen}
          >
            <FolderArchive size={15} />
          </Button>
          <Button
            variant={agentOpen ? "soft" : "ghost"}
            size="sm"
            iconOnly
            className="agent-bot-btn"
            onClick={toggleAgentPanel}
            title={t(agentOpen ? "header.closeAgent" : "header.openAgent")}
            aria-label={t(agentOpen ? "header.closeAgent" : "header.openAgent")}
            aria-expanded={agentOpen}
          >
            <Bot size={15} />
            {agentOnline && <span className="agent-bot-btn__dot" aria-hidden="true" />}
          </Button>
          <NavLink
            to={settingsRoute.path}
            className={({ isActive }) =>
              `ds-button ds-button--sm ds-button--icon ${isActive ? "ds-button--soft" : "ds-button--ghost"}`
            }
            title={t(settingsRoute.label)}
            aria-label={t(settingsRoute.label)}
          >
            <Settings size={15} />
          </NavLink>
        </div>
      </div>
    </header>
  );
};
