// @vitest-environment jsdom
import {afterEach,expect,it,vi} from "vitest";
import {createRemoteApi} from "./remote";
import {accountFetch,authorizedFetch,getAuth,seatRequestKey} from "./auth";

const base="/api/v1/seats";
const pending={status:"pending",attempt_id:"one",limit:4,used:4,devices:[
  {seat_id:"a",kind:"desktop",name:"Office",busy:true,connected:true,seat_state:"active",recommended:false,last_used_at:"2026-01-01T00:00:00Z"}
]};
const active={...pending,status:"active",activation_id:"done"};
const me={user_id:"owner",subject:"test"};
function login(loginId="test"){
  localStorage.setItem("skiff.auth.session",JSON.stringify({loginId,token:"fixture",email:"test@example.test",expiresAt:Date.now()+900_000}));
}
let stop:()=>void;
afterEach(()=>{stop();localStorage.clear();vi.unstubAllGlobals();vi.useRealTimers();});

function fixture(identity:object={...me,seat:pending}){
  login();
  const paths:string[]=[], bodies:unknown[]=[];
  let stream!:ReadableStreamDefaultController<Uint8Array>;
  const mock={
    identity,seat:pending as object,swap:async()=>Response.json(active),cancel:async()=>new Response(null,{status:204}),
    logout:()=>new Response(null,{status:204}),read:():Response=>Response.json(mock.seat),business:()=>Response.json({}),paths,bodies,
    emit(value:object){
      const frame=new TextEncoder().encode("event: seat\r\ndata: "+JSON.stringify(value)+"\r\n\r\n");
      stream.enqueue(frame.slice(0,15));stream.enqueue(frame.slice(15));
    },
    disconnect(){stream.close();}
  };
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    paths.push(path);
    if(path==="/api/me")return Response.json(mock.identity);
    if(path.startsWith(base)){
      expect(init.cache).toBe("no-store");
      expect(new Headers(init.headers).get("Authorization")).toBe("Bearer fixture");
      expect(new Headers(init.headers).get("X-Skiff-Client")).toBe("web");
      if(init.method==="POST")bodies.push(JSON.parse(String(init.body)));
      if(path===base)return mock.read();
      if(path===base+"/stream")return new Response(new ReadableStream({start(c){stream=c;}}),{headers:{"Content-Type":"text/event-stream"}});
      if(path===base+"/swap")return mock.swap();
      if(path===base+"/cancel")return mock.cancel();
      if(path===base+"/logout")return mock.logout();
    }
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path.startsWith("/api/v1/workspace")||path==="/api/logout")return Response.json({});
    return mock.business();
  });
  const api=createRemoteApi(""),seats=api.seats!;
  const events={changed:vi.fn(),restrict:vi.fn(),activate:vi.fn(),evicted:vi.fn(),verify:vi.fn(()=>void api.load())};
  stop=seats.listen(events);
  return {api,seats,events,mock};
}
it.each([me,{...me,seat:{status:"active"}}])("admits verified initial identity %j",async identity=>{
  const {api,mock}=fixture(identity);
  expect((await api.load()).account?.user_id).toBe("owner");
  expect(mock.paths[0]).toBe("/api/me");
  expect(mock.paths.includes(base+"/stream")).toBe("seat" in identity);
});
it.each([{subject:" "},{user_id:42},{seat:{status:"unknown"}}])("rejects invalid identity %j",async bad=>{
  const {api,mock}=fixture({...me,...bad});
  await expect(api.load()).rejects.toThrow();
  expect(mock.paths).toEqual(["/api/me"]);
});
it("keeps workspace and other traffic out until matching atomic activation, including split first snapshot",async()=>{
  const {api,seats,mock,events}=fixture({...me,seat:{status:"pending"}});
  const shell=vi.fn();
  await api.load(undefined,shell);
  expect(shell).not.toHaveBeenCalled();
  expect(mock.paths).toEqual(["/api/me",base,base+"/stream"]);
  await expect(authorizedFetch("/api/ordinary")).rejects.toThrow();
  await expect(accountFetch("/api/profile")).rejects.toThrow();
  mock.emit({...active,attempt_id:"else"});mock.emit({...active,activation_id:""});
  await new Promise(resolve=>setTimeout(resolve,0));
  expect(events.activate).not.toHaveBeenCalled();
  expect(seats.view?.seat).toEqual(pending);
  mock.emit(active);mock.emit(active);
  await vi.waitFor(()=>expect(events.activate).toHaveBeenCalledOnce());
  expect(mock.paths).not.toContain("/api/ordinary");
});
it("preserves the busy reservation across stale frames, then recovers on focus",async()=>{
  const {api,seats,mock,events}=fixture();
  await api.load();
  const waiting={seat_id:"a",name:"Office",reservation_id:"r"};
  mock.swap=async()=>Response.json({...pending,waiting});
  await seats.swap("a");
  mock.emit(pending);
  expect(mock.bodies).toEqual([{attempt_id:"one",seat_id:"a"}]);
  await new Promise(resolve=>setTimeout(resolve,0));
  expect(seats.view?.seat.waiting).toEqual(waiting);
  mock.seat=active;
  window.dispatchEvent(new Event("focus"));
  await vi.waitFor(()=>expect(events.activate).toHaveBeenCalledOnce());
});
it("reads after conflict and reconnects with a fresh snapshot",async()=>{
  const {api,seats,mock}=fixture();
  await api.load();
  mock.swap=async()=>new Response(null,{status:409});
  await seats.swap("a");
  const count=()=>mock.paths.filter(p=>p===base).length;
  expect(count()).toBe(1);
  mock.disconnect();
  await vi.waitFor(()=>expect(mock.paths.filter(p=>p===base+"/stream")).toHaveLength(2),{timeout:3000});
  expect(count()).toBe(2);
});
it.each(["code","error"])("handles 423 %s once without replay or logout",async key=>{
  const {api,mock,events}=fixture(me);
  await api.load();
  mock.identity={...me,seat:pending};
  mock.business=()=>Response.json({[key]:"seat_pending"},{status:423});
  expect((await authorizedFetch("/api/action",{method:"POST"})).status).toBe(423);
  await vi.waitFor(()=>expect(mock.paths).toContain(base+"/stream"));
  expect(mock.paths.filter(p=>p==="/api/action")).toHaveLength(1);
  expect(events.verify).toHaveBeenCalledOnce();
  expect(getAuth()).toBeTruthy();
});
it.each([204,401,409])("cancels before late swap, retries only cancellation, terminal HTTP %s",async status=>{
  const {api,seats,mock,events}=fixture();
  await api.load();
  let finish!:(r:Response)=>void;
  mock.swap=()=>new Promise(r=>finish=r);
  const swap=seats.swap("a");
  await vi.waitFor(()=>expect(finish).toBeDefined());
  mock.cancel=async()=>new Response(null,{status:503});
  await seats.cancel();
  finish(Response.json(active));await swap;
  expect(seats.view?.busy).toBe("retry");
  await seats.swap("a");await seats.refresh();
  expect(events.activate).not.toHaveBeenCalled();
  mock.cancel=async()=>new Response(null,{status});
  await seats.cancel();
  expect(getAuth()).toBeNull();
  expect(mock.bodies).toEqual([{attempt_id:"one",seat_id:"a"},{attempt_id:"one"},{attempt_id:"one"},...(status===409?[{}]:[])]);
});
it("never logs out a newer session when cancellation resolves",async()=>{
  const {api,seats,mock}=fixture();
  await api.load();
  mock.cancel=async()=>{login("new");return new Response(null,{status:409});};
  await seats.cancel();
  expect(getAuth()?.loginId).toBe("new");
  expect(mock.paths).not.toContain("/api/logout");
});
it("clears an evicted active login and stops reconnects",async()=>{
  const {api,mock,events}=fixture({...me,seat:active});
  await api.load();
  mock.emit({...active,status:"evicted",reason:"evicted_after_drain"});
  await vi.waitFor(()=>expect(getAuth()).toBeNull());
  expect(events.evicted).toHaveBeenCalledOnce();
});

