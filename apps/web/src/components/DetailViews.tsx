import { memberDisplayName } from "../api/memberNames";
import { Popover } from "./overlays";
import { DetailHeader } from "./DetailHeader";
export { NodeView } from "./NodeView";
import { useRef, useState } from "react";
import { Trash2, Pencil, MoreHorizontal, Link2 } from "lucide-react";
import {
  type Skill,
  type SkillScope,
  type Workspace,
} from "../api/models";
import { type Mutate } from "./BotView";
import { Avatar, Field, Markdown, Modal, Section } from "./ui";
import { parseSkillTags } from "../api/skillSearch";
import { api } from "../api";
import { referenceLabel, SkillReferences } from "./SkillReferences";

type SkillViewProps = {
  skill: Skill; state: Workspace; mutate: Mutate; openList: () => void; mode: string;
  notificationEntry?: React.ReactNode; mobile?: boolean; lang?: "zh"|"en";
};

export function SkillView(props: SkillViewProps) {
  return <SkillDetail key={props.skill.skill_id} {...props}/>;
}

// Stable per-label hues, with muted surfaces and theme-aware text colors.
function tagTone(tag: string) {
  let hash = 0;
  for (const char of tag) hash = (hash * 31 + char.codePointAt(0)!) >>> 0;
  return ["violet", "teal", "amber", "gray"][hash % 4];
}

