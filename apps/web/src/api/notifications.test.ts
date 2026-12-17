import { describe, expect, it, vi } from "vitest";
import { browserOSVersion, SSEFrames, notificationCopy } from "./notifications";
import type { WorkspaceEvent } from "./notifications";

describe("notification stream frames", () => {
  it("parses fragmented CRLF frames, comments, and multiline payloads", () => {
    const frames = new SSEFrames(), received: string[][] = [];
    const emit = (type: string, data: string) => received.push([type, data]);
    for (const chunk of ["event: rea", "dy\r\ndata: {}\r", "\n\r\n: keepalive\n\n", "id: 42\nevent: node.reg", "istered\ndata: {\n", 'data: "id":42}\n\n']) frames.push(chunk, emit);
    expect(received).toEqual([["ready", "{}"], ["node.registered", '{\n"id":42}']]);
  });
  it("does not emit incomplete frames", () => {
    const frames = new SSEFrames();
    const data: string[] = [];
    frames.push("event: transfer.updated\ndata: {}", (_, raw) => data.push(raw));
    expect(data).toEqual([]);
    frames.push("\n\n", (_, raw) => data.push(raw));
    expect(data).toEqual(["{}"]);
  });
});

it("re-authenticates an SSE 401 with the current refreshed bearer without navigation",async()=>{
 const {vi}=await import("vitest");vi.resetModules();const values=new Map<string,string>();values.set("skiff.auth.session",JSON.stringify({token:"initial",refreshToken:"refresh",email:"fixture",expiresAt:Date.now()+900000}));const store={getItem:(k:string)=>values.get(k)||null,setItem:(k:string,v:string)=>values.set(k,v),removeItem:(k:string)=>values.delete(k)};vi.stubGlobal("sessionStorage",store);vi.stubGlobal("localStorage",store);
 const assign=vi.fn();vi.stubGlobal("location",{origin:"http://127.0.0.1:28130",assign,reload:assign});let refreshed=0;const tokens:string[]=[];
 vi.stubGlobal("fetch",vi.fn(async(path:string,init:RequestInit)=>{if(path.endsWith("/oauth2/token")){refreshed++;return Response.json({access_token:"renewed",refresh_token:"next",expires_in:900});}const token=new Headers(init.headers).get("authorization")!;tokens.push(token);if(token==="Bearer initial")return new Response(null,{status:401});return new Response('event: ready\ndata: {}\n\n',{headers:{"content-type":"text/event-stream"}});}));
 const controller=new AbortController();try{const {subscribeWorkspace}=await import("./notifications");await subscribeWorkspace("","user",controller.signal,()=>controller.abort());expect(tokens).toEqual(["Bearer initial","Bearer renewed"]);expect(refreshed).toBe(1);expect(assign).not.toHaveBeenCalled();const {startAuthRefresh}=await import("./auth");startAuthRefresh()();}finally{controller.abort();vi.unstubAllGlobals();vi.resetModules();}
});

it("delivers schedule.updated through the authenticated notification stream", async () => {
  vi.resetModules();
  const values = new Map([["skiff.auth.session", JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900000})]]);
  const storage = {getItem:(key:string)=>values.get(key)||null,setItem:(key:string,value:string)=>{values.set(key,value);},removeItem:(key:string)=>values.delete(key)};
  vi.stubGlobal("sessionStorage",storage);
  vi.stubGlobal("localStorage",storage);
  vi.stubGlobal("navigator",{userAgent:"Linux; Android 15",maxTouchPoints:5});
  const event: WorkspaceEvent = {
    event_id:"schedule-change",type:"schedule.updated",user_id:"owner",resource_type:"schedule",resource_id:"task",
    occurred_at:new Date().toISOString(),payload:{operation:"update",status:"active",enabled:true},
  };
  const frame = (change: WorkspaceEvent) => "event: schedule.updated\ndata: " + JSON.stringify(change) + "\n\n";
  const fetcher = vi.fn(async (path:string, init:RequestInit) => {
    expect(path).toBe("/notifications/stream");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer fixture");
    expect(new Headers(init.headers).get("X-Skiff-Browser-OS")).toBe("Android 15");
    expect(new Headers(init.headers).get("X-Skiff-Notification-Features")).toBe("chat-stream-v1,notice-v1");
    return new Response("event: ready\ndata: {}\n\n" + frame({...event,user_id:"other",event_id:"other"}) + frame(event) + frame(event),
      {headers:{"content-type":"text/event-stream"}});
  });
  vi.stubGlobal("fetch",fetcher);
  const controller=new AbortController(), received: (WorkspaceEvent|undefined)[]=[];
  try {
    const {subscribeWorkspace}=await import("./notifications");
    const ready=vi.fn();
    await subscribeWorkspace("","owner",controller.signal,change=>{
      received.push(change);
      if(change)controller.abort();
    },undefined,ready);
    expect(ready).toHaveBeenCalledTimes(1);
    expect(received).toEqual([undefined,event]);
    expect(fetcher).toHaveBeenCalledTimes(1);
  } finally {
    controller.abort(); vi.unstubAllGlobals(); vi.resetModules();
  }
});

