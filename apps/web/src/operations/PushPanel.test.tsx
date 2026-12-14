// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { AccountClient } from "./api";
import { PushPanel } from "./PushPanel";

it("isolates APNs edits while retaining both environments and unknown public fields", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  const panel = document.createElement("div");
  const root = createRoot(panel);
  const client = new AccountClient("sample", vi.fn());
  const request = vi.spyOn(client,"request").mockResolvedValue({channels:[{
    channel:"apns", enabled:true, environment:"sandbox", credentials_configured:true,
    public_config:{bundle_id:"com.paico.app", other:"keep", key_id:"first", sandbox_key_id:"second"},
  }]});
  document.body.appendChild(panel);
  const click = (element: HTMLElement) => act(async () => element.click());
  const field = (name: string) => document.querySelector<HTMLInputElement>('[name="'+name+'"]')!;
  try {
    await act(async () => root.render(<PushPanel client={client} notify={vi.fn()} onError={vi.fn()}/>));
    // The panel renders to an isolated host, while dialogs mount on the document.
    await click(panel.querySelector<HTMLButtonElement>("tbody button")!);
    expect(field("key_id").closest("[hidden]")).not.toBeNull();
    expect(field("sandbox_key_id").closest("[hidden]")).toBeNull();
    field("sandbox_private_key_p8").value = "sample B";
    await click(document.querySelector<HTMLButtonElement>(".task-filters button")!);
    expect(field("key_id").closest("[hidden]")).toBeNull();
    expect(field("sandbox_key_id").closest("[hidden]")).not.toBeNull();
    field("private_key_p8").value = "sample A";
    await click(document.querySelector<HTMLButtonElement>(".modal-footer .primary")!);
    const write = request.mock.calls.find(([,options])=>options?.method==="PUT");
    expect(JSON.parse(String(write?.[1]?.body))).toEqual({
      enabled:true, environment:"production", clear_sandbox_credentials:false,
      public_config:{bundle_id:"com.paico.app",team_id:"",other:"keep",key_id:"first",sandbox_key_id:"second"},
      credentials:{private_key_p8:"sample A",sandbox_private_key_p8:"sample B"},
    });
  } finally {
    act(()=>root.unmount());
    panel.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});
