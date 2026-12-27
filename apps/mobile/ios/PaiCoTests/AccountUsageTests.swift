import SwiftUI
import XCTest
@testable import PaiCo

@MainActor final class AccountUsageTests: XCTestCase {
    func testTokenFormatting() {
        let cases: [(Int64, String)] = [
            (0, "0"), (547, "547"), (999, "999"),
            (1000, "1.0K"), (1050, "1.1K"), (12935, "12.9K"),
            (999949, "999.9K"), (999950, "1.0M"), (999999, "1.0M"),
            (1000000, "1.0M"), (1049999, "1.0M"), (1050000, "1.1M"),
            (1200000, "1.2M"), (1000000000, "1000.0M"), (9007199254740991, "9007199254.7M"),
            (.max, "9223372036854.8M")
        ]
        for (value, expected) in cases {
            XCTAssertEqual(formatTokenUsage(value), expected, "\(value)")
        }
    }

    private func grant(_ hosts: HostWorkspace, _ granted: Bool) async throws {
        var page = HostExample.page(kind: "cloud", online: false)
        var onboarding = page["onboarding"] as! [String: Any]
        onboarding["extensions"] = ["account_extensions": granted]
        page["onboarding"] = onboarding
        try await hosts.refresh { _ in MockProtocol.json(page) }
    }

    func testTransientRecovery() async throws {
        var calls = 0
        var reports = 0
        let usage = AccountUsage(access: { .confirmed }, summary: {
            calls += 1
            if calls == 1 || calls == 3 { throw SkiffError.http(502, "") }
            return .init(used: Int64(calls), limit: nil)
        }, report: { _ in
            reports += 1
            if reports == 1 { throw URLError(.timedOut) }
            return try .init(models: [])
        })
        usage.presented = true
        usage.update()
        usage.update()
        try await Task.sleep(for: .milliseconds(100))
        XCTAssertNil(usage.summary.result)
        XCTAssertNil(usage.reports[.today]?.result)
        XCTAssertEqual(calls, 1)
        try await Task.sleep(for: .milliseconds(1200))
        XCTAssertEqual(usage.summary.result?.get()?.used, 2)
        XCTAssertEqual(reports, 2)
        usage.invalidate()
        try await Task.sleep(for: .milliseconds(100))
        XCTAssertEqual(usage.summary.result?.get()?.used, 2)
        usage.revoke()
        try await Task.sleep(for: .milliseconds(1100))
        XCTAssertNil(usage.summary.result)
        XCTAssertEqual(calls, 3)
    }

    func testScopedReads() async throws {
        let hosts = HostExample.connected()
        let owner = HostExample.account
        var summaries = 0
        var reads: [AccountUsage.Period] = []
        var late: CheckedContinuation<AccountUsage.Report?, Never>?
        let usage = AccountUsage(access: {
            guard hosts.account == owner,
                  hosts.baseline?.onboarding.extensions?.permits(.accountExtensions) == true else { return .revoked }
            return hosts.current == nil ? .pending : .confirmed
        }, summary: {
            summaries += 1
            return .init(used: 0, limit: 1_000_000)
        }, report: { period in
            reads.append(period)
            if period == .today { return await withCheckedContinuation { late = $0 } }
            return try .init(models: [.init(name: "A", chat: 10, execution: 21), .init(name: "B", chat: 3, execution: 1)])
        })
        let extensions = HostExtensions(workspace: hosts, registered: [.accountExtensions: { _ in
            AnyView(AccountUsageCard(usage: usage))
        }])
        try await grant(hosts, false)
        XCTAssertNil(extensions.view(.accountExtensions))
        try await grant(hosts, true)
        XCTAssertNil(HostExtensions(workspace: hosts).view(.accountExtensions))
        XCTAssertNotNil(extensions.view(.accountExtensions))
        usage.update()
        usage.update()
        await Task.yield()
        XCTAssertEqual(summaries, 1)
        XCTAssertEqual(usage.summary.result?.get()?.used, 0)
        XCTAssertTrue(reads.isEmpty)
        for _ in 0..<3 {
            for signal in [NotificationSignal.disconnected, .ready] {
                _ = hosts.receive(signal, from: owner)
                usage.presented = true
                usage.update()
                await Task.yield()
                XCTAssertEqual(usage.summary.result?.get()?.limit, 1_000_000)
                XCTAssertTrue(reads.isEmpty)
            }
            usage.presented = false
            try await grant(hosts, true)
            usage.update()
            await Task.yield()
        }
        XCTAssertEqual(summaries, 4)
        usage.presented = true
        for period in [AccountUsage.Period.today, .week, .month, .today, .week] {
            usage.period = period
            usage.update()
            await Task.yield()
        }
        XCTAssertEqual(reads, [.today, .week, .month])
        let continuation = try XCTUnwrap(late)
        continuation.resume(returning: try .init(models: []))
        await Task.yield()
        let report = try XCTUnwrap(usage.reports[usage.period]?.result?.get())
        XCTAssertEqual(report.chat, 13)
        XCTAssertEqual(report.execution, 22)
        XCTAssertEqual(report.total, 35)
        XCTAssertEqual(report.models.map(\.total), [31, 4])
        XCTAssertThrowsError(try AccountUsage.Report(models: [.init(name: "x", chat: .max, execution: 1)]))
        usage.invalidate()
        usage.update()
        await Task.yield()
        XCTAssertEqual(summaries, 5)
        XCTAssertEqual(reads, [.today, .week, .month, .week])
        usage.period = .today
        usage.update()
        await Task.yield()
        try await grant(hosts, false)
        usage.update()
        late?.resume(returning: report)
        await Task.yield()
        XCTAssertFalse(usage.presented)
        XCTAssertNil(usage.summary.result)
        XCTAssertTrue(usage.reports.values.allSatisfy { $0.result == nil })
    }

