import { expect, it } from "vitest";
import { attentionEntries, needsAttention } from "./attention";
import { previewSeed } from "./seed";
import { createPreviewApi } from "./preview";
import { emptySession } from "./sessions";
import type { Action, Message } from "./models";

it.each(["project", "group", "execution"] as const)("retains the pending %s card across a new turn and settles the exact original message", async kind => {
  const state = previewSeed(), session = emptySession("followup", state.bots[0].bot_id);
  const message: Message = {message_id:"pending",created_at:new Date().toISOString(),role:"assistant",content:""};
  const binding = {task_id:"task",activity_id:message.message_id};
  let action: Action;
  if (kind === "project") {
    message.question_card = {...binding,kind:"project-relation",relation:{proposal_id:"proposal",action:"create_and_link",name:"New project",relation_description:"Review"}};
    action={...binding,type:"project.relation.answer",session_id:"followup",proposal_id:"proposal",choice:"skip"};
  } else if (kind === "group") {
    message.question_card={...binding,kind:"group-bootstrap",title:"Group"};
    action={...binding,type:"group.answer",session_id:"followup",confirm:false,data:{name:"",description:"",project_ids:[]}};
  } else {
    message.execution_route={...binding,status:"ready",message:"Review",node_id:"cloud"};
    action={...binding,type:"execution.confirm",session_id:"followup",confirm:false};
  }
  session.needs_you=true;session.messages=[message];state.sessions=[session];
  const store=new Map([["skiff.preview.v2",JSON.stringify(state)]]);
  const api=createPreviewApi({getItem:k=>store.get(k)??null,setItem:(k,v)=>{store.set(k,v);}},0);
  const sent=await api.send({session_id:"followup",content:"What remains?",agent_id:""},()=>{});
  expect(sent.sessions[0].needs_you).toBe(true);
  expect(attentionEntries(sent,"en").map(e=>e.message)).toEqual(["pending"]);
  const resolved=await api.mutate(action);
  expect(attentionEntries(resolved,"en")).toEqual([]);
  expect(resolved.sessions[0].messages[0].card_status).toBe("canceled");
  expect(resolved.sessions[0].messages.find(m=>m.content==="What remains?")?.card_status).toBeUndefined();
});

it("keeps the origin card but routes one-way confirmation only to the recipient", () => {
  const order={id:"order",kind:"delegate" as const,title:"Question",status:"waiting_user" as const,from_bot_id:"a",to_bot_id:"b",origin_session_id:"from",target_session_id:"to"};
  const origin = emptySession("from","a"), target = emptySession("to","b");
  const card = (expect_reply?: boolean): Message => ({message_id:"order",role:"assistant",content:"",created_at:origin.last_message_at,
    question_card:{kind:"bot-collaboration",collaboration:{...order,expect_reply}}});
  expect(needsAttention([card()], [])).toBe(true);
  expect(needsAttention([card(false)], [])).toBe(false);
  expect(attentionEntries({...previewSeed(),sessions:[{...origin,messages:[card(false)]},target],collaborations:[{...order,expect_reply:false}]}, "en")
    .map(entry => entry.session)).toEqual(["to"]);
});

it("names the requested change in the attention list without exposing internal configuration terms", () => {
  const state = previewSeed();
  const session = emptySession("review", state.bots[0].bot_id);
  session.messages = (["update_skill", "delete_skill", "disable_device_agent"] as const).map(action => ({
    message_id: action, role: "assistant", created_at: new Date().toISOString(), content: "",
    question_card: {kind: "workspace-action", workspace_action: {action, proposal_id: action, target_id: "example"}},
  }));
  state.sessions = [session];
  state.collaborations = [];
  expect(attentionEntries(state, "zh").map(entry => entry.title)).toEqual(["修改技能", "删除技能", "关停设备智能体"]);
  expect(attentionEntries(state, "en").map(entry => entry.title)).toEqual(["Update skill", "Delete skill", "Disable device agent"]);
});
