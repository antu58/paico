# 派派协作 · Web / PWA

这是派派协作的浏览器工作台，也是桌面端共用的 React 界面。你可以在浏览器里与派派对话、管理项目和设备，也可以把它安装为 PWA。

## 三步运行

准备 Node.js 22 或更高版本，从仓库根目录开始。

1. **安装依赖**：`cd apps/web && npm ci`。
2. **选择数据源**：只看示例数据时执行 `export VITE_MODE=preview`。连接真实部署时改用以下命令，把示例换成自己的 HTTPS 源站；[本机服务栈](../../deploy/local/README.md)使用 `http://127.0.0.1:28130`。

   ```sh
   export VITE_MODE=remote VITE_API_BASE=/
   export VITE_GATEWAY_URL=https://gateway.example.org
   ```

3. **启动**：`npm run dev`，打开 <http://127.0.0.1:5173/>。改动环境变量后重启开发服务器。

## 常用功能

Web 和 Electron 共用[会话时间线与停止契约](../../docs/okf/services/前台会话排队与打断.md)。发送时本地气泡即时显示文本和附件，按 `client_message_id` 与回执或事件补读合并。网络失败可原键重试或删除本地气泡，明确拒绝则恢复草稿。输入框的停止生成只中断当前回复；运行条的「全部停止」使用 `scope:"all"`，空闲时整条隐藏。`memory.save.status` 只在对应会话短暂显示结果，连续成功合计条数，不写通知中心。

- 在「派派引擎」登录[模型账号](../../docs/okf/services/云端模型与受控登录.md)或添加 API Key，选择默认对话模型。可在派派详情的「信息」中单独设置此派派或当前会话，云电脑执行模型独立设置。
- 搜索会话和项目，继续历史对话，查看待确认请求。
- 在「任务」查看个人任务和项目任务，按编号、标题或项目搜索。手机端从「我的 → 扩展 → 项目」进入项目列表。关联、更换或解除项目都保留任务编号和动态。
- 给派派添加技能，接入飞书、企业微信或 Webhook。
- 选择个人云空间或在线电脑保存文件，按设备能力打开终端或远程桌面。

## 统一登录与运维台

部署后从 `/` 登录工作台，使用管理员预先开通的账号。管理员从「账号中心 → 管理后台」进入 `/operations/`；未授权访问直接返回 404。管理后台请通过实际部署的网关访问。

## 测试与构建

在 `apps/web/` 下执行：

```sh
npm run typecheck && npm test
VITE_MODE=remote VITE_API_BASE=/ VITE_GATEWAY_URL='' npm run build
```

生产构建默认连接同源网关，输出在 `dist/`。部署、回调和接口见[部署与统一登录](../../docs/okf/deployment/dev服务器部署与统一登录.md)和[服务接口](../../server/README.md)。
