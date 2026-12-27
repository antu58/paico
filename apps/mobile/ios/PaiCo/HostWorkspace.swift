import SwiftUI

// Unlike Optional, this wire field may be null but must be present.
@propertyWrapper struct RequiredField<Value: Decodable>: Decodable {
    var wrappedValue: Value?
    init(from decoder: Decoder) throws {
        wrappedValue = try decoder.singleValueContainer().decode(Value?.self)
    }
}

extension RequiredField: Equatable where Value: Equatable {}

enum HostSlot: String {
    case acquire = "host.acquire"
    case nodeDetail = "node.detail"
    case nodeListBanner = "node.list.banner"
    case accountExtensions = "account.extensions"
}

struct HostOnboarding: Decodable, Equatable {
    enum Stage: String, Decodable { case host_required, first_pai_required, complete }
    struct Grants: Decodable, Equatable {
        let host_acquisition, node_detail, account_extensions, nodeListBanner: Bool?
        enum CodingKeys: String, CodingKey {
            case host_acquisition, node_detail, account_extensions
            case nodeListBanner = "node.list.banner"
        }

        init(from decoder: Decoder) throws {
            let keys = try decoder.container(keyedBy: CodingKeys.self)
            host_acquisition = try keys.decodeIfPresent(Bool.self, forKey: .host_acquisition)
            node_detail = try keys.decodeIfPresent(Bool.self, forKey: .node_detail)
            account_extensions = try keys.decodeIfPresent(Bool.self, forKey: .account_extensions)
            nodeListBanner = try? keys.decode(Bool.self, forKey: .nodeListBanner)
        }

        func permits(_ slot: HostSlot) -> Bool {
            switch slot {
            case .acquire: host_acquisition == true
            case .nodeDetail: node_detail == true
            case .nodeListBanner: nodeListBanner == true
            case .accountExtensions: account_extensions == true
            }
        }
    }

    let stage: Stage
    let ever_configured: Bool
    let configured_host_node_ids, ready_host_node_ids: [String]
    @RequiredField fileprivate(set) var setup_host_node_id: String?
    @RequiredField fileprivate(set) var first_bot_id: String?
    @RequiredField fileprivate(set) var first_session_id: String?
    let can_create_first: Bool
    let extensions: Grants?
}

struct EffectiveModel: Decodable, Equatable {
    let provider, model: String
    let reasoning_effort, speed, inherited_from, engine: String?
    let inherited: Bool
    var provider_label, model_label, thinking, reasoning, permission: String?
}

struct HostDevice: Decodable, Equatable {
    let effective_chat_model, effective_worker_model: EffectiveModel?
    let is_cloud_pc, ready_for_bots, has_configured_agent, worker_selection_required, worker_enabled: Bool?

    var cloud: Bool { is_cloud_pc ?? (device_type == "cloud") }
    var configuredAgent: Bool {
        has_configured_agent ?? (host_configured && !all_agents_disabled && agents?.contains {
            $0.enabled && $0.ready && ["authenticated", "not_required"].contains($0.auth_status)
        } == true)
    }
    var canHostPai: Bool {
        owned == true && host_attached && host_protocol == 1 && online && capabilities?.chat == true &&
            (cloud || (configuredAgent && !all_agents_disabled)) &&
            (ready_for_bots ?? (cloud ? host_ready : !readyChatProbes.isEmpty))
    }

    struct Capabilities: Decodable, Equatable {
        let chat, memory_read, worker, move: Bool?
        var register_models: Bool?
        fileprivate(set) var manage_cli, probe_agents, configure_agents, configure_chat: Bool?
    }
    struct Agent: Codable, Equatable {
        let id, engine, name, auth_status: String
        let enabled, ready: Bool
        fileprivate(set) var model, thinking: String?
        let quota: AgentQuota?