it("does not accept a cancellation frame from before activation",async()=>{
  const {api,mock,seats}=fixture();
  await api.load();
  await seats.swap("a");
  mock.emit({...pending,status:"cancelled"});
  await new Promise(resolve=>setTimeout(resolve,0));
  expect(getAuth()).toBeTruthy();
});
it("never activates twice if the initial seats read completes an attempt",async()=>{
  const {api,mock,events}=fixture({...me,seat:{status:"pending",attempt_id:"one"}});
  mock.seat=active;
  await api.load();
  expect(events.activate.mock.calls.length+mock.paths.filter(p=>p.includes("/workspace?")).length).toBe(1);
});
it("never trusts an error response containing an active snapshot",async()=>{
  const {api,mock}=fixture({...me,seat:{status:"pending",attempt_id:"one"}});
  mock.read=()=>Response.json(active,{status:500});
  await expect(api.load()).rejects.toThrow();
  expect(mock.paths.some(p=>p.includes("/workspace"))).toBe(false);
});
it("rejects a late failed cancel after a different login entered pending",async()=>{
  const {api,mock,seats}=fixture();
  await api.load();
  let finish!:(r:Response)=>void;
  mock.cancel=()=>new Promise(r=>finish=r);
  const cancelling=seats.cancel();
  await vi.waitFor(()=>expect(finish).toBeDefined());
  login("second");
  seats.reset();
  mock.identity={...me,seat:{...pending,attempt_id:"two"}};
  await api.load();
  finish(new Response(null,{status:503}));
  await cancelling;
  expect(seats.view?.busy).toBeNull();
});
it("keeps a failed cancellation restricted after reloading this login",async()=>{
  const {api,mock,seats}=fixture();
  await api.load();
  mock.cancel=async()=>new Response(null,{status:503});
  await seats.cancel();
  seats.reset();
  await api.load();
  expect(seats.view?.busy).toBe("retry");
  expect(mock.paths.filter(p=>p.endsWith("/stream"))).toHaveLength(1);
});
it("handles a direct unauthorized seat read as sign-out",async()=>{
  const {api,seats,mock}=fixture({...me,seat:active});
  await api.load();
  mock.read=()=>new Response(null,{status:401});
  await seats.refresh();
  expect(getAuth()).toBeNull();
  expect(mock.paths.filter(p=>p===base)).toHaveLength(1);
});
it("resumes the verified login after swap without restarting identity negotiation",async()=>{
  const {api,seats,mock}=fixture();
  await api.load();
  await seats.swap("a");
  expect((await api.load()).account?.user_id).toBe("owner");
  expect(mock.paths.filter(p=>p==="/api/me")).toHaveLength(1);
  expect(mock.paths.filter(p=>p.includes("/workspace?"))).toHaveLength(1);
});
it("never repeats business requests or starts a second stream on a non-seat 423",async()=>{
  const {api,mock,events}=fixture({...me,seat:active});
  await api.load();
  mock.business=()=>Response.json({error:"different"},{status:423});
  await authorizedFetch("/api/action");
  expect(events.verify).not.toHaveBeenCalled();
  expect(mock.paths.filter(p=>p===base+"/stream")).toHaveLength(1);
});
it("retains only the cancellation retry when the committed-login logout fails",async()=>{
  const {api,seats,mock}=fixture();
  await api.load();
  mock.cancel=async()=>new Response(null,{status:409});
  mock.logout=()=>new Response(null,{status:503});
  await seats.cancel();
  expect(seats.view?.busy).toBe("retry");
  expect(getAuth()?.loginId).toBe("test");
});
it.each(["duplicate","too many recommendations"])("does not publish invalid seat lists (%s)",async mode=>{
  const {api,mock,seats}=fixture();
  await api.load();
  mock.emit({...pending,devices:[0,1,2,3].map(i=>({...pending.devices[0],seat_id:mode==="duplicate"?"x":String(i),recommended:mode!=="duplicate"}))});
  await new Promise(resolve=>setTimeout(resolve,0));
  expect(seats.view?.seat.devices).toEqual(pending.devices);
});
it("admits only static method and path pairs on the API origin, until cancellation",async()=>{
  const {api,mock,seats}=fixture();
  await api.load();
  const allowed=new Set(["GET /api/example","POST /api/example/apply"]);
  const before=mock.paths.slice();
  for(const [url,method] of [
    ["/api/example","GET"],["/api/example/apply","POST"],
    ["/api/example","POST"],["/api/example/apply","GET"],["/api/example/","GET"],
    ["//invalid.test/api/example","GET"],["https://invalid.test/api/example","GET"],
    ["/api/test/../example","GET"],["/api/example?other","GET"],["/api/example#other","GET"],
    ["/api/%65xample","GET"],["/api//example","GET"],["/api/example2","GET"],
    ["/api/me","POST"],["//invalid.test/api/me","GET"],["/other/api/me","GET"],
    ["/api/v1/seats/cancel","GET"],["/api/v1/seats","POST"]
  ]){
    expect(allowed.has(seatRequestKey(url,method))).toBe(allowed.has(method+" "+url));
    await expect(authorizedFetch(url,{method})).rejects.toThrow();
  }
  expect(allowed.has(seatRequestKey(location.origin+"/api/example","GET"))).toBe(true);
  expect(mock.paths).toEqual(before);
  const signal=seats.subscriptionSignal;
  expect(signal?.aborted).toBe(false);
  await seats.cancel();
  expect(signal?.aborted).toBe(true);
  expect(seats.subscriptionSignal).toBeUndefined();
});
