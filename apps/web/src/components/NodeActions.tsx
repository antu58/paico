import { cloudName } from "#workspace";
import { createContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import {
  Cloud,
  Globe,
  Laptop,
  Server,
  Smartphone,
  TabletSmartphone,
  FileUp,
  TerminalSquare,
  Monitor,
  Folder,
  Info,
  CircleCheck,
  AlertCircle,
  X,
  Ellipsis,
  Trash2,
  Pencil,
  ArrowDownCircle,
  Pause,
  Play,
} from "lucide-react";
import { ManagedLogin, loginChallenge, loginEnd, type Challenge } from "./ManagedLogin";
import type { ITheme, Terminal } from "@xterm/xterm";
import type RFB from "@novnc/novnc";
import "@xterm/xterm/css/xterm.css";
import { nodeDisplayName } from "../api/nodeNames";
import type { Node } from "../api/models";
import { api, nodeApi } from "../api";
import { isCanceledTransfer, p2pFailure, type Transfer } from "../api/nodeCapabilities";
import {desktop} from "../desktop";
import { currentLanguage, type Lang } from "../preferences";
const formatSize=(size:number)=>size<1024?size+" B":size<1024**2?(size/1024).toFixed(1)+" KiB":(size/1024**2).toFixed(1)+" MiB";
import { Section } from "./ui";
import { DialogActions, Modal, Popover } from "./overlays";

const icons = {
  cloud: Cloud,
  desktop: Laptop,
  server: Server,
  ios: Smartphone,
  android: TabletSmartphone,
  browser: Globe,
};
const names = {cloud:[cloudName("zh"),cloudName("en")],desktop:["桌面","Desktop"],server:["服务器","Server"],ios:["iOS","iOS"],android:["Android","Android"],browser:["浏览器","Browser"]};
export const DeviceActionsTarget = createContext<HTMLDivElement | null>(null);
export const deviceType = (node: Node) => node.type === "cloud" ? "cloud" : node.device_type || "desktop";
export const deviceName = (node: Node,lang:"zh"|"en"="zh") => names[deviceType(node)][lang==="zh"?0:1];
export function DeviceIcon({ node, size = 21 }: { node: Node; size?: number }) {
  const Icon = icons[deviceType(node)] || Laptop;
  return <Icon size={size} />;
}

const message=(error:unknown)=>error instanceof Error?error.message:String(error);
type TransferCard = {fileName:string;id?:string;phase:"validating"|"connecting"|"transferring"|"completed"|"failed";bytes:number;total:number;error?:string};
function FileTransfers({node,picker,busyChanged,lang,activeTransfers,quick}:{quick?:boolean;node:Node;picker:React.RefObject<HTMLInputElement|null>;busyChanged:(busy:boolean)=>void;lang:"zh"|"en";activeTransfers:Transfer[]}) {
 const [localCard,setCard]=useState<TransferCard>();
 const latest=quick ? undefined : nodeApi.latestSentFor?.(node.node_id);
 const card=localCard||(latest?{fileName:latest.file_name,id:latest.id,phase:latest.status,bytes:latest.bytes_transferred??0,total:latest.file_size,error:latest.error_message}:undefined);
 const control=useRef<AbortController|null>(null);
 const cardRef=useRef<HTMLElement>(null);
 const mounted=useRef(true);
 useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[node.node_id]);
 useLayoutEffect(()=>{if(localCard?.phase==="validating"||localCard?.phase==="failed")cardRef.current?.scrollIntoView?.({block:"nearest",behavior:"instant"});},[localCard?.phase]);
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const reason=(error:string)=>lang==="en"&&error===p2pFailure?"Direct connection failed. Check both network connections and try again.":error;
 const inFlight=card && ["validating","connecting","transferring"].includes(card.phase);
 async function upload(file:File){
  if(control.current)return;
  nodeApi.dismissLatestSent?.(node.node_id);
  const initial:TransferCard={fileName:file.name,total:file.size,bytes:0,phase:"validating"};
  if(!node.online){setCard({...initial,phase:"failed",error:t("目标设备当前离线，无法点对点传输","The target device is offline.")});return;}
  const abort=new AbortController();control.current=abort;busyChanged(true);setCard(initial);
  try{
   const source=await desktop?.runnerStatus().then(r=>r.node_id).catch(()=>undefined);
   const result=await nodeApi.send(file,node.node_id,source,abort.signal,(r,bytes)=>{
    if(!mounted.current)return;
    setCard({...initial,id:r.id,phase:r.status,bytes:bytes??r.bytes_transferred??0,error:r.error_message});
   });
   if(mounted.current)setCard({...initial,id:result.id,phase:"completed",bytes:file.size});
   window.dispatchEvent(new CustomEvent("skiff:transfer-result",{detail:{record:{...result,target_name:result.target_name||nodeDisplayName(node,lang)},direction:"sent"}}));
  }catch(e){if(mounted.current){if(abort.signal.aborted||isCanceledTransfer(e))setCard(undefined);else setCard(previous=>({...previous||initial,phase:"failed",error:message(e)}));}}
  finally{control.current=null;if(mounted.current)busyChanged(false);}
 }
 function progress(bytes:number,total:number){return total===0?100:Math.min(100,Math.floor(100*bytes/total));}
 function phaseText(phase:TransferCard["phase"],bytes:number,total:number){
  if(phase==="validating")return t("正在校验文件…","Validating file…");
  if(phase==="connecting")return t("正在建立直连…","Connecting directly…");
  if(phase==="transferring")return t(`传输中 ${progress(bytes,total)}%（${formatSize(bytes)} / ${formatSize(total)}）`,`Transferring ${progress(bytes,total)}% (${formatSize(bytes)} / ${formatSize(total)})`);
  return t("已发送 · 100%","Sent · 100%");
 }
 return <div className="active-transfer">
  <input ref={picker} type="file" hidden aria-label={t("选择要传输的文件","Choose file to send")} onChange={e=>{const file=e.target.files?.[0];e.target.value="";if(file)void upload(file);}}/>
  {card&&<article ref={cardRef} className={`transfer-card ${card.phase}`} role={card.phase==="failed"?"alert":"status"}>
    <div className="transfer-card-heading">{card.phase==="failed"?<AlertCircle size={17}/>:card.phase==="completed"?<CircleCheck size={17}/>:<FileUp size={17}/>}<strong>{card.fileName}</strong>{inFlight?<button className="text-button" onClick={()=>control.current?.abort()}>{t("取消传输","Cancel transfer")}</button>:<button className="icon-button" aria-label={t("关闭传输状态","Dismiss transfer status")} onClick={()=>{nodeApi.dismissLatestSent?.(node.node_id);setCard(undefined);}}><X size={15}/></button>}</div>
    <span>{card.phase==="failed"?t(`发送「${card.fileName}」失败：${reason(card.error||p2pFailure)}`,`Could not send "${card.fileName}": ${reason(card.error||p2pFailure)}`):phaseText(card.phase,card.bytes,card.total)}</span>
    {card.phase==="transferring"&&<progress aria-label={t("传输进度","Transfer progress")} max={card.total||1} value={card.total?card.bytes:1}/>}
  </article>}
  {activeTransfers.filter(r=>r.id!==card?.id).map(r=><article key={r.id} className="transfer-card" role="status"><div className="transfer-card-heading"><FileUp size={17}/><strong>{r.file_name}</strong></div><span>{r.status==="connecting"?phaseText("connecting",0,r.file_size):r.bytes_transferred!=null?phaseText("transferring",r.bytes_transferred,r.file_size):t("传输中…","Transferring…")}</span>{r.status==="transferring"&&r.bytes_transferred!=null&&<progress max={r.file_size||1} value={r.file_size?r.bytes_transferred:1}/>}</article>)}
 </div>;
}
function encode(data: Uint8Array) {
  return btoa(Array.from(data, (byte) => String.fromCharCode(byte)).join(""));
}
function decode(data: string) {
  return Uint8Array.from(atob(data), (char) => char.charCodeAt(0));
}

