import {NewPaiAvatar} from "./PaiAvatarDialog";
import {ellaAvatarId} from "../api/avatars";
import {validName} from "../api/hostCommands";
import { HostActionGroup, HostActionRow, HostExtension, type HostExtensions } from "./HostExtensions";
import { useState, type ReactNode } from "react";
import { ServiceMark, serviceMark } from "./ServiceMark";
import { Bot, Laptop, RefreshCw, Server } from "lucide-react";
import { deviceEngineNames } from "../api/agentModels";
import type { AgentKind, Node } from "../api/models";
import type { Lang, ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
import { ManagedCLI } from "./ManagedCLI";
import { Modal } from "./overlays";
import { useToolbox } from "./useDesktopInstalls";
import "./host-setup.css";

type Setup = { lang: Lang; theme: ResolvedTheme };

function Step({theme, title, detail, children}: {
  theme: ResolvedTheme; title: string; detail?: string; children: ReactNode;
}) {
  return <section className="host-step">
    <AppIcon theme={theme}/>
    <h1 aria-live="polite">{title}</h1>
    {detail && <p>{detail}</p>}
    {children}
  </section>;
}

type Refresh = { lang: Lang; refresh: () => Promise<void> };

function RefreshStatus({lang, refresh}: Refresh) {
  const [state, setState] = useState<"busy" | "failed" | "done">();
  const zh = lang === "zh";
  async function check() {
    setState("busy");
    try { await refresh(); setState("done"); }
    catch { setState("failed"); }
  }
  return <div className="host-refresh">
    {state === "failed" && <p role="alert">{zh ? "刷新失败，请检查网络后重试。" : "Couldn’t refresh. Check your connection and try again."}</p>}
    <button className="secondary ghost" aria-live="polite" disabled={state === "busy"} onClick={check}>
      <RefreshCw size={16} aria-hidden/>
      {state === "busy" ? (zh ? "正在刷新…" : "Refreshing…") : state === "done" ? (zh ? "再次刷新" : "Refresh again") : (zh ? "刷新状态" : "Refresh status")}
    </button>
  </div>;
}

type Options = Refresh & {extensions?: HostExtensions; download?: () => void};
function DesktopChoices({lang, refresh, extensions}: Options) {
  return extensions && <HostActionGroup.Provider value={row => <HostOptions lang={lang} refresh={refresh}>{row}</HostOptions>}>
    <HostExtension extensions={extensions} slot="host.acquire" lang={lang}/>
  </HostActionGroup.Provider>;
}

function HostOptions({lang, refresh, children, download}: Options & {children: ReactNode}) {
  const [guide, setGuide] = useState<"desktop" | "server">();
  const zh = lang === "zh";
  const server = guide === "server";
  return <>
    <div className="host-options">
      <HostActionRow icon={Laptop} onClick={() => setGuide("desktop")} title={zh ? "自己的电脑" : "Your computer"}
        subtitle={zh ? "Mac 或 Windows 桌面端" : "Desktop app for Mac or Windows"}/>
      <HostActionRow icon={Server} onClick={() => setGuide("server")} title={zh ? "自建 Server" : "Self-hosted Server"}
        subtitle={zh ? "服务器、NAS 或家用主机" : "Server, NAS or home computer"}/>
      {children}
    </div>
    {guide && <Modal className="host-guide" close={() => setGuide(undefined)} closeLabel={zh ? "关闭" : "Close"}
      title={server ? (zh ? "接入自建 Server" : "Connect a self-hosted Server") : (zh ? "接入自己的电脑" : "Connect your computer")}
      footer={<RefreshStatus lang={lang} refresh={refresh}/>}>
      <ol>
        {server ? <>
          <li>{zh ? "在 Linux、Mac 或 Windows 上安装派派协作 Server 套件。" : "Install PaiCo Server on Linux, Mac or Windows."}</li>
          <li>{zh ? "在终端登录同一账号，固定设备 ID 和专用数据目录。" : "Sign in to the same account in the terminal. Keep the device ID and dedicated data directory stable."}</li>
          <li>{zh ? "用本机配置启动并保持运行" : "Start with your local configuration and keep it running"} <code>node-runner -config {zh ? "<配置路径>" : "<config path>"}</code></li>
          <li>{zh ? "如需工作文件夹，请在服务器本机授权。" : "Grant optional folder access on the server itself."}</li>
          <li>{zh ? "在那台设备上安装、登录并启用支持对话的智能体，就绪后回到这里刷新状态。" : "Install, sign in and enable a chat-capable agent on that device. When it’s ready, refresh the status here."}</li>
        </> : <>
          <li>{zh ? "在派派协作官网下载并打开 Mac 或 Windows 桌面端。" : "Download and open the Mac or Windows app from the PaiCo website."}
            {download && <button className="text-button" onClick={download}>{zh ? "打开官网下载页" : "Open download page"}</button>}
          </li>
          <li>{zh ? "登录同一个派派协作账号，电脑会自动接入。打开内置工具箱。" : "Sign in to the same PaiCo account to connect automatically. Open the built-in toolbox."}</li>
          <li>{zh ? "启用支持对话的智能体并登录，等它就绪后回来刷新状态。" : "Enable a chat-capable agent and sign in to it. When it’s ready, return here and refresh."}</li>
        </>}
      </ol>
    </Modal>}
  </>;
}

export function HostGuide({theme, lang, refresh, extensions, download}: Setup & Options) {
  return <Step theme={theme} title={lang === "zh" ? "派派在哪里运行？" : "Where will Pai run?"}
    detail={lang === "zh" ? "接入一台设备，就能在这里与派派对话。" : "Connect a device to chat with Pai here."}>
    <HostOptions lang={lang} refresh={refresh} download={download}>
      {extensions && <HostExtension extensions={extensions} slot="host.acquire" lang={lang}/>}
    </HostOptions>
    <RefreshStatus lang={lang} refresh={refresh}/>
  </Step>;
}

export function HostWaiting({theme, lang, status, refresh, retry, extensions}: Setup & Options & {
  retry?:()=>Promise<void>;
  status: "loading" | "failed" | "offline" | "disabled" | "attached" | "starting" | "retrying" | "start_failed" | "connecting";
}) {
  const zh = lang === "zh";
  const [syncFailed,fail]=useState(false);
  const title = {
    starting: zh ? "正在启动本机设备…" : "Starting the local device…",
    start_failed: zh ? "本机设备启动失败" : "Couldn’t start the local device",
    connecting: zh ? "本机设备已启动，等待连接" : "Local device started. Waiting for connection.",
    loading: zh ? "正在检查设备…" : "Checking devices…",
    failed: zh ? "暂时无法获取设备状态" : "Device status unavailable",
    offline: zh ? "等待设备上线" : "Waiting for the device to come online",
    attached: zh ? "设备已接入，等待智能体就绪" : "Device connected. Waiting for an agent.",
    disabled: zh ? "请在设备上启用支持对话的智能体" : "Enable a chat-capable agent on the device",
  }[status==="retrying"?"starting":status];
  return <Step theme={theme} title={title}>
    {syncFailed && <p role="alert">{zh?"设备状态刷新失败，请重试。":"Couldn’t refresh device status. Try again."}</p>}
    {status==="start_failed" || status==="retrying" ?
      <button className="primary" disabled={status==="retrying"} onClick={()=>{
        fail(false);
        void retry?.().catch(()=>fail(true));
      }}>{status==="retrying" ? (zh?"正在重试…":"Retrying…") : (zh?"重试启动":"Retry startup")}</button> :
      status!=="loading" && status!=="starting" && <RefreshStatus lang={lang} refresh={()=>{fail(false);return refresh();}}/>}
    <DesktopChoices extensions={extensions} lang={lang} refresh={refresh}/>
  </Step>;
}

// Only the account snapshot decides whether to supply skip or advance to naming.
export function DesktopHostSetup({theme, lang, node, user, toggle, skip, refresh, extensions}: Setup & Options & {
  node: Node; user: string; toggle: (engine: AgentKind, enabled: boolean) => Promise<boolean>; skip?: () => void;
}) {
  const zh = lang === "zh";
  const local = user && node.owned && node.local && !node.ephemeral && node.supports_agents && node.online;
  const toolbox = useToolbox(local ? node : undefined, user, !!local);
  return <Step theme={theme}
    title={skip ? (zh ? "让这台电脑也能运行派派" : "Run Pai on this computer too") : (zh ? "在这台电脑上运行派派" : "Run Pai on this computer")}
    detail={zh ? "请在工具箱启用至少一个支持对话的智能体并登录。" : "Enable at least one chat-capable agent in the toolbox and sign in to it."}>
    {toolbox.waiting ? <p role="status">{zh ? "正在检查智能体…" : "Checking agents…"}</p> :
      toolbox.failed || !toolbox.rows?.length ? <>
        <p role="status">{zh ? "暂无可启用的智能体" : "No agents to enable right now"}</p>
        <RefreshStatus lang={lang} refresh={async () => { await refresh(); await toolbox.refresh.current(); }}/>
      </> : <div className="host-options">
        {toolbox.rows.map(row => <ManagedCLI key={JSON.stringify([user,node.node_id,node.created_at,row.engine])}
          row={row} node={node} lang={lang} name={row.engine === "custom" ? row.engine : deviceEngineNames[row.engine] || row.engine}
          leading={<span className="host-agent-mark" aria-hidden>
            {serviceMark(row.engine) ? <ServiceMark provider={row.engine}/> : <Bot size={20}/>}
          </span>}
          disabled={!local} toggle={enabled => toggle(row.engine, enabled)}/>)}
      </div>}
    <DesktopChoices extensions={extensions} lang={lang} refresh={refresh}/>
    {skip && <button className="secondary ghost" onClick={skip}>{zh ? "跳过，先远程使用" : "Skip and use Pai remotely"}</button>}
  </Step>;
}

type NameDraft = {initialName?:string; initialAvatar?:string; remember?:(value:string,avatar?:string)=>void; locked?:boolean};

export function FirstPai({theme, lang, device, scope, create, change, ...draft}: Setup & NameDraft & {
  device: string; scope: string; change?:()=>void; create: (name: string, avatar?: string) => Promise<void>;
}) {
  return <Step theme={theme} title={lang === "zh" ? "给你的第一个派派取名" : "Name your first Pai"}
    detail={device + (lang === "zh" ? " · 全能助理" : " · General assistant")}>
    {change && <button className="text-button" onClick={change}>{lang==="zh"?"更换设备":"Change device"}</button>}
    <NameForm key={scope} lang={lang} create={create} {...draft}/>
  </Step>;
}

function NameForm({lang, create, initialName, initialAvatar, remember, locked}: NameDraft & {lang: Lang; create: (name: string, avatar?: string) => Promise<void>}) {
  const [avatar, setAvatar] = useState(initialAvatar);
  const [name, setName] = useState(initialName ?? "");
  const [pending, setBusy] = useState(false);
  const busy = pending || locked;
  const [failure, setFailure] = useState("");
  const zh = lang === "zh";
  return <form onSubmit={async event => {
    event.preventDefault();
    if (busy || !validName(name)) return;
    setBusy(true);
    setFailure("");
    // Success (including a concurrent first creation) leaves this step.
    try { await create(name.trim(), avatar); }
    catch (error) {
      setFailure(error instanceof Error && error.message==="agent_unavailable"
        ? (zh ? "请在设备上登录并启用支持对话的智能体。" : "Sign in and enable a chat-capable agent on the device.")
        : (zh ? "创建失败，请重试。" : "Couldn’t create Pai. Try again."));
      setBusy(false);
    }
  }}>
    <NewPaiAvatar value={avatar??ellaAvatarId} lang={lang} ella disabled={busy}
      change={value=>{setAvatar(value);remember?.(name,value);}}/>
    <label>{zh ? "派派名称" : "Pai name"}
      <input autoComplete="off" disabled={busy} value={name} placeholder={zh ? "输入名字" : "Enter a name"}
        onChange={event => { setName(event.target.value); remember?.(event.target.value,avatar); setFailure(""); }}/>
    </label>
    {failure && <p role="alert">{failure}</p>}
    <button className="primary" disabled={busy || !validName(name)}>
      {busy ? (zh ? "正在创建…" : "Creating…") : (zh ? "创建派派" : "Create Pai")}
    </button>
  </form>;
}
