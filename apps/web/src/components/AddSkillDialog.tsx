import { useToast } from "./Toast";
import { RiverEmpty } from "./RiverEmpty";
import { useEffect, useRef, useState } from "react";
import { Box, Check, ChevronDown, ChevronRight, Plus, Search } from "lucide-react";
import { matchesSkillQuery } from "../api/skillSearch";
import { api } from "../api";
import type { RecommendedSkill, Skill, SkillScope } from "../api/models";
import { Field, Markdown, Modal } from "./ui";
import { SkillMode, SkillScopeField } from "./DetailViews";
import { referenceLabel, SkillReferences } from "./SkillReferences";

type Lang = "zh" | "en";
type Catalog = { status: "loading" | "error" } | { status: "ready"; rows: RecommendedSkill[] };

export function AddSkillDialog({ lang, skills, close, create, install }: {
  lang: Lang;
  skills: Skill[];
  close: () => void;
  create: (name: string, link: string, body: string, scope: SkillScope) => Promise<boolean>;
  install: (id: string) => Promise<Skill>;
}) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [tab, setTab] = useState<"recommended" | "custom">("recommended");
  const [busy,setBusy]=useState<string>();
  const [mode, setMode] = useState<"manual" | "link">("manual");
  const [scope, setScope] = useState<SkillScope>("both");
  const [name, setName] = useState("");
  const [link, setLink] = useState("");
  const [body, setBody] = useState("");
  return <Modal className={"add-skill-modal"+(tab==="custom"?" custom-mode":"")} title={t("添加技能","Add skill")} closeLabel={t("关闭","Close")} close={close} dismissible={!busy}
    footer={tab==="custom" ? <>
      <button type="button" className="secondary ghost" disabled={!!busy} onClick={close}>{t("取消","Cancel")}</button>
      <button type="submit" form="custom-skill-form" className="primary" disabled={!!busy||!name.trim()||mode==="link"&&!link.trim()}>{busy?t("创建中…","Creating…"):t("创建","Create")}</button>
    </> : undefined}>
    <div className="tabs add-skill-tabs" role="tablist" aria-label={t("添加方式","Add method")}>
      <button type="button" role="tab" aria-selected={tab==="recommended"} className={tab==="recommended"?"active":""} disabled={!!busy} onClick={()=>setTab("recommended")}>{t("平台推荐","Recommended")}</button>
      <button type="button" role="tab" aria-selected={tab==="custom"} className={tab==="custom"?"active":""} disabled={!!busy} onClick={()=>setTab("custom")}>{t("自定义创建","Create custom")}</button>
    </div>
    {tab==="recommended" ? <RecommendedSkills lang={lang} skills={skills} install={install} onBusy={value=>setBusy(value?"recommended":undefined)}/> : <form id="custom-skill-form" className="custom-skill-form" role="tabpanel" aria-label={t("自定义创建","Create custom")} onSubmit={async e=>{
      e.preventDefault();
      if (busy) return;
      setBusy("custom");
      try {await create(name.trim(),mode==="link"?link.trim():"",mode==="manual"?body:"",scope);}
      finally {setBusy(undefined);}
    }}>
      <Field label={t("名称","Name")}><input required value={name} onChange={e=>setName(e.target.value)} placeholder={t("输入技能名称","Enter skill name")}/></Field>
      <SkillScopeField lang={lang} value={scope} onChange={setScope}/>
      <SkillMode lang={lang} value={mode} onChange={setMode}/>
      {mode==="link" ? <Field label={t("来源链接","Source URL")}><input type="url" required pattern="https://.*" placeholder="https://…" value={link} onChange={e=>setLink(e.target.value)}/></Field> : <Field label={t("正文","Content")}><textarea rows={9} value={body} onChange={e=>setBody(e.target.value)} placeholder={t("# 技能","# Skill")} /></Field>}
    </form>}
  </Modal>;
}

