// @vitest-environment jsdom
import {webcrypto} from "node:crypto";
import {afterEach,expect,it,vi} from "vitest";
import {canvasPanel,coreCanvas,validateSurface} from "./canvasSurface";
import {authorizedFetch} from "./auth";
import type {Spec} from "./canvasHost";

vi.mock("./auth",()=>({authorizedFetch:vi.fn(),getAuth:()=>({expiresAt:Date.now()+600000})}));
const spec:Spec={message_id:"m",version:2,mode:"isolated",assets:[],size_bytes:200};
const sample=()=>({...spec,schema:1 as const,owner:"u",session_id:"s",expires_at:new Date(Date.now()+299000).toISOString(),
  assets:[],sha256:"a".repeat(64),state:{},state_rev:0,delivered_rev:0,edit_id:"",saved_at:null,
  surface:[{kind:"range" as const,key:"focus",text:"公开",max:10,min:0,value:0}]});
afterEach(()=>{vi.clearAllMocks();document.body.replaceChildren();});

it("validates scope, grant lifetime, revision watermarks, control literals and static modes",()=>{
  const valid=(patch:object,s=spec)=>validateSurface({...sample(),...patch},s,"u","s","one");
  const start=Date.now()-150;
  const skewed={...sample(),expires_at:new Date(start+300425).toISOString()};
  expect(validateSurface(skewed,spec,"u","s","one",start).expires).toBe(start+300000);
  expect(valid({surface:[{kind:"range",max:10,key:"radius"}]}).saved.state).toBe("{}");
  const snapshot={...spec,mode:"snapshot" as const};
  expect(valid({mode:"snapshot",surface:[{kind:"text",text:"https://example.invalid"}]},snapshot).grant.mode).toBe("snapshot");
  expect(()=>valid({mode:"snapshot"},snapshot)).toThrow();
  for(const patch of [{schema:2},{session_id:"t"},{owner:"other"},{message_id:"x"},{version:1},{size_bytes:100},
    {sha256:"b".repeat(63)},{expires_at:new Date(Date.now()-10).toISOString()},
    {expires_at:new Date(Date.now()+305000).toISOString()},{state_rev:1},{delivered_rev:1},{state:{token:"x"}},
    {surface:[]},...[{kind:"button",text:"send",state:{secret:1}},{kind:"script"},{kind:"text",text:"ok",state:{x:1}},{kind:"image",asset:"x"},
    {kind:"range",key:"password",max:3},{kind:"range",key:"ok",max:3,value:4}].map(b=>({surface:[b]}))])
    expect(()=>valid(patch)).toThrow();
});

it("draws inert text and native controls only, ignoring synthetic actions and passive restoration",()=>{
  const edit=vi.fn(),text='<a href="https://example.invalid">打开</a>';
  const {panel,restore}=canvasPanel([{kind:"text",text},{kind:"button",text:"选择",state:{focus:2}},...sample().surface],new Map(),edit);
  document.body.append(panel);
  restore('{"focus":2}');
  expect(panel.querySelector("input")!.value).toBe("2");
  expect(panel.querySelector("p")!.textContent).toBe(text);
  expect(panel.querySelector("a,script,iframe,img,form,style")).toBeNull();
  panel.querySelector("button")!.click();
  panel.querySelector("input")!.dispatchEvent(new Event("input"));
  expect(edit).not.toHaveBeenCalled();
});

it("rejects duplicate keys, redirects, lost authority and corrupt raster data before display",async()=>{
  const client=coreCanvas("","u","s",()=>true,()=>true);
  const get=(s=spec)=>client.authorize(s,"one",new AbortController().signal,vi.fn());
  const fetch=vi.mocked(authorizedFetch);
  fetch.mockResolvedValueOnce(new Response('{"schema":1,'+JSON.stringify(sample()).slice(1)));
  await expect(get()).rejects.toThrow("INVALID_CANVAS");
  for(const status of [302,403,404,410,409]){
    fetch.mockResolvedValueOnce(new Response(null,{status}));
    await expect(get()).rejects.toThrow(status===409?"CONFLICT":status===302?"OFFLINE":"ACCESS_REVOKED");
  }
  const image={...spec,mode:"images" as const,assets:["id"]};
  fetch.mockResolvedValueOnce(Response.json({...sample(),mode:"images",surface:[{kind:"image",asset:"id"}],
    assets:[{id:"id",mime_type:"image/png",width:1,height:1,sha256:"a".repeat(64),size_bytes:3,data:"AAAA"}]}));
  await expect(get(image)).rejects.toThrow();
  expect(fetch).toHaveBeenCalledWith("/api/v1/message-resources/m/versions/2/canvas",
    expect.objectContaining({redirect:"error",credentials:"omit",cache:"no-store"}),true);
});

it("rejects missing, truncated or substituted standalone HTML and mixed native blocks",async()=>{
  const client=coreCanvas("","u","s",()=>true,()=>true);
  vi.stubGlobal("crypto",webcrypto);
  const page={...spec,mode:"standalone" as const,size_bytes:3};
  const original={...sample(),...page,surface:[],html:"abc",
    sha256:"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"};
  for(const patch of [{html:undefined},{html:"a"},{html:"xyz"},{surface:sample().surface},{mode:"snapshot"}]){
    vi.mocked(authorizedFetch).mockResolvedValueOnce(Response.json({...original,...patch}));
    await expect(client.authorize(page,"one",new AbortController().signal,vi.fn())).rejects.toThrow("INVALID_CANVAS");
  }
  vi.mocked(authorizedFetch).mockResolvedValueOnce(Response.json(original));
  const lease=await client.authorize(page,"two",new AbortController().signal,vi.fn());
  const target=document.createElement("div");
  document.body.append(target);
  const ready=vi.fn();
  const shown=Promise.resolve(lease.present(target,vi.fn())).then(ready);
  await Promise.resolve();
  expect(ready).not.toHaveBeenCalled();
  const frame=target.querySelector("iframe")!;
  frame.contentWindow!.postMessage=(_data:unknown,_origin?:string|WindowPostMessageOptions,ports?:Transferable[])=>{
    (ports![0] as MessagePort).postMessage("ready");
  };
  frame.dispatchEvent(new Event("load"));
  await shown;
  expect(ready).toHaveBeenCalledOnce();
  lease.close();
  client.dispose?.();
  vi.unstubAllGlobals();
});
