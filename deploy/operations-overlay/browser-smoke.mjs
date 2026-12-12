// Run against the configured static output using real Chrome and isolated
// browser contexts. The API is mocked only on this loopback test server.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
import { mkdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const output = path.resolve(process.argv[2] || '/tmp/skiff-ops-overlay-out');
const shots = path.resolve(process.argv[3] || '/tmp/skiff-ops-overlay-shots');
const cloudAgentsOnly = process.argv.includes('--suite=cloud-agents');
const pushOnly = process.argv.includes('--suite=push');
const releaseOnly = process.argv.includes('--suite=release');
const port = Number(process.env.TEST_PORT || 18387);
const loopbackOrigin = `http://127.0.0.1:${port}`;
const runtime = JSON.parse((await readFile(path.join(output, 'skiff/operations/config.js'), 'utf8')).match(/Object.freeze\((.*)\);/)[1]);
const publicUrl = new URL(runtime.operationsURL);
assert.equal(publicUrl.pathname, '/skiff/operations/');
assert.equal(runtime.redirectURI, publicUrl.href);
const origin = publicUrl.origin;
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ? pathToFileURL(process.env.PLAYWRIGHT_MODULE).href : 'playwright');
const profile = { id: 'test-admin', name: '测试管理员', email: 'admin@example.test', email_verified: true, phone_verified: false, is_admin: true, disabled: false, created_at: '2026-01-01' };
const token = 'test-fixture-token';
let admin = true;
let id = 10;
let providers = [
  { id: 'p1', name: '测试供应商', slug: 'test-provider', api: 'openai-completions', base_url: 'https://example.test/v1', api_key_masked: 'sk-****1234', api_key_source: 'custom', has_api_key: true, supports_usage_in_streaming: true, enabled: true },
  { id: 'p2', name: '环境变量供应商', slug: 'env-provider', api: 'openai-completions', base_url: 'https://example.test/api', api_key_env: 'OPENAI_API_KEY', api_key_source: 'env', has_api_key: true, supports_usage_in_streaming: true, enabled: true },
];
let models = [{ id: 'm1', provider_id: 'p1', upstream_id: 'test-model', name: '测试模型', context_window: 128000, max_tokens: 8192, reasoning: true, supported_thinking_levels: ['off', 'low', 'medium', 'high'], default_thinking: 'medium', input: ['text', 'image'], is_default: true, sort_order: 10, enabled: true }];
let skills = [{ id: 's1', slug: 'seed-skill', name: '设计规范', description: '跨平台 UI 设计与交互规则', scope: 'both', source_type: 'builtin_seed', sort_order: 10, enabled: true, tags: ['design'], recommended_roles: ['design'], content: '# 设计规范', files: [{ path: 'references/guide.md', content: '原始参考正文' }, { path: 'references/image.bin', content_base64: 'AAEC' }] }];
const cloudAgentsRoute = '/api/v1/admin/cloud-agents';
const chatDefaultsRoute = '/api/v1/admin/cloud-chat-defaults';
const later = hours => new Date(Date.now() + hours * 3600000).toISOString();
let scannedAt = new Date(Date.now() - 3600000).toISOString();
let runtimeReachable = true;
let cloudAgentReads = 0;
const managedQuotaFixture = [
  { provider: 'bailian', plan: 'token-plan', status: 'available', windows: [
    { name: '5小时窗口', used_percent: 18.2, window_minutes: 300, resets_at: later(2.5) },
    { name: '7天窗口', used_percent: 100, window_minutes: 10080, resets_at: later(93) },
    { name: '月度窗口', used_percent: 5, resets_at: later(-1) },
    { name: '请求次数' },
  ] },
  { provider: 'bailian', plan: 'coding-plan', status: 'stale', updated_at: later(-1), windows: [
    { name: '5小时窗口', used_percent: 34, window_minutes: 300, resets_at: later(2) },
  ] },
  { provider: 'bailian', plan: 'api', status: 'available', balance: { amount: '12.345678', currency: 'CNY' } },
];
let managedQuota = structuredClone(managedQuotaFixture);
const cloudAgents = [
  { engine: 'pi', name: '默认', is_builtin: true, protected: true, enabled: true, found: true, runnable: true, available: true, status: 'available', model_count: 3, default_model: 'gpt-5.2', default_thinking: 'medium', models: [{id:'gpt-5.2',name:'GPT-5.2',supported_thinking_levels:['low','medium'],default_thinking:'medium'},{id:'gpt-5-mini',name:'GPT-5 mini',supported_thinking_levels:['off'],default_thinking:'off'},{id:'chat-basic',name:'基础模型'}] },
  { engine: 'codex', name: 'Codex', enabled: false, found: true, runnable: true, available: true, status: 'available', version: '0.117.0', model_count: 4, default_model: 'gpt-5.3-codex', default_thinking:'high', models:[{id:'gpt-5.3-codex',supported_thinking_levels:['high'],default_thinking:'high'},{id:'gpt-5-codex',supported_thinking_levels:['low','high'],default_thinking:'low'}], quota: { scope: 'shared', windows: [{ name: '5h', used_percent: 24, resets_at: later(2.5) }, { name: '7d', used_percent: 18, resets_at: later(70) }] } },
  { engine: 'claude', name: 'Claude Code', enabled: true, found: true, runnable: false, available: false, status: 'unavailable', version: '2.1.78', model_count: 0 },
  { engine: 'agy', name: 'Agy', enabled: true, found: true, runnable: true, available: true, status: 'available', version: '1.20.3', model_count: 8, default_model: 'gemini-3.1-pro', default_thinking:'high', models:[{id:'gemini-3.1-pro',supported_thinking_levels:['low','high'],default_thinking:'high'},{id:'gemini-flash',supported_thinking_levels:['low'],default_thinking:'low'}], quota: { scope: 'shared', windows: [{ group: 'Gemini Models', name: '5h', used_percent: 39, resets_at: later(3) }, { group: 'Claude and GPT models', name: '5h', used_percent: 100, resets_at: later(1) }, { group: 'Gemini Models', name: '7d', used_percent: 9, resets_at: later(48) }, { group: 'Claude and GPT models', name: '7d', used_percent: 57, resets_at: later(94) }] } },
  { engine: 'zcode', name: 'ZCode', enabled: false, found: false, runnable: false, available: false, status: 'not_installed', model_count: 0 },
].map(agent => ({ is_builtin: false, protected: false, ...agent, installation_path: '/private/test-fixture-agent', credential: 'fixture-secret-not-for-display' }));
let userManagedModels = true;
let execDefaults = {engine:'pi',model:'',thinking:''};
let chatDefaults = {engine:'pi',model:'',thinking:''};
const cloudAgentsResponse = () => {
  const selected = cloudAgents.find(agent => agent.engine === chatDefaults.engine);
  const effectiveModel = chatDefaults.model || selected.default_model || '';
  const effectiveThinking = chatDefaults.thinking || selected.models?.find(model => model.id === effectiveModel)?.default_thinking || '';
  const available = selected.available && (selected.engine === 'pi' ? selected.enabled : runtimeReachable);
  return { scanned_at: scannedAt, runtime_reachable: runtimeReachable,
    agents: cloudAgents.map(agent => agent.engine === 'pi' ? { ...agent, shared_quota: managedQuota } : { ...agent, available: agent.available && runtimeReachable }),
    user_managed_models: userManagedModels,
    exec_defaults: {...execDefaults, effective_engine:execDefaults.engine, effective_model:execDefaults.model, effective_thinking:execDefaults.thinking, available:true},
    chat_defaults: {...chatDefaults,effective_engine:selected.engine,effective_model:effectiveModel,effective_thinking:effectiveThinking,available}
  };
};
const zipFixture = Buffer.from('UEsDBBQAAAAAAG8IiF3TfsnZDgAAAA4AAAAIAAAAU0tJTEwubWQjIEltcG9ydGVkIFpJUFBLAwQUAAAAAABvCIhdMehfCwUAAAAFAAAAEwAAAHJlZmVyZW5jZXMvZ3VpZGUubWRHdWlkZVBLAQIUAxQAAAAAAG8IiF3TfsnZDgAAAA4AAAAIAAAAAAAAAAAAAACAAQAAAABTS0lMTC5tZFBLAQIUAxQAAAAAAG8IiF0x6F8LBQAAAAUAAAATAAAAAAAAAAAAAACAATQAAAByZWZlcmVuY2VzL2d1aWRlLm1kUEsFBgAAAAACAAIAdwAAAGoAAAAAAA==', 'base64');
const seen = [];
const errors = [];
let adminReads = 0;
let releaseReads = 0;
const releaseApp = {app_id:'skiff',name:'派派协作（PaiCo）',description:'',default_channel:'stable',public_enabled:true,created_at:'2026-12-10T00:00:00Z',updated_at:'2026-12-10T00:00:00Z'};
const releaseArtifact = {id:'artifact-test',filename:'PaiCo-1.2.0-mac.zip',kind:'zip',arch:'universal',size_bytes:128*1024*1024,sha256:'a'.repeat(64),sha512:'b'.repeat(88),download_url:'/v1/public/apps/skiff/artifacts/artifact-test/download'};
const releaseFixture = [
  {id:'release-draft',version:'1.3.0',build_number:130,release_notes:'修复同步与通知问题',status:'draft',artifacts:[]},
  {id:'release-stable',version:'1.2.0',build_number:120,release_notes:'改进工作台体验',status:'published',published_at:'2026-12-10T00:00:00Z',artifacts:[releaseArtifact]}
].map(release=>({app_id:'skiff',platform:'macos',arch:'universal',channel:'stable',min_supported_version:'',force_update:false,external_url:'',created_by:'test-admin',created_at:'2026-12-10T00:00:00Z',updated_at:'2026-12-10T00:00:00Z',...release}));
const json = (res, data, status = 200) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(data)); };
const summarize = skill => { const { files, ...rest } = skill; return { ...rest, reference_count: files.length, references: files.map(file => ({ path: file.path })) }; };
const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.ico': 'image/x-icon' };

