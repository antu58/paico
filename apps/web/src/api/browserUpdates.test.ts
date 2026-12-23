import { afterEach, expect, it, vi } from "vitest";
import { checkPackages, downloadPackage, installers } from "./browserUpdates";

const origin = "https://updates.invalid";
const id = "a".repeat(32);
const file = {id, kind:"zip", filename:"PaiCo.zip", arch:"x64", size_bytes:3,
  sha256:"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
  download_url:"/release/v1/public/apps/paico/artifacts/"+id+"/download"};
const stable = {channel:"stable", release_id:"stable", platform:"windows", arch:"x64", version:"1.0.9", build_number:4, artifacts:[file]};
const beta = {...stable,channel:"beta",release_id:"beta"};
afterEach(()=>vi.unstubAllGlobals());

it("prefers stable on ties, compares version before build, and accepts portable Windows ZIP",()=>{
  expect(installers([beta,stable],origin)[0].release).toBe(stable);
  expect(installers([stable,{...beta,build_number:5}],origin)[0].release.channel).toBe("beta");
  expect(installers([beta,{...stable,version:"1.0.10",build_number:1}],origin)[0].release.channel).toBe("stable");
  const exe = {...file,kind:"exe",filename:"PaiCo.exe"};
  expect(installers([{...stable,artifacts:[file,exe]}],origin)[0].file).toBe(exe);
});

it("keeps Apple silicon, Intel and universal packages distinct, supports APK and rejects unsafe packages",()=>{
  const mac = {...stable,platform:"macos"};
  const arm = {...mac,arch:"arm64",artifacts:[{...file,kind:"dmg",arch:"arm64",filename:"PaiCo.dmg"}]};
  const universal = {...mac,arch:"universal",artifacts:[{...file,arch:"universal"}]};
  const android = {...stable,platform:"android",arch:"universal",artifacts:[{...file,arch:"any",kind:"apk",filename:"PaiCo.apk"}]};
  expect(installers([mac,arm,universal,android],origin).map(p=>p.target))
    .toEqual(["macOS · x64","macOS · arm64","macOS · universal","Android · universal"]);
  expect(installers([arm,mac,{...universal,channel:"beta",build_number:5}],origin).map(p=>p.target))
    .toEqual(["macOS · universal"]);
  for (const invalid of [{arch:"arm64"},{kind:"exe"},{sha256:""},{size_bytes:0},{filename:"../PaiCo.zip"},
    {download_url:"https://other.invalid"+file.download_url},{download_url:"/download"},{download_url:file.download_url+"?next=x"}]) {
    expect(installers([{...stable,artifacts:[{...file,...invalid}]}],origin)).toEqual([]);
  }
});

it("queries only enabled channels without credentials and never treats partial failure as current",async()=>{
  vi.stubGlobal("location",new URL(origin));
  const signal = new AbortController().signal;
  const request = vi.fn(async (url:string, options:RequestInit)=>{
    expect(options).toMatchObject({credentials:"omit",redirect:"error",cache:"no-store"});
    expect(url).not.toContain("current_version");
    if (url.includes("beta")) throw Error();
    return Response.json({releases:[stable]});
  });
  vi.stubGlobal("fetch",request);
  expect((await checkPackages(false,signal)).partial).toBe(false);
  expect(request).toHaveBeenCalledTimes(1);
  expect((await checkPackages(true,signal)).partial).toBe(true);
  expect(request).toHaveBeenCalledTimes(3);
  request.mockResolvedValueOnce(Response.json({releases:[]}));
  await expect(checkPackages(true,signal)).rejects.toThrow();
  request.mockResolvedValueOnce(Response.json({releases:[beta]}));
  await expect(checkPackages(false,signal)).rejects.toThrow();
});

it("hands only matching bytes to the browser and cancels stale saves",async()=>{
  vi.stubGlobal("location",new URL(origin));
  const link = {click:vi.fn(),download:"",href:""};
  vi.stubGlobal("document",{createElement:()=>link});
  const controller = new AbortController();
  const progress = vi.fn();
  const request = vi.fn(async()=>new Response("abc"));
  vi.stubGlobal("fetch",request);
  const download = ()=>downloadPackage(file,controller.signal,progress);
  for (const reply of [new Response("abd"),new Response("ab"),new Response("abcd"),Response.redirect(origin)]) {
    request.mockResolvedValueOnce(reply);
    await expect(download()).rejects.toThrow();
  }
  expect(link.click).not.toHaveBeenCalled();
  await download();
  expect(progress).toHaveBeenLastCalledWith(100);
  expect(link.download).toBe("PaiCo.zip");
  URL.revokeObjectURL(link.href);
  controller.abort();
  await expect(download()).rejects.toThrow();
  expect(link.click).toHaveBeenCalledOnce();
});
