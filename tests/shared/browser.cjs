// The page audits share a fresh browser context, never a developer profile.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');

(async () => {
  const url = new URL(process.env.SKIFF_QA_URL);
  assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname));
  const audit = require(process.argv[2]);
  const browser = await chromium.launch({channel: 'chrome'});
  try {
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(url.href);
    const result = await audit(page);
    console.log(result);
    assert(!result.failures?.length && !result.errors?.length);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
