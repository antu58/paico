import SwiftUI
import UniformTypeIdentifiers
import NetworkBasePush
import CryptoKit

extension AppState {
    @discardableResult func copyText(_ text: String, expiresAt: Date? = nil) -> Bool {
        let board = copyPasteboard
        let before = board.changeCount
        if let expiresAt {
            if expiresAt > .now {
                board.setItems([[UTType.utf8PlainText.identifier: text]], options: [.localOnly: true, .expirationDate: expiresAt])
            }
        } else {
            board.string = text
        }
        let copied = board.changeCount != before
        showLocalToast(zh: copied ? "已复制" : "复制失败，请重试", en: copied ? "Copied" : "Copy failed. Try again.",
                       resourceType: "clipboard", resourceID: "", error: !copied)
        return copied
    }

    func showLocalToast(zh: String, en: String, resourceType: String, resourceID: String, durationMs: Int? = nil, error: Bool = false, informational: Bool = false) {
        presentOperationToast(OperationToast(
            kind: error ? "local.failed" : (informational ? "local.info" : "local.notice"), title: zh, title_en: en, message: "", message_en: "",
            resource_type: resourceType, resource_id: resourceID, resource_name: "",
            resolved_notification_id: nil, transfer_id: nil, duration_ms: durationMs ?? (error ? 4800 : 3300)
        ))
    }

    var pendingNotifications: [UserNotification] {
        workspace.notifications.filter(\.pending).sorted { ($0.updated_at, $0.id) > ($1.updated_at, $1.id) }
    }
    var currentOperationToast: OperationToast? { operationToasts.first }
    var hasPendingNotifications: Bool { appUpdate != nil || !pendingNotifications.isEmpty }

    func applyNotification(_ notice: UserNotification) {
        notificationRevision += 1; revision += 1
        pendingNotificationActions.remove(notice.id)
        if notice.pending { workspace.notifications.upsert(notice) }
        else { workspace.notifications.removeAll { $0.id == notice.id } }
        if notice.resource_type == "bot" {
            deletingBotIDs.remove(notice.resource_id)
            if let index = workspace.bots.firstIndex(where: { $0.id == notice.resource_id }) {
                workspace.bots[index].deleting_at = nil
            }
        }
    }
    func applyNotificationEvent(_ event: WorkspaceEvent) {
        switch event.type {
        case "notification.created", "notification.updated":
            if let notice = event.payload.notification { applyNotification(notice) }
        case "toast":
            if let toast = event.payload.toast { applyOperationToast(toast) }
        case "bot.deleted":
            notificationRevision += 1; revision += 1
            deletingBotIDs.remove(event.resource_id)
            removeBots([event.resource_id])
        default: break
        }
    }
    func applyOperationToast(_ toast: OperationToast) {
        notificationRevision += 1; revision += 1
        if let id = toast.resolved_notification_id {
            workspace.notifications.removeAll { $0.id == id }
            pendingNotificationActions.remove(id)
        }
        if toast.kind == "bot.delete" {
            deletingBotIDs.remove(toast.resource_id)
            removeBots([toast.resource_id])
        }
        if let id = toast.completedTransferID, !transfers.claimCompletionToast(id) { return }
        presentOperationToast(toast)
    }

    private func presentOperationToast(_ toast: OperationToast) {
        if toast.isCopy || currentOperationToast == toast {
            toastTask?.cancel()
            toastTask = nil
            // Replace stale copy results immediately, preserving unrelated queued notices.
            if toast.isCopy {
                operationToasts = [toast] + operationToasts.filter { !$0.isCopy }
            }
        } else {
            guard !operationToasts.contains(toast) else { return }
            if operationToasts.count < 4 { operationToasts.append(toast) }
            else { operationToasts[operationToasts.count - 1] = toast }
        }
        startOperationToastTimer()
    }

    func dismissOperationToast() {
        guard !operationToasts.isEmpty else { return }
        toastTask?.cancel()
        toastTask = nil
        operationToasts.removeFirst()
        startOperationToastTimer()
    }

    func startOperationToastTimer() {
        guard !operationToasts.isEmpty else { return }
        guard toastTask == nil else { return }
        toastTask = Task { [weak self] in
            while !Task.isCancelled {
                let duration = self?.operationToasts.first?.displayDurationMs ?? 2800
                do { try await Task.sleep(for: .milliseconds(duration)) } catch { return }
                guard !Task.isCancelled, let self else { return }
                if !self.operationToasts.isEmpty { self.operationToasts.removeFirst() }
                if self.operationToasts.isEmpty { self.toastTask = nil; return }
            }
        }
    }
    @discardableResult func refreshNotifications() async -> Error? {
        guard !preview, signedIn else { return nil }
        let identity = session
        let loadedAccount = workspace.account?.user_id
        let version = notificationRevision
        do {
            let page = try await repository.pendingNotifications()
            guard !Task.isCancelled, session == identity, workspace.account?.user_id == loadedAccount, notificationRevision == version else { return nil }
            workspace.notifications = page.mergingPending(with: workspace.notifications)
        } catch SkiffError.expired {
            if let identity { await expireSession(identity) }
        } catch { return error }
        return nil
    }
    func retryNotification(_ notice: UserNotification) async {
        guard pendingNotifications.contains(where: { $0.id == notice.id && $0.canRetry }),
              !pendingNotificationActions.contains(notice.id), !busy else { return }
        pendingNotificationActions.insert(notice.id)
        if notice.resource_type == "bot" { deletingBotIDs.insert(notice.resource_id) }
        let accepted = await perform {
            try await endpoint.retryNotification(self, notice: notice)
        }
        if !accepted {
            pendingNotificationActions.remove(notice.id)
            if notice.resource_type == "bot" { deletingBotIDs.remove(notice.resource_id) }
        }
    }
    func dismissNotification(_ notice: UserNotification) async {
        guard pendingNotifications.contains(where: { $0.id == notice.id }),
              !pendingNotificationActions.contains(notice.id), !busy else { return }
        pendingNotificationActions.insert(notice.id)
        _ = await perform {
            try await endpoint.dismissNotification(self, notice: notice)
        }
        pendingNotificationActions.remove(notice.id)
    }
}