        init(from decoder: Decoder) throws {
            let wire = try decoder.container(keyedBy: CodingKeys.self)
            id = try wire.decode(String.self, forKey: .id)
            engine = try wire.decode(String.self, forKey: .engine)
            name = try wire.decode(String.self, forKey: .name)
            auth_status = try wire.decode(String.self, forKey: .auth_status)
            enabled = try wire.decode(Bool.self, forKey: .enabled)
            ready = try wire.decode(Bool.self, forKey: .ready)
            model = try wire.decodeIfPresent(String.self, forKey: .model)
            thinking = try wire.decodeIfPresent(String.self, forKey: .thinking)
            // Quota is optional provider telemetry, independent of host validity.
            quota = try? wire.decode(AgentQuota.self, forKey: .quota)
        }
    }

    let node_id, device_type: String
    let name, alias, host_revision, default_worker_engine, default_chat_engine: String?
    let host_protocol: Int?
    let default_chat_model, default_worker_model: ModelSelection?
    let model_catalog: [ModelOption]?
    let managed_models: Bool?
    let online, host_attached, host_configured, host_ready, all_agents_disabled: Bool
    let owned, supports_agents, supports_file_transfer, supports_terminal, supports_remote_desktop, self_update: Bool?
    let host_bot_ids, engines: [String]?
    fileprivate(set) var capabilities: Capabilities?
    fileprivate(set) var agents: [Agent]?
    fileprivate(set) var agent_probes: [AgentProbe]?

    var displayName: String {
        let value = alias?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return value.isEmpty ? (name ?? node_id) : value
    }

    var hasModelSettings: Bool {
        model_catalog != nil || default_chat_model != nil || default_worker_model != nil
    }

    var canConfigureChat: Bool {
        owned == true && host_attached && online && device_type != "cloud" && capabilities?.configure_chat == true
    }
}

struct HostPai: Decodable, Equatable {
    let memorySummary: PaiMemorySummary?
    let effective_chat_model: EffectiveModel?
    let setup_status, setup_error: String?
    var needsSetup: Bool { setup_status != nil && setup_status != "ready" }

    enum Availability: String, Decodable {
        case ready, host_offline, host_initializing, storage_unavailable, agent_unavailable, model_unavailable, moving

        var memoryAvailable: Bool {
            self == .ready || self == .agent_unavailable || self == .model_unavailable
        }
    }
    struct Chat: Decodable, Equatable {
        enum Source: String, Decodable { case bot, host_default }
        let engine: String
        fileprivate(set) var model, thinking: String?
        let source: Source?
    }
    let id, name, host_node_id: String
    let host_epoch: Int64
    let host_online, online: Bool
    let availability: Availability
    let chat_model: BotModel?
    let chat: Chat?
    fileprivate(set) var effective_chat: Chat?

    private enum CodingKeys: CodingKey {
        case effective_chat_model, setup_status, setup_error, memory_updated_at
        case id, name, host_node_id, host_epoch, host_online, online, availability, chat_model, chat, effective_chat
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        host_node_id = try c.decode(String.self, forKey: .host_node_id)
        effective_chat_model = try c.decodeIfPresent(EffectiveModel.self, forKey: .effective_chat_model)
        memorySummary = c.contains(.memory_updated_at) ? PaiMemorySummary(updated_at: try c.decodeIfPresent(String.self, forKey: .memory_updated_at)) : nil
        setup_status = try c.decodeIfPresent(String.self, forKey: .setup_status)
        setup_error = try c.decodeIfPresent(String.self, forKey: .setup_error)
        host_epoch = try c.decode(Int64.self, forKey: .host_epoch)
        host_online = try c.decode(Bool.self, forKey: .host_online)
        online = try c.decode(Bool.self, forKey: .online)
        availability = try c.decode(Availability.self, forKey: .availability)
        guard c.contains(.chat_model) || (c.contains(.chat) && c.contains(.effective_chat)) else {
            throw SkiffError.invalidResponse
        }
        let model = try c.decodeIfPresent(BotModel.self, forKey: .chat_model)
        chat_model = model == .legacy("") ? nil : model
        chat = try c.decodeIfPresent(Chat.self, forKey: .chat)
        effective_chat = try c.decodeIfPresent(Chat.self, forKey: .effective_chat)
    }
}

