// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { Box } from "lucide-react";
import { HostSync } from "../api/hostSync";
import { IdentityPage, verificationDestination } from "./IdentityPage";

it("names only masked verification destinations", () => {
  expect(verificationDestination({identifier:"a***@example.test"})).toMatch(/邮箱|email/);
  expect(verificationDestination({identifier:"12***0000"})).toMatch(/短信|SMS/);
  expect(verificationDestination({identifier:"user@example.test"})).not.toContain("user@example.test");
});

afterEach(() => {
  vi.unstubAllGlobals();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
});

it.each(["login_required", "access_denied", "ordinary", "disabled", "403"])("shows only a neutral 404 for %s", async reason => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({matches:false, addEventListener:vi.fn(), removeEventListener:vi.fn()}));
  const error = ["login_required","access_denied"].includes(reason);
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json({access_token:"fixture"}))
    .mockResolvedValueOnce(Response.json({is_admin:reason !== "ordinary", disabled:reason === "disabled"}, {status:reason === "403" ? 403 : 200}));
  vi.stubGlobal("fetch", fetcher);
  const query = error ? "error=" + reason : "code=fixture";
  history.replaceState(null, "", "/operations/?" + query + "&state=state");
  sessionStorage.setItem("paico.operations.pending", JSON.stringify({state:"state",verifier:"fixture",created:Date.now()}));
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<IdentityPage />));
    expect(document.title).toBe("404");
    expect(container.textContent).toMatch(/^404 · (页面不存在|Page not found)$/);
    expect(container.querySelector("a,button,form")).toBeNull();
    expect(fetcher).toHaveBeenCalledTimes(error ? 0 : 2);
  } finally {
    await act(async () => root.unmount());
  }
});

it.each(["model","sales"])("restricts %s navigation, hash and requests", async role => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({matches:false,addEventListener:vi.fn(),removeEventListener:vi.fn()}));
  vi.stubGlobal("ResizeObserver", class { observe(){} disconnect(){} });
  const fetcher=vi.fn().mockResolvedValueOnce(Response.json({access_token:"fixture"}))
    .mockResolvedValueOnce(Response.json({id:'operator',is_admin:false,paico_roles:[role]}))
    .mockResolvedValueOnce(Response.json({invite_codes:[],total:0}));
  vi.stubGlobal("fetch",fetcher);
  history.replaceState(null,"","/operations/?code=fixture&state=state");
  sessionStorage.setItem("paico.operations.pending",JSON.stringify({state:"state",verifier:"fixture",created:Date.now(),panel:"#users-panel"}));
  const sample=(await import("../../../../packages/protocol/testdata/host-v1/http.json")).default.managed.body;
  const sync=new HostSync();
  sync.connection(true);
  const batch=sync.begin();
  batch.publish(batch.decode({...sample,onboarding:{...sample.onboarding,extensions:{operations_panels:true}}},false));
  const page={id:"health",label:{zh:"健康",en:"Health"},icon:Box,Panel:()=>null};
  const container=document.createElement("div"), root=createRoot(container);
  try {
    await act(async()=>root.render(<IdentityPage extensions={{sync,registered:{"operations.panels":[page,{...page,id:"providers",role:"model"}]}}}/>));
    expect([...container.querySelectorAll("nav a")].map(a=>a.getAttribute("href"))).toEqual([role==="model"?"#providers":"#registration-panel"]);
    expect(container.querySelector(".ops-policy")).toBeNull();
    expect(fetcher.mock.calls.slice(2).map(([u])=>u.pathname)).toEqual(role==="model"?[]:["/admin/invite-codes"]);
  } finally { await act(async()=>root.unmount()); }
});

