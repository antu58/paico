/* Run the deployed Web bundle on an isolated projection. Browser traffic never carries a credential. */
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');

async function render({origin, workspace, streams, sid, name, canvas, decision, theme, surface, site}) {
  const args = site ? ['--disable-background-networking','--host-resolver-rules=MAP * ~NOTFOUND'] : [];
  const browser = await chromium.launch({channel:'chrome', headless:true, args});
  let stage = 'open';
  const result = {};
  try {
    const context = await browser.newContext({viewport:{width:1280,height:840}, serviceWorkers:'block',
      acceptDownloads:false, locale:'zh-CN', colorScheme:theme});
    const session = workspace.sessions.find(s=>s.id === sid);
    const main = workspace.sessions.find(s=>s.is_main);
    const list = workspace.sessions.filter(s=>!s.is_main && !s.closed_at);
    await context.addInitScript(({origin,theme})=>{
      if (window!==window.top || location.origin!==origin) return;
      sessionStorage.setItem('skiff.auth.session', JSON.stringify({token:'paperboat',email:'',name:'纸舟馆',expiresAt:Date.now()+600000}));
      localStorage.setItem('skiff.language','zh');
      localStorage.setItem('skiff.theme',theme);
      const request = window.fetch;
      // Keep a playback connection open. Real events are checked separately by the Python observer.
      window.fetch = function(input, init) {
        const url = new URL(input.url || input, location.href);
        if (url.pathname!=='/notifications/stream') return request.call(window,input,init);
        const body = new ReadableStream({start(c){
          c.enqueue(new TextEncoder().encode('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n'));
          init?.signal?.addEventListener('abort',()=>c.close(),{once:true});
        }});
        return Promise.resolve(new Response(body,{headers:{'content-type':'text/event-stream'}}));
      };
    },{origin,theme});
    await context.route('**/*', async route=>{
      const request = route.request(), url = new URL(request.url()), p = url.pathname;
      const reply = json=>route.fulfill({json});
      if (url.origin!==origin) return route.abort();
      if (request.method()==='GET' && /^\/flat-avatars\/png-(256|512)\/[a-z0-9-]+\.png$/.test(p)) {
        return route.fulfill({path:path.join(__dirname,'../../../packages',p)});
      }
      if (request.method()==='GET' && !url.search && (p==='/' || /^\/assets\/[\w.-]+$/.test(p))) {
        if (site) return route.fulfill({path:path.join(site,p==='/'?'index.html':p)});
        const response = await route.fetch({headers:{accept:'*/*'},maxRedirects:0});
        return response.status()===200 ? route.fulfill({response}) : route.abort();
      }
      if (decision && p==='/api/v1/sessions/'+sid+'/'+(decision.option_id?'worker-decision':'approvals/'+decision.approval_id)
          && request.method()==='POST') {
        // Capture and compare the submission in the test below.
        // No browser writes. Only the test runner may submit the checked choice to the live API.
        return route.abort();
      }
      if (p==='/oauth2/browser-session') return reply({active:true,protocol_version:1});
      if (request.method()!=='GET') return route.fulfill({status:204});
      if (p==='/api/me') return reply({subject:'paperboat',user_id:session.user_id});
      if (p==='/api/v1/workspace' || p==='/api/v1/workspace/delta') return reply(workspace);
      if (p==='/api/v1/workspace/streams') return reply({streams});
      if (p.endsWith('/topics')) return reply({main_session:main,items:list,has_more:false});
      if (p.endsWith('/sessions')) return reply({items:workspace.sessions});
      if (p.endsWith('/messages')) return reply({items:workspace.sessions.find(s=>p.includes(s.id))?.messages||[],has_more:false});
      if (canvas && p.endsWith('/'+canvas.message_id+'/versions/'+canvas.version+'/canvas')) return reply(canvas);
      if (p.endsWith('/bot-avatars')) return reply([]);
      return route.fulfill({status:404});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(7000);
    await page.goto(origin+'/',{waitUntil:'domcontentloaded'});
    const shot = (element,suffix='')=>element.screenshot({path:path.join(process.env.SKIFF_QA_DIR,name+suffix+'.png')});
    if (surface==='tasks') {
      stage = surface;
      await page.locator('button[title="任务"]:visible').first().click();
      const panel = page.locator('.workspace-tasks:visible');
      await panel.locator('[data-task-id]').first().waitFor();
      await shot(panel);
      const rows = await panel.locator('[data-task-id]').evaluateAll(items=>items.map(item=>[
        item.dataset.taskId,item.querySelector('.task-code')?.textContent,item.dataset.status
      ]));
      return {stage:'ok',rows};
    }
    if (surface==='topics') {
      stage = surface;
      const panel = page.locator('.sidebar-shortcuts:visible').first();
      const rows = panel.locator('.sidebar-session-row:visible');
      await rows.first().waitFor();
      await shot(panel);
      const states = await rows.evaluateAll((items,titles)=>items.map(item=>[
        titles.indexOf(item.title),item.querySelector('.sidebar-status-mark')?.dataset.status || 'complete-read'
      ]),list.map(s=>s.title));
      return {stage:'ok',states};
    }
    stage = 'topic';
    await page.locator('.sidebar-session-row:visible').filter({hasText:session.title}).first().click();
    const chat = page.locator('.bot-workspace[data-session-id="'+sid+'"]');
    await chat.waitFor();
    stage = 'messages';
    const last = session.messages.at(-1);
    if (last) await chat.locator('[data-message-id="'+last.id+'"]').first().waitFor({state:'attached'});
    if (decision?.option_id) {
      stage = 'decision';
      const card = chat.locator('[data-message-id="'+decision.activity_id+'"] .worker-decision-card');
      await card.waitFor();
      const options = card.locator('button.decision-option:enabled');
      result.enabled = await options.count();
      const choice = options.filter({hasText:decision.label});
      if (await choice.getAttribute('aria-pressed')!=='true') await choice.click();
      await shot(card);
      const [request] = await Promise.all([
        page.waitForRequest(r=>r.url().endsWith('/sessions/'+sid+'/worker-decision')),
        card.locator('button.primary').click()
      ]);
      const body = request.postDataJSON();
      result.matched = request.method()==='POST' && !body.custom_input &&
        ['task_id','activity_id','worker_id','question_id','option_id'].every(k=>body[k]===decision[k]);
    } else if (decision) {
      stage = 'decision';
      const card = chat.locator('.agent-approval[data-activity-id="'+decision.activity_id+'"]');
      await card.waitFor();
      result.enabled = await card.locator('button:enabled').count();
      await shot(card);
      if (!decision.resolved) {
        const [request] = await Promise.all([
          page.waitForRequest(r=>r.url().endsWith('/sessions/'+sid+'/approvals/'+decision.approval_id)),
          card.locator(decision.decision==='allow'?'.primary':'.secondary').click()
        ]);
        const body = request.postDataJSON();
        result.matched = request.method()==='POST' && ['task_id','activity_id','decision'].every(k=>body[k]===decision[k]);
      } else {
        result.closed = await card.locator('.card-status').innerText() ===
          (decision.decision==='allow'?'已允许':'已拒绝');
      }
    } else if (canvas) {
      stage = 'preview';
      await chat.locator('[data-resource-id="'+canvas.message_id+'"][data-version="'+canvas.version+'"]').click();
      const item = page.locator('dialog.preview-surface[open]');
      if (canvas.mode!=='standalone' && surface!=='borrow') {
        await item.locator('[role="region"],.canvas-panel').first().waitFor();
        await shot(item);
        result.controls = await item.locator('[aria-pressed],input[type=range]').count();
        return {...result,stage:'surface'};
      }
      const frame = canvas.mode==='standalone' ? item.frameLocator('iframe').first().frameLocator('iframe').first() : item;
      if (surface==='borrow') {
        // Use the visible, clickable result. No authored CSS selector or layout implementation is required.
        await item.waitFor();
        stage = 'interaction';
        const action = frame.getByRole('button',{name:/借出|借阅|借走/});
        const status = frame.getByText('可借',{exact:true});
        await action.click({trial:true});
        await status.waitFor();
        await shot(item);
        result.before = true;
        const box = await (canvas.mode==='standalone' ? item.locator('iframe').first() : item).boundingBox();
        const line = await status.boundingBox(), button = await action.boundingBox();
        const room = box.width-button.width;
        result.position = room>0 ? Math.round((button.x-box.x)/room*100) : null;
        result.right = result.position>=75 && result.position<=100;
        result.gap = Math.round(button.y-line.y-line.height);
        await action.click();
        // The old button itself also says 借出 while the state update is pending.
        const giveBack = frame.getByRole('button',{name:/归还|还书/});
        await giveBack.click({trial:true});
        await frame.getByText('借出',{exact:true}).waitFor();
        await status.waitFor({state:'hidden'});
        result.changed = !(await status.isVisible());
        await shot(item,'-borrowed');
        await giveBack.click();
        await status.waitFor();
        result.reset = result.changed && await action.isVisible() && await action.isEnabled()
          && !(await giveBack.isVisible());
        return {...result,stage:'ok'};
      }
      const action = frame.getByRole('button').first();
      await action.waitFor();
      await shot(item);
      const status = frame.locator('[data-status]').first();
      result.before = (await status.innerText()).trim()==='可借';
      const button = await action.boundingBox();
      const box = await item.locator('iframe').first().boundingBox();
      result.right = button.x+button.width/2 > box.x+box.width/2;
      result.gap = await frame.locator('[data-card]').evaluate(el=>parseFloat(getComputedStyle(el).gap));
      await action.click();
      result.changed = (await status.innerText()).trim()==='借出';
      await shot(item,'-borrowed');
      await action.click();
      result.reset = (await status.innerText()).trim()==='可借';
    } else {
      stage = 'chat';
      await shot(chat.locator('.chat-scroll'));
      result.frames = await chat.locator('iframe:visible').count();
      result.dots = await chat.locator('.stream-thinking').isVisible();
      result.dotCount = await chat.locator('.stream-thinking i:visible').count();
      result.text = !!(await chat.locator('[data-live-stream] .markdown:visible').allTextContents()).join('').trim();
      result.stopped = await chat.locator('.stopped-turn:visible').count();
      result.order = await chat.locator('[data-message-id]').evaluateAll(rows=>rows.map(r=>r.dataset.messageId));
    }
    return {...result,stage:'ok'};
  } catch {
    return {...result,stage};
  } finally {
    await browser.close();
  }
}

render(JSON.parse(fs.readFileSync(0,'utf8'))).then(v=>console.log(JSON.stringify(v))).catch(()=>process.exitCode=1);