function skillReadingContent(skill: Skill) {
  // The page heading already represents an identical opening Markdown h1.
  // Keep the source unchanged for editing; avoid repeating that title in the reader.
  const heading = /^(?:[ \t]*\r?\n)* {0,3}#[ \t]+([^\r\n]+)(?:\r?\n|$)/.exec(skill.content);
  if (heading && heading[1].replace(/[ \t]+#+[ \t]*$/, "").trim() === skill.name.trim()) {
    return skill.content.slice(heading[0].length).replace(/^(?:[ \t]*\r?\n)+/, "");
  }
  return skill.content;
}

const scopeNames = {
  both: {zh:"派派和设备执行",en:"Pais and device execution"},
  pai: {zh:"派派",en:"Pais"},
  device: {zh:"设备执行",en:"Device execution"},
};
export function SkillScopeField({lang,value="both",onChange}:{lang:"zh"|"en";value?:SkillScope;onChange:(scope:SkillScope)=>void}) {
  return <Field label={lang==="zh"?"适用范围":"Scope"}>
    <select name="scope" value={value} onChange={e=>onChange(e.target.value as SkillScope)}>
      {Object.entries(scopeNames).map(([id,label])=><option key={id} value={id}>{label[lang]}</option>)}
    </select>
  </Field>;
}

function SkillDetail({
  skill, state, mutate, openList, mode, notificationEntry, mobile = false, lang = "zh",
}: SkillViewProps) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(skill);
  const [scope, setScope] = useState<SkillScope>();
  const [tagDraft, setTagDraft] = useState("");
  const [menuOpen, setMenuOpen] = useState(false);
  const menuAnchor = useRef<HTMLButtonElement>(null);
  const [confirm, setConfirm] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const attached = state.bots.filter(b => b.skill_ids.includes(skill.skill_id));
  const tags = parseSkillTags((skill.tags || []).join(","));
  const readingContent = skillReadingContent(skill);
  const resetDraft = () => {
    setDraft(skill);
    setScope(undefined);
    setTagDraft((skill.tags || []).join(", "));
  };
  const startEditing = () => {
    setMenuOpen(false);
    resetDraft();
    setEditing(true);
  };
  const cancelEditing = () => {
    resetDraft();
    setEditing(false);
  };

  return (
    <div className={"detail-view skill-detail" + (editing ? " skill-editing" : "")}>
      {mobile && <DetailHeader title={t("技能","Skills")} openList={openList} notificationEntry={notificationEntry}/>}
      <div className="detail-scroll">
        <div className="detail-inner">
          <div className="detail-title-row skill-title-row">
            <h1>{skill.name}</h1>
            {!editing && <div className="node-title-actions skill-title-actions">
              <button type="button" ref={menuAnchor} className="icon-button node-more" aria-label={t("技能更多操作","More skill actions")} title={t("更多","More")} aria-expanded={menuOpen} aria-haspopup="true" onClick={()=>setMenuOpen(v=>!v)}><MoreHorizontal size={18}/></button>
              {menuOpen && <Popover anchor={menuAnchor} label={t("技能操作","Skill actions")} close={()=>setMenuOpen(false)} className="agent-menu node-menu skill-menu" placement="below">
                <button type="button" onClick={startEditing}><Pencil size={16}/>{t("编辑","Edit")}</button>
                <div className="node-menu-divider"/>
                <button type="button" className="danger" onClick={()=>{setMenuOpen(false);menuAnchor.current?.focus();setConfirm(true);}}><Trash2 size={16}/>{t("删除","Delete")}</button>
              </Popover>}
            </div>}
          </div>
          {editing ? (
            <form className="skill-edit-form" onSubmit={async e => {
              e.preventDefault();
              if (saving) return;
              setSaving(true);
              try {
                if (await mutate({type:"skill.save",skill:{...draft,scope:scope??skill.scope,tags:parseSkillTags(tagDraft),recommended_roles:skill.recommended_roles,source_ref:draft.source_type==="link"?draft.source_ref.trim():""}})) setEditing(false);
              } finally {setSaving(false);}
            }}>
              <div className="skill-edit-scroll">
                <fieldset className="question-choices" disabled={saving}>
                  <Section title={t("技能信息","Skill information")}>
                    <Field label={t("技能名称","Name")}><input autoFocus required value={draft.name} onChange={e=>setDraft({...draft,name:e.target.value})}/></Field>
                    {mode!=="remote" && <Field label={t("版本","Version")}><input required value={draft.version} onChange={e=>setDraft({...draft,version:e.target.value})}/></Field>}
                    <Field label={t("简介","Description")}><textarea rows={2} value={draft.description} onChange={e=>setDraft({...draft,description:e.target.value})}/></Field>
                    <SkillScopeField lang={lang} value={scope??skill.scope} onChange={setScope}/>
                    <Field label={t("标签（逗号分隔）","Tags (comma separated)")}><input value={tagDraft} onChange={e=>setTagDraft(e.target.value)}/></Field>
                  </Section>
                  <Section title={t("技能内容","Skill content")}>
                    <SkillMode lang={lang} value={draft.source_type} onChange={source_type=>setDraft({...draft,source_type})}/>
                    {draft.source_type==="link"?<Field label={t("来源链接","Source URL")}><input required type="url" pattern="https://.*" placeholder="https://…" value={draft.source_ref} onChange={e=>setDraft({...draft,source_ref:e.target.value})}/></Field>:<textarea className="code-editor" rows={11} aria-label={t("技能正文","Skill content")} required value={draft.content} onChange={e=>setDraft({...draft,content:e.target.value})}/>}
                  </Section>
                </fieldset>
              </div>
              <footer className="skill-edit-actions actions justify-end">
                <button type="button" className="secondary ghost" disabled={saving} onClick={cancelEditing}>{t("取消","Cancel")}</button>
                <button className="primary" disabled={saving}>{saving?t("保存中…","Saving…"):t("保存","Save")}</button>
              </footer>
            </form>
          ) : <>
            {!!tags.length && <div className="skill-tags" aria-label={t("标签","Tags")}>{tags.map(tag=><span key={tag} className="skill-tag" data-tone={tagTone(tag)}>{tag}</span>)}</div>}
            <p className="muted small">{t("适用范围：","Scope: ")}{scopeNames[skill.scope??"both"][lang]}</p>
            {!!skill.description.trim() && <p className="skill-description">{skill.description}</p>}
            {skill.source_type==="link" && /^https:\/\//i.test(skill.source_ref) && <a className="skill-source" href={skill.source_ref} target="_blank" rel="noreferrer"><Link2 size={15}/><span>{skill.source_ref}</span></a>}
            {readingContent && <article className="skill-document"><Markdown content={readingContent} readOnly lang={lang}/></article>}
            {!!(skill.reference_count || skill.references?.length) && <Section title={referenceLabel(skill.reference_count ?? skill.references?.length ?? 0, lang)}>
              <SkillReferences references={skill.references} lang={lang} skillId={skill.skill_id} loadContent={api.skillReferenceContent}/>
            </Section>}
            <Section title={t("使用此技能的派派","Pais using this skill")}>
              {attached.length ? attached.map(b=><div className="member-row" key={b.bot_id}><Avatar bot={b}/><div><strong>{memberDisplayName(b,lang)}</strong><small>{b.summary}</small></div></div>) : <p className="section-empty">{t("暂无关联派派","No linked Pais")}</p>}
            </Section>
          </>}
          {confirm && <Modal title={t("删除技能？","Delete skill?")} closeLabel={t("关闭","Close")} close={()=>setConfirm(false)} dismissible={!deleting}
            footer={<><button className="secondary ghost" disabled={deleting} onClick={()=>setConfirm(false)}>{t("取消","Cancel")}</button><button className="danger" disabled={deleting} onClick={async()=>{
              setDeleting(true);
              try {if (await mutate({type:"skill.delete",skill_id:skill.skill_id})) setConfirm(false);}
              finally {setDeleting(false);}
            }}>{deleting?t("删除中…","Deleting…"):t("确认删除","Delete skill")}</button></>}>
            <p>{t(`删除「${skill.name}」将解除所有派派关联。正在执行的任务不会被中断。`, `Deleting “${skill.name}” removes all Pai links. Running tasks will not be interrupted.`)}</p>
            {!!attached.length && <><div className="notice amber-notice">{t("受影响派派","Affected Pais")}（{attached.length}）</div>{attached.map(b=><div className="member-row" key={b.bot_id}><Avatar bot={b}/><strong>{memberDisplayName(b,lang)}</strong></div>)}</>}
          </Modal>}
        </div>
      </div>
    </div>
  );
}
export function SkillMode({value,onChange,lang="zh"}:{value:"manual"|"link";onChange:(mode:"manual"|"link")=>void;lang?:"zh"|"en"}) {
  return <div className="group-modes" aria-label={lang==="zh"?"技能编辑方式":"Skill editing mode"}>{([["manual","正文编辑","Write Markdown"],["link","链接导入","Import link"]] as const).map(([id,zh,en])=><button key={id} type="button" aria-pressed={value===id} className={value===id?"active":""} onClick={()=>{if(value!==id)onChange(id);}}>{lang==="zh"?zh:en}</button>)}</div>;
}
