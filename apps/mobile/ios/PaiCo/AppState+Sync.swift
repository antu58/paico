import SwiftUI
import NetworkBasePush
import CryptoKit

// Heartbeat timestamps and mobile presence expiry emit no event. The parent
// view cancels this task on tab exit or suspension, including on detail pages.
enum DeviceRefresh {
    @MainActor static func run(interval: Duration = .seconds(25), request: () -> Void) async {
        while !Task.isCancelled {
            request()
            do { try await Task.sleep(for: interval) } catch { return }
        }
    }
}

extension AppState {
    func refresh(automatic: Bool = false) async {
        await perform(automatic: automatic) { try await reload(refreshNodes: true, refreshProjects: true) }
    }
    func reload(refreshNodes: Bool = false, refreshProjects: Bool = false, refreshProfile: Bool = false, sessionIDs: Set<String> = []) async throws {
        try await endpoint.refresh(self, refreshNodes: refreshNodes, refreshProjects: refreshProjects, refreshProfile: refreshProfile, sessionIDs: sessionIDs)
    }
    func registerDevice(_ account: Account) async throws {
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
    func startAuthRefresh() {
        guard sceneActive, authRefreshTask == nil, !preview, let identity = session else { return }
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
        networkAvailable = available
        deviceTools.reconcile()
        if recovered && sceneActive { await recoverConnectedWorkspace(restartNode: true) }
    }

    // Foreground and network recovery are immediate invalidations, not retries of
    // a possibly suspended stream. A new generation resets both backoff loops.
    func recoverConnectedWorkspace(restartNode: Bool = false) async {
        guard sceneActive, session != nil, !preview else { return }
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
                self.invalidateCloud()
                self.requestSync(workspace: true, transfers: true, immediate: true, refreshNodes: true,
                                 refreshProjects: true, refreshProfile: true, recoverStreams: true, refreshIdentity: true, refreshCloud: true)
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
        await userAvatarCache.clearAll()
        resetWorkspace()
        error = SkiffError.expired
    }
    func startNotifications() {
        guard sceneActive, notificationTask == nil, !preview, let session,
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
        switch signal {
        case .ready:
            clearMemorySaveHints()
            // Still close the snapshot-to-stream gap by cursor. Only skip
            // forcing an unchanged cloud domain on the very first handshake.
            let recent = initialCloudSnapshotAt.map { $0.duration(to: .now) < .seconds(2) } ?? false
            let freshCloud = firstHandshake && (recent || initialAccount != nil)
            firstHandshake = false
            initialCloudSnapshotAt = nil
            if !freshCloud { invalidateCloud() } else { invalidateCloud(.exec) }
            usageRefresh += 1
            notificationReady = true
            requestSync(workspace: true, transfers: true, refreshNodes: true, refreshProjects: true, refreshProfile: true, recoverStreams: true, refreshIdentity: true, refreshCloud: !freshCloud,
                        sessionIDs: Set([activeConversation].compactMap { $0 }))
        case .disconnected:
            viewGeneration = ""
            viewLeaseTask?.cancel()
            firstHandshake = false
            initialCloudSnapshotAt = nil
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
    func clearMemorySaveHint(for sessionID: String) {
        memorySaveHintTasks.removeValue(forKey: sessionID)?.cancel()
        memorySaveHintTokens.removeValue(forKey: sessionID)
        memorySaveHints.removeValue(forKey: sessionID)
    }
    func setMemorySaveHint(_ hint: MemorySaveHint, for sessionID: String, autoClearAfter duration: Duration?) {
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
    func applyMemorySaveStatusEvent(_ event: WorkspaceEvent) {
        let payload = event.payload
        let resource = event.resource_id.trimmingCharacters(in: .whitespacesAndNewlines)
        let sessionID = payload.session_id?.trimmingCharacters(in: .whitespacesAndNewlines) ?? resource
        guard event.resource_type == "session", !sessionID.isEmpty, resource.isEmpty || resource == sessionID,
              transportAccount == nil || transportAccount?.user_id == event.user_id else { return }
        if let bot = payload.bot_id, !bot.isEmpty, let row = chatConversation(sessionID), row.botID != bot { return }
        let raw = payload.summary?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let summary = raw.isEmpty ? nil : raw
        switch payload.status {
        case "saving":
            setMemorySaveHint(.saving, for: sessionID, autoClearAfter: memorySaveSavingTimeout)
        case "saved" where payload.changed == true:
            var count = payload.count.flatMap { $0 > 0 ? $0 : nil }
            let operation: String?
            switch payload.operation {
            case "add", "update", "forget": operation = payload.operation
            default:
                switch summary {
                case "已移除长期记忆", "Long-term memory removed.": operation = "forget"
                case "已更新长期记忆", "Long-term memory updated.": operation = "update"
                case "已保存长期记忆", "Long-term memory saved.": operation = "add"
                default: operation = nil
                }
            }
            if case .saved(let detail, let previous?, operation) = memorySaveHints[sessionID],
               operation != nil || detail == summary, let added = count, previous <= Int.max - added {
                count = previous + added
            }
            setMemorySaveHint(.saved(summary: summary, count: count, operation: operation), for: sessionID, autoClearAfter: memorySaveSavedDuration)
        case "noop", "rejected":
            let hint: MemorySaveHint = payload.status == "noop" ? .noop(summary) : .rejected(summary)
            setMemorySaveHint(hint, for: sessionID, autoClearAfter: memorySaveSavedDuration)
        case "idle", "saved":
            clearMemorySaveHint(for: sessionID)
        default: break
        }
    }
    func invalidateCloud(_ target: CloudTarget? = nil) {
        cloudDirectory.summaries.invalidate(target)
        if target == nil { cloudDirectory.directories.invalidate() }
        cloudRefresh += 1
    }

    func receiveWorkspaceEvent(_ event: WorkspaceEvent) async {
        if event.type == "token_usage.updated" { usageRefresh += 1; return }
        if event.type == "question.updated", event.resource_type == "session" {
            if let task = event.payload.task_id, let activity = event.payload.activity_id, let status = event.payload.status {
                settleDecision(sessionID: event.resource_id, task: task, activity: activity, status: status)
            }
        }
        if event.type == "memory.save.status" {
            applyMemorySaveStatusEvent(event)
            return
        }
        lastNotificationEventID = event.event_id
        if event.type == "session.updated", let activity = event.payload.runtime_activity,
           let index = conversations.firstIndex(where: { $0.id == event.resource_id }) {
            conversations[index].runtime_activity = activity
        }
        if event.type.hasPrefix("chat.stream.") {
            let id = event.resource_id
            if let turn = event.payload.turn_id, liveChatStreams.entries[id]?.stream.turn_id != turn,
               conversations.first(where: { $0.id == id })?.history.persisted(turn, messageID: event.payload.message_id) == true {
                liveChatStreams.retire(id, turn: turn)
                return
            }
            let previousStream = liveChatStreams.entries[id]
            let hadStream = previousStream != nil
            var streams = liveChatStreams
            let accepted = streams.event(event)
            if accepted {
                liveChatStreams = streams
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
            let cloud = event.type == "node.updated" && event.resource_id == "cloud"
            if cloud { invalidateCloud() }
            if event.type == "bot.updated" { invalidateCloud(.bot(event.resource_id)) }
            let projects = event.refreshesProjects
            let profile = event.refreshesProfile
            let changedSession = event.resource_type == "session" ? event.resource_id : event.payload.session_id
            requestSync(workspace: event.type != "transfer.updated", transfers: event.type == "transfer.updated", refreshNodes: nodes,
                        refreshProjects: projects, refreshProfile: profile,
                        refreshIdentity: event.type == "cloud_storage.updated" || event.type == "attachment.updated",
                        refreshCloud: cloud, sessionIDs: Set(changedSession.map { [$0] } ?? []))
        }
    }
    var viewInstallation: String {
        String(SHA256.hash(data: Data(preferences.installationID.utf8)).map { String(format: "%02x", $0) }.joined().prefix(32))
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
                    ? self.activeConversation ?? "" : ""
                try? await self.repository.reportView(self.viewInstallation, scene: self.viewScene, generation: generation,
                                                      sequence: self.viewSequence, session: visible)
                guard !visible.isEmpty else { return }
                do { try await Task.sleep(for: .seconds(12)) } catch { return }
            }
        }
    }
    func stopNotifications() {
        viewGeneration = ""
        viewLeaseTask?.cancel()
        viewLeaseTask = nil
        if notificationTask != nil { firstHandshake = false }
        initialCloudSnapshotAt = nil
        streamGeneration += 1
        notificationTask?.cancel(); notificationTask = nil
        syncTask?.cancel(); syncTask = nil
        notificationReady = false
        clearMemorySaveHints()
        pendingWorkspace = false; pendingTransfers = false; pendingNodes = false; pendingCloud = false; pendingProjects = false; pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessions.removeAll()
    }
    func requestSync(workspace: Bool, transfers: Bool, immediate: Bool = false,
                             refreshNodes: Bool = false, refreshProjects: Bool = false, refreshProfile: Bool = false, recoverStreams: Bool = false, refreshIdentity: Bool = false, refreshCloud: Bool = false, sessionIDs: Set<String> = []) {
        guard !preview, let session, transportAccount != nil else { return }
        pendingWorkspace = pendingWorkspace || workspace
        pendingTransfers = pendingTransfers || transfers
        pendingNodes = pendingNodes || refreshNodes
        pendingCloud = pendingCloud || refreshCloud
        pendingProjects = pendingProjects || refreshProjects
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
                        let baseTools = AppState.deviceToolSnapshots(self.workspace.nodes)
                        var fresh = try await self.repository.loadChanges(from: self.syncBase, refreshNodes: refreshNodes, refreshProjects: refreshProjects, refreshProfile: refreshProfile, refreshCloud: refreshCloud, sessionIDs: sessionIDs)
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
    static func deviceToolSnapshots(_ nodes: [Node]) -> [String: [DeviceTool]] {
        Dictionary(nodes.filter(\.showsDeviceTools).map { ($0.id, $0.tools ?? []) }, uniquingKeysWith: { first, _ in first })
    }

    func applySnapshot(_ snapshot: Workspace, endedBeforeRequest: [String: String] = [:], checkedTurns: [String: String] = [:], refreshedProjects: Bool = false, baseTools: [String: [DeviceTool]] = [:]) async throws {
        var fresh = snapshot
        fresh.hideSystemSkills()
        let projectsChanged = refreshedProjects || fresh.projects != workspace.projects || fresh.tasks != workspace.tasks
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
        let accountSwitched = previousAccountID != nil && (previousAccountID != nextAccountID || workspace.account?.subject != fresh.account?.subject)
        let profileChanged = workspace.profile != fresh.profile
        if previousAccountID != nextAccountID || workspace.account?.subject != fresh.account?.subject {
            deviceTools.detach()
            clearMemorySaveHints()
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
            conversations = []
            await userAvatarCache.clearAll()
            guard currentSession == session else { return }
        }
        if workspace.notifications != fresh.notifications { notificationRevision += 1 }
        if !preview, profileChanged, let profile = fresh.profile, profile.user_id == nextAccountID,
           profile.default_locale != nil, preferences.language != profile.regionLanguage {
            preferences.language = profile.regionLanguage
        }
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
        if projectsChanged { projectHistoryRevision += 1 }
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
            next.sort {
                let a = $0.last_message_at ?? "", b = $1.last_message_at ?? ""
                return a == b ? $0.id < $1.id : a > b
            }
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
        let oldRows = Dictionary(conversations.map { ($0.id, $0.messages) }, uniquingKeysWith: { first, _ in first })
        for i in next.indices {
            let id = next[i].id
            if fresh.sessionChanges?.contains(id) != false {
                next[i].messages = next[i].messages.mergingResources(from: oldRows[id] ?? [])
            }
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
        if conversations != next {
            let removed = Set(conversations.map(\.id)).subtracting(next.map(\.id))
            localSends.removeAll { removed.contains($0.sessionID) || deletingSessionIDs.contains($0.sessionID) || deletingBotIDs.contains($0.bot.id) }
            for id in removed.union(deletingSessionIDs) { clearMemorySaveHint(for: id) }
            conversations = next
        }
        else { reconcileCollapsedConversations() }
        if !localNodeID.isEmpty, !fresh.nodes.contains(where: { $0.id == localNodeID }) { deviceRemoved = true; transfers.stopConnection() }
        if let id = activeConversation, chatConversation(id) == nil { activeConversation = nil; conversationOwner = nil }
        if let id = activeConversation, chatConversation(id)?.history_pending == true { try await loadHistory(id) }
        if let id = activeConversation, conversations.first(where: { $0.id == id })?.unread == true,
           !pendingReadIDs.contains(id) {
            await markConversationRead(id)
        }
        if skillIDsChanged && recommendedSkillsLoaded, session == currentSession, revision == currentRevision,
           let catalog = try? await repository.recommendedSkills(), session == currentSession, revision == currentRevision {
            mergeRecommendedCatalog(catalog)
        }
    }
}
