#!/usr/bin/env python3
"""Headless Chrome end-to-end project workflow through the real local Gateway."""
import json, os, secrets, subprocess, tempfile
from pathlib import Path
from login import login_registered as login, API, HERE
from verify import eventually
CLI=os.environ.get("SKIFF_PLAYWRIGHT_CLI",str(Path.home()/".codex/skills/playwright/scripts/playwright_cli.sh"))
WEB=os.environ.get("SKIFF_WEB_URL","http://127.0.0.1:5189")
CHECK=r"""
async(page)=>{
 const errors=[];page.on("console",m=>{if(m.type()==="error")errors.push(m.text())});page.on("pageerror",e=>errors.push(e.message));
 const check=(v,m)=>{if(!v)throw Error(m)};
 const go=async(name)=>page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name,exact:true}).click();
 const dlg=()=>page.locator("dialog[open]").last();
 await page.addInitScript({path:__SESSION_SCRIPT__});await page.setViewportSize({width:1440,height:920});await page.reload();await page.locator(".app-shell").waitFor();
 const sidebar=page.locator(".context-sidebar");check(await sidebar.getByRole("button",{name:"新建项目",exact:true}).count()===0,"project creation on conversation page");
 await sidebar.getByRole("button",{name:"新建派派"}).click();await dlg().getByLabel("派派描述").fill("帮我做全栈开发和排查线上部署");await dlg().getByRole("button",{name:"创建",exact:true}).click();
 await page.locator(".chat-heading strong").getByText("开发助手",{exact:true}).waitFor();await page.locator(".bot-panel").getByRole("button",{name:"信息",exact:true}).click();
 check(!/SOUL.md|MEMORY.md|Worker|思考强度/.test(await page.locator(".bot-panel").innerText()),"legacy member fields");
 await go("项目");await page.getByRole("button",{name:"新建项目",exact:true}).click();await dlg().getByLabel("名称",{exact:true}).fill("真实共享验收项目");await dlg().getByRole("button",{name:"创建",exact:true}).click();await dlg().getByText("P-004",{exact:true}).waitFor();
 await dlg().getByRole("button",{name:"关联派派"}).click();await dlg().getByRole("checkbox",{name:/开发助手/}).check();await dlg().getByLabel("关系描述：开发助手").fill("负责部署");await dlg().getByRole("button",{name:"保存",exact:true}).click();await dlg().locator(".project-member").getByText("负责部署",{exact:true}).waitFor();
 await dlg().locator(".project-section").filter({hasText:"共享信息"}).getByRole("button",{name:"编辑"}).click();await dlg().getByLabel("共享信息",{exact:true}).fill("# 测试地址\nhttps://example.test");await dlg().getByRole("button",{name:"保存",exact:true}).click();await dlg().locator(".shared-context").getByText("测试地址",{exact:true}).waitFor();await page.screenshot({path:`${__SCREENSHOT_DIR__}/relation-shared-context.png`});
 await dlg().getByRole("button",{name:"升级为项目组"}).click();await page.locator(".group-card").filter({hasText:"真实共享验收项目组"}).click();await dlg().getByText("PG-001",{exact:true}).waitFor();await dlg().locator(".project-child").filter({hasText:"真实共享验收项目"}).click();await dlg().getByRole("button",{name:"删除项目",exact:true}).click();await dlg().getByRole("button",{name:"删除",exact:true}).click();await page.locator(".project-drawer").waitFor({state:"detached"});
 await page.getByRole("button",{name:"新建项目组",exact:true}).click();await dlg().getByRole("checkbox",{name:/PaiCo Web/}).check();await dlg().getByRole("checkbox",{name:/PaiCo Server/}).check();await dlg().getByRole("button",{name:"创建",exact:true}).click();await dlg().getByText("PG-002",{exact:true}).waitFor();await dlg().locator(".project-section").filter({hasText:"共享信息"}).getByRole("button",{name:"编辑"}).click();await dlg().getByLabel("共享信息",{exact:true}).fill("## 组内共享约定");await dlg().getByRole("button",{name:"保存",exact:true}).click();await dlg().locator(".shared-context").getByText("组内共享约定",{exact:true}).waitFor();await page.keyboard.press("Escape");
 for(const theme of ["dark","light"])for(const [width,height,cols] of [[1440,920,3],[810,1080,2],[390,844,1]]){
   await page.setViewportSize({width,height});await page.evaluate(theme=>localStorage.setItem("skiff.theme",theme),theme);await page.reload();await page.locator(".app-shell").waitFor();await go("项目");await page.locator(".project-card").first().waitFor();
   const layout=await page.evaluate(()=>({columns:getComputedStyle(document.querySelector(".projects-grid")).gridTemplateColumns.split(" ").length,scroll:document.documentElement.scrollWidth,width:innerWidth,theme:document.documentElement.dataset.theme}));check(layout.columns===cols&&layout.scroll<=layout.width+1&&layout.theme===theme,JSON.stringify(layout));
   await page.screenshot({path:`${__SCREENSHOT_DIR__}/${theme}-${width}-grid.png`});await page.locator(".group-card").filter({hasText:"PaiCo Web"}).click();await dlg().getByText("PG-002",{exact:true}).waitFor();await dlg().evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));const rect=await dlg().boundingBox();check(rect.x>=-1&&rect.x+rect.width<=width+1,JSON.stringify(rect));await page.screenshot({path:`${__SCREENSHOT_DIR__}/${theme}-${width}-drawer.png`});await page.keyboard.press("Escape");
 }
 check(!errors.length,errors.join(" | "));return "PASS Chrome real Gateway: independent member, link, immutable code, upgrade, merge, delete; 6 viewport/theme combinations; zero console errors";
}
"""

