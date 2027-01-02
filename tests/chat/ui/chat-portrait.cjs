const assert=require('node:assert/strict');

// Count submitted frames, not scheduled callbacks, screenshots or pixel deltas.
async function measure(page,ms){
  return page.evaluate(async ms=>{
    const before=window.portraitFrames,start=performance.now();
    await new Promise(resolve=>setTimeout(resolve,ms));
    return [window.portraitFrames-before,Math.round(performance.now()-start)];
  },ms);
}

exports.instrument=async page=>page.addInitScript(()=>{
  window.portraitFrames=0;
  const clear=WebGLRenderingContext.prototype.clear,upload=WebGLRenderingContext.prototype.uniform4fv;
  // The default photo is the E-camera bind pose. Check joint transforms sent
  // to the GPU, not a mode label, a timeout or sampled image colors.
  WebGLRenderingContext.prototype.uniform4fv=function(location,data){
    if(this.canvas.closest('.pai-motion')){
      window.bell??=Array.from(data.subarray(0,12));
      for(let i=0;window.bindPose && i<data.length;i++)if(Math.abs(data[i]-window.bell[i%12])>1e-6)window.bindPose=false;
    }
    return upload.apply(this,arguments);
  };
  WebGLRenderingContext.prototype.clear=function(mask){
    if(this.canvas.closest('.pai-motion')){window.portraitFrames++;window.bindPose=true;window.bell=null;}
    return clear.call(this,mask);
  };
});

exports.verifyRest=async function(page,original,yaw=-33){
  await page.locator('.chat-signal').waitFor();
  await page.locator('.pai-motion canvas:not([data-motion])').waitFor();
  await page.waitForFunction(()=>window.bell && window.bindPose);
  const m=await page.evaluate(()=>window.bell);
  const delta=(yaw+33)*Math.PI/180;
  assert(Math.abs(m[0]-Math.cos(delta))<1e-6 && Math.abs(m[2]+Math.sin(delta)*Math.cos(16*Math.PI/180))<1e-6);
  const stats=await measure(page,720);
  console.log('device-only frames/ms',stats);
  assert.equal(stats[0],0);
  assert(await original.evaluate(el=>el.isConnected && !el.getContext('webgl').isContextLost()));
};

exports.recover=async function(page,original,whileLost){
  const handle=await original.evaluateHandle(canvas=>{
    const ext=canvas.getContext('webgl').getExtension('WEBGL_lose_context');
    const state={canvas,ext,lost:false,restored:false};
    canvas.addEventListener('webglcontextlost',e=>{state.lost=true;state.canceled=e.defaultPrevented;},{once:true});
    canvas.addEventListener('webglcontextrestored',()=>{state.restored=true;},{once:true});
    ext.loseContext();
    return state;
  });
  const fallback=page.locator('.chat-avatar-entry img'),hub=page.locator('dialog.chat-hub[open]');
  await fallback.waitFor();
  await whileLost();
  await page.locator('.chat-avatar-entry').click();
  await hub.locator('[data-kind=device]').waitFor();
  const result=await handle.evaluate(s=>{
    s.ext.restoreContext();
    return {lost:s.lost,canceled:s.canceled,mounted:s.canvas.isConnected};
  });
  const restored=await page.waitForFunction(s=>s.restored,handle).then(()=>true,()=>false);
  console.log('WebGL recovery',{...result,restored});
  assert.deepEqual(result,{lost:true,canceled:true,mounted:true});
  assert(restored);
  assert.equal((await measure(page,200))[0],0);
  await page.keyboard.press('Escape');
  await hub.waitFor({state:'detached'});
  await fallback.waitFor({state:'detached'});
  assert(await original.evaluate(el=>el.isConnected && !el.getContext('webgl').isContextLost()));
  await handle.dispose();
};