const server = createServer(async (req, res) => {
  try {
    const url = new URL(req.url, origin);
    const route = url.pathname;
    if (route === '/favicon-smoke-probe') {
      res.writeHead(200, { 'Content-Type': 'text/html' });
      return res.end('<!doctype html><html><body><img src="/skiff/operations/favicon.svg"><img src="/skiff/operations/favicon.ico"></body></html>');
    }
    if (route === '/api/capabilities') return json(res, { identity_provider_management_enabled: true });
    if (route === '/oauth2/token') return json(res, { access_token: token, expires_in: 3600 });
    if (route === '/oauth2/browser-session') return json(res, { protocol_version: 1, active: true });
    if (route === '/identity-api/api/me') return json(res, { ...profile, is_admin: admin });
    // The default users panel can load while a hash-specific panel initializes.
    if (route === '/admin/users') {
      assert.equal(admin, true);
      assert.equal(req.headers.authorization, `Bearer ${token}`);
      return json(res, {users:[],total:0});
    }
    if (route.startsWith('/release/v1/admin/')) {
      assert.equal(admin, true);
      assert.equal(req.headers.authorization, `Bearer ${token}`);
      releaseReads++;
      if (route === '/release/v1/admin/apps') return json(res, {apps:[releaseApp]});
      if (route === '/release/v1/admin/apps/skiff/releases') return json(res, {releases:releaseFixture});
      if (route === '/release/v1/admin/apps/skiff/releases/release-draft/artifacts' && req.method === 'POST') {
        const chunks = [];
        for await (const chunk of req) chunks.push(chunk);
        assert.match(req.headers['content-type'], /^multipart\/form-data; boundary=/);
        const form = await new Response(Buffer.concat(chunks), {headers:{'Content-Type':req.headers['content-type']}}).formData();
        const file = form.get('file');
        assert.equal(file.name, 'PaiCo-fixture.zip');
        assert.deepEqual(Buffer.from(await file.arrayBuffer()), zipFixture);
        const artifact = {...releaseArtifact,id:'artifact-draft',filename:file.name,size_bytes:file.size};
        releaseFixture[0].artifacts = [artifact];
        seen.push({route,method:req.method,payload:{filename:file.name,size:file.size},contentType:req.headers['content-type']});
        return json(res, {artifact}, 201);
      }
      throw Error(`Unhandled Release fixture: ${req.method} ${route}`);
    }
    if (route === '/release/v1/public/apps/skiff/check') {
      assert.equal(req.headers.authorization, undefined);
      assert.equal(req.headers.cookie, undefined);
      assert.equal(url.searchParams.get('current_version'), '1.0.0');
      const {id:release_id,version,build_number,channel,platform,arch,release_notes,published_at,artifacts} = releaseFixture[1];
      return json(res, {current_version:'1.0.0',has_update:true,force_update:false,latest:{release_id,version,build_number,channel,platform,arch,release_notes,published_at,artifacts}});
    }
    if (route.startsWith('/push/v1/admin/')) {
      assert.equal(admin, true);
      assert.equal(req.headers.authorization, `Bearer ${token}`);
      if (route === '/push/v1/admin/apps') return json(res, {apps:[{app_id:'skiff',name:'派派协作 · PaiCo',enabled:true,created_at:'2026-12-09T00:00:00Z',updated_at:'2026-12-09T00:00:00Z'}]});
      if (route === '/push/v1/admin/apps/skiff/channels') return json(res, {channels:[]});
      if (route === '/push/v1/admin/apps/skiff/templates') return json(res, {templates:[]});
      if (route === '/push/v1/admin/deliveries') return json(res, {deliveries:[]});
      throw Error(`Unhandled Push fixture: ${req.method} ${route}`);
    }
    if (route.startsWith('/api/v1/admin/')) {
      assert.equal(admin, true);
      assert.equal(req.headers.authorization, `Bearer ${token}`);
      if (req.method === 'GET') adminReads++;
      let payload = {};
      if (req.method !== 'GET' && req.method !== 'DELETE') {
        const chunks = [];
        for await (const chunk of req) chunks.push(chunk);
        const buffer = Buffer.concat(chunks);
        if (req.headers['content-type']?.startsWith('multipart/form-data; boundary=')) {
          const multipart = await new Response(buffer, { headers: { 'Content-Type': req.headers['content-type'] } }).formData();
          const file = multipart.get('file');
          payload = Object.fromEntries([...multipart.entries()].filter(([key]) => key !== 'file'));
          if (file.name === 'imported.zip') {
            assert.deepEqual(Buffer.from(await file.arrayBuffer()), zipFixture);
            payload.content = '# Imported ZIP';
          } else {
            assert.equal(file.name, 'imported.md');
            assert.equal(await file.text(), '# Imported');
            payload.content = await file.text();
          }
          payload.source_type = 'upload';
        } else {
          assert.equal(req.headers['content-type'], 'application/json');
          if (route === `${cloudAgentsRoute}/rescan`) {
            assert.equal(buffer.length, 0);
          } else payload = JSON.parse(buffer.toString());
        }
        seen.push({ route, method: req.method, payload, contentType: req.headers['content-type'] });
      }
      if (route === cloudAgentsRoute && req.method === 'GET') {
        cloudAgentReads++;
        return json(res, cloudAgentsResponse());
      }
      if (route === `${cloudAgentsRoute}/rescan` && req.method === 'POST') {
        if (runtimeReachable) scannedAt = new Date().toISOString();
        return json(res, cloudAgentsResponse());
      }
      if (route === chatDefaultsRoute && req.method === 'PATCH') {
        if (typeof payload.user_managed_models === 'boolean') {
          userManagedModels = payload.user_managed_models;
          return json(res,cloudAgentsResponse());
        }
        if(payload.exec) {execDefaults = payload.exec; return json(res,cloudAgentsResponse())}
        assert.deepEqual(Object.keys(payload), ['engine','model','thinking']);
        const agent = cloudAgents.find(agent => agent.engine === payload.engine);
        if (agent?.is_builtin && !agent.enabled) {
          return json(res, { code: 'CLOUD_BUILTIN_CLOSED', error: 'test-fixture-only error' }, 409);
        }
        assert.ok(agent?.found && agent?.available && (agent.is_builtin || runtimeReachable));
        const model = agent.models?.find(model => model.id === (payload.model || agent.default_model));
        assert.ok(!payload.model || model);
        assert.ok(!payload.thinking || model?.supported_thinking_levels?.includes(payload.thinking));
        chatDefaults = {...payload};
        return json(res,cloudAgentsResponse());
      }
      if (route.startsWith(`${cloudAgentsRoute}/`) && req.method === 'PATCH') {
        const agent = cloudAgents.find(agent => route === `${cloudAgentsRoute}/${agent.engine}`);
        assert.ok(agent);
        assert.deepEqual(Object.keys(payload), ['enabled']);
        assert.equal(typeof payload.enabled, 'boolean');
        assert.ok(!payload.enabled || agent.is_builtin || agent.available);
        if (agent.is_builtin && !payload.enabled && (chatDefaults.engine === 'pi' || !runtimeReachable)) {
          return json(res, { code: 'DEFAULT_CHAT_ENGINE_IN_USE', error: 'test-fixture-only error /private/test-fixture-agent' }, 409);
        }
        agent.enabled = payload.enabled;
        return json(res, cloudAgentsResponse());
      }
      if (route === '/api/v1/admin/llm/config') {
        const model = models.find(model => model.is_default);
        return json(res, { version: 'fixture', default_model: model ? `${providers.find(provider => provider.id === model.provider_id).slug}/${model.upstream_id}` : '', providers, models });
      }
      const llm = route.match(/^\/api\/v1\/admin\/llm\/(providers|models)(?:\/([^/]+))?$/);
      if (llm) {
        const items = llm[1] === 'providers' ? providers : models;
        const index = items.findIndex(item => item.id === llm[2]);
        if (llm[1] === 'models' && payload.is_default) models.forEach(model => model.is_default = false);
        if (req.method === 'POST') { const created = { ...payload, id: String(++id) }; delete created.api_key; items.push(created); return json(res, created, 201); }
        if (req.method === 'PATCH') { assert.ok(index >= 0); Object.assign(items[index], payload); delete items[index].api_key; return json(res, items[index]); }
        if (req.method === 'DELETE') { assert.ok(index >= 0); items.splice(index, 1); res.writeHead(204); return res.end(); }
      }
      const recommended = route.match(/^\/api\/v1\/admin\/recommended-skills(?:\/([^/]+))?$/);
      if (recommended) {
        const index = skills.findIndex(skill => skill.id === recommended[1]);
        if (req.method === 'GET') return json(res, recommended[1] ? skills[index] : skills.map(summarize));
        if (req.method === 'POST') {
          const created = { id: String(++id), files: [], enabled: true, sort_order: 100, source_type: payload.source_ref ? 'external' : 'manual', name: payload.slug, description: '', content: '# Imported online', ...payload };
          skills.push(created); return json(res, created, 201);
        }
        if (req.method === 'PATCH') {
          assert.ok(index >= 0);
          const { files, ...rest } = payload;
          const references = new Map(skills[index].files.map(file => [file.path, file]));
          for (const file of files || []) { if (file.delete) references.delete(file.path); else references.set(file.path, file); }
          Object.assign(skills[index], rest, { files: [...references.values()] });
          return json(res, summarize(skills[index]));
        }
        if (req.method === 'DELETE') { assert.ok(index >= 0); skills.splice(index, 1); res.writeHead(204); return res.end(); }
      }
      throw Error(`Unhandled mock API: ${req.method} ${route}`);
    }
    const file = path.resolve(output, `.${route.endsWith('/') ? route + 'index.html' : route}`);
    if (!file.startsWith(`${output}/`)) throw Error('Invalid static path');
    const body = await readFile(file);
    res.writeHead(200, { 'Content-Type': types[path.extname(file)] || 'application/octet-stream' });
    res.end(body);
  } catch (error) {
    if (error.code === 'ENOENT') { res.writeHead(404); res.end(); return; }
    errors.push(String(error));
    json(res, { error: String(error) }, 500);
  }
});
await new Promise(resolve => server.listen(port, '127.0.0.1', resolve));
await mkdir(shots, { recursive: true });
const browser = await chromium.launch({ channel: 'chrome', headless: true });
// Exercise the exact rendered public origin (including HTTPS :8443) without
// contacting any deployed server or touching the user's browser profile.
async function isolatedContext(options = {}) {
  const context = await browser.newContext({ ...options, serviceWorkers: 'block' });
  await context.route('**/*', async route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    const response = await route.fetch({
      url: loopbackOrigin + url.pathname + url.search, maxRedirects: 0,
    });
    await route.fulfill({ response });
  });
  return context;
}
const context = await isolatedContext({ viewport: { width: 1440, height: 960 }, colorScheme: 'light' });
const page = await context.newPage();
page.setDefaultTimeout(8000);
page.on('pageerror', error => errors.push(String(error)));
const waitText = text => page.getByText(text, { exact: true }).first().waitFor();
const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
const row = text => page.getByRole('row').filter({ hasText: text });
const dialog = () => page.getByRole('dialog').filter({ visible: true });
const escapeRegExp = value => value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const field = label => dialog().getByLabel(new RegExp(`^${escapeRegExp(label)}(?:\\s*\\*)?$`));
const fill = (label, value) => field(label).fill(value);
const screenshot = async name => {
  // Let Chrome paint the resized viewport before capturing fixed headers.
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  return page.screenshot({ path: path.join(shots, `${name}.png`), animations: 'disabled' });
};
const done = async text => { await waitText(text); await dialog().waitFor({ state: 'hidden' }); };

