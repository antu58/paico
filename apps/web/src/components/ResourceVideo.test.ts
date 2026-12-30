import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import {expect, it, vi} from "vitest";
import {serveVideo} from "./ResourceVideo";

// Exercise the real service worker and the transferable stream together.
function preview(size = 10) {
  const lifetime = new AbortController();
  const read = vi.fn(async (start: number, end: number, _signal: AbortSignal) => ({
    type: "video/mp4", bytes: new Uint8Array(end - start + 1).fill(start),
  }));
  const fail = vi.fn();
  const origin = "https://example.test", scope = origin + "/skiff/";
  const url = scope + "__file_video__/" + crypto.randomUUID();
  const client = {postMessage: vi.fn((data, [port]) => {
    expect(data.video).toBe(url);
    serveVideo(port, data.range, size, read, fail, lifetime.signal);
  })};
  const get = vi.fn(async () => client), claim=vi.fn(async()=>{});
  const handlers: Record<string, (event: unknown) => void> = {};
  runInNewContext(readFileSync(new URL("../../public/sw.js",import.meta.url),"utf8"), {
    URL, Response, MessageChannel, setTimeout, clearTimeout,
    self:{location:{origin}, registration:{scope}, clients:{get,claim},
      addEventListener:(name:string, handler:(event:unknown)=>void)=>{handlers[name]=handler;}},
  });
  function request(range: string, path = url, destination = "video", signal = new AbortController().signal) {
    const respondWith = vi.fn();
    handlers.fetch({clientId:"only-me", respondWith,
      request:{url:path, method:"GET", destination, headers:new Headers({range}), signal}});
    return respondWith.mock.calls[0]?.[0] as Promise<Response>;
  }
  return {request, get, read, fail, lifetime, url, claim, message:handlers.message};
}

it("only handles same-origin video from the initiating client and never caches it", async () => {
  const {request, get, url} = preview();
  expect(request("bytes=0-",url,"document")).toBeUndefined();
  expect(request("bytes=0-",url.replace("example.test","other.test"))).toBeUndefined();
  expect(request("bytes=0-",url.replace("skiff/",""))).toBeUndefined();
  expect(get).not.toHaveBeenCalled();
  const result = await request("bytes=2-4");
  expect(get).toHaveBeenCalledWith("only-me");
  expect(result.status).toBe(206);
  expect(result.headers.get("content-type")).toBe("video/mp4");
  expect(result.headers.get("cache-control")).toBe("private, no-store");
  expect(result.headers.get("x-content-type-options")).toBe("nosniff");
  expect(result.headers.get("content-security-policy")).toBe("sandbox");
  expect(result.headers.get("content-range")).toBe("bytes 2-4/10");
  expect([...await result.bytes()]).toEqual([2,2,2]);
});

it.each(["bytes=-3","bytes=7-","bytes=7-50"])("seeks directly to the requested tail %s", async range => {
  const {request,read} = preview();
  const result = await request(range);
  expect(result.headers.get("content-range")).toBe("bytes 7-9/10");
  expect((await result.arrayBuffer()).byteLength).toBe(3);
  expect(read).toHaveBeenCalledWith(7,9,expect.any(AbortSignal));
});

it.each(["bytes=-","bytes=-0","bytes=10-","bytes=3-2","bytes=1-2,4-6"])("rejects %s without a read", async range => {
  const {request,read} = preview();
  const result = await request(range);
  expect(result.status).toBe(416);
  expect(result.headers.get("content-range")).toBe("bytes */10");
  expect(read).not.toHaveBeenCalled();
});

it("reads bounded chunks on demand and cancels an in-flight read on seek", async () => {
  const {request,read,fail} = preview(512 * 1024 ** 2);
  read.mockImplementationOnce(async () => ({type:"video/mp4", bytes:new Uint8Array(512 * 1024)}));
  read.mockImplementation(() => new Promise(()=>{}));
  const reader = (await request("bytes=0-")).body!.getReader();
  expect((await reader.read()).value?.length).toBe(512 * 1024);
  await vi.waitFor(()=>expect(read).toHaveBeenCalledTimes(2));
  const [start,end,signal] = read.mock.calls[1];
  expect([start,end]).toEqual([512 * 1024, 1024 ** 2 - 1]);
  await reader.cancel();
  await vi.waitFor(()=>expect(signal.aborted).toBe(true));
  expect(fail).not.toHaveBeenCalled();
});

it("aborts a seek before its first byte without affecting another range", async () => {
  const {request,read,fail,url} = preview();
  const seek = new AbortController();
  read.mockImplementationOnce((_start,_end,signal)=>new Promise((_,reject)=>{
    signal.addEventListener("abort",()=>reject(signal.reason));
  }));
  const pending = request("bytes=0-",url,"video",seek.signal);
  await vi.waitFor(()=>expect(read).toHaveBeenCalledOnce());
  seek.abort();
  expect((await pending).ok).toBe(false);
  await vi.waitFor(()=>expect(read.mock.calls[0][2].aborted).toBe(true));
  const tail = await request("bytes=9-");
  expect([...await tail.bytes()]).toEqual([9]);
  expect(fail).not.toHaveBeenCalled();
});

it("drops late bytes on close and reports revocation without passing private errors to the worker", async () => {
  const {request,read,lifetime,fail} = preview();
  read.mockRejectedValueOnce(Error("ACCESS_REVOKED"));
  const denied = await request("bytes=0-");
  expect(denied.ok).toBe(false);
  expect(await denied.text()).toBe("");
  expect(fail).toHaveBeenCalledWith("ACCESS_REVOKED");
  read.mockImplementationOnce(async () => {
    lifetime.abort();
    return {type:"video/mp4",bytes:new Uint8Array(10)};
  });
  const closed = await request("bytes=0-");
  expect(closed.ok).toBe(false);
  expect(await closed.text()).toBe("");
  expect(fail).toHaveBeenCalledTimes(1);
});

it("claims a newly reloaded page only for its video handoff",()=>{
  const {message,claim}=preview();
  const waitUntil=vi.fn();
  message({data:"unrelated",waitUntil});
  expect(claim).not.toHaveBeenCalled();
  message({data:"claim-video",waitUntil});
  expect(claim).toHaveBeenCalledOnce();
  expect(waitUntil).toHaveBeenCalledWith(claim.mock.results[0].value);
});
