// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { previewSeed } from "../api/seed";
import type { TaskStatus } from "../api/models";
import { TaskCard } from "./Tasks";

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
