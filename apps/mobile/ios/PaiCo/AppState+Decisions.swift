import SwiftUI
import NetworkBasePush
import CryptoKit

enum FolderGrantIssue: Equatable {
    case failed(String), changed, offline, update, conflict, unknown

    @MainActor func description(_ p: Preferences) -> String {
        switch self {
        case .failed(let text): text.isEmpty ? p.text("设备未确认写入，请核对设备详情。", "Access unconfirmed. Check device details.") : text
        case .changed: p.text("设备已重新连接，请重新申请。", "The device reconnected. Request access again.")
        case .offline: p.text("设备离线，未授权。请在设备上线后重新申请。", "Device offline. No access granted. Request again once online.")
        case .update: p.text("请更新派派协作后再核对申请。", "Update PaiCo to review this request.")
        case .conflict: p.text("申请状态已变化，请查看最新消息。", "The request changed. Check the latest message.")
        case .unknown: p.text("提交结果未确认，请查看最新消息并核对设备详情。", "Decision unconfirmed. Check the latest message and device details.")
        }
    }
}

extension AppState {
    func settleDecision(sessionID: String, task: String, activity: String, status: String) {
        guard !task.isEmpty, !activity.isEmpty,
              let c = conversations.firstIndex(where: { $0.id == sessionID }),
              let m = conversations[c].messages.firstIndex(where: {
                  $0.id == activity && $0.activityID == activity && $0.decisionTaskID == task && $0.settledCardStatus == nil
              }) else { return }
        let approval = conversations[c].messages[m].isApproval
        let folderGrant = conversations[c].messages[m].workspaceAction?.folderGrant == true
        guard (approval ? ["allowed", "denied", "expired"] : ["confirmed", "canceled", "expired"]).contains(status)
                || (folderGrant && status == "denied") else { return }
        revision += 1 // Discard any in-flight delta that still shows this card as pending.
        conversations[c].messages[m].card_status = status
        endpoint.didSettle(self, sessionID: sessionID, task: task, activity: activity, status: status)
    }

    func refreshApproval(sessionID: String, message: ChatMessage) async {
        guard !preview, let account = session, let task = message.decisionTaskID else { return }
        defer {
            if session == account { requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [sessionID]) }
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
            requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [sessionID])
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

    func answerWorkspaceAction(sessionID: String, messageID: String, action: WorkspaceAction, choice: String,
                               shown: QuestionCard? = nil, owner: UUID? = nil) async -> String? {
        guard ["confirm", "cancel"].contains(choice), !workspaceActionsInFlight.contains(messageID) else { return nil }
        guard let conversation = conversations.first(where: { $0.id == sessionID }),
              let message = conversation.history.byID[messageID], message.pendingCard, message.workspaceAction == action,
              let task = message.decisionTaskID, (try? message.decisionFields([:])) != nil else {
            return preferences.workspaceActionError(SkiffError.http(409, "conflict"))
        }
        let grant = action.folderGrant
        if grant {
            guard session != nil, owner == draftGeneration, activeConversation == sessionID, !conversation.foregroundBusy,
                  message.question_card == shown, let key = shown?.grantKey, folderGrantIssues[key] == nil else {
                return FolderGrantIssue.conflict.description(preferences)
            }
        }
        let expectedSession = session
        let generation = draftGeneration
        workspaceActionsInFlight.insert(messageID)
        defer { if generation == draftGeneration { workspaceActionsInFlight.remove(messageID) } }
        let refreshNodes = grant || action.action == "disable_device_agent"
        func originalCard() -> ChatMessage? {
            guard generation == draftGeneration,
                  let row = conversations.first(where: { $0.id == sessionID })?.history.byID[messageID],
                  row.question_card == message.question_card else { return nil }
            return row
        }
        do {
            try await endpoint.answerWorkspace(self, sessionID: sessionID, message: message, action: action, choice: choice)
            guard generation == draftGeneration else { return nil }
            if !grant || originalCard() != nil {
                settleDecision(sessionID: sessionID, task: task, activity: messageID,
                               status: choice == "confirm" ? "confirmed" : grant ? "denied" : "canceled")
            }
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
            if case SkiffError.workspaceActionExpired = error, !grant || originalCard() != nil {
                settleDecision(sessionID: sessionID, task: task, activity: messageID, status: "expired")
            }
            if grant, let key = shown?.grantKey, let current = originalCard() {
                if let receipt = error as? FolderGrantReceipt, receipt.session_id == sessionID,
                   receipt.proposal_id == action.proposal_id, current.settledCardStatus == nil || current.settledCardStatus == "confirmed" {
                    // The owner decision is final even if the device could not apply it.
                    settleDecision(sessionID: sessionID, task: task, activity: messageID, status: "confirmed")
                    folderGrantIssues[key] = .failed(receipt.text)
                } else if current.pendingCard {
                    if case SkiffError.http(409, let code) = error {
                        if code.hasPrefix("FOLDER_GRANT_OFFLINE") { folderGrantIssues[key] = .offline }
                        else if code.hasPrefix("FOLDER_GRANT_CHANGED") { folderGrantIssues[key] = .changed }
                        else if code.hasPrefix("FOLDER_GRANT_CLIENT_UPDATE") { folderGrantIssues[key] = .update }
                        else { folderGrantIssues[key] = .conflict }
                    } else { folderGrantIssues[key] = .unknown }
                }
            }
            return grant ? nil : preferences.workspaceActionError(error)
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
                conversation.messages.contains { $0.pendingCard && $0.workerDecision?.worker_id == workerID }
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
        if let w = workspace.workers.firstIndex(where: { $0.id == workerID }) {
            workspace.workers[w].status = "canceled"
            workspace.workers[w].log_summary = preferences.text("用户取消任务", "Cancelled by user")
        }
        for i in conversations.indices {
            var conversation = conversations[i]
            let affected = conversation.id == sessionID ||
                conversation.messages.contains { $0.task_card?.id == workerID || $0.workerDecision?.worker_id == workerID }
            guard affected else { continue }
            for m in conversation.messages.indices {
                if conversation.messages[m].task_card?.id == workerID {
                    conversation.messages[m].task_card?.status = "canceled"
                }
                if conversation.messages[m].workerDecision?.worker_id == workerID, conversation.messages[m].pendingCard {
                    conversation.messages[m].card_status = "canceled"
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
            if confirm {
                guard let nodeID, let node = workspace.nodes.first(where: { $0.id == nodeID }), canExecute(on: node),
                      pendingMessage.execution_route?.options?.contains(where: { $0.id == nodeID && $0.online }) ?? (node.readyWorkerEngine != nil),
                      authorizedDirectory?.isEmpty != false || (!node.isCloud && canUseHost(nodeID, \.working_folders))
                else { throw SkiffError.invalidInput }
            }
            var fields: [String: Any] = ["confirm": confirm]
            if let nodeID { fields["node_id"] = nodeID }
            if let authorizedDirectory, !authorizedDirectory.isEmpty { fields["local_path"] = authorizedDirectory }
            try await endpoint.execute(self, sessionID: sessionID, fields: pendingMessage.decisionFields(fields), nodeID: nodeID, confirm: confirm)
            try await reload()
        }
    }
}