private extension KeyedDecodingContainer {
    func domain<T: Decodable>(_ key: Key) throws -> T? {
        contains(key) ? try decode(T.self, forKey: key) : nil
    }
}

struct HostSnapshot: Equatable {
    let onboarding: HostOnboarding
    fileprivate(set) var nodes: [String: HostDevice]
    fileprivate(set) var bots: [String: HostPai]

    fileprivate mutating func exclude(_ key: String) {
        let id = String(key.dropFirst(2))
        if key.hasPrefix("n:") {
            nodes.removeValue(forKey: id)
            bots = bots.filter { $0.value.host_node_id != id }
        } else {
            bots.removeValue(forKey: id)
        }
    }

    static func validNodeID(_ id: String) -> Bool {
        !id.hasPrefix("browser-") && (1...64).contains(id.utf8.count) &&
            id.utf8.allSatisfy { (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || $0 == 45 || $0 == 95 }
    }

    static func validID(_ id: String) -> Bool {
        id.utf8.count == 32 && id.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    init(onboarding: HostOnboarding, nodes: [HostDevice], bots: [HostPai]) throws {
        let invalid = SkiffError.invalidResponse
        self.onboarding = onboarding
        var devices: [String: HostDevice] = [:]
        for var node in nodes {
            guard !node.node_id.isEmpty, devices[node.node_id] == nil else { throw invalid }
            if node.host_attached {
                guard ["desktop", "server", "cloud"].contains(node.device_type),
                      node.host_protocol == 1 || (node.host_protocol == nil && node.owned == nil && node.capabilities == nil),
                      Self.validNodeID(node.node_id), node.host_revision?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false,
                      !node.host_ready || (node.online && node.host_configured && !node.all_agents_disabled) else { throw invalid }
            } else if node.host_protocol == 1 || node.host_ready || node.host_configured || node.all_agents_disabled { throw invalid }
            if !node.host_attached || node.host_protocol != 1 || node.owned != true { node.capabilities = nil }
            if node.device_type == "cloud" {
                node.capabilities?.manage_cli = false
                node.capabilities?.configure_agents = false
                if node.managed_models != true || onboarding.extensions?.node_detail != true {
                    node.capabilities?.configure_chat = false
                }
                node.capabilities?.probe_agents = false
                node.agent_probes = nil
                node.agents = node.agents?.filter { $0.engine == "managed" }.map {
                    var agent = $0
                    agent.model = nil
                    agent.thinking = nil
                    return agent
                }
            }
            // Download counters live only in the workspace device row.
            for i in (node.agent_probes ?? []).indices { node.agent_probes?[i].progress = nil }
            let agents = node.agents ?? []
            let probes = node.agent_probes ?? []
            guard agents.allSatisfy({ Self.validID($0.id) && !$0.engine.isEmpty }),
                  Set(agents.map(\.id)).count == agents.count, Set(agents.map(\.engine)).count == agents.count,
                  Set(probes.map(\.engine)).count == probes.count else { throw invalid }
            for probe in probes {
                let models = probe.models?.map(\.id) ?? []
                guard !probe.engine.isEmpty, !models.contains(""), Set(models).count == models.count else { throw invalid }
            }
            devices[node.node_id] = node
        }
        self.nodes = devices
        var pais: [String: HostPai] = [:]
        for var bot in bots {
            guard Self.validID(bot.id), pais[bot.id] == nil, bot.host_epoch > 0,
                  let host = devices[bot.host_node_id], host.host_attached, host.host_configured,
                  bot.host_online == host.online, bot.online == (bot.availability == .ready),
                  bot.chat?.engine.isEmpty != true, bot.effective_chat?.engine.isEmpty != true,
                  !bot.online || host.host_ready, bot.effective_chat == nil || bot.effective_chat?.source != nil,
                  host.online || [.host_offline, .moving].contains(bot.availability) else { throw invalid }
            if host.device_type == "cloud" {
                guard bot.chat == nil else { throw invalid }
                if let effective = bot.effective_chat {
                    guard effective.engine == "managed", effective.source == .host_default else { throw invalid }
                    bot.effective_chat?.model = nil
                    bot.effective_chat?.thinking = nil
                }
            }
            pais[bot.id] = bot
        }
        self.bots = pais
        for node in nodes {
            if let hosted = node.host_bot_ids {
                guard Set(hosted).count == hosted.count,
                      Set(hosted) == Set(bots.filter { $0.host_node_id == node.node_id }.map(\.id)) else { throw invalid }
            }
        }
        let configured = onboarding.configured_host_node_ids
        let ready = onboarding.ready_host_node_ids
        guard Set(configured).count == configured.count, Set(ready).count == ready.count,
              Set(configured) == Set(nodes.filter(\.host_configured).map(\.node_id)),
              Set(ready) == Set(nodes.filter(\.host_ready).map(\.node_id)),
              onboarding.setup_host_node_id == configured.first,
              configured.isEmpty || onboarding.ever_configured,
              !onboarding.can_create_first || (!ready.isEmpty && onboarding.first_bot_id == nil),
              onboarding.first_session_id.map(Self.validID) ?? true else { throw invalid }
        if let first = onboarding.first_bot_id {
            guard onboarding.stage == .complete, pais[first] != nil else { throw invalid }
        } else {
            guard onboarding.first_session_id == nil, bots.isEmpty,
                  (onboarding.stage == (configured.isEmpty ? .host_required : .first_pai_required) ||
                   (onboarding.stage == .complete && onboarding.ever_configured && !onboarding.can_create_first)) else { throw invalid }
        }
    }
}

struct HostPage: Decodable {
    enum CodingKeys: CodingKey { case host_schema_version, cursor, resync_required, onboarding, nodes, bots, show_onboarding_guide }
    // Core appends ephemeral browser presence after projecting persistent nodes.
    private struct Row: Decodable {
        enum Keys: CodingKey { case device_type, node_id, ephemeral }
        let device: HostDevice?
        init(from decoder: Decoder) throws {
            let row = try decoder.container(keyedBy: Keys.self)
            if try row.decode(String.self, forKey: .device_type) == "browser" {
                guard try row.decode(Bool.self, forKey: .ephemeral),
                      try row.decode(String.self, forKey: .node_id).hasPrefix("browser-") else { throw SkiffError.invalidResponse }
                device = nil
            } else {
                device = try HostDevice(from: decoder)
            }
        }
    }

    let cursor: String
    let snapshot: HostSnapshot?
    let showGuide: Bool?

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        showGuide = try? c.decode(Bool.self, forKey: .show_onboarding_guide)
        let resync: Bool? = try c.domain(.resync_required)
        guard resync != true,
              try c.decode(Int.self, forKey: .host_schema_version) == 1 else { throw SkiffError.invalidResponse }
        cursor = try c.decode(String.self, forKey: .cursor)
        guard !cursor.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw SkiffError.invalidResponse }
        let onboarding: HostOnboarding? = try c.domain(.onboarding)
        let nodes: [Row]? = try c.domain(.nodes)
        let bots: [HostPai]? = try c.domain(.bots)
        if let onboarding, let nodes, let bots {
            snapshot = try HostSnapshot(onboarding: onboarding, nodes: nodes.compactMap(\.device), bots: bots)
        } else {
            guard onboarding == nil, nodes == nil, bots == nil else { throw SkiffError.invalidResponse }
            snapshot = nil
        }
    }
}

