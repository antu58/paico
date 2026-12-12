---
name: skiff-design
description: PaiCo Design System — strict superset of Linear's visual specification (`DESIGN.md` from getdesign.md / linear.app) combined with battle-tested cross-platform UI craft for Web, Electron desktop (macOS/Linux/Windows), iOS/iPadOS, and Android. Use when designing, styling, building, polishing, or reviewing Linear-inspired UI—especially PaiCo AI workspaces, project management tools, developer workbenches, or cross-platform apps needing unified near-black/crisp-light surfaces, hairline borders, crisp typography, restrained lavender-blue accents, clean popovers, navigation shells, modals, forms, empty states, and error messages across desktop, web, tablet, and mobile. Do not force onto unrelated projects that already define their own distinct design system unless explicitly requested.
license: MIT
metadata:
  version: "1.2.0"
  display_name: "派派协作设计规范"
  publisher: antu58
---

# 派派协作设计规范（Linear 视觉底座 × 四端实战工艺）

本 Skill 将 **Linear 设计系统（`DESIGN.md`）** 与跨 **Web、Electron 桌面端（macOS / Linux / Windows）、iOS / iPadOS、Android** 沉淀出的实战界面工艺整合为一套完整设计规范，适用于 AI 工作台、研发协作工具与多端现代应用。

## 规范文档（按需读取）
- **视觉底座（色彩、字阶、间距、极细描边、深浅主题）**：[references/DESIGN.md](references/DESIGN.md)
- **四端实战工艺（去废话红线、全端统一派派协作视觉、桌面/Web/平板/手机响应式布局、浮层阴影与现代交互范式）**：[references/cross-platform-craft.md](references/cross-platform-craft.md)

---

## 核心设计铁律（每次写 UI 前必对照）

1. **先读规范再落代码：克制低噪、阶梯表面、单一强调色**
   - 构建页面、组件、原型或做视觉评审前，先查阅 [references/DESIGN.md](references/DESIGN.md) 中的色彩层级（`#010102` 画布、`#0f1011`~`#191a1b` 阶梯表面、`#23252a` `1px` 低对比极细描边、`#5e6ad2` 克制单一强调色）、字阶排版与组件约束；深浅主题同步精致，避免偏离成泛用紫蓝渐变或厚重黑边框；
   - **克制使用强调色**：仅在品牌标识、焦点态、关键 CTA 等极少数高优先级位置使用强调色，大面积界面保持高信噪比低噪灰阶；
   - **响应式一致**：同时覆盖桌面端与移动端时，重点遵循 `DESIGN.md` 中的 `Responsive Behavior`（断点、触控热区、折叠策略）。
2. **信息降噪、视觉自明与人话红线**
   - 严禁把后台逻辑、权限机制、开户限制、路由规则或级联说明写成常驻灰色说明书文字铺在主界面；
   - **视觉自明原则**：图标/色块本身已经说清含义的选项（如应用图标切换、状态圆点）不叠加多余文字说明（语义放 `aria-label`/`title`）；左侧窄列表行只留「图标 + 单行省略名 + 右侧状态点」，不硬塞类型/数量胶囊和第二行统计副字；
   - **单源操作原则**：顶栏已有 `+` 时左栏列表内绝不再放重复「+ 添加…」行或空分组标题；无子项条目不显示冗余 `+` 和展开新建行；详情页低频/破坏性操作与启停开关全部收口至标题行右上角（开关 + `...` 菜单，结果走轻量 Toast），分组管理收成分组标题最右的圆形 `+` 按钮；
   - 严禁重复抬头（顶栏一遍、正文大字又一遍）、严禁裸露服务器 URL、本机安装路径、内部英文状态枚举（全端多语言本地化）或「跟随默认」模糊下拉项（直接默认选中真实生效的具体值）；
   - 错误提示必须说人话（精准映射业务错误原因，禁止对用户抛出“请求内容无效”等机器套话）。
