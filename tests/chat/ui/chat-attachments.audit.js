// Chrome against Vite --mode preview (synthetic Host v1 workspace).

// SKIFF_QA_URL=<loopback preview> python3 tests/run.py ui/chat/chat-attachments.audit.js

module.exports = async (page) => {
  page.setDefaultTimeout(12000);
  const url=page.url(), errors=[], results=[];
  const assert=(yes,message)=>{if(!yes)throw Error(message);};
  const button=(name,scope=page)=>scope.getByRole("button",{name,exact:true});
  const snapshot=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
  page.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
  page.on("pageerror",e=>errors.push(e.message));
  for(const theme of ["dark","light"])for(const [width,height] of [[1440,920],[810,1080],[390,844]]) {
    await page.setViewportSize({width,height});
    await page.goto(url);
    await page.evaluate(theme=>{localStorage.clear();sessionStorage.clear();localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language","zh");},theme);
    await page.reload();
    await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    await page.evaluate(async()=>{
      const {api}=await import("/src/api/index.ts");
      if(api.mode!=="preview")throw Error("Preview only");
      const {fixtureHosts}=await import("/src/hostFixture.ts");
      api.hosts=fixtureHosts(JSON.parse(localStorage.getItem("skiff.preview.v2")));
    });
    const mobile=width<768;
    await page.locator(".sidebar-member-row").filter({hasText:"开发派派"}).first().locator(".sidebar-pai-main").click();
    await page.locator(".bot-workspace").waitFor();
    const details=page.locator(".chat-hub");
    async function topics(){
      await page.locator(".chat-avatar-entry").click();
      await details.getByRole("tab").first().click();
    }
    const shot=async name=>{await page.locator(".toast").waitFor({state:"detached"});await page.screenshot({animations:"disabled",path:`${process.env.SKIFF_QA_DIR}/${theme}-${width}-${name}.png`});};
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
    await topics();
    await details.locator(".new-topic").click();
    await page.locator("dialog[open] input").fill("附件测试");
    await page.locator("dialog[open] .primary").click();
    await details.waitFor({state:"detached"});
    await topics();await details.locator(".all-session-row.selected",{hasText:"附件测试"}).waitFor();
    await details.locator("header button").click();
    const draftId=await page.locator(".bot-workspace").getAttribute("data-session-id");
    const selectFiles=async files=>{const [chooser]=await Promise.all([page.waitForEvent("filechooser"),button("添加附件").click()]);assert(chooser.isMultiple(),"file chooser is not multiple");await chooser.setFiles(files);};
    await selectFiles([]);
    assert(!await page.locator(".draft-attachment").count(),"cancelled picker left a draft");
    await selectFiles([image,{...image,name:"second.png"},text]);
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===3&&!document.querySelector('[aria-label="发送消息"]').disabled&&document.querySelector(".draft-attachment img")?.naturalWidth>0);
    const plus=await button("添加附件").boundingBox(),send=await button("发送消息").boundingBox();
    assert(plus.x<send.x,"attachment input action is not left of send");
    await shot("drafts");
    await button("移除文件 notes.txt").click();
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===2);
    await page.locator(".composer").evaluate((el,bytes)=>{const dt=new DataTransfer();dt.items.add(new File([new Uint8Array(bytes)],"notes.txt",{type:"text/plain"}));el.dispatchEvent(new DragEvent("drop",{bubbles:true,cancelable:true,dataTransfer:dt}));},[...text.buffer]);
    await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===3&&!document.querySelector('[aria-label="发送消息"]').disabled);
    await button("发送消息").click();
    await page.locator(".user-message .attachment-image img").nth(1).waitFor();
    await page.waitForFunction(()=>!document.querySelector(".draft-attachments")&&!document.querySelector(".stream-cursor")&&document.querySelector(".user-message .attachment-image img")?.naturalWidth===640);
    assert(await page.locator(".user-message .attachment-file").count()===1,"missing file capsule");
    const state=await snapshot(),selected=await page.locator(".bot-workspace").getAttribute("data-session-id"),session=state.sessions.find(s=>s.session_id===selected);
    const attachments=session.messages.find(m=>m.role==="user").attachments;
    const user=session.messages.find(m=>m.role==="user");
    assert(draftId===selected&&attachments.length===2&&user.content===""&&state.nodes.some(n=>n.node_id===user.local_files?.[0]?.node_id)&&user.local_files[0].path.endsWith("notes (1).txt"),"mixed image and device reference missing");
    assert(await page.locator(".user-message img").first().getAttribute("src").then(src=>src.startsWith("blob:")),"preview image is not a Blob URL");
    async function squares(){
      const boxes=await page.locator(".user-message .attachment-image img").evaluateAll(imgs=>imgs.map(img=>{
        const {width,height,x,y}=img.getBoundingClientRect();return {width,height,x,y,fit:getComputedStyle(img).objectFit};
      }));
      assert(boxes.length===2&&boxes.every(b=>b.width>=44&&b.width===b.height&&b.fit==="cover")&&boxes[0].y===boxes[1].y&&boxes[0].x<boxes[1].x,JSON.stringify(boxes));
    }
    await squares();
    await shot("message");
    const preview=page.locator(".user-message").getByRole("button",{name:"预览图片 screen.png"});
    await preview.click();const dialog=page.locator("dialog.attachment-preview-modal[open]");await dialog.waitFor();
    await boundary(dialog);assert(await dialog.locator("img").evaluate(img=>img.naturalWidth)===640,"full image did not load");
    await shot("image-preview");await page.keyboard.press("Escape");await dialog.waitFor({state:"detached"});
    await preview.click();await dialog.waitFor();await dialog.getByRole("button",{name:"关闭"}).click();await dialog.waitFor({state:"detached"});
    assert(await page.locator(".user-message .local-file-card").getAttribute("title")===user.local_files[0].path,"wrong device path");
    // IndexedDB retains image bytes across reload, not just the React memory.
    await page.reload();
    await page.getByText("附件测试",{exact:true}).first().click();
    await page.waitForFunction(()=>document.querySelector(".user-message .attachment-image img")?.naturalWidth===640);
    await squares();
    await topics();
    await details.locator(".all-session-row",{hasText:"附件测试"}).locator(".topic-more").click();
    await button("删除话题",page.locator(".agent-menu")).click();
    const confirm=page.locator("dialog[open]").last();await confirm.waitFor();
    await boundary(confirm);await shot("delete-confirm");await button("确认删除",confirm).click();
    await page.waitForFunction(id=>!JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.some(s=>s.session_id===id),selected);
    const deleted=await page.evaluate(async ids=>{const db=await new Promise((resolve,reject)=>{const req=indexedDB.open("skiff.preview.attachments",1);req.onsuccess=()=>resolve(req.result);req.onerror=reject;});try{return await Promise.all(ids.map(id=>new Promise((resolve,reject)=>{const req=db.transaction("blobs").objectStore("blobs").get(id);req.onsuccess=()=>resolve(req.result===undefined);req.onerror=reject;})));}finally{db.close();}},attachments.map(a=>a.id));
    assert(deleted.every(Boolean),"deleted session still retains IndexedDB objects");
    if(await page.locator("dialog.drawer[open]").count()){
      await page.keyboard.press("Escape");
      await page.locator("dialog.drawer[open]").waitFor({state:"detached"});
    }
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
    assert(await page.locator("html").getAttribute("data-theme")===theme,"theme mismatch");
    assert(errors.length===0,`console errors: ${errors.join(" | ")}`);
    results.push(`PASS ${theme} ${width}×${height}: + multiple real PNG/text, draft cancellation, drop, device target, image preview (Escape/close), reload, session deletion`);
  }
  return results.join("\n");
}
