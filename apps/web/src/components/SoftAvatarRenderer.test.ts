// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SoftAvatarRenderer, avatarRenderSize } from "./SoftAvatarRenderer";
import { softAvatar } from "../api/avatars";

const opts = {avatar: softAvatar("mascot:cloudlet"), state: 0 as const};
let intersection: IntersectionObserverCallback;
let resize: ResizeObserverCallback;
let frame: FrameRequestCallback | undefined;
let motion: boolean;
let hidden: boolean;
let surface: HTMLCanvasElement | undefined;
let gl: Record<string, unknown>;
let ctx: {drawImage:ReturnType<typeof vi.fn>;clearRect:ReturnType<typeof vi.fn>};
let getContext: ReturnType<typeof vi.fn>;
let cancel: ReturnType<typeof vi.fn>;
const tick = (timestamp = 100) => { const cb=frame; frame=undefined; cb?.(timestamp); };
const notifyVisibility = (element:HTMLElement,isIntersecting:boolean) =>
  intersection([{target:element,isIntersecting} as unknown as IntersectionObserverEntry],{} as IntersectionObserver);
function target() {
  const elm=document.createElement("span"), canvas=document.createElement("canvas");
  elm.append(canvas);
  vi.spyOn(elm,"getBoundingClientRect").mockReturnValue({width:60,height:60} as DOMRect);
  return {elm, canvas, notify:vi.fn()};
}
beforeEach(() => {
  frame=undefined; motion=false; hidden=false; surface=undefined;
  vi.spyOn(document,"hidden","get").mockImplementation(()=>hidden);
  vi.stubGlobal("IntersectionObserver",class {
    constructor(cb:IntersectionObserverCallback){intersection=cb;}
    observe(){} unobserve(){} disconnect(){}
  });
  vi.stubGlobal("ResizeObserver",class {
    constructor(cb:ResizeObserverCallback){resize=cb;}
    observe(){} unobserve(){} disconnect(){}
  });
  vi.stubGlobal("matchMedia",()=>({get matches(){return motion;},addEventListener:vi.fn(),removeEventListener:vi.fn()}));
  vi.stubGlobal("requestAnimationFrame",vi.fn((cb:FrameRequestCallback)=>{frame=cb;return 1;}));
  cancel=vi.fn(()=>{frame=undefined;}); vi.stubGlobal("cancelAnimationFrame",cancel);
  const noop=()=>vi.fn();
  gl={
    createShader:vi.fn(()=>({})), shaderSource:noop(), compileShader:noop(), getShaderParameter:vi.fn(()=>true), deleteShader:noop(),
    createProgram:vi.fn(()=>({})), attachShader:noop(), linkProgram:noop(), getProgramParameter:vi.fn(()=>true), deleteProgram:noop(),
    createBuffer:vi.fn(()=>({})), bindBuffer:noop(), bufferData:noop(), useProgram:noop(), getAttribLocation:vi.fn(()=>0),
    enableVertexAttribArray:noop(), vertexAttribPointer:noop(), getUniformLocation:vi.fn(()=>null),
    viewport:noop(), clearColor:noop(), clear:noop(), uniform2f:noop(), uniform1f:noop(), uniform3fv:noop(), drawArrays:noop(), isContextLost:vi.fn(()=>false),
  };
  ctx={drawImage:vi.fn(),clearRect:vi.fn()};
  getContext=vi.fn(function(this:HTMLCanvasElement,type:string){if(type==="webgl"){surface=this;return gl;}return type==="2d"?ctx:null;});
  vi.spyOn(HTMLCanvasElement.prototype,"getContext").mockImplementation(getContext);
});
afterEach(()=>{vi.restoreAllMocks();vi.unstubAllGlobals();});

