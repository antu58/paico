/* Real headless Chrome, isolated Gateway + File Platform + CLI fixture. */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const web = process.env.SKIFF_WEB_URL || 'http://127.0.0.1:52149/';
const output = process.env.SKIFF_SCREENSHOT_DIR || '/tmp/skiff-item149-remote-chrome';
const auth = JSON.parse(fs.readFileSync(process.env.SKIFF_TEST_BROWSER_SESSION, 'utf8'));
const fixtures = process.env.SKIFF_ATTACHMENT_FIXTURES;
const files = [path.join(fixtures, 'pixel.png'), path.join(fixtures, 'screenshot.png'), path.join(fixtures, 'note.txt')];
const token = auth.token;
const headers = {Authorization: 'Bearer ' + token};
fs.mkdirSync(output, {recursive:true});

async function main() {
  const browser = await chromium.launch({channel:'chrome',headless:true});
  const watcherContext = await browser.newContext({viewport:{width:1440,height:920}});
  const init = async (context,theme) => context.addInitScript(({auth,theme}) => {
    sessionStorage.setItem('skiff.auth.session',JSON.stringify(auth));
    localStorage.setItem('skiff.theme',theme);
    localStorage.setItem('skiff.language','zh');
  },{auth,theme});
  await init(watcherContext,'dark');
  const watcher = await watcherContext.newPage();
  const watcherErrors=[];
  const monitor=(page,errors)=>{page.on('pageerror',e=>errors.push(e.message)); page.on('console',m=>{if(m.type()==='error')errors.push(m.text());});};
  monitor(watcher,watcherErrors);
  const subscribed = watcher.waitForResponse(r=>r.url().includes('/notifications/stream')&&r.status()===200);
  await watcher.goto(web); await watcher.locator('.app-shell').waitFor(); await subscribed;
  await watcher.locator('.rail').getByRole('button',{name:'工作节点',exact:true}).click();
  await watcher.locator('.list-row .cloud-storage').first().waitFor();
  const usage = async () => {
    const response = await watcher.request.get(new URL('/api/me',web).href,{headers});
    assert.equal(response.status(),200); return (await response.json()).cloud_storage;
  };
  const waitUsage = async bytes => {
    const quota=(await usage()).quota_bytes;
    await watcher.waitForFunction(({bytes,quota})=>{
      const el=document.querySelector('.list-row .cloud-storage-track');
      return el&&Math.abs(el.value-bytes/quota*100)<1e-8;
    },{bytes,quota},{timeout:10000});
  };
  try {
    for (const theme of ['dark','light']) for (const [width,height] of [[1440,920],[810,1080],[390,844]]) {
      const context = await browser.newContext({viewport:{width,height},acceptDownloads:true});
      await init(context,theme);
      const page = await context.newPage(); page.setDefaultTimeout(15000);
      const errors=[]; monitor(page,errors);
      const requests=[];
      page.on('request',r=>{if(r.url().includes('/attachments/')) requests.push(r.url());});
      const shot = name => page.screenshot({path:path.join(output,`${theme}-${width}-${name}.png`)});
      const chooser = async paths => {
        const waiting=page.waitForEvent('filechooser');
        await page.getByRole('button',{name:'添加附件'}).click();
        await (await waiting).setFiles(paths);
      };
      const baseline=(await usage()).used_bytes;
      await page.goto(web); await page.locator('.app-shell').waitFor();
      const send = page.getByRole('button',{name:'发送消息'});
      const input = page.getByRole('textbox',{name:'消息输入框'});
      await input.waitFor();
      await chooser(files);
      await page.waitForFunction(()=>{const b=document.querySelector('.send-button');return b&&!b.disabled&&document.querySelectorAll('.draft-attachment').length===3;});
      assert.equal(await page.locator('.draft-attachment').count(),3);
      const total=files.reduce((n,f)=>n+fs.statSync(f).size,0);
      assert.equal((await usage()).used_bytes,baseline+total);
      await waitUsage(baseline+total);
      await page.locator('.draft-attachment').filter({hasText:'screenshot.png'}).locator('img').waitFor();
      await shot('drafts');
      await page.getByRole('button',{name:'移除附件 note.txt'}).click();
      await page.locator('.draft-attachment').filter({hasText:'note.txt'}).waitFor({state:'detached'});
      await waitUsage(baseline+total-fs.statSync(files[2]).size);
      assert.equal(await input.inputValue(),'');
      await send.click();
      await page.locator('.chat-inner').getByText('multimodal-image-ok',{exact:true}).waitFor();
      await page.locator('.draft-attachments').waitFor({state:'detached'});
      await page.locator('.message-attachments img[alt="screenshot.png"]').waitFor();
      assert.ok(await page.locator('.message-attachments img[alt="screenshot.png"]').evaluate(img=>img.complete&&img.naturalWidth>1&&img.src.startsWith('blob:')));
      await shot('pure-image');

      // Exercise real browser clipboard and drop events with actual file bytes.
      await input.evaluate((el,data)=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File([Uint8Array.from(data)],'pixel.png',{type:'image/png'}));
        el.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));
      },Array.from(fs.readFileSync(files[0])));
      await page.locator('.composer').evaluate((el,bytes)=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File([Uint8Array.from(bytes)],'note.txt',{type:'text/plain'}));
        el.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
      },Array.from(fs.readFileSync(files[2])));
      await page.waitForFunction(()=>{const b=document.querySelector('.send-button');return b&&!b.disabled&&document.querySelectorAll('.draft-attachment').length===2;});
      await input.fill('ATTACHMENT_FIRST'); await send.click();
      await page.locator('.chat-inner').getByText('multimodal-first-ok',{exact:true}).waitFor();
      await input.fill('ATTACHMENT_FOLLOWUP'); await send.click();
      await page.locator('.chat-inner').getByText('multimodal-followup-ok',{exact:true}).waitFor();
      await page.getByRole('button',{name:'预览图片 screenshot.png'}).click();
      const preview = page.locator('dialog[open].attachment-preview-modal');
      await preview.waitFor();
      const box=await preview.boundingBox(); assert.ok(box&&box.x>=-1&&box.y>=-1&&box.x+box.width<=width+1&&box.y+box.height<=height+1);
      await shot('preview');
      await page.keyboard.press('Escape'); await preview.waitFor({state:'detached'});
      const download=page.waitForEvent('download');
      await page.getByRole('button',{name:'下载文件 note.txt'}).click();
      const downloaded=await download;
      assert.equal(downloaded.suggestedFilename(),'note.txt');
      assert.deepEqual(fs.readFileSync(await downloaded.path()),fs.readFileSync(files[2]));
      assert.ok(requests.every(url=>!new URL(url).searchParams.has('access_token')));

      const panel=page.locator('.bot-panel');
      if(!(await panel.isVisible()))await page.getByRole('button',{name:'展开 派派详情'}).click();
      await panel.waitFor(); await panel.getByRole('button',{name:'会话',exact:true}).click();
      await panel.getByRole('button',{name:/^删除会话 /}).first().click();
      const confirmation=page.getByRole('dialog',{name:'确认删除会话'});
      await confirmation.waitFor(); assert.match(await confirmation.innerText(),/附件.*云空间/);
      await shot('delete');
      await confirmation.getByRole('button',{name:'确认删除',exact:true}).click();
      await confirmation.waitFor({state:'detached'});
      await waitUsage(baseline);
      assert.equal((await usage()).used_bytes,baseline);
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),true);
      assert.equal(await page.locator('html').getAttribute('data-theme'),theme);
      assert.deepEqual(errors,[]); assert.deepEqual(watcherErrors,[]);
      console.log(`PASS remote Chrome ${theme} ${width}×${height}: plus multiselect, draft cancellation, pure image, paste/drop, multimodal followup, Blob preview, download, delete confirmation, real SSE cloud bytes, 0 console errors`);
      await context.close();
    }
  } finally { await browser.close(); }
}
main().catch(error=>{console.error(error);process.exitCode=1;});
