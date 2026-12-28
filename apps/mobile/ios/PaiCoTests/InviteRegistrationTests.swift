import SwiftUI
import XCTest
@testable import PaiCo

@MainActor final class InviteRegistrationTests: XCTestCase {
    private let address = "new@example.test"
    private let pending = MockProtocol.json(["status": "invite_required", "pending_invite_ticket": "fixture", "expires_in": 600])

    private func app(_ store: EphemeralSessionStore = EphemeralSessionStore()) throws -> AppState {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           store: store, transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        app.scene.active = false
        app.loading = false
        app.preferences.language = .zh
        return app
    }

    override func tearDown() {
        MockProtocol.respond = nil
        MockProtocol.responseHeaders = [:]
        super.tearDown()
    }

    private nonisolated func fields(_ query: String) -> [String: String] {
        var c = URLComponents()
        c.percentEncodedQuery = query
        return Dictionary(uniqueKeysWithValues: (c.queryItems ?? []).map { ($0.name, $0.value ?? "") })
    }

    func testActivationResumesOriginalLoginOnce() async throws {
        let store = EphemeralSessionStore()
        let app = try app(store)
        defer { app.resetWorkspace() }
        let gateway = app.gateway
        let device = DeviceIdentity.id(installation: app.preferences.installationID, origin: gateway.origin, subject: "fixture")
        var authorization: [String: String] = [:], verifications = 0, exchanges = 0, snapshots = 0
        let pending = pending
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/authorize":
                authorization = self.fields(request.url!.query!)
                XCTAssertNil(authorization["invite"])
                XCTAssertEqual(authorization["identity_provider"], "self")
                return (200, MockProtocol.json(["login_challenge": "local"]))
            case "/login/codes": return (200, Data())
            case "/login":
                verifications += 1
                let input = try JSONSerialization.jsonObject(with: body(request)) as? [String: String]
                XCTAssertNil(input?["invite_code"])
                return (202, pending)
            case "/login/activate":
                XCTAssertEqual(request.httpMethod, "POST")
                let input = try XCTUnwrap(try JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(Set(input.keys), ["pending_invite_ticket", "invite_code"])
                XCTAssertEqual(input["pending_invite_ticket"], "fixture")
                if input["invite_code"] == "BADCODE2" { return (400, MockProtocol.json(["error": "invalid_invite_code"])) }
                XCTAssertEqual(input["invite_code"], "DEMA234567")
                return (200, MockProtocol.json(["redirect_uri": gateway.redirect,
                    "response_parameters": ["state": authorization["state"]!, "code": "granted"]]))
            case "/oauth2/token":
                exchanges += 1
                let input = self.fields(String(decoding: body(request), as: UTF8.self))
                XCTAssertEqual(input["code"], "granted")
                XCTAssertEqual(PKCE(verifier: try XCTUnwrap(input["code_verifier"]), state: "", nonce: "").challenge, authorization["code_challenge"])
                return (200, MockProtocol.json(["access_token": "isolated", "expires_in": 3600]))
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case AppFixture.workspace:
                snapshots += 1
                return (200, MockProtocol.json(HostExample.first.merging(["nodes": [HostExample.phone(device)], "sessions": []]) { _, new in new }))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        XCTAssertTrue(app.acceptInvite(URL(string: "skiff://login?invite=bad%20code2")!))
        XCTAssertNil(app.registration)
        await app.sendCode(address)
        await app.login(identifier: address, code: "123456")
        let form = try XCTUnwrap(app.registration)
        XCTAssertEqual(form.code, "BADCODE2")
        XCTAssertEqual(app.challengeIdentifier, "")
        XCTAssertNil(try store.read())
        await app.activateInvite()
        XCTAssertEqual(form.failure, .invalidCode)
        XCTAssertEqual(form.code, "BADCODE2")
        XCTAssertNil(try store.read())
        XCTAssertEqual(exchanges, 0)
        XCTAssertEqual(snapshots, 0)
        form.code = " de ma23\n4567 "
        await app.activateInvite()
        XCTAssertNil(app.registration)
        XCTAssertEqual(verifications, 1)
        XCTAssertEqual(exchanges, 1)
        XCTAssertEqual(snapshots, 1)
        XCTAssertEqual(app.authScreenState, .signedIn)
        XCTAssertEqual(app.workspace.account?.user_id, "owner")
        XCTAssertFalse(app.acceptInvite(URL(string: "skiff://login?invite=other222")!))
    }

    func testCancelExpiredRateLimitAndModeChange() async throws {
        let app = try app()
        let pending = pending
        let phone = "+447700900123"
        XCTAssertFalse(app.acceptInvite(URL(string: "https://elsewhere.example.test/?invite=BADCODE2")!))
        XCTAssertFalse(app.acceptInvite(URL(string: "skiff://bot?invite=BADCODE2")!))
        XCTAssertFalse(app.acceptInvite(URL(string: "skiff://callback#pending_invite_ticket=untrusted")!))
        XCTAssertFalse(app.acceptInvite(URL(string: "skiff://login?invite=BADCODE2&invite=ABC23456")!))
        XCTAssertTrue(app.acceptInvite(URL(string: app.gateway.origin + "?invite=abc23456")!))
        XCTAssertTrue(app.acceptInvite(URL(string: app.gateway.origin + "/?invite=abc23456")!))
        var activations = 0
        MockProtocol.responseHeaders = ["Retry-After": "125"]
        MockProtocol.respond = { req in
            switch req.url?.path {
            case "/oauth2/authorize": return (200, MockProtocol.json(["login_challenge": "local"]))
            case "/login/codes": return (200, Data())
            case "/login": return (202, pending)
            case "/login/activate":
                activations += 1
                switch activations {
                case 1: return (429, Data())
                case 2: return (400, MockProtocol.json(["error": "invalid_invite_ticket"]))
                default: return (409, MockProtocol.json(["error": "registration_mode_changed"]))
                }
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        for (step, failure) in [nil, nil, InviteRegistration.Failure.expired, .changed].enumerated() {
            await app.sendCode(phone)
            await app.login(identifier: phone, code: "123456")
            let form = try XCTUnwrap(app.registration)
            XCTAssertEqual(form.code, step == 0 ? "ABC23456" : "")
            if step > 0 {
                form.code = "ABC23456"
                await app.activateInvite()
                XCTAssertEqual(form.failure, failure)
                if step == 1 { XCTAssertEqual(form.retryAt.timeIntervalSinceNow, 125, accuracy: 2) }
            }
            app.registration = nil
            await app.activateInvite()
            XCTAssertEqual(activations, step)
            XCTAssertNil(app.session)
            XCTAssertNil(app.error)
        }
    }

    func testRejectsStaleAndMalformedTickets() async throws {
        let app = try app()
        var reply = MockProtocol.json(["status": "invite_required", "pending_invite_ticket": " ", "expires_in": 600])
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/authorize": return (200, MockProtocol.json(["login_challenge": "local"]))
            case "/login/codes": return (200, Data())
            case "/login": return (202, reply)
            default: XCTFail("Invalid ticket sent"); return (500, Data())
            }
        }
        try await app.auth.sendCode(address)
        do {
            _ = try await app.auth.login(identifier: address, code: "123456")
            XCTFail("Accepted an invalid ticket")
        } catch { XCTAssertEqual(error as? SkiffError, .invalidResponse) }
        reply = pending
        try await app.auth.sendCode(address)
        let result = try await app.auth.login(identifier: address, code: "123456")
        guard case .invite(let ticket) = result else { return XCTFail("Missing ticket") }
        try await app.auth.sendCode(address)
        do {
            _ = try await app.auth.activate(ticket, code: "ABC23456")
            XCTFail("Accepted a stale ticket")
        } catch { XCTAssertEqual(error as? SkiffError, .noChallenge) }
    }

    func testNativeProviderTransactions() async throws {
        for provider in ["apple", "google"] {
            let store = EphemeralSessionStore()
            let app = try app(store)
            let gateway = app.gateway
            let path = "/oauth2/providers/" + provider + "/id-token"
            let pending = pending
            var authorization: [String: String] = [:]
            var registered = false
            MockProtocol.respond = { request in
                switch request.url?.path {
                case path + "/transactions":
                    authorization = self.fields(String(decoding: body(request), as: UTF8.self))
                    XCTAssertEqual(authorization["resource"], gateway.resource)
                    XCTAssertEqual(authorization["redirect_uri"], gateway.redirect)
                    XCTAssertNil(authorization["invite"])
                    return (201, MockProtocol.json(["transaction_id": "test", "nonce": "bound"]))
                case path:
                    let input = try JSONSerialization.jsonObject(with: body(request)) as? [String: String]
                    XCTAssertEqual(input, ["transaction_id": "test", "id_token": "from-system"])
                    if !registered { return (202, pending) }
                    fallthrough
                case "/login/activate":
                    registered = true
                    return (200, MockProtocol.json(["state": authorization["state"]!, "code": "approved", "redirect_uri": gateway.redirect]))
                case "/oauth2/token":
                    let input = self.fields(String(decoding: body(request), as: UTF8.self))
                    XCTAssertEqual(input["code"], "approved")
                    XCTAssertEqual(PKCE(verifier: try XCTUnwrap(input["code_verifier"]), state: "", nonce: "").challenge, authorization["code_challenge"])
                    return (200, MockProtocol.json(["access_token": "isolated"]))
                default: XCTFail("Unexpected request"); return (500, Data())
                }
            }
            let result = try await app.auth.login(provider: provider, identityToken: { nonce in
                XCTAssertEqual(nonce, "bound")
                return "from-system"
            })
            guard case .invite(let ticket) = result else { return XCTFail("Unverified sign-in") }
            XCTAssertNil(try store.read())
            let session = try await app.auth.activate(ticket, code: "ABC23456")
            XCTAssertEqual(try store.read(), session)
            try await app.auth.clear()
            let returning = try await app.auth.login(provider: provider, identityToken: { _ in "from-system" })
            guard case .signedIn(let direct) = returning else { return XCTFail("Existing user asked for an invitation") }
            XCTAssertEqual(try store.read(), direct)
        }
    }

    func testBrowserCallbackBindingAndProviders() async throws {
        let store = EphemeralSessionStore()
        let app = try app(store)
        let gateway = app.gateway
        var exchanges = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/login-options":
                return (200, MockProtocol.json(["login_options": [["provider_id": "external", "type": "google", "name": "Google"]]]))
            case "/oauth2/token":
                exchanges += 1
                return (200, MockProtocol.json(["access_token": "isolated"]))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let options = try await app.auth.loginOptions()
        XCTAssertEqual(options.map(\.provider_id), ["external"])
        for invalid in ["skiff://callback?state=foreign&code=other", "skiff://bot?state=STATE&code=other",
                        "skiff://callback?state=STATE&code=other&code=extra", "skiff://callback?state=STATE&code=other#ticket"] {
            do {
                _ = try await app.auth.login(provider: "external", invite: nil, browser: { url in
                    URL(string: invalid.replacingOccurrences(of: "STATE", with: self.fields(url.query!)["state"]!))!
                })
                XCTFail("Accepted an unaffiliated callback")
            } catch { XCTAssertEqual(error as? SkiffError, .invalidCallback) }
        }
        do {
            _ = try await app.auth.login(provider: "external", invite: nil, browser: { url in
                let state = try XCTUnwrap(self.fields(url.query!)["state"])
                return URL(string: "skiff://callback?state=\(state)&error=access_denied")!
            })
            XCTFail("Accepted a cancelled login")
        } catch is CancellationError {}
        XCTAssertEqual(exchanges, 0)
        let result = try await app.auth.login(provider: "external", invite: "ABC23456", browser: { url in
            XCTAssertEqual(url.path, "/oauth2/authorize")
            let input = self.fields(url.query!)
            XCTAssertEqual(input["redirect_uri"], gateway.redirect)
            XCTAssertEqual(input["identity_provider"], "external")
            XCTAssertEqual(input["invite"], "ABC23456")
            let state = try XCTUnwrap(input["state"])
            XCTAssertNotNil(state.range(of: #"^paico-ios\.[A-Za-z0-9_-]{32}$"#, options: .regularExpression))
            return URL(string: "skiff://callback?state=\(state)&code=authorized")!
        })
        guard case .signedIn(let session) = result else { return XCTFail("Lost external callback") }
        XCTAssertEqual(try store.read(), session)
        XCTAssertEqual(exchanges, 1)
    }

    private func personal(_ status: String?, enabled: Bool = true, used: Int = 0, quota: Int = 3, offset: Int = 0) -> Data {
        var reply: [String: Any] = ["registration_mode": enabled ? "invite_only" : "open", "enabled": enabled,
            "user_invite_quota": quota, "used_count": used, "remaining_uses": enabled ? max(0, quota - used) : 0,
            "total": used, "offset": offset, "limit": 5,
            "uses": (0..<used).dropFirst(offset).prefix(5).map {
                ["invited_user_id": $0 == 0 ? "person_7b302cecc4654177a93de" : "", "used_at": "2026-12-03T11:00:00Z"]
            }]
        if let status {
            var item: [String: Any] = ["status": status, "code_hint": "••••3456", "active": status == "active"]
            if status == "active" { item["code"] = "ABC23456" }
            reply["invite_code"] = item
        }
        return MockProtocol.json(reply)
    }

    func testPersonalIssueHistoryAndReadOnly() async throws {
        var reply = personal(nil, enabled: false, quota: 0)
        var writes = 0, offset = 0
        let model = AccountCenterModel { path, method, fields in
            XCTAssertEqual(path, "/api/me/invite-code?limit=5&offset=\(offset)")
            XCTAssertNil(fields)
            if method == "POST" { writes += 1 }
            return reply
        }
        try await model.loadInvites()
        XCTAssertNil(model.invites)
        reply = personal(nil)
        try await model.loadInvites()
        XCTAssertNotNil(model.invites)
        XCTAssertEqual(writes, 0)
        reply = personal("active")
        await model.claimInvite()
        XCTAssertEqual(writes, 1)
        let code = try XCTUnwrap(model.invites?.shareableCode)
        let app = try app()
        XCTAssertTrue(app.copyText(code))
        XCTAssertEqual(app.copyPasteboard.string, "ABC23456")
        XCTAssertTrue(app.copyText(app.gateway.inviteLink(code)))
        XCTAssertEqual(app.copyPasteboard.string, app.gateway.origin + "/?invite=ABC23456")
        for status in ["disabled", "revoked", "exhausted", "expired"] {
            reply = personal(status, enabled: status != "disabled", used: 2, quota: 1)
            try await model.loadInvites()
            XCTAssertNil(model.invites?.shareableCode)
            XCTAssertEqual(model.invites?.uses.count, 2)
            await model.claimInvite()
            XCTAssertEqual(writes, 1)
        }
        offset = 5
        reply = personal("disabled", enabled: false, used: 6, quota: 0, offset: offset)
        try await model.loadInvites(offset: offset)
        XCTAssertEqual(model.invites?.uses.count, 1)
        XCTAssertEqual(model.invites?.used_count, 6)
        model.accept(.init(id: "another", name: "", email_verified: false, phone_verified: false))
        XCTAssertNil(model.invites)
    }

    func testScreens() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pending = pending
        let person = personal("active", used: 2)
        let lock = NSLock()
        var inviteReads = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/login-options": return (200, MockProtocol.json(["login_options": [["provider_id": "self", "type": "self", "name": "Local"]]]))
            case "/oauth2/authorize": return (200, MockProtocol.json(["login_challenge": "local"]))
            case "/login/codes": return (200, Data())
            case "/login": return (202, pending)
            case "/login/activate": return (400, MockProtocol.json(["error": "invalid_invite_code"]))
            case "/identity-api/oauth2/token": return (200, MockProtocol.json(["access_token": "account"]))
            case "/identity-api/api/me":
                return (200, MockProtocol.json(["id": "test", "name": "林青", "email": "new@example.test",
                                                "email_verified": true, "phone_verified": false]))
            case "/identity-api/api/me/personal-access-tokens": return (200, MockProtocol.json(["personal_access_tokens": []]))
            case "/identity-api/api/me/invite-code":
                XCTAssertEqual(request.httpMethod, "GET")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer account")
                lock.withLock { inviteReads += 1 }
                return (200, person)
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        for dark in [false, true] {
            let store = EphemeralSessionStore()
            let app = try app(store)
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            func display<V: View>(_ view: V) {
                window.rootViewController = UIHostingController(rootView: view.environmentObject(app)
                    .environmentObject(app.preferences).environment(\.locale, app.preferences.locale).environment(\.scenePhase, .active))
                window.makeKeyAndVisible()
            }
            func capture(_ step: String) async throws {
                try await Task.sleep(for: .milliseconds(50))
                window.layoutIfNeeded()
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
                }
                let attachment = XCTAttachment(image: image, quality: .original)
                attachment.name = "invite-" + step + (dark ? "-dark" : "-light")
                attachment.lifetime = .keepAlways
                add(attachment)
            }
            display(LoginView(initialAddress: address))
            XCTAssertTrue(app.acceptInvite(URL(string: "skiff://login?invite=badcode2")!))
            XCTAssertNil(app.registration)
            try await capture("login")
            await app.sendCode(address)
            await app.login(identifier: address, code: "123456")
            let form = try XCTUnwrap(app.registration)
            for _ in 0..<100 where window.rootViewController?.presentedViewController?.viewIfLoaded?.window == nil {
                try await Task.sleep(for: .milliseconds(25))
            }
            let presented = try XCTUnwrap(window.rootViewController?.presentedViewController)
            for _ in 0..<50 where presented.transitionCoordinator != nil {
                try await Task.sleep(for: .milliseconds(30))
            }
            XCTAssertEqual(form.code, "BADCODE2")
            await app.activateInvite()
            XCTAssertEqual(form.failure, .invalidCode)
            try await capture("error")
            presented.dismiss(animated: false)
            app.registration = nil
            try store.write(.init(token: "isolated", email: address, expiresAt: .distantFuture, origin: Gateway.local,
                                  refreshToken: "refresh", clientID: app.gateway.clientID))
            app.session = try await app.auth.restore()
            XCTAssertNotNil(app.session)
            app.workspace.account = .init(subject: "fixture", user_id: "test", name: "林青", email: address)
            let before = lock.withLock { inviteReads }
            display(NavigationStack { AccountCenterView() })
            for _ in 0..<150 where lock.withLock({ inviteReads }) == before || app.identityProfile == nil {
                try await Task.sleep(for: .milliseconds(25))
            }
            XCTAssertGreaterThan(lock.withLock { inviteReads }, before)
            XCTAssertNotNil(app.identityProfile)
            try await capture("personal")
        }
    }
}
