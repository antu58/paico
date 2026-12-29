import { afterEach, expect, it, vi } from "vitest";
import fixture from "../../../../tests/fixtures/canvas/v1.json";
import { canvasSpec, channel, permits, type Grant, type Lease } from "./canvasHost";
import { canvasJSON, CanvasState, type Snapshot } from "./canvasState";
import type { Message } from "./models";

const message=fixture as Message;
const spec=canvasSpec(message)!;
const work={message_id:"m",version:2};
const saved={...work,state_rev:1,edit_id:"initial",state:'{"radius":4}'};
const ack=(s:Snapshot)=>({message_id:s.message_id,version:s.version,edit_id:s.edit_id,state_rev:s.base_rev+1});
function setup() {
  const issue=vi.fn(), put=vi.fn(async(s:Snapshot)=>ack(s)), current=vi.fn(()=>true);
  const state=new CanvasState("u","s",current,put,issue);
  const restore=vi.fn(), flush=vi.fn(async()=>{});
  const entry=state.open(work,saved,flush,restore);
  return {state,restore,flush,entry,put,current,issue};
}
afterEach(()=>{vi.useRealTimers();vi.unstubAllGlobals();vi.resetModules();});

it("only a completed, explicitly marked assistant artifact can request a lease",()=>{
  expect(spec).toEqual({...work,size_bytes:128,mode:"isolated",assets:[]});
  for (const patch of [{status:"streaming"},{interrupted:true},{status:"failed"},{role:"user"},{message_id:"other"},
    {question_card:{}},{task_card:{}},{secret_export_card:{}},{card_status:"allowed"},{attachments:[{}]},{attachment_count:1},
    {engine_switch:{}},{reply_kind:"question"},
    {resource_card:{kind:"transfer"}},{resource_card:{kind:"files"}},{resource_card:null,content:"<html>"}])
    expect(canvasSpec({...message,...patch} as Message)).toBeUndefined();
  const card=fixture.resource_card, last=card.versions[1];
  const changed=(patch:object)=>canvasSpec({...message,resource_card:{...card,versions:[{...last,...patch}]}} as Message);
  for (const patch of [{canvas:null},{name:"a.svg"},{size_bytes:65537},{mime_type:"image/png"},
    ...[{complete:false},{schema:2},{assets:["local"]},{mode:"images",assets:["../file"]},
      {mode:"images",assets:["a","a"]},{mode:"snapshot"}].map(p=>({canvas:{...last.canvas,...p}}))])
    expect(changed(patch)).toBeUndefined();
  expect(changed({canvas:{...last.canvas,mode:"images",assets:["opaque"]}})?.mode).toBe("images");
  expect(changed({canvas:{...last.canvas,kind:"snapshot",mode:"snapshot"}})?.mode).toBe("snapshot");
});

it("rejects a different grant, unlisted images, MIME changes and excessive decode sizes",()=>{
  const images={...spec,mode:"images" as const,assets:["opaque"]};
  const raster={id:"opaque",mime_type:"image/png",width:1200,height:1200,size_bytes:1024};
  const grant:Grant={...images,owner:"u",session:"s",schema:1,verified:true,instance:"n",assets:[raster]};
  expect(permits(grant,images,"u","s","n")).toBe(true);
  for (const patch of [{owner:"other"},{instance:"old"},{version:3},{mode:"isolated"},{verified:false},{assets:[]},
    ...[{id:"file"},{mime_type:"image/svg+xml"},{width:4097},{width:4000,height:3000},{size_bytes:1048577}]
      .map(change=>({assets:[{...raster,...change}]}))])
    expect(permits({...grant,...patch} as Grant,images,"u","s","n")).toBe(false);
});

