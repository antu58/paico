import XCTest
import SwiftUI
@testable import PaiCo

final class TokenUsageTests: XCTestCase {
    @MainActor func testUsage() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let state = AppState(preferences: p, storage: storage)
        let empty = try JSONDecoder().decode(TokenUsage.self, from: Data(#"{"bots":[],"nodes":[]}"#.utf8))
        XCTAssertNil(empty.total_tokens)
        let raw = #"""
        {"total_tokens":32054,"bots":[{"id":"a","name":"Ella","total_tokens":25000,"models":[
        {"model":"gpt-5.4","series":"GPT","total_tokens":18000},{"model":"gemini-3-pro","series":"Gemini","total_tokens":7000}]}],
        "nodes":[{"id":"b","name":"MacBook Pro","total_tokens":7054,"models":[{"model":"claude-sonnet-4-6","series":"Claude","total_tokens":7054}]}]}
        """#
        let data = try JSONDecoder().decode(TokenUsage.self, from: Data(raw.utf8))
        XCTAssertEqual(data.bots.first?.models.count, 2)
        XCTAssertEqual(data.nodes.first?.total_tokens, 7054)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        var requests = 0
        for dark in [false, true] {
            p.language = dark ? .en : .zh
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            let host = UIHostingController(rootView: NavigationStack {
                TokenUsageView { days in
                    XCTAssertEqual(days, 1)
                    requests += 1
                    if requests == 1 { throw SkiffError.http(502, "") }
                    return data
                }
            }.environmentObject(p).environmentObject(state).environment(\.locale, p.locale).environment(\.scenePhase, .active))
            window.rootViewController = host
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(1450))
            let before = requests
            XCTAssertGreaterThanOrEqual(before, 2)
            let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "type": "token_usage.updated", "event_id": "u", "user_id": "owner",
                "resource_type": "usage", "resource_id": "owner", "occurred_at": Conversation.now(), "payload": [:]
            ] as [String: Any]))
            for _ in 0..<5 { await state.receiveWorkspaceEvent(event) }
            try await Task.sleep(for: .milliseconds(300))
            XCTAssertEqual(requests, before + 1)
            state.recoveryRevision += 1
            try await Task.sleep(for: .milliseconds(350))
            XCTAssertEqual(requests, before + 2)
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let shot = XCTAttachment(image: image)
            shot.name = dark ? "usage-dark" : "usage-light"
            shot.lifetime = .keepAlways
            add(shot)
        }
    }
}
