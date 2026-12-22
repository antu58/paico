// Run against the production remote bundle using real Chrome and synthetic API
// responses. This checks client behavior, not a live model or connector.
module.exports = async (page) => {
 const origin='http://127.0.0.1:52150',url=origin+'/skiff/',out=process.env.SKIFF_QA_DIR;
 const assert=(condition,message)=>{if(!condition)throw Error(message);};
 const context=page.context(),results=[],errors=[];let fixture,requests,seq=0,previewFail;
 const timestamp=()=>new Date().toISOString();
 const attachment={id:'attachment-a',filename:'notes.txt',mime_type:'text/plain',size_bytes:12,kind:'file',content_url:'/api/v1/attachments/attachment-a/content'};
 const image={id:'image-a',filename:'screen.png',mime_type:'image/png',size_bytes:68,kind:'image',content_url:'/api/v1/attachments/image-a/content'};
 function reset(){const ts=timestamp();return {nodes:[{node_id:'fixture-host',name:'Server',device_type:"server",online:true,supports_agents:true,storage_used_bytes:12,storage_quota_bytes:5368709120,agents:[{id:'codex',engine:'codex',name:'Codex',enabled:true,ready:true}]},{node_id:'desktop',name:'桌面设备',device_type:'desktop',online:false,supports_agents:true,agents:[{id:'agy',engine:'agy',enabled:true,ready:false,runnable:false,reason:'执行适配器未就绪'}]}],bots:[{id:'bot',name:'开发派派',kind:'project',avatar:'mascot:H1',summary:'开发与协作',skill_ids:['skill'],project_relations:[]}],projects:[{id:'project',code:'P-001',name:'共享子项目',description:'共享项目',group_id:'group',bot_ids:[],node_ids:[]}],groups:[{id:'group',code:'PG-001',name:'共享项目组',description:'',direct_bot_ids:['bot'],project_ids:['project']}],items:[],workers:[],skills:[{id:'skill',name:'项目技能',description:'协作',version:'1',source_type:'manual',source_ref:'',content:'# 原正文',recommended_roles:['developer'],tags:[],builtin:false}],sessions:[{id:'session',bot_id:'bot',title:'审计会话',status:'idle',has_unread:false,unread_count:0,needs_you:true,updated_at:ts,last_message_at:ts,last_message_preview:'请改选设备',draft_attachments:[],worker_ids:[],workers:[],messages:[{id:'old-card',role:'assistant',content:'之前的任务',created_at:ts,workers:[{id:'old-worker',status:'succeeded',summary:'完成摘要：文档已更新'}],worker_ids:['old-worker']},{id:'img-message',role:'user',content:'历史附件',created_at:ts,attachments:[image]},{id:'route-card',role:'assistant',content:'原设备离线，请选择其他设备。',created_at:ts,execution_route:{status:'node_offline',node_id:'desktop',node_name:'桌面设备',message:'原设备离线',options:[{id:'fixture-host',name:'派派引擎',online:true,engines:['codex'],recommended:true}]}}]}]};}
 const session=()=>fixture.sessions[0];
 await context.route('**/api/**',async route=>{const req=route.request(),path=new URL(req.url()).pathname,method=req.method(),auth=req.headers().authorization,body=method==='GET'||method==='DELETE'?undefined:req.postDataJSON();
  if(path==='/api/me')return route.fulfill({json:{subject:auth==='Bearer fixture-b'?'account-b':'account-a',user_id:auth==='Bearer fixture-b'?'account-b':'account-a'}});
  if(path==='/api/v1/workspace'){if(auth==='Bearer fixture-b')return route.fulfill({json:{...fixture,bots:[{...fixture.bots[0],name:'另一派派'}],sessions:[],projects:[],groups:[],connectors:[],workers:[],skills:[]}});return route.fulfill({json:fixture});}
  if(path==='/api/v1/bot-avatars')return route.fulfill({json:[]});
  if(path==='/api/v1/attachments/image-a/content')return route.fulfill({contentType:'image/png',body:previewFail?Buffer.from('not a png'):Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+j+AcAAAAASUVORK5CYII=','base64')});
  if(path==='/api/v1/sessions/session/execution'){
   requests.push({path,body});assert(body.confirm===true&&body.node_id==='fixture-host'&&!('engine' in body),'wrong execution payload');
   session().messages.find(m=>m.id==='route-card').card_status='confirmed';session().needs_you=false;session().status='running';
   const worker={id:'new-worker',status:'running',summary:'正在执行'};session().worker_ids=['new-worker'];session().workers=[worker];session().messages.push({id:'worker-card',role:'assistant',content:'已提交任务',created_at:timestamp(),worker_ids:['new-worker'],workers:[worker]});return route.fulfill({status:202,json:{text:'已提交任务'}});
  }
  if(path==='/api/v1/bots/bot/chat'){
   requests.push({path,body});assert(body.execute===false&&body.attachment_ids[0]===attachment.id,'attachment dispatch not mutually exclusive');
   session().draft_attachments=[];session().messages.push({id:'failed-turn',role:'user',content:body.message,created_at:timestamp(),status:'failed',error:'回复失败，请重试',attachments:[attachment]});return route.fulfill({status:503,json:{error:'模型临时不可用',message_id:'failed-turn'}});
  }
  if(path==='/api/v1/sessions/session/retry'){requests.push({path,body});assert(body.message_id==='failed-turn','retry did not reuse original message');session().messages.find(m=>m.id==='failed-turn').status='sent';session().messages.push({id:'reply',role:'assistant',content:'原消息重试完成',created_at:timestamp()});return route.fulfill({json:{text:'原消息重试完成'}});}
  if(path==='/api/v1/attachments/attachment-a'&&method==='DELETE'){session().draft_attachments=[];return route.fulfill({status:204});}
  if(path==='/api/v1/sessions/session/read')return route.fulfill({status:204});
  return route.fulfill({json:[]});
 });
 await context.route('**/notifications/stream',route=>route.fulfill({contentType:'text/event-stream',body:'event: ready\ndata: {}\n\nevent: worker.updated\ndata: '+JSON.stringify({event_id:String(++seq),type:'worker.updated',user_id:route.request().headers().authorization==='Bearer fixture-b'?'account-b':'account-a',resource_type:'worker',resource_id:'new-worker',occurred_at:timestamp(),payload:{}})+'\n\n'}));
 page.on('console',m=>{if(m.type()==='error'&&!m.text().includes('503 (Service Unavailable)'))errors.push(m.text());});page.on('pageerror',e=>errors.push(e.message));
 const btn=(name,scope=page)=>scope.getByRole('button',{name,exact:true}),main=()=>page.locator('.main-area');
 const closeDrawer=async()=>{if(await page.locator('dialog.drawer[open]').count())await page.keyboard.press('Escape');};
 const openResource=async (name,item)=>{await closeDrawer();const mobile=await page.evaluate(()=>innerWidth<768);if(mobile){if(name==='设备')await btn(name,page.locator('.mobile-nav')).click();else {await btn('我的',page.locator('.mobile-nav')).click();await btn(name,main()).click();}}else await btn(name,page.locator('.rail')).click();if(item)await page.locator('.context-sidebar').getByRole('button',{name:new RegExp(item)}).first().click();await closeDrawer();};
 const shot=async (name,theme,width)=>{assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'horizontal overflow');const dialog=page.locator('dialog[open]').last();if(await dialog.count()){const b=await dialog.boundingBox(),h=await page.evaluate(()=>innerHeight);assert(b.x>=-1&&b.y>=-1&&b.x+b.width<=width+1&&b.y+b.height<=h+1,'dialog out of bounds '+name);}await page.screenshot({path:`${out}/${theme}-${width}-${name}.png`});};
 page.setDefaultTimeout(8000);
 for(const theme of ['dark','light'])for(const [width,height] of [[1440,920],[810,1080],[390,844]]){
  fixture=reset();requests=[];previewFail=true;await page.setViewportSize({width,height});
  // First install the synthetic login before application startup.
  await page.goto(url+'icon.svg');await page.evaluate(({theme,origin})=>{localStorage.clear();sessionStorage.clear();localStorage.setItem('skiff.theme',theme);localStorage.setItem('skiff.language','zh');localStorage.setItem('skiff.auth.session',JSON.stringify({token:'fixture-a',email:'fixture-a@test',name:'测试用户',expiresAt:Date.now()+3600000,gateway:origin,clientId:'skiff-local-cli',loginId:'login-a'}));},{theme,origin});
  await page.goto(url);await page.locator('.composer').waitFor();await page.getByText('完成摘要：文档已更新',{exact:true}).waitFor();await btn('重试图片 screen.png').waitFor();await shot('offline-worker',theme,width);
  previewFail=false;await btn('重试图片 screen.png').click();await page.waitForFunction(()=>document.querySelector('.user-message img')?.naturalWidth>0);
  await page.getByLabel('派派引擎',{exact:false}).last().check();await btn('确认提交任务').click();await page.getByText('执行中',{exact:true}).waitFor();await shot('worker-running',theme,width);
  session().status='idle';session().workers[0].status='succeeded';session().workers[0].summary='完成摘要：本次任务成功';await page.getByText('完成摘要：本次任务成功',{exact:true}).waitFor();
  session().draft_attachments=[attachment];await page.reload();await page.locator('.draft-attachments').getByText('notes.txt').waitFor();assert(!/普通对话|准备执行任务/.test(await page.locator('.composer').innerText()),'manual execute mode remains');await shot('server-draft',theme,width);
  await page.getByRole('textbox',{name:'消息输入框'}).fill('带附件的原消息');await btn('发送消息').click();await btn('重试原消息').waitFor();assert(await page.getByRole('textbox',{name:'消息输入框'}).inputValue()==='','failed turn duplicated in input');assert(await page.locator('.draft-attachments').count()===0,'bound draft still present');await shot('failed-turn',theme,width);await btn('重试原消息').click();await page.getByText('原消息重试完成',{exact:true}).waitFor();assert(requests.filter(r=>r.path.endsWith('/chat')).length===1,'duplicate original send');
  await openResource('技能','项目技能');const textarea=main().getByRole('textbox',{name:'技能正文'});await textarea.fill('保留这份正文');await btn('链接导入',main()).click();await main().getByRole('textbox',{name:'来源链接'}).fill('https://example.test/skill');assert(await textarea.count()===0,'both skill modes visible');await shot('skill-link',theme,width);await btn('正文编辑',main()).click();assert(await textarea.inputValue()==='保留这份正文','skill content silently cleared');await shot('skill-body',theme,width);
  await openResource('设备','桌面设备');await main().getByText('设备离线',{exact:true}).first().waitFor();if(width<768)assert(await page.locator('.mobile-nav button.active').count()===1,'dual mobile selection');await shot('node',theme,width);
  const second=await context.newPage();await second.goto(url+'icon.svg');await second.evaluate(({origin})=>localStorage.setItem('skiff.auth.session',JSON.stringify({token:'fixture-b',name:'另一用户',email:'b@test',expiresAt:Date.now()+3600000,gateway:origin,clientId:'skiff-local-cli',loginId:'login-b'})),{origin});await page.getByText('另一派派',{exact:true}).first().waitFor();await second.close();assert(await page.getByText('开发派派',{exact:true}).count()===0,'old identity still visible');
  assert(errors.length===0,'console errors: '+errors.join(' | '));results.push(`PASS ${theme} ${width}×${height}: Worker SSE, alternative device, image retry, server drafts, retry original, skill mode, navigation and identity`);
 }
 return results.join('\n');
}
