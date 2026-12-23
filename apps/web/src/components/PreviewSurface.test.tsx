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

it("promotes the same interactive content and restores the inline viewport on cancel",()=>{
  act(()=>root.render(<PreviewSurface title="Comparison" zh={false}><input defaultValue="A"/></PreviewSurface>));
  const dialog=host.querySelector("dialog")!, body=host.querySelector<HTMLElement>(".preview-body")!, field=host.querySelector("input")!;
  field.value="B";
  body.scrollTop=123;
  click("Full screen");
  expect(dialog.open).toBe(true);
  expect(host.querySelector("input")).toBe(field);
  expect(field.value).toBe("B");
  field.value="C";
  body.scrollTop=55;
  act(()=>dialog.dispatchEvent(new Event("cancel",{cancelable:true})));
  expect(dialog.open).toBe(false);
  expect(host.querySelector("input")).toBe(field);
  expect(field.value).toBe("C");
  expect(body.scrollTop).toBe(123);
});

it("retains zoom for one thumbnail across opens and resets it for another image",()=>{
  const render=(src:string,open:boolean)=>act(()=>root.render(
    <ImagePreview key={src} src={src} title="图" zh thumbnailOpen={open} close={()=>render(src,false)}/>
  ));
  render("blob:a",true);
  click("放大");
  click("退出全屏");
  expect(document.querySelector("dialog")).toBeNull();
  render("blob:a",true);
  expect(document.querySelector("img")!.style.width).toBe("200%");
  render("blob:b",true);
  expect(document.querySelector("img")!.style.width).toBe("");
});