function previewTerminal(term: Terminal) {
  let line = "";
  const prompt = () => term.write("\r\n\x1b[32mpreview@skiff\x1b[0m $ ");
  term.write(currentLanguage() === "zh" ? "派派协作 终端演示 · 本地交互预览" : "PaiCo terminal demo · Local preview");
  prompt();
  return term.onData((data) => {
    for (const char of data) {
      if (char === "\r" || char === "\n") {
        if (line === "clear") term.clear();
        else if (line.startsWith("echo ")) term.write("\r\n" + line.slice(5));
        else if (line === "pwd") term.write("\r\n/Users/preview");
        else if (line) term.write("\r\n演示命令：echo、pwd、clear");
        line = "";
        prompt();
      } else if (char === "\x03") {
        line = "";
        term.write("^C");
        prompt();
      } else if (char === "\x7f") {
        if (line) {
          line = line.slice(0, -1);
          term.write("\b \b");
        }
      } else if (char >= " ") {
        line += char;
        term.write(char);
      }
    }
  });
}

function terminalTheme(): ITheme {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string) => style.getPropertyValue(name).trim();
  return {
    background: token("--terminal-bg"),
    foreground: token("--text"),
    cursor: token("--text"),
    cursorAccent: token("--terminal-bg"),
    selectionBackground: token("--terminal-selection"),
    black: token("--terminal-black"),
    red: token("--danger"),
    green: token("--success"),
    yellow: token("--amber"),
    blue: token("--accent-text"),
    magenta: token("--terminal-magenta"),
    cyan: token("--terminal-cyan"),
    white: token("--ink-muted"),
    brightBlack: token("--muted"),
    brightRed: token("--danger"),
    brightGreen: token("--success"),
    brightYellow: token("--amber"),
    brightBlue: token("--accent-text"),
    brightMagenta: token("--terminal-magenta"),
    brightCyan: token("--terminal-cyan"),
    brightWhite: token("--text"),
  };
}

