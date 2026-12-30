import NetworkBasePush
import SwiftUI
import CryptoKit
import Network

@MainActor
final class MobileSceneActivity {
    var active = true
}

@MainActor @Observable
final class WorkspaceFeed {
    @ObservationIgnored @Published var value = Workspace()
    var deviceRevision = 0
}

enum AppEvent {
    case connected, disconnected, conflict, failure, unconfirmed
    case stream(LiveChatStreams.Entry?, LiveChatStreams.Entry?, started: Bool, delta: Bool)
    case workers([Worker])
    case conversations([Conversation])
}

@MainActor
final class AppState: ObservableObject {
    let preferences: Preferences
    let gateway: Gateway
    let storage: SkiffStorage
    let auth: AuthService
    let transport: URLSession?
    let notificationTransport: URLSession?
    let feed = WorkspaceFeed()
    private let remoteHosts = HostWorkspace()
    var hosts: HostWorkspace? { preview ? nil : remoteHosts }
    lazy var hostExtensions = makeHostExtensions(hostRegistration())

    func observe(_ event: @autoclosure () -> AppEvent) {
        if !preview && !storage.isIsolated { AppEdition.observe?(event(), self) }
    }

    func makeHostExtensions(_ registered: [HostSlot: HostExtensions.Content] = [:]) -> HostExtensions {
        HostExtensions(workspace: remoteHosts, registered: registered) { [weak self] in
            self?.requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
        }
    }

    var deviceWorkspace: Workspace {
        _ = feed.deviceRevision
        return feed.value
    }
    var workspace: Workspace {
        get { feed.value }
        set {
            let old = feed.value
            // Advance cursor bookkeeping silently. Only device consumers
            // observe telemetry, while adding/removing a device affects navigation.
            var visible = newValue
            visible.cursor = old.cursor
            visible.sessionChanges = old.sessionChanges
            visible.nodes = old.nodes
            if old != visible || old.listedDevices.map(\.id) != newValue.listedDevices.map(\.id) {
                objectWillChange.send()
            }
            feed.value = newValue
            if let owner = old.account, owner.user_id != newValue.account?.user_id || owner.subject != newValue.account?.subject {
                liveChatStreams = LiveChatStreams()
            } else if old.workers != newValue.workers { stopBlockedThinking() }
            if old.canvasAvailable != newValue.canvasAvailable || old.account?.user_id != newValue.account?.user_id { reconcileCanvas() }
            if old.nodes != newValue.nodes { feed.deviceRevision += 1 }
        }
    }
    var zoneSync: (owner: String, latest: String)?
    @Published var savingRegion = false
    @Published var usageRefresh = 0
    @Published var recoveryRevision = 0

    @Published var recommendedSkills: [RecommendedSkill] = []
    @Published var recommendedSkillsLoaded = false
    @Published var installingRecommendedSkillID: String?

    @Published var admission = SeatAdmission()
    @Published var seatSubmitting = false
    @Published var subscription: SeatPresentation?
    var seatStream: Task<Void, Never>?
    @Published var session: AuthSession?
    @Published var identityProfile: IdentityPerson?
    @Published var endpoint: any WorkspaceRepository = RemoteWorkspaceRepository()
    var preview: Bool { !endpoint.isRemote }
    @Published var loading = true
    @Published var busy = false
    @Published var challengeIdentifier = ""
    @Published var loginRetryAfter: Int?
    @Published var registration: InviteRegistration?
    var inviteHint: (code: String, expiry: Date)?
    @Published var conversations: [Conversation] = [] {
        didSet {
            if conversations.count != oldValue.count && workspace.account != nil { bindMedia() }
            (canvasHost as? CoreCanvasHost)?.prune()
            reconcileCollapsedConversations()
            stopBlockedThinking()
        }
    }
    @Published var error: Error?
    @Published var localNodeID = ""
    let transfers: DeviceTransferController
    // /api/me can bind account-scoped transports before the full projection.
    // Never expose this as a loaded workspace or a device-deletion signal.
    @Published var initialAccount: Account?
    var transportAccount: Account? { workspace.account ?? initialAccount }
    var isHydratingWorkspace: Bool { !preview && workspace.account == nil && (loading || session != nil) }
    var initialTransferRefresh: Task<Void, Never>?
    var authRefreshTask: Task<Void, Never>?
    var deviceRemoved = false
    var explicitLogin = false
    let scene = MobileSceneActivity()
    var sceneActive: Bool { scene.active }
    var sceneGeneration = 0
    var pendingReads: [String: Int] = [:]
    let networkMonitor = NWPathMonitor()
    @Published var networkAvailable: Bool? {
        didSet { if networkAvailable == false { liveChatStreams.pauseThinking() } }
    }
    let deviceTools = DeviceToolsController()

