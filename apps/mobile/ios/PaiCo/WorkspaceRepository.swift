import Foundation

// Each account owns one endpoint. Operations run on the main actor so a
// committed write and its projection can be applied to the same snapshot.
// The endpoint never retains the store across account changes.
@MainActor
protocol WorkspaceRepository: AnyObject {
    var isRemote: Bool { get }

    // MARK: - Account and sync
    func identity(_ state: AppState, path: String, method: String, fields: [String: Any]?) async throws -> Data
    func refresh(_ state: AppState, refreshNodes: Bool, refreshProjects: Bool, refreshProfile: Bool, sessionIDs: Set<String>) async throws
    func tools(_ state: AppState) async throws -> any DeviceToolsClient
    func createShell(_ state: AppState, botID: String, sessionID: String) async throws -> Conversation
    func cloud(_ state: AppState) -> any CloudClient

    // MARK: - Files and avatars
    func discardFiles(_ state: AppState, sessionID: String)
    func updateRegion(_ state: AppState, change: RegionChange) async throws -> UserProfile
    func uploadTarget(_ state: AppState, id: String) async throws -> String
    func uploadCloudFile(_ state: AppState, bytes: Data, name: String, size: Int64, sessionID: String, botID: String, uploadID: String) async throws -> DeviceFileRef
    func sendFile(_ state: AppState, url: URL, computer: Node, name: String, size: Int64, uploadID: String) async throws -> DeviceFileRef
    func uploadAttachment(_ state: AppState, file: AppState.UploadInput, botID: String, sessionID: String, uploadID: String) async throws -> Attachment
    func deleteAttachment(_ state: AppState, id: String) async throws
    func finishDeletion(_ state: AppState, sessionID: String, attachment: Attachment) async throws
    func attachmentData(_ state: AppState, attachment: Attachment) async throws -> Data
    func userAvatar(_ state: AppState, profile: UserProfile, sha: String, url: String) async throws -> Data?
    func uploadAvatar(_ state: AppState, data: Data, contentType: String) async throws -> UserProfile
    func deleteAvatar(_ state: AppState) async throws -> UserProfile

    // MARK: - Conversations and schedules
    func deferRead(_ state: AppState, id: String)
    func loadMessages(_ state: AppState, id: String) async throws
    func recordRead(_ state: AppState, id: String) async throws
    func resetConversation(_ state: AppState, id: String, status: String?, needsYou: Bool?) async throws
    func deleteConversation(_ state: AppState, c: Conversation) async throws
    func setSchedule(_ state: AppState, task: ScheduledTask, enabled: Bool) async throws -> ScheduledTask
    func runSchedule(_ state: AppState, task: ScheduledTask) async throws
    func deleteSchedule(_ state: AppState, id: String) async throws

    // MARK: - Connectors and search
    func saveConnector(_ state: AppState, botID: String, draft: ConnectorDraft, baseline: Connector?) async throws -> ConnectorWriteResponse
    func setConnector(_ state: AppState, row: Connector, enabled: Bool) async throws -> Connector
    func testConnector(_ state: AppState, row: Connector) async throws -> Connector
    func rotateSecret(_ state: AppState, row: Connector, proposed: String) async throws -> ConnectorWriteResponse
    func deleteConnector(_ state: AppState, row: Connector) async throws
    func closeConversation(_ state: AppState, conversation: Conversation) async throws -> String
    func search(_ state: AppState, request: SearchRequest) async throws -> SearchResponse
    func resolveSearch(_ state: AppState, target: SearchTarget) async throws

    // MARK: - Project tasks
    func taskHistory(_ state: AppState, projectID: String) async throws -> [ProjectTask]
    func taskList(_ state: AppState, filter: ProjectTaskFilter) async throws -> [ProjectTask]
    func createTask(_ state: AppState, projectID: String?, cleanTitle: String, cleanDescription: String, status: String, requestID: String) async throws -> ProjectTask
    func linkTask(_ state: AppState, task: ProjectTask, projectID: String?) async throws
    func startTask(_ state: AppState, taskID: String, version: Int?) async throws
    func completeTask(_ state: AppState, taskID: String, version: Int?) async throws
    func cancelTask(_ state: AppState, taskID: String, version: Int?) async throws -> Bool
    func reopenTask(_ state: AppState, taskID: String, version: Int?, summary: String?) async throws
    func editTask(_ state: AppState, taskID: String, version: Int?, cleanTitle: String, cleanSummary: String, description: String?, status: String?) async throws
    func saveNodeRelation(_ state: AppState, projectID: String, nodeID: String, trimmed: String) async throws

