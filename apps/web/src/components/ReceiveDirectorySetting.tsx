import { useToast } from "./Toast";
import { useEffect, useState } from "react";
import { desktop } from "../desktop";

export function ReceiveDirectorySetting({lang,preview=false}:{lang:"zh"|"en";preview?:boolean}) {
 const [directory,setDirectory]=useState(preview&&!desktop?.receiveDir?"/Users/demo/Downloads":"");
 const [busy,setBusy]=useState(false);
 const {show} = useToast();
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 useEffect(()=>{
   let live=true;
   void desktop?.receiveDir?.().then(value=>{if(live)setDirectory(value);}).catch(()=>{
     if(live)show(t("无法读取接收目录。","Could not read the receiving folder."), {tone:"error"});
   });
   return()=>{live=false;};
 },[]);
 if(!desktop?.receiveDir&&!preview)return null;
 const change=async(reset:boolean)=>{setBusy(true);try{setDirectory(desktop?.receiveDir?await (reset?desktop!.resetReceiveDir!():desktop!.selectReceiveDir!()):reset?"/Users/demo/Downloads":"/Users/demo/Documents");show(t("接收目录已更新","Receiving folder updated"), {tone:"success"});}catch{show(t("无法更改接收目录，请重试。","Could not change the receiving folder. Try again."), {tone:"error"});}finally{setBusy(false);}};
 return <div><code className="transfer-path">{directory}</code>
 <div className="actions"><button type="button" className="secondary" disabled={busy} onClick={()=>void change(false)}>{t("更改目录","Change folder")}</button>
 <button type="button" className="text-button" disabled={busy} onClick={()=>void change(true)}>{t("恢复默认","Reset to default")}</button></div>
 </div>;
}
