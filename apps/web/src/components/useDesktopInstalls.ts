import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api";
import type { AgentCapability, AgentKind, Node } from "../api/models";
import { desktop } from "../desktop";
import { useToast } from "./Toast";

type Attempt = { row: AgentCapability; timer?: number };
export const addedCLI = (node:Node,row:AgentCapability) =>
  !!(row.progress && !row.progress.error) || row.found && node.agents.find(a=>a.kind===row.engine)?.enabled!==false;
const installing = (row: AgentCapability) => row.progress?.action==="install" && !row.progress.error;
const supported = (row:AgentCapability) => row.managed && row.reason!=="unsupported";
const absent = (row:AgentCapability) => !row.found && row.status==="not_installed" && !row.reason;
const snapshot = (row: AgentCapability) => JSON.stringify([row.engine,row.found,row.status,row.reason,row.progress]);

// Each managed row is published even when absent. Only the target runner
// determines catalog membership, never the local executable or a saved switch.
export function useToolbox(node: Node|undefined, user: string|undefined, local: boolean) {
  const probes=node?.agent_probes;
  const scope=local && user && node?.online && desktop?.toolboxStatus ? JSON.stringify([user,node.node_id,node.created_at]) : "";
  const [check,setCheck]=useState<{scope:string; source:{signature:string}; failed:boolean; rows?:AgentCapability[]}>();
  const catalog=useMemo(()=>probes?.filter(supported),[probes]);
  const signature=JSON.stringify(catalog?.map(snapshot));
  const source=useMemo(()=>({signature}),[signature]);
  const current=useRef(source);
  const refresh=useRef<()=>Promise<AgentCapability[]|undefined>>(async()=>undefined);
  useEffect(()=>{current.current=source;},[source]);
  useEffect(()=>{
    if (!scope || !node || !user) {setCheck(undefined);return;}
    let live=true, last=-Infinity, pending:Promise<AgentCapability[]|undefined>|undefined;
    let timer: ReturnType<typeof setTimeout> | undefined, delay=1000;
    const read=()=>{
      if (pending) return pending;
      clearTimeout(timer);
      const start=current.current;
      last=performance.now();
      pending=desktop!.toolboxStatus!(user,node.node_id).catch(()=>undefined).then(rows=>{
        pending=undefined;
        if (!live) return;
        if (!rows) {
          timer=setTimeout(()=>{if (!document.hidden) void read();},delay);
          delay=Math.min(delay*2,30000);
        } else delay=1000;
        setCheck(previous=>!rows && previous?.scope===scope && previous.source===start
          ? previous : {scope,source:start,failed:!rows,rows});
        if (start===current.current) return rows;
      });
      return pending;
    };
    refresh.current=read;
    const foreground=()=>{if(!document.hidden && performance.now()-last>300) void read();};
    void read();
    window.addEventListener("focus",foreground);
    window.addEventListener("pageshow",foreground);
    document.addEventListener("visibilitychange",foreground);
    return ()=>{
      live=false;
      clearTimeout(timer);
      refresh.current=async()=>undefined;
      window.removeEventListener("focus",foreground);
      window.removeEventListener("pageshow",foreground);
      document.removeEventListener("visibilitychange",foreground);
    };
  },[scope]);

  const verified=scope && check?.scope===scope && check.source===source ? check : undefined;
  const initial=useMemo(()=>source,[scope]);
  const waiting=!!scope && initial===source && check?.scope!==scope;
  const failed=!!verified?.failed;
  const rows=useMemo(()=>{
    if (!verified?.rows) return waiting || failed ? catalog?.filter(row=>row.found || initial!==source && installing(row)) : catalog;
    // The local runner owns the catalog and live operations. Keep the richer
    // workspace state (login, version, models) when installation still agrees.
    return verified.rows.filter(supported).map(status=>{
      const row=catalog?.find(p=>p.engine===status.engine);
      return row && row.found && status.found && !status.reason?.startsWith("self_test")
        ? {...row,progress:status.progress} : status;
    });
  },[catalog,verified,waiting,failed,initial,source]);
  return {rows,refresh,failed,waiting};
}

// DeviceDetail is keyed by account, node and registration. Never persist
// pending rows or treat an accepted request as proof of installation.
export function useDesktopInstalls(node: Node, enabled: boolean, offline: boolean, lang: "zh"|"en", localUser?:string) {
  const {show} = useToast();
  const online = enabled && node.online && !offline;
  const tasks = useRef(new Map<AgentKind, Attempt>());
  const [pending,setPending] = useState<AgentCapability[]>([]);
  const {rows,refresh,failed,waiting} = useToolbox(enabled?node:undefined,localUser,online);
  const previous = useRef(rows);
  const failure = () => show(lang==="zh"?"启用失败，请点 + 重试":"Couldn’t enable the agent. Select + to retry.",{tone:"error"});

  function finish(task: Attempt) {
    if (tasks.current.get(task.row.engine)!==task) return false;
    clearTimeout(task.timer);
    tasks.current.delete(task.row.engine);
    setPending(rows=>rows.filter(row=>row!==task.row));
    return true;
  }

  useEffect(()=>{
    const current = tasks.current;
    if (!online) setPending([]);
    return ()=>{
      for (const task of current.values()) clearTimeout(task.timer);
      current.clear();
    };
  },[online]);

  useEffect(()=>{
    const old=previous.current;
    previous.current=rows;
    if (!online) return;
    for (const task of tasks.current.values()) {
      if (!failed && rows && !rows.some(r=>r.engine===task.row.engine)) finish(task);
    }
    for (const row of rows||[]) {
      const before=old?.find(p=>p.engine===row.engine);
      if (before && snapshot(before)===snapshot(row)) continue;
      const task=tasks.current.get(row.engine);
      const error=!row.found && row.progress?.error && (task || before && installing(before));
      if (task && (row.found || installing(row) || error)) finish(task);
      if (error) failure();
    }
  },[rows,online,failed]);

  async function install(row: AgentCapability) {
    if (!online || tasks.current.has(row.engine) || !absent(row) || installing(row)) return;
    const task: Attempt = {row};
    tasks.current.set(row.engine,task);
    setPending(rows=>[...rows,row]);
    try {
      await api.manageNodeCLI(node.node_id,row.engine,"install");
      if (tasks.current.get(row.engine)!==task) return;
      // A fast retry ending with the same error may produce no changed snapshot.
      task.timer=window.setTimeout(async()=>{
        const fresh = await refresh.current();
        if (!finish(task)) return;
        const result=fresh?.find(p=>p.managed && p.engine===row.engine);
        if (!result || !result.found && !absent(result) && !installing(result)) show(lang==="zh"?"暂时无法确认启用状态":"Couldn’t confirm whether the agent is enabled.",{tone:"error"});
        else if (!result.found && !installing(result)) failure();
      },5000);
    } catch {
      if (finish(task)) failure();
    }
  }

  const idle = rows?.filter(row=>!pending.some(p=>p.engine===row.engine));
  const visible = idle?.filter(row=>addedCLI(node,row) && (row.found || online)) || [];
  const candidates = idle?.filter(row=>row.found ? !addedCLI(node,row) : absent(row) && (!row.progress || row.progress.error));
  const unknown = !candidates?.length && idle?.some(row=>!row.found && !absent(row) && !installing(row));
  return {pending,candidates,failed:failed || unknown,waiting,visible:visible.concat(online?pending:[]),install};
}
