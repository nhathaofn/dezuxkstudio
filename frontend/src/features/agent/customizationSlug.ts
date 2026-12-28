import type { SkillInfo, SubagentInfo } from "../../contracts/generated";

const SLUG_RE = /^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$/;

export function slugifyCustomizationName(raw: string): string {
  return raw
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/đ/gi, "d")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 64);
}

export function isValidCustomizationSlug(slug: string): boolean {
  return SLUG_RE.test(slug);
}

export type EditorDraft =
  | {
      kind: "skill";
      isNew: boolean;
      name: string;
      description: string;
      userInvocable: boolean;
      enabled: boolean;
      body: string;
      builtIn?: boolean;
      sourceState?: SkillInfo["source_state"];
      resources?: string[];
    }
  | {
      kind: "subagent";
      isNew: boolean;
      name: string;
      description: string;
      skills: string[];
      tools: string[];
      provider: string;
      model: string;
      enabled: boolean;
      body: string;
      builtIn?: boolean;
      sourceState?: SubagentInfo["source_state"];
    };
