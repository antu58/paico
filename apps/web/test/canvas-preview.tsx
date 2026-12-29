// Standalone, trusted test UI. Never load author HTML, real sessions or remote resources.
import { useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { ArrowUp, Moon, Sun } from "lucide-react";
import { CanvasResource } from "../src/components/CanvasResource";
import { CanvasState, type FrozenCanvas } from "../src/api/canvasState";
import { canvasSpec, type CanvasClient } from "../src/api/canvasHost";
import type { Message } from "../src/api/models";
import fixture from "../../../tests/fixtures/canvas/v1.json";
import "../src/components/MessageResource.css";
import "./canvas-preview.css";

const initial=[{radius:12,width:144},{focus:"B"}];
function Sample({index,report}:{index:number;report:(state:object)=>void}) {
  const [style,setStyle]=useState(initial[0]),[focus,setFocus]=useState("B");
  return index===0 ? <div className="sample">
    <div className="example"><strong style={{width:style.width,borderRadius:style.radius}}>开始创作</strong></div>
    {(["radius","width"] as const).map(key=><label key={key}>{key==="radius"?"圆角":"宽度"}
      <input type="range" min={key==="radius"?0:100} max={key==="radius"?22:220} value={style[key]}
        onChange={e=>{const next={...style,[key]:+e.target.value};setStyle(next);report(next);}}/>
      <output>{style[key]} px</output></label>)}
  </div> : <div className="sample">
    <b>三个方案的完成率</b>
    {[64,82,75].map((n,i)=>{
      const id="ABC"[i];
      return <button key={id} className="bar" aria-pressed={focus===id}
        onClick={()=>{setFocus(id);report({focus:id});}}>
        {id}<span><i style={{width:n+"%"}}/></span>{n}%
      </button>;
    })}
  </div>;
}

const state=new CanvasState("example","chat",()=>true,async s=>({...s,state_rev:s.base_rev+1}),()=>{});
const client:CanvasClient={state,async authorize(spec,instance) {
  const index=spec.message_id==="m"?0:1, source={},origin="local-fixture";
  let root:Root|undefined,seq=0,timer:number|undefined,last:(()=>void)|undefined;
  function drain() { clearTimeout(timer); timer=undefined; last?.(); last=undefined; }
  return {source,origin,grant:{...spec,owner:"example",session:"chat",schema:1,verified:true,instance,assets:[]},saved:{...spec,state:JSON.stringify(initial[index]),edit_id:"seed",state_rev:0},
    present(node,receive) {
      root=createRoot(node);
      root.render(<Sample index={index} report={value=>{
        last=()=>receive({source,origin,version:spec.version,instance,seq:++seq,change:"public-user",
          data:JSON.stringify({type:"state",json:JSON.stringify(value)})});
        timer??=window.setTimeout(drain,50);
      }}/>);
    },
    async flush(){drain();},restore(){},theme(){},close(){clearTimeout(timer);queueMicrotask(()=>root?.unmount());}};
}};

function Demo() {
  const [opened,open]=useState<string>();
  const [dark,theme]=useState(false),[offline,setOffline]=useState(false);
  const [text,draft]=useState("就按我调好的继续"),[receipt,setReceipt]=useState("");
  const [pending,hold]=useState<{key:string;canvas?:FrozenCanvas;text:string}>();
  async function send() {
    const key=pending?.key??crypto.randomUUID();
    const intent=pending??{key,canvas:await state.freeze(key),text};
    const rows=intent.canvas?.payload("example","chat",key)??[];
    if (offline) {hold(intent);setReceipt("离线，尚未发送");return;}
    intent.canvas?.accept(key,rows.map(s=>({...s,state_rev:s.base_rev+1})));
    hold(undefined);
    setReceipt("模拟回执 · "+intent.text+" · "+(rows.map(row=>{
      const s=row.state as typeof initial[number];
      return s.focus ? "方案 "+s.focus : "圆角 "+s.radius+" px，宽度 "+s.width+" px";
    }).join(" · ")||"无新改动"));
  }
  return <main>
    <header><strong>派派协作</strong><small>本地交互演示</small>
      <button onClick={()=>setOffline(!offline)}>{offline?"恢复连接":"模拟断网"}</button>
      <button aria-label="切换主题" onClick={()=>{theme(!dark);document.documentElement.dataset.theme=dark?"light":"dark";}}>
        {dark?<Sun size={17}/>:<Moon size={17}/>}</button>
    </header>
    {["拖动滑块，看看按钮的样式。","点选条形图，选出想继续比较的方案。"].map((content,i)=>{
      const id=i?"chart":"m";
      const message={...fixture,message_id:id,resource_card:{...fixture.resource_card,id}} as Message;
      return <article key={id}><b>派派</b><p>{content}</p>
        <section className="message-resource">
        <button className="file-link" onClick={()=>open(id)}>{id}.html</button>
        {opened===id&&<CanvasResource title={id+".html"} owner="example" session="chat" client={client} spec={canvasSpec(message)!} zh actions={null} close={()=>open(undefined)}>
          <p>原件预览 · 本地示例</p>
        </CanvasResource>}
        </section>
      </article>;
    })}
    <footer>
      {receipt&&<p role="status">{receipt}</p>}
      <div><input aria-label="消息" value={text} readOnly={!!pending} onChange={e=>draft(e.target.value)}
        onKeyDown={e=>{if(e.key==="Enter"&&!e.nativeEvent.isComposing&&text.trim())void send();}}/>
        <button className="send" disabled={!text.trim()} onClick={send} aria-label={pending?"重发":"模拟发送"}>
          {pending?"重发":<ArrowUp size={19}/>}</button></div>
    </footer>
  </main>;
}
createRoot(document.getElementById("root")!).render(<Demo/>);
