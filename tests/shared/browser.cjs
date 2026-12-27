// The page audits share a fresh browser context, never a developer profile.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');

// Select before launching. A typo must never fall back to every page or to zero pages.
function selectCases(rows, key = row => row.join('-'), selected = process.env.SKIFF_QA_CASE, flag = 'SKIFF_QA_CASE') {
  assert(rows.length, 'No matching cases');
  if (selected === 'all') return rows;
  const match = rows.filter(row => key(row) === selected);
  assert.equal(match.length, 1, 'No matching ' + flag + '. Try ' + flag + '=' + key(rows[0]) + ' or explicitly select all');
  return match;
}
module.exports = {selectCases};

if (require.main === module) (async () => {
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
