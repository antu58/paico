# 派派协作 · 移动端

这是派派协作的两个原生客户端：[iOS / iPadOS](ios/README.md) 和 [Android](android/README.md)。用手机或平板就能接着电脑上的对话，查看任务结果、确认操作，或把文件发到指定电脑。

## 三步运行

从仓库根目录开始。登录需要设备能访问的 HTTPS 网关和管理员已开通的账号；手机上的回环地址指向手机自己。

1. **复制配置**：`cp -n skiff.config.example.json skiff.local.json`。
2. **填写地址**：将 `gateway_origin` 替换成你的 HTTPS 源站，不带路径。按需修改 `apple_bundle_id` 或 `android_application_id`，默认均为 `com.paico.app`。本地配置和签名资料不要提交。
3. **选一个平台运行**：

   - **iPhone / iPad**：首次执行 `python3 apps/mobile/ios/scripts/import-local-config.py`，再用 `open apps/mobile/ios/PaiCo.xcodeproj` 打开工程，选择模拟器按 ⌘R。之后直接修改 `ios/Config/Local.xcconfig` 并重新构建。
   - **Android**：连接测试设备或启动模拟器，执行 `cd apps/mobile/android && ./gradlew installDebug`，再打开应用。Gradle 构建时读取根目录配置。

## 在手机上试试

- **续聊**：搜索一条历史消息，回到原会话追问。派派回复时也可以继续发消息。
- **跟进任务**：从任务页新建任务，可暂不指定派派。全局搜索支持按完整 T 编号打开历史任务，返回后保留筛选和阅读位置。查看执行与协作动态，逐卡确认，完成、取消或重开任务。
- **选择设备**：桌面或 Server 承载派派，执行可派到另一台授权设备。手机管理设备，不运行编程 CLI。
- **管理扩展**：账号级 MCP 服务与技能并列（手机「我的 → 扩展」、平板宽屏主导航）。系统时区自动同步，已建定时任务时区不变。
- **发图片和文件**：图片和文件发到派派所在的电脑。离线时拒绝发送，不改发别处。

手机从「正在运行」底部面板查看设备执行和派派协作。设备详情和智能体行尾的「···」分别管理客户端和工具更新，紫蓝小点标识可更新，问号打开帮助。实体机可选起始目录，任务详情按需显示完成标准和失败摘要。

构建、签名和测试见上方平台指南；跨端行为与权限见[客户端契约](../../docs/okf/services/多端客户端形态.md)和[服务接口](../../server/README.md)。