// A new sign-in always starts without a cursor. The host projection is never
// restored from disk or mixed with the independent conversation history.
@MainActor @Observable final class HostWorkspace {
    struct AccountScope: Hashable {
        let origin, userID: String
        let authEpoch: UUID
    }

    struct MemoryScope: Hashable {
        let account: AccountScope
        let botID, nodeID, revision: String
        let epoch: Int64
        let connection: UUID
        let generation: UUID
        let invalidation: UUID?
        let entryID: String?
    }

    private(set) var account: AccountScope?
    private(set) var cursor: String?
    // Display only, including the read-only account surface. All capabilities require current.
    private(set) var baseline: HostSnapshot?
    private(set) var paiPresence: [String: PaiPresence] = [:]
    private(set) var readFailed = false
    private var projection = UUID()
    private(set) var acquisitionID = UUID()
    private static let acquisitionLifetime: Duration = .seconds(30)
    fileprivate final class Entry {
        var expires: ContinuousClock.Instant?
    }
    @ObservationIgnored fileprivate var entries: [HostSlot: Entry] = [:]
    private var acquisition: (target: String, previous: UUID, expires: ContinuousClock.Instant)?
    private(set) var readingProjection = false
    private var expiration: Task<Void, Never>?
    enum Arrival: Equatable { case workspace, detail(String) }
    private(set) var arrival: Arrival?
    var waitingForAcquisition: Bool { acquisition != nil && arrival == nil }
    private var connection: UUID?
    private(set) var generation = UUID()
    var modelWriter: ((ModelContext) -> ModelWriter?)?
    private var forceDomains = true
    private var memoryGeneration: [String: UUID] = [:]
    private var syncing: UUID?
    private var pending = false

