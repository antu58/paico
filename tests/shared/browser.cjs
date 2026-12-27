// The page audits share a fresh browser context, never a developer profile.
const assert = require('node:assert/strict');

// Select before launching. A typo must never fall back to every page or to zero pages.
function selectCases(rows, key = row => row.join('-'), selected = process.env.SKIFF_QA_CASE, flag = 'SKIFF_QA_CASE') {
  assert(rows.length, 'No matching cases');
  if (selected === 'all') return rows;
  const match = rows.filter(row => key(row) === selected);
  assert.equal(match.length, 1, 'No matching ' + flag + '. Try ' + flag + '=' + key(rows[0]) + ' or explicitly select all');
  return match;
}
function selectMatrix(...axes) {
  return selectCases(axes.reduce((rows, axis) => rows.flatMap(row => axis.map(value => row.concat(value))), [[]]));
}

// Unbound Host v1 preview devices. Do not open the local CLI installer.
async function previewDevices(page) {
  await page.evaluate(async () => {
    const {api} = await import("/src/api/index.ts");
    if (api.mode !== "preview") throw new Error("Preview only");
    const {fixtureHosts} = await import("/src/hostFixture.ts");
    const {nodes} = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    api.hosts = fixtureHosts({nodes, bots: []});
    const mac = api.hosts.confirmed.nodes.find(node => node.node_id === "node-mac");
    if (mac) mac.capabilities.manage_cli = false;
  });
}

module.exports = {selectCases, selectMatrix, previewDevices};

if (require.main === module) (async () => {
  const { chromium } = require('playwright');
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
