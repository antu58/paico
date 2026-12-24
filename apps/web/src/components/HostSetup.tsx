import { HostActionRow, HostExtension, type HostExtensions } from "./HostExtensions";
import { useEffect, useState, type ReactNode } from "react";
import { ServiceMark, serviceMark } from "./ServiceMark";
import { ChevronLeft, Bot, Laptop, Server } from "lucide-react";
import { deviceEngineNames } from "../api/agentModels";
import type { AgentKind, Node } from "../api/models";
import type { Lang } from "../preferences";
import { TerminalSession } from "./NodeActions";
import { ManagedCLI } from "./ManagedCLI";
import { Modal } from "./overlays";
import { useToolbox } from "./useDesktopInstalls";
import "./host-setup.css";

type Setup = { lang: Lang; close: () => void };

function Step({lang, title, close, back, children, login}: Setup & {
  login?: boolean;
  title: string; back?:()=>void; children: ReactNode;
}) {
  const zh=lang==="zh";
  return <Modal className="host-onboarding" title={title} close={close} closeLabel={zh?"关闭":"Close"}
    explicitClose={login} cancel={back} back={!login && back && <button autoFocus className="icon-button" aria-label={zh?"返回":"Back"} onClick={back}><ChevronLeft size={18}/></button>}
    footer={!login && <button className="secondary ghost" onClick={close}>{zh?"暂不":"Not now"}</button>}>
    <section className="host-step">{children}</section>
  </Modal>;
}

export function HostGuide({lang,close,extensions}: Setup & {extensions?: HostExtensions}) {
  const [guide, setGuide] = useState<"desktop" | "server">();
  const zh = lang === "zh";
  const server = guide === "server";
  const title = guide ? server ? (zh ? "接入自建 Server" : "Connect a self-hosted Server") :
    (zh ? "接入自己的电脑" : "Connect your computer") : (zh?"添加设备":"Add device");
  return <Step lang={lang} title={title} close={close} back={guide?()=>setGuide(undefined):undefined}>
    {guide ?
      <ol>
        {server ? <>
          <li>{zh ? "在 Linux、Mac 或 Windows 上安装派派协作 Server 套件。" : "Install PaiCo Server on Linux, Mac or Windows."}</li>
          <li>{zh ? "在终端登录同一账号，固定设备 ID 和专用数据目录。" : "Sign in to the same account in the terminal. Keep the device ID and dedicated data directory stable."}</li>
          <li>{zh ? "用本机配置启动并保持运行" : "Start with your local configuration and keep it running"} <code>node-runner -config {zh ? "<配置路径>" : "<config path>"}</code></li>
          <li>{zh ? "如需工作文件夹，请在服务器本机授权。" : "Grant optional folder access on the server itself."}</li>
          <li>{zh ? "在那台设备上安装、登录并启用支持对话的智能体。" : "Install, sign in and enable a chat-capable agent on that device."}</li>
        </> : <>
          <li>{zh ? "在派派协作官网下载并打开 Mac 或 Windows 桌面端。" : "Download and open the Mac or Windows app from the PaiCo website."}
            <a className="text-button" href="/download" target="_blank" rel="noreferrer">{zh ? "打开官网下载页" : "Open download page"}</a>
          </li>
          <li>{zh ? "登录同一个派派协作账号，电脑会自动接入。打开内置工具箱。" : "Sign in to the same PaiCo account to connect automatically. Open the built-in toolbox."}</li>
          <li>{zh ? "启用支持对话的智能体并登录。" : "Enable a chat-capable agent and sign in to it."}</li>
        </>}
      </ol>
    : <>
      <p>{zh ? "接入一台设备，就能在这里与派派对话。" : "Connect a device to chat with Pai here."}</p>
      <div className="host-options">
        <HostActionRow icon={Laptop} onClick={() => setGuide("desktop")} title={zh ? "自己的电脑" : "Your computer"}
          subtitle={zh ? "Mac 或 Windows 桌面端" : "Desktop app for Mac or Windows"}/>
        <HostActionRow icon={Server} onClick={() => setGuide("server")} title={zh ? "自建 Server" : "Self-hosted Server"}
          subtitle={zh ? "服务器、NAS 或家用主机" : "Server, NAS or home computer"}/>
        {extensions && <HostExtension extensions={extensions} slot="host.acquire" lang={lang}/>}
      </div>
    </>}
  </Step>;
}

