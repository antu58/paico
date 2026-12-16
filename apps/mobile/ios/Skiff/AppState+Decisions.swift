import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func settleDecision(sessionID: String, task: String, activity: String, status: String) {
        guard !task.isEmpty, !activity.isEmpty,
              let c = conversations.firstIndex(where: { $0.id == sessionID }),
              let m = conversations[c].messages.firstIndex(where: {
                  $0.id == activity && $0.activityID == activity && $0.decisionTaskID == task && $0.settledCardStatus == nil
              }) else { return }
        let approval = conversations[c].messages[m].isApproval
        guard (approval ? ["allowed", "denied", "expired"] : ["confirmed", "canceled", "expired"]).contains(status) else { return }
        revision += 1 // Discard any in-flight delta that still shows this card as pending.
        conversations[c].messages[m].card_status = status
        endpoint.didSettle(self, sessionID: sessionID, task: task, activity: activity, status: status)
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
        do {
            let status = try await endpoint.approve(self, sessionID: sessionID, current: current, approval: approval, task: task, decision: decision)
            guard session == account else { return }
            settleDecision(sessionID: sessionID, task: task, activity: message.id, status: status)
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
        guard ["confirm", "cancel"].contains(choice), !workspaceActionsInFlight.contains(messageID) else { return nil }
        guard let message = conversations.first(where: { $0.id == sessionID })?.messages.first(where: { $0.id == messageID }),
              message.pendingCard, message.workspaceAction == action, !action.proposal_id.isEmpty,
              let task = message.decisionTaskID, (try? message.decisionFields([:])) != nil else {
            return preferences.workspaceActionError(SkiffError.http(409, "conflict"))
        }
        workspaceActionsInFlight.insert(messageID)
        defer { workspaceActionsInFlight.remove(messageID) }
        let expectedSession = session
        do {
            try await endpoint.answerWorkspace(self, sessionID: sessionID, message: message, action: action, choice: choice)
            guard session == expectedSession else { return nil }
            settleDecision(sessionID: sessionID, task: task, activity: messageID, status: choice == "confirm" ? "confirmed" : "canceled")
            try? await reload(refreshNodes: action.action == "disable_device_agent", refreshProjects: true, sessionIDs: [sessionID])
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            guard session == expectedSession else { return nil }
            try? await reload(refreshNodes: action.action == "disable_device_agent", refreshProjects: true, sessionIDs: [sessionID])
            if case SkiffError.workspaceActionExpired = error, session == expectedSession {
                settleDecision(sessionID: sessionID, task: task, activity: messageID, status: "expired")
            }
            return preferences.workspaceActionError(error)
        }
    }

    // Actual confirmation is always performed by the session endpoint.
    func answerRelation(sessionID: String, proposal: RelationProposal, choice: String, messageID: String? = nil) async -> Bool {
        await perform {
            guard let conversation = conversations.first(where: { $0.id == sessionID }),
                  let message = conversation.pendingDecision(messageID, kind: "project-relation"),
                  message.question_card?.relation == proposal else { throw SkiffError.http(409, "STALE_RELATION") }
            let fields = try message.decisionFields(["proposal_id": proposal.proposal_id, "choice": choice])
            try await endpoint.answerRelation(self, sessionID: sessionID, proposal: proposal, choice: choice, fields: fields)
            try await reload()
        }
    }
    func answerGroupQuestion(sessionID: String, name: String = "", description: String = "", projects: [String] = [], confirm: Bool = true, messageID: String? = nil) async -> Bool {
        await perform {
            guard let c = conversations.first(where: { $0.id == sessionID }),
                  let message = c.pendingDecision(messageID, kind: "group-bootstrap") else { throw SkiffError.invalidInput }
            let fields = try message.decisionFields(["confirm": confirm, "name": name, "description": description, "project_ids": projects])
            try await endpoint.answerGroup(self, sessionID: sessionID, fields: fields)
            try await reload()
        }
    }
    func cancelCollaboration(_ collaboration: BotCollaboration) async {
        await perform {
            try await endpoint.cancelCollaboration(self, collaboration: collaboration)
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
            try await endpoint.cancelWorker(self, workerID: workerID)
            committed = true
            // The cancellation is committed. Close the matching decision and
            // status cards even if the follow-up snapshot is temporarily unavailable.
            applyWorkerCancellation(workerID: workerID, sessionID: worker?.session_id)
            try await reload()
        }
        return success || committed
    }

    func applyWorkerCancellation(workerID: String, sessionID: String?) {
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

            let collaborating = workspace.collaborations.contains { $0.affectsSession(conversation.id) && $0.executing }
            conversation.status = conversation.foregroundBusy || collaborating || conversation.executingWorkers ||
                otherWorkers.contains { ["queued", "running"].contains($0.status) } ? "running" : "idle"
            conversation.updated_at = canceled.updated_at
            conversations[i] = conversation
            endpoint.didCancelWorker(self, sessionID: conversation.id)
        }
    }

    func answerWorkerDecision(sessionID: String, messageID: String, decision: WorkerDecision, optionID: String, customInput: String = "") async -> Bool {
        await perform {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let message = conversations[c].pendingWorkerDecisions.first(where: { $0.id == messageID }),
                  let current = message.workerDecision,
                  current == decision, !current.worker_id.isEmpty, !current.question_id.isEmpty else { throw SkiffError.http(409, "WORKER_DECISION_EXPIRED") }
            let chosen = current.optionsIncludingCancellation(cancelLabel: preferences.text("取消任务", "Cancel task"))
                .first(where: { $0.id == optionID })
            guard chosen != nil || (optionID.isEmpty && current.kind == "decision" && current.allow_custom_input == true && !customInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) else { throw SkiffError.invalidInput }
            var fields = ["worker_id": current.worker_id, "question_id": current.question_id, "option_id": optionID]
            let input = current.allow_custom_input == true ? customInput.trimmingCharacters(in: .whitespacesAndNewlines) : ""
            if !input.isEmpty { fields["custom_input"] = input }
            let payload = try message.decisionFields(fields)
            let account = session
            try await endpoint.answerWorker(self, sessionID: sessionID, fields: payload, canceled: chosen?.isCancellation == true, input: input)
            guard session == account, let task = message.decisionTaskID else { return }
            settleDecision(sessionID: sessionID, task: task, activity: messageID, status: chosen?.isCancellation == true ? "canceled" : "confirmed")
            try await reload()
        }
    }
    func confirmExecution(sessionID: String, nodeID: String? = nil, authorizedDirectory: String? = nil, confirm: Bool = true, messageID: String? = nil) async -> Bool {
        await perform {
            guard let conversation = conversations.first(where: { $0.id == sessionID }),
                  let pendingMessage = conversation.pendingDecision(messageID, kind: "execution-route") else { throw SkiffError.invalidInput }
            if confirm, let nodeID, !workspace.nodes.contains(where: { $0.id == nodeID && $0.supportsAgents }) { throw SkiffError.invalidInput }
            var fields: [String: Any] = ["confirm": confirm]
            if let nodeID { fields["node_id"] = nodeID }
            if let authorizedDirectory, !authorizedDirectory.isEmpty { fields["local_path"] = authorizedDirectory }
            try await endpoint.execute(self, sessionID: sessionID, fields: pendingMessage.decisionFields(fields), nodeID: nodeID, confirm: confirm)
            try await reload()
        }
    }
}
