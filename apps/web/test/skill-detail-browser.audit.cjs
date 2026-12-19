// Run against preview build: NODE_PATH=/path/to/playwright/node_modules node test/skill-detail-browser.audit.cjs
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-skills-web";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49379/";
mkdirSync(out,{recursive:true});

async function run() {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    headless: true,
  });
  const results = [];
  try {
    for (const theme of ["dark","light"]) for (const lang of ["zh","en"]) {
      const t = (zh,en) => lang==="zh"?zh:en;
      const context = await browser.newContext({viewport:{width:1440,height:1000},locale:t("zh-CN","en-US"),colorScheme:theme,reducedMotion:"reduce",serviceWorkers:"block"});
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror",error => errors.push(error.message));
      await context.addInitScript(({theme,lang})=>{
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language",lang);
      },{theme,lang});
      const detail = page.locator(".skill-detail");
      const more = () => detail.getByRole("button",{name:t("技能更多操作","More skill actions"),exact:true});
      const menu = page.locator(".skill-menu");
      const btn = (zh,en) => detail.getByRole("button",{name:t(zh,en),exact:true});
      const edit = async () => {await more().click();await menu.getByRole("button",{name:t("编辑","Edit"),exact:true}).click();};
      const top = async () => detail.locator(".detail-scroll").evaluate(el=>el.scrollTop=0);
      const shot = async (name,width) => {
        await page.evaluate(()=>document.fonts.ready);
        assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"Document overflow");
        assert.ok(await detail.locator(".detail-inner").evaluate(el=>el.scrollWidth<=el.clientWidth+1),"Detail overflow");
        for (const layer of await page.locator(".skill-menu,dialog[open]").all()) {
          const rect=await layer.boundingBox(), viewport=page.viewportSize();
          assert.ok(rect&&rect.x>=-1&&rect.y>=-1&&rect.x+rect.width<=viewport.width+1&&rect.y+rect.height<=viewport.height+1,"Layer overflow");
        }
        const file=`${theme}-${lang}-${width}-${name}.png`;
        await page.screenshot({path:join(out,file),animations:"disabled"});
        results.push(file);
      };
      const readOnly = async () => {
        await detail.locator(".skill-document .markdown").waitFor();
        assert.equal(await detail.locator("input,textarea").count(),0);
        assert.equal(await detail.locator(".metadata,.eyebrow,.role-picker").count(),0);
        assert.deepEqual(await detail.locator(".skill-tag").allTextContents(),["设计","UI","测试"]);
      };
      try {
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.locator(".rail").getByRole("button",{name:t("技能","Skills"),exact:true}).click();
        await page.locator(".context-sidebar").getByRole("button",{name:t("添加技能","Add skill"),exact:true}).click();
        const catalog=page.locator(".add-skill-modal[open]");
        await catalog.getByRole("searchbox").fill("UI");
        assert.equal(await catalog.locator(".recommended-row").count(),2);
        await catalog.getByRole("button",{name:t("添加 PaiCo设计风格","Add PaiCo Design Style"),exact:true}).click();
        await catalog.locator(".recommended-installed").waitFor();
        await catalog.locator(".modal-title .icon-button").click();
        await edit();
        await detail.getByRole("textbox",{name:t("标签（逗号分隔）","Tags (comma separated)"),exact:true}).fill("设计，UI, 测试 , UI");
        await detail.getByRole("textbox",{name:t("简介","Description"),exact:true}).fill(t(
          "统一界面风格，打磨深浅主题、布局与交互细节。让每个页面保持清晰、克制且易于使用。",
          "Design consistent interfaces with polished themes, layouts, and interactions. Keep every surface clear, restrained, and easy to use."
        ));
        await detail.getByRole("textbox",{name:t("技能正文","Skill content"),exact:true}).fill(t(
          "# 界面设计指南\n\n以清晰的信息层级和舒适的留白构建用户界面。\n\n## 核心原则\n\n- 使用克制的配色、细描边和 `8px` 圆角。\n- [x] 检查深浅主题与不同屏幕尺寸。\n\n> 先验证实际效果，再调整细节。\n\n## 样式示例\n\n```css\n.panel {\n  border: 1px solid var(--line);\n  border-radius: 8px;\n}\n```",
          "# Interface design guide\n\nBuild clear user interfaces with a confident hierarchy and comfortable spacing.\n\n## Core principles\n\n- Use restrained colors, hairline borders, and `8px` corners.\n- [x] Verify both themes and multiple viewport sizes.\n\n> Verify the actual result before adjusting details.\n\n## Style example\n\n```css\n.panel {\n  border: 1px solid var(--line);\n  border-radius: 8px;\n}\n```"
        ));
        await btn("保存","Save").click();
        await readOnly();
        // A linked member fixture exercises the real reading layout; storage is isolated per context.
        await page.evaluate(()=>{
          const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
          const skill=state.skills.find(s=>s.recommended_skill_id==="recommended-paico-design");
          state.bots[0].skill_ids.push(skill.skill_id);
          localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
        });
        await page.reload();
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.locator(".rail").getByRole("button",{name:t("技能","Skills"),exact:true}).click();
        await page.locator(".context-sidebar .list-row").filter({hasText:t("PaiCo设计风格","PaiCo Design Style")}).click();
        await readOnly();
        const verifyStates = async width => {
          await top();
          await shot("read",width);
          await more().click();
          await menu.waitFor();
          await shot("menu",width);
          await page.keyboard.press("Escape");
          assert.equal(await menu.count(),0);
          await edit();
          assert.equal(await more().count(),0);
          assert.equal(await detail.locator("input[type=checkbox]").count(),0);
          await top();
          await shot("edit",width);
          await detail.getByRole("textbox",{name:t("标签（逗号分隔）","Tags (comma separated)"),exact:true}).fill("discarded");
          await btn("取消","Cancel").click();
          await readOnly();
          await top();
        };
        await verifyStates(1440);
        // Inspect file expansion on a full-width viewport too.
        await detail.locator(".skill-reference-row").first().click();
        await detail.locator(".skill-reference-content .markdown").waitFor();
        await detail.locator(".skill-reference-content").scrollIntoViewIfNeeded();
        await shot("reference",1440);
        await detail.locator(".skill-reference-row").first().click();
        if ((theme==="dark"&&lang==="zh") || (theme==="light"&&lang==="en")) {
          await page.setViewportSize({width:390,height:844});
          await verifyStates(390);
        }
        assert.deepEqual(errors,[]);
        console.log(theme,lang,"passed");
      } finally { await context.close(); }
    }
  } finally {
    writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2));
    await browser.close();
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
