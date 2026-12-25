#!/usr/bin/env python3
"""Headless Chrome: live node add/delete/re-add with no page reload."""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time

from login import API, login_registered as login
from shared.host_fixture import device_fixture

CLI = os.environ.get("SKIFF_PLAYWRIGHT_CLI", "playwright-cli")
WEB = os.environ.get("SKIFF_WEB_URL", "http://127.0.0.1:5194")
CHECK = """
async (page) => {
  const options = __OPTIONS__;
  const errors = [];
  page.on("console", msg => { if (msg.type() === "error") errors.push(msg.text()); });
  page.on("pageerror", error => errors.push(error.message));
  await page.addInitScript({path: options.sessionScript});
  const subscribed = page.waitForResponse(r => r.url().includes("/notifications/stream") && r.status() === 200);
  await page.reload();
  await page.locator("nav[aria-label='主导航']").getByRole("button", {name:"设备",exact:true}).click();
  await subscribed;
  const token = await page.evaluate(() => JSON.parse(localStorage.getItem("skiff.auth.session")).token);
  const headers = {Authorization:"Bearer "+token};
  const nodePath = options.api + "/api/v1/nodes/";
  const device = {node_id:options.id,name:options.name,device_type:"ios",supports_agents:false,supports_file_transfer:true};
  const node = page.locator(".device-node-card").getByText(options.name, {exact:true});
  const start = Date.now();
  // APIRequestContext is a separate HTTP client, not the page's JS or state.
  let response = await page.request.post(nodePath+"register-device", {headers,data:device});
  if (response.status() !== 200) throw Error("registration HTTP "+response.status());
  const first = await response.json();
  await node.waitFor({timeout:3000});
  const latency = Date.now() - start;
  response = await page.request.delete(nodePath+options.id, {headers});
  if (response.status() !== 204) throw Error("delete HTTP "+response.status());
  await node.waitFor({state:"detached",timeout:3000});
  response = await page.request.post(nodePath+"register-device", {headers,data:device});
  if (response.status() !== 200) throw Error("re-registration HTTP "+response.status());
  const second = await response.json();
  if (second.created_at <= first.created_at) throw Error("expected a new created_at");
  await node.waitFor({timeout:3000});
  await page.locator("nav[aria-label='主导航']").getByRole("button",{name:"任务",exact:true}).click();
  await page.locator(".tasks-top").getByRole("button",{name:"新建任务",exact:true}).first().click();
  const modalDevice = {...device,node_id:options.id+"-modal",name:options.name+"-modal"};
  const draft = page.getByRole("dialog").locator("input");
  await draft.fill("Keep this draft");
  const refreshed = page.waitForResponse(async r => {
    if (!new URL(r.url()).pathname.endsWith("/workspace/delta") || !r.ok()) return false;
    return (await r.json()).nodes?.some(n => n.node_id === modalDevice.node_id);
  }, {timeout: 3000});
  response = await page.request.post(nodePath+"register-device",{headers,data:modalDevice});
  if (response.status() !== 200) throw Error("modal registration HTTP "+response.status());
  const option = page.locator(".device-node-card").getByText(modalDevice.name, {exact:true});
  await refreshed;
  if(await draft.inputValue()!=="Keep this draft") throw Error("lost task draft");
  await page.keyboard.press("Escape");
  await page.locator("nav[aria-label='主导航']").getByRole("button",{name:"设备",exact:true}).click();
  await option.waitFor({timeout:3000});
  if (errors.length) throw Error("Chrome console errors: "+errors.join(" | "));
  return "PASS: Chrome live node registered in "+latency+"ms, deleted and re-added without refresh; task draft survived registration; 0 console errors";
}
"""

with tempfile.TemporaryDirectory(prefix="skiff-notify-browser-") as directory:
    tmp = Path(directory)
    suffix = secrets.token_hex(5)
    email = "notify-chrome-" + suffix + "@skiff.test"
    if session_file := os.environ.get("SKIFF_TEST_BROWSER_SESSION"):
        auth = Path(session_file).read_text()
    else:
        account = login(email)
        with device_fixture(account):
            assert account.request("/api/v1/workspace")["bots"]
        auth = json.dumps({"token":account.token, "email":email, "expiresAt":int(time.time() * 1000)+3600000})
    session_script = tmp / "session.js"
    session_script.write_text("localStorage.setItem('skiff.auth.session',"+json.dumps(auth)+");")
    session_script.chmod(0o600)
    code = tmp / "check.js"
    code.write_text(CHECK.replace("__OPTIONS__", json.dumps({
        "sessionScript": str(session_script), "name": "ChromeNotify-" + suffix,
        "id": "chrome-notify-" + suffix, "api": API
    })))
    session = "skiff-notify-" + suffix
    command = [CLI, "-s=" + session]
    try:
        subprocess.run(command + ["open", WEB, "--browser", "chrome"], cwd=tmp, check=True)
        result = subprocess.run(command + ["run-code", "--filename", str(code)], cwd=tmp, check=True,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        assert "### Result" in result.stdout and "PASS: Chrome live node" in result.stdout, result.stdout
    finally:
        subprocess.run(command + ["close"], cwd=tmp, check=False)
