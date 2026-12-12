/** Normalize comma-separated tags without changing their spelling or order. */
export function parseSkillTags(raw: string): string[] {
  return [...new Set(raw.split(/[,，]/).map(tag => tag.trim()).filter(Boolean))];
}

export function matchesSkillQuery(skill: {name: string; description: string; tags?: string[]; slug?: string}, query: string): boolean {
  const needle = query.trim().toLocaleLowerCase();
  return !needle || [skill.name, skill.description, skill.slug, ...(skill.tags || [])]
    .some(value => value?.toLocaleLowerCase().includes(needle));
}