async function smokeFavicons() {
  for (const document of ['404.html', '']) {
    const [favicon] = await Promise.all([
      page.waitForResponse(response => response.url() === new URL('favicon.svg', publicUrl).href),
      page.goto(new URL(document, publicUrl).href),
    ]);
    assert.equal(favicon.status(), 200);
    const links = await page.locator('link[rel="icon"]').evaluateAll(elements => elements.map(link => ({ href: link.href, type: link.type })));
    assert.deepEqual(links, [
      { href: new URL('favicon.ico', publicUrl).href, type: 'image/x-icon' },
      { href: new URL('favicon.svg', publicUrl).href, type: 'image/svg+xml' },
    ]);
  }
  // Load both icons as images on the loopback fixture. Chrome handles ICO
  // requests specially (direct navigation may download them and Playwright
  // routing may omit them), so exercise that decoder directly on loopback.
  const formats = [['favicon.svg', 'image/svg+xml'], ['favicon.ico', 'image/x-icon']];
  const probeContext = await browser.newContext({ serviceWorkers: 'block' });
  try {
    const probe = await probeContext.newPage();
    await probe.goto(loopbackOrigin + '/favicon-smoke-probe');
    for (const [index, [name, type]] of formats.entries()) {
      const expected = await readFile(new URL('brand/' + name, import.meta.url));
      const response = await fetch(loopbackOrigin + publicUrl.pathname + name);
      assert.equal(response.status, 200);
      assert.equal(response.headers.get('Content-Type'), type);
      assert.equal(createHash('sha256').update(Buffer.from(await response.arrayBuffer())).digest('hex'), createHash('sha256').update(expected).digest('hex'));
      assert.ok(await probe.locator('img').nth(index).evaluate(async img => { await img.decode(); return img.naturalWidth > 0; }));
    }
    await probe.screenshot({ path: path.join(shots, 'operations-favicons.png') });
  } finally {
    await probeContext.close();
  }
  console.log('PASS: operations entry and 404 favicon links, browser decoding and SHA-256');
}

