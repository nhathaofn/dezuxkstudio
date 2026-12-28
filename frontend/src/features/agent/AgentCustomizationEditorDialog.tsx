import React, { useEffect, useMemo, useState } from "react";
import { Check, FileText, RotateCcw, Search, Sparkles, Users } from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import { ErrorText } from "../../components/ui/ErrorText";
import { Switch } from "../../components/ui/Switch";
import type { AgentProviderInfo, SkillInfo } from "../../contracts/generated";
import { useT } from "../../lib/i18n";
import type { ActionError } from "../../lib/rtClient";
import {
  isValidCustomizationSlug,
  slugifyCustomizationName,
  type EditorDraft,
} from "./customizationSlug";
import { toolLabel } from "./toolLabels";

export interface AgentCustomizationEditorDialogProps {
  initialDraft: EditorDraft;
  existingNames: string[];
  activeSkills: SkillInfo[];
  availableTools: string[];
  providers: AgentProviderInfo[];
  coreConnected: boolean;
  canEdit: boolean;
  saving: boolean;
  error: ActionError | null;
  onClearError: () => void;
  onClose: () => void;
  onSave: (draft: EditorDraft) => Promise<boolean>;
  onRestoreBuiltIn?: (kind: "skill" | "subagent", name: string) => Promise<void>;
}

const DEFAULT_SKILL_TEMPLATE = `## Mục tiêu
Mô tả ngắn gọn mục tiêu cần đạt khi áp dụng skill này.

## Quy trình
1. Đọc kỹ dữ liệu đầu vào trước khi thực hiện.
2. Thực hiện theo đúng tiêu chuẩn và định dạng mong muốn.

## Quy tắc bắt buộc
- Giữ nội dung súc tích, chính xác và nhất quán.`;

const DEFAULT_SUBAGENT_TEMPLATE = `Bạn là một chuyên gia phụ trách tác vụ chuyên biệt trong DezuxkStudio.

- Luôn kiểm tra dữ liệu đầu vào thực tế trước khi kết luận.
- Trả về kết quả ngắn gọn, có cấu trúc rõ ràng.`;

