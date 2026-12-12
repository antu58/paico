import { cp, mkdir, readFile, realpath, writeFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

// Operate only on an isolated build/verification copy of web. Fail loudly if
// the shared workbench changes rather than silently shipping missing menus.
const source = path.dirname(fileURLToPath(import.meta.url));
const web = await realpath(path.resolve(process.argv[2] || '/src/web'));
if (existsSync(path.join(web, '.git')) || existsSync(path.join(web, '..', '.git'))) {
  throw new Error('Apply the Skiff overlay to a temporary build context, not the source checkout');
}
const app = path.join(web, 'features/workbench/App.tsx');
const replacements = [
  ['  ShieldKeyhole20Regular\n', '  ShieldKeyhole20Regular,\n  Settings20Regular\n'],
  ['type PanelID = IdentityPanelID | "login-apps" | "service-accounts" | "token-verifiers" | "push-panel" | "release-panel";', `const SkiffCloudStoragePanel = lazy(() => import("../../features/skiff-admin/SkiffCloudStoragePanel").then(module => ({ default: module.SkiffCloudStoragePanel })));
const SkiffRecommendedSkillsPanel = lazy(() => import("../../features/skiff-admin/SkiffRecommendedSkillsPanel").then(module => ({ default: module.SkiffRecommendedSkillsPanel })));
const SkiffCloudAgentsPanel = lazy(() => import("../../features/skiff-admin/SkiffCloudAgentsPanel").then(module => ({ default: module.SkiffCloudAgentsPanel })));

type PanelID = IdentityPanelID | "login-apps" | "service-accounts" | "token-verifiers" | "push-panel" | "release-panel" | "skiff-cloud-storage-panel" | "skiff-skills-panel" | "skiff-cloud-agents-panel";`],
  ['    {id:"push-panel",label:"消息推送"},\n    ...(config.releaseOrigin ? [{id:"release-panel" as const,label:"版本发布"}] : [])\n  ]}\n];', `    {id:"push-panel",label:"消息推送"},
    ...(config.releaseOrigin ? [{id:"release-panel" as const,label:"版本发布"}] : [])
  ]},
  {id:"skiff",label:"派派协作",icon:<Settings20Regular/>,items:[
    {id:"skiff-cloud-storage-panel",label:navigator.language.startsWith("en") ? "Cloud storage" : "云存储"},
    {id:"skiff-skills-panel",label:"推荐技能"},
    {id:"skiff-cloud-agents-panel",label:"云端智能体"}
  ]}
];`],
  [': navigationGroups.map(group => <NavCategory', ': navigationGroups.filter(group => group.id !== "skiff" || (mode === "operations" && profile.is_admin === true)).map(group => <NavCategory'],
  ['          {activePanel === "audit-panel" ? <AuditPanel {...panelProps} /> : null}', `          {activePanel === "audit-panel" ? <AuditPanel {...panelProps} /> : null}
          {mode === "operations" && profile.is_admin === true && activePanel === "skiff-cloud-storage-panel" ? <SkiffCloudStoragePanel {...panelProps} /> : null}
          {mode === "operations" && profile.is_admin === true && activePanel === "skiff-skills-panel" ? <SkiffRecommendedSkillsPanel {...panelProps} /> : null}
          {mode === "operations" && profile.is_admin === true && activePanel === "skiff-cloud-agents-panel" ? <SkiffCloudAgentsPanel {...panelProps} /> : null}`],
];

function replaceOnce(text, before, after, description) {
  const count = (needle) => text.split(needle).length - 1;
  if (count(after) === 1) return text;
  if (count(before) !== 1) throw new Error(`Cannot apply Skiff overlay: incompatible ${description} anchor: ${before}`);
  return text.replace(before, after);
}

// Keep the existing Skiff gateway alias in both profile request locations.
const profile = path.join(web, 'features/identity/panels/ProfilePanel.tsx');
const original = await readFile(app, 'utf8');
let updated = original;
for (const [before, after] of replacements) updated = replaceOnce(updated, before, after, 'workbench');
// The existing panelFromHash/allowedPanel use the flattened navigation, and
// already reject all operations panels in account mode and for non-admins.
if (!updated.includes('navigation.some(item=>item.id===value)') ||
    !updated.includes('if (personal) return panel === "tokens-panel" ? panel : "profile-panel";') ||
    !updated.includes('if (!profile.is_admin ||') ||
    !updated.includes('navigation.some(item => item.id === panel)')) {
  throw new Error('Cannot apply Skiff overlay: incompatible panel authorization');
}
updated = updated.replaceAll('"/api/me"', '"/identity-api/api/me"');
const profileOriginal = await readFile(profile, 'utf8');
const profileUpdated = profileOriginal.replaceAll('"/api/me"', '"/identity-api/api/me"');
if (!updated.includes('"/identity-api/api/me"') || !profileUpdated.includes('"/identity-api/api/me"')) {
  throw new Error('Cannot apply Skiff overlay: incompatible profile API alias');
}
await mkdir(path.join(web, 'features/skiff-admin'), { recursive: true });
await cp(path.join(source, 'components'), path.join(web, 'features/skiff-admin'), { recursive: true });
if (original !== updated) await writeFile(app, updated);
if (profileOriginal !== profileUpdated) await writeFile(profile, profileUpdated);
// Keep the native push functionality; the Skiff build copy removes permanent
// vendor implementation notes from cards and uses existing theme tokens.
const push = path.join(web, "features/push/PushPanel.tsx");
const pushOriginal = await readFile(push, "utf8");
let pushUpdated = replaceOnce(pushOriginal, 'import "./styles.css";', 'import "./styles.css";\nimport "../skiff-admin/push-overlay.css";', "Push stylesheet");
pushUpdated = replaceOnce(pushUpdated,
  'description="统一管理接入应用、官方直连推送通道（APNs / FCM / 小米 / OPPO / vivo / 荣耀）、私信模板映射及投递日志。"',
  'description="配置推送通道与模板，查看投递结果。"', "Push header copy");
pushUpdated = replaceOnce(pushUpdated,
  '<p className="push-channel-note" style={{ marginTop: 12 }}>\n                          {def.unlistedTestNote}\n                        </p>',
  '{/* Skiff: setup guidance belongs in the deployment docs. */}', "Push card notes");
pushUpdated = replaceOnce(pushUpdated,
  '<Text size={200} style={{ color: "var(--colorNeutralForeground3)" }}>\n                          纯官方直连 · 零第三方 SDK\n                        </Text>',
  '{/* Skiff: only the channel action is needed. */}', "Push channel action");
pushUpdated = replaceOnce(pushUpdated, 'description={activeChannelDef?.unlistedTestNote}', 'description={undefined /* Skiff: concise channel form */}', "Push drawer copy");
pushUpdated = replaceOnce(pushUpdated,
  '"以下密钥字段将由服务端使用 AES-256-GCM 静态加密存储，保存后永不回显明文。"', '"密钥保存后不会回显。"', "Push credential copy");
pushUpdated = replaceOnce(pushUpdated,
  '"当前通道已安全存储加密凭据。留空以下密钥字段将保持既有加密凭据不变；重新填写则会覆盖更新。"',
  '"留空保留已保存的密钥，重新填写则替换。"', "Push credential replacement copy");
if (pushOriginal !== pushUpdated) await writeFile(push, pushUpdated);
// Keep the upstream release panel and its authenticated XHR adapter intact.
const release = path.join(web, "features/release/ReleasePanel.tsx");
const releaseOriginal = await readFile(release, "utf8");
let releaseUpdated = replaceOnce(releaseOriginal, 'import "./styles.css";', 'import "./styles.css";\nimport "../skiff-admin/release-overlay.css";', "Release stylesheet");
releaseUpdated = replaceOnce(releaseUpdated,
  'description="统一管理多端安装包、发布渠道和客户端更新策略。"', 'description="管理版本、安装包与更新策略。"', "Release header copy");
releaseUpdated = replaceOnce(releaseUpdated,
  '<p className="release-hint">不携带登录凭据，直接调用公开检查接口，验证发布、强更和回滚效果。</p>',
  '{/* Skiff: simulator uses the anonymous request path. */}', "Release simulator copy");
releaseUpdated = replaceOnce(releaseUpdated,
  '<p className="release-hint">上传至少一个制品或配置 HTTPS 商店链接后即可发布。</p>',
  '<p className="release-hint">请上传安装包或填写商店链接。</p>', "Release draft hint");
releaseUpdated = replaceOnce(releaseUpdated, 'placeholder="轻舟 Skiff"', 'placeholder="派派协作（PaiCo）"', "Release app example");
releaseUpdated = replaceOnce(releaseUpdated, '<pre>{JSON.stringify(check, null, 2)}</pre>',
  '<div className="release-check-summary">{check.latest ? <><strong>{check.latest.version} · Build {check.latest.build_number}</strong><span>{platformLabel(check.latest.platform)} · {check.latest.arch} · {check.latest.channel}</span>{check.latest.release_notes && <div className="release-notes">{check.latest.release_notes}</div>}{check.latest.artifacts.map(artifact => <div key={artifact.id} className="release-artifact"><span>{artifact.filename}</span><Button size="small" appearance="subtle" icon={<Copy20Regular />} onClick={() => void copy(artifact.download_url)}>复制地址</Button></div>)}{check.latest.external_url && <a className="release-external" href={check.latest.external_url} target="_blank" rel="noopener noreferrer">外部商店链接</a>}</> : <span>暂无可用版本</span>}</div>', "Release check summary");
if (releaseOriginal !== releaseUpdated) await writeFile(release, releaseUpdated);
// Scope dark Fluent tokens to the four operations pages only.
const entry = path.join(web, "operations/src/main.tsx");
const entryOriginal = await readFile(entry, "utf8");
let entryUpdated = replaceOnce(entryOriginal, "createCSSRuleFromTheme, RendererProvider", "createCSSRuleFromTheme, RendererProvider, webDarkTheme", "operations theme import");
entryUpdated = replaceOnce(entryUpdated,
  "[createCSSRuleFromTheme('.identity-theme-light',identityLightTheme)]",
  "[createCSSRuleFromTheme('.identity-theme-light',identityLightTheme), '@media (prefers-color-scheme: dark){' + createCSSRuleFromTheme('.identity-theme-light:has(:is(.cloud-agents-panel,.cloud-storage-panel,.push-panel,.release-panel)), body:has(:is(.cloud-agents-panel,.cloud-storage-panel,.push-panel,.release-panel)) :is(.form-drawer,.fui-DialogSurface)',{...webDarkTheme,fontFamilyBase:identityLightTheme.fontFamilyBase,borderRadiusSmall:identityLightTheme.borderRadiusSmall,borderRadiusMedium:identityLightTheme.borderRadiusMedium}) + '}']",
  "operations dark theme");
if (entryUpdated !== entryOriginal) await writeFile(entry, entryUpdated);
// The operations tab has a fixed single-cloud-ear mark, independent of the
// Skiff client's application icon preference. Public files keep their names
// through Vite and rendering, including the standalone 404 document.
const faviconLinks = '<link rel="icon" type="image/x-icon" href="./favicon.ico"><link rel="icon" type="image/svg+xml" href="./favicon.svg">';
// The shared build checks all generated error pages against one template.
// Teach the isolated checker about exactly this operations-only substitution,
// preserving the check for every other page and all shared UI assets.
const designSync = await realpath(path.join(web, '../design-system/scripts/sync.mjs'));
if (!designSync.startsWith(path.join(path.dirname(web), 'design-system') + path.sep)) {
  throw new Error('Cannot apply Skiff overlay: design-system must be inside the isolated build context');
}
const syncOriginal = await readFile(designSync, 'utf8');
const syncAnchor = "  const value=errorSource.replace('{{ACTION}}','<a href=\"/\">返回首页</a>').replace('{{DETAILS}}','');";
const syncUpdated = replaceOnce(syncOriginal, syncAnchor, syncAnchor.replace('const value', 'let value') + `
  if(relative==='web/operations/public/404.html'){
    const before='<link rel="icon" href="data:,">';
    if(value.split(before).length!==2)throw Error('Incompatible Skiff operations favicon anchor');
    value=value.replace(before,${JSON.stringify(faviconLinks)});
  }`, 'design-system operations 404 check');
if (syncOriginal !== syncUpdated) await writeFile(designSync, syncUpdated);
for (const relative of ['operations/index.html', 'operations/public/404.html']) {
  const file = path.join(web, relative);
  const before = await readFile(file, 'utf8');
  const after = replaceOnce(before, '<link rel="icon" href="data:,">', faviconLinks, relative + ' favicon');
  if (before !== after) await writeFile(file, after);
}
for (const name of ['favicon.svg', 'favicon.ico']) {
  await cp(path.join(source, 'brand', name), path.join(web, 'operations/public', name));
}
console.log('Applied Skiff operations overlay');
