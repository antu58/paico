// SKIFF_QA_DIR points to a new tests/.runs/ directory. No dev server or login.
const {buildSync}=require("esbuild");
const {writeFileSync,realpathSync}=require("node:fs");
const {join,sep}=require("node:path");
const assert=require("node:assert/strict");
const dir=realpathSync(process.env.SKIFF_QA_DIR);
assert.ok(dir.startsWith(realpathSync(join(__dirname,"../../../tests/.runs"))+sep));
const {outputFiles}=buildSync({entryPoints:[join(__dirname,"canvas-preview.tsx")],outdir:dir,
  bundle:true,minify:true,jsx:"automatic",write:false});
const file=ext=>outputFiles.find(f=>f.path.endsWith(ext)).text;
writeFileSync(join(dir,"preview.html"),`<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; form-action 'none'; base-uri 'none'">
<title>派派协作 · 作品交互演示</title><style>${file(".css")}</style><div id="root"></div>
<script>${file(".js").replaceAll("</script","<\\/script")}</script></html>`);

if(process.argv.includes("--check"))check().catch(error=>{console.error(error);process.exitCode=1;});
async function check(){
  const browser=await require("playwright").chromium.launch({channel:"chrome",headless:true,
    args:["--disable-background-networking","--host-resolver-rules=MAP * ~NOTFOUND"]});
  try {
    const page=await browser.newPage({viewport:{width:1080,height:900}});
    const errors=[];
    page.on("pageerror",e=>errors.push(e.message));
    page.on("request",r=>{if(!r.url().startsWith("file:"))errors.push("Network request");});
    page.setDefaultTimeout(3000);
    await page.goto(require("node:url").pathToFileURL(join(dir,"preview.html")).href);
    const click=name=>page.getByRole("button",{name,exact:true}).first().click();
    await page.locator(".file-link").first().waitFor();
    assert.equal(await page.locator("dialog").count(),0);
    await page.screenshot({path:join(dir,"samples.png")});
    await click("m.html");
    await page.getByRole("slider").first().press("End");
    await page.keyboard.press("Escape");
    await click("chart.html");
    await page.locator(".bar").last().click();
    await page.keyboard.press("Escape");
    await click("模拟发送");
    const status=page.getByRole("status").filter({hasText:"模拟回执"});
    await status.waitFor();
    assert.match(await status.textContent(),/方案 C/);
    assert.match(await status.textContent(),/圆角 22 px/);
    await page.setViewportSize({width:375,height:812});
    await click("切换主题");
    await click("模拟断网");
    await click("m.html");
    await page.getByRole("slider").first().press("Home");
    await page.keyboard.press("Escape");
    await click("模拟发送");
    await page.getByText("离线，尚未发送").waitFor();
    await click("m.html");
    await page.getByRole("slider").first().press("End");
    await page.keyboard.press("Escape");
    await click("恢复连接");
    await click("重发");
    assert.match(await status.textContent(),/圆角 0 px/);
    await click("模拟发送");
    assert.match(await status.textContent(),/圆角 22 px/);
    await page.screenshot({path:join(dir,"narrow.png"),fullPage:true});
    await click("chart.html");
    await page.locator(".bar").first().waitFor();
    await page.screenshot({path:join(dir,"chart.png")});
    assert.deepEqual(errors,[]);
    console.log("PASS · two works, fullscreen, immediate send, offline retry");
  } finally {await browser.close();}
}
