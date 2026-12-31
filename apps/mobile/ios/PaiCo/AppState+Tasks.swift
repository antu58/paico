import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func openTask(_ task: WorkspaceTask) async {
        guard let botID = task.bot_id, !botID.isEmpty, let sessionID = task.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: nil))
            let activityIDs = Set(task.activities.map(\.id))
            let message = conversations.first(where: { $0.id == sessionID })?.realMessages.last { message in
                message.task_card?.task_id == task.id ||
                    (message.question_card?.collaboration.map { activityIDs.contains($0.id) } ?? false) ||
                    message.decisionTaskID == task.id
            }
            searchMessageJump = message.map { .init(sessionID: sessionID, messageID: $0.id) }
            navigationRequest = Destination(id: botID, conversation: sessionID)
        } catch { self.error = error }
    }

    func openTaskActivity(_ activity: TaskActivity, returningTo source: String? = nil) async {
        guard let botID = activity.bot_id, !botID.isEmpty, let sessionID = activity.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: activity.message_id))
            let messages = conversations.first(where: { $0.id == sessionID })?.visibleHistory.messages ?? []
            let message = messages.first { $0.id == activity.message_id } ?? messages.last { message in
                message.id == activity.id || message.task_card?.id == activity.id ||
                message.activityID == (activity.activity_id ?? activity.id) ||
                    message.workerDecision?.worker_id == activity.id ||
                    message.question_card?.collaboration?.id == activity.id
            }
            searchMessageJump = message.map { .init(sessionID: sessionID, messageID: $0.id) }
            if source != sessionID { navigationRequest = Destination(id: botID, conversation: sessionID) }
        } catch { self.error = error }
    }

    func linkedTask(_ code: String) async -> WorkspaceTask? {
        guard signedIn, let account = workspace.account?.user_id, validTaskCode(code) else { return nil }
        if let task = workspace.tasks.first(where: { $0.code == code }) { return task }
        let generation = draftGeneration, identity = session
        let tasks: [WorkspaceTask]
        do {
            tasks = try await preview ? loadTaskList(nil) : repository.tasks(status: "all", taskCode: code).tasks
        } catch SkiffError.expired {
            if !Task.isCancelled, let identity { await expireSession(identity) }
            return nil
        } catch { tasks = [] }
        guard !Task.isCancelled, generation == draftGeneration, signedIn, workspace.account?.user_id == account else { return nil }
        if let task = tasks.first(where: { $0.code == code }) { return task }
        showLocalToast(zh: "任务不存在或无法查看", en: "Task not found or unavailable", resourceType: "task", resourceID: code, error: true)
        return nil
    }

    func loadTaskList(_ filter: TaskFilter?) async throws -> [WorkspaceTask] {
        return try await endpoint.taskList(self, filter: filter)
    }

    func createTask(title: String, description: String, status: String = "planned", requestID: String = UUID().uuidString) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanDescription = description.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanDescription.unicodeScalars.count <= 8000 else {
            return preferences.taskError(SkiffError.invalidInput)
        }
        return await runTaskAction("create") {
            let task = try await endpoint.createTask(self, cleanTitle: cleanTitle, cleanDescription: cleanDescription, status: status, requestID: requestID)
            showLocalToast(zh: "任务已新建", en: "Task created", resourceType: "task", resourceID: task.id)
        }
    }

    func startTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runTaskAction(taskID) {
            try await endpoint.startTask(self, taskID: taskID, version: version)
            showLocalToast(zh: "任务已开始", en: "Task started", resourceType: "task", resourceID: taskID)
        }
    }

    func completeTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runTaskAction(taskID) {
            try await endpoint.completeTask(self, taskID: taskID, version: version)
            showLocalToast(zh: "任务已完成", en: "Task completed", resourceType: "task", resourceID: taskID)
        }
    }

    func cancelTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runTaskAction(taskID) {
            let hasActiveWorkers = try await endpoint.cancelTask(self, taskID: taskID, version: version)
            if hasActiveWorkers {
                showLocalToast(
                    zh: "任务已取消；设备仍在执行，如需停止请前往会话或设备取消。",
                    en: "Task canceled. Device runs continue. Stop them from the chat or device if needed.",
                    resourceType: "task", resourceID: taskID, durationMs: 5000, informational: true
                )
            } else {
                showLocalToast(zh: "任务已取消", en: "Task canceled", resourceType: "task", resourceID: taskID)
            }
        }
    }

    func reopenTask(_ taskID: String, version: Int? = nil, summary: String? = nil) async -> String? {
        guard (summary?.unicodeScalars.count ?? 0) <= 4000 else {
            return preferences.taskError(SkiffError.invalidInput)
        }
        return await runTaskAction(taskID) {
            try await endpoint.reopenTask(self, taskID: taskID, version: version, summary: summary)
            showLocalToast(zh: "任务已重新打开", en: "Task reopened", resourceType: "task", resourceID: taskID)
        }
    }

    func editTask(_ taskID: String, version: Int? = nil, title: String, summary: String, description: String? = nil, status: String? = nil) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSummary = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanSummary.unicodeScalars.count <= 4000 else {
            return preferences.taskError(SkiffError.invalidInput)
        }
        return await runTaskAction(taskID) {
            try await endpoint.editTask(self, taskID: taskID, version: version, cleanTitle: cleanTitle, cleanSummary: cleanSummary, description: description, status: status)
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "task", resourceID: taskID)
        }
    }

    func applyRemoteTask(_ task: WorkspaceTask, expectedSession: AuthSession?, expectedID: String? = nil) throws {
        guard !preview, session == expectedSession else { throw CancellationError() }
        guard expectedID == nil || expectedID == task.id else { throw SkiffError.invalidResponse }
        if let current = workspace.tasks.first(where: { $0.id == task.id }),
           (current.version ?? 0) > (task.version ?? 0) { return }
        applyTaskMutation(task)
        // A successful write is authoritative even when the follow-up sync fails.
        requestSync(workspace: true, transfers: false, refreshTasks: true)
    }

    func runTaskAction(_ key: String, operation: () async throws -> Void) async -> String? {
        guard !key.isEmpty, !taskActionsInFlight.contains(key) else { return nil }
        taskActionsInFlight.insert(key)
        let expectedSession = session
        let expectedPreview = preview
        defer {
            if session == expectedSession, preview == expectedPreview { taskActionsInFlight.remove(key) }
        }
        do {
            try await operation()
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            if case SkiffError.http(409, _) = error, !preview, session == expectedSession {
                requestSync(workspace: true, transfers: false, refreshTasks: true)
            }
            return preferences.taskError(error)
        }
    }

    func applyTaskMutation(_ task: WorkspaceTask) {
        var next = workspace
        func replace(_ rows: [WorkspaceTask], include: Bool) -> [WorkspaceTask] {
            var result = rows.filter { $0.id != task.id }
            if include { result.append(task) }
            return result.sorted {
                $0.updated_at == $1.updated_at ? $0.id < $1.id : $0.updated_at > $1.updated_at
            }
        }
        next.tasks = replace(workspace.tasks, include: task.isActive)
        if let preview = endpoint as? PreviewRepository {
            preview.history = replace(preview.history, include: !task.isActive)
        }
        // Publish a single workspace value so the same ID cannot briefly
        // appear in both the active and historical lists across surfaces.
        revision += 1
        workspace = next
        taskRevision += 1
    }

    func answerTask(_ message: ChatMessage, decision: String, cancel: Bool) async -> Bool {
        await perform {
            guard message.pendingCard, let card = message.question_card, card.kind == "item-decision",
                  let task = card.task_id, let version = card.version else { throw SkiffError.invalidInput }
            let fields = try message.decisionFields(["status": cancel ? "canceled" : "done", "decision": decision, "expected_version": version])
            try await endpoint.answerTask(self, task: task, fields: fields)
            try await reload(refreshTasks: true)
        }
    }
}
