#!/usr/bin/env python3
"""Headless Chrome acceptance via Playwright CLI, called by verify_nodes.py.

Run a remote-mode Vite production preview first. SKIFF_PLAYWRIGHT_CLI may
point to an installed CLI or wrapper, and SKIFF_WEB_URL to its preview URL.
"""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile

CLI = os.environ.get("SKIFF_PLAYWRIGHT_CLI", "playwright-cli")
WEB = os.environ.get("SKIFF_WEB_URL", "http://127.0.0.1:5189")
NODE = os.environ["SKIFF_TEST_NODE"]
FILE = os.environ["SKIFF_TEST_FILE"]
SESSION_SCRIPT = os.environ["SKIFF_TEST_SESSION_SCRIPT"]

CHECK = """
async (page) => {
  const options = __OPTIONS__;
  const errors = [];
  let terminalOutput = "";
  function decodeBase64(encoded) {
    const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let bits = 0, value = 0, result = "";
    for (const char of encoded) {
      if (char === "=") break;
      value = (value << 6) | alphabet.indexOf(char);
      bits += 6;
      if (bits >= 8) {
        bits -= 8;
        result += String.fromCharCode((value >> bits) & 255);
      }
    }
    return result;
  }
  page.on("console", message => { if (message.type() === "error") errors.push(message.text()); });
  page.on("pageerror", error => errors.push(error.message));
  page.on("websocket", socket => {
    if (!socket.url().includes("/ws/terminal/")) return;
    socket.on("framereceived", frame => {
      try {
        const message = JSON.parse(String(frame.payload));
        if (message.type === "terminal_output") terminalOutput += decodeBase64(message.data);
      } catch {}
    });
  });
  await page.addInitScript({path: options.sessionScript});
  await page.addInitScript(()=>{
    const Real=window.RTCPeerConnection;
    window.__skiffIce=[];window.__skiffSSE=[];
    const originalFetch=window.fetch;
    window.fetch=async(...args)=>{const response=await originalFetch(...args);if(String(args[0]).includes("/notifications/stream")&&response.body){const stream=response.clone().body.getReader(),decoder=new TextDecoder();void(async()=>{try{while(true){const chunk=await stream.read();if(chunk.done)break;const text=decoder.decode(chunk.value,{stream:true});window.__skiffSSE.push(...Array.from(text.matchAll(/^event: ([a-z.]+)$/gm),m=>m[1]));}}catch{}})();}return response;};
    window.RTCPeerConnection=class extends Real {
      constructor(config){super(config);this.addEventListener("icecandidate",e=>window.__skiffIce.push(["local",e.candidate?.candidate]));this.addEventListener("iceconnectionstatechange",()=>window.__skiffIce.push(["ice",this.iceConnectionState]));}
      async addIceCandidate(c){window.__skiffIce.push(["remote",c?.candidate]);return super.addIceCandidate(c);}
    };
  });
  await page.reload();
  await page.locator("nav[aria-label='主导航']").getByRole("button", {name:"设备", exact: true}).click();
  await page.locator(".device-node-card").filter({hasText:"浏览器"}).locator(".status-dot.online").waitFor({timeout:12000});
  await page.getByRole("button", {name: new RegExp(options.node)}).click();
  for (const name of ["发送文件", "开启终端", "开始远程桌面"]) {
    if (!await page.getByRole("button", {name, exact: true}).isEnabled()) throw Error(name + " disabled");
  }
  if(await page.getByText("文件传输记录", {exact: true}).count())throw Error("Unexpected transfer history");
  await page.getByRole("button",{name:"管理智能体",exact:true}).waitFor();
  await page.getByRole("button", {name: "开启终端", exact: true}).click();
  await page.locator(".remote-terminal .xterm-screen").waitFor();
  await page.getByText("已连接", {exact: true}).waitFor();
  await page.keyboard.type("echo SKIFF_CHROME_PTY_OK");
  await page.keyboard.press("Enter");
  for (let i = 0; i < 50 && !terminalOutput.includes("\\r\\nSKIFF_CHROME_PTY_OK\\r\\n"); i++) await page.waitForTimeout(100);
  if (!terminalOutput.includes("\\r\\nSKIFF_CHROME_PTY_OK\\r\\n")) throw Error("Chrome terminal did not receive shell output");
  await page.getByRole("button", {name: "清屏", exact: true}).click();
  await page.getByRole("button", {name: "关闭终端", exact: true}).click();
  await page.getByRole("button", {name: "开始远程桌面", exact: true}).click();
  await page.locator(".remote-desktop canvas").waitFor();
  await page.getByText("已连接", {exact: true}).waitFor();
  await page.getByLabel("自适应缩放").uncheck();
  await page.getByLabel("自适应缩放").check();
  await page.getByRole("button", {name: "断开桌面", exact: true}).click();
  await page.locator("input[type=file]").setInputFiles(options.filePayload?{name:"skiff-node-fixture.bin",mimeType:"application/octet-stream",buffer:Buffer.from(options.filePayload,"base64")}:options.file);
  try { await page.getByText(/文件发送成功：/).waitFor({timeout:30000}); }
  catch(error){throw Error("Browser P2P failure (ICE and SSE diagnostics): "+JSON.stringify(await page.evaluate(()=>({ice:window.__skiffIce,sse:window.__skiffSSE})))+" Console "+errors.join(" | "),{cause:error});}
  if(await page.locator(".transfer-active").count())throw Error("Terminal transfer retained");
  if(await page.locator("nav[aria-label=主导航]").getByRole("button",{name:"文件",exact:true}).count())throw Error("Standalone Files menu remains");
  await page.addInitScript(({nodeId,nodeName,base})=>{
    const status={node_id:nodeId,name:nodeName,running:true,configured:true};
    window.skiffDesktop={isDesktop:true,hostname:nodeName,serverSettings:async()=>({baseUrl:base,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),runnerStatus:async()=>status,configureRunner:async()=>status,startRunner:async()=>status,readAvatarCache:async()=>null,writeAvatarCache:async()=>true,probeLocalAgents:async()=>[
      {engine:"codex",label:"Codex",found:true,runnable:true,available:true,version:"1.0"},
      {engine:"claude",label:"Claude Code",found:false},{engine:"agy",label:"Agy",found:false},{engine:"gemini",label:"Gemini CLI",found:false},{engine:"zcode",label:"ZCode",found:false}
    ]};
  }, {nodeId:options.nodeId,nodeName:options.node,base:options.api});
  await page.reload();
  await page.locator("nav[aria-label=主导航]").getByRole("button",{name:"设备",exact:true}).click();
  await page.getByRole("button",{name:new RegExp(options.node)}).click();
  await page.getByRole("button",{name:"管理智能体",exact:true}).click();
  const dialog=page.getByRole("dialog");
  await dialog.getByText("Codex",{exact:true}).waitFor();
  const toggle=dialog.getByRole("switch",{name:"Codex",exact:true});
  await toggle.waitFor();
  if(!await toggle.isEnabled()||await dialog.getByRole("switch").count()!==1||await dialog.getByText("未安装",{exact:true}).count()!==4)throw Error("Agent probe gating failed");
  for(const viewport of [{width:1280,height:800},{width:390,height:844}]){
    await page.setViewportSize(viewport);
    const b=await dialog.boundingBox();
    if(!b||b.x<0||b.y<0||b.x+b.width>viewport.width+1||b.y+b.height>viewport.height+1)throw Error("Agent dialog overflow");
  }
  await page.keyboard.press("Escape");
  if (errors.length) throw Error("Chrome console errors: " + errors.join(" | "));
  return "PASS: Chrome real OIDC session, three actions, xterm PTY echo, noVNC canvas, WebRTC file and transient result, Web agent management, desktop probe gating, zero overflow; 0 console errors";
}
"""

