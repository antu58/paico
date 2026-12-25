/* Real headless Chrome, isolated Gateway + File Platform + Host v1 fixture. */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const web = process.env.SKIFF_WEB_URL || 'http://127.0.0.1:52149/';
assert.equal(new URL(web).hostname, "127.0.0.1");
const output = process.env.SKIFF_QA_DIR;
const auth = JSON.parse(fs.readFileSync(process.env.SKIFF_TEST_BROWSER_SESSION, 'utf8'));
const fixtures = process.env.SKIFF_ATTACHMENT_FIXTURES;
const files = [path.join(fixtures, 'pixel.png'), path.join(fixtures, 'screenshot.png'), path.join(fixtures, 'note.txt')];
const token = auth.token;
const headers = {Authorization: 'Bearer ' + token};
fs.mkdirSync(output, {recursive:true});

async function main() {
  const browser = await chromium.launch({channel:'chrome',headless:true});
  const init = async (context,theme) => context.addInitScript(({auth,theme,origin}) => {
    if (location.origin !== origin) return;
    sessionStorage.setItem('skiff.auth.session',JSON.stringify(auth));
    localStorage.setItem('skiff.theme',theme);
    localStorage.setItem('skiff.language','zh');
  },{auth,theme,origin:new URL(web).origin});
  const monitor=(page,errors)=>{page.on('pageerror',e=>errors.push(e.message)); page.on('console',m=>{if(m.type()==='error')errors.push(m.text());});};
  try {
    for (const theme of ['dark','light']) for (const [width,height] of [[1440,920],[810,1080],[390,844]]) {
      const context = await browser.newContext({viewport:{width,height},acceptDownloads:true});
      // API login has no browser SSO session. Only stub the renewal probe.
      await context.route(new URL("/oauth2/browser-session", web).href, route => route.fulfill({json:{protocol_version:1,active:true}}));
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
      const api = route => new URL('/api/v1/' + route,web).href;
      const {onboarding} = await (await context.request.get(api('workspace'),{headers})).json();
      const title = 'Attachment ' + theme + width;
      const response = await context.request.post(api('bots/'+onboarding.first_bot_id+'/sessions'),{headers,data:{title}});
      assert.equal(response.status(),201);
      const {id} = await response.json();
      const selectChat = async () => {
        await page.locator('.app-shell').waitFor();
        const row = page.locator('.context-sidebar:visible .session-row').filter({hasText:title});
        if (await row.isVisible()) await row.click();
        await page.locator(`.bot-workspace[data-session-id="${id}"] .composer textarea`).waitFor();
      };
      await page.goto(web);
      await selectChat();
      const send = page.getByRole('button',{name:'发送消息'});
      const input = page.getByRole('textbox',{name:'消息输入框'});
      await input.waitFor();
      await chooser(files.slice(0,2));
      await page.waitForFunction(()=>{const b=document.querySelector('.send-button');return b&&!b.disabled&&document.querySelectorAll('.draft-attachment').length===2;});
      assert.equal(await page.locator('.draft-attachment').count(),2);
      await page.locator('.draft-attachment').filter({hasText:'screenshot.png'}).locator('img').waitFor();
      await shot('drafts');
      await page.getByRole('button',{name:'移除附件 pixel.png'}).click();
      await page.locator('.draft-attachment').filter({hasText:'pixel.png'}).waitFor({state:'detached'});
      assert.equal(await input.inputValue(),'');
      const accepted=page.waitForResponse(r=>r.url().endsWith('/chat') && r.status()===202);
      await send.click();
      const {session_id}=await (await accepted).json();
      await page.locator('.chat-inner').getByText(/"filename":"screenshot\.png"/).waitFor();
      await page.locator('.draft-attachments').waitFor({state:'detached'});
      await page.locator('.message-attachments img[alt="screenshot.png"]').waitFor();
      assert.ok(await page.locator('.message-attachments img[alt="screenshot.png"]').evaluate(img=>img.complete&&img.naturalWidth>1&&img.src.startsWith('blob:')));
      await shot('pure-image');

      // Web routes new documents to a device. Restore a file draft from another client.
      assert.equal(session_id,id);
      const note=await context.request.post(api("attachments"),{
        headers, multipart:{session_id,file:{name:'note.txt',mimeType:'text/plain',buffer:fs.readFileSync(files[2])}}
      });
      assert.equal(note.status(),201);
      await page.reload();
      await selectChat();
      await page.locator('.draft-attachment').filter({hasText:'note.txt'}).waitFor();
      await input.evaluate((el,data)=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File([Uint8Array.from(data)],'pixel.png',{type:'image/png'}));
        el.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));
      },Array.from(fs.readFileSync(files[0])));
      await page.locator('.composer').evaluate((el,bytes)=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File([Uint8Array.from(bytes)],'drop.png',{type:'image/png'}));
        el.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
      },Array.from(fs.readFileSync(files[1])));
      await page.waitForFunction(()=>{const b=document.querySelector('.send-button');return b&&!b.disabled&&document.querySelectorAll('.draft-attachment').length===3;});
      await input.fill('ATTACHMENT_FIRST'); await send.click();
      await page.locator('.chat-inner').getByText(/"filename":"note\.txt"/).waitFor();
      await input.fill('ATTACHMENT_FOLLOWUP'); await send.click();
      await page.locator('.chat-inner').getByText('history-ok',{exact:true}).waitFor();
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
      if(!(await panel.isVisible()))await page.getByRole('button',{name:/展开\s*派派详情/}).click();
      await panel.waitFor(); await panel.getByRole('button',{name:'会话记录',exact:true}).click();
      if(width<768) {
        await panel.getByRole('button',{name:'会话操作 '+title,exact:true}).click();
        await page.getByRole('button',{name:'删除会话',exact:true}).click();
      } else await panel.getByRole('button',{name:'删除会话 '+title,exact:true}).click();
      const confirmation=page.getByRole('dialog',{name:'确认删除会话'});
      await confirmation.waitFor();
      await shot('delete');
      await confirmation.getByRole('button',{name:'确认删除',exact:true}).click();
      await confirmation.waitFor({state:'detached'});
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),true);
      assert.equal(await page.locator('html').getAttribute('data-theme'),theme);
      assert.deepEqual(errors,[]);
      console.log(`PASS remote Chrome ${theme} ${width}×${height}: plus multiselect, draft cancellation, pure image, paste/drop, resource metadata and followup, Blob preview, download, delete confirmation, 0 console errors`);
      await context.close();
    }
  } finally { await browser.close(); }
}
main().catch(error=>{console.error(error);process.exitCode=1;});