async function smokeCloudAgents() {
  await page.setViewportSize({ width: 1440, height: 1300 });
  await page.emulateMedia({ colorScheme: 'light' });
  await page.goto(`${origin}/skiff/operations/#skiff-cloud-agents-panel`);
  await page.getByRole('heading', { name: '云端智能体' }).waitFor();
  const navigation = page.getByRole('navigation', { name: '运维控制台导航' });
  await navigation.getByText('云端智能体', { exact: true }).waitFor();
  await row('Agy').waitFor();
  await page.getByRole('heading',{name:'平台默认对话引擎'}).waitFor();
  const engineField = page.getByLabel('默认对话引擎',{exact:true});
  const modelField = page.getByLabel('默认模型',{exact:true});
  const thinkingField = page.getByLabel('思考强度',{exact:true});
  const save = button('保存默认配置');
  const builtin = row('内置托管');
  const builtinSwitch = builtin.getByRole('switch', { name: '对用户开放 默认（内置托管）' });
  const mode = page.getByRole('switch',{name:'用户自行配置模型'});
  assert.equal(await mode.isChecked(),true);
  await mode.click();
  await page.waitForFunction(()=>!document.querySelector('.cloud-model-mode input').checked);
  await button('执行').click();
  await page.getByLabel('默认执行引擎',{exact:true}).selectOption('agy');
  await save.click();
  await page.waitForFunction(()=>document.querySelector('.cloud-chat-defaults-form button').disabled);
  await screenshot('cloud-policy-exec');
  await mode.click();
  await button('对话').click();
  await engineField.waitFor();
  assert.equal(await mode.isChecked(),true);
  assert.equal(execDefaults.engine,'agy');
  await mode.click();
  await page.waitForFunction(()=>!document.querySelector('.cloud-model-mode input').checked);
  const replacementRequired = '请先保存可用的平台默认对话引擎，再关闭内置托管';
  assert.equal(await engineField.inputValue(),'pi');
  assert.equal(await modelField.inputValue(),'');
  assert.ok(await modelField.locator('option[value=""]').textContent().then(text=>text.includes('GPT-5.2')));
  assert.ok(await engineField.locator('option[value="claude"]').isDisabled());
  assert.ok(await engineField.locator('option[value="zcode"]').isDisabled());
  assert.ok(await builtinSwitch.isChecked());
  await builtinSwitch.click();
  await waitText(replacementRequired);
  // The modal hides the background row from the accessibility tree.
  assert.ok(await page.locator('input[aria-label="对用户开放 默认（内置托管）"]').isChecked());
  assert.deepEqual(seen.at(-1), { route: `${cloudAgentsRoute}/pi`, method: 'PATCH', payload: { enabled: false }, contentType: 'application/json' });
  await screenshot('cloud-agents-00-default-conflict');
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.setViewportSize({ width: 390, height: 844 });
  const conflictDialog = dialog();
  const conflictBounds = await conflictDialog.boundingBox();
  assert.ok(conflictBounds.x >= 0 && conflictBounds.x + conflictBounds.width <= 390 && conflictBounds.y >= 0 && conflictBounds.y + conflictBounds.height <= 844);
  await screenshot('cloud-agents-00-conflict-mobile-dark');
  await button('关闭', conflictDialog).last().click();
  await conflictDialog.waitFor({state:'hidden'});
  await page.setViewportSize({ width: 1440, height: 1300 });
  await page.emulateMedia({ colorScheme: 'light' });
  await modelField.selectOption('chat-basic');
  assert.ok(await thinkingField.isDisabled());
  await modelField.selectOption('gpt-5.2');
  await thinkingField.selectOption('low');
  await engineField.selectOption('agy');
  assert.equal(await modelField.inputValue(),'');
  assert.equal(await thinkingField.inputValue(),'');
  await modelField.selectOption('gemini-flash');
  await thinkingField.selectOption('low');
  await screenshot('cloud-agents-00-draft');
  await save.click();
  await waitText('已保存平台默认对话引擎，所有派派后续对话将自动生效');
  assert.deepEqual(seen.at(-1),{route:chatDefaultsRoute,method:'PATCH',payload:{engine:'agy',model:'gemini-flash',thinking:'low'},contentType:'application/json'});
  await screenshot('cloud-agents-00b-saved');
  await page.reload();
  await engineField.waitFor();
  assert.equal(await engineField.inputValue(),'agy');
  assert.equal(await modelField.inputValue(),'gemini-flash');
  assert.equal(await thinkingField.inputValue(),'low');
  await page.getByText('当前生效：Agy / gemini-flash / 低',{exact:true}).waitFor();
  assert.deepEqual(await page.getByRole('columnheader').allTextContents(), ['智能体', '状态', '版本', '可用模型', '共享剩余用量', '对用户开放']);
  for (const label of ['默认', '托管模型可用', '内置托管', '3 个托管模型', 'gpt-5.2']) {
    await builtin.getByText(label, { exact: true }).waitFor();
  }
  assert.equal(await builtin.locator('.cloud-agent-quota-group').count(), 3);
  const tokenPlan = builtin.locator('.cloud-agent-quota-group').filter({ hasText: '百炼 · Token Plan' });
  const codingPlan = builtin.locator('.cloud-agent-quota-group').filter({ hasText: '百炼 · Coding Plan' });
  const apiPlan = builtin.locator('.cloud-agent-quota-group').filter({ hasText: '百炼 · API 按量' });
  assert.equal(await tokenPlan.getByRole('progressbar').count(), 2);
  for (const label of ['5小时', '7天', '81.8%', '0%', '额度未知', '月度窗口', '95%', '上次记录 · 已过重置时间']) {
    await tokenPlan.getByText(label, { exact: true }).waitFor();
  }
  assert.equal(await tokenPlan.getByText('81.8%', { exact: true }).getAttribute('title'), '已使用 18.2%');
  assert.equal(await tokenPlan.getByText(/后重置$/).count(), 2);
  assert.ok(await tokenPlan.getByText(/后重置$/).first().getAttribute('title'));
  await codingPlan.getByText('数据已过期 · 上次记录', { exact: true }).waitFor();
  await codingPlan.getByText('66%', { exact: true }).waitFor();
  assert.equal(await codingPlan.getByRole('progressbar').count(), 0);
  await apiPlan.getByText('剩余余额 12.345678 CNY', { exact: true }).waitFor();
  assert.equal(await apiPlan.getByRole('progressbar').count(), 0);
  const assertBuiltinQuotaFits = () => builtin.locator('.cloud-agent-quota-group').evaluateAll(groups => groups.every(group => {
    return group.scrollWidth <= group.clientWidth + 1 && group.scrollHeight <= group.clientHeight + 1 &&
      [...group.querySelectorAll('span')].every(text => text.scrollWidth <= text.clientWidth + 1);
  }));
  const codex = row('Codex');
  const agy = row('Agy');
  const claude = row('Claude Code');
  const zcode = row('ZCode');
  await codex.getByText('已就绪', { exact: true }).waitFor();
  await claude.getByText('已安装 · 未就绪', { exact: true }).waitFor();
  const notInstalled = zcode.getByText('未安装', { exact: true });
  await notInstalled.waitFor();
  assert.notEqual(await notInstalled.evaluate(node => getComputedStyle(node).color), 'rgb(255, 255, 255)', 'The subtle outline badge must be readable on the light surface');
  const switchFor = name => page.getByRole('switch', { name: `对用户开放 ${name}`, exact: true });
  assert.ok(await switchFor('ZCode').isDisabled());
  assert.equal(await switchFor('Claude Code').isDisabled(), false, 'Enabled but unavailable agents can still be closed');
  assert.equal(await switchFor('Codex').isChecked(), false);
  assert.equal(await codex.locator('.cloud-agent-quota-group').count(), 1);
  assert.equal(await codex.getByRole('progressbar').count(), 2);
  await codex.getByText('76%', { exact: true }).waitFor();
  await codex.getByText('82%', { exact: true }).waitFor();
  assert.equal(await agy.locator('.cloud-agent-quota-group').count(), 2);
  const gemini = agy.locator('.cloud-agent-quota-group').filter({ hasText: 'Gemini Models' });
  const claudeGPT = agy.locator('.cloud-agent-quota-group').filter({ hasText: 'Claude and GPT models' });
  await gemini.getByText('61%', { exact: true }).waitFor();
  await gemini.getByText('91%', { exact: true }).waitFor();
  await claudeGPT.getByText('0%', { exact: true }).waitFor();
  await claudeGPT.getByText('43%', { exact: true }).waitFor();
  assert.equal(await agy.getByRole('progressbar').count(), 4);
  assert.equal(await agy.getByText(/后重置$/).count(), 4);
  assert.doesNotMatch(await page.locator('body').innerText(), /private\/test-fixture-agent|fixture-secret-not-for-display/);
  const tableScroll = await page.locator('.cloud-agents-panel .nb-list-scroll').boundingBox();
  const lastRow = await zcode.boundingBox();
  assert.ok(lastRow.y + lastRow.height <= tableScroll.y + tableScroll.height, 'Desktop tall viewport must show the complete table');
  assert.ok(await page.locator('.cloud-agents-panel .nb-list-scroll').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'Desktop page must not overflow horizontally');
  assert.ok(await assertBuiltinQuotaFits(), 'Desktop shared quota rows must not clip');
  await screenshot('cloud-agents-01-desktop');

  await page.emulateMedia({ colorScheme: 'dark' });
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('.cloud-agents-panel')).backgroundColor !== 'rgb(255, 255, 255)');
  await screenshot('cloud-agents-02-desktop-dark');
  await page.emulateMedia({ colorScheme: 'light' });
  // Verify the adjacent menu navigation, not just direct hash entry.
  await navigation.getByText('模型配置', { exact: true }).click();
  await waitText('测试供应商');
  await navigation.getByText('云端智能体', { exact: true }).click();
  await row('Agy').waitFor();
  await builtinSwitch.click();
  await waitText('已关闭云电脑智能体');
  assert.equal(await builtinSwitch.isChecked(), false);
  assert.ok(await engineField.locator('option[value="pi"]').isDisabled());
  await page.reload();
  await builtinSwitch.waitFor();
  assert.equal(await builtinSwitch.isChecked(), false);
  await page.getByText('当前生效：Agy / gemini-flash / 低',{exact:true}).waitFor();
  await screenshot('cloud-agents-02b-builtin-closed');
  cloudAgents[0].available = false;
  await builtinSwitch.click();
  await waitText('已开放云电脑智能体');
  assert.ok(await builtinSwitch.isChecked());
  assert.ok(await engineField.locator('option[value="pi"]').isDisabled(), 'A managed agent can be opened before its models are ready');
  cloudAgents[0].available = true;
  await switchFor('Codex').click();
  await waitText('已开放云电脑智能体');
  await page.waitForFunction(() => document.querySelector('input[aria-label="对用户开放 Codex"]')?.checked === true);
  assert.ok(await switchFor('Codex').isChecked());
  assert.deepEqual(seen.at(-1), { route: `${cloudAgentsRoute}/codex`, method: 'PATCH', payload: { enabled: true }, contentType: 'application/json' });
  await screenshot('cloud-agents-03-enabled');
  await switchFor('Agy').click();
  await waitText('已关闭云电脑智能体');
  await page.getByText('当前生效：Agy / gemini-flash / 低',{exact:true}).waitFor();
  assert.equal(await switchFor('Agy').isChecked(), false);
  assert.deepEqual(seen.at(-1).payload, { enabled: false });
  assert.equal(seen.at(-1).route, `${cloudAgentsRoute}/agy`);
  await screenshot('cloud-agents-04-disabled');
  await switchFor('Claude Code').click();
  await page.waitForFunction(() => {
    const input = document.querySelector('input[aria-label="对用户开放 Claude Code"]');
    return input?.disabled && !input?.checked;
  });
  assert.ok(await switchFor('Claude Code').isDisabled());

  const previousScan = scannedAt;
  managedQuota[0].windows[0].used_percent = 36.5;
  managedQuota[1].status = 'available';
  managedQuota[1].expires_at = later(-0.5);
  await button('重新扫描').click();
  await page.getByText(/^扫描完成 · /).waitFor();
  assert.notEqual(scannedAt, previousScan);
  assert.deepEqual(seen.at(-1), { route: `${cloudAgentsRoute}/rescan`, method: 'POST', payload: {}, contentType: 'application/json' });
  await page.getByText(`扫描时间：${new Date(scannedAt).toLocaleString('zh-CN')}`, { exact: true }).waitFor();
  await tokenPlan.getByText('63.5%', { exact: true }).waitFor();
  await codingPlan.getByText('数据已过期 · 上次记录', { exact: true }).waitFor();
  await screenshot('cloud-agents-05-rescan');

  runtimeReachable = false;
  managedQuota = [
    { provider: 'bailian', plan: 'token-plan', status: 'permission_denied' },
    { provider: 'bailian', plan: 'coding-plan', status: 'no_data' },
    { provider: 'bailian', plan: 'api', status: 'unsupported' },
  ];
  await button('重新扫描').click();
  await waitText('云端运行时暂不可达，当前显示持久化配置');
  await waitText('当前平台默认配置暂不可用，请选择就绪的智能体和模型。');
  await page.getByText('当前配置：Agy / gemini-flash / 低',{exact:true}).waitFor();
  await tokenPlan.getByText('额度查询未授权', { exact: true }).waitFor();
  await codingPlan.getByText('暂无共享额度数据', { exact: true }).waitFor();
  await apiPlan.getByText('不支持查询共享额度', { exact: true }).waitFor();
  assert.ok(await save.isDisabled());
  assert.ok(await switchFor('Codex').isChecked(), 'Persisted config remains visible while the runtime is unreachable');
  await builtinSwitch.click();
  await waitText(replacementRequired);
  assert.ok(await builtinSwitch.isChecked());
  await screenshot('cloud-agents-06-runtime-unreachable');
  await button('关闭', dialog()).last().click();
  runtimeReachable = true;
  managedQuota = [{ provider: 'bailian', status: 'not_configured' }];
  await button('重新扫描').click();
  await page.getByText('云端运行时暂不可达，当前显示持久化配置').waitFor({ state: 'hidden' });
  await builtin.getByText('待配置额度来源', { exact: true }).waitFor();
  managedQuota = structuredClone(managedQuotaFixture);
  // Countdown updates are local, and foreground revalidation is event-driven.
  const readsBeforeFocus = cloudAgentReads;
  await Promise.all([
    page.waitForResponse(response => response.url() === origin + cloudAgentsRoute && response.request().method() === 'GET'),
    page.evaluate(() => window.dispatchEvent(new Event('online')))
  ]);
  // A fresh endpoint read is made on foreground revalidation.
  assert.ok(cloudAgentReads > readsBeforeFocus);
  await page.locator('.global-notice').waitFor({ state: 'hidden' });

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('heading',{name:'平台默认对话引擎'}).scrollIntoViewIfNeeded();
  assert.ok(await page.locator('.cloud-agents-panel .nb-list-scroll').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'Mobile page must not overflow horizontally');
  await screenshot('cloud-agents-07-mobile-defaults-light');
  await page.emulateMedia({colorScheme:'dark'});
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('.cloud-agents-panel')).backgroundColor !== 'rgb(255, 255, 255)');
  await screenshot('cloud-agents-07b-mobile-defaults-dark');
  await page.emulateMedia({colorScheme:'light'});
  await builtin.scrollIntoViewIfNeeded();
  assert.ok(await assertBuiltinQuotaFits(), 'Mobile shared quota rows must not clip');
  await screenshot('cloud-agents-07c-mobile-managed-light');
  await page.emulateMedia({ colorScheme: 'dark' });
  await screenshot('cloud-agents-07d-mobile-managed-dark');
  await agy.scrollIntoViewIfNeeded();
  await screenshot('cloud-agents-08-mobile-quota-dark');
  await page.emulateMedia({ colorScheme: 'light' });

  await page.setViewportSize({ width: 1440, height: 960 });
  // Another administrator may close Pi while this form still shows it open.
  await engineField.selectOption('pi');
  cloudAgents[0].enabled = false;
  await save.click();
  await waitText('请先开放内置托管，再设为平台默认对话引擎');
  await button('关闭', dialog()).last().click();
  await page.waitForFunction(() => document.querySelector('input[aria-label="对用户开放 默认（内置托管）"]')?.checked === false);
  assert.ok(await engineField.locator('option[value="pi"]').isDisabled());
  await page.getByText('当前生效：Agy / gemini-flash / 低', { exact: true }).waitFor();
  await builtinSwitch.click();
  await waitText('已开放云电脑智能体');
  const reads = adminReads;
  await page.goto(`${origin}/account/#skiff-cloud-agents-panel`);
  await waitText('个人信息');
  assert.equal(await page.getByText('云端智能体', { exact: true }).count(), 0);
  assert.equal(adminReads, reads);
  await screenshot('cloud-agents-09-account');
  admin = false;
  const deniedContext = await isolatedContext({ viewport: { width: 1440, height: 960 }, colorScheme: 'light' });
  try {
    const denied = await deniedContext.newPage();
    denied.on('pageerror', error => errors.push(String(error)));
    await denied.goto(`${origin}/skiff/operations/#skiff-cloud-agents-panel`);
    await denied.getByText('暂无访问权限').waitFor();
    assert.equal(await denied.getByText('派派协作', { exact: true }).count(), 0);
    assert.equal(await denied.getByText('云端智能体', { exact: true }).count(), 0);
    assert.equal(adminReads, reads);
    await denied.screenshot({ path: path.join(shots, 'cloud-agents-10-non-admin.png'), animations: 'disabled' });
  } finally {
    await deniedContext.close();
    admin = true;
  }
  assert.deepEqual(seen.filter(request => request.route === `${cloudAgentsRoute}/pi`).map(request => request.payload.enabled), [false, false, true, false, true]);
  console.log('PASS: cloud agents menu, default replacement guard, managed and external switches, quota windows, currency and freshness, rescan, runtime outage, and admin/account isolation');
}

