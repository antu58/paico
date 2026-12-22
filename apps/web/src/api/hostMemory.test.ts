import {afterEach, expect, it, vi} from "vitest";
import {readHostMemory} from "./hostMemory";
import type {MemoryLease} from "./hostSync";

const auth = vi.hoisted(() => ({authorizedFetch:vi.fn(),authGeneration:vi.fn(()=>1)}));
vi.mock("./auth", () => auth);
const entry = "e".repeat(32);
const current = {host_node_id:"desk",host_epoch:2,host_revision:"r1"};
const signal = () => new AbortController().signal;
const lease:MemoryLease = {bot:"b".repeat(32),node:"desk",epoch:2,revision:"r1",generation:1,signal:signal()};
afterEach(()=>vi.clearAllMocks());

it("requests the hot page or one exact entry only, without HTTP cache, redirect or raw diagnostics",async()=>{
  auth.authorizedFetch.mockResolvedValueOnce(Response.json({...current,content:""}));
  expect(await readHostMemory("",lease,signal())).toBe("");
  const path="/api/v1/bots/"+lease.bot+"/memory";
  expect(auth.authorizedFetch).toHaveBeenCalledWith(path,expect.objectContaining({cache:"no-store",redirect:"error"}));
  auth.authorizedFetch.mockResolvedValueOnce(Response.json({...current,entries:[{entry_id:entry,body:"sample"}]}));
  expect(await readHostMemory("",lease,signal(),entry)).toBe("sample");
  expect(auth.authorizedFetch).toHaveBeenLastCalledWith(path+"?entry_id="+entry,expect.anything());
  for(const invalid of ["","../file","?entry_id="+entry,entry+"&v=1"])
    await expect(readHostMemory("",lease,signal(),invalid)).rejects.toThrow();
  expect(auth.authorizedFetch).toHaveBeenCalledTimes(2);
});

it("rejects wrong owner, revision, missing content, wrong entry, non-200 and late cancellations",async()=>{
  for(const extra of [{host_node_id:"other"},{host_epoch:1},{host_revision:"old"},{content:null}]){
    auth.authorizedFetch.mockResolvedValueOnce(Response.json({...current,content:"private",...extra}));
    await expect(readHostMemory("",lease,signal())).rejects.toThrow();
  }
  auth.authorizedFetch.mockResolvedValueOnce(Response.json({...current,content:"private",entries:[{entry_id:"x",body:"private"}]}));
  await expect(readHostMemory("",lease,signal(),entry)).rejects.toThrow();
  for (const status of [206,403,404,409,504]) {
    auth.authorizedFetch.mockResolvedValueOnce(Response.json({content:"private"},{status}));
    await expect(readHostMemory("",lease,signal())).rejects.toThrow("Memory unavailable");
  }
  for (const which of ["lease","close","account"]) {
    const controller = new AbortController();
    auth.authorizedFetch.mockResolvedValueOnce({status:200,json:async()=>{
      if(which==="account") auth.authGeneration.mockReturnValueOnce(2);
      else controller.abort();
      return {...current,content:"late"};
    }});
    await expect(readHostMemory("",which==="lease"?{...lease,signal:controller.signal}:lease,
      which==="close"?controller.signal:signal())).rejects.toThrow();
  }
});