export function TerminalSession({ node, close, lang, login }: { node: Node; login?:string; close: () => void; lang: Lang }) {
  const t = (zh:string, en:string) => lang === "zh" ? zh : en;
  const host = useRef<HTMLDivElement>(null);
  const instance = useRef<Terminal | null>(null);
  const [challenge,setChallenge]=useState<Challenge>();
  const [ended,setEnded]=useState<string>();
  const [status, setStatus] = useState(t("连接中…", "Connecting…"));
  useEffect(() => {
    let live = true;
    if(login) { setEnded(undefined); setChallenge(undefined); }
    const finish = (code:string) => {
      if (live) setEnded(current=>loginEnd(current,code));
    };
    let socket: WebSocket | undefined, observer: ResizeObserver | undefined;
    let subscription: { dispose(): void } | undefined;
    // Recolor an open terminal without reconnecting or losing its scrollback.
    const syncTheme = () => {
      if (instance.current) instance.current.options.theme = terminalTheme();
    };
    const themeObserver = new MutationObserver(syncTheme);
    themeObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    const system = window.matchMedia("(prefers-color-scheme: light)");
    system.addEventListener("change", syncTheme);
    void (async () => {
      try {
        const [{ Terminal }, { FitAddon }] = await Promise.all([
          import("@xterm/xterm"),
          import("@xterm/addon-fit"),
        ]);
        if (!live || (!host.current && login!=="codex")) return;
        const term = new Terminal({
          cursorBlink: true,
          fontSize: 13,
          fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, monospace',
          theme: terminalTheme(),
        });
        const fit = new FitAddon();
        instance.current = term;
        term.loadAddon(fit);
        if (host.current) term.open(host.current);
        const resize = () => {
          if (host.current) fit.fit();
          if (
            socket?.readyState === WebSocket.OPEN &&
            term.rows > 0 &&
            term.cols > 0
          ) {
            socket.send(
              JSON.stringify({
                type: "terminal_resize",
                rows: term.rows,
                cols: term.cols,
              }),
            );
          }
        };
        observer = new ResizeObserver(resize);
        if(host.current) observer.observe(host.current);
        resize();
        if(!login) term.focus();
        if (api.mode === "preview") {
          subscription = previewTerminal(term);
          setStatus(t("演示已连接", "Preview connected"));
          return;
        }
        socket = await nodeApi.socket(node.node_id, "terminal",login);
        if (!live) {
          socket.close();
          return;
        }
        socket.onopen = () => {
          if (live) {
            setStatus(t("已连接", "Connected"));
            resize();
            if(!login) term.focus();
          }
        };
        socket.onmessage = (event) => {
          if (!live) return;
          const frame = JSON.parse(event.data) as {
            type: string;
            data?: string;
            error?: string;
          };
          if (frame.type === "terminal_output" && frame.data)
            term.write(decode(frame.data),login ? ()=>{
              const challenge=loginChallenge(login,term.buffer.active);
              if(live && challenge)setChallenge(challenge);
            } : undefined);
          if (frame.type === "terminal_close" && login) return finish(frame.error ?? "");
          if (frame.type === "terminal_close" && frame.error)
            setStatus(frame.error);
        };
        socket.onclose = (event) => {
          if (login) return finish("login_disconnected");
          if (live) setStatus(event.reason || t("终端已断开", "Terminal disconnected"));
        };
        socket.onerror = () => {
          if (login) return finish("login_disconnected");
          if (live) setStatus(t("终端连接失败，请确认设备在线", "Could not connect. Check that the device is online."));
        };
        subscription = term.onData((data) => {
          if (login && !api.hosts?.confirmed?.nodes.some(n=>n.node_id===node.node_id && n.online && n.capabilities.manage_cli))return;
          if (socket?.readyState === WebSocket.OPEN) {
            const bytes = new TextEncoder().encode(data);
            for (let i = 0; i < bytes.length; i += 8192) {
              socket.send(
                JSON.stringify({
                  type: "terminal_input",
                  data: encode(bytes.subarray(i, i + 8192)),
                }),
              );
            }
          }
        });
      } catch (e) {
        if (login) return finish("login_disconnected");
        if (live) setStatus(message(e));
      }
    })();
    return () => {
      live = false;
      observer?.disconnect();
      themeObserver.disconnect();
      system.removeEventListener("change", syncTheme);
      subscription?.dispose();
      socket?.close();
      instance.current?.dispose();
      instance.current = null;
    };
  }, [node.node_id,login]);
  if(login)return <><ManagedLogin online={node.online} engine={login} challenge={challenge} ended={ended} lang={lang}>
    {login!=="codex" && <div className="remote-terminal" ref={host} aria-label={t("交互登录","Interactive sign-in")}/>}
  </ManagedLogin><DialogActions><button type="button" className="secondary ghost" onClick={close}>{t("取消登录","Cancel sign-in")}</button></DialogActions></>;
  return (
    <Section
      title={t("远程终端", "Remote terminal")}
      action={
        <button className="secondary ghost" onClick={close}>
          {t("关闭终端", "Close terminal")}
        </button>
      }
    >
      <div className="session-controls">
        <span role="status" className="muted">
          {status}
        </span>
        <button className="secondary" onClick={() => instance.current?.clear()}>
          {t("清屏", "Clear")}
        </button>
      </div>
      <div className="remote-terminal" ref={host} aria-label={t("远程终端", "Remote terminal")} />
    </Section>
  );
}

