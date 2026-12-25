import Foundation

extension AppState {
    // One request supplies both the host snapshot and the existing workspace.
    // The host cursor cannot advance if the conversation projection is invalid.
    func loadWorkspace(from previous: Workspace, refreshNodes: Bool = false, refreshTasks: Bool = false,
                       refreshProfile: Bool = false,
                       sessionIDs: Set<String> = [], canCommit: () -> Bool = { true }) async throws -> Workspace {
        guard let hosts, let account = previous.account, let owner = hosts.account, account.user_id == owner.userID,
              let session, owner.origin == session.origin else { throw SkiffError.expired }
        let original = workspace.cursor
        if previous.cursor != hosts.cursor { hosts.requireFull() }
        var result: Workspace?
        try await hosts.refresh(allowDisconnected: true, forceNodes: refreshNodes, validate: { data, page, _ in
            guard canCommit(), self.session == session, self.workspace.cursor == original else { throw CancellationError() }
            let projection = try page.projection(data)
            result = projection.applying(to: previous)
        }) { path in
            var request = path
            if path.contains("/delta?") {
                let extra = [refreshProfile ? "profile" : nil, refreshTasks ? "tasks" : nil].compactMap { $0 }
                if !extra.isEmpty {
                    if let domains = request.range(of: "domains=") {
                        request.insert(contentsOf: extra.joined(separator: ",") + ",", at: domains.upperBound)
                    } else { request += "&domains=" + extra.joined(separator: ",") }
                }
                if !sessionIDs.isEmpty {
                    request += "&session_ids=" + sessionIDs.sorted().map(HTTPClient.segment).joined(separator: ",")
                }
            }
            return try await auth.request(request)
        }
        guard let result, self.session == session, hosts.account == owner, result.cursor == hosts.cursor,
              !Task.isCancelled else { throw CancellationError() }
        return result
    }

    func refreshHosts() async throws {
        guard let hosts, let session else { throw SkiffError.invalidResponse }
        if !notificationReady || hosts.account == nil {
            await recoverConnectedWorkspace()
        } else {
            hosts.requireFull()
            try await reload(refreshNodes: true)
        }
        guard session == self.session, hosts.current != nil else { throw SkiffError.invalidResponse }
    }

    func dismissGuide(for owner: HostWorkspace.AccountScope?, completed: Bool = false) {
        guard let hosts, let owner, hosts.account == owner, hosts.guide == .visible else { return }
        if !completed { hosts.abandonedSubmission = hosts.submission }
        hosts.cancelAcquisition()
        if newRecord == .guide { newRecord = nil }
        hosts.guide = .retry
        saveGuideDismissal()
    }

    func saveGuideDismissal() {
        guard let hosts, let owner = hosts.account, hosts.guide == .retry,
              let session, session.origin == owner.origin, transportAccount?.user_id == owner.userID else { return }
        hosts.guide = .saving
        Task {
            guard hosts.account == owner, self.session == session else { return }
            do {
                let data = try await auth.hostWrite(Repository.base + "/workspace/onboarding",
                                                    method: "PATCH", fields: ["dismissed": true])
                struct Receipt: Decodable { let show_onboarding_guide: Bool }
                guard try !JSONDecoder().decode(Receipt.self, from: data).show_onboarding_guide else {
                    throw SkiffError.invalidResponse
                }
                if hosts.account == owner { hosts.guide = .closed }
            } catch {
                guard hosts.account == owner, self.session == session, hosts.guide == .saving else { return }
                hosts.guide = .retry
                showLocalToast(zh: "引导关闭状态未同步，重新连接后再试", en: "Couldn’t save your choice. Will retry on reconnect.",
                               resourceType: "workspace", resourceID: owner.userID, error: true)
            }
        }
    }

