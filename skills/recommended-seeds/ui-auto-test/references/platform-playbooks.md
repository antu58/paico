# 各端自动化 UI 测试落地细则与看图核查清单

## 一、Android 落地细则
- **隔离方案**：为 UI 测试配置独立包名（如 `applicationIdSuffix ".uitest"` 或独立测试存储命名空间），使 `SharedPreferences` / `EncryptedSharedPreferences` / `DataStore` / 缓存目录与正式包完全物理分离。
- **安装铁律**：向模拟器安装正式调试包给人工验收时，始终执行 `adb install -r <apk>`，严禁 `adb shell pm clear <正式包名>` 或 `adb uninstall <正式包名>`。
- **单机双视口技巧**：复用唯一手机模拟器，宽屏测试通过 `adb shell wm size <W>x<H>` 与 `wm density <D>` 切换平板视口跑完回归与截图，结束后在 `finally` 中必跑 `wm size reset && wm density reset`。
- **字节级隔离自验**：首次落地隔离机制时，校验正式包数据目录在跑完完整 `connectedDebugAndroidTest` 前后的文件哈希/内容完全不变。

## 二、iOS / iPadOS 落地细则
- **隔离方案**：在测试宿主或启动参数（如 `--ui-testing` / `TEST_RUNNER_*`）生效时，强制将 `UserDefaults` 切到独立 `suiteName`、Keychain 切到独立 `kSecAttrService` 前缀、草稿与下载缓存切到独立临时目录。
- **模拟器复用法**：使用 `xcrun simctl list devices` 选取本机已有的固定 1 台 iPhone + 1 台 iPad 模拟器，**严禁调用 `xcrun simctl create`**；测试完成后关闭不需要留在前台的辅助模拟器。
- **构建与渲染验收**：`xcodebuild build` 核查 Swift 源码 **0 warnings**；测试内直接渲染真实 SwiftUI 窗口并导出中英文 × 深浅色截图，确认原生 `TabView` / `NavigationStack` / `.toolbar` / `.sheet` 无截断无越界。

## 三、Web / Electron 桌面端落地细则
- **隔离方案**：统一提供测试目录工厂：
  - 持久测试目录（存放在 `/tmp` 或独立缓存区，自动检测 `.app-shell[data-auth-state="signed-in"]` 决定是否跳过登录）；
  - 一次性空白目录（供登录页、报错映射、登出测试使用，测完清理）。
- **跨平台壳层矩阵**：覆盖桌面宽屏、窄屏、深色/浅色、中/英文，以及需要时模拟 `darwin` / `linux` / `win32` 顶栏窗口按钮避让与浏览器非 Electron 态。
- **macOS 签名与钥匙串验证**：若涉及 Electron 本地打包，验证真实证书签名与连续重启无系统钥匙串弹窗（检查无新增 `SecurityAgent` / `authorizationhost` 授权阻塞）。

## 四、AI 看图复核必查 8 项
逐张读取真实截图时，必须明确排查以下 8 点，命中任一项即打回修复：
1. **文本与按钮裁切**：换行截断、省略号过早触发、输入框或底部按钮被键盘/边界遮挡；
2. **层级与对齐偏差**：顶栏横竖线错位、圆角锯齿、图标与文字未垂直居中、左右留白不均；
3. **重复抬头与叠罗汉顶栏**：移动端二级页顶部套双层导航栏、详情页上方出现与正文标题重复的抬头栏；
4. **废话与开发术语残留**：主界面出现常驻灰色规则说明书、裸露服务器 URL、本机二进制路径、未翻译英文内部枚举（如 `off/xhigh`）；
5. **模糊默认项**：下拉框显示「跟随默认」而非具体生效值；
6. **深浅主题异常**：浅色模式白字糊底、深色模式黑框刺眼、弹窗缺少层次感看不清边界；
7. **状态指示失真**：进行中/需要你/未读/已读等状态图标混淆、重复叠放多余小红点/蓝点；
8. **响应式破版**：窄屏或平板分屏下内容被挤压变形、弹窗超出视口无法滚动。
