import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    struct UploadSelection {
        let account: String
        let generation: UUID
        let scope: UUID
        let botID: String
        let sessionID: String
        let target: String
    }

    var pickingChatFiles: Bool { attachmentBatch != nil }
    func fileUploadError(_ sessionID: String?) -> String? { sessionID.flatMap { uploadErrors[$0] } }

    func captureUpload(botID: String, sessionID: String?) -> UploadSelection? {
        guard let sessionID, let account = workspace.account?.user_id,
              let row = chatConversation(sessionID), row.botID == botID, row.closed_at == nil else { return nil }
        let scope = uploadScopes[sessionID] ?? UUID()
        uploadScopes[sessionID] = scope
        return .init(account: account, generation: draftGeneration, scope: scope, botID: botID, sessionID: sessionID,
                     target: workspace.defaultUploadNodeID)
    }
    func invalidateUpload(sessionID: String) {
        uploadScopes.removeValue(forKey: sessionID)
        uploadErrors.removeValue(forKey: sessionID)
        for slot in drafts(for: sessionID) where slot.pending { outgoingChatTransfers[slot.id]?.cancel() }
    }
    func validUpload(_ picked: UploadSelection) -> Bool {
        picked.generation == draftGeneration && picked.account == workspace.account?.user_id &&
        picked.scope == uploadScopes[picked.sessionID] &&
        chatConversation(picked.sessionID).map { $0.botID == picked.botID && $0.closed_at == nil } == true
    }
    func showUploadError(_ message: String, picked: UploadSelection) {
        if validUpload(picked) { uploadErrors[picked.sessionID] = message }
    }

    func changeUploadTarget(_ id: String) async {
        let computer = workspace.nodes.contains { $0.id == id && $0.isUploadComputer }
        if let hosts {
            guard let snapshot = hosts.current, id.isEmpty ||
                (computer && snapshot.nodes[id]?.supports_file_transfer == true && snapshot.nodes[id]?.owned == true) else { return }
        } else if id != DeviceFileRef.cloud && !computer { return }
        uploadPreferenceError = nil
        let account = workspace.account?.user_id, generation = draftGeneration
        do {
            let value = try await endpoint.uploadTarget(self, id: id)
            guard generation == draftGeneration, workspace.account?.user_id == account else { return }
            revision += 1
            workspace.defaultUploadNodeID = value
        } catch SkiffError.expired {
            if generation == draftGeneration, let session { await expireSession(session) }
        } catch {
            guard generation == draftGeneration else { return }
            uploadPreferenceError = preferences.text("无法更新保存位置，请重试。", "Could not update the save location. Try again.")
        }
    }
    static func cloudUploadMessage(_ error: Error, chinese: Bool) -> String {
        func text(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        if case SkiffError.http(let status, let raw) = error {
            if raw.hasPrefix("CLOUD_STORAGE_QUOTA_EXCEEDED") || status == 507 {
                return text("个人云空间不足，无法上传文件。", "Personal Cloud Space is full. Could not upload the file.")
            }
            switch status {
            case 413: return text("单个文件不能超过 20 MB。", "Files must be 20 MB or smaller.")
            case 429: return text("个人云空间正忙，请稍后重试。", "Personal Cloud Space is busy. Try again shortly.")
            case 503: return text("个人云空间暂时不可用，请稍后重试。", "Personal Cloud Space is unavailable. Try again shortly.")
            case 400: return text("无法上传此文件，请重新选择。", "Could not upload this file. Choose it again.")
            default: break
            }
        }
        return text("上传到个人云空间失败，请稍后重试。", "Upload to Personal Cloud Space failed. Try again shortly.")
    }
    nonisolated private static func accessFile<T>(_ url: URL, _ work: (URL) throws -> T) throws -> T {
        let granted = url.startAccessingSecurityScopedResource()
        defer { if granted { url.stopAccessingSecurityScopedResource() } }
        var result: Result<T, Error>?, coordinationError: NSError?
        NSFileCoordinator().coordinate(readingItemAt: url, options: [], error: &coordinationError) { coordinated in
            result = Result { try work(coordinated) }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw SkiffError.invalidInput }
        return try result.get()
    }

    // One file selection globally, including across tabs, keeps cloud writes sequential.
    func uploadPickedFiles(_ urls: [URL], picked: UploadSelection) async {
        guard !urls.isEmpty, validUpload(picked), attachmentBatch == nil,
              !blocksFirstSend(picked.sessionID) else { return }
        let batch = UUID(), sessionID = picked.sessionID
        attachmentBatch = batch
        uploadErrors.removeValue(forKey: sessionID)
        defer { if attachmentBatch == batch { attachmentBatch = nil } }
        let source = endpoint
        for url in urls.prefix(16) {
            guard validUpload(picked) else { return }
            let name = url.lastPathComponent
            guard DeviceFileRef.validName(name) else {
                showUploadError(preferences.text("请缩短文件名或移除特殊字符。", "Shorten the file name or remove special characters."), picked: picked)
                continue
            }
            let size: Int64, imageMIME: String?
            do {
                (size, imageMIME) = try await Task.detached {
                    try Self.accessFile(url) { file in
                        let info = try file.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey])
                        guard info.isRegularFile == true, let count = info.fileSize, count > 0 else { throw SkiffError.invalidInput }
                        let handle = try FileHandle(forReadingFrom: file)
                        defer { try? handle.close() }
                        return (Int64(count), UploadInput.rasterMIME(try handle.read(upToCount: 12) ?? Data()))
                    }
                }.value
            } catch {
                showUploadError(preferences.text("无法读取所选文件或文件为空。", "The selected file is empty or unreadable."), picked: picked)
                continue
            }
            guard validUpload(picked) else { return }
            let image = imageMIME != nil
            let cloud = hosts == nil && picked.target == DeviceFileRef.cloud
            let computer = workspace.nodes.first { $0.id == picked.target && $0.isUploadComputer }
            if !image, let hosts {
                let device = hosts.current?.nodes[picked.target]
                guard device?.owned == true, device?.supports_file_transfer == true, device?.online == true else {
                    showUploadError(preferences.text("请重新选择在线设备。", "Choose an online device."), picked: picked)
                    continue
                }
            }
            if !image && !cloud && computer?.online != true {
                let device = computer?.displayName
                showUploadError(device.map {
                    preferences.text("\($0) 已离线，无法上传文件。", "\($0) is offline. Could not upload the file.")
                } ?? preferences.text("接收设备不可用，无法上传文件。", "The receiving computer is unavailable."), picked: picked)
                continue
            }
            if (image || cloud) && size > 20 * 1024 * 1024 {
                showUploadError(preferences.text("单个文件不能超过 20 MB。", "Files must be 20 MB or smaller."), picked: picked)
                continue
            }
            if let imageMIME {
                do {
                    let data = try await Self.readPickedFile(url, size: size)
                    guard validUpload(picked) else { return }
                    guard UploadInput.rasterMIME(data) == imageMIME else { throw SkiffError.invalidInput }
                    await uploadAttachments([.init(bytes: data, filename: name, mime: imageMIME)], botID: picked.botID, sessionID: sessionID, picked: picked)
                } catch {
                    showUploadError(preferences.text("无法读取所选文件，请重新选择。", "Could not read the selected file. Choose it again."), picked: picked)
                }
                continue
            }
            if drafts(for: sessionID).filter({ $0.deviceFile != nil }).count >= DeviceFileRef.maximum {
                showUploadError(preferences.text("每条消息最多添加 10 个文件。", "Add up to 10 files per message."), picked: picked)
                continue
            }
            let slot = PendingAttachment(filename: name, size: size, image: false)
            attachmentDrafts[sessionID, default: []].append(slot)
            defer { attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id && $0.pending } }
            func stillPending() -> Bool { validUpload(picked) && drafts(for: sessionID).contains { $0.id == slot.id } }
            do {
                let file: DeviceFileRef
                if cloud {
                    let bytes = try await Self.readPickedFile(url, size: size)
                    guard UploadInput.rasterMIME(bytes) == nil else { throw SkiffError.invalidInput }
                    guard stillPending() else { continue }
                    try await ensureAttachmentShell(botID: picked.botID, sessionID: sessionID)
                    guard stillPending() else { continue }
                    file = try await source.uploadCloudFile(self, bytes: bytes, name: name, size: size, sessionID: sessionID, botID: picked.botID, uploadID: slot.id)
                } else if let computer {
                    file = try await source.sendFile(self, url: url, computer: computer, name: name, size: size, uploadID: slot.id)
                } else { throw SkiffError.invalidInput }
                guard stillPending(), let index = attachmentDrafts[sessionID]?.firstIndex(where: { $0.id == slot.id }),
                      !drafts(for: sessionID).contains(where: { $0.deviceFile?.id == file.id }) else { continue }
                attachmentDrafts[sessionID]?[index].filename = file.name
                attachmentDrafts[sessionID]?[index].size = file.size_bytes
                attachmentDrafts[sessionID]?[index].deviceFile = file
            } catch is CancellationError { }
            catch SkiffError.expired {
                if validUpload(picked), let session { await expireSession(session) }
                return
            } catch {
                let device = computer?.displayName ?? ""
                showUploadError(cloud ? Self.cloudUploadMessage(error, chinese: preferences.chinese) :
                    preferences.text("上传到 \(device) 失败，请检查网络和磁盘空间。",
                                     "Upload to \(device) failed. Check the connection and disk space."), picked: picked)
            }
        }
    }
    nonisolated private static func readPickedFile(_ url: URL, size: Int64) async throws -> Data {
        try await Task.detached {
            try Self.accessFile(url) { file in
                let handle = try FileHandle(forReadingFrom: file)
                defer { try? handle.close() }
                let bytes = try handle.read(upToCount: 20 * 1024 * 1024 + 1) ?? Data()
                guard bytes.count == size, bytes.count <= 20 * 1024 * 1024 else { throw SkiffError.invalidInput }
                return bytes
            }
        }.value
    }

    func uploadAttachments(_ files: [UploadInput], botID: String, sessionID: String, picked: UploadSelection? = nil) async {
        guard !files.isEmpty, picked.map(validUpload) != false else { return }
        func fail(_ reason: Error) {
            if let picked { showUploadError(preferences.message(reason), picked: picked) }
            else { reportActionError(reason) }
        }
        guard chatConversation(sessionID)?.botID == botID, !blocksFirstSend(sessionID) else { fail(SkiffError.invalidInput); return }
        let current = drafts(for: sessionID).filter { $0.deviceFile == nil }
        guard current.count + files.count <= 5 else { fail(SkiffError.http(413, "ATTACHMENT_COUNT_EXCEEDED")); return }
        guard files.allSatisfy({ !$0.bytes.isEmpty && $0.bytes.count <= 20 * 1024 * 1024 }) else { fail(SkiffError.http(413, "ATTACHMENT_TOO_LARGE")); return }
        guard files.allSatisfy({ file in
            let name = file.filename.trimmingCharacters(in: .whitespacesAndNewlines)
            return !name.isEmpty && name != "." && name != ".." && name.utf8.count <= 255 &&
                !name.contains("/") && !name.contains("\\") && name.rangeOfCharacter(from: .controlCharacters) == nil
        }) else { fail(SkiffError.invalidInput); return }
        guard current.filter(\.image).reduce(0, { $0 + $1.size }) + files.filter(\.isImage).reduce(0, { $0 + Int64($1.bytes.count) }) <= 40 * 1024 * 1024 else { fail(SkiffError.http(413, "CHAT_IMAGE_SIZE_EXCEEDED")); return }
        let source = endpoint
        let scope = workspace.account?.user_id
        let generation = draftGeneration

        let queued = files.map { PendingAttachment(filename: $0.filename, size: Int64($0.bytes.count), image: $0.isImage) }
        attachmentDrafts[sessionID, default: []].append(contentsOf: queued)
        defer { attachmentDrafts[sessionID]?.removeAll { entry in entry.pending && queued.contains { $0.id == entry.id } } }
        do { try await ensureAttachmentShell(botID: botID, sessionID: sessionID) }
        catch SkiffError.expired {
            if generation == draftGeneration, let session { await expireSession(session) }
            return
        }
        catch {
            if generation == draftGeneration {
                attachmentDrafts[sessionID]?.removeAll { slot in queued.contains(where: { $0.id == slot.id }) }
                fail(error)
            }
            return
        }
        for (file, slot) in zip(files, queued) {
            guard generation == draftGeneration, workspace.account?.user_id == scope, endpoint === source, picked.map(validUpload) != false, drafts(for: sessionID).contains(where: { $0.id == slot.id }) else { continue }
            do {
                let uploaded = try await source.uploadAttachment(self, file: file, botID: botID, sessionID: sessionID, uploadID: slot.id)
                if generation == draftGeneration, workspace.account?.user_id == scope, endpoint === source, picked.map(validUpload) != false,
                   let i = attachmentDrafts[sessionID]?.firstIndex(where: { $0.id == slot.id }) {
                    attachmentDrafts[sessionID]?[i].attachment = uploaded
                    attachmentDrafts[sessionID]?[i].image = uploaded.isImage
                    attachmentDrafts[sessionID]?.removeAll { $0.id != slot.id && $0.attachment?.id == uploaded.id }
                    if let draft = newChatDraft(for: sessionID) {
                        var row = draft.shell ?? Conversation(id: sessionID, botID: botID)
                        row.draft_attachments = [uploaded]
                        revision += 1
                        promoteNewChat(row, admittedMessage: false)
                    }
                    if let c = conversations.firstIndex(where: { $0.id == sessionID }) {
                        var server = conversations[c].draft_attachments ?? []
                        server.upsert(uploaded); conversations[c].draft_attachments = server
                    }
                    persistDrafts()
                } else {
                    // A removed in-flight slot must never leave an unreferenced remote draft.
                    do { try await source.deleteAttachment(self, id: uploaded.id) }
                    catch {
                        if generation == draftGeneration, workspace.account?.user_id == scope, picked.map(validUpload) != false, conversations.contains(where: { $0.id == sessionID }) {
                            var retry = slot; retry.attachment = uploaded
                            attachmentDrafts[sessionID, default: []].append(retry); persistDrafts(); reportActionError(error)
                        }
                    }
                }
            } catch SkiffError.expired {
                if generation == draftGeneration, let session { await expireSession(session) }
                return
            } catch {
                if generation == draftGeneration, workspace.account?.user_id == scope {
                    attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }
                    if picked == nil { try? await reload() }
                    fail(error)
                }
            }
        }
    }
    func cancelAttachment(_ slot: PendingAttachment, sessionID: String) async {
        guard newChatDraft(for: sessionID)?.submitting != true,
              drafts(for: sessionID).contains(where: { $0.id == slot.id }) else { return }
        guard let attachment = drafts(for: sessionID).first(where: { $0.id == slot.id })?.attachment else {
            if let transfer = outgoingChatTransfers[slot.id] {
                transfer.cancel()
                uploadErrors[sessionID] = preferences.text("已取消文件上传。", "File upload canceled.")
            }
            attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }
            return
        }
        await perform {
            do { try await endpoint.deleteAttachment(self, id: attachment.id) }
            catch { try? await reload(); throw error }
            attachmentDrafts[sessionID]?.removeAll { $0.id == slot.id }; persistDrafts()
            try await endpoint.finishDeletion(self, sessionID: sessionID, attachment: attachment)
        }
    }
    func attachmentData(_ attachment: Attachment) async throws -> Data {
        guard attachment.deleting != true else { throw SkiffError.invalidInput }
        return try await endpoint.attachmentData(self, attachment: attachment)
    }

}
