import { useState } from "react";
import type { Bot, Skill } from "../api/models";
import { matchesSkillQuery } from "../api/skillSearch";
import { Modal } from "./ui";

export function sameSkillSet(a: string[], b: string[]) {
  const ids = new Set(a);
  return ids.size === new Set(b).size && b.every(id => ids.has(id));
}

export function MemberSkillsDialog({ bot, skills, lang, close, save }: {
  bot: Bot;
  skills: Skill[];
  lang: "zh" | "en";
  close: () => void;
  save: (ids: string[]) => Promise<boolean>;
}) {
  const zh = lang === "zh";
  const visible = skills.filter(skill => skill.builtin !== true);
  const visibleIds = new Set(visible.map(skill=>skill.skill_id));
  const [selected, setSelected] = useState(() => new Set(bot.skill_ids.filter(id=>visibleIds.has(id))));
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const results = visible.filter(skill => matchesSkillQuery(skill, query));

  async function submit() {
    if (busy) return;
    const ids = [...selected].filter(id=>visibleIds.has(id));
    if (sameSkillSet(ids, bot.skill_ids.filter(id=>visibleIds.has(id)))) { close(); return; }
    setBusy(true); setError(false);
    try {
      if (await save(ids)) close();
      else setError(true);
    } finally { setBusy(false); }
  }

  return <Modal className="skill-picker-modal" title={zh ? "添加技能" : "Add skills"} closeLabel={zh ? "关闭" : "Close"} close={close} dismissible={!busy}
    footer={<button type="button" className="primary" disabled={busy} onClick={() => void submit()}>{zh ? "保存" : "Save"}</button>}>
    <input type="search" aria-label={zh ? "搜索技能" : "Search skills"} placeholder={zh ? "搜索技能名称、简介或标签" : "Search by name, description, or tag"} value={query} onChange={e => setQuery(e.target.value)} />
    <div className="skill-picker-list" role="group" aria-label={zh ? "可添加技能" : "Available skills"}>
      {results.map(skill => <label key={skill.skill_id} className="skill-picker-option">
        <input type="checkbox" aria-label={skill.name} checked={selected.has(skill.skill_id)} disabled={busy} onChange={e => {
          const checked = e.target.checked;
          setSelected(previous => { const next = new Set(previous); if (checked) next.add(skill.skill_id); else next.delete(skill.skill_id); return next; });
        }} />
        <span><strong>{skill.name}</strong>{skill.description && <small>{skill.description}</small>}</span>
      </label>)}
      {!results.length && <p className="section-empty">{zh ? "未找到匹配的技能" : "No matching skills"}</p>}
    </div>
    {error && <p className="member-save-error" role="alert">{zh ? "保存失败，请重试。" : "Could not save. Try again."}</p>}
  </Modal>;
}
