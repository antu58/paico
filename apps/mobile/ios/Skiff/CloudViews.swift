import SwiftUI
import UIKit

private extension Preferences {
    func cloudTitle(_ role: CloudModelUse) -> String {
        role == .chat ? text("对话模型", "Chat model") : text("执行模型", "Execution model")
    }

    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .invalidCallback: text("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
        case .invalidSelection: text("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
        case .loginMissing: text("登录已过期，请重试。", "Sign-in expired. Try again.")
        case .agentMissing: text("此智能体已退出登录。", "This agent is already signed out.")
        case .setupRequired: text("请先完成云电脑设置。", "Finish setting up Cloud Computer first.")
        default: text("暂时无法连接云电脑，请重试。", "Cloud Computer isn’t reachable right now. Try again.")
        }
    }
}

struct PlatformCloudModels: View {
    @EnvironmentObject private var p: Preferences
    let setup: CloudSetup

    var body: some View {
        if setup.chat_selection != nil || setup.exec_selection != nil {
            SkiffGroupedCard {
                if let chat = setup.chat_selection { row(.chat, chat) }
                if setup.chat_selection != nil && setup.exec_selection != nil { Divider() }
                if let exec = setup.exec_selection { row(.execution, exec) }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("cloud-platform-models")
        }
    }

    private func row(_ role: CloudModelUse, _ selection: CloudSelection) -> some View {
        SkiffLabeledValueRow(label: p.cloudTitle(role), value: selection.model)
    }
}

struct CloudPanel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let onboarding: Bool
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @State private var catalog: CloudCatalog?
    @State private var step = 1
    @State private var preferred: CloudEngine?
    @State private var chat: CloudSelection?
    @State private var exec: CloudSelection?
    @State private var working = false
    @State private var error: String?
    @State private var login: LoginTarget?
    @State private var confirm: CloudEngine?
    @State private var refresh = 0
    @State private var mutation = 0

    private struct LoginTarget: Identifiable {
        let id = UUID()
        var engine: CloudEngine?
    }

