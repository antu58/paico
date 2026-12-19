import { afterEach, expect, it, vi } from "vitest";
import { mcpEndpoint, mcpHeaders, mcpPatch, mcpPath } from "./mcp";
import { previewMcp } from "./previewMcp";

afterEach(()=>vi.unstubAllGlobals());

it("checks raw HTTPS targets without connecting or normalizing unsafe paths",()=>{
  expect(mcpEndpoint(" HTTPS://WEATHER.example.org:443/mcp/ ")).toBe("https://weather.example.org/mcp");
  expect(mcpEndpoint("https://[2606:4700:4700::1111]/api")).toBeTruthy();
  for (const endpoint of ["http://example.org","stdio:cmd",...[
    "@example.org","a:b@example.org","localhost","internal.local","127.1","10.2.3.4","192.168.1.3","169.254.169.254",
    "100.64.1.2","[::1]","[::ffff:127.0.0.1]","[fd00::1]","[2001:db8::1]","example.org:","example.org:8443",
    "example.org?","example.org/#","example.org/..","example.org/x/./y","example.org/%2e","example.org//",
    "example.org/"+"a".repeat(500),
  ].map(value=>"https://"+value)]) expect(mcpEndpoint(endpoint)).toBeUndefined();
});

it("checks case-insensitive reserved names, duplicates, count, printable values and size",()=>{
  const value=crypto.randomUUID();
  for(const key of ["Host","content-Length","MCP-Session-Id","Sec-X","proxy-authorization","X-forwarded-Host",
    "X-HTTP-Method-Override","cookie","1a","a_b","a".repeat(65)])
    expect(!!mcpHeaders([[key,value]])).toBe(false);
  for(const bad of [""," x","x ","x\r\ny","中","x".repeat(4097)])
    expect(!!mcpHeaders([["X",bad]])).toBe(false);
  expect(!!mcpHeaders([["X",value],["x",value]])).toBe(false);
  expect(!!mcpHeaders([])).toBe(false);
  const entries=Array.from({length:9},(_,i):[string,string]=>["Token-"+i,value]);
  expect(!!mcpHeaders(entries)).toBe(false);
  expect(!!mcpHeaders(entries.slice(1))).toBe(true);
});

it("keeps write-only values out of preview and distinguishes omission, replacement and clearing",async()=>{
  const client=previewMcp();
  const input={name:"Demo",url:"https://example.org",enabled:false};
  const value=crypto.randomUUID();
  const row=await client.create({...input,headers:{Authorization:value}});
  expect(row.header_names).toEqual(["Authorization"]);
  expect(JSON.stringify(await client.list()).includes(value)).toBe(false);
  const rename=mcpPatch(row,{...input,name:"Next"});
  expect(rename).toEqual({name:"Next",expected_version:1});
  const next=await client.update(row.id,rename);
  expect(next.header_names).toEqual(["Authorization"]);
  await expect(client.update(row.id,rename)).rejects.toMatchObject({code:"VERSION_CONFLICT"});
  expect(mcpPatch(row,{...input,headers:{}})).toEqual({headers:{},expected_version:1});
});

it("uses protected routes without replay or upstream diagnostics and rejects late responses across accounts",async()=>{
  let loginId="first";
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>key==="skiff.auth.session"
    ? JSON.stringify({loginId,token:"fixture",expiresAt:Date.now()+900000}) : null});
  const {createRemoteApi}=await import("./remote");
  const client=createRemoteApi("").mcp;
  let calls=0;
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    calls++;
    expect(init.cache).toBe("no-store");
    expect(init.redirect).toBe("error");
    expect(init.signal).toBeTruthy();
    expect(init.body).toBeUndefined();
    if(init.method==="GET"){
      expect(path).toBe(mcpPath);
      return {ok:true,status:200,json:async()=>{loginId="second";return [];}};
    }
    if(init.method==="DELETE")return new Response(null,{status:204});
    expect(path).toBe(mcpPath+"/a%20b/refresh");
    return Response.json({code:"MCP_UNSAFE_RESPONSE",message:"upstream-private"},{status:502});
  });
  await expect(client.list()).rejects.toMatchObject({status:401});
  await expect(client.refresh("a b")).rejects.toMatchObject({status:502,code:"MCP_UNSAFE_RESPONSE",
    message:expect.not.stringContaining("upstream-private")});
  await expect(client.remove("a b")).resolves.toBeUndefined();
  expect(calls).toBe(3);
});