it("keeps the public menu and gates only row extensions by grant and Identity subject", async () => {
  vi.stubGlobal("ResizeObserver",class { observe() {} disconnect() {} });
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({matches:false, addEventListener:vi.fn(), removeEventListener:vi.fn()}));
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json({access_token:"fixture"}))
    .mockResolvedValueOnce(Response.json({id:"admin",is_admin:true,disabled:false}))
    .mockResolvedValueOnce(Response.json({users:[{id:"identity-id",sub:"account-sub",name:"Kai",email:"kai@example.test"},{id:"no-sub"}],offset:0,total:2})));
  history.replaceState(null, "", "/operations/?code=fixture&state=state");
  sessionStorage.setItem("paico.operations.pending", JSON.stringify({state:"state",verifier:"fixture",created:Date.now()}));
  const sample = (await import("../../../../packages/protocol/testdata/host-v1/http.json")).default.managed.body;
  const sync = new HostSync();
  sync.connection(true);
  const extensions = {sync,registered:{
    "operations.userRowActions":[{id:"more-test",label:{zh:"查看",en:"View"},Dialog:({subject,name,email}:{subject:string;name:string;email?:string})=><div role="dialog">{subject} {name} {email}</div>}],
    "operations.userStatus":({subject}:{subject:string}) => <mark>{subject}</mark>}};
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<IdentityPage extensions={extensions}/>));
    expect(container.querySelector("mark")).toBeNull();
    const more=container.querySelectorAll<HTMLButtonElement>("td button[aria-haspopup]");
    expect(more).toHaveLength(2);
    const view = () => [...document.querySelectorAll<HTMLButtonElement>('[role=menuitem]')].find(b=>/查看|View/.test(b.textContent!));
    act(()=>more[0].click());
    expect(view()).toBeUndefined();
    act(()=>more[0].click());
    const batch = sync.begin();
    act(() => batch.publish(batch.decode({...sample,onboarding:{...sample.onboarding,extensions:{operations_panels:true}}},false)));
    expect(container.querySelector("mark")).toBeNull();
    act(()=>more[1].click());
    expect(view()).toBeUndefined();
    act(()=>more[1].click());
    act(()=>more[0].click());
    document.body.append(container);
    const main=more[0].closest("main")!;
    main.scrollTop=123;
    act(()=>view()!.click());
    expect(main.scrollTop).toBe(0);
    expect(document.querySelector('[role=menu]')).toBeNull();
    expect(container.querySelector('main > [role=dialog]')?.textContent).toBe("account-sub Kai kai@example.test");
    expect(more[0].closest("[hidden]")).not.toBeNull();
    act(() => sync.connection(false));
    expect(container.querySelector("[role=dialog]")).toBeNull();
    expect(more[0].closest("[hidden]")).toBeNull();
    await new Promise(requestAnimationFrame);
    expect(document.activeElement).toBe(more[0]);
    expect(main.scrollTop).toBe(123);
    sync.connection(true);
    const next = sync.begin();
    act(()=>next.publish(next.decode({...sample,onboarding:{...sample.onboarding,extensions:{operations_panels:true}}},false)));
    expect(container.querySelector("[role=dialog]")).toBeNull();
  } finally { await act(async () => root.unmount()); container.remove(); }
});

it("opens an authorized static page from the login hash and unmounts it on revocation", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({matches:false, addEventListener:vi.fn(), removeEventListener:vi.fn()}));
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json({access_token:"fixture"}))
    .mockResolvedValueOnce(Response.json({id:"admin",is_admin:true,disabled:false}))
    .mockResolvedValueOnce(Response.json({users:[],offset:0,total:0})));
  history.replaceState(null, "", "/operations/?code=fixture&state=state");
  sessionStorage.setItem("paico.operations.pending", JSON.stringify({panel:"#extra-panel",state:"state",verifier:"fixture",created:Date.now()}));
  const sample = (await import("../../../../packages/protocol/testdata/host-v1/http.json")).default.managed.body;
  const sync = new HostSync();
  sync.connection(true);
  const batch = sync.begin();
  batch.publish(batch.decode({...sample,onboarding:{...sample.onboarding,extensions:{operations_panels:true}}},false));
  const extra = {id:"extra-panel",label:{zh:"扩展",en:"Extra"}, icon:Box, Panel:() => <h1>Fixture</h1>};
  const extensions = {sync, registered:{"operations.panels":[extra, {...extra,id:"other-panel"}, extra, {...extra,id:"users-panel"}, {...extra,id:"registration-panel"}, {...extra,id:"https://invalid.test"}]}};
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<IdentityPage extensions={extensions}/>));
    expect([...container.querySelectorAll<HTMLAnchorElement>("nav a")].map(a=>a.hash)).toEqual(["#users-panel","#registration-panel","#skiff-skills-panel","#push-panel","#extra-panel","#other-panel"]);
    expect(container.querySelector("nav a[aria-current]")?.getAttribute("href")).toBe("#extra-panel");
    expect(container.querySelector("main#extra-panel h1")?.textContent).toBe("Fixture");
    act(() => sync.connection(false));
    expect(container.querySelector("main")?.id).toBe("users-panel");
    expect(container.querySelectorAll("nav a")).toHaveLength(4);
    expect(location.hash).toBe("#users-panel");
    expect(container.textContent).not.toContain("Fixture");
  } finally { await act(async () => root.unmount()); }
});

