---
name: ui-auto-test
description: High-efficiency cross-platform UI automation testing and visual acceptance workflow for Android, iOS/iPadOS, Web, and Electron desktop apps. Use when designing, writing, running, or repairing automated UI regression tests, capturing multi-viewport/dark-light/bilingual screenshots, isolating test storage from a developer's manual login session, reusing logged-in test state, or preventing simulator/emulator proliferation.
license: MIT
metadata:
  version: "1.0.0"
  display_name: "UI自动化测试"
  publisher: antu58
---

# UI 自动化测试（跨端全交互回归与视觉验收）

本 Skill 沉淀了一套面向 **Android、iOS/iPadOS、Web 与 Electron 桌面端**的高效自动化 UI 验收工作流：用代码驱动高速跑完完整交互链路，再用真实渲染截图做逐张目视核验，同时绝不破坏开发者的日常验收环境、绝不浪费本机硬盘和内存。

各端落地细则与核查清单见：[references/platform-playbooks.md](references/platform-playbooks.md)。

---

## 一、核心原则：代码驱动快跑 + 真实看图复核

1. **禁止低效的人工式慢点**：不要让 Agent 靠“截一帧 → 猜坐标 → 点一下”慢速操作界面。将核心页面导航、表单校验、弹窗/抽屉、报错与二次确认、多语言与深浅主题切换沉淀为**可反复执行的自动化 UI 测试代码**：
   - **Android**：Compose / Instrumentation UI Test（`connectedDebugAndroidTest`），1～2 分钟内跑完手机 + 平板全交互回归；
   - **iOS / iPadOS**：XCTest 真渲染宿主测试，覆盖 iPhone 与 iPad 双端真实 SwiftUI 渲染与本机网关联调；
   - **Web / Electron**：Playwright / CDP 驱动真实 Chrome 或打包后 Electron 应用，批量跑宽/窄屏 × 深/浅 × 多语言矩阵。
2. **必须真人级看图复核（不可只看测试绿灯）**：
   - 自动化脚本在每个关键状态自动导出真实截图（归档到 `/tmp/...`）；
   - 测试全绿后，必须亲自逐张读图核对：**裁切、越界、遮挡、元素重叠、重复标题、多余灰字说明书、裸露英文内部枚举或文件路径、深浅主题对比度与对齐**；
   - 看图发现任何视觉瑕疵，立刻改代码并重跑全量测试，直到功能测试与视觉复核双全绿。

---

## 二、三条绝对不可违反的隔离与资源红线

### 红线 1：测试与人工验收 100% 物理隔离（严禁踢掉正式登录态）
- **Android**：
  - 自动化 UI 测试使用独立测试应用包（如 `*.uitest` / 独立 `applicationIdSuffix`）或隔离测试存储，与正式 App 的会话、偏好、Keystore、缓存彻底物理隔离；
  - 更新安装正式包一律使用保留数据的覆盖安装（`adb install -r`），**严禁对正式包执行 `pm clear`、卸载重装或清空正式应用数据**。
- **iOS / iPadOS**：
  - 测试启动时通过启动参数/环境变量强制切换到独立的 `UserDefaults(suiteName:)`、测试专用 Keychain 分组与临时缓存目录，绝不读写或清空正式账号的 Keychain 与偏好。
- **Web / Electron 桌面端**：
  - 测试统一使用独立隔离的 `--user-data-dir` / 临时浏览器 profile，严禁读写或清空正式 `Application Support` 用户数据目录。

### 红线 2：测试自身识别“是否已登录”，复用持久测试态
- **暴露无视觉干扰的认证态标识**：例如 Web 根节点挂 `data-auth-state="signed-in|signed-out"`，移动端提供无视觉影响的语义/测试状态标识；
- **两类测试分离**：
  - **登录后业务回归测试**：启动先检测隔离测试存储是否已处于登录态——**已登录直接跳过登录从主界面开跑**，避免每次跑回归都重复发验证码、撞 429 限流或白耗时间；
  - **未登录 / 登录报错 / 登出测试**：始终使用**一次性空白隔离存储**，测完即丢弃，既不污染正式账号也不破坏持久测试态。

### 红线 3：严控模拟器与硬件资源（严禁新建一堆僵尸 QA 机）
- **永远靠代码内存储/包名隔离，绝不靠克隆多台模拟器实现隔离**；
- **iOS / iPadOS**：严禁 worker 每轮调用 `xcrun simctl create` 新建一堆 `QA` 模拟器！固定复用本机现有的 **1 台 iPhone 模拟器 + 1 台 iPad 模拟器**；测试结束后若无需留给人工验收，及时 `shutdown` 辅助模拟器，不留后台僵尸机占用内存和硬盘；
- **Android**：严禁新建额外 AVD！固定只复用本机唯一模拟器；需要测平板宽屏时，在测试脚本内临时切换分辨率/DPI（如 `wm size` / `wm density`）跑完宽屏断言与截图后**务必恢复原手机分辨率**，零额外磁盘占用。

---

## 三、标准执行闭环

1. **先查隔离与设备现状**：确认当前测试是否已物理隔离、是否有现成固定模拟器可用（绝不新造模拟器）；
2. **编写/补齐交互回归用例**：新增或修改任何交互、状态、弹窗、报错或跨端差异时，把对应断言与关键截图点写进自动化测试；
3. **执行全量构建、单测与 UI 测试**：确保编译 0 错（iOS 要求 Swift 源码 0 warnings）、单测与 UI 测试 0 失败；
4. **逐张看图复核**：按 `深色 + 浅色`、`中文 + 英文`、`手机 + 平板 / 宽 + 窄屏` 矩阵逐张读图核验；
5. **非破坏性更新人工验收端**：如更新本机桌面端或手机模拟器给人工验收，只做保留登录态的覆盖安装（并验证正式登录态未受影响）；
6. **诚实汇报验证边界**：交付报告中明确列明已跑用例数、截图目录与实测项，以及因物理限制未自动化的边界（如真机摄像头、物理手势、外部第三方正式租户）。