describe("shared avatar renderer",()=>{
  it("caps DPR and buckets sizes",()=>{
    expect([avatarRenderSize(40,3),avatarRenderSize(100,3),avatarRenderSize(170,2),avatarRenderSize(600,2),avatarRenderSize(90,2,true)]).toEqual([128,256,384,512,128]);
  });
  it("lazily creates one context, clears each draw, stops when invisible, resumes after resize and visibility",()=>{
    const r=new SoftAvatarRenderer(), a=target(), b=target();
    const ah=r.register(a.canvas,a.elm,opts,a.notify), bh=r.register(b.canvas,b.elm,opts,b.notify);
    expect(getContext).not.toHaveBeenCalled();expect(frame).toBeUndefined();
    notifyVisibility(a.elm,true);notifyVisibility(b.elm,true);tick();
    expect(getContext.mock.calls.filter(c=>c[0]==="webgl")).toHaveLength(1);
    expect(gl.createProgram).toHaveBeenCalledTimes(1);
    expect(gl.clear).toHaveBeenCalledTimes(2);expect(ctx.clearRect).toHaveBeenCalledTimes(2);expect(ctx.drawImage).toHaveBeenCalledTimes(2);
    for(let i=0;i<2;i++)expect(ctx.clearRect.mock.invocationCallOrder[i]).toBeLessThan(ctx.drawImage.mock.invocationCallOrder[i]);
    expect(a.notify).toHaveBeenLastCalledWith(true);
    notifyVisibility(a.elm,false);notifyVisibility(b.elm,false);expect(frame).toBeUndefined();
    notifyVisibility(a.elm,true);expect(frame).toBeDefined();
    hidden=true;document.dispatchEvent(new Event("visibilitychange"));expect(frame).toBeUndefined();expect(cancel).toHaveBeenCalled();
    hidden=false;document.dispatchEvent(new Event("visibilitychange"));expect(frame).toBeDefined();
    vi.mocked(a.elm.getBoundingClientRect).mockReturnValue({width:300,height:300} as DOMRect);
    resize([{target:a.elm} as unknown as ResizeObserverEntry],{} as ResizeObserver);tick(200);
    expect(a.canvas.width).toBe(384);ah.dispose();bh.dispose();expect(frame).toBeUndefined();
  });
  it("falls back on context loss immediately and rebuilds once on restoration",()=>{
    const r=new SoftAvatarRenderer(), a=target();const handle=r.register(a.canvas,a.elm,opts,a.notify);
    notifyVisibility(a.elm,true);tick();
    const lost=new Event("webglcontextlost",{cancelable:true});surface!.dispatchEvent(lost);
    expect(lost.defaultPrevented).toBe(true);expect(a.notify).toHaveBeenLastCalledWith(false);expect(frame).toBeUndefined();
    surface!.dispatchEvent(new Event("webglcontextrestored"));tick(200);
    expect(a.notify).toHaveBeenLastCalledWith(true);expect(gl.createProgram).toHaveBeenCalledTimes(2);
    expect(getContext.mock.calls.filter(c=>c[0]==="webgl")).toHaveLength(1);handle.dispose();
  });
  it("keeps the static fallback when shader compilation fails",()=>{
    (gl.getShaderParameter as ReturnType<typeof vi.fn>).mockReturnValue(false);
    const r=new SoftAvatarRenderer(), a=target(), handle=r.register(a.canvas,a.elm,opts,a.notify);
    notifyVisibility(a.elm,true);tick();
    expect(gl.createProgram).not.toHaveBeenCalled();
    expect(a.notify).not.toHaveBeenCalled();
    expect(frame).toBeUndefined();
    handle.dispose();
  });
  it("does not create WebGL for reduced motion, and attempts unavailable WebGL only once",()=>{
    motion=true;const r=new SoftAvatarRenderer(), a=target();const handle=r.register(a.canvas,a.elm,opts,a.notify);
    notifyVisibility(a.elm,true);expect(frame).toBeUndefined();expect(getContext).not.toHaveBeenCalled();handle.dispose();
    motion=false;getContext.mockReturnValue(null);
    const b=target(), h=r.register(b.canvas,b.elm,opts,b.notify);
    notifyVisibility(b.elm,true);tick();
    expect(getContext.mock.calls.filter(c=>c[0]==="webgl")).toHaveLength(1);
    expect(b.notify).not.toHaveBeenCalled();expect(frame).toBeUndefined();h.dispose();
  });
});