    var submission: UUID?
    var pendingPai: String?
    var abandonedSubmission: UUID?
    enum Guide { case unknown, visible, saving, retry, closed }
    enum GuideStep { case devices, invitation, create }
    var guide = Guide.unknown
    private(set) var guideStep = GuideStep.devices

    func acceptInvitation() {
        if guide == .visible && guideStep == .invitation { guideStep = .create }
    }

    private func reconcileGuide(_ show: Bool?) {
        // A missing delta field cannot change eligibility. Once consumed, a
        // delayed true must not reopen the guide in this sign-in.
        if show == false || baseline?.bots.isEmpty == false {
            if guide == .visible { cancelAcquisition() }
            guide = .closed
        } else if show == true && guide == .unknown {
            guide = .visible
        }
        if guide == .visible, guideStep == .devices,
           baseline?.nodes.values.contains(where: \.canHostPai) == true {
            guideStep = .invitation
        }
    }

    func memorySummary(_ scope: MemoryScope) -> PaiMemorySummary? {
        guard scope == memoryScope(botID: scope.botID) else { return nil }
        return current?.bots[scope.botID]?.memorySummary
    }
    var checking = false
    private var pendingTargets: [String: UUID] = [:]
    private var nodeGeneration: [String: UUID] = [:]
    func lease(_ id: String) -> UUID { nodeGeneration[id] ?? generation }
    // Transport invalidation retires grants, not this login's last confirmed presentation.
    private var presented = false
    var deviceDisplay: HostSnapshot? { presented ? baseline : nil }
    var current: HostSnapshot? {
        guard connection != nil, !forceDomains, var page = baseline else { return nil }
        for key in pendingTargets.keys { page.exclude(key) }
        return page
    }

    func setupFailure(_ id: String) -> HostPai? {
        guard submission == nil, let pai = (pendingPai == id ? current : deviceDisplay)?.bots[id],
              pai.setup_status == "failed" else { return nil }
        return pai
    }

    private func clearProjection() {
        submission = nil
        abandonedSubmission = nil
        pendingPai = nil
        cancelAcquisition()
        presented = false
        updateEntries(nil)
        baseline = nil
        paiPresence = [:]
        cursor = nil
    }

    func reset(_ account: AccountScope?) {
        clearProjection()
        self.account = account
        modelWriter = nil
        guide = .unknown
        guideStep = .devices
        checking = false
        syncing = nil
        readingProjection = false
        readFailed = false

        disconnect()
    }