    func createPai(_ draft: PaiDraft, target: String) async throws {
        guard draft.valid, paiDevices.contains(where: { $0.id == target && $0.available }) else {
            throw SkiffError.invalidInput
        }
        if preview {
            let bot = Bot(name: draft.trimmed, persona: draft.task, avatar: draft.avatar, summary: draft.task, host_node_id: target)
            workspace.bots.append(bot)
            conversations.append(previewMain(bot.id))
            navigationRequest = Destination(id: bot.id)
            return
        }
        guard hosts?.current?.nodes[target]?.canHostPai == true else { throw SkiffError.invalidInput }
        try await submitPai(target: target, fields: draft.fields(target: target))
    }

    func retryPai(_ id: String) async {
        guard let hosts, let pai = hosts.setupFailure(id), hosts.current?.bots[id] == pai,
              hosts.current?.nodes[pai.host_node_id]?.canHostPai == true else { return }
        do { try await submitPai(target: pai.host_node_id, retry: id, fields: [:]) }
        catch is CancellationError {}
        catch { reportActionError(error) }
    }

    private func submitPai(target: String, retry: String? = nil, fields: [String: String]) async throws {
        guard let hosts, let owner = hosts.account, workspace.account?.user_id == owner.userID,
              let session, hosts.submission == nil else { throw SkiffError.invalidInput }
        let guided = newRecord == .guide
        let ticket = UUID()
        hosts.submission = ticket
        hosts.pendingPai = retry
        defer { if hosts.submission == ticket { hosts.submission = nil } }
        func refreshSetup() {
            hosts.requireFull()
            requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
        }
        let path = Repository.base + "/bots" + (retry.map { "/" + $0 + "/retry-setup" } ?? "")
        do {
            let data = try await auth.hostWrite(path, method: "POST", fields: retry == nil ? fields : nil)
            guard self.session == session, hosts.account == owner, hosts.submission == ticket else { throw CancellationError() }
            let id: String
            if let retry {
                id = retry
            } else {
                struct Receipt: Decodable { let id, host_node_id, setup_status: String }
                let receipt = try JSONDecoder().decode(Receipt.self, from: data)
                guard HostSnapshot.validID(receipt.id), receipt.host_node_id == target,
                      ["initializing", "ready", "failed"].contains(receipt.setup_status) else { throw SkiffError.invalidResponse }
                id = receipt.id
            }
            guard !deletedBotIDs.contains(id) else { return }
            if retry == nil, hosts.abandonedSubmission != ticket {
                hosts.pendingPai = id
                if guided { dismissGuide(for: owner, completed: true) }
            }
            // A newer SSE projection may already have arrived. Never install the write receipt over it.
            if hosts.current?.bots[id]?.setup_status == "ready" { resolvePaiSetup() }
            refreshSetup()
        } catch {
            guard self.session == session, hosts.account == owner, hosts.submission == ticket else { throw CancellationError() }
            // A lost retry receipt cannot confirm that the previous failure is still current.
            if let retry {
                if hosts.current?.bots[retry]?.setup_status == "ready" { return }
                refreshSetup()
            }
            throw error
        }
    }

    func resolvePaiSetup() {
        guard let hosts, let id = hosts.pendingPai, let page = hosts.current, workspace.cursor == hosts.cursor else { return }
        guard let pai = page.bots[id], workspace.bots.contains(where: { $0.id == id && $0.deleting_at == nil }),
              !deletedBotIDs.contains(id), !deletingBotIDs.contains(id) else {
            hosts.pendingPai = nil
            return
        }
        guard pai.setup_status == "ready" else { return }
        hosts.pendingPai = nil
        let session = mainSession(id)
        navigationRequest = Destination(id: id, conversation: session?.id, setupCompleted: true)
    }
}

