import type { AgentProviderID, ModelOption } from "../../contracts/generated";
import { translateServerMessage, type useT } from "../../lib/i18n";

export interface ModelVariant {
  model: ModelOption;
  /** Localized display name of this exact model option. */
  displayName: string;
  /** Localized description, if any. */
  description: string;
  /** Normalized reasoning effort key (e.g. "low", "medium", "high", "xhigh"), or "" if standalone. */
  effortKey: string;
  /** Short human-readable label for compact pills (e.g. "Low", "Med", "High", "XHigh"). */
  effortLabel: string;
  /** Sort order among effort levels. */
  effortRank: number;
}

export interface ModelFamilyGroup {
  key: string;
  /** Base model family name without trailing parenthesized effort suffix. */
  baseName: string;
  /** Description taken from the first variant that provides one. */
  description: string;
  /** True when variants represent parenthesized effort tiers (e.g. Antigravity's "(High)"). */
  isVariantFamily: boolean;
  /** One or more concrete backend model options sorted by effort rank. */
  variants: ModelVariant[];
}

interface EffortMeta {
  key: string;
  label: string;
  rank: number;
}

const EFFORT_SUFFIX_RE =
  /^(.*?)\s*\((minimal|min|low|medium|med|high|xhigh|extra\s+high|max)\)\s*$/i;

const EFFORT_MAP: Record<string, EffortMeta> = {
  minimal: { key: "minimal", label: "Min", rank: 0 },
  min: { key: "minimal", label: "Min", rank: 0 },
  low: { key: "low", label: "Low", rank: 1 },
  medium: { key: "medium", label: "Med", rank: 2 },
  med: { key: "medium", label: "Med", rank: 2 },
  high: { key: "high", label: "High", rank: 3 },
  xhigh: { key: "xhigh", label: "XHigh", rank: 4 },
  "extra high": { key: "xhigh", label: "XHigh", rank: 4 },
  max: { key: "max", label: "Max", rank: 5 },
};

/**
 * Returns the localized display text for a model option.
 * Alias IDs (such as "opus", "sonnet", "haiku", "fable") come from the registry without text,
 * so the UI resolves them from i18n; CLI-provided models keep their original text.
 */
export function resolveModelText(
  t: ReturnType<typeof useT>,
  model: { id: string; name: string; description?: string } | undefined,
  field: "name" | "description"
): string {
  if (!model) return "";
  const key = `agent.model.alias.${model.id}.${field}`;
  return (
    translateServerMessage(t, key, undefined) ??
    (field === "name" ? model.name : (model.description ?? ""))
  );
}

/** Normalizes a standalone effort value (e.g. from Codex/Claude `model.efforts`) for display. */
export function formatEffortLabel(effort: string): string {
  const normalized = effort.trim().toLowerCase().replace(/\s+/g, " ");
  const known = EFFORT_MAP[normalized];
  if (known) return known.label;
  if (!normalized) return "";
  return effort.trim().charAt(0).toUpperCase() + effort.trim().slice(1);
}

/** Returns the normalized effort tier key for sorting and cross-model matching. */
export function normalizeEffortKey(effort: string): string {
  const normalized = effort.trim().toLowerCase().replace(/\s+/g, " ");
  return EFFORT_MAP[normalized]?.key ?? normalized;
}

/** Returns the sort rank for an effort value so pills follow Low -> Med -> High -> XHigh -> Max. */
export function getEffortRank(effort: string): number {
  const normalized = effort.trim().toLowerCase().replace(/\s+/g, " ");
  return EFFORT_MAP[normalized]?.rank ?? 50;
}

/** Parses a trailing parenthesized effort suffix from a model name when it matches a known tier. */
export function parseEffortSuffix(name: string): { baseName: string; meta: EffortMeta } | null {
  const match = EFFORT_SUFFIX_RE.exec(name);
  if (!match) return null;
  const baseName = match[1].trim();
  const rawEffort = match[2].toLowerCase().replace(/\s+/g, " ");
  const meta = EFFORT_MAP[rawEffort];
  if (!baseName || !meta) return null;
  return { baseName, meta };
}

/**
 * Excludes models that should not appear in the picker for a specific provider.
 * For Google Antigravity, Orchestrator and Claude models are hidden so only Gemini models remain.
 */
