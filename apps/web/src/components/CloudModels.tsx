import { useToast } from "./Toast";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { AlertTriangle, Cloud, MessageSquare, Plus, Terminal } from "lucide-react";
import {
  cloudEngineNames, cloudErrorCode, isCloudConflict, modelSelection, recommendedCloudSelection, signedInCloudAgents, validCloudSelection,
  type CloudAgent, type CloudAgentsApi, type CloudCatalog, type CloudEngine, type CloudRole, type CloudSetup, type PersonalCloudSelection,
} from "../api/cloudAgents";
import { thinkingLabel } from "../api/agentModels";
import type { Lang, ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
import { CloudLogin, cloudError, cloudText } from "./CloudLogin";
import { DialogActions } from "./overlays";
import { Field, Modal, Section } from "./ui";
import "./cloud-models.css";
import "./cloud-onboarding.css";

export type CloudProjectionChange = (catalog: CloudCatalog, reason: "preferences" | "onboarding" | "login" | "removed") => void;
export type CloudPanelProps = {
  client: CloudAgentsApi;
  lang: Lang;
  revision: number;
  setup: CloudSetup;
  offline?: boolean;
  onProjection: CloudProjectionChange;
  onModeChange: () => void;
};

function useCloudCatalog({client,setup,revision,offline,lang,onModeChange}: CloudPanelProps) {
  const [catalog,setCatalog] = useState<CloudCatalog>();
  const [loading,setLoading] = useState(true);
  const [error,setError] = useState("");
  const [generation,reload] = useState(0);
  const target = useRef<CloudEngine | undefined>(undefined);
  const serial = useRef(0);
  const modeChange = useRef(onModeChange);
  modeChange.current = onModeChange;
  function update(next: CloudCatalog) {
    serial.current++; // An older read cannot overwrite a write receipt.
    setCatalog(next); setLoading(false); setError("");
  }
  useEffect(() => {
    const controller = new AbortController();
    const version = ++serial.current;
    const current = () => !controller.signal.aborted && version === serial.current;
    if (!offline) {
      setLoading(true); setError("");
      const engine = target.current;
      target.current = undefined;
      void client.listCloudAgents(controller.signal,engine).then(next => {
        if (!current()) return;
        if (!next.user_managed_models) { modeChange.current(); return; }
        setCatalog(next);
      }).catch(cause => {
        if (!current()) return;
        if (isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) modeChange.current();
        else setError(cloudError(cause,lang));
      }).finally(() => { if (current()) setLoading(false); });
    } else {
      setLoading(false);
      setError(cloudText(lang)("网络暂不可用，请连接后重试。","Reconnect to load agents."));
    }
    return () => controller.abort();
  }, [client,setup,revision,offline,generation,lang]);
  function refreshAgent(engine:CloudEngine) { target.current=engine; reload(value=>value+1); }
  return {catalog,loading,error,update,refreshAgent,refresh:()=>reload(value=>value+1)};
}

export function CloudModelFields({catalog,role,value,lang,disabled,onChange}: {
  catalog: CloudCatalog; role: CloudRole; value: PersonalCloudSelection | null; lang: Lang; disabled?: boolean; onChange: (value: PersonalCloudSelection) => void;
}) {
  const t = cloudText(lang);
  const agents = signedInCloudAgents(catalog);
  const agent = agents.find(item => item.engine === value?.engine);
  const model = agent?.models?.find(item => item.id === value?.model);
  const levels = model?.supported_thinking_levels ?? [];
  return <div className="cloud-model-fields">
    <Field label={t("智能体","Agent")}><select value={agent?.engine ?? ""} disabled={disabled || !agents.some(item=>item.models?.length)} onChange={e=>{
      const next = recommendedCloudSelection(catalog,role,e.target.value as CloudEngine);
      if (next) onChange(next);
    }}>
      {!agent && <option value="" disabled>{t("选择智能体","Select an agent")}</option>}
      {agents.map(item=><option key={item.engine} value={item.engine} disabled={!item.models?.length}>{item.name}</option>)}
    </select></Field>
    <Field label={t("模型","Model")}><select value={model?.id ?? ""} disabled={disabled || !agent?.models?.length} onChange={e=>{
      const next = agent?.models.find(item=>item.id===e.target.value);
      if (agent && next) onChange(modelSelection(agent,next));
    }}>
      {!model && <option value="" disabled>{t("无可用模型","No models available")}</option>}
      {agent?.models?.map(item=><option key={item.id} value={item.id}>{item.name || item.id}</option>)}
    </select></Field>
    {!!levels.length && agent && model && <Field label={t("思考强度","Thinking level")}><select value={value?.thinking ?? ""} disabled={disabled} onChange={e=>onChange(modelSelection(agent,model,e.target.value))}>
      {levels.map(level=><option value={level} key={level}>{thinkingLabel(level,lang)}</option>)}
    </select></Field>}
  </div>;
}

function roleTitle(role: CloudRole, lang: Lang) {
  const t = cloudText(lang);
  return role === "chat" ? t("对话模型","Chat model") : t("执行模型","Execution model");
}
function ModelTitle({role,lang}: {role: CloudRole; lang: Lang}) {
  const Icon = role === "chat" ? MessageSquare : Cloud;
  const t = cloudText(lang);
  return <legend><Icon size={15}/>{roleTitle(role,lang)}<span>{role === "chat" ? t("派派对话","Pai conversations") : t("云电脑执行","Cloud Computer tasks")}</span></legend>;
}

export function CloudModelReadOnly({setup,lang}: Pick<CloudPanelProps,"setup"|"lang">) {
  const t = cloudText(lang);
  return <Section title={t("模型","Models")} action={<span className="cloud-help">{t("平台统一配置","Managed by the platform")}</span>}>
    <dl className="cloud-readonly">
      {(["chat","exec"] as const).map(role=>{
        const selection = role === "chat" ? setup.chat_selection : setup.exec_selection;
        return <div key={role}><dt>{roleTitle(role,lang)}</dt><dd>{selection ? [cloudEngineNames[selection.engine],selection.model].filter(Boolean).join(" · ") : t("暂不可用","Unavailable")}</dd></div>;
      })}
    </dl>
  </Section>;
}

export function CloudOnboarding(props: CloudPanelProps & {theme: ResolvedTheme; chrome?: React.ReactNode; onDefer?: () => void; onSignOut: () => void}) {
  const {client,lang,offline,onProjection,onModeChange} = props;
  const t = cloudText(lang);
  const {catalog,loading,error,update,refresh,refreshAgent} = useCloudCatalog(props);
  const [step,setStep] = useState(1);
  const [freshEngine,setFreshEngine] = useState<CloudEngine>();
  const [chat,setChat] = useState<PersonalCloudSelection | null>(null);
  const [exec,setExec] = useState<PersonalCloudSelection | null>(null);
  const [loginActive,setLoginActive] = useState(false);
  const {show} = useToast();
  const [busy,setBusy] = useState(false);
  const submitting = useRef(false);
  const alive = useRef(false);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  useEffect(() => { heading.current?.focus({preventScroll:true}); }, [step]);
  const usable = catalog && signedInCloudAgents(catalog).some(agent=>agent.models?.length);
  const selected = (role: CloudRole) => catalog ? validCloudSelection(catalog,role === "chat" ? chat : exec) ??
    (freshEngine && recommendedCloudSelection(catalog,role,freshEngine)) ?? recommendedCloudSelection(catalog,role) : null;
  const chatModel = selected("chat");
  const execModel = selected("exec");
  function next() {
    setStep(step+1);
    if (step === 1) { setChat(chatModel); setExec(execModel); }
  }
  async function save() {
    if (submitting.current || !chatModel || !execModel || offline) return;
    submitting.current = true; setBusy(true);
    try {
      const next = await client.updateCloudPreferences({chat:chatModel,exec:execModel,complete_onboarding:true});
      if (!alive.current) return;
      if (!next.user_managed_models) { onModeChange(); return; }
      update(next);
      if (next.setup_required) {
        show(t("云电脑还未就绪，请重新检查智能体和模型。","Cloud Computer isn’t ready. Check your agents and models."), {tone:"error"});
        return;
      }
      onProjection(next,"onboarding");
    } catch (cause) {
      if (!alive.current) return;
      if (isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) onModeChange();
      else {
        show(cloudError(cause,lang), {tone:"error"});
        if (cloudErrorCode(cause) === "INVALID_CLOUD_SELECTION") refresh();
      }
    } finally { submitting.current = false; if (alive.current) setBusy(false); }
  }
  return <div className="cloud-onboarding" data-appearance={props.theme} data-auth-state="signed-in">
    {props.chrome}
    <main className="cloud-wizard">
      <AppIcon theme={props.theme}/>
      <h1 tabIndex={-1} ref={heading}>{step===1?t("登录你要使用的智能体","Sign in to the agent you want to use"):step===2?t("选择对话模型","Choose a chat model"):t("选择执行模型","Choose an execution model")}</h1>
      <p className="cloud-wizard-intro">{step===1?t("与派派对话或者云端执行任务时使用","Used for chatting with Pai and running cloud tasks."):step===2?
        t("对话建议选响应快、性价比均衡的模型，后续随时可在云电脑页修改。","Choose a fast, cost-effective model for chat. You can change it anytime in Cloud Computer."):
        t("执行工作建议选能力更强的旗舰模型，写代码与长链路任务更稳妥。","Choose a powerful flagship model for more reliable coding and multi-step tasks.")}</p>
      {step===1 ? <CloudLogin mode="onboarding" client={client} lang={lang} catalog={catalog} catalogLoading={loading} catalogError={error} disabled={offline}
        onRefresh={refresh} onModeChange={onModeChange} onActiveChange={setLoginActive}
        onComplete={(engine,nextCatalog)=>{
          setFreshEngine(engine); setChat(null); setExec(null);
          if (nextCatalog?.user_managed_models) {update(nextCatalog);onProjection(nextCatalog,"login");}
          else if (nextCatalog) onModeChange();
          else refresh();
        }}/>
      : catalog && <div className="cloud-wizard-fields"><CloudModelFields catalog={catalog} role={step===2?"chat":"exec"} value={step===2?chatModel:execModel} lang={lang} disabled={busy||offline||loading} onChange={step===2?setChat:setExec}/></div>}
      {catalog && !usable && !error && signedInCloudAgents(catalog).length > 0 && <div className="cloud-catalog-feedback">
        <p className="cloud-help" role="status">{t("已登录的智能体未提供可用模型。","The signed-in agents have no available models.")}</p>
        {signedInCloudAgents(catalog).map(agent=><button key={agent.engine} type="button" className="secondary" disabled={offline||loading||loginActive} onClick={()=>refreshAgent(agent.engine)}>{t(`刷新 ${agent.name}`,`Refresh ${agent.name}`)}</button>)}
      </div>}
      {step>1 && error && <div className="cloud-catalog-feedback"><p className="cloud-error" role="alert">{error}</p>
        <button type="button" className="secondary" disabled={offline||loading} onClick={refresh}>{t("刷新","Refresh")}</button>
      </div>}
      <div className="cloud-wizard-footer">
        {step===1 ? <button type="button" className="secondary" disabled={busy||loginActive} onClick={props.onSignOut}>{t("退出登录","Sign out")}</button>
          : <button type="button" className="secondary" disabled={busy} onClick={()=>{setStep(step-1);}}>{t("上一步","Back")}</button>}
        {step<3 ? <button type="button" className="primary" disabled={offline||loading||Boolean(error)||!usable||loginActive||!chatModel} onClick={next}>{t("下一步","Next")}</button>
          : <button type="button" className="primary" disabled={offline||loading||Boolean(error)||busy||!chatModel||!execModel} onClick={()=>void save()}>{busy?t("正在保存…","Saving…"):t("开始使用","Get Started")}</button>}
      </div>
      {step===1 && props.onDefer && <button type="button" className="cloud-wizard-defer" disabled={loginActive} onClick={props.onDefer}>{t("进入工作台","Go to workspace")}</button>}
    </main>
  </div>;
}

export function CloudModelSettings(props: CloudPanelProps & {onConfigure: () => void}) {
  const {client,lang,offline,onProjection,onModeChange} = props;
  const t = cloudText(lang);
  const {catalog,loading,error,update,refresh,refreshAgent} = useCloudCatalog(props);
  const [add,setAdd] = useState(false);
  const [remove,setRemove] = useState<{agent: CloudAgent; last: boolean}>();
  const [confirmation,setConfirmation] = useState("");
  const [busy,setBusy] = useState(false);
  const {show} = useToast();
  const [draft,setDraft] = useState<Partial<Record<CloudRole,PersonalCloudSelection>>>();
  const inFlight = useRef(false);
  const alive = useRef(false);
  useLayoutEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const agents = signedInCloudAgents(catalog);
  const chat = draft?.chat ?? (catalog ? validCloudSelection(catalog,catalog.chat_selection) : null);
  const exec = draft?.exec ?? (catalog ? validCloudSelection(catalog,catalog.exec_selection) : null);
  const disabled = offline || busy || loading || Boolean(error);
  const phrase = t(`移除 ${remove?.agent.name ?? ""}`,`Remove ${remove?.agent.name ?? ""}`);
  const notReady = catalog?.setup_required ?? props.setup.setup_required;
  function closeRemove() { setRemove(undefined);setConfirmation("");}
  async function save(role: CloudRole, value: PersonalCloudSelection) {
    const next = {chat:role === "chat" ? value : chat,exec:role === "exec" ? value : exec};
    if (disabled || inFlight.current) return;
    if (!next.chat || !next.exec) {
      // A removed model can invalidate both roles. Keep the first choice
      // locally until the user has explicitly chosen the other one.
      setDraft({chat:next.chat??undefined,exec:next.exec??undefined});
      return;
    }
    const selections = {chat:next.chat,exec:next.exec};
    inFlight.current = true; setDraft(selections); setBusy(true);
    try {
      const result = await client.updateCloudPreferences(selections);
      if (!alive.current) return;
      if (!result.user_managed_models) { onModeChange(); return; }
      update(result); onProjection(result,"preferences");
      show(t("模型已保存","Model saved"), {tone:"success"});
    } catch (cause) {
      if (!alive.current) return;
      if (isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) onModeChange();
      else {
        show(cloudError(cause,lang), {tone:"error"});
        if (cloudErrorCode(cause) === "INVALID_CLOUD_SELECTION") refresh();
      }
    } finally { inFlight.current = false; if (alive.current) { setBusy(false);setDraft(undefined); } }
  }
  async function deleteAgent() {
    if (!remove || offline || inFlight.current || (remove.last && confirmation !== phrase)) return;
    inFlight.current = true; setBusy(true);
    try {
      const result = await client.deleteCloudAgent(remove.agent.engine, remove.last || undefined);
      if (!alive.current) return;
      if (!result.user_managed_models) { onModeChange(); return; }
      setDraft(undefined); update(result); closeRemove(); onProjection(result,"removed");
      show(t("已移除智能体","Agent removed"), {tone:"success"});
    } catch (cause) {
      if (!alive.current) return;
      if (isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) onModeChange();
      else if (isCloudConflict(cause,"LAST_CLOUD_AGENT_CONFIRM_REQUIRED")) {
        setRemove({...remove,last:true}); setConfirmation("");
      } else {
        show(cloudError(cause,lang), {tone:"error"});
        if (cloudErrorCode(cause) === "CLOUD_AGENT_NOT_FOUND") refresh();
      }
    } finally { inFlight.current = false; if (alive.current) setBusy(false); }
  }
  return <>
    {notReady ? <Section title={t("模型","Models")}><div className="cloud-unavailable">
      <p>{t("对话和云电脑执行暂不可用。","Chat and Cloud Computer tasks are unavailable.")}</p>
      <button type="button" className="primary" disabled={offline} onClick={props.onConfigure}>{t("立即配置","Set up now")}</button>
    </div></Section> : catalog ? <div className="cloud-model-cards">
      <fieldset className="cloud-model-card"><ModelTitle role="chat" lang={lang}/><CloudModelFields catalog={catalog} role="chat" value={chat} lang={lang} disabled={disabled} onChange={value=>void save("chat",value)}/></fieldset>
      <fieldset className="cloud-model-card"><ModelTitle role="exec" lang={lang}/><CloudModelFields catalog={catalog} role="exec" value={exec} lang={lang} disabled={disabled} onChange={value=>void save("exec",value)}/></fieldset>
    </div> : null}
    <Section title={t("已登录智能体","Signed-in agents")} action={!notReady && <button type="button" className="secondary cloud-add" disabled={disabled} onClick={()=>{setAdd(true);}}><Plus size={15}/>{t("添加智能体","Add agent")}</button>}>
      {agents.length > 0 ? <ul className="cloud-agent-list cloud-signed-in-list">{agents.map(agent=><li key={agent.engine}>
        <Terminal size={16} aria-hidden="true"/>
        <div className="cloud-agent-name"><strong title={agent.name}>{agent.name}</strong><small>{[agent.version,t(`${agent.models?.length ?? 0} 个模型`,agent.models?.length===1?"1 model":`${agent.models?.length ?? 0} models`)].filter(Boolean).join(" · ")}</small></div>
        <button type="button" className="secondary ghost" disabled={disabled} aria-label={t(`刷新 ${agent.name}`,`Refresh ${agent.name}`)} onClick={()=>refreshAgent(agent.engine)}>{t("刷新","Refresh")}</button>
        <button type="button" className="secondary ghost" disabled={disabled} aria-label={t(`移除 ${agent.name}`,`Remove ${agent.name}`)} onClick={()=>{setRemove({agent,last:agents.length===1});}}>{t("移除","Remove")}</button>
      </li>)}</ul> : !error && <p className="cloud-help" role="status">{loading?t("正在加载智能体…","Loading agents…"):t("暂无已登录的智能体。","No agents signed in.")}</p>}
      {error && !add && <div className="cloud-unavailable"><p className="cloud-error" role="alert">{error}</p><button type="button" className="secondary" disabled={offline} onClick={refresh}>{t("刷新","Refresh")}</button></div>}
    </Section>
    {add && <Modal className="cloud-modal" title={t("添加智能体","Add agent")} close={()=>setAdd(false)} closeLabel={t("关闭","Close")}>
      <CloudLogin mode="add" client={client} lang={lang} catalog={catalog} catalogLoading={loading} catalogError={error} disabled={offline}
        onRefresh={refresh} onModeChange={onModeChange} onComplete={(_,next)=>{
          if (next && !next.user_managed_models) { onModeChange(); return; }
          if (next) { update(next);onProjection(next,"login"); } else refresh();
          setAdd(false); show(t("智能体已登录","Agent signed in"), {tone:"success"});
        }}/>
    </Modal>}
    {remove && <Modal className="cloud-modal" title={remove.last ? t("移除最后一个智能体？","Remove the last agent?") : t(`移除 ${remove.agent.name}？`,`Remove ${remove.agent.name}?`)}
      close={closeRemove} closeLabel={t("关闭","Close")} dismissible={!busy}>
      {remove.last && <div className="cloud-danger">
        <p><AlertTriangle size={17}/>{t("删除最后一个智能体后，派派对话和云端执行功能将暂时不可用，需要重新登录智能体才能恢复使用。","Removing the last agent makes Pai conversations and cloud tasks unavailable until you sign in to an agent again.")}</p>
        <Field label={t(`输入“${phrase}”以确认`,`Type “${phrase}” to confirm`)}><input type="text" autoComplete="off" spellCheck={false} value={confirmation} disabled={busy} onChange={event=>setConfirmation(event.target.value)}/></Field>
      </div>}
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={closeRemove}>{t("取消","Cancel")}</button>
        <button type="button" className={remove.last?"danger":"primary"} disabled={offline||busy||(remove.last&&confirmation!==phrase)} onClick={()=>void deleteAgent()}>{busy?t("正在移除…","Removing…"):t("确认移除","Remove agent")}</button></DialogActions>
    </Modal>}
  </>;
}
