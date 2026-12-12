// Chrome in real headless mode against a production preview bundle:
// playwright-cli -s=skiff-attachments open http://127.0.0.1:52149/ --browser chrome
// playwright-cli -s=skiff-attachments run-code --filename test/chat-attachments.audit.js
// The caller creates /tmp/skiff-item149-chrome for visual evidence.
async (page) => {
  page.setDefaultTimeout(12000);
  const url=page.url(), errors=[], results=[];
  const assert=(yes,message)=>{if(!yes)throw Error(message);};
  const button=(name,scope=page)=>scope.getByRole("button",{name,exact:true});
  const snapshot=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
  const used=state=>state.nodes.find(n=>n.type==="cloud").storage_used_bytes;
  page.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
  page.on("pageerror",e=>errors.push(e.message));
  for(const theme of ["dark","light"])for(const [width,height] of [[1440,920],[810,1080],[390,844]]) {
    await page.setViewportSize({width,height});
    await page.goto(url);
    await page.evaluate(theme=>{localStorage.clear();sessionStorage.clear();localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language","zh");},theme);
    await page.reload();await page.locator(".bot-workspace").waitFor();
    const shot=async name=>{await page.locator(".toast").waitFor({state:"detached"});await page.screenshot({animations:"disabled",path:`/tmp/skiff-item149-chrome/${theme}-${width}-${name}.png`});};
    const boundary=async(locator)=>{const x=await locator.boundingBox();assert(x&&x.x>=-1&&x.y>=-1&&x.x+x.width<=width+1&&x.y+x.height<=height+1,`overlay out of bounds: ${JSON.stringify(x)}`);};
    const png=await page.evaluate(()=>{
      const canvas=document.createElement("canvas");canvas.width=640;canvas.height=360;const ctx=canvas.getContext("2d");
      ctx.fillStyle="#f7f8f9";ctx.fillRect(0,0,640,360);ctx.fillStyle="#20232b";ctx.fillRect(0,0,150,360);
      ctx.fillStyle="#4d5469";for(let y=35;y<250;y+=36)ctx.fillRect(16,y,116,20);
      ctx.fillStyle="#2f3443";ctx.font="24px sans-serif";ctx.fillText("Attachment fixture",180,50);
      ctx.fillStyle="#5e6ad2";ctx.fillRect(490,22,118,38);ctx.fillStyle="#fff";ctx.font="16px sans-serif";ctx.fillText("Save",528,47);
      ctx.fillStyle="#d9dce4";ctx.fillRect(180,88,428,200);ctx.fillStyle="#aeb4cb";ctx.fillRect(215,126,336,28);ctx.fillRect(215,170,278,18);ctx.fillRect(215,206,312,18);
      return canvas.toDataURL("image/png").split(",")[1];
    });
    const image={name:"screen.png",mimeType:"image/png",buffer:Buffer.from(png,"base64")};
    const text={name:"notes.txt",mimeType:"text/plain",buffer:Buffer.from("Attachment fixture data.\n".repeat(10000))};
    await button("新建会话",page.locator(width>=768?".workspace-titlebar":".topbar")).click();
    await page.locator(".composer").waitFor();
    const initial=used(await snapshot()), draftId=await page.locator(".bot-workspace").getAttribute("data-session-id");
    assert(/^[a-f0-9]{32}$/.test(draftId),"draft ID is not lowercase hex");
    assert(!(await snapshot()).sessions.some(s=>s.session_id===draftId),"unused chat entered history");
    const selectFiles=async files=>{const [chooser]=await Promise.all([page.waitForEvent("filechooser"),button("添加附件").click()]);assert(chooser.isMultiple(),"file chooser is not multiple");await chooser.setFiles(files);};
    await selectFiles([]);
    assert(!(await snapshot()).sessions.some(s=>s.session_id===draftId),"cancelled picker created a chat");
    await selectFiles([image,text]);
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===2&&!document.querySelector('[aria-label="发送消息"]').disabled&&document.querySelector(".draft-attachment img")?.naturalWidth>0);
    assert(used(await snapshot())===initial+image.buffer.length+text.buffer.length,"upload quota mismatch");
    const plus=await button("添加附件").boundingBox(),send=await button("发送消息").boundingBox();
    assert(plus.x<send.x,"attachment input action is not left of send");
    await shot("drafts");
    await button("移除文件 notes.txt").click();
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===1);
    assert(used(await snapshot())===initial+image.buffer.length+text.buffer.length,"removing a reference must not delete a device file");
    await page.locator(".composer").evaluate((el,bytes)=>{const dt=new DataTransfer();dt.items.add(new File([new Uint8Array(bytes)],"notes.txt",{type:"text/plain"}));el.dispatchEvent(new DragEvent("drop",{bubbles:true,cancelable:true,dataTransfer:dt}));},[...text.buffer]);
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===2&&!document.querySelector('[aria-label="发送消息"]').disabled);
    await button("发送消息").click();
    await page.locator(".user-message .attachment-image img").waitFor();
    await page.waitForFunction(()=>!document.querySelector(".draft-attachments")&&!document.querySelector(".stream-cursor")&&document.querySelector(".user-message .attachment-image img")?.naturalWidth===640);
    assert(await page.locator(".user-message .attachment-file").count()===1,"missing file capsule");
    const state=await snapshot(),selected=await page.locator(".bot-workspace").getAttribute("data-session-id"),session=state.sessions.find(s=>s.session_id===selected);
    const attachments=session.messages.find(m=>m.role==="user").attachments;
    const user=session.messages.find(m=>m.role==="user");
    assert(attachments.length===1&&user.content===""&&user.local_files?.[0]?.node_id==="cloud"&&user.local_files[0].path==="/uploads/"+selected+"/notes (1).txt","mixed image and cloud reference missing");
    assert(await page.locator(".user-message img").getAttribute("src").then(src=>src.startsWith("blob:")),"preview image is not a Blob URL");
    await shot("message");
    const preview=page.locator(".user-message").getByRole("button",{name:"预览图片 screen.png"});
    await preview.click();const dialog=page.locator("dialog.attachment-preview-modal[open]");await dialog.waitFor();
    await boundary(dialog);assert(await dialog.locator("img").evaluate(img=>img.naturalWidth)===640,"full image did not load");
    await shot("image-preview");await page.keyboard.press("Escape");await dialog.waitFor({state:"detached"});
    await preview.click();await dialog.waitFor();await dialog.getByRole("button",{name:"关闭"}).click();await dialog.waitFor({state:"detached"});
    await preview.click();await dialog.waitFor();const rect=await dialog.boundingBox();
    if(rect.y>3){await page.mouse.click(width/2,1);await dialog.waitFor({state:"detached"});}else await page.keyboard.press("Escape");
    assert(await page.locator(".user-message .local-file-card").getAttribute("title")===user.local_files[0].path,"wrong device path");
    // IndexedDB retains image bytes across reload, not just the React memory.
    await page.reload();await page.waitForFunction(()=>document.querySelector(".user-message .attachment-image img")?.naturalWidth===640);
    if(!(await page.locator(".bot-panel").isVisible()))await button(width>=768?"展开派派详情":"展开 派派详情").click();
    await button("删除会话 "+session.title,page.locator(".bot-panel")).click();
    const confirm=page.locator("dialog[open]").last();assert((await confirm.innerText()).includes("释放云空间"),"missing attachment deletion confirmation");
    await boundary(confirm);await shot("delete-confirm");await button("确认删除",confirm).click();
    await page.waitForFunction(({initial,id})=>{const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));return !state.sessions.some(s=>s.session_id===id)&&state.nodes.find(n=>n.type==="cloud").storage_used_bytes===initial;},{initial:initial+2*text.buffer.length,id:selected});
    const deleted=await page.evaluate(async ids=>{const db=await new Promise((resolve,reject)=>{const req=indexedDB.open("skiff.preview.attachments",1);req.onsuccess=()=>resolve(req.result);req.onerror=reject;});try{return await Promise.all(ids.map(id=>new Promise((resolve,reject)=>{const req=db.transaction("blobs").objectStore("blobs").get(id);req.onsuccess=()=>resolve(req.result===undefined);req.onerror=reject;})));}finally{db.close();}},attachments.map(a=>a.id));
    assert(deleted.every(Boolean),"deleted session still retains IndexedDB objects");
    if(await page.locator("dialog.drawer[open]").count()){
      await page.keyboard.press("Escape");
      await page.locator("dialog.drawer[open]").waitFor({state:"detached"});
    }
    const nav=page.locator(".rail:visible,.mobile-nav:visible");
    if(width<768){await button("我的",nav).click();await button("设备",page.locator(".profile-page")).click();}else await button("设备",nav).click();
    await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:"云电脑"}).click();
    const card=page.locator(".cloud-storage").first();await card.waitFor();
    const cloud=(await snapshot()).nodes.find(n=>n.type==="cloud").cloud_storage;
    const format=bytes=>bytes>=1024**3?(bytes/1024**3).toFixed(1)+" GB":bytes>=1024**2?(bytes/1024**2).toFixed(1)+" MB":bytes>=1024?(bytes/1024).toFixed(1)+" KB":bytes.toFixed(0)+" B";
    const legend=(await card.innerText());
    assert(legend.includes(format(cloud.bot_used_bytes))&&legend.includes(format(cloud.worker_used_bytes))&&legend.includes(format(cloud.quota_bytes)),"cloud card did not reflect released usage");
    await shot("cloud-storage");
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
    assert(await page.locator("html").getAttribute("data-theme")===theme,"theme mismatch");
    assert(errors.length===0,`console errors: ${errors.join(" | ")}`);
    results.push(`PASS ${theme} ${width}×${height}: + multiple real PNG/text, draft cancellation, drop, cloud device path, image preview (Escape/backdrop/close), reload, session deletion and released cloud usage`);
  }
  return results.join("\n");
}
