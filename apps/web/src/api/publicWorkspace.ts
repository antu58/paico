import type { Skill, Workspace } from "./models";
import { normalizeSkillMetadata } from "./skillSearch";
import { cleanWorkspace } from "./workspaceSync";

export function visiblePersonalSkills(skills: Skill[]) {
  if (!Array.isArray(skills)) return [];
  return skills.filter(skill => typeof skill?.skill_id === "string" && skill.skill_id.trim() && skill.builtin !== true)
    .map(normalizeSkillMetadata);
}

// Routing is an implementation detail, never a selectable member.
export function publicWorkspace<T extends Workspace>(state: T): T {
  state = cleanWorkspace(state);
  const hidden = new Set(state.bots.filter(b =>
    (b.kind!=="member" && b.kind!=="secretary") || ["router","routing","implicit_router","system_router","router_bot"].includes(b.role_type||"")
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
  return {...state,
    bots, skills,
    tasks: state.tasks.filter(t => visible(t.bot_id)),
    sessions: state.sessions.filter(s => visible(s.bot_id)),
    collaborations: state.collaborations?.filter(c => visible(c.from_bot_id) && visible(c.to_bot_id)),
    workers: state.workers.filter(w => visible(w.bot_id)),
    schedules: state.schedules?.filter(s => visible(s.executor_bot_id) && visible(s.creator_bot_id)),
    notifications: state.notifications?.filter(n => n.resource_type !== "bot" || visible(n.resource_id)),
  };
}
