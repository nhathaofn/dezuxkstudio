import React, { useMemo, useState } from "react";
import {
  ChevronRight,
  CornerDownLeft,
  FileText,
  FolderOpen,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Sparkles,
  Trash2,
  Users,
  X,
} from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import { SegmentedControl } from "../../components/ui/SegmentedControl";
import { Switch } from "../../components/ui/Switch";
import { useActionFeedback } from "../../components/ui/useActionFeedback";
import { toast } from "../../components/ui/useToastStore";
import {
  Actions,
  type AgentProviderID,
  type SkillInfo,
  type SubagentInfo,
} from "../../contracts/generated";
import { isDesktop } from "../../lib/bridge";
import { useT } from "../../lib/i18n";
import { rtClient } from "../../lib/rtClient";
import { useSystemStore } from "../system/useSystemStore";
import { AgentCustomizationEditorDialog } from "./AgentCustomizationEditorDialog";
import type { EditorDraft } from "./customizationSlug";
import { useAgentCustomizationsStore } from "./useAgentCustomizationsStore";
import { useAgentDrawerStore } from "./useAgentDrawerStore";
import { useAgentStore } from "./useAgentStore";

type FilterKind = "all" | "skills" | "subagents";

type DeleteTarget = null | {
  kind: "skill" | "subagent";
  name: string;
  builtIn: boolean;
};

export interface AgentCustomizationsTabProps {
  coreConnected: boolean;
  canEdit: boolean;
}

