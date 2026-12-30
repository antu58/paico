const assert = require("node:assert/strict");
module.exports = function transfer({main,message,bot,workers,split,now}) {
  const count=n=>({running:!!n,active_turn:false,running_workers:n,active_collaborations:0,pending_receipts:0,queued_messages:0});
  const worker={id:"lights",bot_id:bot,task:"核对灯光",task_id:"room",engine:"codex",node_id:"mac",status:"running",session_id:main.id,updated_at:now};
  const card={id:worker.id,task_id:"room",task_code:"T-179",kind:"request",from_kind:"pai",to_kind:"device",to_name:"Mac",
    node_id:"mac",description:worker.task,created_seq:1,created_at:now,need_callback:true,status:"running",phase:"running"};
  const log=Buffer.from("room-a 1400");
  Object.assign(split,{title:"展厅灯光",context_summary:"核对现场灯光预算，保留截图和设备记录。"});
  let image,attachments;
  function content(res,path){
    const screenshot=path==="/api/v1/attachments/screen/content";
    assert(screenshot || path==="/api/v1/attachments/notes/content");
    res.writeHead(200,{"Content-Type":screenshot?"image/png":"text/plain","Cache-Control":"no-store"});
    res.end(screenshot?image:log);
  }
  function attach(topic){
    main.runtime_activity=count(0);
    topic.runtime_activity=count(1);
    worker.session_id=topic.id;
    topic.messages[0].attachments=attachments;
    topic.messages.push(message("dispatch",{session_id:topic.id,content:"",task_card:card}));
  }
  async function verify({page,create,emit,shot,writes,selected,mainTab,topics,desktop,out}){
    const loc=s=>page.locator(s);
    await create.waitFor();
    image=await loc(".topic-context").screenshot();
    attachments=[["screen","排期截图.png","image","image/png",image.length],["notes","灯光记录.txt","file","text/plain",log.length]]
      .map(([id,filename,kind,mime_type,size_bytes])=>({id,filename,kind,mime_type,size_bytes,source:"transferred",content_url:"/api/v1/attachments/"+id+"/content"}));
    const update=(session,id)=>emit("message.created",id,{operation:"update",session_id:session.id,role:"assistant"});
    workers.push(worker);
    main.runtime_activity=count(1);
    const request=["请让设备核对灯光预算，把这件事拆成话题。","", "现场复核清单", "展柜灯", "展墙灯", "入口灯", "安全照明", "人工费", "备用金", "按区域核价"].join("\n");
    main.messages=[message("photo",{role:"user",attachments,content:request}),
      message("plan",{content:"### 预算复核\n\n我会比对 **展柜灯** 和展墙报价。",activity_turn_id:"review"}),
      message("tools",{role:"system",content:"",activity_turn_id:"review",tool_steps:[
        {id:"one",label:"搜索记忆",label_en:"Searching memory",status:"succeeded"},
        {id:"two",label:"读取技能",label_en:"Reading a skill",status:"succeeded"}]}),
      message("source-run",{content:"",task_card:card}),main.messages.at(-1)];
    update(main,"photo");
    const running=loc(".session-runtime").filter({hasText:"1 台设备在工作"});
    await running.waitFor();
    await loc("#message-photo img").evaluate(img=>img.decode());
    const reader=loc(".message-reader"), toggle=loc(".tool-steps button");
    await loc("#message-photo .read-message").click();
    await reader.getByText("按区域核价",{exact:false}).first().waitFor();
    await page.keyboard.press("Escape");
    await reader.waitFor({state:"detached"});
    assert.equal(await loc("#message-plan .reply-markdown h3").innerText(),"预算复核");
    assert.equal(await toggle.innerText(),"共 2 项操作");
    assert.equal(await loc(".tool-steps li").count(),0);
    await toggle.click();
    assert.deepEqual(await loc(".tool-steps li").allTextContents(),["搜索记忆","读取技能"]);
    await toggle.click();
    await create.scrollIntoViewIfNeeded();
    await shot("pending");
    await create.click();
    await loc("#message-summary .topic-context").waitFor();
    const topic=topics[0];
    await selected(topic.id);
    await running.waitFor();
    assert.equal(await loc(".topic-split").count(),0);
    const checkFiles=async id=>{
      const row=loc("#message-"+id);
      const size=await row.locator(".attachment-image img").evaluate(async img=>{await img.decode();return img.naturalWidth;});
      assert(size>50);
      await shot(id);
      await row.locator(".attachment-image").click();
      await loc(".attachment-preview-modal img").evaluate(img=>img.decode());
      await shot(id+"-preview");
      await page.keyboard.press("Escape");
      await loc(".attachment-preview-modal").waitFor({state:"detached"});
      await row.locator(".attachment-file").click();
      const viewer=loc("dialog.preview-surface:modal");
      await viewer.locator("pre").filter({hasText:"room-a 1400"}).waitFor();
      const downloadFile=viewer.getByRole("button",{name:"下载",exact:true});
      if(desktop) {
        const dest=require("node:path").join(out,id+".txt");
        await desktop.evaluate(({BrowserWindow},dest)=>{
          globalThis.received=new Promise(resolve=>BrowserWindow.getAllWindows()[0].webContents.session.once("will-download",(_,item)=>{
            item.setSavePath(dest);
            item.once("done",(_,state)=>resolve([state,item.getFilename()]));
          }));
        },dest);
        await downloadFile.click();
        const result=await Promise.race([desktop.evaluate(()=>globalThis.received),require("node:timers/promises").setTimeout(6000,null,{ref:false})]);
        assert.deepEqual(result,["completed","灯光记录.txt"]);
        assert.deepEqual(require("node:fs").readFileSync(dest),log);
      } else {
        const pending=page.waitForEvent("download");
        await downloadFile.click();
        const download=await pending;
        assert.equal(download.suggestedFilename(),"灯光记录.txt");
        assert.deepEqual(require("node:fs").readFileSync(await download.path()),log);
        await download.delete();
      }
      await page.keyboard.press("Escape");
      await viewer.waitFor({state:"detached"});
    };
    await checkFiles("summary");
    worker.status="succeeded";card.status="done";card.phase="succeeded";
    topic.runtime_activity=count(0);
    topic.messages.push(message("receipt",{session_id:topic.id,content:"已核对，余款 1,400 元。"}));
    update(topic,"receipt");
    await loc("#message-receipt").waitFor();
    await running.waitFor({state:"hidden"});
    await shot("receipt");
    topic.messages.push(message("relay",{session_id:topic.id,content:"补充现场截图和记录。",attachments,
      topic_message:{source_bot_id:bot,source_session_id:main.id,ask:false}}));
    update(topic,"relay");
    await loc("#message-relay").getByText("补充现场截图和记录。",{exact:true}).waitFor();
    await checkFiles("relay");
    await mainTab.locator(".session-tab-select").click();
    await selected(main.id);
    await loc(".topic-created").waitFor();
    Object.assign(split,{status:"pending"});delete split.session_id;
    const stale=page.waitForResponse(r=>r.url().includes("/workspace/delta"));
    update(main,split.proposal_id);
    await (await stale).finished();
    await loc(".topic-created").waitFor();
    assert.equal(await loc(".topic-split,#message-receipt,.session-runtime").count(),0);
    assert.equal(writes.length,1);
    await shot("main");
    console.log("PASS one decision, transfer, preview + download twice, single receipt and settled Main");
  }
  return {content,attach,verify};
};