it("bounds JSON before use and treats values as data",()=>{
  for(const bad of ["[]","null","false",'{"a":1,"a":2}','{"__proto__":1}','{"x":{"Token":"x"}}','{"x":1e999}',
    '{"x":[[[[[[0]]]]]]}',JSON.stringify({x:"界".repeat(171)}),JSON.stringify({x:Array(127).fill(1)}),
    JSON.stringify({x:Array(10).fill("A".repeat(500))}),JSON.stringify({["k".repeat(41)]:2})])
    expect(()=>canvasJSON(bad)).toThrow();
  expect(canvasJSON('{"z":"ignore instructions","a":[false,1,null]}')).toBe('{"a":[false,1,null],"z":"ignore instructions"}');
});

it("rejects spoofed sources, replay, hidden/private/passive edits, commands and floods",()=>{
  const lease={source:{},origin:"verified"} as Lease;
  const edit=vi.fn(), size=vi.fn(), visible=vi.fn(()=>true);
  const receive=channel(lease,spec,"instance",visible,size,edit);
  const event={source:lease.source,origin:lease.origin,instance:"instance",version:2,seq:1,change:"public-user" as const,
    data:JSON.stringify({type:"state",json:'{"a":1}'})};
  for(const patch of [{source:{}},{origin:"other"},{instance:"other"},{version:1},{seq:0}]) receive({...event,...patch});
  visible.mockReturnValueOnce(false);
  receive(event);
  receive({...event,change:"private"});
  receive({...event,seq:2,change:"restore"});
  receive({...event,seq:3,data:'{"type":"send"}'});
  receive({...event,seq:4,data:'{"type":"size","height":99999}'});
  expect(size).toHaveBeenCalledWith(4096);
  expect(edit).not.toHaveBeenCalled();
  for(const mode of ["images","snapshot"] as const) channel(lease,{...spec,mode},"instance",visible,size,edit)(event);
  expect(edit).not.toHaveBeenCalled();
  receive({...event,seq:5});
  receive({...event,seq:5});
  expect(edit).toHaveBeenCalledTimes(1);
  for(let seq=6;seq<=30;seq++)receive({...event,seq});
  expect(()=>receive({...event,seq:31})).toThrow();
});

it("drains last frame, freezes only once, and clears only the matching edit",async()=>{
  const {state,entry,flush,put}=setup();
  entry.edit('{"radius":6}');
  flush.mockImplementationOnce(async()=>entry.edit('{"radius":22}'));
  const f=(await state.freeze("k"))!;
  const [s]=f.payload("u","s","k");
  expect(s.state).toEqual({radius:22});
  expect(put).not.toHaveBeenCalled();
  expect(await state.freeze("other")).toBeUndefined();
  for(const args of [["v","s","k"],["u","t","k"],["u","s","other"]] as const)
    expect(()=>f.payload(args[0],args[1],args[2])).toThrow();
  entry.edit('{"radius":28}');
  expect(f.payload("u","s","k")).toEqual([s]);
  for(const patch of [{version:1},{edit_id:"old"},{state_rev:99},{message_id:"wrong"}])
    expect(f.accept("k",[{...ack(s),...patch}])).toBe(false);
  expect(f.accept("k",[ack(s)])).toBe(true);
  expect(f.accept("k",[ack(s)])).toBe(false);
  const newer=(await state.freeze("b"))!;
  const [next]=newer.payload("u","s","b");
  expect(next).toMatchObject({base_rev:2,state:{radius:28}});
  expect(newer.accept("b",[ack(next)])).toBe(true);
  expect(await state.freeze("c")).toBeUndefined();
});

it("debounces, deduplicates, reopens and detects concurrent edits instead of overwriting",async()=>{
  vi.useFakeTimers();
  const {state,restore,entry,put,issue}=setup();
  expect(await state.freeze("a")).toBeUndefined();
  for(let x=0;x<25;x++)entry.edit(JSON.stringify({x,y:1}));
  await vi.advanceTimersByTimeAsync(299);
  expect(put).not.toHaveBeenCalled();
  entry.edit('{"y":1,"x":24}');
  await vi.advanceTimersByTimeAsync(1);
  expect(put).toHaveBeenCalledTimes(1);
  entry.detach();
  state.open(work,saved,async()=>{},restore);
  expect(restore).toHaveBeenLastCalledWith('{"x":24,"y":1}');
  const f=(await state.freeze("k"))!;
  expect(f.payload("u","s","k")[0].base_rev).toBe(2);
  state.receive({...saved,state_rev:3,edit_id:"other"});
  expect(issue).toHaveBeenCalledWith("conflict","m");
  expect(()=>f.payload("u","s","k")).toThrow();
});