extension HostPage {
    // Fill the workspace fields omitted by compact v1 rows.
    func projection(_ data: Data) throws -> Repository.Snapshot {
        let decoder = JSONDecoder()
        guard let snapshot else { return try decoder.decode(Repository.Snapshot.self, from: data) }
        guard var root = try JSONSerialization.jsonObject(with: data) as? [String:Any],
              var nodes = root["nodes"] as? [[String:Any]],
              var bots = root["bots"] as? [[String:Any]] else { throw SkiffError.invalidResponse }
        for i in bots.indices where bots[i]["persona"] == nil { bots[i]["persona"] = "" }
        for i in nodes.indices {
            if nodes[i]["device_type"] as? String == "browser" { continue }
            guard let id = nodes[i]["node_id"] as? String, let node = snapshot.nodes[id] else {
                throw SkiffError.invalidResponse
            }
            nodes[i]["name"] = node.name ?? node.node_id
            nodes[i]["engines"] = node.engines ?? []
            nodes[i]["owned"] = node.owned == true
            nodes[i]["kind"] = nil
            if node.host_attached {
                nodes[i]["supports_agents"] = node.capabilities?.configure_agents == true
                nodes[i]["agents"] = node.agents?.map { agent in
                    ["id":agent.id, "engine":agent.engine, "name":agent.name, "command":"",
                     "enabled":agent.enabled, "ready":agent.ready, "auth_status":agent.auth_status,
                     "model":agent.model ?? "", "thinking":agent.thinking ?? ""] as [String:Any]
                }
                if node.capabilities?.manage_cli != true { nodes[i]["agent_probes"] = nil }
                if node.capabilities?.working_folders != true { nodes[i]["working_folders"] = nil }
            }
        }
        root["nodes"] = nodes
        root["bots"] = bots
        var value = try decoder.decode(Repository.Snapshot.self, from: JSONSerialization.data(withJSONObject: root))
        value.nodes = value.nodes?.map { node in
            var projected = node
            projected.projectedHost = true
            projected.hostSelfUpdate = snapshot.nodes[node.id]?.self_update
            return projected
        }
        return value
    }
}

struct HostChoice: Equatable {
    let engine: String
    var model = ""
    var thinking = ""

    func valid(in node: HostDevice) -> Bool {
        guard let probe = node.chatProbes.first(where: { $0.engine == engine }) else { return false }
        if model.isEmpty { return thinking.isEmpty }
        guard let chosen = probe.models?.first(where: { $0.id == model }) else { return false }
        return (chosen.supported_thinking_levels ?? []).isEmpty ? thinking.isEmpty : chosen.levels.contains(thinking)
    }
}

extension AgentModelCatalog.Model {
    var hostTitle: String {
        let label = name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return label.isEmpty ? id : label
    }
}

extension HostDevice {
    func chatAgentName(_ engine: String) -> String {
        let name = agents?.first { $0.engine == engine }?.name.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return name.isEmpty ? AgentProbe.label(engine) : name
    }

    func chatSummary(_ chat: HostPai.Chat, chinese: Bool) -> String {
        let model = agent_probes?.first { $0.engine == chat.engine }?.models?.first { $0.id == chat.model }
        return [chatAgentName(chat.engine), model?.hostTitle ?? chat.model ?? "",
                NodeAgent.thinkingLabel(chat.thinking ?? "", chinese: chinese)]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var chatProbes: [AgentProbe] {
        canConfigureChat ? readyChatProbes : []
    }

    var readyChatProbes: [AgentProbe] {
        guard host_ready, !all_agents_disabled, capabilities?.chat == true else { return [] }
        return (agent_probes ?? []).filter { probe in
            probe.managed == true && probe.found && probe.runnable && probe.supports_chat == true &&
            probe.ready && !probe.running && probe.available == true && agents?.contains {
                $0.engine == probe.engine && $0.enabled && $0.ready &&
                ["authenticated", "not_required"].contains($0.auth_status)
            } == true
        }
    }
}

extension AppState {
    func saveHostChoice(_ choice: HostChoice?, scope: HostWorkspace.Configuration) async throws {
        guard let hosts, hosts.configuration(scope.bot) == scope,
              let node = hosts.current?.nodes[scope.node], choice?.valid(in: node) ?? true else {
            throw SkiffError.invalidResponse
        }
        let chat: Any = choice.map { ["engine": $0.engine, "model": $0.model, "thinking": $0.thinking] as Any } ?? NSNull()
        do {
            let data = try await auth.hostWrite(Repository.base + "/bots/" + scope.bot, method: "PATCH",
                fields: ["chat": chat], headers: ["X-Pai-Host-Epoch": String(scope.epoch), "X-Pai-Host-Revision": scope.revision])
            let result = try JSONDecoder().decode(HostPai.self, from: data)
            guard hosts.configuration(scope.bot) == scope, result.id == scope.bot,
                  result.host_node_id == scope.node, result.host_epoch == scope.epoch,
                  result.chat?.engine == choice?.engine, (result.chat?.model ?? "") == (choice?.model ?? ""),
                  (result.chat?.thinking ?? "") == (choice?.thinking ?? "") else { throw SkiffError.invalidResponse }
        } catch {
            if hosts.configuration(scope.bot) == scope {
                hosts.requireFull()
                requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
            }
            throw error
        }
        hosts.requireFull()
        requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
    }