    var body: some View {
        Group {
            if onboarding {
                ViewThatFits(in: .vertical) {
                    wizard().frame(maxWidth: 520).padding(24)
                    if step == 1, let catalog, !catalog.installed.isEmpty {
                        wizard(scrollAgents: true).frame(maxWidth: 520).padding(24)
                    }
                    ScrollView { wizard().frame(maxWidth: 520).padding(24).frame(maxWidth: .infinity) }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(SkiffTheme.canvas.ignoresSafeArea())
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("cloud-onboarding")
            } else { management }
        }
        .task(id: state.cloudRefresh + refresh) { await load() }
        .onChange(of: state.workspace.cloudSetup) { _, setup in
            if setup?.user_managed_models != true { login = nil; confirm = nil }
            refresh += 1
        }
        .sheet(item: $login) { target in
            if let catalog, let account = state.workspace.account?.user_id {
                CloudLoginSheet(client: state.cloudClient, installed: catalog.installed.filter { !$0.logged_in },
                    initialEngine: target.engine, preview: state.preview,
                    canUseClient: { state.workspace.account?.user_id == account },
                    expiredIdentity: { state.cloudSessionExpired() },
                    completed: { engine, next in
                        guard state.workspace.account?.user_id == account else { return }
                        preferred = engine
                        mutation += 1
                        error = nil
                        apply(next, resetChoices: step == 1 && onboarding)
                        state.applyCloudReceipt(next.setup, account: account)
                        login = nil
                    }, modeChanged: {
                        login = nil
                        state.refreshCloudWorkspace()
                        refresh += 1
                    })
                    .presentationDragIndicator(.visible)
            }
        }
        .alert(p.text("删除最后一个智能体？", "Remove the last agent?"), isPresented: Binding(
            get: { confirm != nil }, set: { if !$0 { confirm = nil } })) {
            if let engine = confirm {
                Button(p.text("删除", "Remove"), role: .destructive) { mutate(remove: engine, confirmed: true) }
            }
            Button(p.text("取消", "Cancel"), role: .cancel) { confirm = nil }
        } message: {
            Text(p.text("删除最后一个智能体后，派派对话和云端执行功能将暂时不可用，需要重新登录智能体才能恢复使用。",
                        "After removing the last agent, chat with Pai and cloud execution will be unavailable until you sign in to an agent again."))
        }
    }

    private func wizard(scrollAgents: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 20) {
            VStack(alignment: .leading, spacing: 8) {
                Text(step == 1 ? p.text("登录你要使用的智能体", "Sign in to the agent you want to use") : p.cloudTitle(step == 2 ? .chat : .execution))
                    .font(.system(.title, weight: .semibold)).tracking(-0.6)
                    .accessibilityAddTraits(.isHeader)
                if step == 1 {
                    guidance(p.text("与派派对话或者云端执行任务时使用", "Used for chatting with Pai and running cloud tasks."))
                } else if step == 2 {
                    guidance(p.text("对话建议选响应快、性价比均衡的模型——平时和派派聊想法、拆任务更顺手，后续随时可在云电脑页修改。",
                                    "Choose a fast, balanced model for chat — great for daily conversations and planning. You can change this anytime in Cloud Computer."))
                } else if step == 3 {
                    guidance(p.text("执行工作建议选能力更强的旗舰模型——写代码、排障和长链路工具操作更稳妥，后续随时可在云电脑页修改。",
                                    "Choose a stronger flagship model for task execution — more reliable for coding, debugging, and multi-step work. You can change this anytime in Cloud Computer."))
                }
            }
            if let catalog {
                if step == 1 {
                    if catalog.installed.isEmpty {
                        guidance(p.text("暂没有可登录的智能体。", "No agents are available to sign in."))
                        retry
                    } else {
                        agentList(catalog.installed, twoColumns: horizontalSizeClass == .regular && catalog.installed.count > 4,
                                  scrollable: scrollAgents, signIn: p.text("登录", "Sign in")) { agent in
                            preferred = agent.engine
                            if agent.logged_in { apply(catalog, resetChoices: true) }
                            else { login = LoginTarget(engine: agent.engine) }
                        }
                    }
                } else {
                    let role: CloudModelUse = step == 2 ? .chat : .execution
                    CloudModelFields(role: role, catalog: catalog, selection: role == .chat ? chat : exec) {
                        if role == .chat { chat = $0 } else { exec = $0 }
                    }
                }
                if !catalog.loggedIn.isEmpty && catalog.selectable.isEmpty {
                    guidance(p.text("已登录的智能体暂无可用模型。", "Signed-in agents don’t have any available models yet."))
                    retry
                }
            } else { loading }
            failure
            wizardActions
        }
        .foregroundStyle(SkiffTheme.ink)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var wizardActions: some View {
        GeometryReader { proxy in
            let spacing: CGFloat = 12
            HStack(spacing: spacing) {
                Button {
                    if step == 1 { Task { await state.signOut() } }
                    else { step -= 1 }
                } label: {
                    Text(step == 1 ? p.text("退出登录", "Sign out") : p.text("上一步", "Back"))
                        .frame(minHeight: 48)
                }
                .buttonStyle(SkiffSecondaryButtonStyle(fullWidth: true))
                .frame(width: max(0, proxy.size.width - spacing) / 3)
                .disabled(working)
                .accessibilityIdentifier(step == 1 ? "cloud-sign-out" : "cloud-back")

                Button {
                    if step < 3 { step += 1 } else { mutate(complete: true) }
                } label: {
                    HStack(spacing: 8) {
                        if working { ProgressView().tint(.white).controlSize(.small) }
                        Text(step == 3 ? p.text("开始使用", "Get Started") : p.text("下一步", "Next"))
                    }
                    .frame(minHeight: 48)
                }
                .buttonStyle(SkiffPrimaryButtonStyle(fullWidth: true))
                .disabled(working || !canAdvance)
                .accessibilityIdentifier("cloud-next")
            }
            .lineLimit(1)
            .minimumScaleFactor(0.8)
        }
        .frame(height: 48)
    }

    private var canAdvance: Bool {
        if step == 1 { return catalog?.selectable.isEmpty == false }
        let hasChat = catalog?.validated(chat) != nil
        return hasChat && (step == 2 || catalog?.validated(exec) != nil)
    }

    private var management: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let catalog, catalog.setup.user_managed_models {
                if !catalog.selectable.isEmpty {
                    ViewThatFits(in: .horizontal) {
                        HStack(alignment: .top, spacing: 12) { modelCard(.chat, catalog); modelCard(.execution, catalog) }
                            .frame(minWidth: 620)
                        VStack(spacing: 12) { modelCard(.chat, catalog); modelCard(.execution, catalog) }
                    }
                }
                VStack(alignment: .leading, spacing: 8) {
                    SkiffSectionHeader(p.text("已登录智能体", "Signed-in agents")) {
                        if !catalog.loggedIn.isEmpty { addAgent(catalog, prominent: false) }
                    }
                    if catalog.loggedIn.isEmpty {
                        SkiffGroupedCard {
                            VStack(alignment: .leading, spacing: 10) {
                                guidance(p.text("派派对话和云端执行暂时不可用。", "Chat and cloud execution are unavailable."))
                                addAgent(catalog, prominent: true)
                            }.padding(14)
                        }
                    } else {
                        SkiffGroupedCard {
                            ForEach(catalog.loggedIn) { agent in
                                HStack(spacing: 10) {
                                    Label(agent.title, systemImage: "terminal")
                                        .font(.system(size: 14, weight: .medium)).lineLimit(1)
                                    Spacer(minLength: 0)
                                    Menu {
                                        Button(p.text("删除", "Remove"), role: .destructive) {
                                            if catalog.needsRemoveConfirmation(agent.engine) { confirm = agent.engine }
                                            else { mutate(remove: agent.engine) }
                                        }.accessibilityIdentifier("cloud-remove-\(agent.engine.rawValue)")
                                    } label: {
                                        Image(systemName: "ellipsis").frame(width: 44, height: 44).contentShape(Rectangle())
                                    }
                                    .accessibilityLabel(p.text("\(agent.title) 的操作", "Actions for \(agent.title)"))
                                    .accessibilityIdentifier("cloud-actions-\(agent.engine.rawValue)")
                                    .disabled(working)
                                }
                                .padding(.leading, 12)
                                if agent.id != catalog.loggedIn.last?.id { Divider() }
                            }
                        }
                    }
                }
            } else if catalog == nil { loading }
            failure
        }
        .foregroundStyle(SkiffTheme.ink)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("cloud-management")
    }

    private func modelCard(_ role: CloudModelUse, _ catalog: CloudCatalog) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            SkiffSectionHeader(p.cloudTitle(role))
            CloudModelFields(role: role, catalog: catalog, selection: role == .chat ? chat : exec) {
                if role == .chat { mutate(chat: $0) } else { mutate(exec: $0) }
            }.disabled(working)
        }.frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder private func addAgent(_ catalog: CloudCatalog, prominent: Bool) -> some View {
        let title = p.text("添加可用 Agent", "Add an agent")
        let action = { login = LoginTarget() }
        Group {
            if prominent { SkiffSecondaryButton(title: title, action: action) }
            else { SkiffIconButton(symbol: "plus", label: title, action: action) }
        }
        .disabled(working || catalog.installed.allSatisfy(\.logged_in))
        .accessibilityIdentifier("cloud-add-agent")
    }

    private func guidance(_ value: String) -> some View {
        Text(value).font(.subheadline).foregroundStyle(SkiffTheme.muted).fixedSize(horizontal: false, vertical: true)
    }

    private var retry: some View {
        SkiffSecondaryButton(title: p.text("重试", "Retry"), compact: true) { refresh += 1 }
    }

    @ViewBuilder private var loading: some View {
        if error == nil { ProgressView().tint(SkiffTheme.muted).frame(maxWidth: .infinity, minHeight: 48) }
        else { retry }
    }

    @ViewBuilder private var failure: some View {
        if let error {
            Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger)
                .accessibilityIdentifier("cloud-error")
        }
    }

    private func apply(_ next: CloudCatalog, resetChoices: Bool = false) {
        catalog = next
        func choose(_ role: CloudModelUse, draft: CloudSelection?, saved: CloudSelection?) -> CloudSelection? {
            if onboarding {
                return (resetChoices ? nil : next.validated(draft)) ?? next.recommended(role, preferred: preferred) ?? next.validated(saved)
            }
            return next.validated(saved) ?? next.recommended(role)
        }
        chat = choose(.chat, draft: chat, saved: next.setup.chat_selection)
        exec = choose(.execution, draft: exec, saved: next.setup.exec_selection)
        if step > 1 && next.loggedIn.isEmpty { step = 1 }
    }

    @MainActor private func load() async {
        guard !working, let account = state.workspace.account?.user_id else { return }
        let version = mutation
        do {
            let next = try await state.cloudClient.cloudAgents()
            guard !Task.isCancelled, account == state.workspace.account?.user_id, version == mutation else { return }
            if catalog == nil { error = nil }
            apply(next)
            if !next.setup.user_managed_models {
                login = nil
                state.applyCloudReceipt(next.setup, account: account)
            }
        } catch SkiffError.expired {
            if account == state.workspace.account?.user_id { state.cloudSessionExpired() }
        } catch {
            guard !Task.isCancelled, account == state.workspace.account?.user_id, version == mutation else { return }
            if error as? CloudFailure == .platformManaged { state.refreshCloudWorkspace() }
            else { self.error = p.cloudError(error) }
        }
    }

    private func mutate(chat newChat: CloudSelection? = nil, exec newExec: CloudSelection? = nil,
                        complete: Bool = false, remove: CloudEngine? = nil, confirmed: Bool = false) {
        guard !working, let account = state.workspace.account?.user_id, let catalog else { return }
        if confirmed && (confirm != nil) { confirm = nil }
        let client = state.cloudClient
        let selectedChat = newChat ?? chat
        let selectedExec = newExec ?? exec
        guard remove != nil || (catalog.validated(selectedChat) != nil && catalog.validated(selectedExec) != nil) else { return }
        working = true
        error = nil
        mutation += 1
        Task {
            defer { working = false; mutation += 1 }
            do {
                let next: CloudCatalog
                if let remove { next = try await client.removeCloudAgent(remove, confirm: confirmed) }
                else if let selectedChat, let selectedExec {
                    next = try await client.saveCloudPreferences(chat: selectedChat, exec: selectedExec, complete: complete)
                } else { return }
                guard account == state.workspace.account?.user_id else { return }
                apply(next)
                state.applyCloudReceipt(next.setup, account: account)
                if complete {
                    if next.setup.needsSetup {
                        error = p.text("设置尚未完成，请检查模型后重试。", "Setup isn’t complete. Check the models and try again.")
                    } else if next.setup.user_managed_models {
                        state.openExistingCloudWelcome()
                    }
                }
            } catch SkiffError.expired {
                if account == state.workspace.account?.user_id { state.cloudSessionExpired() }
            } catch {
                guard account == state.workspace.account?.user_id else { return }
                switch error as? CloudFailure {
                case .confirmLast: confirm = remove
                case .platformManaged, .setupRequired:
                    login = nil
                    state.refreshCloudWorkspace()
                    refresh += 1
                case .invalidSelection, .agentMissing:
                    self.error = p.cloudError(error)
                    refresh += 1
                default: self.error = p.cloudError(error)
                }
            }
        }
    }
}

