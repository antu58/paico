import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {actions, createResourceClient, type Transfer} from "./resourceRequests";
import {safeFilename} from "../components/MessageResource";

const file = {id:"f",node_id:"desktop-1",device_name:"Mac",name:"report.txt",size_bytes:2,mime_type:"text/plain"};
const card: Transfer = {schema:1,id:"m",rev:3,kind:"transfer",title:"Report",operation:"move",
  target_name:"Cloud",target_node_id:"cloud",status:"failed",items:[{...file,status:"failed",retryable:true}]};
const request = vi.fn<typeof fetch>();
const client = createResourceClient("",()=>true);
const signal = new AbortController().signal;

beforeEach(()=>{
  vi.stubGlobal("sessionStorage",{getItem:()=>JSON.stringify({token:"synthetic",email:"fixture@example.test",expiresAt:Date.now()+900000})});
  vi.stubGlobal("fetch",request);
});
afterEach(()=>{vi.unstubAllGlobals();request.mockReset();});

it("requires explicit retry eligibility and excludes unknown outcomes, retained sources and successful entries",()=>{
  for (const status of ["partial","failed","canceled"] as const) expect(actions({...card,status})).toEqual(["retry"]);
  for (const error_code of ["SOURCE_RETAINED","DELIVERY_UNKNOWN"])
    expect(actions({...card,items:[{...card.items[0],error_code}]})).toEqual([]);
  for (const status of ["running","pending","completed"] as const)
    expect(actions({...card,items:[{...card.items[0],status}]})).toEqual([]);
  expect(actions({...card,items:[{...file,status:"failed"}]})).toEqual([]);
  expect(actions({...card,status:"completed"})).toEqual([]);
  expect(actions({...card,status:"running"})).toEqual(["cancel"]);
  expect(actions({...card,status:"pending",items:[{...file,status:"pending"}]})).toEqual(["confirm","cancel"]);
});

it("conflicts refresh the original card with no command replay",async()=>{
  const next = {...card,status:"completed",rev:5};
  request.mockResolvedValueOnce(Response.json({code:"CONFLICT"},{status:409})).mockResolvedValueOnce(Response.json(next));
  expect(await client.transfer(card,"retry",signal)).toEqual({next,conflict:"CONFLICT"});
  expect(request.mock.calls.map(([path,init])=>[path,init?.method??"GET",init?.body])).toEqual([
    ["/api/v1/message-resources/m/retry","POST",'{"rev":3}'],["/api/v1/message-resources/m","GET",undefined],
  ]);
});

it("does not replay commands on lost authorization or accept stale action responses",async()=>{
  request.mockResolvedValueOnce(Response.json({code:"ACCESS_REVOKED"},{status:401}));
  await expect(client.transfer(card,"retry",signal)).rejects.toThrow("ACCESS_REVOKED");
  expect(request).toHaveBeenCalledTimes(1);
  request.mockResolvedValueOnce(Response.json(card));
  await expect(client.transfer(card,"retry",signal)).rejects.toThrow("CONFLICT");
});

it("authorizes each fixed route separately, never follows redirects or sends cookies",async()=>{
  request.mockImplementation(async()=>new Response("ok"));
  await client.bytes("m",file,signal);
  await client.bytes("m",{name:"draft.html",version:2,size_bytes:2,mime_type:"text/html"},signal);
  expect(request.mock.calls.map(([path])=>path)).toEqual(["/api/v1/message-resources/m/files/f","/api/v1/message-resources/m/versions/2"]);
  for (const [,init] of request.mock.calls) {
    expect(init).toMatchObject({cache:"no-store",credentials:"omit",redirect:"error",referrerPolicy:"no-referrer"});
    expect(new Headers(init?.headers).get("Authorization")).toBe("Bearer synthetic");
  }
});

it.each(["BUSY","CLOUD_STORAGE_QUOTA_EXCEEDED","SOURCE_RETAINED","DELIVERY_UNKNOWN"])("keeps %s when refresh returns unchanged card",async code=>{
  request.mockResolvedValueOnce(Response.json({code},{status:409})).mockResolvedValueOnce(Response.json(card));
  await expect(client.transfer(card,"retry",signal)).rejects.toThrow(code);
  expect(request).toHaveBeenCalledTimes(2);
});

it("rejects unsafe paths and invalid save names",async()=>{
  for (const id of ["..","%2e%2e","a/b","a\\b","//invalid.test"])
    await expect(client.bytes("m",{...file,id},signal)).rejects.toThrow("NOT_FOUND");
  expect(request).not.toHaveBeenCalled();
  expect(safeFilename("../report\\draft\u202e.txt")).toMatch(/^[^./\\\u202e][^/\\\u202e]*\.txt$/);
  expect(safeFilename("con.txt")).toBe("_con.txt");
  expect(safeFilename("日".repeat(300)+".txt")).toMatch(/\.txt$/);
});

it("never keeps partial, oversized or changed bytes",async()=>{
  for (const response of [new Response("x"),new Response("ok",{status:206}),new Response("ok",{headers:{"Content-Length":"3"}}),new Response("more")]) {
    request.mockResolvedValueOnce(response);
    await expect(client.bytes("m",file,signal)).rejects.toThrow(/INTERRUPTED|TOO_LARGE/);
  }
  request.mockResolvedValueOnce(Response.json({code:"FILE_CHANGED",error:"private diagnostic"},{status:409}));
  await expect(client.bytes("m",file,signal)).rejects.toThrow(/^FILE_CHANGED$/);
});

it("discarding a session cancels the result even after the response starts",async()=>{
  let current=true;
  const scoped = createResourceClient("",()=>current);
  request.mockImplementationOnce(async()=>{current=false;return new Response("ok");});
  await expect(scoped.bytes("m",file,signal)).rejects.toMatchObject({name:"AbortError"});
  await expect(scoped.bytes("m",file,signal)).rejects.toMatchObject({name:"AbortError"});
  await expect(client.bytes("m",file,AbortSignal.abort())).rejects.toMatchObject({name:"AbortError"});
  expect(request).toHaveBeenCalledTimes(1);
});

it("checks a canvas original against its authenticated digest even when the length matches",async()=>{
  const file={version:2,name:"a.html",size_bytes:3,mime_type:"text/html"};
  const resources=createResourceClient("",()=>true,new Map([["m/2","ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"]]));
  request.mockResolvedValueOnce(new Response("abc")).mockResolvedValueOnce(new Response("def"));
  expect(await resources.bytes("m",file,signal)).toEqual(new TextEncoder().encode("abc"));
  await expect(resources.bytes("m",file,signal)).rejects.toThrow("INTERRUPTED");
});
