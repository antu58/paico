import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func restore() async {
        defer {
            if loading { loading = false }
            startAuthRefresh()
            if pendingPush != nil { Task { await consumePendingPush() } }
        }
        guard !preview else { return }
        await perform(automatic: true) {
            session = try await auth.restore()
            loading = false
            if session != nil { inviteHint = nil; try await reload() }
        }
    }
    func sendCode(_ identifier: String) async {
        await perform {
            challengeIdentifier = ""
            loginRetryAfter = nil
            do { try await auth.sendCode(identifier) }
            catch {
                loginRetryAfter = (error as? SkiffError)?.retryAfter
                throw error
            }
            challengeIdentifier = identifier
        }
    }
    func login(identifier: String, code: String) async {
        await signIn { try await auth.login(identifier: identifier, code: code) }
    }
    func signIn(_ login: () async throws -> AuthService.LoginResult) async {
        defer { startAuthRefresh() }
        await perform {
            loginRetryAfter = nil
            let result: AuthService.LoginResult
            do { result = try await login() }
            catch is CancellationError { inviteHint = nil; return }
            catch {
                if let registration { registration.reject(error); return }
                loginRetryAfter = (error as? SkiffError)?.retryAfter
                throw error
            }
            challengeIdentifier = ""
            switch result {
            case .invite(let ticket):
                registration = InviteRegistration(ticket, code: invitePrefill ?? "")
                inviteHint = nil
            case .signedIn(let value):
                registration = nil
                inviteHint = nil
                session = value
                loading = false
                explicitLogin = true
                try await reload()
            }
        }
    }
    func activateInvite() async {
        guard let registration, registration.canSubmit else { return }
        await signIn { .signedIn(try await auth.activate(registration.pending, code: registration.code)) }
    }

    func identityRequest(_ path: String, method: String = "GET", fields: [String: Any]? = nil) async throws -> Data {
        return try await endpoint.identity(self, path: path, method: method, fields: fields)
    }
    func accountUpdated(_ person: IdentityPerson) {
        identityProfile = person
        workspace.account?.name = person.name
        workspace.account?.email = person.email
    }
    func accountDeleted() async throws {
        try await auth.clear()
        resetWorkspace()
    }

    var pushEnabled: Bool { !pushSigningOut && !preview && !storage.isIsolated && session != nil && transportAccount != nil }
    func configurePushClient() {
        guard !pushSigningOut, (pushEnabled || (transport != nil && !preview)), let session, let account = transportAccount,
              let base = URL(string: session.origin + "/push") else { return }
        let scope = session.origin + "|" + account.user_id
        if pushScope != scope || pushClient == nil {
            let key = "skiff.push.device"
            let id = storage.defaults.string(forKey: key) ?? UUID().uuidString.lowercased()
            storage.defaults.set(id, forKey: key)
            #if DEBUG
            let sandbox = true
            #else
            let sandbox = false
            #endif
            let config = PushConfiguration(baseURL: base, appId: "skiff", deviceId: id,
                platform: UIDevice.current.userInterfaceIdiom == .pad ? .ipados : .ios,
                sandbox: sandbox, maxRetryAttempts: 2, authTokenProvider: { [auth] in try await auth.validSession().token })
            let pushHTTP = URLSessionConfiguration.ephemeral
            pushHTTP.timeoutIntervalForRequest = 5
            pushHTTP.timeoutIntervalForResource = 8
            pushClient = PushClient(configuration: config, transport: URLSessionPushTransport(session: transport ?? URLSession(configuration: pushHTTP, delegate: NoRedirect(), delegateQueue: nil)), tokenStore: InMemoryPushTokenStore())
            pushRegistrationToken = nil
            pushScope = scope
        }
    }
    @discardableResult func registerPushToken(_ data: Data) -> Task<Void, Never>? {
        configurePushClient()
        guard !pushSigningOut, let client = pushClient, let scope = pushScope, let account = transportAccount else { return nil }
        // The APNs callback and account/foreground attachment can overlap.
        // Share both in-flight and successful registrations for this client.
        if pushRegistrationToken == data, let pushRegistration { return pushRegistration }
        pushRegistrationToken = data
        let prior = pushRegistration
        pushRegistration = Task {
            await prior?.value
            guard !Task.isCancelled, self.pushScope == scope, self.pushClient === client else { return }
            do {
                try await client.register(deviceToken: data, userScope: account.user_id)
            } catch {
                if self.pushClient === client, self.pushRegistrationToken == data {
                    self.pushRegistrationToken = nil // Allow foreground recovery to retry.
                }
            }
        }
        return pushRegistration
    }
    func unregisterPush() async {
        if pushEnabled { configurePushClient() }
        pushSigningOut = true
        let client = pushClient
        pushScope = nil
        pushClient = nil
        let pending = pushRegistration
        pushRegistration = nil
        pushRegistrationToken = nil
        await pending?.value
        if let client { try? await client.unregister() }
        if !storage.isIsolated { UIApplication.shared.unregisterForRemoteNotifications() }
    }
    func navigatePush(_ raw: String) async {
        guard !preview else { return }
        pushNavigationRevision += 1
        pushRetryTask?.cancel(); pushRetryTask = nil
        pushRetryDelay = 1000
        pendingPush = SkiffPushLink(raw)
        await consumePendingPush()
    }
    func consumePendingPush() async {
        guard sceneActive, !loading, !busy, !resolvingPush, pushRetryTask == nil,
              !preview, signedIn, let scope = workspace.account?.user_id, let target = pendingPush else { return }
        let generation = pushNavigationRevision
        resolvingPush = true
        pendingPush = nil
        defer {
            resolvingPush = false
            if pendingPush != nil && pushRetryTask == nil { Task { await consumePendingPush() } }
        }
        func current() -> Bool {
            pushNavigationRevision == generation && workspace.account?.user_id == scope && signedIn && !preview
        }
        switch target {
        case .home:
            navigationRequest = Destination(id: "", conversation: nil)
        case .conversation(let bot, let id):
            do {
                try await prepareSearchTarget(.conversation(botID: bot, sessionID: id, messageID: nil))
                guard current() else { return }
                guard sceneActive else { pendingPush = target; return }
                navigationRequest = Destination(id: bot, conversation: id)
            } catch {
                guard current() else { return }
                if case SkiffError.http(let status, _) = error, status == 403 || status == 404 {
                    navigationRequest = Destination(id: "", conversation: nil)
                } else if case SkiffError.http(502...504, _) = error {
                    pendingPush = target
                    schedulePushRetry()
                } else if MobileConnectionFailure.isTransient(error) || !sceneActive || Task.isCancelled {
                    if sceneActive && !Task.isCancelled && !MobileConnectionFailure.isCancellation(error),
                       workspace.bots.contains(where: { $0.id == bot && $0.deleting_at == nil }),
                       conversations.contains(where: { $0.id == id && $0.botID == bot && $0.deleting_at == nil }) {
                        revealConversation(id)
                        navigationRequest = Destination(id: bot, conversation: id)
                        requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    } else {
                        pendingPush = target
                        schedulePushRetry()
                    }
                }
            }
        }
    }
    func schedulePushRetry() {
        guard sceneActive, pushRetryTask == nil else { return }
        let delay = pushRetryDelay
        pushRetryDelay = min(delay * 2, 15_000)
        pushRetryTask = Task { [weak self] in
            do { try await Task.sleep(for: .milliseconds(delay)) } catch { return }
            guard let self, !Task.isCancelled else { return }
            self.pushRetryTask = nil
            await self.consumePendingPush()
        }
    }
    func signOut() async {
        await perform {
            stopSeatStream()
            hosts?.disconnect()
            deviceTools.detach()
            await unregisterPush()
            if admission.phase == .active { try? await revokeSeat("logout", fields: [:], token: auth.validSession().token) }
            try await auth.logout()
            await resetWorkspace().value
        }
    }
    @discardableResult
    func resetWorkspace(keepingSession: Bool = false) -> Task<Void, Never> {
        stopSeatStream()
        admission = SeatAdmission()
        seatSubmitting = false
        subscription = nil
        hosts?.reset(nil)
        deviceTools.detach()

        pendingPush = nil; pushNavigationRevision += 1
        pushRetryTask?.cancel(); pushRetryTask = nil
        pendingReads.removeAll()
        loadingHistory.removeAll()
        initialTransferRefresh?.cancel(); initialTransferRefresh = nil
        pushRegistrationToken = nil
        pushScope = nil; pushClient = nil; pushRegistration?.cancel(); pushRegistration = nil; pushSigningOut = false
        media.reset()
        clearAttachmentReferences()
        stopNotifications()
        lastNotificationEventID = nil
        initialAccount = nil
        approvalRequests.removeAll()
        if !keepingSession { session = nil }
        identityProfile = nil; endpoint = RemoteWorkspaceRepository(); challengeIdentifier = ""; loginRetryAfter = nil
        inviteHint = nil; registration = nil
        workspace = Workspace()

        zoneSync = nil

        liveChatStreams = LiveChatStreams()

        stoppingTurns.removeAll(); stoppingSessions.removeAll(); queueActions.removeAll(); sendingConversationCounts.removeAll()
        recommendedSkills = []
        recommendedSkillsLoaded = false
        installingRecommendedSkillID = nil
        collapsedConversations = [:]
        revealedClosedConversations = []
        pendingNotificationActions = []; deletingBotIDs = []; deletedBotIDs = []; showsNotificationCenter = false
        toastTask?.cancel(); toastTask = nil; operationToasts = []
        taskRevision = 0
        workspaceActionsInFlight = []; taskActionsInFlight = []
        conversations = []
        activeConversation = nil
        conversationOwner = nil
        pendingConversationActivation = nil
        titleEdit = nil
        sessionCleanup = nil
        newRecord = nil
        memberDeletionRequest = nil
        navigationRequest = nil
        showsGlobalSearch = false; searchMessageJump = nil
        avatarPool = []
        JellyPhoto.clearCache()

        userAvatarBusy = false
        userAvatarError = nil
        userAvatarVersion += 1
        deleteRequest = nil
        localNodeID = ""; authRefreshTask?.cancel(); authRefreshTask = nil
        deviceRemoved = false; explicitLogin = false; sendingConversationIDs.removeAll()
        transfers.reset()
        return Task { [userAvatarCache] in await userAvatarCache.clearAll() }
    }
    func loadAvatars() async {
        guard signedIn, avatarPool.isEmpty else { return }
        avatarPool = SoftAvatarCatalog.shared.assets
        guard !preview else { return }
        let account = workspace.account?.user_id
        // Bundle choices are available immediately, even offline. Prefer
        // authoritative file metadata when the server returns canonical IDs.
        if let remote: [AvatarAsset] = try? await repository.get(Repository.base + "/bot-avatars"), signedIn, !preview, workspace.account?.user_id == account {
            let available = Dictionary(remote.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            avatarPool = avatarPool.map { available[$0.id] ?? $0 }
        }
    }
    func avatarData(fileID: String?, filename: String?) async -> Data? {
        guard let fileID, let filename, !fileID.isEmpty else { return nil }
        if SoftAvatarCatalog.shared.assets.contains(where: { $0.id == fileID }) {
            return SoftAvatarCatalog.shared.data(fileID)
        }
        guard !preview else { return nil }
        let repo = repository
        return try? await avatarCache.data(filename: filename) { try await repo.avatarBytes(fileID: fileID, filename: filename) }
    }
    static func validZone(_ zone: String) -> Bool {
        zone == "UTC" || zone == "GMT" || (zone.contains("/") && TimeZone(identifier: zone) != nil)
    }
    static func usageQuery(days: Int, zone: String = TimeZone.autoupdatingCurrent.identifier) -> [String: String] {
        var fields = ["days": String(days)]
        if validZone(zone) { fields["tz"] = zone }
        return fields
    }

    func syncSystemTimeZone(_ zone: String = TimeZone.autoupdatingCurrent.identifier) async {
        guard sceneActive, !preview, let session, let account = workspace.account?.user_id, Self.validZone(zone) else { return }
        let running = zoneSync?.owner == account
        zoneSync = (account, zone)
        guard !running else { return }
        defer { if zoneSync?.owner == account { zoneSync = nil } }
        // A system change during a write supersedes it. Coalesce identical foreground notifications.
        while let pending = zoneSync, pending.owner == account {
            var profile = workspace.profile
            if profile == nil { profile = try? await repository.userProfile() }
            guard !Task.isCancelled, sceneActive, self.session == session, workspace.account?.user_id == account,
                  profile?.user_id == account, let latest = zoneSync?.latest, profile?.preferred_timezone != latest,
                  let result = try? await repository.updateRegion(.timezone(latest)),
                  self.session == session, workspace.account?.user_id == account, result.user_id == account else { return }
            if workspace.profile == profile || workspace.profile == nil { workspace.profile = result }
            if zoneSync?.latest == latest { return }
        }
    }

    func changeRegion(_ change: RegionChange) async {
        guard !savingRegion, signedIn, let account = workspace.account?.user_id else { return }
        savingRegion = true
        defer { savingRegion = false }
        do {
            let profile = try await endpoint.updateRegion(self, change: change)
            guard signedIn, workspace.account?.user_id == account, profile.user_id == account else { return }
            workspace.profile = profile
            if case .language = change { preferences.language = profile.regionLanguage }
        } catch {
            guard workspace.account?.user_id == account else { return }
            reportActionError(error)
        }
    }

    func userAvatarData(for profile: UserProfile?) async -> Data? {
        guard let profile, profile.hasCustomAvatar,
              let sha = profile.avatar_sha256,
              let url = profile.avatar_url else { return nil }
        return try? await endpoint.userAvatar(self, profile: profile, sha: sha, url: url)
    }
    @discardableResult
    func uploadUserAvatar(rawData: Data, preferences p: Preferences? = nil) async -> Bool {
        guard !userAvatarBusy, signedIn else { return false }
        let prefs = p ?? preferences
        userAvatarBusy = true
        userAvatarError = nil
        let expectedAccount = workspace.account?.user_id
        defer { userAvatarBusy = false }
        do {
            let prepared = try await Task.detached(priority: .userInitiated) {
                try UserAvatarImageProcessor.prepareUpload(from: rawData)
            }.value
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let updated = try await endpoint.uploadAvatar(self, data: prepared.data, contentType: prepared.contentType)
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let targetUserID = updated.user_id.isEmpty ? (expectedAccount ?? "") : updated.user_id
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: updated.avatar_sha256)
            }
            workspace.profile = updated
            if updated.hasCustomAvatar {
                _ = await userAvatarData(for: updated)
            }
            userAvatarVersion += 1
            return true
        } catch SkiffError.expired {
            if let current = session { await expireSession(current) }
            return false
        } catch {
            userAvatarError = Self.userAvatarErrorText(error, preferences: prefs)
            return false
        }
    }
    @discardableResult
    func resetUserAvatar(preferences p: Preferences? = nil) async -> Bool {
        guard !userAvatarBusy, signedIn else { return false }
        let prefs = p ?? preferences
        userAvatarBusy = true
        userAvatarError = nil
        let expectedAccount = workspace.account?.user_id
        defer { userAvatarBusy = false }
        do {
            let updated = try await endpoint.deleteAvatar(self)
            guard signedIn, workspace.account?.user_id == expectedAccount else { return false }
            let targetUserID = updated.user_id.isEmpty ? (expectedAccount ?? "") : updated.user_id
            if !targetUserID.isEmpty {
                await userAvatarCache.reconcile(userID: targetUserID, currentSHA256: nil)
            }
            workspace.profile = updated
            userAvatarVersion += 1
            return true
        } catch SkiffError.expired {
            if let current = session { await expireSession(current) }
            return false
        } catch {
            userAvatarError = Self.userAvatarErrorText(error, preferences: prefs)
            return false
        }
    }
    static func userAvatarErrorText(_ error: Error, preferences p: Preferences) -> String {
        switch error {
        case SkiffError.invalidInput:
            return p.text("无法读取所选图片，请选择 PNG、JPEG 或 WebP 图片。", "Could not read the selected image. Choose a PNG, JPEG, or WebP photo.")
        case SkiffError.http(413, _):
            return p.text("图片体积超过 2 MB 上限，请选择更小的图片。", "Image exceeds the 2 MB limit. Choose a smaller photo.")
        case SkiffError.http(400, _):
            return p.text("图片格式不受支持或尺寸过大，请换一张图片重试。", "Unsupported image format or dimensions. Try another photo.")
        case SkiffError.http(503, _):
            return p.text("头像存储暂时繁忙，请稍后重试。", "Avatar storage is temporarily busy. Try again shortly.")
        case SkiffError.http(401, _), SkiffError.http(403, _), SkiffError.expired:
            return p.text("登录状态已失效，请重新登录后重试。", "Session expired. Sign in again and retry.")
        default:
            return p.text("头像更新失败，请稍后重试。", "Could not update avatar. Try again.")
        }
    }
}
