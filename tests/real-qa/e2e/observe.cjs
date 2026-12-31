// A fresh Chrome profile. No request interception, saved storage, trace or HAR.
const { chromium } = require('playwright');
const { createHash } = require('node:crypto');
const { createInterface } = require('node:readline');
const hash = value => createHash('sha256').update(String(value)).digest('hex');
const send = value => console.log(JSON.stringify(value));

function install() {
  const list = selector => Array.from(document.querySelectorAll(selector));
  const flags = selector => list(selector).map(x => [x.dataset.kind, x.dataset.status, x.dataset.unread, x.textContent.match(/\d+/)?.[0]]);
  let last, queued = false;
  window.qaFrames = [];
  window.qaJumps = [];
  let pending;
  document.addEventListener('click', e => {
    const link = e.target.closest('.markdown button.inline-result-link[role=link]');
    const hit = e.target.closest('[data-search-group=messages][data-search-hit]');
    if (link) pending = {kind:'link', from:link.closest('[data-message-id]')?.dataset.messageId};
    if (hit) {
      const text = document.querySelector('.search-input-row input')?.value.trim() || '';
      const kind = /^[a-z]+$/i.test(text) ? 'search_en' : /^\p{Script=Han}+$/u.test(text) ? 'search_zh' : null;
      pending = kind && {kind, from:hit.dataset.searchHit};
    }
    if ((link || hit) && pending) window.qaJumps.push(pending);
  }, true);
  let blank = false;
  function sample() {
    const visible = el => el.checkVisibility({opacityProperty:true,visibilityProperty:true}) &&
      el.getClientRects().length && el.getBoundingClientRect().height > 0;
    const silent = list('.chat-area:not([hidden])').some(area => visible(area) &&
      (area.dataset.activeTurn==='true' || Array.from(area.querySelectorAll('.stop-response')).some(visible)) &&
      !Array.from(area.querySelectorAll('.stream-thinking,[data-live-stream] .markdown')).some(el =>
        visible(el) && (el.matches('.stream-thinking') || el.innerText.trim() || el.querySelector('img,canvas,video'))));
    if (silent !== blank) {
      blank = silent;
      window.qaSilence(blank);
    }
    queued = false;
    if (pending) {
      const to = pending.kind === 'link' ? document.querySelector('.task-detail .task-code')?.textContent.trim()
        : document.querySelector('.search-message-highlight[data-message-id]')?.dataset.messageId;
      if (to) {
        pending.to = to;
        pending = null;
      }
    }
    const state = {
      messages: list('[data-message-id]').map(x => x.dataset.messageId),
      tabs: flags('.runtime-tabs, .runtime-tabs [data-kind]'), workers: flags('.running-worker-row'),
      pais: flags('.sidebar-pai-main'),
      unread: flags('.unread,.red-dot,[data-unread], [data-status="attention"], [data-status="complete-unread"], .sidebar-status-slot[aria-description]')
    };
    const key = JSON.stringify(state);
    if (key !== last) {
      window.qaFrames.push({at: Date.now()/1000, ...state});
      last = key;
    }
  }
  window.qaResample = () => { blank = false; sample(); };
  new MutationObserver(() => {
    if (!queued) requestAnimationFrame(sample);
    queued = true;
  }).observe(document, {subtree:true, childList:true, characterData:true, attributes:true});
}

function project(frame) {
  const state = {messages:frame.messages.map(hash)};
  for (const key of ['tabs','workers','unread','pais']) {
    state[key] = frame[key].length;
    state[key+'Hash'] = hash(JSON.stringify(frame[key]));
  }
  return state;
}

// Keep layout and status positions, not glyphs, media or avatars.
const style = `*,*::before,*::after {color:transparent!important;-webkit-text-fill-color:transparent!important;
  text-shadow:none!important;background-image:none!important;caret-color:transparent!important}
  img,svg,canvas,video,iframe,object,embed,input,textarea,select {visibility:hidden!important}
  [data-message-id],.runtime-tabs,.running-worker-row {outline:2px solid #89a!important}
  .unread,.red-dot,[data-status=attention],[data-status=complete-unread]{outline:3px solid #d66!important}`;

