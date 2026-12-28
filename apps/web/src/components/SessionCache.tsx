import {useEffect, useState} from "react";
import type {Session, SessionCacheInfo, SkiffApi} from "../api/models";
import {sessionAttentionLabels, sessionDisplayTitle} from "../api/sessions";
import {formatStorage} from "../api/storage";
import {DialogActions, Modal} from "./overlays";

export const clearLabel=(zh:boolean)=>zh?"清理会话缓存":"Clear chat cache";

export function SessionCacheDialog({api,session,zh,close,remove,cleared}:{
  api:SkiffApi["sessionCache"];session:Session;zh:boolean;close:()=>void;
  remove?:()=>Promise<void>;cleared?:(session:Session,pending:boolean)=>void;
}) {
  const [info,setInfo]=useState<SessionCacheInfo>();
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const [attempt,retry]=useState(0);
  const [failed,setFailed]=useState(false);
  const t=(cn:string,en:string)=>zh?cn:en;
  useEffect(()=>{
    if(!api)return;
    let active=true;
    setInfo(undefined);
    setFailed(false);
    void api.get(session).then(result=>{if(active)setInfo(result);},()=>{if(active)setFailed(true);});
    return ()=>{active=false;};
  },[api,session.session_id,attempt]);
  async function confirm(){
    if(busy)return;
    setBusy(true);
    setError("");
    try {
      if(remove)await remove();
      else if(api && info){
        const result=await api.clear(session,info.version);
        cleared?.(session,result.pending);
        close();
      }
    } catch(e){
      const {code}=(e??{}) as {code?:string};
      if(code==="SESSION_CACHE_CHANGED"){
        setInfo(undefined);
        retry(n=>n+1);
        setError(t("会话文件已变化，请重新确认。","Files changed. Check the size and confirm again."));
      } else setError(code==="SESSION_CACHE_BUSY"
        ?t("会话正在执行，请等回复、传输和设备任务完成后再清理。","Wait for replies, transfers and device tasks to finish.")
        :t("清理未完成，请重试。","Couldn’t clear the cache. Try again."));
    } finally {setBusy(false);}
  }
  const lang=zh?"zh":"en", name=sessionDisplayTitle(session,lang);
  const labels=remove?sessionAttentionLabels(session,lang):[];
  return <Modal className="session-cache-dialog" title={remove?t("确认删除话题","Delete topic?"):clearLabel(zh)}
    closeLabel={t("关闭","Close")} dismissible={!busy} close={close}>
    {api && <p className="cache-size">
      {info?<>{info.estimated?t("预计可释放","Estimated space"):t("可释放空间","Space to free")} <strong>{formatStorage(info.size_bytes)}</strong></>
        :failed?<button className="text-button" onClick={()=>retry(n=>n+1)}>{t("无法获取大小，点此重试","Couldn’t get size. Retry")}</button>
        :<span role="status">{t("正在计算大小…","Checking size…")}</span>}
    </p>}
    <p>{remove?t(`删除「${name}」后，对话记录无法恢复，上传的附件和生成的临时文件会一并清理。`,
        `After you delete “${name}”, its messages can’t be recovered. Uploads and temporary files will also be cleared.`)
      :t(`仅清理「${name}」中上传的附件和生成的临时文件，保留聊天记录和记忆。`,
        `Only uploads and temporary files in “${name}” will be cleared. Messages and memory will stay.`)}
      {t("不影响项目代码和另存到其他位置的文件。"," Project code and files saved elsewhere are unaffected.")}</p>
    {info?.estimated && <p className="muted">{t("暂时无法连接的设备会在上线后自动清理。","Unavailable devices will clear their files when they reconnect.")}</p>}
    {!!labels.length && <p className="muted">{labels.join(zh?"、":", ")}</p>}
    {error && <p role="alert">{error}</p>}
    <DialogActions>
      <button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      <button className="danger" disabled={busy||!!api&&!info} onClick={()=>void confirm()}>
        {busy?t("处理中…","Working…"):remove?t("确认删除","Delete"):t("确认清理","Clear cache")}
      </button>
    </DialogActions>
  </Modal>;
}
