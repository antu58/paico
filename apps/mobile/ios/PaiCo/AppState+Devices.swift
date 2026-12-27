import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func canUseHost(_ id: String, _ capability: KeyPath<HostDevice.Capabilities, Bool?>) -> Bool {
        if preview { return true }
        guard let node = hosts?.current?.nodes[id], node.online else { return false }
        return node.capabilities?[keyPath: capability] == true
    }

    func canExecute(on node: Node) -> Bool {
        node.online && (preview ? node.supportsAgents : canUseHost(node.id, \.worker))
    }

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
            let client = try await self.endpoint.tools(self)
            guard read() != nil else { throw DeviceToolFailure.forbidden }
            return client
        }, apply: { [weak self] tools, bootstrap in
            guard let self, let node = read(), !bootstrap || node.tools?.isEmpty != false,
                  let index = self.workspace.nodes.firstIndex(where: { $0.id == id }) else { return }
            if node.tools != tools { self.workspace.nodes[index].tools = tools }
        }, signedIn: { [weak self] in
            self?.showLocalToast(zh: "GitHub 登录成功", en: "Signed in to GitHub", resourceType: "node", resourceID: id)
        }))
    }

    func sessionURL(node: Node, kind: String) async throws -> URL {
        guard !preview, let session,
              let current = workspace.nodes.first(where: { $0.id == node.id }),
              kind == "terminal" ? current.canTerminal : current.canDesktop else { throw SkiffError.invalidInput }
        return try await DeviceAPI(repository: repository).ticketURL(node: node.id, kind: kind, origin: session.origin)
    }
    func nodeDeletionProtection(_ nodeID: String) -> NodeDeletionProtection? {
        guard let node = workspace.nodes.first(where: { $0.id == nodeID }) else { return .missing }
        if node.isCloud { return .cloud }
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
            try await endpoint.deleteNode(self, node: node)
            if node.id == localNodeID { deviceRemoved = true; transfers.stopConnection() }
            try await reload(refreshNodes: true, refreshProfile: true)
        }
    }
    func checkClientUpdate(_ node: Node) async {
        guard let current = workspace.nodes.first(where: { $0.id == node.id && $0.created_at == node.created_at }),
              current.canUpdateClient else { return }
        await perform {
            let owner = workspace.account?.subject
            defer { requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true) }
            try await endpoint.checkClientUpdate(self, nodeID: node.id)
            // An event may already have delivered a newer stage before the receipt.
            guard owner == workspace.account?.subject, let index = workspace.nodes.firstIndex(where: {
                $0.id == current.id && $0.created_at == current.created_at && $0.online &&
                $0.node_update == current.node_update && $0.update_status == current.update_status
            }) else { return }
            workspace.nodes[index].update_status = "checking"
        }
    }
    func setDeviceWork(_ node: Node, enabled: Bool) async {
        _ = await perform {
            guard let index = workspace.nodes.firstIndex(where: {
                $0.id == node.id && $0.created_at == node.created_at && $0.canSetDeviceWork
            }), preview || hosts?.current?.nodes[node.id]?.owned == true else { throw SkiffError.invalidInput }
            try await endpoint.setDeviceWork(self, nodeID: node.id, index: index, enabled: enabled)
            try await reload(refreshNodes: true)
        }
    }
    func renameNode(nodeID: String, alias: String) async -> Bool {
        await perform {
            guard let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }) else {
                throw SkiffError.http(404, "device not found")
            }
            guard !workspace.nodes[index].isBrowser, !workspace.nodes[index].isCloud else { throw SkiffError.invalidInput }
            let value = try Node.normalizedAlias(alias)
            try await endpoint.renameNode(self, nodeID: nodeID, index: index, value: value)
            try await reload(refreshNodes: true)
        }
    }
    func usesLegacyWorkerDefault(_ nodeID: String) -> Bool {
        preview || hosts?.current?.nodes[nodeID]?.hasModelSettings == false
    }
    func setDefaultWorker(nodeID: String, engine: String?) async -> Bool {
        await perform {
            guard usesLegacyWorkerDefault(nodeID), canUseHost(nodeID, \.configure_agents),
                  let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }), workspace.nodes[index].canManageExternalAgents else { throw SkiffError.invalidInput }
            let value = engine.flatMap { $0.isEmpty ? nil : $0 }
            guard value == nil || workspace.nodes[index].defaultWorkerCandidates.contains(where: { $0.engine == value }) else { throw SkiffError.invalidInput }
            try await endpoint.defaultWorker(self, nodeID: nodeID, index: index, value: value)
            try await reload()
        }
    }
    func manageCLI(nodeID: String, engine: String, action: String) async -> Bool {
        await perform {
            guard canUseHost(nodeID, \.manage_cli),
                  let node = workspace.nodes.first(where: { $0.id == nodeID }), node.online,
                  node.managedCLIs.contains(where: { $0.engine == engine }) else { throw SkiffError.invalidInput }
            try await endpoint.manageCLI(self, nodeID: nodeID, engine: engine, action: action)
        }
    }
    func probeAgents(nodeID: String) async -> Bool {
        await perform {
            guard canUseHost(nodeID, \.probe_agents),
                  let node = workspace.nodes.first(where: { $0.id == nodeID }),
                  node.canManageExternalAgents, node.online else { throw SkiffError.invalidInput }
            let account = workspace.account?.user_id
            let probes = try await endpoint.probe(self, node: node)
            guard workspace.account?.user_id == account else { throw CancellationError() }
            @MainActor func applyProbes() {
                guard workspace.account?.user_id == account, canUseHost(nodeID, \.probe_agents),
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
            guard canUseHost(nodeID, \.configure_agents),
                  let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
                  workspace.nodes[index].canSetExternalAgent(engine, enabled: enabled) else { throw SkiffError.invalidInput }
            let existing = workspace.nodes[index].externalAgent(engine)
            try await endpoint.setAgent(self, nodeID: nodeID, index: index, existing: existing, engine: engine, enabled: enabled)
            try await reload(refreshNodes: true)
        }
    }

    func resetCardAgent(nodeID: String, agentID: String) throws -> NodeAgent {
        guard let node = workspace.nodes.first(where: { $0.id == nodeID }),
              let agent = node.registeredAgents.first(where: { $0.id == agentID }) else {
            throw SkiffError.http(409, "CODEX_RESET_UNAVAILABLE")
        }
        guard node.online else { throw SkiffError.http(409, "CODEX_RESET_OFFLINE") }
        guard node.canReadCards(agent) else { throw SkiffError.http(409, "CODEX_RESET_UNAVAILABLE") }
        return agent
    }
    func applyResetQuota(_ quota: AgentQuota?, nodeID: String, agentID: String) {
        guard let quota, let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
              let agentIndex = workspace.nodes[index].agents?.firstIndex(where: { $0.id == agentID }) else { return }
        let previous = workspace.nodes[index].agents?[agentIndex].quota
        if Conversation.parseDate(quota.updated_at) >= Conversation.parseDate(previous?.updated_at) {
            workspace.nodes[index].agents?[agentIndex].quota = quota
        }
    }
    func resetCredits(nodeID: String, agentID: String) async throws -> CodexResetCredits {
        let agent = try resetCardAgent(nodeID: nodeID, agentID: agentID)
        return try await endpoint.credits(self, nodeID: nodeID, agentID: agentID, agent: agent)
    }
    func consumeResetCredit(nodeID: String, agentID: String, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult {
        let agent = try resetCardAgent(nodeID: nodeID, agentID: agentID)
        return try await endpoint.consumeCredit(self, nodeID: nodeID, agentID: agentID, agent: agent, creditID: creditID, idempotencyKey: idempotencyKey)
    }
    func saveAgent(nodeID: String, agent: NodeAgent) async -> Bool {
        await perform {
            guard canUseHost(nodeID, \.configure_agents),
                  let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }), NodeAgent.thinkingLevels.contains(agent.thinking ?? "") else { throw SkiffError.invalidInput }
            guard workspace.nodes[index].canManageExternalAgents else { throw SkiffError.invalidInput }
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
            try await endpoint.saveAgent(self, nodeID: nodeID, index: index, agent: agent, updated: updated)
            try await reload()
        }
    }
    func clearInvalidDefaultWorker(_ index: Int) {
        if let engine = workspace.nodes[index].default_worker_engine,
           !workspace.nodes[index].defaultWorkerCandidates.contains(where: { $0.engine == engine }) {
            workspace.nodes[index].default_worker_engine = nil
        }
    }
    func deleteAgent(nodeID: String, agent: NodeAgent) async -> Bool {
        await perform {
            guard canUseHost(nodeID, \.configure_agents),
                  let index = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
                  workspace.nodes[index].canManageExternalAgents,
                  workspace.nodes[index].registeredAgents.contains(where: { $0.id == agent.id }) else { throw SkiffError.invalidInput }
            try await endpoint.deleteAgent(self, nodeID: nodeID, index: index, agent: agent)
            try await reload()
        }
    }
}