function DesktopPreview({ scaled, lang }: { scaled: boolean; lang: Lang }) {
  const [opened, setOpened] = useState("");
  const about = lang === "zh" ? "关于派派协作" : "About PaiCo";
  const folder = lang === "zh" ? "文件夹" : "Folder";
  return (
    <div className={"desktop-preview" + (scaled ? " scaled" : "")}>
      <div className="desktop-preview-bar">{lang === "zh" ? "派派协作桌面端 · 演示画面" : "PaiCo Desktop · Preview"}</div>
      <div className="desktop-preview-icons">
        <button onClick={() => setOpened(folder)}>
          <Folder size={26} strokeWidth={1.6} />
          <span>{folder}</span>
        </button>
        <button onClick={() => setOpened(about)}>
          <Info size={26} strokeWidth={1.6} />
          <span>{about}</span>
        </button>
      </div>
      {opened && (
        <div className="desktop-preview-window">
          <div>
            {opened}
            <button onClick={() => setOpened("")} aria-label={lang === "zh" ? "关闭演示窗口" : "Close preview window"}>
              ×
            </button>
          </div>
          <p>{lang === "zh" ? "远程桌面交互演示" : "Remote desktop demo"}</p>
        </div>
      )}
    </div>
  );
}

function DesktopSession({ node, close, lang }: { node: Node; close: () => void; lang: Lang }) {
  const host = useRef<HTMLDivElement>(null);
  const client = useRef<RFB | null>(null);
  const [status, setStatus] = useState(
    api.mode === "preview" ? "演示已连接" : "连接中…",
  );
  const [scaled, setScaled] = useState(true);
  const [credentials, setCredentials] = useState(false);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  useEffect(() => {
    if (api.mode === "preview") return;
    let live = true;
    let socket: WebSocket | undefined;
    const listeners = new AbortController();
    const rfbCleanups: (() => void)[] = [];
    void (async () => {
      try {
        const { default: RFB } = await import("@novnc/novnc");
        if (!live || !host.current) return;
        socket = await nodeApi.socket(node.node_id, "desktop");
        if (!live) {
          socket.close();
          return;
        }
        socket.addEventListener(
          "close",
          (event) => {
            if (live && event.reason) setStatus(event.reason);
          },
          { signal: listeners.signal },
        );
        const rfb = new RFB(host.current, socket, { shared: true });
        client.current = rfb;
        rfb.scaleViewport = true;
        rfb.background = "var(--surface)";
        // noVNC uses its own EventTarget mixin (no signal option); unregister
        // explicitly rather than relying on native AbortSignal semantics.
        const listen = (type: string, handler: EventListener) => {
          rfb.addEventListener(type, handler);
          rfbCleanups.push(() => rfb.removeEventListener(type, handler));
        };
        listen("connect", () => {
          if (live) setStatus("已连接");
        });
        listen("disconnect", () => {
          if (live)
            setStatus((value) =>
              value === "已连接"
                ? "桌面已断开"
                : "远程桌面连接未建立，请确认本机已开启 VNC 或屏幕共享",
            );
        });
        listen("credentialsrequired", () => {
          if (live) setCredentials(true);
        });
        listen("securityfailure", () => {
          if (live) setStatus("VNC 认证失败");
        });
      } catch (e) {
        if (live) setStatus(message(e));
      }
    })();
    return () => {
      live = false;
      listeners.abort();
      rfbCleanups.forEach((cleanup) => cleanup());
      client.current?.disconnect();
      socket?.close();
      client.current = null;
    };
  }, [node.node_id]);
  return (
    <Section
      title="远程桌面"
      action={
        <button className="secondary ghost" onClick={close}>
          断开桌面
        </button>
      }
    >
      <div className="session-controls">
        <span className="muted" role="status">
          {status}
        </span>
        <label>
          <input
            type="checkbox"
            checked={scaled}
            onChange={(e) => {
              setScaled(e.target.checked);
              if (client.current)
                client.current.scaleViewport = e.target.checked;
            }}
          />{" "}
          自适应缩放
        </label>
      </div>
      {credentials && (
        <form
          className="actions"
          onSubmit={(e) => {
            e.preventDefault();
            client.current?.sendCredentials({ username, password });
            setPassword("");
            setCredentials(false);
          }}
        >
          <input
            autoComplete="username"
            aria-label="VNC 用户名"
            placeholder="用户名（如需要）"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
          <input
            autoComplete="current-password"
            aria-label="VNC 密码"
            type="password"
            placeholder="VNC 密码"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <button className="primary">连接</button>
        </form>
      )}
      {api.mode === "preview" ? (
        <DesktopPreview scaled={scaled} lang={lang} />
      ) : (
        <div className="remote-desktop" ref={host} aria-label="远程桌面画布" />
      )}

    </Section>
  );
}