3. **四端视觉高度统一（以派派协作 Web / 桌面端设计语言为主导）**
   - **桌面端（Electron）**：沉浸式一体顶栏；macOS / Linux 窗口按钮在左上（只放纯文字品牌名），Windows 窗口按钮在右上（前端自绘与平台一致的细线三按钮，左上放「图标 + 品牌名」）；侧栏图标精致紧凑、底部入口等距居中、选中态无左侧竖线；倒 L 形外框（非对话页与左栏折叠后）去多余竖线并仅在内容区左上内角加精致小圆角；同级页面页头高度、字号与按钮尺寸严格统一，切菜单零跳动；右侧已去抬头栏的主从页，左栏页头同步去掉孤立底边横线。
   - **Web 网页端**：无系统窗口标题栏时，最左窄图标栏竖线通顶且顶部居中只放小图标（去品牌文字）；对话页左栏标题与 `+` 直接上移合并进最顶部导航栏（不白占第二层页头）；不需要顶部标签栏的非对话页直接去掉上方空白顶栏直抵视口最顶、无圆角；辅助详情侧栏优先用悬浮抽屉，不挤压正文区。
   - **iOS / iPadOS 与 Android（以派派协作统一视觉为主导，不再强求原生组件风格）**：
     - 取消“全页面强套 iOS 系统 `Form`/`List`/`insetGrouped` 或 Android Material 3 风格”的限制；**所有页面（含登录页、导航壳层、会话、表单、卡片、空态、详情页）统一以派派协作 Web / 桌面端设计规范（Linear 色阶、`1px/1dp/1pt` 极细描边、精致输入框与按钮、克制排版与留白）为主导**；
     - **iPad / Android 平板宽屏**：直接对齐派派协作网页/桌面端的多栏与顶栏布局体验；
     - **iPhone / Android 手机竖屏**：直接对齐派派协作网页移动端响应式适配风格（精简单层顶栏、清晰触控热区、无叠罗汉双顶栏），让 Web 移动端与原生 App 视觉浑然一体；
     - **系统能力按需借用、不喧宾夺主**：仅在弹窗、操作菜单（`Menu`）、底部抽屉（`Sheet`）、相册/文件选择器、系统键盘与返回手势等承载层按需复用系统原生交互，绝不让系统默认设置页风格破坏产品整体审美。
4. **高质感浮层、精密控件对齐与有温度空态**
   - **浮层与弹窗质感**：统一多层柔和环境阴影 + 极细外描边 + 内外同心圆角 + 极细分组分隔线（深浅主题专属阴影参数）；多类型新增入口用顶栏 `+` 菜单按钮直接选型并弹出一步填齐名称与密钥的专属弹窗，不建空壳；
   - **控件精密间距与光学对齐**：全站 `<select>` 下拉框右侧小箭头必须留足与左侧对称的内边距（绝不紧贴右边框）；卡片头部优先紧凑单行 + 严格省略限位（胶囊永不折行、最多贴到右侧 `...` 安全间距处）；进度条类指标采用三列严丝合缝对齐（固定宽紧凑短标签如 `7d`/`5h` + 真正撑满中间弹性宽度的进度条 + 与上方 `...` 右齐平的等宽纯数值），多分类指标把类别抽成克制小标题绝不塞进窄左列截断；
   - **空状态视觉居中与行动引导**：所有独立空白页及空左栏占位块必须在可用区域内**真正水平+垂直居中**（左栏空态配深浅自适应极简插画）；空主从页右侧直接展示可点击行动的引导/推荐卡片，而非干巴巴一行字加孤立按钮；
   - **设置归口**：零散配置项不堆进头像弹出菜单，统一收口到屏幕中央大号分类「设置」弹窗（支持 `⌘,` / `Ctrl+,`），头像菜单保持极简（账号中心 / 设置 / 退出登录）；
   - **异步反馈闭环**：后台/耗时操作成功不写通知库仅弹轻量 Toast 气泡，失败持久化落库并点亮通知小铃铛红点（支持一键重试或忽略）；
   - **高危操作保护**：不可逆删除类操作只把后果说明放在强力二次确认弹窗内（列清删除范围与不影响项），并要求输入精确确认口令后才启用红色危险按钮。
5. **项目级落地与边界保护**
   - **项目级落地**：如果用户为某个新仓库正式采用这套风格，可按需将 [references/DESIGN.md](references/DESIGN.md) 复制到该项目根目录作为 `DESIGN.md`（或在该项目根目录执行 `npx getdesign@latest add linear.app` 同步上游基线），并结合 [references/cross-platform-craft.md](references/cross-platform-craft.md) 按业务需求微调；
   - **不污染既有独立风格项目**：对已有明确自有视觉体系的项目，除非用户明确要求改用本规范，否则不强行覆盖。