async function smokeExistingPanels() {
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(`${origin}/skiff/operations/#skiff-models-panel`);
  await waitText('测试供应商');
  assert.equal(await page.getByText('派派协作', { exact: true }).count(), 1);
  await waitText('sk-****1234'); await waitText('env:$OPENAI_API_KEY');
  await screenshot('01-providers-desktop');
  await button('新建供应商').click();
  await fill('名称', '临时供应商'); await fill('Slug', 'temp-provider'); await fill('Base URL', 'https://test.example/v1');
  await fill('自定义 API Key', 'fake-key-not-real');
  assert.equal(await dialog().getByLabel('自定义 API Key').getAttribute('type'), 'password');
  await screenshot('02-provider-create');
  await button('保存', dialog()).click(); await done('临时供应商');
  assert.equal(seen.at(-1).payload.api_key, 'fake-key-not-real');
  assert.equal(await page.getByText('fake-key-not-real', { exact: true }).count(), 0);
  await button('编辑', row('临时供应商')).click();
  assert.equal(await dialog().getByLabel('自定义 API Key').inputValue(), '');
  await fill('名称', '临时供应商已更新');
  await button('保存', dialog()).click(); await done('临时供应商已更新');
  assert.ok(!('api_key' in seen.at(-1).payload));
  await button('编辑', row('临时供应商已更新')).click();
  await dialog().getByRole('checkbox', { name: '清除自定义密钥' }).check();
  assert.equal(await dialog().getByLabel('自定义 API Key').isDisabled(), true);
  await button('保存', dialog()).click(); await done('临时供应商已更新');
  assert.equal(seen.at(-1).payload.clear_api_key, true);
  await button('删除', row('临时供应商已更新')).click();
  await button('删除', dialog()).click(); await page.getByText('临时供应商已更新', { exact: true }).waitFor({ state: 'hidden' });

  await page.getByRole('tab', { name: '托管模型' }).click();
  await row('测试模型').waitFor(); await screenshot('03-models-desktop');
  await button('新建模型').click();
  await fill('上游模型 ID', 'new-upstream'); await fill('展示名称', '临时模型');
  await dialog().getByRole('switch', { name: '支持推理' }).click();
  await dialog().getByRole('checkbox', { name: '中', exact: true }).check();
  await dialog().getByLabel('默认思考档位', { exact: true }).selectOption('medium');
  await dialog().getByRole('checkbox', { name: '图像', exact: true }).check();
  await screenshot('04-model-create');
  await button('保存', dialog()).click(); await done('临时模型');
  assert.equal(seen.at(-1).payload.default_thinking, 'medium');
  assert.deepEqual(seen.at(-1).payload.input, ['text', 'image']);
  await button('设为默认', row('临时模型')).click();
  await row('临时模型').getByText('默认', { exact: true }).waitFor();
  await button('设为默认', row('测试模型')).click();
  await row('测试模型').getByText('默认', { exact: true }).waitFor();
  await button('编辑', row('临时模型')).click(); await fill('展示名称', '临时模型已更新');
  await button('保存', dialog()).click(); await done('临时模型已更新');
  await button('删除', row('临时模型已更新')).click(); await button('删除', dialog()).click();
  await page.getByText('临时模型已更新', { exact: true }).waitFor({ state: 'hidden' });

  await page.evaluate(() => location.hash = 'skiff-skills-panel');
  await waitText('设计规范'); await screenshot('05-skills-desktop');
  await button('编辑', row('设计规范')).click();
  assert.equal(await field('标签').inputValue(), 'design');
  await dialog().getByText('用逗号分隔，支持中英文逗号', { exact: true }).waitFor();
  assert.equal(await dialog().getByText('推荐角色', { exact: true }).count(), 0);
  await fill('标签', '  design， 中文,  UI， , design,中文  ');
  await button('编辑文件 references/guide.md', dialog()).click();
  assert.equal(await dialog().getByLabel('文件内容', { exact: true }).inputValue(), '原始参考正文');
  await fill('文件内容', '更新参考正文');
  await screenshot('06-skill-edit');
  await page.emulateMedia({ colorScheme: 'dark' }); await screenshot('06a-skill-edit-dark-preference');
  await page.emulateMedia({ colorScheme: 'light' });
  await button('保存', dialog()).click(); await done('设计规范');
  assert.deepEqual(seen.at(-1).payload.tags, ['design', '中文', 'UI']);
  assert.ok(!('recommended_roles' in seen.at(-1).payload));
  assert.deepEqual(skills[0].recommended_roles, ['design']);
  assert.deepEqual(seen.at(-1).payload.files, [{ path: 'references/guide.md', content: '更新参考正文' }]);
  assert.equal(skills[0].files.find(file => file.path === 'references/image.bin').content_base64, 'AAEC');
  await button('新建推荐技能').click();
  await dialog().getByText('用逗号分隔，支持中英文逗号', { exact: true }).waitFor();
  assert.equal(await dialog().getByText('推荐角色', { exact: true }).count(), 0);
  await fill('名称', '临时技能'); await fill('Slug', 'temp-skill'); await fill('Markdown 正文', '# 临时技能');
  await fill('标签', '  测试, UI，测试, ，  ,UI, 文档  ');
  await screenshot('06b-skill-create');
  await button('新增文件', dialog()).click(); await fill('相对路径', 'references/new.md'); await fill('文件内容', '测试参考');
  await button('保存', dialog()).click(); await done('临时技能');
  assert.deepEqual(seen.at(-1).payload.tags, ['测试', 'UI', '文档']);
  assert.ok(!('recommended_roles' in seen.at(-1).payload));
  assert.deepEqual(seen.at(-1).payload.files, [{ path: 'references/new.md', content: '测试参考' }]);
  await button('编辑', row('临时技能')).click();
  assert.equal(await field('标签').inputValue(), '测试, UI, 文档');
  await fill('标签', ' ,， , ');
  await button('删除文件 references/new.md', dialog()).click();
  await button('保存', dialog()).click(); await done('临时技能');
  assert.deepEqual(seen.at(-1).payload.tags, []);
  assert.deepEqual(seen.at(-1).payload.files, [{ path: 'references/new.md', delete: true }]);
  await row('临时技能').getByRole('switch').click(); await row('临时技能').getByText('已停用', { exact: true }).waitFor();
  await button('删除', row('临时技能')).click();
  await dialog().getByText(/不影响用户已复制的副本/).waitFor();
  await screenshot('07-skill-delete');
  await button('删除', dialog()).click(); await page.getByText('临时技能', { exact: true }).waitFor({ state: 'hidden' });

  await button('上传 / 导入').click();
  const [chooser] = await Promise.all([page.waitForEvent('filechooser'), button('选择文件', dialog()).click()]);
  await chooser.setFiles({ name: 'imported.md', mimeType: 'text/markdown', buffer: Buffer.from('# Imported') });
  await fill('Slug', 'imported'); await fill('名称（可选）', '本地导入技能');
  await screenshot('08-skill-import-local');
  await button('导入', dialog()).click(); await done('本地导入技能');
  assert.match(seen.at(-1).contentType, /^multipart\/form-data; boundary=/);
  await button('上传 / 导入').click();
  await dialog().locator('input[type=file]').setInputFiles({ name: 'imported.zip', mimeType: 'application/zip', buffer: zipFixture });
  await fill('Slug', 'imported-zip'); await fill('名称（可选）', 'ZIP 导入技能');
  await button('导入', dialog()).click(); await done('ZIP 导入技能');
  assert.match(seen.at(-1).contentType, /^multipart\/form-data; boundary=/);
  await button('上传 / 导入').click(); await dialog().getByRole('tab', { name: '外部链接导入' }).click();
  await fill('公开 HTTPS 链接', 'https://example.test/SKILL.md'); await fill('Slug', 'external-skill'); await fill('名称（可选）', '链接导入技能');
  await screenshot('09-skill-import-external');
  await button('导入', dialog()).click(); await done('链接导入技能');
  assert.equal(seen.at(-1).payload.source_ref, 'https://example.test/SKILL.md');

  // The shared workbench uses one explicitly light theme. Test OS dark
  // preference too, without adding a Skiff-specific theme divergent from it.
  await page.emulateMedia({ colorScheme: 'dark' }); await screenshot('10-skills-desktop-dark-preference');
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot('11-skills-mobile-dark-preference');
  await button('新建推荐技能').click(); await screenshot('12a-skill-mobile-drawer-dark-preference');
  await page.emulateMedia({ colorScheme: 'light' });
  await screenshot('12-skill-mobile-drawer'); await button('取消', dialog()).click();
  await button('上传 / 导入').click(); await screenshot('15-skill-mobile-import'); await button('取消', dialog()).click();
  await page.evaluate(() => location.hash = 'skiff-models-panel'); await waitText('测试供应商'); await screenshot('13-providers-mobile');
  await page.getByRole('tab', { name: '托管模型' }).click(); await row('测试模型').waitFor(); await screenshot('14-models-mobile');
  await button('新建模型').click(); await dialog().getByRole('switch', { name: '设为平台默认模型' }).scrollIntoViewIfNeeded(); await screenshot('16-model-mobile-drawer-bottom'); await button('取消', dialog()).click();
  const reads = adminReads;
  await page.goto(`${origin}/account/#skiff-models-panel`);
  await waitText('个人信息'); assert.equal(await page.getByText('派派协作', { exact: true }).count(), 0);
  assert.equal(await page.getByText('模型配置', { exact: true }).count(), 0);
  assert.equal(adminReads, reads);
  admin = false;
  const deniedContext = await isolatedContext();
  const denied = await deniedContext.newPage();
  await denied.goto(`${origin}/skiff/operations/#skiff-skills-panel`);
  await denied.getByText('暂无访问权限').waitFor();
  assert.equal(await denied.getByText('派派协作', { exact: true }).count(), 0);
  assert.equal(await denied.getByText('推荐技能', { exact: true }).count(), 0);
  await deniedContext.close();
}