export function filterModelsForProvider(
  providerId: AgentProviderID,
  models: ModelOption[]
): ModelOption[] {
  if (providerId !== "antigravity") return models;
  return models.filter((model) => {
    const id = model.id.toLowerCase();
    const name = model.name.toLowerCase();
    if (id.includes("orchestrator") || name.includes("orchestrator")) return false;
    if (id.includes("claude") || name.includes("claude")) return false;
    return true;
  });
}

/**
 * Groups flat model lists that embed reasoning effort in the model name
 * (e.g. "Gemini Neon (High)", "Gemini Neon (Low)") into compact family rows
 * with inline effort chips, while preserving order and keeping non-effort variants standalone.
 * Duplicate effort keys inside the same family fall back to standalone rows so no model is hidden.
 */
export function groupAgentModels(
  models: ModelOption[],
  t: ReturnType<typeof useT>
): ModelFamilyGroup[] {
  const groups: ModelFamilyGroup[] = [];
  const byFamilyKey = new Map<string, ModelFamilyGroup>();

  for (const model of models) {
    const displayName = resolveModelText(t, model, "name");
    const description = resolveModelText(t, model, "description");
    const parsed = parseEffortSuffix(displayName);

    if (!parsed) {
      groups.push({
        key: `id:${model.id}`,
        baseName: displayName,
        description,
        isVariantFamily: false,
        variants: [
          {
            model,
            displayName,
            description,
            effortKey: "",
            effortLabel: "",
            effortRank: 99,
          },
        ],
      });
      continue;
    }

    const familyKey = `family:${parsed.baseName.toLowerCase()}`;
    const variant: ModelVariant = {
      model,
      displayName,
      description,
      effortKey: parsed.meta.key,
      effortLabel: parsed.meta.label,
      effortRank: parsed.meta.rank,
    };

    const existing = byFamilyKey.get(familyKey);
    if (existing && !existing.variants.some((v) => v.effortKey === variant.effortKey)) {
      existing.variants.push(variant);
      if (!existing.description && description) {
        existing.description = description;
      }
      continue;
    }

    if (existing) {
      // Duplicate effort tier under the same base name: keep it selectable as its own row.
      groups.push({
        key: `id:${model.id}`,
        baseName: displayName,
        description,
        isVariantFamily: false,
        variants: [
          {
            model,
            displayName,
            description,
            effortKey: "",
            effortLabel: "",
            effortRank: 99,
          },
        ],
      });
      continue;
    }

    const group: ModelFamilyGroup = {
      key: familyKey,
      baseName: parsed.baseName,
      description,
      isVariantFamily: true,
      variants: [variant],
    };
    byFamilyKey.set(familyKey, group);
    groups.push(group);
  }

  for (const group of groups) {
    if (group.variants.length > 1) {
      group.variants.sort((a, b) => a.effortRank - b.effortRank);
    }
  }

  return groups;
}

/** Finds the group and variant corresponding to a concrete model ID. */
export function findVariantByModelId(
  groups: ModelFamilyGroup[],
  modelId: string
): { group: ModelFamilyGroup; variant: ModelVariant } | undefined {
  if (!modelId) return undefined;
  for (const group of groups) {
    const variant = group.variants.find((v) => v.model.id === modelId);
    if (variant) return { group, variant };
  }
  return undefined;
}

/**
 * Picks the best variant when a user clicks a model family row directly:
 * preserves the current effort tier if available, then prefers Medium -> High -> first variant.
 */
export function pickPreferredVariant(
  group: ModelFamilyGroup,
  preferredEffortKey: string
): ModelVariant {
  if (group.variants.length === 1) return group.variants[0];
  if (preferredEffortKey) {
    const matched = group.variants.find((v) => v.effortKey === preferredEffortKey);
    if (matched) return matched;
  }
  return (
    group.variants.find((v) => v.effortKey === "medium") ??
    group.variants.find((v) => v.effortKey === "high") ??
    group.variants[0]
  );
}

/** Returns true when a model family group matches a search query string. */
export function matchesModelQuery(group: ModelFamilyGroup, rawQuery: string): boolean {
  const q = rawQuery.trim().toLowerCase();
  if (!q) return true;
  if (group.baseName.toLowerCase().includes(q)) return true;
  if (group.description.toLowerCase().includes(q)) return true;
  return group.variants.some(
    (v) => v.displayName.toLowerCase().includes(q) || v.model.id.toLowerCase().includes(q)
  );
}