it("reports readable browser operating system versions including desktop-mode iPad",()=>{
  expect(browserOSVersion("Mozilla/5.0 (Macintosh; Intel Mac OS X 15_4)")).toBe("macOS 15.4");
  expect(browserOSVersion("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/18.4 Safari/605.1.15",5)).toBe("iPadOS / Safari 18.4");
  expect(browserOSVersion("Macintosh",5)).toBe("iPadOS");
  expect(browserOSVersion("iPad; CPU OS 18_4 like Mac OS X")).toBe("iPadOS 18.4");
  expect(browserOSVersion("iPhone; CPU iPhone OS 18_4 like Mac OS X")).toBe("iOS 18.4");
  expect(browserOSVersion("Linux; Android 15; Pixel 8")).toBe("Android 15");
  expect(browserOSVersion("Windows NT 10.0; Win64; x64")).toBe("Windows 10/11");
  expect(browserOSVersion("Linux x86_64")).toBe("Linux");
});


it("interrupts reconnect sleep and cancels a half-open response reader when foreground replaces its subscription",async()=>{
  vi.resetModules();vi.useFakeTimers();vi.spyOn(Math,"random").mockReturnValue(0);
  const values=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  const storage={getItem:(key:string)=>values.get(key)||null,setItem:(key:string,value:string)=>{values.set(key,value);},removeItem:(key:string)=>values.delete(key)};
  vi.stubGlobal("sessionStorage",storage);vi.stubGlobal("localStorage",storage);
  let offline=true;const cancels=vi.fn(),calls:AbortSignal[]=[];
  vi.stubGlobal("fetch",vi.fn(async(_path:string,init:RequestInit)=>{calls.push(init.signal!);if(offline)throw Error("offline");const stream=new ReadableStream<Uint8Array>({start(){},cancel:cancels});return new Response(stream,{headers:{"content-type":"text/event-stream"}});}));
  const first=new AbortController(),second=new AbortController(),third=new AbortController();
  const {subscribeWorkspace}=await import("./notifications");
  try{
    const old=subscribeWorkspace("","user",first.signal,()=>{});
    await vi.advanceTimersByTimeAsync(0);
    for(const delay of [250,500,1000,2000,4000,8000])await vi.advanceTimersByTimeAsync(delay);
    expect(calls).toHaveLength(7);
    first.abort();await old;
    offline=false;
    const dormant=subscribeWorkspace("","user",second.signal,()=>{});await vi.advanceTimersByTimeAsync(0);expect(calls).toHaveLength(8);
    second.abort();await dormant;expect(cancels).toHaveBeenCalledTimes(1);expect(calls[7].aborted).toBe(true);
    const renewed=subscribeWorkspace("","user",third.signal,()=>{});await vi.advanceTimersByTimeAsync(0);expect(calls).toHaveLength(9);
    third.abort();await renewed;expect(cancels).toHaveBeenCalledTimes(2);
  }finally{first.abort();second.abort();third.abort();vi.restoreAllMocks();vi.unstubAllGlobals();vi.useRealTimers();vi.resetModules();}
});

it("localizes transfer errors independently of the reporting client locale", () => {
  for (const message of ["connection_failed", "Direct connection failed. Check both networks and retry."]) {
    const notice = {kind:"transfer.failed", resource_type:"transfer", resource_id:"f", resource_name:"f", title:"发送失败", title_en:"Transfer failed", message, message_en:"File transfer failed."};
    expect(notificationCopy(notice, "zh").message).toBe("点对点连接失败，请检查双方网络后重试。");
    expect(notificationCopy(notice, "en").message).toBe(notice.message_en);
  }
});

it("renders legacy Pai deletion copy without changing resource names or other notifications", () => {
  const notice = {kind:"bot.delete", resource_type:"bot", resource_id:"b", resource_name:"成员 A", title:"删除成员「成员 A」失败", title_en:'Could not delete member "Member A"', message:"成员及其附件已清理。", message_en:"The member and its attachments have been removed."};
  expect(notificationCopy(notice, "zh")).toEqual({title:"删除派派「成员 A」失败", message:"派派及其附件已清理。"});
  expect(notificationCopy(notice, "en")).toEqual({title:'Could not delete Pai "Member A"', message:"The Pai and its attachments have been removed."});
  expect(notificationCopy({...notice, kind:"session.delete"}, "zh")).toEqual({title:notice.title, message:notice.message});
});
