# 派派协作运维控制台叠加层

`deploy/dev/up.sh` 将 network-base 的 `web`、`design-system` 和派派协作专属构建文件复制到临时 Docker 上下文，不修改公共仓库。构建时 `apply-overlay.mjs` 注入 `features/skiff-admin`、管理员导航和 hash 路由，并保留 `/identity-api/api/me` 网关别名。注入脚本拒绝直接操作 Git 源码检出目录，且在公共工作台的注入锚点变动时终止构建。

- `/skiff/operations/#release-panel`：network-base 原生版本发布，应用、草稿、安装包、发布与撤回、匿名更新检查。
- `/skiff/operations/#push-panel`：network-base 原生消息推送面板，应用配置、官方推送通道和投递日志。
- `/skiff/operations/#skiff-cloud-storage-panel`：搜索用户、查看已用、分项与剩余容量，按 GiB 或 MiB 修改全局默认值和单用户容量，或恢复跟随默认。
- `/skiff/operations/#skiff-skills-panel`：推荐技能、参考文件、Markdown/ZIP 上传与 HTTPS 链接导入。
- `/skiff/operations/#skiff-cloud-agents-panel`：平台对话与执行引擎、模型和思考强度、云端智能体就绪状态、版本、模型、分组共享剩余用量与云电脑开放开关。

静态构建将渲染器的 `operations/` 目录移入 `skiff/operations/`，HTML 使用相对资源路径；Identity 回调与公共 URL 指向同一入口。旧 `/operations` 和 `/operations/` 子路径由 Nginx 相对 308 跳转。浏览器独立 SSO 的续期契约见 [Web 登录续签](../../apps/web/README.md#核心体验与能力)。

运维台入口与 404 使用全平台官方规范定稿交付包 `v3.0.0` 的固定彩色单云耳 Favicon（相对路径 `./favicon.svg`，`./favicon.ico` 回退），与派派协作 Web 标签页资源逐字节一致；登录和账号中心保留公共仓库自身图标。本版两份 Favicon 原件不变；更新交付包时从 `web/` 同步至 `brand/`，与源包 `manifest.json` 及 `apps/web/public/favicon.{svg,ico}` 核对 SHA-256。隔离副本中的 design-system 校验仅对运维 404 应用相同替换，其余共享 UI 和错误页仍按原规则校验。派派协作 PWA Service Worker（`skiff-shell-v13`）不接管 `/skiff/operations/`（含图标）。

三个派派协作专属页面沿用公共工作台的 Fluent UI 组件和 `AccountClient`，只向管理员开放；`/account/` 不展示菜单、不发起管理请求。技能编辑先读取单条详情，PATCH 仅发送变动的参考文件（移除文件使用 `{path, delete: true}`），避免破坏未修改的附件。上传调用仍由 `AccountClient` 完成鉴权、会话校验和错误处理。

云端智能体通过 `GET /api/v1/admin/cloud-agents` 读取状态，通过 `POST /api/v1/admin/cloud-agents/rescan` 重新扫描。管理员用 `PATCH /api/v1/admin/cloud-agents/{engine}` 保存外部智能体的开放状态。统一模式下关闭当前引擎前，需先更换对话和执行目标或恢复用户自管。未就绪的外部智能体不能新开启，已经开放的可以关闭。顶部通过 `PATCH /api/v1/admin/cloud-chat-defaults` 独立保存对话 `{engine,model,thinking}`、执行 `{exec:{engine,model,thinking}}` 及「用户自行配置模型」`{user_managed_models:boolean}`（默认开启）。关闭时须有两项可用目标，可共用同一模型；统一模式拦截使目标失效的模型或智能体变更（409 `PLATFORM_MODEL_REQUIRED`）。运行时不可达时，页面保留持久化配置并显示告警。

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/skiff/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。

## 本地验证

使用本机缓存的 `nginx:1.27.2-alpine` 镜像执行 `python3 deploy/operations-overlay/verify-nginx.py`，用隔离回环服务验证 dev 443/8443、local 边缘、Identity 静态路由、旧路径相对 308（含编码子路径及查询）、缺失 JS 404 和默认单站配置及可选 `extra.example.com` 的双向路由隔离。

在 skiff 根目录执行（`NETWORK_BASE_DIR` 指向 network-base 公共仓库）：

```sh
VERIFY=$(mktemp -d)
OUT="$VERIFY/out"
tar -C "$NETWORK_BASE_DIR" --exclude=node_modules --exclude=dist --exclude=.git -cf "$VERIFY/source.tar" web design-system
tar -C "$VERIFY" -xf "$VERIFY/source.tar"
rm "$VERIFY/source.tar"
node deploy/operations-overlay/verify-overlay.mjs "$VERIFY/web"
(cd "$VERIFY/web" && npm ci && npm run typecheck && npm run build && \
  WEB_GATEWAY_ORIGIN=https://skiff.example.test:8443 WEB_IDENTITY_ORIGIN=https://skiff.example.test:8443 \
  WEB_OPERATIONS_PUBLIC_URL=https://skiff.example.test:8443/skiff/operations/ WEB_PUSH_ORIGIN=https://skiff.example.test:8443/push \
  WEB_RELEASE_ORIGIN=https://skiff.example.test:8443/release \
  WEB_ACCOUNT_PUBLIC_URL=https://skiff.example.test:8443/account/ \
  WEB_PROJECT_NAME='派派协作 · PaiCo' node scripts/render.mjs "$OUT")
mkdir -p "$OUT/skiff"
mv "$OUT/operations" "$OUT/skiff/operations"
node deploy/operations-overlay/verify-overlay.mjs "$VERIFY/web" "$OUT"
# 已安装 Web 测试依赖时，验证 PWA 对运维路径（含 Favicon）的网络直通
npm --prefix apps/web test -- src/api/serviceWorker.test.ts
```

`browser-smoke.mjs` 使用已安装的 Google Chrome 和 Playwright，启动独立浏览器上下文及仅监听本机的模拟 API；按配置中的公共 HTTPS origin 拦截并转送到本机模拟服务，不访问真实域名、正式账号或后端。可通过 `PLAYWRIGHT_MODULE` 指定已安装的 `playwright/index.mjs` 绝对路径。

```sh
node deploy/operations-overlay/browser-smoke.mjs "$OUT" "$VERIFY/shots"
# 仅验证消息推送（真实 Chrome，宽窄屏、深浅主题、APNs 侧栏）
node deploy/operations-overlay/browser-smoke.mjs "$OUT" /tmp/skiff-push-ops --suite=push
# 仅验证版本发布（五面板导航、匿名检查、上传、宽窄屏深浅主题）
node deploy/operations-overlay/browser-smoke.mjs "$OUT" "$VERIFY/release-shots" --suite=release
# 仅验证云端智能体并归档截图
node deploy/operations-overlay/browser-smoke.mjs "$OUT" /tmp/skiff-cloud-agents-ops --suite=cloud-agents
rm -rf "$VERIFY"
```

叠加层校验覆盖两次注入的幂等性、登录及账号中心 HTML 不变、入口与 404 相对 Favicon 链接和构建产物 SHA-256。浏览器冒烟校验入口与 404 的图标 HTTP 状态、类型、哈希和 Chrome 解码，并覆盖管理员与个人中心隔离、三个派派协作专属页直接定位、云空间默认值及单用户调容、技能增删改及启停、参考文件增删改以及 MD、ZIP 和 HTTPS 链接导入。云端智能体专项验证外部 CLI 开关与双模型选择；云存储专项覆盖中英、深浅主题、搜索、预设、恢复默认及并发用量变化。
