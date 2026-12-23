import { afterEach, describe, expect, it, vi } from "vitest";
import { previewSeed } from "./seed";
import { highlightParts, searchParams, validSearchQuery } from "./search";
import { previewSearch, previewSnippet } from "./previewSearch";
import { createPreviewApi, previewStage2 } from "./preview";
import type { Workspace } from "./models";

afterEach(() => vi.unstubAllGlobals());
describe("workspace search contract", () => {
  it("trims Unicode whitespace, validates code points and encodes literal query/filter parameters", () => {
    expect(validSearchQuery("  " + "😀".repeat(200) + " ")).toBe(true);
    expect(validSearchQuery("😀".repeat(201))).toBe(false);
    expect(validSearchQuery("\u3000\u00a0\n")).toBe(false);
    expect(validSearchQuery("x\0")).toBe(false);
    expect(validSearchQuery("\ud800")).toBe(false);
    expect([...searchParams({q:"　😀飞书 %_\\ ",scope:"all",limit:20})]).toEqual([["q","😀飞书 %_\\"],["scope","all"],["limit","20"]]);
    expect([...searchParams({q:"foo",bot_id:"abc",connector_kind:"manual"})]).toEqual([["q","foo"],["bot_id","abc"],["connector_kind","manual"]]);
  });
  it("uses half-open code-point offsets including emoji and combining sequences", () => {
    const parts=highlightParts("😀飞书 12小时",[{start:1,end:3},{start:4,end:8}]);
    expect(parts).toEqual([{text:"😀",marked:false},{text:"飞书",marked:true},{text:" ",marked:false},{text:"12小时",marked:true}]);
    expect(highlightParts("á😀",[{start:1,end:2},{start:2,end:3}]).map(p=>p.text)).toEqual(["a","́","😀"]);
    for (const ranges of [
      [{start:-1,end:1}],[{start:1,end:1}],[{start:1,end:9}],[{start:0,end:1},{start:0,end:2}],
      [{start:0.5,end:1}],[{start:0,end:NaN}],
    ]) expect(highlightParts("😀飞书",ranges)).toEqual([{text:"😀飞书",marked:false}]);
  });
  it("uses server-compatible AND, phrase/title ranking, and all-group counts/limits", () => {
    const state = previewStage2("zh");
    const result = previewSearch(state,{q:"飞书 rElEaSe"});
    expect(result.messages.map(m=>m.message_id)).toEqual(["session-search-recent-user","session-search-history-user","session-search-closed-user"]);
    expect(result.sessions.map(s=>s.session_id)).toEqual(["session-search-history","session-search-closed"]);
    expect(result.tasks.map(p=>p.code)).toEqual(["T-005","T-001"]);
    expect(result.tasks.every(p=>p.matched_field==="description")).toBe(true);
    expect(result.messages[0].highlights).toEqual([{start:1,end:3},{start:4,end:11}]);
    const limited = previewSearch(state,{q:"飞书 release",limit:1});
    expect(limited.counts).toEqual({messages:3,sessions:2,tasks:2});
    expect(limited.has_more).toEqual({messages:true,sessions:true,tasks:true});
    expect(limited.messages).toHaveLength(1);
    const scoped = previewSearch(state,{q:"飞书 release",scope:"sessions"});
    expect(scoped.counts).toEqual({messages:0,sessions:2,tasks:0});
    expect(scoped.messages).toEqual([]);
    expect(previewSearch(state,{q:"release 不存在"}).counts).toEqual({messages:0,sessions:0,tasks:0});
  });
  it("filters historical, closed and manual chats by member/channel without filtering tasks by channel", () => {
    const state=previewStage2("zh");
    const r=previewSearch(state,{q:"飞书 release",bot_id:"bot-orange",connector_kind:"feishu"});
    expect(r.messages[0]).toMatchObject({session_id:"session-search-closed",connector_kind:"feishu"});
    expect(r.messages[0].closed_at).not.toBeNull();
    expect(r.tasks).toHaveLength(2);
    expect(previewSearch(state,{q:"飞书 release",bot_id:"bot-research",connector_kind:"manual"}).messages).toHaveLength(2);
    expect(previewSearch(state,{q:"飞书 release",connector_kind:"wechat"}).counts).toEqual({messages:0,sessions:0,tasks:2});
    state.bots.find(b=>b.bot_id==="bot-orange")!.deleting_at=new Date().toISOString();
    expect(previewSearch(state,{q:"飞书 release",bot_id:"bot-orange"}).counts).toEqual({messages:0,sessions:0,tasks:0});
  });
  it("matches across task fields, including owner filters and exact historical codes", () => {
    const state=previewStage2("zh");
    const task=state.tasks[0];
    task.bot_id="bot-research";
    const both=previewSearch(state,{q:"T-001 飞书",bot_id:"bot-research",scope:"tasks"});
    expect(both.tasks).toMatchObject([{code:"T-001",matched_field:"code",snippet:"T-001",highlights:[{start:0,end:5}]}]);
    task.bot_id="bot-orange";
    expect(previewSearch(state,{q:"T-001 飞书",bot_id:"bot-research"}).tasks).toEqual([]);
    const done=state.task_history![0];
    const canceled={...done,id:"canceled",status:"canceled" as const,code:"T-12345678901234567890"};
    state.task_history!.push(canceled);
    task.title=canceled.code+" and "+done.code;
    for (const row of [done,canceled]) {
      expect(previewSearch(state,{q:row.code.toLowerCase()}).tasks).toMatchObject([{id:row.id,status:row.status,matched_field:"code"}]);
    }
    expect(previewSearch(state,{q:"T-5"}).tasks).toEqual([]);
    expect(previewSearch(state,{q:"T-0005"}).tasks).toEqual([]);
  });
  it("keeps excerpts bounded, merges overlapping ranges, and treats symbols and redactions literally", () => {
    const s=previewSnippet("a".repeat(80)+"😀飞书12小时"+"b".repeat(200),["飞书","书12","12小时"]);
    expect(Array.from(s.snippet).length).toBeLessThanOrEqual(160);
    expect(s.snippet.startsWith("…")).toBe(true);
    expect(highlightParts(s.snippet,s.highlights).find(p=>p.marked)?.text).toBe("飞书12小时");
    const state=previewSeed(),session=state.sessions.find(s=>s.session_id==="session-search-recent")!;
    session.messages[0].content="字面 %_\\ Authorization: Bearer mock-demo-token";
    expect(previewSearch(state,{q:"%_\\"}).messages[0].snippet).toContain("[已脱敏]");
    expect(previewSearch(state,{q:"mock-demo-token"}).messages).toEqual([]);
    expect(previewSearch(state,{q:"已脱敏"}).messages).toEqual([]);
  });
  it("uses current preview data and refuses an aborted request", async () => {
    const storage=new Map<string,string>(), api=createPreviewApi({getItem:k=>storage.get(k)??null,setItem:(k,v)=>storage.set(k,v)},0);
    const state=await api.load();
    storage.set("skiff.preview.v2",JSON.stringify(state));
    expect((await api.search({q:"飞书 release"})).messages).toHaveLength(3);
    await api.mutate({type:"session.delete",session_id:"session-search-closed"});
    expect((await api.search({q:"飞书 release"})).messages).toHaveLength(2);
    await expect(api.search({q:"test"},AbortSignal.abort())).rejects.toMatchObject({name:"AbortError"});
  });
  it("fetches an authenticated search and forwards the abort signal and exact query", async () => {
    const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture-search",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
    const result=previewSearch(previewSeed(),{q:"😀飞书"});
    const controller=new AbortController();
    vi.stubGlobal("fetch",vi.fn(async(path:string,init:RequestInit)=>{
      expect(path).toBe("/api/v1/search?q=%F0%9F%98%80%E9%A3%9E%E4%B9%A6&scope=messages&connector_kind=feishu&limit=50");
      expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-search");
      expect(init.signal).toBe(controller.signal);
      expect(init.cache).toBe("no-store");
      return Response.json(result);
    }));
    const {createRemoteApi}=await import("./remote"), api=createRemoteApi("");
    expect(await api.search({q:" 😀飞书 ",scope:"messages",connector_kind:"feishu",limit:50},controller.signal)).toEqual(result);
  });
  it("preview rejects invalid length, scopes, limits and signed-out searches", () => {
    const state: Workspace=previewSeed();
    for(const options of [{q:"😀".repeat(201)},{q:""},{q:"one",limit:51},{q:"one",scope:"other" as never}]) expect(()=>previewSearch(state,options)).toThrow();
    expect(()=>previewSearch({...state,account:null},{q:"test"})).toThrow();
  });
});