async function checkTop(page,mobile,view,pill,shot){
  const avatar=page.locator('.chat-avatar-entry'),hub=page.locator('dialog.chat-hub[open]');
  const hit=(x,y)=>mobile?page.touchscreen.tap(x,y):page.mouse.click(x,y);
  const rect=el=>el.getBoundingClientRect();
  const under=(el,[x,y])=>el.contains(document.elementFromPoint(x,y));
  const close=async()=>{
    await hub.locator('[data-kind=device]').waitFor();
    await page.keyboard.press('Escape');
    await hub.waitFor({state:'detached'});
  };
  const client=mobile && await page.context().newCDPSession(page);
  const scroll=async(x,y,dy,speed=100)=>{
    const before=await view.evaluate(el=>el.scrollTop);
    if(mobile){
      await client.send('Input.synthesizeScrollGesture',{x,y,yDistance:-dy,speed,gestureSourceType:'touch',preventFling:true});
    }else{
      await page.mouse.move(x,y);
      await page.mouse.wheel(0,dy);
    }
    await page.waitForFunction(top=>document.querySelector('.chat-scroll').scrollTop>top,before);
    assert.equal(await hub.count(),0);
  };
  await view.evaluate(el=>el.scrollTop=0);
  const a=await avatar.evaluate(rect),p=await pill.evaluate(rect);
  assert(a.width>=54 && a.height>=54 && a.bottom<=p.top);
  assert(p.width>=44 && p.height>=(mobile?44:24));
  const date=view.locator('.chat-inner > .date-rule:first-child span');
  const trace=await page.evaluateHandle(()=>{
    const events=[],abort=new AbortController();
    for(const type of ['pointerdown','pointerup','pointercancel','click'])document.addEventListener(type,e=>{
      const target=e.target.closest('button')?.className || e.target.tagName;
      events.push([type,e.pointerType,e.pointerId,e.clientX,e.clientY,target]);
    },{capture:true,signal:abort.signal});
    return stop=>{if(stop)abort.abort();return events.splice(0);};
  });
  // A locator click would wait for occlusion to end. Check the original
  // hit point separately from Chromium's adjusted event target and click.
  const probe=async(el,x,y)=>{
    assert(await el.evaluate(under,[x,y]));
    await trace.evaluate(read=>read());
    await hit(x,y);
    const events=await trace.evaluate(read=>read());
    const [[type,pointer,,downX,downY]]=events;
    assert.equal(type,'pointerdown');
    assert.equal(pointer,mobile?'touch':'mouse');
    assert(Math.abs(downX-x)<1 && Math.abs(downY-y)<1);
    assert.equal(events.at(-1)[0],'click');
    return events;
  };
  const opened=[];
  for(const offset of [0,6]){
    if(offset){
      const x=p.right+28,y=p.y+p.height/2;
      assert(await view.evaluate(under,[x,y]));
      await hit(x,y);
      assert.equal(await hub.count(),0);
      // Send the short drag in one step: rounding several deltas can land at 5 or 7px.
      await scroll(x,y,offset,10000);
    }
    assert.equal(await view.evaluate(el=>el.scrollTop),offset);
    assert.deepEqual(await pill.evaluate(rect),p);
    const d=await date.evaluate(rect),x=d.x+d.width/2;
    assert(d.top>=p.bottom && d.bottom<=(await view.locator('#message-plan0').evaluate(rect)).top);
    for(const focus of [false,true]){
      for(const y of [d.top+1,d.y+d.height/2,d.bottom-1]){
        if(focus){
          // Tap just inside the full button, not the painted capsule.
          await hit(p.x+p.width/2,p.bottom-1);
          await close();
          const edge=await pill.evaluate(el=>{
            if(!el.matches(':focus-visible'))return null;
            const css=getComputedStyle(el);
            return el.getBoundingClientRect().bottom+parseFloat(css.outlineWidth)+parseFloat(css.outlineOffset);
          });
          assert(edge>p.bottom);
          if(!offset){
            assert(d.top>=edge);
            if(y===d.top+1)await shot('anchor-focus');
          }
        }else await pill.blur();
        const events=await probe(date,x,y);
        const count=await hub.count();
        console.log('date hit',JSON.stringify({offset,focus,x,y,buttonBottom:p.bottom,events,opened:count}));
        if(count){opened.push({offset,focus,y});await close();}
      }
    }
  }
  assert.deepEqual(opened,[]);
  for(const box of [a,p]){
    await view.evaluate(el=>el.scrollTop=0);
    const y=box.y+box.height/2;
    console.log('side hit',JSON.stringify(await probe(view,box.right+6,y)));
    assert.equal(await hub.count(),0);
    await scroll(box.right+28,y,24);
    await hit(box.x+box.width/2,box.bottom-1);
    await close();
    assert(await (box===a?avatar:pill).evaluate(el=>el===document.activeElement));
    await scroll(box.right+6,y,24);
  }
  if(mobile){
    await view.evaluate(el=>el.scrollTop=0);
    await trace.evaluate(read=>read());
    await client.send('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{x:p.right+6,y:p.y+p.height/2}]});
    await client.send('Input.dispatchTouchEvent',{type:'touchCancel',touchPoints:[]});
    const events=await trace.evaluate(read=>read());
    assert.equal(events.at(-1)[0],'pointercancel');
    console.log('cancel',JSON.stringify(events));
  }
  // Assistive activation has no preceding pointer sequence of its own.
  await page.getByRole('button',{name:/^(进行中|In progress)$/}).evaluate(el=>el.click());await close();
  await pill.press('Enter');await close();
  await avatar.press('Space');await close();

  const file=view.locator('#message-plan12 .attachment-file'),preview=page.locator('dialog.preview-surface');
  for(const box of [a,p]){
    const y=box.y+box.height/2;
    await file.evaluate((el,y)=>{
      const r=el.getBoundingClientRect();
      el.closest('.chat-scroll').scrollTop+=r.y+r.height/2-y;
    },y);
    const b=await file.evaluate(rect);
    const x=mobile?box.left-6:b.x+b.width/2;
    const top=await view.evaluate(el=>el.scrollTop);
    console.log('file hit',JSON.stringify(await probe(file,x,y)));
    await preview.locator('pre').filter({hasText:'notes'}).waitFor();
    assert.equal(await hub.count(),0);
    await page.keyboard.press('Escape');
    await preview.waitFor({state:'detached'});
    assert.equal(await view.evaluate(el=>el.scrollTop),top);
    await scroll(x,y,24);
    assert.equal(await preview.count(),0);
  }
  if(mobile)await client.detach();
  await trace.evaluate(read=>read(true));
  await trace.dispose();
}

exports.verifyAnchor=async function({page,mobile,main,topics,workers,reconnect,emit,pai,now,name,shot}){
  const bot=pai.id;
  const view=page.locator('.chat-scroll'),pill=page.locator('.chat-signal');
  const worker={id:'visit',bot_id:bot,session_id:main.id,task:'Review',engine:'codex',node_id:'mac',updated_at:now,status:'running'};
  topics[0].runtime_activity={running:true,active_turn:false,running_workers:0,active_collaborations:1,pending_receipts:0,queued_messages:0};
  const busy=async value=>{
    if(value)workers.push(worker);else workers.pop();
    await reconnect();
    await pill.waitFor({state:value?'visible':'detached'});
    await page.evaluate(async()=>{await document.fonts.ready;await new Promise(requestAnimationFrame);await new Promise(requestAnimationFrame);});
  };
  await page.emulateMedia({reducedMotion:'no-preference'});
  await view.locator('#message-plan24').waitFor();
  await busy(true);
  await page.locator('canvas[data-motion="work"]').waitFor();
  await checkTop(page,mobile,view,pill,shot);
  // A fixed scrollTop can still move the message. Track the same row every frame.
  for(const [index,offset] of [[8],[24],[0,6],[0,2],[0,1],[0,0]]){
    const sample=await view.evaluateHandle(async(el,{index,offset})=>{
      const row=el.querySelector('#message-plan'+index),input=document.querySelector('.composer textarea');
      const y=()=>row.getBoundingClientRect().top;
      el.scrollTop=index===0?offset:index===24?el.scrollHeight:el.scrollTop+y()-innerHeight/3;
      await new Promise(requestAnimationFrame);
      const start=y(),field=input.getBoundingClientRect().top;
      let id,drift=0;
      function tick(){
        drift=Math.max(drift,Math.abs(y()-start),Math.abs(input.getBoundingClientRect().top-field));
        id=requestAnimationFrame(tick);
      }
      tick();
      return stop=>{
        if(stop)cancelAnimationFrame(id);
        const head=document.querySelector('.compact-chat-heading'),date=el.querySelector('.date-rule');
        const control=head.querySelector('.chat-signal') || head;
        return {start,end:y(),drift,field,top:el.scrollTop,gap:el.scrollHeight-el.clientHeight-el.scrollTop,
          clear:date.getBoundingClientRect().top-control.getBoundingClientRect().bottom,height:head.offsetHeight};
      };
    },{index,offset});
    if(offset===0)await shot("anchor-first");
    for(const show of [false,true,false,true]){
      await busy(show);
      const result=await sample.evaluate(read=>read(false));
      assert(result.start>0 && result.start<result.field && result.start===result.end && result.drift===0,JSON.stringify({name,index,show,...result}));
      if(index===24)assert(Math.abs(result.gap)<1);
      if(index===0)assert(result.top===offset && result.clear>=0);
      if(!show)assert.equal(result.height,54);
    }
    console.log(name,'anchor',index,await sample.evaluate(read=>read(true)));
    await sample.dispose();
  }
  const send=(kind,seq,delta)=>emit('chat.stream.'+kind,main.id,{session_id:main.id,bot_id:bot,turn_id:'flow',seq,delta});
  await view.evaluate(el=>el.scrollTop=el.scrollHeight);
  send('start',0);send('delta',1,'第一段');
  const live=view.locator('[data-live-stream]');
  await live.filter({hasText:'第一段'}).waitFor();
  const ninth=view.locator('#message-plan8');
  await ninth.evaluate(el=>el.scrollIntoView({block:'center'}));
  const box=await ninth.boundingBox();
  await page.mouse.move(box.x+box.width/2,box.y+10);
  await page.mouse.wheel(0,-90);
  await page.waitForFunction(y=>document.querySelector('#message-plan8').getBoundingClientRect().y>y,box.y);
  const before=(await ninth.boundingBox()).y;
  send('delta',2,'\n\n第二段'.repeat(20));
  await live.filter({hasText:'第二段'}).waitFor();
  assert.equal((await ninth.boundingBox()).y,before);
  await busy(false);
  assert.equal((await ninth.boundingBox()).y,before);
  // A missing model must not reserve a row or intercept the transcript below the portrait.
  for(const online of [false,true]){
    Object.assign(pai,{online,availability:online?'ready':'model_unavailable'});
    await reconnect();
    await page.locator('.chat-heading .sr-only').filter({hasText:online?/^(在线|Online)$/:/^(暂不可用|Unavailable)$/}).waitFor({state:'attached'});
    assert.equal(await page.locator('.chat-area > .host-issue').count(),0);
    assert(await view.evaluate(el=>{
      const r=document.querySelector('.chat-avatar-entry').getBoundingClientRect();
      return el.contains(document.elementFromPoint(r.x+r.width/2,r.bottom+8));
    }));
    assert.equal((await ninth.boundingBox()).y,before);
  }
};

exports.verify=async function({page,browser,mobile,app,main,topics,workers,reconnect,shot,tap,bot,now,name,selectChat}){
  const loc=s=>page.locator(s),avatar=loc('.chat-avatar-entry'),signal=loc('.chat-signal');
  const canvas=avatar.locator('canvas'),hub=loc('dialog.chat-hub[open]'),scroll=loc('.chat-scroll');
  const choose=i=>hub.getByRole('tab').nth(i);
  const runtime={running:true,active_turn:true,running_workers:0,active_collaborations:0,pending_receipts:0,queued_messages:0};
  if(app){
    // Disable Playwright's default focus emulation before sampling exposure.
    const cdp=await page.context().newCDPSession(page);
    await cdp.send("Emulation.setFocusEmulationEnabled",{enabled:false});
  }else await page.bringToFront();
  await page.emulateMedia({reducedMotion:'no-preference'});
  await page.waitForFunction(()=>window.portraitFrames>1);
  const original=await canvas.elementHandle();
  assert.equal(await signal.count(),0);
  assert.equal(await avatar.evaluate(el=>el.offsetHeight),54);
  if(app){
    assert.deepEqual(await avatar.evaluate(el=>{
      const bar=document.querySelector('.workspace-titlebar');
      const region=(node,pseudo)=>getComputedStyle(node,pseudo).getPropertyValue('-webkit-app-region');
      return [region(bar),region(bar,'::after'),region(el)];
    }),['drag','no-drag','no-drag']);
  }
  await avatar.focus();await page.keyboard.press('Enter');
  await choose(0).waitFor();
  assert.equal(await choose(0).getAttribute('aria-selected'),'true');
  await choose(0).focus();await page.keyboard.press('End');
  assert.equal(await choose(2).getAttribute('aria-selected'),'true');
  await page.keyboard.press('Escape');await hub.waitFor({state:'hidden'});
  assert(await avatar.evaluate(el=>document.activeElement===el));
  await measure(page,850); // exclude the swim-in
  const idle=await measure(page,2000);
  if(mobile){
    await measure(page,67000);
    const asleep=await measure(page,900);
    console.log(name,"post-nap frames/ms",asleep);
    assert.equal(asleep[0],0);
  }
  topics[0].runtime_activity=runtime;
  await reconnect();await loc('canvas[data-motion="ponder"]').waitFor();
  const thinking=await measure(page,2000);
  await shot('ponder');
  topics[1].runtime_activity={...runtime,active_turn:false,active_collaborations:1};
  workers.push({id:'visit',bot_id:bot,session_id:main.id,task:'Review',engine:'codex',node_id:'mac',updated_at:now,status:'running'});
  await reconnect();await loc('canvas[data-motion="work"]').waitFor();await signal.waitFor();
  const working=await measure(page,2000);
  assert(idle[0] && thinking[0] && working[0]);
  assert(await original.evaluate(el=>el.isConnected && !el.getContext('webgl').getError()));
  const layout=await signal.evaluate(el=>{
    const box=el.firstElementChild.getBoundingClientRect(),edge=document.querySelector('.chat-top-edge');
    const pane=document.querySelector('.chat-scroll'),r=el.getBoundingClientRect();
    return {delta:edge.getBoundingClientRect().bottom-(box.top+box.bottom)/2,
      through:pane.contains(document.elementFromPoint(r.right+10,r.y+5)),
      layers:new Set([...edge.children].filter(i=>getComputedStyle(i).maskImage.includes('gradient')).map(i=>getComputedStyle(i).backdropFilter)).size};
  });
  assert(layout.through && layout.layers>=3);
  assert(Math.abs(layout.delta-6)<=1,JSON.stringify(layout));
  await scroll.evaluate(el=>el.scrollTop=(el.scrollHeight-el.clientHeight)/2);
  await shot('work');
  const box=await avatar.boundingBox(),x=box.x+box.width/2,y=box.y+box.height/2;
  const client=mobile && await browser.newCDPSession(page);
  const drag=async(dx,dy)=>{
    const touch=(type,x,y)=>client.send('Input.dispatchTouchEvent',{type,touchPoints:type==='touchEnd'?[]:[{x,y}]});
    if(mobile){await touch('touchStart',x,y);await touch('touchMove',x+dx,y+dy);}
    else {await page.mouse.move(x,y);await page.mouse.down();await page.mouse.move(x+dx,y+dy,{steps:9});}
    if(dx){
      const n=await page.evaluate(()=>window.portraitFrames);
      await page.waitForFunction(n=>window.portraitFrames>n+5,n);
      await shot('turned');
    }
    if(mobile)await touch('touchEnd');else await page.mouse.up();
  };
  await drag(115,0);
  const before=await scroll.evaluate(el=>el.scrollTop);
  await drag(0,90);
  if(mobile)await client.detach();
  await page.waitForFunction(before=>document.querySelector('.chat-scroll').scrollTop<before,before);
  assert.equal(await hub.count(),0);
  for(const control of [signal,avatar]){
    await tap(control);await choose(1).waitFor();
    assert.equal(await choose(1).getAttribute('aria-selected'),'true');
    assert.equal(await hub.locator('[data-kind=device]').count(),1);
    assert.equal((await measure(page,240))[0],0);
    if(control===avatar)await shot('busy');
    await hub.locator('header button').click();await hub.waitFor({state:'hidden'});
  }
  await selectChat(1);await selectChat(0);
  assert(await original.evaluate(el=>el.isConnected));
  // Reject a zero from onboarding, a dialog, a missing canvas or inactive work.
  const workingCanvas=async()=>assert(await original.evaluate(el=>el.isConnected && !el.hidden &&
    el.dataset.motion==="work" && !document.querySelector("dialog[open]") && !document.documentElement.dataset.modalOpen));
  await workingCanvas();
  assert((await measure(page,250))[0]>0);
  const windowHandle=app && await browser.browserWindow(page);
  if(app)await windowHandle.evaluate(w=>w.hide());
  else await page.evaluate(()=>document.querySelector('.chat-heading').style.display='none');
  if(app)assert(await windowHandle.evaluate(w=>!w.isVisible()));
  else await page.waitForFunction(()=>!document.querySelector('.chat-heading').offsetWidth);
  await measure(page,150);
  const hidden=await measure(page,600);
  if(app)assert(!await page.evaluate(()=>document.hasFocus()));
  await workingCanvas();
  assert.equal(hidden[0],0);
  if(app)await windowHandle.evaluate(w=>w.showInactive());
  else await page.evaluate(()=>document.querySelector('.chat-heading').style.removeProperty('display'));
  const resumed=await measure(page,850);
  await workingCanvas();
  assert(resumed[0]>0);
  console.log(name,'WebGL frames/ms',{idle,thinking,working,hidden,resumed,layout});
  workers.length=0;delete topics[0].runtime_activity;delete topics[1].runtime_activity;
  await reconnect();await signal.waitFor({state:'hidden'});
  const stage=await canvas.boundingBox();
  const checkPhoto=async()=>{
    const image=avatar.locator('img');
    await image.waitFor();
    const photo=await image.boundingBox(),unit=stage.width/4.2;
    // This fixture's E photo has a narrower camera span and no live mesh offset.
    assert(Math.abs(photo.width-2.4729169819062413*unit)<.1);
    assert(Math.abs(photo.y+photo.height/2-(stage.y+stage.height/2-.084*unit))<.1);
  };
  await page.emulateMedia({reducedMotion:'reduce'});await canvas.waitFor({state:'detached'});
  await checkPhoto();
  assert.equal((await measure(page,200))[0],0);
  await tap(avatar);await choose(0).waitFor();await hub.locator('.topic-more').first().waitFor();await shot('chats');
  await page.keyboard.press('Escape');
  const beforeLoss=await page.evaluate(()=>window.portraitFrames);
  await page.emulateMedia({reducedMotion:'no-preference'});
  await page.waitForFunction(n=>window.portraitFrames>n,beforeLoss);
  await canvas.evaluate(c=>c.getContext('webgl').getExtension('WEBGL_lose_context').loseContext());
  await checkPhoto();
  await tap(avatar);await choose(0).waitFor();
  await page.keyboard.press('Escape');
};
