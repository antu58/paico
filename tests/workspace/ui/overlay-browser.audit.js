// One live preview surface per request. The shared runner loads this module before launching Chrome.
const assert = require("node:assert/strict");
const {selectCases, previewDevices} = require("../../shared/browser.cjs");
const {openTasks} = require("../../shared/task-navigation.cjs");

const rows = [];
for (const [width,height] of [[1440,900],[1280,800],[1024,700],[820,1180],[390,844]])
  for (const theme of ["dark","light"]) {
    for (const scene of ["task","avatar","model"]) rows.push([scene,width,height,theme]);
    if (width >= 768) rows.push(["account",width,height,theme]);
  }
const cases = selectCases(rows);
const button = (root,name) => root.getByRole("button",{name,exact:true});

async function bounds(target, hit = true) {
  const box = await target.evaluate(el => {
    const {left,top,right,bottom,width,height} = el.getBoundingClientRect();
    return {left,top,right,bottom,width,height,w:innerWidth,h:innerHeight,
      hit:el.contains(document.elementFromPoint(left+width/2,top+height/2))};
  });
  assert.ok(box.width>0 && box.height>0 && box.left>=-0.5 && box.top>=-0.5 &&
    box.right<=box.w+0.5 && box.bottom<=box.h+0.5 && (!hit || box.hit), JSON.stringify(box));
  return box;
}

async function layers(page, count) {
  await page.waitForFunction(n => document.querySelectorAll("dialog[open]").length===n &&
    !document.querySelector("dialog:not([open])") && (document.documentElement.dataset.modalOpen==="true")===(n>0),count);
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
}

async function inspect(dialog) {
  await dialog.waitFor();
  await dialog.evaluate(el=>Promise.all(el.getAnimations({subtree:true}).filter(a=>a.effect.getTiming().iterations!==Infinity).map(a=>a.finished)));
  assert.ok(await dialog.evaluate(el=>el.parentElement===document.body && el.contains(document.activeElement)));
  const box = await bounds(dialog,false);
  const controls = dialog.locator(".modal-footer button, .modal-title button, .account-options button, .rail-close");
  assert.ok(await controls.count());
  const checkControls = async () => {
    for (const control of await controls.all()) await bounds(control,!await control.isDisabled());
  };
  await checkControls();
  for (const select of await dialog.locator("select").all()) {
    await select.scrollIntoViewIfNeeded();
    await bounds(select);
    assert.ok(await select.locator("option").count());
  }
  const body = dialog.locator(".modal-body");
  if (await body.count() && await body.evaluate(el=>el.scrollHeight>el.clientHeight)) {
    await body.evaluate(el=>el.scrollTop=el.scrollHeight);
    await checkControls();
    await body.evaluate(el=>el.scrollTop=0);
  }
  return box;
}

async function dismiss(page, opener, title, scene) {
  const depth = await page.locator("dialog[open]").count();
  for (const method of ["close","outside","Escape"]) {
    await opener.click();
    const dialog = page.getByRole("dialog",{name:title,exact:true});
    await layers(page,depth+1);
    const box = await inspect(dialog);
    if (scene==="task") {
      await dialog.locator("select").selectOption("todo");
      assert.equal(await dialog.locator("select").inputValue(),"todo");
      if (method==="close") {
        const heading = await dialog.locator("h2").boundingBox();
        await page.mouse.move(heading.x+3,heading.y+heading.height/2);
        await page.mouse.down();
        await page.mouse.move(1,1,{steps:5});
        await page.mouse.up();
        await layers(page,depth+1);
      }
    }
    if (method==="close") await button(dialog,"关闭").click();
    if (method==="Escape") await page.keyboard.press("Escape");
    if (method==="outside") {
      if (scene==="account") await page.mouse.click(box.right-2,box.top+60);
      else {
        assert.ok(box.left>1 || box.top>1,"no backdrop hit area");
        await page.mouse.click(1,1);
      }
    }
    await dialog.waitFor({state:"detached"});
    await layers(page,depth);
    if (await opener.isVisible()) await opener.click({trial:true});
  }
}

module.exports = async page => {
  const errors=[];
  page.on("pageerror",e=>errors.push(e.message));
  page.on("console",m=>{if(m.type()==="error") errors.push(m.text());});
  page.setDefaultTimeout(4500);
  await page.emulateMedia({reducedMotion:"reduce"});
  for (const [scene,width,height,theme] of cases) {
    await page.setViewportSize({width,height});
    await page.evaluate(theme=>{
      localStorage.removeItem("skiff.preview.v2");
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language","zh");
    },theme);
    await page.reload();
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    await layers(page,0);
    if (scene==="task") {
      await openTasks(page,"zh");
      await dismiss(page,button(page.locator(".tasks-top"),"新建任务"),"新建任务",scene);
    } else if (scene==="avatar") {
      await button(page,"新建派派").click();
      const parent=page.getByRole("dialog",{name:"新建派派"});
      const name=parent.getByLabel("派派名称");
      await name.fill("保留草稿");
      await dismiss(page,button(parent,"更换头像"),"调整头像",scene);
      assert.equal(await name.inputValue(),"保留草稿");
      await button(parent,"关闭").click();
    } else if (scene==="account") {
      await dismiss(page,page.locator(".account-button"),"我的",scene);
    } else {
      await previewDevices(page);
      await button(page.locator(".rail:visible,.mobile-nav:visible"),"设备").click();
      await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:"研发 Mac"}).click();
      const codex=page.locator(".agent-compact-row").filter({has:page.locator(".agent-name",{hasText:"Codex"})});
      const open=async()=>{await codex.locator(".agent-more").click();await button(page.locator(".agent-menu"),"模型设置").click();};
      await open();
      const dialog=page.getByRole("dialog",{name:"模型设置",exact:true});
      await inspect(dialog);
      await dialog.getByLabel("思考",{exact:true}).selectOption("medium");
      await page.keyboard.press("Escape");
      await layers(page,0);
      await open();
      assert.notEqual(await dialog.getByLabel("思考",{exact:true}).inputValue(),"medium");
      await dialog.getByLabel("模型",{exact:true}).selectOption("codex/standard");
      await dialog.getByLabel("思考",{exact:true}).selectOption("high");
      await button(dialog,"保存").click();
      await codex.getByText("codex/standard · 高",{exact:true}).waitFor();
      await open();
      assert.equal(await dialog.getByLabel("模型",{exact:true}).inputValue(),"codex/standard");
      assert.equal(await dialog.getByLabel("思考",{exact:true}).inputValue(),"high");
      await button(dialog,"关闭").click();
    }
    await layers(page,0);
    assert.deepEqual(errors,[]);
    console.log("PASS",scene,width,theme);
  }
  return {errors};
};