    var notificationTask: Task<Void, Never>?
    var typingSession: String?
    var typingUpdated = Date.distantPast
    var viewLeaseTask: Task<Void, Never>?
    var viewGeneration = ""
    let viewScene = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
    var viewSequence = 0
    var syncTask: Task<Void, Never>?
    var streamGeneration = 0
    var lastNotificationEventID: String?
    @Published var notificationReady = false {
        didSet { if !notificationReady { liveChatStreams.pauseThinking() } }
    }
    @Published var approvalRequests: Set<String> = []
    var approvalsOnline: Bool { preview || (notificationReady && networkAvailable != false) }
    var pendingWorkspace = false
    var pendingTransfers = false
    var pendingNodes = false
    var pendingTasks = false
    var pendingProfile = false
    var pendingStreams = false
    var pendingIdentity = false
    var pendingSessions = Set<String>()
    @Published var taskRevision = 0

    @Published var workspaceActionsInFlight = Set<String>()
    @Published var taskActionsInFlight = Set<String>()
    var liveChatStreams = LiveChatStreams() {
        didSet {
            var structureChanged = oldValue.entries.count != liveChatStreams.entries.count
            for (id, next) in liveChatStreams.entries {
                guard let old = oldValue.entries[id], old.signal === next.signal else {
                    structureChanged = true
                    continue
                }
                if old.ended != next.ended || old.visible != next.visible || old.showedBody != next.showedBody ||
                    old.thinking != next.thinking || old.stream.thinking_ms != next.stream.thinking_ms {
                    structureChanged = true
                } else if old.stream.text != next.stream.text {
                    next.signal.objectWillChange.send()
                }
            }
            if structureChanged { objectWillChange.send() }
        }
    }
    func stopBlockedThinking() {
        for (id, entry) in liveChatStreams.entries where entry.thinking != nil {
            guard let chat = chatConversation(id) else { continue }
            if hosts?.paiPresence[entry.stream.bot_id]?.offline == true || chat.history.blocking.contains(entry.stream.turn_id) {
                liveChatStreams.stopThinking(id)
            }
        }
    }

    @Published var sendingConversationIDs = Set<String>()
    var sendingConversationCounts: [String: Int] = [:]
    @Published var queueActions = Set<String>()
    @Published var stoppingTurns = Set<String>()
    @Published var stoppingSessions = Set<String>()

