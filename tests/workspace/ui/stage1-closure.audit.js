// Exercise the local production Web client with synthetic responses. Live worker
// progress over SSE has its own device case in tests/chat/ui/reply.audit.cjs.
const assert=require("node:assert/strict");
const {complete:{body:base},offline:{body:offline}}=require("../../../packages/protocol/testdata/host-v1/http.json");
const cases=require("../../shared/browser.cjs").selectMatrix(
  ["image","route","draft","skill","node","account"],["light","dark"],[[1440,920],[810,1080],[390,844]]);
const bot=base.bots[0], host=base.nodes[0];
const file={id:"file",filename:"notes.txt",mime_type:"text/plain",size_bytes:12,kind:"file",content_url:"/api/v1/attachments/file/content"};
const icon=require("node:fs").readFileSync(require.resolve("../../../apps/web/public/favicon-32.png"));
const picture={...file,id:"image",kind:"image",filename:"screen.png",size_bytes:icon.length,mime_type:"image/png",content_url:"/api/v1/attachments/image/content"};

module.exports=async initial=>{
  const url=initial.url(),origin=new URL(url).origin,results=[];
  assert.equal(origin,new URL(process.env.SKIFF_QA_URL).origin,"preview origin changed");
  for(const [scene,theme,width,height] of cases){
    const ctx=await initial.context().browser().newContext({viewport:{width,height},locale:"zh-CN",colorScheme:theme,serviceWorkers:"block"});
    try{
      const tab=await ctx.newPage(), errors=[], sends=[], retries=[], decisions=[];
      tab.setDefaultTimeout(4200);
      tab.on("pageerror",e=>errors.push(e.message));
      tab.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
      const now=new Date().toISOString(), row=(id,role,content,more)=>({id,role,content,created_at:now,...more});
      const card=row("choice","assistant","原设备离线，请选择其他设备。",{execution_route:{
        task_id:"work",activity_id:"choice",status:"node_offline",node_id:"old",node_name:"桌面设备",
        options:[{id:host.node_id,name:host.name,online:true,recommended:true}]}});
      const messages=[row("previous","assistant","文档已更新")];
      if(scene==="image")messages.push(row("photo","user","历史附件",{attachments:[picture]}));
      if(scene==="route")messages.push(card);
      const chat={id:"session",bot_id:bot.id,is_main:true,user_id:"one",title:"审计会话",status:"idle",
        needs_you:scene==="route",updated_at:now,last_message_at:now,messages,draft_attachments:scene==="draft"?[file]:[]};
      const newChat={...chat,id:"other",user_id:"two",messages:[row("welcome","assistant","新账号会话")]};
      const skill={id:"skill",name:"协作技能",source_type:"manual",version:"1",content:"# 原正文"};
      const data={...base,skills:[skill],tasks:[],workers:[],sessions:[chat],bots:[{...bot,name:"开发派派",skill_ids:[]}]};
      if(scene==="node"){
        const device={...offline.nodes[0],name:"备用设备",owned:true};
        data.nodes=[device,host];
        data.onboarding={...base.onboarding,configured_host_node_ids:[host.node_id,device.node_id]};
      }
      let retryImage=false;
      await ctx.route("**/*",route=>{
        const req=route.request(),target=new URL(req.url()),path=target.pathname;
        if(target.origin!==origin)return route.abort();
        const json=value=>route.fulfill({json:value});
        const second=req.headers().authorization==="Bearer synthetic-two";
        if(path==="/push/v1/devices/register")return json({});
        if(path==="/oauth2/browser-session")return json({protocol_version:1,active:true});
        if(path==="/api/me")return json({subject:second?"two":"one",user_id:second?"two":"one"});
        if(/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path))
          return json(second?{...data,bots:[{...bot,name:"另一派派"}],sessions:[newChat],skills:[]}:data);
        if(path==="/api/v1/bots/"+bot.id+"/topics")return json({main_session:second?newChat:chat,items:[],has_more:false});
        if(path==="/api/v1/workspace/streams")return json({streams:[]});
        if(path===picture.content_url)return route.fulfill({contentType:"image/png",body:retryImage?icon:Buffer.from("bad png")});
        if(path==="/api/v1/sessions/session/execution"){
          decisions.push(req.postDataJSON());
          card.card_status="confirmed";chat.needs_you=false;
          messages.push(row("submitted","assistant","已提交任务"));
          return json({text:"已提交任务"});
        }
        if(path==="/api/v1/bots/"+bot.id+"/chat"){
          const body=req.postDataJSON();
          sends.push(body);
          const message=row("sent","user",body.message,{attachments:[file],client_message_id:body.client_message_id});
          chat.draft_attachments=[];
          messages.push(message,row("failed","assistant","",{status:"failed",error:"回复失败，请重试",retryable:true,reply_to_message_id:message.id}));
          return json({queued:false,message,session:chat});
        }
        if(path==="/api/v1/sessions/session/retry"){
          retries.push(req.postDataJSON());
          messages.push(row("ok","assistant","原消息重试完成"));
          return json({});
        }
        if(path.startsWith("/api/"))return json([]);
        if(path.startsWith("/oauth2/"))return route.fulfill({status:400,json:{error:"login_required"}});
        if(req.method()!=="GET"){errors.push(req.method()+" "+path);return route.abort();}
        return route.continue();
      });
      async function login(page,account){
        await page.goto(new URL("favicon.svg",url).href);
        await page.evaluate(account=>localStorage.setItem("skiff.auth.session",JSON.stringify({
          token:"synthetic-"+account,loginId:account,email:account+"@example.test",expiresAt:Date.now()+900000,
          gateway:location.origin,clientId:"skiff-client"
        })),account);
      }
      const button=(name,scope=tab)=>scope.getByRole("button",{name,exact:true}), mobile=width<768;
      const shot=async name=>{
        assert(await tab.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
        for(const dialog of await tab.locator("dialog[open]").all()){
          const b=await dialog.boundingBox();
          assert(b&&b.x>=-1&&b.y>=-1&&b.x+b.width<=width+1&&b.y+b.height<=height+1,"clipped dialog");
        }
        await tab.screenshot({path:process.env.SKIFF_QA_DIR+"/"+[scene,theme,width,name].join("-")+".png"});
      };
      // A fulfilled response immediately closes the stream and revokes the host.
      await tab.addInitScript(()=>{
        const request=window.fetch;
        window.fetch=(input,init)=>{
          if(new URL(input.url||input,location.href).pathname!=="/notifications/stream")return request(input,init);
          return Promise.resolve(new Response(new ReadableStream({start(controller){
            controller.enqueue(new TextEncoder().encode('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n'));
            init?.signal?.addEventListener("abort",()=>controller.close(),{once:true});
          }}),{headers:{"Content-Type":"text/event-stream"}}));
        };
      });
      await login(tab,"one");
      await tab.goto(url);
      const side=tab.locator(".sidebar-pai-main:visible").first();
      if(scene!=="node"&&scene!=="skill"){
        await tab.locator("#message-previous").or(side).first().waitFor();
        if(mobile&&await side.isVisible())await side.click();
        await tab.locator("#message-previous").waitFor();
      }
      if(scene==="image"){
        const retry=button("重试图片 screen.png");
        await retry.waitFor();await shot("error");
        retryImage=true;await retry.click();
        await tab.waitForFunction(()=>document.querySelector("#message-photo img")?.naturalWidth===32);
        await shot("decoded");
      }else if(scene==="route"){
        await tab.locator("#message-choice input").check();
        await shot("alternative");
        await button("确认提交任务").click();
        await tab.locator("#message-submitted").waitFor();
        assert.equal(decisions.length,1);
        assert.deepEqual(decisions[0],{task_id:"work",activity_id:"choice",confirm:true,node_id:host.node_id});
      }else if(scene==="draft"){
        const input=tab.getByRole("textbox",{name:"消息输入框"});
        const drafts=tab.locator(".draft-attachments");
        await drafts.getByText("notes.txt").waitFor();
        assert.doesNotMatch(await tab.locator(".composer").innerText(),/普通对话|准备执行任务/);
        await shot("restored");
        await input.fill("带附件的原消息");await button("发送消息").click();
        const retry=button("重试",tab.locator("#message-failed"));
        await retry.waitFor();
        assert.equal(await input.inputValue(),"");
        assert.equal(await drafts.count(),0);
        await shot("failed");
        await retry.click();await tab.locator("#message-ok").waitFor();
        assert.equal(sends.length,1);
        assert.equal(sends[0].execute,false);
        assert.deepEqual(sends[0].attachment_ids,[file.id]);
        assert.deepEqual(retries,[{message_id:"failed"}]);
      }else if(scene==="account"){
        const other=await ctx.newPage();
        await login(other,"two");
        await tab.getByText("另一派派",{exact:true}).first().waitFor();
        if(mobile&&await side.isVisible())await side.click();
        await tab.locator("#message-welcome").waitFor();
        assert.equal(await tab.getByText("开发派派",{exact:true}).count(),0);
        assert.equal(await tab.locator("#message-previous").count(),0);
        await shot("switched");
      }else{
        const skills=scene==="skill";
        await button(skills?(mobile?"我的":"技能"):"设备",tab.locator(mobile?".mobile-nav":".rail")).click();
        if(skills&&mobile)await tab.locator(".profile-link").filter({hasText:"技能"}).click();
        if(skills){
          const menu=button("技能更多操作");
          if(!await menu.isVisible())await tab.locator(".context-sidebar").getByText(skill.name,{exact:true}).first().click();
          await menu.click();await button("编辑",tab.locator(".skill-menu")).click();
          const area=tab.getByRole("textbox",{name:"技能正文"});
          await area.fill("保留这份正文");
          await button("链接导入").click();
          await tab.getByRole("textbox",{name:"来源链接"}).fill("https://example.test/skill");
          assert.equal(await area.count(),0);
          await shot("link");await button("正文编辑").click();
          assert.equal(await area.inputValue(),"保留这份正文");
        }else{
          const device=tab.locator(".device-sidebar:visible .device-node-card").filter({hasText:"备用设备"});
          await device.getByText("离线",{exact:true}).waitFor();
          if(mobile)assert.equal(await tab.locator(".mobile-nav button.active").count(),1);
          await device.click();
          await tab.locator(".detail-inner .device-notice").filter({hasText:"这台设备已离线"}).waitFor();
          await shot("offline");
        }
      }
      assert.deepEqual(errors,[]);
      results.push("PASS "+[scene,theme,width,height].join("-"));
    }finally{await ctx.close();}
  }
  return results.join("\n");
};
