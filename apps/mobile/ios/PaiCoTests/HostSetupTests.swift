import SwiftUI
import XCTest
@testable import PaiCo

final class HostSetupTests: XCTestCase {
    func testFirstPaiSubmission() {
        let draft = FirstPaiDraft()
        XCTAssertEqual(draft.name, "")
        draft.name = " \t\n"
        draft.submit { _ in XCTFail() }
        XCTAssertFalse(draft.pending)
        draft.name = "  小林  "
        var names: [String] = []
        draft.submit { names.append($0) }
        draft.submit { names.append($0) }
        XCTAssertEqual(names, ["小林"])
        XCTAssertTrue(draft.pending)
        draft.creationRejected()
        XCTAssertTrue(draft.rejected)
        draft.submit { names.append($0) }
        XCTAssertEqual(names, ["小林", "小林"])
        XCTAssertFalse(draft.rejected)
        XCTAssertEqual(FirstPaiDraft().name, "")
    }

    @MainActor func testHostViews() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        if !UIApplication.shared.connectedScenes.contains(where: { $0.activationState == .foregroundActive }) {
            let active = expectation(forNotification: UIScene.didActivateNotification, object: nil)
            await fulfillment(of: [active], timeout: 15)
        }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }

        func show<Content: View>(_ view: Content) {
            window.rootViewController = UIHostingController(rootView: view.environmentObject(p)
                .environment(\.locale, p.locale).tint(SkiffTheme.accent))
            window.makeKeyAndVisible()
        }

        func capture(_ title: String) async throws {
            try await Task.sleep(for: .milliseconds(300))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "713-\(p.language.rawValue)-\(title)"
            shot.lifetime = .keepAlways
            add(shot)
        }

        for language in [Language.zh, .en] {
            p.language = language
            let tablet = UIDevice.current.userInterfaceIdiom == .pad
            window.overrideUserInterfaceStyle = p.chinese == tablet ? .dark : .light
            let link = try Gateway("https://gateway.example.org").downloadPage
            show(NavigationStack { HostSetup(downloadPage: link, refresh: { XCTFail() }) {} })
            try await capture("choices")
            show(NavigationStack { HostSetup(addingDevice: true, downloadPage: link, refresh: { XCTFail() }) {} })
            try await capture("add")
            show(NavigationStack { HostGuide(kind: .computer, downloadPage: link, refresh: { XCTFail() }) })
            try await capture("computer")
            show(NavigationStack { HostGuide(kind: .server, downloadPage: nil, refresh: { XCTFail() }) })
            try await capture("server")
            show(HostWaitingView(reason: p.chinese ? .loading : .failed, refresh: { XCTFail() }))
            try await capture("checking")
            show(HostWaitingView(reason: p.chinese ? .offline("Home Studio") : .needsAgent("Home Studio"), refresh: { XCTFail() }))
            try await capture("waiting")
            let draft = FirstPaiDraft()
            if !p.chinese {
                draft.name = "Robin"
                draft.creationRejected()
            }
            show(FirstPaiForm(draft: draft, host: "Home Studio", create: { _ in XCTFail() }))
            try await capture("first")
        }

        let probe = MemoryProbe()
        show(MemoryFixture(probe: probe))
        try await capture("offline")
        XCTAssertEqual(probe.loads, [])
        probe.online = true
        try await capture("loading")
        let pending = try XCTUnwrap(probe.pending)
        probe.scope += 1
        try await capture("current")
        pending.resume(returning: "Stale content")
        try await capture("late-return")
        XCTAssertTrue(probe.cancelled)
        probe.online = false
        try await capture("disconnected")
        p.language = .zh
        window.overrideUserInterfaceStyle = UIDevice.current.userInterfaceIdiom == .pad ? .dark : .light
        probe.scope += 1
        probe.online = true
        try await capture("empty")
        probe.scope += 1
        try await capture("failed")
        XCTAssertEqual(probe.loads, [0, 1, 2, 3])
    }
}

@MainActor @Observable private final class MemoryProbe {
    var online = false
    var scope = 0
    var pending: CheckedContinuation<String, Never>?
    var loads: [Int] = []
    var cancelled = false

    func read(_ scope: Int) async throws -> String {
        loads.append(scope)
        switch scope {
        case 0:
            let value = await withCheckedContinuation { pending = $0 }
            cancelled = Task.isCancelled
            return value
        case 1: return "Keep weekly updates brief."
        case 2: return "  "
        default: throw URLError(.timedOut)
        }
    }
}

private struct MemoryFixture: View {
    let probe: MemoryProbe

    var body: some View {
        let scope = probe.scope
        PaiMemorySheet(pai: "Robin", host: "Home Studio", online: probe.online, scope: scope) {
            try await probe.read(scope)
        }
        .environment(\.scenePhase, .active)
    }
}
