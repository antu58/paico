import {beforeEach, expect, it, vi} from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import {decodeHosts, type HostSnapshot} from "./hostSnapshot";
import {nodeSecrets} from "./nodeSecrets";

// Inspect in place. Never retain request arguments in a spy or assertion report.
let creating = false;
let generation = 0, count = 0;
let reply: () => Response;
let snapshot: HostSnapshot | undefined;
const id = http.complete.body.nodes[0].node_id;
const row = {name:"_KEY_1",description:"note",updated_at:"2026-01-01T12:30:00Z"};
const sample = () => " invalid-"+generation+" ";
vi.mock("./auth",()=>({
  authGeneration:()=>generation,
  authorizedFetch:async (url:string, init:RequestInit, retry:boolean)=>{
    count++;
    const base = "/api/v1/nodes/"+id+"/secrets";
    expect(url===base+(init.method==="GET"?"":"/"+row.name)).toBe(true);
    expect(!retry && init.cache==="no-store" && init.redirect==="error").toBe(true);
    if(init.method==="PUT"){
      const body=JSON.parse(String(init.body));
      expect(Object.keys(body).sort().join()===(creating?"create_only,description,value":"description,value") &&
        body.create_only===(creating || undefined) &&
        body.value===sample() && body.description===row.description).toBe(true);
    } else expect(init.body===undefined).toBe(true);
    return reply();
  }
}));
const client = nodeSecrets("",()=>snapshot);
const signal = new AbortController().signal;
const save = () => client.put(id,row.name,sample(),row.description,signal);
const page = {node_id:id,online:true,secrets:[row]};
beforeEach(()=>{
  count=0;
  creating=false;
  snapshot=decodeHosts(http.complete.body);
  reply=()=>Response.json(page);
});

it("keeps values write-only, preserves whitespace and accepts both delete receipts",async()=>{
  expect(await client.list(id,signal)).toEqual([row]);
  reply=()=>Response.json(row);
  expect(await save()).toEqual(row);
  for(const status of [204,200]){
    reply=()=>new Response(null,{status});
    await client.remove(id,row.name,signal);
  }
  expect(count).toBe(4);
});

it("creates conditionally and distinguishes conflicts from offline",async()=>{
  creating=true;
  reply=()=>Response.json({code:"secret_exists"},{status:409});
  await expect(client.put(id,row.name,sample(),row.description,signal,true)).rejects.toThrow("duplicate");
  expect(count).toBe(1);
});

it("refuses unconfirmed hosts, unsafe names and blank values before transport",async()=>{
  for(const name of ["","1ABC","A/D","a","A B","A\n",".."])
    await expect(client.remove(id,name,signal)).rejects.toThrow();
  await expect(client.put(id,row.name,"   ","",signal)).rejects.toThrow();
  await expect(client.list("../"+id,signal)).rejects.toThrow();
  snapshot!.nodes[0].owned=false;
  await expect(save()).rejects.toThrow("denied");
  snapshot=undefined;
  await expect(client.list(id,signal)).rejects.toThrow("denied");
  expect(count).toBe(0);
});

it("rejects malformed, cross-device, late and wrong-name results",async()=>{
  for(const patch of [{node_id:"other"},{online:false},{secrets:[row,row]},
      {secrets:[{...row,value:null}]},{secrets:[{...row,name:"bad"}]}]){
    reply=()=>Response.json({...page,...patch});
    await expect(client.list(id,signal)).rejects.toThrow("failed");
  }
  reply=()=>Response.json({...row,name:"OTHER"});
  await expect(save()).rejects.toThrow("failed");
  reply=()=>{generation++;return Response.json(row);};
  await expect(save()).rejects.toThrow("denied");
  const controller=new AbortController();
  reply=()=>{controller.abort();return Response.json(page);};
  await expect(client.list(id,controller.signal)).rejects.toThrow();
});

it("recognizes only explicit offline responses, drops diagnostics and never replays a write",async()=>{
  for(const [status,code,reason] of [[409,"node_offline","offline"],[503,"node_offline","offline"],
      [503,"other","failed"],[500,"node_offline","failed"],[401,"","denied"],[403,"","denied"]] as const){
    reply=()=>Response.json({code,message:"private"},{status});
    await expect(save()).rejects.toThrow(new RegExp("^"+reason+"$"));
  }
  expect(count).toBe(6);
});
