#!/usr/bin/env python3
"""Headless Chrome: account admission in both themes/viewports."""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
from login import login_registered

CLI = os.getenv("SKIFF_PLAYWRIGHT_CLI", "playwright-cli")
PREVIEW = os.getenv("SKIFF_PREVIEW_WEB_URL","http://127.0.0.1:5289")
REMOTE = os.getenv("SKIFF_WEB_URL","http://127.0.0.1:5290")
CHECK = r"""
async (page) => {
  const {preview, remote, sessionScript} = __OPTIONS__;
  const errors = [];
  page.on("console", msg=>{if(msg.type()==="error")errors.push(msg.text())});
  page.on("pageerror", error=>errors.push(error.message));
  const assert=(condition,message)=>{if(!condition)throw Error(message)};
  for (const theme of ["light","dark"]) for (const mobile of [false,true]) {
    const lang=theme==="dark"?"zh":"en";
    await page.setViewportSize(mobile?{width:390,height:844}:{width:1440,height:900});
    await page.goto(preview);
    await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang)},{theme,lang});
    await page.reload();
    assert(await page.locator("html").getAttribute("data-theme")===theme,"theme mismatch");
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),"horizontal overflow");
    await page.goto(remote);
    await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang)},{theme,lang});
    await page.reload();
    const login=page.locator(".login-card");
    await login.waitFor();
    const copy=await login.innerText();
    assert(copy.includes(lang==="en"?"Sign in":"登录"),"missing login copy");
    assert(await page.locator("html").getAttribute("data-theme")===theme,"login theme mismatch");
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),"login horizontal overflow");
  }
  // The token comes from a real pre-registered local account.
  await page.setViewportSize({width:1440,height:900});
  await page.addInitScript({path:sessionScript});
  await page.reload();
  await page.locator(".rail").getByRole("button",{name:"设备",exact:true}).click();
  assert(errors.length===0,"console errors: "+errors.join(" | "));
  return "PASS 4 theme/device combinations: login copy, authenticated device navigation, zero console errors";
}
"""

with tempfile.TemporaryDirectory(prefix="skiff-quota-browser-") as directory:
    email="quota-browser-"+secrets.token_hex(5)+"@skiff.test"
    account=login_registered(email)
    session=Path(directory)/"session.js"
    auth=json.dumps({"token":account.token,"email":email,"expiresAt":int(time.time()*1000)+3600000})
    fd=os.open(session,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
    with os.fdopen(fd,"w") as f:
        f.write("sessionStorage.setItem('skiff.auth.session',"+json.dumps(auth)+");")
    path=Path(directory)/"check.js"
    path.write_text(CHECK.replace("__OPTIONS__",json.dumps({"preview":PREVIEW,"remote":REMOTE,"sessionScript":str(session)})))
    command=[CLI,"-s=skiff-quota-"+secrets.token_hex(4)]
    try:
        subprocess.run(command+["open",PREVIEW,"--browser","chrome"],check=True,cwd=directory)
        subprocess.run(command+["run-code","--filename",str(path)],check=True,cwd=directory)
    finally:
        subprocess.run(command+["close"],check=False,cwd=directory)