    // The operation belongs to the signed-in shell, not the extension view.
    // SSE can legitimately remove either entry before its confirmation returns.
    func cancelAcquisition() {
        expiration?.cancel()
        expiration = nil
        acquisition = nil
        arrival = nil
        acquisitionID = UUID()
    }

    fileprivate func acquired(_ target: String, owner: AccountScope, operation: UUID) -> Bool {
        guard account == owner, acquisitionID == operation, acquisition == nil,
              submission == nil, HostSnapshot.validNodeID(target) else { return false }
        acquisition = (target, projection, .now + Self.acquisitionLifetime)
        expiration = Task { [weak self] in
            do { try await Task.sleep(for: Self.acquisitionLifetime) } catch { return }
            if self?.acquisitionID == operation { self?.cancelAcquisition() }
        }
        return true
    }

    // Only a newly installed host projection may authorize the route. A
    // missing target waits for another event or an explicit read, never a POST.
    func reconcileAcquisition(in workspace: Workspace) {
        guard let request = acquisition else { return }
        guard request.expires > .now, account?.userID == workspace.account?.user_id, submission == nil else {
            cancelAcquisition()
            return
        }
        guard request.previous != projection, let current, cursor == workspace.cursor,
              let node = current.nodes[request.target] else { return }
        guard node.host_attached, node.host_protocol == 1, node.owned == true else {
            cancelAcquisition()
            return
        }
        guard let row = workspace.nodes.first(where: { $0.id == request.target }), row.device_type == node.device_type else { return }
        guard row.owned == true, !row.isBrowser else {
            cancelAcquisition()
            return
        }
        if current.bots.isEmpty {
            if current.onboarding.ever_configured { arrival = .workspace }
        } else {
            arrival = .detail(node.node_id)
        }
    }

    func takeArrival(in workspace: Workspace) -> Arrival? {
        arrival = nil
        reconcileAcquisition(in: workspace)
        guard let route = arrival else { return nil }
        cancelAcquisition()
        return route
    }

    private func updateEntries(_ setup: HostOnboarding?) {
        for slot in [HostSlot.acquire, .nodeListBanner] {
            if setup?.extensions?.permits(slot) == true {
                if entries[slot] == nil { entries[slot] = Entry() }
            } else {
                entries.removeValue(forKey: slot)?.expires = .now + Self.acquisitionLifetime
            }
        }
    }

    func disconnect() {
        connection = nil
        pending = false
        invalidate()
    }

    private func invalidate() {
        arrival = nil
        generation = UUID()
        forceDomains = true
        memoryGeneration.removeAll()
        nodeGeneration.removeAll()
        pendingTargets.removeAll()
    }

    // Return true to coalesce a three-domain refresh in the existing sync loop.
    func receive(_ signal: NotificationSignal, from source: AccountScope) -> Bool {
        guard account == source else { return false }
        switch signal {
        case .ready:
            connection = UUID()
        case .resyncRequired:
            cursor = nil
            fallthrough
        case .disconnected:
            disconnect()
            return false
        case .expired:
            reset(nil)
            return false
        case .changed(let event):
            guard event.user_id == source.userID, connection != nil else { return false }
            switch event.type {
            case "bot.memory.changed":
                if baseline?.bots[event.resource_id] != nil { memoryGeneration[event.resource_id] = UUID() }
                return false
            case "node.registered", "node.updated", "node.agent.updated", "node.deleted", "bot.created", "bot.updated", "bot.deleted":
                let node = event.type.hasPrefix("node.")
                let id = event.type == "node.agent.updated" ? event.payload.node_id ?? "" : event.resource_id
                guard !id.isEmpty else { requireFull(); return true }
                let key = (node ? "n:" : "b:") + id
                let version = UUID()
                pendingTargets[key] = version
                if node { nodeGeneration[id] = version }
                else { memoryGeneration[id] = version }
                if event.type == "bot.created" { cursor = nil }
                if event.type.hasSuffix(".deleted") {
                    generation = UUID()
                    baseline?.exclude(key)
                    paiPresence = paiPresence.filter { baseline?.bots[$0.key] != nil }
                    if node && id == acquisition?.target { cancelAcquisition() }
                }
                return true
            case "profile.updated":
                break
            case "transfer.updated", "transfer.failed", "transfer.completed", "transfer.signal", "schedule.updated", "attachment.updated",
                 "canvas.updated", "session.updated", "message.created", "task.updated", "worker.updated", "question.updated",
                 "notice.ready", "notice.closed", "notification.created", "notification.updated", "toast",
                 "chat.stream.start", "chat.stream.delta", "chat.stream.snapshot",
                 "chat.stream.end", "connector.updated", "skill.updated", "item.updated", "collaboration.updated", "token_usage.updated", "cloud_storage.updated":
                return false
            default:
                cursor = nil
            }
        }
        invalidate()
        return true
    }