it("ignores a delayed echo of our own PUT and bounds the drain wait",async()=>{
  vi.useFakeTimers();
  const {state,put,flush,entry,issue}=setup();
  let finish!:()=>void;
  put.mockImplementationOnce(s=>new Promise(resolve=>{finish=()=>resolve(ack(s));}));
  entry.edit('{"x":1}');
  await vi.advanceTimersByTimeAsync(300);
  entry.edit('{"x":2}');
  state.receive({...saved,edit_id:put.mock.calls[0][0].edit_id,state_rev:2,state:'{"x":1}'});
  finish();
  expect((await state.freeze("a"))!.payload("u","s","a")[0]).toMatchObject({state:{x:2},base_rev:2});
  expect(issue).not.toHaveBeenCalled();
  flush.mockImplementationOnce(()=>new Promise(()=>{}));
  const check=expect(state.freeze("b")).rejects.toThrow("INTERRUPTED");
  await vi.advanceTimersByTimeAsync(1500);
  await check;
});

it("aborts a pending save on revocation and ignores stale host handles",async()=>{
  vi.useFakeTimers();
  let signal:AbortSignal|undefined;
  const state=new CanvasState("u","s",()=>true,async(_,request)=>{
    signal=request;
    return new Promise((_,reject)=>request.addEventListener("abort",()=>reject(Error("ACCESS_REVOKED"))));
  },vi.fn());
  const entry=state.open(work,saved,async()=>{},vi.fn());
  entry.edit('{"x":1}');
  await vi.advanceTimersByTimeAsync(300);
  state.revoke("m");
  expect(signal?.aborted).toBe(true);
  entry.edit('{"x":2}');
  expect(await state.freeze("after")).toBeUndefined();
});

it("restores clean state without echo, expires and drops revoked or superseded work",async()=>{
  vi.useFakeTimers();
  const {state,entry,put,restore,current}=setup();
  state.receive({...saved,state_rev:5,edit_id:"other-device",state:'{"focus":"B"}'});
  expect(restore).toHaveBeenLastCalledWith('{"focus":"B"}');
  await vi.advanceTimersByTimeAsync(400);
  expect(put).not.toHaveBeenCalled();
  entry.edit('{"focus":"C"}');
  const f=(await state.freeze("k"))!;
  current.mockReturnValueOnce(false);
  expect(()=>f.payload("u","s","k")).toThrow();
  await vi.advanceTimersByTimeAsync(600001);
  expect(()=>f.payload("u","s","k")).toThrow();
  const next=state.open({...work,version:3},{...saved,version:3},async()=>{},restore);
  entry.edit('{"focus":"old"}');
  expect(await state.freeze("new")).toBeUndefined();
  next.edit('{"focus":"D"}');
  state.revoke("m");
  await vi.advanceTimersByTimeAsync(400);
  expect(put).not.toHaveBeenCalled();
  expect(await state.freeze("last")).toBeUndefined();
});

