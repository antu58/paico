// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {expect,it,vi} from "vitest";
import {PaiProposal} from "./PaiProposal";
import type {Message} from "../api/models";

it("loads the exact profile before confirmation and only submits the decision",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const el=document.createElement("div"),root=createRoot(el);
  const message={role:"assistant",message_id:"a",question_card:{kind:"pai-create",title:"QA",description:"Review",device:"Desk",revision:1,
    task_id:"t",activity_id:"a",expires_at:"2099-01-01T00:00:00Z"}} as Message;
  const mutate=vi.fn(async()=>true), preview=vi.fn(async()=>"Full\nprofile");
  await act(async()=>root.render(<PaiProposal message={message} session="s" zh preview={preview} mutate={mutate}/>));
  const button=(name:string)=>[...el.querySelectorAll("button")].find(b=>b.textContent===name)!;
  expect(button("确认创建").disabled).toBe(true);
  await act(async()=>button("查看完整人设").click());
  expect(el.textContent).toContain("Full\nprofile");
  await act(async()=>button("确认创建").click());
  expect(mutate.mock.calls[0]).toEqual([{type:"pai.decide",session_id:"s",task_id:"t",activity_id:"a",expected_revision:1,decision:"confirm"}]);
  await act(async()=>root.unmount());
  vi.unstubAllGlobals();
});