    @Published var deleteRequest: SkillDeletion?
    struct SkillDeletion: Identifiable {
        var skill: Skill; var references: [NamedRef]; var requiresServerConfirm: Bool = false
        var id: String { skill.id }
    }
    var revision = 0
    var pendingConversationActivation: String?
    var pendingPush: SkiffPushLink?
    var pushNavigationRevision = 0
    var resolvingPush = false
    var pushRetryTask: Task<Void, Never>?
    var pushRetryDelay = 1000
    // The SDK is scoped to the current authenticated origin and installation.
    var pushClient: PushClient?
    var pushRegistration: Task<Void, Never>?
    var pushRegistrationToken: Data?
    var pushScope: String?
    var pushSigningOut = false
    @Published var newChatDrafts: [String: NewChatDraft] = [:]
    // Uploading the first attachment creates a real server row before the first message.
    var attachmentShellByBot: [String: String] = [:]
    var lastEditedHistory: [String: String] = [:]
    @Published var draftFocusRequest: DraftFocusRequest?
    var draftFocusRequestToken: UInt = 0
    var draftGeneration = UUID()
    @Published var topics = TopicIndex()
    var chatVisit = UUID()
    struct ShellRequest {
        let token = UUID()
        let task: Task<Conversation, Error>
    }
    var shellRequests: [String: ShellRequest] = [:]
    @Published var attachmentDrafts: [String: [PendingAttachment]] = [:]
    @Published var unsentMessages: [String: DraftText] = [:]
    @Published var replyDrafts: [String: ReplyTarget] = [:]
    var submittedDrafts: [String: String] = [:]
    @Published var canvasHost: CanvasHost? {
        didSet {
            guard oldValue !== canvasHost else { return }
            if let prior = oldValue as? CoreCanvasHost {
                prior.suspendViews()
                if workspace.canvasAvailable, workspace.account?.user_id == prior.scope.account,
                   localSends.contains(where: { $0.pendingHost === prior }) { return }
            }
            oldValue?.state.close()
        }
    }
    @Published var localSends: [LocalSend] = []
    var draftWrite: Task<Void, Never>?
    var draftScope: String? {
        willSet { if draftScope != newValue { flushDrafts() } }
    }
    var uploadScopes: [String: UUID] = [:]
    var outgoingChatTransfers: [String: Task<DeviceFileRef, Error>] = [:]
    @Published var uploadErrors: [String: String] = [:]
    @Published var attachmentBatch: UUID?
    @Published var pastedFiles: [PastedFile] = []
    var readingEarlier = false
    @Published var activeConversation: String? {
        didSet {
            if activeConversation != oldValue { chatVisit = UUID(); typingSession = nil; readingEarlier = false }
            if let oldValue, oldValue != activeConversation { flushDrafts() }
            reconcileCanvas()
            renewViewLease()
        }
    }
    var syncBase: Workspace {
        var base = workspace
        base.sessions = conversations
        return base
    }
    var loadingHistory: [String: UUID] = [:]
    var conversationOwner: UUID?
    @Published var titleEdit: SessionTitleEdit? {
        didSet { oldValue?.cancel() }
    }
    @Published var sessionCleanup: SessionCleanup?
    @Published var newRecord: NewRecord?
    @Published var memberDeletionRequest: Bot?
    @Published var navigationRequest: Destination?
    @Published var showsGlobalSearch = false
    @Published var searchMessageJump: SearchMessageJump?
    @Published var avatarPool: [AvatarAsset] = []
    let media: MediaStore
    let avatarCache: BotAvatarCache
    let userAvatarCache: UserAvatarCache
    @Published var userAvatarBusy = false
    @Published var userAvatarError: String?
    @Published var userAvatarVersion = 0
    @Published var collapsedConversations: [String: CollapsedConversation] = [:]
    @Published var revealedClosedConversations: Set<String> = []
    @Published var pendingNotificationActions: Set<String> = []
    @Published var deletingBotIDs: Set<String> = []
    @Published var operationToasts: [OperationToast] = []
    @Published var showsNotificationCenter = false
    @Published var appUpdate: AppUpdate?
    @Published var updateStatus: AppUpdate.Status = .idle
    var updateRevision = 0
    var notificationRevision = 0
    var deletedBotIDs: Set<String> = []
    // Manual preview isolates account data, but still supports copying ordinary text.
    lazy var manualPreview = preview && SkiffStorage.mode(environment: ProcessInfo.processInfo.environment,
        arguments: ProcessInfo.processInfo.arguments.filter { $0 != "--preview" }) == .production
    lazy var copyPasteboard: UIPasteboard = storage.isIsolated && !manualPreview ? .withUniqueName() : .general
    var toastTask: Task<Void, Never>?
    var resourceActions = Set<[String]>()