    func testAccountChangesCloseDetails() async throws {
        let owner = HostExample.account
        for id in [owner.userID, "other", nil] {
            let hosts = HostExample.connected()
            try await grant(hosts, true)
            var reads = 0
            let usage = AccountUsage(access: { hosts.account == owner ? .confirmed : .revoked },
                                     summary: { reads += 1; return .init(used: 30, limit: 50) },
                                     report: { _ in try .init(models: []) })
            usage.presented = true
            usage.update()
            await Task.yield()
            XCTAssertEqual(usage.summary.result?.get()?.used, 30)
            XCTAssertEqual(usage.reports[.today]?.result?.get()?.total, 0)
            hosts.reset(id.map { .init(origin: owner.origin, userID: $0, authEpoch: UUID()) })
            usage.update()
            XCTAssertFalse(usage.presented)
            XCTAssertNil(usage.summary.result)
            XCTAssertNil(usage.reports[.today]?.result)
            XCTAssertEqual(reads, 1)
        }
    }
}

extension AccountUsageTests {
    @Observable final class Readiness { var live = true }

    func testProfileAndDetails() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let state = AppState(preferences: p, storage: storage)
        let hosts = try XCTUnwrap(state.hosts)
        hosts.reset(HostExample.account)
        _ = hosts.receive(.ready, from: HostExample.account)
        try await grant(hosts, true)
        state.endpoint = PreviewRepository()
        state.workspace.account = .init(subject: "lin", user_id: "owner", name: "Lin", email: "lin@example.test")
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }

        func show(_ entry: HostExtensions.Content?, large: Bool = false) {
            state.hostExtensions = state.makeHostExtensions(entry.map { [.accountExtensions: $0] } ?? [:])
            let view = NavigationStack {
                if UIDevice.current.userInterfaceIdiom == .pad {
                    AccountCenterView(sheet: true)
                } else {
                    ProfileView(secondaryNavigation: true)
                }
            }
            .environmentObject(p).environmentObject(state)
            .environment(\.locale, p.locale)
            .environment(\.scenePhase, .active)
            .dynamicTypeSize(large ? .xxxLarge : .large)
            window.rootViewController = UIHostingController(rootView: view)
            window.makeKeyAndVisible()
        }

        func capture(_ title: String, delay: Int = 260) async throws {
            try await Task.sleep(for: .milliseconds(delay))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "usage-\(p.language.rawValue)-\(title)"
            shot.lifetime = .keepAlways
            add(shot)
        }

        for dark in [false, true] {
            p.language = dark ? .en : .zh
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            if !dark {
                show(nil)
                try await capture("absent")
                show { _ in AnyView(LabeledContent("Token 统计", value: "0 / 1000000")) }
                try await capture("before")
            }

            // Exercise the component's live grant independently of the outer slot.
            let readiness = Readiness()
            var requests = 0
            var advance: CheckedContinuation<AccountUsage.Summary?, Never>?
            let usage = AccountUsage(access: {
                guard hosts.current?.onboarding.extensions?.permits(.accountExtensions) == true else { return .revoked }
                return readiness.live ? .confirmed : .pending
            }, summary: {
                requests += 1
                if requests == 2 { return .init(used: 42, limit: nil) }
                if requests == 3 { return nil }
                if requests >= 4 { throw SkiffError.http(502, "") }
                return await withCheckedContinuation { advance = $0 }
            }, report: { period in
                if period == .today { return nil }
                if period == .month { throw SkiffError.invalidResponse }
                return try .init(models: [
                    .init(name: "Atlas-Research-Large-Context-2026-12", chat: 999_949, execution: 1_050),
                    .init(name: "Ember", chat: 0, execution: 12_935)
                ])
            })
            var frames = [CGRect]()
            show({ _ in AnyView(AccountUsageCard(usage: usage)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frames.append($0) })
            }, large: dark)
            try await capture("loading", delay: 500)
            // Only compare frames after the host has resolved its initial safe area.
            frames = [try XCTUnwrap(frames.last)]
            try XCTUnwrap(advance).resume(returning: dark
                ? .init(used: 12_345_678_912, limit: 90_000_000_000)
                : .init(used: 999_950, limit: 1_000_000))
            try await capture("after")
            let changes = frames.count
            readiness.live = false
            try await capture("pending")
            readiness.live = true
            try await capture("reconnected")
            XCTAssertEqual(changes, frames.count)
            XCTAssertEqual(requests, 2)
            usage.invalidate()
            try await capture("empty")
            usage.invalidate()
            try await capture("failure")
            let frame = try XCTUnwrap(frames.last)
            print("usage frames \(p.language.rawValue) \(frames)")
            XCTAssertGreaterThan(frame.height, 44)
            XCTAssertTrue(frames.allSatisfy { $0 == frame })
            usage.presented = true
            try await capture("detail-empty", delay: 650)
            usage.period = .week
            try await capture("detail")
            usage.period = .month
            try await capture("detail-failure")
            try await grant(hosts, false)
            try await capture("revoked", delay: 650)
            XCTAssertFalse(usage.presented)
            XCTAssertNil(usage.summary.result)
            try await grant(hosts, true)
        }
    }
}
