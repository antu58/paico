// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { previewSeed } from "../api/seed";
import type { TaskStatus } from "../api/models";
import { TaskCard, taskAttention } from "./Tasks";

const receipts:{name:string;status:TaskStatus;report:string;issue?:string}[]=JSON.parse(readFileSync("../../tests/fixtures/chat/dispatch-receipt.json","utf8"));

it.each(receipts)("keeps the task decision independent of the returned report: $name",({status,report,issue})=>{
  const state=previewSeed();
  const frame={node_name:"Mac",summary:report,updated_at:"",receipt_source:"reply" as const};
  const task={id:"t",code:"T-003",title:"核对",description:"",created_at:"",updated_at:"",status,summary:"",
    activities:[{...frame,id:"ran",activity_type:"device_run" as const,status:"succeeded",channel_status:"returned" as const},
                {...frame,id:"reply",activity_type:"receipt" as const,status:issue?"failed":"completed",reply_to_card_id:"ran",
                 channel_status:issue?"receipt_error" as const:"returned" as const}]};
  const host=document.createElement("div");
  host.innerHTML=renderToStaticMarkup(<TaskCard task={task} state={state} lang="zh" close={()=>{}} openTask={()=>{}} mutate={async()=>true}/>);
  expect(host.querySelector(".task-detail")?.getAttribute("data-status")).toBe(status);
  expect(Array.from(host.querySelectorAll(".task-timeline li"),e=>e.getAttribute("data-tone"))).toEqual(["neutral","success",issue?"error":"success"]);
  expect(host.textContent).not.toContain(report);
  expect(taskAttention([task],"zh")).toBeUndefined();
});

it.each(["92221","922503"])("orders same-millisecond activity before its receipt (.%s)",fraction=>{
  const state=previewSeed();
  const at=(part:string)=>"2026-12-29T12:47:23."+part+"+00:00";
  const task={id:"t",code:"T-001",title:"Review",description:"",created_at:"",updated_at:"",status:"doing" as const,summary:"",
    activities:[
      {id:"r",activity_type:"receipt" as const,status:"queued",reply_to_card_id:"d",action_title:"receipt",summary:"失败",receipt_source:"dispatch" as const,updated_at:at("922503")},
      {id:"later",activity_type:"device_run" as const,status:"running",action_title:"later",summary:"已完成",updated_at:at("9229")},
      {id:"d",activity_type:"device_run" as const,status:"succeeded",action_title:"original",summary:"未能完成",updated_at:at(fraction)},
    ]};
  const host=document.createElement("div");
  host.innerHTML=renderToStaticMarkup(<TaskCard task={task} state={state} lang="zh" close={()=>{}} openTask={()=>{}} mutate={async()=>true}/>);
  const lines=Array.from(host.querySelectorAll(".timeline-action"),row=>row.textContent);
  expect(lines.map(v=>v?.split(" · ").at(-1))).toEqual(["original","receipt","later"]);
  expect(lines[1]).toContain("收到调度反馈");
  expect(host.querySelector(".task-timeline")?.textContent).not.toMatch(/已完成|未能完成|失败|执行中|受阻/);
});

it("uses the server channel facts even when the business outcome differs",()=>{
  const state=previewSeed();
  const frame={activity_type:"device_run" as const,status:"failed",updated_at:"",node_name:"Mac",summary:"FAIL / NO-GO · 未找到源码"};
  const task={id:"t",code:"T-003",title:"检查",description:"",created_at:"",updated_at:"",status:"doing" as const,summary:"",
    activities:[{...frame,id:"ran",channel_status:"returned" as const},
                {...frame,id:"reply",activity_type:"receipt" as const,channel_status:"receipt_error" as const},
                {...frame,id:"lost",channel_status:"disconnected" as const},
                {...frame,id:"old"}]};
  const host=document.createElement("div");
  host.innerHTML=renderToStaticMarkup(<TaskCard task={task} state={state} lang="zh" close={()=>{}} openTask={()=>{}} mutate={async()=>true}/>);
  expect(Array.from(host.querySelectorAll(".task-timeline li"),e=>e.getAttribute("data-tone"))).toEqual(["neutral","success","error","error","neutral"]);
  const errors=Array.from(host.querySelectorAll('[data-tone="error"] .timeline-action'),line=>line.textContent);
  expect(errors[0]).toMatch(/^← .*回执整理中断/);
  expect(errors[1]).toMatch(/^→ .*连接中断/);
  expect(host.textContent).not.toMatch(/NO-GO|未找到|未能完成|检查执行工具/);
  expect(taskAttention([task],"zh")).toBeUndefined();
});

