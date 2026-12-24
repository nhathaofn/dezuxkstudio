import React, { useMemo, useState } from "react";
import {
  Clapperboard,
  Film,
  FolderOpen,
  Pencil,
  Plus,
  Scissors,
  Search,
  Trash2,
} from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { ErrorText } from "../../../components/ui/ErrorText";
import { LoadingSkeleton } from "../../../components/ui/LoadingSkeleton";
import { useT } from "../../../lib/i18n";
import { formatTimecode } from "../core/timelineMath";
import { FPS_PRESETS, SEQUENCE_PRESETS } from "../core/types";
import { useEditorStore } from "../useEditorStore";

export const EditorLobby: React.FC = () => {
  const t = useT();
  const projects = useEditorStore((s) => s.projects);
  const loadingProjects = useEditorStore((s) => s.loadingProjects);
  const saving = useEditorStore((s) => s.saving);
  const error = useEditorStore((s) => s.error);
  const clearError = useEditorStore((s) => s.clearError);
  const createProject = useEditorStore((s) => s.createProject);
  const openProject = useEditorStore((s) => s.openProject);
  const renameProject = useEditorStore((s) => s.renameProject);
  const deleteProject = useEditorStore((s) => s.deleteProject);

  const [query, setQuery] = useState("");
  const [showCreate, setShowCreate] = useState(false);
  const [newTitle, setNewTitle] = useState("");
  const [presetId, setPresetId] = useState("16:9");
  const [newFps, setNewFps] = useState<number>(30);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter(
      (p) => p.title.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)
    );
  }, [projects, query]);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    const title = newTitle.trim();
    if (!title) return;
    const preset = SEQUENCE_PRESETS.find((p) => p.id === presetId) ?? SEQUENCE_PRESETS[0];
    const snap = await createProject({
      title,
      width: preset.width,
      height: preset.height,
      fps: newFps,
    });
    if (snap) {
      setShowCreate(false);
      setNewTitle("");
    }
  };

  const handleConfirmRename = async (id: string) => {
    const title = renameText.trim();
    if (!title) {
      setRenamingId(null);
      return;
    }
    if (await renameProject(id, title)) {
      setRenamingId(null);
    }
  };

  return (
    <div className="editor-lobby">
      <div className="editor-lobby__header">
        <h1 className="editor-lobby__title">
          <Scissors size={20} />
          <span>{t("editor.lobby.title")}</span>
        </h1>
        <div className="editor-lobby__actions">
          <div className="editor-search-box">
            <Search size={14} />
            <input
              type="text"
              className="editor-input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("editor.lobby.searchPlaceholder")}
              aria-label={t("editor.lobby.searchPlaceholder")}
            />
          </div>
          <Button variant="primary" size="sm" onClick={() => setShowCreate((v) => !v)}>
            <Plus size={14} />
            <span>{t("editor.lobby.newProject")}</span>
          </Button>
        </div>
      </div>

      <ErrorText error={error} onDismiss={clearError} />

      {showCreate && (
        <form className="editor-create-card" onSubmit={(e) => void handleCreate(e)}>
          <div className="editor-create-card__row">
            <label className="editor-field">
              <span>{t("editor.lobby.projectTitle")}</span>
              <input
                type="text"
                className="editor-input"
                value={newTitle}
                onChange={(e) => setNewTitle(e.target.value)}
                placeholder={t("editor.lobby.projectTitlePlaceholder")}
                autoFocus
                required
              />
            </label>
            <label className="editor-field">
              <span>{t("editor.lobby.resolutionPreset")}</span>
              <select
                className="editor-select"
                value={presetId}
                onChange={(e) => setPresetId(e.target.value)}
              >
                {SEQUENCE_PRESETS.map((p) => (
                  <option key={p.id} value={p.id}>
                    {t(p.labelKey)} ({p.width}x{p.height})
                  </option>
                ))}
              </select>
            </label>
            <label className="editor-field">
              <span>{t("editor.lobby.fpsLabel")}</span>
              <select
                className="editor-select"
                value={newFps}
                onChange={(e) => setNewFps(Number(e.target.value))}
              >
                {FPS_PRESETS.map((f) => (
                  <option key={f} value={f}>
                    {f} FPS
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="editor-create-card__footer">
            <Button type="button" variant="ghost" size="sm" onClick={() => setShowCreate(false)}>
              {t("studio.modal.cancel")}
            </Button>
            <Button type="submit" variant="primary" size="sm" disabled={saving || !newTitle.trim()}>
              <Plus size={14} />
              <span>{t("editor.lobby.createAndOpen")}</span>
            </Button>
          </div>
        </form>
      )}

      {loadingProjects && projects.length === 0 ? (
        <LoadingSkeleton variant="grid" />
      ) : filtered.length === 0 ? (
        <div className="editor-empty-state">
          <Film size={36} />
          <p>{t("editor.lobby.empty")}</p>
          <Button variant="primary" size="sm" onClick={() => setShowCreate(true)}>
            <Plus size={14} />
            <span>{t("editor.lobby.newProject")}</span>
          </Button>
          <div className="lobby-quickstart-row">
            <span className="lobby-quickstart-label">{t("lobby.quickStart")}:</span>
            <Button
              variant="secondary"
              size="xs"
              onClick={() => {
                setPresetId("9:16");
                setShowCreate(true);
              }}
            >
              {t("lobby.preset.shortTitle")}
            </Button>
            <Button
              variant="secondary"
              size="xs"
              onClick={() => {
                setPresetId("16:9");
                setShowCreate(true);
              }}
            >
              {t("lobby.preset.youtubeTitle")}
            </Button>
            <Button
              variant="secondary"
              size="xs"
              onClick={() => {
                setPresetId("1:1");
                setShowCreate(true);
              }}
            >
              {t("lobby.preset.squareTitle")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="editor-lobby__grid">
          {filtered.map((proj) => (
            <div key={proj.id} className="editor-project-card">
              <div className="editor-project-card__top">
                {renamingId === proj.id ? (
                  <input
                    type="text"
                    className="editor-input"
                    value={renameText}
                    onChange={(e) => setRenameText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") void handleConfirmRename(proj.id);
                      if (e.key === "Escape") setRenamingId(null);
                    }}
                    onBlur={() => void handleConfirmRename(proj.id)}
                    autoFocus
                  />
                ) : (
                  <button
                    type="button"
                    className="editor-project-card__title"
                    onClick={() => void openProject(proj.id)}
                  >
                    {proj.title}
                  </button>
                )}
                {proj.studio_episode_id && (
                  <span className="editor-badge" title={t("editor.lobby.linkedStudio")}>
                    <Clapperboard size={11} />
                    <span>{t("editor.lobby.studioBadge")}</span>
                  </span>
                )}
              </div>

              <div className="editor-project-card__meta">
                <span>
                  {proj.width}x{proj.height}
                </span>
                <span>{proj.fps} FPS</span>
                <span>{formatTimecode(proj.duration_ms, proj.fps)}</span>
              </div>

              <div className="editor-project-card__footer">
                <Button variant="primary" size="xs" onClick={() => void openProject(proj.id)}>
                  <FolderOpen size={12} />
                  <span>{t("editor.lobby.open")}</span>
                </Button>
                <div className="editor-project-card__btns">
                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    onClick={() => {
                      setRenamingId(proj.id);
                      setRenameText(proj.title);
                    }}
                    title={t("editor.lobby.rename")}
                    aria-label={t("editor.lobby.rename")}
                  >
                    <Pencil size={12} />
                  </Button>
                  {confirmDeleteId === proj.id ? (
                    <Button
                      variant="danger"
                      size="xs"
                      onClick={() => {
                        setConfirmDeleteId(null);
                        void deleteProject(proj.id);
                      }}
                    >
                      {t("editor.lobby.confirmDelete")}
                    </Button>
                  ) : (
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() => setConfirmDeleteId(proj.id)}
                      title={t("editor.lobby.delete")}
                      aria-label={t("editor.lobby.delete")}
                    >
                      <Trash2 size={12} />
                    </Button>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
