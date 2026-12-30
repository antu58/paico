import { useEffect, useId, useRef, useState, type PointerEvent, type ReactNode } from "react";
import { ArrowUpRight, ChevronDown, Pause, Play, Table2 } from "lucide-react";
import type { MediaTimeline } from "../api/messageResources";
import "./MediaTimeline.css";

type Selection={minute:number; table?:boolean; playing?:boolean};
export type Playback=MediaTimeline & Selection & {
  zh:boolean; start:number; end:number; anchor:string;
  set:(change:Partial<Selection>)=>void;
};

const time=(n:number)=>String(Math.floor(n/60)).padStart(2,"0")+":"+String(n%60).padStart(2,"0");
const reveal=(id:string)=>document.getElementById(id)?.scrollIntoView?.({block:"center",behavior:"smooth"});

// One playhead per work version in this answer. The page only ever receives
// the public minute. Neither scripts nor host messages participate in chat.
export function usePlayback(zh:boolean) {
  const prefix=useId();
  const [states,select]=useState<Record<string,Selection>>({});
  const [active,play]=useState<{path:string;start:number;end:number}>();
  const minute=active && states[active.path]?.minute;
  useEffect(()=>{
    if(!active || minute===undefined)return;
    const {path,start,end}=active;
    const stop=()=>play(undefined);
    const tick=setTimeout(()=>{
      const next=Math.min(end,minute+Math.max(1,Math.round((end-start)/192)));
      select(all=>({...all,[path]:{...all[path],minute:next}}));
      if(next===end)stop();
    },90);
    document.addEventListener("visibilitychange",stop);
    return ()=>{clearTimeout(tick);document.removeEventListener("visibilitychange",stop);};
  },[active,minute]);
  return (path:string,series:MediaTimeline,has:(id:string)=>boolean):Playback|undefined=>{
    const {points,initial,unit}=series;
    if(typeof unit!=="string" || !unit.trim() || !Number.isInteger(initial) || !Array.isArray(points) || points.length<2 ||
        !points.every((p,i)=>Number.isInteger(p?.minute) && p.minute>(points[i-1]?.minute??-1) && p.minute<1440 &&
          Number.isFinite(p.value) && (p.label===undefined || typeof p.label==="string") &&
          (p.image?has(p.image):i>0 && i<points.length-1)))return;
    const start=points[0].minute,end=points.at(-1)!.minute;
    if(initial<start || initial>end)return;
    return {...series,zh,start,end,anchor:prefix+path,minute:states[path]?.minute??initial,table:states[path]?.table,
      playing:active?.path===path,set:({playing,...change})=>{
        if(playing!==undefined)play(playing?{path,start,end}:undefined);
        select(all=>({...all,[path]:{...all[path]??{minute:initial},...change}}));
      }};
  };
}

export function TimelineControls({state}:{state:Playback}) {
  const {zh,minute,start,end,set,playing}=state;
  const label=state.points.reduce((a,b)=>Math.abs(a.minute-minute)<=Math.abs(b.minute-minute)?a:b).label;
  return <span className="media-controls">
    <button type="button" aria-label={playing?(zh?"暂停":"Pause"):(zh?"播放":"Play")}
      onClick={()=>set({playing:!playing,minute:minute===end?start:minute})}>
      {playing?<Pause size={16} fill="currentColor"/>:<Play size={16} fill="currentColor"/>}
    </button>
    <input type="range" min={start} max={end} value={minute} aria-label={zh?"时间轴":"Timeline"} aria-valuetext={time(minute)}
      onChange={e=>set({minute:e.target.valueAsNumber,playing:false})}/>
    <time>{time(minute)}</time>{label && <small>{label}</small>}
  </span>;
}

type Part={state:Playback; label:ReactNode; image:ReactNode; part:string};
export function TimelinePart({state,label,image,part}:Part) {
  const {zh,minute,start,end,set,anchor,table}=state;
  if(part==="cover")return <span className="media-cover" id={anchor}>{image}<TimelineControls state={state}/></span>;
  if(part==="poster")return <span className="media-poster">{image}<strong>{label}<ArrowUpRight size={20}/></strong></span>;
  const jump=(minute:number)=>{set({minute,playing:false});reveal(anchor);};
  if(part==="chart")return <Chart {...{state,image,jump}}/>;
  if(part==="table")return <button className="inline-result-link" type="button" aria-expanded={!!table}
    onClick={()=>{set({table:true});requestAnimationFrame(()=>reveal(anchor+"-data"));}}>{label}<Table2 size={15}/></button>;
  const target=part==="time"?minute:Number(part.slice(3));
  if(!Number.isInteger(target) || target<start || target>end)return <>{label}</>;
  return <button className="inline-result-link" type="button" title={zh?"查看此时画面":"View this moment"}
    onClick={()=>jump(target)}>{part==="time"?time(minute):label}</button>;
}

