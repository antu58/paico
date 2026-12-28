import { useEffect, useRef, useState } from "react";
import { ChevronLeft, Pencil, Plus, Scan, Trash2 } from "lucide-react";
import { RiverEmpty } from "./RiverEmpty";
import { mcpEndpoint, mcpHeaders, mcpPatch, type McpClient, type McpInput, type McpServer } from "../api/mcp";
import { Modal } from "./overlays";
import { Toggle } from "./ui";
import { useToast } from "./Toast";
import "./mcp.css";

type Copy = (zh:string,en:string)=>string;
type Failure = {status?:number;code?:string;name?:string};
function message(t:Copy, {status,code,name}:Failure) {
  switch (code) {
    case "MCP_INVALID_URL": return t("请填写公网 HTTPS 地址，不能包含账号、参数或片段。","Enter a public HTTPS URL without credentials, query or fragment.");
    case "MCP_INVALID_HEADERS": return t("请检查认证头名称和值，避免保留名称、重复或空值。","Check header names and values. Avoid reserved names, duplicates and empty values.");
    case "MCP_HEADERS_REQUIRED": return t("更换地址后，请全部替换为新的认证值或清空认证头。","Replace all credentials with new values or clear all headers for the new URL.");
    case "MCP_NAME_CONFLICT": return t("名称已被使用，请换一个。","That name is in use. Choose another.");
    case "MCP_UNSAFE_RESPONSE": return t("服务返回了敏感内容，请检查服务后重试。","The response contained sensitive data. Check the server and retry.");
  }
  switch (status) {
    case 400: return t("配置无效，请检查名称、地址和认证头。","Check the name, URL and authentication headers.");
    case 401: return t("登录已过期，请重新登录。","Your session expired. Sign in again.");
    case 403: return t("当前账号无权管理此服务。","This account cannot manage this server.");
    case 404: return t("服务已不存在，请重新加载。","The server no longer exists. Reload the list.");
    case 409: return t("服务已在别处更改，请重新加载。","The server changed elsewhere. Reload before editing.");
    case 413: return t("配置超过 16 KiB，请精简后重试。","Configuration exceeds 16 KiB. Shorten it and retry.");
    case 502: return t("无法检测服务，请检查地址和认证后重试。","Could not reach the server. Check the URL and credentials, then retry.");
    case 503: return t("认证暂不可用，请稍后重试。","Authentication unavailable. Try again later.");
    default: return name==="TimeoutError" || status===408 || status===504
      ? t("请求超时，请检查服务状态后重试。","Request timed out. Check the server status and retry.")
      : t("连接失败，请检查网络后重试。","Connection failed. Check your network and retry.");
  }
}

function Tool({tool,t}:{tool:McpServer["tools"][number];t:Copy}) {
  const [expanded,setExpanded]=useState(false);
  const description=Array.from(tool.description);
  return <li>
    <strong>{tool.name}</strong>
    {description.length>0 && <p dir="auto">{expanded?tool.description:description.slice(0,120).join("")+(description.length>120?"…":"")}</p>}
    {description.length>120 && <button aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>
      {expanded?t("收起","Show less"):t("展开","Show more")}</button>}
  </li>;
}

