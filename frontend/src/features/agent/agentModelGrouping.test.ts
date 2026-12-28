import { describe, expect, it } from "vitest";
import type { ModelOption } from "../../contracts/generated";
import { translate, type Translate } from "../../lib/i18n";
import {
  filterModelsForProvider,
  findVariantByModelId,
  formatEffortLabel,
  groupAgentModels,
  matchesModelQuery,
  parseEffortSuffix,
  pickPreferredVariant,
} from "./agentModelGrouping";

const t: Translate = (key, vars) => translate("en", key, vars);

describe("agentModelGrouping", () => {
  it("parses known parenthesized effort tiers and leaves non-effort variants untouched", () => {
    expect(parseEffortSuffix("Gemini Neon (XHigh)")).toEqual({
      baseName: "Gemini Neon",
      meta: { key: "xhigh", label: "XHigh", rank: 4 },
    });
    expect(parseEffortSuffix("Claude Opus 5.5 (Medium)")).toEqual({
      baseName: "Claude Opus 5.5",
      meta: { key: "medium", label: "Med", rank: 2 },
    });
    expect(parseEffortSuffix("Orchestrator (Neon)")).toBeNull();
    expect(parseEffortSuffix("Orchestrator (Carbon)")).toBeNull();
  });

  it("groups Antigravity effort variants by family and sorts tiers Low -> Med -> High -> XHigh", () => {
    const models: ModelOption[] = [
      { id: "neon-high", name: "Gemini Neon (High)" },
      { id: "neon-xhigh", name: "Gemini Neon (XHigh)" },
      { id: "neon-med", name: "Gemini Neon (Medium)" },
      { id: "neon-low", name: "Gemini Neon (Low)" },
      { id: "orch-neon", name: "Orchestrator (Neon)" },
      { id: "orch-carbon", name: "Orchestrator (Carbon)" },
      { id: "opus-med", name: "Claude Opus 5.5 (Medium)" },
      { id: "opus-low", name: "Claude Opus 5.5 (Low)" },
    ];

    const groups = groupAgentModels(models, t);
    expect(groups.map((g) => g.baseName)).toEqual([
      "Gemini Neon",
      "Orchestrator (Neon)",
      "Orchestrator (Carbon)",
      "Claude Opus 5.5",
    ]);

    expect(groups[0].isVariantFamily).toBe(true);
    expect(groups[0].variants.map((v) => v.effortLabel)).toEqual(["Low", "Med", "High", "XHigh"]);
    expect(groups[1].isVariantFamily).toBe(false);
    expect(groups[3].variants.map((v) => v.effortLabel)).toEqual(["Low", "Med"]);
  });

  it("keeps duplicate effort keys under the same family as standalone selectable rows", () => {
    const models: ModelOption[] = [
      { id: "dup-1", name: "Gemini Neon (High)" },
      { id: "dup-2", name: "Gemini Neon (High)" },
    ];
    const groups = groupAgentModels(models, t);
    expect(groups).toHaveLength(2);
    expect(groups[0].variants[0].model.id).toBe("dup-1");
    expect(groups[1].variants[0].model.id).toBe("dup-2");
  });

  it("picks preferred variant preserving current effort tier, falling back to Medium -> High -> first", () => {
    const models: ModelOption[] = [
      { id: "c-low", name: "Gemini Carbon (Low)" },
      { id: "c-med", name: "Gemini Carbon (Medium)" },
      { id: "c-high", name: "Gemini Carbon (High)" },
    ];
    const [group] = groupAgentModels(models, t);

    expect(pickPreferredVariant(group, "high").model.id).toBe("c-high");
    expect(pickPreferredVariant(group, "xhigh").model.id).toBe("c-med");
    expect(pickPreferredVariant(group, "").model.id).toBe("c-med");
  });

  it("finds variants, formats effort labels, and matches search queries", () => {
    const models: ModelOption[] = [
      { id: "opus", name: "" },
      { id: "neon-low", name: "Gemini Neon (Low)" },
      { id: "neon-high", name: "Gemini Neon (High)" },
    ];
    const groups = groupAgentModels(models, t);

    expect(findVariantByModelId(groups, "neon-high")?.group.baseName).toBe("Gemini Neon");
    expect(formatEffortLabel("medium")).toBe("Med");
    expect(formatEffortLabel("xhigh")).toBe("XHigh");
    expect(formatEffortLabel("turbo")).toBe("Turbo");

    expect(matchesModelQuery(groups[1], "neon")).toBe(true);
    expect(matchesModelQuery(groups[1], "neon-high")).toBe(true);
    expect(matchesModelQuery(groups[1], "opus")).toBe(false);
    // Alias ID resolves its localized label from i18n
    expect(matchesModelQuery(groups[0], "claude opus")).toBe(true);
  });

  it("hides orchestrator and claude models only for antigravity", () => {
    const models: ModelOption[] = [
      { id: "neon-high", name: "Gemini Neon (High)" },
      { id: "orch-neon", name: "Orchestrator (Neon)" },
      { id: "orch-carbon", name: "Orchestrator (Carbon)" },
      { id: "opus-low", name: "Claude Opus 5.5 (Low)" },
      { id: "opus", name: "Claude Opus" },
    ];

    expect(filterModelsForProvider("antigravity", models).map((m) => m.id)).toEqual(["neon-high"]);
    expect(filterModelsForProvider("claude", models)).toHaveLength(models.length);
    expect(filterModelsForProvider("codex", models)).toHaveLength(models.length);
  });
});
