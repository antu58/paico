import type { Skill, Workspace } from "./models";
import { normalizeSkillMetadata } from "./skillSearch";

export function visiblePersonalSkills(skills: Skill[]) {
  if (!Array.isArray(skills)) return [];
  return skills.filter(skill => typeof skill?.skill_id === "string" && skill.skill_id.trim() && skill.builtin !== true)
    .map(normalizeSkillMetadata);
}

// Routing is an implementation detail, never a selectable member.
export function publicWorkspace<T extends Workspace>(state: T): T {
  const hidden = new Set(state.bots.filter(b =>
    [b.kind, b.role_kind, b.role_type].some(value => ["router", "routing", "implicit_router", "system_router", "router_bot"].includes(value || ""))
  ).map(b => b.bot_id));
  // Old snapshots can contain internal skills or only their binding IDs.
  // Only IDs belonging to the visible personal library are public.
  const skills = visiblePersonalSkills(state.skills);
  const skillIds = new Set(skills.map(skill => skill.skill_id));
  const bots = state.bots.filter(bot => !hidden.has(bot.bot_id)).map(bot => {
    if (!Array.isArray(bot.skill_ids)) return {...bot, skill_ids: []};
    const ids = bot.skill_ids.filter(id => skillIds.has(id));
    return ids.length === bot.skill_ids.length ? bot : {...bot, skill_ids: ids};
  });
  if (!hidden.size) {
    const unchanged = Array.isArray(state.skills) && skills.length === state.skills.length
      && skills.every((skill, i) => skill === state.skills[i]) && bots.every((bot, i) => bot === state.bots[i]);
    return unchanged ? state : {...state, skills, bots};
  }
  const visible = (id: string | null | undefined) => !id || !hidden.has(id);
  const members = <M extends {bot_id: string}>(rows?: M[]) => rows?.filter(m => visible(m.bot_id));
  return {...state,
    bots, skills,
    sessions: state.sessions.filter(s => visible(s.bot_id)),
    collaborations: state.collaborations?.filter(c => visible(c.from_bot_id) && visible(c.to_bot_id)),
    workers: state.workers.filter(w => visible(w.bot_id)),
    items: state.items.filter(i => visible(i.bot_id)),
    projects: state.projects.map(p => ({...p, bot_ids: p.bot_ids.filter(visible), members: members(p.members)})),
    groups: state.groups.map(g => ({...g, bot_ids: g.bot_ids?.filter(visible), direct_bot_ids: g.direct_bot_ids?.filter(visible),
      manager_bot_id: visible(g.manager_bot_id) ? g.manager_bot_id : null, members: members(g.members)})),
    schedules: state.schedules?.filter(s => visible(s.executor_bot_id) && visible(s.creator_bot_id)),
    notifications: state.notifications?.filter(n => n.resource_type !== "bot" || visible(n.resource_id)),
  };
}