export const AgentCustomizationEditorDialog: React.FC<AgentCustomizationEditorDialogProps> = ({
  initialDraft,
  existingNames,
  activeSkills,
  availableTools,
  providers,
  coreConnected,
  canEdit,
  saving,
  error,
  onClearError,
  onClose,
  onSave,
  onRestoreBuiltIn,
}) => {
  const t = useT();
  const [draft, setDraft] = useState<EditorDraft>(initialDraft);
  const [nameTouched, setNameTouched] = useState(false);
  const [descTouched, setDescTouched] = useState(false);
  const [toolFilter, setToolFilter] = useState("");
  const [restoring, setRestoring] = useState(false);

  const normalizedSlug = useMemo(
    () => (draft.isNew ? slugifyCustomizationName(draft.name) : draft.name),
    [draft.isNew, draft.name]
  );

  const existingSet = useMemo(
    () => new Set(existingNames.map((n) => n.toLowerCase())),
    [existingNames]
  );

  const slugError = useMemo(() => {
    if (!draft.isNew) return null;
    if (!draft.name.trim()) return nameTouched ? t("agent.cust.validation.nameRequired") : null;
    if (!isValidCustomizationSlug(normalizedSlug)) return t("agent.cust.validation.nameInvalid");
    if (existingSet.has(normalizedSlug)) return t("agent.cust.validation.nameDuplicate");
    return null;
  }, [draft.isNew, draft.name, nameTouched, normalizedSlug, existingSet, t]);

  const descError = useMemo(() => {
    if (!descTouched) return null;
    return draft.description.trim() ? null : t("agent.cust.validation.descRequired");
  }, [descTouched, draft.description, t]);

  const isDirty = useMemo(() => {
    return JSON.stringify(draft) !== JSON.stringify(initialDraft);
  }, [draft, initialDraft]);

  const canSubmit =
    canEdit &&
    coreConnected &&
    !saving &&
    !restoring &&
    isValidCustomizationSlug(normalizedSlug) &&
    (!draft.isNew || !existingSet.has(normalizedSlug)) &&
    draft.description.trim().length > 0;

  const filteredTools = useMemo(() => {
    const q = toolFilter.trim().toLowerCase();
    if (!q) return availableTools;
    return availableTools.filter(
      (toolName) =>
        toolName.toLowerCase().includes(q) || toolLabel(t, toolName).toLowerCase().includes(q)
    );
  }, [availableTools, toolFilter, t]);

  const submitDraft = async () => {
    setNameTouched(true);
    setDescTouched(true);
    if (!canSubmit) return;
    onClearError();
    const finalDraft: EditorDraft =
      draft.kind === "skill"
        ? {
            ...draft,
            name: normalizedSlug,
            description: draft.description.trim(),
          }
        : {
            ...draft,
            name: normalizedSlug,
            description: draft.description.trim(),
            model: draft.model.trim(),
          };
    const ok = await onSave(finalDraft);
    if (ok) onClose();
  };

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        void submitDraft();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  });

  const toggleSubagentList = (field: "skills" | "tools", value: string) => {
    if (draft.kind !== "subagent" || !canEdit) return;
    const cur = draft[field];
    const next = cur.includes(value) ? cur.filter((x) => x !== value) : [...cur, value];
    setDraft({ ...draft, [field]: next });
  };

  const title =
    draft.kind === "skill"
      ? draft.isNew
        ? t("agent.cust.form.skillTitleNew")
        : t("agent.cust.form.skillTitleEdit", { name: draft.name })
      : draft.isNew
        ? t("agent.cust.form.subagentTitleNew")
        : t("agent.cust.form.subagentTitleEdit", { name: draft.name });

  const bodyLines = draft.body ? draft.body.split("\n").length : 0;
  const bodyChars = draft.body.length;
  const showRestore =
    canEdit &&
    !draft.isNew &&
    draft.builtIn &&
    draft.sourceState === "user_modified" &&
    Boolean(onRestoreBuiltIn);

  const handleRestore = async () => {
    if (!onRestoreBuiltIn || restoring) return;
    setRestoring(true);
    try {
      await onRestoreBuiltIn(draft.kind, draft.name);
      onClose();
    } finally {
      setRestoring(false);
    }
  };

  return (
    <Dialog
      size="lg"
      title={title}
      dirty={canEdit && isDirty}
      busy={saving || restoring}
      onClose={() => {
        onClearError();
        onClose();
      }}
      footer={(requestClose) => (
        <div className="agent-cust-modal__footer">
          <div className="agent-cust-modal__footer-left">
            {showRestore && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => void handleRestore()}
                disabled={!coreConnected || saving || restoring}
              >
                <RotateCcw size={13} />
                {t("agent.cust.restore")}
              </Button>
            )}
          </div>
          <div className="agent-cust-modal__footer-right">
            <Button type="button" size="sm" onClick={requestClose} disabled={saving || restoring}>
              {canEdit ? t("agent.cust.form.cancel") : t("dialog.close")}
            </Button>
            {canEdit && (
              <Button
                type="button"
                variant="primary"
                size="sm"
                onClick={() => void submitDraft()}
                disabled={!canSubmit}
              >
                <Check size={13} />
                {t("agent.cust.form.save")}
              </Button>
            )}
          </div>
        </div>
      )}
    >
      <div className="agent-cust-modal">
        {error && (
          <div className="agent-cust-modal__error">
            <ErrorText error={error} />
          </div>
        )}

        <div className="agent-cust-modal__top-grid">
          <label className="agent-cust-field">
            <span className="agent-cust-field__label">
              {draft.kind === "skill" ? <Sparkles size={12} /> : <Users size={12} />}
              {t("agent.cust.form.name")}
            </span>
            <input
              type="text"
              autoFocus={draft.isNew}
              disabled={!draft.isNew || !canEdit}
              placeholder={t("agent.cust.form.namePlaceholder")}
              value={draft.name}
              onChange={(e) => {
                setDraft({ ...draft, name: e.target.value });
                if (error) onClearError();
              }}
              onBlur={() => {
                setNameTouched(true);
                if (draft.isNew && normalizedSlug && normalizedSlug !== draft.name) {
                  setDraft({ ...draft, name: normalizedSlug });
                }
              }}
            />
            {draft.isNew && draft.name.trim() && normalizedSlug !== draft.name && !slugError && (
              <span className="agent-cust-field__hint">
                {t("agent.cust.form.slugPreview", { slug: normalizedSlug })}
              </span>
            )}
            {slugError ? (
              <span className="agent-cust-field__error">{slugError}</span>
            ) : (
              draft.isNew && (
                <span className="agent-cust-field__hint">{t("agent.cust.form.nameHint")}</span>
              )
            )}
          </label>

          <label className="agent-cust-field">
            <span className="agent-cust-field__label">{t("agent.cust.form.description")}</span>
            <input
              type="text"
              autoFocus={!draft.isNew && canEdit}
              disabled={!canEdit}
              placeholder={t("agent.cust.form.descriptionPlaceholder")}
              value={draft.description}
              onChange={(e) => {
                setDraft({ ...draft, description: e.target.value });
                if (error) onClearError();
              }}
              onBlur={() => setDescTouched(true)}
            />
            {descError ? (
              <span className="agent-cust-field__error">{descError}</span>
            ) : (
              <span className="agent-cust-field__hint">{t("agent.cust.form.descriptionHint")}</span>
            )}
          </label>
        </div>

        <div className="agent-cust-modal__switches">
          <div className="agent-cust-switch-row">
            <div className="agent-cust-switch-row__text">
              <span className="agent-cust-switch-row__title">{t("agent.cust.form.enabled")}</span>
              <span className="agent-cust-switch-row__desc">
                {t("agent.cust.form.enabledHint")}
              </span>
            </div>
            <Switch
              checked={draft.enabled}
              disabled={!canEdit}
              aria-label={t("agent.cust.form.enabled")}
              onCheckedChange={(checked) => setDraft({ ...draft, enabled: checked })}
            />
          </div>

          {draft.kind === "skill" && (
            <div className="agent-cust-switch-row">
              <div className="agent-cust-switch-row__text">
                <span className="agent-cust-switch-row__title">
                  {t("agent.cust.form.userInvocable")}
                </span>
                <span className="agent-cust-switch-row__desc">
                  {normalizedSlug
                    ? t("agent.cust.form.slashHint", { slug: normalizedSlug })
                    : t("agent.cust.form.slashHintEmpty")}
                </span>
              </div>
              <Switch
                checked={draft.userInvocable}
                disabled={!canEdit}
                aria-label={t("agent.cust.form.userInvocable")}
                onCheckedChange={(checked) => setDraft({ ...draft, userInvocable: checked })}
              />
            </div>
          )}
        </div>

        {draft.kind === "subagent" && (
          <div className="agent-cust-modal__subagent-opts">
            <div className="agent-cust-row">
              <label className="agent-cust-field">
                <span className="agent-cust-field__label">
                  {t("agent.cust.form.providerOverride")}
                </span>
                <select
                  disabled={!canEdit}
                  value={draft.provider}
                  onChange={(e) => setDraft({ ...draft, provider: e.target.value })}
                >
                  <option value="">{t("agent.cust.form.providerAuto")}</option>
                  {providers
                    .filter((p) => p.supported)
                    .map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                </select>
              </label>

              <label className="agent-cust-field">
                <span className="agent-cust-field__label">
                  {t("agent.cust.form.modelOverride")}
                </span>
                <input
                  type="text"
                  disabled={!canEdit}
                  placeholder={t("agent.cust.form.modelPlaceholder")}
                  value={draft.model}
                  onChange={(e) => setDraft({ ...draft, model: e.target.value })}
                />
              </label>
            </div>

            {activeSkills.length > 0 && (
              <div className="agent-cust-field">
                <div className="agent-cust-field__head">
                  <span className="agent-cust-field__label">
                    {t("agent.cust.form.boundSkills")}
                  </span>
                  {draft.skills.length > 0 && (
                    <Badge>
                      {t("agent.cust.form.selectedCount", { count: draft.skills.length })}
                    </Badge>
                  )}
                </div>
                <div className="agent-cust-pillgrid">
                  {activeSkills.map((sk) => {
                    const picked = draft.skills.includes(sk.name);
                    return (
                      <button
                        key={sk.name}
                        type="button"
                        disabled={!canEdit}
                        className={`agent-cust-pick${picked ? " is-picked" : ""}`}
                        onClick={() => toggleSubagentList("skills", sk.name)}
                      >
                        {picked && <Check size={10} />}
                        <span>{sk.name}</span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="agent-cust-field">
              <div className="agent-cust-field__head">
                <span className="agent-cust-field__label">{t("agent.cust.form.allowedTools")}</span>
                <div className="agent-cust-field__head-tools">
                  {draft.tools.length > 0 && (
                    <Badge>
                      {t("agent.cust.form.selectedCount", { count: draft.tools.length })}
                    </Badge>
                  )}
                  {availableTools.length > 8 && (
                    <div className="agent-cust-mini-search">
                      <Search size={11} />
                      <input
                        type="text"
                        placeholder={t("agent.cust.form.filterTools")}
                        value={toolFilter}
                        onChange={(e) => setToolFilter(e.target.value)}
                      />
                    </div>
                  )}
                </div>
              </div>
              <div className="agent-cust-pillgrid agent-cust-pillgrid--scroll">
                {filteredTools.map((toolName) => {
                  const picked = draft.tools.includes(toolName);
                  return (
                    <button
                      key={toolName}
                      type="button"
                      disabled={!canEdit}
                      className={`agent-cust-pick${picked ? " is-picked" : ""}`}
                      onClick={() => toggleSubagentList("tools", toolName)}
                      title={toolName}
                    >
                      {picked && <Check size={10} />}
                      <span>{toolLabel(t, toolName)}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          </div>
        )}

        <div className="agent-cust-field">
          <div className="agent-cust-field__head">
            <label htmlFor="agent-cust-body-editor" className="agent-cust-field__label">
              {t("agent.cust.form.body")}
            </label>
            <div className="agent-cust-field__head-tools">
              <span className="agent-cust-body-stats">
                {t("agent.cust.form.bodyStats", { lines: bodyLines, chars: bodyChars })}
              </span>
              {canEdit && !draft.body.trim() && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      body:
                        draft.kind === "skill" ? DEFAULT_SKILL_TEMPLATE : DEFAULT_SUBAGENT_TEMPLATE,
                    })
                  }
                >
                  {t("agent.cust.form.insertTemplate")}
                </Button>
              )}
            </div>
          </div>
          <textarea
            id="agent-cust-body-editor"
            className="agent-cust-modal__textarea"
            rows={12}
            disabled={!canEdit}
            placeholder={
              draft.kind === "skill"
                ? t("agent.cust.form.skillBodyPlaceholder")
                : t("agent.cust.form.subagentBodyPlaceholder")
            }
            value={draft.body}
            onChange={(e) => setDraft({ ...draft, body: e.target.value })}
          />
        </div>

        {draft.kind === "skill" && (draft.resources?.length ?? 0) > 0 && (
          <div className="agent-cust-modal__resources">
            <span className="agent-cust-field__label">
              <FileText size={12} />
              {t("agent.cust.form.resources", { count: draft.resources!.length })}
            </span>
            <div className="agent-cust-pillgrid">
              {draft.resources!.map((res) => (
                <code key={res} className="agent-cust-resource-chip">
                  {res}
                </code>
              ))}
            </div>
          </div>
        )}
      </div>
    </Dialog>
  );
};
