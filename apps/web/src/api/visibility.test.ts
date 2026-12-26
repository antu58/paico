// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {authorizedFetch} from "./auth";
import {desktop} from "../desktop";
import {composerTyping, displayChat, presentOnce, viewStream, viewing} from "./visibility";

vi.mock("./auth",()=>({authorizedFetch:vi.fn(async()=>new Response(null,{status:204}))}));
vi.mock("../desktop",()=>({desktop:{viewIdle:vi.fn(async()=>0)}}));
const flush=async()=>{for(let n=0;n<8;n++)await Promise.resolve();};

beforeEach(()=>{
  const store=new Map<string,string>();
  vi.stubGlobal("localStorage",{
    getItem:(key:string)=>store.get(key)??null,
    setItem:(key:string,value:string)=>store.set(key,value),
    removeItem:(key:string)=>store.delete(key)
  });
});

afterEach(()=>{
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
  document.body.replaceChildren();
});

it("renews only the current window, generation and focused conversation",async()=>{
  vi.useFakeTimers();
  const focus=vi.spyOn(document,"hasFocus").mockReturnValue(true);
  const idle=vi.mocked(desktop!.viewIdle!);
  idle.mockResolvedValue(59000);
  const first=viewStream(""), second=viewStream("");
  expect(first.header.split(":").slice(0,2)).toEqual(second.header.split(":").slice(0,2));
  expect(first.header).not.toBe(second.header);
  const close=displayChat("chat-a");
  const latest=()=>JSON.parse(String(vi.mocked(authorizedFetch).mock.calls.at(-1)?.[1]?.body));
  try {
    first.ready(); second.ready(); first.close();
    await flush();
    expect(latest()).toMatchObject({generation:second.header.split(":")[2],visible_session_id:"chat-a",idle_ms:59000});
    idle.mockResolvedValue(60000);
    await vi.advanceTimersByTimeAsync(1000);
    expect(latest().visible_session_id).toBe("");
    idle.mockResolvedValue(0);
    focus.mockReturnValue(false);
    expect(await viewing()).toBe(60000);
    focus.mockReturnValue(true);
    const modal=document.body.appendChild(document.createElement("dialog"));
    modal.open=true;
    await flush();
    expect(latest().visible_session_id).toBe("");
    modal.remove();
    await flush();
    expect(latest().visible_session_id).toBe("chat-a");
    close();
    await flush();
    expect(latest().visible_session_id).toBe("");
  } finally { close();second.close(); }
});

it("does not display a replay in another tab of the same browser",async()=>{
  const notify=vi.fn();
  await presentOnce("account.notice",notify);
  await presentOnce("account.notice",notify);
  await presentOnce("other.notice",notify);
  expect(notify).toHaveBeenCalledTimes(2);
});

it("reports typing without draft content and expires on idle",async()=>{
  vi.useFakeTimers();
  vi.spyOn(document,"hasFocus").mockReturnValue(true);
  vi.mocked(desktop!.viewIdle!).mockResolvedValue(0);
  const stream=viewStream("");
  const close=displayChat("chat");
  const latest=()=>JSON.parse(String(vi.mocked(authorizedFetch).mock.calls.at(-1)?.[1]?.body));
  try {
    stream.ready();
    composerTyping(true);
    await flush();
    expect(latest().typing).toBe(true);
    await vi.advanceTimersByTimeAsync(4000);
    expect(latest().typing).toBe(false);
    composerTyping(true);
    close();
    await flush();
    expect(latest()).toMatchObject({visible_session_id:"",typing:false});
  } finally {stream.close();}
});
