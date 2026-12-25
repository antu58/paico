import SwiftUI
import XCTest
@testable import PaiCo

@MainActor final class SeatLoginTests: XCTestCase {
    private func fixture(limit: Int = 4, waiting: Bool = false) -> [String: Any] {
        let devices: [[String: Any]] = (0..<limit).map { i in
            ["seat_id": "d-\(i)", "kind": ["web", "tablet", "phone", "desktop"][i % 4],
             "name": ["Browser", "iPad", "Phone", "Computer"][i % 4] + " \(i)",
             "connected": i != 1, "busy": i == 3, "last_used_at": "2025-01-01T02:03:04Z",
             "seat_state": "active", "recommended": i == 1 || i == 2]
        }
        var value: [String: Any] = ["status": "pending", "attempt_id": "a", "limit": limit, "used": limit, "devices": devices]
        if waiting { value["waiting"] = ["seat_id": "d-3", "name": "Computer", "reservation_id": "r"] }
        return value
    }

    private func app() throws -> AppState {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = EphemeralSessionStore()
        try store.write(.init(token: "test", email: "", expiresAt: Date().addingTimeInterval(900), origin: Gateway.local))
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           store: store, transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        app.scene.active = false
        return app
    }

    func testSwapCancelRetryAndIsolation() async throws {
        let app = try app()
        let pending = fixture(), waiting = fixture(waiting: true)
        var cancels = 0, reads = 0, swaps = 0
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer test")
            XCTAssertEqual(request.value(forHTTPHeaderField: "X-Skiff-Client"), "ios")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner", "seat": pending]))
            case "/api/v1/seats": reads += 1; return (200, MockProtocol.json(pending))
            case "/api/v1/seats/swap":
                swaps += 1
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], ["attempt_id": "a", "seat_id": "d-3"])
                return swaps == 1 ? (409, Data()) : (200, MockProtocol.json(waiting))
            case "/api/v1/seats/cancel":
                cancels += 1
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], ["attempt_id": "a"])
                return (cancels == 1 ? 503 : 401, Data())
            default: XCTFail("Unexpected business request"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        await app.restore()
        XCTAssertNil(app.transportAccount)
        XCTAssertNil(app.notificationTask)
        XCTAssertFalse(app.signedIn)
        XCTAssertNil(app.seatSubscription)
        let epoch = app.admission.epoch
        var close: (() -> Void)?, confirmed: (() -> Void)?
        let build: SeatSubscription = { a, b in close = a; confirmed = b; return AnyView(EmptyView()) }
        app.openSubscription(build)
        close?()
        XCTAssertNil(app.subscription)
        let before = reads
        app.openSubscription(build)
        confirmed?()
        for _ in 0..<100 where reads == before { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(reads, before + 1)
        await app.swapSeat("d-3")
        XCTAssertEqual(reads, before + 2)
        await app.swapSeat("d-3")
        XCTAssertEqual(app.admission.snapshot?.waiting?.reservation_id, "r")
        await app.cancelSeatLogin()?.value
        XCTAssertEqual(app.admission.phase, .cancelFailed)
        let detached = try await app.auth.restore()
        XCTAssertNil(detached)
        XCTAssertNotEqual(app.admission.epoch, epoch)
        confirmed?()
        await app.swapSeat("d-3")
        await app.setSceneActive(true)
        XCTAssertNil(app.seatStream)
        await app.cancelSeatLogin()?.value
        XCTAssertNil(app.session)
        XCTAssertEqual(cancels, 2)
        XCTAssertEqual(swaps, 2)
        XCTAssertEqual(reads, before + 2)
    }

    func testIdentityAndBusinessLock() async throws {
        for key in ["error", "code"] {
            let app = try app()
            let pending = fixture()
            var me = 0, registration = 0
            MockProtocol.respond = { request in
                switch request.url?.path {
                case "/api/me":
                    me += 1
                    var account: [String: Any] = ["subject": "s", "user_id": "owner"]
                    if me > 1 { account["seat"] = pending }
                    else if key == "code" { account["seat"] = ["status": "active"] }
                    return (200, MockProtocol.json(account))
                case "/api/v1/nodes/register-device":
                    registration += 1
                    return (423, MockProtocol.json([key: "seat_pending"]))
                case "/api/v1/seats": return (200, MockProtocol.json(pending))
                default: XCTFail("Unexpected business request"); return (500, Data())
                }
            }
            defer { MockProtocol.respond = nil }
            await app.restore()
            for _ in 0..<100 where app.admission.phase != .pending || app.busy { try await Task.sleep(for: .milliseconds(10)) }
            XCTAssertEqual(me, 2)
            XCTAssertEqual(registration, 1)
            XCTAssertNotNil(app.session)
            XCTAssertEqual(app.admission.phase, .pending)
            XCTAssertNil(app.transportAccount)
        }
        let app = try app()
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/me")
            return (200, MockProtocol.json(["subject": "s", "user_id": " "]))
        }
        defer { MockProtocol.respond = nil }
        await app.restore()
        XCTAssertFalse(app.signedIn)
        XCTAssertNil(app.transportAccount)
    }

    func testFirstFrameAndEviction() async throws {
        let app = try app()
        let pending = fixture()
        let waiting = MockProtocol.json(fixture(waiting: true))
        var reads = 0, connections = 0
        MockProtocol.responseHeaders = ["Content-Type": "text/event-stream"]
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "s", "user_id": "owner", "seat": pending]))
            case "/api/v1/seats":
                reads += 1
                return (200, connections == 0 ? MockProtocol.json(pending) : waiting)
            case "/api/v1/seats/stream":
                connections += 1
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer test")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "text/event-stream")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
                return (200, Data("event: seat\ndata: \(String(decoding: waiting, as: UTF8.self))\n\n".utf8))
            default: XCTFail("Unexpected business request"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil; MockProtocol.responseHeaders = [:] }
        await app.restore()
        let before = reads
        await app.setSceneActive(true)
        for _ in 0..<100 where app.admission.snapshot?.waiting == nil { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(app.admission.snapshot?.waiting?.reservation_id, "r")
        XCTAssertGreaterThan(reads, before)
        for _ in 0..<200 where connections < 2 { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertGreaterThanOrEqual(connections, 2)
        XCTAssertGreaterThanOrEqual(reads, before + 2)
        XCTAssertNil(app.notificationTask)
        await app.setSceneActive(false)
        let evicted = try JSONDecoder().decode(Seat.self, from: MockProtocol.json(["status": "evicted", "reason": "evicted_after_drain"]))
        await app.receiveSeat(evicted, epoch: app.admission.epoch)
        XCTAssertNil(app.session)
        XCTAssertNil(app.seatStream)
        XCTAssertNotNil(app.error)
    }

    func testCommittedActivationEntersWorkspaceOnce() async throws {
        let app = try app()
        let pending = fixture(), active = ["status": "active", "attempt_id": "a", "activation_id": "once"]
        let localID = DeviceIdentity.id(installation: app.preferences.installationID, origin: Gateway.local, subject: "fixture")
        var snapshots = 0, registered = 0, activated = false
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me":
                let seat: [String: Any] = activated ? active : pending
                return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner", "seat": seat]))
            case "/api/v1/seats": return (200, MockProtocol.json(pending))
            case "/api/v1/seats/swap":
                activated = true
                return (200, MockProtocol.json(active))
            case "/api/v1/nodes/register-device":
                XCTAssertTrue(activated)
                registered += 1
                return (201, Data())
            case "/api/v1/workspace":
                XCTAssertTrue(activated)
                snapshots += 1
                return (200, MockProtocol.json(HostExample.first.merging(["cursor": "initial",
                    "nodes": [HostExample.phone(localID)], "sessions": []]) { _, new in new }))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            default: XCTFail("Unexpected business request"); return (500, Data())
            }
        }
        defer { app.resetWorkspace(); MockProtocol.respond = nil }
        await app.restore()
        XCTAssertNil(app.hosts?.account)
        let epoch = app.admission.epoch
        await app.swapSeat("d-1")
        for value in [active as [String: Any], pending, active] {
            await app.receiveSeat(try JSONDecoder().decode(Seat.self, from: MockProtocol.json(value)), epoch: epoch)
        }
        for _ in 0..<150 where app.workspace.account == nil { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(app.authScreenState, .signedIn)
        XCTAssertEqual(app.workspace.account?.user_id, "owner")
        XCTAssertEqual(snapshots, 1)
        XCTAssertEqual(registered, 1)
    }

    func testAlreadyCommittedCancellation() async throws {
        let app = try app()
        let pending = fixture()
        var calls: [String] = []
        MockProtocol.respond = { request in
            let path = try XCTUnwrap(request.url?.path)
            calls.append(path)
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "s", "user_id": "owner", "seat": pending]))
            case "/api/v1/seats": return (200, MockProtocol.json(pending))
            case "/api/v1/seats/cancel": return (409, Data())
            case "/api/v1/seats/logout":
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], [:])
                return (204, Data())
            case "/api/logout": return (204, Data())
            default: XCTFail("Must not undo the completed swap"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        await app.restore()
        var late: (() -> Void)?
        app.openSubscription { _, confirmed in late = confirmed; return AnyView(EmptyView()) }
        await app.cancelSeatLogin()?.value
        late?()
        await Task.yield()
        XCTAssertEqual(calls.suffix(3), ["/api/v1/seats/cancel", "/api/v1/seats/logout", "/api/logout"])
        XCTAssertNil(app.session)
        XCTAssertNil(app.subscription)
    }

    func testScreens() async throws {
        XCTAssertNotNil(SeatIllustration.mascot)
        let app = try app()
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for dark in [false, true] {
            app.preferences.language = dark ? .en : .zh
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            for (limit, waiting) in [(2, false), (4, false), (20, false), (4, true)] {
                let seat = try JSONDecoder().decode(Seat.self, from: MockProtocol.json(fixture(limit: limit, waiting: waiting)))
                app.admission = SeatAdmission()
                _ = app.admission.apply(seat, epoch: app.admission.epoch)
                let slot: SeatSubscription = { close, _ in AnyView(Button("Close", action: close)) }
                let view = SeatLoginView(subscription: limit == 2 ? nil : slot)
                    .environmentObject(app).environmentObject(app.preferences)
                window.rootViewController = UIHostingController(rootView: view)
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(350))
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
                }
                let shot = XCTAttachment(image: image)
                shot.name = "seat-\(dark)-\(limit)-\(waiting)"
                shot.lifetime = .keepAlways
                add(shot)
            }
        }
    }
}