    convenience init(preferences: Preferences, store: SessionStore? = nil,
                     transport: URLSession? = nil, notificationTransport: URLSession? = nil,
                     storage: SkiffStorage = .current) {
        self.init(preferences: preferences, configuration: try! Gateway(), store: store,
                  transport: transport, notificationTransport: notificationTransport, storage: storage)
    }
    #if DEBUG
    convenience init(preferences: Preferences, gateway: Gateway, store: SessionStore? = nil,
                     transport: URLSession? = nil, notificationTransport: URLSession? = nil,
                     storage: SkiffStorage = .current) {
        self.init(preferences: preferences, configuration: gateway, store: store,
                  transport: transport, notificationTransport: notificationTransport, storage: storage)
    }
    #endif
    init(preferences: Preferences, configuration: Gateway, store: SessionStore?,
                 transport: URLSession?, notificationTransport: URLSession?, storage: SkiffStorage) {
        self.preferences = preferences
        gateway = configuration
        self.storage = storage
        self.transport = transport
        self.notificationTransport = notificationTransport
        auth = AuthService(gateway: configuration, store: store ?? storage.makeSessionStore(), transport: transport,
                           acceptLanguage: { preferences.acceptLanguage },
                           isForeground: { [scene] in scene.active })
        transfers = DeviceTransferController(defaults: preferences.defaults, storage: storage)
        media = MediaStore(directory: storage.cachesDirectory)
        avatarCache = BotAvatarCache(directory: storage.cachesDirectory.appendingPathComponent("SkiffBotAvatars", isDirectory: true))
        userAvatarCache = UserAvatarCache(directory: storage.cachesDirectory.appendingPathComponent("UserAvatars", isDirectory: true))
        auth.http.seats.state = self
        if transport == nil && !storage.isIsolated {
            networkMonitor.pathUpdateHandler = { [weak self] path in
                let available = path.status == .satisfied
                Task { @MainActor [weak self] in await self?.networkAvailabilityChanged(available) }
            }
            networkMonitor.start(queue: DispatchQueue(label: "skiff.network-path"))
        }
    }
    deinit {
        seatStream?.cancel()
        initialTransferRefresh?.cancel()
        networkMonitor.cancel(); notificationTask?.cancel(); syncTask?.cancel(); authRefreshTask?.cancel(); toastTask?.cancel(); pushRetryTask?.cancel()
    }
    var signedIn: Bool { (session != nil && !admission.blocked) || preview }
    var updateRequired: Bool { auth.http.upgrade.required || appUpdate?.force_update == true }
    var authScreenState: AuthScreenState {
        if updateRequired { return .updateRequired }
        if !preview, session != nil {
            if admission.blocked { return .seats }
            if transportAccount == nil { return .loading }
        }
        return loading ? .loading : (signedIn ? .signedIn : .signedOut)
    }
    var repository: Repository { Repository(auth: auth) }

    func path(_ resource: String, _ id: String? = nil) throws -> String {
        guard workspace.account != nil else { throw SkiffError.expired }
        return Repository.base + "/" + resource + (id.map { "/" + HTTPClient.segment($0) } ?? "")
    }

    func reportActionError(_ failure: Error) {
        if !Task.isCancelled && !MobileConnectionFailure.isCancellation(failure) &&
            (sceneActive || !MobileConnectionFailure.isTransient(failure)) {
            error = failure
        }
    }

    @discardableResult
    func perform(chatSession: String? = nil, concurrentChat: Bool = false, automatic: Bool = false,
                 retrySessionIDs: Set<String> = [], onFailure: (() -> Void)? = nil, _ action: () async throws -> Void) async -> Bool {
        let startedInScene = sceneGeneration
        let epoch = admission.epoch
        if let chatSession {
            guard concurrentChat || !sendingConversationIDs.contains(chatSession) else { return false }
            sendingConversationCounts[chatSession, default: 0] += 1
            sendingConversationIDs.insert(chatSession)
        } else {
            guard !busy else { return false }
            busy = true
        }
        revision += 1
        if !automatic { error = nil }
        defer {
            if let chatSession {
                let remaining = (sendingConversationCounts[chatSession] ?? 1) - 1
                if remaining <= 0 {
                    sendingConversationCounts.removeValue(forKey: chatSession)
                    sendingConversationIDs.remove(chatSession)
                } else { sendingConversationCounts[chatSession] = remaining }
            } else { busy = false }
            revision += 1
            if !busy, pendingConversationActivation != nil {
                Task { await activatePendingConversation() }
            }
            if !busy, pendingPush != nil { Task { await consumePendingPush() } }
        }
        do {
            try await action()
            return true
        } catch SkiffError.expired {
            guard epoch == admission.epoch else { return false }
            resetWorkspace()
            error = SkiffError.expired
            return false
        } catch {
            guard epoch == admission.epoch else { return false }
            if automatic && (!sceneActive || MobileConnectionFailure.isTransient(error) || Task.isCancelled) {
                requestSync(workspace: true, transfers: false, refreshNodes: retrySessionIDs.isEmpty,
                            refreshTasks: retrySessionIDs.isEmpty, refreshIdentity: retrySessionIDs.isEmpty,
                            sessionIDs: retrySessionIDs)
            } else if startedInScene == sceneGeneration || !MobileConnectionFailure.isTransient(error) {
                if let onFailure { onFailure() } else { reportActionError(error) }
            }
            return false
        }
    }
}
