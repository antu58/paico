import SwiftUI
import NetworkBasePush
import CryptoKit

// Only repeat idempotent reads. Cancellation belongs to the view or account epoch.
@MainActor
@discardableResult
func recoverRead(_ read: () async throws -> Bool) async -> Error? {
    var delay = 1
    while !Task.isCancelled {
        do {
            if try await read() { return nil }
        } catch {
            if case SkiffError.http(let code, _) = error {
                guard code == 408 || code == 429 || (500...599).contains(code) else { return error }
            } else if let tool = error as? DeviceToolFailure {
                guard [.offline, .unavailable, .timeout].contains(tool) else { return error }
            } else if !MobileConnectionFailure.isTransient(error) && !(error is URLError) { return error }
        }
        do { try await Task.sleep(for: .seconds(delay)) } catch { return error }
        delay = min(delay * 2, 30)
    }
    return CancellationError()
}

private struct ReadTrigger<Key: Equatable>: Equatable {
    let key: Key
    let revision: Int
    let active: Bool
    let owner: HostWorkspace.AccountScope?
}

private struct RecoveringRead<Key: Equatable>: ViewModifier {
    @EnvironmentObject var state: AppState
    @Environment(\.scenePhase) var phase
    let key: Key
    let read: @MainActor () async throws -> Bool

    func body(content: Content) -> some View {
        let trigger = ReadTrigger(key: key, revision: state.recoveryRevision,
                                  active: phase == .active && state.networkAvailable != false,
                                  owner: state.hosts?.account)
        content.task(id: trigger) {
            guard trigger.active else { return }
            do { try await Task.sleep(for: .milliseconds(120)) } catch { return }
            await recoverRead(read)
        }
    }
}

extension View {
    func recoveringRead<Key: Equatable>(id: Key, _ read: @escaping @MainActor () async throws -> Bool) -> some View {
        modifier(RecoveringRead(key: id, read: read))
    }
}

