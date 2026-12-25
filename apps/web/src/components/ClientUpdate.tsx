import {useEffect, useRef, useState} from "react";
import {Laptop, Server} from "lucide-react";
import {api} from "../api";
import {authIdentity} from "../api/auth";
import type {Node} from "../api/models";
import {nodeDisplayName} from "../api/nodeNames";
import {Modal} from "./ui";

const stages:Record<string,[string,string]>={
  checking:["正在检查更新","Checking for updates"],
  downloading:["正在下载更新","Downloading update"],
  verifying:["正在校验更新包","Verifying update"],
  draining:["引擎待当前任务完成后自动切换","The engine will switch automatically when current tasks finish"],
  installing:["正在安装更新","Installing update"],
  current:["已是最新版本","Up to date"],
  failed:["上次更新失败，可重新检查。","Update failed. Check again."],
  updated:["客户端已更新","Client updated"],
  rolled_back:["上次更新未完成，已恢复原版本。","Update rolled back to the previous version."],
};

export function useClientUpdate(node:Node, offline:boolean, lang:"zh"|"en", onUpdateAccepted?:()=>void, pending=false) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [open,setOpen]=useState(false);
  const [sending,setSending]=useState(false);
  const [error,setError]=useState("");
  const identity=useRef("");
  const busy=useRef(false);
  const update=node.node_update;
  const desktop=!node.device_type||node.device_type==="desktop";
  const visible=node.type==="device"&&!node.ephemeral&&node.owned&&(desktop||node.device_type==="server");
  const supported=desktop&&update?.self_update;
  const online=node.online&&!offline;
  const reported=node.update_status||update?.result;
  useEffect(()=>setError(""),[reported,online,update?.compatibility,supported]);
  const stage=online?reported:undefined;
  const active=!!stage&&["checking","downloading","verifying","draining","installing"].includes(stage);
  const managing=node.agent_probes?.some(p=>p.managed&&p.progress&&!p.progress.error);
  const blocked=!online||!supported||active||sending||managing;
  const manual=t("此设备不支持远程更新，请在电脑上手动更新。","Remote updates are unavailable. Update manually on the computer.");
  const unavailable=t("设备连接已断开，请重新连接。","Device disconnected. Reconnect and try again.");
  const status=(stage&&stages[stage]?.[lang==="zh"?0:1])||
    (update?.compatibility==="update_required"?t("客户端版本过低，更新后才能接收新任务。","Update the client to receive new tasks."):"");
  async function submit() {
    if(pending||blocked||busy.current||!visible)return;
    if(api.mode==="remote"&&identity.current!==authIdentity()){setOpen(false);return;}
    busy.current=true;
    setSending(true);
    setError("");
    try {
      await api.triggerNodeUpdate(node.node_id);
      onUpdateAccepted?.();
    } catch(e) {
      const reason=e instanceof Error?e.message:"";
      setError(reason.startsWith("UNSUPPORTED")?manual:
        reason==="device already updating"?t("设备正在更新，请稍候。","An update is already in progress."):
        reason==="device disconnected"||reason==="device offline or unavailable"?unavailable:
        reason==="device not found"||reason==="owner required"?t("设备不存在或无权更新。","Device not found or permission denied."):
        t("无法确认请求结果，请稍后再检查。","Could not confirm the request. Check again later."));
    } finally {
      busy.current=false;
      setSending(false);
    }
  }
  return {
    active:active||sending,
    onUpdate:visible?()=>{identity.current=api.mode==="remote"?authIdentity():"";setOpen(true);}:undefined,
    updateAvailable:!!(visible&&!blocked&&update?.compatibility==="update_available"&&!stage),
    notice:visible&&online&&!open&&status&&stage!=="current"&&stage!=="updated"&&<div className="small" role="status">{status}</div>,
    panel:visible&&open&&<Modal title={t("客户端更新","Client update")} className="maintenance-modal" closeLabel={t("关闭","Close")} close={()=>setOpen(false)}
      footer={<button className="primary" disabled={blocked} onClick={submit}>
        {active?status:sending?t("正在提交…","Sending…"):t("检查并更新","Check and update")}
      </button>}>
      <div className="maintenance-card">
        <div className="maintenance-summary">
          {desktop?<Laptop/>:<Server/>}
          <div><strong>{nodeDisplayName(node,lang)}</strong><small>{desktop?t("派派协作桌面端","PaiCo desktop"):t("派派协作客户端","PaiCo client")}</small></div>
          <span>{update?.client_version||t("版本未知","Version unknown")}</span>
        </div>
      </div>
      <div className="maintenance-note" role="status">
        {!online?t("设备离线，上线后再检查。","Device offline. Check again when online."):
          !supported?manual:error||(active?t("可以关闭面板，更新会继续。","You can close this panel while the update continues."):
          managing?t("请等待智能体维护完成。","Wait for agent maintenance to finish."):status)}
      </div>
    </Modal>,
  };
}