function Chart({state,image,jump}:{state:Playback;image:ReactNode;jump:(minute:number)=>void}) {
  const {zh,points,minute,unit,table,start,end,set,anchor}=state;
  const values=points.map(p=>p.value),lo=Math.min(...values),hi=Math.max(...values);
  const display=(n:number)=>n.toLocaleString(undefined,{maximumFractionDigits:values.every(Number.isInteger)?0:2});
  const fill=useId();
  const x=(m:number)=>100*(m-start)/(end-start);
  const y=(v:number)=>hi===lo?56:94-70*((v-lo)/(hi-lo));
  const next=Math.max(1,points.findIndex(p=>p.minute>=minute));
  const a=points[next-1],b=points[next];
  const t=(minute-a.minute)/(b.minute-a.minute);
  const value=a.value+(b.value-a.value)*t*t*(3-2*t);
  // A cubic with horizontal tangents and linear time, shared by the readout.
  const path=points.map(({minute:m,value:v},i)=>{
    if(!i)return `M0 ${y(v)}`;
    const prev=points[i-1],dx=(x(m)-x(prev.minute))/3;
    return `C${x(m)-2*dx} ${y(prev.value)} ${x(m)-dx} ${y(v)} ${x(m)} ${y(v)}`;
  }).join(" ");
  const origin=useRef({x:0,y:0});
  const scrub=(event:PointerEvent<HTMLSpanElement>)=>{
    const rect=event.currentTarget.getBoundingClientRect();
    set({playing:false,minute:Math.round(start+(end-start)*Math.min(1,Math.max(0,(event.clientX-rect.left)/rect.width)))});
  };
  const caption=time(minute)+" · "+display(value);
  return <span className="media-chart">
    <span className="media-reading">
      {image}
      <strong>{display(value)}</strong><small>{unit}</small>
      <button type="button" className="media-expand" aria-label={zh?"数据表":"Data table"} aria-expanded={!!table} onClick={()=>set({table:!table})}>
        <Table2 size={17}/><ChevronDown size={14}/>
      </button>
    </span>
    <span className="media-plot" role="slider" tabIndex={0} aria-label={unit} aria-valuemin={start} aria-valuemax={end}
      aria-valuenow={minute} aria-valuetext={caption}
      onKeyDown={e=>{
        const n=({ArrowLeft:minute-1,ArrowRight:minute+1,Home:start,End:end} as Record<string,number>)[e.key];
        if(n!==undefined){e.preventDefault();set({minute:Math.min(end,Math.max(start,n)),playing:false});}
      }}
      onPointerDown={e=>{
        e.currentTarget.setPointerCapture(e.pointerId);
        origin.current={x:e.clientX,y:e.clientY};
        if(e.pointerType==="mouse")scrub(e);
      }}
      onPointerMove={e=>{
        const {x,y}=origin.current;
        if(e.pointerType==="mouse" || (e.currentTarget.hasPointerCapture(e.pointerId) && Math.abs(e.clientX-x)>Math.abs(e.clientY-y)))scrub(e);
      }}
      onPointerUp={scrub}>
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden>
        <defs><linearGradient id={fill} x2="0" y2="1"><stop stopColor="currentColor" stopOpacity=".22"/>
          <stop offset="1" stopColor="currentColor" stopOpacity=".015"/></linearGradient></defs>
        {[24,47,70,94].map(v=><path key={v} d={`M0 ${v}H100`} stroke="var(--line)" strokeDasharray="3 4" vectorEffect="non-scaling-stroke"/>)}
        <path d={path+"V94H0Z"} fill={`url(#${fill})`}/>
        <path d={path} fill="none" stroke="currentColor" strokeWidth="2.3" vectorEffect="non-scaling-stroke"/>
      </svg>
      <span className="media-line" style={{left:x(minute)+"%"}}/>
      <span className="media-pin" style={{left:x(minute)+"%",top:y(value)+"%"}}/>
      <output style={{left:`clamp(56px,${x(minute)}%,100% - 56px)`}}>{caption}</output>
    </span>
    <span className="media-legend">{Array.from({length:Math.min(5,end-start+1)},(_,i)=>
      <span key={i}>{time(start+Math.round((end-start)*i/Math.min(4,end-start)))}</span>)}</span>
    {table && <span role="table" className="media-data" id={anchor+"-data"}>
      <span role="row"><span role="columnheader">{zh?"时间":"Time"}</span><span role="columnheader">{zh?"说明":"Note"}</span>
        <span role="columnheader">{unit}</span></span>
      {points.map(p=><span role="row" key={p.minute} aria-current={p.minute===minute}>
        <span role="cell"><button type="button" className="inline-result-link" onClick={()=>jump(p.minute)}>{time(p.minute)}</button></span>
        <span role="cell">{p.label}</span><span role="cell">{display(p.value)}</span></span>)}
    </span>}
  </span>;
}