export function RecommendedSkills({lang,skills,install,onBusy}:{lang:Lang;skills:Skill[];install:(id:string)=>Promise<Skill>;onBusy?:(busy:boolean)=>void}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [catalog, setCatalog] = useState<Catalog>({status:"loading"});
  const [retry, setRetry] = useState(0);
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState<string>();
  const [details, setDetails] = useState<Record<string, RecommendedSkill>>({});
  const [detailErrors, setDetailErrors] = useState<Record<string, boolean>>({});
  const {show} = useToast();
  const [busy, setBusy] = useState<string>();
  const installLock = useRef(false);
  const personalSkills = skills.filter(s=>s.builtin!==true);
  const installedRecommendations = new Set(personalSkills.map(s=>s.recommended_skill_id));
  const personalKey = personalSkills.map(s=>s.skill_id).sort().join(",");

  useEffect(() => {
    let active = true;
    // A workspace SSE/storage refresh can change the personal library while
    // this dialog is open. Recheck the installed flags without polling.
    setCatalog(old=>old.status==="ready"?old:{status:"loading"});
    void api.listRecommendedSkills().then(rows => {
      if (active) setCatalog({status:"ready",rows});
    }).catch(() => { if (active) setCatalog(old=>old.status==="ready"?old:{status:"error"}); });
    return () => { active = false; };
  }, [lang, retry, personalKey]);
  useEffect(() => {
    setExpanded(undefined);
    setDetails({});
    setDetailErrors({});
  }, [lang]);

  async function preview(id: string) {
    if (expanded === id) {setExpanded(undefined); return;}
    setExpanded(id);
    setDetailErrors(old=>({...old,[id]:false}));
    if (details[id]) return;
    try {
      const detail = await api.getRecommendedSkill(id);
      setDetails(old => ({...old, [id]:detail}));
    } catch {setDetailErrors(old=>({...old,[id]:true}));}
  }

  async function copy(id: string) {
    if (busy || installLock.current) return;
    installLock.current = true;
    setBusy(id);onBusy?.(true);
    try {
      const skill = await install(id);
      setCatalog(old => old.status === "ready" ? {...old,rows:old.rows.map(row=>row.id===id?{...row,installed:true,installed_skill_id:skill.skill_id}:row)} : old);
    } catch {show(t("添加失败，请重试。","Could not add. Try again."), {tone:"error"});}
    finally {installLock.current = false;setBusy(undefined);onBusy?.(false);}
  }

  const results = catalog.status === "ready" ? catalog.rows.filter(row => matchesSkillQuery(row, query)) : [];
  return <div className="recommended-panel" role="tabpanel" aria-label={t("平台推荐","Recommended")}>
      <div className="recommended-search"><Search size={16}/><input type="search" aria-label={t("搜索推荐技能","Search recommended skills")} placeholder={t("搜索技能名称、简介或标签","Search by name, description, or tag")} value={query} onChange={e=>setQuery(e.target.value)}/></div>
      <div className="recommended-list">
        {catalog.status==="loading" && <p className="recommended-empty muted" role="status">{t("正在加载…","Loading…")}</p>}
        {catalog.status==="error" && <div className="recommended-empty"><p role="alert">{t("暂时无法加载推荐技能","Could not load recommended skills")}</p><button type="button" className="secondary" onClick={()=>setRetry(n=>n+1)}>{t("重试","Retry")}</button></div>}
        {catalog.status==="ready" && !results.length && <RiverEmpty scene={query.trim()?"drift":"lookout"}
          title={query.trim()?t("未找到匹配的技能","No matching skills"):t("暂无推荐技能","No recommendations")}/>}
        {results.map(row => {
          const installed = row.installed || installedRecommendations.has(row.id);
          const open = expanded===row.id;
          const detail = details[row.id];
          return <article key={row.id} className="recommended-row">
            <div className="recommended-row-main">
              <span className="skill-icon"><Box size={19}/></span>
              <div className="recommended-row-info">
                <button type="button" className="recommended-name" aria-expanded={open} onClick={()=>void preview(row.id)}>{row.name}{open?<ChevronDown size={14}/>:<ChevronRight size={14}/>}</button>
                <p>{row.description}</p>
                <div className="recommended-metadata">{(row.tags||[]).map(tag=><span key={tag} className="recommended-tag">{tag}</span>)}{row.reference_count>0&&<span>{referenceLabel(row.reference_count,lang)}</span>}</div>
              </div>
              {installed ? <span className="recommended-installed"><Check size={14}/>{t("已添加","Added")}</span> : <button type="button" className="secondary recommended-add" aria-label={t(`添加 ${row.name}`,`Add ${row.name}`)} disabled={!!busy} onClick={()=>void copy(row.id)}><Plus size={14}/>{busy===row.id?t("添加中…","Adding…"):t("添加","Add")}</button>}
            </div>
            {open&&<div className="recommended-preview">
              {detail ? <><Markdown lang={lang} content={detail.content||""}/>{!!detail.references?.length && <SkillReferences lang={lang} references={detail.references}/>}</> : detailErrors[row.id] ? <p role="alert" className="danger-text">{t("无法加载正文，请重新打开预览。","Could not load content. Reopen the preview to retry.")}</p> : <p className="muted" role="status">{t("正在加载正文…","Loading content…")}</p>}
            </div>}
          </article>;
        })}
      </div>
    </div>;
}