type Props = {client:McpClient;lang:"zh"|"en";mobile:boolean;offlineNotice?:React.ReactNode;close:()=>void};
export function McpPage({client,lang,mobile,close,offlineNotice}:Props) {
  const t:Copy=(zh,en)=>lang==="zh"?zh:en;
  const {show}=useToast();
  const [rows,setRows]=useState<McpServer[]>();
  const [selected,select]=useState<string>();
  const row=rows?.find(r=>r.id===selected);
  const [editing,edit]=useState<"add"|"edit">();
  const [deleting,confirmDelete]=useState(false);
  const [stale,setStale]=useState<Record<string,string>>({});
  const [failure,fail]=useState<Failure>();
  const [pending,setPending]=useState("");
  const locked=useRef(false);
  const revision=useRef(0);
  const busy=!!pending;
  const conflict=failure?.status===404 || (failure?.status===409 && failure.code!=="MCP_NAME_CONFLICT");

  async function run<T>(progress:string, request:()=>Promise<T>, done:(result:T)=>void, refresh?:McpServer) {
    if (locked.current) return;
    const id=++revision.current;
    locked.current=true;
    setPending(progress);
    fail(undefined);
    try {
      const result=await request();
      if (id===revision.current) done(result);
    } catch (error) {
      if (id!==revision.current) return;
      const {status,code,name}=(error??{}) as Failure;
      fail({status,code,name});
      if (refresh) setStale(prev=>({...prev,[refresh.id]:refresh.tools_synced_at}));
    } finally {
      if (id===revision.current) {
        locked.current=false;
        setPending("");
      }
    }
  }
  const load=()=>run(t("加载中…","Loading…"),()=>client.list(),list=>{
    setRows(list);
    if (!list.some(r=>r.id===selected)) select(undefined);
  });
  useEffect(()=>{
    void load();
    return ()=>{revision.current++;locked.current=false;};
  },[client]);
  useEffect(()=>{
    if (editing || deleting || failure) return;
    const sync=async()=>{
      if(locked.current || !rows || document.hidden)return;
      const id=++revision.current;
      try {
        const list=await client.list();
        if(id!==revision.current)return;
        setRows(list);
        if(!list.some(r=>r.id===selected))select(undefined);
      } catch { /* A foreground probe cannot replace an existing directory. */ }
    };
    window.addEventListener("focus",sync);
    return ()=>window.removeEventListener("focus",sync);
  },[editing,deleting,failure,selected,client,rows]);

  function back() {
    if (!conflict) fail(undefined);
    if (editing) edit(undefined);
    else if (row) select(undefined);
    else close();
  }
  const updated=(result:McpServer)=>{
    setRows(current=>current?.map(r=>r.id===result.id?result:r));
  };
  const closeLabel=t("关闭","Close");
  const cancel=t("取消","Cancel");
  const add=t("添加服务","Add server");
  const count=(r:McpServer)=>t(`${r.tools.length} 个工具`,r.tools.length===1?"1 tool":`${r.tools.length} tools`);
  const outdated=(r:McpServer)=>stale[r.id]===r.tools_synced_at;
  const error=failure && <div className="mcp-error" role="alert">
    {message(t,failure)}
    {(conflict || (!editing && !rows?.length)) && <button type="button" className="secondary" onClick={()=>{edit(undefined);setRows(undefined);void load();}}>
      {conflict?t("重新加载","Reload"):t("重试","Retry")}</button>}
  </div>;

  const title=t("MCP 服务","MCP servers");
  const listHeader=<header className="sidebar-head workspace-page-header">
    {mobile && <button className="icon-button" aria-label={t("返回","Back")} onClick={back}><ChevronLeft/></button>}
    <h2 className="workspace-page-title">{title}</h2>
    <button className="icon-button" title={add} aria-label={add} disabled={!rows||busy||conflict}
      onClick={()=>{fail(undefined);edit("add");}}><Plus size={20}/></button>
  </header>;
  const empty = rows?.length===0 && !failure && !busy;
  const list=<div className="sidebar-scroll">
    {empty && <RiverEmpty scene="drift" title={t("暂无服务","No servers")}/>}
    {rows?.map(r=><div className={"mcp-row"+(r.id===row?.id?" selected":"")} key={r.id}>
      <button disabled={busy||conflict} aria-current={r===row?"true":undefined} onClick={()=>{fail(undefined);select(r.id);}}>
        <strong title={r.name}>{r.name}</strong>
        <small><span>{new URL(r.url).hostname}</span> · {count(r)}</small>
        {outdated(r)&&<small className="mcp-stale">{t("刷新失败","Refresh failed")}</small>}
      </button>
      <Toggle label={r.name} checked={r.enabled} disabled={busy||conflict}
        onChange={enabled=>void run(t("保存中…","Saving…"),()=>client.update(r.id,{enabled,expected_version:r.version}),updated)}/>
    </div>)}
  </div>;
  return <>
    {!mobile && <aside className="context-sidebar mcp-sidebar" aria-label={title}>{listHeader}{list}</aside>}
    <main className="main-area mcp-page">
      {offlineNotice}
      {row ? <header className="workspace-page-header">
        {mobile && <button className="icon-button" aria-label={t("返回","Back")} disabled={busy} onClick={back}><ChevronLeft/></button>}
        <h2 className="workspace-page-title" title={row.name}>{row.name}</h2>
        <button className="icon-button" aria-label={t("编辑","Edit")} title={t("编辑","Edit")} disabled={busy||conflict}
          onClick={()=>{fail(undefined);edit("edit");}}><Pencil size={17}/></button>
        <button className="icon-button mcp-delete" aria-label={t("删除","Delete")} title={t("删除","Delete")} disabled={busy||conflict}
          onClick={()=>confirmDelete(true)}><Trash2 size={17}/></button>
      </header> : mobile && listHeader}
      {!editing && error}
      {!editing && pending && <div role="status" className="mcp-progress">{pending}</div>}
      {row ? <section key={row.id} className="mcp-detail profile-canvas">
          <div className="profile-card mcp-info">
            <span>{row.url}</span>
            <small>{t("上次同步","Last synced")} {new Date(row.tools_synced_at).toLocaleString(lang==="zh"?"zh-CN":"en",{dateStyle:"medium",timeStyle:"short"})}</small>
          </div>
          <div className="mcp-line"><strong>{count(row)}</strong>
            <button className="secondary ghost" disabled={busy||conflict} onClick={()=>void run(t("正在刷新…","Refreshing…"),()=>client.refresh(row.id),result=>{
              updated(result);
              show(t("工具已刷新","Tools refreshed"),{tone:"success"});
            },row)}><Scan size={15}/>{t("检测可用工具","Discover tools")}</button>
          </div>
          {outdated(row) && <p className="mcp-stale">{t("刷新失败，显示上次同步的清单。","Refresh failed. Showing the last synced list.")}</p>}
          {row.tools.length?<ul className="profile-card mcp-tools">{row.tools.map(tool=><Tool key={tool.name} t={t} tool={tool}/>)}</ul>
            :<div className="mcp-empty">{t("暂无工具","No tools available")}</div>}
      </section> : rows?.length ? mobile ? list :
        <RiverEmpty scene="lookout" title={t("选择一个服务","Select a server")}/>
        : empty && <RiverEmpty scene="crossing" title={t("暂无 MCP 服务","No MCP servers yet")}>
          <p>{t("启用后，所有派派都能按需使用","Once enabled, all Pais can use the server as needed.")}</p>
        </RiverEmpty>}
    </main>
    {editing && <Editor row={editing==="edit"?row:undefined} t={t} back={back} pending={pending} conflict={conflict} error={error}
    save={input=>{
      const patch=editing==="edit" && row && mcpPatch(row,input);
      const probe=!patch || patch.url || patch.headers;
      void run(probe?t("正在检测…","Checking…"):t("保存中…","Saving…"),
        ()=>row&&patch?client.update(row.id,patch):client.create(input),
        result=>{
          if (patch) updated(result);
          else setRows(current=>[...(current??[]),result]);
          select(result.id);
          edit(undefined);
          show(t("服务已保存","Server saved"),{tone:"success"});
        });
    }}/>}

    {row && deleting && <Modal title={t("删除服务？","Delete server?")} closeLabel={closeLabel} close={()=>confirmDelete(false)}
      footer={<><button className="secondary ghost" onClick={()=>confirmDelete(false)}>{cancel}</button>
        <button className="danger" onClick={()=>{
          confirmDelete(false);
          void run(t("删除中…","Deleting…"),()=>client.remove(row.id),()=>{
            setRows(current=>current?.filter(r=>r.id!==row.id));
            select(undefined);
            show(t("服务已删除","Server deleted"),{tone:"success"});
          });
        }}>{t("确认删除","Delete server")}</button></>}>
      <p>{t(`删除“${row.name}”后，所有派派都将无法使用它的工具。`,`Deleting “${row.name}” removes its tools for all Pais.`)}</p>
    </Modal>}
  </>;
}