export function DeviceUseAction({lang, paused, onClick}: {lang:Lang; paused:boolean; onClick:()=>void}) {
  const Icon = paused ? Play : Pause;
  return <button type="button" onClick={onClick}><Icon size={16}/>
    {paused ? (lang==="zh"?"允许使用":"Allow Use") : (lang==="zh"?"暂停使用":"Pause Use")}</button>;
}

export function NodeActions({
  node,
  lang="zh",
  quick = false,
  pending = false,
  protectedNode = false,
  onDelete,
  onRename,
  onUpdate,
  onUse,
  updateAvailable,
  children,
}: {
  node: Node;
  lang?:"zh"|"en";
  transferRevision?: number;
  quick?: boolean;
  pending?: boolean;
  protectedNode?: boolean;
  onDelete?:()=>void;
  onRename?:()=>void;
  onUpdate?:()=>void;
  onUse?:()=>Promise<boolean>;
  updateAvailable?:boolean;
  children?:(menu:ReactNode)=>ReactNode;
}) {
  const picker = useRef<HTMLInputElement>(null);
  const anchor = useRef<HTMLButtonElement>(null);
  const [menuOpen,setMenuOpen] = useState(false);
  const activeTransfers=nodeApi.activeFor(node.node_id);
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [session, setSession] = useState<"terminal" | "desktop" | null>(null);
  const sessionHost = useRef<HTMLDivElement>(null);
  const sessionOpened = useRef(false);
  useLayoutEffect(() => {
    if (session)
      sessionHost.current?.scrollIntoView({
        block: "start",
        behavior: "instant",
      });
    else if (sessionOpened.current) {
      anchor.current?.focus();
      sessionOpened.current = false;
    }
  }, [session]);
  const [uploading, setUploading] = useState(false);
  const [savingUse,setSavingUse] = useState(false);
  const allowed = node.owned !== false;
  useLayoutEffect(()=>{
    if (!allowed || node.accepting_work===false) { setMenuOpen(false); setSession(null); }
  },[allowed,node.accepting_work]);
  const online = allowed && node.type!=="cloud" && node.online && node.accepting_work!==false;
  const canSend = online && node.supports_file_transfer && !(quick && node.local);
  const canTerminal = online && node.supports_terminal;
  const canDesktop = !quick && online && node.supports_remote_desktop;
  const canDelete = allowed && node.type!=="cloud" && !node.ephemeral && deviceType(node)!=="browser" && !!onDelete;
  const canRename = allowed && node.type!=="cloud" && !node.ephemeral && deviceType(node)!=="browser" && !!onRename;
  const hasCapabilities = canSend || canTerminal || canDesktop || canRename;
  const closeMenu=()=>setMenuOpen(false);
  function openSession(value:"terminal"|"desktop") {
    closeMenu();sessionOpened.current=true;setSession(value);
  }
  const menu=(hasCapabilities||canDelete)?<>
    <button type="button" ref={anchor} disabled={savingUse || pending && !api.hosts?.deviceDisplay} className={quick?"icon-button node-quick":"icon-button node-more"} aria-label={quick?nodeDisplayName(node,lang)+" · "+t("更多","More"):t("设备更多操作","More device actions")} title={t("更多","More")} aria-expanded={menuOpen} aria-haspopup="true" onClick={event=>{event.stopPropagation();if(!pending)setMenuOpen(v=>!v);}}><Ellipsis size={18}/>{updateAvailable&&<span className="update-dot" title={t("有更新","Update available")}/>}</button>
    {menuOpen&&<Popover anchor={anchor} label={t("设备操作","Device actions")} close={closeMenu} className="agent-menu node-menu" placement="below"
      onClickCapture={pending ? e=>{e.preventDefault();e.stopPropagation();} : undefined}>
      {onUse&&<DeviceUseAction lang={lang} paused={node.accepting_work===false} onClick={()=>{
        closeMenu();anchor.current?.focus();setSavingUse(true);
        void onUse().finally(()=>setSavingUse(false));
      }}/>}
      {onUpdate&&<><button type="button" onClick={()=>{closeMenu();anchor.current?.focus();onUpdate();}}><ArrowDownCircle size={16}/>{t("客户端更新","Client update")}</button><div className="node-menu-divider"/></>}
      {canSend&&<button type="button" disabled={uploading} onClick={()=>{closeMenu();anchor.current?.focus();picker.current?.click();}}><FileUp size={16}/>{quick?t("发文件","Send file"):t("发送文件","Send file")}</button>}
      {canTerminal&&<button type="button" onClick={()=>openSession("terminal")}><TerminalSquare size={16}/>{quick?t("打开 SSH","Open SSH"):t("开启终端","Open terminal")}</button>}
      {canDesktop&&<button type="button" onClick={()=>openSession("desktop")}><Monitor size={16}/>{t("远程桌面","Remote desktop")}</button>}
      {quick&&(canSend||canTerminal)&&(canRename||canDelete)&&<div className="node-menu-divider"/>}
      {canRename&&<button type="button" onClick={()=>{closeMenu();anchor.current?.focus();onRename?.();}}><Pencil size={16}/>{quick?t("重命名","Rename"):t("修改设备名称","Rename device")}</button>}
      {canDelete&&<>{!quick&&hasCapabilities&&<div className="node-menu-divider"/>}<button type="button" disabled={protectedNode} className="danger device-delete" onClick={()=>{closeMenu();anchor.current?.focus();onDelete?.();}}><Trash2 size={16}/>{quick?t("移除设备","Remove device"):t("删除设备","Delete device")}</button></>}
    </Popover>}
  </>:null;
  return (
    <>
      {children?children(menu):menu}
      {allowed&&!pending&&(node.supports_file_transfer||uploading||activeTransfers.length>0||nodeApi.latestSentFor?.(node.node_id))&&<FileTransfers node={node} picker={picker} busyChanged={setUploading} lang={lang} quick={quick} activeTransfers={quick?[]:activeTransfers}/>}
      {quick && session === "terminal" && <Modal title={nodeDisplayName(node,lang)+" · "+t("终端","Terminal")}
        className="device-terminal-dialog" closeLabel={t("关闭","Close")} close={()=>setSession(null)}>
        <TerminalSession node={node} lang={lang} close={()=>setSession(null)}/>
      </Modal>}
      {!quick && session && (
        <div className="node-session" ref={sessionHost}>
          {session === "terminal" ? (
            <TerminalSession node={node} lang={lang} close={() => setSession(null)} />
          ) : (
            <DesktopSession node={node} close={() => setSession(null)} lang={lang} />
          )}
        </div>
      )}
    </>
  );
}