    func requireFull() {
        cursor = nil
        invalidate()
    }

    func refresh(allowDisconnected: Bool = false, forceNodes: Bool = false,
                 validate: (Data, HostPage, Bool) throws -> Void = { _, _, _ in },
                 using fetch: (String) async throws -> Data) async throws {
        guard let owner = account, connection != nil || allowDisconnected else { return }
        guard syncing == nil else { pending = true; return }
        let syncID = UUID()
        syncing = syncID
        checking = true
        defer { if syncing == syncID { syncing = nil; checking = false; readingProjection = false } }
        repeat {
            pending = false
            let ticket = generation
            let since = cursor
            let targets = pendingTargets
            let force = forceDomains || !targets.isEmpty || forceNodes
            readingProjection = force || since == nil
            let path: String
            if let since {
                let domains = force ? "&domains=onboarding,nodes,bots" : ""
                path = "/workspace/delta?since=" + HTTPClient.segment(since) + domains + "&message_limit=30"
            } else {
                path = "/workspace?message_limit=30"
            }
            let data: Data
            do {
                data = try await fetch(Repository.base + path)
                try Task.checkCancellation()
            } catch {
                guard owner == account, ticket == generation else { continue }
                if case SkiffError.http(let status, _) = error, status == 401 || status == 403 { clearProjection() }
                invalidate()
                if !Task.isCancelled { readFailed = true }
                throw error
            }
            guard owner == account, ticket == generation, cursor == since else {
                if allowDisconnected, !Task.isCancelled { pending = true }
                continue
            }
            do {
                let page = try JSONDecoder().decode(HostPage.self, from: data)
                if let next = page.snapshot {
                    for bot in next.bots.values {
                        guard let old = baseline?.bots[bot.id] else { continue }
                        guard bot.host_epoch > old.host_epoch ||
                                (bot.host_epoch == old.host_epoch && bot.host_node_id == old.host_node_id)
                        else { throw SkiffError.invalidResponse }
                    }
                    try validate(data, page, since == nil)
                    // A disconnected read may replace baseline but cannot confirm presence.
                    if connection != nil {
                        presented = true
                        let presence = next.bots.mapValues(PaiPresence.init)
                        if paiPresence != presence { paiPresence = presence }
                    } else {
                        paiPresence = paiPresence.filter { id, status in
                            let pai = next.bots[id]
                            return pai?.host_node_id == status.node && pai?.host_epoch == status.epoch
                        }
                    }
                    if baseline != next { baseline = next }
                    nodeGeneration = nodeGeneration.filter { next.nodes[$0.key] != nil }
                    projection = UUID()
                    updateEntries(next.onboarding)
                    memoryGeneration = memoryGeneration.filter { next.bots[$0.key] != nil }
                } else if force || since == nil {
                    throw SkiffError.invalidResponse
                } else {
                    try validate(data, page, false)
                }
                cursor = page.cursor
                for (key, version) in targets where pendingTargets[key] == version { pendingTargets.removeValue(forKey: key) }
                forceDomains = false
                reconcileGuide(page.showGuide)
                readFailed = false
            } catch is CancellationError {
                throw CancellationError()
            } catch {
                cursor = nil
                invalidate()
                guard since != nil else { readFailed = true; throw SkiffError.invalidResponse }
                pending = true
            }
        } while pending && syncing == syncID && owner == account && (connection != nil || allowDisconnected) && !Task.isCancelled
    }

