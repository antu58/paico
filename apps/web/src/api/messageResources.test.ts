// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { applyResourceCard, parseResourceCard, reconcileResources, type ResourceCard } from "./messageResources";
import type { Workspace } from "./models";
import { emptySession } from "./sessions";
import { reconcileWorkspace } from "./workspaceSync";

const file = {id:"f",node_id:"desktop-1",device_name:"Mac",name:"report.pdf",size_bytes:1024,mime_type:"application/pdf"};
const files = {schema:1,id:"a",rev:1,kind:"files",title:"报告",items:[file]} satisfies ResourceCard;
const transfer = {schema:1,id:"b",rev:3,kind:"transfer",title:"报告",operation:"copy",target_node_id:"cloud",
  target_name:"云电脑",status:"running",items:[{...file,status:"running",bytes_done:512,retryable:false}]} satisfies ResourceCard;
const artifact = {schema:1,id:"c",rev:2,kind:"artifact",title:"设计稿",versions:[
  {version:1,name:"design.html",mime_type:"text/html",size_bytes:200},
  {version:2,name:"design.html",mime_type:"text/html",size_bytes:300}
]} satisfies ResourceCard;
const row = (card: ResourceCard) => ({id:card.id,role:"assistant",content:"报告",resource_card:card});

afterEach(() => { vi.unstubAllGlobals(); vi.resetModules(); });

it("accepts the three protocol examples and rejects malformed resource identities, metadata and actions", () => {
  for (const card of [files,transfer,artifact]) expect(parseResourceCard(card,card.id)).toEqual(card);
  for (const invalid of [null,{}, {...files,schema:2}, {...files,kind:"other"}, {...files,id:"b"},
    {...files,rev:1.5}, {...files,rev:Number.MAX_SAFE_INTEGER+1}, {...files,items:[null]},
    {...files,items:[file,file]}, {...files,items:[{...file,id:".."}]}, {...files,items:[{...file,id:"%2e%2e"}]},
    {...files,items:[{...file,version:1}]}, {...files,items:[{...file,size_bytes:-1}]}])
    expect(parseResourceCard(invalid,"a")).toBeUndefined();
  for (const invalid of [{operation:"other"}, {status:"other"}, {target_node_id:file.node_id}, {items:[{...file,status:"partial"}]},
    {items:[{...file,status:"failed",retryable:"true"}]}, {items:[{...file,status:"running",bytes_done:1025}]}])
    expect(parseResourceCard({...transfer,...invalid},"b")).toBeUndefined();
  for (const versions of [[],[null],[{...artifact.versions[0],id:"f"}],artifact.versions.slice().reverse(),[artifact.versions[0],artifact.versions[0]]])
    expect(parseResourceCard({...artifact,versions},"c")).toBeUndefined();
});

it("preserves the body when a resource arrives later, without resurrecting deleted rows", () => {
  const session = emptySession("s","bot");
  const original = {message_id:"c",role:"assistant" as const,content:"原文",created_at:session.updated_at};
  const latest = {...original,content:"",resource_card:artifact};
  const stale = {...original,content:"旧文",resource_card:{...artifact,rev:1}};
  const merged = reconcileResources([{...session,messages:[original]}],[{...session,messages:[latest,stale]}]);
  expect(merged[0].messages).toEqual([{...original,resource_card:artifact}]);
  expect(reconcileResources(merged,[session])[0].messages).toEqual([]);
});

it.each([undefined, null, {}])("keeps a historical HTML file without a usable canvas marker: %j", canvas => {
  const card = {...artifact, versions:[{...artifact.versions[0], canvas}]};
  expect(parseResourceCard(card, card.id)).toEqual(card);
});

