import React, { useMemo, useState } from "react";
import {
  ArrowRight,
  Clapperboard,
  FolderKanban,
  Palette,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { ErrorText } from "../../components/ui/ErrorText";
import { LoadingSkeleton } from "../../components/ui/LoadingSkeleton";
import type { StudioProject } from "../../contracts/generated";
import { isMessageKey, useT } from "../../lib/i18n";
import { findStylePresetByPrompt } from "./studioStyles";
import { useStudioStore } from "./useStudioStore";

function formatProjectDate(ts: number): string {
  if (!ts) return "";
  try {
    return new Date(ts * 1000).toLocaleDateString();
  } catch {
    return "";
  }
}

export const ProjectsLobby: React.FC<{
  onCreateProject: (presetAspectRatio?: string) => void;
  onRequestDeleteProject: (project: StudioProject) => void;
}> = ({ onCreateProject, onRequestDeleteProject }) => {
  const t = useT();
  const projects = useStudioStore((s) => s.projects);
  const loadingProjects = useStudioStore((s) => s.loadingProjects);
  const error = useStudioStore((s) => s.error);
  const clearError = useStudioStore((s) => s.clearError);
  const fetchProjects = useStudioStore((s) => s.fetchProjects);
  const selectProject = useStudioStore((s) => s.selectProject);

  const [query, setQuery] = useState("");
  const [brokenThumbs, setBrokenThumbs] = useState<Record<string, boolean>>({});

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter((p) => {
      const hay = `${p.title} ${p.style_prompt} ${p.genre} ${p.aspect_ratio}`.toLowerCase();
      return hay.includes(q);
    });
  }, [projects, query]);

  return (
    <div className="studio-lobby">
      <div className="studio-lobby-inner">
        <header className="studio-lobby-header">
          <div className="studio-lobby-header__title">
            <div className="studio-lobby-icon">
              <Clapperboard size={20} />
            </div>
            <div>
              <h1 className="studio-lobby-heading">{t("studio.lobby.title")}</h1>
            </div>
          </div>

          <div className="studio-lobby-toolbar">
            {projects.length > 0 && (
              <div className="studio-lobby-searchwrap">
                <Search size={14} className="studio-lobby-searchicon" />
                <input
                  type="search"
                  className="input-control studio-lobby-searchinput"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={t("studio.lobby.searchPlaceholder")}
                  aria-label={t("studio.lobby.searchPlaceholder")}
                />
              </div>
            )}
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void fetchProjects()}
              disabled={loadingProjects}
            >
              <RefreshCw size={14} className={loadingProjects ? "animate-spin" : ""} />
              {t("studio.common.refresh")}
            </Button>
            <Button variant="primary" size="sm" onClick={() => onCreateProject()}>
              <Plus size={14} />
              {t("studio.sidebar.newProject")}
            </Button>
          </div>
        </header>

        <ErrorText error={error} onDismiss={clearError} />

        <div className="studio-lobby-body">
          {loadingProjects && projects.length === 0 ? (
            <LoadingSkeleton variant="grid" />
          ) : projects.length === 0 ? (
            <div className="studio-empty-state">
              <Clapperboard size={36} />
              <h2>{t("studio.empty.title")}</h2>
              <p>{t("studio.empty.desc")}</p>
              <Button variant="primary" onClick={() => onCreateProject()}>
                <Plus size={15} />
                {t("studio.sidebar.newProject")}
              </Button>
              <div className="lobby-quickstart-row">
                <span className="lobby-quickstart-label">{t("lobby.quickStart")}:</span>
                <Button variant="secondary" size="xs" onClick={() => onCreateProject("9:16")}>
                  {t("lobby.preset.shortTitle")}
                </Button>
                <Button variant="secondary" size="xs" onClick={() => onCreateProject("16:9")}>
                  {t("lobby.preset.youtubeTitle")}
                </Button>
                <Button variant="secondary" size="xs" onClick={() => onCreateProject("1:1")}>
                  {t("lobby.preset.squareTitle")}
                </Button>
              </div>
            </div>
          ) : filtered.length === 0 ? (
            <div className="studio-empty-state">
              <FolderKanban size={28} />
              <p>{t("studio.lobby.emptySearch")}</p>
              <Button variant="secondary" size="sm" onClick={() => setQuery("")}>
                {t("studio.lobby.clearSearch")}
              </Button>
            </div>
          ) : (
            <div className="studio-lobby-grid">
              {filtered.map((proj) => {
                const preset = findStylePresetByPrompt(proj.style_prompt);
                const presetKey = preset ? `studio.styles.name.${preset.id}` : "";
                const presetName =
                  preset && isMessageKey(presetKey)
                    ? t(presetKey)
                    : proj.style_prompt.trim() || t("studio.lobby.noStyle");
                const genreKey = `studio.modal.genre.${proj.genre}`;
                const modeKey = `studio.modal.mode.${proj.production_mode}`;
                const thumbBroken = Boolean(brokenThumbs[proj.id]);

                return (
                  <article key={proj.id} className="studio-lobby-card">
                    <button
                      type="button"
                      className="studio-lobby-card__trigger"
                      onClick={() => void selectProject(proj.id)}
                    >
                      <div className="studio-lobby-card__poster">
                        {preset && !thumbBroken ? (
                          <img
                            src={preset.thumbnail}
                            alt=""
                            loading="lazy"
                            decoding="async"
                            className="studio-lobby-card__img"
                            onError={() =>
                              setBrokenThumbs((prev) => ({ ...prev, [proj.id]: true }))
                            }
                          />
                        ) : (
                          <div className="studio-lobby-card__poster-fallback" aria-hidden="true">
                            <Clapperboard size={26} />
                          </div>
                        )}
                        <span className="studio-lobby-card__ratio">{proj.aspect_ratio}</span>
                      </div>

                      <div className="studio-lobby-card__content">
                        <h2 className="studio-lobby-card__title">{proj.title}</h2>
                        <div className="studio-lobby-card__badges">
                          <Badge>{isMessageKey(genreKey) ? t(genreKey) : proj.genre}</Badge>
                          <Badge>{isMessageKey(modeKey) ? t(modeKey) : proj.production_mode}</Badge>
                        </div>
                        <p className="studio-lobby-card__style">
                          <Palette size={12} />
                          <span>{presetName}</span>
                        </p>
                      </div>
                    </button>

                    <div className="studio-lobby-card__footer">
                      <span className="studio-lobby-card__date">
                        {formatProjectDate(proj.updated_at)}
                      </span>
                      <div className="studio-toolbar">
                        <Button
                          variant="ghost"
                          size="sm"
                          iconOnly
                          className="text-danger"
                          onClick={() => onRequestDeleteProject(proj)}
                          title={t("studio.sidebar.deleteProject")}
                          aria-label={`${t("studio.sidebar.deleteProject")}: ${proj.title}`}
                        >
                          <Trash2 size={13} />
                        </Button>
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() => void selectProject(proj.id)}
                        >
                          {t("studio.lobby.openProject")}
                          <ArrowRight size={13} />
                        </Button>
                      </div>
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
