import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api";
import type { AgentCapability, AgentKind, Node } from "../api/models";
import { useToast } from "./Toast";

type Attempt = { row: AgentCapability; timer?: number };
const installing = (row: AgentCapability) => row.progress?.action==="install" && !row.progress.error;
const snapshot = (row: AgentCapability) => JSON.stringify([row.engine,row.found,row.status,row.progress]);

const unverified = (rows: AgentCapability[]) => new Map<string,AgentCapability|undefined>(
  rows.filter(row=>row.managed && !row.found && installing(row)).map(row=>[snapshot(row),undefined])
);

// DeviceDetail is keyed by account, node and registration. Only bridge the
// gap between pressing Install and the first runner report in this view.
export function useDesktopInstalls(node: Node, enabled: boolean, offline: boolean, lang: "zh"|"en") {
  const {show} = useToast();
  const online = enabled && node.online && !offline;
  const tasks = useRef(new Map<AgentKind, Attempt>());
  const [pending,setPending] = useState<AgentCapability[]>([]);
  const probes = node.agent_probes || [];
  const previous = useRef(probes);
  const [checks,setChecks] = useState(()=>unverified(probes));
  const failure = () => show(lang==="zh"?"安装失败，请从 + 重试":"Installation failed. Retry from +.",{tone:"error"});

  function finish(task: Attempt) {
    if (tasks.current.get(task.row.engine)!==task) return false;
    clearTimeout(task.timer);
    tasks.current.delete(task.row.engine);
    setPending(rows=>rows.filter(row=>row!==task.row));
    return true;
  }

  useEffect(()=>{
    const current = tasks.current;
    let live = true;
    if (!online) setPending([]);
    else if (checks.size) {
      // A cached heartbeat can outlive its runner. Verify once on entry.
      void api.probeNodeAgents(node.node_id).then(rows=>{
        if (!live) return;
        setChecks(old=>{
          const next=new Map(old);
          for (const p of probes) {
            const key=snapshot(p);
            if (old.has(key)) next.set(key,rows.find(r=>r.managed && r.engine===p.engine));
          }
          return next;
        });
      }).catch(()=>{});
    }
    return ()=>{
      live=false;
      for (const task of current.values()) clearTimeout(task.timer);
      current.clear();
    };
  },[online]);

  useEffect(()=>{
    if (!enabled) return;
    const old = previous.current;
    previous.current = probes;
    if (!online) {
      setChecks(unverified(probes));
      return;
    }
    // A newer report supersedes any one-off scan, including on cancellation.
    if (checks.size) setChecks(current=>new Map([...current].filter(([key])=>probes.some(p=>snapshot(p)===key))));
    for (const row of probes) {
      if (!row.managed) continue;
      const before = old.find(p=>p.engine===row.engine);
      const task = tasks.current.get(row.engine);
      const changed = !before || snapshot(before)!==snapshot(row);
      if (!changed && !row.found) continue;
      const failed = !row.found && row.progress?.error && (task || before && installing(before));
      if (task && (row.found || installing(row) || failed)) finish(task);
      if (failed) failure();
    }
  },[node.agent_probes,online,enabled]);

  async function install(row: AgentCapability) {
    if (!online || tasks.current.has(row.engine) || installing(row)) return;
    const task: Attempt = {row};
    tasks.current.set(row.engine,task);
    setPending(rows=>[...rows,row]);
    try {
      await api.manageNodeCLI(node.node_id,row.engine,"install");
      if (tasks.current.get(row.engine)!==task) return;
      // 202 only acknowledges the request. A fast retry ending with the
      // same error may produce no changed snapshot.
      task.timer=window.setTimeout(async()=>{
        const fresh = await api.probeNodeAgents(node.node_id).catch(()=>undefined);
        if (!finish(task)) return;
        if (!fresh) {
          show(lang==="zh"?"无法确认安装状态，请重新扫描":"Could not confirm installation. Rescan agents.",{tone:"error"});
          return;
        }
        const result=fresh.find(p=>p.managed && p.engine===row.engine);
        const source=previous.current.find(p=>p.engine===row.engine);
        if (result && source) setChecks(rows=>new Map(rows).set(snapshot(source),result));
        if (!result?.found && (!result || !installing(result))) failure();
      },5000);
    } catch {
      if (finish(task)) failure();
    }
  }

  const rows = useMemo(()=>checks.size ? probes.map(p=>checks.get(snapshot(p)) || p) : probes,[node.agent_probes,checks]);
  const visible = rows.filter(row=>{
    if (!row.managed || pending.some(p=>p.engine===row.engine)) return false;
    if (row.found) return true;
    const key = snapshot(row);
    return online && installing(row) && (!checks.has(key) || !!checks.get(key));
  });
  return {pending,rows,visible:visible.concat(online?pending:[]),install};
}