private func agentList(_ agents: [CloudAgent], twoColumns: Bool = false, scrollable: Bool = false,
                       signIn: String? = nil, choose: @escaping (CloudAgent) -> Void) -> some View {
    let columns = twoColumns ? 2 : 1
    let rows = VStack(spacing: 0) {
        ForEach(Array(stride(from: 0, to: agents.count, by: columns)), id: \.self) { start in
            HStack(spacing: 0) {
                agentButton(agents[start], signIn: signIn, choose: choose)
                if twoColumns {
                    Divider().frame(height: 44)
                    if start + 1 < agents.count {
                        agentButton(agents[start + 1], signIn: signIn, choose: choose)
                    } else {
                        Color.clear.frame(maxWidth: .infinity, maxHeight: 44)
                    }
                }
            }
            if start + columns < agents.count { Divider() }
        }
    }
    return SkiffGroupedCard {
        if scrollable {
            ScrollView { rows }
                .frame(minHeight: 44, idealHeight: 44)
                .layoutPriority(-1)
                .accessibilityIdentifier("cloud-agent-scroll")
        } else {
            rows
        }
    }
}

private func agentButton(_ agent: CloudAgent, signIn: String?, choose: @escaping (CloudAgent) -> Void) -> some View {
    Button { choose(agent) } label: {
        HStack(spacing: 10) {
            Image(systemName: "terminal").foregroundStyle(SkiffTheme.muted)
            Text(agent.title).font(.system(size: 14, weight: .medium)).foregroundStyle(SkiffTheme.ink)
                .lineLimit(1).minimumScaleFactor(0.8)
            Spacer(minLength: 0)
            if !agent.logged_in, let signIn {
                Text(signIn).font(.system(size: 13, weight: .medium)).foregroundStyle(SkiffTheme.accentText)
                    .fixedSize()
            } else {
                Image(systemName: agent.logged_in ? "checkmark.circle" : "chevron.right")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(agent.logged_in ? SkiffTheme.success : SkiffTheme.muted)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 12).frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(agent.logged_in ? .isSelected : [])
    .accessibilityIdentifier("cloud-engine-\(agent.engine.rawValue)")
}

private struct CloudModelFields: View {
    @EnvironmentObject private var p: Preferences
    let role: CloudModelUse
    let catalog: CloudCatalog
    let selection: CloudSelection?
    let change: (CloudSelection) -> Void

    var body: some View {
        let agent = catalog.selectable.first { $0.engine.rawValue == selection?.engine }
        let model = agent?.models.first { $0.id == selection?.model }
        let levels = model?.supported_thinking_levels ?? []
        let prefix = role == .chat ? "cloud-chat" : "cloud-exec"
        SkiffGroupedCard {
            option(p.text("智能体", "Agent"), agent?.title, id: prefix + "-engine") {
                ForEach(catalog.selectable) { row in
                    Button(row.title) { if let next = catalog.selection(role, engine: row) { change(next) } }
                }
            }
            Divider()
            if let agent {
                option(p.text("模型", "Model"), model.map { $0.name ?? $0.id }, id: prefix + "-model") {
                    ForEach(agent.models) { row in
                        Button(row.name ?? row.id) { change(agent.selection(for: row, keeping: selection?.thinking)) }
                    }
                }
            }
            if !levels.isEmpty, let selection {
                Divider()
                option(p.text("思考强度", "Thinking"), levelLabel(selection.thinking, in: levels), id: prefix + "-thinking") {
                    ForEach(levels, id: \.self) { level in
                        Button(levelLabel(level, in: levels)) {
                            var next = selection; next.thinking = level; change(next)
                        }
                    }
                }
            }
        }
    }

    private func levelLabel(_ level: String, in levels: [String]) -> String {
        let label = p.thinking(level)
        if !label.isEmpty { return label }
        let index = (levels.firstIndex(of: level) ?? 0) + 1
        return p.text("档位 \(index)", "Level \(index)")
    }

    private func option<Options: View>(_ label: String, _ value: String?, id: String,
                                       @ViewBuilder options: () -> Options) -> some View {
        Menu(content: options) {
            HStack(spacing: 10) {
                Text(label).foregroundStyle(SkiffTheme.muted).fixedSize()
                Spacer(minLength: 0)
                Text(value ?? p.text("请选择", "Select")).foregroundStyle(SkiffTheme.ink).lineLimit(1)
                Image(systemName: "chevron.down").font(.system(size: 10, weight: .semibold)).foregroundStyle(SkiffTheme.muted)
            }
            .font(.system(size: 14)).padding(.horizontal, 12).frame(minHeight: 44).contentShape(Rectangle())
        }
        .accessibilityLabel(label).accessibilityValue(value ?? "").accessibilityIdentifier(id)
    }
}

@MainActor private final class CloudLoginState: ObservableObject {
    enum Issue { case failed, expired, canceled, callback, network }
    @Published private(set) var engine: CloudEngine?
    @Published private(set) var session: CloudLoginSession?
    @Published private(set) var busy = false
    @Published private(set) var submitted = false
    @Published private(set) var issue: Issue?
    private var closed = false
    var isOpen: Bool { !closed }
    private var polls = 0
    private var networkFailures = 0

    func start(_ engine: CloudEngine, client: any CloudClient, usable: @escaping () -> Bool,
               accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, usable() else { return }
        self.engine = engine
        issue = nil; session = nil; busy = true; submitted = false; polls = 0; networkFailures = 0
        // Let an in-flight start return its ID even if the sheet is closed before the reply.
        Task {
            defer { busy = false }
            do {
                let next = try await client.startCloudLogin(engine)
                if closed || !usable() {
                    if usable(), let id = next.pendingID { _ = try? await client.cancelCloudLogin(id) }
                    return
                }
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                if error as? CloudFailure == .platformManaged { modeChanged() } else { issue = .network }
            }
        }
    }

    func update(_ next: CloudLoginSession) {
        guard !closed else { return }
        networkFailures = 0
        session = next.status == .pending ? next : nil
        switch next.status {
        case .pending, .completed: break
        case .expired: issue = .expired
        case .canceled: issue = .canceled
        case .failed: issue = .failed
        }
    }

    func poll(client: any CloudClient, usable: () -> Bool, accept: (CloudLoginSession) async -> Void, modeChanged: () -> Void, expiredIdentity: () -> Void) async {
        while !Task.isCancelled, !closed, usable(), let previous = session, let id = previous.pendingID {
            let wait = networkFailures > 0 ? min(15, 2 << min(networkFailures, 3)) : (polls < 5 ? 2 : 4)
            do { try await Task.sleep(for: .seconds(wait)) } catch { return }
            guard !closed, usable(), session?.pendingID == id else { return }
            guard !busy else { continue }
            if let deadline = previous.deadline, deadline <= .now {
                session = nil; issue = .expired
                _ = try? await client.cancelCloudLogin(id)
                return
            }
            do {
                polls += 1
                let next = try await client.cloudLogin(id)
                guard !Task.isCancelled, !closed, !busy, session?.pendingID == id else { continue }
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }; return
            } catch {
                guard !Task.isCancelled, !closed, !busy, session?.pendingID == id else { continue }
                switch error as? CloudFailure {
                case .loginMissing: session = nil; issue = .expired
                case .platformManaged: modeChanged(); return
                default: networkFailures += 1
                }
            }
        }
    }

    func submit(_ callback: String, client: any CloudClient, usable: @escaping () -> Bool,
                accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, !submitted, usable(), session?.flow == .callback_url, let id = session?.pendingID else { return }
        guard CloudLoginSession.validCallback(callback) else { issue = .callback; return }
        busy = true; issue = nil
        Task {
            defer { busy = false }
            do {
                let next: CloudLoginSession
                do { next = try await client.submitCloudCallback(id, callback: callback) }
                catch CloudFailure.loginNotPending { next = try await client.cloudLogin(id) }
                guard !closed, usable() else { return }
                submitted = true
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                switch error as? CloudFailure {
                case .invalidCallback: issue = .callback
                case .loginMissing: session = nil; issue = .expired
                case .platformManaged: modeChanged()
                default: issue = .network
                }
            }
        }
    }

    func close(client: any CloudClient, usable: @escaping () -> Bool) {
        closed = true
        let id = session?.pendingID
        session = nil; issue = nil
        if let id { Task { if usable() { _ = try? await client.cancelCloudLogin(id) } } }
    }
}

private struct CloudLoginSheet: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @StateObject private var flow = CloudLoginState()
    @State private var callback = ""
    @FocusState private var callbackFocused: Bool
    @State private var copied = false
    let client: any CloudClient
    let installed: [CloudAgent]
    let initialEngine: CloudEngine?
    let preview: Bool
    let canUseClient: () -> Bool
    let expiredIdentity: () -> Void
    let completed: (CloudEngine, CloudCatalog) -> Void
    let modeChanged: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            SkiffTopBar(leading: {
                Text(flow.engine?.title ?? p.text("添加可用 Agent", "Add an agent"))
                    .font(.system(size: 16, weight: .semibold))
            }, trailing: {
                SkiffIconButton(symbol: "xmark", label: p.text("取消", "Cancel")) { dismiss() }
                    .accessibilityIdentifier("cloud-cancel-login")
            })
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if flow.engine == nil {
                        agentList(installed) { start($0.engine) }
                    } else if let session = flow.session {
                        if let url = session.browserURL {
                            if let guidance = session.instructions {
                                Text(p.text(guidance.zh, guidance.en)).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            }
                            if let code = session.deviceCode {
                                SkiffGroupedCard {
                                    HStack {
                                        if phase == .active { Text(code).monospaced().accessibilityIdentifier("cloud-device-code") }
                                        Spacer()
                                        SkiffIconButton(symbol: copied ? "checkmark" : "doc.on.doc", label: p.text("复制设备码", "Copy device code")) {
                                            if !preview {
                                                UIPasteboard.general.setItems([["public.utf8-plain-text": code]], options: [
                                                    .localOnly: true, .expirationDate: min(session.deadline ?? .distantFuture, .now.addingTimeInterval(60))
                                                ])
                                            }
                                            copied = true
                                        }.accessibilityIdentifier("cloud-copy-code")
                                    }.padding(8)
                                }
                            }
                            SkiffPrimaryButton(title: p.text("在浏览器中授权", "Authorize in browser")) {
                                if !preview { openURL(url) }
                            }.accessibilityIdentifier("cloud-browser")
                            if session.flow == .callback_url && !flow.submitted {
                                if UIDevice.current.userInterfaceIdiom == .pad {
                                    HStack(spacing: 8) { callbackField; callbackButton }
                                } else {
                                    callbackField
                                    callbackButton
                                }
                            }
                            if session.flow == .device_code || flow.submitted || flow.busy {
                                status(p.text("等待授权…", "Waiting for authorization…"))
                            }
                        } else { status(p.text("正在准备授权页…", "Preparing the authorization page…")) }
                    } else if flow.busy { status(p.text("正在准备授权页…", "Preparing the authorization page…")) }
                    if let issue = flow.issue {
                        Text(message(issue)).font(.subheadline).foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("cloud-login-error")
                        if flow.session == nil, let engine = flow.engine {
                            SkiffSecondaryButton(title: p.text("重试", "Retry")) { start(engine) }.disabled(flow.busy)
                                .accessibilityIdentifier("cloud-retry-login")
                        }
                    }
                }.frame(maxWidth: 520, alignment: .leading).padding(20).frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.never)
        }
        .foregroundStyle(SkiffTheme.ink)
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .overlay { if phase != .active { SkiffTheme.canvas.ignoresSafeArea() } }
        .task { if let initialEngine { start(initialEngine) } }
        .task(id: phase == .active ? flow.session?.pendingID : nil) {
            if phase == .active { await flow.poll(client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity) }
        }
        .onDisappear { callback = ""; flow.close(client: client, usable: canUseClient) }
    }

    private var callbackField: some View {
        SecureField(p.text("回调链接或授权码", "Callback link or authorization code"), text: $callback)
            .focused($callbackFocused)
            .textInputAutocapitalization(.never).autocorrectionDisabled()
            .submitLabel(.go)
            .onSubmit(submitCallback)
            .padding(.horizontal, 12).frame(minHeight: 44).linearPanel(SkiffTheme.card, radius: 8)
            .accessibilityIdentifier("cloud-callback")
    }

    private var callbackButton: some View {
        SkiffSecondaryButton(title: p.text("提交", "Submit"), action: submitCallback)
            .disabled(flow.busy || !CloudLoginSession.validCallback(callback.trimmingCharacters(in: .whitespacesAndNewlines)))
            .accessibilityIdentifier("cloud-submit-callback")
    }

    private func submitCallback() {
        let value = callback.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !flow.busy, CloudLoginSession.validCallback(value) else { return }
        callbackFocused = false
        callback = ""
        flow.submit(value, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func status(_ title: String) -> some View {
        HStack(spacing: 8) { ProgressView().controlSize(.small); Text(title).font(.subheadline) }
            .foregroundStyle(SkiffTheme.muted)
    }

    private func start(_ engine: CloudEngine) {
        callback = ""; copied = false
        flow.start(engine, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func accept(_ next: CloudLoginSession) async {
        guard flow.isOpen, canUseClient() else { return }
        if next.status != .pending || next.flow != .callback_url { callback = "" }
        guard next.status == .completed else { flow.update(next); return }
        do {
            let catalog: CloudCatalog
            if let agents = next.agents { catalog = agents } else { catalog = try await client.cloudAgents() }
            guard flow.isOpen, canUseClient() else { return }
            flow.update(next)
            completed(next.engine, catalog)
        } catch SkiffError.expired {
            if canUseClient() { expiredIdentity() }
        } catch {
            guard !Task.isCancelled, flow.isOpen else { return }
            var failed = next
            failed.status = .failed
            flow.update(failed)
        }
    }

    private func message(_ issue: CloudLoginState.Issue) -> String {
        switch issue {
        case .failed: p.text("未能完成登录，请重试。", "Sign-in didn’t complete. Try again.")
        case .expired: p.cloudError(CloudFailure.loginMissing)
        case .canceled: p.text("登录已取消。", "Sign-in was canceled.")
        case .callback: p.cloudError(CloudFailure.invalidCallback)
        case .network: p.cloudError(CloudFailure.unavailable)
        }
    }
}
