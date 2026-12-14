// @vitest-environment jsdom
import { act, useState } from "react";
import { ToastProvider, useToast } from "./Toast";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  DialogActions,
  Drawer,
  Modal,
  placePopover,
  topDialog,
} from "./overlays";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (
    globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
  ).IS_REACT_ACT_ENVIRONMENT = true;
  // jsdom does not implement native dialog top-layer behavior. Model its DOM
  // open/close events here; the Chrome matrix exercises actual Escape/inertness.
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  expect(topDialog()).toBeUndefined();
  expect(document.documentElement.dataset.modalOpen).toBeUndefined();
});
const click = (node: Element) => act(() => (node as HTMLElement).click());
function cancel(dialog: HTMLDialogElement) {
  act(() => dialog.dispatchEvent(new Event("cancel", { cancelable: true })));
}
function pointer(node: Element, type: string, x: number, y: number) {
  const event = new MouseEvent(type, {
    bubbles: true,
    clientX: x,
    clientY: y,
    button: 0,
  });
  Object.defineProperty(event, "pointerId", { value: 1 });
  act(() => node.dispatchEvent(event));
}
describe("portal dialog stack", () => {
  it("keeps a live toast portal while closing and replacing nested dialogs", () => {
    const calls: boolean[] = [];
    const previous = HTMLElement.prototype.showPopover;
    HTMLElement.prototype.showPopover = function () { calls.push(this.isConnected); };
    function Example() {
      const { show } = useToast();
      const [step, setStep] = useState(0);
      return <Modal title="Details" close={() => {}}>
        {step === 0 && <Modal title="Rename" close={() => {}}>
          <button className="save" onClick={() => { setStep(1); show("Saved"); }}>Save</button>
        </Modal>}
        {step === 1 && <button className="rotate" onClick={() => { setStep(2); show("Rotated"); }}>Rotate</button>}
        {step === 2 && <Modal title="One-time secret" close={() => setStep(3)}>Copy</Modal>}
      </Modal>;
    }
    try {
      act(() => root.render(<ToastProvider lang="en"><Example/></ToastProvider>));
      click(document.querySelector(".save")!);
      const stack = document.querySelector(".toast-stack")!;
      expect(stack.isConnected).toBe(true);
      expect(stack.textContent).toContain("Saved");
      click(document.querySelector(".rotate")!);
      expect(topDialog()?.textContent).toContain("One-time secret");
      expect(stack.textContent).toContain("Rotated");
      cancel(topDialog()!);
      expect(stack.isConnected).toBe(true);
      expect(calls).toEqual([true, true, true]);
    } finally {
      HTMLElement.prototype.showPopover = previous;
    }
  });

  it("keeps the page and dismissible feedback if top-layer entry fails", () => {
    const previous = HTMLElement.prototype.showPopover;
    HTMLElement.prototype.showPopover = () => { throw new DOMException("Unavailable", "InvalidStateError"); };
    function Example() {
      const { show } = useToast();
      return <button onClick={() => show("Saved")}>Save</button>;
    }
    try {
      act(() => root.render(<ToastProvider lang="en"><Example/></ToastProvider>));
      click(host.querySelector("button")!);
      expect(document.querySelector(".toast-stack:not([popover])")?.textContent).toContain("Saved");
      click(document.querySelector(".toast-close")!);
      expect(document.querySelector(".toast-stack")).toBeNull();
      expect(host.textContent).toBe("Save");
    } finally {
      HTMLElement.prototype.showPopover = previous;
    }
  });

  it("opens on body, locks scroll, restores focus and removes the overlay", () => {
    function Example() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>open</button>
          {open && (
            <Modal title="test" close={() => setOpen(false)}>
              body
            </Modal>
          )}
        </>
      );
    }
    act(() => root.render(<Example />));
    const opener = host.querySelector("button")!;
    opener.focus();
    click(opener);
    const dialog = document.querySelector("dialog")!;
    expect(dialog.parentElement).toBe(document.body);
    expect(dialog.open).toBe(true);
    expect(document.documentElement.dataset.modalOpen).toBe("true");
    click(dialog.querySelector("button")!);
    expect(document.querySelector("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
    expect(document.documentElement.dataset.modalOpen).toBeUndefined();
  });
  it("handles native Escape cancellation only in the topmost dialog", () => {
    function Example() {
      const [outer, setOuter] = useState(true);
      const [inner, setInner] = useState(false);
      return (
        outer && (
          <Drawer label="drawer" side="left" close={() => setOuter(false)}>
            <button onClick={() => setInner(true)}>nested</button>
            {inner && (
              <Modal title="secondary" close={() => setInner(false)}>
                body
              </Modal>
            )}
          </Drawer>
        )
      );
    }
    act(() => root.render(<Example />));
    const drawer = topDialog()!;
    click(drawer.querySelector("button")!);
    const modal = topDialog()!;
    expect(modal).not.toBe(drawer);
    cancel(drawer);
    expect(topDialog()).toBe(modal);
    cancel(modal);
    expect(topDialog()).toBe(drawer);
    expect(document.documentElement.dataset.modalOpen).toBe("true");
    cancel(drawer);
    expect(document.querySelectorAll("dialog")).toHaveLength(0);
  });
  it("requires both pointer ends on the backdrop and does not close a text drag", () => {
    const close = vi.fn();
    act(() =>
      root.render(
        <Modal title="test" close={close}>
          body
        </Modal>,
      ),
    );
    const dialog = topDialog()!;
    vi.spyOn(dialog, "getBoundingClientRect").mockReturnValue({
      left: 50,
      right: 150,
      top: 50,
      bottom: 150,
      width: 100,
      height: 100,
      x: 50,
      y: 50,
      toJSON() {},
    });
    const body = dialog.querySelector(".modal-body")!;
    pointer(body, "pointerdown", 80, 80);
    pointer(dialog, "pointerup", 5, 5);
    expect(close).not.toHaveBeenCalled();
    pointer(dialog, "pointerdown", 5, 5);
    pointer(body, "pointerup", 80, 80);
    expect(close).not.toHaveBeenCalled();
    pointer(dialog, "pointerdown", 5, 5);
    pointer(dialog, "pointerup", 5, 5);
    expect(close).toHaveBeenCalledTimes(1);
  });
  it("keeps a controlled dialog open while an operation is busy", () => {
    const close = vi.fn();
    act(() =>
      root.render(
        <Modal title="busy" close={close} dismissible={false}>
          body
        </Modal>,
      ),
    );
    cancel(topDialog()!);
    click(topDialog()!.querySelector("button")!);
    expect(close).not.toHaveBeenCalled();
  });
  it("pins form actions outside the scrolling body without breaking form submission", () => {
    const submit = vi.fn((event: React.FormEvent<HTMLFormElement>) =>
      event.preventDefault(),
    );
    act(() =>
      root.render(
        <Modal title="form" close={() => {}} onSubmit={submit}>
          <input required defaultValue="value" />
          <DialogActions>
            <button type="submit">save</button>
          </DialogActions>
        </Modal>,
      ),
    );
    const dialog = topDialog()!;
    const button = dialog.querySelector(".modal-footer button")!;
    expect(button).not.toBeNull();
    expect(dialog.querySelector(".modal-body button")).toBeNull();
    click(button);
    expect(submit).toHaveBeenCalledTimes(1);
  });
});
describe("viewport placement", () => {
  it("opens right and aligns bottom when space permits", () => {
    expect(
      placePopover(
        { left: 10, right: 50, top: 250, bottom: 280 },
        { width: 200, height: 200 },
        { width: 500, height: 300 },
      ),
    ).toEqual({ left: 54, top: 80 });
  });
  it("flips left at the right edge and clamps top", () => {
    expect(
      placePopover(
        { left: 450, right: 480, top: 0, bottom: 30 },
        { width: 200, height: 200 },
        { width: 500, height: 300 },
      ),
    ).toEqual({ left: 246, top: 8 });
  });
  it("clamps oversized menus in narrow windows", () => {
    expect(
      placePopover(
        { left: 100, right: 140, top: 10, bottom: 50 },
        { width: 500, height: 500 },
        { width: 180, height: 120 },
      ),
    ).toEqual({ left: 8, top: 8 });
  });
});
