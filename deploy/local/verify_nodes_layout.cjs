/* Real headless Chrome, isolated contexts; preview-mode production bundle. */
const assert=require('node:assert/strict');const {chromium}=require('playwright');const fs=require('node:fs');const path=require('node:path');
const url=process.env.SKIFF_WEB_URL||'http://127.0.0.1:52145/';const chrome=process.env.SKIFF_TEST_CHROME_EXECUTABLE;const screenshots=process.env.SKIFF_TEST_SCREENSHOT_DIR;
(async()=>{const browser=await chromium.launch({channel:chrome?undefined:'chrome',executablePath:chrome,headless:true});try{
for(const theme of ['dark','light'])for(const viewport of [{width:1280,height:800},{width:1024,height:768},{width:390,height:844}]){
 const context=await browser.newContext({viewport});const page=await context.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));page.on('console',e=>{if(e.type()==='error')errors.push(e.text());});
 await page.addInitScript(({theme})=>{localStorage.setItem('skiff.theme',theme);localStorage.setItem('skiff.language','zh');},{theme});await page.goto(url);
 const mobile=viewport.width<768;
 if(mobile){await page.getByRole('navigation',{name:'手机导航'}).getByRole('button',{name:'我的',exact:true}).click();await page.getByRole('button',{name:'工作节点',exact:true}).click();}else await page.getByRole('navigation',{name:'主导航'}).getByRole('button',{name:'工作节点',exact:true}).click();
 const list=page.locator('.context-sidebar');await list.getByText('我的设备',{exact:true}).waitFor();
 assert.equal(await list.getByText('云端默认节点',{exact:true}).count(),0);
 const cloud=list.locator('.cloud-node-card');assert.equal(await cloud.locator('.status-dot').count(),0);assert.equal(await cloud.locator('progress').count(),1);assert.match(await cloud.innerText(),/云电脑\s+已用.*5\.0 GB/s);assert.doesNotMatch(await cloud.innerText(),/CPU|GPU|硬盘|在线|Agent/);
 for(const card of await list.locator('.device-node-card').all()){assert.equal(await card.locator('.status-dot').count(),1);assert.ok(await card.locator('.linear-pill').count());assert.doesNotMatch(await card.innerText(),/在线|离线/);}
 assert.equal(await list.locator('.device-node-card').filter({hasText:'Linux Server'}).locator('.node-metrics-line').count(),0);
 if(screenshots){fs.mkdirSync(screenshots,{recursive:true});await page.screenshot({path:path.join(screenshots,`${theme}-${viewport.width}-list.png`)});}
 const pick=async name=>{if(mobile&&!(await list.isVisible()))await page.getByRole('button',{name:'打开列表'}).click();await list.locator('.list-row').filter({hasText:name}).click();};
 await pick('MacBook Pro');await page.getByText('设备信息',{exact:true}).waitFor();const detail=page.locator('.detail-inner');for(const item of ['CPU 18%','内存 8/16 GB','GPU 42%','硬盘 86/117 GB'])await detail.getByText(item,{exact:true}).waitFor();
 await detail.getByText('智能体',{exact:true}).waitFor();assert.doesNotMatch(await detail.innerText(),/文件传输记录|默认 Worker Agent|即将支持|通过 node-runner|已启用 · 未就绪/);
 const menu=async row=>{const more=row.locator('.agent-more');await more.click();const pop=page.locator('.agent-menu').last();await pop.getByRole('button',{name:'模型设置',exact:true}).waitFor();const box=await pop.boundingBox();assert.ok(box&&box.x>=0&&box.y>=0&&box.x+box.width<=viewport.width+1&&box.y+box.height<=viewport.height+1,'popup bounds');return pop;};
 const codex=detail.locator('.agent-compact-row').filter({hasText:'Codex'});assert.equal(await codex.locator('.agent-quota-line').count(),1);assert.ok(await codex.locator('.agent-quota-line progress').count());const external=await menu(codex);await external.getByRole('button',{name:'删除',exact:true}).waitFor();assert.ok(await codex.locator('.agent-default-pill').count());if(screenshots)await page.screenshot({path:path.join(screenshots,`${theme}-${viewport.width}-menu.png`)});await external.getByRole('button',{name:'模型设置',exact:true}).click();const dialog=page.getByRole('dialog');await dialog.waitFor();const box=await dialog.boundingBox();assert.ok(box&&box.x>=0&&box.y>=0&&box.x+box.width<=viewport.width+1&&box.y+box.height<=viewport.height+1);await page.keyboard.press('Escape');
 if(theme==='dark'&&viewport.width===1280){await detail.locator('input[type=file]').setInputFiles({name:'layout-fixture.txt',mimeType:'text/plain',buffer:Buffer.from('preview only')});await detail.locator('.transfer-active').waitFor({timeout:3000});await page.getByText(/文件发送成功：/).waitFor();assert.equal(await detail.locator('.transfer-active').count(),0);}
 await pick('Linux Server');await detail.getByText('设备离线',{exact:true}).waitFor();assert.equal(await detail.locator('.hardware-detail').count(),0);
 await pick('Chrome · macOS');await detail.getByText('设备在线',{exact:true}).waitFor();assert.equal(await detail.getByText('设备能力',{exact:true}).count(),0);assert.equal(await detail.getByText('删除设备',{exact:true}).count(),0);
 await pick('iPhone');await detail.getByRole('button',{name:'发送文件',exact:true}).waitFor();assert.equal(await detail.getByRole('button',{name:'开启终端',exact:true}).count(),0);
 await pick('云电脑');await detail.getByText('云端托管',{exact:true}).waitFor();assert.equal(await detail.locator('.hardware-detail').count(),0);assert.equal(await detail.locator('.cloud-storage-track').count(),1);assert.equal(await page.getByRole('navigation').getByRole('button',{name:'文件',exact:true}).count(),0);
 assert.deepEqual(errors,[]);console.log(`PASS ${theme} ${viewport.width}x${viewport.height}: nodes, agent click Portal, conditional capabilities, no file history, no overflow, zero console errors`);await context.close();
}
}finally{await browser.close();}})().catch(e=>{console.error(e);process.exitCode=1});