async function run() {
  const lines = createInterface({input:process.stdin})[Symbol.asyncIterator]();
  const {origin, mobile, offline, owner, readySelector} = JSON.parse((await lines.next()).value);
  const args = ['--disable-background-networking'];
  if (offline) args.push('--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1');
  const browser = await chromium.launch({channel:'chrome', headless:offline, args});
  try {
    const context = await browser.newContext({serviceWorkers:'block', acceptDownloads:false,
      viewport:mobile ? {width:390,height:844} : {width:1280,height:800}});
    const page = await context.newPage();
    await page.addInitScript(install);
    const cdp = await context.newCDPSession(page);
    await cdp.send('Network.enable');
    await cdp.send('Network.setCacheDisabled',{cacheDisabled:true});
    const stops = [];
    let verified = offline;
    page.on('response', async res => {
      const url = new URL(res.url());
      if (url.origin !== origin) return;
      if (!offline && url.pathname === '/api/me' && res.ok()) {
        const me = await res.json().catch(()=>null);
        verified = me?.user_id === owner;
        if (!verified) await page.close();
        else await page.evaluate(()=>window.qaResample?.()).catch(()=>{});
      }
      if (/\/workers\/cancel$/.test(url.pathname) && res.request().method() === 'POST') {
        stops.push({at:Date.now()/1000, status:res.status(), ids:res.request().postDataJSON().activities.map(hash)});
      }
    });
    const shot = async () => (await page.screenshot({style})).toString('base64');
    let pending, first;
    page.on('framenavigated', frame=>{
      if (frame===page.mainFrame()) {
        clearTimeout(pending?.timer);
        pending=undefined;
      }
    });
    await page.exposeBinding('qaSilence', ({frame}, silent) => {
      if (!verified || frame!==page.mainFrame() || new URL(frame.url()).origin!==origin) return;
      if (!silent) {
        clearTimeout(pending?.timer);
        pending=undefined;
      } else if (!pending && !first) {
        const at=Date.now();
        // Capture the onset; the DOM may already have recovered at compare time.
        const image=shot().catch(()=>null);
        pending={timer:setTimeout(()=>{first={at:at/1000,ms:Date.now()-at,image};},2001)};
      }
    });
    await page.goto(origin, {waitUntil:'domcontentloaded'});
    const ready = async () => {
      await page.locator('[data-message-id], .workspace, .sidebar-session-row, .context-sidebar, .chat-page').first().waitFor({timeout:10000});
      await page.waitForFunction(()=>window.qaFrames?.length);
    };
    if (readySelector) {
      await page.locator(readySelector).first().waitFor();
      await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    }
    send('ready');
    for await (const command of lines) {
      if (command !== 'compare') break;
      await ready();
      if (!verified || new URL(page.url()).origin !== origin) throw Error();
      const trace = await page.evaluate(()=>window.qaFrames);
      const frames = trace.map(f=>({at:f.at,...project(f)}));
      const {at, ...before} = frames.at(-1);
      const jumps = (await page.evaluate(()=>window.qaJumps))
        .filter(j=>['link','search_zh','search_en'].includes(j.kind))
        .map(({kind,from,to})=>({kind, from:from && hash(from), to:to && hash(to)}));
      const live = await shot();
      clearTimeout(pending?.timer);
      pending=undefined;
      const blank=first && {at:first.at,ms:first.ms};
      const blankShot=await first?.image;
      if (blank && !blankShot) throw Error();
      first=undefined;
      await page.reload({waitUntil:'domcontentloaded'});
      await ready();
      const target = trace.at(-1);
      delete target.at;
      const wait = timeout => page.waitForFunction(expected=>{
        const {at, ...state} = window.qaFrames.at(-1);
        return JSON.stringify(state)===JSON.stringify(expected);
      },target,{timeout}).then(()=>true,()=>false);
      const slow = !await wait(offline ? 250 : 2000);
      const aligned = !slow || (!offline && await wait(8000));
      const after = project(await page.evaluate(()=>window.qaFrames.at(-1)));
      send({frames, jumps, before, after, live, blank, blankShot, cold:await shot(), slow, aligned, stops:stops.splice(0)});
    }
  } finally { await browser.close(); }
}
run().catch(()=>{ process.exitCode = 1; process.stdin.destroy(); });
