import {desktop} from "../desktop";
import {gateway} from "./auth";

const metrics=["fast","medium","slow","timeout","connected","disconnect","conflict","failure","stall","silent","crash","dispatch","compression"] as const;
const consentPreference="paico.health.v1";
export const available=import.meta.env.VITE_ANONYMOUS_HEALTH==="1";
const pending=new Set<AbortController>();
export function enabled(){
  try{return available && localStorage.getItem(consentPreference)==="on";}catch{return false;}
}
type Clock={since:number}|{elapsed:number};
const clocks=new Map<Clock,ReturnType<typeof setTimeout>>();
let active=enabled();
export function observe(before?:Clock,after?:Clock,visible=false){
  if(!active||before===after)return;
  if(before && clocks.has(before)){
    clearTimeout(clocks.get(before));
    clocks.delete(before);
    if(visible && "since" in before){
      const ms=performance.now()-before.since;
      report(ms<1000?"fast":ms<5000?"medium":ms<30000?"slow":"timeout");
    }
  }
  if(!before && after && "since" in after && clocks.size<32){
    clocks.set(after,setTimeout(()=>{
      if(clocks.delete(after) && !document.hidden)report("timeout");
    },30000));
  }
}
let observer:PerformanceObserver|undefined;
function apply(on:boolean){
  active=on;
  observer?.disconnect();
  void desktop?.healthConsent?.(on).then(crashed=>{if(crashed && on)report("crash");}).catch(()=>{});
  if(!on){
    for(const controller of pending)controller.abort();
    pending.clear();
    for(const timer of clocks.values())clearTimeout(timer);
    clocks.clear();
    return;
  }
  try{
    observer=new PerformanceObserver(list=>{
      if(!document.hidden && list.getEntries().some(task=>task.duration>=250))report("stall");
    });
    observer.observe({type:"longtask"});
  }catch{/* Long tasks are optional. */}
}
export function consent(on:boolean){
  if(!available)return;
  try{localStorage.setItem(consentPreference,on?"on":"off");}catch{on=false;}
  apply(on);
}
if(available){
  apply(active);
  globalThis.addEventListener?.("storage",event=>{if(!event.key||event.key===consentPreference)apply(enabled());});
}
export function report(metric:typeof metrics[number]){
  if(!active||!enabled()||!metrics.includes(metric)||pending.size>=4)return;
  const controller=new AbortController();
  const timer=setTimeout(()=>controller.abort(),3000);
  const done=()=>{clearTimeout(timer);pending.delete(controller);};
  try{
    const body=["1",desktop?"desktop":"web",Math.floor(Date.now()/60000),crypto.randomUUID().replaceAll("-",""),metric].join(".");
    pending.add(controller);
    void fetch(new URL("/health-count",gateway),{method:"POST",headers:{"Content-Type":"text/plain"},body,credentials:"omit",referrerPolicy:"no-referrer",redirect:"error",cache:"no-store",signal:controller.signal})
      .then(done,done);
  }catch{done();}
}
