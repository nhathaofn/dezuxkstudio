import React, { useState } from "react";
import { Check, Film, Palette, Sparkles, X } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { isMessageKey, useT } from "../../lib/i18n";
import {
  DEFAULT_STYLE_PRESET_ID,
  findStylePresetByPrompt,
  getStylePresetsByCategory,
  STUDIO_STYLE_PRESETS,
  type StudioStyleCategory,
} from "./studioStyles";

type PickerTab = StudioStyleCategory | "custom";

export interface StylePresetPickerProps {
  stylePrompt: string;
  onChangeStylePrompt: (next: string) => void;
  disabled?: boolean;
  textareaId?: string;
  compact?: boolean;
}

export const StylePresetPicker: React.FC<StylePresetPickerProps> = ({
  stylePrompt,
  onChangeStylePrompt,
  disabled = false,
  textareaId = "studio-style-prompt",
  compact = false,
}) => {
  const t = useT();
  const matchedPreset = findStylePresetByPrompt(stylePrompt);
  const [tab, setTab] = useState<PickerTab>(() => {
    if (matchedPreset) return matchedPreset.category;
    if (stylePrompt.trim().length > 0) return "custom";
    return "live";
  });
  const [brokenThumbs, setBrokenThumbs] = useState<Record<string, boolean>>({});

  const matchedNameKey = matchedPreset ? `studio.styles.name.${matchedPreset.id}` : "";
  const matchedLabel =
    matchedPreset && isMessageKey(matchedNameKey) ? t(matchedNameKey) : (matchedPreset?.id ?? "");

  const renderPresetGrid = (category: StudioStyleCategory) => {
    const presets = getStylePresetsByCategory(category);
    return (
      <div className={`studio-style-grid${compact ? " studio-style-grid--compact" : ""}`}>
        {presets.map((preset) => {
          const isSelected = matchedPreset?.id === preset.id;
          const isDefault = preset.id === DEFAULT_STYLE_PRESET_ID;
          const nameKey = `studio.styles.name.${preset.id}`;
          const taglineKey = `studio.styles.tagline.${preset.id}`;
          const label = isMessageKey(nameKey) ? t(nameKey) : preset.id;
          const tagline = isMessageKey(taglineKey) ? t(taglineKey) : "";
          const broken = Boolean(brokenThumbs[preset.id]);

          return (
            <button
              key={preset.id}
              type="button"
              className={`studio-style-card${isSelected ? " studio-style-card--selected" : ""}`}
              onClick={() => onChangeStylePrompt(preset.prompt)}
              disabled={disabled}
              aria-pressed={isSelected}
              aria-label={label}
              title={preset.prompt}
            >
              <div className="studio-style-card__media">
                {!broken ? (
                  <img
                    src={preset.thumbnail}
                    alt=""
                    loading="lazy"
                    decoding="async"
                    className="studio-style-card__img"
                    onError={() => setBrokenThumbs((prev) => ({ ...prev, [preset.id]: true }))}
                  />
                ) : (
                  <div className="studio-style-card__fallback" aria-hidden="true">
                    <Palette size={20} />
                  </div>
                )}
                {isDefault && (
                  <span className="studio-style-card__default">
                    {t("studio.styles.defaultBadge")}
                  </span>
                )}
                {isSelected && (
                  <span className="studio-style-card__check" aria-hidden="true">
                    <Check size={12} strokeWidth={3} />
                  </span>
                )}
              </div>
              <div className="studio-style-card__footer">
                <span className="studio-style-card__name">{label}</span>
                {tagline && <span className="studio-style-card__tagline">{tagline}</span>}
              </div>
            </button>
          );
        })}
      </div>
    );
  };

  return (
    <div className="studio-style-picker">
      <div className="studio-style-picker__header">
        <span className="field-label">{t("studio.styles.presetLabel")}</span>
        <div
          className="studio-style-tabs"
          role="tablist"
          aria-label={t("studio.styles.presetLabel")}
        >
          <button
            type="button"
            role="tab"
            aria-selected={tab === "live"}
            className={`studio-style-tab${tab === "live" ? " studio-style-tab--active" : ""}`}
            onClick={() => setTab("live")}
            disabled={disabled}
          >
            <Film size={13} />
            {t("studio.styles.category.live")} (
            {STUDIO_STYLE_PRESETS.filter((p) => p.category === "live").length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "anim"}
            className={`studio-style-tab${tab === "anim" ? " studio-style-tab--active" : ""}`}
            onClick={() => setTab("anim")}
            disabled={disabled}
          >
            <Sparkles size={13} />
            {t("studio.styles.category.anim")} (
            {STUDIO_STYLE_PRESETS.filter((p) => p.category === "anim").length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "custom"}
            className={`studio-style-tab${tab === "custom" ? " studio-style-tab--active" : ""}`}
            onClick={() => setTab("custom")}
            disabled={disabled}
          >
            <Palette size={13} />
            {t("studio.styles.category.custom")}
          </button>
        </div>
      </div>

      {tab === "custom" ? (
        <p className="field-hint studio-style-custom-hint">{t("studio.styles.customHint")}</p>
      ) : (
        renderPresetGrid(tab)
      )}

      <div className="form-group">
        <div className="studio-style-prompt-head">
          <label className="field-label" htmlFor={textareaId}>
            {t("studio.modal.stylePrompt")}
            {matchedLabel ? ` — ${matchedLabel}` : ""}
          </label>
          {stylePrompt.trim().length > 0 && (
            <Button
              variant="ghost"
              size="xs"
              onClick={() => onChangeStylePrompt("")}
              disabled={disabled}
            >
              <X size={12} />
              {t("studio.styles.clearPreset")}
            </Button>
          )}
        </div>
        <textarea
          id={textareaId}
          className="studio-textarea studio-textarea--compact"
          value={stylePrompt}
          onChange={(e) => onChangeStylePrompt(e.target.value)}
          placeholder={t("studio.modal.stylePromptPlaceholder")}
          disabled={disabled}
        />
      </div>
    </div>
  );
};