const engineName=(kind:AgentKind)=>kind==="custom"?kind:deviceEngineNames[kind] || kind;
const desktopTitle=(lang:Lang)=>lang==="zh"?"在这台电脑上运行派派":"Run Pai on this computer";

type Startup = {
  status:"starting"|"connecting"|"start_failed"|"retrying";
  retry?:()=>Promise<void>;
};

function StartupStatus({lang,status,retry}: Startup & {lang:Lang}) {
  const zh=lang==="zh";
  const [failed,fail]=useState(false);
  return <>
    <p role="status">{status==="start_failed" ? (zh?"本机设备启动失败":"Couldn’t start the local device") :
      status==="connecting" ? (zh?"本机设备已启动，等待连接":"Local device started. Waiting for connection.") :
      (zh?"正在启动本机设备…":"Starting the local device…")}</p>
    {failed && <p role="alert">{zh?"暂时无法连接，请重试。":"Couldn’t connect. Try again."}</p>}
    {(status==="start_failed" || status==="retrying") && <button className="primary" disabled={status==="retrying"} onClick={()=>{
      fail(false);
      void retry?.().catch(()=>fail(true));
    }}>{status==="retrying" ? (zh?"正在重试…":"Retrying…") : (zh?"重试启动":"Retry startup")}</button>}
  </>;
}

type Toolbox = {node:Node; user:string; enabled:boolean; loginAllowed?:boolean; toggle:(engine:AgentKind, enabled:boolean)=>Promise<boolean>};

export function DesktopHostSetup(props:Setup & (Startup | Toolbox)) {
  const {lang,close}=props;
  const [terminal,setTerminal]=useState<{scope:string; engine:AgentKind}>();
  const back=()=>setTerminal(undefined);
  const scope="node" in props && (props.loginAllowed ?? props.enabled) && props.node.online && props.node.supports_terminal
    ? JSON.stringify([props.user,props.node.node_id,props.node.created_at]) : "";
  const completed="node" in props && props.node.agent_probes?.some(p=>p.engine===terminal?.engine && (p.status==="ready" || p.status==="update_available"));
  const login=!completed && scope && terminal?.scope===scope ? terminal.engine : undefined;
  // Never re-launch a terminal after a lease gap or a replacement registration.
  useEffect(()=>{if(!login)back();},[login]);
  return <Step lang={lang} close={close} login={!!login} title={login ? engineName(login) : desktopTitle(lang)}>
    {"status" in props ? <StartupStatus {...props}/> :
      login ? <TerminalSession node={props.node} login={login} lang={lang} close={back}/> :
      <ToolboxRows {...props} signIn={engine=>setTerminal({scope,engine})}/>}
  </Step>;
}

function ToolboxRows({lang,node,user,toggle,enabled,signIn}:Toolbox & {lang:Lang;signIn:(engine:AgentKind)=>void}) {
  const zh=lang==="zh";
  const local = user && node.owned && node.local && !node.ephemeral && node.supports_agents && node.online;
  const toolbox = useToolbox(local ? node : undefined, user, !!local);
  const [retrying,retry]=useState(false);
  const blocked=!local || !enabled || toolbox.failed || toolbox.waiting;
  return <>
      <p>{zh ? "请在工具箱启用至少一个支持对话的智能体并登录。" : "Enable at least one chat-capable agent in the toolbox and sign in to it."}</p>
      {!!toolbox.rows?.length && <div className="host-options">
        {toolbox.rows.map(row => <ManagedCLI key={JSON.stringify([user,node.node_id,node.created_at,row.engine])}
          row={row} node={node} lang={lang} name={engineName(row.engine)}
          leading={<span className="host-agent-mark" aria-hidden>
            {serviceMark(row.engine) ? <ServiceMark provider={row.engine}/> : <Bot size={20}/>}
          </span>}
          disabled={blocked} signIn={signIn} toggle={enabled => toggle(row.engine, enabled)}/>)}
      </div>}
      {!local ? <p role="status">{zh?"等待连接…":"Waiting for connection…"}</p> :
        toolbox.waiting ? <p role="status">{zh?"正在检查智能体…":"Checking agents…"}</p> :
        (toolbox.failed || !toolbox.rows?.length) && <>
          <p role="status">{zh?"暂未获取智能体状态":"Agent status is unavailable"}</p>
          <button className="secondary" disabled={!enabled || retrying} onClick={async()=>{
            retry(true);
            try {await toolbox.refresh.current();} finally {retry(false);}
          }}>{zh?"重试":"Retry"}</button>
        </>}
  </>;
}
