import SwiftUI

enum AppEdition {
    static let workspace = "/api/v1/workspace"
    static let subscriptions: Set<String> = []
    static let fallbackOrigin = "https://paico.example.com"
    static let bundleID = "com.paico.app"
    static func useCloudLabel(_ node: Node) -> Bool { !node.projectedHost }
    static let cloud = (zh: "云电脑", en: "Cloud Computer")
    static let deleteCloud = (zh: "云电脑受保护，不可删除。", en: "Cloud Computer is protected and cannot be deleted.")
    static let storage = (zh: "云电脑空间", en: "on your Cloud Computer")
    static let observe: (@MainActor (AppEvent, AppState) -> Void)? = nil
}

extension AppState {
    func hostRegistration() -> [HostSlot: HostExtensions.Content] { [:] }
    var seatSubscription: SeatSubscription? { nil }
    func permitsTools(on node: Node) -> Bool { true }
    func modelWriter(_ context: ModelContext) -> ModelWriter? { hostModelWriter(context) }
}

extension View {
    func observingApp(_ state: AppState, phase: ScenePhase) -> some View { self }
}

typealias AdditionalPrivacySettings = EmptyView
