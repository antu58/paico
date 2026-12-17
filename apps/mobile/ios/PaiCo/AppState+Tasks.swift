import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func openProjectTask(_ task: ProjectActiveTask) async {
        guard let id = task.session_id, !id.isEmpty else { return }
        do {
            // A workspace row may contain only session metadata. Resolve the
            // history before selecting the target, just as a search result does.
            try await prepareSearchTarget(.conversation(botID: task.bot_id, sessionID: id, messageID: nil))
            let message = conversations.first(where: { $0.id == id })?.realMessages.last { message in
                message.task_card?.id == task.worker_id || message.worker_ids?.contains(task.worker_id) == true ||
                    message.workers?.contains(where: { $0.id == task.worker_id }) == true ||
                    message.workerDecision?.worker_id == task.worker_id
            }
            searchMessageJump = message.map { .init(sessionID: id, messageID: $0.id) }
            navigationRequest = Destination(id: task.bot_id, conversation: id)
        } catch { self.error = error }
    }

    func openProjectTask(_ task: ProjectTask) async {
        guard let botID = task.bot_id, !botID.isEmpty, let sessionID = task.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: nil))
            let activityIDs = Set(task.activities.map(\.id))
            let message = conversations.first(where: { $0.id == sessionID })?.realMessages.last { message in
                message.item_id == task.id || message.task_card?.task_id == task.id ||
                    (message.worker_ids ?? []).contains(where: { activityIDs.contains($0) }) ||
                    (message.workers ?? []).contains(where: { activityIDs.contains($0.id) }) ||
                    (message.question_card?.collaboration.map { activityIDs.contains($0.id) } ?? false) ||
                    message.decisionTaskID == task.id
            }
            searchMessageJump = message.map { .init(sessionID: sessionID, messageID: $0.id) }
            navigationRequest = Destination(id: botID, conversation: sessionID)
        } catch { self.error = error }
    }

    func openProjectActivity(_ activity: ProjectActivity, returningTo source: String? = nil) async {
        guard let botID = activity.bot_id, !botID.isEmpty, let sessionID = activity.session_id, !sessionID.isEmpty else { return }
        do {
            try await prepareSearchTarget(.conversation(botID: botID, sessionID: sessionID, messageID: activity.message_id))
            let messages = conversations.first(where: { $0.id == sessionID })?.realMessages ?? []
            let message = messages.first { $0.id == activity.message_id } ?? messages.last { message in
                message.id == activity.id || message.task_card?.id == activity.id ||
                message.activityID == (activity.activity_id ?? activity.id) ||
                    message.worker_ids?.contains(activity.id) == true ||
                    message.workers?.contains(where: { $0.id == activity.id }) == true ||
                    message.workerDecision?.worker_id == activity.id ||
                    message.question_card?.collaboration?.id == activity.id
            }
            let time = Conversation.parseDate(activity.updated_at)
            var target = message?.id
            if target == nil, time != .distantPast {
                target = messages.filter { $0.created_at != nil }.min {
                    abs(Conversation.parseDate($0.created_at).timeIntervalSince(time)) <
                    abs(Conversation.parseDate($1.created_at).timeIntervalSince(time))
                }?.id
            }
            searchMessageJump = target.map { .init(sessionID: sessionID, messageID: $0) }
            if source != sessionID { navigationRequest = Destination(id: botID, conversation: sessionID) }
        } catch { self.error = error }
    }

    func loadProjectTasksHistory(_ projectID: String) async throws -> [ProjectTask] {
        return try await endpoint.taskHistory(self, projectID: projectID)
    }

    func loadTaskList(_ filter: ProjectTaskFilter) async throws -> [ProjectTask] {
        return try await endpoint.taskList(self, filter: filter)
    }

    func createProjectTask(_ projectID: String?, title: String, description: String, status: String = "planned", requestID: String = UUID().uuidString) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanDescription = description.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanDescription.unicodeScalars.count <= 8000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction("create:" + (projectID ?? "")) {
            let task = try await endpoint.createTask(self, projectID: projectID, cleanTitle: cleanTitle, cleanDescription: cleanDescription, status: status, requestID: requestID)
            showLocalToast(zh: "任务已新建", en: "Task created", resourceType: "task", resourceID: task.id)
        }
    }

    func linkTask(_ task: ProjectTask, projectID: String?) async -> String? {
        await runProjectTaskAction(task.id) {
            try await endpoint.linkTask(self, task: task, projectID: projectID)
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "task", resourceID: task.id)
        }
    }
    func startProjectTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runProjectTaskAction(taskID) {
            try await endpoint.startTask(self, taskID: taskID, version: version)
            showLocalToast(zh: "任务已开始", en: "Task started", resourceType: "task", resourceID: taskID)
        }
    }

    func completeProjectTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runProjectTaskAction(taskID) {
            try await endpoint.completeTask(self, taskID: taskID, version: version)
            showLocalToast(zh: "任务已完成", en: "Task completed", resourceType: "task", resourceID: taskID)
        }
    }

    func cancelProjectTask(_ taskID: String, version: Int? = nil) async -> String? {
        await runProjectTaskAction(taskID) {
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

    func reopenProjectTask(_ taskID: String, version: Int? = nil, summary: String? = nil) async -> String? {
        guard (summary?.unicodeScalars.count ?? 0) <= 4000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction(taskID) {
            try await endpoint.reopenTask(self, taskID: taskID, version: version, summary: summary)
            showLocalToast(zh: "任务已重新打开", en: "Task reopened", resourceType: "task", resourceID: taskID)
        }
    }

    func editProjectTask(_ taskID: String, version: Int? = nil, title: String, summary: String, description: String? = nil, status: String? = nil) async -> String? {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSummary = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty, cleanTitle.unicodeScalars.count <= 120, cleanSummary.unicodeScalars.count <= 4000 else {
            return preferences.projectTaskError(SkiffError.invalidInput)
        }
        return await runProjectTaskAction(taskID) {
            try await endpoint.editTask(self, taskID: taskID, version: version, cleanTitle: cleanTitle, cleanSummary: cleanSummary, description: description, status: status)
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "task", resourceID: taskID)
        }
    }

    func applyRemoteTask(_ task: ProjectTask, expectedSession: AuthSession?, expectedProjectID: String? = nil,
                                 expectedID: String? = nil) throws {
        guard !preview, session == expectedSession else { throw CancellationError() }
        guard (expectedID == nil || expectedID == task.id),
              (expectedProjectID == nil || expectedProjectID == task.project_id),
              task.project_id == nil || workspace.projects.contains(where: { $0.id == task.project_id }) else { throw SkiffError.invalidResponse }
        applyProjectTaskMutation(task)
        // A successful write is authoritative even when the follow-up sync fails.
        requestSync(workspace: true, transfers: false, refreshProjects: true)
    }

    func runProjectTaskAction(_ key: String, operation: () async throws -> Void) async -> String? {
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
                requestSync(workspace: true, transfers: false, refreshProjects: true)
            }
            return preferences.projectTaskError(error)
        }
    }

    func applyProjectTaskMutation(_ task: ProjectTask) {
        var next = workspace
        func replace(_ rows: [ProjectTask], include: Bool) -> [ProjectTask] {
            var result = rows.filter { $0.id != task.id }
            if include { result.append(task) }
            return result.sorted {
                $0.updated_at == $1.updated_at ? $0.id < $1.id : $0.updated_at > $1.updated_at
            }
        }
        next.tasks = replace(workspace.activeTaskRows, include: task.isActive)
        for i in next.projects.indices {
            let project = next.projects[i]
            if project.id == task.project_id || project.tasks?.contains(where: { $0.id == task.id }) == true {
                next.projects[i].tasks = replace(workspace.activeTasks(for: project), include: project.id == task.project_id && task.isActive)
            }
        }
        for key in next.projectTaskHistory.keys {
            next.projectTaskHistory[key]?.removeAll { $0.id == task.id }
        }
        let key = task.project_id ?? ""
        if !task.isActive, preview || next.projectTaskHistory[key] != nil {
            next.projectTaskHistory[key] = replace(next.projectTaskHistory[key] ?? [], include: true)
        }
        if let index = next.items.firstIndex(where: { $0.id == task.id }) {
            next.items[index].status = task.status
        }
        // Publish a single workspace value so the same ID cannot briefly
        // appear in both the active and historical lists across surfaces.
        revision += 1
        workspace = next
        projectHistoryRevision += 1
    }

    func loadProjectNodeRelations(_ projectID: String) async {
        guard !preview, let session, workspace.projects.contains(where: { $0.id == projectID }) else { return }
        let cursor = workspace.cursor
        let requestRevision = revision
        do {
            let rows = try await repository.projectNodeRelations(projectID)
            guard !Task.isCancelled, !busy, self.session == session, workspace.cursor == cursor, revision == requestRevision,
                  let index = workspace.projects.firstIndex(where: { $0.id == projectID }),
                  workspace.projects[index].node_relations != rows else { return }
            revision += 1
            workspace.projects[index].node_relations = rows
        } catch {
            // Keep workspace snapshot projection if direct fetch fails.
        }
    }

    func saveProjectNodeRelation(projectID: String, nodeID: String, description: String) async -> String? {
        guard ProjectNodeRelation.isValidPurpose(description) else {
            return preferences.projectNodeRelationError(SkiffError.invalidInput)
        }
        let trimmed = description.trimmingCharacters(in: .whitespacesAndNewlines)
        let expectedSession = session
        do {
            try await endpoint.saveNodeRelation(self, projectID: projectID, nodeID: nodeID, trimmed: trimmed)
            showLocalToast(zh: "已更新", en: "Updated", resourceType: "project", resourceID: projectID)
            return nil
        } catch SkiffError.expired {
            if let expectedSession { await expireSession(expectedSession) }
            return preferences.message(SkiffError.expired)
        } catch {
            return preferences.projectNodeRelationError(error)
        }
    }

    func refreshProjectTasks(_ id: String) async {
        guard !preview, let session, let before = workspace.projects.first(where: { $0.id == id }) else { return }
        if workspace.hasStructuredTasks(for: before) {
            await loadProjectNodeRelations(id)
            return
        }
        let cursor = workspace.cursor
        let requestRevision = revision
        do {
            let tasks = try await repository.projectActiveTasks(id)
            guard !Task.isCancelled, !busy, self.session == session, workspace.cursor == cursor, revision == requestRevision,
                  let index = workspace.projects.firstIndex(where: { $0.id == id }),
                  workspace.projects[index].active_tasks == before.active_tasks, before.active_tasks != tasks else { return }
            revision += 1
            workspace.projects[index].active_tasks = tasks
        } catch {
            // Keep the workspace projection available when the detail request fails.
        }
    }

    func updateItem(_ item: Item, status: String, decision: String = "", messageID: String? = nil) async -> Bool {
        await perform {
            guard ["done", "doing", "canceled"].contains(status) else { throw SkiffError.invalidInput }
            var fields: [String: Any] = ["status": status]
            fields["expected_version"] = item.version
            let pending = ["needs-you", "blocked"].contains(item.status)
            guard messageID == nil || pending else { throw SkiffError.invalidInput }
            if pending {
                fields["decision"] = decision
                let matches = conversations.flatMap(\.messages).filter {
                    $0.item_id == item.id && $0.settledCardStatus == nil && (messageID == nil || $0.id == messageID)
                }
                guard matches.count == 1, let card = matches.first else { throw SkiffError.invalidInput }
                fields = try card.decisionFields(fields)
            }
            try await endpoint.updateItem(self, item: item, status: status, decision: decision, fields: fields)
            try await reload()
        }
    }
}
