import NetworkBasePush
import SwiftUI
import CryptoKit
import Network

// Old notifications may contain the sender's English error in the Chinese field.
func transferFailureMessage(_ reason: String, chinese: Bool) -> String {
    switch reason {
    case "connection_failed", "点对点直连失败，请检查双方网络环境后重试", "点对点连接失败，请检查双方网络后重试。",
         "Direct connection failed. Check both networks and retry.", "Direct connection failed. Check both network connections and try again.":
        return chinese ? "点对点连接失败，请检查双方网络后重试。" : "Direct connection failed. Check both networks and retry."
    case "Direct connection timed out.", "Direct connection timed out. Check both networks and try again.":
        return chinese ? "建立连接超时，请检查双方网络后重试。" : reason
    case "File SHA-256 verification failed.":
        return chinese ? "文件校验失败，请重新发送。" : reason
    case "The file is invalid or has changed.":
        return chinese ? "文件无效或已被更改。" : reason
    case "The receive folder is unavailable.":
        return chinese ? "无法访问接收文件夹，请重新选择。" : reason
    case "File transfer timed out while waiting for data or acknowledgement.":
        return chinese ? "文件传输超时，请检查连接后重试。" : reason
    default:
        let hasChinese = reason.range(of: "[一-鿿]", options: .regularExpression) != nil
        if !reason.isEmpty && chinese == hasChinese { return reason }
        return chinese ? "文件传输失败，请检查目标设备和网络后重试。" : "File transfer failed. Check the target device and network and try again."
    }
}

enum Language: String, CaseIterable {
    case system, zh, en
    var preferredLocale: String? {
        switch self { case .system: nil; case .zh: "zh-CN"; case .en: "en-US" }
    }
}

enum RegionChange: Sendable {
    case language(Language)
    case timezone(String?)
    var field: String {
        switch self { case .language: "preferred_locale"; case .timezone: "preferred_timezone" }
    }
    var value: String? {
        switch self { case .language(let lang): lang.preferredLocale; case .timezone(let zone): zone }
    }
}
enum Appearance: String, CaseIterable { case system, light, dark
    var scheme: ColorScheme? { self == .system ? nil : (self == .light ? .light : .dark) }
}

