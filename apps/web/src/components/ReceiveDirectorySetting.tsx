import { useEffect, useState } from "react";
import { desktop } from "../desktop";

export function ReceiveDirectorySetting({lang,preview=false}:{lang:"zh"|"en";preview?:boolean}) {
 const [directory,setDirectory]=useState(preview&&!desktop?.receiveDir?"/Users/demo/Downloads":"");
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 useEffect(()=>{let live=true;void desktop?.receiveDir?.().then(value=>{if(live)setDirectory(value);}).catch(e=>{if(live)setError(String(e));});return()=>{live=false;};},[]);
 if(!desktop?.receiveDir&&!preview)return null;
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const change=async(reset:boolean)=>{setBusy(true);setError("");try{setDirectory(desktop?.receiveDir?await (reset?desktop!.resetReceiveDir!():desktop!.selectReceiveDir!()):reset?"/Users/demo/Downloads":"/Users/demo/Documents");}catch(e){setError(String(e));}finally{setBusy(false);}};
 return <div><code className="transfer-path">{directory}</code>
 <div className="actions"><button type="button" className="secondary" disabled={busy} onClick={()=>void change(false)}>{t("更改目录","Change folder")}</button>
 <button type="button" className="text-button" disabled={busy} onClick={()=>void change(true)}>{t("恢复默认","Reset to default")}</button></div>
 {error&&<p role="alert" className="danger-text small">{error}</p>}</div>;
}
