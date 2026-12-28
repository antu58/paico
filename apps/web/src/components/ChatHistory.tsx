import {useLayoutEffect, useRef, useState, type ReactNode} from "react";
import type {Message} from "../api/models";

type Props={rows:Message[]; children:(row:Message)=>ReactNode};

// Keep the measured size of an offscreen group. An estimate is needed only
// when reopening an already paged transcript without its old DOM.
function Page({rows, children, keep}:Props & {keep:boolean}) {
  const ref=useRef<HTMLDivElement>(null);
  const [height,setHeight]=useState(()=>keep || typeof IntersectionObserver==="undefined"?0:rows.length*96);
  useLayoutEffect(()=>{
    if(keep || typeof IntersectionObserver==="undefined")return;
    const el=ref.current!;
    const observer=new IntersectionObserver(([entry])=>{
      if(entry.isIntersecting)setHeight(0);
      else if(!el.contains(document.activeElement) && !el.querySelector("dialog[open]"))
        setHeight(entry.boundingClientRect.height);
    },{root:el.closest(".chat-scroll"),rootMargin:"1600px 0px"});
    observer.observe(el);
    return ()=>observer.disconnect();
  },[keep]);
  const spacer=!keep && height>0;
  return <div className="chat-page" ref={ref} style={spacer?{height}:undefined}>
    {!spacer && rows.map(children)}
  </div>;
}

export function ChatHistory({rows,children,anchor}:Props & {anchor?:string}) {
  const pages=[];
  // A fetch prepends 48 messages. Align groups to conversation positions so
  // even a short final page cannot change the identity of the visible tail.
  const offset=((rows[0]?.position ?? 1)-1)%12;
  for(let start=0;start<rows.length;){
    const end=Math.min(rows.length,start+12-(start===0?offset:0));
    const page=rows.slice(start,end);
    const keep=start<48 || end>rows.length-18 || !!anchor && page.some(m=>m.message_id===anchor);
    pages.push(<Page key={page[0].client_message_id ?? page[0].message_id} keep={keep} rows={page}>{children}</Page>);
    start=end;
  }
  return pages;
}