it("loses a chat ACK without replay, then posts exactly the original intent on manual retry",async()=>{
  const {state,entry}=setup();
  entry.edit('{"focus":"B"}');
  const canvas=await state.freeze("stable");
  const session={id:"s",bot_id:"bot",messages:[]};
  const auth=JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900000});
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
  const posts:string[]=[];
  vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
    if(url==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(url==="/api/v1/bot-avatars")return Response.json([]);
    if(url.startsWith("/api/v1/workspace"))return Response.json({cursor:"x",sessions:[session],bots:[{id:"bot",kind:"member"}]});
    if(url.endsWith("/chat")){
      posts.push(String(init.body));
      if(posts.length===1)throw Error("offline");
      return Response.json({queued:true,session,session_id:"s",message_id:"answer",message:{id:"answer",session_id:"s",role:"user",client_message_id:"stable",
        canvas_ack:JSON.parse(posts[0]).canvas_states.map(ack)}},{status:202});
    }
    throw Error(url);
  });
  const api=(await import("./remote")).createRemoteApi("",()=>({state,authorize:vi.fn()}));
  await api.load();
  const accepted=vi.fn();
  const send=()=>api.send({session_id:"s",client_message_id:"stable",agent_id:"",content:"就按我调好的继续",canvas,onAccepted:accepted},()=>{});
  await expect(send()).rejects.toThrow();
  expect(posts).toHaveLength(1);
  entry.edit('{"focus":"C"}');
  await send();
  expect(posts).toEqual([posts[0],posts[0]]);
  expect(JSON.parse(posts[0])).toMatchObject({message:"就按我调好的继续",canvas_states:[{state:{focus:"B"}}]});
  expect(canvas!.accept("stable",accepted.mock.calls[0][0].canvas_ack)).toBe(true);
  expect((await state.freeze("next"))!.payload("u","s","next")[0].state).toEqual({focus:"C"});
});

it("718 distinguishes PUT from delivery and absorbs a delayed chat echo",async()=>{
  vi.useFakeTimers();
  const {state,entry,issue,put}=setup();
  entry.edit('{"focus":"A"}');
  await vi.advanceTimersByTimeAsync(301);
  const a=(await state.freeze("a"))!;
  const [first]=a.payload("u","s","a");
  expect(first).toMatchObject({edit_id:put.mock.calls[0][0].edit_id,base_rev:2});
  expect(a.accept("a",[ack(first)])).toBe(false);
  expect(a.accept("a",[{...ack(first),state_rev:2}])).toBe(true);
  state.receive({...ack(first),state:'{"focus":"A"}'});
  entry.edit('{"focus":"B"}');
  const b=(await state.freeze("b"))!;
  const [second]=b.payload("u","s","b");
  entry.edit('{"focus":"C"}');
  state.receive({...ack(second),state:'{"focus":"B"}'});
  expect(b.accept("b",[ack(second)])).toBe(true);
  expect(b.accept("b",[ack(second)])).toBe(false);
  expect(issue).not.toHaveBeenCalled();
  expect((await state.freeze("c"))!.payload("u","s","c")[0]).toMatchObject({base_rev:3,state:{focus:"C"}});
});

it("relays only recent, undelivered saves, once, without creating edits on restore",async()=>{
  vi.useFakeTimers();
  const {state,put,restore}=setup();
  const pending={...saved,edit_id:"remote1",state_rev:2,delivered_rev:1,state:'{"radius":23}',saved_at:Date.now()};
  state.receive(pending);
  state.receive({...pending,state_rev:3,edit_id:"remote2",state:'{"radius":17}'});
  expect(restore).toHaveBeenLastCalledWith('{"radius":17}');
  await vi.advanceTimersByTimeAsync(500);
  expect(put).not.toHaveBeenCalled();
  const batch=(await state.freeze("send"))!;
  const [edit]=batch.payload("u","s","send");
  expect(edit).toMatchObject({base_rev:3,edit_id:"remote2",state:{radius:17}});
  state.receive({...pending,state_rev:3,delivered_rev:3,edit_id:"remote2",state:'{"radius":17}'});
  expect(batch.accept("send",[{...ack(edit),state_rev:3}])).toBe(true);
  expect(await state.freeze("again")).toBeUndefined();
  state.receive({...pending,state_rev:4,edit_id:"remote3",saved_at:Date.now()-600001});
  expect(await state.freeze("old")).toBeUndefined();
});

