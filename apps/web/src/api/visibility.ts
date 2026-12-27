import {authorizedFetch} from "./auth";
import {desktop} from "../desktop";

const id = () => crypto.randomUUID().replaceAll("-", "");
let scene = "", lastInput = 0, visible = "", seq = 0, lastWake = 0;
let stream: {base:string; installation:string; generation:string} | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
export function viewStream(base:string) {
  scene ||= id();
  const generation=id();
  const key="paico.view.installation";
  let installation=id();
  try {
    installation=localStorage.getItem(key)||installation;
    localStorage.setItem(key,installation);
  } catch { /* Use an ephemeral installation when storage is unavailable. */ }
  return {
    header:[installation,scene,generation].join(":"),
    ready(){stream={base,installation,generation}; if(visible)void report();},
    close(){if(stream?.generation===generation){stream=undefined; clearTimeout(timer);}}
  };
}

const covered=()=>!!document.querySelector('[aria-modal="true"],dialog[open]');
export function canReadChat() {
  return document.visibilityState==="visible" && document.hasFocus() && !covered();
}

export async function viewing() {
  if (!visible || !canReadChat()) return 60000;
  const idle=desktop ? await desktop.viewIdle?.().catch(()=>60000) ?? 60000 : Date.now()-lastInput;
  return Math.min(60000,Math.max(0,idle));
}

let typing=false, lastReport=0;
let stopped: ReturnType<typeof setTimeout> | undefined;
export function composerTyping(active:boolean) {
  clearTimeout(stopped);
  if(active)stopped=setTimeout(()=>composerTyping(false),4000);
  if(typing===active&&(!active||Date.now()-lastReport<2000))return;
  typing=active;
  lastReport=Date.now();
  void report();
}

async function report() {
  clearTimeout(timer);
  timer=undefined;
  const current=stream;
  if(!current)return;
  const number=++seq;
  const idle=await viewing();
  if(current!==stream||number!==seq)return;
  const active=idle<60000;
  const {installation,generation,base}=current;
  const body={installation,scene,generation,seq:number,typing:active&&typing,idle_ms:idle,visible_session_id:active?visible:""};
  if(active)timer=setTimeout(report,Math.min(12000,60000-idle));
  void authorizedFetch(base.replace(/\/$/,"")+"/api/v1/notifications/visibility",{
    method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body),keepalive:true
  }).catch(()=>{});
}

export function displayChat(session:string|null, onVisibility?:(visible:boolean)=>void) {
  visible=session||"";
  const changed=()=>{onVisibility?.(canReadChat());void report();};
  changed();
  const input=(e:Event)=>{
    if(!e.isTrusted)return;
    const wake=Date.now()-lastInput>=50000;
    lastInput=Date.now();
    if(wake||(!timer&&lastInput-lastWake>=1000)){lastWake=lastInput;changed();}
  };
  const inputs=["pointerdown","pointermove","keydown","wheel","click"];
  const states=["focus","blur","pageshow","pagehide"];
  inputs.forEach(k=>window.addEventListener(k,input,{passive:true}));
  states.forEach(k=>window.addEventListener(k,changed));
  document.addEventListener("visibilitychange",changed);
  const off=desktop?.onViewChange?.(changed);
  let wasCovered=covered();
  const observer=new MutationObserver(()=>{
    const next=covered();
    if(wasCovered!==next){wasCovered=next;changed();}
  });
  observer.observe(document.body,{childList:true,subtree:true,attributeFilter:["open","aria-modal"]});
  return ()=>{
    observer.disconnect();off?.();
    inputs.forEach(k=>window.removeEventListener(k,input));
    states.forEach(k=>window.removeEventListener(k,changed));
    document.removeEventListener("visibilitychange",changed);
    visible="";composerTyping(false);void report();
  };
}

// The same outbox event can arrive on several tabs or after reconnection.
export async function presentOnce(id:string, show:()=>void) {
  const key="paico.notice."+id;
  const present=()=>{
    try {
      if(localStorage.getItem(key))return;
      localStorage.setItem(key,String(Date.now()));
      for(const k of Object.keys(localStorage))if(k.startsWith("paico.notice.")&&Number(localStorage.getItem(k))<Date.now()-3600000)localStorage.removeItem(k);
    } catch { /* In-memory dedup remains active in private contexts. */ }
    show();
  };
  if(navigator.locks)await navigator.locks.request(key,present);else present();
}