async function smokePush() {
  for (const [width,height,scheme] of [[1440,1000,'light'],[1440,1000,'dark'],[430,900,'light'],[430,900,'dark']]) {
    await page.setViewportSize({width,height});
    await page.emulateMedia({colorScheme:scheme});
    await page.goto(`${origin}/skiff/operations/#push-panel`);
    await page.getByRole('heading',{name:'消息推送',exact:true}).waitFor();
    await page.getByRole('tab',{name:'应用管理'}).click();
    await row('派派协作 · PaiCo').waitFor();
    assert.equal(await page.locator('.push-channel-note').count(), 0);
    if (scheme === 'dark' && width === 1440) {
      const styles = await page.locator('.push-panel').evaluate(el => ({
        colorScheme: getComputedStyle(el).colorScheme,
        header: getComputedStyle(el.querySelector('th')).backgroundColor,
        actionColor: getComputedStyle(el.querySelector('.action-cell button')).color
      }));
      assert.equal(styles.colorScheme, 'dark');
      assert.notEqual(styles.header, 'rgb(250, 250, 250)');
      assert.notEqual(styles.actionColor, 'rgb(98, 98, 98)');
    }
    assert.equal(await page.getByText('消息推送服务暂未接入').count(),0);
    await screenshot(`push-${width}-${scheme}-apps`);
    await page.getByRole('tab',{name:'官方通道'}).click();
    const apns=page.locator('article.push-channel-card').filter({hasText:'APNs'});
    await apns.waitFor();
    await screenshot(`push-${width}-${scheme}-channels`);
    await apns.getByRole('button',{name:'配置通道'}).click();
    await dialog().getByText('APNs .p8 私钥内容',{exact:false}).waitFor();
    await screenshot(`push-${width}-${scheme}-apns`);
    await dialog().getByRole('button',{name:'取消',exact:true}).click();
  }
}
async function smokeRelease() {
  admin = true;
  await page.setViewportSize({width:1440,height:1000});
  await page.emulateMedia({colorScheme:'light'});
  await page.goto(`${origin}/skiff/operations/#release-panel`);
  const nav = page.getByRole('navigation',{name:'运维控制台导航'});
  await page.locator('.release-version').filter({hasText:'1.2.0'}).waitFor();
  for (const [category, name, marker] of [
    ['账号与认证','全局账号', '全局账号'], ['派派协作','模型配置','测试供应商'], ['派派协作','推荐技能','设计规范'],
    ['平台服务','消息推送','消息推送'], ['平台服务','版本发布','1.2.0']
  ]) {
    const group = nav.getByRole('button',{name:category,exact:true});
    if (await group.getAttribute('aria-expanded') === 'false') await group.click();
    await nav.getByText(name,{exact:true}).click();
    if (name==='全局账号' || name==='消息推送') await page.getByRole('heading',{name:marker,exact:true}).waitFor();
    else await waitText(marker);
    await screenshot('release-nav-'+name);
  }
  await button('检查更新').click();
  await waitText('有新版本');
  assert.equal(await page.locator('.release-check-result pre').count(),0);
  await page.locator('.release-check-summary').scrollIntoViewIfNeeded();
  await screenshot('release-check');
  for (const [width,height,scheme] of [[1440,1000,'light'],[1440,1000,'dark'],[430,900,'light'],[430,900,'dark']]) {
    await page.setViewportSize({width,height});
    await page.emulateMedia({colorScheme:scheme});
    await page.locator('.release-panel').waitFor();
    await page.getByRole('heading',{name:'版本发布',exact:true}).scrollIntoViewIfNeeded();
    assert.ok(await page.locator('.release-panel').evaluate(el=>el.scrollWidth<=el.clientWidth+1), 'Release panel must not overflow horizontally');
    const actualScheme=await page.locator('.identity-theme-light:has(.release-panel)').evaluate(el=>getComputedStyle(el).colorScheme);
    assert.equal(actualScheme==='dark',scheme==='dark');
    await screenshot(`release-${width}-${scheme}`);
    await button('新建版本').click();
    await dialog().getByText('新建版本草稿',{exact:true}).waitFor();
    await screenshot(`release-${width}-${scheme}-drawer`);
    if (width===430) {
      await dialog().getByLabel('外部商店 / TestFlight 链接',{exact:true}).scrollIntoViewIfNeeded();
      await screenshot(`release-${width}-${scheme}-drawer-bottom`);
    }
    await button('取消',dialog()).click();
    await dialog().waitFor({state:'hidden'});
  }
  await page.getByLabel('上传 1.3.0 安装包').setInputFiles({name:'PaiCo-fixture.zip',mimeType:'application/zip',buffer:zipFixture});
  await waitText('PaiCo-fixture.zip');
  await screenshot('release-uploaded');
  const reads = releaseReads;
  await page.goto(`${origin}/account/#release-panel`);
  await waitText('个人信息');
  assert.equal(await page.getByText('版本发布',{exact:true}).count(),0);
  assert.equal(releaseReads,reads);
  admin = false;
  const deniedContext = await isolatedContext();
  try {
    const denied = await deniedContext.newPage();
    denied.on('pageerror',error=>errors.push(String(error)));
    await denied.goto(`${origin}/skiff/operations/#release-panel`);
    await denied.getByText('暂无访问权限').waitFor();
    assert.equal(await denied.getByText('版本发布',{exact:true}).count(),0);
    assert.equal(releaseReads,reads);
  } finally { await deniedContext.close(); admin=true; }
  console.log('PASS: release navigation across five panels, anonymous check, real multipart upload, light/dark/mobile drawers and account/admin isolation');
}
try {
  // A missing asset must remain a 404 rather than falling through to an SPA.
  const missing = await fetch(loopbackOrigin + '/skiff/operations/assets/does-not-exist.js');
  assert.equal(missing.status, 404);
  await smokeFavicons();
  if (releaseOnly) {
    await smokeRelease();
  } else if (pushOnly) {
    await smokePush();
  } else {
    await smokeCloudAgents();
    if (!cloudAgentsOnly) { await smokePush(); await smokeExistingPanels(); await smokeRelease(); }
  }
  assert.deepEqual(errors, []);
  console.log(`PASS: real Chrome / Bearer auth / ${seen.length} write requests; screenshots in ${shots}`);
} catch (error) {
  await screenshot('failure').catch(() => {});
  console.error(await page.locator('body').ariaSnapshot({ timeout: 1000 }).catch(() => page.url()));
  console.error('Mock/JS errors:', errors);
  throw error;
} finally {
  await browser.close();
  await new Promise(resolve => server.close(resolve));
}
