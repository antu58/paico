#!/usr/bin/env python3
"""Headless Chrome end-to-end task workflow through the real local Gateway."""
import json, os, secrets, subprocess, tempfile, time
from pathlib import Path
from login import login_registered as login
from shared.host_fixture import device_fixture
CLI=os.environ.get("SKIFF_PLAYWRIGHT_CLI","playwright-cli")
WEB=os.environ.get("SKIFF_WEB_URL","http://127.0.0.1:5189")
CHECK=r"""
async(page)=>{
 const errors=[];page.on("console",m=>{if(m.type()==="error")errors.push(m.text())});page.on("pageerror",e=>errors.push(e.message));
 const check=(v,m)=>{if(!v)throw Error(m)};
 const go=async(name)=>page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name,exact:true}).click();
 const dlg=()=>page.locator("dialog[open]").last();
 await page.addInitScript({path:__SESSION_SCRIPT__});await page.setViewportSize({width:1440,height:920});await page.reload();await page.locator(".app-shell").waitFor();
 const sidebar=page.locator(".context-sidebar");check(await sidebar.getByRole("button",{name:"新建项目",exact:true}).count()===0,"project creation on conversation page");
 await sidebar.getByRole("button",{name:"新建派派"}).click();await dlg().getByLabel("派派名称").fill("开发助手");await dlg().getByRole("button",{name:"创建",exact:true}).click();
 await sidebar.locator(".sidebar-pai-main").filter({hasText:"开发助手"}).waitFor();if(!await page.locator(".bot-panel").count())await page.getByRole("button",{name:"展开派派详情"}).click();await page.locator(".bot-panel").getByRole("button",{name:"信息",exact:true}).click();
 check(!/SOUL.md|MEMORY.md|Worker|思考强度/.test(await page.locator(".bot-panel").innerText()),"legacy member fields");
 await go("任务");
 await page.locator(".tasks-top .new-task").click();
 await dlg().locator("input").fill("核对验收记录");
 await dlg().getByRole("button",{name:"创建",exact:true}).click();
 const row=page.locator(".structured-task").filter({hasText:"核对验收记录"});
 const code=await row.locator(".task-code").innerText();
 check(/^T-\d+$/.test(code),"missing permanent code");
 await row.locator(".task-more").click();
 await page.locator(".task-action-menu").getByRole("button",{name:"标记完成"}).click();
 await row.waitFor({state:"hidden"});
 for(const theme of ["dark","light"])for(const [width,height] of [[1440,920],[810,1080],[390,844]]){
   await page.setViewportSize({width,height});
   await page.evaluate(theme=>localStorage.setItem("skiff.theme",theme),theme);
   await page.reload();await page.locator(".app-shell").waitFor();
   if(width<768)await go("搜索");else await page.locator(".search-rail-button").click();
   const input=page.locator(".global-search input").first();
   await input.fill(code.toLowerCase());
   const hit=page.locator('[data-search-group="tasks"]').filter({hasText:code});
   await hit.waitFor();
   const ok=await page.evaluate(theme=>document.documentElement.scrollWidth<=innerWidth+1&&document.documentElement.dataset.theme===theme,theme);
   check(ok,"overflow or wrong appearance");
   await page.screenshot({path:`${__SCREENSHOT_DIR__}/${theme}-${width}-history.png`});
   await hit.click();
   const detail=page.locator('.task-detail[data-status="done"]');
   check(await detail.locator(".task-code").innerText()===code,"wrong task");
   await page.screenshot({path:`${__SCREENSHOT_DIR__}/${theme}-${width}-detail.png`,animations:"disabled"});
   const rect=await detail.boundingBox();
   check(rect.x>=-1&&rect.x+rect.width<=width+1&&rect.y>=-1&&rect.y+rect.height<=height+1,JSON.stringify(rect));
   await detail.locator("header .icon-button").last().click();
   await hit.waitFor();
   check(await input.inputValue()===code.toLowerCase(),"lost query");
 }
 check(!errors.length,errors.join(" | "));return "PASS Chrome real Gateway: independent member, task creation, history, permanent code and return; six viewport/theme combinations";
}
"""

def main():
    email = "chrome-tasks-"+secrets.token_hex(4)+"@skiff.test"
    owner=login(email)
    with device_fixture(owner) as node:
        verify(owner, node, email)

def verify(owner, node, email):
    with tempfile.TemporaryDirectory(prefix="skiff-tasks-chrome-") as tmp:
        tmp=Path(tmp).resolve(); auth=json.dumps({"token":owner.token,"email":email,"expiresAt":int((time.time()+3000)*1000)})
        token_script=tmp/"session.js";fd=os.open(token_script,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
        with os.fdopen(fd,"w") as f:f.write("localStorage.setItem('skiff.auth.session',"+json.dumps(auth)+");")
        output=Path(os.environ["SKIFF_QA_DIR"]);output.mkdir(parents=True,exist_ok=True)
        script=tmp/"check.js";script.write_text(CHECK.replace("__SESSION_SCRIPT__",json.dumps(str(token_script))).replace("__SCREENSHOT_DIR__",json.dumps(str(output))))
        command=[CLI,"-s=tasks-"+secrets.token_hex(4)]
        try:
            subprocess.run(command+["open",WEB,"--browser","chrome"],cwd=tmp,check=True)
            result=subprocess.run(command+["run-code","--filename",str(script)],cwd=tmp,check=False,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
            assert "### Result" in result.stdout and "PASS Chrome" in result.stdout,result.stdout
            print(result.stdout.split("### Ran Playwright code")[0])
        finally:subprocess.run(command+["close"],cwd=tmp,check=False)
    bots=owner.request("/api/v1/bots"); member=next(b for b in bots if b["name"]=="开发助手")
    assert len(bots)==2 and member["kind"]=="member" and member["host_node_id"]==node
    history=owner.request("/api/v1/tasks?status=done")["tasks"]
    task, = [t for t in history if t["title"]=="核对验收记录"]
    assert not task["bot_id"] and not task["session_id"]
    assert not any(t["id"]==task["id"] for t in owner.request("/api/v1/workspace")["tasks"])
    print("PASS real Gateway: independent member and closed task excluded from workspace")
if __name__=="__main__":main()