extension AppState {
    func refresh(automatic: Bool = false) async {
        await perform(automatic: automatic) { try await reload(refreshNodes: true, refreshTasks: true) }
    }
    func reload(refreshNodes: Bool = false, refreshTasks: Bool = false, refreshProfile: Bool = false, sessionIDs: Set<String> = []) async throws {
        try await endpoint.refresh(self, refreshNodes: refreshNodes, refreshTasks: refreshTasks, refreshProfile: refreshProfile, sessionIDs: sessionIDs)
    }
    func registerDevice(_ account: Account) async throws {
        guard let session else { throw SkiffError.expired }
        let id = DeviceIdentity.id(installation: preferences.installationID, origin: session.origin, subject: account.subject)
        let api = DeviceAPI(repository: repository)
        let name = UIDevice.current.model + " · " + String(id.suffix(6))
        if localNodeID != id {
            if !explicitLogin && preferences.hasRegisteredDevice(id) {
                struct DeviceID: Decodable { let node_id: String }
                let nodes: [DeviceID] = try await repository.get(Repository.base + "/nodes")
                if !nodes.contains(where: { $0.node_id == id }) { deviceRemoved = true }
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
    }
    func startAuthRefresh() {
        guard sceneActive, authRefreshTask == nil, !preview, let identity = session,
              admission.phase != .cancelling, admission.phase != .cancelFailed else { return }
        let service = auth
        authRefreshTask = Task { [weak self] in
            while !Task.isCancelled {
                do {
                    let value = try await service.validSession()
                    // SSE cannot drive a delta until the first reload installs an account and cursor.
                    var delay = 1
                    while !Task.isCancelled {
                        guard self?.workspace.account == nil, self?.admission.blocked == false else { break }
                        try await Task.sleep(for: .seconds(delay))
                        guard let self else { return }
                        if self.busy { for await busy in self.$busy.values where !busy { break } }
                        guard !Task.isCancelled, self.sceneActive, self.session == identity else { return }
                        guard self.workspace.account == nil, !self.admission.blocked else { break }
                        await self.refresh(automatic: true)
                        delay = min(delay * 2, 30)
                    }
                    let refreshDelay = max(value.refreshToken == nil ? 1 : 5, value.expiresAt.timeIntervalSinceNow - (value.refreshToken == nil ? 0 : 120))
                    try await Task.sleep(for: .seconds(refreshDelay))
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
            stopSeatStream()
            flushDrafts()
            authRefreshTask?.cancel(); authRefreshTask = nil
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
        if !available { hosts?.disconnect() }
        networkAvailable = available
        if !available { (canvasHost as? CoreCanvasHost)?.suspendViews() }
        deviceTools.reconcile()
        if recovered && sceneActive { await recoverConnectedWorkspace(restartNode: true) }
    }

    // Foreground and network recovery are immediate invalidations, not retries of
    // a possibly suspended stream. A new generation resets both backoff loops.
    func recoverConnectedWorkspace(restartNode: Bool = false) async {
        guard sceneActive, session != nil, !preview else { return }
        recoveryRevision += 1
        if admission.watching {
            let wasPending = admission.phase == .pending
            stopSeatStream()
            let epoch = admission.epoch
            await refreshSeat(epoch: epoch)
            guard epoch == admission.epoch, sceneActive else { return }
            startSeatStream()
            if wasPending && admission.phase == .active { return }
        }
        if admission.blocked {
            if admission.phase == .checking { await refresh(automatic: true) }
            if admission.phase == .pending { startAuthRefresh() }
            return
        }
        stopNotifications()
        // Entering background already stops the node socket. A brief inactive
        // phase (e.g. a system sheet) must not interrupt an active file transfer.
        if restartNode || !transfers.connected { transfers.stopConnection(silent: true) }
        authRefreshTask?.cancel(); authRefreshTask = nil
        if let account = workspace.account {
            startNotifications()
            // The ready handshake normally owns recovery. Preserve an offline
            // fallback if the subscription cannot establish promptly.
            let generation = streamGeneration
            Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(450))
                guard let self, self.streamGeneration == generation, !self.notificationReady else { return }
                self.requestSync(workspace: true, transfers: true, immediate: true, refreshNodes: true,
                                 refreshTasks: true, refreshProfile: true, recoverStreams: true, refreshIdentity: true)
            }
            try? await registerDevice(account)
        } else {
            await refresh(automatic: true)
        }
        guard sceneActive else { return }
        startAuthRefresh()
        startNotifications()
    }

    func expireSession(_ expected: AuthSession) async {
        guard session == expected else { return }
        try? await auth.clear()
        guard session == expected else { return }
        await resetWorkspace().value
        error = SkiffError.expired
    }
    func startNotifications() {
        guard !admission.blocked, sceneActive, notificationTask == nil, !preview, let session,
              let account = transportAccount else { return }
        let generation = streamGeneration
        let lastEventID = lastNotificationEventID
        let stream = NotificationStream(gateway: gateway, transport: notificationTransport,
            viewIdentity: viewInstallation + ":" + viewScene, onViewReady: { [weak self] value in
                guard let self, self.streamGeneration == generation else { return }
                self.viewGeneration = value
                if self.activeConversation != nil { self.renewViewLease() }
            })
        let service = auth
        notificationTask = Task { [weak self] in
            await stream.run(token: session.token, userID: account.user_id, expiresAt: session.expiresAt, lastEventID: lastEventID, auth: service) { [weak self] signal in
                guard let self, !Task.isCancelled, self.session == session, self.streamGeneration == generation else { return }
                await self.handleNotificationSignal(signal, session: session)
            }
        }
    }
    func handleNotificationSignal(_ signal: NotificationSignal, session: AuthSession) async {
        if let hosts, let account = hosts.account, self.session == session,
           account.userID == transportAccount?.user_id, sceneActive, networkAvailable != false {
            if case .ready = signal { saveGuideDismissal() }
            if hosts.receive(signal, from: account), case .changed = signal {
                requestSync(workspace: true, transfers: false, refreshNodes: true)
            }
        }
        switch signal {
        case .ready:
            if !notificationReady {
                recoveryRevision += 1
                observe(.connected)
            }
            topics.recheck = activeConversation
            for bot in topics.loaded.keys { topics.invalidate(bot) }
            notificationReady = true
            (canvasHost as? CoreCanvasHost)?.refresh()
            requestSync(workspace: true, transfers: true, refreshNodes: true, refreshTasks: true, refreshProfile: true, recoverStreams: true, refreshIdentity: true,
                        sessionIDs: Set([activeConversation].compactMap { $0 }))
        case .resyncRequired:
            revision += 1
            workspace.cursor = nil
            lastNotificationEventID = nil
            fallthrough
        case .disconnected:
            if notificationReady { observe(.disconnected) }
            viewGeneration = ""
            viewLeaseTask?.cancel()
            notificationReady = false
        case .expired:
            await expireSession(session)
        case .changed(let event):
            await receiveWorkspaceEvent(event)
        }
    }
    func receiveWorkspaceEvent(_ event: WorkspaceEvent) async {
        if let account = transportAccount, event.user_id != account.user_id { return }
        if event.type == "token_usage.updated" { usageRefresh += 1; return }
        if event.type == "cloud_storage.updated" { return }
        if event.type == "canvas.updated" {
            guard let host = canvasHost as? CoreCanvasHost, event.user_id == host.scope.account,
                  event.resource_type == "canvas", event.payload.session_id == host.scope.session,
                  event.resource_id == event.payload.message_id, let version = event.payload.version,
                  host.row(event.resource_id)?.canvasCandidate?.version == version else { return }
            lastNotificationEventID = event.event_id
            host.refresh(event.resource_id)
            return
        }
        if event.type == "question.updated", event.resource_type == "session" {
            if let task = event.payload.task_id, let activity = event.payload.activity_id, let status = event.payload.status {
                settleDecision(sessionID: event.resource_id, task: task, activity: activity, status: status)
            }
        }
        lastNotificationEventID = event.event_id
        if event.type == "session.updated", let activity = event.payload.runtime_activity,
           let index = conversations.firstIndex(where: { $0.id == event.resource_id && $0.revision == nil }) {
            conversations[index].runtime_activity = activity
        }
        if event.type.hasPrefix("chat.stream.") {
            let id = event.resource_id
            if let chat = chatConversation(id) {
                guard chat.botID == event.payload.bot_id else { return }
                if let current = chat.turn_revision {
                    guard let incoming = event.payload.turn_revision, incoming >= current,
                          incoming > current || chat.active_turn_id == event.payload.turn_id else { return }
                }
            }
            if let turn = event.payload.turn_id, liveChatStreams.entries[id]?.stream.turn_id != turn,
               conversations.first(where: { $0.id == id })?.history.persisted(turn, messageID: event.payload.message_id) == true {
                liveChatStreams.retire(id, turn: turn)
                return
            }
            let previousStream = liveChatStreams.entries[id]
            let turnChanged = previousStream?.stream.turn_id != event.payload.turn_id
            var streams = liveChatStreams
            let started = event.type == "chat.stream.start" && transportAccount != nil && notificationReady && networkAvailable != false
            let accepted = streams.event(event, start: started ? .now : nil)
            guard accepted, let turn = event.payload.turn_id else { return }
            liveChatStreams = streams
            observe(.stream(previousStream, streams.entries[id], started: started, delta: event.type == "chat.stream.delta"))
            if event.type == "chat.stream.end" {
                if event.payload.status == "failed" { observe(.failure) }
                if streams.entries[id]?.visible != true, let index = conversations.firstIndex(where: { $0.id == id }),
                   conversations[index].active_turn_id == turn {
                    conversations[index].active_turn_id = nil
                }
                // End is emitted only after the durable commit. Keep the bubble
                // until this targeted request atomically installs the message.
                requestSync(workspace: true, transfers: false, refreshIdentity: true, sessionIDs: [id])
                return
            }
            let gap = streams.entries[id]?.needsRecovery == true && (turnChanged || previousStream?.needsRecovery != true)
            if turnChanged || gap {
                if let index = conversations.firstIndex(where: { $0.id == id }) {
                    conversations[index].active_turn_id = turn
                    conversations[index].status = "running"
                }
                requestSync(workspace: true, transfers: false, recoverStreams: gap, sessionIDs: [id])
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
            let nodes = ["node", "node_agent", "bot"].contains(event.resource_type) || event.type.hasPrefix("node.") || event.type.hasPrefix("bot.")
            let tasks = event.refreshesTasks
            let profile = event.refreshesProfile
            let changedSession = event.resource_type == "session" ? event.resource_id : event.payload.session_id
            if event.user_id == workspace.account?.user_id, ["session.updated", "message.created"].contains(event.type),
               let bot = event.payload.bot_id ?? chatConversation(changedSession)?.botID {
                if event.type == "session.updated", changedSession == activeConversation { topics.recheck = changedSession }
                topics.invalidate(bot)
            }
            requestSync(workspace: event.type != "transfer.updated", transfers: event.type == "transfer.updated", refreshNodes: nodes,
                        refreshTasks: tasks, refreshProfile: profile,
                        refreshIdentity: event.type == "attachment.updated",
                        sessionIDs: Set(changedSession.map { [$0] } ?? []))
        }
    }
    var viewInstallation: String {
        String(SHA256.hash(data: Data(preferences.installationID.utf8)).map { String(format: "%02x", $0) }.joined().prefix(32))
    }
    func composerTyping(_ session: String?) {
        if typingSession == session && (session == nil || Date.now.timeIntervalSince(typingUpdated) < 2) { return }
        typingSession = session
        typingUpdated = .now
        renewViewLease()
    }

    func viewingLatest(_ id: String) -> Bool {
        guard sceneActive, activeConversation == id, !readingEarlier, let chat = chatConversation(id) else { return false }
        return chat.window == nil && chat.history_pending != true
    }

    func setReadingEarlier(_ value: Bool, session id: String, owner: UUID) {
        guard activeConversation == id, conversationOwner == owner, value != readingEarlier else { return }
        readingEarlier = value
        renewViewLease()
        if !value, viewingLatest(id), chatConversation(id)?.unread == true {
            Task { if viewingLatest(id) { await markConversationRead(id) } }
        }
    }

    func renewViewLease() {
        viewLeaseTask?.cancel()
        guard !viewGeneration.isEmpty, sceneActive, !preview else { return }
        let generation = viewGeneration
        viewLeaseTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.viewGeneration == generation, self.sceneActive else { return }
                self.viewSequence += 1
                let visible = UIApplication.shared.isProtectedDataAvailable && UIApplication.shared.applicationState == .active
                    ? self.activeConversation.flatMap { self.viewingLatest($0) ? $0 : nil } ?? "" : ""
                try? await self.repository.reportView(self.viewInstallation, scene: self.viewScene, generation: generation,
                                                      sequence: self.viewSequence, session: visible,
                                                      typing: self.typingSession == visible && Date.now.timeIntervalSince(self.typingUpdated) < 4)
                guard !visible.isEmpty else { return }
                do { try await Task.sleep(for: .seconds(12)) } catch { return }
            }
        }
    }
    func stopNotifications() {
        hosts?.disconnect()
        viewGeneration = ""
        viewLeaseTask?.cancel()
        viewLeaseTask = nil
        streamGeneration += 1
        notificationTask?.cancel(); notificationTask = nil
        syncTask?.cancel(); syncTask = nil
        notificationReady = false
        pendingWorkspace = false; pendingTransfers = false; pendingNodes = false; pendingTasks = false; pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessions.removeAll()
    }
    func requestSync(workspace: Bool, transfers: Bool, immediate: Bool = false,
                             refreshNodes: Bool = false, refreshTasks: Bool = false, refreshProfile: Bool = false, recoverStreams: Bool = false, refreshIdentity: Bool = false, sessionIDs: Set<String> = []) {
        guard !preview, let session, transportAccount != nil else { return }
        pendingWorkspace = pendingWorkspace || workspace
        pendingTransfers = pendingTransfers || transfers
        pendingNodes = pendingNodes || refreshNodes
        pendingTasks = pendingTasks || refreshTasks
        pendingProfile = pendingProfile || refreshProfile
        pendingStreams = pendingStreams || recoverStreams
        pendingIdentity = pendingIdentity || refreshIdentity
        pendingSessions.formUnion(sessionIDs)
        if recoverStreams { pendingSessions.formUnion(localSends.map(\.sessionID)) }
        // Early SSE signals coalesce here until the snapshot installs its cursor.
        guard sceneActive, self.workspace.account != nil, syncTask == nil else { return }
        let generation = streamGeneration
        syncTask = Task { [weak self] in
            var delay = 100
            var urgent = immediate
            var paused: [String: LiveChatStreams.Entry] = [:]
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
                let refreshTasks = self.pendingTasks
                let refreshProfile = self.pendingProfile
                let recoverStreams = self.pendingStreams
                let refreshIdentity = self.pendingIdentity
                var sessionIDs = self.pendingSessions
                self.pendingWorkspace = false; self.pendingTransfers = false
                self.pendingNodes = false; self.pendingTasks = false; self.pendingProfile = false; self.pendingStreams = false; self.pendingIdentity = false; self.pendingSessions.removeAll()
                let revision = self.revision
                do {
                    if recoverStreams && self.workspace.cursor != nil {
                        let before = self.liveChatStreams.entries
                        let active = try await self.repository.activeChatStreams()
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        var streams = self.liveChatStreams
                        streams.restore(active, previous: before)
                        paused = before.filter { $0.value.thinking != nil }
                        self.liveChatStreams = streams
                        sessionIDs.formUnion(before.keys)
                        sessionIDs.formUnion(active.map(\.session_id))
                    }
                    if refreshWorkspace {
                        let ended = self.liveChatStreams.terminalTurns
                        let checkedTurns = self.liveChatStreams.activeTurns
                        sessionIDs.formUnion(ended.keys)
                        let baseTools = AppState.deviceToolSnapshots(self.workspace.nodes)
                        var base = self.syncBase
                        if refreshIdentity {
                            guard let account = try await self.readIdentity() else { return }
                            guard account.user_id == base.account?.user_id else { throw SkiffError.expired }
                            base.account = account
                        }
                        let fresh = try await self.loadWorkspace(from: base, refreshNodes: refreshNodes, refreshTasks: refreshTasks,
                            refreshProfile: refreshProfile, sessionIDs: sessionIDs, canCommit: {
                                self.streamGeneration == generation && revision == self.revision && !self.busy
                            })
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        if revision == self.revision && !self.busy {
                            try await self.applySnapshot(fresh, endedBeforeRequest: ended, checkedTurns: checkedTurns, refreshedTasks: refreshTasks, baseTools: baseTools)
                            if !paused.isEmpty, !Task.isCancelled, !self.pendingStreams, self.notificationReady, self.networkAvailable != false {
                                self.liveChatStreams.resumeThinking(previous: paused)
                            }
                            paused.removeAll()
                        } else {
                            self.pendingWorkspace = true
                            self.pendingNodes = self.pendingNodes || refreshNodes
                            self.pendingTasks = self.pendingTasks || refreshTasks
                            self.pendingProfile = self.pendingProfile || refreshProfile
                            self.pendingIdentity = self.pendingIdentity || refreshIdentity
                            self.pendingSessions.formUnion(sessionIDs)
                        }
                    }
                    if refreshTransfers {
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        await self.transfers.refresh()
                    }
                    for id in self.pendingReads.keys.sorted() {
                        guard !Task.isCancelled, self.streamGeneration == generation, self.session == session else { return }
                        do {
                            try await self.recordConversationRead(id)
                        } catch {
                            if MobileConnectionFailure.isTransient(error) || (error as? SkiffError) == .expired { throw error }
                            self.pendingReads[id] = nil
                        }
                    }
                    delay = 100
                } catch SkiffError.expired {
                    if !Task.isCancelled, self.streamGeneration == generation { await self.expireSession(session) }
                    return
                } catch {
                    guard !Task.isCancelled, self.streamGeneration == generation else { return }
                    // A new event can request a fresh projection. Never replay a permanent client error.
                    if case SkiffError.http(let status, _) = error, (400..<500).contains(status),
                       status != 408, status != 429 {
                        if self.pendingWorkspace || self.pendingTransfers { continue }
                        self.syncTask = nil
                        return
                    }
                    // Keep the visible snapshot; retry even when no new event comes.
                    self.pendingWorkspace = self.pendingWorkspace || refreshWorkspace
                    self.pendingTransfers = self.pendingTransfers || refreshTransfers
                    self.pendingNodes = self.pendingNodes || refreshNodes
                    self.pendingTasks = self.pendingTasks || refreshTasks
                    self.pendingProfile = self.pendingProfile || refreshProfile
                    self.pendingStreams = self.pendingStreams || recoverStreams
                    self.pendingIdentity = self.pendingIdentity || refreshIdentity
                    self.pendingSessions.formUnion(sessionIDs)
                    delay = min(15_000, max(1000, delay * 2))
                }
                guard self.streamGeneration == generation, !Task.isCancelled else { return }
                if !self.pendingWorkspace && !self.pendingTransfers && self.pendingReads.isEmpty { self.syncTask = nil; return }
            }
        }
    }
    static func deviceToolSnapshots(_ nodes: [Node]) -> [String: [DeviceTool]] {
        Dictionary(nodes.filter(\.showsDeviceTools).map { ($0.id, $0.tools ?? []) }, uniquingKeysWith: { first, _ in first })
    }

    func applySnapshot(_ snapshot: Workspace, endedBeforeRequest: [String: String] = [:], checkedTurns: [String: String] = [:], refreshedTasks: Bool = false, baseTools: [String: [DeviceTool]] = [:]) async throws {
        var fresh = snapshot
        fresh.hideSystemSkills()
        let tasksChanged = refreshedTasks || fresh.tasks != workspace.tasks
        let skillsChanged = fresh.skills != workspace.skills
        let skillIDsChanged = Set(fresh.skills.map(\.id)) != Set(workspace.skills.map(\.id))
        // A completion event can precede the response to another in-flight mutation.
        // Never resurrect a deleted identity from that older snapshot.
        fresh.bots.removeAll { deletedBotIDs.contains($0.id) }
        fresh.sessions.removeAll { deletedBotIDs.contains($0.botID) }
        for id in deletedBotIDs { fresh.botDetails.removeValue(forKey: id) }
        if workspace.account?.user_id == fresh.account?.user_id, workspace.account?.subject == fresh.account?.subject {
            let byID = Dictionary(conversations.map { ($0.id,$0) }, uniquingKeysWith: { first, _ in first })
            for index in fresh.sessions.indices {
                if let row = byID[fresh.sessions[index].id], fresh.sessions[index].older(than: row) { fresh.sessions[index] = row }
            }
        }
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
        let accountSwitched = previousAccountID != nil && (previousAccountID != nextAccountID || workspace.account?.subject != fresh.account?.subject)
        let profileChanged = workspace.profile != fresh.profile
        if previousAccountID != nextAccountID || workspace.account?.subject != fresh.account?.subject {
            deviceTools.detach()
            if previousAccountID != nil { clearAttachmentReferences() }
        } else {
            let lastTools = AppState.deviceToolSnapshots(workspace.nodes)
            for index in fresh.nodes.indices where fresh.nodes[index].showsDeviceTools {
                let node = fresh.nodes[index]
                // Keep the latest receipt across deltas that omitted nodes, or an older response still in flight.
                if let last = lastTools[node.id], node.tools?.isEmpty != false || baseTools[node.id] == node.tools {
                    fresh.nodes[index].tools = last.isEmpty ? node.tools : last
                }
            }
        }
        if accountSwitched {
            workspaceActionsInFlight.removeAll()
            media.reset()
            sessionCleanup = nil
            conversations = []
            await userAvatarCache.clearAll()
            guard currentSession == session else { return }
        }
        if workspace.notifications != fresh.notifications { notificationRevision += 1 }
        if !preview, profileChanged, let profile = fresh.profile, profile.user_id == nextAccountID,
           profile.default_locale != nil, preferences.language != profile.regionLanguage {
            preferences.language = profile.regionLanguage
        }
        if !accountSwitched, previousAccountID != nil { observe(.workers(fresh.workers)) }
        if workspace != fresh { workspace = fresh }
        deviceTools.reconcile()
        if accountSwitched || profileChanged {
            let targetUserID = fresh.profile?.user_id ?? nextAccountID ?? ""
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: fresh.profile?.avatar_sha256)
            }
            guard currentSession == session else { return }
            userAvatarVersion += 1
        }
        if tasksChanged { taskRevision += 1 }
        if skillsChanged { reconcileRecommendedSkills() }
        let deleting = Set(fresh.bots.filter { $0.deleting_at != nil }.map(\.id))
        if deletingBotIDs != deleting { deletingBotIDs = deleting }
        for draft in Array(newChatDrafts.values) where !fresh.bots.contains(where: { $0.id == draft.botID && $0.deleting_at == nil }) {
            discardNewChat(draft.draftSessionId)
        }
        let deletingSessionIDs = Set(fresh.sessions.filter { $0.deleting_at != nil }.map(\.id))
        let actions = Set(fresh.notifications.filter { notice in
            notice.pending && (
                (notice.resource_type == "bot" && deletingBotIDs.contains(notice.resource_id)) ||
                (notice.resource_type == "session" && deletingSessionIDs.contains(notice.resource_id))
            )
        }.map(\.id))
        if pendingNotificationActions != actions { pendingNotificationActions = actions }
        restoreDraftsIfNeeded()
        // Node-only and other unrelated deltas must not overwrite freshly
        // read history, newly created local sessions or their draft state.
        var next: [Conversation]
        if let changed = fresh.sessionChanges {
            next = conversations.filter { !changed.contains($0.id) }
            next.append(contentsOf: fresh.sessions.filter { changed.contains($0.id) })
            next.removeAll { conversation in deletedBotIDs.contains(conversation.botID) || !fresh.bots.contains(where: { $0.id == conversation.botID }) }
            next = Conversation.ordered(next, byPriority: false)
        } else { next = fresh.sessions }
        // A workspace delta can beat the HTTP receipt. Only a projected used
        // session promotes; the backend omits unused attachment shells.
        observeAdmissions(next)
        for row in next where newChatDraft(for: row.id) != nil {
            guard !localSends.contains(where: { $0.sessionID == row.id }) else { continue }
            let admitted = row.hasHistory || row.foregroundBusy
            if admitted || !(row.draft_attachments ?? []).isEmpty || row.status != "idle" ||
                row.needs_you || row.unread || row.closed_at != nil || row.connector_kind != nil ||
                row.activeWorkers || row.source_bot_id != nil || row.collaboration_id != nil {
                promoteNewChat(row, admittedMessage: admitted)
            }
        }
        next.removeAll { newChatDraft(for: $0.id) != nil }
        for old in conversations where !next.contains(where: { $0.id == old.id }) &&
                old.is_main == nil && !old.hasHistory && !old.foregroundBusy && (fresh.sessionChanges?.contains(old.id) ?? true) {
            // Removing the final unsent attachment makes an unused shell
            // disappear from history; keep its composer local if still open.
            if activeConversation == old.id || !(old.draft_attachments ?? []).isEmpty { demoteEmptyChat(old) }
            if newChatDraft(for: old.id) != nil { attachmentDrafts[old.id]?.removeAll { $0.attachment != nil } }
        }
        attachmentShellByBot = attachmentShellByBot.filter { bot, id in
            next.contains { $0.botID == bot && $0.id == id && !$0.hasHistory && $0.closed_at == nil }
        }
        let live = Dictionary(next.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        for old in conversations where newChatDraft(for: old.id) == nil {
            if let row = live[old.id], row.sameHistory(as: old), row.deleting_at == nil { continue }
            forgetHistory(old.id)
            topics.invalidate(old.botID)
        }
        if let row = sessionCleanup?.row, live[row.id]?.revision != row.revision { sessionCleanup = nil }
        reconcileDrafts(next)
        let previous = Dictionary(conversations.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        for i in next.indices {
            let id = next[i].id
            if fresh.sessionChanges?.contains(id) != false {
                guard previous[id].map({ next[i].sameHistory(as: $0) }) != false else { continue }
                let history = previous[id]?.history
                if next[i].is_main == false, next[i].topic_status == nil {
                    next[i].topic_status = previous[id]?.topic_status
                    if next[i].archived { next[i].topic_status = "archived" }
                }
                next[i].messages = next[i].messages.mergingResources(from: history?.messages ?? [])
                next[i].mergeSplitDecisions(from: previous[id])
            }
            // A start may have arrived while the delta request was in flight.
            // Preserve that observed turn, never infer it from background status.
            if let entry = reconciledStreams.entries[id] {
                if entry.ended, !entry.visible, next[i].active_turn_id == entry.stream.turn_id {
                    next[i].active_turn_id = nil
                } else if !entry.ended,
                          (checkedTurns[id] != entry.stream.turn_id || next[i].active_turn_id == entry.stream.turn_id) {
                    next[i].active_turn_id = entry.stream.turn_id
                    next[i].status = "running"
                }
            }
        }
        if conversations != next {
            let removed = Set(conversations.map(\.id)).subtracting(next.map(\.id))
            if let id = canvasHost?.state.scope.session, removed.contains(id) || deletingSessionIDs.contains(id) { canvasHost = nil }
            localSends.removeAll { removed.contains($0.sessionID) || deletingSessionIDs.contains($0.sessionID) || deletingBotIDs.contains($0.bot.id) }
            if !accountSwitched { observe(.conversations(next)) }
            conversations = next
        }
        else { reconcileCollapsedConversations(); stopBlockedThinking() }
        bindMedia()
        if !localNodeID.isEmpty, !fresh.nodes.contains(where: { $0.id == localNodeID }) { deviceRemoved = true; transfers.stopConnection() }
        if let id = activeConversation, chatConversation(id) == nil { activeConversation = nil; conversationOwner = nil }
        if let id = activeConversation, chatConversation(id)?.window == nil, chatConversation(id)?.history_pending == true { try await loadHistory(id) }
        if let id = activeConversation, viewingLatest(id), chatConversation(id)?.unread == true, pendingReads[id] == nil {
            await markConversationRead(id)
        }
        if skillIDsChanged && recommendedSkillsLoaded, session == currentSession, revision == currentRevision,
           let catalog = try? await repository.recommendedSkills(), session == currentSession, revision == currentRevision {
            mergeRecommendedCatalog(catalog)
        }
        if let hosts {
            hosts.reconcileAcquisition(in: workspace)
            resolvePaiSetup()
        }
    }
}
