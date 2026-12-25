import {useEffect, useId, useLayoutEffect, useRef, useState} from "react";
import {AppWindow, ChevronLeft, ChevronRight, Clock3, Monitor, Smartphone, Tablet} from "lucide-react";
import type {Seat} from "../api/seats";
import type {Lang} from "../preferences";
import type {HostExtensions} from "./HostExtensions";
import {Modal, topDialog} from "./overlays";
import "./seat-gate.css";

type Props = {
  seat: Seat;
  lang: Lang;
  subscription?: NonNullable<HostExtensions["registered"]>["seat.subscription"];
  swap: (seatId:string)=>void;
  cancel: ()=>void;
  refresh: ()=>void;
  busy: "swap"|"cancel"|"retry"|null;
  error: boolean;
};
type Device = Seat["devices"][number];
const icons = {desktop:Monitor, phone:Smartphone, tablet:Tablet, web:AppWindow};

function DeviceOrbit() {
  const gradient=useId();
  return <svg className="seat-orbit" aria-hidden viewBox="0 0 400 320" fill="none">
    <linearGradient id={gradient} x2=".65" y2="1">
      <stop stopColor="#ecefff"/><stop offset=".58" stopColor="#b1bdfa"/><stop offset="1" stopColor="#7181eb"/>
    </linearGradient>
    {[-20,23].map(angle=><ellipse key={angle} cx="200" cy="160" rx="162" ry="95" stroke="currentColor"
      opacity=".3" strokeDasharray={angle>0?"4 5":undefined} transform={`rotate(${angle} 200 160)`}/>)}
    <path d="M70 100 Q154 92 200 160 T320 230 M82 238 Q176 229 200 160 T322 84"
      stroke="currentColor" strokeWidth="1.8" strokeDasharray="1 6" strokeLinecap="round"/>
    <g fill="currentColor">
      <circle cx="120" cy="107" r="4"/><circle cx="286" cy="89" r="3"/><circle cx="132" cy="225" r="3"/>
      <circle cx="265" cy="222" r="4"/><circle cx="365" cy="138" r="3"/>
      <path d="M148 44q1 10 10 10q-9 0-10 10q0-10-10-10q10 0 10-10M345 179l3 8 7 2-7 2-3 8-3-8-7-2 7-2Z"/>
      <path fill="#ffb251" d="M251 61l3 9 8 2-8 3-3 9-3-9-8-3 8-2ZM83 160l3 8 6 2-6 2-3 8-2-8-7-2 7-2Z"/>
    </g>
    <image href={import.meta.env.BASE_URL+"jelly-avatar/first-pai.png"} x="119" y="67" width="162" height="162" transform="rotate(-7 200 148)"/>
    {[[71,99,-10,31,56],[320,76,8,65,42],[81,234,-10,68,44],[320,226,12,42,56]].map(([x,y,angle,w,h],i)=>
      <g key={i} transform={`translate(${x} ${y}) rotate(${angle})`} className="seat-screen">
        {i===1&&<path d="M-6 21h12l2 12h-16z M-15 33h30" fill="white" stroke="#a2adea" strokeWidth="3"/>}
        <rect x={-w/2-3} y={-h/2} width={w+6} height={h+6} rx="7" fill="#929ed8"/>
        <rect x={-w/2} y={-h/2} width={w} height={h} rx="5" fill={`url(#${gradient})`} stroke="white" strokeWidth="4"/>
        <path d={`M${-w/2+2} 5 Q0 8 ${w/2-2} -13v9Q0 13 ${-w/2+2} 13Z`} fill="white" opacity=".43"/>
        {i===2&&<path d="M-36 24h72l9 8h-90Z" fill="#e6eaff" stroke="white" strokeWidth="2"/>}
        {i===0&&<rect x="-6" y="-24" width="12" height="3" rx="1.5" fill="#8794dd"/>}
      </g>)}
  </svg>;
}