it.each(["#skiff-cloud-agents-panel","#skiff-cloud-storage-panel"])("keeps retired bookmarks %s on the user list without service requests",async panel=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("matchMedia",()=>({matches:false,addEventListener:vi.fn(),removeEventListener:vi.fn()}));
  const fetcher=vi.fn().mockResolvedValueOnce(Response.json({access_token:"fixture"}))
    .mockResolvedValueOnce(Response.json({id:"admin",is_admin:true,disabled:false}))
    .mockResolvedValueOnce(Response.json({users:[],offset:0,total:0}));
  vi.stubGlobal("fetch",fetcher);
  history.replaceState(null,"","/operations/?code=fixture&state=state");
  sessionStorage.setItem("paico.operations.pending",JSON.stringify({panel,state:"state",verifier:"fixture",created:Date.now()}));
  const container=document.createElement("div");
  const root=createRoot(container);
  try {
    await act(async()=>root.render(<IdentityPage/>));
    expect(container.querySelector("nav [aria-current]")?.getAttribute("href")).toBe("#users-panel");
    expect([...container.querySelectorAll("nav a")].map(a=>a.getAttribute("href")))
      .toEqual(["#users-panel","#registration-panel","#skiff-skills-panel","#push-panel"]);
    expect(fetcher.mock.calls.map(([url])=>new URL(url,location.origin).pathname))
      .toEqual(["/oauth2/token","/identity-api/api/me","/admin/users"]);
  } finally { await act(async()=>root.unmount()); }
});

it("keeps the shell mounted while Recommended skills renews after a rejected bearer", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("matchMedia",()=>({matches:false, addEventListener:vi.fn(), removeEventListener:vi.fn()}));
  history.replaceState(null,"","/operations/?code=demo&state=demo");
  sessionStorage.setItem("paico.operations.pending",JSON.stringify({state:"demo",verifier:"demo",created:Date.now()}));
  let grants=0;
  vi.stubGlobal("fetch", vi.fn(async(url:string|URL,init:RequestInit)=>{
    const name=new URL(url,location.origin).pathname;
    if(name==="/oauth2/token")return Response.json({access_token:"sample"+(++grants),expires_in:900});
    if(name==="/identity-api/api/me")return Response.json({id:"demo",is_admin:true});
    if(name==="/admin/users")return Response.json({users:[],total:0,offset:0});
    if(new Headers(init.headers).get("Authorization")==="Bearer sample1")return new Response(null,{status:401});
    return Response.json({skills:[{id:"guide",name:"整理文档",slug:"organize",scope:"both",enabled:true}]});
  }));
  const host=document.createElement("div");
  const root=createRoot(host);
  try {
    await act(async()=>root.render(<IdentityPage/>));
    const nav=host.querySelector("nav");
    await act(async()=>{
      history.replaceState(null,"","#skiff-skills-panel");
      window.dispatchEvent(new Event("hashchange"));
    });
    expect(host.textContent).toContain("整理文档");
    expect(host.querySelector("nav")).toBe(nav);
    expect(host.querySelector('[role=alert]')).toBeNull();
    expect(grants).toBe(2);
  } finally {await act(async()=>root.unmount());}
});

it("restores the registration bookmark only for admins and clears the whole panel on loss of access", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({matches:false, addEventListener:vi.fn(), removeEventListener:vi.fn()}));
  history.replaceState(null, "", "/operations/?code=fixture&state=state");
  sessionStorage.setItem("paico.operations.pending", JSON.stringify({panel:"#registration-panel",state:"state",verifier:"fixture",created:Date.now()}));
  let denied = false;
  const fetcher = vi.fn(async (url: string | URL) => {
    const name = new URL(url, location.origin).pathname;
    if (name === "/oauth2/token") return Response.json({access_token:"fixture"});
    if (name === "/identity-api/api/me") return Response.json({id:"me",is_admin:true,disabled:false});
    if (name === "/admin/registration-policy") return Response.json({registration_mode:"invite_only",user_invite_quota:1});
    if (name === "/admin/invite-codes" && !denied) return Response.json({invite_codes:[{id:"owned",code:"sample-owned",status:"active"}],total:1,offset:0});
    return Response.json({},{status:403});
  });
  vi.stubGlobal("fetch", fetcher);
  const host = document.createElement("div");
  const root = createRoot(host);
  try {
    await act(async () => root.render(<IdentityPage/>));
    expect(host.querySelector("main")?.id).toBe("registration-panel");
    expect(host.querySelector("code")?.textContent).toBe("sample-owned");
    denied = true;
    await act(async () => { window.dispatchEvent(new Event("focus")); });
    expect(host.textContent).toMatch(/重新登录|Sign in again/);
    expect(host.querySelector("a")?.getAttribute("href")).toBe("/");
    expect(host.querySelector("nav,code,button,dialog")).toBeNull();
    expect(sessionStorage.length).toBe(0);
  } finally { await act(async () => root.unmount()); }
});
