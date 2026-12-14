import NetworkBasePush
import SwiftUI
import CryptoKit
import Network

enum Language: String, CaseIterable { case system, zh, en }
enum Appearance: String, CaseIterable { case system, light, dark
    var scheme: ColorScheme? { self == .system ? nil : (self == .light ? .light : .dark) }
}

@MainActor
final class Preferences: ObservableObject {
    let defaults: UserDefaults
    @Published var language: Language { didSet { defaults.set(language.rawValue, forKey: "language") } }
    @Published var appearance: Appearance { didSet { defaults.set(appearance.rawValue, forKey: "appearance") } }
    let installationID: String
    init(defaults: UserDefaults = SkiffStorage.current.defaults) {
        self.defaults = defaults
        language = Language(rawValue: defaults.string(forKey: "language") ?? "") ?? .system
        appearance = Appearance(rawValue: defaults.string(forKey: "appearance") ?? "") ?? .system
        installationID = defaults.string(forKey: "device.installation") ?? UUID().uuidString.lowercased()
        defaults.set(installationID, forKey: "device.installation")
    }
    var acceptLanguage: String {
        switch language {
        case .zh: return "zh-CN"
        case .en: return "en-US"
        case .system: return Locale.autoupdatingCurrent.identifier(.bcp47)
        }
    }
    var chinese: Bool { language == .zh || (language == .system && Locale.autoupdatingCurrent.language.languageCode?.identifier == "zh") }
    var locale: Locale { language == .system ? .autoupdatingCurrent : Locale(identifier: language == .zh ? "zh-Hans" : "en") }
    func text(_ zh: String, _ en: String) -> String { chinese ? zh : en }
    func hasRegisteredDevice(_ id: String) -> Bool { defaults.bool(forKey: "device.registered." + id) }
    func rememberRegisteredDevice(_ id: String) { defaults.set(true, forKey: "device.registered." + id) }
    func status(_ value: String) -> String {
        switch value {
        case "needs-you": text("待你确认", "Needs you")
        case "todo": text("待办", "To do")
        case "doing": text("进行中", "In progress")
        case "done", "succeeded", "completed": text("已完成", "Completed")
        case "blocked": text("已阻塞", "Blocked")
        case "queued": text("排队中", "Queued")
        case "running": text("执行中", "Running")
        case "waiting_user": text("待你确认", "Needs you")
        case "failed": text("失败", "Failed")
        case "canceled", "cancelled": text("已取消", "Cancelled")
        case "connected": text("已连接", "Connected")
        case "configured": text("已配置", "Configured")
        case "disabled": text("未启用", "Disabled")
        case "unconfigured": text("未配置", "Not configured")
        case "starting": text("正在启动", "Starting")
        case "connecting": text("连接中", "Connecting")
        case "reconnecting": text("重新连接中", "Reconnecting")
        case "disconnected": text("已断开", "Disconnected")
        case "error": text("连接失败", "Connection failed")
        case "confirmed": text("已确认", "Confirmed")
        case "allowed": text("已允许", "Allowed")
        case "denied": text("已拒绝", "Denied")
        case "expired": text("已过期", "Expired")
        default: value
        }
    }
    func taskStatus(_ value: String) -> String {
        switch value {
        case "planned": text("计划中", "Planned")
        case "todo": text("待办", "Todo")
        case "doing": text("进行中", "In progress")
        case "needs-you": text("待确认", "Needs you")
        case "blocked": text("受阻", "Blocked")
        case "done": text("已完成", "Done")
        case "canceled", "cancelled": text("已取消", "Canceled")
        default: text("未知", "Unknown")
        }
    }
    func activityStatus(_ value: String) -> String {
        switch value {
        case "queued": text("排队中", "Queued")
        case "running": text("执行中", "Running")
        case "waiting_user", "needs-you": text("待确认", "Needs you")
        case "allowed", "denied", "expired", "confirmed": status(value)
        case "succeeded", "completed", "done": text("已完成", "Completed")
        case "failed": text("失败", "Failed")
        case "canceled", "cancelled": text("已取消", "Canceled")
        case "delivered": text("已送达", "Delivered")
        case "blocked": text("受阻", "Blocked")
        default: text("已更新", "Updated")
        }
    }
    func workspaceActionError(_ error: Error) -> String {
        if case SkiffError.workspaceActionExpired = error {
            return text("配置已变化，确认卡已失效，请重新提出。", "Configuration changed. This request expired; ask again.")
        }
        if case SkiffError.http(409, let reason) = error {
            if reason == "expired" {
                return text("配置已变化，确认卡已失效，请重新提出。", "Configuration changed. This request expired; ask again.")
            }
            if reason == "ACTIVE_WORKERS_EXIST" || reason.contains("ACTIVE_WORKERS_EXIST") {
                return text("设备智能体仍有任务执行，请等待结束或先停止执行。", "The device agent is still running tasks. Wait for them to finish or stop them first.")
            }
            return text("确认暂不可用，请刷新后重试。", "Confirmation is unavailable. Refresh and try again.")
        }
        return text("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
    }
    func projectNodeRelationError(_ error: Error) -> String {
        if case SkiffError.invalidInput = error {
            return text("请输入不含凭据的一句话用途备注（最多 200 字）。", "Enter a one-line purpose without credentials, up to 200 characters.")
        }
        if case SkiffError.http(let status, _) = error {
            if status == 400 {
                return text("请输入不含凭据的一句话用途备注（最多 200 字）。", "Enter a one-line purpose without credentials, up to 200 characters.")
            }
            if status == 404 {
                return text("项目或设备已不存在。", "The project or device no longer exists.")
            }
        }
        return text("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
    }
    func projectTaskError(_ error: Error) -> String {
        if case SkiffError.invalidInput = error {
            return text("请检查任务标题和摘要。", "Check the task title and summary.")
        }
        if case SkiffError.http(let status, _) = error {
            if status == 409 { return text("任务状态已变化，请刷新查看。", "The task status has changed. Refresh to view it.") }
            if status == 404 { return text("任务已不存在。", "The task no longer exists.") }
            if status == 400 { return text("请检查任务标题和摘要。", "Check the task title and summary.") }
        }
        return text("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
    }
    func thinking(_ value: String) -> String {
        NodeAgent.thinkingLabel(value, chinese: chinese)
    }
    var modelThinkingTitle: String { text("模型设置", "Model") }
    func connectorTestMessage(_ value: String) -> String {
        switch value {
        case "连接器配置不完整": text(value, "Connection settings are incomplete.")
        case "飞书凭据不可用": text(value, "Feishu credentials are unavailable.")
        case "企业微信凭据不可用": text(value, "WeCom credentials are unavailable.")
        case "连接器凭据不可用": text(value, "Connector credentials are unavailable.")
        case "平台连接或认证失败": text(value, "The platform connection or authentication failed.")
        case "平台请求失败或超时": text(value, "The platform request failed or timed out.")
        case "平台未授予访问令牌，请检查连接器凭据": text(value, "The platform did not grant an access token. Check the credentials.")
        case "Webhook 配置无效", "Webhook 地址无效": text(value, "The Webhook settings or URL are invalid.")
        case "Webhook 目标必须是公网 HTTPS 地址": text(value, "The Webhook requires a public HTTPS URL.")
        case "入站配置或签名无效": text(value, "The receiving configuration or signature is invalid.")
        case "出站推送已关闭": text(value, "Outgoing messages are disabled.")
        case "Webhook 请求失败或超时": text(value, "The Webhook request failed or timed out.")
        default:
            if value.hasPrefix("连接测试失败：HTTP ") {
                text(value, value.replacingOccurrences(of: "连接测试失败：", with: "Connection test failed: "))
            } else { value }
        }
    }
    func message(_ error: Error) -> String {
        if case SkiffError.http(_, let reason) = error {
            if reason.hasPrefix("SECRETARY_PROTECTED") {
                return text("艾拉不可删除。", "Ella cannot be deleted.")
            }
            if reason.hasPrefix("invalid device alias") {
                return text("设备名称最多 60 个字符，不能含换行或控制字符。", "Device names can have at most 60 characters and no line breaks or control characters.")
            }
            switch reason {
            case "device not found": return text("该设备已不存在。", "This device no longer exists.")
            case "invalid connector name": return text("请填写不超过 120 字的连接器名称。", "Enter a connector name of at most 120 characters.")
            case "invalid inbound_secret", "secret must contain 8–512 non-control characters": return text("密钥须为 8–512 个字符，首尾不能有空白。", "Use 8–512 characters without surrounding whitespace.")
            case "invalid sender", "invalid allowed_senders": return text("请检查允许发送者的 ID。", "Check the allowed sender IDs.")
            case "provider account already connected": return text("这个账号已有启用的连接器。", "An enabled connector already uses this account.")
            case "provider credentials required": return text("请填写账号和密钥。", "Enter the account ID and secret.")
            case "connector not found": return text("连接器已删除。", "This connector was deleted.")
            case "target_url must be a public HTTPS URL": return text("请输入公网 HTTPS 地址。", "Enter a public HTTPS URL.")
            case "invalid signing_header": return text("请输入有效的签名请求头名称。", "Enter a valid signature header name.")
            case "connector configuration changed during test": return text("连接配置已变化，请重新测试。", "Connection settings changed. Test again.")
            default: break
            }
        }
        if case SkiffError.http(let status, let reason) = error,
           let message = loginHTTPMessage(status, reason) {
            return message
        }
        return switch error {
        case TransferError.checksum: text("文件 SHA-256 校验失败，未接收或回执。", "SHA-256 verification failed; the file was not received or acknowledged.")
        case TransferError.connectionFailed: text("点对点直连失败，请检查双方网络环境后重试。", "Direct connection failed. Check both networks and retry.")
        case TransferError.handshakeTimeout: text("建立直连超时，请检查双方网络后重试。", "Direct connection timed out. Check both networks and retry.")
        case TransferError.stalled: text("文件传输超时，未收到数据或完成回执。", "File transfer timed out waiting for data or acknowledgement.")
        case TransferError.remoteFailure(let reason): reason
        case TransferError.cancelled, TransferError.remoteCancelled: text("文件传输已取消。", "File transfer cancelled.")
        case TransferError.invalidFile: text("文件无效或已被更改。", "The file is invalid or has changed.")
        case TransferError.folderUnavailable: text("无法访问接收文件夹，请重新选择。", "The receive folder is unavailable. Select it again.")
        case SkiffError.invalidGateway: text("连接地址无效。", "Invalid connection address.")
        case SkiffError.invalidCallback, SkiffError.noChallenge: text("登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code.")
        case SkiffError.expired: text("登录已过期，请重新登录。", "Your session expired. Sign in again.")
        case SkiffError.storage: text("无法访问 Keychain。", "Keychain is unavailable.")
        case SkiffError.invalidNodeAlias: text("设备名称最多 60 个字符，不能含换行或控制字符。", "Device names can have at most 60 characters and no line breaks or control characters.")
        case SkiffError.ellaUnavailable: text("暂时找不到艾拉，请刷新后重试。", "Ella is unavailable. Refresh and try again.")
        case SkiffError.invalidInput: text("请检查必填字段和选择项。", "Check required fields and selections.")
        case SkiffError.nodeDeletionProtected(let protection): protection.message(self)
        case SkiffError.http(403, _): text("当前账号或派派没有访问权限。", "This account or Pai does not have access.")
        case SkiffError.http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED"): text("云端空间不足。请清理无用项目或会话后重试。", "Cloud storage is full. Delete unused projects or conversations and try again.")
        case SkiffError.http(413, "ATTACHMENT_TOO_LARGE"): text("单个附件必须小于或等于 20 MiB，且不能为空。", "Each attachment must be 1 byte to 20 MiB.")
        case SkiffError.http(413, "CHAT_IMAGE_SIZE_EXCEEDED"): text("每条消息的图片最多 40 MiB。", "Images may total up to 40 MiB per message.")
        case SkiffError.http(413, "ATTACHMENT_COUNT_EXCEEDED"): text("每条消息最多 5 个附件。", "Up to five attachments per message.")
        case SkiffError.sessionEngineUnavailable, SkiffError.http(409, "SESSION_ENGINE_UNAVAILABLE"):
            text("当前平台默认对话智能体暂不可用，请稍后重试或联系管理员。", "The platform’s default chat agent is temporarily unavailable. Try again later or contact your administrator.")
        case SkiffError.http(409, "SESSION_CLOSED"):
            text("当前会话已关闭，请新建或选择其他会话。", "This chat is closed. Start a new chat or select another.")
        case SkiffError.http(409, "SCHEDULE_LIMIT_REACHED"): text("定时任务已达上限，请先停用或删除其他任务。", "Schedule limit reached. Pause or delete another task first.")
        case SkiffError.http(409, "SCHEDULE_ALREADY_RUNNING"): text("定时任务正在执行或等待执行。", "This task is running or waiting to run.")
        case SkiffError.http(409, "ACTIVE_WORKERS_EXIST"): text("仍有任务正在运行，请等待任务结束后再删除。", "Tasks are still running. Wait for them to finish before deleting.")
        case SkiffError.http(409, "PENDING_CONFIRMATION"): text("请先确认或取消会话中的待确认卡片。", "Confirm or cancel the pending card first.")
        case SkiffError.http(_, "CODEX_RESET_OFFLINE"): text("设备已离线，请连接后重试。", "The device is offline. Reconnect and try again.")
        case SkiffError.http(_, "CODEX_RESET_BUSY"): text("正在处理其他重置卡请求，请稍后重试。", "Another reset card request is in progress. Try again shortly.")
        case SkiffError.http(_, "CODEX_RESET_TIMEOUT"): text("Codex 响应超时，请重试。", "Codex did not respond in time. Try again.")
        case SkiffError.http(_, "CODEX_RESET_UNAVAILABLE"): text("暂时无法获取 Codex 重置卡，请检查登录状态后重试。", "Could not access Codex reset cards. Check sign-in and try again.")
        case SkiffError.persistedMessageFailure: text("回复失败，请在原消息中重试。", "Reply failed. Retry from the original message.")
        case SkiffError.http(503, "QUEUE_CANCEL_RETRY"): text("附件暂时无法清理，请重试取消排队。", "Couldn't remove the attachments. Try canceling again.")
        case SkiffError.http(409, "STALE_RELATION"), SkiffError.http(409, "PROJECT_RELATION_EXPIRED"), SkiffError.http(409, "WORKER_DECISION_EXPIRED"): text("此确认已处理或过期。", "This confirmation was already handled or expired.")
        case CloudFailure.setupRequired: text("请先完成云电脑设置。", "Finish setting up Cloud Computer first.")
        case SkiffError.workspaceActionExpired: text("配置已变化，确认卡已失效，请重新提出。", "Configuration changed. This request expired; ask again.")
        case SkiffError.http(409, _): text("当前状态不允许此操作，请刷新并检查设备、引用或权限。", "This operation conflicts with the current state. Refresh and check devices, references or permissions.")
        case SkiffError.http(let status, _): text("网关请求失败 (\(status))。", "Gateway request failed (\(status)).")
        case SkiffError.skillReferenced: text("技能仍被派派使用，请核对引用后确认。", "The skill is still used by Pais. Review references and confirm.")
        case SkiffError.executionRoute(let route): route.message
        case SkiffError.invalidResponse, is DecodingError: text("网关返回的数据不符合接口契约。", "Gateway response does not match the API contract.")
        case is URLError: text("网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again.")
        default: text("连接失败，请检查网关和网络后重试。", "Connection failed. Check the gateway and network, then retry.")
        }
    }
    private func loginHTTPMessage(_ status: Int, _ payload: String) -> String? {
        let details = IdentityHTTPFailure.decode(payload)
        let reason = (details?.reason ?? payload).lowercased()
            .replacingOccurrences(of: "_", with: " ").replacingOccurrences(of: "-", with: " ")
        func contains(_ markers: String...) -> Bool { markers.contains { reason.contains($0) } }
        if status == 429 || contains("too soon", "rate limit", "too many requests") {
            if let seconds = details?.retryAfter {
                return text("发送过于频繁，请 \(seconds) 秒后再试。", "Too many requests. Try again in \(seconds)s.")
            }
            return text("发送过于频繁，请稍后再试。", "Too many requests. Please try again later.")
        }
        if contains("user not found or disabled", "account disabled", "account not", "not registered", "not enabled", "registration disabled", "auto registration", "access denied") {
            return text("账号未开通或已停用，请检查登录信息或联系管理员。", "This account is inactive. Check your sign-in details or contact your administrator.")
        }
        if contains("phone number", "invalid identifier", "identifier is required") {
            return text("请检查邮箱地址或手机号。", "Check your email address or phone number.")
        }
        if contains("invalid email", "email is required") {
            return text("请输入正确的邮箱地址。", "Please enter a valid email address.")
        }
        if contains("invalid login challenge", "login context expired") {
            return text("登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code.")
        }
        if contains("delivery failed") {
            return text("验证码发送失败，请稍后重试。", "Could not send the verification code. Please try again later.")
        }
        if (500..<600).contains(status) || contains("server error", "temporarily unavailable", "persist verification code") {
            return text("网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again.")
        }
        if contains("invalid verification code", "verification code does not match", "verification code expired", "invalid grant") {
            return text("验证码错误或已过期，请核对后重试或重新获取。", "Verification code is invalid or expired. Check it or request a new code.")
        }
        if status == 400 || details != nil {
            return text("登录失败，请检查登录信息或重新发送验证码。", "Sign-in failed. Check your sign-in details or request a new code.")
        }
        return nil
    }
}

@MainActor
private final class MobileSceneActivity {
    var active = true
}

@MainActor
final class AppState: ObservableObject {
    let preferences: Preferences
    let gateway: Gateway
    let storage: SkiffStorage
    private let auth: AuthService
    private let transport: URLSession?
    private let notificationTransport: URLSession?
    @Published private(set) var workspace = Workspace()
    @Published private(set) var cloudRefresh = 0
    #if DEBUG
    private var previewCloud: PreviewCloudClient?
    #endif
    @Published private(set) var recommendedSkills: [RecommendedSkill] = []
    @Published private(set) var recommendedSkillsLoaded = false
    @Published private(set) var installingRecommendedSkillID: String?
    // The visible member's detail request follows successful workspace refreshes
    // (SSE, foreground, reconnect). It never polls.

    @Published private(set) var session: AuthSession?
    @Published private(set) var identityProfile: IdentityPerson?
    @Published private(set) var preview = false
    @Published private(set) var loading = true
    @Published private(set) var busy = false
    @Published private(set) var challengeIdentifier = ""
    @Published private(set) var loginRetryAfter: Int?
    @Published private(set) var conversations: [Conversation] = [] {
        didSet {
            reconcileCollapsedConversations()
            reconcileAvatarTurnPulses(previous: oldValue)
        }
    }
    @Published var error: Error?
    @Published private(set) var localNodeID = ""
    let transfers: DeviceTransferController
    private var authRefreshTask: Task<Void, Never>?
    private var deviceRemoved = false
    private var explicitLogin = false
    private let scene = MobileSceneActivity()
    private var sceneActive: Bool { scene.active }
    private var sceneGeneration = 0
    private var pendingReadIDs = Set<String>()
    private let networkMonitor = NWPathMonitor()
    @Published private var networkAvailable: Bool?
    let deviceTools = DeviceToolsController()
    #if DEBUG
    private var previewDeviceTools: PreviewDeviceToolsClient?
    #endif
    private var notificationTask: Task<Void, Never>?
    private var syncTask: Task<Void, Never>?
    private var streamGeneration = 0
    private var lastNotificationEventID: String?
    @Published private(set) var notificationReady = false
    @Published private(set) var approvalRequests: Set<String> = []
    var approvalsOnline: Bool { preview || (notificationReady && networkAvailable != false) }
    private var pendingWorkspace = false
    private var pendingTransfers = false
    private var pendingNodes = false
    private var pendingCloud = false
    private var pendingProjects = false
    private var pendingProfile = false
    private var pendingStreams = false
    private var pendingIdentity = false
    private var pendingSessions = Set<String>()
    @Published private(set) var projectHistoryRevision = 0
    @Published var projectTaskJump: ProjectTaskJump?
    private var previewTaskSequence = 10
    @Published private(set) var workspaceActionsInFlight = Set<String>()
    @Published private(set) var taskActionsInFlight = Set<String>()
    @Published private(set) var liveChatStreams = LiveChatStreams()
    @Published private(set) var avatarPulses: [String: SoftAvatarPulse] = [:]
    private var avatarPulseTasks: [String: Task<Void, Never>] = [:]

    private func clearAvatarPulse(_ sessionID: String) {
        avatarPulseTasks.removeValue(forKey: sessionID)?.cancel()
        avatarPulses.removeValue(forKey: sessionID)
    }
    private func setAvatarPulse(_ sessionID: String, turn: String, mood: SoftAvatarState, duration: Duration) {
        clearAvatarPulse(sessionID)
        let pulse = SoftAvatarPulse(turn: turn, state: mood)
        avatarPulses[sessionID] = pulse
        avatarPulseTasks[sessionID] = Task { [weak self] in
            do { try await Task.sleep(for: duration) } catch { return }
            guard let self, self.avatarPulses[sessionID] == pulse else { return }
            self.clearAvatarPulse(sessionID)
        }
    }
    private func reconcileAvatarTurnPulses(previous: [Conversation]) {
        for conversation in conversations {
            if let pulse = avatarPulses[conversation.id], let next = conversation.active_turn_id, next != pulse.turn {
                clearAvatarPulse(conversation.id)
            }
        }
        // A durable reply can arrive before the ephemeral stream-end event,
        // or when a reconnect missed it. Only a settled, non-interrupted
        // assistant reply for the previously active turn counts as complete.
        for former in previous {
            guard let turn = former.active_turn_id,
                  let next = conversations.first(where: { $0.id == former.id }),
                  !next.foregroundBusy,
                  avatarPulses[next.id]?.state != .complete,
                  next.messages.contains(where: {
                      !$0.user && !$0.system && $0.turn_id == turn && $0.interrupted != true &&
                          !["failed", "canceled", "cancelled"].contains($0.status ?? "") && $0.error == nil
                  }),
                  next.messages.contains(where: { $0.user && $0.turn_id == turn && $0.status == "sent" }) else { continue }
            setAvatarPulse(next.id, turn: turn, mood: .complete, duration: .milliseconds(2500))
        }
    }
    func softAvatarState(for conversation: Conversation) -> SoftAvatarState {
        let stream = liveChatStreams.entries[conversation.id]
        let backgroundWork = conversation.executingWorkers ||
            workspace.workers.contains { $0.session_id == conversation.id && ["queued", "running"].contains($0.status) }
        return SoftAvatarState.resolve(
            conversation: conversation, stream: stream, pulse: avatarPulses[conversation.id],
            sending: sendingConversationIDs.contains(conversation.id), backgroundWork: backgroundWork)
    }
    @Published private(set) var memorySaveHints: [String: MemorySaveHint] = [:]
    private var memorySaveHintTasks: [String: Task<Void, Never>] = [:]
    private var memorySaveHintTokens: [String: UUID] = [:]
    var memorySaveSavingTimeout: Duration = .seconds(90)
    var memorySaveSavedDuration: Duration = .seconds(3)
    @Published private(set) var sendingConversationIDs = Set<String>()
    private var sendingConversationCounts: [String: Int] = [:]
    @Published private(set) var queueActions = Set<String>()
    @Published private(set) var stoppingTurns = Set<String>()
    private var previewChatTasks: [String: Task<Void, Never>] = [:]
    private struct PreviewDispatch { var agent: AgentChoice? }
    private var previewDispatches: [String: PreviewDispatch] = [:]
    private var previewQueueScenario = false
    @Published var deleteRequest: SkillDeletion?
    struct SkillDeletion: Identifiable {
        var skill: Skill; var references: [NamedRef]; var requiresServerConfirm: Bool = false
        var id: String { skill.id }
    }
    convenience init(preferences: Preferences, store: SessionStore? = nil,
                     transport: URLSession? = nil, notificationTransport: URLSession? = nil,
                     storage: SkiffStorage = .current) {
        self.init(preferences: preferences, configuration: try! Gateway(), store: store,
                  transport: transport, notificationTransport: notificationTransport, storage: storage)
    }
    #if DEBUG
    convenience init(preferences: Preferences, gateway: Gateway, store: SessionStore? = nil,
                     transport: URLSession? = nil, notificationTransport: URLSession? = nil,
                     storage: SkiffStorage = .current) {
        self.init(preferences: preferences, configuration: gateway, store: store,
                  transport: transport, notificationTransport: notificationTransport, storage: storage)
    }
    #endif
    private init(preferences: Preferences, configuration: Gateway, store: SessionStore?,
                 transport: URLSession?, notificationTransport: URLSession?, storage: SkiffStorage) {
        self.preferences = preferences
        gateway = configuration
        self.storage = storage
        self.transport = transport
        self.notificationTransport = notificationTransport
        auth = AuthService(gateway: configuration, store: store ?? storage.makeSessionStore(), transport: transport,
                           acceptLanguage: { preferences.acceptLanguage },
                           isForeground: { [scene] in scene.active })
        transfers = DeviceTransferController(defaults: preferences.defaults, storage: storage)
        avatarCache = BotAvatarCache(directory: storage.cachesDirectory.appendingPathComponent("SkiffBotAvatars", isDirectory: true))
        userAvatarCache = UserAvatarCache(directory: storage.cachesDirectory.appendingPathComponent("UserAvatars", isDirectory: true))
        if transport == nil && !storage.isIsolated {
            networkMonitor.pathUpdateHandler = { [weak self] path in
                let available = path.status == .satisfied
                Task { @MainActor [weak self] in await self?.networkAvailabilityChanged(available) }
            }
            networkMonitor.start(queue: DispatchQueue(label: "skiff.network-path"))
        }
    }
    deinit {
        networkMonitor.cancel(); notificationTask?.cancel(); syncTask?.cancel(); authRefreshTask?.cancel(); toastTask?.cancel(); pushRetryTask?.cancel()
        for task in memorySaveHintTasks.values { task.cancel() }
        for task in avatarPulseTasks.values { task.cancel() }
    }
    var signedIn: Bool { session != nil || preview }
    var authScreenState: AuthScreenState { loading ? .loading : (signedIn ? .signedIn : .signedOut) }
    var repository: Repository { Repository(auth: auth) }

    func deviceToolsOnline(_ node: Node) -> Bool { node.showsDeviceTools && node.online && (preview || networkAvailable != false) }

    func attachDeviceTools(_ presentation: UUID, node id: String) {
        guard let account = workspace.account else { return }
        let read: () -> Node? = { [weak self] in
            guard let self, self.signedIn, self.workspace.account?.user_id == account.user_id,
                  self.workspace.account?.subject == account.subject else { return nil }
            return self.workspace.nodes.first { $0.id == id && $0.showsDeviceTools }
        }
        deviceTools.attach(presentation, context: .init(node: id, read: read, online: { [weak self] in
            guard let self, let node = read() else { return false }
            return self.deviceToolsOnline(node)
        }, client: { [weak self] in
            guard let self, read() != nil else { throw DeviceToolFailure.forbidden }
            #if DEBUG
            if self.preview, let client = self.previewDeviceTools { return client }
            #endif
            let authorization = try await self.auth.deviceToolsAuthorization()
            guard read() != nil else { throw DeviceToolFailure.forbidden }
            return RemoteDeviceToolsClient(auth: self.auth, authorization: authorization)
        }, apply: { [weak self] tools, bootstrap in
            guard let self, let node = read(), !bootstrap || node.tools?.isEmpty != false,
                  let index = self.workspace.nodes.firstIndex(where: { $0.id == id }) else { return }
            if node.tools != tools { self.workspace.nodes[index].tools = tools }
        }))
    }

    var cloudClient: any CloudClient {
        #if DEBUG
        if let previewCloud, preview { return previewCloud }
        #endif
        return repository
    }

    func applyCloudReceipt(_ setup: CloudSetup, account: String) {
        guard workspace.account?.user_id == account else { return }
        revision += 1
        workspace.cloudSetup = setup
        refreshCloudWorkspace()
    }

    func refreshCloudWorkspace() {
        requestSync(workspace: true, transfers: false, immediate: true, refreshCloud: true)
    }

    func openExistingCloudWelcome() {
        guard let ella = workspace.secretary else { return }
        let titles = ["欢迎使用派派协作", "Welcome to PaiCo"]
        let welcome = conversations.filter {
            $0.botID == ella.id && $0.deleting_at == nil && $0.closed_at == nil &&
                $0.connector_kind == nil && titles.contains($0.title)
        }
        guard welcome.count == 1, let session = welcome.first else { return }
        revealConversation(session.id)
        navigationRequest = Destination(id: ella.id, conversation: session.id)
    }

    func cloudSessionExpired() {
        resetWorkspace()
        error = SkiffError.expired
    }
    private func path(_ resource: String, _ id: String? = nil) throws -> String {
        guard workspace.account != nil else { throw SkiffError.expired }
        return Repository.base + "/" + resource + (id.map { "/" + HTTPClient.segment($0) } ?? "")
    }
    private var revision = 0
    private var pendingConversationActivation: String?
    private var pendingPush: SkiffPushLink?
    private var pushNavigationRevision = 0
    private var resolvingPush = false
    private var pushRetryTask: Task<Void, Never>?
    private var pushRetryDelay = 1000
    func reportActionError(_ failure: Error) {
        if !Task.isCancelled && !MobileConnectionFailure.isCancellation(failure) &&
            (sceneActive || !MobileConnectionFailure.isTransient(failure)) {
            error = failure
        }
    }

    @discardableResult
    func perform(chatSession: String? = nil, concurrentChat: Bool = false, automatic: Bool = false,
                 retrySessionIDs: Set<String> = [], onFailure: (() -> Void)? = nil, _ action: () async throws -> Void) async -> Bool {
        let startedInScene = sceneGeneration
        if let chatSession {
            guard concurrentChat || !sendingConversationIDs.contains(chatSession) else { return false }
            sendingConversationCounts[chatSession, default: 0] += 1
            sendingConversationIDs.insert(chatSession)
        } else {
            guard !busy else { return false }
            busy = true
        }
        revision += 1
        if !automatic { error = nil }
        defer {
            if let chatSession {
                let remaining = (sendingConversationCounts[chatSession] ?? 1) - 1
                if remaining <= 0 {
                    sendingConversationCounts.removeValue(forKey: chatSession)
                    sendingConversationIDs.remove(chatSession)
                } else { sendingConversationCounts[chatSession] = remaining }
            } else { busy = false }
            revision += 1
            if !busy, pendingConversationActivation != nil {
                Task { await activatePendingConversation() }
            }
            if !busy, pendingPush != nil { Task { await consumePendingPush() } }
        }
        do {
            try await action()
            return true
        } catch SkiffError.expired {
            resetWorkspace()
            error = SkiffError.expired
            return false
        } catch CloudFailure.setupRequired {
            refreshCloudWorkspace()
            return false
        } catch {
            if automatic && (!sceneActive || MobileConnectionFailure.isTransient(error) || Task.isCancelled) {
                requestSync(workspace: true, transfers: false, refreshNodes: retrySessionIDs.isEmpty,
                            refreshProjects: retrySessionIDs.isEmpty, refreshIdentity: retrySessionIDs.isEmpty,
                            sessionIDs: retrySessionIDs)
            } else if startedInScene == sceneGeneration || !MobileConnectionFailure.isTransient(error) {
                if let onFailure { onFailure() } else { reportActionError(error) }
            }
            return false
        }
    }
    func restore() async {
        defer {
            loading = false
            startAuthRefresh()
            if pendingPush != nil { Task { await consumePendingPush() } }
        }
        guard !preview else { return }
        await perform(automatic: true) {
            session = try await auth.restore()
            if session != nil { try await reload() }
        }
    }
    func checkExpiry() async {
        guard !preview, let session else { return }
        do { _ = try await auth.validSession() }
        catch SkiffError.expired { await expireSession(session) }
        catch { /* Temporary outages retain credentials and the visible workspace. */ }
    }
    func sendCode(_ identifier: String) async {
        await perform {
            challengeIdentifier = ""
            loginRetryAfter = nil
            do { try await auth.sendCode(identifier) }
            catch {
                loginRetryAfter = (error as? SkiffError)?.retryAfter
                throw error
            }
            challengeIdentifier = identifier
        }
    }
    func login(identifier: String, code: String) async {
        defer { startAuthRefresh() }
        await perform {
            loginRetryAfter = nil
            do { session = try await auth.login(identifier: identifier, code: code) }
            catch {
                loginRetryAfter = (error as? SkiffError)?.retryAfter
                throw error
            }
            explicitLogin = true
            challengeIdentifier = ""
            try await reload()
        }
    }
    private var previewIdentity = PreviewAccountAPI()
    func identityRequest(_ path: String, method: String = "GET", fields: [String: Any]? = nil) async throws -> Data {
        if preview { return try previewIdentity.request(path, method: method, fields: fields ?? [:]) }
        do {
            let body = try fields.map { try JSONSerialization.data(withJSONObject: $0) }
            return try await auth.accountRequest(path, method: method, body: body)
        } catch SkiffError.expired {
            if let session { await expireSession(session) }
            throw SkiffError.expired
        }
    }
    func accountUpdated(_ person: IdentityPerson) {
        identityProfile = person
        workspace.account?.name = person.name
        workspace.account?.email = person.email
    }
    func accountDeleted() async throws {
        try await auth.clear()
        resetWorkspace()
    }
    // The SDK is scoped to the current authenticated origin and installation.
    private var pushClient: PushClient?
    private var pushRegistration: Task<Void, Never>?
    private var pushScope: String?
    private var pushSigningOut = false
    var pushEnabled: Bool { !pushSigningOut && !preview && !storage.isIsolated && session != nil && workspace.account != nil }
    private func configurePushClient() {
        guard !pushSigningOut, (pushEnabled || (transport != nil && !preview)), let session, let account = workspace.account,
              let base = URL(string: session.origin + "/push") else { return }
        let scope = session.origin + "|" + account.user_id
        if pushScope != scope || pushClient == nil {
            let key = "skiff.push.device"
            let id = storage.defaults.string(forKey: key) ?? UUID().uuidString.lowercased()
            storage.defaults.set(id, forKey: key)
            #if DEBUG
            let sandbox = true
            #else
            let sandbox = false
            #endif
            let config = PushConfiguration(baseURL: base, appId: "skiff", deviceId: id,
                platform: UIDevice.current.userInterfaceIdiom == .pad ? .ipados : .ios,
                sandbox: sandbox, maxRetryAttempts: 2, authTokenProvider: { [auth] in try await auth.validSession().token })
            let pushHTTP = URLSessionConfiguration.ephemeral
            pushHTTP.timeoutIntervalForRequest = 5
            pushHTTP.timeoutIntervalForResource = 8
            pushClient = PushClient(configuration: config, transport: URLSessionPushTransport(session: transport ?? URLSession(configuration: pushHTTP, delegate: NoRedirect(), delegateQueue: nil)), tokenStore: InMemoryPushTokenStore())
            pushScope = scope
        }
    }
    @discardableResult func registerPushToken(_ data: Data) -> Task<Void, Never>? {
        configurePushClient()
        guard !pushSigningOut, let client = pushClient, let scope = pushScope, let account = workspace.account else { return nil }
        let prior = pushRegistration
        pushRegistration = Task {
            await prior?.value
            guard !Task.isCancelled, self.pushScope == scope else { return }
            _ = try? await client.register(deviceToken: data, userScope: account.user_id)
        }
        return pushRegistration
    }
    private func unregisterPush() async {
        if pushEnabled { configurePushClient() }
        pushSigningOut = true
        let client = pushClient
        pushScope = nil
        pushClient = nil
        let pending = pushRegistration
        pushRegistration = nil
        await pending?.value
        if let client { try? await client.unregister() }
        if !storage.isIsolated { UIApplication.shared.unregisterForRemoteNotifications() }
    }
    func navigatePush(_ raw: String) async {
        guard !preview else { return }
        pushNavigationRevision += 1
        pushRetryTask?.cancel(); pushRetryTask = nil
        pushRetryDelay = 1000
        pendingPush = SkiffPushLink(raw)
        await consumePendingPush()
    }
    func consumePendingPush() async {
        guard sceneActive, !loading, !busy, !resolvingPush, pushRetryTask == nil,
              !preview, signedIn, let scope = workspace.account?.user_id, let target = pendingPush else { return }
        let generation = pushNavigationRevision
        resolvingPush = true
        pendingPush = nil
        defer {
            resolvingPush = false
            if pendingPush != nil && pushRetryTask == nil { Task { await consumePendingPush() } }
        }
        func current() -> Bool {
            pushNavigationRevision == generation && workspace.account?.user_id == scope && signedIn && !preview
        }
        switch target {
        case .home:
            navigationRequest = Destination(id: "", conversation: nil)
        case .conversation(let bot, let id):
            do {
                try await prepareSearchTarget(.conversation(botID: bot, sessionID: id, messageID: nil))
                guard current() else { return }
                navigationRequest = Destination(id: bot, conversation: id)
            } catch {
                guard current() else { return }
                if case SkiffError.http(let status, _) = error, status == 403 || status == 404 {
                    navigationRequest = Destination(id: "", conversation: nil)
                } else if MobileConnectionFailure.isTransient(error) || !sceneActive || Task.isCancelled {
                    if sceneActive && !Task.isCancelled && !MobileConnectionFailure.isCancellation(error),
                       workspace.bots.contains(where: { $0.id == bot && $0.deleting_at == nil }),
                       conversations.contains(where: { $0.id == id && $0.botID == bot && $0.deleting_at == nil }) {
                        revealConversation(id)
                        navigationRequest = Destination(id: bot, conversation: id)
                        requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    } else {
                        pendingPush = target
                        schedulePushRetry()
                    }
                }
            }
        }
    }
    private func schedulePushRetry() {
        guard sceneActive, pushRetryTask == nil else { return }
        let delay = pushRetryDelay
        pushRetryDelay = min(delay * 2, 15_000)
        pushRetryTask = Task { [weak self] in
            do { try await Task.sleep(for: .milliseconds(delay)) } catch { return }
            guard let self, !Task.isCancelled else { return }
            self.pushRetryTask = nil
            await self.consumePendingPush()
        }
    }
    func signOut() async {
        await perform {
            deviceTools.detach()
            if !preview { await unregisterPush() }
            try await auth.logout()
            await userAvatarCache.clearAll()
            resetWorkspace()
        }
    }
    func startPreview(includeWorkerDecisions: Bool = false, includeActiveWorkers: Bool = false, includeCollaborations: Bool = false, emptyPanels: Bool = false, includeChatQueue: Bool = false, includeProjectTasks: Bool = false, includeGlobalSearch: Bool = false, includeStage2: Bool = false, includeMemoryHint: Bool = false) async {
        guard storage.isIsolated else { return }
        await perform {
            try await auth.clear()
            resetWorkspace()
            preview = true
            avatarPool = SoftAvatarCatalog.shared.assets
            previewIdentity = PreviewAccountAPI()
            #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("--preview-no-phone") {
                previewIdentity = PreviewAccountAPI(hasPhone: false)
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-dark") { preferences.appearance = .dark }
            if ProcessInfo.processInfo.arguments.contains("--preview-light") { preferences.appearance = .light }
            if ProcessInfo.processInfo.arguments.contains("--preview-notifications") || ProcessInfo.processInfo.arguments.contains("--preview-en") { preferences.language = .en }
            if ProcessInfo.processInfo.arguments.contains("--preview-zh") { preferences.language = .zh }
            #endif
            var initialWorkspace = Workspace.preview(chinese: preferences.chinese)
            #if DEBUG
            let cloudArgs = ProcessInfo.processInfo.arguments
            if cloudArgs.contains("--preview-upload-quota-full"), let index = initialWorkspace.nodes.firstIndex(where: \.isCloud) {
                initialWorkspace.nodes[index].storage_quota_bytes = initialWorkspace.nodes[index].storage_used_bytes
                if var usage = initialWorkspace.account?.cloud_storage {
                    usage.quota_bytes = usage.used_bytes
                    usage.free_bytes = 0
                    initialWorkspace.account?.cloud_storage = usage
                }
            }
            if cloudArgs.contains("--preview-cloud-onboarding") { previewCloud = PreviewCloudClient(.onboarding, expireNextLogin: cloudArgs.contains("--preview-expire-login")) }
            else if cloudArgs.contains("--preview-cloud-managed") { previewCloud = PreviewCloudClient(.managed) }
            else if cloudArgs.contains("--preview-cloud-platform") { previewCloud = PreviewCloudClient(.platform) }
            initialWorkspace.cloudSetup = previewCloud?.catalog.setup
            #endif
            recommendedSkills = RecommendedSkill.preview(chinese: preferences.chinese)
            recommendedSkillsLoaded = true
            #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("--preview-legacy-skills") {
                initialWorkspace.skills.append(.init(id: "preview-system", name: "project-bootstrap", builtin: true))
                initialWorkspace.botDetails["preview-bot", default: .init()].skills.insert("preview-system")
                initialWorkspace.skillContent["preview-system"] = "# Internal"
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-empty-skills") {
                initialWorkspace.skills = initialWorkspace.skills.filter { !$0.isPersonal }
            }
            #endif
            initialWorkspace.hideSystemSkills()
            #if DEBUG
            previewDeviceTools = PreviewDeviceToolsClient(nodes: initialWorkspace.nodes)
            #endif
            workspace = initialWorkspace
            if ProcessInfo.processInfo.arguments.contains("--preview-notifications") { workspace.notifications = [.preview(name: preferences.text("开发助手", "Developer"))] }
            #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("--preview-transfer-notification") {
                var notice = UserNotification.preview(resourceID: "preview-transfer", name: "report.pdf")
                notice.kind = "transfer.failed"; notice.resource_type = "transfer"
                notice.title = "文件传输失败"; notice.title_en = "File transfer failed"
                notice.message = "建立直连超时"; notice.message_en = "Direct connection timed out"
                notice.retry_action = ""; notice.retry_payload = [:]
                workspace.notifications = [notice]
            }
            #endif
            localNodeID = "preview-ios"
            transfers.configure(api: nil, nodeID: localNodeID, preview: true)
            if let bot = workspace.bots.first {
                var c = Conversation(botID: bot.id, title: preferences.text("产品计划", "Product roadmap"), needsYou: true)
                c.receive(preferences.text("请确认下一步计划；你可以在这里处理。", "Please confirm the next steps here."), isVisible: false)
                conversations = [c]
                if !workspace.items.isEmpty { workspace.items[0].session_id = c.id; conversations[0].messages[0].item_id = workspace.items[0].id }
            }
            #if DEBUG
            if cloudArgs.contains("--preview-cloud-onboarding"), let ella = workspace.secretary {
                var welcome = Conversation(id: "preview-cloud-welcome", botID: ella.id,
                    title: preferences.text("欢迎使用派派协作", "Welcome to PaiCo"))
                welcome.receive(preferences.text("你好，我是艾拉。", "Hi, I’m Ella."), isVisible: false)
                conversations.append(welcome)
            }
            #endif
            if let owner = workspace.secretary, let i = workspace.bots.firstIndex(where: { $0.id == owner.id }) {
                let alerts = Connector(id: "preview-alerts", bot_id: owner.id, kind: .webhook,
                    name: preferences.text("发布提醒", "Release alerts"), enabled: true, configured: true, status: "configured",
                    config: .init(inbound_enabled: true, outbound_enabled: false, adapter: "github",
                                  inbound_url: "https://preview.example.test/api/v1/webhooks/inbound/preview", inbound_secret_hint: "••••7e52"))
                workspace.bots[i].connectors = [alerts]
                if ProcessInfo.processInfo.arguments.contains("--preview-connectors") {
                    var chat = Conversation(id: "preview-channel", botID: owner.id, title: preferences.text("发布确认", "Release check"))
                    chat.connector_kind = .webhook
                    chat.connector_id = alerts.id
                    chat.receive(preferences.text("新版本已发布。", "The new release is live."), isVisible: true)
                    conversations.append(chat)
                    workspace.bots[i].connectors?[0].deliveries = [
                        .init(id: "preview-delivery", event_key: "release", session_id: chat.id, status: "succeeded",
                              signature_valid: true, is_sample: false, payload_preview: "", error_message: "", created_at: Conversation.now())
                    ]
                }
            }
            // A scheduled conversation remains available even after it ages out of the sidebar.
            conversations.append(Conversation(id: "preview-schedule-session", botID: "preview-manager",
                title: preferences.text("项目进度汇报", "Project progress report"),
                lastMessageAt: ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))))
            #if DEBUG
            if includeProjectTasks || ProcessInfo.processInfo.arguments.contains("--preview-project-tasks") { seedPreviewProjectTasks() }
            if includeStage2 || ProcessInfo.processInfo.arguments.contains("--preview-stage2") { seedPreviewStage2() }
            if ProcessInfo.processInfo.arguments.contains("--preview-approvals"), let bot = workspace.bots.first {
                let title = preferences.text("检查构建", "Review build")
                var chat = Conversation(id: "approval-session", botID: bot.id, title: title, needsYou: true)
                chat.active_turn_id = "live"
                chat.status = "running"
                var task = ProjectTask(id: "personal", project_id: nil, bot_id: bot.id, session_id: chat.id,
                                       title: title, status: "doing", code: "T-010")
                for n in 1...2 {
                    let summary = n == 1 ? preferences.text("Codex 请求执行命令", "Codex requests a command")
                                         : preferences.text("Codex 请求修改文件", "Codex requests file changes")
                    var message = ChatMessage(id: "approval-\(n)", user: false, content: summary)
                    message.turn_id = chat.active_turn_id
                    var card = QuestionCard(kind: "agent-approval", title: preferences.text("权限申请", "Permission request"),
                                            name: "", description: summary, fields: [], selections: nil)
                    card.task_id = task.id; card.activity_id = message.id; card.approval_id = "request-\(n)"
                    card.operation = n == 1 ? "command" : "file"; card.target = "workspace"
                    card.expires_at = Date.now.addingTimeInterval(150).ISO8601Format()
                    message.question_card = card
                    chat.messages.append(message)
                    var activity = ProjectActivity(id: message.id, activity_type: "needs_you", status: "needs-you",
                        summary: summary, task_id: task.id, bot_id: bot.id, session_id: chat.id)
                    activity.activity_id = message.id; activity.approval_id = card.approval_id
                    activity.expires_at = card.expires_at; activity.decision_kind = card.kind
                    task.activities.append(activity)
                }
                workspace.tasks = [task]
                conversations.append(chat)
            }
            if includeMemoryHint || ProcessInfo.processInfo.arguments.contains("--preview-memory-hint") { seedPreviewMemoryHints() }
            if includeGlobalSearch || ProcessInfo.processInfo.arguments.contains("--preview-global-search") { seedPreviewGlobalSearch() }
            if includeCollaborations || ProcessInfo.processInfo.arguments.contains("--preview-collaborations") { seedPreviewCollaborations() }
            if includeWorkerDecisions || ProcessInfo.processInfo.arguments.contains("--preview-worker-decisions") {
                seedPreviewWorkerDecisions()
            }
            if includeActiveWorkers || ProcessInfo.processInfo.arguments.contains("--preview-active-workers") {
                seedPreviewActiveWorkers()
            }
            if storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-stream-resize") {
                seedPreviewStreamResize()
            }
            if includeChatQueue || ProcessInfo.processInfo.arguments.contains("--preview-chat-queue") {
                previewQueueScenario = true
                if !conversations.contains(where: { $0.id == "preview-active-workers" }) { seedPreviewActiveWorkers() }
                let id = "preview-active-workers"
                if let i = conversations.firstIndex(where: { $0.id == id }) {
                    var message = ChatMessage(user: true, content: preferences.text("请总结这些进展", "Summarize the progress"))
                    message.status = "queued"
                    conversations[i].messages.append(message)
                    _ = beginPreviewTurn(sessionID: id, messageID: message.id)
                }
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-sidebar-b2-sparse") {
                let t = preferences.text
                workspace.bots = Array(workspace.bots.prefix(3))
                conversations = [
                    .init(id: "pattern-hello", botID: "preview-bot", title: t("你好", "Hello")),
                    .init(id: "pattern-intro", botID: "preview-member", title: t("介绍一下你自己", "Introduce yourself"))
                ]
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-sidebar-pattern-b") {
                let t = preferences.text
                let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))
                conversations = [
                    .init(id: "pattern-running", botID: "preview-bot", title: t("登录页视觉评审", "Login design review"), status: "running"),
                    .init(id: "pattern-attention", botID: "preview-bot", title: t("确认交付方案", "Confirm delivery plan"), needsYou: true),
                    .init(id: "pattern-unread", botID: "preview-bot", title: t("统一头像底色", "Shared avatar colors"), unread: 1),
                    .init(id: "pattern-read", botID: "preview-bot", title: t("同步品牌名称", "Sync brand name")),
                    .init(id: "pattern-manager-attention", botID: "preview-manager", title: t("确认客户名单", "Confirm client list"), needsYou: true),
                    .init(id: "pattern-manager-read", botID: "preview-manager", title: t("双端发版里程碑核对", "Release milestones")),
                    .init(id: "pattern-member-unread", botID: "preview-member", title: t("测试验收报告", "Test report"), unread: 1),
                    .init(id: "pattern-old", botID: "preview-independent-manager", title: t("历史讨论", "Old discussion"), lastMessageAt: old)
                ]
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-notifications") {
                let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))
                conversations += [
                    Conversation(id: "preview-recent", botID: "preview-bot", title: "Release notes"),
                    Conversation(id: "preview-history", botID: "preview-bot", title: "Previous sprint", lastMessageAt: old),
                    Conversation(id: "preview-other", botID: "preview-manager", title: "Delivery plan", status: ProcessInfo.processInfo.arguments.contains("--preview-running") ? "running" : "idle"),
                    Conversation(id: "preview-other-unread", botID: "preview-manager", title: "Review", unread: 1)
                ]
                if ProcessInfo.processInfo.arguments.contains("--preview-session-switch"),
                   let index = conversations.firstIndex(where: { $0.id == "preview-recent" }) {
                    conversations[index].messages = [.init(user: true, content: preferences.text("请整理项目进度。", "Summarize the project progress."))]
                    var historical = ChatMessage(id: "preview-old-switch", user: false, content: "Historical engine switch")
                    historical.role = "system"
                    historical.engine_switch = .init(from_engine: "codex", to_engine: "agy", to_model: "legacy")
                    conversations[index].messages.append(historical)
                    conversations[index].receive(preferences.text("已整理当前进度。", "The current progress is ready."), isVisible: true)
                }
                if ProcessInfo.processInfo.arguments.contains("--preview-running") {
                    setDraftText("Status update", sessionID: "preview-recent")
                }
            }
            #endif
            if emptyPanels || ProcessInfo.processInfo.arguments.contains("--preview-empty-panels") {
                workspace.bots = Array(workspace.bots.prefix(1))
                workspace.projects = []
                workspace.groups = []
                workspace.skills = []
                workspace.nodes = []
                workspace.schedules = []
                workspace.items = []
                workspace.botDetails = [:]
                recommendedSkills = []
                conversations = []
            }
            for index in conversations.indices where conversations[index].hasHistory {
                conversations[index].chatEngine = workspace.cloudSetup?.chat_selection?.engine ?? "codex"
            }
            ensureConversations()
            syncPreviewRelations()
        }
    }
    #if DEBUG
    private func seedPreviewGlobalSearch() {
        let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-72 * 3600))
        let now = Conversation.now()
        let keyword = "😀 飞书 12小时 · Feishu release"
        func message(_ id: String, _ text: String, date: String, user: Bool = false) -> ChatMessage {
            var m = ChatMessage(id: id, user: user, content: text)
            m.created_at = date
            return m
        }
        var current = Conversation(id: "preview-search-current", botID: "preview-bot",
            title: preferences.text("飞书 12小时协作", "Feishu release coordination"), lastMessageAt: now)
        current.messages = [message("preview-search-current-message", keyword + preferences.text("：已确认新版本。", ": New version confirmed."), date: now, user: true)]
        current.last_message_preview = current.messages.last?.content
        var historic = Conversation(id: "preview-search-history", botID: "preview-member",
            title: preferences.text("飞书 12小时历史记录", "Feishu release history"), lastMessageAt: old)
        // Put the target outside both the first and last screenful, so a
        // successful acceptance jump proves actual scroll-to-message behavior.
        historic.messages = (1...14).map { i in
            message("preview-search-history-prefix-\(i)", preferences.text("前序记录 \(i)：这是一条历史记录。", "Earlier entry \(i): prior context."), date: old)
        }
        historic.messages.append(message("preview-search-history-message", keyword + preferences.text("：历史验收目标。", ": Historic acceptance target."), date: old))
        for i in 1...18 {
            historic.messages.append(message("preview-search-history-filler-\(i)",
                preferences.text("历史记录 \(i)：这是一条后续记录。", "Follow-up \(i): another historical entry."), date: old))
        }
        historic.last_message_preview = historic.messages.last?.content
        var closed = Conversation(id: "preview-search-closed", botID: "preview-manager",
            title: preferences.text("飞书 12小时发布确认", "Feishu release confirmation"), lastMessageAt: old)
        closed.connector_kind = .feishu
        closed.closed_at = old
        closed.messages = [message("preview-search-closed-message", keyword + preferences.text("：已关闭会话的确认。", ": Confirmation in a closed chat."), date: old)]
        closed.last_message_preview = closed.messages.last?.content
        conversations.append(contentsOf: [current, historic, closed])
        if let i = workspace.projects.firstIndex(where: { $0.id == "preview-project" }) {
            workspace.projects[i].context_note = "# " + keyword + preferences.text("：共享档案。", ": Shared project notes.")
        }
        if let i = workspace.groups.firstIndex(where: { $0.id == "preview-group" }) {
            workspace.groups[i].context_note = "# " + keyword + preferences.text("：项目组共享档案。", ": Shared group notes.")
            workspace.groups[i].updated_at = now
        }
    }

    private func seedPreviewProjectTasks() {
        guard let index = workspace.projects.firstIndex(where: { $0.id == "preview-independent" }),
              let bot = workspace.bots.first(where: { $0.id == "preview-independent-manager" }),
              let sender = workspace.bots.first(where: { $0.id == "preview-manager" }) else { return }
        let p = preferences
        let deviceName = workspace.nodes.first { $0.id == "preview-mac" }?.displayName ?? "Mac Studio"
        let running = ProjectActiveTask(worker_id: "feedback-themes", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: "feedback-research", title: p.text("归纳访谈主题", "Group interview themes"),
            description: p.text("对照本周访谈，整理反复出现的需求。", "Find recurring requests in this week’s interviews."), status: "running", node_id: "preview-mac")
        let review = ProjectActiveTask(worker_id: "feedback-review", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: "feedback-review-chat", title: p.text("确认回访名单", "Review the follow-up list"),
            description: p.text("选出下轮访谈要联系的客户。", "Choose customers for the next round of interviews."), status: "waiting_user", node_id: "preview-mac")
        let queued = ProjectActiveTask(worker_id: "feedback-brief", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: nil, title: p.text("准备周报", "Prepare the weekly brief"),
            description: p.text("汇总本周反馈与后续行动。", "Summarize feedback and next steps."), status: "queued", node_id: "preview-mac")
        workspace.projects[index].active_tasks = [running, review, queued]
        var researchChat = Conversation(id: "feedback-research", botID: bot.id, title: running.title, status: "running")
        var researchRequest = ChatMessage(id: "feedback-request", user: true, content: running.description)
        researchRequest.worker_ids = [running.id]
        researchChat.messages = [researchRequest]
        researchChat.workers = [.init(id: running.id, status: running.status, summary: nil, error: nil, updated_at: Conversation.now())]
        workspace.workers.append(.init(id: running.id, bot_id: running.bot_id, task: running.title,
                                       status: running.status, node_id: running.node_id ?? "preview-mac", engine: "codex",
                                       log_summary: "", session_id: researchChat.id))
        var reviewChat = Conversation(id: "feedback-review-chat", botID: bot.id, title: review.title, needsYou: true)
        let item = Item(id: "follow-up-list", title: review.title, description: review.description, status: "needs-you", project_id: workspace.projects[index].id, session_id: reviewChat.id)
        workspace.items.append(item)
        var confirmation = ChatMessage(id: "review-candidates", user: false, content: "")
        confirmation.item_id = item.id
        confirmation.worker_ids = [review.id]
        var collaboration = ChatMessage(id: "feedback-collaboration", user: true, content: p.text("请把无障碍反馈纳入回访。", "Include accessibility feedback in the follow-up."))
        collaboration.source = MessageSource(kind: "collaboration", channel: "session", bot_name: sender.name)
        collaboration.status = "queued"
        var forwarded = ChatMessage(id: "feedback-forward", user: true, content: p.text("两位客户可以参加周四的访谈。", "Two customers can join Thursday’s interviews."))
        forwarded.source = MessageSource(kind: "forward", channel: "feishu")
        forwarded.status = "queued"
        reviewChat.messages = [confirmation, collaboration, forwarded]
        conversations += [researchChat, reviewChat]
    }

    private func seedPreviewStage2() {
        let p = preferences
        func t(_ zh: String, _ en: String) -> String { p.text(zh, en) }
        let at = Conversation.now()
        let botID = "preview-member"
        let botName = workspace.bots.first(where: { $0.id == botID })?.displayName(chinese: p.chinese) ?? t("开发助手", "Developer")
        let managerName = workspace.bots.first(where: { $0.id == "preview-manager" })?.displayName(chinese: p.chinese) ?? t("项目助手", "Project assistant")
        let researchName = workspace.bots.first(where: { $0.id == "preview-independent-manager" })?.displayName(chinese: p.chinese) ?? t("客户研究", "Customer research")
        let ellaName = workspace.bots.first(where: { $0.id == "preview-bot" })?.displayName(chinese: p.chinese) ?? t("艾拉", "Ella")
        let macNode = workspace.nodes.first(where: { $0.id == "preview-mac" })
        let macAlias = macNode?.displayName ?? "Studio Workspace"
        let macName = macNode?.name ?? "Mac Studio"
        let sharedSessionID = "session-workspace-stage2"
        let sharedTitle = t("发布与配置", "Release & configuration")
        previewProjectSequence = max(previewProjectSequence, 3)
        if !workspace.items.isEmpty { workspace.items[0].code = "T-008" }
        workspace.items.append(contentsOf: [
            Item(id: "preview-item-notes", title: t("更新项目资料", "Update project notes"), status: "doing", code: "T-009"),
            Item(id: "preview-item-archive", title: t("归档发布资料", "Archive release notes"), status: "done", code: "T-010")
        ])

        // Ensure extra personal skill for delete confirmation sample and mount preview-skill on multiple members.
        let reviewSkill = Skill(id: "skill-stage2-review", name: t("代码审查", "Code review"),
                                description: t("核查边界条件与回归测试。", "Review edge cases and regression tests."),
                                tags: [t("研发", "Engineering")])
        workspace.skills.upsert(reviewSkill)
        workspace.skillContent[reviewSkill.id] = "# " + reviewSkill.name + "\n- " + reviewSkill.description
        workspace.botDetails["preview-manager", default: .init()].skills.insert("preview-skill")
        if let idx = workspace.bots.firstIndex(where: { $0.id == "preview-manager" }) {
            var ids = workspace.bots[idx].skill_ids ?? []
            if !ids.contains("preview-skill") { ids.append("preview-skill") }
            workspace.bots[idx].skill_ids = ids
        }

        // Ensure preview-member participates in both preview-independent and preview-project.
        if let idx = workspace.projects.firstIndex(where: { $0.id == "preview-independent" }) {
            if !workspace.projects[idx].bot_ids.contains(botID) {
                workspace.projects[idx].bot_ids.append(botID)
            }
            var members = workspace.projects[idx].members ?? []
            if !members.contains(where: { $0.bot_id == botID }) {
                members.append(.init(bot_id: botID, relation_description: t("负责界面验收与发布", "Owns UI review and release")))
                workspace.projects[idx].members = members
            }
        }

        let runActivity = ProjectActivity(
            id: "worker-stage2-run", activity_type: "device_run", status: "running",
            summary: t("检查导航和响应式布局", "Review navigation and responsive layouts"),
            project_id: "preview-independent", task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            node_id: "preview-mac", node_name: macName, node_alias: macAlias, updated_at: at
        )
        let collabActivity = ProjectActivity(
            id: "activity-stage2-review", activity_type: "collaboration", status: "running",
            summary: t("正在复核交付范围", "Reviewing release scope"),
            project_id: "preview-independent", task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            target_bot_id: "preview-manager", target_bot_name: managerName, updated_at: at
        )
        let needsYouActivity = ProjectActivity(
            id: sharedSessionID, activity_type: "needs_you", status: "needs-you",
            summary: "", project_id: "preview-independent", task_id: "task-preview-config",
            bot_id: botID, session_id: sharedSessionID, updated_at: at
        )

        let independentTasks: [ProjectTask] = [
            ProjectTask(id: "task-preview-release", project_id: "preview-independent",
                        project_code: "P-003", project_name: workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("发布前界面验收", "Release UI review"),
                        summary: t("已完成主要页面检查，正在验证深浅主题。", "Main screens reviewed; checking both themes."),
                        status: "doing", created_at: at, updated_at: at,
                        activities: [runActivity, collabActivity], code: "T-001"),
            ProjectTask(id: "task-preview-config", project_id: "preview-independent",
                        project_code: "P-003", project_name: workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("更新共享文档技能", "Update shared writing skill"),
                        summary: t("等待主人确认技能变更。", "Waiting for approval of skill changes."),
                        status: "needs-you", created_at: at, updated_at: at,
                        activities: [needsYouActivity], code: "T-002"),
            ProjectTask(id: "task-preview-docs", project_id: "preview-independent",
                        project_code: "P-003", project_name: workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("整理上线清单", "Prepare rollout checklist"),
                        summary: t("汇总界面验收结果。", "Collect UI review results."),
                        status: "todo", created_at: at, updated_at: at, code: "T-003"),
            ProjectTask(id: "task-preview-plan", project_id: "preview-independent", project_code: "P-003",
                        project_name: workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("安排发布演练", "Plan release test"), status: "planned", created_at: at, updated_at: at, code: "T-006")
        ]

        // Same session creates a parallel task in another project (preview-project inside preview-group).
        let groupedTasks: [ProjectTask] = [
            ProjectTask(id: "task-preview-api", project_id: "preview-project",
                        project_code: "P-002", project_name: workspace.projects.first(where: { $0.id == "preview-project" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("核对任务接口", "Review task endpoints"),
                        summary: t("等待接口验收资料。", "Waiting for API acceptance notes."),
                        status: "blocked", created_at: at, updated_at: at, code: "T-004"),
            ProjectTask(id: "task-preview-notes", project_id: "preview-project", project_code: "P-002",
                        project_name: workspace.projects.first(where: { $0.id == "preview-project" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("准备变更说明", "Draft change notes"), status: "planned", created_at: at, updated_at: at, code: "T-007")
        ]

        let independentUnlinked = ProjectActivity(
            id: "worker-stage2-unlinked", activity_type: "device_run", status: "running",
            summary: t("梳理前端工作台结构", "Review the workspace layout"),
            project_id: "preview-independent", task_id: nil,
            bot_id: botID, session_id: sharedSessionID,
            node_id: "cloud", node_name: t("云电脑", "Cloud Computer"), updated_at: at
        )
        let groupedUnlinked = ProjectActivity(
            id: "activity-stage2-unlinked", activity_type: "collaboration", status: "queued",
            summary: t("准备发布摘要", "Preparing release summary"),
            project_id: "preview-project", task_id: nil,
            bot_id: botID, session_id: sharedSessionID,
            target_bot_id: "preview-independent-manager", target_bot_name: researchName, updated_at: at
        )

        let historyTask = ProjectTask(
            id: "task-preview-history", project_id: "preview-independent",
            project_code: "P-003", project_name: workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
            bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
            title: t("完成任务接口接入", "Connect task endpoints"),
            summary: t("接口和数据契约已验证。", "API and data contracts verified."),
            status: "done", created_at: at, updated_at: at, closed_at: at, code: "T-005"
        )
        workspace.projectTaskHistory["preview-independent"] = [historyTask]
        if storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-project-grid") {
            let samples = [
                (t("设计规范", "Design system"), t("同步组件与排版规则", "Align typography and components")),
                (t("发布日志", "Release notes"), ""),
                (t("移动端体验", "Mobile experience"), t("测试手机和平板布局", "Test phone and tablet layouts")),
                (t("团队知识库", "Team library"), t("维护共享文档", "Maintain shared documents")),
                (t("新手引导", "Onboarding"), t("梳理首次登录流程", "Review the first login"))
            ]
            for (index, sample) in samples.enumerated() {
                workspace.projects.append(Project(id: "grid-\(index)", name: sample.0, description: sample.1,
                    bot_ids: ["preview-manager", "preview-member"], code: "P-00\(index + 4)",
                    created_at: "2025-01-0\(6 - index)T12:00:00Z"))
            }
        }

        for i in workspace.projects.indices {
            if workspace.projects[i].id == "preview-independent" {
                workspace.projects[i].code = "P-003"
                workspace.projects[i].tasks = independentTasks
                workspace.projects[i].activities = [independentUnlinked]
                workspace.projects[i].node_relations = [
                    ProjectNodeRelation(project_id: "preview-independent", node_id: "preview-mac",
                                        node_name: macAlias,
                                        relation_description: t("界面开发与发布前视觉验收", "UI development and pre-release visual review"))
                ]
            } else if workspace.projects[i].id == "preview-project" {
                workspace.projects[i].code = "P-002"
                workspace.projects[i].tasks = groupedTasks
                workspace.projects[i].activities = [groupedUnlinked]
                workspace.projects[i].node_relations = []
            } else {
                workspace.projects[i].tasks = []
                workspace.projects[i].activities = []
                workspace.projects[i].node_relations = []
            }
        }
        workspace.tasks = independentTasks + groupedTasks
        workspace.activities = [independentUnlinked, groupedUnlinked]

        // Running worker linked to task-preview-release (and running on preview-codex -> triggers 409 ACTIVE_WORKERS_EXIST for disable_device_agent!)
        let stage2Worker = Worker(id: runActivity.id, bot_id: botID, task: independentTasks[0].title,
                                  status: "running", node_id: "preview-mac", engine: "codex",
                                  log_summary: runActivity.summary, session_id: sharedSessionID)
        workspace.workers.upsert(stage2Worker)

        let reviewCollab = BotCollaboration(
            id: collabActivity.id, kind: "ask", from_bot_id: botID, to_bot_id: "preview-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-review",
            title: t("复核交付范围", "Review release scope"), status: "running",
            progress_note: collabActivity.summary
        )
        let summaryCollab = BotCollaboration(
            id: groupedUnlinked.id, kind: "delegate", from_bot_id: botID, to_bot_id: "preview-independent-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-summary",
            title: groupedUnlinked.summary, status: "queued"
        )
        workspace.collaborations.upsert(reviewCollab)
        workspace.collaborations.upsert(summaryCollab)

        func makeWorkspaceCardMessage(id: String, action: String, targetID: String, label: String, members: [String]) -> ChatMessage {
            let decision = WorkerDecision(
                worker_id: id, question_id: id, kind: "decision",
                title: t("确认工作台配置", "Confirm workspace configuration"),
                summary: "「\(label)」",
                options: [.init(id: "confirm", label: t("确认", "Confirm"), style: "primary"),
                          .init(id: "cancel", label: t("取消", "Cancel"))]
            )
            var message = ChatMessage(id: id, user: false, content: "")
            message.created_at = at
            message.question_card = QuestionCard(
                kind: "worker-decision", title: decision.title, name: "", description: decision.summary,
                fields: [], selections: nil, worker_decision: decision,
                workspace_action: WorkspaceAction(proposal_id: id, action: action, target_id: targetID, affected_members: members)
            )
            return message
        }

        // 1) Shared session: update_skill confirmation card + running worker
        var sharedSession = Conversation(id: sharedSessionID, botID: botID, title: sharedTitle, status: "running", needsYou: true)
        var reqMsg = ChatMessage(id: "workspace-stage2-request", user: true,
                                 content: t("更新会议纪要技能并推进发布验收。", "Update the meeting notes skill and advance release review."))
        reqMsg.worker_ids = [runActivity.id]
        reqMsg.workers = [.init(id: runActivity.id, status: "running", summary: runActivity.summary, error: nil, updated_at: at)]
        let updateCard = makeWorkspaceCardMessage(
            id: "workspace-stage2-update", action: "update_skill", targetID: "preview-skill",
            label: workspace.skills.first(where: { $0.id == "preview-skill" })?.name ?? t("会议纪要", "Meeting notes"),
            members: [ellaName, managerName]
        )
        sharedSession.messages = [reqMsg, updateCard]
        sharedSession.worker_ids = [runActivity.id]
        sharedSession.workers = [.init(id: runActivity.id, status: "running", summary: runActivity.summary, error: nil, updated_at: at)]

        // 2) Delete skill confirmation session
        var deleteSession = Conversation(id: "session-stage2-delete", botID: botID, title: t("技能清理", "Skill cleanup"), needsYou: true)
        deleteSession.messages = [
            ChatMessage(id: "workspace-stage2-delete-req", user: true, content: t("移除不再使用的代码审查技能。", "Remove the unused code review skill.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-delete", action: "delete_skill", targetID: reviewSkill.id, label: reviewSkill.name, members: [])
        ]

        // 3) Disable device agent conflict session (409 ACTIVE_WORKERS_EXIST keeps card pending)
        var disableSession = Conversation(id: "session-stage2-disable", botID: botID, title: t("关停设备智能体", "Disable device agent"), needsYou: true)
        disableSession.messages = [
            ChatMessage(id: "workspace-stage2-disable-req", user: true, content: t("暂时停用 Mac Studio 上的 Codex。", "Temporarily disable Codex on Mac Studio.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-disable", action: "disable_device_agent", targetID: "preview-codex", label: "\(macAlias)」「Codex", members: [managerName])
        ]

        // 4) Expired workspace action session (409 expired transitions card to terminal "已失效")
        var expiredSession = Conversation(id: "session-stage2-expired", botID: botID, title: t("已变化的配置确认", "Changed config request"), needsYou: true)
        expiredSession.messages = [
            ChatMessage(id: "workspace-stage2-expired-req", user: true, content: t("更新已移除的旧技能。", "Update the removed legacy skill.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-expired", action: "update_skill", targetID: "skill-already-removed", label: t("旧发布模板", "Legacy release template"), members: [ellaName])
        ]

        conversations.upsert(sharedSession)
        conversations.upsert(deleteSession)
        conversations.upsert(disableSession)
        conversations.upsert(expiredSession)
    }

    private func seedPreviewMemoryHints() {
        let p = preferences
        guard let bot = workspace.bots.first else { return }
        let at = Conversation.now()
        var savingChat = Conversation(id: "preview-memory-saving", botID: bot.id,
                                      title: p.text("记忆保存中", "Memory saving"), lastMessageAt: at)
        savingChat.messages = [
            ChatMessage(id: "preview-memory-saving-user", user: true,
                        content: p.text("记住以后周报统一用简洁要点，每周五下午四点发给我。",
                                        "Remember to keep weekly reports in concise bullets and send them every Friday at 4 PM.")),
            ChatMessage(id: "preview-memory-saving-reply", user: false,
                        content: p.text("好的，我会按简洁要点整理周报，并在每周五下午四点发给你。",
                                        "Got it. I will format weekly reports as concise bullets and send them every Friday at 4 PM."))
        ]

        var savedChat = Conversation(id: "preview-memory-saved", botID: bot.id,
                                     title: p.text("记忆已保存", "Memory saved"), lastMessageAt: at)
        savedChat.messages = [
            ChatMessage(id: "preview-memory-saved-user", user: true,
                        content: p.text("另外把我的默认汇报风格改成先给结论再列要点。",
                                        "Also update my default summary style to lead with the conclusion followed by key bullets.")),
            ChatMessage(id: "preview-memory-saved-reply", user: false,
                        content: p.text("已了解，之后的汇报都会先给结论再列要点。",
                                        "Understood. Future summaries will start with the takeaway followed by concise bullets."))
        ]

        var idleChat = Conversation(id: "preview-memory-idle", botID: bot.id,
                                    title: p.text("常规对话", "General chat"), lastMessageAt: at)
        idleChat.messages = [
            ChatMessage(id: "preview-memory-idle-user", user: true,
                        content: p.text("帮我看下今天的日程安排。", "Check my schedule for today.")),
            ChatMessage(id: "preview-memory-idle-reply", user: false,
                        content: p.text("下午两点有产品评审，四点有发布同步。", "Product review at 2 PM and release sync at 4 PM."))
        ]

        conversations.upsert(savingChat)
        conversations.upsert(savedChat)
        conversations.upsert(idleChat)
        setMemorySaveHint(.saving, for: savingChat.id, autoClearAfter: nil)
        setMemorySaveHint(.saved(summary: p.text("新增：周报偏好；更正：汇报风格",
                                                 "Added: weekly report preference; Updated: summary style")),
                          for: savedChat.id, autoClearAfter: nil)
    }

    private func seedPreviewCollaborations() {
        guard let from = workspace.bots.first, let to = workspace.bots.first(where: { $0.id == "preview-manager" }) else { return }
        let p = preferences
        var origin = Conversation(id: "collab-origin", botID: from.id, title: p.text("发布准备", "Release preparation"), status: "running", needsYou: true)
        let tasks = [("queued","核对译文","Check translations"), ("running","校对变更说明","Review release notes"),
                     ("failed","查验导入结果","Check import"), ("canceled","整理旧草稿","Organize drafts"),
                     ("completed","核对发布日期","Verify release date"), ("waiting_user","确认交付格式","Choose delivery format")]
        for (status,zh,en) in tasks {
            let title = p.text(zh,en)
            let c = BotCollaboration(id: status, kind: "delegate", from_bot_id: from.id, to_bot_id: to.id,
                                     origin_session_id: origin.id, target_session_id: "target-" + status, title: title, status: status,
                                     progress_note: status == "running" ? p.text("正在检查第二章。","Reviewing chapter two.") : nil,
                                     result_summary: status == "completed" ? p.text("已核对日历，周五发布。","Calendar checked. Release is Friday.") : nil,
                                     error_message: status == "failed" ? p.text("缺少源文件。","Source file missing.") : nil,
                                     expect_reply: status == "queued" ? false : nil)
            workspace.collaborations.append(c)
            var message = ChatMessage(id: "message-" + status, user: false, content: "")
            var card = QuestionCard(kind: "bot-collaboration", title: "", name: "", description: "", fields: [], selections: nil)
            card.collaboration = c
            message.question_card = card
            origin.messages.append(message)
            var target = Conversation(id: c.target_session_id, botID: to.id, title: title,
                                      status: c.active ? "running" : "idle", needsYou: status == "waiting_user")
            target.source_bot_id = from.id
            target.collaboration_id = c.id
            target.messages.append(ChatMessage(user: true, content: title))
            if status == "waiting_user" {
                let decision = WorkerDecision(worker_id: "format-worker", question_id: "delivery-format", kind: "decision", title: title,
                                              summary: p.text("交付报告要用哪种格式？","Which format should the report use?"),
                                              options: [.init(id: "pdf", label: "PDF", style: "primary")])
                var question = ChatMessage(id: "delivery-question", user: false, content: "")
                question.question_card = .init(kind: "worker-decision", title: title, name: "", description: decision.summary,
                                               fields: [], selections: nil, worker_decision: decision)
                target.messages.append(question)
            }
            conversations.append(target)
        }
        conversations.append(origin)
        if ProcessInfo.processInfo.arguments.contains("--preview-collaboration-draft") {
            setDraftText(p.text("进展怎么样？", "Any update?"), sessionID: "target-waiting_user")
        }
    }
    #endif
    private func seedPreviewWorkerDecisions() {
        let p = preferences
        guard let bot = workspace.bots.first else { return }
        let decisions: [WorkerDecision] = [
            .init(worker_id: "preview-worker-permission", question_id: "preview-permission", kind: "permission",
                  node_id: "preview-mac", node_name: workspace.nodes.first { $0.id == "preview-mac" }?.displayName,
                  title: p.text("需要访问项目文件", "Project file access needed"),
                  summary: p.text("此任务需要读取项目报告，请确认是否继续。", "This task needs to read the project report. Confirm whether to continue."),
                  guide: p.text("在来源设备上确认文件访问权限后，再继续任务。", "Confirm file access on the source device before continuing."),
                  blocked_path: "/Users/demo/Projects/report.md",
                  options: [.init(id: "continue", label: p.text("继续任务", "Continue"), style: "primary"),
                            .init(id: "cancel", label: p.text("取消任务", "Cancel task"), style: "danger")], allow_custom_input: true),
            .init(worker_id: "preview-worker-decision", question_id: "preview-decision", kind: "decision",
                  node_id: "preview-mac", node_name: workspace.nodes.first { $0.id == "preview-mac" }?.displayName,
                  title: p.text("选择报告格式", "Choose the report format"),
                  summary: p.text("你希望将本次分析整理为哪种格式？", "Which format should be used for this analysis?"),
                  options: [.init(id: "markdown", label: "Markdown", style: "primary"),
                            .init(id: "pdf", label: "PDF", style: "secondary")])
        ]
        for decision in decisions {
            let sessionID = decision.question_id
            var conversation = Conversation(id: sessionID, botID: bot.id, title: decision.title, needsYou: true)
            var message = ChatMessage(id: sessionID + "-message", user: false, content: "")
            message.question_card = .init(kind: "worker-decision", title: decision.title, name: "", description: decision.summary,
                                          fields: [], selections: nil, worker_decision: decision)
            let worker = SessionWorker(id: decision.worker_id, status: "waiting_user", summary: nil, error: nil, updated_at: Conversation.now())
            message.worker_ids = [worker.id]
            message.workers = [worker]
            conversation.messages = [message]
            conversation.workers = [worker]
            conversation.worker_ids = [worker.id]
            conversations.append(conversation)
            workspace.workers.append(.init(id: worker.id, bot_id: bot.id, task: decision.title, status: worker.status,
                                           node_id: decision.node_id ?? "", engine: "codex", log_summary: "", session_id: sessionID))
        }
    }
    private func seedPreviewActiveWorkers() {
        let p = preferences
        guard let bot = workspace.bots.first else { return }
        var conversation = Conversation(id: "preview-active-workers", botID: bot.id,
                                        title: p.text("任务进度", "Task progress"), status: "running")
        for (status, task) in [("queued", p.text("整理会议纪要", "Organize meeting notes")),
                               ("running", p.text("汇总项目进展", "Summarize project progress"))] {
            let id = "preview-worker-" + status
            let worker = SessionWorker(id: id, status: status, summary: nil, error: nil, updated_at: Conversation.now())
            var message = ChatMessage(user: false, content: "")
            message.worker_ids = [id]
            message.workers = [worker]
            conversation.messages.append(message)
            conversation.worker_ids = (conversation.worker_ids ?? []) + [id]
            conversation.workers = (conversation.workers ?? []) + [worker]
            workspace.workers.append(.init(id: id, bot_id: bot.id, task: task, status: status,
                                           node_id: "preview-mac", engine: "codex", log_summary: "", session_id: conversation.id))
        }
        conversation.messages.append(.init(user: false, content: p.text("我会跟进这两项任务的进展。", "I'll follow up on both tasks.")))
        if ProcessInfo.processInfo.arguments.contains("--preview-timestamps") {
            let first = ChatMessage(id: "request", user: true, content: p.text("请整理会议纪要。", "Organize the meeting notes."))
            let reply = ChatMessage(id: "reply", user: false, content: p.text("好的，我会列出待办事项。", "I’ll list the action items."))
            let next = ChatMessage(id: "follow-up", user: true, content: p.text("再汇总项目进展。", "Summarize project progress too."))
            conversation.messages[0].id = "notes"
            conversation.messages[1].id = "progress"
            conversation.messages[2].id = "summary"
            conversation.messages.insert(contentsOf: [first, reply, next], at: 0)
            let start = Date.now.addingTimeInterval(-300)
            for i in conversation.messages.indices {
                conversation.messages[i].created_at = start.addingTimeInterval(Double(i * 60)).ISO8601Format()
            }
        }
        conversations.append(conversation)
    }
    private func resetWorkspace() {
        deviceTools.detach()
        #if DEBUG
        previewDeviceTools = nil
        #endif
        pendingPush = nil; pushNavigationRevision += 1
        pushRetryTask?.cancel(); pushRetryTask = nil
        pendingReadIDs.removeAll()
        pushScope = nil; pushClient = nil; pushRegistration?.cancel(); pushRegistration = nil; pushSigningOut = false
        clearAttachmentReferences()
        stopNotifications()
        lastNotificationEventID = nil
        approvalRequests.removeAll()
        session = nil; identityProfile = nil; preview = false; challengeIdentifier = ""; loginRetryAfter = nil
        workspace = Workspace()
        #if DEBUG
        previewCloud = nil
        #endif
        cloudRefresh += 1
        previewResetCards = [:]; previewResetAttempts = [:]
        liveChatStreams = LiveChatStreams()
        for task in avatarPulseTasks.values { task.cancel() }
        avatarPulseTasks.removeAll()
        avatarPulses.removeAll()
        clearMemorySaveHints()
        for task in previewChatTasks.values { task.cancel() }
        previewChatTasks.removeAll()
        previewDispatches.removeAll()
        previewQueueScenario = false
        stoppingTurns.removeAll(); queueActions.removeAll(); sendingConversationCounts.removeAll()
        recommendedSkills = []
        recommendedSkillsLoaded = false
        installingRecommendedSkillID = nil
        collapsedConversations = [:]
        revealedClosedConversations = []
        pendingNotificationActions = []; deletingBotIDs = []; deletedBotIDs = []; showsNotificationCenter = false
        toastTask?.cancel(); toastTask = nil; operationToasts = []
        projectHistoryRevision = 0
        projectTaskJump = nil
        workspaceActionsInFlight = []; taskActionsInFlight = []
        conversations = []
        activeConversation = nil
        conversationOwner = nil
        pendingConversationActivation = nil
        conversationToDelete = nil
        memberDeletionRequest = nil
        navigationRequest = nil
        showsGlobalSearch = false; searchMessageJump = nil
        avatarPool = []
        previewUserAvatarBytes.removeAll()
        userAvatarBusy = false
        userAvatarError = nil
        userAvatarVersion += 1
        let avatarCacheToClear = userAvatarCache
        Task { await avatarCacheToClear.clearAll() }
        deleteRequest = nil
        localNodeID = ""; authRefreshTask?.cancel(); authRefreshTask = nil
        deviceRemoved = false; explicitLogin = false; sendingConversationIDs.removeAll()
        transfers.reset()
    }
    func refresh(automatic: Bool = false) async {
        await perform(automatic: automatic) { try await reload(refreshNodes: true, refreshProjects: true) }
    }
    private func reload(refreshNodes: Bool = false, refreshProjects: Bool = false, refreshProfile: Bool = false, sessionIDs: Set<String> = []) async throws {
        if !preview {
            let account: Account = try await repository.get("/api/me")
            try await registerDevice(account)
            let noticeRevision = notificationRevision
            let ended = liveChatStreams.terminalTurns
            let checkedTurns = liveChatStreams.activeTurns
            var fresh: Workspace
            var baseTools: [String: [DeviceTool]] = [:]
            if workspace.account?.user_id == account.user_id {
                var base: Workspace
                var historyRevision: Int
                repeat {
                    base = workspace
                    baseTools = Self.deviceToolSnapshots(base.nodes)
                    historyRevision = projectHistoryRevision
                    fresh = try await repository.loadChanges(from: base, refreshNodes: refreshNodes, refreshProjects: refreshProjects, refreshProfile: refreshProfile, sessionIDs: Set(ended.keys).union(sessionIDs))
                    guard workspace.account?.user_id == account.user_id else { return }
                } while historyRevision != projectHistoryRevision || (workspace.cursor != base.cursor && workspace.cursor != fresh.cursor)
                fresh.account = account
            } else {
                clearMemorySaveHints()
                fresh = try await repository.load(account: account)
            }
            if noticeRevision != notificationRevision { fresh.notifications = workspace.notifications }
            try await applySnapshot(fresh, endedBeforeRequest: ended, checkedTurns: checkedTurns, refreshedProjects: refreshProjects, baseTools: baseTools)
            await transfers.refresh()
            startNotifications()
        }
        ensureConversations()
        if preview { syncPreviewRelations() }
    }
    private func registerDevice(_ account: Account) async throws {
        guard let session else { throw SkiffError.expired }
        let id = DeviceIdentity.id(installation: preferences.installationID, origin: session.origin, subject: account.subject)
        let api = DeviceAPI(repository: repository)
        let name = UIDevice.current.model + " · " + String(id.suffix(6))
        if localNodeID != id {
            if !explicitLogin && preferences.hasRegisteredDevice(id) {
                let nodes: [Node] = try await repository.get(Repository.base + "/nodes")
                if !nodes.contains(where: { $0.id == id }) { deviceRemoved = true }
            }
            if !deviceRemoved, explicitLogin || !preferences.hasRegisteredDevice(id) {
                // Explicit sign-in clears a prior device-deletion fence; normal
                // presence is maintained exclusively by the node WebSocket.
                try await api.register(id: id, name: name)
                preferences.rememberRegisteredDevice(id)
            }
            guard self.session == session else { throw SkiffError.expired }
            localNodeID = id
            transfers.configure(api: api, nodeID: id, preview: false)
            transfers.onConnection = { [weak self] in self?.requestSync(workspace: true, transfers: true, refreshNodes: true) }
            transfers.onFailureReported = { [weak self] in self?.requestSync(workspace: true, transfers: false) }
            transfers.onExpired = { [weak self] in
                Task { if let self, let value = self.session { await self.expireSession(value) } }
            }
        }
        explicitLogin = false
        // Mock REST transports are not actual WebSocket servers.
        if !deviceRemoved, sceneActive, transport == nil { transfers.startConnection(userID: account.user_id, name: name) }
        startAuthRefresh()
    }
    private func startAuthRefresh() {
        guard authRefreshTask == nil, !preview, let identity = session else { return }
        let service = auth
        authRefreshTask = Task { [weak self] in
            while !Task.isCancelled {
                do {
                    let value = try await service.validSession()
                    if let self, self.workspace.account == nil, self.sceneActive, !self.busy {
                        await self.refresh(automatic: true)
                        if self.workspace.account == nil {
                            try await Task.sleep(for: .seconds(15))
                            continue
                        }
                    }
                    let delay = max(value.refreshToken == nil ? 1 : 5, value.expiresAt.timeIntervalSinceNow - (value.refreshToken == nil ? 0 : 120))
                    try await Task.sleep(for: .seconds(delay))
                } catch SkiffError.expired {
                    if !Task.isCancelled { await self?.expireSession(identity) }
                    return
                } catch {
                    do { try await Task.sleep(for: .seconds(15)) } catch { return }
                }
            }
        }
    }
    func setSceneActive(_ active: Bool, stopTransfers: Bool = true) async {
        guard !Task.isCancelled else { return }
        if scene.active != active { sceneGeneration += 1 }
        scene.active = active
        deviceTools.setForeground(active)
        if !active {
            stopNotifications()
            pushRetryTask?.cancel(); pushRetryTask = nil
            if stopTransfers { transfers.stopConnection() }
            return
        }
        await recoverConnectedWorkspace()
        await consumePendingPush()
    }

    func networkAvailabilityChanged(_ available: Bool) async {
        let recovered = networkAvailable == false && available
        networkAvailable = available
        deviceTools.reconcile()
        if recovered && sceneActive { await recoverConnectedWorkspace(restartNode: true) }
    }

    // Foreground and network recovery are immediate invalidations, not retries of
    // a possibly suspended stream. A new generation resets both backoff loops.
    private func recoverConnectedWorkspace(restartNode: Bool = false) async {
        guard sceneActive, session != nil, !preview else { return }
        stopNotifications()
        // Entering background already stops the node socket. A brief inactive
        // phase (e.g. a system sheet) must not interrupt an active file transfer.
        if restartNode || !transfers.connected { transfers.stopConnection(silent: true) }
        authRefreshTask?.cancel(); authRefreshTask = nil
        if let account = workspace.account {
            startNotifications()
            requestSync(workspace: true, transfers: true, immediate: true, refreshNodes: true, refreshProjects: true,
                        recoverStreams: true, refreshIdentity: true, refreshCloud: true, sessionIDs: Set([activeConversation].compactMap { $0 }))
            try? await registerDevice(account)
        } else {
            await refresh(automatic: true)
        }
        guard sceneActive else { return }
        startAuthRefresh()
        startNotifications()
        requestSync(workspace: true, transfers: true, refreshNodes: true, refreshProjects: true)
    }

    private func expireSession(_ expected: AuthSession) async {
        guard session == expected else { return }
        try? await auth.clear()
        guard session == expected else { return }
        await userAvatarCache.clearAll()
        resetWorkspace()
        error = SkiffError.expired
    }
    private func startNotifications() {
        guard sceneActive, notificationTask == nil, !preview, let session,
              let account = workspace.account else { return }
        let generation = streamGeneration
        let lastEventID = lastNotificationEventID
        let stream = NotificationStream(gateway: gateway, transport: notificationTransport)
        let service = auth
        notificationTask = Task { [weak self] in
            await stream.run(token: session.token, userID: account.user_id, expiresAt: session.expiresAt, lastEventID: lastEventID, auth: service) { [weak self] signal in
                guard let self, !Task.isCancelled, self.session == session, self.streamGeneration == generation else { return }
                await self.handleNotificationSignal(signal, session: session)
            }
        }
    }
    func handleNotificationSignal(_ signal: NotificationSignal, session: AuthSession) async {
        switch signal {
        case .ready:
            clearMemorySaveHints()
            cloudRefresh += 1
            notificationReady = true
            requestSync(workspace: true, transfers: true, refreshNodes: true, refreshProjects: true, refreshProfile: true, recoverStreams: true, refreshIdentity: true, refreshCloud: true)
        case .disconnected:
            clearMemorySaveHints()
            notificationReady = false
        case .expired:
            clearMemorySaveHints()
            await expireSession(session)
        case .changed(let event):
            await receiveWorkspaceEvent(event)
        }
    }
    func memorySaveHint(for sessionID: String?) -> MemorySaveHint? {
        guard let sessionID, !sessionID.isEmpty else { return nil }
        return memorySaveHints[sessionID]
    }
    func clearMemorySaveHints() {
        for task in memorySaveHintTasks.values { task.cancel() }
        memorySaveHintTasks.removeAll()
        memorySaveHintTokens.removeAll()
        if !memorySaveHints.isEmpty { memorySaveHints.removeAll() }
    }
    private func clearMemorySaveHint(for sessionID: String) {
        memorySaveHintTasks.removeValue(forKey: sessionID)?.cancel()
        memorySaveHintTokens.removeValue(forKey: sessionID)
        memorySaveHints.removeValue(forKey: sessionID)
    }
    private func setMemorySaveHint(_ hint: MemorySaveHint, for sessionID: String, autoClearAfter duration: Duration?) {
        memorySaveHintTasks.removeValue(forKey: sessionID)?.cancel()
        let token = UUID()
        memorySaveHintTokens[sessionID] = token
        memorySaveHints[sessionID] = hint
        guard let duration else { return }
        memorySaveHintTasks[sessionID] = Task { [weak self] in
            do { try await Task.sleep(for: duration) } catch { return }
            guard !Task.isCancelled, let self, self.memorySaveHintTokens[sessionID] == token else { return }
            self.memorySaveHintTasks.removeValue(forKey: sessionID)
            self.memorySaveHintTokens.removeValue(forKey: sessionID)
            self.memorySaveHints.removeValue(forKey: sessionID)
        }
    }
    private func applyMemorySaveStatusEvent(_ event: WorkspaceEvent) {
        let payloadSessionID = event.payload.session_id?.trimmingCharacters(in: .whitespacesAndNewlines)
        let resourceSessionID = event.resource_id.trimmingCharacters(in: .whitespacesAndNewlines)
        let sessionID = (payloadSessionID?.isEmpty == false ? payloadSessionID : nil)
            ?? (resourceSessionID.isEmpty ? nil : resourceSessionID)
        guard let sessionID else { return }

        let status = event.payload.status?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        switch status {
        case "saving":
            setMemorySaveHint(.saving, for: sessionID, autoClearAfter: memorySaveSavingTimeout)
        case "saved":
            if event.payload.changed == true {
                let rawSummary = event.payload.summary?.trimmingCharacters(in: .whitespacesAndNewlines)
                let summary = (rawSummary?.isEmpty == false) ? rawSummary : nil
                setMemorySaveHint(.saved(summary: summary), for: sessionID, autoClearAfter: memorySaveSavedDuration)
            } else {
                clearMemorySaveHint(for: sessionID)
            }
        case "idle":
            clearMemorySaveHint(for: sessionID)
        default:
            break
        }
    }
    func receiveWorkspaceEvent(_ event: WorkspaceEvent) async {
        if event.type == "question.updated", event.resource_type == "session" {
            if let task = event.payload.task_id, let activity = event.payload.activity_id, let status = event.payload.status {
                settleDecision(sessionID: event.resource_id, task: task, activity: activity, status: status)
            }
        }
        lastNotificationEventID = event.event_id
        if event.type == "memory.save.status" {
            applyMemorySaveStatusEvent(event)
            return
        }
        if event.type.hasPrefix("chat.stream.") {
            let id = event.resource_id
            if let turn = event.payload.turn_id, conversations.first(where: { $0.id == id })?.messages.contains(where: { !$0.user && !$0.isApproval && $0.turn_id == turn }) == true { return }
            let previousStream = liveChatStreams.entries[id]
            let hadStream = previousStream != nil
            var streams = liveChatStreams
            let accepted = streams.event(event)
            if accepted {
                liveChatStreams = streams
                if let draft = newChatDraft(for: id), draft.submitting,
                   let turn = event.payload.turn_id {
                    // A stream can only start after admission has committed.
                    // Keep the stream and active view on their preallocated ID;
                    // the targeted snapshot and HTTP receipt supply history.
                    var row = draft.shell ?? Conversation(id: id, botID: draft.botID)
                    row.updated_at = nil
                    row.status = "running"
                    row.active_turn_id = turn
                    promoteNewChat(row, admittedMessage: true)
                }
                if let turn = event.payload.turn_id {
                    if event.type == "chat.stream.end" {
                        if event.payload.status == "completed" {
                            setAvatarPulse(id, turn: turn, mood: .complete, duration: .milliseconds(2500))
                        } else { clearAvatarPulse(id) }
                    } else {
                        if event.type == "chat.stream.start" { clearAvatarPulse(id) }
                        if streams.entries[id]?.stream.text.isEmpty == false,
                           previousStream?.stream.turn_id != turn || previousStream?.stream.text.isEmpty != false {
                            setAvatarPulse(id, turn: turn, mood: .idea, duration: .milliseconds(1200))
                        }
                    }
                }
            }
            if event.type == "chat.stream.end" {
                if let index = conversations.firstIndex(where: { $0.id == id }),
                   conversations[index].active_turn_id == event.payload.turn_id {
                    conversations[index].active_turn_id = nil
                }
                // End is emitted only after the durable commit. Keep the bubble
                // until this targeted request atomically installs the message.
                requestSync(workspace: true, transfers: false, refreshIdentity: true, sessionIDs: [id])
            } else if accepted && (!hadStream || event.type == "chat.stream.start" || streams.entries[id]?.needsRecovery == true) {
                if let index = conversations.firstIndex(where: { $0.id == id }), let turn = streams.entries[id]?.stream.turn_id {
                    conversations[index].active_turn_id = turn
                    conversations[index].status = "running"
                }
                requestSync(workspace: true, transfers: false, recoverStreams: streams.entries[id]?.needsRecovery == true, sessionIDs: [id])
            }
            return
        }
        if event.type == "attachment.updated", event.payload.operation == "delete" {
            for id in Array(attachmentDrafts.keys) { attachmentDrafts[id]?.removeAll { $0.attachment?.id == event.resource_id } }
            persistDrafts()
        }
        if event.type == "node.deleted", event.resource_id == localNodeID { deviceRemoved = true; transfers.stopConnection() }
        applyNotificationEvent(event)
        // The cursor covers committed domains. Presence events are ephemeral,
        // so explicitly include the node domain when they arrive.
        if event.type == "transfer.signal" { await transfers.signalAvailable(event.resource_id) }
        else {
            let nodes = event.resource_type == "node" || event.resource_type == "node_agent" || event.type.hasPrefix("node.") || event.type == "cloud_storage.updated"
            if event.type == "node.updated", event.resource_id == "cloud" { cloudRefresh += 1 }
            let projects = event.refreshesProjects
            let profile = event.refreshesProfile
            let changedSession = event.resource_type == "session" ? event.resource_id : event.payload.session_id
            requestSync(workspace: event.type != "transfer.updated", transfers: event.type == "transfer.updated", refreshNodes: nodes,
                        refreshProjects: projects, refreshProfile: profile,
                        refreshIdentity: event.type == "cloud_storage.updated" || event.type == "attachment.updated",
                        sessionIDs: Set(changedSession.map { [$0] } ?? []))
        }
    }
    private func stopNotifications() {
        streamGeneration += 1
        notificationTask?.cancel(); notificationTask = nil
        syncTask?.cancel(); syncTask = nil
        notificationReady = false
        clearMemorySaveHints()
        pendingWorkspace = false; pendingTransfers = false; pendingNodes = false; pendingCloud = false; pendingProjects = false; pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessions.removeAll()
    }
    private func requestSync(workspace: Bool, transfers: Bool, immediate: Bool = false,
                             refreshNodes: Bool = false, refreshProjects: Bool = false, refreshProfile: Bool = false, recoverStreams: Bool = false, refreshIdentity: Bool = false, refreshCloud: Bool = false, sessionIDs: Set<String> = []) {
        guard !preview, let session, self.workspace.account != nil else { return }
        pendingWorkspace = pendingWorkspace || workspace
        pendingTransfers = pendingTransfers || transfers
        pendingNodes = pendingNodes || refreshNodes
        pendingCloud = pendingCloud || refreshCloud
        pendingProjects = pendingProjects || refreshProjects
        pendingProfile = pendingProfile || refreshProfile
        pendingStreams = pendingStreams || recoverStreams
        pendingIdentity = pendingIdentity || refreshIdentity
        pendingSessions.formUnion(sessionIDs)
        guard sceneActive, syncTask == nil else { return }
        let generation = streamGeneration
        syncTask = Task { [weak self] in
            var delay = 100
            var urgent = immediate
            while !Task.isCancelled {
                if !urgent {
                    do { try await Task.sleep(for: .milliseconds(delay)) } catch { return }
                }
                guard let self, self.streamGeneration == generation, self.session == session, !Task.isCancelled else { return }
                if !urgent && self.busy { continue }
                urgent = false
                let refreshWorkspace = self.pendingWorkspace
                let refreshTransfers = self.pendingTransfers
                let refreshNodes = self.pendingNodes
                let refreshCloud = self.pendingCloud
                let refreshProjects = self.pendingProjects
                let refreshProfile = self.pendingProfile
                let recoverStreams = self.pendingStreams
                let refreshIdentity = self.pendingIdentity
                var sessionIDs = self.pendingSessions
                self.pendingWorkspace = false; self.pendingTransfers = false
                self.pendingNodes = false; self.pendingCloud = false; self.pendingProjects = false; self.pendingProfile = false; self.pendingStreams = false; self.pendingIdentity = false; self.pendingSessions.removeAll()
                let revision = self.revision
                do {
                    if recoverStreams && self.workspace.cursor != nil {
                        let before = self.liveChatStreams.entries
                        let active = try await self.repository.activeChatStreams()
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        var streams = self.liveChatStreams
                        streams.restore(active, previous: before)
                        self.liveChatStreams = streams
                        sessionIDs.formUnion(before.keys)
                        sessionIDs.formUnion(active.map(\.session_id))
                    }
                    if refreshWorkspace {
                        let ended = self.liveChatStreams.terminalTurns
                        let checkedTurns = self.liveChatStreams.activeTurns
                        sessionIDs.formUnion(ended.keys)
                        let baseTools = Self.deviceToolSnapshots(self.workspace.nodes)
                        var fresh = try await self.repository.loadChanges(from: self.workspace, refreshNodes: refreshNodes, refreshProjects: refreshProjects, refreshProfile: refreshProfile, refreshCloud: refreshCloud, sessionIDs: sessionIDs)
                        if refreshIdentity {
                            let account: Account = try await self.repository.get("/api/me")
                            guard account.user_id == fresh.account?.user_id else { throw SkiffError.expired }
                            fresh.account = account
                        }
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        if revision == self.revision && !self.busy {
                            try await self.applySnapshot(fresh, endedBeforeRequest: ended, checkedTurns: checkedTurns, refreshedProjects: refreshProjects, baseTools: baseTools)
                        } else {
                            self.pendingWorkspace = true
                            self.pendingNodes = self.pendingNodes || refreshNodes
                            self.pendingCloud = self.pendingCloud || refreshCloud
                            self.pendingProjects = self.pendingProjects || refreshProjects
                            self.pendingProfile = self.pendingProfile || refreshProfile
                            self.pendingIdentity = self.pendingIdentity || refreshIdentity
                            self.pendingSessions.formUnion(sessionIDs)
                        }
                    }
                    if refreshTransfers {
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        await self.transfers.refresh()
                    }
                    for id in self.pendingReadIDs.sorted() {
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        do {
                            try await self.recordConversationRead(id)
                        } catch {
                            if MobileConnectionFailure.isTransient(error) || (error as? SkiffError) == .expired { throw error }
                            self.pendingReadIDs.remove(id)
                        }
                    }
                    delay = 100
                } catch SkiffError.expired {
                    if !Task.isCancelled, self.streamGeneration == generation { await self.expireSession(session) }
                    return
                } catch {
                    guard !Task.isCancelled, self.streamGeneration == generation else { return }
                    // Keep the visible snapshot; retry even when no new event comes.
                    self.pendingWorkspace = self.pendingWorkspace || refreshWorkspace
                    self.pendingTransfers = self.pendingTransfers || refreshTransfers
                    self.pendingNodes = self.pendingNodes || refreshNodes
                    self.pendingCloud = self.pendingCloud || refreshCloud
                    self.pendingProjects = self.pendingProjects || refreshProjects
                    self.pendingProfile = self.pendingProfile || refreshProfile
                    self.pendingStreams = self.pendingStreams || recoverStreams
                    self.pendingIdentity = self.pendingIdentity || refreshIdentity
                    self.pendingSessions.formUnion(sessionIDs)
                    delay = min(15_000, max(1000, delay * 2))
                }
                guard self.streamGeneration == generation, !Task.isCancelled else { return }
                if !self.pendingWorkspace && !self.pendingTransfers && self.pendingReadIDs.isEmpty { self.syncTask = nil; return }
            }
        }
    }
    func sessionURL(node: Node, kind: String) async throws -> URL {
        guard !preview, let session,
              let current = workspace.nodes.first(where: { $0.id == node.id }),
              kind == "terminal" ? current.canTerminal : current.canDesktop else { throw SkiffError.invalidInput }
        return try await DeviceAPI(repository: repository).ticketURL(node: node.id, kind: kind, origin: session.origin)
    }
    struct PendingAttachment: Identifiable, Equatable {
        var id = UUID().uuidString
        var filename: String
        var size: Int64
        var image: Bool
        var attachment: Attachment?
        var deviceFile: DeviceFileRef?
        var pending: Bool { attachment == nil && deviceFile == nil }
    }
    struct UploadInput {
        var bytes: Data; var filename: String; var mime: String
        var isImage: Bool { ["image/png", "image/jpeg", "image/webp", "image/gif"].contains(mime) }
        nonisolated static func rasterMIME(_ bytes: Data) -> String? {
            if bytes.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]) { return "image/png" }
            if bytes.starts(with: [255, 216, 255]) { return "image/jpeg" }
            if bytes.starts(with: "GIF87a".utf8) || bytes.starts(with: "GIF89a".utf8) { return "image/gif" }
            if bytes.starts(with: "RIFF".utf8), bytes.dropFirst(8).starts(with: "WEBP".utf8) { return "image/webp" }
            return nil
        }
    }
    // One unused chat per member in the current account. Its preallocated ID is
    // also the server ID after admission, so navigation and stream ownership
    // never need to change identity during promotion.
    struct NewChatDraft: Equatable {
        let accountID: String
        let botID: String
        let draftSessionId: String
        var isDelegation = false
        var storageKey: String { isDelegation ? draftSessionId : botID }
        let createdAt = Conversation.now()
        var text = ""
        var submitting = false
        var clientMessageId = UUID().uuidString.lowercased()
        var submittedText: String?
        var shell: Conversation?
        var shellRequested = false
    }
    @Published private(set) var newChatDrafts: [String: NewChatDraft] = [:]
    // Uploading the first attachment creates a real server row before the first message.
    private var attachmentShellByBot: [String: String] = [:]
    private var lastEditedHistory: [String: String] = [:]
    private func hasDraftText(_ text: String) -> Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    func hasDraftContent(_ id: String?) -> Bool {
        hasDraftText(draftText(for: id)) || !drafts(for: id).isEmpty
    }
    func initialChat(for botID: String) -> String? {
        resumableChat(botID) ?? sidebarConversations(for: botID).first?.id ?? newChat(botID)
    }
    func resumableChat(_ botID: String) -> String? {
        if let draft = pendingNewChat(botID) { return draft }
        let candidates = conversations.filter {
            $0.botID == botID && collapsedConversations[$0.id] == nil && $0.closed_at == nil && hasDraftContent($0.id)
        }
        return candidates.first { $0.id == lastEditedHistory[botID] }?.id ?? Conversation.ordered(candidates).first?.id
    }
    func pendingNewChat(_ botID: String) -> String? {
        if let draft = newChatDrafts[botID], draft.accountID == workspace.account?.user_id,
           hasDraftContent(draft.draftSessionId) { return draft.draftSessionId }
        guard let id = attachmentShellByBot[botID], hasDraftContent(id),
              let row = conversations.first(where: { $0.id == id && $0.botID == botID }),
              !row.hasHistory, !row.foregroundBusy, row.closed_at == nil else { return nil }
        return id
    }
    func isPendingNewChat(_ id: String?) -> Bool {
        guard let id else { return false }
        if newChatDraft(for: id) != nil { return hasDraftContent(id) }
        return attachmentShellByBot.first(where: { $0.value == id }).map { pendingNewChat($0.key) == id } ?? false
    }
    struct DraftFocusRequest: Equatable {
        let targetDraftID: String
        let token: UInt
    }
    @Published private(set) var draftFocusRequest: DraftFocusRequest?
    private var draftFocusRequestToken: UInt = 0

    // Ordinary navigation/newChat/SSE never request keyboard focus.
    func requestDraftFocus(_ id: String) {
        guard newChatDraft(for: id) != nil || isPendingNewChat(id) else { return }
        draftFocusRequestToken &+= 1
        draftFocusRequest = .init(targetDraftID: id, token: draftFocusRequestToken)
    }
    func consumeDraftFocus(_ request: DraftFocusRequest, selected: String?) -> Bool {
        guard draftFocusRequest == request, request.targetDraftID == selected,
              newChatDraft(for: selected) != nil || isPendingNewChat(selected) else { return false }
        draftFocusRequest = nil
        return true
    }
    func cancelDraftFocus(for id: String) {
        if draftFocusRequest?.targetDraftID == id { draftFocusRequest = nil }
    }

    private var draftGeneration = UUID()
    private struct ShellRequest {
        let token = UUID()
        let task: Task<Conversation, Error>
    }
    private var shellRequests: [String: ShellRequest] = [:]

    func newChatDraft(for sessionID: String?) -> NewChatDraft? {
        guard let sessionID else { return nil }
        return newChatDrafts.values.first { $0.draftSessionId == sessionID }
    }
    func chatConversation(_ id: String?) -> Conversation? {
        guard let id else { return nil }
        if let existing = conversations.first(where: { $0.id == id }) { return existing }
        guard let draft = newChatDraft(for: id) else { return nil }
        var presentation = draft.shell ?? Conversation(id: id, botID: draft.botID)
        if draft.shell == nil {
            presentation.created_at = draft.createdAt
            presentation.updated_at = draft.createdAt
        }
        return presentation
    }
    func draftText(for id: String?) -> String {
        guard let id else { return "" }
        return newChatDraft(for: id)?.text ?? unsentMessages[id] ?? ""
    }
    func draftPreview(for id: String) -> String? {
        let text = draftText(for: id).split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return text.isEmpty ? nil : text
    }

    // Present unsent text locally without inserting a synthetic record in server history.
    func conversationRows(for botID: String, sidebar: Bool = false) -> [Conversation] {
        let rows = conversations(for: botID, shortlist: sidebar)
        guard let draft = newChatDrafts[botID], draft.accountID == workspace.account?.user_id,
              draftPreview(for: draft.draftSessionId) != nil,
              !rows.contains(where: { $0.id == draft.draftSessionId }),
              let row = chatConversation(draft.draftSessionId) else { return rows }
        return [row] + rows
    }

    func discardEmptyComposer(_ id: String) {
        guard !hasDraftContent(id) else { return }
        if let draft = newChatDraft(for: id) {
            if !draft.submitting { discardNewChat(id) }
        } else if unsentMessages.removeValue(forKey: id) != nil {
            persistDrafts()
        }
    }
    func discardNewChat(_ id: String) {
        guard let draft = newChatDraft(for: id) else { return }
        cancelDraftFocus(for: id)
        invalidateUpload(sessionID: id)
        newChatDrafts.removeValue(forKey: draft.storageKey)
        shellRequests.removeValue(forKey: id)?.task.cancel()
        attachmentDrafts.removeValue(forKey: id)
        if activeConversation == id { leaveConversation(id, owner: conversationOwner) }
    }
    private func clearNewChats() {
        draftFocusRequest = nil
        draftGeneration = UUID()
        attachmentShellByBot.removeAll()
        lastEditedHistory.removeAll()
        for draft in newChatDrafts.values {
            attachmentDrafts.removeValue(forKey: draft.draftSessionId)
            if activeConversation == draft.draftSessionId { leaveConversation(draft.draftSessionId, owner: conversationOwner) }
        }
        for request in shellRequests.values { request.task.cancel() }
        shellRequests.removeAll()
        newChatDrafts.removeAll()
    }
    private func promoteNewChat(_ row: Conversation, admittedMessage: Bool, admittedText: String? = nil) {
        guard let draft = newChatDraft(for: row.id), draft.botID == row.botID else {
            if !conversations.contains(where: { $0.id == row.id }) { conversations.append(row) }
            return
        }
        // Install the real row before removing the draft. The active view
        // keeps the same ID and owner; a late response cannot navigate.
        revision += 1
        if !conversations.contains(where: { $0.id == row.id }) { conversations.append(row) }
        if !admittedMessage && !draft.isDelegation && !(row.draft_attachments ?? []).isEmpty {
            attachmentShellByBot[row.botID] = row.id
        }
        cancelDraftFocus(for: row.id)
        newChatDrafts.removeValue(forKey: draft.storageKey)
        if !draft.text.isEmpty && (!admittedMessage || draft.text != (admittedText ?? draft.submittedText)) {
            setDraftText(draft.text, sessionID: row.id)
        }
        if activeConversation == row.id { revealConversation(row.id) }
    }
    private func demoteEmptyChat(_ row: Conversation) {
        guard newChatDrafts[row.botID] == nil, collapsedConversations[row.id] == nil, let account = workspace.account?.user_id,
              workspace.bots.contains(where: { $0.id == row.botID && $0.deleting_at == nil }) else { return }
        var draft = NewChatDraft(accountID: account, botID: row.botID, draftSessionId: row.id)
        draft.shell = row
        draft.shell?.draft_attachments = []
        draft.text = unsentMessages.removeValue(forKey: row.id) ?? ""
        newChatDrafts[row.botID] = draft
        persistDrafts()
    }
    private func ensureAttachmentShell(botID: String, sessionID: String) async throws {
        if conversations.contains(where: { $0.id == sessionID && $0.botID == botID }) { return }
        guard let draft = newChatDraft(for: sessionID), draft.botID == botID else { throw CancellationError() }
        if draft.shell != nil { return }
        let generation = draftGeneration
        let request: ShellRequest
        if let existing = shellRequests[sessionID] { request = existing }
        else {
            let repo = repository, path = botSessionsPath(botID), simulated = preview
            newChatDrafts[draft.storageKey]?.shellRequested = true
            let task = Task {
                if simulated { return Conversation(id: sessionID, botID: botID) }
                let response: SessionCreationResponse = try await repo.write(path, "POST", ["session_id": sessionID])
                return response.session
            }
            request = ShellRequest(task: task)
            shellRequests[sessionID] = request
        }
        defer {
            if generation == draftGeneration, shellRequests[sessionID]?.token == request.token {
                shellRequests.removeValue(forKey: sessionID)
            }
        }
        let row = try await request.task.value
        guard generation == draftGeneration, row.id == sessionID, row.botID == botID else { throw SkiffError.invalidResponse }
        if let current = newChatDraft(for: sessionID) { newChatDrafts[current.storageKey]?.shell = row }
        else if !conversations.contains(where: { $0.id == sessionID }) { throw CancellationError() }
    }
    @Published private(set) var attachmentDrafts: [String: [PendingAttachment]] = [:]
    @Published private(set) var unsentMessages: [String: String] = [:]
    private var sendingAttachmentIDs: [String: Set<String>] = [:]
    private struct SendIntent: Codable { let key: String; let signature: String }
    private var sendIntents: [String: SendIntent] = [:]
    private var draftScope: String?
    private var previewAttachmentBytes: [String: Data] = [:]
    private var previewCloudFiles: [String: Int64] = [:]
    private var previewComputerPaths: [String: Set<String>] = [:]
    private func updatePreviewStorage() {
        if preview, let i = workspace.nodes.firstIndex(where: \.isCloud) {
            let added = previewAttachmentBytes.values.reduce(Int64(0)) { $0 + Int64($1.count) }
            let worker = previewCloudFiles.values.reduce(0, +)
            workspace.nodes[i].storage_used_bytes = 512_000_000 + added + worker
            if var usage = workspace.account?.cloud_storage {
                usage.bot_used_bytes = 120_000_000 + added
                usage.worker_used_bytes = 392_000_000 + worker
                usage.used_bytes = usage.bot_used_bytes + usage.worker_used_bytes
                usage.free_bytes = max(0, usage.quota_bytes - usage.used_bytes)
                workspace.account?.cloud_storage = usage
            }
        }
    }
    func drafts(for sessionID: String?) -> [PendingAttachment] { sessionID.flatMap { attachmentDrafts[$0] } ?? [] }
    func requiresDeleteConfirmation(_ c: Conversation) -> Bool {
        let current = chatConversation(c.id) ?? c
        return current.requiresDeleteConfirmation || hasTextDraft(current) || !drafts(for: c.id).isEmpty
    }
    func hasAttachments(_ c: Conversation) -> Bool {
        let current = chatConversation(c.id) ?? c
        return !(current.draft_attachments ?? []).isEmpty || drafts(for: c.id).contains { $0.attachment != nil || $0.image } ||
            current.messages.contains { !($0.attachments ?? []).isEmpty }
    }
    private func hasTextDraft(_ c: Conversation) -> Bool { hasDraftText(draftText(for: c.id)) }
    private func protectedStatusLabels(_ c: Conversation) -> [String] {
        var labels: [String] = []
        if c.unread { labels.append(preferences.text("未读", "Unread")) }
        if c.status == "running" { labels.append(preferences.text("进行中", "Running")) }
        if c.needs_you { labels.append(preferences.text("需要你", "Needs you")) }
        return labels
    }
    private func confirmationStatusLine(_ labels: [String]) -> String {
        guard !labels.isEmpty else { return "" }
        return preferences.text("当前会话：", "Conversation: ") +
            labels.joined(separator: preferences.text("、", ", ")) + "\n"
    }
    func deleteConfirmationMessage(_ c: Conversation) -> String {
        let current = conversations.first { $0.id == c.id } ?? c
        var labels = protectedStatusLabels(current)
        let attachments = hasAttachments(current)
        if attachments { labels.append(preferences.text("含附件", "Has attachments")) }
        if hasTextDraft(current) { labels.append(preferences.text("含草稿", "Has draft text")) }
        let title = current.displayTitle(chinese: preferences.chinese)
        return confirmationStatusLine(labels) + preferences.text(
            "删除「\(title)」后，对话记录无法恢复。",
            "“\(title)” will be permanently deleted. Its messages can’t be recovered.") +
            (attachments ? preferences.text("会话附件也将删除，并释放云空间。", " Attachments will also be deleted, freeing cloud storage.") : "")
    }
    func closeConfirmationMessage(_ c: Conversation) -> String {
        let current = conversations.first { $0.id == c.id } ?? c
        if current.connector_kind == .feishu || current.connector_kind == .wechat {
            return confirmationStatusLine(protectedStatusLabels(current)) +
                preferences.text("下条渠道消息将新建会话。已有消息可在历史中查看。", "The next channel message will start a new conversation. Past messages remain in history.")
        }
        return confirmationStatusLine(protectedStatusLabels(current)) +
            preferences.text("关闭后将从左侧列表收起，仍可在历史会话中找回。", "Closing hides it from the sidebar. You can still find it in conversation history.")
    }
    private func restoreDraftsIfNeeded() {
        guard !preview, let account = workspace.account, let session else { return }
        let hash = SHA256.hash(data: Data((session.origin + "|" + account.user_id).utf8)).map { String(format: "%02x", $0) }.joined()
        let key = "chat.drafts." + hash
        guard draftScope != key else { return }
        draftScope = key
        sendIntents = preferences.defaults.data(forKey: key + ".intents").flatMap { try? JSONDecoder().decode([String: SendIntent].self, from: $0) } ?? [:]
        unsentMessages = (preferences.defaults.dictionary(forKey: key + ".text") as? [String: String] ?? [:]).filter { hasDraftText($0.value) }
        preferences.defaults.removeObject(forKey: key)
    }
    private func persistDrafts() {
        guard let draftScope else { return }
        preferences.defaults.set(unsentMessages.filter { hasDraftText($0.value) }, forKey: draftScope + ".text")
        preferences.defaults.set(try? JSONEncoder().encode(sendIntents), forKey: draftScope + ".intents")
    }
    private func reconcileDrafts(_ sessions: [Conversation]) {
        let ids = Set(sessions.map(\.id))
        for id in Set(attachmentDrafts.keys).union(unsentMessages.keys) where !ids.contains(id) && newChatDraft(for: id) == nil { clearDrafts(sessionID: id) }
        for conversation in sessions {
            reconcileDrafts(sessionID: conversation.id, attachments: conversation.draft_attachments)
        }
        persistDrafts()
    }
    private func reconcileDrafts(sessionID: String, attachments: [Attachment]?) {
        guard let attachments else { return }
        let inFlight = sendingAttachmentIDs[sessionID] ?? []
        let existing = drafts(for: sessionID)
        let available = attachments.filter { !inFlight.contains($0.id) }
        var remaining = Set(available.map(\.id))
        func slot(_ attachment: Attachment, key: String) -> PendingAttachment {
            PendingAttachment(id: key, filename: attachment.filename, size: attachment.size_bytes,
                              image: attachment.isImage, attachment: attachment)
        }
        var next = existing.compactMap { draft -> PendingAttachment? in
            guard let id = draft.attachment?.id else { return draft }
            guard remaining.remove(id) != nil, let item = available.first(where: { $0.id == id }) else { return nil }
            return slot(item, key: draft.id)
        }
        next.append(contentsOf: available.filter { remaining.contains($0.id) }.map { slot($0, key: $0.id) })
        if existing != next { attachmentDrafts[sessionID] = next }
    }
    private func clearDrafts(sessionID: String) {
        invalidateUpload(sessionID: sessionID)
        for item in drafts(for: sessionID) { if let id = item.attachment?.id { previewAttachmentBytes.removeValue(forKey: id) } }
        for message in conversations.first(where: { $0.id == sessionID })?.messages ?? [] {
            for attachment in message.attachments ?? [] { previewAttachmentBytes.removeValue(forKey: attachment.id) }
        }
        updatePreviewStorage()
        attachmentDrafts.removeValue(forKey: sessionID)
        sendIntents.removeValue(forKey: sessionID)
        unsentMessages.removeValue(forKey: sessionID)
        persistDrafts()
    }
    private func clearAttachmentReferences() {
        clearNewChats()
        if let draftScope { preferences.defaults.removeObject(forKey: draftScope); preferences.defaults.removeObject(forKey: draftScope + ".text"); preferences.defaults.removeObject(forKey: draftScope + ".intents") }
        sendIntents = [:]
        draftScope = nil
        attachmentDrafts = [:]
        unsentMessages = [:]
        sendingAttachmentIDs = [:]
        previewAttachmentBytes = [:]
        previewCloudFiles = [:]; previewComputerPaths = [:]
        uploadScopes = [:]; uploadErrors = [:]; attachmentBatch = nil
        let pendingTransfers = outgoingChatTransfers.values
        outgoingChatTransfers = [:]
        for transfer in pendingTransfers { transfer.cancel() }
    }
    func setDraftText(_ value: String, sessionID: String, preservingIntent: Bool = false) {
        if !preservingIntent { sendIntents.removeValue(forKey: sessionID) }
        if let draft = newChatDraft(for: sessionID) {
            guard !draft.submitting else { return }
            if draft.text != value {
                newChatDrafts[draft.storageKey]?.text = value
                if !preservingIntent { newChatDrafts[draft.storageKey]?.clientMessageId = UUID().uuidString.lowercased() }
            }
            return
        }
        guard let row = conversations.first(where: { $0.id == sessionID }) else { return }
        if hasDraftText(value) { lastEditedHistory[row.botID] = sessionID }
        if value.isEmpty { unsentMessages.removeValue(forKey: sessionID) } else { unsentMessages[sessionID] = value }
        persistDrafts()
    }
    struct UploadSelection {
        let account: String
        let generation: UUID
        let scope: UUID
        let botID: String
        let sessionID: String
        let target: String
    }
    private var uploadScopes: [String: UUID] = [:]
    private var outgoingChatTransfers: [String: Task<DeviceFileRef, Error>] = [:]
    @Published private var uploadErrors: [String: String] = [:]
    @Published private var attachmentBatch: UUID?
    var pickingChatFiles: Bool { attachmentBatch != nil }
    func fileUploadError(_ sessionID: String?) -> String? { sessionID.flatMap { uploadErrors[$0] } }

    func captureUpload(botID: String, sessionID: String?) -> UploadSelection? {
        guard let sessionID, let account = workspace.account?.user_id,
              let row = chatConversation(sessionID), row.botID == botID, row.closed_at == nil else { return nil }
        let scope = uploadScopes[sessionID] ?? UUID()
        uploadScopes[sessionID] = scope
        return .init(account: account, generation: draftGeneration, scope: scope, botID: botID, sessionID: sessionID,
                     target: workspace.defaultUploadNodeID)
    }
    func invalidateUpload(sessionID: String) {
        uploadScopes.removeValue(forKey: sessionID)
        uploadErrors.removeValue(forKey: sessionID)
        for slot in drafts(for: sessionID) where slot.pending { outgoingChatTransfers[slot.id]?.cancel() }
    }
    private func validUpload(_ picked: UploadSelection) -> Bool {
        picked.generation == draftGeneration && picked.account == workspace.account?.user_id &&
        picked.scope == uploadScopes[picked.sessionID] &&
        chatConversation(picked.sessionID).map { $0.botID == picked.botID && $0.closed_at == nil } == true
    }
    func showUploadError(_ message: String, picked: UploadSelection) {
        if validUpload(picked) { uploadErrors[picked.sessionID] = message }
    }
    @Published private(set) var uploadPreferenceError: String?
    func changeUploadTarget(_ id: String) async {
        guard id == DeviceFileRef.cloud || workspace.nodes.contains(where: { $0.id == id && $0.isUploadComputer }) else { return }
        uploadPreferenceError = nil
        let account = workspace.account?.user_id, generation = draftGeneration
        do {
            let value = preview ? id : try await repository.updateUploadTarget(id)
            guard generation == draftGeneration, workspace.account?.user_id == account else { return }
            revision += 1
            workspace.defaultUploadNodeID = value
        } catch SkiffError.expired {
            if generation == draftGeneration, let session { await expireSession(session) }
        } catch {
            guard generation == draftGeneration else { return }
            uploadPreferenceError = preferences.text("无法更改接收设备，请重试。", "Could not change the receiving device. Try again.")
        }
    }
    static func cloudUploadMessage(_ error: Error, chinese: Bool) -> String {
        func text(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        if case SkiffError.http(let status, let raw) = error {
            if raw.hasPrefix("CLOUD_STORAGE_QUOTA_EXCEEDED") || status == 507 {
                return text("云空间不足，无法上传文件。", "Cloud storage is full. Could not upload the file.")
            }
            switch status {
            case 413: return text("单个文件不能超过 20 MB。", "Files must be 20 MB or smaller.")
            case 429: return text("云电脑正忙，请稍后重试。", "Cloud Computer is busy. Try again shortly.")
            case 503: return text("云电脑暂时不可用，请稍后重试。", "Cloud Computer is unavailable. Try again shortly.")
            case 400: return text("无法上传此文件，请重新选择。", "Could not upload this file. Choose it again.")
            default: break
            }
        }
        return text("上传到云电脑失败，请稍后重试。", "Upload to Cloud Computer failed. Try again shortly.")
    }
    nonisolated private static func accessFile<T>(_ url: URL, _ work: (URL) throws -> T) throws -> T {
        let granted = url.startAccessingSecurityScopedResource()
        defer { if granted { url.stopAccessingSecurityScopedResource() } }
        var result: Result<T, Error>?, coordinationError: NSError?
        NSFileCoordinator().coordinate(readingItemAt: url, options: [], error: &coordinationError) { coordinated in
            result = Result { try work(coordinated) }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw SkiffError.invalidInput }
        return try result.get()
    }

    // One file selection globally, including across tabs, keeps cloud writes sequential.
    func uploadPickedFiles(_ urls: [URL], picked: UploadSelection) async {
        guard !urls.isEmpty, validUpload(picked), attachmentBatch == nil,
              newChatDraft(for: picked.sessionID)?.submitting != true else { return }
        let batch = UUID(), sessionID = picked.sessionID
        attachmentBatch = batch
        uploadErrors.removeValue(forKey: sessionID)
        defer { if attachmentBatch == batch { attachmentBatch = nil } }
        let repo = repository
        for url in urls.prefix(16) {
            guard validUpload(picked) else { return }
            let name = url.lastPathComponent
            guard DeviceFileRef.validName(name) else {
                showUploadError(preferences.text("请缩短文件名或移除特殊字符。", "Shorten the file name or remove special characters."), picked: picked)
                continue
            }
            let size: Int64, imageMIME: String?
            do {
                (size, imageMIME) = try await Task.detached {
                    try Self.accessFile(url) { file in
                        let info = try file.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey])
                        guard info.isRegularFile == true, let count = info.fileSize, count > 0 else { throw SkiffError.invalidInput }
                        let handle = try FileHandle(forReadingFrom: file)
                        defer { try? handle.close() }
                        return (Int64(count), UploadInput.rasterMIME(try handle.read(upToCount: 12) ?? Data()))
                    }
                }.value
            } catch {
                showUploadError(preferences.text("无法读取所选文件或文件为空。", "The selected file is empty or unreadable."), picked: picked)
                continue
            }
            guard validUpload(picked) else { return }
            let image = imageMIME != nil
            let cloud = picked.target == DeviceFileRef.cloud
            let computer = workspace.nodes.first { $0.id == picked.target && $0.isUploadComputer }
            if !image && !cloud && computer?.online != true {
                let device = computer?.displayName
                showUploadError(device.map {
                    preferences.text("\($0) 已离线，无法上传文件。", "\($0) is offline. Could not upload the file.")
                } ?? preferences.text("接收设备不可用，无法上传文件。", "The receiving computer is unavailable."), picked: picked)
                continue
            }
            if (image || cloud) && size > 20 * 1024 * 1024 {
                showUploadError(preferences.text("单个文件不能超过 20 MB。", "Files must be 20 MB or smaller."), picked: picked)
                continue
            }
            if let imageMIME {
                do {
                    let data = try await Self.readPickedFile(url, size: size)
                    guard validUpload(picked) else { return }
                    guard UploadInput.rasterMIME(data) == imageMIME else { throw SkiffError.invalidInput }
                    await uploadAttachments([.init(bytes: data, filename: name, mime: imageMIME)], botID: picked.botID, sessionID: sessionID, picked: picked)
                } catch {
                    showUploadError(preferences.text("无法读取所选文件，请重新选择。", "Could not read the selected file. Choose it again."), picked: picked)
                }
                continue
            }
            if drafts(for: sessionID).filter({ $0.deviceFile != nil }).count >= DeviceFileRef.maximum {
                showUploadError(preferences.text("每条消息最多添加 10 个文件。", "Add up to 10 files per message."), picked: picked)
                continue
            }
            let slot = PendingAttachment(filename: name, size: size, image: false)
            attachmentDrafts[sessionID, default: []].append(slot)
            defer { attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id && $0.pending } }
            func stillPending() -> Bool { validUpload(picked) && drafts(for: sessionID).contains { $0.id == slot.id } }
            do {
                let file: DeviceFileRef
                if cloud {
                    let bytes = try await Self.readPickedFile(url, size: size)
                    guard UploadInput.rasterMIME(bytes) == nil else { throw SkiffError.invalidInput }
                    guard stillPending() else { continue }
                    try await ensureAttachmentShell(botID: picked.botID, sessionID: sessionID)
                    guard stillPending() else { continue }
                    if preview {
                        let node = workspace.nodes.first(where: \.isCloud)
                        if let used = node?.storage_used_bytes, let quota = node?.storage_quota_bytes, used + size > quota {
                            throw SkiffError.http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED")
                        }
                        let dir = "/uploads/\(sessionID)/"
                        let final = DeviceFileRef.uniqueName(name) { previewCloudFiles[dir + $0] != nil }
                        file = .init(node_id: DeviceFileRef.cloud, device_name: "云电脑", name: final, path: dir + final, size_bytes: size, is_directory: false)
                        previewCloudFiles[file.path] = size
                        updatePreviewStorage()
                    } else {
                        file = try await repo.uploadCloudFile(data: bytes, filename: name, botID: picked.botID, sessionID: sessionID, clientUploadID: slot.id)
                    }
                } else if let computer {
                    if preview {
                        let dir = "/Downloads/"
                        let final = DeviceFileRef.uniqueName(name) { previewComputerPaths[computer.id]?.contains(dir + $0) == true }
                        file = .init(node_id: computer.id, device_name: computer.displayName, name: final,
                                     path: dir + final, size_bytes: size, is_directory: false)
                        previewComputerPaths[computer.id, default: []].insert(file.path)
                    } else {
                        let task = Task { try await transfers.sendChatFile(url, filename: name, target: computer) }
                        outgoingChatTransfers[slot.id] = task
                        defer { outgoingChatTransfers.removeValue(forKey: slot.id) }
                        file = try await task.value
                    }
                } else { throw SkiffError.invalidInput }
                guard stillPending(), let index = attachmentDrafts[sessionID]?.firstIndex(where: { $0.id == slot.id }),
                      !drafts(for: sessionID).contains(where: { $0.deviceFile?.id == file.id }) else { continue }
                attachmentDrafts[sessionID]?[index].filename = file.name
                attachmentDrafts[sessionID]?[index].size = file.size_bytes
                attachmentDrafts[sessionID]?[index].deviceFile = file
            } catch is CancellationError { }
            catch SkiffError.expired {
                if validUpload(picked), let session { await expireSession(session) }
                return
            } catch {
                let device = computer?.displayName ?? ""
                showUploadError(cloud ? Self.cloudUploadMessage(error, chinese: preferences.chinese) :
                    preferences.text("上传到 \(device) 失败，请检查网络和磁盘空间。",
                                     "Upload to \(device) failed. Check the connection and disk space."), picked: picked)
            }
        }
    }
    nonisolated private static func readPickedFile(_ url: URL, size: Int64) async throws -> Data {
        try await Task.detached {
            try Self.accessFile(url) { file in
                let handle = try FileHandle(forReadingFrom: file)
                defer { try? handle.close() }
                let bytes = try handle.read(upToCount: 20 * 1024 * 1024 + 1) ?? Data()
                guard bytes.count == size, bytes.count <= 20 * 1024 * 1024 else { throw SkiffError.invalidInput }
                return bytes
            }
        }.value
    }

    func uploadAttachments(_ files: [UploadInput], botID: String, sessionID: String, picked: UploadSelection? = nil) async {
        guard !files.isEmpty, picked.map(validUpload) != false else { return }
        func fail(_ reason: Error) {
            if let picked { showUploadError(preferences.message(reason), picked: picked) }
            else { reportActionError(reason) }
        }
        guard chatConversation(sessionID)?.botID == botID, newChatDraft(for: sessionID)?.submitting != true else { fail(SkiffError.invalidInput); return }
        let current = drafts(for: sessionID).filter { $0.deviceFile == nil }
        guard current.count + files.count <= 5 else { fail(SkiffError.http(413, "ATTACHMENT_COUNT_EXCEEDED")); return }
        guard files.allSatisfy({ !$0.bytes.isEmpty && $0.bytes.count <= 20 * 1024 * 1024 }) else { fail(SkiffError.http(413, "ATTACHMENT_TOO_LARGE")); return }
        guard files.allSatisfy({ file in
            let name = file.filename.trimmingCharacters(in: .whitespacesAndNewlines)
            return !name.isEmpty && name != "." && name != ".." && name.utf8.count <= 255 &&
                !name.contains("/") && !name.contains("\\") && name.rangeOfCharacter(from: .controlCharacters) == nil
        }) else { fail(SkiffError.invalidInput); return }
        guard current.filter(\.image).reduce(0, { $0 + $1.size }) + files.filter(\.isImage).reduce(0, { $0 + Int64($1.bytes.count) }) <= 40 * 1024 * 1024 else { fail(SkiffError.http(413, "CHAT_IMAGE_SIZE_EXCEEDED")); return }
        let repo = repository
        let scope = workspace.account?.user_id
        let generation = draftGeneration
        let isPreview = preview
        let queued = files.map { PendingAttachment(filename: $0.filename, size: Int64($0.bytes.count), image: $0.isImage) }
        attachmentDrafts[sessionID, default: []].append(contentsOf: queued)
        defer { attachmentDrafts[sessionID]?.removeAll { entry in entry.pending && queued.contains { $0.id == entry.id } } }
        do { try await ensureAttachmentShell(botID: botID, sessionID: sessionID) }
        catch SkiffError.expired {
            if generation == draftGeneration, let session { await expireSession(session) }
            return
        }
        catch {
            if generation == draftGeneration {
                attachmentDrafts[sessionID]?.removeAll { slot in queued.contains(where: { $0.id == slot.id }) }
                fail(error)
            }
            return
        }
        for (file, slot) in zip(files, queued) {
            guard generation == draftGeneration, workspace.account?.user_id == scope, preview == isPreview, picked.map(validUpload) != false, drafts(for: sessionID).contains(where: { $0.id == slot.id }) else { continue }
            do {
                let uploaded: Attachment
                if isPreview {
                    uploaded = Attachment(id: UUID().uuidString, filename: file.filename, mime_type: file.mime, size_bytes: Int64(file.bytes.count), kind: file.isImage ? "image" : "file", content_url: "")
                    previewAttachmentBytes[uploaded.id] = file.bytes
                    updatePreviewStorage()
                } else {
                    uploaded = try await repo.uploadAttachment(data: file.bytes, filename: file.filename, mime: file.mime, botID: botID, sessionID: sessionID, clientUploadID: slot.id)
                }
                if generation == draftGeneration, workspace.account?.user_id == scope, preview == isPreview, picked.map(validUpload) != false,
                   let i = attachmentDrafts[sessionID]?.firstIndex(where: { $0.id == slot.id }) {
                    attachmentDrafts[sessionID]?[i].attachment = uploaded
                    attachmentDrafts[sessionID]?[i].image = uploaded.isImage
                    attachmentDrafts[sessionID]?.removeAll { $0.id != slot.id && $0.attachment?.id == uploaded.id }
                    if let draft = newChatDraft(for: sessionID) {
                        var row = draft.shell ?? Conversation(id: sessionID, botID: botID)
                        row.draft_attachments = [uploaded]
                        revision += 1
                        promoteNewChat(row, admittedMessage: false)
                    }
                    if let c = conversations.firstIndex(where: { $0.id == sessionID }) {
                        var server = conversations[c].draft_attachments ?? []
                        server.upsert(uploaded); conversations[c].draft_attachments = server
                    }
                    persistDrafts()
                } else {
                    // A removed in-flight slot must never leave an unreferenced remote draft.
                    if isPreview { previewAttachmentBytes.removeValue(forKey: uploaded.id); updatePreviewStorage() }
                    else {
                        do { try await repo.deleteAttachment(uploaded.id) }
                        catch {
                            if generation == draftGeneration, workspace.account?.user_id == scope, picked.map(validUpload) != false, conversations.contains(where: { $0.id == sessionID }) {
                                var retry = slot; retry.attachment = uploaded
                                attachmentDrafts[sessionID, default: []].append(retry); persistDrafts(); reportActionError(error)
                            }
                        }
                    }
                }
            } catch SkiffError.expired {
                if generation == draftGeneration, let session { await expireSession(session) }
                return
            } catch {
                if generation == draftGeneration, workspace.account?.user_id == scope {
                    attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }
                    if !preview && picked == nil { try? await reload() }
                    fail(error)
                }
            }
        }
    }
    func cancelAttachment(_ slot: PendingAttachment, sessionID: String) async {
        guard newChatDraft(for: sessionID)?.submitting != true,
              drafts(for: sessionID).contains(where: { $0.id == slot.id }) else { return }
        guard let attachment = drafts(for: sessionID).first(where: { $0.id == slot.id })?.attachment else {
            if let transfer = outgoingChatTransfers[slot.id] {
                transfer.cancel()
                uploadErrors[sessionID] = preferences.text("已取消文件上传。", "File upload canceled.")
            }
            attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }
            sendIntents.removeValue(forKey: sessionID)
            if let draft = newChatDraft(for: sessionID) {
                newChatDrafts[draft.storageKey]?.clientMessageId = UUID().uuidString.lowercased()
            }
            return
        }
        await perform {
            if preview { previewAttachmentBytes.removeValue(forKey: attachment.id); updatePreviewStorage() }
            else {
                do { try await repository.deleteAttachment(attachment.id) }
                catch { try? await reload(); throw error }
            }
            attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }; persistDrafts()
            if !preview {
                // Keep the prior summary until the authoritative delta. Its
                // attachment reference lets a hidden row revert to a local
                // draft even when the user has switched to another chat.
                try await reload(sessionIDs: [sessionID])
            } else {
                if let c = conversations.firstIndex(where: { $0.id == sessionID }) { conversations[c].draft_attachments?.removeAll { $0.id == attachment.id } }
                if let row = conversations.first(where: { $0.id == sessionID }), !row.hasHistory,
                   (row.draft_attachments ?? []).isEmpty, drafts(for: sessionID).isEmpty {
                    demoteEmptyChat(row)
                    conversations.removeAll { $0.id == sessionID }
                }
            }
        }
    }
    func attachmentData(_ attachment: Attachment) async throws -> Data {
        guard attachment.deleting != true else { throw SkiffError.invalidInput }
        if preview {
            guard let data = previewAttachmentBytes[attachment.id] else { throw SkiffError.invalidInput }
            return data
        }
        do { return try await repository.attachmentBytes(attachment) }
        catch SkiffError.expired {
            if let session { await expireSession(session) }
            throw SkiffError.expired
        }
    }

    @Published private(set) var activeConversation: String?
    private var conversationOwner: UUID?
    @Published var conversationToDelete: Conversation?
    @Published var memberDeletionRequest: Bot?
    @Published var navigationRequest: Destination?
    @Published var showsGlobalSearch = false
    @Published var searchMessageJump: SearchMessageJump?
    @Published private(set) var avatarPool: [AvatarAsset] = []
    let avatarCache: BotAvatarCache
    let userAvatarCache: UserAvatarCache
    @Published private(set) var userAvatarBusy = false
    @Published var userAvatarError: String?
    @Published private(set) var userAvatarVersion = 0
    private var previewUserAvatarBytes: [String: Data] = [:]

    private func sessionPath(_ id: String, suffix: String = "") -> String {
        "/api/v1/sessions/" + HTTPClient.segment(id) + suffix
    }
    private func botSessionsPath(_ bot: String) -> String {
        "/api/v1/bots/" + HTTPClient.segment(bot) + "/sessions"
    }
    func conversations(for botID: String, shortlist: Bool = false) -> [Conversation] {
        let list = conversations.filter { $0.botID == botID }
        return shortlist ? sidebarConversations(for: botID) : Conversation.ordered(list)
    }
    // Closing a tab is local presentation state, never a server-side deletion.
    private struct CollapsedConversation: Equatable {
        let last_message_at: String?
        let unread_count: Int
        let unread: Bool
        let status: String
        let needs_you: Bool

        init(_ c: Conversation) {
            last_message_at = c.last_message_at
            unread_count = c.unread_count
            unread = c.unread
            status = c.status
            needs_you = c.needs_you
        }
    }
    @Published private var collapsedConversations: [String: CollapsedConversation] = [:]
    @Published private var revealedClosedConversations: Set<String> = []

    private func reconcileCollapsedConversations() {
        guard !collapsedConversations.isEmpty || !revealedClosedConversations.isEmpty else { return }
        let ids = Set(conversations.map(\.id))
        let revealed = revealedClosedConversations.intersection(ids)
        if revealed != revealedClosedConversations { revealedClosedConversations = revealed }
        var unchanged = collapsedConversations.filter { ids.contains($0.key) }
        for c in conversations {
            if let closed = unchanged[c.id], closed != CollapsedConversation(c) {
                unchanged.removeValue(forKey: c.id)
            }
        }
        if unchanged != collapsedConversations { collapsedConversations = unchanged }
    }
    func collapseConversation(_ id: String, confirmed: Bool = false) -> Bool {
        guard let c = conversations.first(where: { $0.id == id }),
              confirmed || !c.requiresCloseConfirmation else { return false }
        if activeConversation == id { leaveConversation(id, owner: conversationOwner) }
        revealedClosedConversations.remove(id)
        if attachmentShellByBot[c.botID] == id { attachmentShellByBot.removeValue(forKey: c.botID) }
        collapsedConversations[id] = CollapsedConversation(c)
        return true
    }
    func revealConversation(_ id: String) {
        guard let row = conversations.first(where: { $0.id == id }) else { return }
        collapsedConversations.removeValue(forKey: id)
        if row.closed_at != nil { revealedClosedConversations.insert(id) }
    }
    func sidebarConversations(for botID: String) -> [Conversation] {
        let rows = conversations.filter {
            $0.botID == botID && collapsedConversations[$0.id] == nil && ($0.closed_at == nil || revealedClosedConversations.contains($0.id))
        }
        let drafts = Set(rows.filter { hasDraftContent($0.id) }.map(\.id))
        // Reserve room for the local conversation before adding it to the visible rows.
        let reserved = newChatDrafts[botID].map { hasDraftContent($0.draftSessionId) ? 1 : 0 } ?? 0
        return Conversation.shortlist(rows, draftIDs: drafts, reservedDrafts: reserved)
    }
    private func ensureConversations() {
        conversations.removeAll { c in !workspace.bots.contains { $0.id == c.botID } }
        let invalid = newChatDrafts.values.filter { draft in
            draft.accountID != workspace.account?.user_id || !workspace.bots.contains { $0.id == draft.botID && $0.deleting_at == nil }
        }
        for draft in invalid { discardNewChat(draft.draftSessionId) }
    }
    private static func deviceToolSnapshots(_ nodes: [Node]) -> [String: [DeviceTool]] {
        Dictionary(nodes.filter(\.showsDeviceTools).map { ($0.id, $0.tools ?? []) }, uniquingKeysWith: { first, _ in first })
    }

    private func applySnapshot(_ snapshot: Workspace, endedBeforeRequest: [String: String] = [:], checkedTurns: [String: String] = [:], refreshedProjects: Bool = false, baseTools: [String: [DeviceTool]] = [:]) async throws {
        var fresh = snapshot
        fresh.hideSystemSkills()
        let projectsChanged = refreshedProjects || fresh.projects != workspace.projects || fresh.tasks != workspace.tasks || fresh.activities != workspace.activities
        // History is loaded separately from workspace snapshots. Preserve the
        // current cache (not the copy captured before an in-flight request),
        // and drop rows which the new authoritative projection marks active.
        if fresh.account?.user_id == workspace.account?.user_id {
            fresh.projectTaskHistory = workspace.projectTaskHistory.filter { id, _ in
                fresh.projects.contains { $0.id == id }
            }
            for project in fresh.projects {
                let activeIDs = Set(fresh.activeTasks(for: project).map(\.id))
                fresh.projectTaskHistory[project.id]?.removeAll { activeIDs.contains($0.id) }
            }
        }
        let skillsChanged = fresh.skills != workspace.skills
        let skillIDsChanged = Set(fresh.skills.map(\.id)) != Set(workspace.skills.map(\.id))
        // A completion event can precede the response to another in-flight mutation.
        // Never resurrect a deleted identity from that older snapshot.
        fresh.bots.removeAll { deletedBotIDs.contains($0.id) }
        fresh.sessions.removeAll { deletedBotIDs.contains($0.botID) }
        for id in deletedBotIDs { fresh.botDetails.removeValue(forKey: id) }
        let oldStreams = liveChatStreams
        var reconciledStreams = liveChatStreams
        reconciledStreams.reconcile(fresh.sessions, endedBeforeRequest: endedBeforeRequest,
                                    checkedTurns: fresh.cursor == nil ? [:] : checkedTurns,
                                    changedSessions: fresh.sessionChanges)
        if reconciledStreams != oldStreams { liveChatStreams = reconciledStreams }
        let currentSession = session
        let currentRevision = revision
        let previousAccountID = workspace.account?.user_id
        let nextAccountID = fresh.account?.user_id
        let accountSwitched = previousAccountID != nil && nextAccountID != nil && previousAccountID != nextAccountID
        let profileChanged = workspace.profile != fresh.profile
        if previousAccountID != nextAccountID || workspace.account?.subject != fresh.account?.subject {
            deviceTools.detach()
            if previousAccountID != nil { clearAttachmentReferences() }
        } else {
            let lastTools = Self.deviceToolSnapshots(workspace.nodes)
            for index in fresh.nodes.indices where fresh.nodes[index].showsDeviceTools {
                let node = fresh.nodes[index]
                // Keep the latest receipt across deltas that omitted nodes, or an older response still in flight.
                if let last = lastTools[node.id], node.tools?.isEmpty != false || baseTools[node.id] == node.tools {
                    fresh.nodes[index].tools = last.isEmpty ? node.tools : last
                }
            }
        }
        if accountSwitched {
            await userAvatarCache.clearAll()
        }
        if workspace.notifications != fresh.notifications { notificationRevision += 1 }
        if workspace != fresh { workspace = fresh }
        deviceTools.reconcile()
        if accountSwitched || profileChanged {
            let targetUserID = fresh.profile?.user_id ?? nextAccountID ?? ""
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: fresh.profile?.avatar_sha256)
            }
            userAvatarVersion += 1
        }
        if projectsChanged { projectHistoryRevision += 1 }
        if skillsChanged { reconcileRecommendedSkills() }
        deletingBotIDs = Set(fresh.bots.filter { $0.deleting_at != nil }.map(\.id))
        for draft in Array(newChatDrafts.values) where !fresh.bots.contains(where: { $0.id == draft.botID && $0.deleting_at == nil }) {
            discardNewChat(draft.draftSessionId)
        }
        let deletingSessionIDs = Set(fresh.sessions.filter { $0.deleting_at != nil }.map(\.id))
        pendingNotificationActions = Set(fresh.notifications.filter { notice in
            notice.pending && (
                (notice.resource_type == "bot" && deletingBotIDs.contains(notice.resource_id)) ||
                (notice.resource_type == "session" && deletingSessionIDs.contains(notice.resource_id))
            )
        }.map(\.id))
        restoreDraftsIfNeeded()
        // Node-only and other unrelated deltas must not overwrite freshly
        // read history, newly created local sessions or their draft state.
        var next: [Conversation]
        if let changed = fresh.sessionChanges {
            next = conversations.filter { !changed.contains($0.id) }
            next.append(contentsOf: fresh.sessions.filter { changed.contains($0.id) })
            next.removeAll { conversation in deletedBotIDs.contains(conversation.botID) || !fresh.bots.contains(where: { $0.id == conversation.botID }) }
            next.sort {
                let a = $0.last_message_at ?? "", b = $1.last_message_at ?? ""
                return a == b ? $0.id < $1.id : a > b
            }
        } else { next = fresh.sessions }
        // A workspace delta can beat the HTTP receipt. Only a projected used
        // session promotes; the backend omits unused attachment shells.
        for row in next where newChatDraft(for: row.id) != nil {
            let admitted = row.hasHistory || row.foregroundBusy
            if admitted || !(row.draft_attachments ?? []).isEmpty || row.status != "idle" ||
                row.needs_you || row.unread || row.closed_at != nil || row.connector_kind != nil ||
                row.activeWorkers || row.source_bot_id != nil || row.collaboration_id != nil {
                promoteNewChat(row, admittedMessage: admitted, admittedText: row.realMessages.first(where: \.user)?.content)
            }
        }
        next.removeAll { newChatDraft(for: $0.id) != nil }
        for old in conversations where !next.contains(where: { $0.id == old.id }) &&
                !old.hasHistory && !old.foregroundBusy && (fresh.sessionChanges?.contains(old.id) ?? true) {
            // Removing the final unsent attachment makes an unused shell
            // disappear from history; keep its composer local if still open.
            if activeConversation == old.id || !(old.draft_attachments ?? []).isEmpty { demoteEmptyChat(old) }
            if newChatDraft(for: old.id) != nil { attachmentDrafts[old.id]?.removeAll { $0.attachment != nil } }
        }
        attachmentShellByBot = attachmentShellByBot.filter { bot, id in
            next.contains { $0.botID == bot && $0.id == id && !$0.hasHistory && $0.closed_at == nil }
        }
        reconcileDrafts(next)
        for i in next.indices {
            let id = next[i].id
            // A start may have arrived while the delta request was in flight.
            // Preserve that observed turn, never infer it from background status.
            if let entry = reconciledStreams.entries[id] {
                if entry.ended, next[i].active_turn_id == entry.stream.turn_id {
                    next[i].active_turn_id = nil
                } else if !entry.ended,
                          (checkedTurns[id] != entry.stream.turn_id || next[i].active_turn_id == entry.stream.turn_id) {
                    next[i].active_turn_id = entry.stream.turn_id
                    next[i].status = "running"
                }
            }
        }
        if conversations != next { conversations = next }
        else { reconcileCollapsedConversations() }
        if !localNodeID.isEmpty, !fresh.nodes.contains(where: { $0.id == localNodeID }) { deviceRemoved = true; transfers.stopConnection() }
        if let id = activeConversation, chatConversation(id) == nil { activeConversation = nil; conversationOwner = nil }
        if let id = activeConversation, conversations.first(where: { $0.id == id })?.unread == true,
           !pendingReadIDs.contains(id) {
            await markConversationRead(id)
        }
        if skillIDsChanged && recommendedSkillsLoaded, session == currentSession, revision == currentRevision,
           let catalog = try? await repository.recommendedSkills(), session == currentSession, revision == currentRevision {
            mergeRecommendedCatalog(catalog)
        }
    }
    func loadAvatars() async {
        guard signedIn, avatarPool.isEmpty else { return }
        avatarPool = SoftAvatarCatalog.shared.assets
        guard !preview else { return }
        let account = workspace.account?.user_id
        // Bundle choices are available immediately, even offline. Prefer
        // authoritative file metadata when the server returns canonical IDs.
        if let remote: [AvatarAsset] = try? await repository.get(Repository.base + "/bot-avatars"), signedIn, !preview, workspace.account?.user_id == account {
            let available = Dictionary(remote.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            avatarPool = avatarPool.map { available[$0.id] ?? $0 }
        }
    }
    func avatarData(fileID: String?, filename: String?) async -> Data? {
        guard let fileID, let filename, !fileID.isEmpty else { return nil }
        if SoftAvatarCatalog.shared.assets.contains(where: { $0.id == fileID }) {
            return SoftAvatarCatalog.shared.flatData(fileID)
        }
        guard !preview else { return nil }
        let repo = repository
        return try? await avatarCache.data(filename: filename) { try await repo.avatarBytes(fileID: fileID, filename: filename) }
    }
    func userAvatarData(for profile: UserProfile?) async -> Data? {
        guard let profile, profile.hasCustomAvatar,
              let sha = profile.avatar_sha256,
              let url = profile.avatar_url else { return nil }
        if preview {
            let localBytes = previewUserAvatarBytes[sha]
            return try? await userAvatarCache.data(userID: profile.user_id, sha256: sha, url: url) {
                guard let localBytes else { throw SkiffError.http(404, "avatar not found") }
                return localBytes
            }
        }
        let repo = repository
        return try? await userAvatarCache.data(userID: profile.user_id, sha256: sha, url: url) {
            try await repo.userAvatarBytes(userID: profile.user_id, sha256: sha, url: url)
        }
    }
    @discardableResult
    func uploadUserAvatar(rawData: Data, preferences p: Preferences? = nil) async -> Bool {
        guard !userAvatarBusy, signedIn else { return false }
        let prefs = p ?? preferences
        userAvatarBusy = true
        userAvatarError = nil
        let expectedAccount = workspace.account?.user_id
        defer { userAvatarBusy = false }
        do {
            let prepared = try await Task.detached(priority: .userInitiated) {
                try UserAvatarImageProcessor.prepareUpload(from: rawData)
            }.value
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let updated: UserProfile
            if preview {
                let sha = UserAvatarCache.sha256Hex(prepared.data)
                let userID = workspace.account?.user_id ?? "preview"
                previewUserAvatarBytes = [sha: prepared.data]
                updated = UserProfile(
                    user_id: userID,
                    avatar_url: "/api/v1/users/\(userID)/avatar/\(sha)",
                    avatar_sha256: sha,
                    avatar_updated_at: Conversation.now()
                )
            } else {
                updated = try await repository.uploadUserAvatar(data: prepared.data, contentType: prepared.contentType)
            }
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let targetUserID = updated.user_id.isEmpty ? (expectedAccount ?? "") : updated.user_id
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: updated.avatar_sha256)
            }
            workspace.profile = updated
            if updated.hasCustomAvatar {
                _ = await userAvatarData(for: updated)
            }
            userAvatarVersion += 1
            return true
        } catch SkiffError.expired {
            if let current = session { await expireSession(current) }
            return false
        } catch {
            userAvatarError = Self.userAvatarErrorText(error, preferences: prefs)
            return false
        }
    }
    @discardableResult
    func resetUserAvatar(preferences p: Preferences? = nil) async -> Bool {
        guard !userAvatarBusy, signedIn else { return false }
        let prefs = p ?? preferences
        userAvatarBusy = true
        userAvatarError = nil
        let expectedAccount = workspace.account?.user_id
        defer { userAvatarBusy = false }
        do {
            let updated: UserProfile
            if preview {
                previewUserAvatarBytes.removeAll()
                updated = UserProfile(user_id: workspace.account?.user_id ?? "preview")
            } else {
                updated = try await repository.deleteUserAvatar()
            }
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let targetUserID = updated.user_id.isEmpty ? (expectedAccount ?? "") : updated.user_id
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: nil)
            }
            workspace.profile = updated
            userAvatarVersion += 1
            return true
        } catch SkiffError.expired {
            if let current = session { await expireSession(current) }
            return false
        } catch {
            userAvatarError = Self.userAvatarErrorText(error, preferences: prefs)
            return false
        }
    }
    private static func userAvatarErrorText(_ error: Error, preferences p: Preferences) -> String {
        switch error {
        case SkiffError.invalidInput:
            return p.text("无法读取所选图片，请选择 PNG、JPEG 或 WebP 图片。", "Could not read the selected image. Choose a PNG, JPEG, or WebP photo.")
        case SkiffError.http(413, _):
            return p.text("图片体积超过 2 MB 上限，请选择更小的图片。", "Image exceeds the 2 MB limit. Choose a smaller photo.")
        case SkiffError.http(400, _):
            return p.text("图片格式不受支持或尺寸过大，请换一张图片重试。", "Unsupported image format or dimensions. Try another photo.")
        case SkiffError.http(503, _):
            return p.text("头像存储暂时繁忙，请稍后重试。", "Avatar storage is temporarily busy. Try again shortly.")
        case SkiffError.http(401, _), SkiffError.http(403, _), SkiffError.expired:
            return p.text("登录状态已失效，请重新登录后重试。", "Session expired. Sign in again and retry.")
        default:
            return p.text("头像更新失败，请稍后重试。", "Could not update avatar. Try again.")
        }
    }
    func newConversation(_ botID: String) async -> String? {
        newChat(botID)
    }
    func newChat(_ botID: String, focus: Bool = false) -> String? {
        guard let account = workspace.account?.user_id, signedIn, !deletingBotIDs.contains(botID),
              workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }) else { return nil }
        if let id = pendingNewChat(botID) ?? newChatDrafts[botID]?.draftSessionId {
            if focus { requestDraftFocus(id) }
            return id
        }
        let id = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        newChatDrafts[botID] = NewChatDraft(accountID: account, botID: botID, draftSessionId: id)
        if focus { requestDraftFocus(id) }
        return id
    }
    func activateConversation(_ id: String, owner: UUID? = nil) async {
        guard chatConversation(id) != nil else { return }
        if let previous = activeConversation, previous != id { discardEmptyComposer(previous) }
        revealConversation(id)
        conversationOwner = owner
        activeConversation = id
        if newChatDraft(for: id) != nil { pendingConversationActivation = nil; return }
        if busy {
            if preview { markReadLocally(id) }
            else { pendingConversationActivation = id }
            return
        }
        pendingConversationActivation = nil
        await perform(automatic: true, retrySessionIDs: [id]) { try await loadMessagesAndRead(id) }
    }
    private func activatePendingConversation() async {
        guard !busy, let id = pendingConversationActivation else { return }
        pendingConversationActivation = nil
        guard activeConversation == id else { return }
        await activateConversation(id, owner: conversationOwner)
    }
    func leaveConversation(_ id: String, owner: UUID? = nil, preserveComposer: Bool = false) {
        // SwiftUI may mount the next chat before the previous view disappears,
        // even for the same conversation when a split view changes layout.
        guard activeConversation == id, conversationOwner == owner else { return }
        activeConversation = nil
        conversationOwner = nil
        if pendingConversationActivation == id { pendingConversationActivation = nil }
        if !preserveComposer { discardEmptyComposer(id) }
    }
    private func markReadLocally(_ id: String, preservingCollapse: Bool = false) {
        guard let index = conversations.firstIndex(where: { $0.id == id }) else { return }
        var read = conversations[index]
        read.markRead()
        // A read request started by a visible chat can finish after its tab was
        // closed. Its own acknowledgement is not new activity in that chat.
        if preservingCollapse, collapsedConversations[id] != nil {
            collapsedConversations[id] = CollapsedConversation(read)
        }
        conversations[index] = read
    }
    private func loadMessagesAndRead(_ id: String) async throws {
        if preview { markReadLocally(id); return }
        let result: ItemsPage<ChatMessage> = try await repository.get(sessionPath(id, suffix: "/messages"))
        guard let index = conversations.firstIndex(where: { $0.id == id }) else { return }
        conversations[index].messages = result.items
        conversations[index].draft_attachments = result.draft_attachments
        reconcileDrafts(sessionID: id, attachments: result.draft_attachments)
        guard activeConversation == id else { return }
        // Viewing a conversation always records read, even if the previous list snapshot was stale.
        await markConversationRead(id)
    }
    private func recordConversationRead(_ id: String) async throws {
        let identity = session
        if !preview {
            try Task.checkCancellation()
            try await repository.change(sessionPath(id, suffix: "/read"), "POST")
            try Task.checkCancellation()
        }
        guard session == identity else { return }
        pendingReadIDs.remove(id)
        markReadLocally(id, preservingCollapse: activeConversation != id)
    }
    func markConversationRead(_ id: String) async {
        let identity = session
        guard preview || identity != nil else { return }
        do {
            guard sceneActive else { throw CancellationError() }
            try await recordConversationRead(id)
        } catch SkiffError.expired {
            if let identity, session == identity, !Task.isCancelled { await expireSession(identity) }
        } catch {
            if session == identity && (!sceneActive || MobileConnectionFailure.isTransient(error)) {
                pendingReadIDs.insert(id)
                requestSync(workspace: false, transfers: false)
            }
        }
    }
    func canClearAttention(_ c: Conversation) -> Bool {
        c.needs_you && !workspace.collaborations.contains { $0.origin_session_id == c.id && $0.expectsReply && $0.status == "waiting_user" } && c.pendingCard == nil && !workspace.items.contains { $0.session_id == c.id && $0.status == "needs-you" }
    }
    func canResetConversation(_ c: Conversation) -> Bool {
        c.canReset && !workspace.collaborations.contains { $0.active && ($0.origin_session_id == c.id || $0.target_session_id == c.id) } && !sendingConversationIDs.contains(c.id) && !workspace.workers.contains { $0.session_id == c.id && $0.active }
    }
    func resetConversationState(_ id: String, status: String? = nil, needsYou: Bool? = nil) async -> Bool {
        await perform {
            guard let c = conversations.first(where: { $0.id == id }),
                  status != "idle" || canResetConversation(c),
                  needsYou != false || canClearAttention(c) else { throw SkiffError.invalidInput }
            if !preview {
                var fields: [String: Any] = [:]
                if let status { fields["status"] = status }
                if let needsYou { fields["needs_you"] = needsYou }
                try await repository.change(sessionPath(id, suffix: "/state"), "PATCH", fields)
                try await reload()
            }
            else if let index = conversations.firstIndex(where: { $0.id == id }) { conversations[index].resetState(status: status, needsYou: needsYou) }
        }
    }
    func requestConversationDeletion(_ c: Conversation) async {
        guard let latest = conversations.first(where: { $0.id == c.id }) else { return }
        if requiresDeleteConfirmation(latest) { conversationToDelete = latest }
        else { await deleteConversation(latest) }
    }
    func deleteConversation(_ c: Conversation) async {
        conversationToDelete = nil
        await perform {
            if preview, let current = conversations.first(where: { $0.id == c.id }), current.activeWorkers { throw SkiffError.http(409, "ACTIVE_WORKERS_EXIST") }
            if !preview {
                do { try await repository.change(sessionPath(c.id), "DELETE") }
                catch { try? await reload(); throw error }
            }
            clearDrafts(sessionID: c.id)
            clearMemorySaveHint(for: c.id)
            conversations.removeAll { $0.id == c.id }
            if preview {
                for i in workspace.schedules.indices where workspace.schedules[i].session_id == c.id { workspace.schedules[i].session_id = nil }
            }
            if activeConversation == c.id { activeConversation = nil }
        }
    }
    @discardableResult
    func setScheduleEnabled(_ id: String, enabled: Bool) async -> Bool {
        await perform(onFailure: {
            self.showLocalToast(zh: "无法更新定时任务，请重试。", en: "Could not update the schedule. Try again.",
                                resourceType: "schedule", resourceID: id, error: true)
        }) {
            guard var task = workspace.schedules.first(where: { $0.id == id }), !task.completed else { throw SkiffError.invalidInput }
            if preview {
                if enabled, !task.active, workspace.activeScheduleCount >= workspace.scheduleLimits.max_active {
                    throw SkiffError.http(409, "SCHEDULE_LIMIT_REACHED")
                }
                task.enabled = enabled
                task.status = enabled ? "active" : "paused"
                task.next_run_at = enabled ? task.previewNextRun() : nil
                if enabled { task.last_error = ""; task.consecutive_failures = 0 }
                task.updated_at = Conversation.now()
            } else {
                task = try await repository.setScheduleEnabled(id, enabled: enabled)
            }
            workspace.schedules.upsert(task)
            showLocalToast(zh: enabled ? "定时任务已启用" : "定时任务已暂停",
                           en: enabled ? "Schedule enabled" : "Schedule paused", resourceType: "schedule", resourceID: id)
        }
    }
    @discardableResult
    func runSchedule(_ id: String) async -> Bool {
        await perform(onFailure: {
            self.showLocalToast(zh: "无法执行定时任务，请重试。", en: "Could not run the schedule. Try again.",
                                resourceType: "schedule", resourceID: id, error: true)
        }) {
            guard var task = workspace.schedules.first(where: { $0.id == id }), !task.running else { throw SkiffError.invalidInput }
            if preview {
                let runTime = Conversation.now()
                if task.consecutive_failures >= 3, task.schedule_kind != "once" {
                    task.enabled = true; task.status = "active"
                }
                task.last_run_at = runTime
                task.last_run_status = "running"
                task.running_at = runTime
                task.updated_at = runTime
                if task.conversationID == nil {
                    let chat = Conversation(botID: task.executor_bot_id, title: task.content)
                    conversations.append(chat)
                    task.session_id = chat.id
                }
                workspace.schedules.upsert(task)
                Task { [weak self] in
                    try? await Task.sleep(for: .seconds(2))
                    guard let self, self.preview,
                          let i = self.workspace.schedules.firstIndex(where: { $0.id == id && $0.running_at == runTime }) else { return }
                    var finished = self.workspace.schedules[i]
                    finished.running_at = nil
                    finished.last_run_status = "succeeded"
                    finished.last_error = ""; finished.consecutive_failures = 0
                    if finished.schedule_kind == "once" {
                        finished.enabled = false; finished.status = "completed"; finished.next_run_at = nil
                    } else if finished.enabled, finished.next_run_at == nil {
                        finished.next_run_at = finished.previewNextRun()
                    }
                    finished.updated_at = Conversation.now()
                    self.workspace.schedules[i] = finished
                }
            } else {
                try await repository.runSchedule(id)
            }
            applyOperationToast(.init(kind: "schedule.run", title: "已提交执行", title_en: "Run requested",
                                      message: "", message_en: "", resource_type: "schedule", resource_id: id,
                                      resource_name: task.content))
        }
    }
    @discardableResult
    func deleteSchedule(_ id: String) async -> Bool {
        await perform(onFailure: {
            self.showLocalToast(zh: "无法删除定时任务，请重试。", en: "Could not delete the schedule. Try again.",
                                resourceType: "schedule", resourceID: id, error: true)
        }) {
            if !preview { try await repository.deleteSchedule(id) }
            workspace.schedules.removeAll { $0.id == id }
            showLocalToast(zh: "定时任务已删除", en: "Schedule deleted", resourceType: "schedule", resourceID: id)
        }
    }
    func openScheduleConversation(_ id: String) {
        guard let task = workspace.schedules.first(where: { $0.id == id }),
              let sessionID = task.conversationID,
              conversations.contains(where: { $0.id == sessionID && $0.botID == task.executor_bot_id }) else { return }
        revealConversation(sessionID)
        navigationRequest = Destination(id: task.executor_bot_id, conversation: sessionID)
    }
    // Offline fixtures route the next IM message through the same active-window rules as the member API.
    func receivePreviewIM(botID: String, connectorID: String, externalChat: String, senderID: String, text: String) -> String? {
        guard preview, !externalChat.isEmpty, !text.isEmpty,
              let row = memberConnectors(botID).first(where: { $0.id == connectorID && $0.enabled && $0.configured && $0.kind != .webhook })
        else { return nil }
        let allowed = row.config.allowed_senders ?? []
        guard allowed.isEmpty || allowed.contains(senderID) else { return nil }
        let active = conversations.lastIndex {
            $0.botID == botID && $0.connector_id == connectorID && $0.external_chat_id == externalChat &&
                $0.closed_at == nil && Date.now.timeIntervalSince($0.lastMessageDate) < 12 * 3600
        }
        var chat = active.map { conversations[$0] } ?? Conversation(botID: botID, title: String(text.prefix(60)))
        chat.connector_kind = row.kind
        chat.connector_id = connectorID
        chat.external_chat_id = externalChat
        chat.messages.append(.init(user: true, content: text))
        chat.last_message_at = Conversation.now()
        chat.last_message_preview = text
        chat.has_unread = activeConversation != chat.id
        chat.unread_count = chat.has_unread ? chat.unread_count + 1 : 0
        conversations.upsert(chat)
        return chat.id
    }
    func memberConnectors(_ botID: String) -> [Connector] {
        workspace.bots.first { $0.id == botID }?.connectors ?? []
    }
    private func replaceConnectors(_ rows: [Connector], for botID: String) {
        if let i = workspace.bots.firstIndex(where: { $0.id == botID }), workspace.bots[i].connectors != rows {
            workspace.bots[i].connectors = rows
        }
    }
    func loadConnectors(_ botID: String) async throws {
        guard !preview, signedIn else { return }
        let started = revision, current = session
        let previous = memberConnectors(botID)
        let rows: [Connector] = try await repository.get(repository.connectorsPath(botID))
        guard !Task.isCancelled, started == revision, session == current, !busy, previous == memberConnectors(botID) else { return }
        guard rows.allSatisfy({ $0.bot_id == botID }) else { throw SkiffError.invalidResponse }
        replaceConnectors(rows, for: botID)
    }
    private func storeConnector(_ row: Connector, owner: String, id: String?) throws {
        guard owner == row.bot_id, id == nil || id == row.id else { throw SkiffError.invalidResponse }
        var rows = memberConnectors(owner)
        rows.upsert(row)
        replaceConnectors(rows, for: owner)
    }

    func saveMemberConnector(_ botID: String, draft: ConnectorDraft, baseline: Connector?) async throws -> ConnectorWriteResponse {
        guard draft.valid else { throw SkiffError.invalidInput }
        return try await mutateMemberResource(botID) {
            let fields = draft.fields(from: baseline)
            let result: ConnectorWriteResponse
            if preview {
                var row = memberConnectors(botID).first { $0.id == baseline?.id } ?? Connector(
                    id: UUID().uuidString, bot_id: botID, kind: draft.kind, name: draft.name,
                    enabled: draft.enabled, configured: true, status: "configured", config: .init())
                row.name = fields["name"] as? String ?? row.name
                row.enabled = fields["enabled"] as? Bool ?? row.enabled
                var config = try JSONSerialization.jsonObject(with: JSONEncoder().encode(row.config)) as? [String: Any] ?? [:]
                var changes = fields["config"] as? [String: Any] ?? [:]
                for (key, flag) in [("app_secret","has_app_secret"), ("secret","has_secret"), ("outbound_secret","has_outbound_secret")] {
                    if let value = changes.removeValue(forKey: key) as? String { changes[flag] = !value.isEmpty }
                }
                if !changes.isEmpty {
                    row.last_test_ok = nil
                    row.last_tested_at = nil
                    row.last_test_error = nil
                }
                config.merge(changes) { _, new in new }
                row.config = try JSONDecoder().decode(ConnectorConfig.self, from: JSONSerialization.data(withJSONObject: config))
                row.status = !row.enabled ? "disabled" : row.kind == .webhook ? "configured" : "connected"
                var secret: String?
                if row.kind == .webhook && row.config.inbound_enabled == true && row.config.inbound_url == nil {
                    row.config.inbound_url = "https://preview.example.test/api/v1/webhooks/inbound/" + row.id
                    let generated = UUID().uuidString
                    secret = generated
                    row.config.inbound_secret_hint = "••••" + String(generated.suffix(4))
                }
                result = .init(row, secret: secret)
            } else {
                let previousIDs = Set(memberConnectors(botID).map(\.id))
                do {
                    result = try await repository.write(repository.connectorsPath(botID, baseline?.id), baseline == nil ? "POST" : "PATCH", fields)
                } catch {
                    // A lost response can follow a committed create. Refresh the member before offering a retry.
                    if case SkiffError.http(let status, _) = error, status < 500 { throw error }
                    guard baseline == nil,
                          let rows: [Connector] = try? await repository.get(repository.connectorsPath(botID)),
                          rows.allSatisfy({ $0.bot_id == botID }) else { throw error }
                    replaceConnectors(rows, for: botID)
                    let matching = rows.filter { !previousIDs.contains($0.id) && draft.matchesCreated($0) }
                    guard matching.count == 1, let saved = matching.first else { throw error }
                    result = .init(saved)
                }
            }
            try storeConnector(result.connector, owner: botID, id: baseline?.id)
            return result
        }
    }
    func setConnectorEnabled(_ row: Connector, enabled: Bool) async throws {
        try await mutateMemberResource(row.bot_id) {
            var next = row
            if preview {
                next.enabled = enabled
                next.status = !enabled ? "disabled" : row.kind == .webhook ? "configured" : "connected"
            } else {
                next = try await repository.write(repository.connectorsPath(row.bot_id, row.id), "PATCH", ["enabled": enabled])
            }
            try storeConnector(next, owner: row.bot_id, id: row.id)
        }
    }
    func testMemberConnector(_ row: Connector) async throws {
        try await mutateMemberResource(row.bot_id) {
            var next = row
            if preview {
                let outgoingPaused = !row.enabled && row.kind == .webhook && row.config.outbound_enabled == true
                let ok = row.configured && !outgoingPaused
                next.last_test_ok = ok
                next.last_tested_at = Conversation.now()
                next.last_test_error = ok ? nil : outgoingPaused ? "出站推送已关闭" : "连接器配置不完整"
                if next.enabled && next.kind == .webhook { next.status = ok ? "connected" : "error" }
            } else {
                let path = repository.connectorsPath(row.bot_id, row.id)
                let test: ConnectorTestResult = try await repository.write(path + "/test", "POST", [:])
                next.last_test_ok = test.ok
                next.last_tested_at = test.tested_at
                next.last_test_error = test.ok ? nil : test.message
                next.status = test.status
                try storeConnector(next, owner: row.bot_id, id: row.id)
                let status: ConnectorStatus = try await repository.get(path + "/status")
                next.status = status.status
                next.enabled = status.enabled
                next.configured = status.configured
                next.last_test_ok = status.last_test_ok
                next.last_tested_at = status.last_tested_at
                next.last_test_error = status.last_test_error
            }
            try storeConnector(next, owner: row.bot_id, id: row.id)
        }
    }
    func rotateConnectorSecret(_ row: Connector, proposed: String) async throws -> ConnectorWriteResponse {
        try await mutateMemberResource(row.bot_id) {
            let result: ConnectorWriteResponse
            if preview {
                var next = row
                let secret = proposed.isEmpty ? UUID().uuidString : proposed
                next.config.inbound_secret_hint = "••••" + String(secret.suffix(4))
                result = .init(next, secret: secret)
            } else {
                result = try await repository.write(repository.connectorsPath(row.bot_id, row.id) + "/rotate-secret", "POST",
                                                    proposed.isEmpty ? [:] : ["inbound_secret": proposed])
            }
            guard result.secret?.isEmpty == false else { throw SkiffError.invalidResponse }
            try storeConnector(result.connector, owner: row.bot_id, id: row.id)
            return result
        }
    }
    func deleteMemberConnector(_ row: Connector) async throws {
        try await mutateMemberResource(row.bot_id) {
            if !preview { try await repository.change(repository.connectorsPath(row.bot_id, row.id), "DELETE") }
            replaceConnectors(memberConnectors(row.bot_id).filter { $0.id != row.id }, for: row.bot_id)
        }
    }
    func closeConnectorConversation(_ conversation: Conversation) async -> Bool {
        guard conversation.connector_kind != nil, conversation.closed_at == nil else { return true }
        return await perform {
            let stamp: String
            if preview { stamp = Conversation.now() }
            else {
                let result: Conversation = try await repository.write(sessionPath(conversation.id, suffix: "/close"), "POST", [:])
                guard result.id == conversation.id, result.botID == conversation.botID, let closed = result.closed_at else { throw SkiffError.invalidResponse }
                stamp = closed
            }
            if let index = conversations.firstIndex(where: { $0.id == conversation.id }) { conversations[index].closed_at = stamp }
            if let index = workspace.sessions.firstIndex(where: { $0.id == conversation.id }) { workspace.sessions[index].closed_at = stamp }
            _ = collapseConversation(conversation.id, confirmed: true)
        }
    }

    private func mutateMemberResource<T>(_ botID: String, operation: () async throws -> T) async throws -> T {
        guard !busy, signedIn, workspace.bots.contains(where: { $0.id == botID }) else { throw SkiffError.invalidInput }
        revision += 1; busy = true
        defer {
            busy = false; revision += 1
            if pendingConversationActivation != nil { Task { await activatePendingConversation() } }
        }
        do { return try await operation() }
        catch SkiffError.expired {
            if let session { await expireSession(session) }
            throw SkiffError.expired
        }
    }
    func prepareSourceConversation(_ botID: String, sessionID: String) async throws {
        if !conversations.contains(where: { $0.id == sessionID && $0.botID == botID }), !preview {
            try await mutateMemberResource(botID) {
                let fresh = try await repository.loadChanges(from: workspace, sessionIDs: [sessionID])
                try await applySnapshot(fresh)
            }
        }
        guard conversations.contains(where: { $0.id == sessionID && $0.botID == botID }) else { throw SkiffError.invalidInput }
        revealConversation(sessionID)
    }
    func searchWorkspace(_ request: SearchRequest) async throws -> SearchResponse {
        guard request.valid, signedIn else { throw SkiffError.invalidInput }
        if preview { return PreviewWorkspaceSearch.search(request, workspace: workspace, sessions: conversations, chinese: preferences.chinese) }
        guard let account = workspace.account?.user_id, let expectedSession = session else { throw SkiffError.invalidInput }
        do {
            let result: SearchResponse = try await repository.get(request.path)
            try Task.checkCancellation()
            guard workspace.account?.user_id == account, !preview else { throw CancellationError() }
            return result
        } catch SkiffError.expired {
            if !Task.isCancelled { await expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

    // Resolve the exact server object before leaving the search sheet. A
    // result can be stale, even when the current workspace still has its row.
    // Never use the create-chat path or the sidebar shortlist for navigation.
    func prepareSearchTarget(_ target: SearchTarget) async throws {
        let missing = SkiffError.http(404, "search result not found")
        guard signedIn else { throw SkiffError.expired }
        if preview {
            switch target {
            case .conversation(let botID, let sessionID, let messageID):
                guard workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }),
                      let c = conversations.first(where: { $0.id == sessionID && $0.botID == botID && $0.deleting_at == nil }),
                      messageID == nil || c.messages.contains(where: { $0.id == messageID }) else { throw missing }
                revealConversation(sessionID)
            case .project(let kind, let id):
                guard kind == .group ? workspace.groups.contains(where: { $0.id == id }) : workspace.projects.contains(where: { $0.id == id }) else { throw missing }
            case .projectTask(let id, let code):
                guard let project = workspace.projects.first(where: { $0.id == id }),
                      (workspace.activeTasks(for: project) + (workspace.projectTaskHistory[id] ?? []))
                        .contains(where: { $0.code.lowercased() == code.lowercased() }) else { throw missing }
            }
            return
        }
        guard !busy, let account = workspace.account, let expectedSession = session else { throw SkiffError.invalidInput }
        busy = true; revision += 1
        defer {
            busy = false; revision += 1
            if pendingConversationActivation != nil { Task { await activatePendingConversation() } }
        }
        func checkAccount() throws {
            try Task.checkCancellation()
            guard !preview, session == expectedSession, workspace.account?.user_id == account.user_id else { throw CancellationError() }
        }
        do {
            switch target {
            case .conversation(let botID, let sessionID, let messageID):
                if !workspace.bots.contains(where: { $0.id == botID }) {
                    let fresh = try await repository.load(account: account)
                    try checkAccount()
                    try await applySnapshot(fresh)
                }
                let metadata: ItemsPage<Conversation> = try await repository.get(botSessionsPath(botID))
                try checkAccount()
                guard workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }),
                      var found = metadata.items.first(where: { $0.id == sessionID && $0.botID == botID && $0.deleting_at == nil })
                    else { throw missing }
                let history: ItemsPage<ChatMessage> = try await repository.get(sessionPath(sessionID, suffix: "/messages"))
                try checkAccount()
                guard messageID == nil || history.items.contains(where: { $0.id == messageID }) else { throw missing }
                found.messages = history.items
                found.draft_attachments = history.draft_attachments
                conversations.upsert(found)
                workspace.sessions.upsert(found)
                reconcileDrafts(sessionID: sessionID, attachments: history.draft_attachments)
                revealConversation(sessionID)
            case .project(.group, let id):
                let found: GroupRecord = try await repository.get(try path("project-groups", id))
                try checkAccount()
                guard found.id == id else { throw missing }
                workspace.groups.upsert(found)
            case .project(.project, let id), .projectTask(let id, _):
                var found: Project = try await repository.get(try path("projects", id))
                try checkAccount()
                guard found.id == id else { throw missing }
                var match: ProjectTask?
                if case .projectTask(_, let code) = target {
                    let projection = try await repository.tasks(projectID: id, status: "all", taskCode: code)
                    try checkAccount()
                    match = projection.tasks.first { $0.project_id == id && $0.code.lowercased() == code.lowercased() }
                    guard match != nil else { throw missing }
                }
                let existing = workspace.projects.first(where: { $0.id == id })
                found.active_tasks = found.active_tasks ?? existing?.active_tasks
                found.archived_task_count = found.archived_task_count ?? existing?.archived_task_count
                found.tasks = found.tasks ?? existing?.tasks
                found.activities = found.activities ?? existing?.activities
                found.node_relations = found.node_relations ?? existing?.node_relations
                workspace.projects.upsert(found)
                if let match { applyProjectTaskMutation(match) }
            }
        } catch SkiffError.expired {
            if !Task.isCancelled { await expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

    func openProjectTask(_ task: ProjectActiveTask) async {
        guard let id = task.session_id, !id.isEmpty else { return }
        do {
            // A workspace row may contain only session metadata. Resolve the
            // history before selecting the target, just as a search result does.
            try await prepareSearchTarget(.conversation(botID: task.bot_id, sessionID: id, messageID: nil))
            let message = conversations.first(where: { $0.id == id })?.realMessages.last { message in
                message.worker_ids?.contains(task.worker_id) == true ||
                    message.workers?.contains(where: { $0.id == task.worker_id }) == true ||
                    message.workerDecision?.worker_id == task.worker_id
            }
            searchMessageJump = message.map { .init(sessionID: id, messageID: $0.id) }
            navigationRequest = Destination(id: task.bot_id, conversation: id)
        } catch { self.error = error }
    }

    func openProjectTask(_ task: ProjectTask) async {
        guard let botID = task.bot_id, !botID.isEmpty, let sessionID = task.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: nil))
            let activityIDs = Set(task.activities.map(\.id))
            let message = conversations.first(where: { $0.id == sessionID })?.realMessages.last { message in
                message.item_id == task.id ||
                    (message.worker_ids ?? []).contains(where: { activityIDs.contains($0) }) ||
                    (message.workers ?? []).contains(where: { activityIDs.contains($0.id) }) ||
                    (message.question_card?.collaboration.map { activityIDs.contains($0.id) } ?? false) ||
                    message.decisionTaskID == task.id
            }
            searchMessageJump = message.map { .init(sessionID: sessionID, messageID: $0.id) }
            navigationRequest = Destination(id: botID, conversation: sessionID)
        } catch { self.error = error }
    }

    func openProjectActivity(_ activity: ProjectActivity) async {
        guard let botID = activity.bot_id, !botID.isEmpty, let sessionID = activity.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: nil))
            let message = conversations.first(where: { $0.id == sessionID })?.realMessages.last { message in
                message.activityID == (activity.activity_id ?? activity.id) ||
                    message.worker_ids?.contains(activity.id) == true ||
                    message.workers?.contains(where: { $0.id == activity.id }) == true ||
                    message.workerDecision?.worker_id == activity.id ||
                    message.question_card?.collaboration?.id == activity.id
            }
            searchMessageJump = message.map { .init(sessionID: sessionID, messageID: $0.id) }
            navigationRequest = Destination(id: botID, conversation: sessionID)
        } catch { self.error = error }
    }

    func loadProjectTasksHistory(_ projectID: String) async throws -> [ProjectTask] {
        if preview {
            let rows = workspace.projectTaskHistory[projectID] ?? []
            if workspace.projectTaskHistory[projectID] == nil { workspace.projectTaskHistory[projectID] = rows }
            return rows
        }
        let expectedAccount = workspace.account?.user_id
        let expectedSession = session
        let historyRevision = projectHistoryRevision
        let projection = try await repository.projectTasks(projectID, status: "all")
        try Task.checkCancellation()
        guard !preview, session == expectedSession, workspace.account?.user_id == expectedAccount,
              historyRevision == projectHistoryRevision else { throw CancellationError() }
        let activeIDs = Set(workspace.projects.first(where: { $0.id == projectID }).map {
            workspace.activeTasks(for: $0).map(\.id)
        } ?? [])
        let rows = projection.tasks.filter { !$0.isActive && !activeIDs.contains($0.id) }
        workspace.projectTaskHistory[projectID] = rows
        return rows
    }

    func loadTaskList(_ filter: ProjectTaskFilter) async throws -> [ProjectTask] {
        if preview {
            let open = workspace.activeTaskRows
            return (open + workspace.projectTaskHistory.values.flatMap { $0 }).filter(filter.includes)
        }
        guard let expectedSession = session else { throw SkiffError.expired }
        do {
            let rows = try await repository.tasks(status: filter.rawValue).tasks
            try Task.checkCancellation()
            guard session == expectedSession, !preview else { throw CancellationError() }
            return rows
        } catch SkiffError.expired {
            if !Task.isCancelled { await expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

    func createProjectTask(_ projectID: String?, title: String, description: String) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanDescription = description.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanDescription.unicodeScalars.count <= 8000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction("create:" + (projectID ?? "")) {
            if preview {
                let project = workspace.projects.first { $0.id == projectID }
                if projectID != nil && project == nil {
                    throw SkiffError.http(404, "project not found")
                }
                previewTaskSequence += 1
                let now = Conversation.now()
                let task = ProjectTask(id: UUID().uuidString, project_id: projectID, project_code: project?.code,
                                       project_name: project?.name, title: cleanTitle, description: cleanDescription,
                                       status: "planned", created_at: now, updated_at: now,
                                       code: String(format: "T-%03d", previewTaskSequence))
                applyProjectTaskMutation(task)
                showLocalToast(zh: "计划已新建", en: "Plan created", resourceType: "task", resourceID: task.id)
            } else {
                let expectedSession = session
                let task = try await repository.createProjectTask(projectID, title: cleanTitle, description: cleanDescription)
                try applyRemoteTask(task, expectedSession: expectedSession, expectedProjectID: projectID)
                showLocalToast(zh: "计划已新建", en: "Plan created", resourceType: "task", resourceID: task.id)
            }
        }
    }

    func linkTask(_ task: ProjectTask, projectID: String?) async -> String? {
        await runProjectTaskAction(task.id) {
            if preview {
                var row = task
                let project = workspace.projects.first { $0.id == projectID }
                row.project_id = projectID
                row.project_code = project?.code
                row.project_name = project?.name
                applyProjectTaskMutation(row)
            } else {
                let account = session
                let result = try await repository.linkTask(task.id, projectID: projectID)
                guard result.task.project_id == projectID, result.task.code == task.code else { throw SkiffError.invalidResponse }
                try applyRemoteTask(result.task, expectedSession: account, expectedID: task.id)
            }
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "task", resourceID: task.id)
        }
    }
    func startProjectTask(_ taskID: String) async -> String? {
        await runProjectTaskAction(taskID) {
            if preview {
                try applyPreviewTaskMutation(taskID: taskID, newStatus: "doing", title: nil, summary: nil, starting: true)
            } else {
                let expectedSession = session
                let result = try await repository.startTask(taskID)
                try applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
            }
            showLocalToast(zh: "任务已开始", en: "Task started", resourceType: "task", resourceID: taskID)
        }
    }

    func completeProjectTask(_ taskID: String) async -> String? {
        await runProjectTaskAction(taskID) {
            if preview {
                try applyPreviewTaskMutation(taskID: taskID, newStatus: "done", title: nil, summary: nil)
            } else {
                let expectedSession = session
                let result = try await repository.completeTask(taskID)
                try applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
            }
            showLocalToast(zh: "任务已完成", en: "Task completed", resourceType: "task", resourceID: taskID)
        }
    }

    func cancelProjectTask(_ taskID: String) async -> String? {
        await runProjectTaskAction(taskID) {
            let hasActiveWorkers: Bool
            if preview {
                hasActiveWorkers = try applyPreviewTaskMutation(taskID: taskID, newStatus: "canceled", title: nil, summary: nil)
            } else {
                let expectedSession = session
                let result = try await repository.cancelTask(taskID)
                hasActiveWorkers = result.has_active_workers
                try applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
            }
            if hasActiveWorkers {
                showLocalToast(
                    zh: "任务已取消；设备仍在执行，如需停止请前往会话或设备取消。",
                    en: "Task canceled. Device runs continue. Stop them from the chat or device if needed.",
                    resourceType: "task", resourceID: taskID, durationMs: 5000, informational: true
                )
            } else {
                showLocalToast(zh: "任务已取消", en: "Task canceled", resourceType: "task", resourceID: taskID)
            }
        }
    }

    func reopenProjectTask(_ taskID: String, summary: String? = nil) async -> String? {
        guard (summary?.unicodeScalars.count ?? 0) <= 4000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction(taskID) {
            if preview {
                try applyPreviewTaskMutation(taskID: taskID, newStatus: "doing", title: nil, summary: summary)
            } else {
                let expectedSession = session
                let result = try await repository.reopenProjectTask(id: taskID, summary: summary)
                guard result.task.status == "doing", result.task.closed_at == nil else { throw SkiffError.invalidResponse }
                try applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
            }
            showLocalToast(zh: "任务已重新打开", en: "Task reopened", resourceType: "task", resourceID: taskID)
        }
    }

    func editProjectTask(_ taskID: String, title: String, summary: String) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSummary = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanSummary.unicodeScalars.count <= 4000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction(taskID) {
            if preview {
                try applyPreviewTaskMutation(taskID: taskID, newStatus: nil, title: cleanTitle, summary: cleanSummary)
            } else {
                let expectedSession = session
                let result = try await repository.updateTask(taskID, title: cleanTitle, summary: cleanSummary)
                try applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
            }
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "task", resourceID: taskID)
        }
    }

    private func applyRemoteTask(_ task: ProjectTask, expectedSession: AuthSession?, expectedProjectID: String? = nil,
                                 expectedID: String? = nil) throws {
        guard !preview, session == expectedSession else { throw CancellationError() }
        guard (expectedID == nil || expectedID == task.id),
              (expectedProjectID == nil || expectedProjectID == task.project_id),
              task.project_id == nil || workspace.projects.contains(where: { $0.id == task.project_id }) else { throw SkiffError.invalidResponse }
        applyProjectTaskMutation(task)
        // A successful write is authoritative even when the follow-up sync fails.
        requestSync(workspace: true, transfers: false, refreshProjects: true)
    }

    private func runProjectTaskAction(_ key: String, operation: () async throws -> Void) async -> String? {
        guard !key.isEmpty, !taskActionsInFlight.contains(key) else { return nil }
        taskActionsInFlight.insert(key)
        let expectedSession = session
        let expectedPreview = preview
        defer {
            if session == expectedSession, preview == expectedPreview { taskActionsInFlight.remove(key) }
        }
        do {
            try await operation()
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            if case SkiffError.http(409, _) = error, !preview, session == expectedSession {
                requestSync(workspace: true, transfers: false, refreshProjects: true)
            }
            return preferences.projectTaskError(error)
        }
    }

    @discardableResult
    private func applyPreviewTaskMutation(taskID: String, newStatus: String?, title: String?, summary: String?,
                                          starting: Bool = false) throws -> Bool {
        let existing = workspace.projects.flatMap { $0.tasks ?? [] }.first(where: { $0.id == taskID })
            ?? workspace.tasks?.first(where: { $0.id == taskID })
            ?? workspace.projectTaskHistory.values.lazy.flatMap { $0 }.first(where: { $0.id == taskID })
        guard var task = existing else { throw SkiffError.http(404, "task not found") }
        if starting, !task.isPlanned, task.status != "doing" { throw SkiffError.http(409, "task cannot start") }
        guard task.isActive || newStatus == "doing" || newStatus == task.status else {
            throw SkiffError.http(409, "task already closed")
        }
        let now = Conversation.now()
        task.updated_at = now
        if let title { task.title = title }
        if let summary { task.summary = summary }
        if let newStatus {
            task.status = newStatus
            task.closed_at = task.isActive ? nil : now
        }
        let hasActiveWorkers = task.activities.contains { act in
            guard act.activity_type == "device_run" else { return false }
            if let worker = workspace.workers.first(where: { $0.id == act.id }) { return worker.active }
            return ["running", "queued", "waiting_user"].contains(act.status)
        }
        applyProjectTaskMutation(task)
        return hasActiveWorkers
    }

    private func applyProjectTaskMutation(_ task: ProjectTask) {
        var next = workspace
        func replace(_ rows: [ProjectTask], include: Bool) -> [ProjectTask] {
            var result = rows.filter { $0.id != task.id }
            if include { result.append(task) }
            return result.sorted {
                $0.updated_at == $1.updated_at ? $0.id < $1.id : $0.updated_at > $1.updated_at
            }
        }
        next.tasks = replace(workspace.activeTaskRows, include: task.isActive)
        for i in next.projects.indices {
            let project = next.projects[i]
            if project.id == task.project_id || project.tasks?.contains(where: { $0.id == task.id }) == true {
                next.projects[i].tasks = replace(workspace.activeTasks(for: project), include: project.id == task.project_id && task.isActive)
            }
        }
        for key in next.projectTaskHistory.keys {
            next.projectTaskHistory[key]?.removeAll { $0.id == task.id }
        }
        let key = task.project_id ?? ""
        if !task.isActive, preview || next.projectTaskHistory[key] != nil {
            next.projectTaskHistory[key] = replace(next.projectTaskHistory[key] ?? [], include: true)
        }
        if let index = next.items.firstIndex(where: { $0.id == task.id }) {
            next.items[index].status = task.status
        }
        // Publish a single workspace value so the same ID cannot briefly
        // appear in both the active and historical lists across surfaces.
        revision += 1
        workspace = next
        projectHistoryRevision += 1
    }

    func loadProjectNodeRelations(_ projectID: String) async {
        guard !preview, let session, workspace.projects.contains(where: { $0.id == projectID }) else { return }
        let cursor = workspace.cursor
        let requestRevision = revision
        do {
            let rows = try await repository.projectNodeRelations(projectID)
            guard !Task.isCancelled, !busy, self.session == session, workspace.cursor == cursor, revision == requestRevision,
                  let index = workspace.projects.firstIndex(where: { $0.id == projectID }),
                  workspace.projects[index].node_relations != rows else { return }
            revision += 1
            workspace.projects[index].node_relations = rows
        } catch {
            // Keep workspace snapshot projection if direct fetch fails.
        }
    }

    func saveProjectNodeRelation(projectID: String, nodeID: String, description: String) async -> String? {
        guard ProjectNodeRelation.isValidPurpose(description) else {
            return preferences.projectNodeRelationError(SkiffError.invalidInput)
        }
        let trimmed = description.trimmingCharacters(in: .whitespacesAndNewlines)
        let expectedSession = session
        do {
            if preview {
                guard let projectIdx = workspace.projects.firstIndex(where: { $0.id == projectID }),
                      let node = workspace.nodes.first(where: { $0.id == nodeID && $0.isOwnedPersistentDevice }) else {
                    throw SkiffError.http(404, "not found")
                }
                if ["sk-", "Bearer ", "ghp_", "-----BEGIN"].contains(where: { trimmed.contains($0) }) {
                    throw SkiffError.http(400, "invalid relation_description")
                }
                let relation = ProjectNodeRelation(
                    project_id: projectID, node_id: nodeID,
                    node_name: node.localizedDisplayName(chinese: preferences.chinese),
                    relation_description: trimmed
                )
                var rows = workspace.projects[projectIdx].node_relations ?? []
                rows.upsert(relation)
                workspace.projects[projectIdx].node_relations = rows
                revision += 1
            } else {
                _ = try await repository.saveProjectNodeRelation(projectID: projectID, nodeID: nodeID, description: trimmed)
                try await reload(refreshProjects: true)
            }
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "project", resourceID: projectID)
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            return preferences.projectNodeRelationError(error)
        }
    }

    private func settleDecision(sessionID: String, task: String, activity: String, status: String) {
        guard !task.isEmpty, !activity.isEmpty,
              let c = conversations.firstIndex(where: { $0.id == sessionID }),
              let m = conversations[c].messages.firstIndex(where: {
                  $0.activityID == activity && $0.decisionTaskID == task && $0.settledCardStatus == nil
              }) else { return }
        let approval = conversations[c].messages[m].isApproval
        guard (approval ? ["allowed", "denied", "expired"] : ["confirmed", "canceled", "expired"]).contains(status) else { return }
        revision += 1 // Discard any in-flight delta that still shows this card as pending.
        conversations[c].messages[m].card_status = status
        if preview {
            if var row = workspace.activeTaskRows.first(where: { $0.id == task }),
               let index = row.activities.firstIndex(where: { $0.activity_id == activity }) {
                row.activities[index].status = status
                applyProjectTaskMutation(row)
            }
            conversations[c].needs_you = !conversations[c].attentionEntries(collaborations: workspace.collaborations, items: workspace.items).isEmpty
        }
    }

    func refreshApproval(sessionID: String, message: ChatMessage) async {
        guard !preview, let account = session, let task = message.decisionTaskID else { return }
        defer {
            if session == account { requestSync(workspace: true, transfers: false, refreshProjects: true, sessionIDs: [sessionID]) }
        }
        guard let page: ItemsPage<ChatMessage> = try? await repository.get(sessionPath(sessionID, suffix: "/messages")),
              account == session, let row = page.items.first(where: {
                  $0.id == message.id && $0.decisionTaskID == task && $0.question_card?.approval_id == message.question_card?.approval_id
              }),
              let status = row.settledCardStatus else { return }
        settleDecision(sessionID: sessionID, task: task, activity: message.id, status: status)
    }

    func answerApproval(sessionID: String, message: ChatMessage, decision: String) async {
        guard !sessionID.isEmpty, ["allow", "deny"].contains(decision),
              let current = conversations.first(where: { $0.id == sessionID })?.messages.first(where: { $0.id == message.id }),
              current.question_card == message.question_card,
              current.approvalState(online: approvalsOnline, submitting: approvalRequests.contains(message.id)) == .pending,
              let task = current.decisionTaskID, let approval = current.question_card?.approval_id else { return }
        let account = session
        approvalRequests.insert(message.id)
        defer { if session == account { approvalRequests.remove(message.id) } }
        if preview {
            settleDecision(sessionID: sessionID, task: task, activity: message.id, status: decision == "allow" ? "allowed" : "denied")
            return
        }
        do {
            struct Receipt: Decodable { let task_id, activity_id, approval_id, status: String }
            let receipt: Receipt = try await repository.write(sessionPath(sessionID, suffix: "/approvals/" + HTTPClient.segment(approval)),
                "POST", current.decisionFields(["decision": decision]))
            guard session == account else { return }
            guard receipt.task_id == task, receipt.activity_id == message.id, receipt.approval_id == approval,
                  ["allowed", "denied"].contains(receipt.status) else { throw SkiffError.invalidResponse }
            settleDecision(sessionID: sessionID, task: task, activity: message.id, status: receipt.status)
            requestSync(workspace: true, transfers: false, refreshProjects: true, sessionIDs: [sessionID])
        } catch SkiffError.expired {
            if let account { await expireSession(account) }
        } catch {
            guard session == account else { return }
            await refreshApproval(sessionID: sessionID, message: message)
            guard session == account else { return }
            switch error {
            case SkiffError.http(409, _), SkiffError.workspaceActionExpired:
                showLocalToast(zh: "申请状态已变更，请查看最新消息", en: "Request changed. Check the latest message.", resourceType: "message", resourceID: message.id)
            default: showLocalToast(zh: "未能确认申请，请检查连接", en: "Could not confirm. Check your connection.", resourceType: "message", resourceID: message.id)
            }
        }
    }

    func answerWorkspaceAction(sessionID: String, messageID: String, action: WorkspaceAction, choice: String) async -> String? {
        guard ["confirm", "cancel"].contains(choice), !workspaceActionsInFlight.contains(action.proposal_id) else { return nil }
        workspaceActionsInFlight.insert(action.proposal_id)
        defer { workspaceActionsInFlight.remove(action.proposal_id) }
        let expectedSession = session
        do {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let m = conversations[c].messages.firstIndex(where: {
                      $0.id == messageID && $0.pendingCard && $0.workspaceAction?.proposal_id == action.proposal_id
                  }) else {
                throw SkiffError.http(409, "conflict")
            }
            if preview {
                if choice == "confirm" {
                    switch action.action {
                    case "disable_device_agent":
                        guard let nIdx = workspace.nodes.firstIndex(where: { node in
                            node.registeredAgents.contains { $0.id == action.target_id || "\(node.node_id):\($0.engine)" == action.target_id }
                        }), let aIdx = workspace.nodes[nIdx].agents?.firstIndex(where: {
                            $0.id == action.target_id || "\(workspace.nodes[nIdx].node_id):\($0.engine)" == action.target_id
                        }), let agent = workspace.nodes[nIdx].agents?[aIdx] else {
                            markWorkspaceActionExpired(sessionID: sessionID, proposalID: action.proposal_id)
                            throw SkiffError.workspaceActionExpired
                        }
                        let nodeID = workspace.nodes[nIdx].id
                        let busyWorkers = workspace.workers.contains { $0.active && $0.node_id == nodeID && $0.engine == agent.engine }
                        if busyWorkers { throw SkiffError.http(409, "ACTIVE_WORKERS_EXIST") }
                        workspace.nodes[nIdx].agents?[aIdx].enabled = false
                        workspace.nodes[nIdx].agents?[aIdx].ready = false
                    case "delete_skill":
                        guard workspace.skills.contains(where: { $0.id == action.target_id }) else {
                            markWorkspaceActionExpired(sessionID: sessionID, proposalID: action.proposal_id)
                            throw SkiffError.workspaceActionExpired
                        }
                        workspace.skills.removeAll { $0.id == action.target_id }
                        workspace.skillContent.removeValue(forKey: action.target_id)
                        for idx in workspace.bots.indices {
                            workspace.bots[idx].skill_ids?.removeAll { $0 == action.target_id }
                        }
                        for key in Array(workspace.botDetails.keys) {
                            workspace.botDetails[key]?.skills.remove(action.target_id)
                        }
                    default: // update_skill
                        guard let sIdx = workspace.skills.firstIndex(where: { $0.id == action.target_id }) else {
                            markWorkspaceActionExpired(sessionID: sessionID, proposalID: action.proposal_id)
                            throw SkiffError.workspaceActionExpired
                        }
                        workspace.skills[sIdx].description = preferences.text("补充交付前检查步骤。", "Include pre-release checks.")
                    }
                }
                conversations[c].messages[m].card_status = choice == "confirm" ? "confirmed" : "canceled"
                recalculatePreviewAttention(sessionIndex: c)
                // Remove needs_you activity from tasks when this session no longer needs attention
                if !conversations[c].needs_you {
                    removeNeedsYouActivities(for: sessionID)
                }
                revision += 1
            } else {
                try await repository.answerWorkspaceAction(sessionID: sessionID, message: conversations[c].messages[m], proposalID: action.proposal_id, choice: choice)
                if let i = conversations.firstIndex(where: { $0.id == sessionID }),
                   let msgIdx = conversations[i].messages.firstIndex(where: { $0.id == messageID && $0.pendingCard }) {
                    conversations[i].messages[msgIdx].card_status = choice == "confirm" ? "confirmed" : "canceled"
                }
                try? await reload(refreshNodes: action.action == "disable_device_agent", refreshProjects: true, sessionIDs: [sessionID])
            }
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            if !preview {
                try? await reload(refreshNodes: action.action == "disable_device_agent", sessionIDs: [sessionID])
            }
            if case SkiffError.workspaceActionExpired = error {
                markWorkspaceActionExpired(sessionID: sessionID, proposalID: action.proposal_id)
            }
            return preferences.workspaceActionError(error)
        }
    }

    private func markWorkspaceActionExpired(sessionID: String, proposalID: String) {
        guard let c = conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        var changed = false
        for m in conversations[c].messages.indices where conversations[c].messages[m].workspaceAction?.proposal_id == proposalID {
            conversations[c].messages[m].card_status = "expired"
            changed = true
        }
        if changed {
            recalculatePreviewAttention(sessionIndex: c)
            if !conversations[c].needs_you { removeNeedsYouActivities(for: sessionID) }
            revision += 1
        }
    }

    private func recalculatePreviewAttention(sessionIndex c: Int) {
        let sessionID = conversations[c].id
        let itemIDs = Set(conversations[c].messages.compactMap(\.item_id))
        let waitingCollab = workspace.collaborations.contains { $0.origin_session_id == sessionID && $0.expectsReply && $0.status == "waiting_user" }
        conversations[c].needs_you = conversations[c].pendingCard != nil || waitingCollab || workspace.items.contains {
            ($0.session_id == sessionID || itemIDs.contains($0.id)) && ["needs-you", "blocked"].contains($0.status)
        }
    }

    private func removeNeedsYouActivities(for sessionID: String) {
        func prune(_ tasks: [ProjectTask]?) -> [ProjectTask]? {
            tasks?.map { task in
                var copy = task
                copy.activities.removeAll { $0.activity_type == "needs_you" && $0.session_id == sessionID }
                return copy
            }
        }
        workspace.tasks = prune(workspace.tasks)
        for i in workspace.projects.indices {
            workspace.projects[i].tasks = prune(workspace.projects[i].tasks)
        }
    }

    func showLocalToast(zh: String, en: String, resourceType: String, resourceID: String, durationMs: Int? = nil, error: Bool = false, informational: Bool = false) {
        applyOperationToast(OperationToast(
            kind: error ? "local.failed" : (informational ? "local.info" : "local.notice"), title: zh, title_en: en, message: "", message_en: "",
            resource_type: resourceType, resource_id: resourceID, resource_name: "",
            resolved_notification_id: nil, transfer_id: nil, duration_ms: durationMs ?? (error ? 4800 : 3300)
        ))
    }

    func refreshProjectTasks(_ id: String) async {
        guard !preview, let session, let before = workspace.projects.first(where: { $0.id == id }) else { return }
        if workspace.hasStructuredTasks(for: before) {
            await loadProjectNodeRelations(id)
            return
        }
        let cursor = workspace.cursor
        let requestRevision = revision
        do {
            let tasks = try await repository.projectActiveTasks(id)
            guard !Task.isCancelled, !busy, self.session == session, workspace.cursor == cursor, revision == requestRevision,
                  let index = workspace.projects.firstIndex(where: { $0.id == id }),
                  workspace.projects[index].active_tasks == before.active_tasks, before.active_tasks != tasks else { return }
            revision += 1
            workspace.projects[index].active_tasks = tasks
        } catch {
            // Keep the workspace projection available when the detail request fails.
        }
    }

    func createMember(description: String) async -> Bool {
        let value = description.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { error = SkiffError.invalidInput; return false }
        guard let ella = workspace.secretary, let account = workspace.account?.user_id,
              signedIn, !deletingBotIDs.contains(ella.id) else {
            error = SkiffError.ellaUnavailable
            return false
        }
        // The delegation must never reuse or overwrite Ella's existing draft.
        let id = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        let draft = NewChatDraft(accountID: account, botID: ella.id, draftSessionId: id, isDelegation: true)
        newChatDrafts[draft.storageKey] = draft
        navigationRequest = Destination(id: ella.id, conversation: id)
        return await send(bot: ella, conversation: id,
                          message: NewPaiDelegation.message(value, chinese: preferences.chinese),
                          dispatch: false, agent: nil)
    }
    #if DEBUG
    private var failNextPreviewAvatarSave = ProcessInfo.processInfo.arguments.contains("--preview-avatar-save-failure")
    #endif
    func saveBotProfile(_ bot: Bot, baseline: Bot) async -> Bool {
        let avatarChanged = bot.avatar != baseline.avatar
        let saved = await perform(onFailure: {
            self.showLocalToast(zh: avatarChanged ? "头像保存失败，请重试。" : "派派资料保存失败，请重试。",
                                en: avatarChanged ? "Could not save the avatar. Try again." : "Could not save Pai details. Try again.",
                                resourceType: "bot", resourceID: bot.id, error: true)
        }) {
            guard let current = workspace.bots.first(where: { $0.id == bot.id }),
                  bot.profileValidation == nil,
                  bot.avatar != SoftAvatarCatalog.ellaID || current.protected else { throw SkiffError.invalidInput }
            let fields = bot.profileChanges(from: baseline)
            guard !fields.isEmpty else { return }
            if preview {
                #if DEBUG
                if avatarChanged && failNextPreviewAvatarSave {
                    failNextPreviewAvatarSave = false
                    throw SkiffError.invalidInput
                }
                #endif
                var next = bot
                next.absorbProfile(current, baseline: baseline)
                workspace.bots.upsert(next)
            } else {
                try await repository.change(path("bots", bot.id), "PATCH", fields)
            }
            try await reload()
        }
        if saved, !bot.profileChanges(from: baseline).isEmpty {
            showLocalToast(zh: avatarChanged ? "派派头像已更新" : "派派资料已更新",
                           en: avatarChanged ? "Pai avatar updated" : "Pai details updated",
                           resourceType: "bot", resourceID: bot.id)
        }
        return saved
    }
    func setBotSkill(botID: String, skillID: String, mounted: Bool) async -> Bool {
        await setBotSkills(botID: botID, adding: mounted ? [skillID] : [], removing: mounted ? [] : [skillID])
    }
    func setBotSkills(botID: String, adding: Set<String>, removing: Set<String>) async -> Bool {
        let saved = await perform(onFailure: {
            self.showLocalToast(zh: "派派技能保存失败，请重试。", en: "Could not save Pai skills. Try again.",
                                resourceType: "bot", resourceID: botID, error: true)
        }) {
            guard workspace.bots.contains(where: { $0.id == botID }),
                  adding.isDisjoint(with: removing),
                  adding.union(removing).isSubset(of: Set(workspace.skills.map(\.id))) else { throw SkiffError.invalidInput }
            let current = workspace.botDetails[botID]?.skills ?? []
            let additions = adding.subtracting(current)
            let removals = removing.intersection(current)
            guard !additions.isEmpty || !removals.isEmpty else { return }
            if preview {
                workspace.botDetails[botID, default: .init()].skills = current.union(additions).subtracting(removals)
            } else {
                let base = try path("bots", botID) + "/skills"
                do {
                    for id in additions.sorted() { try await repository.change(base, "POST", ["skill_id": id]) }
                    for id in removals.sorted() { try await repository.change(base + "/" + HTTPClient.segment(id), "DELETE") }
                } catch {
                    // The mount API is per skill; reload any changes that succeeded
                    // before exposing the failure and keeping the sheet open.
                    try? await reload()
                    throw error
                }
            }
            try await reload()
        }
        if saved, !adding.isEmpty || !removing.isEmpty {
            showLocalToast(zh: "派派技能已更新", en: "Pai skills updated", resourceType: "bot", resourceID: botID)
        }
        return saved
    }
    func updateItem(_ item: Item, status: String, decision: String = "", cancel: Bool = false, messageID: String? = nil) async -> Bool {
        await perform {
            if preview {
                if cancel { workspace.items.removeAll { $0.id == item.id } }
                else { var next = item; next.status = status; next.decision = decision; workspace.items.upsert(next) }
                if let sessionID = item.session_id, let index = conversations.firstIndex(where: { $0.id == sessionID }) {
                    conversations[index].needs_you = workspace.items.contains { $0.session_id == sessionID && $0.status == "needs-you" }
                }
            } else {
                var fields: [String: Any] = ["status": status, "decision": decision]
                if !cancel, ["needs-you", "blocked"].contains(item.status) {
                    let matches = conversations.flatMap(\.messages).filter {
                        $0.item_id == item.id && $0.settledCardStatus == nil && (messageID == nil || $0.id == messageID)
                    }
                    guard matches.count == 1, let card = matches.first else { throw SkiffError.invalidInput }
                    fields = try card.decisionFields(fields)
                }
                try await repository.change(path("items", item.id), cancel ? "DELETE" : "PATCH", cancel ? nil : fields)
            }
            try await reload()
        }
    }
    @Published private(set) var pendingNotificationActions: Set<String> = []
    @Published private(set) var deletingBotIDs: Set<String> = []
    @Published private(set) var operationToasts: [OperationToast] = []
    @Published var showsNotificationCenter = false
    private var notificationRevision = 0
    private var deletedBotIDs: Set<String> = []
    private var toastTask: Task<Void, Never>?
    var pendingNotifications: [UserNotification] {
        workspace.notifications.filter(\.pending).sorted { ($0.updated_at, $0.id) > ($1.updated_at, $1.id) }
    }
    var currentOperationToast: OperationToast? { operationToasts.first }
    var hasPendingNotifications: Bool { !pendingNotifications.isEmpty }

    private func applyNotification(_ notice: UserNotification) {
        notificationRevision += 1; revision += 1
        pendingNotificationActions.remove(notice.id)
        if notice.pending { workspace.notifications.upsert(notice) }
        else { workspace.notifications.removeAll { $0.id == notice.id } }
        if notice.resource_type == "bot" {
            deletingBotIDs.remove(notice.resource_id)
            if let index = workspace.bots.firstIndex(where: { $0.id == notice.resource_id }) {
                workspace.bots[index].deleting_at = nil
            }
        }
    }
    func applyNotificationEvent(_ event: WorkspaceEvent) {
        switch event.type {
        case "notification.created", "notification.updated":
            if let notice = event.payload.notification { applyNotification(notice) }
        case "toast":
            if let toast = event.payload.toast { applyOperationToast(toast) }
        case "bot.deleted":
            notificationRevision += 1; revision += 1
            deletingBotIDs.remove(event.resource_id)
            removeBots([event.resource_id])
        default: break
        }
    }
    private func applyOperationToast(_ toast: OperationToast) {
        notificationRevision += 1; revision += 1
        if let id = toast.resolved_notification_id {
            workspace.notifications.removeAll { $0.id == id }
            pendingNotificationActions.remove(id)
        }
        if toast.kind == "bot.delete" {
            deletingBotIDs.remove(toast.resource_id)
            removeBots([toast.resource_id])
        }
        if let id = toast.completedTransferID, !transfers.claimCompletionToast(id) { return }
        guard !operationToasts.contains(toast) else { return }
        if operationToasts.count < 4 { operationToasts.append(toast) }
        else { operationToasts[operationToasts.count - 1] = toast }
        startOperationToastTimer()
    }

    func dismissOperationToast() {
        guard !operationToasts.isEmpty else { return }
        toastTask?.cancel()
        toastTask = nil
        operationToasts.removeFirst()
        startOperationToastTimer()
    }

    private func startOperationToastTimer() {
        guard !operationToasts.isEmpty else { return }
        guard toastTask == nil else { return }
        toastTask = Task { [weak self] in
            while !Task.isCancelled {
                let duration = self?.operationToasts.first?.displayDurationMs ?? 2800
                do { try await Task.sleep(for: .milliseconds(duration)) } catch { return }
                guard let self else { return }
                if !self.operationToasts.isEmpty { self.operationToasts.removeFirst() }
                if self.operationToasts.isEmpty { self.toastTask = nil; return }
            }
        }
    }
    func refreshNotifications() async {
        guard !preview, signedIn else { return }
        let identity = session
        let version = notificationRevision
        do {
            let page = try await repository.pendingNotifications()
            guard session == identity, notificationRevision == version else { return }
            workspace.notifications = page.notifications
        } catch SkiffError.expired {
            if let identity { await expireSession(identity) }
        } catch { /* Keep the snapshot during transient network failures. */ }
    }
    func retryNotification(_ notice: UserNotification) async {
        guard pendingNotifications.contains(where: { $0.id == notice.id && $0.canRetry }),
              !pendingNotificationActions.contains(notice.id), !busy else { return }
        pendingNotificationActions.insert(notice.id)
        if notice.resource_type == "bot" { deletingBotIDs.insert(notice.resource_id) }
        let accepted = await perform {
            if preview {
                if notice.kind == "bot.delete", let bot = workspace.bots.first(where: { $0.id == notice.resource_id }) {
                    if conversations.contains(where: { $0.botID == bot.id && $0.activeWorkers }) {
                        var failed = notice; failed.attempts += 1; failed.updated_at = Conversation.now()
                        applyNotification(failed)
                    } else { completePreviewDeletion(bot, resolving: notice.id) }
                } else {
                    var resolved = notice; resolved.status = "resolved"; applyNotification(resolved)
                }
            } else { try await repository.retryNotification(notice.id) }
        }
        if !accepted {
            pendingNotificationActions.remove(notice.id)
            if notice.resource_type == "bot" { deletingBotIDs.remove(notice.resource_id) }
        }
    }
    func dismissNotification(_ notice: UserNotification) async {
        guard pendingNotifications.contains(where: { $0.id == notice.id }),
              !pendingNotificationActions.contains(notice.id), !busy else { return }
        pendingNotificationActions.insert(notice.id)
        _ = await perform {
            if preview {
                var dismissed = notice; dismissed.status = "dismissed"; applyNotification(dismissed)
            } else { applyNotification(try await repository.dismissNotification(notice.id)) }
        }
        pendingNotificationActions.remove(notice.id)
    }
    func deleteBot(_ bot: Bot) async -> Bool {
        guard !deletingBotIDs.contains(bot.id) else { return false }
        let accepted = await perform {
            guard let current = workspace.bots.first(where: { $0.id == bot.id }) else { throw SkiffError.invalidInput }
            guard !current.protected else { throw SkiffError.http(403, "SECRETARY_PROTECTED") }
            deletingBotIDs.insert(bot.id)
            if preview {
                if conversations.contains(where: { $0.botID == bot.id && $0.activeWorkers }) {
                    var notice = UserNotification.preview(resourceID: bot.id, name: bot.name)
                    notice.id = UUID().uuidString
                    if let existing = pendingNotifications.first(where: { $0.resource_id == bot.id }) {
                        notice.id = existing.id; notice.attempts = existing.attempts + 1
                    }
                    applyNotification(notice)
                } else {
                    completePreviewDeletion(bot, resolving: pendingNotifications.first(where: { $0.resource_id == bot.id })?.id)
                }
            } else {
                try await repository.deleteBotAsync(bot.id)
            }
        }
        if !accepted { deletingBotIDs.remove(bot.id) }
        else {
            for draft in newChatDrafts.values.filter({ $0.botID == bot.id }) { discardNewChat(draft.draftSessionId) }
        }
        return accepted
    }
    private func completePreviewDeletion(_ bot: Bot, resolving notificationID: String?) {
        for i in workspace.projects.indices {
            workspace.projects[i].bot_ids.removeAll { $0 == bot.id }
            workspace.projects[i].members?.removeAll { $0.bot_id == bot.id }
        }
        for i in workspace.groups.indices {
            workspace.groups[i].members?.removeAll { $0.bot_id == bot.id }
            workspace.groups[i].direct_bot_ids?.removeAll { $0 == bot.id }
        }
        applyOperationToast(.init(kind: "bot.delete", title: "已删除「\(bot.name)」", title_en: "Deleted \(bot.name)",
                                  message: "派派及其附件已清理。", message_en: "The Pai and its attachments have been removed.",
                                  resource_type: "bot", resource_id: bot.id, resource_name: bot.name, resolved_notification_id: notificationID))
        syncPreviewRelations()
    }
    private func removeBots(_ ids: Set<String>) {
        for draft in newChatDrafts.values.filter({ ids.contains($0.botID) }) {
            discardNewChat(draft.draftSessionId)
        }
        deletedBotIDs.formUnion(ids)
        workspace.bots.removeAll { ids.contains($0.id) }
        for id in ids { workspace.botDetails.removeValue(forKey: id) }
        for c in conversations where ids.contains(c.botID) {
            clearDrafts(sessionID: c.id)
            clearMemorySaveHint(for: c.id)
        }
        conversations.removeAll { ids.contains($0.botID) }
        if let activeConversation, chatConversation(activeConversation) == nil { self.activeConversation = nil; conversationOwner = nil }
        workspace.workers.removeAll { ids.contains($0.bot_id) }
        workspace.schedules.removeAll { ids.contains($0.executor_bot_id) }
        for i in workspace.schedules.indices {
            if let creator = workspace.schedules[i].creator_bot_id, ids.contains(creator) {
                workspace.schedules[i].creator_bot_id = nil
            }
        }
    }
    private var previewProjectSequence = 2
    private var previewGroupSequence = 1
    func createProject(name: String, description: String, context: String = "", groupID: String? = nil, relations: [MemberRelation] = []) async -> Bool {
        await perform {
            guard !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw SkiffError.invalidInput }
            if preview {
                previewProjectSequence += 1
                workspace.projects.append(.init(name: name, description: description, group_id: groupID, bot_ids: relations.map(\.bot_id), code: String(format: "P-%03d", previewProjectSequence), context_note: context, created_at: Conversation.now(), members: relations))
            } else {
                var fields: [String: Any] = ["name": name, "description": description, "context_note": context, "member_relations": relations.map(\.fields)]
                if let groupID { fields["group_id"] = groupID }
                let _: Project = try await repository.write(path("projects"), "POST", fields)
            }
            try await reload()
        }
    }
    func createGroup(name: String, description: String, projects: [String], context: String = "", relations: [MemberRelation] = []) async -> Bool {
        await perform {
            guard !projects.isEmpty || !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw SkiffError.invalidInput }
            guard projects.allSatisfy({ id in workspace.projects.contains { $0.id == id && $0.group_id == nil } }) else { throw SkiffError.invalidInput }
            if preview {
                previewGroupSequence += 1
                let group = GroupRecord(name: name.isEmpty ? workspace.projects.filter { projects.contains($0.id) }.map(\.name).joined(separator: " / ") : name, description: description, project_ids: projects, code: String(format: "PG-%03d", previewGroupSequence), context_note: context, created_at: Conversation.now(), direct_bot_ids: relations.map(\.bot_id), members: relations)
                workspace.groups.append(group)
                for i in workspace.projects.indices where projects.contains(workspace.projects[i].id) { workspace.projects[i].group_id = group.id }
            } else {
                let _: GroupRecord = try await repository.write(path("project-groups"), "POST", ["name": name, "description": description, "context_note": context, "project_ids": projects, "member_relations": relations.map(\.fields)])
            }
            try await reload()
        }
    }
    // Actual confirmation is always performed by the session endpoint.
    func answerRelation(sessionID: String, proposal: RelationProposal, choice: String, messageID: String? = nil) async -> Bool {
        await perform {
            guard let i = conversations.firstIndex(where: { $0.id == sessionID }),
                  let message = conversations[i].pendingStandardCards.first(where: {
                      $0.question_card?.relation?.proposal_id == proposal.proposal_id && (messageID == nil || messageID == $0.id)
                  }) else { throw SkiffError.http(409, "STALE_RELATION") }
            if preview {
                let member = conversations[i].bot_id
                let relation = MemberRelation(bot_id: member, relation_description: proposal.relation_description)
                if choice == "link_existing", let p = workspace.projects.firstIndex(where: { $0.code == proposal.code }) {
                    var relations = workspace.projects[p].members ?? []; relations.upsert(relation)
                    workspace.projects[p].members = relations; workspace.projects[p].bot_ids = relations.map(\.bot_id)
                } else if choice == "unlink", let p = workspace.projects.firstIndex(where: { $0.code == proposal.code }) {
                    workspace.projects[p].members?.removeAll { $0.bot_id == member }; workspace.projects[p].bot_ids.removeAll { $0 == member }
                } else if choice == "create_and_link" {
                    previewProjectSequence += 1
                    workspace.projects.append(.init(name: proposal.name ?? "", description: proposal.description ?? "", bot_ids: [member], code: String(format: "P-%03d", previewProjectSequence), context_note: proposal.context_note, created_at: Conversation.now(), members: [relation]))
                } else if choice != "skip", let g = workspace.groups.firstIndex(where: { $0.code == proposal.code }) {
                    var relations = workspace.groups[g].members?.filter { $0.direct != false } ?? []
                    if choice == "unlink" { relations.removeAll { $0.bot_id == member } } else { relations.upsert(relation) }
                    workspace.groups[g].members = relations; workspace.groups[g].direct_bot_ids = relations.map(\.bot_id)
                }
                if let card = conversations[i].messages.firstIndex(where: { $0.id == message.id }) { conversations[i].messages[card].card_status = choice == "skip" ? "canceled" : "confirmed" }
                conversations[i].needs_you = conversations[i].pendingCard != nil || workspace.items.contains { $0.session_id == sessionID && $0.status == "needs-you" }
                conversations[i].receive(choice == "skip" ? preferences.text("已取消", "Canceled") : preferences.text("已确认", "Confirmed"), isVisible: activeConversation == sessionID)
            } else {
                do { try await repository.change(sessionPath(sessionID, suffix: "/project-relation"), "POST", message.decisionFields(["proposal_id": proposal.proposal_id, "choice": choice])) }
                catch { try? await reload(); throw error }
            }
            try await reload()
        }
    }
    func answerGroupQuestion(sessionID: String, name: String = "", description: String = "", projects: [String] = [], confirm: Bool = true, messageID: String? = nil) async -> Bool {
        await perform {
            guard !preview, let c = conversations.first(where: { $0.id == sessionID }),
                  let message = c.pendingStandardCards.first(where: { $0.question_card?.kind == "group-bootstrap" && (messageID == nil || $0.id == messageID) }) else { throw SkiffError.invalidInput }
            do { try await repository.change(sessionPath(sessionID, suffix: "/group-question"), "POST", message.decisionFields(["confirm": confirm, "name": name, "description": description, "project_ids": projects])) }
            catch { try? await reload(); throw error }
            try await reload()
        }
    }
    func cancelCollaboration(_ collaboration: BotCollaboration) async {
        await perform {
            if preview {
                if let index = workspace.collaborations.firstIndex(where: { $0.id == collaboration.id }) {
                    workspace.collaborations[index].status = "canceled"
                }
            } else {
                try await repository.change(path("collaborations", collaboration.id) + "/cancel", "POST", [:])
                try await reload()
            }
        }
    }
    func cancelWorker(workerID: String) async -> Bool {
        var committed = false
        let success = await perform {
            let worker = workspace.workers.first { $0.id == workerID }
            let active = worker?.active ?? conversations.contains { conversation in
                (conversation.workers ?? []).contains { $0.id == workerID && $0.active } ||
                    conversation.messages.contains { message in
                        (message.workers ?? []).contains { $0.id == workerID && $0.active } ||
                            (message.pendingCard && message.workerDecision?.worker_id == workerID)
                    }
            }
            guard active else { throw SkiffError.invalidInput }
            if !preview {
                do { try await repository.cancelWorker(workerID: workerID) }
                catch { try? await reload(); throw error }
            }
            committed = true
            // The cancellation is committed. Close the matching decision and
            // status cards even if the follow-up snapshot is temporarily unavailable.
            applyWorkerCancellation(workerID: workerID, sessionID: worker?.session_id)
            try await reload()
        }
        return success || committed
    }

    private func applyWorkerCancellation(workerID: String, sessionID: String?) {
        let canceled = SessionWorker(id: workerID, status: "canceled", summary: nil, error: nil, updated_at: Conversation.now())
        if let w = workspace.workers.firstIndex(where: { $0.id == workerID }) {
            workspace.workers[w].status = canceled.status
            workspace.workers[w].log_summary = preferences.text("用户取消任务", "Cancelled by user")
        }
        for i in conversations.indices {
            var conversation = conversations[i]
            let affected = conversation.id == sessionID ||
                (conversation.worker_ids ?? []).contains(workerID) ||
                (conversation.workers ?? []).contains { $0.id == workerID } ||
                conversation.messages.contains { message in
                    (message.worker_ids ?? []).contains(workerID) ||
                        (message.workers ?? []).contains { $0.id == workerID } ||
                        message.workerDecision?.worker_id == workerID
                }
            guard affected else { continue }
            var workers = conversation.workers ?? []
            workers.upsert(canceled)
            conversation.workers = workers
            for m in conversation.messages.indices {
                if (conversation.messages[m].worker_ids ?? []).contains(workerID) ||
                    (conversation.messages[m].workers ?? []).contains(where: { $0.id == workerID }) {
                    var messageWorkers = conversation.messages[m].workers ?? []
                    messageWorkers.upsert(canceled)
                    conversation.messages[m].workers = messageWorkers
                }
                if conversation.messages[m].workerDecision?.worker_id == workerID, conversation.messages[m].pendingCard {
                    conversation.messages[m].card_status = "canceled"
                }
            }
            let otherWorkers = workspace.workers.filter { $0.session_id == conversation.id }
            let waiting = (conversation.workers ?? []).contains { $0.status == "waiting_user" } ||
                conversation.messages.contains { ($0.workers ?? []).contains { $0.status == "waiting_user" } } ||
                otherWorkers.contains { $0.status == "waiting_user" }
            let itemIDs = Set(conversation.messages.compactMap(\.item_id))
            conversation.needs_you = conversation.pendingCard != nil || waiting || workspace.items.contains {
                ($0.session_id == conversation.id || itemIDs.contains($0.id)) && ["needs-you", "blocked"].contains($0.status)
            }
            conversation.status = conversation.executingWorkers || otherWorkers.contains { ["queued", "running"].contains($0.status) } ? "running" : "idle"
            conversation.updated_at = canceled.updated_at
            conversations[i] = conversation
        }
    }

    func answerWorkerDecision(sessionID: String, messageID: String, decision: WorkerDecision, optionID: String, customInput: String = "") async -> Bool {
        await perform {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let message = conversations[c].pendingWorkerDecisions.first(where: { $0.id == messageID }),
                  let current = message.workerDecision,
                  current == decision else { throw SkiffError.http(409, "WORKER_DECISION_EXPIRED") }
            guard let chosen = current.optionsIncludingCancellation(cancelLabel: preferences.text("取消任务", "Cancel task"))
                .first(where: { $0.id == optionID }) else { throw SkiffError.invalidInput }
            var fields = ["worker_id": current.worker_id, "question_id": current.question_id, "option_id": optionID]
            let input = current.allow_custom_input == true ? customInput.trimmingCharacters(in: .whitespacesAndNewlines) : ""
            if !input.isEmpty { fields["custom_input"] = input }
            if !preview {
                do { try await repository.change(sessionPath(sessionID, suffix: "/worker-decision"), "POST", message.decisionFields(fields)) }
                catch { try? await reload(); throw error }
                // Disable the submitted card immediately, even if the post-success refresh fails.
                if let i = conversations.firstIndex(where: { $0.id == sessionID }),
                   let m = conversations[i].messages.firstIndex(where: { $0.id == messageID && $0.pendingCard }) {
                    conversations[i].messages[m].card_status = chosen.isCancellation ? "canceled" : "confirmed"
                }
            } else {
                // Offline preview acknowledges the choice only; it never runs a task.
                let status = chosen.isCancellation ? "canceled" : "succeeded"
                let result = SessionWorker(id: current.worker_id, status: status,
                                           summary: input.isEmpty ? nil : input, error: nil, updated_at: Conversation.now())
                if let m = conversations[c].messages.firstIndex(where: { $0.id == messageID }) {
                    conversations[c].messages[m].card_status = status == "canceled" ? "canceled" : "confirmed"
                }
                conversations[c].workers?.upsert(result)
                for m in conversations[c].messages.indices where conversations[c].messages[m].workers?.contains(where: { $0.id == result.id }) == true {
                    conversations[c].messages[m].workers?.upsert(result)
                }
                if let w = workspace.workers.firstIndex(where: { $0.id == result.id }) {
                    workspace.workers[w].status = result.status
                    workspace.workers[w].log_summary = result.summary ?? ""
                }
                conversations[c].needs_you = conversations[c].pendingCard != nil || workspace.items.contains { $0.session_id == sessionID && $0.status == "needs-you" }
            }
            try await reload()
        }
    }
    private func syncPreviewRelations() {
        for i in workspace.groups.indices {
            let id = workspace.groups[i].id
            let children = workspace.projects.filter { $0.group_id == id }
            var all = workspace.groups[i].members?.filter { $0.direct != false } ?? []
            let direct = all.map(\.bot_id)
            for child in children {
                for var member in child.members ?? [] where !all.contains(where: { $0.id == member.id }) {
                    member.direct = false; member.relation_description = ""; all.append(member)
                }
            }
            workspace.groups[i].members = all; workspace.groups[i].direct_bot_ids = direct
            workspace.groups[i].bot_ids = all.map(\.bot_id); workspace.groups[i].project_ids = children.map(\.id)
        }
        for i in workspace.bots.indices {
            let id = workspace.bots[i].id
            var links: [ProjectRelation] = []
            for p in workspace.projects {
                if let relation = p.members?.first(where: { $0.bot_id == id }) {
                    links.append(.init(entity_id: p.id, kind: "project", project_id: p.id, code: p.code ?? "", name: p.name, relation_description: relation.relation_description))
                }
            }
            for g in workspace.groups {
                if let relation = g.members?.first(where: { $0.bot_id == id && $0.direct != false }) {
                    links.append(.init(entity_id: g.id, kind: "project_group", group_id: g.id, code: g.code ?? "", name: g.name, relation_description: relation.relation_description))
                }
            }
            workspace.bots[i].project_relations = links
        }
    }
    func confirmExecution(sessionID: String, nodeID: String? = nil, authorizedDirectory: String? = nil, confirm: Bool = true, messageID: String? = nil) async -> Bool {
        await perform {
            guard let conversation = conversations.first(where: { $0.id == sessionID }),
                  let pendingMessage = conversation.pendingStandardCards.first(where: { $0.execution_route != nil && (messageID == nil || $0.id == messageID) }) else { throw SkiffError.invalidInput }
            if confirm, let nodeID, !workspace.nodes.contains(where: { $0.id == nodeID && $0.supportsAgents }) { throw SkiffError.invalidInput }
            var fields: [String: Any] = ["confirm": confirm]
            if let nodeID { fields["node_id"] = nodeID }
            if let authorizedDirectory, !authorizedDirectory.isEmpty { fields["local_path"] = authorizedDirectory }
            if !preview {
                do { try await repository.change(sessionPath(sessionID, suffix: "/execution"), "POST", pendingMessage.decisionFields(fields)) }
                catch SkiffError.executionRoute(let route) {
                    // Only a persisted replacement message owns the next activity ID.
                    try? await reload(sessionIDs: [sessionID])
                    throw SkiffError.executionRoute(route)
                } catch { try? await reload(); throw error }
            } else if let bot = workspace.bots.first(where: { $0.id == conversation.bot_id }),
                      let index = conversations.firstIndex(where: { $0.id == sessionID }) {
                if !confirm {
                    if let i = conversations[index].messages.firstIndex(where: { $0.id == pendingMessage.id }) { conversations[index].messages[i].card_status = "canceled" }
                    conversations[index].needs_you = conversations[index].pendingCard != nil || workspace.items.contains { $0.session_id == sessionID && $0.status == "needs-you" }
                    return
                }
                let route = previewRoute(bot: bot, nodeID: nodeID)
                if route.status != "ready" {
                    appendPreviewRoute(route, to: index)
                    throw SkiffError.executionRoute(route)
                }
                guard let node = route.node_id, let engine = route.engine else { throw SkiffError.invalidInput }
                let request = conversation.messages.prefix { $0.id != pendingMessage.id }.last(where: \.user)?.content ?? ""
                let worker = Worker(id: UUID().uuidString, bot_id: bot.id, task: request, status: "queued", node_id: node, engine: engine, log_summary: "", session_id: sessionID, model: route.model, thinking: route.thinking)
                workspace.workers.append(worker)
                if let i = conversations[index].messages.firstIndex(where: { $0.id == pendingMessage.id }) { conversations[index].messages[i].card_status = "confirmed" }
                let progress = SessionWorker(id: worker.id, status: "queued", summary: nil, error: nil, updated_at: Conversation.now())
                var workerMessage = ChatMessage(user: false, content: "")
                workerMessage.created_at = Conversation.now()
                workerMessage.worker_ids = [worker.id]
                workerMessage.workers = [progress]
                let workerMessageID = workerMessage.id
                conversations[index].receive(workerMessage, preview: String(worker.task.prefix(160)), isVisible: activeConversation == sessionID)
                conversations[index].worker_ids = (conversations[index].worker_ids ?? []) + [worker.id]
                conversations[index].workers = (conversations[index].workers ?? []) + [progress]
                conversations[index].status = "running"
                conversations[index].needs_you = conversations[index].pendingCard != nil || workspace.items.contains { $0.session_id == sessionID && $0.status == "needs-you" }
                Task { [weak self] in
                    try? await Task.sleep(for: .milliseconds(100))
                    guard let self, self.preview,
                          let queued = self.workspace.workers.firstIndex(where: { $0.id == worker.id && $0.status == "queued" }),
                          let sessionIndex = self.conversations.firstIndex(where: { $0.id == sessionID }),
                          let messageIndex = self.conversations[sessionIndex].messages.firstIndex(where: { $0.id == workerMessageID }) else { return }
                    var active = progress
                    active.status = "running"
                    self.workspace.workers[queued].status = active.status
                    self.conversations[sessionIndex].workers = self.conversations[sessionIndex].workers?.map { $0.id == worker.id ? active : $0 }
                    self.conversations[sessionIndex].messages[messageIndex].workers = [active]
                    try? await Task.sleep(for: .milliseconds(1900))
                    guard self.preview,
                          let w = self.workspace.workers.firstIndex(where: { $0.id == worker.id && $0.active }),
                          let c = self.conversations.firstIndex(where: { $0.id == sessionID }) else { return }
                    self.workspace.workers[w].status = "succeeded"
                    self.workspace.workers[w].log_summary = self.preferences.text("演示任务完成", "Demo task completed")
                    if let b = self.workspace.bots.firstIndex(where: { $0.id == bot.id }) {
                        self.workspace.bots[b].last_node_id = node
                        self.workspace.bots[b].last_engine = engine
                    }
                    let terminal = SessionWorker(id: worker.id, status: "succeeded", summary: self.workspace.workers[w].log_summary, error: nil, updated_at: Conversation.now())
                    self.conversations[c].workers = self.conversations[c].workers?.map { $0.id == worker.id ? terminal : $0 }
                    if let m = self.conversations[c].messages.firstIndex(where: { $0.id == workerMessageID }) { self.conversations[c].messages[m].workers = [terminal] }
                    self.conversations[c].status = self.conversations[c].executingWorkers ? "running" : "idle"
                    if self.activeConversation != sessionID { self.conversations[c].has_unread = true; self.conversations[c].unread_count += 1 }
                }
            }
            try await reload()
        }
    }
    func saveGroup(_ group: GroupRecord, baseline: GroupRecord? = nil) async -> Bool {
        await perform {
            guard let old = workspace.groups.first(where: { $0.id == group.id }) else { throw SkiffError.invalidInput }
            let relations = group.members?.filter { $0.direct != false } ?? []
            if preview { workspace.groups.upsert(group) }
            else {
                let original = baseline ?? old
                let removed = Set(original.direct_bot_ids ?? []).subtracting(relations.map(\.bot_id))
                let changed = relations.filter { relation in
                    !((original.members ?? []).contains { $0.bot_id == relation.bot_id && $0.direct != false && $0.relation_description == relation.relation_description })
                }
                var fields: [String: Any] = ["member_relations": changed.map(\.fields), "unlink_bot_ids": Array(removed)]
                if original.name != group.name { fields["name"] = group.name }
                if original.description != group.description { fields["description"] = group.description }
                if original.context_note != group.context_note { fields["context_note"] = group.context_note ?? "" }
                try await repository.change(path("project-groups", group.id), "PATCH", fields)
            }
            try await reload()
        }
    }
    func dissolveGroup(_ group: GroupRecord) async -> Bool {
        await perform {
            if preview {
                workspace.groups.removeAll { $0.id == group.id }
                for i in workspace.projects.indices where workspace.projects[i].group_id == group.id { workspace.projects[i].group_id = nil }
            } else { try await repository.change(path("project-groups", group.id), "DELETE") }
            try await reload()
        }
    }
    func saveProject(_ project: Project, baseline: Project? = nil) async -> Bool {
        await perform {
            guard let old = workspace.projects.first(where: { $0.id == project.id }) else { throw SkiffError.invalidInput }
            let relations = project.members ?? []
            if preview {
                var updated = project; updated.bot_ids = relations.map(\.bot_id)
                updated.active_tasks = old.active_tasks
                updated.tasks = old.tasks
                updated.activities = old.activities
                updated.node_relations = old.node_relations
                workspace.projects.upsert(updated)
            } else {
                let original = baseline ?? old
                let removed = Set(original.bot_ids).subtracting(relations.map(\.bot_id))
                let changed = relations.filter { relation in
                    !((original.members ?? []).contains { $0.bot_id == relation.bot_id && $0.relation_description == relation.relation_description })
                }
                var fields: [String: Any] = ["member_relations": changed.map(\.fields), "unlink_bot_ids": Array(removed)]
                if original.name != project.name { fields["name"] = project.name }
                if original.description != project.description { fields["description"] = project.description }
                if original.context_note != project.context_note { fields["context_note"] = project.context_note ?? "" }
                if original.group_id != project.group_id { fields["group_id"] = (project.group_id as Any?) ?? NSNull() }
                try await repository.change(path("projects", project.id), "PATCH", fields)
            }
            try await reload()
        }
    }
    func deleteProject(_ project: Project) async -> Bool {
        await perform {
            if preview {
                guard workspace.activeTasks(for: workspace.projects.first { $0.id == project.id } ?? project).isEmpty else {
                    throw SkiffError.http(409, "PROJECT_HAS_ACTIVE_TASKS")
                }
                var next = workspace
                next.projects.removeAll { $0.id == project.id }
                next.tasks?.removeAll { $0.project_id == project.id }
                next.activities?.removeAll { $0.project_id == project.id }
                next.projectTaskHistory.removeValue(forKey: project.id)
                workspace = next
                projectHistoryRevision += 1
            } else { try await repository.change(path("projects", project.id), "DELETE") }
            try await reload()
        }
    }
    func nodeDeletionProtection(_ nodeID: String) -> NodeDeletionProtection? {
        if nodeID == "cloud" { return .cloud }
        guard let node = workspace.nodes.first(where: { $0.id == nodeID }) else { return .missing }
        if node.isBrowser { return .browser }
        if workspace.workers.contains(where: { $0.node_id == nodeID && $0.active }) ||
            transfers.records.contains(where: { ($0.source_node_id == nodeID || $0.target_node_id == nodeID) && !["completed", "failed"].contains($0.status) }) {
            return .busy
        }
        return nil
    }
    func deleteNode(_ node: Node) async -> Bool {
        await perform {
            if let protection = nodeDeletionProtection(node.id) { throw SkiffError.nodeDeletionProtected(protection) }
            if preview {
                workspace.nodes.removeAll { $0.id == node.id }
                workspace.workers.removeAll { $0.node_id == node.id }
                if workspace.defaultUploadNodeID == node.id { workspace.defaultUploadNodeID = DeviceFileRef.cloud }
            } else {
                try await DeviceAPI(repository: repository).delete(nodeID: node.id)
            }
            if node.id == localNodeID { deviceRemoved = true; transfers.stopConnection() }
            try await reload(refreshNodes: true, refreshProfile: true)
        }
    }
    func renameNode(nodeID: String, alias: String) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }) else {
                throw SkiffError.http(404, "device not found")
            }
            guard !workspace.nodes[index].isBrowser else { throw SkiffError.invalidInput }
            let value = try Node.normalizedAlias(alias)
            if preview {
                workspace.nodes[index].alias = value
            } else {
                try await repository.change(path("nodes", nodeID), "PATCH", ["alias": value])
            }
            try await reload(refreshNodes: true)
        }
    }
    func setDefaultWorker(nodeID: String, engine: String?) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }), workspace.nodes[index].supportsAgents else { throw SkiffError.invalidInput }
            let value = engine.flatMap { $0.isEmpty ? nil : $0 }
            guard value == nil || workspace.nodes[index].defaultWorkerCandidates.contains(where: { $0.engine == value }) else { throw SkiffError.invalidInput }
            if preview { workspace.nodes[index].default_worker_engine = value }
            else { try await repository.change(path("nodes", nodeID), "PATCH", ["default_worker_engine": (value as Any?) ?? NSNull()]) }
            try await reload()
        }
    }
    func probeAgents(nodeID: String) async -> Bool {
        await perform {
            guard let node = workspace.nodes.first(where: { $0.id == nodeID }),
                  node.canManageExternalAgents, node.online else { throw SkiffError.invalidInput }
            let account = workspace.account?.user_id
            let probes: [AgentProbe]
            if preview {
                probes = AgentProbe.supportedEngines.map {
                    node.probe($0) ?? .preview($0, found: false, available: false)
                }
            } else {
                probes = try await repository.probeAgents(nodeID: nodeID)
            }
            guard workspace.account?.user_id == account else { throw CancellationError() }
            @MainActor func applyProbes() {
                guard workspace.account?.user_id == account,
                      let index = workspace.nodes.firstIndex(where: { $0.id == nodeID && $0.created_at == node.created_at }) else { return }
                workspace.nodes[index].agent_probes = probes
            }
            // Keep the explicit scan result visible even if the subsequent snapshot is stale or fails.
            applyProbes()
            defer { applyProbes() }
            try await reload(refreshNodes: true)
        }
    }
    func setAgentEnabled(nodeID: String, engine: String, enabled: Bool) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
                  workspace.nodes[index].canSetExternalAgent(engine, enabled: enabled) else { throw SkiffError.invalidInput }
            let existing = workspace.nodes[index].externalAgent(engine)
            if preview {
                var agent = existing ?? NodeAgent(engine: engine, name: AgentProbe.label(engine))
                agent.enabled = enabled; agent.ready = enabled
                var agents = workspace.nodes[index].registeredAgents
                agents.upsert(agent); workspace.nodes[index].agents = agents
                if enabled, !workspace.nodes[index].engines.contains(engine) {
                    workspace.nodes[index].engines.append(engine)
                }
                clearInvalidDefaultWorker(index)
            } else {
                let base = try path("nodes", nodeID) + "/agents"
                if enabled { try await repository.change(base, "POST", ["engine": engine, "enabled": true]) }
                else if let existing { try await repository.change(base + "/" + HTTPClient.segment(existing.id), "PATCH", ["enabled": false]) }
            }
            try await reload(refreshNodes: true)
        }
    }
    private var previewResetCards: [String: [CodexResetCredit]] = [:]
    private var previewResetAttempts: [String: CodexResetResult] = [:]
    private func resetCardAgent(nodeID: String, agentID: String) throws -> NodeAgent {
        guard let node = workspace.nodes.first(where: { $0.id == nodeID }),
              node.owned != false, let agent = node.registeredAgents.first(where: { $0.id == agentID && $0.engine == "codex" && $0.enabled }) else {
            throw SkiffError.http(409, "CODEX_RESET_UNAVAILABLE")
        }
        guard preview || node.online else { throw SkiffError.http(409, "CODEX_RESET_OFFLINE") }
        return agent
    }
    private func applyResetQuota(_ quota: AgentQuota?, nodeID: String, agentID: String) {
        guard let quota, let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
              let agentIndex = workspace.nodes[index].agents?.firstIndex(where: { $0.id == agentID }) else { return }
        let previous = workspace.nodes[index].agents?[agentIndex].quota
        if Conversation.parseDate(quota.updated_at) >= Conversation.parseDate(previous?.updated_at) {
            workspace.nodes[index].agents?[agentIndex].quota = quota
        }
    }
    func resetCredits(nodeID: String, agentID: String) async throws -> CodexResetCredits {
        let agent = try resetCardAgent(nodeID: nodeID, agentID: agentID)
        if preview {
            let key = nodeID + ":" + agentID
            let now = Int64(Date().timeIntervalSince1970)
            let cards = previewResetCards[key] ?? (1...2).map { i in
                CodexResetCredit(id: "preview-card-\(i)", title: nil, description: nil, status: "available", reset_type: "codexRateLimits",
                                 granted_at: now - Int64(i * 86400), expires_at: now + Int64((30 + i) * 86400))
            }
            previewResetCards[key] = cards
            return .init(available_count: cards.filter(\.available).count, credits: cards, quota: agent.quota)
        }
        let account = workspace.account?.user_id
        let value = try await repository.resetCredits(node: nodeID, agent: agentID)
        guard account == workspace.account?.user_id else { throw CancellationError() }
        applyResetQuota(value.quota, nodeID: nodeID, agentID: agentID)
        return value
    }
    func consumeResetCredit(nodeID: String, agentID: String, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult {
        let agent = try resetCardAgent(nodeID: nodeID, agentID: agentID)
        let account = workspace.account?.user_id
        if !preview {
            let result = try await repository.consumeResetCredit(node: nodeID, agent: agentID, creditID: creditID, idempotencyKey: idempotencyKey)
            guard account == workspace.account?.user_id else { throw CancellationError() }
            applyResetQuota(result.quota, nodeID: nodeID, agentID: agentID)
            return result
        }
        let key = nodeID + ":" + agentID
        let attempt = key + ":" + idempotencyKey
        if let previous = previewResetAttempts[attempt] { return previous }
        let summary = try await resetCredits(nodeID: nodeID, agentID: agentID)
        var cards = summary.credits ?? []
        let index = creditID.map { id in cards.firstIndex { $0.id == id } } ?? cards.firstIndex(where: \.available)
        let outcome: CodexResetOutcome
        var quota = agent.quota
        if let index, cards[index].status == "redeemed" { outcome = .alreadyRedeemed }
        else if index == nil || !cards[index!].available { outcome = .noCredit }
        else if let windows = quota?.windows, !windows.isEmpty, windows.allSatisfy({ $0.used_percent == 0 }) { outcome = .nothingToReset }
        else {
            outcome = .reset
            cards[index!].status = "redeemed"
            var windows = quota?.windows ?? [QuotaWindow(name: "5小时窗口"), QuotaWindow(name: "7天窗口")]
            for i in windows.indices { windows[i].used_percent = 0 }
            quota = AgentQuota(scope: nodeID == "cloud" ? "shared" : "user", windows: windows, updated_at: ISO8601DateFormatter().string(from: Date()))
            applyResetQuota(quota, nodeID: nodeID, agentID: agentID)
            previewResetCards[key] = cards
        }
        let result = CodexResetResult(outcome: outcome, available_count: cards.filter(\.available).count, credits: cards, quota: quota)
        previewResetAttempts[attempt] = result
        return result
    }
    func saveAgent(nodeID: String, agent: NodeAgent) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }), NodeAgent.thinkingLevels.contains(agent.thinking ?? "") else { throw SkiffError.invalidInput }
            guard workspace.nodes[index].supportsAgents else { throw SkiffError.invalidInput }
            guard var updated = workspace.nodes[index].registeredAgents.first(where: { $0.id == agent.id }) else {
                throw SkiffError.invalidInput // Mobile edits existing registrations only.
            }
            guard updated.enabled else {
                throw SkiffError.invalidInput
            }
            updated.model = agent.model
            if let model = workspace.nodes[index].probe(updated.engine)?.models?.first(where: { $0.id == agent.model }),
               model.levels.isEmpty {
                updated.thinking = ""
            } else { updated.thinking = agent.thinking }
            if preview {
                var list = workspace.nodes[index].registeredAgents
                list.upsert(updated); workspace.nodes[index].agents = list
            } else {
                let base = try path("nodes", nodeID) + "/agents/" + HTTPClient.segment(agent.id)
                try await repository.change(base, "PATCH", updated.modelFields)
            }
            try await reload()
        }
    }
    private func clearInvalidDefaultWorker(_ index: Int) {
        if let engine = workspace.nodes[index].default_worker_engine,
           !workspace.nodes[index].defaultWorkerCandidates.contains(where: { $0.engine == engine }) {
            workspace.nodes[index].default_worker_engine = nil
        }
    }
    func deleteAgent(nodeID: String, agent: NodeAgent) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
                  !workspace.nodes[index].isCloud,
                  workspace.nodes[index].registeredAgents.contains(where: { $0.id == agent.id }) else { throw SkiffError.invalidInput }
            if preview { workspace.nodes[index].agents?.removeAll { $0.id == agent.id }; clearInvalidDefaultWorker(index) }
            else { try await repository.change(path("nodes", nodeID) + "/agents/" + HTTPClient.segment(agent.id), "DELETE") }
            try await reload()
        }
    }
    // Load the catalog on demand, separately from the workspace so an unavailable
    // recommendation service never prevents access to the personal skill library.
    @discardableResult
    func loadRecommendedSkills() async -> Bool {
        await perform {
            if !preview { mergeRecommendedCatalog(try await repository.recommendedSkills()) }
            recommendedSkillsLoaded = true
        }
    }
    @discardableResult
    func loadRecommendedSkill(_ id: String) async -> Bool {
        await perform {
            guard !preview else { return }
            let detail = try await repository.recommendedSkill(id)
            guard detail.id == id else { throw SkiffError.invalidResponse }
            recommendedSkills.upsert(resolveRecommendedInstallation(detail))
        }
    }
    @discardableResult
    func installRecommendedSkill(_ id: String) async -> Bool {
        await perform {
            guard let cached = recommendedSkills.first(where: { $0.id == id }) else { throw SkiffError.invalidInput }
            let item = resolveRecommendedInstallation(cached)
            if item.installed {
                recommendedSkills.upsert(item)
                return
            }
            installingRecommendedSkillID = id
            defer { installingRecommendedSkillID = nil }
            let skill: Skill
            if preview {
                skill = .init(name: item.name, description: item.description, scope: item.scope,
                              source_ref: "recommended:" + item.slug, source_type: "recommended", content: item.content,
                              referenceCount: item.referenceCount, references: item.references, recommendedSkillID: item.id,
                              tags: item.tags ?? [])
            } else {
                skill = try await repository.installRecommendedSkill(id)
            }
            workspace.skills.upsert(skill)
            workspace.skillContent[skill.id] = skill.content ?? item.content ?? ""
            if let index = recommendedSkills.firstIndex(where: { $0.id == id }) {
                recommendedSkills[index].installed = true
                recommendedSkills[index].installedSkillId = skill.id
            }
            // The install response may omit SKILL.md, which is present in the
            // workspace snapshot. Keep the optimistic copy visible while syncing.
            if !preview { try await reload() }
        }
    }
    private func mergeRecommendedCatalog(_ catalog: [RecommendedSkill]) {
        recommendedSkills = catalog.map { item in
            var next = resolveRecommendedInstallation(item)
            // The list omits the body; keep a cached detail only for the same
            // server content hash so an open preview stays readable after sync.
            if next.content == nil, let hash = next.contentHash,
               let cached = recommendedSkills.first(where: { $0.id == item.id && $0.contentHash == hash }) {
                next.content = cached.content
            }
            return next
        }
    }
    private func resolveRecommendedInstallation(_ item: RecommendedSkill) -> RecommendedSkill {
        var next = item
        if let skill = workspace.skills.first(where: { $0.isPersonal && $0.recommendedSkillID == item.id }) {
            next.installed = true
            next.installedSkillId = skill.id
        } else if !next.installed {
            next.installedSkillId = nil
        }
        return next
    }
    private func reconcileRecommendedSkills() {
        let ids = Set(workspace.skills.map(\.id))
        recommendedSkills = recommendedSkills.map { item in
            var next = item
            if let id = next.installedSkillId, !ids.contains(id) {
                next.installed = false
                next.installedSkillId = nil
            }
            return resolveRecommendedInstallation(next)
        }
    }
    func saveSkill(_ skill: Skill, content: String, source: String) async -> Bool {
        await perform {
            let old = workspace.skills.first { $0.id == skill.id }
            guard skill.isPersonal else { throw SkiffError.invalidInput }
            if preview {
                var next = skill
                next.version = old.map { $0.version + 1 } ?? 1
                next.recommendedSkillID = old?.recommendedSkillID
                if let old, old.source_type == "recommended", source.isEmpty {
                    next.source_ref = old.source_ref
                    next.source_type = old.source_type
                } else {
                    next.source_ref = source
                    next.source_type = source.isEmpty ? "manual" : "external"
                }
                next.content = content
                workspace.skills.upsert(next)
                workspace.skillContent[next.id] = content
            } else {
                var fields: [String: Any] = ["name": skill.name, "description": skill.description, "scope": skill.scope, "tags": skill.tags]
                if !source.isEmpty {
                    if old == nil || source != old?.source_ref { fields["source_ref"] = source }
                } else if old == nil || content != workspace.skillContent[skill.id] || old?.source_type == "external" { fields["content"] = content }
                try await repository.change(path("skills", old?.id), old == nil ? "POST" : "PATCH", fields)
            }
            try await reload()
        }
    }
    func loadSkillReference(skillID: String, path: String) async throws -> String {
        guard let skill = workspace.skills.first(where: { $0.id == skillID && $0.isPersonal }),
              skill.references?.contains(where: { $0.path == path }) == true else { throw SkiffError.invalidInput }
        if preview {
            if let item = recommendedSkills.first(where: { $0.id == skill.recommendedSkillID }) {
                return "# " + preferences.text("参考指南", "Reference guide") + "\n\n" + item.description
            }
            return preferences.text("参考文件仅在联网后可查看。", "Reference files are available when connected.")
        }
        return try await repository.skillReference(skillID, path: path)
    }
    func requestSkillDeletion(_ skill: Skill) {
        guard workspace.skills.contains(where: { $0.id == skill.id }) else { return }
        deleteRequest = .init(skill: skill, references: workspace.references(to: skill.id))
    }
    func confirmSkillDeletion(_ request: SkillDeletion) async {
        deleteRequest = nil
        await perform {
            if !preview {
                let resource = try path("skills", request.skill.id)
                // Always attempt unconfirmed first; a stale cache must not bypass the server's reference guard.
                do {
                    try await repository.change(resource + (request.requiresServerConfirm ? "?confirm=true" : ""), "DELETE")
                } catch SkiffError.skillReferenced(let refs) {
                    if Set(refs.map(\.id)) == Set(request.references.map(\.id)) {
                        try await repository.change(resource + "?confirm=true", "DELETE")
                    } else {
                        deleteRequest = .init(skill: request.skill, references: refs, requiresServerConfirm: true)
                        return
                    }
                }
            }
            workspace.skills.removeAll { $0.id == request.skill.id }
            workspace.skillContent.removeValue(forKey: request.skill.id)
            workspace.hideSystemSkills()
            reconcileRecommendedSkills()
            try await reload()
        }
    }
    private func previewRoute(bot: Bot, nodeID: String?) -> ExecutionRoute {
        let nodes = workspace.nodes.filter(\.supportsAgents)
        let cloudSelection = workspace.cloudSetup?.exec_selection
        func target(_ node: Node) -> String? {
            if node.isCloud && workspace.cloudSetup != nil { return cloudSelection?.engine }
            return node.readyWorkerEngine
        }
        func available(_ node: Node) -> [NodeAgent] {
            node.visibleAgents.filter { $0.ready && node.engines.contains($0.engine) }
        }
        let options = nodes.filter { node in node.online && available(node).contains { $0.engine == target(node) } }
            .map { ExecutionRoute.Option(id: $0.id, name: $0.displayName, online: $0.online, engines: available($0).map(\.engine)) }
        let selected = nodeID.flatMap { id in nodes.first { $0.id == id } }
            ?? (nodeID == nil ? (nodes.count == 1 ? nodes.first : nodes.first { $0.id == bot.last_node_id }) : nil)
        guard let node = selected else {
            return .init(status: "select_node", message: preferences.text("请选择本次设备。", "Select a device for this task."), options: options)
        }
        let engine = target(node)
        let candidates = available(node)
        let chosen = candidates.first { $0.engine == engine }
        let selection = node.isCloud ? cloudSelection : nil
        let status = !node.online ? "node_offline" : chosen == nil ? "agent_unavailable" : "ready"
        let message: String
        switch status {
        case "node_offline": message = preferences.text("设备离线。", "The device is offline.")
        case "agent_unavailable": message = preferences.text("目标设备的默认智能体暂不可用，请选择其他设备。", "The device’s default agent is unavailable. Choose another device.")
        default: message = preferences.text("已锁定设备，请确认提交。", "Device selected. Confirm to submit.")
        }
        return .init(status: status, node_id: node.id, node_name: node.displayName, engine: engine, message: message, options: options,
                     model: selection?.model ?? chosen?.model,
                     thinking: selection?.thinking ?? chosen?.thinking,
                     candidates: status == "agent_unavailable" ? candidates.map { .init(engine: $0.engine, name: $0.name) } : nil)
    }
    private func appendPreviewRoute(_ route: ExecutionRoute, to index: Int) {
        if let id = conversations[index].pendingStandardCards.first(where: { $0.execution_route != nil })?.id,
           let old = conversations[index].messages.firstIndex(where: { $0.id == id }) { conversations[index].messages[old].card_status = "expired" }
        conversations[index].receive(route.message, isVisible: activeConversation == conversations[index].id)
        conversations[index].messages[conversations[index].messages.count - 1].execution_route = route
        conversations[index].needs_you = true
    }
    func turnIsActive(in conversation: Conversation) -> Bool {
        (conversations.first { $0.id == conversation.id } ?? conversation).foregroundBusy
    }

    private func consumeDraft(sessionID: String, message: String, attachments: [Attachment], localFiles: [DeviceFileRef]) {
        let ids = Set(attachments.map(\.id))
        attachmentDrafts[sessionID]?.removeAll { entry in
            entry.attachment.map { ids.contains($0.id) } == true ||
            entry.deviceFile.map { localFiles.contains($0) } == true
        }
        if let index = conversations.firstIndex(where: { $0.id == sessionID }) {
            conversations[index].draft_attachments?.removeAll { ids.contains($0.id) }
        }
        if unsentMessages[sessionID] == message { setDraftText("", sessionID: sessionID, preservingIntent: true) }
    }

    private func restoreDraftIfEmpty(sessionID: String, text: String?, attachments: [PendingAttachment]) {
        if let text, !text.isEmpty, (unsentMessages[sessionID] ?? "").isEmpty {
            setDraftText(text, sessionID: sessionID, preservingIntent: true)
        }
        if !attachments.isEmpty {
            var current = attachmentDrafts[sessionID] ?? []
            for slot in attachments where !current.contains(where: { $0.id == slot.id || ($0.attachment != nil && $0.attachment?.id == slot.attachment?.id) }) {
                current.append(slot)
            }
            attachmentDrafts[sessionID] = current
            if let index = conversations.firstIndex(where: { $0.id == sessionID }) {
                var serverDrafts = conversations[index].draft_attachments ?? []
                for attachment in attachments.compactMap(\.attachment) where !serverDrafts.contains(where: { $0.id == attachment.id }) {
                    serverDrafts.append(attachment)
                }
                conversations[index].draft_attachments = serverDrafts
            }
        }
    }

    // Queue admission is a separate request from the currently executing turn.
    // Do not insert a speculative bubble: SSE and the server-assigned message ID
    // are the only owners of a durable message.
    func send(bot: Bot, conversation: String, message: String, dispatch: Bool, agent: AgentChoice?, attachmentIDs: [String]? = nil, interrupt: Bool = false) async -> Bool {
        let localFiles = drafts(for: conversation).compactMap(\.deviceFile)
        guard localFiles.count <= DeviceFileRef.maximum, !dispatch || localFiles.isEmpty,
              !drafts(for: conversation).contains(where: \.pending) else { return false }
        if let draft = newChatDraft(for: conversation) {
            guard draft.botID == bot.id, !draft.submitting, !interrupt,
                  drafts(for: conversation).allSatisfy({ $0.deviceFile != nil }), attachmentIDs?.isEmpty != false,
                  !message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !localFiles.isEmpty else { return false }
            if preview {
                var row = Conversation(id: conversation, botID: bot.id)
                row.chatEngine = workspace.cloudSetup?.chat_selection?.engine ?? "codex"
                promoteNewChat(row, admittedMessage: false)
            } else {
                return await sendFirstMessage(draft: draft, bot: bot, message: message, dispatch: dispatch, agent: agent, localFiles: localFiles)
            }
        }
        var admitted = true
        let succeeded = await perform(chatSession: conversation, concurrentChat: true) {
            let attachments = drafts(for: conversation).compactMap(\.attachment)
            guard !drafts(for: conversation).contains(where: { $0.pending || $0.attachment?.deleting == true }),
                  (!message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attachments.isEmpty || !localFiles.isEmpty),
                  !dispatch || attachments.isEmpty,
                  let index = conversations.firstIndex(where: { $0.id == conversation && $0.botID == bot.id && $0.closed_at == nil }) else { throw SkiffError.invalidInput }
            guard attachmentIDs == nil || attachmentIDs == attachments.map(\.id) else { throw SkiffError.invalidInput }
            guard !dispatch || conversations[index].pendingCard == nil else { throw SkiffError.http(409, "PENDING_CONFIRMATION") }
            let previous = conversations[index]
            let intentParts = [message, String(dispatch), String(interrupt), dispatch ? agent?.node ?? "" : ""] + attachments.map(\.id)
            let signature = try Self.sendSignature(intentParts, localFiles: localFiles)
            let intent = sendIntents[conversation].flatMap { $0.signature == signature ? $0 : nil } ?? SendIntent(key: UUID().uuidString.lowercased(), signature: signature)
            sendIntents[conversation] = intent
            persistDrafts()
            var uncertain = false
            defer {
                if !uncertain && sendIntents[conversation]?.key == intent.key { sendIntents.removeValue(forKey: conversation); persistDrafts() }
            }
            let submittedAttachmentIDs = Set(attachments.map(\.id))
            let clearedDraftText = (!message.isEmpty && unsentMessages[conversation] == message) ? message : nil
            let clearedAttachmentSlots = drafts(for: conversation).filter { slot in
                slot.attachment.map { submittedAttachmentIDs.contains($0.id) } == true ||
                slot.deviceFile.map { localFiles.contains($0) } == true
            }
            let account = workspace.account?.user_id
            sendingAttachmentIDs[conversation, default: []].formUnion(submittedAttachmentIDs)
            defer {
                sendingAttachmentIDs[conversation]?.subtract(submittedAttachmentIDs)
                if sendingAttachmentIDs[conversation]?.isEmpty == true { sendingAttachmentIDs.removeValue(forKey: conversation) }
            }
            consumeDraft(sessionID: conversation, message: message, attachments: attachments, localFiles: localFiles)
            var userMessage = ChatMessage(user: true, content: message)
            userMessage.client_message_id = intent.key
            userMessage.attachments = attachments
            userMessage.local_files = localFiles
            if preview {
                conversations[index].chatEngine = workspace.cloudSetup?.chat_selection?.engine ?? "codex"
                conversations[index].chat_model = nil
                conversations[index].chat_thinking = nil
                conversations[index].last_message_at = Conversation.now()
                if conversations[index].title.isEmpty { conversations[index].title = String((message.isEmpty ? localFiles.first?.name ?? attachments.first?.filename ?? "" : message).prefix(24)) }
                userMessage.status = "queued"
                conversations[index].messages.append(userMessage)
                if dispatch && !previous.foregroundBusy && !interrupt {
                    conversations[index].messages[conversations[index].messages.count - 1].status = "sent"
                    appendPreviewRoute(previewRoute(bot: bot, nodeID: agent?.node), to: index)
                } else if interrupt {
                    if dispatch { previewDispatches[userMessage.id] = .init(agent: agent) }
                    stopPreviewTurn(sessionID: conversation, turn: previous.active_turn_id, advance: false)
                    _ = beginPreviewTurn(sessionID: conversation, messageID: userMessage.id)
                } else {
                    if dispatch { previewDispatches[userMessage.id] = .init(agent: agent) }
                    if !previous.foregroundBusy {
                        let task = advancePreviewQueue(sessionID: conversation)
                        if !previewQueueScenario { await task?.value }
                    }
                }
                return
            }
            do {
                var fields: [String: Any] = ["message": message, "session_id": conversation, "client_message_id": intent.key, "execute": dispatch,
                                              "attachment_ids": attachments.map(\.id), "delivery": interrupt ? "interrupt" : "queue"]
                if !localFiles.isEmpty { fields["local_files"] = localFiles.map(\.fields) }
                if dispatch, let agent { fields["node_id"] = agent.node }
                let result: ChatResponse = try await repository.write(path("bots", bot.id) + "/chat", "POST", fields)
                guard workspace.account?.user_id == account else { return }
                revision += 1
                if result.message != nil {
                    mergeAdmission(result, sessionID: conversation, observedTurn: previous.active_turn_id)
                } else if let current = conversations.firstIndex(where: { $0.id == conversation }),
                          let messages = result.messages, !messages.isEmpty {
                    let replyID = messages.last(where: { !$0.user })?.id
                    for var item in messages {
                        if let turn = item.turn_id, !item.user { liveChatStreams.retire(conversation, turn: turn) }
                        if item.id == replyID {
                            if let card = result.question_card { item.question_card = card }
                            if let route = result.execution_route { item.execution_route = route }
                        }
                        conversations[current].messages.upsert(item)
                    }
                    if let turn = messages.last(where: { !$0.user })?.turn_id, conversations[current].active_turn_id == turn {
                        conversations[current].active_turn_id = nil
                        conversations[current].status = hasBackgroundWork(conversation) ? "running" : "idle"
                    }
                    if conversations[current].pendingCard != nil { conversations[current].needs_you = true }
                }
                // Deterministic confirmation cards can return only text and
                // session_id. Their actual message IDs arrive in this refresh;
                // never fabricate local IDs for a persisted reply.
                do { try await reload(sessionIDs: [conversation]) } catch {
                    if MobileConnectionFailure.isTransient(error) {
                        requestSync(workspace: true, transfers: false, sessionIDs: [conversation])
                    } else { reportActionError(error) }
                }
            } catch SkiffError.persistedMessageFailure(let status, let reason, let sid, let messageID) where sid == conversation {
                guard workspace.account?.user_id == account else { return }
                if let current = conversations.firstIndex(where: { $0.id == conversation }),
                   !conversations[current].messages.contains(where: { $0.id == messageID && $0.status == "sent" }) {
                    var failed = conversations[current].messages.first { $0.id == messageID } ?? userMessage
                    failed.id = messageID; failed.status = "failed"
                    failed.error = preferences.message(SkiffError.http(status, reason))
                    conversations[current].messages.upsert(failed)
                }
                try? await reload(sessionIDs: [conversation])
            } catch SkiffError.http(409, "session was reset or deleted") {
                // The original synchronous HTTP request can finish after Stop
                // and after the successor starts. Its admitted draft is gone.
                guard workspace.account?.user_id == account else { return }
                try? await reload(sessionIDs: [conversation])
                requestSync(workspace: true, transfers: false, recoverStreams: true, sessionIDs: [conversation])
            } catch {
                guard workspace.account?.user_id == account else { return }
                requestSync(workspace: true, transfers: false, recoverStreams: true, sessionIDs: [conversation])
                try? await reload(sessionIDs: [conversation])
                if case SkiffError.sessionEngineUnavailable = error {
                    restoreDraftIfEmpty(sessionID: conversation, text: clearedDraftText, attachments: clearedAttachmentSlots)
                    throw error
                }
                if let current = conversations.first(where: { $0.id == conversation }),
                   current.messages.contains(where: { m in
                       m.user && m.client_message_id == intent.key
                   }) { return }
                guard sendIntents[conversation]?.key == intent.key else { throw error }
                uncertain = true
                restoreDraftIfEmpty(sessionID: conversation, text: clearedDraftText, attachments: clearedAttachmentSlots)
                // Compatibility with an older busy response: it did not admit
                // the message. Keep the draft, refresh, and do not report a
                // failed chat bubble or a raw session-busy error.
                if case SkiffError.http(409, let reason) = error {
                    let normalized = reason.lowercased().replacingOccurrences(of: "_", with: " ")
                    if normalized.contains("session busy") || normalized.contains("session is busy") {
                        admitted = false
                        return
                    }
                }
                throw error
            }
        }
        return succeeded && admitted
    }

    private static func sendSignature(_ fields: [String], localFiles: [DeviceFileRef]) throws -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        var data = try encoder.encode(fields)
        data.append(try encoder.encode(localFiles))
        return SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }
    private func sendFirstMessage(draft: NewChatDraft, bot: Bot, message: String, dispatch: Bool, agent: AgentChoice?,
                                  localFiles: [DeviceFileRef]) async -> Bool {
        let id = draft.draftSessionId, generation = draftGeneration
        guard let signature = try? Self.sendSignature([message, String(dispatch), "false", dispatch ? agent?.node ?? "" : ""],
                                                      localFiles: localFiles) else { return false }
        let intent = sendIntents[id].flatMap { $0.signature == signature ? $0 : nil }
            ?? SendIntent(key: sendIntents[id] == nil ? draft.clientMessageId : UUID().uuidString.lowercased(), signature: signature)
        sendIntents[id] = intent
        func consumeFiles() {
            attachmentDrafts[id]?.removeAll { $0.deviceFile.map { localFiles.contains($0) } == true }
            sendIntents.removeValue(forKey: id)
        }
        newChatDrafts[draft.storageKey]?.submitting = true
        newChatDrafts[draft.storageKey]?.submittedText = message
        newChatDrafts[draft.storageKey]?.text = message
        defer {
            if generation == draftGeneration, newChatDraft(for: id) != nil {
                newChatDrafts[draft.storageKey]?.submitting = false
            }
        }
        return await perform(chatSession: id, concurrentChat: true) {
            do {
                // An attachment attempt may already have created an unused
                // server shell (including after deleting its final attachment).
                // The lazy ID endpoint rejects collisions with such shells.
                if draft.shell == nil && draft.shellRequested {
                    try await ensureAttachmentShell(botID: bot.id, sessionID: id)
                }
                let existingShell = draft.shell != nil || draft.shellRequested ||
                    newChatDraft(for: id)?.shell != nil || conversations.contains(where: { $0.id == id })
                var fields: [String: Any] = ["message": message, "execute": dispatch, "delivery": "queue"]
                fields[existingShell ? "session_id" : "new_session_id"] = id
                fields["client_message_id"] = intent.key
                if dispatch, let agent { fields["node_id"] = agent.node }
                if !localFiles.isEmpty { fields["local_files"] = localFiles.map(\.fields) }
                let result: ChatResponse = try await repository.write(path("bots", bot.id) + "/chat", "POST", fields)
                guard generation == draftGeneration, workspace.account?.user_id == draft.accountID,
                      !deletingBotIDs.contains(bot.id),
                      workspace.bots.contains(where: { $0.id == bot.id && $0.deleting_at == nil }) else { return }
                guard result.session_id == id else { throw SkiffError.invalidResponse }
                if let row = result.session, row.id == id, row.botID == bot.id, result.message != nil {
                    guard existingShell || result.queued == true else { throw SkiffError.invalidResponse }
                    promoteNewChat(row, admittedMessage: true, admittedText: result.message?.content)
                    mergeAdmission(result, sessionID: id, observedTurn: nil)
                } else if existingShell, let shell = newChatDraft(for: id)?.shell {
                    // The legacy synchronous response can contain only the
                    // session ID and reply. Successful admission is confirmed,
                    // even if the next snapshot is temporarily unavailable.
                    var row = shell
                    row.updated_at = nil
                    row.last_message_at = Conversation.now()
                    row.last_message_preview = String(message.prefix(160))
                    row.messages = result.messages ?? []
                    promoteNewChat(row, admittedMessage: true, admittedText: message)
                } else if !existingShell { throw SkiffError.invalidResponse }
                consumeFiles()
                do { try await reload(sessionIDs: [id]) } catch {
                    if MobileConnectionFailure.isTransient(error) {
                        requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    } else { reportActionError(error) }
                }
            } catch {
                guard generation == draftGeneration, workspace.account?.user_id == draft.accountID else { return }
                // Lost receipts are ambiguous. A matching authoritative row or
                // early stream wins; otherwise retain the same text and client
                // message ID for an idempotent retry.
                try? await reload(sessionIDs: [id])
                if conversations.first(where: { $0.id == id })?.messages.contains(where: { $0.client_message_id == intent.key }) == true {
                    consumeFiles()
                    return
                }
                if case SkiffError.persistedMessageFailure(_, _, let sid, _) = error, sid == id { consumeFiles() }
                throw error
            }
        }
    }

    private func hasBackgroundWork(_ sessionID: String) -> Bool {
        conversations.first(where: { $0.id == sessionID })?.activeWorkers == true ||
        workspace.workers.contains { $0.session_id == sessionID && $0.active } ||
        workspace.collaborations.contains { $0.active && $0.affectsSession(sessionID) }
    }

    private func mergeSessionSummary(_ summary: Conversation, sessionID: String, observedTurn: String?) {
        guard let i = conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        // The acceptance response can lag behind a subsequently committed SSE
        // snapshot. Do not overwrite a newer observed turn or its history.
        let local = conversations[i]
        if Conversation.parseDate(local.updated_at) > Conversation.parseDate(summary.updated_at) { return }
        let previousTurn = local.active_turn_id
        // A later SSE start is already visible even if its workspace delta has
        // not yet updated the summary timestamp.
        if let previousTurn, previousTurn != observedTurn && previousTurn != summary.active_turn_id { return }
        if let responseTurn = summary.active_turn_id, liveChatStreams.isFinished(sessionID, turn: responseTurn) { return }
        var next = summary
        next.messages = local.messages
        // Admission can arrive from a prior engine after a settings receipt.
        next.chatEngine = local.chatEngine ?? summary.chatEngine
        next.chat_model = local.chat_model ?? summary.chat_model
        next.chat_thinking = local.chat_thinking ?? summary.chat_thinking
        next.workers = summary.workers ?? local.workers
        next.worker_ids = summary.worker_ids ?? local.worker_ids
        next.draft_attachments = local.draft_attachments
        if let previousTurn, previousTurn != next.active_turn_id { liveChatStreams.retire(sessionID, turn: previousTurn) }
        conversations[i] = next
    }

    private func mergeAdmission(_ result: ChatResponse, sessionID: String, observedTurn: String?) {
        guard result.session_id == sessionID, let message = result.message,
              let i = conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        if let summary = result.session { mergeSessionSummary(summary, sessionID: sessionID, observedTurn: observedTurn) }
        if let existing = conversations[i].messages.first(where: { $0.id == message.id }),
           existing.status != "queued" || message.status == "queued" { return }
        conversations[i].messages.upsert(message)
    }

    func cancelQueuedMessage(sessionID: String, messageID: String) async {
        guard conversations.first(where: { $0.id == sessionID })?.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) == true,
              queueActions.insert(messageID).inserted else { return }
        defer { queueActions.remove(messageID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            if preview {
                if let i = conversations.firstIndex(where: { $0.id == sessionID }),
                   let message = conversations[i].messages.first(where: { $0.id == messageID && $0.status == "queued" }) {
                    for attachment in message.attachments ?? [] { previewAttachmentBytes.removeValue(forKey: attachment.id) }
                    conversations[i].messages.removeAll { $0.id == messageID }
                    previewDispatches.removeValue(forKey: messageID)
                    updatePreviewStorage()
                }
                return
            }
            do {
                try await repository.change(sessionPath(sessionID, suffix: "/queue/" + HTTPClient.segment(messageID)), "DELETE")
                if let i = conversations.firstIndex(where: { $0.id == sessionID }) { conversations[i].messages.removeAll { $0.id == messageID } }
            } catch SkiffError.http(409, _) {
                // Already claimed: refresh, without reporting a failure.
            } catch SkiffError.http(503, _) { throw SkiffError.http(503, "QUEUE_CANCEL_RETRY") }
            try await reload(sessionIDs: [sessionID])
        }
    }

    func interruptQueuedMessage(sessionID: String, messageID: String) async {
        guard conversations.first(where: { $0.id == sessionID })?.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) == true,
              queueActions.insert(messageID).inserted else { return }
        defer { queueActions.remove(messageID) }
        let observedTurn = conversations.first { $0.id == sessionID }?.active_turn_id
        await perform(chatSession: sessionID, concurrentChat: true) {
            if preview {
                stopPreviewTurn(sessionID: sessionID, turn: observedTurn, advance: false)
                _ = beginPreviewTurn(sessionID: sessionID, messageID: messageID)
                return
            }
            do {
                let result: ChatResponse = try await repository.write(sessionPath(sessionID, suffix: "/queue/" + HTTPClient.segment(messageID) + "/interrupt"), "POST")
                mergeAdmission(result, sessionID: sessionID, observedTurn: observedTurn)
            } catch SkiffError.http(409, _) { /* A competing client already claimed this message. */ }
            try await reload(sessionIDs: [sessionID])
        }
    }

    func stopChat(sessionID: String, turnID: String) async {
        guard !turnID.isEmpty, conversations.first(where: { $0.id == sessionID })?.active_turn_id == turnID,
              stoppingTurns.insert(turnID).inserted else { return }
        defer { stoppingTurns.remove(turnID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            if preview {
                stopPreviewTurn(sessionID: sessionID, turn: turnID, advance: true)
                return
            }
            let result: StopChatResponse = try await repository.write(sessionPath(sessionID, suffix: "/stop"), "POST", ["turn_id": turnID])
            if result.stopped_turn_id == turnID, result.interrupted_message_id.isEmpty { liveChatStreams.retire(sessionID, turn: turnID) }
            mergeSessionSummary(result.session, sessionID: sessionID, observedTurn: turnID)
            try await reload(sessionIDs: [sessionID])
        }
    }

    #if DEBUG
    private func seedPreviewStreamResize() {
        guard let bot = workspace.bots.first else { return }
        var session = Conversation(id: "preview-stream-resize", botID: bot.id, title: "Release review")
        for index in 1...9 {
            let content = """
            ### History checkpoint \(index)

            The release review tracks the long-form notes for each milestone. Check the revised interaction, contrast in both appearances, and whether the conversation can be read without leaving the current tab. Repeated checks deliberately wrap at different widths.

            | Area | Review |
            | --- | --- |
            | Keyboard | Viewport |
            | Transcript | Readability |

            ```text
            Review the viewport after opening the software keyboard.
            Scroll upward to keep reading while the reply grows.
            ```
            """
            session.messages.append(.init(id: "resize-history-\(index)", user: false, content: content))
        }
        conversations.append(session)
    }

    private func previewGrowingReply(sessionID: String, botID: String, turn: String) -> Task<Void, Never> {
        Task { [weak self] in
            var body = "### Release notes"
            for token in 1...900 {
                do { try await Task.sleep(for: .milliseconds(80)) } catch { return }
                guard let self, self.preview, self.chatConversation(sessionID)?.active_turn_id == turn else { return }
                if token % 12 == 1 { body += "\n\nThe next review checkpoint is ready. " }
                let text = body + String(repeating: "Check the notes. ", count: token % 12) + "\n\nStream tail \(token / 12)"
                let remaining = self.liveChatStreams.entries.values
                    .filter { $0.stream.session_id != sessionID && !$0.ended }.map(\.stream)
                self.liveChatStreams.restore(remaining + [.init(session_id: sessionID, bot_id: botID, turn_id: turn,
                                                                seq: token, text: text)], previous: self.liveChatStreams.entries)
            }
            self?.stopPreviewTurn(sessionID: sessionID, turn: turn, advance: false)
        }
    }
    #endif

    @discardableResult
    private func beginPreviewTurn(sessionID: String, messageID: String) -> Task<Void, Never>? {
        guard let i = conversations.firstIndex(where: { $0.id == sessionID }),
              let m = conversations[i].messages.firstIndex(where: { $0.id == messageID && $0.status == "queued" }) else { return nil }
        let turn = UUID().uuidString
        clearAvatarPulse(sessionID)
        conversations[i].active_turn_id = turn
        conversations[i].status = "running"
        conversations[i].messages[m].turn_id = turn
        conversations[i].messages[m].status = "sending"
        #if DEBUG
        if sessionID == "preview-stream-resize" && storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-stream-resize") {
            let task = previewGrowingReply(sessionID: sessionID, botID: conversations[i].botID, turn: turn)
            previewChatTasks[sessionID] = task
            return task
        }
        #endif
        let request = String(conversations[i].messages[m].content.prefix(40))
        let delegation = workspace.secretary?.id == conversations[i].botID &&
            NewPaiDelegation.description(in: conversations[i].messages[m].content) != nil
        let text = delegation
            ? preferences.text("我来为这位新派派整理自我介绍。", "I’ll prepare an introduction for your new Pai.")
            : request.isEmpty
                ? preferences.text("正在查看附件。", "I'm reviewing the attachments.")
                : preferences.text("正在处理：**\(request)**。", "Working on **\(request)**.")
        let activeStreams = liveChatStreams.entries.filter { $0.key != sessionID && !$0.value.ended }.map { $0.value.stream }
        #if DEBUG
        let showThinking = ProcessInfo.processInfo.arguments.contains("--preview-thinking")
        #else
        let showThinking = false
        #endif
        if !showThinking {
            liveChatStreams.restore(activeStreams + [.init(session_id: sessionID, bot_id: conversations[i].botID, turn_id: turn, seq: 1, text: text)], previous: liveChatStreams.entries)
            setAvatarPulse(sessionID, turn: turn, mood: .idea, duration: .milliseconds(1200))
        }
        let wait: Duration = .seconds(previewQueueScenario ? 90 : (showThinking ? 20 : 2))
        let task = Task { [weak self] in
            if showThinking {
                do { try await Task.sleep(for: .seconds(6)) } catch { return }
                guard let self, let session = self.chatConversation(sessionID), session.active_turn_id == turn else { return }
                let others = self.liveChatStreams.entries.filter { $0.key != sessionID && !$0.value.ended }.map { $0.value.stream }
                self.liveChatStreams.restore(others + [.init(session_id: sessionID, bot_id: session.botID, turn_id: turn, seq: 1, text: text)],
                                             previous: self.liveChatStreams.entries)
            }
            do { try await Task.sleep(for: wait) } catch { return }
            guard let self, self.preview, let i = self.conversations.firstIndex(where: { $0.id == sessionID && $0.active_turn_id == turn }) else { return }
            if let m = self.conversations[i].messages.firstIndex(where: { $0.id == messageID }) { self.conversations[i].messages[m].status = "sent" }
            self.liveChatStreams.retire(sessionID, turn: turn)
            self.conversations[i].active_turn_id = nil
            if let dispatch = self.previewDispatches.removeValue(forKey: messageID),
               let bot = self.workspace.bots.first(where: { $0.id == self.conversations[i].botID }) {
                self.appendPreviewRoute(self.previewRoute(bot: bot, nodeID: dispatch.agent?.node), to: i)
            } else {
                var reply = self.preferences.text("**离线预览**：这是本地演示回复。", "**Offline preview:** This is a local demo response.")
                if let ella = self.workspace.secretary, ella.id == self.conversations[i].botID,
                   let message = self.conversations[i].messages.first(where: { $0.id == messageID }),
                   let description = NewPaiDelegation.description(in: message.content) {
                    let member = Bot(name: String(description.prefix(16)), persona: description, kind: "project",
                                     role_kind: "member", summary: String(description.prefix(120)))
                    self.workspace.bots.append(member)
                    reply = self.preferences.text(
                        "已为你新建派派「\(member.name)」，并根据你的说明写好了自我介绍。你现在可以在派派列表中找到 TA。",
                        "I've created the Pai “\(member.name)” and written an introduction based on your description. You can now find them in your Pai list.")
                }
                self.conversations[i].receive(reply, isVisible: self.activeConversation == sessionID)
            }
            let last = self.conversations[i].messages.count - 1
            self.conversations[i].messages[last].turn_id = turn
            self.conversations[i].messages[last].reply_to_message_id = messageID
            self.conversations[i].status = self.hasBackgroundWork(sessionID) ? "running" : "idle"
            self.setAvatarPulse(sessionID, turn: turn, mood: .complete, duration: .milliseconds(2500))
            self.previewChatTasks.removeValue(forKey: sessionID)
            self.advancePreviewQueue(sessionID: sessionID)
        }
        previewChatTasks[sessionID] = task
        return task
    }

    @discardableResult
    private func advancePreviewQueue(sessionID: String) -> Task<Void, Never>? {
        guard let session = conversations.first(where: { $0.id == sessionID }), !session.foregroundBusy,
              let first = session.messages.first(where: { $0.status == "queued" }) else { return nil }
        return beginPreviewTurn(sessionID: sessionID, messageID: first.id)
    }

    private func stopPreviewTurn(sessionID: String, turn: String?, advance: Bool) {
        guard let turn, let i = conversations.firstIndex(where: { $0.id == sessionID && $0.active_turn_id == turn }) else { return }
        previewChatTasks.removeValue(forKey: sessionID)?.cancel()
        clearAvatarPulse(sessionID)
        let partial = liveChatStreams.entries[sessionID].flatMap { $0.stream.turn_id == turn ? $0.stream.text : nil }
        liveChatStreams.retire(sessionID, turn: turn)
        let user = conversations[i].messages.firstIndex(where: { $0.user && $0.turn_id == turn })
        if let user {
            conversations[i].messages[user].status = "sent"
            previewDispatches.removeValue(forKey: conversations[i].messages[user].id)
        }
        if let partial, !partial.isEmpty {
            var reply = ChatMessage(user: false, content: partial)
            reply.turn_id = turn; reply.interrupted = true
            if let user { reply.reply_to_message_id = conversations[i].messages[user].id }
            conversations[i].messages.append(reply)
        }
        conversations[i].active_turn_id = nil
        conversations[i].status = hasBackgroundWork(sessionID) ? "running" : "idle"
        if advance { advancePreviewQueue(sessionID: sessionID) }
    }
    func retryMessage(sessionID: String, messageID: String) async -> Bool {
        guard let current = conversations.first(where: { $0.id == sessionID }), !turnIsActive(in: current) else { return false }
        return await perform(chatSession: sessionID) {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let m = conversations[c].messages.firstIndex(where: { $0.id == messageID && $0.allowsRetry }) else { throw SkiffError.invalidInput }
            if preview {
                conversations[c].messages[m].status = "sent"; conversations[c].messages[m].error = nil
                conversations[c].receive(preferences.text("重试成功", "Retry succeeded"), isVisible: activeConversation == sessionID)
                return
            }
            let previous = conversations[c].messages[m]
            conversations[c].messages[m].status = "sending"
            conversations[c].status = "running"
            do {
                let result: ChatResponse = try await repository.write(sessionPath(sessionID, suffix: "/retry"), "POST", ["message_id": messageID])
                for item in result.messages ?? [] where !item.user {
                    if let turn = item.turn_id { liveChatStreams.retire(sessionID, turn: turn) }
                }
                if let current = conversations.firstIndex(where: { $0.id == sessionID }) {
                    var sent = previous; sent.status = "sent"; sent.error = nil
                    conversations[current].messages.upsert(sent)
                    for message in result.messages ?? [] { conversations[current].messages.upsert(message) }
                    if !conversations[current].foregroundBusy { conversations[current].status = hasBackgroundWork(sessionID) ? "running" : "idle" }
                }
                do { try await reload(sessionIDs: [sessionID]) } catch {
                    if MobileConnectionFailure.isTransient(error) {
                        requestSync(workspace: true, transfers: false, sessionIDs: [sessionID])
                    } else { reportActionError(error) }
                }
            } catch SkiffError.http(409, "session was reset or deleted") {
                try? await reload(sessionIDs: [sessionID])
            } catch {
                if let current = conversations.firstIndex(where: { $0.id == sessionID }) {
                    conversations[current].messages.upsert(previous)
                    if !conversations[current].foregroundBusy { conversations[current].status = hasBackgroundWork(sessionID) ? "running" : "idle" }
                }
                try? await reload()
                throw error
            }
        }
    }
}
