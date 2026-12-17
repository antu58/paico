import SwiftUI
import UIKit

private extension Preferences {
    func cloudTitle(_ role: CloudModelUse) -> String {
        role == .chat ? text("对话模型", "Chat model") : text("执行模型", "Execution model")
    }

    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .authRequired, .notFound, .modelUnavailable, .quotaExhausted: message(SkiffError.http(400, (error as? CloudFailure)?.rawValue ?? ""))
        case .invalidCallback: text("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
        case .invalidSelection: text("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
        case .loginMissing: text("登录已过期，请重试。", "Sign-in expired. Try again.")
        case .agentMissing: text("此智能体已退出登录。", "This agent is already signed out.")
        case .setupRequired: text("请先完成派派引擎设置。", "Finish setting up Pai Engine first.")
        default: text("暂时无法连接派派引擎，请重试。", "Pai Engine isn’t reachable right now. Try again.")
        }
    }
}

struct PlatformCloudModels: View {
    @EnvironmentObject private var p: Preferences
    let setup: CloudSetup

    var body: some View {
        if setup.chat_selection != nil || setup.exec_selection != nil {
            ProfileGroup {
                if let chat = setup.chat_selection { row(.chat, chat) }
                if setup.chat_selection != nil && setup.exec_selection != nil { ProfileSeparator() }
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
    @State private var catalog: CloudCatalog?
    @State private var step = 1
    @State private var preferred: CloudEngine?
    @State private var chat: CloudSelection?
    @State private var exec: CloudSelection?
    @State private var working = false
    @State private var refreshing: CloudEngine?
    @State private var error: String?
    @State private var login: LoginTarget?
    @State private var confirm: CloudEngine?
    @State private var refresh = 0
    @State private var mutation = 0
    @State private var pending: [CloudModelUse: CloudSelection] = [:]

    private struct LoginTarget: Identifiable {
        let id = UUID()
        var engine: CloudEngine?
        var reauthorizing = false
    }

    var body: some View {
        Group {
            if onboarding {
                CloudWizardFrame(step: step, agentCount: catalog?.installed.count ?? 0) { layout in
                    wizardContent(layout)
                } actions: { wizardActions }
            } else { management }
        }
        .task(id: state.cloudRefresh + refresh) { await load() }
        .onChange(of: state.workspace.cloudSetup) { _, setup in
            if setup?.user_managed_models != true { login = nil; confirm = nil }
            refresh += 1
        }
        .sheet(item: $login) { target in
            if let catalog, let account = state.workspace.account?.user_id {
                CloudLoginSheet(client: state.cloudClient, catalog: catalog,
                    initialEngine: target.engine, reauthorizing: target.reauthorizing, preview: state.preview,
                    canUseClient: { state.workspace.account?.user_id == account },
                    expiredIdentity: { state.cloudSessionExpired() },
                    completed: { engine, next in
                        guard state.workspace.account?.user_id == account else { return }
                        preferred = engine
                        mutation += 1
                        error = nil
                        login = nil
                        if let next {
                            apply(next, resetChoices: step == 1 && onboarding)
                            state.applyCloudReceipt(next.setup, account: account)
                        } else {
                            refresh += 1
                            state.refreshCloudWorkspace()
                        }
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

    private func wizardContent(_ layout: CloudWizardLayout) -> some View {
        VStack(spacing: 12) {
            if let catalog {
                if step == 1 {
                    if catalog.installed.isEmpty {
                        guidance(p.text("暂没有可登录的智能体。", "No agents are available to sign in."))
                        retry
                    } else {
                        CloudAgentTiles(agents: catalog.installed, layout: layout) { agent in
                            preferred = agent.engine
                            if agent.logged_in { apply(catalog, resetChoices: true) }
                            else { login = LoginTarget(engine: agent.engine) }
                        }
                    }
                } else {
                    let role: CloudModelUse = step == 2 ? .chat : .execution
                    CloudModelFields(role: role, catalog: catalog, selection: role == .chat ? chat : exec, onboarding: true) {
                        if role == .chat { chat = $0 } else { exec = $0 }
                    }
                }
                if !catalog.loggedIn.isEmpty && catalog.selectable.isEmpty {
                    guidance(p.text("已登录的智能体暂无可用模型。", "Signed-in agents don’t have any available models yet."))
                }
                ForEach(catalog.loggedIn) { agent in refreshButton(agent, named: true) }
            } else { loading }
            failure
        }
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
                .buttonStyle(CloudActionStyle(primary: false))
                .frame(width: max(0, proxy.size.width - spacing) / 2.38)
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
                .buttonStyle(CloudActionStyle(primary: true))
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
                        ProfileGroup {
                            VStack(alignment: .leading, spacing: 10) {
                                guidance(p.text("暂无已登录的智能体。", "No signed-in agents."))
                                addAgent(catalog, prominent: true)
                            }.padding(14)
                        }
                    } else {
                        ProfileGroup {
                            ForEach(catalog.loggedIn) { agent in
                                HStack(spacing: 10) {
                                    Label(agent.title, systemImage: "terminal")
                                        .font(.system(size: 14, weight: .medium)).lineLimit(1)
                                    Spacer(minLength: 0)
                                    refreshButton(agent)
                                    Menu {
                                        Button(p.text("重新登录", "Sign in again")) { login = LoginTarget(engine: agent.engine, reauthorizing: true) }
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
                                if agent.id != catalog.loggedIn.last?.id { ProfileSeparator() }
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
            let saved = role == .chat ? chat : exec
            let target = pending[role]
            CloudModelFields(role: role, catalog: catalog, selection: target ?? saved,
                             switching: target != nil && target?.engine != saved?.engine) {
                save(role, $0)
            }.disabled(target != nil || (working && pending.isEmpty))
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
            return next.validated(saved)
        }
        chat = choose(.chat, draft: chat, saved: next.setup.chat_selection)
        exec = choose(.execution, draft: exec, saved: next.setup.exec_selection)
        if step > 1 && next.loggedIn.isEmpty { step = 1 }
    }

    private func refreshButton(_ agent: CloudAgent, named: Bool = false) -> some View {
        let label = p.text("刷新 \(agent.title)", "Refresh \(agent.title)")
        return Button { Task { await load(agent.engine) } } label: {
            Group {
                if refreshing == agent.engine { ProgressView().controlSize(.small) }
                else { Text(named ? label : p.text("刷新", "Refresh")) }
            }
            .font(.footnote.weight(.medium))
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
        }
            .buttonStyle(.plain)
            .accessibilityLabel(label)
            .accessibilityIdentifier("cloud-refresh-" + agent.engine.rawValue)
            .disabled(working)
    }

    @MainActor private func load(_ engine: CloudEngine? = nil) async {
        guard !working, let account = state.workspace.account?.user_id else { return }
        if engine != nil { refreshing = engine; working = true; mutation += 1; error = nil }
        defer { if engine != nil { working = false; refreshing = nil } }
        let version = mutation
        do {
            let next = try await state.cloudClient.cloudAgents(engine: engine)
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

    // The endpoint replaces both roles. Queue the other card's edit and pair it
    // with the last confirmed selection only after the first write settles.
    private func save(_ role: CloudModelUse, _ selection: CloudSelection) {
        guard let account = state.workspace.account?.user_id, pending[role] == nil,
              !working || !pending.isEmpty, selection != (role == .chat ? chat : exec) else { return }
        // An invalidated pair needs two explicit choices before the first PATCH.
        func stageIfIncomplete(_ key: CloudModelUse, _ choice: CloudSelection) -> Bool {
            guard (key == .chat ? exec : chat) == nil else { return false }
            if key == .chat { chat = choice } else { exec = choice }
            return true
        }
        if !working && stageIfIncomplete(role, selection) { return }
        pending[role] = selection
        guard !working else { return }
        working = true
        error = nil
        mutation += 1
        let version = mutation
        let client = state.cloudClient
        Task { @MainActor in
            defer { pending.removeAll(); working = false; mutation += 1 }
            while let (key, choice) = pending.first {
                defer { pending[key] = nil }
                if stageIfIncomplete(key, choice) { continue }
                do {
                    guard let chat = catalog?.validated(key == .chat ? choice : chat),
                          let exec = catalog?.validated(key == .execution ? choice : exec)
                    else { throw CloudFailure.invalidSelection }
                    let next = try await client.saveCloudPreferences(chat: chat, exec: exec, complete: false)
                    guard account == state.workspace.account?.user_id, mutation == version else { return }
                    apply(next)
                    state.applyCloudReceipt(next.setup, account: account)
                    if !next.setup.user_managed_models || next.setup.needsSetup { return }
                } catch SkiffError.expired {
                    if account == state.workspace.account?.user_id { state.cloudSessionExpired() }
                    return
                } catch {
                    guard account == state.workspace.account?.user_id, mutation == version else { return }
                    let reason = (error as? CloudFailure).map { p.cloudError($0) }
                    state.showLocalToast(zh: reason ?? "模型保存失败，请重试。",
                                         en: reason ?? "Couldn’t save the model. Try again.",
                                         resourceType: "device", resourceID: "cloud", error: true)
                    switch error as? CloudFailure {
                    case .platformManaged, .setupRequired: state.refreshCloudWorkspace(); return
                    case .invalidSelection, .agentMissing: refresh += 1
                    default: break
                    }
                }
            }
        }
    }

    private func mutate(complete: Bool = false, remove: CloudEngine? = nil, confirmed: Bool = false) {
        guard !working, let account = state.workspace.account?.user_id, let catalog else { return }
        if confirmed && (confirm != nil) { confirm = nil }
        let client = state.cloudClient
        let selectedChat = chat
        let selectedExec = exec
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

private struct CloudModelFields: View {
    @EnvironmentObject private var p: Preferences
    let role: CloudModelUse
    let catalog: CloudCatalog
    let selection: CloudSelection?
    var onboarding = false
    var switching = false
    let change: (CloudSelection) -> Void

    var body: some View {
        if onboarding { CloudFormCard { fields } }
        else { ProfileGroup { fields } }
    }

    @ViewBuilder private var fields: some View {
        let agent = catalog.selectable.first { $0.engine.rawValue == selection?.engine }
        let model = agent?.models.first { $0.id == selection?.model }
        let levels = model?.supported_thinking_levels ?? []
        let prefix = role == .chat ? "cloud-chat" : "cloud-exec"
        option(p.text("智能体", "Agent"), agent?.title, id: prefix + "-engine") {
            ForEach(catalog.selectable) { row in
                Button(row.title) { if row.engine != agent?.engine, let next = catalog.selection(role, engine: row) { change(next) } }
            }
        }
        if !onboarding { ProfileSeparator() }
        if let agent {
            option(p.text("模型", "Model"), model.map { $0.name ?? $0.id }, id: prefix + "-model", loading: switching) {
                ForEach(agent.models) { row in
                    Button(row.name ?? row.id) { change(agent.selection(for: row, keeping: selection?.thinking)) }
                }
            }
        } else if !onboarding {
            option(p.text("模型", "Model"), nil, id: prefix + "-model", adjustable: false) { EmptyView() }
        }
        if !levels.isEmpty, let selection {
            if !onboarding { ProfileSeparator() }
            option(p.text("思考强度", "Thinking"), levelLabel(selection.thinking, in: levels), id: prefix + "-thinking", loading: switching) {
                ForEach(levels, id: \.self) { level in
                    Button(levelLabel(level, in: levels)) {
                        var next = selection; next.thinking = level; change(next)
                    }
                }
            }
        } else if !onboarding {
            ProfileSeparator()
            option(p.text("思考强度", "Thinking"), p.text("不可调节", "Not adjustable"),
                   id: prefix + "-thinking", loading: switching, adjustable: false) { EmptyView() }
        }
    }

    private func levelLabel(_ level: String, in levels: [String]) -> String {
        let label = p.thinking(level)
        if !label.isEmpty { return label }
        let index = (levels.firstIndex(of: level) ?? 0) + 1
        return p.text("档位 \(index)", "Level \(index)")
    }

    private func option<Options: View>(_ label: String, _ value: String?, id: String,
                                       loading: Bool = false, adjustable: Bool = true,
                                       @ViewBuilder options: () -> Options) -> some View {
        let display = loading ? p.text("加载中…", "Loading...") : value ?? p.text("请选择", "Select")
        return Menu(content: options) {
            VStack(alignment: .leading, spacing: 6) {
                if onboarding {
                    Text(label).font(.system(size: 12.5, weight: .medium)).foregroundStyle(SkiffTheme.inkMuted)
                }
                HStack(spacing: 10) {
                    if !onboarding {
                        Text(label).foregroundStyle(SkiffTheme.muted).fixedSize()
                        Spacer(minLength: 0)
                    }
                    if loading { ProgressView().controlSize(.small).tint(SkiffTheme.muted) }
                    Text(display).foregroundStyle(loading || !adjustable ? SkiffTheme.muted : SkiffTheme.ink).lineLimit(1)
                    if onboarding { Spacer(minLength: 0) }
                    if !loading && adjustable {
                        Image(systemName: "chevron.down").font(.system(size: 10, weight: .semibold)).foregroundStyle(SkiffTheme.muted)
                    }
                }
                .font(.system(size: 14)).padding(.horizontal, 12).frame(minHeight: onboarding ? 40 : 44)
                .background {
                    if onboarding {
                        RoundedRectangle(cornerRadius: 8).fill(SkiffTheme.card)
                            .strokeBorder(SkiffTheme.line, lineWidth: 1)
                    }
                }
            }.contentShape(Rectangle())
        }
        .disabled(loading || !adjustable)
        .accessibilityLabel(label).accessibilityValue(display).accessibilityIdentifier(id)
    }
}

@MainActor final class CloudLoginState: ObservableObject {
    enum Issue { case failed, expired, canceled, callback, network }
    @Published private(set) var engine: CloudEngine?
    @Published private(set) var session: CloudLoginSession?
    @Published private(set) var busy = false
    @Published private(set) var submitted = false
    @Published private(set) var issue: Issue?
    private var closed = false
    var isOpen: Bool { !closed }
    private var pollingStarted = false
    private var polls = 0
    private var networkFailures = 0

    func start(_ engine: CloudEngine, client: any CloudClient, usable: @escaping () -> Bool,
               accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, session == nil, usable() else { return }
        self.engine = engine
        pollingStarted = false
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

    func accept(_ next: CloudLoginSession, completed: (CloudEngine, CloudCatalog?) -> Void) {
        guard !closed, next.engine == engine, session == nil || session?.session_id == next.session_id else { return }
        networkFailures = 0
        session = next.status == .pending ? next : nil
        switch next.status {
        case .pending: break
        case .completed:
            closed = true
            completed(next.engine, next.agents)
        case .expired: issue = .expired
        case .canceled: issue = .canceled
        case .failed: issue = .failed
        }
    }

    // The workspace may refresh before the login GET returns (e.g. after Safari).
    func reconcile(_ catalog: CloudCatalog, completed: (CloudEngine, CloudCatalog?) -> Void) {
        guard !closed, !busy, let pending = session,
              catalog.loggedIn.contains(where: { $0.engine == pending.engine }) else { return }
        closed = true
        session = nil
        completed(pending.engine, catalog)
    }

    func poll(client: any CloudClient, usable: () -> Bool, accept: (CloudLoginSession) async -> Void, modeChanged: () -> Void, expiredIdentity: () -> Void) async {
        guard !Task.isCancelled, session != nil else { return }
        // SwiftUI cancels this task when inactive. Only a restart skips the first delay.
        var resuming = pollingStarted
        pollingStarted = true
        while !Task.isCancelled, !closed, usable(), let previous = session, let id = previous.pendingID {
            let wait = networkFailures > 0 ? min(15, 2 << min(networkFailures, 3)) : (polls < 5 ? 2 : 4)
            let immediate = resuming
            resuming = false
            if !immediate {
                do { try await Task.sleep(for: .seconds(wait)) } catch { return }
            }
            guard !Task.isCancelled, !closed, usable(), session?.pendingID == id else { return }
            guard !busy else { continue }
            if !immediate, let deadline = previous.deadline, deadline <= .now {
                session = nil; issue = .expired
                _ = try? await client.cancelCloudLogin(id)
                return
            }
            do {
                polls += 1
                let next = try await client.cloudLogin(id)
                guard !Task.isCancelled, !closed, !busy, usable(), session?.pendingID == id else { continue }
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
    let catalog: CloudCatalog
    let initialEngine: CloudEngine?
    let reauthorizing: Bool
    let preview: Bool
    let canUseClient: () -> Bool
    let expiredIdentity: () -> Void
    let completed: (CloudEngine, CloudCatalog?) -> Void
    let modeChanged: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if flow.engine == nil {
                        let installed = catalog.installed.filter { !$0.logged_in }
                        CloudAgentTiles(agents: installed, layout: .init(width: 0, agentCount: installed.count)) { start($0.engine) }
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
        .navigationTitle(flow.engine?.title ?? p.text("添加可用 Agent", "Add an agent"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) {
                    flow.close(client: client, usable: canUseClient)
                    dismiss()
                }
                .accessibilityIdentifier("cloud-cancel-login")
            }
        }
        .skiffSheetNavigation()
        .overlay { if phase != .active { SkiffTheme.canvas.ignoresSafeArea() } }
        .task { if let initialEngine, flow.engine == nil { start(initialEngine) } }
        .task(id: phase == .active ? flow.session?.pendingID : nil) {
            if phase == .active { await flow.poll(client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity) }
        }
        .onChange(of: phase == .active && !flow.busy && catalog.loggedIn.contains { $0.engine == flow.session?.engine }) { _, signedIn in
            if signedIn && !reauthorizing && canUseClient() { flow.reconcile(catalog, completed: completed) }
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
        flow.accept(next, completed: completed)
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