    // MARK: - Decisions
    func didSettle(_ state: AppState, sessionID: String, task: String, activity: String, status: String)
    func approve(_ state: AppState, sessionID: String, current: ChatMessage, approval: String, task: String, decision: String) async throws -> String
    func answerWorkspace(_ state: AppState, sessionID: String, message: ChatMessage, action: WorkspaceAction, choice: String) async throws
    func answerRelation(_ state: AppState, sessionID: String, proposal: RelationProposal, choice: String, fields: [String: Any]) async throws
    func cancelCollaboration(_ state: AppState, collaboration: BotCollaboration) async throws
    func cancelWorker(_ state: AppState, workerID: String) async throws
    func didCancelWorker(_ state: AppState, sessionID: String)
    func answerWorker(_ state: AppState, sessionID: String, fields: [String: Any], canceled: Bool, input: String) async throws
    func execute(_ state: AppState, sessionID: String, fields: [String: Any], nodeID: String?, confirm: Bool) async throws

    // MARK: - Members and projects
    func saveProfile(_ state: AppState, bot: Bot, baseline: Bot, current: Bot) async throws
    func saveSkills(_ state: AppState, botID: String, current: Set<String>, additions: Set<String>, removals: Set<String>) async throws
    func answerTask(_ state: AppState, task: String, fields: [String: Any]) async throws
    func retryNotification(_ state: AppState, notice: UserNotification) async throws
    func dismissNotification(_ state: AppState, notice: UserNotification) async throws
    func deleteBot(_ state: AppState, bot: Bot) async throws
    func createProject(_ state: AppState, name: String, description: String, context: String, groupID: String?, relations: [MemberRelation]) async throws
    func createGroup(_ state: AppState, name: String, description: String, projects: [String], context: String, relations: [MemberRelation]) async throws
    func saveGroup(_ state: AppState, group: GroupRecord, baseline: GroupRecord?, old: GroupRecord, relations: [MemberRelation]) async throws
    func dissolveGroup(_ state: AppState, group: GroupRecord) async throws
    func saveProject(_ state: AppState, project: Project, baseline: Project?, old: Project, relations: [MemberRelation]) async throws
    func deleteProject(_ state: AppState, project: Project) async throws

    // MARK: - Devices
    func deleteNode(_ state: AppState, node: Node) async throws
    func checkClientUpdate(_ state: AppState, nodeID: String) async throws
    func autoUpdate(_ state: AppState, nodeID: String, index: Int, value: Bool) async throws
    func renameNode(_ state: AppState, nodeID: String, index: Int, value: String) async throws
    func defaultWorker(_ state: AppState, nodeID: String, index: Int, value: String?) async throws
    func manageCLI(_ state: AppState, nodeID: String, engine: String, action: String) async throws
    func probe(_ state: AppState, node: Node) async throws -> [AgentProbe]
    func setAgent(_ state: AppState, nodeID: String, index: Int, existing: NodeAgent?, engine: String, enabled: Bool) async throws
    func credits(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent) async throws -> CodexResetCredits
    func consumeCredit(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult
    func saveAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent, updated: NodeAgent) async throws
    func deleteAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent) async throws

    // MARK: - Skills
    func catalog(_ state: AppState) async throws
    func skillDetail(_ state: AppState, id: String) async throws
    func installSkill(_ state: AppState, item: RecommendedSkill) async throws -> Skill
    func saveSkill(_ state: AppState, skill: Skill, old: Skill?, content: String, source: String) async throws
    func reference(_ state: AppState, skill: Skill, path: String) async throws -> String
    func deleteSkill(_ state: AppState, request: AppState.SkillDeletion) async throws -> Bool

    // MARK: - Message admission and queue
    func prepareDraft(_ state: AppState, conversation: String, bot: Bot) -> Bool
    func send(_ state: AppState, bot: Bot, previous: Conversation, lazySession: Bool, userMessage: ChatMessage, reply: ReplyTarget?, agent: AgentChoice?, dispatch: Bool, interrupt: Bool, explicitQueue: Bool) async throws -> ChatResponse?
    func cancelQueued(_ state: AppState, sessionID: String, messageID: String) async throws
    func interrupt(_ state: AppState, sessionID: String, messageID: String, observedTurn: String?) async throws
    func stop(_ state: AppState, sessionID: String, turnID: String) async throws
    func stopAll(_ state: AppState, sessionID: String) async throws
    func retry(_ state: AppState, sessionID: String, messageID: String, c: Int, m: Int) async throws
}