type Mode="keep"|"replace"|"clear";
function Editor({row,t,back,pending,conflict,error,save}:{
  row?:McpServer;t:Copy;back:()=>void;pending:string;conflict:boolean;
  error:React.ReactNode;save:(input:McpInput)=>void;
}) {
  const [name,setName]=useState(row?.name??"");
  const [url,setURL]=useState(row?.url??"");
  const [enabled,setEnabled]=useState(row?.enabled??true);
  const [mode,setMode]=useState<Mode>("keep");
  const [keys,setKeys]=useState<number[]>([]);
  const [clearing,confirmClear]=useState(false);
  const [invalid,setInvalid]=useState("");
  const next=useRef(0);
  const fields=useRef<HTMLFieldSetElement>(null);
  const busy=!!pending;
  const hasAuth=!!row?.header_names.length;
  const endpoint=mcpEndpoint(url);
  const changedURL=row && endpoint!==row.url;
  const mustReplace=hasAuth && changedURL && mode==="keep";
  const unchanged=row && !changedURL && row.name===name.trim() && row.enabled===enabled && mode==="keep";
  const cancel=t("取消","Cancel");
  const label=t("认证头","Authentication headers");
  const clear=t("清空","Clear all");
  function changeMode(value:Mode) {
    setMode(value);
    setKeys(value==="replace"?[next.current++]:[]);
    setInvalid("");
  }
  function submit() {
    if (busy || unchanged || conflict) return;
    if (!name.trim() || Array.from(name.trim()).length>80 || /\p{Cc}/u.test(name.trim()))
      return setInvalid(t("请输入 1 至 80 个字符的名称。","Enter a name of 1–80 characters."));
    if (!endpoint) return setInvalid(message(t,{code:"MCP_INVALID_URL"}));
    if (mustReplace) return setInvalid(message(t,{code:"MCP_HEADERS_REQUIRED"}));
    const input:McpInput={name:name.trim(),url:endpoint,enabled};
    if (mode==="replace") {
      const pairs=[...fields.current!.querySelectorAll(".mcp-pair")].map<[string,string]>(pair=>{
        const [key,value]=pair.querySelectorAll("input");
        return [key.value,value.value];
      });
      const headers=mcpHeaders(pairs);
      if (!headers) return setInvalid(message(t,{code:"MCP_INVALID_HEADERS"}));
      input.headers=headers;
    }
    if (mode==="clear") input.headers={};
    const body=row?mcpPatch(row,input):input;
    if (new TextEncoder().encode(JSON.stringify(body)).length>16384)
      return setInvalid(message(t,{status:413}));
    if (mode==="clear" && !clearing) return confirmClear(true);
    confirmClear(false);
    setInvalid("");
    fields.current!.querySelectorAll<HTMLInputElement>('input[type="password"]').forEach(field=>{field.value="";});
    save(input);
  }
  return <>
    <Modal className="mcp-dialog profile-canvas" title={row?t("编辑服务","Edit server"):t("添加服务","Add server")}
      close={back} closeLabel={t("关闭","Close")} dismissible={!busy} onSubmit={event=>{event.preventDefault();submit();}}
      footer={<>
        {invalid?<div className="mcp-error" role="alert">{invalid}</div>:error}
        <button type="button" className="secondary ghost" disabled={busy} onClick={back}>{cancel}</button>
        <button type="submit" className="primary" disabled={busy||unchanged||conflict||mustReplace} aria-live="polite">{pending||t("保存","Save")}</button>
      </>}>
      <fieldset ref={fields} disabled={busy||conflict} onInput={()=>setInvalid("")}>
        <div className="profile-card mcp-fields">
          <label className="field"><span>{t("名称","Name")}</span>
            <input value={name} autoComplete="off" onChange={e=>setName(e.target.value)}/></label>
          <label className="field"><span>{t("服务地址","Server URL")}</span>
            <input value={url} inputMode="url" spellCheck={false} autoComplete="off" placeholder="https://example.org/mcp"
              onChange={e=>{setURL(e.target.value);changeMode("keep");}}/></label>
          <div className="mcp-line">{t("启用","Enabled")}<Toggle label={t("启用","Enabled")} checked={enabled} onChange={setEnabled}/></div>
        </div>
        <div className="profile-card mcp-fields">
          {hasAuth?<label className="field"><span>{label}</span><small>{row.header_names.join(", ")}</small>
            <select value={mode} onChange={e=>changeMode(e.target.value as Mode)}>
              <option value="keep" disabled={!!changedURL}>{t("不修改","Keep")}</option>
              <option value="replace">{t("全部替换","Replace all")}</option>
              <option value="clear">{clear}</option>
            </select></label>:<strong>{label}</strong>}
          {mustReplace && <div className="mcp-stale" role="status">{message(t,{code:"MCP_HEADERS_REQUIRED"})}</div>}
          {keys.map((id,i)=><div key={id} className="mcp-pair">
            <input autoComplete="off" spellCheck={false} aria-label={t("认证头名称","Header name")+" "+(i+1)}
              defaultValue={row?.header_names[i]??(i===0?"Authorization":"")} placeholder={t("名称","Name")}/>
            <input type="password" autoComplete="new-password" aria-label={t("认证值","Header value")+" "+(i+1)}
              placeholder={t("认证值","Value")} onCopy={e=>e.preventDefault()} onCut={e=>e.preventDefault()}/>
            {(!hasAuth || keys.length>1) && <button type="button" className="icon-button" aria-label={t("移除认证头","Remove header")+" "+(i+1)}
              onClick={()=>keys.length===1?changeMode("keep"):setKeys(keys.filter(k=>k!==id))}><Trash2 size={16}/></button>}
          </div>)}
          {(!hasAuth || mode==="replace") && keys.length<8 && <button type="button" className="secondary ghost"
            onClick={()=>{setMode("replace");setKeys([...keys,next.current++]);}}><Plus size={16}/>{t("添加认证头","Add header")}</button>}
        </div>
      </fieldset>
    </Modal>
    {clearing && <Modal title={t("清空认证头？","Clear all headers?")} close={()=>confirmClear(false)} closeLabel={t("关闭","Close")}
      footer={<><button className="secondary ghost" onClick={()=>confirmClear(false)}>{cancel}</button>
        <button className="danger" onClick={submit}>{t("确认清空","Clear all")}</button></>}>
      <p>{t("保存后，所有派派都将不再使用这些认证信息。","Once saved, all Pais will stop using these credentials.")}</p>
    </Modal>}
  </>;
}