@MainActor
final class Preferences: ObservableObject {
    let defaults: UserDefaults
    @Published var betaUpdates: Bool { didSet { defaults.set(betaUpdates, forKey: "betaUpdates") } }
    @Published var language: Language { didSet { defaults.set(language.rawValue, forKey: "language") } }
    @Published var appearance: Appearance { didSet { defaults.set(appearance.rawValue, forKey: "appearance") } }
    let installationID: String
    init(defaults: UserDefaults = SkiffStorage.current.defaults) {
        self.defaults = defaults
        betaUpdates = defaults.bool(forKey: "betaUpdates")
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
        case "planned", "todo", "doing", "needs-you", "blocked", "done": taskStatus(value)
        case "succeeded", "completed": text("已完成", "Completed")
        case "queued": text("排队中", "Queued")
        case "running": text("执行中", "Running")
        case "waiting_user": taskStatus("needs-you")
        case "failed": text("失败", "Failed")
        case "canceled", "cancelled": taskStatus("canceled")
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
        default: text("未知状态", "Unknown status")
        }
    }
    func taskStatus(_ value: String) -> String {
        switch value {
        case "planned": text("待规划", "Backlog")
        case "todo": text("待办", "Todo")
        case "doing": text("进行中", "In Progress")
        case "needs-you": text("待你处理", "Needs You")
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
        case "waiting_user", "needs-you": text("待你处理", "Needs You")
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
    func cliHint(_ reason: String) -> String? {
        switch reason.uppercased() {
        case "CLI_AUTH_REQUIRED", "云端模型不可用，请选择其他模型或联系管理员", "云端智能体登录已失效或未就绪，请重新登录后再试":
            text("云端模型不可用，请选择其他模型或联系管理员。", "Choose another cloud model or contact your administrator.")
        case "CLI_NOT_FOUND", "云端智能体未安装或无法启动，请切换智能体或联系管理员":
            text("云端智能体未安装或无法启动，请切换智能体或联系管理员。", "This cloud agent cannot start. Switch agents or contact your administrator.")
        case "CLI_MODEL_UNAVAILABLE", "当前模型不可用，请在云端模型设置中切换模型":
            text("当前模型不可用，请在云端模型设置中切换模型。", "This model is unavailable. Choose another cloud model.")
        case "CLI_QUOTA_EXHAUSTED", "当前模型额度不足，请切换模型或联系管理员", "当前模型额度不足，请检查账号额度或切换模型":
            text("当前模型额度不足，请切换模型或联系管理员。", "Model quota exhausted. Switch models or contact your administrator.")
        default: nil
        }
    }

    func message(_ error: Error) -> String {
        if case SkiffError.http(_, let reason) = error {
            if let hint = cliHint(reason) { return hint }
            if reason.hasPrefix("SECRETARY_PROTECTED") {
                return text("艾拉不可删除。", "Ella cannot be deleted.")
            }
            if reason.hasPrefix("invalid device alias") {
                return text("设备名称最多 60 个字符，不能含换行或控制字符。", "Device names can have at most 60 characters and no line breaks or control characters.")
            }
            switch reason {
            case "SESSION_ID_CONFLICT": return text("原会话已被占用，请在新会话中重新发送。", "This conversation ID is in use. Send again in the new conversation.")
            case "INTENT_CONFLICT", "INTENT_CANCELED": return text("消息已更改或取消，请检查会话后再发送。", "The message changed or was canceled. Check the conversation before sending again.")
            case "device disconnected": return text("设备已断开，请重新连接。", "Device disconnected. Reconnect and try again.")
            case "device offline or unavailable": return text("设备已离线或不可用。", "Device offline or unavailable.")
            case "device already updating": return text("设备正在更新，请稍后查看。", "An update is in progress. Check back shortly.")
            case _ where reason == "automatic update unsupported" || reason.hasPrefix("UNSUPPORTED:"):
                return text("这台设备不支持远程更新，请手动更新。", "Remote updates are unavailable. Update the app on the device.")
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
        case TransferError.checksum: text("文件校验失败，请重新发送。", "File verification failed. Send the file again.")
        case TransferError.connectionFailed: transferFailureMessage("connection_failed", chinese: chinese)
        case TransferError.handshakeTimeout: text("建立直连超时，请检查双方网络后重试。", "Direct connection timed out. Check both networks and retry.")
        case TransferError.stalled: text("文件传输超时，请检查连接后重试。", "Transfer timed out. Check the connection and try again.")
        case TransferError.remoteFailure(let reason): transferFailureMessage(reason, chinese: chinese)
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
        case SkiffError.http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED"): text("个人云空间不足。请清理无用项目或会话后重试。", "Personal Cloud Space is full. Delete unused projects or conversations and try again.")
        case SkiffError.http(413, "ATTACHMENT_TOO_LARGE"): text("单个附件必须小于或等于 20 MiB，且不能为空。", "Each attachment must be 1 byte to 20 MiB.")
        case SkiffError.http(413, "CHAT_IMAGE_SIZE_EXCEEDED"): text("每条消息的图片最多 40 MiB。", "Images may total up to 40 MiB per message.")
        case SkiffError.http(413, "ATTACHMENT_COUNT_EXCEEDED"): text("每条消息最多 5 个附件。", "Up to five attachments per message.")
        case SkiffError.sessionEngineUnavailable, SkiffError.http(409, "SESSION_ENGINE_UNAVAILABLE"):
            text("当前平台默认对话智能体暂不可用，请稍后重试或联系管理员。", "The platform’s default chat agent is temporarily unavailable. Try again later or contact your administrator.")
        case SkiffError.http(409, "SESSION_CLOSED"):
            text("当前会话已关闭，请新建或选择其他会话。", "This chat is closed. Start a new chat or select another.")
        case SkiffError.http(409, "SCHEDULE_LIMIT_REACHED"): text("定时任务已达上限，请先停用或删除其他任务。", "Schedule limit reached. Pause or delete another task first.")
        case SkiffError.http(409, "SCHEDULE_ALREADY_RUNNING"): text("定时任务正在执行或等待执行。", "This task is running or waiting to run.")
        case SkiffError.http(409, let reason) where reason.contains("CLI_DEFAULT"): text("请先更改默认智能体", "Change the default agent first")
        case SkiffError.http(409, let reason) where reason.contains("ACTIVE_WORKERS_EXIST"): text("仍有任务正在运行，请等待任务结束后再删除。", "Tasks are still running. Wait for them to finish before deleting.")
        case SkiffError.http(409, "PENDING_CONFIRMATION"): text("请先确认或取消会话中的待确认卡片。", "Confirm or cancel the pending card first.")
        case SkiffError.http(_, "CODEX_RESET_OFFLINE"): text("设备已离线，请连接后重试。", "The device is offline. Reconnect and try again.")
        case SkiffError.http(_, "CODEX_RESET_BUSY"): text("正在处理其他重置卡请求，请稍后重试。", "Another reset card request is in progress. Try again shortly.")
        case SkiffError.http(_, "CODEX_RESET_TIMEOUT"): text("Codex 响应超时，请重试。", "Codex did not respond in time. Try again.")
        case SkiffError.http(_, "CODEX_RESET_UNAVAILABLE"): text("暂时无法获取 Codex 重置卡，请检查登录状态后重试。", "Could not access Codex reset cards. Check sign-in and try again.")
        case SkiffError.persistedMessageFailure: text("回复失败，请在会话中重试。", "The reply failed. Retry in the chat.")
        case SkiffError.http(503, "QUEUE_CANCEL_RETRY"): text("附件暂时无法清理，请重试取消排队。", "Couldn't remove the attachments. Try canceling again.")
        case SkiffError.http(409, "STALE_RELATION"), SkiffError.http(409, "PROJECT_RELATION_EXPIRED"), SkiffError.http(409, "WORKER_DECISION_EXPIRED"): text("此确认已处理或过期。", "This confirmation was already handled or expired.")
        case CloudFailure.setupRequired: text("云端模型不可用，请选择其他模型或联系管理员。", "Choose another cloud model or contact your administrator.")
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
