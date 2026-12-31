// Serve npm --prefix apps/web run build:preview on loopback with Playwright on NODE_PATH.
const assert = require("node:assert/strict");
const {writeFileSync} = require("node:fs");
const {join} = require("node:path");
const {chromium} = require("playwright");
const {selectCases} = require("../../shared/browser.cjs");
const url = new URL(process.env.SKIFF_QA_URL);
assert(["localhost", "127.0.0.1", "[::1]"].includes(url.hostname));
const out = process.env.SKIFF_QA_DIR;
const cases = selectCases([
  ...[320, 360, 390, 430, 450].map(width => [width, "en", "dark", 17]),
  [320, "en", "dark", 0], [320, "en", "light", 17], [390, "en", "light", 0],
  [320, "zh", "light", 0], [320, "zh", "dark", 17], [390, "zh", "light", 17], [390, "zh", "dark", 0],
  [320, "en", "light", 17, "long"],
]);
const pages = [".sidebar-search", ".device-list-page", ".notification-page", ".profile-page"];
const taps = [];
const failures = [];

// Range measures the rendered glyphs, including text spilling outside the button.
function measure(button) {
  const box = button.getBoundingClientRect();
  const range = document.createRange();
  const text = button.lastChild;
  range.selectNodeContents(text);
  const fits = box.left >= 0 && box.right <= innerWidth && box.bottom <= innerHeight &&
    [...range.getClientRects()].every(r =>
    r.left >= box.left && r.right <= box.right && r.top >= box.top && r.bottom <= box.bottom);
  const center = r => [r.x + r.width / 2, r.y + r.height / 2];
  function letter(i) {
    range.setStart(text, i);
    range.setEnd(text, i + 1);
    return center(range.getBoundingClientRect());
  }
  return {center:center(box), first:letter(0), last:letter(text.length - 1),
    fits, width:box.width, height:box.height, font:parseFloat(getComputedStyle(button).fontSize)};
}

async function audit(page, config) {
  const [, lang, theme, min, stress] = config;
  const key = config.join("-");
  const labels = lang === "zh" ? ["对话","设备","通知","我的"] : ["Chats","Devices","Notifications","Me"];
  const nav = page.locator(".mobile-nav");
  const buttons = nav.getByRole("button");
  page.setDefaultTimeout(4500);
  await page.addInitScript(({lang, theme}) => {
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
  }, {lang, theme});
  await page.goto(url.href);
  await buttons.last().waitFor();
  if (stress) {
    labels[2] = "Benachrichtigungseinstellungen";
    await buttons.nth(2).evaluate((button, label) => button.lastChild.data = label, labels[2]);
  }
  assert.deepEqual(await buttons.allTextContents(), labels);
  for (const name of labels) assert.equal(await nav.getByRole("button", {name, exact:true}).count(), 1);
  await nav.evaluate(el => el.addEventListener("click", e => {
    el.dataset.hit = e.target.closest("button")?.textContent;
  }, true));
  for (const [i, expected] of labels.entries()) {
    const start = i === 3 ? 0 : 3;
    for (const point of ["center", "first", "last"]) {
      await buttons.nth(start).tap();
      await page.locator(pages[start]).waitFor();
      const box = await buttons.nth(i).evaluate(measure);
      const [x,y] = box[point];
      await page.touchscreen.tap(x,y);
      const hit = await nav.getAttribute("data-hit");
      const active = await nav.locator(".active[aria-current=page]").textContent();
      const index = labels.indexOf(active);
      await page.locator(pages[index]).waitFor();
      const selected = await buttons.nth(index).evaluate(measure);
      const row = {key, expected, point, x, y, hit, active, page:pages[index], box, selected};
      taps.push(row);
      if (hit !== expected || active !== expected ||
          [box,selected].some(b => !b.fits || b.width < 44 || b.height < 44 || b.font < min)) failures.push(row);
      if (point === "center" && i >= 2) {
        await page.screenshot({path:join(out,key+"-"+i+".png"), animations:"disabled"});
      }
    }
  }
}

(async () => {
  for (const min of new Set(cases.map(row => row[3]))) {
    const browser = await chromium.launch({channel:"chrome",
      args:min ? ["--blink-settings=minimumFontSize=17,minimumLogicalFontSize=17"] : []});
    try {
      for (const row of cases.filter(row => row[3] === min)) {
        const [width,,colorScheme] = row;
        const page = await browser.newPage({viewport:{width,height:640}, hasTouch:true, isMobile:true,
          colorScheme, reducedMotion:"reduce"});
        try { await audit(page, row); } finally { await page.close(); }
      }
    } finally { await browser.close(); }
  }
  writeFileSync(join(out,"taps.json"),JSON.stringify(taps,null,2));
  for (const {key,expected,point,hit,active,box,selected} of failures)
    console.error(key,expected,point,{hit,active,fits:box.fits,selectedFits:selected.fits});
  assert.equal(failures.length,0);
  console.log("PASS", cases.length, "cases,", taps.length, "touches");
})().catch(error => { console.error(error); process.exitCode = 1; });