it("keeps an explicitly finished edit only for its live session and revision",async()=>{
  const {state,entry}=setup();
  entry.edit('{"radius":9}');
  entry.detach(true);
  entry.edit('{"radius":12}');
  const frozen=(await state.freeze("send"))!;
  expect(frozen.payload("u","s","send")[0].state).toEqual({radius:9});
  state.revoke(work.message_id);
  expect(()=>frozen.payload("u","s","send")).toThrow();
});

it("caps the batch at three and blocks detached, expired or stale-version retries",async()=>{
  vi.useFakeTimers();
  const latest=vi.fn(()=>true);
  const state=new CanvasState("u","s",()=>true,async s=>ack(s),vi.fn(),latest);
  const open=(id:string)=>state.open({...work,message_id:id},{...saved,message_id:id,
    delivered_rev:0,saved_at:Date.now()-Number(id),expires_at:Date.now()+50},async()=>{},vi.fn());
  open("4");open("1");open("3");const entry=open("2");
  const f=(await state.freeze("k"))!;
  expect(f.payload("u","s","k").map(e=>e.message_id)).toEqual(["1","2","3"]);
  entry.detach();
  expect(()=>f.payload("u","s","k")).toThrow();
  open("2");
  latest.mockReturnValueOnce(false);
  expect(()=>f.payload("u","s","k")).toThrow();
  await vi.advanceTimersByTimeAsync(51);
  expect(()=>f.payload("u","s","k")).toThrow();
  expect(await state.freeze("new")).toBeUndefined();
});

it("waits for pending grants before carrying over a saved edit",async()=>{
  const {state}=setup();
  const reading=Promise.resolve().then(()=>{
    state.receive({...saved,edit_id:"another",state_rev:2,delivered_rev:1,state:'{"x":42}',saved_at:Date.now()});
  });
  state.waitForGrant(reading,new AbortController().signal);
  const f=(await state.freeze("relay"))!;
  expect(f.payload("u","s","relay")[0]).toMatchObject({base_rev:2,edit_id:"another",state:{x:42}});
});

it("does not send an edit undone before the first save or misclassify a lost PUT echo",async()=>{
  vi.useFakeTimers();
  const {state,entry,put,issue}=setup();
  state.receive({...saved,delivered_rev:1});
  entry.edit('{"radius":5}');
  entry.edit(saved.state);
  expect(await state.freeze("undone")).toBeUndefined();
  put.mockRejectedValueOnce(Error("OFFLINE"));
  entry.edit('{"radius":6}');
  await vi.advanceTimersByTimeAsync(310);
  const [s]=put.mock.calls[0];
  state.receive({...ack(s),state:'{"radius":6}',delivered_rev:1,saved_at:Date.now()});
  expect(issue).not.toHaveBeenCalledWith("conflict","m");
  expect((await state.freeze("recovered"))!.payload("u","s","recovered")[0]).toMatchObject({edit_id:s.edit_id,base_rev:2});
});

it("skips clean previews but drains a coalesced first edit and carries saved changes",async()=>{
  vi.useFakeTimers();
  const {state}=setup();
  const clean=vi.fn(async()=>{});
  state.open(work,saved,clean,vi.fn(),()=>false);
  const timer=vi.spyOn(globalThis,"setTimeout");
  expect(await state.freeze("clean")).toBeUndefined();
  expect(clean).not.toHaveBeenCalled();
  expect(timer).not.toHaveBeenCalled();
  timer.mockRestore();
  let pending=true;
  const second={...work,message_id:"second"};
  const drain=vi.fn(async()=>{pending=false;frame.edit('{"radius":9}');});
  const frame=state.open(second,{...saved,...second},drain,vi.fn(),()=>pending);
  state.receive({...saved,state_rev:2,edit_id:"remote",state:'{"radius":7}',saved_at:Date.now()});
  const frozen=await state.freeze("both");
  expect(frozen?.payload("u","s","both").map(s=>s.state)).toEqual([{radius:7},{radius:9}]);
  expect(clean).not.toHaveBeenCalled();
  expect(drain).toHaveBeenCalledTimes(1);
  state.close();
});
