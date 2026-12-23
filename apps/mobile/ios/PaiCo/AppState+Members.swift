import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    @discardableResult
    func setScheduleEnabled(_ id: String, enabled: Bool) async -> Bool {
        await perform(onFailure: {
            self.showLocalToast(zh: "无法更新定时任务，请重试。", en: "Could not update the schedule. Try again.",
                                resourceType: "schedule", resourceID: id, error: true)
        }) {
            guard let task = workspace.schedules.first(where: { $0.id == id }), !task.completed else { throw SkiffError.invalidInput }
            let updated = try await endpoint.setSchedule(self, task: task, enabled: enabled)
            workspace.schedules.upsert(updated)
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
            guard let task = workspace.schedules.first(where: { $0.id == id }), !task.running else { throw SkiffError.invalidInput }
            try await endpoint.runSchedule(self, task: task)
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
            try await endpoint.deleteSchedule(self, id: id)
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
    func memberConnectors(_ botID: String) -> [Connector] {
        workspace.bots.first { $0.id == botID }?.connectors ?? []
    }
    func replaceConnectors(_ rows: [Connector], for botID: String) {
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
    func storeConnector(_ row: Connector, owner: String, id: String?) throws {
        guard owner == row.bot_id, id == nil || id == row.id else { throw SkiffError.invalidResponse }
        var rows = memberConnectors(owner)
        rows.upsert(row)
        replaceConnectors(rows, for: owner)
    }

    func saveMemberConnector(_ botID: String, draft: ConnectorDraft, baseline: Connector?) async throws -> ConnectorWriteResponse {
        guard draft.valid else { throw SkiffError.invalidInput }
        return try await mutateMemberResource(botID) {
            let result = try await endpoint.saveConnector(self, botID: botID, draft: draft, baseline: baseline)
            try storeConnector(result.connector, owner: botID, id: baseline?.id)
            return result
        }
    }
    func setConnectorEnabled(_ row: Connector, enabled: Bool) async throws {
        try await mutateMemberResource(row.bot_id) {
            let next = try await endpoint.setConnector(self, row: row, enabled: enabled)
            try storeConnector(next, owner: row.bot_id, id: row.id)
        }
    }
    func testMemberConnector(_ row: Connector) async throws {
        try await mutateMemberResource(row.bot_id) {
            let next = try await endpoint.testConnector(self, row: row)
            try storeConnector(next, owner: row.bot_id, id: row.id)
        }
    }
    func rotateConnectorSecret(_ row: Connector, proposed: String) async throws -> ConnectorWriteResponse {
        try await mutateMemberResource(row.bot_id) {
            let result = try await endpoint.rotateSecret(self, row: row, proposed: proposed)
            guard result.secret?.isEmpty == false else { throw SkiffError.invalidResponse }
            try storeConnector(result.connector, owner: row.bot_id, id: row.id)
            return result
        }
    }
    func deleteMemberConnector(_ row: Connector) async throws {
        try await mutateMemberResource(row.bot_id) {
            try await endpoint.deleteConnector(self, row: row)
            replaceConnectors(memberConnectors(row.bot_id).filter { $0.id != row.id }, for: row.bot_id)
        }
    }
    func closeConnectorConversation(_ conversation: Conversation) async -> Bool {
        guard conversation.connector_kind != nil, conversation.closed_at == nil else { return true }
        return await perform {
            let stamp = try await endpoint.closeConversation(self, conversation: conversation)
            if let index = conversations.firstIndex(where: { $0.id == conversation.id }) { conversations[index].closed_at = stamp }
            if let index = workspace.sessions.firstIndex(where: { $0.id == conversation.id }) { workspace.sessions[index].closed_at = stamp }
            _ = collapseConversation(conversation.id, confirmed: true)
        }
    }

    func mutateMemberResource<T>(_ botID: String, operation: () async throws -> T) async throws -> T {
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

    func saveBotProfile(_ bot: Bot, baseline: Bot) async -> Bool {
        let avatarChanged = bot.avatar != baseline.avatar
        let owner = hosts?.account
        let saved = await perform(onFailure: {
            guard self.signedIn, self.hosts?.account == owner else { return }
            self.showLocalToast(zh: avatarChanged ? "头像保存失败，请重试。" : "派派资料保存失败，请重试。",
                                en: avatarChanged ? "Could not save the avatar. Try again." : "Could not save Pai details. Try again.",
                                resourceType: "bot", resourceID: bot.id, error: true)
        }) {
            guard signedIn, baseline.id == bot.id,
                  let current = workspace.bots.first(where: { $0.id == bot.id }),
                  current.deleting_at == nil, bot.profileValidation == nil else { throw SkiffError.invalidInput }
            if avatarChanged {
                guard baseline.avatar == current.avatar,
                      JellyPhoto.image(bot.avatar, ella: current.protected) != nil ||
                      SoftAvatarCatalog.shared.choices(ella: current.protected).contains(where: { $0.id == bot.avatar })
                else { throw SkiffError.invalidInput }
            }
            let fields = bot.profileChanges(from: baseline)
            guard !fields.isEmpty else { return }
            try await endpoint.saveProfile(self, bot: bot, baseline: baseline, current: current)
            guard signedIn, hosts?.account == owner else { throw SkiffError.invalidInput }
            try await reload()
            if avatarChanged, workspace.bots.first(where: { $0.id == bot.id })?.avatar != bot.avatar {
                throw SkiffError.invalidResponse
            }
        }
        guard signedIn, hosts?.account == owner else { return false }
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
            try await endpoint.saveSkills(self, botID: botID, current: current, additions: additions, removals: removals)
            try await reload()
        }
        if saved, !adding.isEmpty || !removing.isEmpty {
            showLocalToast(zh: "派派技能已更新", en: "Pai skills updated", resourceType: "bot", resourceID: botID)
        }
        return saved
    }
    func deleteBot(_ bot: Bot) async -> Bool {
        guard !deletingBotIDs.contains(bot.id) else { return false }
        let accepted = await perform {
            guard let current = workspace.bots.first(where: { $0.id == bot.id }) else { throw SkiffError.invalidInput }
            guard !current.protected else { throw SkiffError.http(403, "SECRETARY_PROTECTED") }
            deletingBotIDs.insert(bot.id)
            try await endpoint.deleteBot(self, bot: bot)
        }
        if !accepted { deletingBotIDs.remove(bot.id) }
        else {
            for draft in newChatDrafts.values.filter({ $0.botID == bot.id }) { discardNewChat(draft.draftSessionId) }
        }
        return accepted
    }

    func removeBots(_ ids: Set<String>) {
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
}
