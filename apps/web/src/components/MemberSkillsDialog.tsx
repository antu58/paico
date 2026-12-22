import { useState } from "react";
import type { Bot, Skill, SkillChanges } from "../api/models";
import { visiblePersonalSkills } from "../api/publicWorkspace";
import { matchesSkillQuery } from "../api/skillSearch";
import { Modal } from "./ui";

export function MemberSkillsDialog({ bot, skills, lang, close, save }: {
  bot: Bot;
  skills: Skill[];
  lang: "zh" | "en";
  close: () => void;
  save: (changes: SkillChanges) => Promise<boolean>;
}) {
  const zh = lang === "zh";
  const visible = visiblePersonalSkills(skills);
  const visibleIds = new Set(visible.map(skill=>skill.skill_id));
  const [initial] = useState(() => new Set(Array.isArray(bot.skill_ids) ? bot.skill_ids : []));
  const [selected, setSelected] = useState(initial);
  const [submitted, setSubmitted] = useState(new Set<string>());
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const results = visible.filter(skill => matchesSkillQuery(skill, query));

  async function submit() {
    if (busy) return;
    // A failed batch may have committed some edits. Let the owner undo those too.
    const edits = [...visibleIds].filter(id => submitted.has(id) || selected.has(id) !== initial.has(id));
    if (!edits.length) { close(); return; }
    setSubmitted(new Set(edits));
    setBusy(true);
    try {
      if (await save({add: edits.filter(id => selected.has(id)), remove: edits.filter(id => !selected.has(id))})) close();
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
  </Modal>;
}
