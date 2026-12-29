// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ImagePreview, PreviewSurface } from "./PreviewSurface";

let root: Root, host: HTMLElement;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  host=document.body.appendChild(document.createElement("section"));
  root=createRoot(host);
});
afterEach(()=>{
  act(()=>root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});
const click=(label:string)=>act(()=>document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!.click());

it("opens directly and closes only on explicit dismissal",()=>{
  const close=vi.fn();
  act(()=>root.render(<PreviewSurface title="Comparison" zh={false} close={close}><input defaultValue="A"/></PreviewSurface>));
  const dialog=host.querySelector("dialog")!;
  expect(dialog.open).toBe(true);
  expect(close).not.toHaveBeenCalled();
  act(()=>dialog.dispatchEvent(new Event("cancel",{cancelable:true})));
  expect(close).toHaveBeenCalledOnce();
});

it("retains zoom for one thumbnail across opens and resets it for another image",()=>{
  const render=(src:string,open:boolean)=>act(()=>root.render(
    <ImagePreview key={src} src={src} title="图" zh thumbnailOpen={open} close={()=>render(src,false)}/>
  ));
  render("blob:a",true);
  click("放大");
  click("关闭预览");
  expect(document.querySelector("dialog")).toBeNull();
  render("blob:a",true);
  expect(document.querySelector("img")!.style.width).toBe("200%");
  render("blob:b",true);
  expect(document.querySelector("img")!.style.width).toBe("");
});