it("shows only the matching nonempty terminal note distinct from the summary",()=>{
  const state=previewSeed();
  function detail(status:TaskStatus,completion_note="交付清单",cancel_reason="需求变更"){
    const task={id:"t",code:"T-001",title:"Review",description:"",created_at:"",updated_at:"",activities:[],status,summary:"已核对",completion_note,cancel_reason};
    const host=document.createElement("div");
    host.innerHTML=renderToStaticMarkup(<TaskCard task={task} state={state} lang="zh" close={()=>{}} openTask={()=>{}} mutate={async()=>true}/>);
    return host.textContent;
  }
  expect(detail("done")).toContain("完成说明：交付清单");
  expect(detail("done")).not.toContain("需求变更");
  expect(detail("canceled")).toContain("取消原因：需求变更");
  expect(detail("canceled")).not.toContain("交付清单");
  for(const text of [detail("blocked"),detail("done","  "),detail("canceled",""," 已核对 ")])
    expect(text).not.toMatch(/完成说明|取消原因|需求变更|交付清单/);
});

it("distinguishes a handoff, its receipt and a single live decision",()=>{
  const state=previewSeed();
  const bot=state.bots[0];
  const common={bot_id:bot.bot_id,session_id:"origin",updated_at:"2026-01-05T10:00:00Z",summary:"",task_epoch:2};
  const task={id:"t",code:"T-002",title:"Check",description:"",created_at:"",updated_at:"",status:"doing" as const,epoch:2,summary:"",
    activities:[
      {...common,id:"send",activity_type:"collaboration" as const,status:"completed",target_bot_name:"小满",summary:"已校对"},
      {...common,id:"received",activity_type:"receipt" as const,status:"queued",source_bot_name:"小满",receipt_source:"reply" as const,reply_to_card_id:"send"},
      {...common,id:"laptop",activity_type:"device_run" as const,status:"waiting_user",node_name:"Desk"},
      {...common,id:"old",activity_type:"needs_you" as const,status:"needs-you",task_epoch:1},
      {...common,id:"decision",activity_type:"needs_you" as const,status:"needs-you",message_id:"original",summary:"确认校对范围"}
    ]};
  const host=document.createElement("div");
  host.innerHTML=renderToStaticMarkup(<TaskCard task={task} state={state} lang="zh" close={()=>{}} openTask={()=>{}} mutate={async()=>true}/>);
  expect(host.querySelector(".task-current")?.textContent).toContain("1 项待确认");
  expect(host.querySelector(".task-current")?.textContent).toContain("1 项交接中");
  expect(host.textContent).toContain("小满 的回执");
  expect(host.textContent).not.toContain("节点完成");
  expect(host.querySelectorAll(".task-timeline [data-tone=waiting]")).toHaveLength(1);
  expect(taskAttention([task],"zh")).toBe("待你处理");
  for(const status of ["blocked","needs-you"] as const) {
    expect(taskAttention([{...task,status,activities:[]}],"zh")).toBeUndefined();
    expect(taskAttention([{...task,status,activities:[{...task.activities[4],expires_at:"2020-01-01T10:00:00Z"}]}],"zh")).toBeUndefined();
  }
  expect(taskAttention([{...task,activities:task.activities.slice(0,4)}],"zh")).toBeUndefined();
});