with tempfile.TemporaryDirectory(prefix="skiff-browser-") as directory:
    tmp = Path(directory)
    script = tmp / "check.js"
    cdp = os.environ.get("SKIFF_TEST_CHROME_CDP")
    executable = os.environ.get("SKIFF_TEST_CHROME_EXECUTABLE")
    options={"sessionScript":SESSION_SCRIPT,"node":NODE,"file":FILE,
        "nodeId":os.environ["SKIFF_TEST_NODE_ID"],"api":__import__("login").API}
    if cdp:
        options["filePayload"]=__import__("base64").b64encode(Path(FILE).read_bytes()).decode()
    check=CHECK.replace("__OPTIONS__",json.dumps(options))
    if executable or cdp:
        # Optional isolated test Chrome binary, or its DevTools endpoint.
        config=json.dumps({"cdp":cdp,"executable":executable,"web":WEB})
        script=tmp/"check.cjs"
        script.write_text("const {chromium}=require('playwright');\nconst config="+config+";\nconst check="+check+";\n"+"""
(async()=>{
 const browser=config.cdp?await chromium.connectOverCDP(config.cdp):await chromium.launch({executablePath:config.executable,headless:true});
 try{
   const context=config.cdp?browser.contexts()[0]:await browser.newContext({viewport:{width:1280,height:800}});
   const page=await context.newPage();await page.goto(config.web);console.log(await check(page));await page.close();
 }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
""")
        subprocess.run(["node",str(script)],check=True)
    else:
        script.write_text(check)
        session = "skiff-nodes-" + secrets.token_hex(4)
        command = [CLI, "-s=" + session]
        try:
            subprocess.run(command + ["open", WEB, "--browser", "chrome"], cwd=tmp, check=True)
            subprocess.run(command + ["run-code", "--filename", str(script)], cwd=tmp, check=True)
        finally:
            subprocess.run(command + ["close"], cwd=tmp, check=False)