function login(id: string) {
  const session = JSON.stringify({token:"fixture",loginId:id,email:"fixture@example.test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>key==="skiff.auth.session"?session:null});
}

it("hydrates history and applies action responses only to the current account's matching assistant row", async () => {
  login("one");
  let user = "one";
  vi.stubGlobal("fetch",async (path:string) => {
    if (path === "/api/me") return Response.json({user_id:user,subject:user});
    if (path === "/api/v1/bot-avatars") return Response.json([]);
    expect(path).toBe("/api/v1/workspace?message_limit=30");
    return Response.json({sessions:[{id:"s",messages:[row(files),row(transfer),row(artifact),
      {...row(files),id:"d",resource_card:{...files,id:"d",schema:2}},
      {...row(files),id:"e",resource_card:{...files,id:"e"},role:"user"},
      {...row(files),id:"f"}, {id:"old",role:"assistant",content:"报告"}]},
      {id:"t",messages:[row(transfer)]}]});
  });
  const { createRemoteApi } = await import("./remote"), api = createRemoteApi("");
  const loaded = await api.load(), messages = loaded.sessions[0].messages;
  expect(messages.map(m => m.resource_card)).toEqual([files,transfer,artifact,undefined,undefined,undefined,undefined]);
  expect(messages.every(m => m.content === "报告")).toBe(true);
  const fresh = {...transfer,rev:4,status:"completed" as const};
  const state = applyResourceCard(loaded,"one","s",fresh)!;
  expect(state.sessions[0].messages[1]).toMatchObject({resource_card:fresh,content:"报告"});
  expect(state.sessions[1]).toBe(loaded.sessions[1]);
  expect(applyResourceCard(state,"one","s",transfer)).toBe(state);
  expect(applyResourceCard(state,"one","s",{...transfer,rev:4})).toBe(state);
  expect(applyResourceCard(state,"one","missing",{...fresh,rev:5})).toBe(state);
  expect(reconcileWorkspace(state,await api.load())).toBe(state);
  user = "two";
  login(user);
  const switched = reconcileWorkspace(state,await api.load());
  expect(switched.sessions[0].messages[1].resource_card).toEqual(transfer);
  expect(applyResourceCard(switched,"one","s",fresh)).toBe(switched);
  vi.stubGlobal("sessionStorage",{getItem:()=>null});
  expect((await api.load()).sessions).toEqual([]);
  expect(applyResourceCard(null,"one","s",fresh)).toBeNull();
});

it("merges authenticated SSE session deltas and reconnect snapshots by revision without appending receipts", async () => {
  login("one");
  const frame = (type:string) => "event: "+type+"\ndata: "+JSON.stringify({
    type,event_id:type,user_id:"one",resource_type:"session",resource_id:"s",payload:{session_id:"s"}
  })+"\n\n";
  let stream = 0, delta = 0;
  vi.stubGlobal("fetch",async (path:string, init:RequestInit) => {
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer fixture");
    if (path === "/api/me") return Response.json({user_id:"one",subject:"one"});
    if (path === "/api/v1/bot-avatars") return Response.json([]);
    if (path === "/notifications/stream") {
      const frames = stream++ ? frame("ready") : frame("message.created")+frame("session.updated");
      return new Response(frames,{headers:{"content-type":"text/event-stream"}});
    }
    if (path === "/api/v1/workspace?message_limit=30") return Response.json({cursor:"initial",sessions:[{id:"s",messages:[row(transfer)]}]});
    expect(path).toContain("/api/v1/workspace/delta?since=");
    if (++delta === 3) return Response.json({resync_required:true});
    expect(path).toContain("session_ids=s");
    const card = {...transfer,rev:delta===1?6:5};
    return Response.json({cursor:String(delta),session_ids:["s"],sessions:[{id:"s",messages:[
      {...row(card),content:""}, row(transfer)
    ]}]});
  });
  const { createRemoteApi } = await import("./remote"), api = createRemoteApi("");
  await api.load();
  const controller = new AbortController(), results: Promise<Workspace>[] = [];
  try {
    await api.subscribe!("one",controller.signal,event=>{
      results.push(api.sync!({sessionIds:event?[event.resource_id]:[]}));
      if (!event) controller.abort();
    });
    expect(stream).toBe(2);
    expect(results).toHaveLength(3);
    for (const result of await Promise.all(results)) {
      expect(result.sessions[0].messages).toMatchObject([{content:"报告",resource_card:{...transfer,rev:6}}]);
    }
  } finally { controller.abort(); }
});

it("keeps every retired artifact version when an earlier snapshot arrives late", () => {
  const session = emptySession("s","bot");
  const row = (count:number) => ({...session,messages:[{message_id:"c",role:"assistant" as const,content:"",created_at:session.updated_at,
    resource_card:{...artifact,versions:artifact.versions.map(v=>v.version<=count?{...v,status:"cleared" as const}:v)}}]});
  for(const [a,b] of [[0,1],[1,0],[1,2],[2,1]]) {
    expect(reconcileResources([row(a)],[row(b)])[0]).toEqual(row(Math.max(a,b)));
  }
});