    func readHostMemory(_ path: String) async throws -> Data {
        let (data, response) = try await auth.binary(path)
        guard response.statusCode == 200 else { throw SkiffError.invalidResponse }
        return data
    }
}

extension AppState {
    func hostModelWriter(_ context: ModelContext) -> ModelWriter? {
        guard let hosts, let current = hosts.deviceDisplay, let node = current.nodes[context.nodeID],
              node.online, node.owned == true, node.host_attached else { return nil }
        switch context.target {
        case .pai(let id):
            guard node.capabilities?.configure_chat == true, node.capabilities?.chat == true,
                  current.bots[id]?.availability.memoryAvailable == true else { return nil }
        case .chat, .worker:
            guard node.device_type != "cloud", context.target == .worker ?
                node.capabilities?.configure_agents == true : node.canConfigureChat else { return nil }
        }
        return { [weak self] value in
            guard let self, let session, session.origin == context.owner.origin,
                  workspace.account?.user_id == context.owner.userID,
                  hosts.modelContext(context.nodeID, context.target) == context else { throw SkiffError.invalidInput }
            defer {
                if hosts.account == context.owner, self.session == session {
                    requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
                }
            }
            if case .pai = context.target {
                try await context.patchPai(value, auth: auth)
            } else {
                try await context.patchDefault(value, auth: auth)
            }
        }
    }
}

extension ModelContext {
    func patchDefault(_ value: ModelSelection?, auth: AuthService) async throws {
        guard let value, value.engine != nil, !target.canInherit, accepts(value) else { throw SkiffError.invalidInput }
        let field = target == .worker ? "default_worker_model" : "default_chat_model"
        let json = try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        let data = try await auth.hostWrite(Repository.base + "/nodes/" + nodeID, method: "PATCH", fields: [field: json])
        let receipt = try JSONDecoder().decode(HostDevice.self, from: data)
        var saved = target == .worker ? receipt.default_worker_model : receipt.default_chat_model
        if value.thinking == nil, saved?.thinking == "off" { saved?.thinking = nil }
        if value.speed == nil, saved?.speed == "standard" { saved?.speed = nil }
        guard receipt.node_id == nodeID, saved == value else {
            throw SkiffError.invalidResponse
        }
    }

    func patchPai(_ value: ModelSelection?, auth: AuthService) async throws {
        guard case .pai(let id) = target, let epoch, accepts(value) else { throw SkiffError.invalidInput }
        let json = try JSONSerialization.jsonObject(with: JSONEncoder().encode(value), options: .fragmentsAllowed)
        struct Receipt: Decodable {
            let id, host_node_id: String
            let host_epoch: Int64
            @RequiredField var chat_model: ModelSelection?
        }
        let data = try await auth.hostWrite(Repository.base + "/bots/" + id, method: "PATCH",
            fields: ["chat_model": json], headers: ["X-Pai-Host-Epoch": String(epoch), "X-Pai-Host-Revision": revision])
        let receipt = try JSONDecoder().decode(Receipt.self, from: data)
        guard receipt.id == id, receipt.host_node_id == nodeID, receipt.host_epoch == epoch,
              receipt.chat_model == value else { throw SkiffError.invalidResponse }
    }
}
