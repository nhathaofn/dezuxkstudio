import React, { useEffect, useId, useMemo, useRef, useState } from "react";
import { Check, ChevronDown, RefreshCw, Search, Sparkles, X } from "lucide-react";
import type { AgentProviderInfo, AgentQuotaBucket } from "../../contracts/generated";
import { useT } from "../../lib/i18n";
import { useAgentStore } from "./useAgentStore";
import {
  filterModelsForProvider,
  findVariantByModelId,
  formatEffortLabel,
  getEffortRank,
  groupAgentModels,
  matchesModelQuery,
  normalizeEffortKey,
  pickPreferredVariant,
  type ModelFamilyGroup,
} from "./agentModelGrouping";

function formatResetCountdown(iso?: string): string {
  if (!iso) return "";
  const ms = Date.parse(iso) - Date.now();
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const totalMin = Math.floor(ms / 60000);
  const days = Math.floor(totalMin / (60 * 24));
  const hours = Math.floor((totalMin % (60 * 24)) / 60);
  const mins = totalMin % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${Math.max(1, mins)}m`;
}

function quotaToneClass(fraction: number): string {
  if (fraction < 0.15) return "is-low";
  if (fraction < 0.4) return "is-warn";
  return "is-ok";
}

function quotaWindowLabel(bucket: AgentQuotaBucket, t: ReturnType<typeof useT>): string {
  const w = (bucket.window || "").toLowerCase();
  if (w === "5h" || w === "hour" || w === "session") return t("agent.quota.window5h");
  if (w === "weekly" || w === "week" || w === "7d") return t("agent.quota.windowWeekly");
  return bucket.label || bucket.window || bucket.id;
}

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

  const quota = useAgentStore((s) => s.quotas[provider.id]);
  const quotaLoading = useAgentStore((s) => Boolean(s.loadingQuotas[provider.id]));
  const fetchQuota = useAgentStore((s) => s.fetchQuota);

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
  const currentMatch = useMemo(
    () => findVariantByModelId(groups, provider.current_model),
    [groups, provider.current_model]
  );
  const activeMatch = selectedMatch ?? currentMatch;
  const activeModel = activeMatch?.variant.model;
  const separateEfforts = activeModel?.efforts ?? [];

  const filteredGroups = useMemo(
    () => groups.filter((g) => matchesModelQuery(g, query)),
    [groups, query]
  );

  const totalNavigable = filteredGroups.length;
  const quotaBuckets = useMemo(
    () => (quota?.available && quota.buckets?.length ? quota.buckets.slice(0, 2) : []),
    [quota]
  );
  const showQuotaHeader =
    !query.trim() && (quotaBuckets.length > 0 || (quotaLoading && !quota && provider.id === "antigravity"));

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
    void fetchQuota(provider.id);
  }, [open, showSearch, fetchQuota, provider.id]);

  if (models.length === 0) return null;

  const preferredEffortKey =
    activeMatch?.variant.effortKey ||
    (provider.selected_effort ? normalizeEffortKey(provider.selected_effort) : "");

  const triggerLabel = activeMatch ? activeMatch.group.baseName : t("agent.model.defaultShort");
  const triggerEffort = activeMatch?.variant.effortLabel
    ? activeMatch.variant.effortLabel
    : separateEfforts.length > 0 && (provider.selected_effort || activeModel?.default_effort)
      ? formatEffortLabel(provider.selected_effort || activeModel?.default_effort || "")
      : "";

  const triggerTitleParts: string[] = [];
  if (activeMatch) {
    triggerTitleParts.push(activeMatch.variant.displayName);
    if (activeMatch.variant.description) {
      triggerTitleParts.push(activeMatch.variant.description);
    } else if (separateEfforts.length > 0 && provider.selected_effort) {
      triggerTitleParts.push(`${t("agent.model.effort")}: ${provider.selected_effort}`);
    }
  } else {
    triggerTitleParts.push(t("agent.model.providerDefault"));
  }
  const triggerTitle = triggerTitleParts.join(" · ");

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
    const activeGroupIdx = activeMatch
      ? groups.findIndex((g) => g.key === activeMatch.group.key)
      : -1;
    setQuery("");
    setActiveIdx(activeGroupIdx >= 0 ? activeGroupIdx : 0);
    setOpen(true);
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
      const targetGroup = filteredGroups[activeIdx];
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
            {showQuotaHeader && (
              <>
                <div className="agent-model-picker__quota" aria-label="Quota">
                  <div className="agent-model-picker__quota-grid">
                    {quotaBuckets.length > 0
                      ? quotaBuckets.map((bucket) => {
                          const pct = Math.max(
                            0,
                            Math.min(100, Math.round(bucket.remaining_fraction * 100))
                          );
                          const reset = formatResetCountdown(bucket.reset_time);
                          const label = quotaWindowLabel(bucket, t);
                          const tooltip = reset
                            ? `${label}: ${pct}% · ${t("agent.quota.resetsIn", { time: reset })}`
                            : `${label}: ${pct}%`;
                          return (
                            <div
                              key={bucket.id}
                              className="agent-model-picker__quota-item"
                              title={tooltip}
                            >
                              <div className="agent-model-picker__quota-head">
                                <span className="agent-model-picker__quota-label">{label}</span>
                                <span
                                  className={`agent-model-picker__quota-pct ${quotaToneClass(bucket.remaining_fraction)}`}
                                >
                                  {pct}%
                                </span>
                              </div>
                              <div
                                className="agent-model-picker__quota-track"
                                role="progressbar"
                                aria-valuenow={pct}
                                aria-valuemin={0}
                                aria-valuemax={100}
                                aria-label={label}
                              >
                                <div
                                  className={`agent-model-picker__quota-fill ${quotaToneClass(bucket.remaining_fraction)}`}
                                  style={{ width: `${pct}%` }}
                                />
                              </div>
                            </div>
                          );
                        })
                      : [0, 1].map((i) => (
                          <div key={i} className="agent-model-picker__quota-item is-loading">
                            <div className="agent-model-picker__quota-head">
                              <span className="agent-model-picker__quota-skeleton-text" />
                            </div>
                            <div className="agent-model-picker__quota-track" />
                          </div>
                        ))}
                  </div>
                  <button
                    type="button"
                    className="agent-model-picker__quota-refresh"
                    onClick={(e) => {
                      e.stopPropagation();
                      void fetchQuota(provider.id, true);
                    }}
                    disabled={quotaLoading}
                    aria-label={t("agent.quota.refresh")}
                    title={t("agent.quota.refresh")}
                  >
                    <RefreshCw size={12} className={quotaLoading ? "animate-spin" : undefined} />
                  </button>
                </div>
                {filteredGroups.length > 0 && <div className="agent-model-picker__divider" />}
              </>
            )}

            {filteredGroups.map((group, idx) => {
              const navIdx = idx;
              const isSelected = activeMatch?.group.key === group.key;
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
                        const isVariantSelected =
                          (provider.selected_model || provider.current_model) === v.model.id;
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
