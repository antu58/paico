import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func settleDecision(sessionID: String, task: String, activity: String, status: String) {
        guard !task.isEmpty, !activity.isEmpty,
              let c = conversations.firstIndex(where: { $0.id == sessionID }),
              let message = conversations[c].message(activity), message.activityID == activity,
              message.decisionTaskID == task, message.settledCardStatus == nil else { return }
        let allowed = message.isApproval ? ["allowed", "denied", "expired"] : ["confirmed", "canceled", "expired"] + (message.question_card?.kind == "pai-delete" ? ["missing"] : [])
        guard allowed.contains(status) else { return }
        revision += 1 // Discard any in-flight delta that still shows this card as pending.
        conversations[c].updateCards { rows in
            if let index = rows.firstIndex(where: { $0.id == activity && $0.decisionTaskID == task }) {
                rows[index].card_status = status
            }
        }
        endpoint.didSettle(self, sessionID: sessionID, task: task, activity: activity, status: status)
    }

    func refreshApproval(sessionID: String, message: ChatMessage) async {
        guard !preview, let account = session, let task = message.decisionTaskID else { return }
        defer {
            if session == account { requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [sessionID]) }
        }
        guard let page = try? await historyPage(sessionID, through: message.id),
              account == session, let row = page.items.first(where: {
                  $0.id == message.id && $0.decisionTaskID == task && $0.question_card?.approval_id == message.question_card?.approval_id
              }),
              let status = row.settledCardStatus else { return }
        settleDecision(sessionID: sessionID, task: task, activity: message.id, status: status)
    }

    func paiDecision(sessionID: String, message: ChatMessage, decision: String) async -> String? {
        guard !preview, approvalsOnline, let account = session, !approvalRequests.contains(message.id),
              let row = chatConversation(sessionID)?.message(message.id), row.question_card == message.question_card,
              row.pendingCard, row.execution_route == nil, let card = row.question_card, row.isPaiProposal,
              ["confirm", "cancel"].contains(decision) || card.kind == "pai-create" && decision == "preview",
              card.revision == 1, (card.deadline ?? .distantPast) > Date() else { return nil }
        approvalRequests.insert(row.id)
        defer { if session == account { approvalRequests.remove(row.id) } }
        do {
            struct Receipt: Decodable { let persona: String? }
            let receipt: Receipt = try await repository.write(sessionPath(sessionID, suffix: "/" + card.kind), "POST",
                row.decisionFields(["expected_revision": 1, "decision": decision]))
            guard account == session else { return nil }
            if decision == "preview", let text = receipt.persona, !text.isEmpty { return text }
        } catch SkiffError.expired {
            await expireSession(account)
        } catch {
            guard account == session else { return nil }
            let copy: (String, String)
            if card.kind == "pai-delete" {
                switch error {
                case SkiffError.http(_, "PAI_NOT_FOUND"): copy = ("该派派已不存在。", "This Pai no longer exists.")
                case SkiffError.http(403, _): copy = ("无权删除该派派。", "You no longer have permission to delete this Pai.")
                default: copy = ("删除申请未更新，请核对原卡及进行中的任务。", "Deletion not updated. Check the card and active tasks.")
                }
            } else if case SkiffError.http(_, let code) = error,
                      ["PAI_HOST_OFFLINE", "HOST_AGENT_UNAVAILABLE", "HOST_STORAGE_UNAVAILABLE", "HOST_TIMEOUT", "DEVICE_PAUSED"].contains(code) {
                copy = ("设备暂不可用，请检查连接和智能体后重试。", "Device unavailable. Check the connection and agent, then retry.")
            } else {
                copy = ("未能处理创建申请，请核对原卡后重试。", "Could not process the request. Check the card and try again.")
            }
            showLocalToast(zh: copy.0, en: copy.1, resourceType: "message", resourceID: row.id, error: true)
        }
        if session == account { requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [sessionID]) }
        return nil
    }

    func answerApproval(sessionID: String, message: ChatMessage, decision: String) async {
        guard !sessionID.isEmpty, ["allow", "deny"].contains(decision),
              let current = chatConversation(sessionID)?.message(message.id),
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
            requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [sessionID])
        } catch SkiffError.expired {
            if let account { await expireSession(account) }
        } catch {
            guard session == account else { return }
            await refreshApproval(sessionID: sessionID, message: message)
            guard session == account else { return }
            switch error {
            case SkiffError.http(409, _), SkiffError.workspaceActionExpired:
                observe(.conflict)
                showLocalToast(zh: "申请状态已变更，请查看最新消息", en: "Request changed. Check the latest message.", resourceType: "message", resourceID: message.id)
            default: showLocalToast(zh: "未能确认申请，请检查连接", en: "Could not confirm. Check your connection.", resourceType: "message", resourceID: message.id)
            }
        }
    }

    func answerWorkspaceAction(sessionID: String, messageID: String, action: WorkspaceAction, choice: String) async -> String? {
        guard ["confirm", "cancel"].contains(choice), !workspaceActionsInFlight.contains(messageID) else { return nil }
        guard let conversation = conversations.first(where: { $0.id == sessionID }),
              let message = conversation.message(messageID), message.pendingCard, message.workspaceAction == action,
              let task = message.decisionTaskID, (try? message.decisionFields([:])) != nil else {
            return preferences.workspaceActionError(SkiffError.http(409, "conflict"))
        }
        let expectedSession = session
        let generation = draftGeneration
        workspaceActionsInFlight.insert(messageID)
        defer { if generation == draftGeneration { workspaceActionsInFlight.remove(messageID) } }
        let refreshNodes = action.action == "disable_device_agent"
        do {
            try await endpoint.answerWorkspace(self, sessionID: sessionID, message: message, action: action, choice: choice)
            guard generation == draftGeneration else { return nil }
                settleDecision(sessionID: sessionID, task: task, activity: messageID,
                               status: choice == "confirm" ? "confirmed" : "canceled")
            try? await reload(refreshNodes: refreshNodes, refreshTasks: true, sessionIDs: [sessionID])
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            guard generation == draftGeneration else { return nil }
            // Keep both actions locked until the authoritative card has been read back.
            try? await reload(refreshNodes: refreshNodes, refreshTasks: true, sessionIDs: [sessionID])
            guard generation == draftGeneration else { return nil }
            if case SkiffError.workspaceActionExpired = error {
                settleDecision(sessionID: sessionID, task: task, activity: messageID, status: "expired")
            }
            return preferences.workspaceActionError(error)
        }
    }

    func cancelCollaboration(_ collaboration: BotCollaboration) async {
        await perform {
            try await endpoint.cancelCollaboration(self, collaboration: collaboration)
        }
    }
    @discardableResult
    func cancelWorkers(sessionID: String, activities: [String]) async -> Bool {
        func selected(_ row: Worker) -> Bool {
            row.session_id == sessionID && (row.status == "queued" || row.status == "running") && activities.contains(row.stop_id ?? row.id)
        }
        guard workspace.workers.contains(where: selected) else { return false }
        var canceled = 0
        _ = await perform {
            canceled = try await endpoint.cancelWorkers(self, sessionID: sessionID, activities: activities)
            // A partial match can include a finished or resumed attempt. Only the server knows which.
            if canceled == activities.count {
                for row in workspace.workers.filter(selected) {
                    applyWorkerCancellation(workerID: row.id, sessionID: sessionID)
                }
            }
            try await reload()
        }
        return canceled > 0
    }

    func applyWorkerCancellation(workerID: String, sessionID: String?) {
        if let w = workspace.workers.firstIndex(where: { $0.id == workerID }) {
            workspace.workers[w].status = "canceled"
            workspace.workers[w].log_summary = preferences.text("用户取消任务", "Cancelled by user")
        }
        for i in conversations.indices {
            var conversation = conversations[i]
            let related: (ChatMessage) -> Bool = { $0.task_card?.id == workerID || $0.workerDecision?.worker_id == workerID }
            guard conversation.id == sessionID || conversation.messages.contains(where: related) ||
                    conversation.window?.history.messages.contains(where: related) == true else { continue }
            conversation.updateCards { rows in
                for m in rows.indices where related(rows[m]) {
                    if rows[m].task_card?.id == workerID { rows[m].task_card?.status = "canceled" }
                    if rows[m].workerDecision?.worker_id == workerID, rows[m].pendingCard { rows[m].card_status = "canceled" }
                }
            }
            let otherWorkers = workspace.workers.filter { $0.session_id == conversation.id }

            let collaborating = workspace.collaborations.contains { $0.affectsSession(conversation.id) && $0.executing }
            conversation.status = conversation.foregroundBusy || collaborating ||
                otherWorkers.contains { ["queued", "running"].contains($0.status) } ? "running" : "idle"
            conversation.updated_at = Conversation.now()
            conversations[i] = conversation
            endpoint.didCancelWorker(self, sessionID: conversation.id)
        }
    }

    func answerWorkerDecision(sessionID: String, messageID: String, decision: WorkerDecision, optionID: String, customInput: String = "") async -> Bool {
        await perform {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let message = conversations[c].message(messageID), message.pendingCard,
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
    func confirmExecution(sessionID: String, nodeID: String? = nil, startingDirectory: String? = nil, confirm: Bool = true, messageID: String? = nil) async -> Bool {
        await perform {
            guard let conversation = conversations.first(where: { $0.id == sessionID }),
                  let pendingMessage = conversation.pendingDecision(messageID, kind: "execution-route") else { throw SkiffError.invalidInput }
            if confirm {
                guard let nodeID, let node = workspace.nodes.first(where: { $0.id == nodeID }), canExecute(on: node),
                      pendingMessage.execution_route?.options?.contains(where: { $0.id == nodeID && $0.online }) ?? (node.readyWorkerEngine != nil),
                      startingDirectory?.isEmpty != false || ["desktop", "server"].contains(node.type)
                else { throw SkiffError.invalidInput }
            }
            var fields: [String: Any] = ["confirm": confirm]
            if let nodeID { fields["node_id"] = nodeID }
            if let startingDirectory, !startingDirectory.isEmpty { fields["local_path"] = startingDirectory }
            try await endpoint.execute(self, sessionID: sessionID, fields: pendingMessage.decisionFields(fields), nodeID: nodeID, confirm: confirm)
            try await reload()
        }
    }
}
