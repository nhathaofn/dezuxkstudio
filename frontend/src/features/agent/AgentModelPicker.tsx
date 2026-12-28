import React, { useEffect, useId, useMemo, useRef, useState } from "react";
import { Check, ChevronDown, Search, Sparkles, X } from "lucide-react";
import type { AgentProviderInfo } from "../../contracts/generated";
import { useT } from "../../lib/i18n";
import {
  filterModelsForProvider,
  findVariantByModelId,
  formatEffortLabel,
  getEffortRank,
  groupAgentModels,
  matchesModelQuery,
  normalizeEffortKey,
  pickPreferredVariant,
  resolveModelText,
  type ModelFamilyGroup,
} from "./agentModelGrouping";

export interface AgentModelPickerProps {
  id?: string;
  provider: AgentProviderInfo;
  disabled?: boolean;
  /** Visual variant: compact pill in chat composer, or form field in provider settings card. */
  variant?: "composer" | "field";
  /** Popover opening direction relative to trigger. Defaults to "top" for composer, "bottom" for field. */
  placement?: "top" | "bottom";
  onChange: (model: string, effort: string) => void;
}

const SEARCH_THRESHOLD = 6;

export const AgentModelPicker: React.FC<AgentModelPickerProps> = ({
  id,
  provider,
  disabled = false,
  variant = "composer",
  placement,
  onChange,
}) => {
  const t = useT();
  const generatedId = useId();
  const listboxId = `${generatedId}-listbox`;
  const triggerRef = useRef<HTMLButtonElement>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [activeIdx, setActiveIdx] = useState(0);

  const models = useMemo(
    () => filterModelsForProvider(provider.id, provider.models ?? []),
    [provider.id, provider.models]
  );
  const groups = useMemo(() => groupAgentModels(models, t), [models, t]);
  const resolvedPlacement = placement ?? (variant === "composer" ? "top" : "bottom");
  const showSearch = groups.length >= SEARCH_THRESHOLD;

  const selectedMatch = useMemo(
    () => findVariantByModelId(groups, provider.selected_model),
    [groups, provider.selected_model]
  );
  const selectedModel = selectedMatch?.variant.model;
  const separateEfforts = selectedModel?.efforts ?? [];

  const currentModelObj = useMemo(
    () => models.find((m) => m.id === provider.current_model),
    [models, provider.current_model]
  );
  const currentModelName = resolveModelText(t, currentModelObj, "name");

  const filteredGroups = useMemo(
    () => groups.filter((g) => matchesModelQuery(g, query)),
    [groups, query]
  );

  const showDefaultRow = !query.trim();
  const totalNavigable = (showDefaultRow ? 1 : 0) + filteredGroups.length;

  useEffect(() => {
    if (!open) return;

    const handlePointerDown = (e: PointerEvent) => {
      if (rootRef.current && e.target instanceof Node && !rootRef.current.contains(e.target)) {
        setOpen(false);
      }
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };

    document.addEventListener("pointerdown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    if (showSearch) {
      searchRef.current?.focus();
    } else {
      listRef.current?.focus();
    }
  }, [open, showSearch]);

  if (models.length === 0) return null;

  const preferredEffortKey =
    selectedMatch?.variant.effortKey ||
    (provider.selected_effort ? normalizeEffortKey(provider.selected_effort) : "");

  const triggerLabel = selectedMatch ? selectedMatch.group.baseName : t("agent.model.defaultShort");
  const triggerEffort = selectedMatch?.variant.effortLabel
    ? selectedMatch.variant.effortLabel
    : separateEfforts.length > 0 && (provider.selected_effort || selectedModel?.default_effort)
      ? formatEffortLabel(provider.selected_effort || selectedModel?.default_effort || "")
      : "";

  const triggerTitleParts: string[] = [];
  if (selectedMatch) {
    triggerTitleParts.push(selectedMatch.variant.displayName);
    if (selectedMatch.variant.description) {
      triggerTitleParts.push(selectedMatch.variant.description);
    } else if (separateEfforts.length > 0 && provider.selected_effort) {
      triggerTitleParts.push(`${t("agent.model.effort")}: ${provider.selected_effort}`);
    }
  } else {
    triggerTitleParts.push(t("agent.model.providerDefault"));
    if (currentModelName) {
      triggerTitleParts.push(`${t("agent.model.running")}: ${currentModelName}`);
    }
  }
  const triggerTitle = triggerTitleParts.join(" · ");

  const defaultSubtitle = currentModelName
    ? `${t("agent.model.running")}: ${currentModelName}`
    : t("agent.model.providerDefault");

  const closeAndFocus = () => {
    setOpen(false);
    setQuery("");
    triggerRef.current?.focus();
  };

  const toggleOpen = () => {
    if (disabled) return;
    if (open) {
      setOpen(false);
      setQuery("");
      return;
    }
    const selectedGroupIdx = selectedMatch
      ? groups.findIndex((g) => g.key === selectedMatch.group.key)
      : -1;
    setQuery("");
    setActiveIdx(selectedGroupIdx >= 0 ? selectedGroupIdx + 1 : 0);
    setOpen(true);
  };

  const selectDefault = () => {
    onChange("", "");
    closeAndFocus();
  };

  const selectModelId = (modelId: string, effort = "") => {
    onChange(modelId, effort);
    closeAndFocus();
  };

  const selectFamily = (group: ModelFamilyGroup) => {
    if (selectedMatch?.group.key === group.key) {
      closeAndFocus();
      return;
    }
    const picked = pickPreferredVariant(group, preferredEffortKey);
    const modelEfforts = picked.model.efforts ?? [];
    const matchedEffort =
      !group.isVariantFamily && preferredEffortKey && modelEfforts.length > 0
        ? (modelEfforts.find((e) => normalizeEffortKey(e) === preferredEffortKey) ?? "")
        : "";
    selectModelId(picked.model.id, matchedEffort);
  };

  const handlePopoverKeyDown = (e: React.KeyboardEvent) => {
    if (totalNavigable === 0) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActiveIdx((prev) => (prev + 1) % totalNavigable);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActiveIdx((prev) => (prev - 1 + totalNavigable) % totalNavigable);
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (showDefaultRow && activeIdx === 0) {
        selectDefault();
        return;
      }
      const groupIdx = showDefaultRow ? activeIdx - 1 : activeIdx;
      const targetGroup = filteredGroups[groupIdx];
      if (targetGroup) {
        selectFamily(targetGroup);
      }
    }
  };

  return (
    <div
      ref={rootRef}
      className={`agent-model-picker agent-model-picker--${variant} agent-model-picker--${resolvedPlacement}${open ? " is-open" : ""}`}
    >
      <button
        id={id}
        ref={triggerRef}
        type="button"
        className={`agent-model-picker__trigger${selectedMatch ? " has-selection" : ""}`}
        onClick={toggleOpen}
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        aria-label={t("agent.model.label")}
        title={triggerTitle}
      >
        <Sparkles size={13} className="agent-model-picker__trigger-icon" aria-hidden="true" />
        <span className="agent-model-picker__trigger-label">{triggerLabel}</span>
        {triggerEffort && (
          <span className="agent-model-picker__trigger-effort">{triggerEffort}</span>
        )}
        <ChevronDown size={12} className="agent-model-picker__chevron" aria-hidden="true" />
      </button>

      {open && (
        <div
          className="agent-model-picker__popover"
          role="dialog"
          aria-label={t("agent.model.label")}
          onKeyDown={handlePopoverKeyDown}
        >
          {showSearch && (
            <div className="agent-model-picker__search">
              <Search size={13} className="agent-model-picker__search-icon" aria-hidden="true" />
              <input
                ref={searchRef}
                type="text"
                className="agent-model-picker__search-input"
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value);
                  setActiveIdx(0);
                }}
                placeholder={t("agent.model.searchPlaceholder")}
                aria-label={t("agent.model.searchPlaceholder")}
                spellCheck={false}
              />
              {query && (
                <button
                  type="button"
                  className="agent-model-picker__search-clear"
                  onClick={() => {
                    setQuery("");
                    setActiveIdx(0);
                    searchRef.current?.focus();
                  }}
                  aria-label={t("agent.model.clearSearch")}
                  title={t("agent.model.clearSearch")}
                >
                  <X size={12} />
                </button>
              )}
            </div>
          )}

          <div
            ref={listRef}
            id={listboxId}
            className="agent-model-picker__list"
            role="listbox"
            tabIndex={-1}
            aria-label={t("agent.model.label")}
          >
            {showDefaultRow && (
              <>
                <button
                  type="button"
                  role="option"
                  aria-selected={!selectedMatch}
                  className={`agent-model-picker__row agent-model-picker__row--default${!selectedMatch ? " is-selected" : ""}${activeIdx === 0 ? " is-active" : ""}`}
                  onMouseEnter={() => setActiveIdx(0)}
                  onClick={selectDefault}
                >
                  <span className="agent-model-picker__check" aria-hidden="true">
                    {!selectedMatch && <Check size={13} />}
                  </span>
                  <span className="agent-model-picker__row-text">
                    <span className="agent-model-picker__row-name">
                      {t("agent.model.defaultShort")}
                    </span>
                    <span className="agent-model-picker__row-meta" title={defaultSubtitle}>
                      {defaultSubtitle}
                    </span>
                  </span>
                </button>
                {filteredGroups.length > 0 && <div className="agent-model-picker__divider" />}
              </>
            )}

            {filteredGroups.map((group, idx) => {
              const navIdx = showDefaultRow ? idx + 1 : idx;
              const isSelected = selectedMatch?.group.key === group.key;
              const showVariantPills = group.isVariantFamily && group.variants.length > 1;
              const singleVariant = group.variants[0];
              const isSingleEffort = group.isVariantFamily && group.variants.length === 1;
              const rowEfforts =
                !group.isVariantFamily && singleVariant.model.efforts?.length
                  ? [...singleVariant.model.efforts].sort(
                      (a, b) => getEffortRank(a) - getEffortRank(b)
                    )
                  : [];
              const showSeparatePills = rowEfforts.length > 0;
              const effectiveRowEffort =
                provider.selected_effort || singleVariant.model.default_effort || "";
              const pillCount = showVariantPills ? group.variants.length : rowEfforts.length;
              const stackPills = pillCount >= 5;
              const hasAnyPills = showVariantPills || showSeparatePills;

              return (
                <div
                  key={group.key}
                  className={`agent-model-picker__row${stackPills ? " agent-model-picker__row--stacked" : ""}${isSelected ? " is-selected" : ""}${activeIdx === navIdx ? " is-active" : ""}`}
                  onMouseEnter={() => setActiveIdx(navIdx)}
                >
                  <button
                    type="button"
                    role="option"
                    aria-selected={isSelected}
                    className="agent-model-picker__row-main"
                    onClick={() => selectFamily(group)}
                    title={group.description || singleVariant.displayName}
                  >
                    <span className="agent-model-picker__check" aria-hidden="true">
                      {isSelected && <Check size={13} />}
                    </span>
                    <span className="agent-model-picker__row-text">
                      <span className="agent-model-picker__row-name">{group.baseName}</span>
                      {group.description && !hasAnyPills && (
                        <span className="agent-model-picker__row-meta">{group.description}</span>
                      )}
                    </span>
                  </button>

                  {showVariantPills && (
                    <div
                      className="agent-model-picker__efforts"
                      role="group"
                      aria-label={`${group.baseName} ${t("agent.model.effort")}`}
                    >
                      {group.variants.map((v) => {
                        const isVariantSelected = provider.selected_model === v.model.id;
                        return (
                          <button
                            key={v.model.id}
                            type="button"
                            className={`agent-model-picker__pill${isVariantSelected ? " is-selected" : ""}`}
                            aria-pressed={isVariantSelected}
                            title={v.displayName}
                            onClick={(e) => {
                              e.stopPropagation();
                              selectModelId(v.model.id, "");
                            }}
                          >
                            {v.effortLabel}
                          </button>
                        );
                      })}
                    </div>
                  )}

                  {showSeparatePills && (
                    <div
                      className="agent-model-picker__efforts"
                      role="group"
                      aria-label={`${group.baseName} ${t("agent.model.effort")}`}
                    >
                      {rowEfforts.map((effort) => {
                        const isActiveEffort =
                          isSelected &&
                          normalizeEffortKey(effectiveRowEffort) === normalizeEffortKey(effort);
                        return (
                          <button
                            key={effort}
                            type="button"
                            className={`agent-model-picker__pill${isActiveEffort ? " is-selected" : ""}`}
                            aria-pressed={isActiveEffort}
                            title={`${group.baseName} (${effort})`}
                            onClick={(e) => {
                              e.stopPropagation();
                              selectModelId(singleVariant.model.id, effort);
                            }}
                          >
                            {formatEffortLabel(effort)}
                          </button>
                        );
                      })}
                    </div>
                  )}

                  {isSingleEffort && singleVariant.effortLabel && (
                    <span className="agent-model-picker__pill agent-model-picker__pill--static">
                      {singleVariant.effortLabel}
                    </span>
                  )}
                </div>
              );
            })}

            {filteredGroups.length === 0 && (
              <div className="agent-model-picker__empty">{t("agent.model.noMatches")}</div>
            )}
          </div>
        </div>
      )}
    </div>
  );
};
