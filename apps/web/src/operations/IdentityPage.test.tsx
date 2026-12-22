// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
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
    await act(async () => root.render(<IdentityPage login={false} />));
    expect(document.title).toBe("404");
    expect(container.textContent).toMatch(/^404 · (页面不存在|Page not found)$/);
    expect(container.querySelector("a,button,form")).toBeNull();
    expect(fetcher).toHaveBeenCalledTimes(error ? 0 : 2);
  } finally {
    await act(async () => root.unmount());
  }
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
    await act(async()=>root.render(<IdentityPage login={false}/>));
    expect(container.querySelector("nav [aria-current]")?.getAttribute("href")).toBe("#users-panel");
    expect([...container.querySelectorAll("nav a")].map(a=>a.getAttribute("href")))
      .toEqual(["#users-panel","#skiff-skills-panel","#push-panel"]);
    expect(fetcher.mock.calls.map(([url])=>new URL(url,location.origin).pathname))
      .toEqual(["/oauth2/token","/identity-api/api/me","/admin/users"]);
  } finally { await act(async()=>root.unmount()); }
});
