// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ToastProvider, useToast } from "./Toast";

function Fixture() {
  const {show} = useToast();
  return <>
    <button onClick={() => show("Saved", {tone:"success"})}>Save</button>
    <button onClick={() => show("Could not save. Try again.", {tone:"error"})}>Fail</button>
    <button onClick={() => show("Working")}>Info</button>
    <button onClick={() => show("Another message")}>More</button>
  </>;
}

let root: Root;
let host: HTMLDivElement;
const toasts = () => [...document.querySelectorAll(".toast")];
const advance = (ms: number) => act(async () => vi.advanceTimersByTimeAsync(ms));
const click = (label: string) => act(() => {
  [...host.querySelectorAll("button")].find(button => button.textContent === label)!.click();
});

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<ToastProvider lang="en"><Fixture/></ToastProvider>));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("announces success and failure with separate urgency and lifetimes", async () => {
  click("Save");
  click("Fail");
  expect(document.querySelector(".toast [role=status]")?.getAttribute("aria-live")).toBe("polite");
  expect(document.querySelector(".toast [role=alert]")?.getAttribute("aria-live")).toBe("assertive");
  await advance(3300);
  expect(toasts()).toHaveLength(1);
  expect(toasts()[0].getAttribute("data-tone")).toBe("error");
  await advance(1500);
  expect(toasts()).toHaveLength(0);
});

it("deduplicates messages, bounds the stack and closes a toast immediately", () => {
  click("Save");
  click("Save");
  expect(toasts()).toHaveLength(1);
  click("Info");
  click("Fail");
  click("More");
  expect(toasts().map(card => card.textContent)).toEqual(["Another message", "Could not save. Try again.", "Working"]);
  act(() => toasts()[0].querySelector<HTMLButtonElement>('[aria-label="Dismiss toast"]')!.click());
  expect(toasts()).toHaveLength(2);
});

it("pauses when focused or hovered and resumes the remaining time", async () => {
  const pointer = (type: string) => Object.assign(new MouseEvent(type, {bubbles:true}), {pointerType:"mouse"});
  click("Save");
  await advance(1000);
  const card = toasts()[0];
  const close = card.querySelector("button")!;
  act(() => close.focus());
  act(() => card.dispatchEvent(pointer("pointerover")));
  await advance(5000);
  act(() => close.blur());
  await advance(5000);
  expect(toasts()).toHaveLength(1);
  act(() => card.dispatchEvent(pointer("pointerout")));
  await advance(2299);
  expect(toasts()).toHaveLength(1);
  await advance(1);
  expect(toasts()).toHaveLength(0);
});

it("refreshes a repeated toast during entry and fade, even after manual dismissal", async () => {
  click("Save");
  await advance(500);
  click("Save");
  await advance(3200);
  expect(toasts()).toHaveLength(1);
  expect(toasts()[0].hasAttribute("data-leaving")).toBe(true);
  click("Save");
  expect(toasts()[0].hasAttribute("data-leaving")).toBe(false);
  act(() => toasts()[0].querySelector("button")!.click());
  click("Save");
  await advance(3299);
  expect(toasts()).toHaveLength(1);
  await advance(1);
  expect(toasts()).toHaveLength(0);
});
