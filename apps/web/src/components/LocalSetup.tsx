import { useState } from "react";
import { Monitor } from "lucide-react";
import type { Workspace } from "../api/models";
import { deviceEngineNames } from "../api/agentModels";
import type { Mutate } from "./BotView";
import { AgentHelp } from "./AgentHelp";
import { useToolbox } from "./useDesktopInstalls";
import { ManagedCLI, useAgentLogin } from "./ManagedCLI";
import { DialogActions, Modal } from "./overlays";
import { Section } from "./ui";
import { WorkingFoldersPanel } from "./WorkingFoldersPanel";

export function LocalSetup({state, lang, mutate, close}: {
  state:Workspace; lang:"zh"|"en"; mutate:Mutate; close:()=>void;
}) {
  const [view,setView] = useState<"hint"|"open"|"closed">("hint");
  const t = (zh:string,en:string) => lang === "zh" ? zh : en;
  const node = state.nodes.find(n => n.local && n.type === "device" && n.device_type === "desktop" && n.owned && !n.ephemeral);
  const userId = state.account?.user_id;
  const scope = node?.online && !state.offline && userId ? userId + ":" + node.node_id : undefined;
  const {rows,failed,waiting} = useToolbox(node?.supports_agents?node:undefined,userId,!!scope && view==="open");
  const {signIn,dialog}=useAgentLogin(node,userId,lang,!!scope);
  const [granted,setGranted] = useState<string>();
  if (granted && granted !== scope) setGranted(undefined);
  const enabled = node?.agents.filter(a => a.enabled && rows?.some(row => row.engine === a.kind)).length;
  const agentReady = scope && node && !waiting && !failed && rows?.some(p =>
    (p.status === "ready" || p.status === "update_available") && p.found && p.runnable && p.available && !p.progress &&
    node.agents.some(a => a.kind === p.engine && a.enabled && a.ready && a.runnable && a.auth_status !== "unauthenticated")
  );
  // The workspace can suppress a redundant hint. Only the live panel can confirm setup.
  if (view === "hint" && agentReady && node?.working_folders?.length) setView("closed");
  const ready = agentReady && granted === scope;
  if (view === "closed") return null;
  function dismiss() {
    setView("closed");
    close();
  }
  const title = t("配置本机","Set up this computer");
  return <>
    <div className="setup-hint">
      <Monitor size={21} aria-hidden="true"/>
      <div>
        <strong>{t("让派派使用这台电脑工作","Let Pai work on this computer")}</strong>
        <span>{t("启用智能体并授权工作文件夹，也可稍后在「设备」中设置。","Enable an agent and grant access to work folders. You can also do this later in Devices.")}</span>
      </div>
      <div className="actions">
        <button className="secondary ghost" onClick={dismiss}>{t("稍后再说","Maybe later")}</button>
        <button className="primary" onClick={() => setView("open")}>{title}</button>
      </div>
    </div>
    {view === "open" && <Modal className="local-setup" title={ready ? t("本机已就绪","This computer is ready") : title}
      close={dismiss} closeLabel={t("关闭，稍后再配置","Close setup")}>
      <Section title={t("智能体","Agents")} action={<>
        <AgentHelp lang={lang} local/>
        {node?.online && rows?.length ? <span className="small muted">{enabled ? t(`已启用 ${enabled} 个`,`${enabled} enabled`) : t("请先启用至少一个智能体","Enable at least one agent")}</span> : null}
      </>}>
        {!node ? <p role="status">{t("本机尚未连接","This computer is not connected yet")}</p> :
          !node.online || state.offline ? <p role="status">{t("本机离线，请在设备中检查连接","This computer is offline. Check its connection in Devices.")}</p> :
          waiting && !rows?.length ? null : !rows || failed && !rows.length ? <p role="status">{t("暂未获取智能体状态","Agent status is unavailable")}</p> :
          !rows.length ? <p role="status">{t("暂无可启用的智能体","No agents to enable")}</p> :
          rows.map(row => <ManagedCLI inlineToggle key={node.node_id + row.engine} node={node} row={row} lang={lang} signIn={signIn} disabled={!!state.offline}
            name={row.engine==="custom"?row.engine:deviceEngineNames[row.engine] || row.engine}
            toggle={enabled => mutate({type:"node.agent.enable",node_id:node.node_id,engine:row.engine,enabled})}/>)}
      </Section>
      {scope && userId && <WorkingFoldersPanel key={scope} lang={lang} userId={userId} local embedded folders={node?.working_folders}
        onStateChange={({count,loading}) => setGranted(!loading && count > 0 ? scope : undefined)}/>}
      <DialogActions>
        <button className={ready ? "primary" : "secondary ghost"} onClick={dismiss}>
          {ready ? t("完成","Done") : t("稍后再配置","Set up later")}
        </button>
      </DialogActions>
    </Modal>}
    {dialog}
  </>;
}
