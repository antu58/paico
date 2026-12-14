import { currentLanguage } from "../preferences";

type SkillMetadata = { name: string; description: string; tags?: string[]; slug?: string };

// Both cached personal skills and catalog rows can predate the current wire format.
// Keep the binding even if a display field is missing or not renderable.
export function normalizeSkillMetadata<T extends SkillMetadata>(skill: T): T {
  const name = typeof skill.name === "string" && skill.name.trim() ? skill.name
    : typeof skill.slug === "string" && skill.slug.trim() ? skill.slug
    : currentLanguage() === "zh" ? "未命名技能" : "Untitled skill";
  const description = typeof skill.description === "string" ? skill.description : "";
  const tags = Array.isArray(skill.tags) ? skill.tags : [];
  if (name === skill.name && description === skill.description && tags === skill.tags
    && tags.every(tag => typeof tag === "string")) return skill;
  return { ...skill, name, description, tags: tags.filter(tag => typeof tag === "string") };
}

/** Normalize comma-separated tags without changing their spelling or order. */
export function parseSkillTags(raw: string): string[] {
  return [...new Set(raw.split(/[,，]/).map(tag => tag.trim()).filter(Boolean))];
}

export function matchesSkillQuery(skill: SkillMetadata, query: string): boolean {
  const needle = query.trim().toLocaleLowerCase();
  const matches = (value: unknown) => typeof value === "string" && value.toLocaleLowerCase().includes(needle);
  return !needle || matches(skill.name) || matches(skill.description) || matches(skill.slug)
    || (Array.isArray(skill.tags) && skill.tags.some(matches));
}
