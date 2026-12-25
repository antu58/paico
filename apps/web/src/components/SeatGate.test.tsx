// @vitest-environment jsdom
import {act, type ComponentProps} from "react";
import {createRoot, type Root} from "react-dom/client";
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import type {Seat} from "../api/seats";
import {SeatGate} from "./SeatGate";

const seat: Seat = {
  status:"pending", attempt_id:"test", limit:4, used:4,
  devices:["Web", "Tablet", "Phone", "Computer"].map((name,i)=>({
    seat_id:"opaque-"+i, name, kind:(["web","tablet","phone","desktop"] as const)[i],
    seat_state:"active", connected:i>1, busy:i===3, recommended:i<2,
    last_used_at:new Date(Date.now()-i*86400000).toISOString(),
  })),
};
let root: Root;
const swap=vi.fn(), cancel=vi.fn(), refresh=vi.fn();
const draw=(props: Partial<ComponentProps<typeof SeatGate>>={})=>act(()=>root.render(
  <SeatGate lang="zh" seat={seat} busy={null} error={false} {...{swap,cancel,refresh}} {...props}/>
));
const button=(name:string)=>[...document.querySelectorAll("button")].find(b=>b.textContent===name)!;
const click=(node:HTMLElement)=>act(()=>node.click());
const rows=()=>[...document.querySelectorAll<HTMLButtonElement>(".seat-row")];
const back=async(action=()=>history.back())=>act(async()=>{
  const popped=new Promise<void>(resolve=>window.addEventListener("popstate",()=>resolve(),{once:true}));
  action();
  await popped;
});

beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(()=>{
  act(()=>root.unmount());
  document.body.replaceChildren();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
});

it("keeps device selection and cancellation independent of the subscription provider",async()=>{
  draw();
  expect(document.body.textContent).toContain("当前套餐支持 4 台设备同时在线");
  expect(document.body.textContent).not.toContain("升级");
  click(button("退出一台设备以继续"));
  expect(rows().map(b=>b.querySelector("b")?.textContent)).toEqual(["Web","Tablet","Phone","Computer"]);
  expect(rows()[0].textContent).toContain("离线，仍占名额");
  expect(document.body.textContent).not.toContain("4 台");
  rows()[0].focus();
  click(rows()[0]);
  await back(()=>button("取消").click());
  expect(document.activeElement).toBe(rows()[0]);
  await back();
  expect(cancel).not.toHaveBeenCalled();
  expect(swap).not.toHaveBeenCalled();
  click(button("取消登录"));
  expect(cancel).toHaveBeenCalledOnce();
});

it("scopes upgrade callbacks to one opening and ignores duplicate or late confirmations",async()=>{
  const limit={...seat,limit:2,used:2} as const;
  let props!: {close:()=>void;confirmed:()=>void};
  draw({seat:limit,subscription:p=>{props=p;return <div>Plans</div>;}});
  expect(document.body.textContent).toContain("升级后可选 4 台或 20 台");
  click(button("升级套餐"));
  const first=props;
  await back(first.close);
  click(button("升级套餐"));
  act(first.confirmed);
  expect(refresh).not.toHaveBeenCalled();
  await back(()=>{props.confirmed();props.confirmed();});
  expect(refresh).toHaveBeenCalledOnce();
  expect(cancel).not.toHaveBeenCalled();
});

it("enters the device list directly at 20 and requires explicit confirmation for an idle device",async()=>{
  draw({seat:{...seat,limit:20,used:20},subscription:()=>null});
  expect(document.body.textContent).not.toContain("升级");
  expect(document.querySelector('[aria-label="返回"]')).toBeNull();
  click(rows()[1]);
  await back();
  expect(document.body.textContent).not.toContain("升级");
  expect(swap).not.toHaveBeenCalled();
  click(rows()[1]);
  await back(()=>button("确认退出并登录").click());
  expect(swap).toHaveBeenCalledExactlyOnceWith("opaque-1");
});

it("protects busy jobs, supports cancelling the wait and offers only cancellation retry after failure",async()=>{
  draw();
  click(button("退出一台设备以继续"));
  click(rows()[3]);
  expect(document.querySelector("dialog")?.textContent).toContain("该设备有正在执行的任务，将在当前任务完成后自动下线");
  expect(swap).not.toHaveBeenCalled();
  await back(()=>button("等待任务完成后退出").click());
  expect(swap).toHaveBeenCalledExactlyOnceWith("opaque-3");
  const waiting={seat:{...seat,waiting:{seat_id:"opaque-3",name:"Computer",reservation_id:"reserved"}}};
  draw(waiting);
  expect(rows()).toHaveLength(0);
  expect(document.body.textContent).toContain("正在等待登录");
  click(button("取消登录"));
  draw({...waiting,busy:"retry",error:true});
  expect(document.querySelectorAll("button:enabled")).toHaveLength(1);
  click(button("重试取消登录"));
  expect(cancel).toHaveBeenCalledTimes(2);
  expect(refresh).not.toHaveBeenCalled();
});

it("drops stale selections when the device is no longer available",()=>{
  draw();
  click(button("退出一台设备以继续"));
  click(rows()[0]);
  draw({seat:{...seat,devices:seat.devices.slice(1)}});
  expect(document.querySelector("dialog")).toBeNull();
  expect(swap).not.toHaveBeenCalled();
});