function Plan({View,lang,refresh,back}: Pick<Props,"lang"|"refresh">&{
  View: NonNullable<Props["subscription"]>; back:()=>void;
}) {
  const open=useRef(true);
  useLayoutEffect(()=>{
    open.current=true;
    return ()=>{open.current=false;};
  },[]);
  function finish(confirmed:boolean) {
    if(!open.current)return;
    open.current=false;
    back();
    if(confirmed)refresh();
  }
  return <View lang={lang} close={()=>finish(false)} confirmed={()=>finish(true)}/>;
}

export function SeatGate({seat,lang,subscription:Subscription,swap,cancel,refresh,busy,error}:Props) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const scope=useId();
  const [page,setPage]=useState<"home"|"list"|"confirm"|"plan">("home");
  const [selection,select]=useState<string>();
  const homeButton=useRef<HTMLButtonElement>(null);
  const planButton=useRef<HTMLButtonElement>(null);
  const previous=useRef(page);
  const cancelling=busy==="cancel"||busy==="retry";
  const list=seat.limit===20||page==="list"||page==="confirm";
  const plan=Subscription&&page==="plan"&&!seat.waiting&&!list&&!cancelling;
  const chosen=page==="confirm"&&!seat.waiting&&!busy&&seat.devices.find(d=>d.seat_id===selection&&d.seat_state==="active");
  function navigate(next:typeof page) {
    history.pushState({gate:scope,page:next},"");
    setPage(next);
  }
  const back=()=>history.back();
  useEffect(()=>{
    function pop(event:PopStateEvent) {
      setPage(event.state?.gate===scope?event.state.page:"home");
    }
    function key(event:KeyboardEvent) {
      if(event.key==="Escape"&&!event.repeat&&!event.defaultPrevented&&!topDialog()&&!seat.waiting&&
        !busy&&(plan||page==="list"&&seat.limit!==20)) back();
    }
    window.addEventListener("popstate",pop);
    window.addEventListener("keydown",key);
    return ()=>{
      window.removeEventListener("popstate",pop);
      window.removeEventListener("keydown",key);
    };
  },[scope,seat.waiting,seat.limit,busy,page,plan]);
  useLayoutEffect(()=>{
    if(page==="home"&&previous.current!=="home"){
      const opener=previous.current==="plan"?planButton:homeButton;
      opener.current?.focus({preventScroll:true});
    }
    previous.current=page;
  },[page]);

  function details(device:Device) {
    const type={desktop:t("电脑","Computer"),tablet:t("平板","Tablet"),phone:t("手机","Phone"),web:"Web"}[device.kind];
    const days=Math.floor((Date.now()-Date.parse(device.last_used_at))/86400000);
    const status=device.seat_state==="draining"?t("等待退出","Signing out"):
      device.busy?<span className="seat-busy">{t("正在执行任务","Running a task")}</span>:
      device.connected?t("在线空闲","Online and idle"):t("离线，仍占名额","Offline, still signed in");
    return <small>{type} · {status}{!device.busy&&days>=0&&
      (days===0?t(" · 今天使用过"," · Used today"):t(` · ${days} 天未使用`,` · Last used ${days} day${days===1?"":"s"} ago`))}</small>;
  }
  function group(recommended:boolean,title:string) {
    const devices=seat.devices.filter(d=>d.recommended===recommended);
    if(!devices.length)return null;
    return <section><h2>{title}</h2><div>{devices.map((device,i)=>{
      const Icon=icons[device.kind];
      return <button className="seat-row" key={device.seat_id} disabled={!!busy||device.seat_state!=="active"}
        onClick={()=>{select(device.seat_id);navigate("confirm");}}>
        {recommended?<span className="seat-rank">{i+1}</span>:<span className="seat-icon"><Icon size={19} aria-hidden/></span>}
        <span><b>{device.name}</b>{details(device)}</span><ChevronRight size={16} aria-hidden/>
      </button>;
    })}</div></section>;
  }
  const actions=<footer className="seat-actions">
    {busy==="retry"?<p role="alert">{t("取消登录失败，请重试。","Could not cancel sign-in. Please try again.")}</p>:
      error&&!busy&&<button onClick={refresh}>{t("暂时无法更新，点击重试","Could not update. Try again")}</button>}
    {!seat.waiting&&!list&&!cancelling&&<>
      {Subscription&&<button ref={planButton} className="seat-primary" onClick={()=>navigate("plan")}>{t("升级套餐","Upgrade plan")}</button>}
      <button ref={homeButton} className={Subscription?"seat-secondary":"seat-primary"} onClick={()=>navigate("list")}>
        {t("退出一台设备以继续","Sign out a device to continue")}
      </button>
    </>}
    {busy==="swap"&&<p role="status">{t("正在切换设备…","Switching devices…")}</p>}
    <button className="seat-cancel" disabled={busy==="cancel"} onClick={cancel}>
      {busy==="retry"?t("重试取消登录","Retry cancellation"):busy==="cancel"?t("正在取消登录…","Cancelling…"):t("取消登录","Cancel sign-in")}
    </button>
  </footer>;
  if(plan)return <Plan View={Subscription} lang={lang} refresh={refresh} back={back}/>;
  return <main className="seat-gate">
    {seat.waiting?<section className="seat-wait">
      <div role="status">
        <Clock3 size={68} aria-hidden/>
        <h1>{t("这台设备正在等待登录","Waiting to sign in")}</h1>
        <p>{seat.waiting.name}{t(" 正在执行任务。"," is running a task.")}<br/>
          {t("名额释放后，这台设备将自动登录。","You’ll sign in automatically when the task finishes.")}</p>
      </div>
      {actions}
    </section>:list?<section className="seat-choose">
      <header>
        {seat.limit!==20&&!cancelling&&<button aria-label={t("返回","Back")} onClick={back}><ChevronLeft aria-hidden/></button>}
        <h1>{t("选择要退出的设备","Choose a device to sign out")}</h1>
      </header>
      <div className="seat-list" role="region" aria-label={t("可退出的设备","Signed-in devices")}>
        {group(true,t("推荐退出","Recommended"))}
        {group(false,t("其他设备","Other devices"))}
        {!seat.devices.length&&!error&&!busy&&<button onClick={refresh}>{t("暂无可退出的设备，刷新","No available devices. Refresh")}</button>}
      </div>
      {actions}
      {chosen&&<Modal className="seat-confirm" title={t("确认退出设备","Sign out device?")} close={back} closeLabel={t("关闭","Close")}
        footer={<>
          <button className="secondary" onClick={back}>{t("取消","Cancel")}</button>
          <button className="primary" onClick={()=>{back();swap(chosen.seat_id);}}>
            {chosen.busy?t("等待任务完成后退出","Sign out after task"):t("确认退出并登录","Sign out and sign in here")}
          </button>
        </>}>
        <strong>{chosen.name}</strong>{details(chosen)}
        <p>{chosen.busy?t("该设备有正在执行的任务，将在当前任务完成后自动下线。","This device will sign out automatically after its current task finishes."):
          t("确认后，该设备将退出登录，这台设备将使用空出的名额登录。","This device will sign out so you can sign in here.")}</p>
        {chosen.busy&&<p>{t("这台设备会等待名额释放后再登录，当前任务不会中断。","You’ll sign in automatically without interrupting the task.")}</p>}
      </Modal>}
    </section>:<section className="seat-home">
      <DeviceOrbit/>
      <div>
        <h1>{t("同时登录的设备已达上限","Device limit reached")}</h1>
        <p>{t(`当前套餐支持 ${seat.limit} 台设备同时在线。`,`Your plan includes ${seat.limit} signed-in devices.`)}
          {Subscription&&<span>{seat.limit===2?t("升级后可选 4 台或 20 台。","Upgrade to 4 or 20 devices."):
            t("升级后可同时在线 20 台。","Upgrade to 20 devices.")}</span>}</p>
      </div>
      {actions}
    </section>}
  </main>;
}
