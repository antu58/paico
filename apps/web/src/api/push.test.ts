// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { SkiffPushPresence, parsePushLink, pushLink, shouldSuppress, stablePushDeviceId, createPushNotifications, eventPush, resolvePushTarget } from "./push";
import type { Workspace } from "./models";
import type { WorkspaceEvent } from "./notifications";
import type { DesktopBridge } from "../desktop";

const flush = async () => { for(let i=0;i<10;i++)await Promise.resolve(); };
describe("push integration",()=>{
  it("distinguishes active approvals in the same session and ignores resolved cards",()=>{
    const messages=["a","b"].map(message_id=>({message_id,role:"assistant",content:"private",question_card:{kind:"agent-approval",activity_id:message_id},card_status:null as string|null}));
    const workspace={sessions:[{session_id:"s",bot_id:"b",messages}]} as unknown as Workspace;
    const notice=(id:string)=>eventPush({event_id:id,type:"message.created",resource_type:"message",resource_id:id,user_id:"account",occurred_at:"",payload:{operation:"insert",role:"assistant",session_id:"s"}},workspace,true);
    expect(notice("a")).toMatchObject({tag:"approval:a",body:"A permission request needs your decision."});
    messages[0].card_status="allowed";
    expect(notice("a")).toBeUndefined();
    expect(notice("b")?.tag).toBe("approval:b");
  });
  it("resolves uncached historical sessions from REST and refuses wrong ownership",async()=>{
    const workspace={account:{user_id:"account"},bots:[{bot_id:"bot1"}],sessions:[{session_id:"old",bot_id:"bot1"}]} as unknown as Workspace;
    const load=vi.fn(async()=>workspace);
    expect(await resolvePushTarget("skiff://bot/bot1/session/old","account",load)).toEqual({target:{bot:"bot1",session:"old"},workspace});
    expect(load).toHaveBeenCalledWith({bot:"bot1",session:"old"});
    expect(await resolvePushTarget("skiff://bot/bot2/session/old","account",load)).toBeNull();
    expect(await resolvePushTarget("skiff://bot/bot1/session/old","other",load)).toBeNull();
    expect(await resolvePushTarget("skiff://home","account",load)).toBeNull();
    expect(load).toHaveBeenCalledTimes(3);
  });
  it("uses fixed notification text and routes a committed assistant reply, not transient streaming or user messages",()=>{
    const workspace={sessions:[{session_id:"session1",bot_id:"bot1",messages:[{message_id:"message",role:"assistant",content:"private content",status:"sent"}]}]} as unknown as Workspace;
    const event={event_id:"event",type:"message.created",resource_type:"message",resource_id:"message",user_id:"account",occurred_at:"",payload:{operation:"insert",role:"assistant",session_id:"session1"}} satisfies WorkspaceEvent;
    expect(eventPush(event,workspace,true)).toMatchObject({body:"You have a new reply.",deepLink:"skiff://bot/bot1/session/session1"});
    expect(eventPush({...event,type:"chat.stream.delta"},workspace,true)).toBeUndefined();
    expect(eventPush({...event,payload:{...event.payload,role:"user"}},workspace,true)).toBeUndefined();
  });
  it.each(["web","desktop"] as const)("registers %s and throttles active heartbeats; never sends background ones; unregisters with Bearer",async(platform)=>{
    vi.useFakeTimers();
    try {
      let active=true;
      const fetchImpl=vi.fn(async (_url: RequestInfo|URL, _init?: RequestInit)=>new Response(null,{status:204}));
      const presence=new SkiffPushPresence(platform,{appId:"skiff",deviceId:"device",baseUrl:"/push",authTokenProvider:()=>"access",fetchImpl},()=>active);
      presence.start();await flush();
      expect(fetchImpl).toHaveBeenCalledTimes(1);
      expect(JSON.parse(fetchImpl.mock.calls[0]![1]!.body as string)).toMatchObject({app_id:"skiff",platform,channel:"web_local",sandbox:false});
      expect(JSON.parse(fetchImpl.mock.calls[0]![1]!.body as string)).not.toHaveProperty("user_id");
      await vi.advanceTimersByTimeAsync(20_000);
      expect(fetchImpl).toHaveBeenCalledTimes(2);
      active=false;await presence.update();await vi.advanceTimersByTimeAsync(60_000);
      expect(fetchImpl).toHaveBeenCalledTimes(2);
      active=true;await presence.update();
      expect(fetchImpl).toHaveBeenCalledTimes(3);
      await presence.unregister();presence.start();await vi.advanceTimersByTimeAsync(60_000);
      expect(fetchImpl).toHaveBeenCalledTimes(4);
      expect(fetchImpl.mock.calls[3]).toEqual(["/push/v1/devices/device?app_id=skiff",expect.objectContaining({method:"DELETE",headers:expect.objectContaining({Authorization:"Bearer access"})})]);
    }finally{vi.useRealTimers();}
  });
  it("keeps installation ids stable and validates notification targets",()=>{
    const values=new Map<string,string>();
    const storage={getItem:(key:string)=>values.get(key)??null,setItem:(key:string,value:string)=>{values.set(key,value);}};
    const id=stablePushDeviceId(storage,"web");
    expect(stablePushDeviceId(storage,"web")).toBe(id);
    expect(stablePushDeviceId(storage,"desktop")).not.toBe(id);
    const deepLink=pushLink("bot1","session1");
    expect(parsePushLink(deepLink)).toEqual({bot:"bot1",session:"session1"});
    expect(parsePushLink("skiff://bot/../session/a")).toBeNull();
    expect(shouldSuppress({title:"PaiCo",body:"Reply",deepLink},true,"session1")).toBe(true);
    expect(shouldSuppress({title:"PaiCo",body:"Reply",deepLink},false,"session1")).toBe(false);
    expect(shouldSuppress({title:"PaiCo",body:"Reply",deepLink},true,"session2")).toBe(false);
  });
  it("uses the browser notification API and focuses and navigates on click",()=>{
    let instance:FakeNotification|undefined;
    const navigate=vi.fn();
    class FakeNotification {
      static permission="granted";
      static async requestPermission(){return "granted";}
      onclick:(()=>void)|null=null;
      close=vi.fn();
      constructor(readonly title:string,readonly options:NotificationOptions){instance=this;}
    }
    vi.stubGlobal("Notification",FakeNotification);
    const focus=vi.spyOn(window,"focus").mockImplementation(()=>{});
    try {
      const notices=createPushNotifications({appId:"skiff",deviceId:"device",baseUrl:"/push",authTokenProvider:()=>"access"},undefined,navigate);
      const deepLink=pushLink("bot1","session1");
      expect(notices.notify({title:"PaiCo",body:"Reply",deepLink})).toEqual({shown:true});
      expect(instance?.options.data).toEqual({deep_link:deepLink});
      instance?.onclick?.();
      expect(focus).toHaveBeenCalled();
      expect(instance?.close).toHaveBeenCalled();
      expect(navigate).toHaveBeenCalledWith(deepLink);
      notices.dispose();
    }finally{focus.mockRestore();vi.unstubAllGlobals();}
  });
  it("passes Electron notices through native IPC and dispatches click navigation",()=>{
    const navigate=vi.fn(),notifyPush=vi.fn(async()=>{}),dispose=vi.fn();let click:(url:string)=>void=()=>{};
    const bridge={notifyPush,onPushNavigate:(fn:typeof click)=>{click=fn;return dispose;}} as unknown as DesktopBridge;
    const notices=createPushNotifications({appId:"skiff",deviceId:"device",baseUrl:"/push",authTokenProvider:()=>"access"},bridge,navigate);
    const link=pushLink("bot1","session1");
    notices.notify({title:"PaiCo",body:"Reply",deepLink:link});expect(notifyPush).toHaveBeenCalledWith({title:"PaiCo",body:"Reply",deepLink:link});
    click(link);expect(navigate).toHaveBeenCalledWith(link);notices.dispose();expect(dispose).toHaveBeenCalled();
  });
});