def main():
    email = "chrome-projects-"+secrets.token_hex(4)+"@skiff.test"
    owner=login(email)
    # Isolated account with three projects and no generated members.
    for name,desc in [("PaiCo Web","派派协作 Web"),("PaiCo Server","Go 云端服务"),("个人知识库","日常文档")]:
        owner.request("/api/v1/projects","POST",{"name":name,"description":desc},201)
    with tempfile.TemporaryDirectory(prefix="skiff-projects-chrome-") as tmp:
        tmp=Path(tmp).resolve(); auth=json.dumps({"token":owner.token,"email":email,"expiresAt":int((__import__("time").time()+3000)*1000)})
        token_script=tmp/"session.js";fd=os.open(token_script,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
        with os.fdopen(fd,"w") as f:f.write("sessionStorage.setItem('skiff.auth.session',"+json.dumps(auth)+");")
        output=Path(os.environ.get("SKIFF_SCREENSHOT_DIR","/tmp/skiff-projects-chrome"));output.mkdir(parents=True,exist_ok=True)
        script=tmp/"check.js";script.write_text(CHECK.replace("__SESSION_SCRIPT__",json.dumps(str(token_script))).replace("__SCREENSHOT_DIR__",json.dumps(str(output))))
        command=[CLI,"-s=projects-"+secrets.token_hex(4)]
        try:
            subprocess.run(command+["open",WEB,"--browser","chrome"],cwd=tmp,check=True)
            result=subprocess.run(command+["run-code","--filename",str(script)],cwd=tmp,check=False,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
            assert "### Result" in result.stdout and "PASS Chrome" in result.stdout,result.stdout
            print(result.stdout.split("### Ran Playwright code")[0])
        finally:subprocess.run(command+["close"],cwd=tmp,check=False)
    bots=owner.request("/api/v1/bots"); member=next(b for b in bots if b["name"]=="开发助手")
    assert len(bots)==2 and member["project_id"] is None
    groups=owner.request("/api/v1/project-groups");assert next(g for g in groups if g["code"]=="PG-002")["context_note"]=="## 组内共享约定"
    memory=owner.request("/api/v1/bots/"+member["id"]+"/memory")["content"]
    assert "[P-004] 已删除" in memory
    print("PASS real Gateway: project deletion retained member and synchronized memory")
if __name__=="__main__":main()