export const AgentCustomizationsTab: React.FC<AgentCustomizationsTabProps> = ({
  coreConnected,
  canEdit,
}) => {
  const { run: runAction, feedback } = useActionFeedback();
  const t = useT();
  const skills = useAgentCustomizationsStore((s) => s.skills);
  const subagents = useAgentCustomizationsStore((s) => s.subagents);
  const availableTools = useAgentCustomizationsStore((s) => s.availableSubagentTools);
  const loading = useAgentCustomizationsStore((s) => s.loadingCustomizations);
  const storeError = useAgentCustomizationsStore((s) => s.error);
  const clearStoreError = useAgentCustomizationsStore((s) => s.clearError);
  const providers = useAgentStore((s) => s.providers);
  const setPrompt = useAgentStore((s) => s.setPrompt);
  const setActiveTab = useAgentDrawerStore((s) => s.setActiveTab);
  const setChatView = useAgentDrawerStore((s) => s.setChatView);

  const reloadCustomizations = useAgentCustomizationsStore((s) => s.reloadCustomizations);
  const saveSkill = useAgentCustomizationsStore((s) => s.saveSkill);
  const deleteSkill = useAgentCustomizationsStore((s) => s.deleteSkill);
  const restoreSkill = useAgentCustomizationsStore((s) => s.restoreSkill);
  const saveSubagent = useAgentCustomizationsStore((s) => s.saveSubagent);
  const deleteSubagent = useAgentCustomizationsStore((s) => s.deleteSubagent);
  const restoreSubagent = useAgentCustomizationsStore((s) => s.restoreSubagent);

  const [filter, setFilter] = useState<FilterKind>("all");
  const [query, setQuery] = useState("");
  const [editorDraft, setEditorDraft] = useState<EditorDraft | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget>(null);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);

  const liveSkills = useMemo(() => skills.filter((s) => !s.tombstoned), [skills]);
  const liveSubagents = useMemo(() => subagents.filter((s) => !s.tombstoned), [subagents]);
  const activeSkills = useMemo(() => liveSkills.filter((s) => s.enabled), [liveSkills]);
  const activeSubagentsCount = useMemo(
    () => liveSubagents.filter((s) => s.enabled).length,
    [liveSubagents]
  );

  const removedSkills = useMemo(() => skills.filter((s) => s.tombstoned), [skills]);
  const removedSubagents = useMemo(() => subagents.filter((s) => s.tombstoned), [subagents]);

  const trimmedQuery = query.trim().toLowerCase();

  const filteredSkills = useMemo(() => {
    if (!trimmedQuery) return liveSkills;
    return liveSkills.filter(
      (sk) =>
        sk.name.toLowerCase().includes(trimmedQuery) ||
        sk.description.toLowerCase().includes(trimmedQuery)
    );
  }, [liveSkills, trimmedQuery]);

  const filteredSubagents = useMemo(() => {
    if (!trimmedQuery) return liveSubagents;
    return liveSubagents.filter(
      (sa) =>
        sa.name.toLowerCase().includes(trimmedQuery) ||
        sa.description.toLowerCase().includes(trimmedQuery) ||
        (sa.skills ?? []).some((n) => n.toLowerCase().includes(trimmedQuery))
    );
  }, [liveSubagents, trimmedQuery]);

  const showSkills = filter === "all" || filter === "skills";
  const showSubagents = filter === "all" || filter === "subagents";
  const visibleCount =
    (showSkills ? filteredSkills.length : 0) + (showSubagents ? filteredSubagents.length : 0);

  const removedItems = useMemo(() => {
    const list: Array<{ kind: "skill" | "subagent"; name: string; description: string }> = [];
    if (showSkills) {
      for (const sk of removedSkills) {
        if (
          !trimmedQuery ||
          sk.name.toLowerCase().includes(trimmedQuery) ||
          sk.description.toLowerCase().includes(trimmedQuery)
        ) {
          list.push({ kind: "skill", name: sk.name, description: sk.description });
        }
      }
    }
    if (showSubagents) {
      for (const sa of removedSubagents) {
        if (
          !trimmedQuery ||
          sa.name.toLowerCase().includes(trimmedQuery) ||
          sa.description.toLowerCase().includes(trimmedQuery)
        ) {
          list.push({ kind: "subagent", name: sa.name, description: sa.description });
        }
      }
    }
    return list;
  }, [showSkills, showSubagents, removedSkills, removedSubagents, trimmedQuery]);

  const startNewSkill = () => {
    clearStoreError();
    setEditorDraft({
      kind: "skill",
      isNew: true,
      name: "",
      description: "",
      userInvocable: true,
      enabled: true,
      body: "## Goal\n\n## Steps\n1. ",
    });
  };

  const startEditSkill = (sk: SkillInfo) => {
    clearStoreError();
    setEditorDraft({
      kind: "skill",
      isNew: false,
      name: sk.name,
      description: sk.description,
      userInvocable: sk.user_invocable,
      enabled: sk.enabled,
      body: sk.body,
      builtIn: sk.built_in,
      sourceState: sk.source_state,
      resources: sk.resources,
    });
  };

  const startNewSubagent = () => {
    clearStoreError();
    setEditorDraft({
      kind: "subagent",
      isNew: true,
      name: "",
      description: "",
      skills: [],
      tools: [],
      provider: "",
      model: "",
      enabled: true,
      body: "You are a focused specialist inside DezuxkStudio.\n\n- Inspect inputs before drafting findings.\n- Return concise, factual results.",
    });
  };

  const startEditSubagent = (sa: SubagentInfo) => {
    clearStoreError();
    setEditorDraft({
      kind: "subagent",
      isNew: false,
      name: sa.name,
      description: sa.description,
      skills: [...(sa.skills ?? [])],
      tools: [...(sa.tools ?? [])],
      provider: sa.provider ?? "",
      model: sa.model ?? "",
      enabled: sa.enabled,
      body: sa.body,
      builtIn: sa.built_in,
      sourceState: sa.source_state,
    });
  };

  const handleSaveDraft = async (draft: EditorDraft): Promise<boolean> => {
    if (saving) return false;
    setSaving(true);
    try {
      let ok = false;
      if (draft.kind === "skill") {
        ok = await saveSkill({
          name: draft.name,
          description: draft.description,
          user_invocable: draft.userInvocable,
          enabled: draft.enabled,
          body: draft.body,
        });
      } else {
        ok = await saveSubagent({
          name: draft.name,
          description: draft.description,
          skills: draft.skills,
          tools: draft.tools,
          provider: (draft.provider || undefined) as AgentProviderID | undefined,
          model: draft.model || undefined,
          enabled: draft.enabled,
          body: draft.body,
        });
      }
      if (ok) {
        toast.success(
          draft.isNew
            ? t("agent.cust.toast.created", { name: draft.name })
            : t("agent.cust.toast.saved", { name: draft.name })
        );
      }
      return ok;
    } finally {
      setSaving(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    try {
      if (deleteTarget.kind === "skill") {
        await deleteSkill(deleteTarget.name);
      } else {
        await deleteSubagent(deleteTarget.name);
      }
      toast.success(t("agent.cust.toast.deleted", { name: deleteTarget.name }));
      setDeleteTarget(null);
    } finally {
      setDeleting(false);
    }
  };

  const handleRestore = async (kind: "skill" | "subagent", name: string) => {
    if (kind === "skill") {
      await restoreSkill(name);
    } else {
      await restoreSubagent(name);
    }
    toast.success(t("agent.cust.toast.restored", { name }));
  };

  const toggleSkillEnabled = async (sk: SkillInfo, nextEnabled: boolean) => {
    await saveSkill({
      name: sk.name,
      description: sk.description,
      user_invocable: sk.user_invocable,
      enabled: nextEnabled,
      body: sk.body,
    });
  };

  const toggleSubagentEnabled = async (sa: SubagentInfo, nextEnabled: boolean) => {
    await saveSubagent({
      name: sa.name,
      description: sa.description,
      skills: sa.skills ?? [],
      tools: sa.tools ?? [],
      provider: sa.provider,
      model: sa.model,
      enabled: nextEnabled,
      body: sa.body,
    });
  };

  const handleUseSkillInChat = (skillName: string) => {
    setPrompt(`/${skillName} `);
    setChatView("chat");
    setActiveTab("chat");
  };

  const handleReload = async () => {
    await reloadCustomizations();
    toast.info(t("agent.cust.toast.reloaded"));
  };

  const mode = useSystemStore((s) => s.info?.mode);
  const canOpenFolder = isDesktop() && mode !== "server" && mode !== "client";
  const openCustomizationsFolder = () => {
    if (!canOpenFolder) return;
    void runAction(() =>
      rtClient.request(Actions.SYSTEM_OPEN_FOLDER, { target: "agent_customizations" })
    );
  };

  const renderStateBadge = (state: SkillInfo["source_state"]) => {
    if (state === "user_only") {
      return <Badge className="agent-cust-badge--custom">{t("agent.cust.state.user_only")}</Badge>;
    }
    if (state === "user_modified") {
      return (
        <Badge className="agent-cust-badge--modified">{t("agent.cust.state.user_modified")}</Badge>
      );
    }
    return null;
  };

  const existingNamesForDraft = useMemo(() => {
    if (!editorDraft) return [];
    return editorDraft.kind === "skill"
      ? liveSkills.map((s) => s.name)
      : liveSubagents.map((s) => s.name);
  }, [editorDraft, liveSkills, liveSubagents]);

  return (
    <div className="agent-cust-tab">
      {feedback}

      <div className="agent-cust-toolbar">
        <div className="agent-cust-bar">
          <SegmentedControl
            size="xs"
            ariaLabel={t("agent.cust.filterAll")}
            value={filter}
            onChange={(val) => setFilter(val as FilterKind)}
            options={[
              { value: "all", label: t("agent.cust.filterAll") },
              {
                value: "skills",
                label: t("agent.cust.filterSkills", { count: liveSkills.length }),
              },
              {
                value: "subagents",
                label: t("agent.cust.filterSubagents", { count: liveSubagents.length }),
              },
            ]}
          />
          <div className="agent-cust-tab__tools">
            <Button
              variant="ghost"
              size="xs"
              iconOnly
              onClick={() => void handleReload()}
              disabled={!coreConnected || loading}
              title={t("agent.cust.reload")}
              aria-label={t("agent.cust.reload")}
            >
              <RefreshCw size={13} className={loading ? "animate-spin" : ""} />
            </Button>
            {canEdit && (
              <Button
                variant="ghost"
                size="xs"
                iconOnly
                onClick={openCustomizationsFolder}
                disabled={!coreConnected || !canOpenFolder}
                title={!canOpenFolder ? t("system.desktopOnly") : t("agent.cust.openFolder")}
                aria-label={t("agent.cust.openFolder")}
              >
                <FolderOpen size={13} />
              </Button>
            )}
          </div>
        </div>

        <div className="agent-cust-actionbar">
          <div className="agent-cust-search">
            <Search size={12} className="agent-cust-search__icon" />
            <input
              type="text"
              className="agent-cust-search__input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("agent.cust.searchPlaceholder")}
              aria-label={t("agent.cust.searchPlaceholder")}
            />
            {query && (
              <button
                type="button"
                className="agent-cust-search__clear"
                onClick={() => setQuery("")}
                aria-label={t("agent.cust.clearSearch")}
                title={t("agent.cust.clearSearch")}
              >
                <X size={11} />
              </button>
            )}
          </div>

          {canEdit && (
            <div className="agent-cust-create">
              {filter !== "subagents" && (
                <Button
                  size="xs"
                  variant={filter === "skills" ? "primary" : "soft"}
                  onClick={startNewSkill}
                  disabled={!coreConnected}
                >
                  <Plus size={12} />
                  {t("agent.cust.newSkill")}
                </Button>
              )}
              {filter !== "skills" && (
                <Button
                  size="xs"
                  variant={filter === "subagents" ? "primary" : "soft"}
                  onClick={startNewSubagent}
                  disabled={!coreConnected}
                >
                  <Plus size={12} />
                  {t("agent.cust.newSubagent")}
                </Button>
              )}
            </div>
          )}
        </div>
      </div>

      <div className="agent-cust-content scrollable-pane">
        {!canEdit && <p className="agent-cust-locked">{t("agent.cust.lockedHint")}</p>}

        {visibleCount === 0 ? (
          <div className="agent-cust-empty-box">
            <p className="agent-cust-empty">
              {trimmedQuery ? t("agent.cust.noSearchMatch") : t("agent.cust.empty")}
            </p>
            {trimmedQuery ? (
              <Button size="xs" variant="ghost" onClick={() => setQuery("")}>
                {t("agent.cust.clearSearch")}
              </Button>
            ) : (
              canEdit && (
                <Button
                  size="xs"
                  variant="soft"
                  onClick={filter === "subagents" ? startNewSubagent : startNewSkill}
                  disabled={!coreConnected}
                >
                  <Plus size={12} />
                  {filter === "subagents" ? t("agent.cust.newSubagent") : t("agent.cust.newSkill")}
                </Button>
              )
            )}
          </div>
        ) : (
          <div className="agent-cust-sections">
            {showSkills && filteredSkills.length > 0 && (
              <section className="agent-cust-section" aria-label={t("agent.cust.sectionSkills")}>
                {filter === "all" && (
                  <div className="agent-cust-section__head">
                    <span>{t("agent.cust.sectionSkills")}</span>
                    <span className="agent-cust-section__count">
                      {t("agent.cust.activeSummary", {
                        active: activeSkills.length,
                        total: liveSkills.length,
                      })}
                    </span>
                  </div>
                )}
                <div className="agent-cust-list">
                  {filteredSkills.map((sk) => (
                    <div
                      key={`skill-${sk.name}`}
                      className={`agent-cust-item${!sk.enabled ? " is-muted" : ""}`}
                    >
                      <button
                        type="button"
                        className="agent-cust-item__body"
                        onClick={() => startEditSkill(sk)}
                      >
                        <div className="agent-cust-item__title">
                          <Sparkles
                            size={12}
                            className={
                              sk.enabled
                                ? "agent-cust-item__icon agent-cust-item__icon--active"
                                : "agent-cust-item__icon"
                            }
                          />
                          <strong className="agent-cust-item__name">{sk.name}</strong>
                          {sk.user_invocable && (
                            <code className="agent-cust-slash">/{sk.name}</code>
                          )}
                          {renderStateBadge(sk.source_state)}
                        </div>
                        <p className="agent-cust-item__desc">{sk.description}</p>
                        {(sk.resources?.length ?? 0) > 0 && (
                          <div className="agent-cust-item__meta">
                            <span className="agent-cust-meta-chip">
                              <FileText size={10} />
                              {t("agent.cust.resourceCount", { count: sk.resources!.length })}
                            </span>
                          </div>
                        )}
                      </button>

                      <div className="agent-cust-item__controls">
                        {sk.enabled && sk.user_invocable && (
                          <Button
                            variant="ghost"
                            size="xs"
                            iconOnly
                            onClick={() => handleUseSkillInChat(sk.name)}
                            title={t("agent.cust.useInChat", { name: sk.name })}
                            aria-label={t("agent.cust.useInChat", { name: sk.name })}
                          >
                            <CornerDownLeft size={12} />
                          </Button>
                        )}
                        {canEdit && (
                          <>
                            <Button
                              variant="ghost"
                              size="xs"
                              iconOnly
                              onClick={() => startEditSkill(sk)}
                              disabled={!coreConnected}
                              title={t("agent.cust.edit")}
                              aria-label={t("agent.cust.edit")}
                            >
                              <Pencil size={12} />
                            </Button>
                            <Button
                              variant="ghost"
                              size="xs"
                              iconOnly
                              onClick={() =>
                                setDeleteTarget({
                                  kind: "skill",
                                  name: sk.name,
                                  builtIn: sk.built_in,
                                })
                              }
                              disabled={!coreConnected}
                              title={t("agent.cust.delete")}
                              aria-label={t("agent.cust.delete")}
                            >
                              <Trash2 size={12} />
                            </Button>
                            <Switch
                              className="agent-cust-item__switch"
                              checked={sk.enabled}
                              disabled={!coreConnected}
                              onCheckedChange={(checked) => void toggleSkillEnabled(sk, checked)}
                              title={sk.enabled ? t("agent.cust.disable") : t("agent.cust.enable")}
                              aria-label={
                                sk.enabled ? t("agent.cust.disable") : t("agent.cust.enable")
                              }
                            />
                          </>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            )}

            {showSubagents && filteredSubagents.length > 0 && (
              <section className="agent-cust-section" aria-label={t("agent.cust.sectionSubagents")}>
                {filter === "all" && (
                  <div className="agent-cust-section__head">
                    <span>{t("agent.cust.sectionSubagents")}</span>
                    <span className="agent-cust-section__count">
                      {t("agent.cust.activeSummary", {
                        active: activeSubagentsCount,
                        total: liveSubagents.length,
                      })}
                    </span>
                  </div>
                )}
                <div className="agent-cust-list">
                  {filteredSubagents.map((sa) => (
                    <div
                      key={`subagent-${sa.name}`}
                      className={`agent-cust-item${!sa.enabled ? " is-muted" : ""}`}
                    >
                      <button
                        type="button"
                        className="agent-cust-item__body"
                        onClick={() => startEditSubagent(sa)}
                      >
                        <div className="agent-cust-item__title">
                          <Users
                            size={12}
                            className={
                              sa.enabled
                                ? "agent-cust-item__icon agent-cust-item__icon--active"
                                : "agent-cust-item__icon"
                            }
                          />
                          <strong className="agent-cust-item__name">{sa.name}</strong>
                          {sa.provider && <Badge>{sa.provider}</Badge>}
                          {renderStateBadge(sa.source_state)}
                        </div>
                        <p className="agent-cust-item__desc">{sa.description}</p>
                        <div className="agent-cust-item__meta">
                          {(sa.skills?.length ?? 0) > 0 && (
                            <span className="agent-cust-meta-chip">
                              {t("agent.cust.metaSkills", {
                                list: (sa.skills ?? []).join(", "),
                              })}
                            </span>
                          )}
                          <span className="agent-cust-meta-chip">
                            {(sa.tools?.length ?? 0) > 0
                              ? t("agent.cust.metaTools", { count: sa.tools!.length })
                              : t("agent.cust.metaReadOnly")}
                          </span>
                        </div>
                      </button>

                      {canEdit && (
                        <div className="agent-cust-item__controls">
                          <Button
                            variant="ghost"
                            size="xs"
                            iconOnly
                            onClick={() => startEditSubagent(sa)}
                            disabled={!coreConnected}
                            title={t("agent.cust.edit")}
                            aria-label={t("agent.cust.edit")}
                          >
                            <Pencil size={12} />
                          </Button>
                          <Button
                            variant="ghost"
                            size="xs"
                            iconOnly
                            onClick={() =>
                              setDeleteTarget({
                                kind: "subagent",
                                name: sa.name,
                                builtIn: sa.built_in,
                              })
                            }
                            disabled={!coreConnected}
                            title={t("agent.cust.delete")}
                            aria-label={t("agent.cust.delete")}
                          >
                            <Trash2 size={12} />
                          </Button>
                          <Switch
                            className="agent-cust-item__switch"
                            checked={sa.enabled}
                            disabled={!coreConnected}
                            onCheckedChange={(checked) => void toggleSubagentEnabled(sa, checked)}
                            title={sa.enabled ? t("agent.cust.disable") : t("agent.cust.enable")}
                            aria-label={
                              sa.enabled ? t("agent.cust.disable") : t("agent.cust.enable")
                            }
                          />
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </section>
            )}
          </div>
        )}

        {removedItems.length > 0 && (
          <details className="agent-cust-removed">
            <summary className="agent-cust-removed__summary">
              <ChevronRight size={12} className="agent-cust-removed__chevron" />
              <span>{t("agent.cust.removedSection", { count: removedItems.length })}</span>
            </summary>
            <div className="agent-cust-removed__list">
              {removedItems.map((item) => (
                <div key={`removed-${item.kind}-${item.name}`} className="agent-cust-removed__row">
                  <div className="agent-cust-removed__info">
                    {item.kind === "skill" ? <Sparkles size={11} /> : <Users size={11} />}
                    <strong>{item.name}</strong>
                  </div>
                  {canEdit && (
                    <Button
                      size="xs"
                      variant="ghost"
                      onClick={() => void handleRestore(item.kind, item.name)}
                      disabled={!coreConnected}
                    >
                      <RotateCcw size={11} />
                      {t("agent.cust.restore")}
                    </Button>
                  )}
                </div>
              ))}
            </div>
          </details>
        )}
      </div>

      {editorDraft && (
        <AgentCustomizationEditorDialog
          initialDraft={editorDraft}
          existingNames={existingNamesForDraft}
          activeSkills={activeSkills}
          availableTools={availableTools}
          providers={providers}
          coreConnected={coreConnected}
          canEdit={canEdit}
          saving={saving}
          error={storeError}
          onClearError={clearStoreError}
          onClose={() => setEditorDraft(null)}
          onSave={handleSaveDraft}
          onRestoreBuiltIn={handleRestore}
        />
      )}

      {deleteTarget && (
        <Dialog
          size="sm"
          title={
            deleteTarget.kind === "skill"
              ? t("agent.cust.deleteDialog.skillTitle", { name: deleteTarget.name })
              : t("agent.cust.deleteDialog.subagentTitle", { name: deleteTarget.name })
          }
          busy={deleting}
          onClose={() => setDeleteTarget(null)}
          footer={
            <>
              <Button size="sm" onClick={() => setDeleteTarget(null)} disabled={deleting}>
                {t("agent.cust.form.cancel")}
              </Button>
              <Button
                size="sm"
                variant="danger"
                onClick={() => void handleConfirmDelete()}
                disabled={deleting || !coreConnected}
              >
                <Trash2 size={12} />
                {t("agent.cust.delete")}
              </Button>
            </>
          }
        >
          <p className="agent-cust-delete-msg">
            {deleteTarget.builtIn
              ? t("agent.cust.deleteDialog.builtInBody")
              : t("agent.cust.deleteDialog.customBody")}
          </p>
        </Dialog>
      )}
    </div>
  );
};
