// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { secretClient } from "../api/secrets";
import { SecretHandoff } from "./SecretHandoff";

it("reveals only on an explicit click and never adds a value to the transcript", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function(){this.open = true;};
  HTMLDialogElement.prototype.close = function(){this.open = false;};
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const value = crypto.randomUUID();
  const request = vi.fn().mockResolvedValue({value});
  const client = secretClient(request);
  const writeText = vi.fn();
  vi.stubGlobal("navigator", {clipboard:{writeText}});
  const card = {items:[{id:"one", handle:"ci"}], note:"Release"};
  try {
    await act(async () => root.render(<SecretHandoff card={card} client={client} lang="en"/>));
    expect(host.textContent).toContain("Release");
    expect(request).not.toHaveBeenCalled();
    const [view, copy] = host.querySelectorAll("button");
    await act(async () => view.click());
    expect(request).toHaveBeenCalledWith("/api/v1/secrets/one/reveal", "POST", undefined, expect.any(AbortSignal));
    expect(document.querySelector("dialog pre")?.textContent).toBe(value);
    await act(async () => document.querySelector<HTMLButtonElement>('dialog [aria-label="Close"]')!.click());
    expect(document.body.textContent).not.toContain(value);
    await act(async () => copy.click());
    expect(request).toHaveBeenCalledTimes(2);
    expect(writeText).toHaveBeenCalledWith(value);
    expect(document.body.textContent + JSON.stringify(card) + JSON.stringify(localStorage)).not.toContain(value);
    request.mockRejectedValueOnce(new Error(value));
    await act(async () => view.click());
    expect(document.body.textContent).not.toContain(value);
    expect(view.disabled).toBe(false);
  } finally {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  }
});