    func memoryScope(botID: String, entryID: String? = nil) -> MemoryScope? {
        guard let account, let connection, let current, let pai = current.bots[botID],
              pai.host_online, pai.availability.memoryAvailable,
              let node = current.nodes[pai.host_node_id], node.owned == true,
              node.capabilities?.memory_read == true, let revision = node.host_revision,
              entryID.map({ HostSnapshot.validID($0) || $0.wholeMatch(of: /m_[a-f0-9]{6,16}/) != nil }) ?? true else { return nil }
        return MemoryScope(account: account, botID: botID, nodeID: pai.host_node_id, revision: revision,
                           epoch: pai.host_epoch, connection: connection,
                           generation: lease(node.node_id), invalidation: memoryGeneration[botID], entryID: entryID)
    }
}

@MainActor struct HostExtensions {
    struct Context {
        let account: HostWorkspace.AccountScope
        let node: HostDevice?
        // Call after a confirmed acquisition and before closing its UI.
        let onHostAcquired: @MainActor (String) -> Void
    }
    typealias Content = @MainActor (Context) -> AnyView?
    let workspace: HostWorkspace
    let registered: [HostSlot: Content]
    private let refresh: @MainActor () -> Void

    init(workspace: HostWorkspace, registered: [HostSlot: Content] = [:],
         refresh: @escaping @MainActor () -> Void = {}) {
        self.workspace = workspace
        self.registered = registered
        self.refresh = refresh
    }

    func view(_ slot: HostSlot, nodeID: String? = nil) -> AnyView? {
        let display = slot == .accountExtensions || (slot == .nodeDetail && nodeID.flatMap { workspace.baseline?.nodes[$0]?.managed_models } == true)
        guard let build = registered[slot], let account = workspace.account,
              let page = display ? workspace.baseline : workspace.deviceDisplay,
              page.onboarding.extensions?.permits(slot) == true else { return nil }
        let node = nodeID.flatMap { page.nodes[$0] }
        if slot == .nodeDetail {
            guard let node, node.host_attached, node.device_type == "cloud", node.owned == true else { return nil }
        }
        let operation = workspace.acquisitionID
        let entry = workspace.entries[slot]
        let context = Context(account: account, node: node) { [weak workspace, refresh] target in
            guard let entry, entry.expires.map({ $0 > .now }) != false, let workspace,
                  workspace.acquired(target, owner: account, operation: operation) else { return }
            if !workspace.readingProjection { refresh() }
        }
        return build(context).map { AnyView($0.id(account).id(nodeID)) }
    }
}

extension HostWorkspace {
    struct Configuration: Hashable {
        let owner: AccountScope
        let bot, node, revision: String
        let epoch: Int64
        let generation: UUID
    }

    func canChat(_ id: String, display: Bool = false) -> Bool {
        // The current grant controls submission. Core decides whether the host can accept it.
        guard let current = display ? deviceDisplay : current, let bot = current.bots[id], !bot.needsSetup else { return false }
        return current.nodes[bot.host_node_id]?.capabilities?.chat == true
    }

    func configuration(_ id: String, display: Bool = false) -> Configuration? {
        guard let account, let current = display ? baseline : current, let bot = current.bots[id], bot.host_online,
              let node = current.nodes[bot.host_node_id], !node.hasModelSettings, bot.chat_model?.selection == nil, !node.chatProbes.isEmpty,
              let revision = node.host_revision, bot.availability.memoryAvailable else { return nil }
        return Configuration(owner: account, bot: id, node: node.node_id, revision: revision,
                             epoch: bot.host_epoch, generation: lease(node.node_id))
    }
}
