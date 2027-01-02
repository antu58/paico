import {useLayoutEffect, useRef, useState} from "react";
import {ChevronDown, ChevronUp, Pencil, Plus} from "lucide-react";
import "./pai-info.css";

export function InfoNew({zh,wide}:{zh:boolean;wide:boolean}) {
  return <><Plus size={16} aria-hidden/>{wide && (zh?"新建":"New")}</>;
}

export function useInfoList<T>(items:T[], limit:number, wide:boolean, zh:boolean) {
  const [expanded,setExpanded]=useState(false);
  const extra=wide ? items.length-limit : 0;
  return {
    rows:extra>0 && !expanded ? items.slice(0,limit) : items,
    count:wide && items.length>0 && <small className="info-count">{items.length}</small>,
    expand:()=>setExpanded(true),
    toggle:extra>0 && <button type="button" className="info-fold" aria-expanded={expanded}
      onClick={e=>{
        const section=e.currentTarget.closest("section");
        setExpanded(!expanded);
        if(expanded)requestAnimationFrame(()=>section?.scrollIntoView({block:"nearest"}));
      }}>
      {expanded ? <ChevronUp size={14}/> : <ChevronDown size={14}/>}
      {expanded ? (zh?"收起":"Show less") : (zh?`展开其余 ${extra} 项`:`Show ${extra} more`)}
    </button>,
  };
}

export function InfoSummary({text,zh,disabled,edit}:{
  text?:string;zh:boolean;disabled:boolean;edit:()=>void;
}) {
  const [expanded,setExpanded]=useState(false);
  const [long,setLong]=useState(false);
  const ref=useRef<HTMLSpanElement>(null);
  useLayoutEffect(()=>{
    const el=ref.current!;
    const measure=()=>setLong(el.scrollHeight>2*parseFloat(getComputedStyle(el).lineHeight)+1);
    measure();
    const observer=new ResizeObserver(measure);
    observer.observe(el);
    return ()=>observer.disconnect();
  },[text]);
  const label=text ? (zh?"编辑简介":"Edit summary") : (zh?"添加简介":"Add summary");
  return <>
    <p><button type="button" className="info-edit" aria-label={label} aria-description={text} title={label}
      disabled={disabled} onClick={edit}>
      <span ref={ref} className={expanded?"":"info-clamped"}>{text||label}</span>
      <Pencil size={13} aria-hidden/>
    </button></p>
    {long && <button type="button" className="info-fold" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>
      {expanded ? (zh?"收起":"Show less") : (zh?"展开":"Show more")}
      {expanded ? <ChevronUp size={13}/> : <ChevronDown size={13}/>}
    </button>}
  </>;
}
