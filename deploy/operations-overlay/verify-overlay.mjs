import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { access, readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const [webArg, outputArg] = process.argv.slice(2);
if (!webArg) throw new Error('Usage: node verify-overlay.mjs <isolated-web-dir> [rendered-output]');
const web = path.resolve(webArg);
const inject = fileURLToPath(new URL('apply-overlay.mjs', import.meta.url));
const app = path.join(web, 'features/workbench/App.tsx');
const profile = path.join(web, 'features/identity/panels/ProfilePanel.tsx');
const components = path.join(web, 'features/skiff-admin');
const iconNames = ['favicon.svg', 'favicon.ico'];
const operationsDocuments = ['operations/index.html', 'operations/public/404.html'];
const identityDocuments = ['login', 'account'].flatMap(name => [`${name}/index.html`, `${name}/public/404.html`]);
const readIdentity = () => Promise.all(identityDocuments.map(file => readFile(path.join(web, file))));
const sha256 = bytes => createHash('sha256').update(bytes).digest('hex');
const approved = new Map(await Promise.all(iconNames.map(async name =>
  [name, sha256(await readFile(new URL('brand/' + name, import.meta.url)))])));
const iconLinks = html => [...html.matchAll(/<link rel="icon"[^>]*href="([^"]+)"/g)].map(match => match[1]);
async function verifyFavicons(dir, documents) {
  for (const file of documents) {
    const html = await readFile(path.join(dir, file), 'utf8');
    assert.deepEqual(iconLinks(html),
      ['./favicon.ico', './favicon.svg'], file + ': relative ICO fallback and SVG icon required');
  }
}
async function verifyIconFiles(dir) {
  for (const name of iconNames) {
    assert.equal(sha256(await readFile(path.join(dir, name))), approved.get(name), name + ': asset differs from approved brand file');
  }
}
const originals = async () => {
  const names = await readdir(components);
  const files = [app, profile, path.join(web, 'features/push/PushPanel.tsx'), path.join(web, 'operations/src/main.tsx'), path.join(web, 'features/release/ReleasePanel.tsx'), ...names.map(name => path.join(components, name)),
    ...operationsDocuments.map(file => path.join(web, file)), path.join(web, '../design-system/scripts/sync.mjs')];
  return Promise.all([...files.map(file => readFile(file, 'utf8')),
    ...iconNames.map(name => readFile(path.join(web, 'operations/public', name)))]);
};
const apply = () => execFileSync(process.execPath, [inject, web], { stdio: 'inherit' });
const identityBefore = await readIdentity();
apply();
const first = await originals();
apply();
assert.deepEqual(await originals(), first, 'Repeated overlay must not change the injected app or duplicate components');
assert.deepEqual(await readIdentity(), identityBefore, 'Login and account HTML must remain unchanged');
await verifyFavicons(web, operationsDocuments);
await verifyIconFiles(path.join(web, 'operations/public'));
const text = first[0];
assert.equal(text.split('id:"push-panel"').length - 1, 1);
assert.match(text, /id:"push-panel",label:"消息推送"/);
assert.match(text, /id:"skiff",label:"派派协作"/);
assert.match(text, /activePanel === "push-panel" \? <PushPanel/);
assert.doesNotMatch(first[2], /纯官方直连 · 零第三方 SDK|className="push-channel-note"/);
assert.match(first[2], /push-overlay.css/);
const release = await readFile(path.join(web, 'features/release/ReleasePanel.tsx'), 'utf8');
assert.match(release, /release-overlay.css/);
assert.doesNotMatch(release, /JSON.stringify\(check|不携带登录凭据/);
assert.equal(text.split('id:"release-panel"').length - 1, 1);
assert.ok(text.includes('config.releaseOrigin ? [{id:"release-panel" as const,label:"版本发布"}]'));
assert.match(text, /activePanel === "release-panel" && config.releaseOrigin \? <ReleasePanel/);
for (const panel of ['skiff-cloud-storage-panel', 'skiff-skills-panel', 'skiff-cloud-agents-panel']) {
  assert.equal(text.split(`id:"${panel}"`).length - 1, 1, 'Each menu must appear once');
  assert.match(text, new RegExp(`mode === "operations" && profile.is_admin === true && activePanel === "${panel}"`));
}
assert.match(text, /id:"skiff-cloud-agents-panel",label:"云端智能体"/);
assert.match(text, /const SkiffCloudAgentsPanel = lazy\(\(\) => import\("\.\.\/\.\.\/features\/skiff-admin\/SkiffCloudAgentsPanel"\)/);
assert.match(text, /type PanelID = [^;]+\| "skiff-cloud-agents-panel";/);
const agents = await readFile(path.join(components, 'SkiffCloudAgentsPanel.tsx'), 'utf8');
const api = await readFile(path.join(components, 'api.ts'), 'utf8');
const skills = await readFile(path.join(components, 'SkiffRecommendedSkillsPanel.tsx'), 'utf8');
assert.match(skills, /bot: "仅派派", worker: "仅 Worker", both: "派派和 Worker"/);
assert.match(agents, /所有派派后续对话将自动生效/);
assert.ok(api.includes('export const ADMIN_CLOUD_CHAT_DEFAULTS = "/api/v1/admin/cloud-chat-defaults";'));
assert.ok(agents.includes('平台默认对话引擎'));
assert.ok(agents.includes('用户自行配置模型') && agents.includes('平台默认执行引擎') && agents.includes('PLATFORM_MODEL_REQUIRED'));
assert.ok(agents.includes('保存默认配置'));
assert.ok(agents.includes('ADMIN_CLOUD_CHAT_DEFAULTS, { method: "PATCH"'));
assert.ok(agents.includes('disabled={!chatReady(agent)}'));
assert.match(api, /export const ADMIN_CLOUD_AGENTS = "\/api\/v1\/admin\/cloud-agents";/);
assert.match(agents, /<Switch checked=\{agent\.enabled\}.*toggle\(agent, change\.checked\)/);
const storage = await readFile(path.join(components, 'SkiffCloudStoragePanel.tsx'), 'utf8');
assert.ok(storage.includes('QUOTA_BELOW_USED') && storage.includes('effective_quota_bytes'));
assert.ok(api.includes('"/api/v1/admin/cloud-storage"'));
assert.doesNotMatch(agents, /is_builtin|shared_quota/);
assert.match(agents, /\$\{ADMIN_CLOUD_AGENTS\}\/rescan.*method: "POST"/);
assert.match(agents, /resourcePath\(ADMIN_CLOUD_AGENTS, agent\.engine\).*method: "PATCH", body: JSON\.stringify\(\{ enabled \}\)/);
assert.match(agents, /<AutoRevalidate /);
assert.doesNotMatch(agents, /setInterval\s*\(/);
assert.match(text, /navigationGroups\.filter\(group => group\.id !== "skiff" \|\| \(mode === "operations" && profile\.is_admin === true\)\)/);
assert.match(text, /if \(personal\) return panel === "tokens-panel" \? panel : "profile-panel"/);
assert.match(text, /if \(!profile\.is_admin \|\|/);
assert.doesNotMatch(text, /"\/api\/me"/);
assert.doesNotMatch(first[1], /"\/api\/me"/);
console.log('PASS: deterministic injection, favicon hashes, unchanged login/account HTML, admin/account isolation, managed cloud agent switch and profile gateway alias');

if (outputArg) {
  const operations = path.resolve(outputArg, 'skiff/operations');
  await verifyFavicons(operations, ['index.html', '404.html']);
  await verifyIconFiles(operations);
  for (const [index, relative] of identityDocuments.entries()) {
    const rendered = path.resolve(outputArg, relative.replace('/public/', '/'));
    assert.deepEqual(iconLinks(await readFile(rendered, 'utf8')), iconLinks(identityBefore[index].toString('utf8')),
      relative + ': identity favicon links must remain unchanged after rendering');
  }
  const assets = path.join(operations, 'assets');
  const contents = (await Promise.all((await readdir(assets)).filter(name => name.endsWith('.js')).map(name => readFile(path.join(assets, name), 'utf8')))).join('\n');
  for (const marker of ['push-panel', '消息推送', 'release-panel', '版本发布', '/v1/admin/apps', 'skiff-cloud-storage-panel', 'skiff-skills-panel', 'skiff-cloud-agents-panel', '/api/v1/admin/cloud-storage', '/api/v1/admin/recommended-skills', '/api/v1/admin/cloud-agents', '/api/v1/admin/cloud-chat-defaults', '平台默认对话引擎', '保存默认配置', 'QUOTA_BELOW_USED', '恢复默认']) assert.ok(contents.includes(marker), `Missing ${marker} in rendered operations assets`);
  const config = await readFile(path.join(operations, 'config.js'), 'utf8');
  const runtime = JSON.parse(config.match(/Object.freeze\((.*)\);/)[1]);
  const publicUrl = new URL(runtime.operationsURL);
  assert.equal(publicUrl.pathname, '/skiff/operations/');
  assert.equal(publicUrl.origin, runtime.identityBaseURL);
  assert.equal(runtime.redirectURI, publicUrl.href);
  assert.equal(runtime.pushBaseURL, runtime.identityBaseURL + '/push');
  assert.equal(runtime.releaseOrigin, runtime.identityBaseURL + '/release');
  const account = JSON.parse((await readFile(path.resolve(outputArg, 'account/config.js'), 'utf8')).match(/Object.freeze\((.*)\);/)[1]);
  assert.equal(account.operationsURL, publicUrl.href);
  assert.equal(account.redirectURI, new URL('/account/', publicUrl).href);
  const html = await readFile(path.join(operations, 'index.html'), 'utf8');
  const refs = [...html.matchAll(/(?:src|href)="(\.\/assets\/[^"]+)"/g)].map(match => match[1]);
  assert.ok(refs.some(ref => ref.endsWith('.js')), 'Relative JS entry is required');
  for (const ref of refs) {
    assert.ok(new URL(ref, publicUrl).pathname.startsWith('/skiff/operations/assets/'));
    await access(path.resolve(operations, ref));
  }
  await assert.rejects(access(path.resolve(outputArg, 'operations')), {code: 'ENOENT'}, 'Only the canonical static path may exist');
  console.log('PASS: canonical operations path, redirect URI, relative assets, entry and 404 favicon hashes, native Push and three Skiff panels');
}
