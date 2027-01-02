import XCTest
import UserNotifications
import SwiftUI
import Combine
import CryptoKit
import ImageIO
import WebKit
@testable import PaiCo

final class AppUpdateTests: XCTestCase {
    private func update(_ link: String, channel: String = "beta", forced: Bool = false, notes: String = "Faster startup") throws -> AppUpdate {
        try JSONDecoder().decode(AppUpdate.self, from: Data("""
        {"has_update":true,"force_update":\(forced),"latest":{"platform":"ios","arch":"universal","release_id":"r12","version":"\(AppUpdate.version)","build_number":\(Int(AppUpdate.build)! + 1),
        "channel":"\(channel)","release_notes":"\(notes)","external_url":"\(link)"}}
        """.utf8))
    }

    func testUnconfiguredStoreLinksUseFixedDownload() throws {
        let gateway = try Gateway("https://gateway.example.org")
        XCTAssertEqual(gateway.downloadPage?.absoluteString, "https://gateway.example.org/download")
        for forced in [false, true] {
            for url in ["https://apps.apple.com/app/id1234567890", "https://testflight.apple.com/join/aB3dE6gH"] {
                let release = try XCTUnwrap(update(url, forced: forced).latest)
                XCTAssertNil(release.storeURL(info: [:]), url)
                // The forced page has its own fixed download link; the card must not add another.
                XCTAssertEqual(release.updateURL(gateway: gateway, required: forced, info: [:]),
                               forced ? nil : gateway.downloadPage, url)
            }
        }
    }

    func testOnlyStoreDetailsOrFixedDownload() throws {
        let gateway = try Gateway("https://gateway.example.org")
        let info = ["PaiCoAppStoreID": "1234567890", "PaiCoTestFlightInviteCode": "aB3dE6gH"]
        for forced in [false, true] {
            for valid in ["https://apps.apple.com/app/id1234567890", "https://apps.apple.com:443/cn/app/paico/id1234567890",
                          "https://apps.apple.com/cn/app/%E6%B4%BE/id1234567890", "https://testflight.apple.com/join/aB3dE6gH"] {
                let beta = valid.contains("testflight.")
                let release = try XCTUnwrap(update(valid, channel: beta ? "beta" : "stable", forced: forced).latest)
                XCTAssertNil(try update(valid, channel: beta ? "stable" : "beta").latest?.storeURL(info: info))
                XCTAssertEqual(release.updateURL(gateway: gateway, required: forced, info: info)?.absoluteString, valid)
            }
            for bad in ["", "https://other.example.org/update", "https://apps.apple.com.example.org/app/id1234567890",
                        "http://apps.apple.com/app/id1234567890", "https://user@apps.apple.com/app/id1234567890",
                        "https://apps.apple.com:8443/app/id1234567890", "https://apps.apple.com:99999999999999999999999/app/id1234567890",
                        "https://apps.apple.com/app/id1234567890%2F", "https://apps.apple.com/app/id0",
                        "https://apps.apple.com/app/idabc", "https://apps.apple.com/app/id1234567890?redirect=bad",
                        "https://apps.apple.com/app/id1234567891", "https://testflight.apple.com/join/aB3dE6gJ",
                        "https://testflight.apple.com/join/AB3dE6gH", "https://testflight.apple.com/join/bad",
                        "https://testflight.apple.com.example.org/join/aB3dE6gH",
                        "https://gateway.example.org/download", "https://gateway.example.org/download?next=bad"] {
                let release = try XCTUnwrap(update(bad, channel: bad.contains("testflight") ? "beta" : "stable", forced: forced).latest)
                XCTAssertNil(release.storeURL(info: info), bad)
                XCTAssertEqual(release.updateURL(gateway: gateway, required: forced, info: info),
                               forced ? nil : gateway.downloadPage, bad)
            }
        }
    }

    @MainActor func testUpdateNotifications() throws {
        let url = "https://apps.apple.com/app/id1234567890"
        let result = try update(url)
        XCTAssertEqual(result.latest?.title(chinese: true), "发现新版本 \(AppUpdate.version) (\(Int(AppUpdate.build)! + 1)) · Beta")
        let (p, state) = PaiCoApp.makeDependencies(storage: SkiffStorage(mode: .isolatedFresh))
        XCTAssertFalse(p.betaUpdates)
        state.changeBetaUpdates(true)
        XCTAssertTrue(Preferences(defaults: p.defaults).betaUpdates)
        state.appUpdate = result
        XCTAssertTrue(state.hasPendingNotifications)
        state.dismissUpdate()
        XCTAssertFalse(state.hasPendingNotifications)
        XCTAssertEqual(p.defaults.string(forKey: "dismissedUpdate"), "r12")
        XCTAssertTrue(result.valid(for: "beta"))
        XCTAssertFalse(result.valid(for: "stable"))
        state.changeBetaUpdates(false)
        XCTAssertNil(p.defaults.string(forKey: "dismissedUpdate"))
    }

    @MainActor func testUnauthenticatedReleaseCheckAndMissingService() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let gateway = try Gateway("https://gateway.example.org")
        let app = AppState(preferences: prefs, gateway: gateway, transport: MockProtocol.session(), storage: storage)
        app.changeBetaUpdates(true)
        let version = AppUpdate.version, build = AppUpdate.build
        XCTAssertNotNil(Int(build))
        var channels: [String] = []
        let lock = NSLock()
        MockProtocol.respond = { request in
            let channel = query(request.url?.query ?? "")["channel"] ?? ""
            lock.withLock { channels.append(channel) }
            XCTAssertEqual(request.url?.host, "gateway.example.org")
            XCTAssertEqual(request.url?.path, "/release/v1/public/apps/paico/check")
            XCTAssertFalse(request.httpShouldHandleCookies)
            XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
            XCTAssertEqual(query(request.url?.query ?? ""), ["platform":"ios", "arch":"universal", "channel":channel,
                                                            "current_version":version, "current_build":build])
            return (404, Data())
        }
        defer { MockProtocol.respond = nil }
        await app.checkUpdate()
        XCTAssertEqual(lock.withLock { channels.sorted() }, ["beta", "stable"])
        XCTAssertEqual(app.updateStatus, .failed)
        XCTAssertNil(app.appUpdate)
        XCTAssertNil(app.error)
        XCTAssertEqual(gateway.downloadPage?.absoluteString, "https://gateway.example.org/download")
        XCTAssertNil(try Gateway(Gateway.local).downloadPage)
        XCTAssertThrowsError(try Gateway("https://user@example.org"))
        MockProtocol.respond = { _ in (426, Data()) }
        _ = try? await app.auth.http.request("/identity-api/login")
        XCTAssertEqual(app.authScreenState, .updateRequired)
        MockProtocol.respond = { _ in (200, Data(#"{"has_update":false,"force_update":false}"#.utf8)) }
        await app.checkUpdate()
        XCTAssertEqual(app.authScreenState, .updateRequired)
    }

    @MainActor func testInvalidRechecksCannotUnlockForcedUpdate() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway("https://gateway.example.org"),
                           transport: MockProtocol.session(), storage: storage)
        defer { MockProtocol.respond = nil }
        for (channel, version) in [("stable", "9.0.0"), ("beta", "9.1.0"), ("stable", AppUpdate.version), ("stable", "0.1.0")] {
            MockProtocol.respond = { _ in (200, Data("""
            {"has_update":true,"force_update":true,"latest":{"platform":"ios","arch":"universal","channel":"\(channel)","release_id":"r","version":"\(version)","build_number":1}}
            """.utf8)) }
            await app.checkUpdate()
            XCTAssertEqual(app.authScreenState, .updateRequired)
            XCTAssertEqual(app.appUpdate?.latest?.version, "9.0.0")
        }
    }

    @MainActor func testForcedUpdateReplacesLoginAndWorkspace() async throws {
        let (prefs, app) = PaiCoApp.makeDependencies(storage: SkiffStorage(mode: .isolatedFresh))
        app.loading = false
        prefs.betaUpdates = true
        let forced = try update("https://example.org", forced: true)
        XCTAssertTrue(forced.newer())
        let stale = AppUpdate(has_update: true, force_update: true, latest: .init(platform: "ios", arch: "universal", release_id: "old", version: AppUpdate.version,
            build_number: Int(AppUpdate.build)!, channel: "beta", release_notes: nil, external_url: nil))
        XCTAssertFalse(stale.newer())
        app.appUpdate = forced
        app.dismissUpdate()
        XCTAssertEqual(app.authScreenState, .updateRequired)
        await app.startPreview()
        XCTAssertTrue(app.signedIn)
        XCTAssertEqual(app.authScreenState, .updateRequired)
    }

    @MainActor func testChannelSelectionAndManualRetry() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway("https://gateway.example.org"),
                           transport: MockProtocol.session(), storage: storage)
        defer { MockProtocol.respond = nil }
        app.changeBetaUpdates(true)
        let current = try XCTUnwrap(Int(AppUpdate.build))
        for (stable, beta, winner) in [(1, 2, "beta"), (2, 2, "stable"), (3, 1, "stable"), (0, 0, nil)] {
            MockProtocol.respond = { request in
                let channel = query(request.url?.query ?? "")["channel"]!
                let build = current + (channel == "stable" ? stable : beta)
                return (200, Data("""
                {"has_update":true,"force_update":false,"latest":{"platform":"ios","arch":"any","channel":"\(channel)",
                "release_id":"\(channel)","version":"\(AppUpdate.version)","build_number":\(build)}}
                """.utf8))
            }
            await app.checkUpdate()
            XCTAssertEqual(app.appUpdate?.latest?.channel, winner)
        }
        XCTAssertEqual(app.updateStatus, .current)
        for (platform, arch) in [("android","universal"), ("ios","x64")] {
            MockProtocol.respond = { request in
                let isBeta = query(request.url?.query ?? "")["channel"] == "beta"
                return (200, Data("""
                {"has_update":true,"force_update":false,"latest":{"platform":"\(isBeta ? platform : "ios")",
                "arch":"\(isBeta ? arch : "universal")","channel":"\(isBeta ? "beta" : "stable")","release_id":"r-\(platform)-\(arch)",
                "version":"\(isBeta ? "10.0.0" : "9.0.0")","build_number":1}}
                """.utf8))
            }
            await app.checkUpdate()
            XCTAssertEqual(app.appUpdate?.latest?.channel, "stable")
            XCTAssertEqual(app.updateStatus, .failed)
            app.dismissUpdate()
            await app.checkUpdate()
            XCTAssertNil(app.appUpdate)
            await app.checkUpdate(manual: true)
            XCTAssertEqual(app.appUpdate?.latest?.channel, "stable")
        }
        app.changeBetaUpdates(false)
        XCTAssertNil(app.appUpdate)
        await app.checkUpdate()
        XCTAssertEqual(app.updateStatus, .idle)
        XCTAssertEqual(app.appUpdate?.latest?.channel, "stable")
        app.changeBetaUpdates(true)
        MockProtocol.respond = { request in
            let beta = query(request.url?.query ?? "")["channel"] == "beta"
            return (200, Data("""
            {"has_update":true,"force_update":\(!beta),"latest":{"platform":"ios","arch":"universal",
            "channel":"\(beta ? "beta" : "stable")","release_id":"\(beta ? "b" : "s")",
            "version":"\(beta ? "10.0.0" : "9.0.0")","build_number":1}}
            """.utf8))
        }
        await app.checkUpdate()
        XCTAssertTrue(app.updateRequired)
        XCTAssertEqual(app.appUpdate?.latest?.channel, "beta")
    }

    @MainActor func testChannelReversalIgnoresLateResult() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway("https://gateway.example.org"),
                           transport: MockProtocol.session(), storage: storage)
        let held = expectation(description: "Old stable request")
        var resume: (() -> Void)?
        let lock = NSLock()
        defer { MockProtocol.respond = nil; MockProtocol.hold = nil }
        MockProtocol.hold = { _, deliver in
            lock.withLock { resume = deliver }
            held.fulfill()
            return true
        }
        let old = Task { await app.checkUpdate() }
        await fulfillment(of: [held], timeout: 3)
        XCTAssertEqual(app.updateStatus, .checking)
        await app.checkUpdate(manual: true)
        app.changeBetaUpdates(true)
        app.changeBetaUpdates(false)
        MockProtocol.hold = nil
        MockProtocol.respond = { _ in (200, Data(#"{"has_update":false,"force_update":false}"#.utf8)) }
        await app.checkUpdate()
        MockProtocol.respond = { _ in (426, Data()) }
        lock.withLock { resume?() }
        await old.value
        XCTAssertEqual(app.updateStatus, .current)
        XCTAssertFalse(app.updateRequired)
        await app.checkUpdate()
        XCTAssertTrue(app.updateRequired)
    }

    @MainActor func testUpdateSettings() async throws {
        let (p, state) = PaiCoApp.makeDependencies(storage: SkiffStorage(mode: .isolatedFresh))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        p.language = pad ? .en : .zh
        window.overrideUserInterfaceStyle = pad ? .dark : .light
        func capture<Content: View>(_ name: String, @ViewBuilder content: () -> Content) async throws {
            window.rootViewController = UIHostingController(rootView: NavigationStack { content() }
                .environmentObject(p).environmentObject(state).environment(\.locale, p.locale))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(300))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "updates-" + name
            shot.lifetime = .keepAlways
            add(shot)
        }
        try await capture("entry") {
            if pad { TabletSettingsView() } else { ProfileView(secondaryNavigation: true) }
        }
        state.updateStatus = .current
        try await capture("current") { UpdateSettingsView() }
        state.changeBetaUpdates(true)
        state.appUpdate = try update("https://apps.apple.com/app/id1234567890", channel: "stable")
        try await capture("stable") { UpdateSettingsView() }
        state.appUpdate = try update("https://testflight.apple.com/join/aB3dE6gH")
        window.overrideUserInterfaceStyle = pad ? .light : .dark
        p.language = pad ? .zh : .en
        try await capture("beta") { UpdateSettingsView().dynamicTypeSize(.xxxLarge) }
        state.changeBetaUpdates(false)
        state.updateStatus = .failed
        try await capture("failure") { UpdateSettingsView() }
        state.appUpdate = try update("")
        state.updateStatus = .idle
        p.betaUpdates = true
        try await capture("missing") { UpdateSettingsView() }
        state.appUpdate = try update("https://testflight.apple.com/join/aB3dE6gH", notes: String(repeating: "Faster startup. ", count: 40))
        try await capture("notes") { UpdateSettingsView() }
    }

    @MainActor func testUpdateViews() async throws {
        let (p, state) = PaiCoApp.makeDependencies(storage: SkiffStorage(mode: .isolatedFresh))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        p.betaUpdates = true
        for (lang, forced) in [(Language.zh, false), (.en, false), (.zh, true), (.en, true)] {
            let url = lang == .zh ? "https://testflight.apple.com/join/aB3dE6gH" : "https://apps.apple.com/app/id1234567890"
            state.appUpdate = try update(url, channel: lang == .zh ? "beta" : "stable", forced: forced)
            p.language = lang
            window.overrideUserInterfaceStyle = lang == .zh ? .light : .dark
            let content = Group {
                if state.updateRequired { UpdateGateView() } else { LoginView() }
            }.environmentObject(p).environmentObject(state)
            window.rootViewController = UIHostingController(rootView: content)
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(250))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "updates-\(lang.rawValue)-\(forced)"
            shot.lifetime = .keepAlways
            add(shot)
        }
    }
}

final class ChatCardSummaryTests: XCTestCase {
    @MainActor func testReferenceReceipts() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let raw = "### Release\n[file](file:///fixture)\n" + String(repeating: "| cell |\n", count: 80)
        var device = HandoffCard(id: "device", kind: "receipt", task_code: "T-136", task_id: "task",
                                 created_at: "", created_seq: 2, from_name: "MacBook Pro", to_name: "艾拉",
                                 from_kind: "device", to_kind: "pai", status: "running", outcome: "done",
                                 reply_to_message_id: "source", description: raw, result_summary: raw, need_callback: false)
        XCTAssertTrue(device.isReference)
        device.receipt_source = "reply"
        device.from_bot_id = "editor"
        XCTAssertTrue(device.incoming("editor"))
        device.title = "桌面版预览"
        XCTAssertEqual(device.line(name: "MacBook Pro", chinese: true).label, "来自 MacBook Pro · 桌面版预览")
        var failed = device
        failed.status = "failed"
        failed.outcome = "failed"
        failed.reason = "! 未能完成 · 检查执行工具状态和任务要求"
        XCTAssertEqual(failed.line(name: "MacBook Pro", chinese: true).label, device.line(name: "MacBook Pro", chinese: true).label)
        var feedback = failed
        feedback.id = "feedback"
        feedback.receipt_source = "dispatch"
        feedback.title = "回执整理"
        feedback.description = "设备已返回结果，整理回执超时。"
        XCTAssertEqual(feedback.line(name: "MacBook Pro", chinese: true).label, "来自 调度系统 · MacBook Pro · 回执整理")
        XCTAssertEqual([failed, feedback].map(\.referenceBody), [raw, feedback.description])
        var peer = device
        peer.from_kind = "pai"
        peer.from_name = "橙子"
        peer.outcome = "failed"
        XCTAssertTrue(peer.isReference)
        peer.from_bot_id = "artist"
        peer.to_bot_id = "editor"
        peer.peer = .init(session_id: "private", message_id: "row")
        peer.elapsed_ms = 65_100
        let decoded = try JSONDecoder().decode(HandoffCard.self, from: JSONEncoder().encode(peer))
        XCTAssertEqual(decoded.peer?.message_id, "row")
        XCTAssertEqual(decoded.elapsed_ms, 65_100)
        XCTAssertEqual(decoded.line(name: "Ella", incoming: decoded.incoming("artist"), chinese: false).label, "To Ella · 桌面版预览")
        XCTAssertEqual(peer.line(name: "Orange", chinese: false).label, "From Orange · 桌面版预览")
        var queued = peer
        queued.kind = "request"
        queued.status = "pending"
        queued.description = "请核对 token=QA1063CANARY 完成情况。"
        XCTAssertTrue(queued.incoming("editor"))
        XCTAssertFalse(queued.incoming("artist"))
        XCTAssertEqual(queued.line(name: "橙子", chinese: true).label, "发给 橙子 · 桌面版预览")
        XCTAssertEqual(queued.line(name: "橙子", incoming: true, chinese: true).label, "来自 橙子 · 桌面版预览")
        XCTAssertEqual(NativeMarkdown.summary("排队中 · [资料](file:///fixture)"), "排队中 · 资料")
        var stopped = device
        stopped.kind = "request"
        stopped.from_kind = "pai"
        stopped.to_kind = "device"
        stopped.status = "canceled"
        stopped.need_callback = true
        stopped.outcome = nil
        XCTAssertTrue(stopped.isReference)
        XCTAssertEqual(stopped.line(name: "Mac", chinese: false).label, "To Mac · 桌面版预览")
        var owner = device
        owner.from_kind = "owner"
        XCTAssertFalse(owner.isReference)
        device.model = "gpt-6.3-astra"
        device.thinking = "max"
        XCTAssertEqual(device.executionLabel(chinese: true), "gpt-6.3-astra · 最大")
        XCTAssertEqual(device.executionLabel(chinese: false), "gpt-6.3-astra · Max")
        XCTAssertNil(peer.executionLabel(chinese: true))
        for language in [Language.zh, .en] {
            prefs.language = language
            peer.reason = prefs.text("没有访问权限", "Permission denied")
            device.to_name = prefs.text("艾拉", "Ella")
            peer.to_name = device.to_name
            peer.from_name = prefs.text("橙子", "Orange")
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                let content = VStack(spacing: 16) {
                    HandoffRow(card: device, jump: { _ in })
                    HandoffRow(card: peer, jump: { _ in })
                    HandoffRow(card: feedback, jump: { _ in })
                }.padding(.leading, 48).padding(.trailing, 20).frame(maxWidth: 740)
                    .environmentObject(prefs).environmentObject(app)
                window.rootViewController = UIHostingController(rootView: content)
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(250))
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
                }
                let shot = XCTAttachment(image: image)
                shot.name = "receipt-\(language.rawValue)-\(style == .dark ? "dark" : "light")"
                shot.lifetime = .keepAlways
                add(shot)
            }
        }
    }

    func testHardwareComposerKeys() {
        for flags: UIKeyModifierFlags in [[], .command, .alternate, .control, .shift] {
            XCTAssertNil(ComposerKey.resolve("\r", flags: flags, composing: true, canQueue: true))
            XCTAssertEqual(ComposerKey.resolve("\r", flags: flags, composing: false, canQueue: false), flags.isEmpty ? .send : .newline)
            XCTAssertEqual(ComposerKey.resolve("\r", flags: flags, composing: false, canQueue: true), flags.isEmpty ? .send : (flags == .command || flags == .alternate ? .queue : .newline))
        }
        XCTAssertNil(ComposerKey.resolve("\t", flags: [], composing: true, canQueue: true))
        XCTAssertNil(ComposerKey.resolve("\t", flags: [], composing: false, canQueue: false))
        XCTAssertEqual(ComposerKey.resolve("\t", flags: [], composing: false, canQueue: true), .queue)
    }
    func testActivityTablesAndBareFileLinks() {
        let source = "### 交接\n- **检查** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\nfile:///fixture"
        XCTAssertEqual(NativeMarkdown.summary(source), "交接 检查 文档 平台 状态 桌面 通过")
    }

    func testCompactReceiptAndPlainPaths() {
        let receipt = #"已在 `/tmp/workspace` 创建 [paico-mac-agy-check.md](file:///tmp/workspace/paico-mac-agy-check.md)。实际读回与校验结果如下： - **读回内容**： `PaiCo Mac 530\n` - **字节数**： 14 字节"#
        XCTAssertEqual(NativeMarkdown.summary(receipt), #"已在 /tmp/workspace 创建 paico-mac-agy-check.md。实际读回与校验结果如下： 读回内容： PaiCo Mac 530\n 字节数： 14 字节"#)
        let plain = "my_var_name /tmp/paico-mac-agy-check.md 10 - 2"
        XCTAssertEqual(NativeMarkdown.summary(plain), plain)
    }

    func testMarkdownBlocksLabelsAndLiteralCode() {
        let source = """
        # 结果
        > **粗体** __强调__ *斜体* _文本_ ~~旧版~~

        - [x] ![截图](https://example.test/s.png) ![](http://example.test/empty.png)
        * [文档](http://example.test/docs)
        + `my_var_name`
        1. 完成

        ```sh
        echo **literal**
        ```
        """
        XCTAssertEqual(NativeMarkdown.summary(source), "结果 粗体 强调 斜体 文本 旧版 截图 文档 my_var_name 完成 echo **literal**")
        XCTAssertEqual(NativeMarkdown.summary("运行 ```sh echo **literal** ``` 结束"), "运行 echo **literal** 结束")
        XCTAssertEqual(NativeMarkdown.summary("`flags - **literal**: x`  10 - 2"), "flags - **literal**: x 10 - 2")
    }

    @MainActor func testLocalizedChatCardStatuses() {
        let suite = "chat-card-summary." + UUID().uuidString
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }
        let prefs = Preferences(defaults: defaults)
        prefs.language = .zh
        XCTAssertEqual(["queued", "running", "waiting_user", "succeeded", "completed", "failed", "canceled", "cancelled", "future_status"].map(prefs.status),
                       ["排队中", "执行中", "待你处理", "已完成", "已完成", "失败", "已取消", "已取消", "未知状态"])
        prefs.language = .en
        XCTAssertEqual(prefs.status("future_status"), "Unknown status")
    }
}

final class ChatDeviceFilesTests: XCTestCase {
    @MainActor func testComputerEligibility() throws {
        let nodes = Workspace.preview(chinese: false).nodes
        XCTAssertFalse(nodes.contains(where: \.isCloud))
        XCTAssertEqual(Set(nodes.filter(\.isUploadComputer).map(\.id)), ["preview-mac", "preview-server"])
    }

    @MainActor func testStrictReceiptsWindowsAndHistoricalDeviceNames() throws {
        let sid = "0123456789abcdef0123456789abcdef"
        var file = DeviceFileRef(node_id: "cloud", device_name: "Studio", name: "Notes (1).txt",
                                 path: "/uploads/\(sid)/Notes (1).txt", size_bytes: 12, is_directory: false)
        XCTAssertEqual(file.displayDevice(chinese: true), "Studio")
        file.device_name = ""
        XCTAssertEqual(file.displayDevice(chinese: true), AppFixture.cloud.zh)
        XCTAssertEqual(file.displayDevice(chinese: false), AppFixture.cloud.en)
        var peer = FileTransfer(id: "peer", target_node_id: "desk", file_size: 12, status: "completed", saved_path: #"C:\Downloads\Notes (1).txt"#)
        let received = try DeviceFileRef.received(peer, nodeID: "desk", deviceName: "Studio", size: 12)
        XCTAssertEqual(received.path, peer.saved_path)
        XCTAssertEqual(received.name, "Notes (1).txt")
        XCTAssertEqual(received.fields["node_id"] as? String, "desk")
        XCTAssertThrowsError(try DeviceFileRef.received(peer, nodeID: "different", deviceName: "Studio", size: 12))
        peer.saved_path = "Downloads/relative.txt"
        XCTAssertThrowsError(try DeviceFileRef.received(peer, nodeID: "desk", deviceName: "Studio", size: 12))
    }

    @MainActor func testChatTransferTerminalSnapshotResumesOnceAndRemovesOnlyStagedFile() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let controller = DeviceTransferController(storage: storage)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let auth = AuthService(gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                               store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let target = try XCTUnwrap(Workspace.preview(chinese: false).nodes.first(where: \.isUploadComputer))
        let file = storage.temporaryDirectory.appendingPathComponent("send.txt")
        let disk = TransferDisk(scope: "phone", documents: storage.documentsDirectory, cache: storage.temporaryDirectory)
        controller.configure(api: DeviceAPI(repository: Repository(auth: auth)), nodeID: "phone", preview: false)
        controller.defaults.set(["stun:localhost"], forKey: "transfer.stun")
        defer {
            controller.reset()
            controller.defaults.removeObject(forKey: "transfer.stun")
            try? FileManager.default.removeItem(at: file)
            MockProtocol.respond = nil
        }
        try disk.prepare()
        try Data("data".utf8).write(to: file)
        let row = FileTransfer(id: "upload", source_node_id: "phone", target_node_id: target.id,
                               file_name: "send.txt", file_size: 4, sha256: try TransferDisk.metadata(file).1)
        var receipt = row
        receipt.status = "completed"
        receipt.saved_path = "/Downloads/send.txt"
        MockProtocol.respond = { request in
            switch (request.httpMethod, request.url?.path) {
            case ("POST", "/api/v1/transfers"): return (201, try JSONEncoder().encode(row))
            case ("GET", "/api/v1/transfers"): return (200, try JSONEncoder().encode([receipt, receipt]))
            case ("GET", "/api/v1/transfers/upload"): return (200, try JSONEncoder().encode(receipt))
            case (_, "/api/v1/transfers/upload/signals"): return (200, MockProtocol.json([]))
            default: XCTFail("Unexpected transfer request"); return (500, Data())
            }
        }
        XCTAssertTrue(controller.handleSocket(MockProtocol.json(["type": "registered", "connection_id": "fixture",
                                                                  "node_id": "phone", "user_id": ""])))
        let send = Task { try await controller.sendChatFile(file, filename: row.file_name, target: target, botID: "bot", sessionID: "chat") }
        defer { send.cancel() }
        for _ in 0..<100 where controller.records.isEmpty { try await Task.sleep(for: .milliseconds(20)) }
        XCTAssertEqual(controller.records.first?.id, row.id)
        await controller.refresh()
        controller.cancel(row.id)
        await controller.refresh()
        let result = try await send.value
        XCTAssertEqual(result.path, receipt.saved_path)
        XCTAssertTrue(controller.records.isEmpty && controller.failures.isEmpty)
        XCTAssertNil(controller.toast)
        XCTAssertTrue(try FileManager.default.contentsOfDirectory(atPath: disk.root.path).isEmpty)
        XCTAssertEqual(try Data(contentsOf: file), Data("data".utf8))
    }

    func testGatewayAttachmentHostAndMultipartStatus() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture,
                              origin: gateway.origin, refreshToken: "refresh", clientID: gateway.clientID)
        let sid = "0123456789abcdef0123456789abcdef", bytes = Data("fixture".utf8)
        var status = 201
        defer { MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            switch request.url?.path {
            case "/api/v1/attachments":
                XCTAssertEqual(request.httpMethod, "POST")
                let multipart = String(decoding: body(request), as: UTF8.self)
                for part in [#"name="file""#, #"filename="Brief.txt""#, #"name="session_id""#, sid, #"name="bot_id""#, #"name="target_node_id""#, "desk", "fixture"] {
                    XCTAssertTrue(multipart.contains(part))
                }
                if status != 201 { return (status, MockProtocol.json(["code": "CLOUD_STORAGE_QUOTA_EXCEEDED"])) }
                return (201, try JSONEncoder().encode(Attachment(id: "one", filename: "Brief.txt", mime_type: "text/plain",
                    size_bytes: Int64(bytes.count), kind: "file", content_url: "/api/v1/attachments/one/content")))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let repo = Repository(auth: auth)
        let ref = try await repo.uploadAttachment(data: bytes, filename: "Brief.txt", mime: "text/plain", botID: "bot", sessionID: sid, hostID: "desk", clientUploadID: "one")
        XCTAssertEqual(ref.filename, "Brief.txt")
        status = 413
        do {
            _ = try await repo.uploadAttachment(data: bytes, filename: "Brief.txt", mime: "text/plain", botID: "bot", sessionID: sid, hostID: "desk", clientUploadID: "two")
            XCTFail("Expected a typed quota error")
        } catch { XCTAssertEqual(error as? SkiffError, .http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED")) }
    }

    @MainActor func testPreviewFrozenTargetNoFallbackCollisionsAndLocalFilesOnly() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.secretary)
        let sid = try XCTUnwrap(app.newChat(bot.id))
        try FileManager.default.createDirectory(at: storage.temporaryDirectory, withIntermediateDirectories: true)
        let file = storage.temporaryDirectory.appendingPathComponent("Brief.txt")
        try Data("fixture".utf8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        let idx = try XCTUnwrap(app.workspace.bots.firstIndex { $0.id == bot.id })
        for id in ["missing", "preview-server"] {
            app.workspace.bots[idx].host_node_id = id
            let picked = try XCTUnwrap(app.captureUpload(botID: bot.id, sessionID: sid))
            await app.uploadPickedFiles([file], picked: picked)
            XCTAssertTrue(app.drafts(for: sid).isEmpty)
            XCTAssertNotNil(app.fileUploadError(sid))
            XCTAssertNil(app.newChatDraft(for: sid)?.shell)
        }
        app.workspace.bots[idx].host_node_id = "preview-mac"
        let online = try XCTUnwrap(app.captureUpload(botID: bot.id, sessionID: sid))
        await app.uploadPickedFiles([file, file, file], picked: online)
        XCTAssertEqual(app.drafts(for: sid).compactMap(\.deviceFile).map(\.name), ["Brief.txt", "Brief (1).txt", "Brief (2).txt"])
        XCTAssertNotNil(app.newChatDraft(for: sid)?.shell)
        XCTAssertEqual(app.drafts(for: sid).last?.deviceFile?.path, "/Downloads/Brief (2).txt")
        XCTAssertTrue(app.drafts(for: sid).allSatisfy { $0.deviceFile?.node_id == "preview-mac" })

        let sent = await app.send(bot: bot, conversation: sid, message: "", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        XCTAssertTrue(app.drafts(for: sid).isEmpty)
        let message = try XCTUnwrap(app.chatConversation(sid)?.messages.first { $0.user })
        XCTAssertEqual(message.local_files?.count, 3)
        XCTAssertEqual(message.local_files?.last?.node_id, "preview-mac")
    }
}

final class DevicePreferencesTests: XCTestCase {
    @MainActor func testPhysicalNativeModelClearsOldStrength() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        for engine in [DeviceEngine.copilot, .cursor, .kimi] {
            let enabled = await app.setAgentEnabled(nodeID: "preview-mac", engine: engine.rawValue, enabled: true)
            XCTAssertTrue(enabled)
            let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
            var agent = try XCTUnwrap(node.externalAgent(engine.rawValue))
            agent.model = engine == .kimi ? "default" : "auto"
            agent.thinking = "high"
            let stale = await app.saveAgent(nodeID: node.id, agent: agent)
            XCTAssertFalse(stale)
            let model = try XCTUnwrap(node.probe(engine.rawValue)?.models?.first { $0.id == agent.model })
            agent.thinking = model.resolvedThinking(agent.thinking)
            XCTAssertEqual(agent.thinking, "")
            let saved = await app.saveAgent(nodeID: node.id, agent: agent)
            XCTAssertTrue(saved)
            let result = app.workspace.nodes.first { $0.id == node.id }?.externalAgent(engine.rawValue)
            XCTAssertEqual(result?.thinking, "")
            XCTAssertEqual(result?.model, agent.model)
        }
    }

    func testCloudNodeDecodesLegacyExecutionSelection() throws {
        let data = Data("""
        {
          "node_id":"cloud", "name":"派派引擎", "online":true, "engines":["codex"],
          "default_worker_engine":"codex", "agent_probes":[],
          "agents":[{"id":"0123456789abcdef0123456789abcdef", "engine":"codex", "name":"Codex",
                     "model":"flagship", "thinking":"high", "ready":true, "enabled":true}]
        }
        """.utf8)
        let node = try JSONDecoder().decode(Node.self, from: data)
        let agent = try XCTUnwrap(node.visibleAgents.first)
        XCTAssertEqual(agent, NodeAgent(id: "0123456789abcdef0123456789abcdef", engine: "codex", name: "Codex",
                                        enabled: true, auth_status: "not_required", ready: true,
                                        model: "flagship", thinking: "high"))
    }

    func testNodeAgentDefaultsOnlyForMissingOrNullFields() throws {
        let decoder = JSONDecoder()
        let nulls = #"{"id":null,"engine":null,"name":null,"command":null,"enabled":null,"auth_status":null,"ready":null}"#
        for json in ["{}", nulls] {
            let agent = try decoder.decode(NodeAgent.self, from: Data(json.utf8))
            XCTAssertNotNil(UUID(uuidString: agent.id))
            XCTAssertEqual(agent, NodeAgent(id: agent.id))
        }
        let registered = NodeAgent(engine: "claude", name: "Claude Code", enabled: false,
                                   auth_status: "unauthenticated", reason: "offline")
        XCTAssertNil(registered.fields["command"])
        XCTAssertEqual(try decoder.decode(NodeAgent.self, from: JSONEncoder().encode(registered)), registered)
        XCTAssertThrowsError(try decoder.decode(NodeAgent.self, from: Data(#"{"ready":"true"}"#.utf8)))
    }

    @MainActor func test686CloudVisibilityAndPhysicalCommandBoundary() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        var cloud = Node(node_id: "managed", name: "Studio", online: true, engines: [], owned: true, kind: "cloud")
        let desktop = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
        app.workspace.nodes = [desktop]
        XCTAssertEqual(app.workspace.nodesByName(p), [desktop])
        cloud.device_type = "desktop"
        cloud.supports_terminal = true
        cloud.supports_file_transfer = true
        cloud.supports_remote_desktop = true
        cloud.node_update = desktop.node_update
        cloud.agent_probes = desktop.agent_probes
        app.workspace.nodes = [cloud]
        XCTAssertEqual(app.workspace.nodesByName(p), [cloud])
        XCTAssertFalse(cloud.canTerminal || cloud.canTransfer || cloud.canDesktop || cloud.isUploadComputer)
        XCTAssertFalse(cloud.supportsClientUpdate || cloud.canManageExternalAgents)
        XCTAssertTrue(cloud.managedCLIs.isEmpty)
        await app.checkClientUpdate(cloud)
        XCTAssertEqual(app.workspace.nodes, [cloud])
        cloud.online = false
        app.workspace.nodes = [desktop, cloud]
        XCTAssertEqual(app.workspace.nodesByName(p), [cloud, desktop])
        app.workspace.nodes[1].owned = false
        XCTAssertEqual(app.workspace.nodesByName(p), [desktop])
    }

    @MainActor func test686SystemZoneSync() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = MemoryStore()
        let gateway = try Gateway("https://fixture.example.invalid")
        store.session = .init(token: "fixture", email: "sample@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway,
                           store: store, transport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        app.workspace.account = .init(subject: "fixture", user_id: "owner")
        app.workspace.profile = .init(user_id: "owner", preferred_locale: "en-US", preferred_timezone: "UTC")
        var writes = 0
        defer { MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/me/profile")
            XCTAssertEqual(request.httpMethod, "PATCH")
            XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String:String], ["preferred_timezone":"Asia/Shanghai"])
            writes += 1
            return (200, MockProtocol.json(["user_id":"owner", "preferred_timezone":"Asia/Shanghai","preferred_locale":"en-US"]))
        }
        await app.syncSystemTimeZone("UTC")
        await app.syncSystemTimeZone("Bad/Zone")
        await app.syncSystemTimeZone("")
        XCTAssertEqual(writes, 0)
        let first = Task { await app.syncSystemTimeZone("Asia/Shanghai") }
        await app.syncSystemTimeZone("Asia/Shanghai")
        await first.value
        await app.syncSystemTimeZone("Asia/Shanghai")
        XCTAssertEqual(app.workspace.profile?.scheduleTimezone, "Asia/Shanghai")
        XCTAssertEqual(AppState.usageQuery(days: 1, zone: "Asia/Shanghai"), ["days":"1","tz":"Asia/Shanghai"])
        XCTAssertEqual(AppState.usageQuery(days: 1, zone: ""), ["days":"1"])
        var explicit = try XCTUnwrap(ScheduledTask.preview(chinese: false).first)
        explicit.timezone = "America/Los_Angeles"
        var fallback = explicit
        fallback.id = "missing"
        fallback.timezone = ""
        let snapshot = Repository.Snapshot(schedules: [explicit, fallback])
        XCTAssertEqual(snapshot.applying(to: app.workspace).schedules.map(\.timezone), ["America/Los_Angeles", "Asia/Shanghai"])
        app.workspace.account?.user_id = "other"
        await app.syncSystemTimeZone("UTC")
        XCTAssertEqual(writes, 1)
    }
}

private final class MemoryStore: SessionStore {
    var session: AuthSession?
    func read() throws -> AuthSession? { session }
    func write(_ value: AuthSession) throws { session = value }
    func clear() throws { session = nil }
}


// Automation inspects a stable, invisible accessibility marker before entering
// the post-login flow. Only a blank isolated session may trigger sign-in/setup.
enum AuthAcceptance {
    @MainActor static func detectAuthState(in app: XCUIApplication) -> AuthScreenState? {
        AuthScreenState.detectAuthState { identifier in
            app.descendants(matching: .any).matching(identifier: identifier).firstMatch.exists
        }
    }

    @MainActor static func preparePostLogin(in app: XCUIApplication, isolatedSignIn: () throws -> Void) throws {
        guard SkiffStorage.mode(environment: app.launchEnvironment, arguments: app.launchArguments) != .production else {
            throw SkiffError.invalidInput
        }
        let signedIn = app.descendants(matching: .any).matching(identifier: AuthScreenState.signedIn.isolatedAccessibilityIdentifier).firstMatch
        let signedOut = app.descendants(matching: .any).matching(identifier: AuthScreenState.signedOut.isolatedAccessibilityIdentifier).firstMatch
        if detectAuthState(in: app) == nil || detectAuthState(in: app) == .loading {
            if !signedIn.waitForExistence(timeout: 8) { _ = signedOut.waitForExistence(timeout: 8) }
        }
        switch detectAuthState(in: app) {
        case .signedIn where signedIn.exists: return
        case .signedOut where signedOut.exists:
            try isolatedSignIn()
            guard signedIn.waitForExistence(timeout: 8) else { throw SkiffError.expired }
        default: throw SkiffError.invalidResponse
        }
    }

    @MainActor static func preparePostLogin(_ app: AppState, isolatedSignIn: () async throws -> Void) async throws {
        guard app.storage.isIsolated else { throw SkiffError.invalidInput }
        if app.authScreenState == .loading { await app.restore() }
        let detected = AuthScreenState.detectAuthState { $0 == app.authScreenState.identifier(isIsolated: app.storage.isIsolated) }
        switch detected {
        case .signedIn: return
        case .signedOut:
            try await isolatedSignIn()
            guard app.signedIn else { throw SkiffError.expired }
        default: throw SkiffError.invalidResponse
        }
    }
    @MainActor static func preparePreview(_ app: AppState) async throws {
        try await preparePostLogin(app) { await app.startPreview() }
    }
}
private actor AvatarFetchProbe {
    private(set) var requests = 0
    func fetch(_ repository: Repository, fileID: String, filename: String) async throws -> Data {
        requests += 1
        return try await repository.avatarBytes(fileID: fileID, filename: filename)
    }
}
@MainActor
private final class WorkbenchSizeFixture: ObservableObject {
    @Published var size: UserInterfaceSizeClass = .regular
}
private struct WorkbenchSizeHost: View {
    @ObservedObject var fixture: WorkbenchSizeFixture
    var body: some View {
        Workbench(initialArea: .skills).environment(\.horizontalSizeClass, fixture.size)
    }
}
private struct NativeSheetSnapshotHost<Content: View, Sheet: View>: View {
    let content: Content
    let sheet: Sheet
    @State private var presented = false
    var body: some View {
        content.sheet(isPresented: $presented) { sheet }
            .task {
                do { try await Task.sleep(for: .milliseconds(100)); presented = true } catch {}
            }
    }
}
final class MockProtocol: URLProtocol {
    static var respond: ((URLRequest) throws -> (Int, Data))?
    static var responseHeaders: [String: String] = [:]
    static var hold: ((String, @escaping () -> Void) -> Bool)?
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        if Self.hold?(request.url?.path ?? "", { self.deliver() }) == true { return }
        deliver()
    }
    private func deliver() {
        do {
            // A background request may arrive after the fixture has been torn down.
            guard let respond = Self.respond else { throw URLError(.cancelled) }
            let (status, data) = try respond(request)
            let type = request.url?.path == "/notifications/stream" ? "text/event-stream; charset=utf-8" : "application/json"
            let headers = ["Content-Type": type].merging(Self.responseHeaders) { _, value in value }
            let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers)!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch { client?.urlProtocol(self, didFailWithError: error) }
    }
    override func stopLoading() {}
    static func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockProtocol.self]
        return URLSession(configuration: config)
    }
    static func json(_ value: Any) -> Data { try! JSONSerialization.data(withJSONObject: value) }
}
private func query(_ value: String) -> [String: String] {
    var c = URLComponents(); c.percentEncodedQuery = value
    return Dictionary(uniqueKeysWithValues: (c.queryItems ?? []).map { ($0.name, $0.value ?? "") })
}
func body(_ request: URLRequest) -> Data {
    if let data = request.httpBody { return data }
    guard let stream = request.httpBodyStream else { return Data() }
    stream.open(); defer { stream.close() }
    var buffer = [UInt8](repeating: 0, count: 4096)
    var data = Data()
    while stream.hasBytesAvailable {
        let count = stream.read(&buffer, maxLength: buffer.count)
        if count <= 0 { break }
        data.append(contentsOf: buffer.prefix(count))
    }
    return data
}

/*
在 apps/mobile/ios 按一条方法运行。只用现有且空闲的模拟器，iPhone 与 iPad 串行。
CASE=PaiCoUITests/PaiCoUITests/testReplyDraftLight
# 可选 PaiCoUITests/PaiCoUITests/testReplyDraftDark 或 PaiCoTests/ChatReplyTests/testRetryAndAdmission
RUN=$(python3 ../../../tests/run.py --start) || exit 1
xcrun simctl list devices available | grep -F "(${UDID:?}) (Shutdown)" || exit 1
trap 'xcrun simctl shutdown "$UDID"' EXIT
xcodebuild test -project PaiCo.xcodeproj -scheme PaiCo -destination "id=$UDID" \
 -derivedDataPath "$RUN/dd" -resultBundlePath "$RUN/result.xcresult" \
 -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1 \
 SKIFF_BUNDLE_ID=com.paico.replyuitest SKIFF_GATEWAY_ORIGIN=https://example.invalid \
 "-only-testing:$CASE" > "$RUN/log" 2>&1
xcrun simctl shutdown "$UDID"
trap - EXIT
xcrun xcresulttool export attachments --path "$RUN/result.xcresult" --output-path "$RUN/shots"
核对 log 中命中一条、跳过零条。UI 是隔离预览，以下请求断言用本机 URLProtocol，不代表后端联调。
*/
@MainActor
final class ChatReplyTests: XCTestCase {
    private let bot = Bot(id: HostExample.bot, name: "Pai")

    override func tearDown() {
        MockProtocol.respond = nil
        super.tearDown()
    }

    private func fixture(_ kind: String = "question", card: String = "item-decision", version: Int? = 7) async throws -> AppState {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let gateway = try Gateway("https://fixture.invalid")
        try store.write(.init(token: "synthetic", email: "", expiresAt: .distantFuture, origin: gateway.origin))
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                             transport: MockProtocol.session(), storage: storage)
        await state.setSceneActive(false)
        state.session = try await state.auth.restore()
        let login = try XCTUnwrap(state.session)
        let account = Account(subject: "test", user_id: "test")
        state.workspace.account = account
        let hosts = try XCTUnwrap(state.hosts)
        let owner = HostWorkspace.AccountScope(origin: login.origin, userID: account.user_id, authEpoch: UUID())
        hosts.reset(owner)
        XCTAssertTrue(hosts.receive(.ready, from: owner))
        try await hosts.refresh { _ in MockProtocol.json(HostExample.chat("phone")) }
        XCTAssertTrue(hosts.canChat(bot.id))
        state.workspace.cursor = hosts.cursor
        state.workspace.bots = [bot]
        var row = Conversation(id: "s", botID: bot.id, needsYou: true)
        var m = ChatMessage(id: "q", user: false, content: "When?")
        m.question_card = .init(kind: card, title: "", name: "", description: "", fields: [])
        m.question_card?.version = version
        m.reply_kind = kind
        row.messages = [m]
        state.conversations = [row, .init(id: "other", botID: bot.id)]
        state.workspace.sessions = state.conversations
        state.restoreDraftsIfNeeded()
        state.selectReply(m.replyTarget, in: row.id)
        state.setDraftText("Noon", sessionID: row.id)
        return state
    }

    private func begin(_ state: AppState) -> AppState.LocalSend? {
        state.beginSend(bot: bot, conversation: "s", message: "Noon", dispatch: false, agent: nil, interrupt: true)
    }

    func test718CanvasRetryThroughChat() async throws {
        let state = try await fixture()
        state.selectReply(nil, in: "s")
        let host = FixtureCanvasHost(account: "test")
        state.canvasHost = host
        _ = try host.state.open(host.lease, rev: 0, editID: nil, state: host.initial)
        host.pending = {
            try host.state.report(host.lease, sequence: 1, visible: true, change: .user, state: Data(#"{"focus":"B"}"#.utf8))
        }
        let send = try XCTUnwrap(begin(state))
        var posts = [NSDictionary]()
        MockProtocol.respond = { request in
            guard request.url?.path.hasSuffix("/chat") == true else {
                return (200, MockProtocol.json(["items":[], "cursor":"c", "sessions":[]]))
            }
            let payload = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? NSDictionary)
            posts.append(payload)
            let edits = try XCTUnwrap(payload["canvas_states"] as? [[String: Any]])
            XCTAssertEqual(edits.first?["state"] as? [String:String], ["focus":"B"])
            var row: [String: Any] = ["id":"u", "role":"user", "client_message_id":send.id, "content":"Noon"]
            if posts.count == 2 {
                row["canvas_ack"] = [["message_id":"c", "version":2, "edit_id":try XCTUnwrap(edits.first?["edit_id"]), "state_rev":1]]
            }
            return (202, MockProtocol.json(["session_id":"s", "message":row]))
        }
        let first = await state.deliver(send)
        XCTAssertFalse(first)
        XCTAssertEqual(posts.count, 1)
        let edit = try XCTUnwrap(host.state.retry(send.id, in: send.scope).first)
        var projected = send.message
        projected.id = "u"
        projected.canvas_ack = [.init(message_id: edit.message_id, version: edit.version, edit_id: edit.edit_id, state_rev: 1)]
        state.conversations[0].messages.append(projected)
        state.observeAdmissions(state.conversations)
        XCTAssertEqual(state.outbox(for: state.conversations[0]).first?.failure, .unconfirmed)
        try host.state.report(host.lease, sequence: 2, visible: true, change: .user, state: Data(#"{"focus":"C"}"#.utf8))
        let second = await state.retrySend(send.id)
        XCTAssertTrue(second)
        XCTAssertEqual(posts.count, 2)
        XCTAssertEqual(posts.first, posts.last)
        XCTAssertTrue(state.localSends.isEmpty)
        XCTAssertEqual(try host.state.reserve("next", in: host.state.scope) {}.first?.state, Data(#"{"focus":"C"}"#.utf8))
    }

    func testReplyWithoutChatGrantKeepsDraft() async throws {
        let state = try await fixture()
        let hosts = try XCTUnwrap(state.hosts)
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page()) }
        XCTAssertNotNil(hosts.current?.bots[bot.id])
        XCTAssertFalse(hosts.canChat(bot.id))
        XCTAssertNil(begin(state))
        XCTAssertTrue(state.localSends.isEmpty)
        XCTAssertEqual(state.replyDrafts["s"]?.id, "q")
        XCTAssertEqual(state.draftText(for: "s"), "Noon")
    }

    func test710ChatDoesNotReplayOn401() async throws {
        let state = try await fixture()
        var paths = [String]()
        MockProtocol.respond = { request in
            paths.append(request.url?.path ?? "")
            return (401, Data())
        }
        do {
            try await state.repository.change("/api/v1/bots/\(HostExample.bot)/chat", "POST", ["client_message_id":"one"])
            XCTFail("expected authorization failure")
        } catch SkiffError.expired {}
        XCTAssertEqual(paths, ["/api/v1/bots/\(HostExample.bot)/chat"])
    }

    func test710KeyLookupAndLegacyPaging() async throws {
        for mode in ["exact", "legacy", "missing", "loop", "duplicate", "limit"] {
            let state = try await fixture()
            let send = try XCTUnwrap(begin(state))
            let row: [String: Any] = ["id":"u", "client_message_id":send.id, "role":"user", "content":"Noon", "quote":["message_id":"q"]]
            var posts = 0, pages = 0
            MockProtocol.respond = { request in
                let url = try XCTUnwrap(request.url)
                if url.path.hasSuffix("/chat") { posts += 1; return (502, Data()) }
                XCTAssertEqual(request.httpMethod, "GET")
                if url.path.hasSuffix("/delta") {
                    XCTAssertNotEqual(mode, "missing")
                    return (200, MockProtocol.json(["host_schema_version": 1, "cursor":"b","sessions":[]]))
                }
                XCTAssertEqual(url.path, "/api/v1/sessions/s/messages")
                pages += 1
                let cursor = mode == "limit" ? "page-\(pages - 1)" : "a+b"
                XCTAssertEqual(query(url.query ?? ""), pages == 1 ? ["client_message_id":send.id] : ["message_limit":"30", "before_cursor":cursor])
                if mode == "missing" { return (404, Data()) }
                if mode == "duplicate" { return (200, MockProtocol.json(["items":[row, row], "has_more":false])) }
                if mode == "exact" || (mode == "legacy" && pages == 2) {
                    return (200, MockProtocol.json(["items":[row], "has_more":false]))
                }
                let invalid = [["client_message_id":"other"],["session_id":"other"],["role":"assistant"]].map { row.merging($0) { _,new in new } }
                let next = mode == "limit" ? "page-\(pages)" : "a+b"
                return (200, MockProtocol.json(["items":invalid, "has_more":true, "next_before_cursor":next]))
            }
            let ok = await state.deliver(send)
            let hit = mode == "exact" || mode == "legacy"
            XCTAssertEqual(ok, hit)
            XCTAssertEqual(posts, 1)
            XCTAssertEqual(pages, mode == "limit" ? 3 : mode == "legacy" || mode == "loop" ? 2 : 1)
            XCTAssertEqual(state.localSends.isEmpty, hit)
            XCTAssertEqual(state.conversations[0].messages.filter { $0.id == "u" }.count, hit ? 1 : 0)
            if !hit { XCTAssertEqual(state.localSends.first?.failure, .unconfirmed) }
        }
    }

    func testRetryAndAdmission() async throws {
        let state = try await fixture()
        var keys = [String]()
        var reads = 0
        MockProtocol.respond = { request in
            if request.url?.path == "/api/v1/sessions/s/messages" {
                XCTAssertEqual(query(request.url?.query ?? "")["client_message_id"], keys.first)
                return (200, MockProtocol.json(["items":[], "has_more":false]))
            }
            if request.url?.path == AppFixture.workspace + "/delta" {
                reads += 1
                XCTAssertEqual(request.httpMethod, "GET")
                XCTAssertEqual(query(request.url?.query ?? "")["session_ids"], "s")
                XCTAssertTrue(request.url?.query?.contains("domains=tasks") == true)
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "b", "sessions": []]))
            }
            XCTAssertEqual(request.url?.path, "/api/v1/bots/\(HostExample.bot)/chat")
            let f = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
            let key = try XCTUnwrap(f["client_message_id"] as? String)
            keys.append(key)
            XCTAssertEqual(f["quoted_message_id"] as? String, "q")
            XCTAssertEqual(f["session_id"] as? String, "s")
            XCTAssertEqual(f["expected_version"] as? Int, 7)
            XCTAssertEqual(f["delivery"] as? String, "queue")
            for field in ["execute", "attachment_ids", "local_files", "reply_to_message_id"] { XCTAssertNil(f[field]) }
            if keys.count == 1 { throw URLError(.timedOut) }
            if keys.count == 2 { return (409, MockProtocol.json(["code":"PAI_HOST_OFFLINE", "error":"VERSION_CONFLICT"])) }
            let row: [String: Any] = ["id":"u", "client_message_id": key, "role":"user", "content":"Noon", "quote":["message_id":"q", "answered":true]]
            return (202, MockProtocol.json(["session_id":"s", "message_id":"u", "message":row]))
        }
        let initial = try XCTUnwrap(begin(state))
        XCTAssertTrue(state.sending("s"))
        XCTAssertNil(state.replyDrafts["s"])
        XCTAssertEqual(state.draftText(for: "s"), "")
        for _ in 0..<4 { XCTAssertNil(begin(state)) }
        let first = await state.deliver(initial)
        XCTAssertFalse(first)
        XCTAssertEqual(keys, [initial.id])
        XCTAssertEqual(reads, 1)
        XCTAssertEqual(state.draftText(for: "s"), "Noon")
        XCTAssertEqual(state.replyDrafts["s"], initial.reply)
        var row = state.conversations[0], wrong = initial.message
        wrong.quote = .init(message_id: "other")
        row.messages.append(wrong)
        state.observeAdmissions([row])
        XCTAssertEqual(state.localSends.count, 1)
        XCTAssertEqual(state.localSends.first?.failure, .unconfirmed)
        let offline = await state.retrySend(initial.id)
        XCTAssertFalse(offline)
        XCTAssertEqual(state.localSends.first?.failure, .hostOffline)
        XCTAssertEqual(state.replyDrafts["s"], initial.reply)
        let retried = await state.retrySend(initial.id)
        XCTAssertTrue(retried)
        XCTAssertEqual(keys, [initial.id, initial.id, initial.id])
        XCTAssertTrue(state.draftText(for: "s").isEmpty)
        XCTAssertNil(state.replyDrafts["s"])
        XCTAssertEqual(state.conversations[0].messages[0].card_status, "confirmed")
        XCTAssertEqual(state.conversations[0].messages.filter(\.user).count, 1)
        XCTAssertTrue(state.pendingTasks && state.pendingSessions.contains("s"))
    }

    func testVersionBoundaries() async throws {
        for version in [nil, 0, -1] as [Int?] {
            let state = try await fixture(version: version)
            XCTAssertNil(begin(state))
            XCTAssertTrue(state.pendingTasks && state.pendingSessions.contains("s"))
            XCTAssertEqual(state.draftText(for: "s"), "Noon")
        }
        let state = try await fixture()
        state.conversations[0].messages[0].question_card?.version = 8
        XCTAssertNil(begin(state))
        XCTAssertEqual(state.replyDrafts["s"]?.version, 7)
        for invalid in ["1.5", "\"1\""] {
            let data = Data("{\"kind\":\"item-decision\",\"version\":\(invalid)}".utf8)
            XCTAssertNil(try JSONDecoder().decode(QuestionCard.self, from: data).version)
        }
    }

    func testConflictAndVersionOmission() async throws {
        for (kind, card) in [("message","item-decision"), ("question","worker-decision")] {
            let state = try await fixture(kind, card: card)
            XCTAssertNil(state.beginSend(bot: bot, conversation: "s", message: "Noon", dispatch: true, agent: nil))
            var posts = 0
            MockProtocol.respond = { request in
                if request.url?.path == AppFixture.workspace + "/delta" { return (200, MockProtocol.json(["host_schema_version": 1, "cursor":"c","sessions":[]])) }
                posts += 1
                let f = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertNil(f["execute"])
                XCTAssertNil(f["expected_version"])
                XCTAssertEqual(f["delivery"] as? String, kind == "message" ? "interrupt" : "queue")
                return (409, MockProtocol.json(["code":"VERSION_CONFLICT", "error":"PAI_HOST_OFFLINE"]))
            }
            let send = try XCTUnwrap(begin(state))
            let ok = await state.deliver(send)
            XCTAssertFalse(ok)
            XCTAssertEqual(posts, 1)
            XCTAssertTrue(state.pendingTasks && state.pendingSessions.contains("s"))
            XCTAssertEqual(state.draftText(for: "s"), "Noon")
            XCTAssertEqual(state.replyDrafts["s"], send.reply)
            XCTAssertTrue(state.conversations[0].needs_you)
            XCTAssertEqual(state.conversations[0].messages.count, 1)
        }
    }

    func testDraftIsolationAndAttachmentGuard() async throws {
        let state = try await fixture()
        let file = DeviceFileRef(node_id: "local", device_name: "Mac", name: "x", path: "x", size_bytes: 1, is_directory: false)
        state.attachmentDrafts["s"] = [.init(filename: "x", size: 1, image: false, deviceFile: file)]
        XCTAssertNil(begin(state))
        XCTAssertNil(state.replyDrafts["other"])
        XCTAssertEqual(state.replyDrafts["s"]?.id, "q")
        state.selectReply(nil, in: "s")
        XCTAssertEqual(state.drafts(for: "s").first?.deviceFile, file)
        XCTAssertEqual(state.draftText(for: "s"), "Noon")
        state.selectReply(state.conversations[0].messages[0].replyTarget, in: "s")
        let uploaded = Attachment(id: "a", filename: "note", mime_type: "text/plain", size_bytes: 1, kind: "file", content_url: "")
        state.attachmentDrafts["s"] = [.init(filename: "note", size: 1, image: false, attachment: uploaded)]
        XCTAssertNil(begin(state))
        XCTAssertEqual(state.drafts(for: "s").first?.attachment, uploaded)
        state.workspace.account = .init(subject: "other", user_id: "other")
        state.restoreDraftsIfNeeded()
        XCTAssertNil(state.replyDrafts["s"])
        XCTAssertTrue(state.draftText(for: "s").isEmpty)
        state.workspace.account = .init(subject: "test", user_id: "test")
        state.restoreDraftsIfNeeded()
        XCTAssertEqual(state.replyDrafts["s"]?.id, "q")
        XCTAssertEqual(state.draftText(for: "s"), "Noon")
        state.clearAttachmentReferences()
        XCTAssertTrue(state.replyDrafts.isEmpty)
        XCTAssertTrue(state.draftText(for: "s").isEmpty)
    }

    func testEarlyAdmissionKeepsNewDraft() async throws {
        let state = try await fixture()
        let send = try XCTUnwrap(begin(state))
        state.setDraftText("Noon", sessionID: "s")
        var row = state.conversations[0], user = send.message
        user.quote = .init(message_id: "q")
        row.messages.append(user)
        state.observeAdmissions([row])
        XCTAssertFalse(state.sending("s"))
        XCTAssertEqual(state.draftText(for: "s"), "Noon")
        XCTAssertNil(state.replyDrafts["s"])
    }

    func testReconnectAndUnavailableQuote() async throws {
        let state = try await fixture()
        let send = try XCTUnwrap(begin(state))
        var row = state.conversations[0], user = send.message
        user.quote = .init(message_id: "q")
        row.messages.append(user)
        state.observeAdmissions([row])
        XCTAssertTrue(state.localSends.isEmpty)
        XCTAssertTrue(state.replyDrafts.isEmpty)
        XCTAssertFalse(try XCTUnwrap(user.quote).available)
        XCTAssertNil(user.quote?.content)
        var file = ChatMessage(id: "f", user: true, content: "")
        file.reply_kind = "message"
        file.attachments = [.init(id: "a", filename: "notes.pdf", mime_type: "application/pdf", size_bytes: 15, kind: "file", content_url: "")]
        row.messages.append(file)
        XCTAssertEqual(file.replyTarget?.quote(in: row).content, "notes.pdf")
        file.attachments?[0].deleting = true
        file.local_files = [.init(node_id: "local", device_name: "Mac", name: "agenda", path: "/private/agenda", size_bytes: 1, is_directory: false)]
        row.messages[2] = file
        XCTAssertEqual(file.replyTarget?.quote(in: row).content, "agenda")
        row.messages[0].card_status = "confirmed"
        XCTAssertNil(send.reply?.source(in: row))
        for kind in ["agent-approval", "workspace-action", "worker-decision"] {
            row.messages[0].reply_kind = nil
            row.messages[0].question_card?.kind = kind
            XCTAssertNil(row.messages[0].replyTarget)
            XCTAssertFalse(row.messages[0].replyQuestion)
        }
    }
}

final class ChatTimelineFollowTests: XCTestCase {
    @MainActor func testRetainedTranscriptRemeasuresDuringTabSwitch() {
        // A retained page can remeasure before it ever disappears. No new
        // reader, appear event or width change occurs in this sequence.
        let window = TabletChatWindow()
        let reader = ChatBottomScroll()
        window.attach(reader, session: "topic")
        reader.open("topic", followLatest: true)
        let unexpected: (String, UnitPoint) -> Void = { _, _ in XCTFail("Unexpected scroll") }
        reader.beginUserScroll("topic")
        reader.update(layout(viewport: 569, height: 46057.5, bottom: 1083), session: "topic", scroll: { XCTFail() })
        reader.observe("topic", row: "reply-24", top: -871.5, span: -1337.5, centered: true, restore: unexpected)
        reader.endUserScroll("topic", legacyMomentum: false, scroll: { XCTFail() })
        let main = ChatBottomScroll()
        window.attach(main, session: "main")
        reader.update(layout(viewport: 569, height: 46666.5, bottom: 1692), session: "topic", scroll: { XCTFail() })
        var y: CGFloat = -262.5
        reader.observe("topic", row: "reply-24", top: y, span: -1337.5, centered: true) { row, point in
            XCTAssertEqual(row, "reply-24")
            y = point.y * -1337.5
        }
        XCTAssertEqual(y, -871.5, accuracy: 3)
        reader.beginUserScroll("topic")
        reader.observe("topic", row: "reply-23", top: -100, span: -400, centered: true, restore: unexpected)
        XCTAssertEqual(reader.position?.row, "reply-23")
    }

    @MainActor func testTopicReturnUsesMeasuredRow() {
        // The last reply is in the eager tail. Its top is observable even when
        // the viewport has shifted back to the preceding long reply.
        for (before, after): (CGFloat, CGFloat) in [(-735, 1439), (-740, -131), (-744.5, 2262.5)] {
            let window = TabletChatWindow()
            let original = ChatBottomScroll()
            let span: CGFloat = 569 - 1930.5
            let inset: CGFloat = 140
            let transcript = layout(viewport: 569, height: 46666.5, bottom: before - inset + 1930.5 + 48)
            let unexpected: (String, UnitPoint) -> Void = { _, _ in XCTFail("Unexpected scroll") }
            window.attach(original, session: "topic")
            original.open("topic", followLatest: true)
            original.beginUserScroll("topic")
            original.update(transcript, session: "topic", scroll: { XCTFail() })
            original.observe("topic", row: "reply-24", top: before - inset, span: span, centered: true, restore: unexpected)
            original.endUserScroll("topic", legacyMomentum: false, scroll: { XCTFail() })
            let main = ChatBottomScroll()
            window.attach(main, session: "main")
            original.close("topic")
            let reader = ChatBottomScroll()
            window.attach(reader, session: "topic")
            reader.resized("topic", width: 874, restore: unexpected, scroll: { XCTFail() })
            var requests: [String] = []
            let restore: (String, UnitPoint) -> Void = { row, point in
                requests.append(row)
                XCTAssertEqual(inset + point.y * span, before, accuracy: 3)
            }
            reader.appeared("topic", restore: restore, scroll: { XCTFail() })
            reader.update(transcript, session: "topic", scroll: { XCTFail() })
            reader.observe("topic", row: "reply-24", top: before - inset, span: span, centered: true, restore: restore)
            XCTAssertEqual(requests, ["reply-24"])
            requests.removeAll()
            // Replay the observed displacement independently of the content height.
            let shifted = layout(viewport: 569, height: transcript.contentHeight, bottom: transcript.bottomY + after - before)
            reader.update(shifted, session: "topic", scroll: { XCTFail() })
            if after > 709 {
                reader.observe("topic", row: "reply-23", top: -300, span: -960, centered: true, restore: restore)
            }
            reader.observe("topic", row: "reply-24", top: after - inset, span: span, centered: after < 709, restore: restore)
            XCTAssertEqual(requests, ["reply-24"])
            XCTAssertEqual(reader.position?.row, "reply-24")
            reader.observe("topic", row: "reply-24", top: after - inset, span: span, centered: after < 709, restore: unexpected)
            reader.observe("topic", row: "reply-24", top: before - inset, span: span, centered: true, restore: unexpected)
            reader.beginUserScroll("topic")
            reader.observe("topic", row: "reply-23", top: -300, span: -960, centered: true, restore: unexpected)
            XCTAssertEqual(reader.position?.row, "reply-23")
            reader.observe("main", row: "wrong", top: 0, span: -960, centered: true, restore: unexpected)
            XCTAssertEqual(reader.position?.row, "reply-23")
        }
    }

    @MainActor func testReadingAtTopSurvivesRotation() {
        // controls-multi: the portrait center lies in reply 2 on phone, reply 3 on pad.
        // Only a reader at the leading edge should keep the first question at the top.
        let unexpected: (String, UnitPoint) -> Void = { _, _ in XCTFail("Unexpected restore") }
        for phone in [true, false] {
            let height: CGFloat = phone ? 587 : 967
            let top: CGFloat = phone ? 282 + 1.0 / 3 : 473.5
            let span = height - (phone ? 79 + 2.0 / 3 : 80)
            let reply = phone ? "reply-2" : "reply-3"
            for offset: CGFloat in [0, 1.0 / 3, 8] {
                let window = TabletChatWindow()
                var reader = ChatBottomScroll()
                window.attach(reader, session: "A")
                reader.open("A", followLatest: true)
                reader.resized("A", width: phone ? 402 : 542, restore: unexpected, scroll: { XCTFail() })
                reader.beginUserScroll("A")
                reader.update(.init(viewportHeight: height, contentHeight: 2600, bottomY: 2600 - offset,
                                    firstRow: "question-1"), session: "A", scroll: { XCTFail() })
                reader.observe("A", row: reply, top: top - offset, span: span, centered: true, restore: unexpected)
                reader.endUserScroll("A", legacyMomentum: false, scroll: { XCTFail() })

                var targets: [String] = []
                let restore: (String, UnitPoint) -> Void = { row, point in
                    targets.append(row)
                    if offset < 1 { XCTAssertEqual(point, .top) }
                    else { XCTAssertEqual(point.y * span, top - offset, accuracy: 0.01) }
                }
                if phone {
                    window.resize()
                    reader = ChatBottomScroll()
                    window.attach(reader, session: "A")
                    reader.appeared("A", restore: restore, scroll: { XCTFail() })
                } else {
                    window.willReflow()
                    reader.resized("A", width: 874, restore: restore, scroll: { XCTFail() })
                }
                XCTAssertEqual(targets, [offset < 1 ? "question-1" : reply])
                reader.resume("A")
                window.willReflow()
                XCTAssertNil(reader.position, "Following the latest must take priority over the previous top")
            }
        }
    }

    @MainActor func testWindowRestoresAtFirstUsableWidth() {
        let window = TabletChatWindow()
        let original = ChatBottomScroll()
        window.attach(original, session: "history")
        original.open("history", followLatest: false)
        original.update(layout(viewport: 641, height: 3550, bottom: 2175), session: "history", scroll: { XCTFail() })
        original.readingAnchor = "note-20"
        original.readingPoint = UnitPoint(x: 0.5, y: 0.5380577427821522)
        window.resize()
        let reader = ChatBottomScroll()
        window.attach(reader, session: "history")
        XCTAssertEqual(reader.position?.initialOffset?.y ?? 1, 0.473, accuracy: 0.01)
        var requests: [String] = []
        let restore: (String, UnitPoint) -> Void = { row, _ in requests.append(row) }
        reader.resized("history", width: 132, restore: restore, scroll: { XCTFail() })
        reader.appeared("history", restore: restore, scroll: { XCTFail() })
        original.close()
        reader.observe("history", row: "note-37", top: 260, span: 580, centered: true, restore: restore)
        reader.resized("history", width: 613, restore: restore, scroll: { XCTFail() })
        XCTAssertEqual(requests, ["note-20", "note-20"])
        XCTAssertEqual(reader.position?.row, "note-20")
        reader.resume("history")
        reader.observe("history", row: "note-20", top: 0, span: 580, centered: true, restore: { _, _ in XCTFail() })
        XCTAssertNil(reader.position)
    }

    @MainActor func testTopicReturnAfterLateMeasurement() {
        let window = TabletChatWindow()
        let first = ChatBottomScroll()
        window.attach(first, session: "A")
        first.open("A", followLatest: false)
        let span: CGFloat = 569 - 1930.5
        let top: CGFloat = -735
        let inset: CGFloat = 140
        let measured = layout(viewport: 569, height: 46666.5, bottom: 1103.5)
        let unexpected: (String, UnitPoint) -> Void = { _, _ in XCTFail("Unexpected restore") }
        first.resized("A", width: 874, restore: unexpected, scroll: { XCTFail() })
        first.update(measured, session: "A", scroll: { XCTFail() })
        first.readingAnchor = "history-24"
        first.readingPoint = UnitPoint(x: 0.5, y: (top - inset) / span)
        window.attach(ChatBottomScroll(), session: "B")

        func returning() -> ChatBottomScroll {
            let reader = ChatBottomScroll()
            window.attach(reader, session: "A")
            reader.resized("A", width: 874, restore: unexpected, scroll: { XCTFail() })
            return reader
        }
        let reader = returning()
        var y: CGFloat = 0
        let restore: (String, UnitPoint) -> Void = { row, point in
            XCTAssertEqual(row, "history-24")
            y = inset + point.y * span
        }
        reader.appeared("A", restore: restore, scroll: { XCTFail() })
        XCTAssertEqual(y, top, accuracy: 3)
        reader.update(layout(viewport: 569, height: 46057.5, bottom: 1103.5),
                      session: "A", scroll: { XCTFail() })
        y += 609
        reader.update(measured, session: "A", scroll: { XCTFail() })
        reader.observe("A", row: "history-24", top: y - inset, span: span, centered: true, restore: restore)
        XCTAssertEqual(y, top, accuracy: 3)
        reader.update(measured, session: "A", scroll: { XCTFail() })
        reader.observe("A", row: "history-24", top: y - inset, span: span, centered: true, restore: unexpected)

        for interrupt: (ChatBottomScroll) -> Void in [
            { $0.beginUserScroll("A") }, { $0.open("B", followLatest: false) }, { reader in
                var changed = measured
                changed.rows += 1
                reader.update(changed, session: "A", scroll: { XCTFail() })
            }
        ] {
            let other = returning()
            other.appeared("A", restore: { _, _ in }, scroll: { XCTFail() })
            interrupt(other)
            other.update(measured, session: "A", scroll: { XCTFail() })
            other.observe("A", row: "history-24", top: -126 - inset, span: span, centered: true, restore: unexpected)
            other.close()
        }
    }

    @MainActor func testOpeningSearchStartsAtResult() {
        let scroll = ChatBottomScroll()
        var row: String?
        scroll.appeared("A", openingRow: "note-20", restore: { target, point in
            row = target
            XCTAssertEqual(point, .center)
        }, scroll: { XCTFail("Search must not start at the tail") })
        XCTAssertEqual(row, "note-20")
        XCTAssertTrue(scroll.readingHistory)
        scroll.beginUserScroll("A")
        scroll.appeared("A", openingRow: "note-20", restore: { _, _ in XCTFail() }, scroll: { XCTFail() })
        scroll.open("B", followLatest: true)
        scroll.appeared("A", openingRow: "note-20", restore: { _, _ in XCTFail() }, scroll: { XCTFail() })
        XCTAssertEqual(scroll.sessionID, "B")
        XCTAssertFalse(scroll.readingHistory)
    }

    @MainActor func testReadingPointAcrossTabsAndWindowChanges() {
        let window = TabletChatWindow()
        let first = ChatBottomScroll()
        window.attach(first, session: "A")
        first.open("A", followLatest: false)
        first.readingAnchor = "history-24"
        first.readingPoint = UnitPoint(x: 0.5, y: 1250.0 / 1719)
        let second = ChatBottomScroll()
        window.attach(second, session: "B")
        second.open("B", followLatest: true)
        // The leaving stack must not overwrite the window after its replacement attaches.
        first.readingAnchor = "stale"
        window.save(first, session: "A")
        let other = ChatBottomScroll()
        TabletChatWindow().attach(other, session: "A")
        XCTAssertFalse(other.readingHistory)
        window.attach(second, session: "A")
        var reader = second
        var layout = WorkbenchLayout.phone
        for width: CGFloat in [599, 600, 599, 613, 614, 613, 669, 959, 960, 959, 382, 669] {
            let next = WorkbenchLayout(width: width)
            if (next == .phone) != (layout == .phone) {
                window.resize()
                reader.close()
                reader = ChatBottomScroll()
                window.attach(reader, session: "A")
            }
            layout = next
            reader.resized("A", width: width, restore: { _, _ in }, scroll: { XCTFail() })
            reader.appeared("A", restore: { row, point in
                XCTAssertEqual(row, "history-24")
                XCTAssertEqual(-1719 * point.y, -1250, accuracy: 3)
            }, scroll: { XCTFail("Unexpected follow at \(width)") })
            XCTAssertEqual(reader.position?.row, "history-24")
            XCTAssertEqual(reader.position?.point, first.readingPoint)
        }
        let search = ChatBottomScroll()
        window.attach(search, session: "A", searching: true)
        XCTAssertNil(search.position)
        window.attach(reader, session: "A")
        reader.resume("A")
        window.resize()
        let latest = ChatBottomScroll()
        window.attach(latest, session: "A")
        XCTAssertFalse(latest.readingHistory)
    }

    @MainActor func testDetailReturnPreservesReadingPoint() {
        let scroll = ChatBottomScroll()
        scroll.open("A", followLatest: false)
        scroll.resized("A", width: 132, restore: { _, _ in XCTFail() }, scroll: { XCTFail() })
        let span: CGFloat = 539 - 2258
        let before: CGFloat = -1250
        scroll.readingAnchor = "history-24"
        scroll.readingPoint = UnitPoint(x: 0.5, y: before / span)
        scroll.suspend("A")
        // On return, geometry can report another row before the old position is restored.
        scroll.readingAnchor = "history-23"
        scroll.readingPoint = .center
        var top: CGFloat = 2255
        var restores = 0
        let restore: (String, UnitPoint) -> Void = { row, point in
            XCTAssertEqual(row, "history-24")
            top = span * point.y
            restores += 1
        }
        scroll.appeared("A", restore: restore, scroll: { XCTFail("Reading history") })
        XCTAssertEqual(top, before, accuracy: 3)
        top = before + 267 // Same row, different paragraph after the lazy stack settles.
        scroll.resized("A", width: 613, restore: restore, scroll: { XCTFail() })
        XCTAssertEqual(restores, 2)
        XCTAssertEqual(top, before, accuracy: 3)
        scroll.appeared("A", restore: { _, _ in XCTFail("Already restored") }, scroll: { XCTFail() })
    }

    @MainActor func testSidebarResizePreservesHistoryUntilUserScroll() {
        let scroll = ChatBottomScroll()
        scroll.open("A", followLatest: false)
        var rows: [String] = []
        func resize(_ width: CGFloat) {
            scroll.resized("A", width: width, restore: { row, point in
                rows.append(row)
                XCTAssertEqual(point.y, 0.72, accuracy: 0.001)
            }, scroll: { XCTFail() })
        }
        resize(415)
        scroll.readingAnchor = "history-24"
        scroll.readingPoint = UnitPoint(x: 0.5, y: 0.72)
        scroll.willReflow()
        resize(619)
        XCTAssertEqual(rows, ["history-24"])
        scroll.observe("A", row: "history-23", top: -30, span: -400, centered: true, restore: { _, _ in XCTFail() })
        scroll.willReflow()
        resize(415)
        XCTAssertEqual(rows, ["history-24", "history-24"])
        scroll.willReflow()
        scroll.beginUserScroll("A")
        resize(619)
        XCTAssertEqual(rows.count, 2)
        scroll.close()
    }

    @MainActor func testDetailReturnYieldsToNewIntent() {
        let scroll = ChatBottomScroll()
        let unexpected: (String, UnitPoint) -> Void = { _, _ in XCTFail("Stale return") }
        scroll.open("A", followLatest: true)
        scroll.readingAnchor = "last"
        scroll.suspend("A")
        var followed = false
        scroll.appeared("A", restore: unexpected, scroll: { followed = true })
        XCTAssertTrue(followed)

        let actions: [(ChatBottomScroll) -> Void] = [
            { $0.beginUserScroll("A") }, { $0.resume("A") },
            { $0.pause("A") }, { $0.open("B", followLatest: false) }
        ]
        var restores = 0
        for interrupt in actions {
            let reading = ChatBottomScroll()
            reading.open("A", followLatest: false)
            reading.readingAnchor = "old"
            reading.suspend("A")
            reading.appeared("A", restore: { _, _ in restores += 1 }, scroll: { XCTFail() })
            interrupt(reading)
            reading.observe("A", row: "old", top: -10, span: -500, centered: true, restore: unexpected)
            reading.appeared("A", restore: unexpected, scroll: {})
            reading.appeared("B", restore: unexpected, scroll: {})
        }
        XCTAssertEqual(restores, actions.count)
    }

    func testOffscreenContentAfterNavigation() {
        func outside(_ bottom: CGFloat, height: CGFloat = 1200) -> Bool {
            ChatTimelineLayout(viewportHeight: 500, contentHeight: height, bottomY: bottom).outsideViewport
        }
        XCTAssertTrue(outside(-10))
        XCTAssertTrue(outside(1700))
        XCTAssertFalse(outside(500))
        XCTAssertFalse(outside(1200))
        XCTAssertFalse(outside(0, height: 0))
    }

    func testBottomOffsetCorrectionWithoutSizeChange() {
        var follow = ChatTimelineFollow()
        _ = follow.update(layout(viewport: 500, height: 2800, bottom: 500))
        XCTAssertTrue(follow.update(layout(viewport: 500, height: 2800, bottom: 596)))
        XCTAssertTrue(follow.update(layout(viewport: 775, height: 3568, bottom: 669)), "Reflow left a gap below the last row")
        follow.beginUserScroll()
        XCTAssertFalse(follow.update(layout(viewport: 500, height: 2800, bottom: 780)))
        follow.endUserScroll()
        XCTAssertFalse(follow.update(layout(viewport: 500, height: 2800, bottom: 820)))
    }

    func testReleaseNearBottomAfterImageReflow() {
        var follow = ChatTimelineFollow()
        _ = follow.update(layout(viewport: 500, height: 2800, bottom: 500))
        follow.beginUserScroll()
        XCTAssertFalse(follow.update(layout(viewport: 500, height: 2880, bottom: 550)))
        XCTAssertTrue(follow.endUserScroll())
        XCTAssertFalse(follow.endUserScroll())
        follow.beginUserScroll()
        XCTAssertFalse(follow.endUserScroll(legacyMomentum: true))
    }

    func testKeyboardResizeAndStreamingGrowWithoutUnpinningBottom() {
        var follow = ChatTimelineFollow()
        XCTAssertFalse(follow.update(layout(viewport: 680, height: 160, bottom: 160)), "Short history stays at the top")
        XCTAssertFalse(follow.update(layout(viewport: 680, height: 2_000, bottom: 680)))
        XCTAssertTrue(follow.update(layout(viewport: 390, height: 2_000, bottom: 680)))
        XCTAssertTrue(follow.update(layout(viewport: 390, height: 2_100, bottom: 780)))
        XCTAssertTrue(follow.follows)
        XCTAssertFalse(follow.update(layout(viewport: 390, height: 2_100, bottom: 390)))
        XCTAssertFalse(follow.shouldScroll)
    }

    func testBrowsingAndSearchStayStillUntilUserReturnsToBottom() {
        var follow = ChatTimelineFollow()
        _ = follow.update(layout(viewport: 500, height: 1_800, bottom: 500))
        follow.beginUserScroll()
        XCTAssertFalse(follow.update(layout(viewport: 500, height: 1_800, bottom: 900)))
        follow.endUserScroll()
        XCTAssertFalse(follow.follows)
        XCTAssertFalse(follow.update(layout(viewport: 340, height: 2_100, bottom: 1_200)))
        XCTAssertFalse(follow.update(layout(viewport: 520, height: 2_100, bottom: 550)), "Reflow does not restore follow")
        follow.beginUserScroll()
        _ = follow.update(layout(viewport: 520, height: 2_100, bottom: 575))
        XCTAssertFalse(follow.shouldScroll, "Do not fight a drag even inside the bottom threshold")
        follow.endUserScroll()
        XCTAssertTrue(follow.follows)
        XCTAssertTrue(follow.update(layout(viewport: 520, height: 2_300, bottom: 775)))
        follow.pause()
        XCTAssertFalse(follow.update(layout(viewport: 520, height: 2_300, bottom: 500)), "Search positioning isn't a user drag")
        follow.resume()
        XCTAssertTrue(follow.update(layout(viewport: 520, height: 2_400, bottom: 600)))
    }

    func testLegacyMomentumCanRestoreFollowButResizeCannot() {
        var follow = ChatTimelineFollow()
        _ = follow.update(layout(viewport: 500, height: 1_800, bottom: 650))
        follow.beginUserScroll()
        follow.endUserScroll(legacyMomentum: true)
        XCTAssertFalse(follow.update(layout(viewport: 620, height: 1_800, bottom: 650)))
        XCTAssertFalse(follow.follows)
        XCTAssertFalse(follow.update(layout(viewport: 620, height: 1_800, bottom: 630)))
        XCTAssertTrue(follow.follows)
    }

    private func layout(viewport: CGFloat, height: CGFloat, bottom: CGFloat) -> ChatTimelineLayout {
        .init(viewportHeight: viewport, contentHeight: height, bottomY: bottom)
    }
}

final class MobileExperienceTests: XCTestCase {
    @MainActor func testRestoreShowsChatSkeletonUntilSnapshotWithoutWaitingForTransfers() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: "fixture")
        let snapshot = expectation(description: "Workspace in flight")
        let transfers = expectation(description: "Transfers in parallel")
        let bell = expectation(description: "Early notifications in parallel")
        let notice = UserNotification.preview(resourceID: "member", name: "Member")
        let restored = expectation(description: "Workspace published")
        let lock = NSLock()
        var resumeSnapshot: (() -> Void)?, resumeTransfers: (() -> Void)?, resumeBell: (() -> Void)?
        MockProtocol.hold = { path, resume in
            switch path {
            case AppFixture.workspace:
                lock.withLock { resumeSnapshot = resume }; snapshot.fulfill()
            case "/api/v1/transfers":
                lock.withLock { resumeTransfers = resume }; transfers.fulfill()
            case "/api/v1/notifications":
                lock.withLock { resumeBell = resume }; bell.fulfill()
            default: return false
            }
            return true
        }
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/notifications":
                let older = try JSONSerialization.jsonObject(with: JSONEncoder().encode([notice]))
                return (200, MockProtocol.json(["notifications": older, "pending_count": 1]))
            case AppFixture.workspace:
                return (200, MockProtocol.json(HostExample.first.merging(["cursor": "initial",
                    "nodes": [HostExample.phone(localID)], "sessions": []]) { _, new in new }))
            default: XCTFail("Unexpected startup request"); return (500, Data())
            }
        }
        defer { MockProtocol.hold = nil; MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        let load = Task { await app.restore(); restored.fulfill() }
        await fulfillment(of: [snapshot, transfers], timeout: 3)
        XCTAssertEqual(app.authScreenState, .signedIn)
        XCTAssertFalse(app.loading)
        XCTAssertTrue(app.isHydratingWorkspace && app.busy)
        XCTAssertNil(app.workspace.account)
        XCTAssertEqual(app.transportAccount?.user_id, "owner")
        let notificationRequest = Task { await app.refreshNotifications() }
        await fulfillment(of: [bell], timeout: 2)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for style in [UIUserInterfaceStyle.light, .dark] {
            prefs.language = style == .light ? .zh : .en
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: Workbench()
                .environmentObject(prefs).environmentObject(app).environment(\.locale, prefs.locale))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(300))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let shot = XCTAttachment(image: image)
            shot.name = style == .light ? "Cold-chats-light" : "Cold-chats-dark"
            shot.lifetime = .keepAlways
            add(shot)
            let sidebar = WorkspaceList(area: .bots, embeddedSidebar: true)
                .environmentObject(prefs).environmentObject(app).frame(width: 232, height: 400)
                .environment(\.colorScheme, style == .light ? .light : .dark)
            let compact = try XCTUnwrap(ImageRenderer(content: sidebar).uiImage)
            let sideShot = XCTAttachment(image: compact)
            sideShot.name = style == .light ? "Cold-chats-sidebar-light" : "Cold-chats-sidebar-dark"
            sideShot.lifetime = .keepAlways
            add(sideShot)
        }
        lock.withLock { resumeSnapshot }?()
        await fulfillment(of: [restored], timeout: 2)
        XCTAssertFalse(app.isHydratingWorkspace)
        XCTAssertEqual(app.workspace.cursor, "initial")
        XCTAssertFalse(app.deviceRemoved)
        lock.withLock { resumeBell }?()
        _ = await notificationRequest.value
        XCTAssertTrue(app.workspace.notifications.isEmpty, "An older bell response cannot overwrite the snapshot")
        lock.withLock { resumeTransfers }?()
        await load.value
        await app.initialTransferRefresh?.value
        let session = try XCTUnwrap(app.session)
        await app.handleNotificationSignal(.ready, session: session)
        XCTAssertTrue(app.pendingWorkspace, "Ready must still catch up by cursor")
        XCTAssertTrue(app.pendingNodes)
        app.pendingNodes = false
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "type": "node.updated", "event_id": "1", "resource_type": "node", "resource_id": localID,
            "user_id": "owner", "occurred_at": "", "payload": [:]]))
        await app.receiveWorkspaceEvent(event)
        XCTAssertTrue(app.pendingNodes)
        app.pendingNodes = false
        await app.handleNotificationSignal(.disconnected, session: session)
        await app.handleNotificationSignal(.ready, session: session)
        XCTAssertTrue(app.pendingNodes)
        app.resetWorkspace()
    }

    @MainActor func testPushRegistrationCoalescesAndRetriesPerAccountAndToken() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let lock = NSLock()
        var calls = 0
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/push/v1/devices/register")
            return lock.withLock { calls += 1; return (calls == 1 ? 400 : 204, Data()) }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: Preferences(defaults: storage.defaults),
                           gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        app.initialAccount = Account(subject: "fixture", user_id: "one")
        let token = Data([1, 2])
        let first = try XCTUnwrap(app.registerPushToken(token))
        XCTAssertEqual(first, app.registerPushToken(token))
        await first.value
        let retry = try XCTUnwrap(app.registerPushToken(token))
        XCTAssertNotEqual(first, retry)
        await retry.value
        app.workspace.account = app.initialAccount
        app.initialAccount = nil
        XCTAssertEqual(app.registerPushToken(token), retry)
        await app.registerPushToken(Data([3]))?.value
        app.workspace.account = Account(subject: "other", user_id: "two")
        await app.registerPushToken(Data([3]))?.value
        XCTAssertEqual(lock.withLock { calls }, 4)
        app.resetWorkspace()
    }

    @MainActor func testNotificationClickCompletesOnMainAndRoutesAfterRestoreAndBusy() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let subject = "push-test"
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: subject)
        let lock = NSLock()
        var failHistory = false
        var retryB = true
        let members = [HostExample.bot, HostExample.other].map { ["id": $0, "name": $0, "persona": "", "model": "", "thinking": "", "default_engine": ""] }
        let sessions = [["id": "a", "bot_id": HostExample.bot], ["id": "b", "bot_id": HostExample.bot], ["id": "c", "bot_id": HostExample.other]]
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": subject, "user_id": subject]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                return (200, HostExample.workspace(["cursor": "same", "bots": members, "tasks": [], "skills": [], "workers": [], "connectors": [], "sessions": sessions,
                    "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]]]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/api/v1/bots/\(HostExample.bot)/sessions": return (200, MockProtocol.json(["items": Array(sessions.prefix(2))]))
            case "/api/v1/bots/\(HostExample.other)/sessions": return (200, MockProtocol.json(["items": [sessions[2]]]))
            case "/api/v1/sessions/c/messages" where lock.withLock({ failHistory }):
                throw URLError(.networkConnectionLost)
            case "/api/v1/sessions/b/messages":
                if lock.withLock({ defer { retryB = false }; return retryB }) { return (503, Data()) }
                return (200, MockProtocol.json(["items": [["id": "latest", "role": "assistant", "content": "Latest reply"]]]))
            case "/api/v1/sessions/a/messages", "/api/v1/sessions/c/messages":
                return (200, MockProtocol.json(["items": []]))
            default: return (200, MockProtocol.json([]))
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: p, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        let center = UNUserNotificationCenter.current()
        let previous = center.delegate
        let delegate = SkiffNotificationDelegate()
        defer { center.delegate = previous }
        let click = expectation(description: "Notification completion on main before auth restore")
        let linkA = "skiff://bot/\(HostExample.bot)/session/a"
        DispatchQueue.global().async {
            delegate.completeNotificationClick(userInfo: ["aps": ["alert": ["title": "小派", "body": "周报已整理好。"]], "data": ["deep_link": linkA]],
                                               actionIdentifier: UNNotificationDefaultActionIdentifier) {
                XCTAssertTrue(Thread.isMainThread)
                click.fulfill()
            }
        }
        await fulfillment(of: [click], timeout: 2)
        await delegate.attach(app)
        XCTAssertNil(app.navigationRequest)
        await app.restore()
        let a = Destination(id: HostExample.bot, conversation: "a")
        func waitFor(_ destination: Destination) async throws {
            for _ in 0..<100 where app.navigationRequest != destination {
                try await Task.sleep(for: .milliseconds(30))
            }
            XCTAssertEqual(app.navigationRequest, destination)
        }
        try await waitFor(a)
        await app.activateConversation("a")
        let b = Destination(id: HostExample.bot, conversation: "b")
        _ = await app.perform {
            await app.navigatePush("skiff://bot/\(HostExample.bot)/session/b")
            XCTAssertEqual(app.navigationRequest, a, "A busy workspace leaves the visible destination untouched")
        }
        try await waitFor(b)
        XCTAssertEqual(app.conversations.first { $0.id == "b" }?.messages.last?.content, "Latest reply")
        var tabs = SessionTabs()
        let draft = try XCTUnwrap(app.newChat(HostExample.bot))
        tabs.open(SessionTab(botID: HostExample.bot, sessionID: draft), temporary: true)
        let destination = try XCTUnwrap(app.navigationRequest?.resolvingDraft(in: app))
        tabs.open(SessionTab(botID: destination.id, sessionID: try XCTUnwrap(destination.conversation)))
        XCTAssertEqual(tabs.active?.destination, b)
        XCTAssertNil(tabs.temporary)
        await app.activateConversation("b")
        XCTAssertEqual(app.activeConversation, "b")

        await app.setSceneActive(false)
        lock.withLock { failHistory = true }
        await app.navigatePush("skiff://bot/\(HostExample.other)/session/c")
        XCTAssertEqual(app.navigationRequest, b)
        await app.setSceneActive(true)
        try await waitFor(Destination(id: HostExample.other, conversation: "c"))
        XCTAssertEqual(SkiffPushLink.payloadURL(["deepLink": linkA]), linkA)
        XCTAssertEqual(SkiffPushLink.payloadURL(["deep_link": linkA]), linkA)
        XCTAssertNil(app.error)
        await app.setSceneActive(false)
    }
    func testChatPanelEntry() {
        let idle = ConversationBackgroundWork()
        let worker = SessionWorker(id: "w", status: "queued")
        let order = BotCollaboration(id: "o", kind: "", from_bot_id: "pai", to_bot_id: "other",
                                     origin_session_id: "s", target_session_id: "t", title: "", status: "running")
        XCTAssertEqual(ChatPanelTab.opening(for: idle), .sessions)
        XCTAssertEqual(ChatPanelTab.opening(for: .init(workers: [worker])), .activity)
        XCTAssertEqual(ChatPanelTab.opening(for: .init(collaborations: [order])), .activity)
        XCTAssertEqual(ChatPanelTab.opening(for: idle), .sessions)

        func task(_ id: String, _ session: String?, _ status: String = "done") -> WorkspaceTask {
            WorkspaceTask(id: id, bot_id: "pai", session_id: session, title: id, status: status)
        }
        let active = [task("live", "s", "doing"), task("other", "t", "doing")]
        let history = [task("done", "s"), task("live", "s"), task("old", "t"), task("loose", nil)]
        let tasks = ChatPanelTab.tasks(in: "s", active: active, history: history)
        XCTAssertEqual(tasks.map(\.id), ["live", "done"])
        XCTAssertEqual(tasks.first?.status, "doing")
    }

    func testBackgroundWorkBelongsToOneConversation() {
        var session = Conversation(id: "current", botID: "pai", title: "Current", status: "running")
        session.active_turn_id = "front-turn"
        func worker(_ id: String, _ state: String, _ sessionID: String) -> Worker {
            .init(id: id, bot_id: "pai", task: "", status: state, node_id: "", engine: "", log_summary: "", session_id: sessionID)
        }
        func collaboration(_ id: String, _ origin: String, _ status: String, _ reply: Bool? = nil) -> BotCollaboration {
            .init(id: id, kind: "", from_bot_id: "pai", to_bot_id: "other", origin_session_id: origin,
                  target_session_id: origin == session.id ? "target" : session.id, title: "", status: status,
                  progress_note: nil, result_summary: nil, error_message: nil, expect_reply: reply)
        }
        let work = session.backgroundWork(workspaceWorkers: [
            worker("device", "running", session.id), worker("done", "completed", session.id),
            worker("foreign", "running", "another-chat"), worker("needs-user", "waiting_user", session.id)
        ], collaborations: [
            collaboration("ask", session.id, "queued"), collaboration("one-way", session.id, "running", false),
            collaboration("review", session.id, "waiting_user", true), collaboration("incoming", "another-chat", "running")
        ])
        XCTAssertEqual(work.workers.map(\.id), ["device"])
        XCTAssertEqual(work.collaborations.map(\.id), ["ask"])
        XCTAssertEqual(work.count, 2)
        XCTAssertTrue(session.backgroundWork(workspaceWorkers: [], collaborations: []).isEmpty, "The foreground turn does not count")
    }

    @MainActor func testOnlyForegroundGetAndSessionReadReplayOnce() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        defer { MockProtocol.respond = nil }
        for (path, method, foreground, failure, expected) in [
            ("/api/v1/workspace", "GET", true, URLError.networkConnectionLost, 2),
            ("/api/v1/sessions/s/read", "POST", true, .cannotConnectToHost, 2),
            ("/api/v1/workspace", "GET", false, .networkConnectionLost, 1),
            ("/api/v1/workspace", "GET", true, .cancelled, 1),
            ("/api/v1/bots/b/chat", "POST", true, .networkConnectionLost, 1)
        ] {
            let lock = NSLock()
            var attempts = 0
            MockProtocol.respond = { _ in
                let attempt = lock.withLock { attempts += 1; return attempts }
                if attempt == 1 { throw URLError(failure) }
                return (200, Data())
            }
            let client = HTTPClient(gateway: gateway, transport: MockProtocol.session(), isForeground: { foreground })
            do {
                _ = try await client.request(path, method: method)
                XCTAssertEqual(expected, 2)
            } catch {
                XCTAssertEqual(expected, 1)
            }
            XCTAssertEqual(lock.withLock { attempts }, expected)
        }
    }

    @MainActor func testSceneFailuresAreSilentAndReadRecovers() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let subject = "mobile-test"
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: subject)
        let lock = NSLock()
        var readAttempts = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": subject, "user_id": subject]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let member = ["id": HostExample.bot, "name": "Pai", "persona": "", "model": "", "thinking": "", "default_engine": ""]
                return (200, HostExample.workspace(["cursor": "same", "bots": [member], "tasks": [], "skills": [], "workers": [], "connectors": [], "sessions": [["id": "s", "bot_id": HostExample.bot, "unread_count": 1]],
                    "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]]]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/api/v1/sessions/s/read":
                let attempt = lock.withLock { readAttempts += 1; return readAttempts }
                if attempt == 1 { throw URLError(.timedOut) } // Not retried at HTTP level.
                return (200, Data())
            case "/notifications/stream": return (200, Data())
            default: return (200, MockProtocol.json([]))
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: p, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertTrue(try XCTUnwrap(app.chatConversation("s")).unread)
        _ = await app.perform { throw URLError(.networkConnectionLost) }
        XCTAssertNil(app.error)
        await app.markConversationRead("s")
        XCTAssertEqual(lock.withLock { readAttempts }, 0)
        await app.setSceneActive(true)
        for _ in 0..<50 where app.chatConversation("s")?.unread == true {
            try await Task.sleep(for: .milliseconds(50))
        }
        XCTAssertEqual(lock.withLock { readAttempts }, 2)
        XCTAssertFalse(try XCTUnwrap(app.chatConversation("s")).unread)
        XCTAssertNil(app.error)
        _ = await app.perform { throw CancellationError() }
        XCTAssertNil(app.error)
        _ = await app.perform { throw URLError(.cancelled) }
        XCTAssertNil(app.error)
        _ = await app.perform { throw URLError(.networkConnectionLost) }
        XCTAssertNotNil(app.error, "A foreground write failure still reaches the user")
        await app.setSceneActive(false)
    }
}

// Test-only compositor clock. The small magenta marker moves 100 pt/s over
// a green strip, even when the XCTest main thread is busy building the chat.
// In a recording, (marker center X - 8) * 10 is milliseconds since origin.
@MainActor private final class ChatFrameClock {
    let window: UIWindow
    let origin: CFTimeInterval
    private let marker = CALayer()

    init(scene: UIWindowScene, hot: Bool) {
        window = UIWindow(windowScene: scene)
        window.windowLevel = .alert + 1
        window.isUserInteractionEnabled = false
        window.accessibilityElementsHidden = true
        window.backgroundColor = .clear
        let root = UIViewController()
        root.view.backgroundColor = .clear
        window.rootViewController = root
        let track = CALayer()
        track.frame = CGRect(x: 0, y: scene.coordinateSpace.bounds.height - (hot ? 62 : 46), width: 316, height: 8)
        track.backgroundColor = UIColor.green.cgColor
        marker.frame = CGRect(x: 4, y: 0, width: 8, height: 8)
        marker.backgroundColor = UIColor.magenta.cgColor
        track.addSublayer(marker)
        root.view.layer.addSublayer(track)
        window.isHidden = false
        origin = CACurrentMediaTime()
        let motion = CABasicAnimation(keyPath: "position.x")
        motion.fromValue = 8
        motion.toValue = 308
        motion.duration = 3
        motion.timingFunction = CAMediaTimingFunction(name: .linear)
        motion.beginTime = marker.convertTime(origin, from: nil)
        motion.fillMode = .forwards
        motion.isRemovedOnCompletion = false
        marker.add(motion, forKey: "time")
        CATransaction.flush()
    }

    let running = XCTestExpectation(description: "Compositor marker visible before navigation")

    @objc func sample(_ link: CADisplayLink) {
        guard link.timestamp > origin, window.windowScene?.activationState == .foregroundActive,
              let x = marker.presentation()?.position.x, x > 8 else { return }
        link.invalidate()
        running.fulfill()
    }
}

// Start the display link before showing or resizing the window. A CADisplayLink
// timestamp alone cannot establish when the test was able to read the layer.
@MainActor private final class ChatSearchFrames {
    private var start = CACurrentMediaTime()
    private let find: () -> UIScrollView?
    private let state: () -> String
    private weak var transcript: UIScrollView?
    private(set) var samples: [String] = []
    private var lastState: String?
    private var beforeDeadline: String?
    private var afterDeadline: String?
    var elapsed: Int { Int(ceil((CACurrentMediaTime() - start) * 1000)) }
    var remaining: Double { max(0, start + 0.650 - CACurrentMediaTime()) }

    init(find: @escaping () -> UIScrollView?, state: @escaping () -> String) {
        self.find = find
        self.state = state
    }

    func trigger(clock: ChatFrameClock?) {
        start = CACurrentMediaTime()
        if let clock {
            samples.append("origin \(clock.origin) trigger \(start) offset-ms \((start - clock.origin) * 1000)")
        }
        record("trigger")
    }

    func record(_ event: String) { samples.append("\(elapsed) ms \(event)") }

    @objc func sample(_ link: CADisplayLink) {
        if transcript?.window == nil {
            transcript = find()
            if transcript != nil { record("transcript found") }
        }
        let phase = state()
        var value = "no visible transcript"
        var key = phase
        if let transcript, !transcript.isHidden, let layer = transcript.layer.presentation(),
           !layer.isHidden, layer.opacity > 0, layer.bounds.height > 0 {
            let range = transcript.contentSize.height - layer.bounds.height
            if range > 0 {
                let ratio = layer.bounds.minY / range
                let width = Int(transcript.safeAreaLayoutGuide.layoutFrame.width.rounded())
                value = "at \(ratio) width \(width)"
                key += " \(width) \(abs(ratio - 0.5) <= 0.15)"
            }
        }
        let read = elapsed
        let vsync = Int(((link.timestamp - start) * 1000).rounded())
        let sample = "\(read) ms display \(vsync) \(value) \(phase)"
        if key != lastState || (read >= 590 && read <= 710) {
            samples.append(sample)
            lastState = key
        }
        if read <= 650 { beforeDeadline = sample }
        else if afterDeadline == nil { afterDeadline = sample }
    }

    var report: String {
        (samples + ["last through 650 ms: " + (beforeDeadline ?? "none"),
                    "first after 650 ms: " + (afterDeadline ?? "none")]).joined(separator: "\n")
    }
}

final class PaiCoTests: XCTestCase {
    func testTerminalNote() {
        var task = WorkspaceTask(id: "t", title: "Review", summary: "Checked", status: "blocked")
        task.completion_note = " Ready "
        task.cancel_reason = "Changed"
        XCTAssertNil(task.terminalNote)
        task.status = "done"
        XCTAssertEqual(task.terminalNote, "Ready")
        task.completion_note = "  "
        XCTAssertNil(task.terminalNote)
        task.status = "canceled"
        XCTAssertEqual(task.terminalNote, "Changed")
        task.cancel_reason = " Checked "
        XCTAssertNil(task.terminalNote)
    }

    @MainActor func testRequestUsesCurrentLanguagePreference() async throws {
        let prefs = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let client = HTTPClient(gateway: try Gateway(), transport: MockProtocol.session(),
                                acceptLanguage: { prefs.acceptLanguage })
        defer { MockProtocol.respond = nil }
        for (choice, expected) in [(Language.en, "en-US"), (.zh, "zh-CN"), (.system, Locale.autoupdatingCurrent.identifier(.bcp47))] {
            prefs.language = choice
            MockProtocol.respond = { request in
                XCTAssertEqual(request.value(forHTTPHeaderField: "Accept-Language"), expected)
                XCTAssertEqual(request.value(forHTTPHeaderField: "X-Skiff-Client"), "ios")
                return (200, Data())
            }
            _ = try await client.request("/api/me")
        }
    }

    @MainActor func testJellyAvatarPhotoSaveAndCompatibility() async throws {
        XCTAssertNotNil(Bundle.main.url(forResource: "editor", withExtension: "html"))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        func token(size: Int = 128, color: String = "388DE4") -> String {
            let image = UIGraphicsImageRenderer(size: CGSize(width: size, height: size), format: format)
                .pngData { context in context.fill(CGRect(x: 12, y: 12, width: 80, height: 80)) }
            return "jelly:1:\(color):8:3300:1600:" + image.base64EncodedString()
        }
        let photo = token()
        XCTAssertEqual(SoftAvatarCatalog.shared.transparentScale(photo), 1.18)
        XCTAssertEqual(SoftAvatarCatalog.shared.transparentScale(photo.replacingOccurrences(of: ":8:", with: ":1:")), 1.12)
        let ella = token(color: "6068DE")
        XCTAssertEqual(JellyPhoto.image(ella, ella: true)?.size.width, 128)
        XCTAssertNil(JellyPhoto.image(ella, ella: false))
        for bad in [token(size: 256), token(color: "00aa11"), String(photo.dropLast(12)),
                    photo.replacingOccurrences(of: ":8:", with: ":9:"),
                    photo.replacingOccurrences(of: "3300:", with: "18001:"),
                    photo.replacingOccurrences(of: "1600:", with: "-9001:"),
                    photo + String(repeating: "A", count: 49152), "mascot:ella"] {
            XCTAssertNil(JellyPhoto.image(bad, ella: true))
        }
        let draft = PaiDraft()
        draft.name = " Ella "
        XCTAssertNil(draft.fields(target: "host")["avatar"])
        draft.avatar = ella
        XCTAssertEqual(draft.fields(target: "host")["avatar"], ella)

        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let baseline = try XCTUnwrap(app.workspace.bots.first { !$0.protected })
        var changed = baseline
        changed.avatar = ella
        let rejected = await app.saveBotProfile(changed, baseline: baseline)
        XCTAssertFalse(rejected)
        changed.avatar = photo
        XCTAssertEqual(changed.profileChanges(from: baseline) as? [String: String], ["avatar": photo])
        let saved = await app.saveBotProfile(changed, baseline: baseline)
        XCTAssertTrue(saved)
        let read = try XCTUnwrap(app.workspace.bots.first { $0.id == baseline.id })
        let synced = try JSONDecoder().decode(Bot.self, from: JSONEncoder().encode(read))
        XCTAssertEqual(synced.avatar, photo)
        XCTAssertNotNil(JellyPhoto.image(synced.avatar, ella: synced.protected))
        changed.avatar = "mascot:design"
        let stale = await app.saveBotProfile(changed, baseline: baseline)
        XCTAssertFalse(stale)
        XCTAssertEqual(app.workspace.bots.first { $0.id == baseline.id }?.avatar, photo)
    }

    @MainActor func testJellyWebKitCaptureAndProfileReadback() async throws {
        // Exercise the actual bundled renderer and bridge, then use the resulting
        // token for a complete PATCH / workspace readback on a synthetic account.
        let photo = try await captureJellyPhoto("mascot:narwhal")
        XCTAssertTrue(photo.hasPrefix("jelly:1:388DE4:8:-3300:-1600:"))
        let png = try XCTUnwrap(Data(base64Encoded: String(photo.split(separator: ":").last ?? "")))
        // WebKit canvas exports may include EXIF. Only RGBA pixel chunks can be synced.
        XCTAssertEqual(Array(png[24...25]), [8, 6])
        var offset = 8
        while offset + 12 <= png.count {
            let count = png[offset..<(offset + 4)].reduce(0) { $0 * 256 + Int($1) }
            let type = String(decoding: png[(offset + 4)..<(offset + 8)], as: UTF8.self)
            XCTAssertTrue(["IHDR", "IDAT", "IEND"].contains(type), type)
            offset += 12 + count
        }
        XCTAssertEqual(offset, png.count)
        let fixture = XCTAttachment(string: photo)
        fixture.name = "Jelly WebKit token"
        fixture.lifetime = .keepAlways
        add(fixture)

        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let key = "avatar-fixture"
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: key)
        let lock = NSLock()
        var selected = "mascot:narwhal"
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": key, "user_id": key]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let bot = ["id": HostExample.bot, "name": "Pai", "avatar": lock.withLock { selected }]
                return (200, HostExample.workspace(["bots": [bot], "nodes": [HostExample.phone(localID)]]))
            case "/api/v1/bots/" + HostExample.bot:
                XCTAssertEqual(request.httpMethod, "PATCH")
                let fields = try XCTUnwrap(try JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(fields, ["avatar": photo])
                lock.withLock { selected = fields["avatar"] ?? "" }
                return (204, Data())
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local), store: store,
                           transport: MockProtocol.session(), storage: storage)
        defer { app.resetWorkspace(); MockProtocol.respond = nil }
        await app.setSceneActive(false)
        await app.restore()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        var changed = bot
        changed.avatar = photo
        let saved = await app.saveBotProfile(changed, baseline: bot)
        XCTAssertTrue(saved)
        XCTAssertEqual(app.workspace.bots.first?.avatar, photo)
        lock.withLock { selected = "mascot:design" }
        try await app.reload()
        XCTAssertEqual(app.workspace.bots.first?.avatar, "mascot:design")
    }

    @MainActor func testJellyWebKitRendererFailureFallsBackWithoutSaving() async {
        let failed = expectation(description: "Missing renderer reports an error without saving")
        let editor = JellyAvatarEditor(avatar: "", chinese: true, ella: true, save: { _ in
            XCTFail("Must not write on renderer error")
            return false
        }, cancel: { XCTFail("Unexpected cancel") }, fallback: { failed.fulfill() })
        let view = WKWebView()
        let bridge = editor.makeCoordinator()
        view.navigationDelegate = bridge
        defer { JellyAvatarEditor.dismantleUIView(view, coordinator: bridge) }
        view.loadHTMLString("<html></html>", baseURL: nil)
        await fulfillment(of: [failed], timeout: 8)
    }

    @MainActor func testMemberAvatarSaveUsesOperationToastForFailureAndSuccess() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first { !$0.protected })
        var changed = bot
        changed.avatar = SoftAvatarCatalog.ellaID
        let failed = await app.saveBotProfile(changed, baseline: bot)
        XCTAssertFalse(failed)
        XCTAssertNil(app.error)
        XCTAssertEqual(app.workspace.bots.first { $0.id == bot.id }?.avatar, bot.avatar)
        let failure = try XCTUnwrap(app.currentOperationToast)
        XCTAssertTrue(failure.isError)
        XCTAssertEqual(failure.title_en, "Could not save the avatar. Try again.")
        XCTAssertEqual(failure.displayDurationMs, 4800)
        app.dismissOperationToast()
        XCTAssertNil(app.currentOperationToast)

        changed.avatar = "mascot:scallop"
        let retired = await app.saveBotProfile(changed, baseline: bot)
        XCTAssertFalse(retired)
        app.dismissOperationToast()
        changed.avatar = "mascot:design"
        let saved = await app.saveBotProfile(changed, baseline: bot)
        XCTAssertTrue(saved)
        XCTAssertEqual(app.workspace.bots.first { $0.id == bot.id }?.avatar, changed.avatar)
        XCTAssertEqual(app.currentOperationToast?.title_en, "Pai avatar updated")
        XCTAssertEqual(app.currentOperationToast?.isError, false)
    }

    @MainActor func testDraftEditsPublishOnlyPresenceToWorkspace() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let history = try XCTUnwrap(app.conversations.first)
        let temporary = try XCTUnwrap(app.newChat(history.botID))
        app.draftScope = "typing"
        var changes = 0
        let observation = app.objectWillChange.sink { changes += 1 }
        defer { observation.cancel() }
        for id in [temporary, history.id] {
            changes = 0
            app.setDraftText("你", sessionID: id)
            XCTAssertEqual(changes, 1)
            for text in ["你好", "你好  ", "你好  派派"] { app.setDraftText(text, sessionID: id) }
            XCTAssertEqual(changes, 1)
            XCTAssertEqual(app.draftPreview(for: id), "你好 派派")
            XCTAssertNil(storage.defaults.dictionary(forKey: "typing.text")?[id])
            if id == history.id { try await Task.sleep(for: .milliseconds(350)) }
            let saved = storage.defaults.dictionary(forKey: "typing.text")?[id] as? String
            XCTAssertEqual(saved, id == history.id ? "你好  派派" : nil)
            app.setDraftText("  ", sessionID: id)
            XCTAssertEqual(changes, 2)
            XCTAssertNil(app.draftPreview(for: id))
        }
        app.setDraftText("保留", sessionID: history.id)
        app.flushDrafts()
        XCTAssertEqual(storage.defaults.dictionary(forKey: "typing.text")?[history.id] as? String, "保留")
        app.setDraftText("已发送", sessionID: history.id)
        app.setDraftText("", sessionID: history.id)
        try await Task.sleep(for: .milliseconds(300))
        XCTAssertNil(storage.defaults.dictionary(forKey: "typing.text")?[history.id])
    }

    @MainActor func testUnusedDraftMemoryTabsAndCleanup() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first { app.conversations(for: $0.id).isEmpty && !$0.protected })
        let original = app.conversations
        let id = try XCTUnwrap(app.newChat(bot.id))
        XCTAssertNotNil(id.range(of: "^[0-9a-f]{32}$", options: .regularExpression))
        app.setDraftText("secret memory only", sessionID: id)
        XCTAssertEqual(app.newChat(bot.id), id)
        XCTAssertNil(app.draftFocusRequest, "Creating a draft alone must not raise the keyboard")
        app.requestDraftFocus(id)
        let firstFocus = try XCTUnwrap(app.draftFocusRequest)
        XCTAssertFalse(app.consumeDraftFocus(firstFocus, selected: "history"))
        XCTAssertEqual(app.draftFocusRequest, firstFocus)
        app.requestDraftFocus(id)
        let repeatedFocus = try XCTUnwrap(app.draftFocusRequest)
        XCTAssertEqual(repeatedFocus.targetDraftID, id)
        XCTAssertGreaterThan(repeatedFocus.token, firstFocus.token)
        XCTAssertFalse(app.consumeDraftFocus(firstFocus, selected: id))
        XCTAssertTrue(app.consumeDraftFocus(repeatedFocus, selected: id))
        XCTAssertFalse(app.consumeDraftFocus(repeatedFocus, selected: id))
        XCTAssertNil(app.draftFocusRequest)
        XCTAssertEqual(app.conversations, original)
        XCTAssertTrue(app.sidebarConversations(for: bot.id).isEmpty)
        XCTAssertTrue(app.conversations(for: bot.id).isEmpty)
        XCTAssertNil(app.unsentMessages[id])
        XCTAssertFalse(storage.defaults.dictionaryRepresentation().description.contains("secret memory only"))
        let search = try await app.searchWorkspace(.init(query: "secret memory only", botID: bot.id))
        XCTAssertEqual(search.total, 0)
        XCTAssertTrue(BotChat.showsComposer(for: app.chatConversation(id)))
        let draft = SessionTab(botID: bot.id, sessionID: id)
        let history = try XCTUnwrap(original.first)
        let real = SessionTab(botID: history.botID, sessionID: history.id)
        var tabs = SessionTabs()
        tabs.open(draft, temporary: true)
        XCTAssertEqual(tabs.entries, [draft])
        tabs.open(real)
        XCTAssertFalse(tabs.entries.contains(draft))
        XCTAssertEqual(app.draftText(for: id), "secret memory only")
        tabs.open(draft, temporary: true)
        app.requestDraftFocus(id)
        tabs.close(draft)
        XCTAssertEqual(app.draftText(for: id), "secret memory only")
        app.discardNewChat(id)
        XCTAssertNil(app.draftFocusRequest)
        XCTAssertNil(app.newChatDraft(for: id))
        XCTAssertNil(tabs.active)
        let next = try XCTUnwrap(app.newChat(bot.id))
        XCTAssertNotEqual(next, id)
        XCTAssertEqual(app.draftText(for: next), "")
        let deleted = await app.deleteBot(bot)
        XCTAssertTrue(deleted)
        XCTAssertNil(app.newChatDraft(for: next))
        _ = app.newChat(history.botID)
        await app.signOut()
        XCTAssertTrue(app.newChatDrafts.isEmpty)
    }

    @MainActor func testEmptyComposerDoesNotBecomeADraftAndAttachmentPromotionCountsOnce() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let history = try XCTUnwrap(app.conversations.first)
        app.conversations[0].is_main = true
        let bot = history.botID
        let entry = Destination(id: bot, conversation: nil)
        let empty = try XCTUnwrap(app.newChat(bot, focus: true))
        XCTAssertFalse(app.isPendingNewChat(empty))
        XCTAssertEqual(app.draftFocusRequest?.targetDraftID, empty)
        await app.activateConversation(empty)
        app.setDraftText(" \n\t ", sessionID: empty)
        XCTAssertNil(app.resumableChat(bot))
        XCTAssertEqual(entry.resolvingDraft(in: app)?.conversation, history.id)
        await app.activateConversation(history.id)
        XCTAssertNil(app.newChatDraft(for: empty))
        app.setDraftText("  ", sessionID: history.id)
        XCTAssertNil(app.resumableChat(bot))
        let id = try XCTUnwrap(app.newChat(bot))
        await app.activateConversation(id)
        XCTAssertEqual(app.draftText(for: history.id), "")
        XCTAssertNil(app.draftPreview(for: id))
        app.setDraftText(" 字 ", sessionID: id)
        XCTAssertEqual(app.draftPreview(for: id), "字")
        XCTAssertEqual(app.conversationRows(for: bot).first?.id, id)
        XCTAssertEqual(app.conversationRows(for: bot, sidebar: true).first?.id, id)
        XCTAssertEqual(app.pendingNewChat(bot), id)
        await app.activateConversation(history.id)
        XCTAssertEqual(app.draftText(for: id), " 字 ")
        await app.activateConversation(id)
        app.setDraftText("", sessionID: id)
        XCTAssertNil(app.pendingNewChat(bot))
        XCTAssertFalse(app.conversationRows(for: bot).contains { $0.id == id })
        await app.uploadAttachments([.init(bytes: Data("x".utf8), filename: "x.txt", mime: "text/plain")], botID: bot, sessionID: id)
        XCTAssertEqual(app.pendingNewChat(bot), id)
        XCTAssertEqual(app.sidebarConversations(for: bot).filter { $0.id == id }.count, 1)
        XCTAssertNil(app.draftPreview(for: id))
        let slot = try XCTUnwrap(app.drafts(for: id).first)
        await app.cancelAttachment(slot, sessionID: id)
        XCTAssertNil(app.resumableChat(bot))
        XCTAssertFalse(app.isPendingNewChat(id))
        await app.activateConversation(history.id)
        XCTAssertNil(app.newChatDraft(for: id))
    }

    @MainActor func testMemberReturnKeepsDraftWithoutReplacingMainOrExplicitHistory() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let history = try XCTUnwrap(app.conversations.first)
        let other = try XCTUnwrap(app.workspace.bots.first { $0.id != history.botID })
        let entry = Destination(id: history.botID, conversation: nil)
        let main = try await app.fetchTopics(history.botID).main_session
        XCTAssertNotEqual(main.id, history.id)
        app.setDraftText("  history\ntext  ", sessionID: history.id)
        let draft = try XCTUnwrap(app.newChat(history.botID))
        app.setDraftText("  new\ntext  ", sessionID: draft)
        let second = try XCTUnwrap(app.newChat(other.id))
        XCTAssertNotEqual(second, draft)
        XCTAssertEqual(entry.resolvingDraft(in: app)?.conversation, main.id)
        XCTAssertEqual(app.resumableChat(history.botID), draft)
        XCTAssertEqual(Destination(id: history.botID, conversation: history.id).resolvingDraft(in: app)?.conversation, history.id)
        let historyTab = SessionTab(botID: history.botID, sessionID: history.id)
        let draftTab = SessionTab(botID: history.botID, sessionID: draft)
        var tabs = SessionTabs()
        tabs.select(botID: history.botID, visible: [historyTab, draftTab])
        tabs.open(draftTab, temporary: true)
        tabs.open(historyTab)
        XCTAssertEqual(tabs.entries, [historyTab, draftTab])
        XCTAssertEqual(tabs.active, historyTab)
        XCTAssertEqual(app.newChat(history.botID, focus: true), draft)
        XCTAssertEqual(app.draftFocusRequest?.targetDraftID, draft)
        XCTAssertEqual(app.draftText(for: draft), "  new\ntext  ")
        XCTAssertEqual(app.draftText(for: history.id), "  history\ntext  ")
        app.discardNewChat(draft)
        XCTAssertNil(app.pendingNewChat(history.botID))
        XCTAssertEqual(entry.resolvingDraft(in: app)?.conversation, main.id)
        XCTAssertEqual(app.resumableChat(history.botID), history.id)
        XCTAssertNil(app.pendingNewChat(other.id))
        app.setDraftText("x", sessionID: second)
        XCTAssertEqual(app.pendingNewChat(other.id), second)
        await app.signOut()
        XCTAssertEqual(app.draftText(for: history.id), "")
        XCTAssertNil(app.pendingNewChat(other.id))
    }

    @MainActor func testOptimisticOutboxNativeScreens() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let account = "outbox"
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: account)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible(); MockProtocol.respond = nil }
        let lock = NSLock()
        var requests: [[String: Any]] = []
        var rows: [String: [String: Any]] = [:]
        var retryID = ""
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            if path.hasSuffix("/read") { return (200, Data()) }
            if path.hasSuffix("/messages") {
                let sid = request.url!.deletingLastPathComponent().lastPathComponent
                return (200, MockProtocol.json(["items": lock.withLock { rows[sid]?["messages"] ?? [] }]))
            }
            if path.hasSuffix("/retry") {
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(fields, ["message_id": "failure-persisted"])
                retryID = fields["message_id"]!
                return (200, MockProtocol.json(["session_id": request.url!.deletingLastPathComponent().lastPathComponent]))
            }
            switch path {
            case "/api/v1/bots/\(HostExample.bot)/connectors": return (200, MockProtocol.json([]))
            case "/api/me": return (200, MockProtocol.json(["subject": account, "user_id": account]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace:
                return (200, MockProtocol.json(HostExample.chat(localID)))
            case AppFixture.workspace + "/delta":
                let ids = query(request.url?.query ?? "")["session_ids"]?.components(separatedBy: ",") ?? []
                var delta = HostExample.chat(localID)
                delta["session_ids"] = ids
                delta["sessions"] = lock.withLock { ids.compactMap { rows[$0] } }
                return (200, MockProtocol.json(delta))
            case "/api/v1/bots/\(HostExample.bot)/topics": return (200, HostExample.mainTopics(user: account))
            case "/api/v1/bots/\(HostExample.bot)/chat":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                let id = try XCTUnwrap((fields["new_session_id"] ?? fields["session_id"]) as? String)
                let text = try XCTUnwrap(fields["message"] as? String)
                let key = try XCTUnwrap(fields["client_message_id"] as? String)
                let attempt = lock.withLock { requests.append(fields); return requests.filter { $0["client_message_id"] as? String == key }.count }
                if text == "conflict" { return (409, MockProtocol.json(["code": "SESSION_ID_CONFLICT"])) }
                if text == "setup" { return (409, MockProtocol.json(["code": "HOST_AGENT_UNAVAILABLE"])) }
                if text == "route" { return (409, MockProtocol.json(["execution_route": ["status": "offline", "message": "offline"]])) }
                if ["INTENT_CONFLICT", "INTENT_CANCELED"].contains(text) { return (409, MockProtocol.json(["code": text])) }
                if text == "persisted" {
                    // The accepted input stays sent. The failed assistant reply owns retry.
                    let input: [String: Any] = ["id": text, "role": "user", "content": text, "client_message_id": key,
                                                "status": "sent", "turn_id": "attempt", "created_at": Conversation.now()]
                    let failure: [String: Any] = ["id": "failure-persisted", "role": "assistant", "content": "Unavailable",
                                                  "reply_to_message_id": text, "status": "failed", "turn_id": "attempt", "created_at": Conversation.now()]
                    lock.withLock { rows[id] = ["id": id, "bot_id": HostExample.bot, "status": "idle", "messages": [input, failure],
                                                "title": text, "updated_at": Conversation.now()] }
                    return (503, MockProtocol.json(["session_id": id, "message_id": text, "code": "CLI_NOT_FOUND"]))
                }
                if let status = Int(text) { return (status, MockProtocol.json(["error": "unconfirmed"])) }
                if text == "cancel" { throw URLError(.cancelled) }
                if text == "timeout" { throw URLError(.timedOut) }
                if attempt == 1 && text != "lost" { return (409, MockProtocol.json(["code": "PAI_HOST_OFFLINE", "accepted": false])) }
                let msg: [String: Any] = ["id": "m-" + key, "role": "user", "content": text, "client_message_id": key,
                                           "status": "sent", "created_at": Conversation.now()]
                let row: [String: Any] = ["id": id, "bot_id": HostExample.bot, "status": "idle", "messages": [msg],
                                          "title": text, "updated_at": Conversation.now()]
                lock.withLock { rows[id] = row }
                if text == "lost" { throw URLError(.networkConnectionLost) }
                return (200, MockProtocol.json(["session_id": id, "message_id": msg["id"]!, "queued": false, "session": row, "message": msg]))
            default: XCTFail("Unexpected request \(path)"); return (500, Data())
            }
        }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        func show<V: View>(_ content: V, app: AppState) {
            let root = NavigationStack { content }.environmentObject(prefs).environmentObject(app).environment(\.locale, prefs.locale)
            window.rootViewController = UIHostingController(rootView: root)
            window.makeKeyAndVisible()
        }
        func capture(_ name: String) async throws {
            try await Task.sleep(for: .milliseconds(430))
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = "Outbox-" + name
            attachment.lifetime = .keepAlways
            add(attachment)
        }
        for dark in [false, true] {
            let sceneName = dark ? "Dark" : "Light"
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            prefs.language = dark ? .en : .zh
            let id = try XCTUnwrap(app.newChat(bot.id))
            let text = prefs.text("帮我整理本周的工作进展", "Summarize this week’s updates")
            app.setDraftText(text, sessionID: id)
            let turn = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: text, dispatch: false, agent: nil))
            XCTAssertEqual(app.draftText(for: id), "")
            XCTAssertTrue(app.blocksFirstSend(id))
            XCTAssertFalse(app.conversations.contains { $0.id == id })
            show(BotChat(bot: bot, requestedSession: id), app: app)
            try await capture(sceneName + "-Sending")
            await app.deliver(turn)
            XCTAssertEqual(app.localSends.first?.failure, .hostOffline)
            XCTAssertTrue(app.blocksFirstSend(id))
            try await capture(sceneName + "-Failed")
            let count = requests.count
            await app.networkAvailabilityChanged(false)
            let offline = await app.retrySend(turn.id)
            XCTAssertFalse(offline)
            await app.networkAvailabilityChanged(true)
            try await HostExample.connect(app)
            XCTAssertEqual(requests.count, count)
            XCTAssertTrue(app.localSends.first?.failed == true)
            async let retry = app.retrySend(turn.id)
            let duplicate = await app.retrySend(turn.id)
            let success = await retry
            XCTAssertNotEqual(success, duplicate)
            XCTAssertEqual(requests.count, count + 1)
            XCTAssertTrue(app.localSends.isEmpty)
            XCTAssertEqual(app.chatConversation(id)?.messages.filter { $0.user }.count, 1)
            XCTAssertEqual((requests.last! as NSDictionary), (requests[requests.count - 2] as NSDictionary))
            try await capture(sceneName + "-Confirmed")
            let index = try XCTUnwrap(app.conversations.firstIndex { $0.id == id })
            var queued = try XCTUnwrap(app.conversations[index].messages.first { $0.user })
            queued.status = "failed"
            app.conversations[index].messages = [queued]
            XCTAssertTrue(queued.allowsRetry)
            try await capture(sceneName + "-QueueFailure")
            show(MemberInformation(bot: bot), app: app)
            try await capture(sceneName + "-Host")
        }
        let id = try XCTUnwrap(app.conversations.first?.id)
        let slots = ["b", "a"].map { key in
            AppState.PendingAttachment(filename: key, size: 1, image: false, attachment:
                Attachment(id: key, filename: key, mime_type: "text/plain", size_bytes: 1, kind: "file", content_url: ""))
        }
        let ref = DeviceFileRef(node_id: "desktop", device_name: "Desktop", name: "notes", path: "/notes", size_bytes: 3, is_directory: false)
        app.attachmentDrafts[id] = slots
        app.setDraftText("setup", sessionID: id)
        let rejected = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: "setup", dispatch: false, agent: nil))
        app.setDraftText("next", sessionID: id)
        await app.deliver(rejected)
        app.reconcileDrafts(sessionID: id, attachments: slots.compactMap(\.attachment))
        XCTAssertEqual(app.localSends.first?.slots, slots)
        XCTAssertEqual(app.draftText(for: id), "next")
        XCTAssertTrue(app.drafts(for: id).isEmpty)
        app.discardSend(rejected.id)
        app.setDraftText("", sessionID: id)
        app.attachmentDrafts[id] = slots + [.init(filename: "notes", size: 3, image: false, deviceFile: ref)]
        let first = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: "same", dispatch: false, agent: nil, interrupt: true))
        XCTAssertNil(app.beginSend(bot: bot, conversation: id, message: "same", dispatch: false, agent: nil))
        XCTAssertEqual(app.localSends.count, 1)
        await app.deliver(first)
        app.reconcileDrafts(sessionID: id, attachments: slots.compactMap(\.attachment))
        XCTAssertTrue(app.drafts(for: id).isEmpty)
        await app.retrySend(first.id)
        XCTAssertEqual(requests.last?["attachment_ids"] as? [String], ["b", "a"])
        XCTAssertEqual(requests.last?["delivery"] as? String, "interrupt")
        XCTAssertEqual((requests.last! as NSDictionary), (requests[requests.count - 2] as NSDictionary))
        XCTAssertTrue(app.localSends.isEmpty)
        let second = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: "same", dispatch: false, agent: nil))
        XCTAssertNotEqual(first.id, second.id)
        await app.deliver(second)
        let count = requests.count
        app.discardSend(second.id)
        await app.retrySend(second.id)
        XCTAssertEqual(requests.count, count)
        for text in ["cancel", "timeout", "408", "429", "499", "503"] {
            _ = await app.send(bot: bot, conversation: id, message: text, dispatch: false, agent: nil)
            let failed = try XCTUnwrap(app.localSends.first)
            XCTAssertTrue(failed.failed)
            app.discardSend(failed.id)
        }
        let lost = await app.send(bot: bot, conversation: id, message: "lost", dispatch: false, agent: nil)
        XCTAssertTrue(lost)
        XCTAssertTrue(app.localSends.isEmpty)
        let draft = try XCTUnwrap(app.newChat(bot.id))
        let setup = try XCTUnwrap(app.beginSend(bot: bot, conversation: draft, message: "setup", dispatch: false, agent: nil))
        app.setDraftText("later", sessionID: draft)
        await app.deliver(setup)
        XCTAssertEqual(app.draftText(for: draft), "later")
        XCTAssertEqual(app.localSends.first?.message.content, "setup")
        XCTAssertTrue(app.localSends.first?.failed == true)
        app.discardSend(setup.id)
        app.setDraftText("conflict", sessionID: draft)
        _ = await app.send(bot: bot, conversation: draft, message: "conflict", dispatch: false, agent: nil)
        let replacement = try XCTUnwrap(app.newChat(bot.id))
        XCTAssertEqual(draft, replacement)
        XCTAssertEqual(app.draftText(for: replacement), "conflict")
        for text in ["route", "INTENT_CONFLICT", "INTENT_CANCELED"] {
            app.setDraftText(text, sessionID: id)
            _ = await app.send(bot: bot, conversation: id, message: text, dispatch: false, agent: nil)
            XCTAssertEqual(app.draftText(for: id), text)
            XCTAssertTrue(app.localSends.isEmpty)
        }
        _ = await app.send(bot: bot, conversation: id, message: "persisted", dispatch: false, agent: nil)
        let persisted = try XCTUnwrap(app.chatConversation(id)?.messages.first { $0.id == "persisted" })
        XCTAssertEqual(persisted.status, "sent")
        XCTAssertFalse(persisted.allowsRetry)
        try await app.reload(sessionIDs: [id])
        let failed = try XCTUnwrap(app.chatConversation(id)?.messages.first { $0.reply_to_message_id == persisted.id && $0.replyFailed })
        XCTAssertTrue(app.localSends.isEmpty)
        let posts = requests.count
        _ = await app.retryMessage(sessionID: id, messageID: failed.id)
        XCTAssertEqual(retryID, failed.id)
        XCTAssertEqual(requests.count, posts)
        let old = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: "stale", dispatch: false, agent: nil))
        app.clearAttachmentReferences()
        await app.deliver(old)
        XCTAssertTrue(app.localSends.isEmpty)
        XCTAssertEqual(requests.count, posts)
        for code in ["CLI_AUTH_REQUIRED", "CLI_NOT_FOUND", "CLI_MODEL_UNAVAILABLE", "CLI_QUOTA_EXHAUSTED"] {
            prefs.language = .en
            let en = try XCTUnwrap(prefs.cliHint(code))
            prefs.language = .zh
            XCTAssertNotEqual(en, try XCTUnwrap(prefs.cliHint(code.lowercased())))
        }
    }

    @MainActor func testUnusedDraftWireAdmissionRetryAndEarlyStream() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let account = "draft-account"
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: account)
        let lock = NSLock()
        let reached = expectation(description: "Second draft reached server before response")
        let lookup = expectation(description: "Read original key after lost receipt")
        let release = DispatchSemaphore(value: 0)
        var requests: [[String: Any]] = []
        var rows: [String: [String: Any]] = [:]
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": account, "user_id": account]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace:
                return (200, MockProtocol.json(HostExample.chat(localID)))
            case AppFixture.workspace + "/delta":
                let ids = request.url.flatMap { URLComponents(url: $0, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "session_ids" })?.value }?.components(separatedBy: ",") ?? []
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "same", "session_ids": ids, "sessions": lock.withLock { ids.compactMap { rows[$0] } }]))
            case let path? where path.hasSuffix("/messages"):
                let sent = try XCTUnwrap(lock.withLock { requests.last })
                let id = try XCTUnwrap(sent["session_id"] as? String)
                let key = try XCTUnwrap(sent["client_message_id"] as? String)
                XCTAssertEqual(request.httpMethod, "GET")
                XCTAssertEqual(path, "/api/v1/sessions/\(id)/messages")
                let query = URLComponents(url: try XCTUnwrap(request.url), resolvingAgainstBaseURL: false)?.queryItems
                XCTAssertEqual(query, [URLQueryItem(name: "client_message_id", value: key)])
                lookup.fulfill()
                return (200, MockProtocol.json(["items": [], "has_more": false]))
            case "/api/v1/bots/\(HostExample.bot)/chat":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                let count = lock.withLock { requests.append(fields); return requests.count }
                let initial = fields["new_session_id"] as? String
                let id = try XCTUnwrap(initial ?? fields["session_id"] as? String)
                if initial != nil {
                    XCTAssertNil(fields["session_id"])
                    XCTAssertNotNil(id.range(of: "^[0-9a-f]{32}$", options: .regularExpression))
                    let client = try XCTUnwrap(fields["client_message_id"] as? String)
                    XCTAssertTrue(!client.isEmpty && client.utf8.count <= 128)
                } else { XCTAssertNotNil(fields["client_message_id"] as? String) }
                if count == 1 { return (409, MockProtocol.json(["error": "SESSION_ENGINE_UNAVAILABLE"])) }
                if count == 5 { return (502, Data()) }
                let msg: [String: Any] = ["id": "m\(count)", "role": "user", "content": fields["message"]!,
                                          "client_message_id": fields["client_message_id"]!, "status": count == 2 ? "sent" : "queued"]
                var row: [String: Any] = ["id": id, "bot_id": HostExample.bot, "status": "running", "active_turn_id": "turn", "updated_at": Conversation.now()]
                lock.withLock {
                    row["messages"] = ((rows[id]?["messages"] as? [[String: Any]]) ?? []) + [msg]
                    rows[id] = row
                }
                if count == 4 { reached.fulfill(); _ = release.wait(timeout: .now() + 10) }
                return (count == 2 ? 200 : 202, MockProtocol.json(["session_id": id, "message_id": msg["id"]!, "queued": count != 2, "session": row, "message": msg]))
            default: XCTFail("Unexpected request \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil; release.signal() }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let id = try XCTUnwrap(app.newChat(bot.id))
        app.setDraftText("First", sessionID: id)
        XCTAssertTrue(app.conversations.isEmpty)
        XCTAssertTrue(lock.withLock { requests.isEmpty })
        let rejected = await app.send(bot: bot, conversation: id, message: "First", dispatch: false, agent: nil)
        XCTAssertFalse(rejected)
        XCTAssertEqual(app.draftText(for: id), "First")
        XCTAssertEqual(app.newChat(bot.id), id)
        let accepted = await app.send(bot: bot, conversation: id, message: "First", dispatch: false, agent: nil)
        XCTAssertTrue(accepted)
        XCTAssertNil(app.newChatDraft(for: id))
        XCTAssertNotEqual(lock.withLock { requests[0]["client_message_id"] as? String }, lock.withLock { requests[1]["client_message_id"] as? String })
        let second = await app.send(bot: bot, conversation: id, message: "Second", dispatch: false, agent: nil)
        XCTAssertTrue(second)
        XCTAssertEqual(lock.withLock { requests[2]["session_id"] as? String }, id)
        XCTAssertNil(lock.withLock { requests[2]["new_session_id"] })
        let newID = try XCTUnwrap(app.newChat(bot.id))
        let owner = UUID()
        await app.activateConversation(newID, owner: owner)
        let submitting = Task { await app.send(bot: bot, conversation: newID, message: "Early SSE", dispatch: false, agent: nil) }
        await fulfillment(of: [reached], timeout: 5)
        XCTAssertEqual(app.newChat(bot.id), newID)
        XCTAssertTrue(app.newChatDraft(for: newID)?.submitting == true)
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "1", "type": "chat.stream.start", "user_id": account, "resource_type": "session", "resource_id": newID,
            "occurred_at": Conversation.now(), "payload": ["session_id": newID, "bot_id": bot.id, "turn_id": "turn", "seq": 0]
        ]))
        await app.receiveWorkspaceEvent(event)
        XCTAssertNotNil(app.newChatDraft(for: newID))
        XCTAssertEqual(app.localSends.count, 1)
        app.setDraftText("Early SSE", sessionID: newID)
        var snapshot = app.workspace
        let row = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(lock.withLock { rows[newID]! }))
        snapshot.sessions = app.conversations + [row]
        snapshot.sessionChanges = [newID]
        try await app.applySnapshot(snapshot)
        XCTAssertNil(app.newChatDraft(for: newID))
        XCTAssertTrue(app.localSends.isEmpty)
        XCTAssertEqual(app.draftText(for: newID), "Early SSE")
        XCTAssertEqual(app.activeConversation, newID)
        let another = try XCTUnwrap(app.newChat(bot.id))
        let newerOwner = UUID()
        await app.activateConversation(another, owner: newerOwner)
        app.leaveConversation(newID, owner: owner)
        release.signal()
        let result = await submitting.value
        XCTAssertTrue(result)
        XCTAssertEqual(app.activeConversation, another)
        XCTAssertEqual(app.conversations.filter { $0.id == newID }.count, 1)
        app.setDraftText("identical", sessionID: id)
        let unavailable = await app.send(bot: bot, conversation: id, message: "identical", dispatch: false, agent: nil)
        XCTAssertFalse(unavailable)
        await fulfillment(of: [lookup], timeout: 1)
        XCTAssertEqual(app.draftText(for: id), "")
        let failed = try XCTUnwrap(app.localSends.first)
        XCTAssertTrue(failed.failed)
        let replay = await app.retrySend(failed.id)
        XCTAssertTrue(replay)
        app.setDraftText("identical", sessionID: id)
        let independent = await app.send(bot: bot, conversation: id, message: "identical", dispatch: false, agent: nil)
        XCTAssertTrue(independent)
        let keys = lock.withLock { requests.suffix(3).compactMap { $0["client_message_id"] as? String } }
        XCTAssertEqual(keys.count,3)
        XCTAssertEqual(keys.first,keys.dropFirst().first)
        XCTAssertNotEqual(keys.first,keys.last)
    }

    @MainActor func testUnusedDraftAttachmentShellSingleFlightAndDeltaRemoval() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let account = "attachment-account"
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: account)
        let lock = NSLock()
        let reached = expectation(description: "Shell create started")
        let release = DispatchSemaphore(value: 0)
        var createCount = 0, uploadCount = 0
        var sessionID = ""
        var remoteAttachments: [[String: Any]] = []
        var remoteMessages: [[String: Any]] = []
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": account, "user_id": account]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace:
                return (200, MockProtocol.json(HostExample.chat(localID)))
            case "/api/v1/bots/\(HostExample.bot)/sessions":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                let id = try XCTUnwrap(fields["session_id"] as? String)
                lock.withLock { createCount += 1; sessionID = id }
                reached.fulfill(); _ = release.wait(timeout: .now() + 10)
                return (201, MockProtocol.json(["id": id, "bot_id": HostExample.bot]))
            case "/api/v1/attachments":
                let count = lock.withLock { uploadCount += 1; return uploadCount }
                XCTAssertTrue(String(decoding: body(request), as: UTF8.self).contains(lock.withLock { sessionID }))
                let attachment: [String: Any] = ["id":"a\(count)","filename":"test.txt","mime_type":"text/plain","size_bytes":4,"kind":"file","content_url":"/api/v1/attachments/a\(count)/content"]
                lock.withLock { remoteAttachments.append(attachment) }
                return (201, MockProtocol.json(attachment))
            case "/api/v1/attachments/a1", "/api/v1/attachments/a2":
                let id = request.url?.lastPathComponent
                lock.withLock { remoteAttachments.removeAll { $0["id"] as? String == id } }
                return (204, Data())
            case "/api/v1/bots/\(HostExample.bot)/chat":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(fields["session_id"] as? String, lock.withLock { sessionID })
                XCTAssertNil(fields["new_session_id"])
                XCTAssertNotNil(fields["client_message_id"] as? String)
                XCTAssertEqual(fields["attachment_ids"] as? [String], ["a3"])
                let message: [String: Any] = ["id": "m1", "role": "user", "content": "", "status": "queued", "attachments": lock.withLock { remoteAttachments }]
                let id = lock.withLock { remoteAttachments.removeAll(); remoteMessages = [message]; return sessionID }
                return (202, MockProtocol.json(["session_id": id, "message_id": "m1", "queued": true, "session": ["id": id, "bot_id": HostExample.bot], "message": message]))
            case AppFixture.workspace + "/delta":
                return lock.withLock {
                    let rows: [[String: Any]] = remoteAttachments.isEmpty && remoteMessages.isEmpty ? [] :
                        [["id": sessionID, "bot_id": HostExample.bot, "draft_attachments": remoteAttachments, "messages": remoteMessages]]
                    return (200, MockProtocol.json(["host_schema_version":1,"cursor":"same","session_ids":[sessionID],"sessions":rows]))
                }
            default: XCTFail("Unexpected request \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil; release.signal() }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let id = try XCTUnwrap(app.newChat(bot.id))
        await app.activateConversation(id)
        let input = AppState.UploadInput(bytes: Data("test".utf8), filename: "test.txt", mime: "text/plain")
        await app.uploadAttachments([], botID: bot.id, sessionID: id)
        await app.uploadAttachments(Array(repeating: input, count: 6), botID: bot.id, sessionID: id)
        XCTAssertEqual(lock.withLock { createCount }, 0)
        let first = Task { await app.uploadAttachments([input], botID: bot.id, sessionID: id) }
        await fulfillment(of: [reached], timeout: 5)
        let second = Task { await app.uploadAttachments([input], botID: bot.id, sessionID: id) }
        for _ in 0..<50 where app.drafts(for: id).count < 2 { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(app.drafts(for: id).count, 2)
        XCTAssertTrue(app.conversations.isEmpty)
        release.signal()
        await first.value; await second.value
        XCTAssertEqual(lock.withLock { createCount }, 1)
        XCTAssertEqual(lock.withLock { uploadCount }, 2)
        XCTAssertNil(app.newChatDraft(for: id))
        XCTAssertEqual(app.conversations.map(\.id), [id])
        app.setDraftText("Keep this", sessionID: id)
        XCTAssertEqual(app.newChat(bot.id, focus: true), id, "Uploading is not a send")
        app.leaveConversation(id)
        for slot in app.drafts(for: id) { await app.cancelAttachment(slot, sessionID: id) }
        XCTAssertTrue(app.conversations.isEmpty)
        XCTAssertTrue(app.sidebarConversations(for: bot.id).isEmpty)
        XCTAssertEqual(app.newChat(bot.id), id)
        XCTAssertEqual(app.draftText(for: id), "Keep this")
        XCTAssertNil(app.unsentMessages[id])
        await app.uploadAttachments([input], botID: bot.id, sessionID: id)
        XCTAssertEqual(lock.withLock { createCount }, 1)
        XCTAssertEqual(lock.withLock { uploadCount }, 3)
        let sent = await app.send(bot: bot, conversation: id, message: "", dispatch: false, agent: nil, attachmentIDs: ["a3"])
        XCTAssertTrue(sent)
        XCTAssertNil(app.newChatDraft(for: id))
        XCTAssertTrue(app.conversations.first?.realMessages.contains { $0.id == "m1" } == true)
        XCTAssertNil(app.pendingNewChat(bot.id))
    }
    func testLocalizedBrandDisplayNameInAppBundle() throws {
        let app = Bundle.main
        let data = try Data(contentsOf: app.bundleURL.appendingPathComponent("Info.plist"))
        let plist = try XCTUnwrap(PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any])
        XCTAssertEqual(plist["CFBundleDisplayName"] as? String, "PaiCo")
        XCTAssertEqual(plist["CFBundleName"] as? String, "PaiCo")
        XCTAssertEqual(plist["CFBundleExecutable"] as? String, "PaiCo")
        XCTAssertEqual(app.bundleIdentifier, plist["CFBundleIdentifier"] as? String)
        for (localization, expected) in [("zh-Hans", "派派协作"), ("en", "PaiCo")] {
            let url = try XCTUnwrap(app.url(forResource: "InfoPlist", withExtension: "strings",
                                            subdirectory: nil, localization: localization))
            XCTAssertEqual(url.deletingLastPathComponent().lastPathComponent, localization + ".lproj")
            let strings = try XCTUnwrap(PropertyListSerialization.propertyList(from: Data(contentsOf: url),
                                                                                format: nil) as? [String: String])
            XCTAssertEqual(strings["CFBundleDisplayName"], expected)
            let localizedBundle = try XCTUnwrap(Bundle(url: url.deletingLastPathComponent()))
            XCTAssertEqual(localizedBundle.localizedString(forKey: "CFBundleDisplayName", value: nil, table: "InfoPlist"), expected)
        }
    }

    @MainActor func testBrandAndPaiBusinessCopyInBothLanguages() throws {
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let source = MessageSource(kind: "collaboration", channel: nil, bot_name: nil)
        let notification = UserNotification.preview(name: "QA")
        for chinese in [true, false] {
            p.language = chinese ? .zh : .en
            XCTAssertEqual(p.message(SkiffError.http(403, "forbidden")),
                           chinese ? "当前账号或派派没有访问权限。" : "This account or Pai does not have access.")
            XCTAssertEqual(p.message(SkiffError.skillReferenced([])),
                           chinese ? "技能仍被派派使用，请核对引用后确认。" : "The skill is still used by Pais. Review references and confirm.")
            XCTAssertEqual(source.label(p), chinese ? "来自 其他派派" : "From another Pai")
            XCTAssertEqual(notification.displayTitle(chinese: chinese),
                           chinese ? "删除派派「QA」失败" : "Could not delete Pai QA")
            let recommendation = try XCTUnwrap(RecommendedSkill.preview(chinese: chinese).first { $0.id == "paico-design" })
            XCTAssertEqual(recommendation.name, chinese ? "PaiCo设计风格" : "PaiCo Design Style")
            XCTAssertTrue(recommendation.content?.hasPrefix("# \(recommendation.name)\n") == true)
        }
    }

    @MainActor func testClientUpdateReceiptAndReconnect() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store, transport: MockProtocol.session(), storage: storage)
        _ = try await app.auth.restore()
        let node = try JSONDecoder().decode(Node.self, from: Data(#"{"node_id":"test-node","name":"Studio","online":true,"engines":[],"owned":true,"device_type":"desktop","auto_update":true,"node_update":{"self_update":true,"client_version":"2.1.7","recommended_version":"9.9.9","compatibility":"update_available"}}"#.utf8))
        XCTAssertEqual(node.node_update?.client_version, "2.1.7")
        XCTAssertTrue(node.clientUpdateAvailable)
        app.workspace.nodes = [node]
        var calls = 0
        MockProtocol.respond = { request in
            calls += 1
            XCTAssertEqual(request.httpMethod, "POST")
            XCTAssertEqual(request.url?.path, "/api/v1/nodes/test-node/update")
            XCTAssertNil(request.url?.query)
            XCTAssertEqual(body(request), Data("{}".utf8))
            return (202, MockProtocol.json(["node_id": node.id, "status": "checking"]))
        }
        await app.checkClientUpdate(node)
        XCTAssertEqual(app.workspace.nodes[0].updateStage, "checking")
        XCTAssertFalse(app.workspace.nodes[0].clientUpdateAvailable)
        await app.checkClientUpdate(node)
        XCTAssertEqual(calls, 1)
        var current = node
        for stage in ["checking", "downloading", "verifying", "draining", "installing", "failed", "current"] {
            current.update_status = stage
            XCTAssertEqual(current.updateStage, stage)
            XCTAssertEqual(current.canUpdateClient, ["current", "failed"].contains(stage))
            XCTAssertFalse(current.clientUpdateAvailable)
        }
        current.update_status = "installing"
        current.online = false
        XCTAssertNil(current.updateStage)
        XCTAssertFalse(current.canUpdateClient)
        current.online = true
        current.update_status = nil
        for result in ["updated", "rolled_back"] {
            current.node_update?.result = result
            XCTAssertEqual(current.updateStage, result)
            XCTAssertTrue(current.canUpdateClient)
            XCTAssertFalse(current.clientUpdateAvailable)
        }
        current.device_type = "server"
        XCTAssertFalse(current.canUpdateClient)
        current = node
        current.owned = false
        XCTAssertFalse(current.canUpdateClient)
        current = node
        current.node_update = .init(compatibility: "update_required", self_update: false)
        XCTAssertFalse(current.canUpdateClient)
        XCTAssertFalse(current.clientUpdateAvailable)
        MockProtocol.respond = { _ in (409, MockProtocol.json(["error": "device already updating"])) }
        do {
            try await app.repository.checkClientUpdate(nodeID: node.id)
            XCTFail("Conflict was accepted")
        } catch SkiffError.http(409, "device already updating") {}
        calls = 0
        MockProtocol.respond = { request in
            XCTAssertEqual(request.httpMethod, "POST")
            XCTAssertTrue(request.url?.path.hasPrefix("/api/v1/nodes/test-node/") == true)
            calls += 1
            return (401, MockProtocol.json(["error": "invalid_token"]))
        }
        do {
            try await app.repository.checkClientUpdate(nodeID: node.id)
            XCTFail("Unauthorized update was accepted")
        } catch SkiffError.expired {}
        do {
            _ = try await app.repository.consumeResetCredit(node: node.id, agent: "agent", creditID: "opaque", idempotencyKey: "one")
            XCTFail("Unauthorized redemption was accepted")
        } catch SkiffError.expired {}
        XCTAssertEqual(calls, 2)
    }

    @MainActor func testCodexResetCardsWireAndPreviewRefresh() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let repo = Repository(auth: auth)
        let base = "/api/v1/nodes/test-node/agents/codex-agent/reset-credits"
        var posts = 0
        MockProtocol.respond = { request in
            switch (request.httpMethod, request.url?.path) {
            case ("GET", base):
                return (200, MockProtocol.json(["available_count": 1, "credits": NSNull()]))
            case ("POST", base + "/consume"):
                posts += 1
                let payload = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertTrue(payload["credit_id"] is NSNull)
                XCTAssertEqual(payload["idempotency_key"] as? String, "fixture-key")
                return (200, MockProtocol.json(["outcome": "reset", "available_count": 0, "credits": [], "quota": [
                    "scope": "user", "windows": [["name": "5小时窗口", "used_percent": 0]]
                ]]))
            default: XCTFail("Unexpected route"); return (404, Data())
            }
        }
        let read = try await repo.resetCredits(node: "test-node", agent: "codex-agent")
        XCTAssertEqual(read.available_count, 1)
        XCTAssertNil(read.credits)
        XCTAssertTrue(read.canUse(nil))
        XCTAssertEqual(posts, 0)
        let redeemed = try await repo.consumeResetCredit(node: "test-node", agent: "codex-agent", creditID: nil, idempotencyKey: "fixture-key")
        XCTAssertEqual(posts, 1)
        XCTAssertEqual(redeemed.outcome, .reset)
        XCTAssertEqual(redeemed.summary?.available_count, 0)
        XCTAssertEqual(redeemed.quota?.windows?.first?.used_percent, 0)
        for raw in ["reset", "nothingToReset", "noCredit", "alreadyRedeemed"] {
            let response = try JSONDecoder().decode(CodexResetResult.self, from: MockProtocol.json(["outcome": raw]))
            XCTAssertEqual(response.outcome.rawValue, raw)
            XCTAssertNil(response.summary)
        }
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
        let agent = try XCTUnwrap(node.registeredAgents.first { $0.engine == "codex" })
        let cards = try await app.resetCredits(nodeID: node.id, agentID: agent.id)
        XCTAssertEqual(cards.available_count, 2)
        let card = try XCTUnwrap(cards.credits?.first)
        XCTAssertFalse(cards.canUse(nil))
        XCTAssertTrue(cards.canUse(card.id))
        var unavailable = card
        unavailable.expires_at = 1
        XCTAssertFalse(unavailable.available)
        var invalid = CodexResetCredits(available_count: 1, credits: [unavailable])
        XCTAssertFalse(invalid.canUse(nil))
        XCTAssertFalse(invalid.canUse(card.id))
        unavailable.expires_at = nil
        unavailable.status = "redeemed"
        invalid.credits = [unavailable]
        XCTAssertFalse(invalid.canUse(card.id))
        XCTAssertFalse(invalid.canUse(nil))
        invalid.credits = []
        XCTAssertFalse(invalid.canUse(nil))
        invalid = .init(available_count: 0, credits: nil)
        XCTAssertFalse(invalid.canUse(nil))
        let target = try XCTUnwrap(DeviceMaintenance(app, node, agent))
        XCTAssertNotNil(target.device(in: app))
        let use = try await app.consumeResetCredit(nodeID: node.id, agentID: agent.id, creditID: card.id, idempotencyKey: "one")
        XCTAssertEqual(use.outcome, .reset)
        XCTAssertEqual(use.available_count, 1)
        let refreshed = try XCTUnwrap(app.workspace.nodes.first { $0.id == node.id }?.registeredAgents.first { $0.id == agent.id })
        XCTAssertTrue(refreshed.quota?.windows?.allSatisfy { $0.used_percent == 0 } == true)
        let duplicate = try await app.consumeResetCredit(nodeID: node.id, agentID: agent.id, creditID: card.id, idempotencyKey: "one")
        XCTAssertEqual(duplicate, use)
        let already = try await app.consumeResetCredit(nodeID: node.id, agentID: agent.id, creditID: card.id, idempotencyKey: "two")
        XCTAssertEqual(already.outcome, .alreadyRedeemed)
        let nothing = try await app.consumeResetCredit(nodeID: node.id, agentID: agent.id, creditID: nil, idempotencyKey: "three")
        XCTAssertEqual(nothing.outcome, .nothingToReset)
        let noCard = try await app.consumeResetCredit(nodeID: node.id, agentID: agent.id, creditID: "missing", idempotencyKey: "four")
        XCTAssertEqual(noCard.outcome, .noCredit)
        app.workspace.account?.subject = "other"
        XCTAssertNil(target.device(in: app))
        app.workspace.account?.subject = target.subject
        app.workspace.nodes.removeAll { $0.id == node.id }
        XCTAssertNil(target.device(in: app))
        XCTAssertThrowsError(try app.resetCardAgent(nodeID: "cloud", agentID: agent.id))
    }
    @MainActor func testConnectorDefaultTopicAndFallback() async throws {
        let app = AppState(preferences: Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults), store: MemoryStore())
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.secretary).id
        let topic = try await app.createTopic(bot, title: "收件")
        var draft = ConnectorDraft(.feishu)
        draft.name = "Inbox"
        draft.account = "fixture"
        draft.secret = "test-only-password"
        draft.defaultTopicID = topic
        let row = try await app.saveMemberConnector(bot, draft: draft, baseline: nil).connector
        func receive() -> String? {
            app.receivePreviewIM(botID: bot, connectorID: row.id, externalChat: "test", senderID: "guest", text: "Review")
        }
        XCTAssertEqual(receive(), topic)
        var change = ConnectorDraft(.feishu, source: row)
        XCTAssertTrue(change.fields(from: row).isEmpty)
        change.defaultTopicID = ""
        XCTAssertEqual(change.fields(from: row) as? [String: String], ["default_topic_id": ""])
        let cleared = try await app.saveMemberConnector(bot, draft: change, baseline: row).connector
        let main = try XCTUnwrap(receive())
        XCTAssertEqual(app.mainSession(bot)?.id, main)
        change.defaultTopicID = topic
        _ = try await app.saveMemberConnector(bot, draft: change, baseline: cleared)
        try await app.setArchived(XCTUnwrap(app.chatConversation(topic)), true)
        try await app.setArchived(XCTUnwrap(app.chatConversation(topic)), false)
        XCTAssertEqual(receive(), main)
        let reset = try XCTUnwrap(app.memberConnectors(bot).first { $0.id == row.id })
        XCTAssertEqual(reset.topic_unavailable, true)
        _ = try await app.saveMemberConnector(bot, draft: change, baseline: reset)
        await app.deleteConversation(try XCTUnwrap(app.chatConversation(topic)))
        XCTAssertEqual(receive(), main)
    }

    @MainActor func testMemberConnectorWritesDoNotLeakCredentialsAndPreserveHistory() async throws {
        let app = AppState(preferences: Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults), store: MemoryStore())
        await app.startPreview()
        let owner = try XCTUnwrap(app.workspace.secretary)
        for kind in ConnectorKind.allCases {
            var draft = ConnectorDraft(kind)
            draft.name = "Release"
            draft.account = "bot123"
            draft.secret = "test-only-password"
            draft.senders = "first, second\nthird"
            let created = try await app.saveMemberConnector(owner.id, draft: draft, baseline: nil)
            let row = created.connector
            XCTAssertEqual(row.bot_id, owner.id)
            XCTAssertTrue(app.memberConnectors(owner.id).contains(row))
            XCTAssertFalse(app.memberConnectors("preview-member").contains(row))
            XCTAssertFalse(String(decoding: try JSONEncoder().encode(row), as: UTF8.self).contains(draft.secret))
            if kind == .webhook {
                XCTAssertNotNil(created.secret)
                var edit = ConnectorDraft(kind, source: row)
                edit.inbound = false
                XCTAssertFalse(edit.valid)
                edit.outbound = true
                XCTAssertFalse(edit.valid)
                edit.target = "https://example.test/events"
                edit.events = ["bot.send"]
                edit.outboundSecret = "outbound-test"
                let outbound = try await app.saveMemberConnector(owner.id, draft: edit, baseline: row)
                XCTAssertEqual(outbound.connector.config.events, ["bot.send"])
                XCTAssertEqual(outbound.connector.config.has_outbound_secret, true)
                var both = ConnectorDraft(kind, source: outbound.connector)
                both.clearSecret = true
                both.inbound = true
                both.reply = true
                let updated = try await app.saveMemberConnector(owner.id, draft: both, baseline: outbound.connector).connector
                XCTAssertEqual(updated.config.reply_callback, true)
                XCTAssertEqual(updated.config.has_outbound_secret, false)
                let rotated = try await app.rotateConnectorSecret(updated, proposed: "provider-secret")
                XCTAssertEqual(rotated.secret, "provider-secret")
                XCTAssertEqual(rotated.connector.config.inbound_url, row.config.inbound_url)
            } else {
                XCTAssertNil(created.secret)
                XCTAssertEqual(row.config.allowed_senders, ["first", "second", "third"])
                func receive(_ message: String) throws -> String {
                    try XCTUnwrap(app.receivePreviewIM(botID: owner.id, connectorID: row.id, externalChat: "release",
                                                       senderID: "second", text: message))
                }
                XCTAssertNil(app.receivePreviewIM(botID: owner.id, connectorID: row.id, externalChat: "release", senderID: "other", text: "Denied"))
                let first = try receive("Start")
                XCTAssertEqual(try receive("Follow up"), first)
                app.revealConversation(first)
                let previous = try XCTUnwrap(app.conversations.first { $0.id == first })
                XCTAssertEqual(previous.is_main, true)
                let closed = await app.closeConnectorConversation(previous)
                XCTAssertFalse(closed)
                XCTAssertFalse(app.recentTopics(owner.id).contains { $0.id == first })
                let next = try receive("New window")
                XCTAssertEqual(next, first)
                let chat = try XCTUnwrap(app.chatConversation(first))
                XCTAssertEqual(chat.messages.suffix(3).map(\.content), ["Start", "Follow up", "New window"])
                XCTAssertEqual(chat.messages.last?.source?.channel, kind.rawValue)
                XCTAssertNil(chat.closed_at)
                XCTAssertTrue(ConnectorDraft(kind, source: row).fields(from: row).isEmpty)
                var renamed = ConnectorDraft(kind, source: row)
                renamed.name = "New name"
                XCTAssertEqual(renamed.fields(from: row) as? [String: String], ["name": "New name"])
            }
            let latest = try XCTUnwrap(app.memberConnectors(owner.id).first { $0.id == row.id })
            try await app.testMemberConnector(latest)
            XCTAssertEqual(app.memberConnectors(owner.id).first { $0.id == row.id }?.last_test_ok, true)
            try await app.setConnectorEnabled(latest, enabled: false)
            XCTAssertEqual(app.memberConnectors(owner.id).first { $0.id == row.id }?.enabled, false)
            try await app.deleteMemberConnector(row)
            XCTAssertFalse(app.memberConnectors(owner.id).contains { $0.id == row.id })
        }
    }

    @MainActor func testMemberConnectorHTTPPathsAndIdempotentClose() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let key = "connector-contract"
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: key)
        let owner = Bot(id: HostExample.bot, name: "Owner")
        let row = Connector(id: "hook", bot_id: owner.id, kind: .webhook, name: "Release", enabled: true,
                            configured: true, status: "configured", config: .init(inbound_enabled: true, outbound_enabled: false))
        let wire = try XCTUnwrap(try JSONSerialization.jsonObject(with: JSONEncoder().encode(row)) as? [String: Any])
        var paths = [String]()
        var lostCreate = false
        let lock = NSLock()
        MockProtocol.respond = { req in
            let path = req.url!.path
            if path.contains("/connectors") || path.hasSuffix("/close") { lock.withLock { paths.append((req.httpMethod ?? "") + " " + path) } }
            let base = "/api/v1/bots/\(HostExample.bot)/connectors"
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": key, "user_id": key]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let bot = try JSONSerialization.jsonObject(with: JSONEncoder().encode(owner))
                var payload: [String: Any] = ["bots": [bot], "nodes": [["node_id": localID, "name":"Phone", "online":true, "engines":[]]],
                                               "sessions": [["bot_id":HostExample.bot,"id":"s","connector_kind":"webhook","title":"History"]]]
                for key in ["tasks","skills","workers","connectors"] { payload[key] = [] }
                return (200, HostExample.workspace(payload))
            case base where req.httpMethod == "GET": return (200, MockProtocol.json([wire]))
            case base:
                if lock.withLock({ lostCreate }) { return (503, Data()) }
                let fields = try XCTUnwrap(try JSONSerialization.jsonObject(with: body(req)) as? [String: Any])
                XCTAssertEqual((fields["config"] as? [String: Any])?["inbound_enabled"] as? Bool, true)
                return (201, MockProtocol.json(wire.merging(["inbound_secret":"one-time"]) { _, new in new }))
            case base + "/hook" where req.httpMethod == "DELETE": return (204, Data())
            case base + "/hook": return (200, MockProtocol.json(wire.merging(["enabled":false]) { _, new in new }))
            case base + "/hook/test": return (200, MockProtocol.json(["ok":true,"message":"ok","status":"connected","tested_at":Conversation.now()]))
            case base + "/hook/status": return (200, MockProtocol.json(["enabled":true,"configured":true,"status":"connected","last_test_ok":true,"last_tested_at":Conversation.now()]))
            case base + "/hook/rotate-secret":
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(req)) as? [String:String], ["inbound_secret":"provider-secret"])
                return (200, MockProtocol.json(wire.merging(["inbound_secret":"provider-secret"]) { _, new in new }))
            case "/api/v1/sessions/s/close": return (200, MockProtocol.json(["id":"s","bot_id":HostExample.bot,"connector_kind":"webhook","closed_at":"2026-12-01T12:00:00Z"]))
            default: XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false)
        await app.restore()
        try await app.loadConnectors(owner.id)
        XCTAssertEqual(app.memberConnectors(owner.id).map(\.id), [row.id])
        var draft = ConnectorDraft(.webhook)
        draft.name = row.name
        let response = try await app.saveMemberConnector(owner.id, draft: draft, baseline: nil)
        XCTAssertEqual(response.secret, "one-time")
        try await app.setConnectorEnabled(row, enabled: false)
        try await app.testMemberConnector(row)
        _ = try await app.rotateConnectorSecret(row, proposed: "provider-secret")
        let session = try XCTUnwrap(app.conversations.first)
        let closed = await app.closeConnectorConversation(session)
        XCTAssertTrue(closed)
        let history = try XCTUnwrap(app.conversations.first)
        XCTAssertEqual(history.title, "History")
        XCTAssertNotNil(history.closed_at)
        let again = await app.closeConnectorConversation(history)
        XCTAssertTrue(again)
        try await app.deleteMemberConnector(row)
        XCTAssertEqual(lock.withLock { paths.filter { $0.hasSuffix("/close") }.count }, 1)
        XCTAssertEqual(lock.withLock { paths.count }, 8)
        lock.withLock { lostCreate = true }
        let recovered = try await app.saveMemberConnector(owner.id, draft: draft, baseline: nil)
        XCTAssertEqual(recovered.connector.id, row.id)
        XCTAssertTrue(app.memberConnectors(owner.id).contains(row))
    }

    @MainActor func testConnectorEventRefreshesOwningMember() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: "fixture")
        let lock = NSLock()
        var status = "connecting"
        var snapshots = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":"account"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (503, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let current = lock.withLock { snapshots += 1; return status }
                var bot = Bot(id:HostExample.bot, name:"Owner")
                bot.connectors = [Connector(id:"im", bot_id:bot.id, kind:.wechat, name:"Release", enabled:true, configured:true,
                                            status:current, config:.init(bot_id:"account", has_secret:true))]
                var snapshot: [String:Any] = ["bots":try JSONSerialization.jsonObject(with: JSONEncoder().encode([bot])),
                                               "nodes":[["node_id":localID,"name":"Phone","online":true,"engines":[]]]]
                for key in ["tasks","skills","workers","sessions","connectors"] { snapshot[key] = [] }
                return (200, HostExample.workspace(snapshot))
            default: XCTFail("Unexpected request: " + (request.url?.path ?? "")); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences:prefs, gateway:try Gateway(Gateway.local, clientID:Gateway.localClientID), store:store,
                           transport:MockProtocol.session(), notificationTransport:MockProtocol.session(), storage:storage)
        await app.restore()
        XCTAssertEqual(app.memberConnectors(HostExample.bot).first?.status, "connecting")
        lock.withLock { status = "connected" }
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id":"im-update","type":"connector.updated","user_id":"account","resource_type":"connector","resource_id":"im",
            "occurred_at":Conversation.now(),"payload":["operation":"update"]
        ]))
        await app.receiveWorkspaceEvent(event)
        for _ in 0..<60 where app.memberConnectors(HostExample.bot).first?.status != "connected" { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.memberConnectors(HostExample.bot).first?.status, "connected")
        XCTAssertEqual(lock.withLock { snapshots }, 2)
        await app.setSceneActive(false)
    }

    func testLegacyAllowedReposIsIgnored() throws {
        var fields: [String: Any] = ["node_id": "desktop", "name": "Mac", "online": true, "engines": [], "device_type": "desktop"]
        func decode() throws -> Node { try JSONDecoder().decode(Node.self, from: MockProtocol.json(fields)) }
        let baseline = try decode()
        for legacy: Any in [NSNull(), [], ["/work/one", "/work/two"], ["old": true]] {
            fields["allowed_repos"] = legacy
            XCTAssertEqual(try decode(), baseline)
        }
        let encoded = try JSONSerialization.jsonObject(with: JSONEncoder().encode(decode())) as? [String: Any]
        XCTAssertNil(encoded?["allowed_repos"])
    }

    func testPaiProposalIsNotApproval() throws {
        let raw = #"{"kind":"pai-create","title":"QA","device":"Desk","task_id":"t","activity_id":"a","revision":1,"bot_id":"new"}"#
        let card = try JSONDecoder().decode(QuestionCard.self, from: Data(raw.utf8))
        XCTAssertEqual(card.device, "Desk")
        XCTAssertEqual(card.bot_id, "new")
        let deletion = #"{"id":"a","role":"assistant","content":"","question_card":{"kind":"pai-delete","title":"QA","device":"Desk","task_id":"t","activity_id":"a","revision":1,"target_id":"b"}}"#
        let row = try JSONDecoder().decode(ChatMessage.self, from: Data(deletion.utf8))
        XCTAssertTrue(row.pendingCard)
        XCTAssertFalse(row.isApproval)
        XCTAssertEqual(row.question_card?.target_id, "b")
        XCTAssertNil(card.approval_id)
        XCTAssertNil(card.worker_decision)
    }

    func testWorkerDecisionDecodingAndIndependentPendingCards() throws {
        let permission: [String: Any] = ["worker_id": "worker", "question_id": "first", "kind": "permission", "node_id": "mac", "node_name": "Mac", "title": "Access needed", "summary": "Review", "guide": "Check access", "blocked_path": "/work/report", "options": [["id": "allow", "label": "Continue", "style": "primary"], ["id": "cancel", "label": "Cancel", "style": "danger"]], "allow_custom_input": true]
        let decision: [String: Any] = ["worker_id": "another-worker", "question_id": "second", "kind": "decision", "title": "Choose", "summary": "Which format?", "options": [["id": "pdf", "label": "PDF", "style": "secondary"], ["id": "other", "label": "Other"]]]
        func message(_ id: String, _ payload: [String: Any], status: String? = nil) throws -> ChatMessage {
            var raw: [String: Any] = ["id": id, "role": "assistant", "content": "", "question_card": ["kind": "worker-decision", "worker_decision": payload]]
            if let status { raw["card_status"] = status }
            return try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(raw))
        }
        let first = try message("m1", permission)
        let second = try message("m2", decision)
        XCTAssertEqual(first.question_card?.title, "Access needed")
        XCTAssertEqual(first.workerDecision?.blocked_path, "/work/report")
        XCTAssertEqual(first.workerDecision?.guide, "Check access")
        XCTAssertEqual(first.workerDecision?.node_name, "Mac")
        XCTAssertEqual(first.workerDecision?.options.map(\.style), ["primary", "danger"])
        XCTAssertEqual(first.workerDecision?.allow_custom_input, true)
        XCTAssertEqual(second.workerDecision?.kind, "decision")
        XCTAssertNil(second.workerDecision?.node_id)
        XCTAssertNil(second.workerDecision?.allow_custom_input)
        XCTAssertNil(second.workerDecision?.options.last?.style)
        let existing = try XCTUnwrap(first.workerDecision)
        XCTAssertEqual(existing.optionsIncludingCancellation(cancelLabel: "Cancel task"), existing.options)
        var fallback = try XCTUnwrap(second.workerDecision)
        let supplied = fallback.options
        XCTAssertEqual(fallback.optionsIncludingCancellation(cancelLabel: "取消任务"),
                       supplied + [.init(id: "cancel", label: "取消任务", style: "danger")])
        XCTAssertEqual(fallback.options, supplied, "Fallback is a client action, not a mutation of the server card")
        for option in [WorkerDecision.Option(id: "reject", label: "Stop"),
                       .init(id: "CANCEL", label: "Stop"),
                       .init(id: "deny_access", label: "Stop", style: "danger")] {
            fallback.options = supplied + [option]
            XCTAssertEqual(fallback.optionsIncludingCancellation(cancelLabel: "Cancel task"), fallback.options)
        }
        fallback.options = supplied + [.init(id: "overwrite", label: "Overwrite", style: "danger")]
        XCTAssertEqual(fallback.optionsIncludingCancellation(cancelLabel: "Cancel task").last?.id, "cancel")
        var session = Conversation(botID: "bot")
        var expired = decision
        expired["question_id"] = "third"
        session.messages = [first, second, try message("m3", expired, status: "expired")]
        XCTAssertEqual(session.pendingWorkerDecisions.map(\.id), ["m1", "m2"])
        XCTAssertEqual(session.pendingCard?.id, "m2")
        session.messages[1].card_status = "confirmed"
        XCTAssertEqual(session.pendingCard?.id, "m1")
        session.messages[0].card_status = "canceled"
        XCTAssertNil(session.pendingCard)
        let worker = try JSONDecoder().decode(SessionWorker.self, from: MockProtocol.json(["id": "worker", "status": "waiting_user"]))
        XCTAssertTrue(worker.active)
        XCTAssertFalse(session.activeWorkers)
        XCTAssertFalse(session.executingWorkers)
    }

    func testTransferICEAndLegacyNotifications() throws {
        let urls = ["turns:turn.example.com:5349?transport=tcp", "turn:turn.example.com:3478?transport=udp"]
        let data = MockProtocol.json(["id": "test", "target_node_id": "device", "file_name": "f", "file_size": 1,
                                      "sha256": "fixture", "status": "connecting",
                                      "ice_servers": [["urls": ["stun:example.com"]], ["urls": urls, "username": "user", "credential": "fixture"]]])
        let record = try JSONDecoder().decode(FileTransfer.self, from: data)
        let servers = DirectICE.servers(record.ice_servers, fallback: [])
        XCTAssertEqual(servers.count, 2)
        XCTAssertEqual(servers.first?.urlStrings, ["stun:example.com"])
        XCTAssertEqual(servers.last?.urlStrings, urls)
        XCTAssertEqual(servers.last?.username, "user")
        XCTAssertEqual(servers.last?.credential, "fixture")
        XCTAssertTrue(DirectICE.servers([], fallback: DirectICE.defaults).isEmpty)
        var notice = UserNotification.preview()
        notice.kind = "transfer.failed"
        notice.message_en = "File transfer failed."
        for reason in ["connection_failed", TransferError.connectionFailed.localizedDescription] {
            notice.message = reason
            XCTAssertEqual(notice.displayMessage(chinese: true), "点对点连接失败，请检查双方网络后重试。")
            XCTAssertEqual(notice.displayMessage(chinese: false), notice.message_en)
        }
    }

    @MainActor func testTransferFailureAPIPayloadAndCandidateTolerance() async throws {
        XCTAssertEqual(DirectICE.defaults, ["stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478"])
        XCTAssertFalse(TransferPeer.accepts(""))
        XCTAssertFalse(TransferPeer.accepts("   "))
        XCTAssertTrue(TransferPeer.accepts("candidate:1 typ relay"))
        let malformed = try JSONDecoder().decode(TransferSignal.self, from: MockProtocol.json(["type": "ice_candidate", "candidate": ["candidate": 1]]))
        XCTAssertNil(malformed.candidate)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let auth = AuthService(gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        var requests: [[String: Any]] = []
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/transfers/fixture/fail")
            XCTAssertEqual(request.httpMethod, "POST")
            requests.append(try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any]))
            return (200, Data())
        }
        let api = DeviceAPI(repository: Repository(auth: auth))
        try await api.fail("fixture", reason: TransferError.handshakeTimeout.localizedDescription, canceled: false)
        try await api.fail("fixture", canceled: true)
        XCTAssertEqual(requests.count, 2)
        XCTAssertEqual(requests[0]["canceled"] as? Bool, false)
        XCTAssertEqual(requests[0]["reason"] as? String, "Direct connection timed out.")
        XCTAssertEqual(requests[1]["canceled"] as? Bool, true)
        XCTAssertNil(requests[1]["reason"])
    }

    @MainActor func testTransferStagesCancelFailureAndToastDeduplication() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let controller = app.transfers
        let file = storage.temporaryDirectory.appendingPathComponent("report.pdf")
        func event(_ id: String, explicitID: Bool = false) throws -> WorkspaceEvent {
            // server/transfers.go emits resource_id and omits both message fields.
            var payload: [String: Any] = ["kind": "transfer.completed",
                "title": "发送完成", "title_en": "Sent report.pdf",
                "resource_type": "transfer", "resource_id": id, "resource_name": "report.pdf"]
            if explicitID {
                payload["resource_id"] = "different-resource"
                payload["transfer_id"] = id
            }
            return try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": UUID().uuidString, "type": "toast", "user_id": "preview",
                "resource_type": "transfer", "resource_id": id, "occurred_at": Conversation.now(), "payload": payload]))
        }
        controller.send(file, target: "preview-mac", targetName: "Mac Studio")
        try await Task.sleep(for: .milliseconds(100))
        let connecting = try XCTUnwrap(controller.records.first)
        XCTAssertEqual(connecting.status, "connecting")
        try await Task.sleep(for: .milliseconds(270))
        XCTAssertEqual(controller.records.first?.status, "transferring")
        XCTAssertEqual(controller.records.first?.progress, 0.5)
        controller.cancel(connecting.id)
        for _ in 0..<20 where controller.working { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertTrue(controller.records.isEmpty)
        XCTAssertTrue(controller.failures.isEmpty)
        XCTAssertNil(controller.toast)

        controller.send(file, target: "preview-mac", targetName: "Mac Studio")
        try await Task.sleep(for: .milliseconds(100))
        let first = try XCTUnwrap(controller.records.first)
        for _ in 0..<30 where controller.working { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(controller.toast?.peerName, "Mac Studio")
        let duplicate = try event(first.id, explicitID: true)
        XCTAssertEqual(duplicate.payload.toast?.completedTransferID, first.id)
        app.applyNotificationEvent(duplicate)
        XCTAssertTrue(app.operationToasts.isEmpty, "Local acknowledgement already displayed this transfer")
        let priorToast = controller.toast?.id

        controller.send(file, target: "preview-mac", targetName: "Mac Studio")
        try await Task.sleep(for: .milliseconds(100))
        let second = try XCTUnwrap(controller.records.first)
        app.applyNotificationEvent(try event(second.id))
        app.applyNotificationEvent(try event(second.id))
        for _ in 0..<30 where controller.working { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.operationToasts.count, 1)
        XCTAssertEqual(controller.toast?.id, priorToast, "SSE completion must not be presented a second time locally")

        let disconnected = DeviceTransferController(storage: storage)
        disconnected.configure(api: nil, nodeID: "fixture", preview: false)
        disconnected.send(file, target: "preview-mac")
        for _ in 0..<20 where disconnected.working { try await Task.sleep(for: .milliseconds(50)) }
        let failure = try XCTUnwrap(disconnected.failures.first)
        XCTAssertEqual(failure.record.target_node_id, "preview-mac")
        XCTAssertEqual(failure.error.localizedDescription, TransferError.connectionFailed.localizedDescription)
        disconnected.dismissFailure(failure.id)
        XCTAssertTrue(disconnected.failures.isEmpty)
        await app.signOut()
    }

    @MainActor func test664RepeatCopy() throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        let board = app.copyPasteboard
        defer { UIPasteboard.remove(withName: board.name) }
        app.showLocalToast(zh: "已保存", en: "Saved", resourceType: "account", resourceID: "profile")
        for deadline: Date? in [nil, .now.addingTimeInterval(60)] {
            for text in ["DEMO-A", "Message", "code"] {
                app.copyText(text, expiresAt: deadline)
                XCTAssertEqual(board.string, text)
                board.string = "B"
                app.copyText(text, expiresAt: deadline)
                XCTAssertEqual(board.string, text)
                let before = board.changeCount
                app.copyText(text, expiresAt: deadline)
                XCTAssertNotEqual(board.changeCount, before)
                XCTAssertEqual(app.currentOperationToast?.title_en, "Copied")
                XCTAssertEqual(app.operationToasts.count, 2)
            }
        }
        app.copyText("expired", expiresAt: .distantPast)
        XCTAssertEqual(board.string, "code")
        XCTAssertTrue(try XCTUnwrap(app.currentOperationToast).isError)
        app.copyText("retry")
        XCTAssertEqual(board.string, "retry")
        XCTAssertEqual(app.currentOperationToast?.title_en, "Copied")
        app.dismissOperationToast()
        XCTAssertEqual(app.currentOperationToast?.title_en, "Saved")
        XCTAssertEqual(app.operationToasts.count, 1)
    }

    @MainActor func test664RepeatToastRefreshesDeadline() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        func copied() {
            app.showLocalToast(zh: "已复制", en: "Copied", resourceType: "message", resourceID: "id", durationMs: 1500)
        }
        copied()
        try await Task.sleep(for: .seconds(1))
        copied()
        try await Task.sleep(for: .seconds(1))
        XCTAssertEqual(app.operationToasts.count, 1)
        try await Task.sleep(for: .seconds(1))
        XCTAssertTrue(app.operationToasts.isEmpty)
    }

    @MainActor func testTransferCompletionToastWindowSwitchAndCleanup() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let existing = scene.windows
        window.rootViewController = UIHostingController(rootView: Color.clear.background {
            ToastWindowHost(state: app, preferences: preferences)
        })
        window.makeKeyAndVisible()
        try await Task.sleep(for: .milliseconds(150))
        let overlay = try XCTUnwrap(scene.windows.first { !existing.contains($0) && $0.windowLevel == .normal + 1 && !$0.isHidden })
        func capture(_ name: String) async throws {
            try await Task.sleep(for: .milliseconds(300))
            XCTAssertTrue(window.isKeyWindow)
            XCTAssertFalse(overlay.isHidden)
            let image = UIGraphicsImageRenderer(bounds: overlay.bounds).image { _ in
                overlay.drawHierarchy(in: overlay.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name
            attachment.lifetime = .keepAlways
            add(attachment)
        }
        let file = storage.temporaryDirectory.appendingPathComponent("report.pdf")
        for dark in [false, true] {
            preferences.appearance = dark ? .dark : .light
            preferences.language = dark ? .zh : .en
            app.transfers.send(file, target: "preview-mac", targetName: "Mac Studio")
            for _ in 0..<60 where app.transfers.working { try await Task.sleep(for: .milliseconds(25)) }
            let transfer = try XCTUnwrap(app.transfers.toast)
            try await capture("Transfer-\(preferences.appearance)")
            app.showLocalToast(zh: "已保存", en: "Saved", resourceType: "account", resourceID: "fixture")
            try await capture("Operation-\(preferences.appearance)")
            app.dismissOperationToast()
            XCTAssertEqual(app.transfers.toast?.id, transfer.id)
            try await Task.sleep(for: .milliseconds(40))
            app.showLocalToast(zh: "已保存", en: "Saved", resourceType: "account", resourceID: "fixture")
            try await Task.sleep(for: .milliseconds(40))
            app.dismissOperationToast()
        }
        await app.signOut()
        XCTAssertNil(app.transfers.toast)
        XCTAssertNil(app.currentOperationToast)
        window.rootViewController = nil
        try await Task.sleep(for: .milliseconds(200))
        XCTAssertTrue(overlay.isHidden)
    }

    @MainActor func testTransferRowsNativeScreensBothAppearances() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        window.frame = scene.coordinateSpace.bounds
        let connecting = FileTransfer(id: "connecting", target_node_id: "Mac", file_name: "report.pdf", file_size: 12_000_000)
        let transferring = FileTransfer(id: "transferring", target_node_id: "Mac", file_name: "slides.key", file_size: 12_000_000, status: "transferring", bytes_transferred: 6_000_000)
        let failure = TransferFailure(record: .init(id: "failed", target_node_id: "Mac", file_name: "archive.zip"), error: TransferError.remoteFailure(TransferError.connectionFailed.localizedDescription))
        for language in [Language.en, .zh] {
            p.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                let root = NavigationStack {
                    Form {
                        Section(p.text("文件传输", "File transfer")) {
                            TransferProgressRow(record: connecting, incoming: false, cancel: {})
                            TransferProgressRow(record: transferring, incoming: false, cancel: {})
                            TransferFailureRow(failure: failure, dismiss: {})
                        }
                    }.navigationTitle("Mac Studio").navigationBarTitleDisplayMode(.inline)
                }.environmentObject(p).environment(\.locale, p.locale)
                let host = UIHostingController(rootView: root)
                window.rootViewController = host
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(300))
                host.view.layoutIfNeeded()
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                }
                let attachment = XCTAttachment(image: image)
                attachment.name = "Native P2P transfer states - \(language.rawValue) - \(style == .dark ? "Dark" : "Light")"
                attachment.lifetime = .keepAlways
                add(attachment)
            }
        }
    }

    @MainActor func testNotificationWithoutRetryAndTabletNavigationContract() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        var notice = UserNotification.preview()
        notice.kind = "transfer.failed"; notice.resource_type = "transfer"; notice.retry_action = ""
        let raw = try JSONSerialization.jsonObject(with: JSONEncoder().encode(notice))
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "transfer-failure", "type": "notification.created", "user_id": "preview",
            "resource_type": "transfer", "resource_id": notice.id, "occurred_at": Conversation.now(), "payload": raw]))
        app.applyNotificationEvent(event)
        XCTAssertFalse(notice.canRetry)
        XCTAssertTrue(app.hasPendingNotifications)
        await app.retryNotification(notice)
        XCTAssertEqual(app.pendingNotifications, [notice])
        await app.dismissNotification(notice)
        XCTAssertFalse(app.hasPendingNotifications)
        XCTAssertEqual(Area.phoneTabs, [.bots, .nodes, .notifications, .me])
        XCTAssertFalse(Area.tabletAreas.contains(.me))
        XCTAssertFalse(Area.tabletAreas.contains(.notifications))
        await app.signOut()
    }

    func testRegionPreferences() throws {
        let profile = try JSONDecoder().decode(UserProfile.self, from: Data(#"{"user_id":"sample","preferred_locale":"zh-Hans","preferred_timezone":"Asia/Shanghai","default_locale":"en-US","default_timezone":"America/Los_Angeles"}"#.utf8))
        XCTAssertEqual(profile.regionLanguage, .zh)
        XCTAssertEqual(profile.scheduleTimezone, "Asia/Shanghai")
        XCTAssertEqual(RegionChange.language(.en).value, "en-US")
        XCTAssertEqual(RegionChange.timezone(nil).field, "preferred_timezone")
        XCTAssertNil(RegionChange.language(.system).value)
    }

    func testScheduleFailureSummary() {
        let error = "模型服务暂时不可用 / Model service unavailable"
        XCTAssertEqual(scheduleFailure(error, chinese: true), "模型服务暂时不可用，请稍后重试。")
        XCTAssertEqual(scheduleFailure(error, chinese: false), "Model service unavailable. Try again later.")
        XCTAssertEqual(scheduleFailure("No access / 无权限", chinese: false), "No access · Try again later.")
        XCTAssertFalse(scheduleFailure("ERR_UNKNOWN", chinese: true).contains("ERR"))
    }

    func testScheduleFrequencyInBothLanguages() throws {
        var task = try XCTUnwrap(ScheduledTask.preview(chinese: false).first)
        task.timezone = "Asia/Shanghai"
        XCTAssertEqual(task.frequency(chinese: true), "每天 09:00 · Asia/Shanghai")
        XCTAssertEqual(task.frequency(chinese: false), "Daily at 09:00 · Asia/Shanghai")
        task.cron_expr = "30 8 * * 1-5"
        XCTAssertEqual(task.frequency(chinese: true), "每个工作日 08:30 · Asia/Shanghai")
        XCTAssertEqual(task.frequency(chinese: false), "Weekdays at 08:30 · Asia/Shanghai")
        task.cron_expr = "0 0,12 * * *"
        XCTAssertTrue(task.frequency(chinese: false).contains("00:00, 12:00"))
        task.cron_expr = "15 10 1 * *"
        XCTAssertTrue(task.frequency(chinese: true).contains("每月 1 日"))
        XCTAssertTrue(task.frequency(chinese: false).contains("Monthly on day 1"))
        task.cron_expr = "15 10 */2 * 1"
        XCTAssertTrue(task.frequency(chinese: true).contains("且为星期一"))
        XCTAssertTrue(task.frequency(chinese: false).contains("and Monday"))
        task.schedule_kind = "interval"
        task.interval_seconds = 43200
        XCTAssertEqual(task.frequency(chinese: true), "每 12 小时")
        XCTAssertEqual(task.frequency(chinese: false), "Every 12 hours")
        task.interval_seconds = 90000
        XCTAssertEqual(task.frequency(chinese: true), "每 1 天 1 小时")
        XCTAssertEqual(task.frequency(chinese: false), "Every 1 day 1 hour")
        task.schedule_kind = "once"
        task.run_at = "2026-12-07T01:30:00.123Z"
        XCTAssertEqual(task.frequency(chinese: true, compact: true), "单次 · 12-07 09:30")
        XCTAssertEqual(task.frequency(chinese: false, compact: true), "Once · 12-07 09:30")
        XCTAssertTrue(task.frequency(chinese: true).contains("9:30"))
        XCTAssertTrue(task.frequency(chinese: false).contains("9:30"))
        XCTAssertTrue(task.frequency(chinese: true).hasPrefix("单次"))
        XCTAssertTrue(task.frequency(chinese: false).hasPrefix("Once"))
        XCTAssertNil(task.dateLabel(nil, chinese: true))
        XCTAssertNil(task.dateLabel("invalid", chinese: false))
    }

    @MainActor func testSchedulePreviewManagementAndDedicatedConversation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let active = try XCTUnwrap(app.workspace.schedules.first(where: \.active))
        let paused = try XCTUnwrap(app.workspace.schedules.first(where: { $0.status == "paused" }))
        let completed = try XCTUnwrap(app.workspace.schedules.first(where: \.completed))
        XCTAssertEqual(app.workspace.activeScheduleCount, 1)
        XCTAssertNotEqual(active.creator_bot_id, active.executor_bot_id)
        XCTAssertFalse(paused.last_error.isEmpty)
        XCTAssertEqual(Area.phoneTabs, [.bots, .nodes, .notifications, .me])
        XCTAssertFalse(Area.tabletAreas.contains(.schedules))
        let stop = await app.setScheduleEnabled(active.id, enabled: false)
        XCTAssertTrue(stop)
        XCTAssertEqual(app.currentOperationToast?.title_en, "Schedule paused")
        app.dismissOperationToast()
        XCTAssertEqual(app.workspace.activeScheduleCount, 0)
        XCTAssertNil(app.workspace.schedules.first { $0.id == active.id }?.next_run_at)
        let resume = await app.setScheduleEnabled(paused.id, enabled: true)
        XCTAssertTrue(resume)
        XCTAssertEqual(app.currentOperationToast?.title_en, "Schedule enabled")
        app.dismissOperationToast()
        XCTAssertEqual(app.workspace.activeScheduleCount, 1)
        XCTAssertEqual(app.workspace.schedules.first { $0.id == paused.id }?.last_error, "")
        let resumeCompleted = await app.setScheduleEnabled(completed.id, enabled: true)
        XCTAssertFalse(resumeCompleted)
        XCTAssertTrue(app.currentOperationToast?.isError == true)
        app.dismissOperationToast()
        app.openScheduleConversation(active.id)
        XCTAssertEqual(app.navigationRequest, Destination(id: active.executor_bot_id, conversation: active.session_id))
        XCTAssertTrue(app.sidebarConversations(for: active.executor_bot_id).contains { $0.id == active.session_id })
        let run = await app.runSchedule(active.id)
        XCTAssertTrue(run)
        XCTAssertEqual(app.currentOperationToast?.kind, "schedule.run")
        XCTAssertTrue(app.workspace.schedules.first { $0.id == active.id }?.running == true)
        let repeatRun = await app.runSchedule(active.id)
        XCTAssertFalse(repeatRun)
        try await Task.sleep(for: .seconds(2.2))
        XCTAssertEqual(app.workspace.schedules.first { $0.id == active.id }?.last_run_status, "succeeded")
        let delete = await app.deleteSchedule(active.id)
        XCTAssertTrue(delete)
        XCTAssertFalse(app.workspace.schedules.contains { $0.id == active.id })
        XCTAssertTrue(app.conversations.contains { $0.id == active.session_id })
    }

    @MainActor func testScheduleRESTManagementContract() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let vault = MemoryStore()
        vault.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: gateway.origin, subject: "fixture")
        var task = try XCTUnwrap(ScheduledTask.preview(chinese: false).first)
        task.executor_bot_id = HostExample.bot
        let sessionID = try XCTUnwrap(task.session_id)
        let chat = Conversation(id: sessionID, botID: task.executor_bot_id)
        var requested: [String] = []
        func raw<T: Encodable>(_ value: T) throws -> Any {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let path = request.url!.path
            switch (request.httpMethod!, path) {
            case ("GET", "/api/me"): return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case ("POST", "/api/v1/nodes/register-device"): return (200, Data())
            case ("GET", "/api/v1/transfers"): return (200, MockProtocol.json([]))
            case ("GET", AppFixture.workspace), ("GET", AppFixture.workspace + "/delta"):
                var snapshot: [String: Any] = [
                    "nodes": [["node_id": localID, "name": "Local", "online": true, "engines": []]],
                    "bots": try raw([Bot(id: task.executor_bot_id, name: task.executor_bot_name)]),
                    "sessions": try raw([chat]), "schedules": try raw([task]),
                    "schedule_limits": ["max_active": 7, "min_interval_hours": 12]
                ]
                for key in ["tasks", "skills", "workers", "connectors"] { snapshot[key] = [] }
                return (200, HostExample.workspace(snapshot))
            case ("PATCH", "/api/v1/schedules/" + task.id):
                let data = try JSONSerialization.jsonObject(with: body(request)) as? [String: Bool]
                XCTAssertEqual(data, ["enabled": false])
                var paused = task; paused.enabled = false; paused.status = "paused"; paused.next_run_at = nil
                requested.append("patch")
                return (200, try JSONEncoder().encode(paused))
            case ("POST", "/api/v1/schedules/" + task.id + "/run"):
                requested.append("run")
                return (202, MockProtocol.json(["status": "accepted", "schedule_id": task.id]))
            case ("DELETE", "/api/v1/schedules/" + task.id):
                requested.append("delete")
                return (204, Data())
            default: XCTFail("Unexpected request: \(request.httpMethod!) \(path)"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: gateway, store: vault, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertEqual(app.workspace.schedules, [task])
        XCTAssertEqual(app.workspace.scheduleLimits.max_active, 7)
        app.openScheduleConversation(task.id)
        XCTAssertEqual(app.navigationRequest, Destination(id: task.executor_bot_id, conversation: sessionID))
        let pause = await app.setScheduleEnabled(task.id, enabled: false)
        XCTAssertTrue(pause)
        XCTAssertEqual(app.currentOperationToast?.title_en, "Schedule paused")
        app.dismissOperationToast()
        XCTAssertEqual(app.workspace.activeScheduleCount, 0)
        let run = await app.runSchedule(task.id)
        XCTAssertTrue(run)
        XCTAssertEqual(app.currentOperationToast?.kind, "schedule.run")
        let deleted = await app.deleteSchedule(task.id)
        XCTAssertTrue(deleted)
        XCTAssertTrue(app.workspace.schedules.isEmpty)
        XCTAssertEqual(app.conversations.map(\.id), [sessionID])
        XCTAssertEqual(requested, ["patch", "run", "delete"])
    }

    @MainActor func testScheduleEventIndependentlyInvalidatesWorkspaceWithoutPolling() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let vault = MemoryStore()
        vault.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let nodeID = DeviceIdentity.id(installation: preferences.installationID, origin: gateway.origin, subject: "fixture")
        let task = try XCTUnwrap(ScheduledTask.preview(chinese: false).first)
        var updated = task; updated.running_at = Conversation.now()
        let lock = NSLock()
        var schedules: [ScheduledTask] = [task]
        var snapshotCount = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (503, Data()) // No ready/reconnect snapshot can mask the domain event.
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                var payload: [String: Any] = ["nodes": [["node_id": nodeID, "name": "Local", "online": true, "engines": []]]]
                for key in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[key] = [] }
                let current = lock.withLock { snapshotCount += 1; return schedules }
                payload["schedules"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(current))
                return (200, HostExample.workspace(payload))
            default: XCTFail("Unexpected request: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: preferences, gateway: gateway, store: vault, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        XCTAssertEqual(app.workspace.schedules, [task])
        XCTAssertEqual(lock.withLock { snapshotCount }, 1)
        lock.withLock { schedules = [updated] }
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertEqual(app.workspace.schedules, [task], "Idle workbench must not poll for schedule changes")
        func event(_ id: String, _ operation: String) throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": id, "type": "schedule.updated", "user_id": "account", "resource_type": "schedule",
                "resource_id": task.id, "occurred_at": Conversation.now(), "payload": ["operation": operation]
            ]))
        }
        await app.receiveWorkspaceEvent(try event("1", "update"))
        for _ in 0..<60 where app.workspace.schedules != [updated] { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.workspace.schedules, [updated])
        XCTAssertEqual(lock.withLock { snapshotCount }, 2)
        lock.withLock { schedules = [] }
        await app.receiveWorkspaceEvent(try event("2", "delete"))
        for _ in 0..<60 where !app.workspace.schedules.isEmpty { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertTrue(app.workspace.schedules.isEmpty)
        XCTAssertEqual(lock.withLock { snapshotCount }, 3)
        await app.setSceneActive(false)
    }

    @MainActor func testBrandIconFollowsColorScheme() {
        XCTAssertEqual(SkiffMark.imageName(for: .light), "BrandIconLight")
        XCTAssertEqual(SkiffMark.imageName(for: .dark), "BrandIconDark")
    }

    @MainActor func testAppIconAssetsAndBundleMetadata() throws {
        let appID = try XCTUnwrap(Bundle.main.bundleIdentifier)
        XCTAssertEqual(Bundle(for: PaiCoTests.self).bundleIdentifier, appID + ".tests")
        let data = try Data(contentsOf: Bundle.main.bundleURL.appendingPathComponent("Info.plist"))
        let plist = try XCTUnwrap(PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any])
        for key in ["CFBundleIcons", "CFBundleIcons~ipad"] {
            let icons = try XCTUnwrap(plist[key] as? [String: Any])
            XCTAssertTrue((icons["CFBundleAlternateIcons"] as? [String: Any] ?? [:]).isEmpty, key)
            let primary = try XCTUnwrap(icons["CFBundlePrimaryIcon"] as? [String: Any])
            XCTAssertEqual(primary["CFBundleIconName"] as? String, "AppIcon")
            XCTAssertFalse(try XCTUnwrap(primary["CFBundleIconFiles"] as? [String]).isEmpty)
        }
        XCTAssertNil(UIImage(named: "BrandIconIndigo"))
        func assertIconDimensions(_ image: CGImage, name: String) {
            XCTAssertEqual(image.width, 1024, name)
            XCTAssertEqual(image.height, 1024, name)
            XCTAssertEqual(image.bitsPerComponent, 8, name)
            XCTAssertEqual(image.colorSpace?.model, .rgb, name)
        }
        // Asset catalogs may store an opaque RGB source in a four-byte pixel
        // format. Check decoded alpha values rather than relying on that layout.
        func rgbaPixels(_ image: CGImage) throws -> [UInt8] {
            var pixels = [UInt8](repeating: 0, count: image.width * image.height * 4)
            try pixels.withUnsafeMutableBytes { buffer in
                let context = try XCTUnwrap(CGContext(data: buffer.baseAddress,
                    width: image.width, height: image.height, bitsPerComponent: 8,
                    bytesPerRow: image.width * 4, space: CGColorSpaceCreateDeviceRGB(),
                    bitmapInfo: CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.premultipliedLast.rawValue))
                context.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
            }
            return pixels
        }
        // UIImage cannot load launcher-only renditions. The test bundle copies
        // the real AppIcon archive verbatim so the test can inspect its PNGs and slots.
        let testBundle = Bundle(for: PaiCoTests.self)
        let primaryContentsURL = try XCTUnwrap(testBundle.url(forResource: "Contents", withExtension: "json", subdirectory: "AppIcon.appiconset"))
        let primaryJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: primaryContentsURL)) as? [String: Any])
        let primaryImages = try XCTUnwrap(primaryJSON["images"] as? [[String: Any]])
        XCTAssertEqual(primaryImages.count, 2, "AppIcon.appiconset must declare light default and iOS 18+ dark slots")
        let defaultSlot = try XCTUnwrap(primaryImages.first { $0["appearances"] == nil })
        XCTAssertEqual(defaultSlot["filename"] as? String, "AppIcon.png")
        XCTAssertEqual(defaultSlot["platform"] as? String, "ios")
        XCTAssertEqual(defaultSlot["size"] as? String, "1024x1024")
        let darkSlot = try XCTUnwrap(primaryImages.first { entry in
            guard let appearances = entry["appearances"] as? [[String: String]] else { return false }
            return appearances.contains { $0["appearance"] == "luminosity" && $0["value"] == "dark" }
        })
        XCTAssertEqual(darkSlot["filename"] as? String, "AppIconDark.png")
        XCTAssertEqual(darkSlot["platform"] as? String, "ios")
        XCTAssertEqual(darkSlot["size"] as? String, "1024x1024")

        for resource in ["AppIcon", "AppIconDark"] {
            let label = "AppIcon/\(resource)"
            let url = try XCTUnwrap(testBundle.url(forResource: resource, withExtension: "png", subdirectory: "AppIcon.appiconset"), label)
            let data = try Data(contentsOf: url)
            XCTAssertEqual(Array(data.prefix(8)), [137, 80, 78, 71, 13, 10, 26, 10], label)
            XCTAssertEqual(Array(data.dropFirst(12).prefix(4)), Array("IHDR".utf8), label)
            XCTAssertEqual(Array(data.dropFirst(24).prefix(2)), [8, 2], "\(label) must be 8-bit RGB")
            let source = try XCTUnwrap(CGImageSourceCreateWithData(data as CFData, nil))
            let image = try XCTUnwrap(CGImageSourceCreateImageAtIndex(source, 0, nil))
            assertIconDimensions(image, name: label)
            XCTAssertTrue([CGImageAlphaInfo.none, .noneSkipFirst, .noneSkipLast].contains(image.alphaInfo),
                          "\(label) must have no alpha channel")
            let pixels = try rgbaPixels(image)
            let light = resource == "AppIcon"
            XCTAssertTrue(pixels.prefix(3).allSatisfy { light ? $0 > 220 : $0 < 60 }, label)
            XCTAssertTrue(stride(from: 3, to: pixels.count, by: 4).allSatisfy { pixels[$0] == 255 },
                          "\(label) must be fully opaque")
        }

        for name in ["BrandIconLight", "BrandIconDark"] {
            let image = try XCTUnwrap(UIImage(named: name)?.cgImage, name)
            assertIconDimensions(image, name: name)
            XCTAssertTrue([CGImageAlphaInfo.first, .last, .premultipliedFirst, .premultipliedLast].contains(image.alphaInfo),
                          "\(name) must have an alpha channel")
            let pixels = try rgbaPixels(image)
            let corners = [0, image.width - 1, (image.height - 1) * image.width, image.width * image.height - 1]
            for corner in corners {
                XCTAssertEqual(pixels[corner * 4 + 3], 0, "\(name) must have transparent corners")
            }
            let center = image.height / 2 * image.width + image.width / 2
            XCTAssertEqual(pixels[center * 4 + 3], 255, "\(name) must have an opaque center")
        }
    }

    func testBundleIdentifiersAndStorageNamespace() throws {
        let appID = try XCTUnwrap(Bundle.main.bundleIdentifier)
        XCTAssertFalse(appID.isEmpty)
        XCTAssertEqual(Bundle(for: PaiCoTests.self).bundleIdentifier, appID + ".tests")
        XCTAssertEqual(SkiffStorage.productionKeychainService, appID)
        XCTAssertEqual(SkiffStorage.testNamespace, appID + ".uitests")
        let persistent = SkiffStorage(mode: .isolatedPersistent)
        XCTAssertEqual(persistent.namespace, appID + ".uitests")
        XCTAssertEqual((persistent.makeSessionStore() as? KeychainStore)?.service, appID + ".uitests")
    }

    @MainActor func testHostedAppNeverUsesProductionStorage() async throws {
        let storage = SkiffStorage.current
        XCTAssertEqual(storage.mode, .isolatedFresh, "XCTest must isolate the actual app host before PaiCoApp.init")
        let namespace = try XCTUnwrap(storage.namespace)
        XCTAssertTrue(namespace.hasPrefix(SkiffStorage.testNamespace + "."))
        XCTAssertNotEqual(namespace, SkiffStorage.productionKeychainService)
        XCTAssertEqual(KeychainStore(service: SkiffStorage.productionKeychainService).service, namespace)
        XCTAssertTrue(storage.makeSessionStore() is EphemeralSessionStore)
        XCTAssertEqual(SkiffStorage(mode: .production).mode, .isolatedFresh)
        XCTAssertEqual(SkiffStorage.mode(environment: ["XCTestConfigurationFilePath": "/fixture"], arguments: []), .isolatedFresh)
        XCTAssertEqual(SkiffStorage.mode(environment: ["XCTestSessionIdentifier": "fixture"], arguments: ["--ui-testing"]), .isolatedFresh)
        XCTAssertEqual(SkiffStorage.mode(environment: [:], arguments: ["--preview"]), .isolatedFresh)
        XCTAssertEqual(SkiffStorage.mode(environment: [:], arguments: ["--ui-testing-fresh"]), .isolatedFresh)
        XCTAssertEqual(SkiffStorage.mode(environment: [:], arguments: ["--ui-testing"]), .isolatedPersistent)
        XCTAssertEqual(SkiffStorage.mode(environment: [:], arguments: []), .production)

        // Use the identical dependency factory invoked by PaiCoApp.init.
        let (p, app) = PaiCoApp.makeDependencies()
        XCTAssertTrue(p.defaults === storage.defaults)
        XCTAssertTrue(app.transfers.defaults === storage.defaults)
        XCTAssertEqual(app.storage.namespace, namespace)
        let avatarDirectory = await app.avatarCache.directory
        XCTAssertEqual(avatarDirectory, storage.cachesDirectory.appendingPathComponent("SkiffBotAvatars", isDirectory: true))
        let disk = TransferDisk(scope: "isolation-fixture")
        XCTAssertEqual(disk.archive, storage.documentsDirectory)
        XCTAssertTrue(disk.root.path.hasPrefix(storage.temporaryDirectory.path + "/"))
        for directory in [storage.documentsDirectory, storage.cachesDirectory, storage.applicationSupportDirectory, storage.temporaryDirectory] {
            XCTAssertTrue(directory.path.contains("/SkiffAutomation/" + namespace + "/"))
        }
        XCTAssertEqual(app.authScreenState, .loading)
        await app.restore()
        XCTAssertEqual(app.authScreenState, .signedOut)
        let marker = "host-isolation-marker-" + UUID().uuidString
        p.defaults.set("isolated", forKey: marker)
        defer { p.defaults.removeObject(forKey: marker) }
        XCTAssertEqual(storage.defaults.persistentDomain(forName: namespace)?[marker] as? String, "isolated")
        await app.startPreview()
        XCTAssertEqual(app.authScreenState, .signedIn)
        await app.signOut()
        XCTAssertEqual(app.authScreenState, .signedOut)
    }

    @MainActor func testAcceptanceReusesDedicatedLoginAndFreshTestsDoNotClearIt() async throws {
        let testID = UUID().uuidString
        let persistent = SkiffStorage(mode: .isolatedPersistent, testID: "reuse-" + testID)
        let fresh = SkiffStorage(mode: .isolatedFresh, testID: "fresh-" + testID)
        let persistentNamespace = try XCTUnwrap(persistent.namespace)
        let freshNamespace = try XCTUnwrap(fresh.namespace)
        XCTAssertNotEqual(persistentNamespace, freshNamespace)
        XCTAssertNotEqual(persistent.cachesDirectory, fresh.cachesDirectory)
        let store = persistent.makeSessionStore()
        defer {
            try? store.clear()
            persistent.defaults.removePersistentDomain(forName: persistentNamespace)
            fresh.defaults.removePersistentDomain(forName: freshNamespace)
        }
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let session = AuthSession(token: "isolated-fixture-token", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin, clientID: gateway.clientID)
        try store.write(session)
        let originalPreferences = Preferences(defaults: persistent.defaults)
        originalPreferences.language = .en
        let reopened = SkiffStorage(mode: .isolatedPersistent, testID: "reuse-" + testID)
        let prefs = Preferences(defaults: reopened.defaults)
        XCTAssertEqual(prefs.installationID, originalPreferences.installationID)
        XCTAssertEqual(prefs.language, .en)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let lock = NSLock()
        var loginRequests = 0
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            if path.hasPrefix("/login") || path.hasPrefix("/oauth2") {
                lock.withLock { loginRequests += 1 }
                XCTFail("A valid session must not request another verification code")
                return (400, Data())
            }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "fixture"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                var payload: [String: Any] = ["nodes": [["node_id": localID, "name": "Isolated device", "online": true, "engines": []]]]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            default: XCTFail("Unexpected path: \(path)"); return (500, Data())
            }
        }
        let resumed = AppState(preferences: prefs, gateway: gateway, transport: MockProtocol.session(), storage: reopened)
        await resumed.setSceneActive(false)
        var signInAttempts = 0
        try await AuthAcceptance.preparePostLogin(resumed) { signInAttempts += 1 }
        XCTAssertEqual(resumed.authScreenState, .signedIn)
        XCTAssertEqual(resumed.session, session)
        XCTAssertEqual(signInAttempts, 0)
        XCTAssertEqual(lock.withLock { loginRequests }, 0)
        XCTAssertEqual(AuthScreenState.detectAuthState { $0 == "skiff-auth-state-signed-in" }, .signedIn)
        XCTAssertEqual(AuthScreenState.detectAuthState { $0 == "skiff-auth-state-signed-out" }, .signedOut)
        XCTAssertEqual(AuthScreenState.detectAuthState { $0 == "skiff-auth-state-loading" }, .loading)
        XCTAssertEqual(AuthScreenState.detectAuthState { $0 == "skiff-auth-state-signed-in-isolated" }, .signedIn)
        XCTAssertEqual(AuthScreenState.detectAuthState { $0 == "skiff-auth-state-signed-out-isolated" }, .signedOut)
        XCTAssertNotEqual(AuthScreenState.signedIn.identifier(isIsolated: true), AuthScreenState.signedIn.identifier(isIsolated: false))
        XCTAssertNil(AuthScreenState.detectAuthState { _ in true })
        XCTAssertNil(AuthScreenState.detectAuthState { _ in false })

        let freshPreferences = Preferences(defaults: fresh.defaults)
        let blank = AppState(preferences: freshPreferences, gateway: gateway, transport: MockProtocol.session(), storage: fresh)
        await blank.restore()
        XCTAssertEqual(blank.authScreenState, .signedOut)
        try await AuthAcceptance.preparePostLogin(blank) {
            signInAttempts += 1
            await blank.startPreview()
        }
        XCTAssertEqual(signInAttempts, 1)
        XCTAssertEqual(blank.authScreenState, .signedIn)
        await blank.signOut()
        XCTAssertEqual(blank.authScreenState, .signedOut)
        // Fresh logout must not alter even the independent persistent automation account.
        XCTAssertEqual(try reopened.makeSessionStore().read(), session)
        XCTAssertEqual(Preferences(defaults: reopened.defaults).language, .en)
        XCTAssertEqual(lock.withLock { loginRequests }, 0)
    }

    @MainActor func testIdentityLoginErrorMessagesAndHTTPDetails() async throws {
        let defaults = UserDefaults(suiteName: "skiff.login.errors." + UUID().uuidString)!
        let p = Preferences(defaults: defaults)
        let client = HTTPClient(gateway: try Gateway(Gateway.local), transport: MockProtocol.session())
        let account = ("账号未开通或已停用，请检查登录信息或联系管理员。", "This account is inactive. Check your sign-in details or contact your administrator.")
        let identifier = ("请检查邮箱地址或手机号。", "Check your email address or phone number.")
        let verification = ("验证码错误或已过期，请核对后重试或重新获取。", "Verification code is invalid or expired. Check it or request a new code.")
        let challenge = ("登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code.")
        let rate = ("发送过于频繁，请稍后再试。", "Too many requests. Please try again later.")
        let retry = ("发送过于频繁，请 90 秒后再试。", "Too many requests. Try again in 90s.")
        let delivery = ("验证码发送失败，请稍后重试。", "Could not send the verification code. Please try again later.")
        let network = ("网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again.")
        let fallback = ("登录失败，请检查登录信息或重新发送验证码。", "Sign-in failed. Check your sign-in details or request a new code.")
        func check(_ error: Error, _ expected: (String, String), file: StaticString = #filePath, line: UInt = #line) {
            p.language = .zh; XCTAssertEqual(p.message(error), expected.0, file: file, line: line)
            p.language = .en; XCTAssertEqual(p.message(error), expected.1, file: file, line: line)
        }
        let scenarios: [(Int, [String: String], String?, (String, String))] = [
            (400, ["error": "identifier must be a valid email address or phone number"], nil, identifier),
            (400, ["error": "identifier is required"], nil, identifier),
            (400, ["error": "invalid_grant", "error_description": "user not found or disabled", "code": "business_error"], nil, account),
            (401, ["error": "account disabled"], nil, account),
            (403, ["error_description": "account not active"], nil, account),
            (400, ["code": "not registered"], nil, account),
            (400, ["error": "not enabled"], nil, account),
            (403, ["error": "registration disabled"], nil, account),
            (403, ["code": "registration_disabled"], nil, account),
            (400, ["error": "auto_registration"], nil, account),
            (401, ["error": "access_denied"], nil, account),
            (400, ["error": "invalid_grant", "error_description": "invalid verification code", "code": "business_error"], nil, verification),
            (400, ["error": "invalid_grant"], nil, verification),
            (400, ["error": "verification code does not match"], nil, verification),
            (400, ["error_description": "verification code expired"], nil, verification),
            (400, ["code": "invalid_verification_code"], nil, verification),
            (400, ["error": "invalid login challenge"], nil, challenge),
            (409, ["error": "login_context_expired"], nil, challenge),
            (429, ["error": "rate limit"], "90", retry),
            (429, [:], nil, rate),
            (429, [:], "invalid", rate),
            (400, ["error": "too soon"], nil, rate),
            (400, ["error": "rate limit"], nil, rate),
            (400, ["error": "too many requests"], nil, rate),
            (502, ["error_description": "delivery failed"], nil, delivery),
            (500, [:], nil, network),
            (503, [:], nil, network),
            (400, ["error": "server_error"], nil, network),
            (400, ["error": "temporarily unavailable"], nil, network),
            (400, ["error_description": "persist verification code"], nil, network),
            (400, ["error": "unknown error"], nil, fallback)
        ]
        defer { MockProtocol.responseHeaders = [:] }
        for (status, fields, header, expected) in scenarios {
            MockProtocol.responseHeaders = header.map { ["Retry-After": $0] } ?? [:]
            MockProtocol.respond = { _ in (status, MockProtocol.json(fields)) }
            do {
                _ = try await client.request("/login", method: "POST")
                XCTFail("Expected HTTP \(status)")
            } catch SkiffError.http(let actualStatus, let payload) {
                XCTAssertEqual(actualStatus, status)
                let details = try XCTUnwrap(IdentityHTTPFailure.decode(payload))
                XCTAssertEqual(details.error, fields["error"])
                XCTAssertEqual(details.error_description, fields["error_description"])
                XCTAssertEqual(details.code, fields["code"])
                XCTAssertEqual(details.retryAfter, header.flatMap { Int($0) })
                check(SkiffError.http(actualStatus, payload), expected)
            } catch { XCTFail("Expected compatible HTTP error, got \(error)") }
        }
        check(SkiffError.noChallenge, challenge)
        check(SkiffError.invalidCallback, challenge)
        check(URLError(.notConnectedToInternet), network)
        check(SkiffError.http(400, "unknown"), fallback)
        check(SkiffError.http(400, "invalid_grant"), verification)
    }

    @MainActor func testLoginRetryAfterAndAcceptedChallenge() async throws {
        let p = Preferences(defaults: UserDefaults(suiteName: "skiff.login.retry." + UUID().uuidString)!)
        let app = AppState(preferences: p, store: MemoryStore(), transport: MockProtocol.session())
        let address = "fixture@example.test"
        var sendStatus = 429
        MockProtocol.responseHeaders = ["Retry-After": "125"]
        defer { MockProtocol.responseHeaders = [:] }
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/authorize": return (200, MockProtocol.json(["login_challenge": "challenge"]))
            case "/login/codes": return sendStatus == 429 ? (429, MockProtocol.json(["error": "too soon"])) : (200, MockProtocol.json(["status": "accepted"]))
            case "/login": return (429, MockProtocol.json(["error": "rate limit"]))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        await app.sendCode(address)
        XCTAssertEqual(app.loginRetryAfter, 125)
        XCTAssertEqual(app.challengeIdentifier, "")
        sendStatus = 200
        await app.sendCode(address)
        XCTAssertNil(app.loginRetryAfter)
        XCTAssertNil(app.error)
        XCTAssertEqual(app.challengeIdentifier, address)
        await app.login(identifier: address, code: "123456")
        XCTAssertEqual(app.loginRetryAfter, 125)
        XCTAssertNotNil(app.error)
    }

    @MainActor func testAcceptedLoginFooterNativeScreens() async throws {
        let key = "skiff.login.screens." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let app = AppState(preferences: p, store: MemoryStore(), transport: MockProtocol.session())
        let address = "fixture@example.test"
        MockProtocol.respond = { request in
            if request.url?.path == "/oauth2/authorize" {
                return (200, MockProtocol.json(["login_challenge": "challenge"]))
            }
            XCTAssertEqual(request.url?.path, "/login/codes")
            return (200, MockProtocol.json(["status": "accepted"]))
        }
        await app.sendCode(address)
        XCTAssertEqual(app.challengeIdentifier, address)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for language in [Language.zh, .en] {
            p.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                window.rootViewController = UIHostingController(rootView: LoginView(initialAddress: address)
                    .environmentObject(p).environmentObject(app).environment(\.locale, p.locale))
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(400))
                window.layoutIfNeeded()
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                }
                let attachment = XCTAttachment(image: image)
                attachment.name = "Accepted login - \(language.rawValue) - \(style == .dark ? "Dark" : "Light")"
                attachment.lifetime = .keepAlways; add(attachment)
            }
        }
    }

    func testPhoneNumbersMatchIdentityIdentifierContract() throws {
        let uk = try XCTUnwrap(PhoneRegion.all.first { $0.id == "GB" })
        let italy = try XCTUnwrap(PhoneRegion.all.first { $0.id == "IT" })
        let hongKong = try XCTUnwrap(PhoneRegion.all.first { $0.id == "HK" })
        XCTAssertEqual(PhoneRegion.china.identifier(for: "138 0000 0000"), "13800000000")
        XCTAssertEqual(uk.identifier(for: "+86 (138) 0000-0000"), "13800000000")
        XCTAssertEqual(uk.identifier(for: "07700 900123"), "+447700900123")
        XCTAssertEqual(PhoneRegion.china.identifier(for: "+44 (7700) 900123"), "+447700900123")
        XCTAssertEqual(italy.identifier(for: "06 1234 5678"), "+390612345678")
        XCTAssertEqual(hongKong.identifier(for: "5123 4567"), "+85251234567")
        XCTAssertNil(PhoneRegion.china.identifier(for: "01234567890"))
        XCTAssertNil(PhoneRegion.china.identifier(for: "13800000000 ext 4"))
        XCTAssertNil(uk.identifier(for: "090"))
        XCTAssertNil(uk.identifier(for: "1234567890123456"))
    }

    func testPhoneLoginUsesIdentityChallengeAndRejectsIncorrectCode() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        let region = try XCTUnwrap(PhoneRegion.all.first { $0.id == "GB" })
        let number = try XCTUnwrap(region.identifier(for: "07700 900123"))
        var state = ""
        var challenge = ""
        var tokenExchanges = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/oauth2/authorize":
                let params = query(request.url?.query ?? "")
                state = params["state"] ?? ""
                challenge = params["code_challenge"] ?? ""
                XCTAssertEqual(params["code_challenge_method"], "S256")
                return (200, MockProtocol.json(["login_challenge": "phone-challenge"]))
            case "/login/codes", "/login":
                let fields = try JSONSerialization.jsonObject(with: body(request)) as? [String: String]
                XCTAssertEqual(fields?["identifier"], "+447700900123")
                XCTAssertEqual(fields?["login_challenge"], "phone-challenge")
                if request.url?.path == "/login/codes" { return (200, MockProtocol.json(["status": "accepted"])) }
                guard fields?["verification_code"] == "123456" else {
                    return (400, MockProtocol.json(["error": "invalid verification code"]))
                }
                return (200, MockProtocol.json(["redirect_uri": gateway.redirect,
                                               "response_parameters": ["state": state, "code": "phone-authorization"]]))
            case "/oauth2/token":
                tokenExchanges += 1
                let params = query(String(decoding: body(request), as: UTF8.self))
                XCTAssertEqual(params["code"], "phone-authorization")
                let verifier = try XCTUnwrap(params["code_verifier"])
                XCTAssertEqual(PKCE(verifier: verifier, state: "", nonce: "").challenge, challenge)
                return (200, MockProtocol.json(["access_token": "mock-phone-token", "expires_in": 3600]))
            default:
                XCTFail("Unexpected local fixture request")
                return (500, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        try await auth.sendCode(number)
        do {
            _ = try await auth.login(identifier: number, code: "000000")
            XCTFail("Incorrect code was accepted")
        } catch SkiffError.http(let status, let payload) {
            XCTAssertEqual(status, 400)
            XCTAssertEqual(IdentityHTTPFailure.decode(payload)?.error, "invalid verification code")
        }
        XCTAssertNil(store.session)
        XCTAssertEqual(tokenExchanges, 0)
        guard case .signedIn(let session) = try await auth.login(identifier: number, code: "123456") else { return XCTFail("Existing login asked for an invitation") }
        XCTAssertEqual(store.session, session)
        XCTAssertEqual(tokenExchanges, 1)
    }

    @MainActor func testMemberOpensMainWithoutReplacingHistory() async throws {
        let history = Conversation(id: "historic", botID: "three", lastMessageAt: ISO8601DateFormatter().string(from: Date().addingTimeInterval(-25 * 3600)))
        let short = Conversation.shortlist([history])
        XCTAssertEqual(short.map(\.id), ["historic"])
        XCTAssertNil(Destination(id: "three").initialSession(in: short))
        XCTAssertNil(Destination(id: "three", startNewSession: true).initialSession(in: short))
        XCTAssertEqual(Destination(id: "three", conversation: history.id).initialSession(in: [history]), history.id)

        let p = Preferences(defaults: UserDefaults(suiteName: "skiff.member.open." + UUID().uuidString)!)
        let app = AppState(preferences: p, store: MemoryStore())
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        _ = try await app.fetchTopics(bot.id)
        let previous = app.conversations(for: bot.id)
        let newChat = Destination(id: bot.id, conversation: nil, startNewSession: true)
        let created = await newChat.creatingSessionIfNeeded(in: app)
        let result = try XCTUnwrap(created)
        let sessionID = try XCTUnwrap(result.conversation)
        XCTAssertEqual(sessionID, previous.first { $0.is_main == true }?.id)
        XCTAssertEqual(app.conversations(for: bot.id), previous)
        XCTAssertTrue(app.newChatDrafts.isEmpty)
        XCTAssertEqual(result.initialSession(in: app.conversations(for: bot.id)), sessionID)
        XCTAssertFalse(result.startNewSession)
    }
    @MainActor func testCollaborationDeltaAndBackgroundFollowup() async throws {
        let preferences = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let app = AppState(preferences: preferences)
        await app.startPreview(includeCollaborations: true)
        let origin = try XCTUnwrap(app.conversations.first { $0.id == "collab-origin" })
        let target = try XCTUnwrap(app.conversations.first { $0.id == "target-waiting_user" })
        XCTAssertEqual(Set(origin.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).collaborations.map(\.id)), ["running"])
        XCTAssertNil(origin.pendingCard)
        XCTAssertFalse(origin.foregroundBusy)
        XCTAssertEqual(origin.attentionEntries(collaborations: app.workspace.collaborations).first?.target?.target_session_id, target.id)
        XCTAssertEqual(target.attentionEntries(collaborations: app.workspace.collaborations).map(\.id), ["delivery-question"])
        let bot = try XCTUnwrap(app.workspace.bots.first { $0.id == target.bot_id })
        let sent = await app.send(bot: bot, conversation: target.id, message: "Progress?", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        XCTAssertEqual(app.conversations.first { $0.id == target.id }?.pendingCard?.id, "delivery-question")
        var updated = try XCTUnwrap(app.workspace.collaborations.first { $0.status == "running" })
        updated.status = "completed"; updated.result_summary = "All checks passed"
        let payload = try JSONEncoder().encode([updated])
        let delta = try JSONSerialization.data(withJSONObject: ["cursor":"2","collaborations":JSONSerialization.jsonObject(with: payload)])
        let merged = try JSONDecoder().decode(Repository.Snapshot.self, from: delta).applying(to: app.workspace)
        XCTAssertEqual(merged.collaborations.map(\.summary), ["All checks passed"])
        XCTAssertEqual(merged.sessionChanges, [])
        XCTAssertEqual(merged.sessions, app.workspace.sessions)
    }
    @MainActor func testSendsAreBoundToSessionAndKeepLaterDrafts() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let subject = UUID().uuidString
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: Gateway.local, subject: subject)
        let started = expectation(description: "First session reached chat endpoint")
        let release = DispatchSemaphore(value: 0)
        let lock = NSLock()
        var submitted: [String: String] = [:]
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": subject, "user_id": subject]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace:
                let member = ["id": HostExample.bot,"name": "Bot","persona": "","model": "","thinking": "","default_engine": ""]
                let sessions = ["s", "second"].map { ["id": $0,"bot_id": HostExample.bot] }
                return (200, HostExample.workspace(["cursor": "same","bots": [member],"tasks": [],"skills": [],
                                               "workers": [],"connectors": [],"sessions": sessions,
                                               "nodes": [["node_id":localID,"name":"Device","online":true,"engines":[]]]]))
            case "/api/v1/bots/\(HostExample.bot)/chat":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                let id = try XCTUnwrap(fields["session_id"] as? String)
                let message = try XCTUnwrap(fields["message"] as? String)
                XCTAssertEqual(fields["delivery"] as? String, "queue")
                lock.withLock { submitted[message] = id }
                if message == "First" { started.fulfill(); _ = release.wait(timeout: .now() + 5) }
                if message == "Queued followup" {
                    return (202, MockProtocol.json(["session_id": id, "message_id": "queued", "queued": true,
                        "session": ["id": id, "bot_id": HostExample.bot, "active_turn_id": "remote", "status": "running"],
                        "message": ["id": "queued", "role": "user", "content": message, "status": "queued"]]))
                }
                return (200, MockProtocol.json(["session_id": id, "text": "Reply"]))
            case AppFixture.workspace + "/delta": return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "same"]))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let app = AppState(preferences: prefs, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        app.setDraftText("First", sessionID: "s")
        let first = Task { await app.send(bot: bot, conversation: "s", message: "First", dispatch: false, agent: nil) }
        await fulfillment(of: [started], timeout: 5)
        XCTAssertFalse(app.busy)
        XCTAssertNil(app.unsentMessages["s"], "Composer text must clear immediately when sending starts")
        XCTAssertFalse(app.turnIsActive(in: try XCTUnwrap(app.conversations.first { $0.id == "s" })), "Only an observed active_turn_id identifies a model turn")
        XCTAssertFalse(app.turnIsActive(in: try XCTUnwrap(app.conversations.first { $0.id == "second" })))
        app.setDraftText("Edited while sending", sessionID: "s")
        app.setDraftText("Second", sessionID: "second")
        XCTAssertNil(app.beginSend(bot: bot, conversation: "s", message: "Queued followup", dispatch: false, agent: nil))
        let other = Task { await app.send(bot: bot, conversation: "second", message: "Second", dispatch: false, agent: nil) }
        await Task.yield()
        release.signal()
        let firstSent = await first.value
        let otherSent = await other.value
        let nextSent = await app.send(bot: bot, conversation: "s", message: "Queued followup", dispatch: false, agent: nil)
        XCTAssertTrue(firstSent && otherSent && nextSent)
        XCTAssertEqual(lock.withLock { submitted }, ["First":"s","Queued followup":"s","Second":"second"])
        XCTAssertTrue(app.conversations.first { $0.id == "s" }?.messages.contains { $0.id == "queued" && $0.status == "queued" } == true)
        XCTAssertEqual(app.draftText(for: "s"), "Edited while sending")
        XCTAssertNil(app.unsentMessages["second"])
        let s = try XCTUnwrap(app.conversations.first { $0.id == "s" })
        func event(_ kind: String, seq: Int) throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": String(seq), "type": "chat.stream." + kind, "user_id": subject, "resource_type": "session",
                "resource_id": "s", "occurred_at": Conversation.now(), "payload": ["session_id": "s","bot_id": HostExample.bot,"turn_id": "remote","seq": seq]
            ]))
        }
        await app.receiveWorkspaceEvent(try event("start", seq: 0))
        XCTAssertTrue(app.turnIsActive(in: s))
        await app.receiveWorkspaceEvent(try event("end", seq: 1))
        XCTAssertFalse(app.turnIsActive(in: s))
    }

    @MainActor func testCancelCollaborationUsesDeltaAndPreservesOriginalCard() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let subject = UUID().uuidString
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: subject)
        let collaboration = ["id": "job", "kind": "ask", "from_bot_id": HostExample.other, "to_bot_id": HostExample.bot,
                             "origin_session_id": "origin", "target_session_id": "target", "title": "Review", "status": "running"]
        let card: [String: Any] = ["kind": "bot-collaboration", "collaboration": collaboration]
        let message: [String: Any] = ["id": "original-card", "role": "assistant", "content": "", "question_card": card]
        let members = [HostExample.other, HostExample.bot].map { ["id": $0, "name": $0, "persona": "", "model": "", "thinking": "", "default_engine": ""] }
        var fullReads = 0
        var calls: [String] = []
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": subject, "user_id": subject]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace:
                fullReads += 1
                let sessions: [[String: Any]] = [["id": "origin","bot_id": HostExample.other,"messages": [message]],
                                                  ["id": "target","bot_id": HostExample.bot,"source_bot_id": HostExample.other,"collaboration_id": "job"],
                                                  ["id": "worker-wait","bot_id": HostExample.other,"status": "running","needs_you": true,
                                                   "workers": [["id": "waiting-worker","status": "waiting_user"]]]]
                return (200, HostExample.workspace(["cursor": "before","bots": members,"sessions": sessions,"collaborations": [collaboration],
                                                "tasks": [],"skills": [],"workers": [],"connectors": [],
                                                "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]]]))
            case "/api/v1/collaborations/job/cancel":
                XCTAssertEqual(request.httpMethod, "POST")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
                calls.append("cancel")
                return (200, MockProtocol.json(["status": "canceled"]))
            case AppFixture.workspace + "/delta":
                XCTAssertEqual(request.url?.query, "since=before&message_limit=30")
                calls.append("delta")
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "after","collaborations": [collaboration.merging(["status": "canceled"]) { _, new in new }]]))
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        let started = try XCTUnwrap(app.workspace.collaborations.first)
        XCTAssertEqual(app.chatConversation("origin")?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).collaborations.map(\.id), [started.id])
        await app.cancelCollaboration(started)
        XCTAssertEqual(app.workspace.collaborations.first?.status, "canceled")
        XCTAssertEqual(app.chatConversation("origin")?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
        XCTAssertEqual(app.conversations.first { $0.id == "origin" }?.messages.first?.id, "original-card")
        XCTAssertEqual(fullReads, 1)
        XCTAssertEqual(calls, ["cancel", "delta"])
    }

    func testIndependentAttentionCardsKeepTheirMessageIDs() {
        var conversation = Conversation(id: "origin", botID: "bot")
        func card(_ kind: String, _ id: String) -> ChatMessage {
            var message = ChatMessage(id: id, user: false, content: "")
            message.question_card = QuestionCard(kind: kind, title: kind, name: "", description: "", fields: [])
            message.question_card?.task_id = "task"
            message.question_card?.activity_id = id
            return message
        }
        var route = ChatMessage(id: "route", user: false, content: "Select a device")
        route.execution_route = .init(status: "ready", message: "Select a device")
        let linked = card("item-decision","linked")
        conversation.messages = [card("item-decision","first"), route,
                                 card("item-decision","task"), linked, card("retired","unknown"), ChatMessage(user: true, content: "Progress?")]
        XCTAssertFalse(conversation.messages[4].pendingCard)
        XCTAssertEqual(conversation.pendingCard?.id, "linked")
        XCTAssertEqual(conversation.attentionEntries(collaborations: []).map(\.id), ["first","route","task","linked"])
        conversation.messages[2].card_status = "confirmed"
        XCTAssertEqual(conversation.attentionEntries(collaborations: []).map(\.id), ["first","route","linked"])
    }

    @MainActor func testWorkerFollowupAndReceiptInOriginalConversation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.secretary)
        let created = await app.newConversation(bot.id)
        let id = try XCTUnwrap(created)
        let sent = await app.send(bot: bot, conversation: id, message: "Review the release notes", dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
        XCTAssertTrue(sent)
        let started = await app.confirmExecution(sessionID: id, nodeID: "preview-mac")
        XCTAssertTrue(started)
        try await Task.sleep(for: .milliseconds(200))
        XCTAssertEqual(app.workspace.workers.first { $0.session_id == id }?.status, "running")
        let question = "Which section are you reviewing?"
        let pendingReply = Task { await app.send(bot: bot, conversation: id, message: question, dispatch: false, agent: nil) }
        // Preview replies now stream asynchronously. Inspect the task while the
        // follow-up is still running rather than waiting for both to finish.
        try await Task.sleep(for: .milliseconds(100))
        XCTAssertEqual(app.chatConversation(id)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).workers.count, 1)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        window.frame = scene.coordinateSpace.bounds
        window.rootViewController = UIHostingController(rootView: NavigationStack { BotChat(bot: bot, requestedSession: id) }
            .environmentObject(p).environmentObject(app).environment(\.locale, p.locale))
        window.makeKeyAndVisible()
        func capture(_ name: String) {
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
            let attachment = XCTAttachment(image: image); attachment.name = name; attachment.lifetime = .keepAlways; add(attachment)
        }
        try await Task.sleep(for: .milliseconds(350))
        capture("Worker follow-up")
        let asked = await pendingReply.value
        XCTAssertTrue(asked)
        try await Task.sleep(for: .seconds(2))
        let final = try XCTUnwrap(app.conversations.first { $0.id == id })
        XCTAssertTrue(final.messages.contains { $0.user && $0.content == question })
        let receipt = try XCTUnwrap(app.workspace.workers.first { $0.session_id == id })
        XCTAssertEqual(receipt.status, "succeeded")
        XCTAssertFalse(receipt.log_summary.isEmpty)
        XCTAssertEqual(app.chatConversation(id)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
        capture("Worker receipt")
    }

    @MainActor func testSessionStatusRingFourStatesAndPriority() {
        let running = SessionRingState(status: "running", needsYou: false, unread: false)
        XCTAssertEqual(running, .running)
        XCTAssertEqual(running.color, SkiffTheme.statusRunning)
        for (style, expected) in [(UIUserInterfaceStyle.light, [255, 160, 0]), (.dark, [255, 191, 55])] {
            let color = UIColor(running.color).resolvedColor(with: UITraitCollection(userInterfaceStyle: style))
            var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0
            XCTAssertTrue(color.getRed(&r, green: &g, blue: &b, alpha: nil))
            XCTAssertEqual([r, g, b].map { Int(($0 * 255).rounded()) }, expected)
        }
        XCTAssertEqual(running.trimEnd, 0.72)
        for needsYou in [false, true] {
            for unread in [false, true] {
                XCTAssertEqual(SessionRingState(status: "running", needsYou: needsYou, unread: unread), needsYou ? .needsYou : running)
            }
        }

        let attention = SessionRingState(status: "idle", needsYou: true, unread: false)
        XCTAssertEqual(attention, .needsYou)
        XCTAssertEqual(attention.color, SkiffTheme.statusAttention)
        XCTAssertEqual(attention.trimEnd, 0.75)
        for status in ["idle", "done", "completed", "succeeded"] {
            XCTAssertEqual(SessionRingState(status: status, needsYou: true, unread: true), attention)
            XCTAssertEqual(SessionRingState(status: status, needsYou: true, unread: false), attention)
            let unread = SessionRingState(status: status, needsYou: false, unread: true)
            XCTAssertEqual(unread, .completedUnread)
            XCTAssertEqual(unread.color, SkiffTheme.statusComplete)
            XCTAssertEqual(unread.trimEnd, 1)
            let read = SessionRingState(status: status, needsYou: false, unread: false)
            XCTAssertEqual(read, .completedRead)
            XCTAssertEqual(read.color, SkiffTheme.statusCompleteRead.opacity(0.65))
            XCTAssertEqual(read.trimEnd, 1)
        }

        var conversation = Conversation(botID: "member")
        XCTAssertEqual(SessionStatusRing(conversation: conversation).status, .completedRead, "A new empty conversation is read")
        conversation.unread_count = 1
        XCTAssertEqual(SessionStatusRing(conversation: conversation).status, .completedUnread)
        conversation.markRead()
        XCTAssertEqual(SessionStatusRing(conversation: conversation).status, .completedRead)
    }

    @MainActor func testSidebarSessionStatusUsesVisibleShortlist() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeCollaborations: true)
        let origin = try XCTUnwrap(app.conversations.first { $0.id == "collab-origin" })
        let statuses = app.workspace.collaborations
        var row = origin
        row.status = "idle"
        row.needs_you = false
        row.unread_count = 0
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: statuses), .running)
        let target = try XCTUnwrap(app.conversations.first { $0.id == "target-waiting_user" })
        var targetWithoutProjection = target
        targetWithoutProjection.needs_you = false
        targetWithoutProjection.status = "idle" // Isolate the collaboration from the session's running state.
        XCTAssertEqual(SidebarSessionStatus.resolve(targetWithoutProjection, collaborations: statuses), .completedRead)
        let running = statuses.filter(\.executing)
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: running), .running)
        var oneWay = try XCTUnwrap(statuses.first { $0.status == "waiting_user" })
        XCTAssertTrue(try JSONDecoder().decode(BotCollaboration.self, from: JSONEncoder().encode(oneWay)).expectsReply)
        oneWay.expect_reply = false
        let decoded = try JSONDecoder().decode(BotCollaboration.self, from: JSONEncoder().encode(oneWay))
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: [decoded]), .completedRead)
        XCTAssertEqual(SidebarSessionStatus.resolve(targetWithoutProjection, collaborations: [decoded]), .completedRead)
        XCTAssertFalse(row.attentionEntries(collaborations: [decoded]).contains { $0.target?.id == decoded.id })
        row.active_turn_id = "turn"
        row.unread_count = 1
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: []), .running)
        row.active_turn_id = nil
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: []), .completedUnread)
        row.markRead()
        XCTAssertEqual(SidebarSessionStatus.resolve(row, collaborations: []), .completedRead)
        let bot = try XCTUnwrap(app.workspace.bots.first { app.sidebarConversations(for: $0.id).isEmpty })
        let draft = try XCTUnwrap(app.newChat(bot.id))
        XCTAssertNotNil(app.newChatDraft(for: draft))
        XCTAssertTrue(app.sidebarConversations(for: bot.id).isEmpty)
        let originList = app.sidebarConversations(for: origin.botID)
        XCTAssertTrue(originList.contains { $0.id == origin.id })
        XCTAssertTrue(app.collapseConversation(origin.id, confirmed: true))
        XCTAssertFalse(app.sidebarConversations(for: origin.botID).contains { $0.id == origin.id })
    }

    @MainActor func testSessionStatusRingAccessibilityInBothLanguages() {
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let labels: [(SessionRingState, String, String)] = [
            (.running, "进行中", "Running"),
            (.needsYou, "需要你", "Needs you"),
            (.completedUnread, "已完成，未读", "Completed, unread"),
            (.completedRead, "已完成，已读", "Completed, read"),
        ]
        for (state, zh, en) in labels {
            p.language = .zh
            XCTAssertEqual(state.accessibilityLabel(p), zh)
            p.language = .en
            XCTAssertEqual(state.accessibilityLabel(p), en)
        }
    }

    @MainActor func testRunningConversationStatusDoesNotCreateComposerWork() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let online = app.workspace.bots.filter { app.attachmentHost($0.id)?.online == true }
        let first = try XCTUnwrap(online.first)
        let second = try XCTUnwrap(online.dropFirst().first)
        let a = await app.newConversation(first.id)
        let b = await app.newConversation(second.id)
        let firstID = try XCTUnwrap(a)
        let secondID = try XCTUnwrap(b)
        let input = AppState.UploadInput(bytes: Data("fixture".utf8), filename: "fixture.txt", mime: "text/plain")
        await app.uploadAttachments([input], botID: first.id, sessionID: firstID)
        await app.uploadAttachments([input], botID: second.id, sessionID: secondID)
        let firstRunning = await app.resetConversationState(firstID, status: "running")
        let secondRunning = await app.resetConversationState(secondID, status: "running")
        XCTAssertTrue(firstRunning && secondRunning)
        XCTAssertEqual(app.chatConversation(firstID)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
        XCTAssertEqual(app.chatConversation(secondID)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
        let firstIdle = await app.resetConversationState(firstID, status: "idle")
        let secondIdle = await app.resetConversationState(secondID, status: "idle")
        XCTAssertTrue(firstIdle && secondIdle)
        XCTAssertEqual(app.chatConversation(firstID)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
        XCTAssertEqual(app.chatConversation(secondID)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).count, 0)
    }

    @MainActor func testNotificationSnapshotEventsActionsAndDeleteContract() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let vault = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        vault.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: gateway.origin, subject: "fixture")
        let notice = UserNotification.preview(resourceID: HostExample.bot, name: "Member")
        func raw<T: Encodable>(_ value: T) throws -> Any {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        }
        var dismissed = notice; dismissed.status = "dismissed"
        var requested: [String] = []
        MockProtocol.respond = { request in
            let path = request.url!.path
            let method = request.httpMethod!
            let nodes: [[String: Any]] = [["node_id": localID, "name": "Local", "online": true, "engines": []]]
            switch (method, path) {
            case ("GET", "/api/me"): return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case ("POST", "/api/v1/nodes/register-device"): return (200, Data())
            case ("GET", "/api/v1/nodes"): return (200, MockProtocol.json(nodes))
            case ("GET", "/api/v1/transfers"): return (200, MockProtocol.json([]))
            case ("GET", AppFixture.workspace), ("GET", AppFixture.workspace + "/delta"):
                var payload: [String: Any] = ["bots": try raw([Bot(id: HostExample.bot, name: "Member")]), "nodes": nodes, "notifications": try raw([notice])]
                for name in ["tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case ("GET", "/api/v1/notifications"):
                XCTAssertEqual(request.url?.query, "status=pending")
                requested.append("list")
                return (200, MockProtocol.json(["notifications": try raw([notice]), "pending_count": 1]))
            case ("POST", "/api/v1/notifications/preview-failure/retry"):
                requested.append("retry")
                return (202, MockProtocol.json(["status": "accepted", "notification_id": notice.id]))
            case ("POST", "/api/v1/notifications/preview-failure/dismiss"):
                requested.append("dismiss")
                return (200, try JSONEncoder().encode(dismissed))
            case ("DELETE", "/api/v1/bots/\(HostExample.bot)"):
                XCTAssertNil(request.url?.query)
                requested.append("delete")
                return (409, MockProtocol.json(["code": "ACTIVE_WORKERS_EXIST"]))
            default: XCTFail("Unexpected request: \(method) \(path)"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: gateway, store: vault, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertEqual(app.pendingNotifications, [notice])
        XCTAssertTrue(app.hasPendingNotifications)
        XCTAssertEqual(Area.phoneTabs, [.bots, .nodes, .notifications, .me])
        await app.refreshNotifications()
        await app.retryNotification(notice)
        XCTAssertEqual(app.pendingNotificationActions, [notice.id])
        XCTAssertTrue(app.deletingBotIDs.contains(HostExample.bot))
        func event<T: Encodable>(_ type: String, _ payload: T) throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": UUID().uuidString, "type": type, "user_id": "account",
                "resource_type": type == "toast" ? "bot" : "notification",
                "resource_id": notice.id, "occurred_at": Conversation.now(), "payload": try raw(payload)
            ]))
        }
        var failed = notice; failed.attempts = 2
        app.applyNotificationEvent(try event("notification.updated", failed))
        XCTAssertEqual(app.pendingNotifications.first?.attempts, 2)
        XCTAssertTrue(app.pendingNotificationActions.isEmpty)
        XCTAssertTrue(app.deletingBotIDs.isEmpty)
        await app.dismissNotification(failed)
        XCTAssertFalse(app.hasPendingNotifications)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let offlineDelete = await app.deleteBot(bot)
        XCTAssertFalse(offlineDelete)
        XCTAssertFalse(requested.contains("delete"))
        try await HostExample.connect(app)
        let accepted = await app.deleteBot(bot)
        XCTAssertFalse(accepted)
        XCTAssertFalse(app.deletingBotIDs.contains(HostExample.bot))
        XCTAssertTrue(app.workspace.bots.contains(bot), "A rejected deletion preserves the Pai")
        app.applyNotificationEvent(try event("notification.created", notice))
        XCTAssertTrue(app.hasPendingNotifications)
        XCTAssertTrue(app.deletingBotIDs.isEmpty)
        let toast = OperationToast(kind: "bot.delete", title: "已删除", title_en: "Deleted", message: "完成", message_en: "Done", resource_type: "bot", resource_id: HostExample.bot, resource_name: "Member", resolved_notification_id: notice.id)
        app.applyNotificationEvent(try event("toast", toast))
        XCTAssertFalse(app.hasPendingNotifications)
        XCTAssertTrue(app.workspace.bots.isEmpty)
        XCTAssertEqual(app.currentOperationToast, toast)
        var next = toast; next.title_en = "Another operation"; next.resource_id = "other"
        app.applyNotificationEvent(try event("toast", next))
        XCTAssertEqual(app.operationToasts, [toast, next])
        try await Task.sleep(for: .milliseconds(3000))
        XCTAssertEqual(app.currentOperationToast, next)
        try await Task.sleep(for: .milliseconds(2800))
        XCTAssertNil(app.currentOperationToast)
        XCTAssertEqual(requested, ["list", "retry", "dismiss", "delete"])
    }

    func testTabletTabsOnlyCurrentMemberAndRecentClose() {
        let first = SessionTab(botID: "one", sessionID: "a")
        let second = SessionTab(botID: "two", sessionID: "b")
        let third = SessionTab(botID: "one", sessionID: "c")
        let fourth = SessionTab(botID: "two", sessionID: "d")
        var tabs = SessionTabs()
        tabs.select(botID: "one", visible: [first, third])
        XCTAssertEqual(tabs.entries, [first, third])
        tabs.open(first); tabs.open(third); tabs.open(first)
        XCTAssertEqual(tabs.entries, [first, third])
        tabs.close(first)
        XCTAssertEqual(tabs.active, third)
        tabs.select(botID: "two", visible: [second, fourth])
        XCTAssertEqual(tabs.entries, [second, fourth])
        XCTAssertNil(tabs.active)
        tabs.open(second); tabs.retain([first, fourth])
        XCTAssertEqual(tabs.entries, [fourth])
        XCTAssertEqual(tabs.active, fourth)
        tabs.close(fourth)
        XCTAssertTrue(tabs.entries.isEmpty)
        XCTAssertNil(tabs.active)
    }

    @MainActor func testEmptyGuideComposerRequiresConcreteConversation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        XCTAssertFalse(BotChat.showsComposer(for: nil))
        let created = await app.newConversation(bot.id)
        let id = try XCTUnwrap(created)
        let session = try XCTUnwrap(app.chatConversation(id))
        XCTAssertTrue(session.messages.isEmpty)
        XCTAssertTrue(BotChat.showsComposer(for: session), "An activated local draft can receive a message")
        var tabs = SessionTabs()
        let tab = SessionTab(botID: bot.id, sessionID: id)
        tabs.open(tab, temporary: true)
        tabs.close(tab)
        XCTAssertNil(tabs.active)
        XCTAssertFalse(BotChat.showsComposer(for: tabs.active.flatMap { active in app.conversations.first { $0.id == active.sessionID } }))
        XCTAssertEqual(tabs.lastBotID, bot.id, "The guide can create another chat for the same member")
    }

    @MainActor func testClosingTabPreservesProtectedSessionUntilExplicitCollapse() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let ordinary = try XCTUnwrap(app.newChat(bot.id))
        let ordinarySent = await app.send(bot: bot, conversation: ordinary, message: "Read response", dispatch: false, agent: nil)
        XCTAssertTrue(ordinarySent)
        await app.markConversationRead(ordinary)
        let unread = try XCTUnwrap(app.newChat(bot.id))
        let sent = await app.send(bot: bot, conversation: unread, message: "Unread response", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        let running = try XCTUnwrap(app.newChat(bot.id))
        let runningSent = await app.send(bot: bot, conversation: running, message: "Running fixture", dispatch: false, agent: nil)
        XCTAssertTrue(runningSent)
        await app.markConversationRead(running)
        let attention = try XCTUnwrap(app.newChat(bot.id))
        XCTAssertNotEqual(running, attention)
        let attentionSent = await app.send(bot: bot, conversation: attention, message: "Attention fixture", dispatch: false, agent: nil)
        XCTAssertTrue(attentionSent)
        await app.markConversationRead(attention)
        let resetRunning = await app.resetConversationState(running, status: "running")
        let setAttention = await app.resetConversationState(attention, needsYou: true)
        XCTAssertTrue(resetRunning && setAttention)
        var tabs = SessionTabs()
        let ordinaryTab = SessionTab(botID: bot.id, sessionID: ordinary)
        tabs.open(ordinaryTab)
        for (id, zh, en) in [(unread, "未读", "Unread"), (running, "进行中", "Running"), (attention, "需要你", "Needs you")] {
            let tab = SessionTab(botID: bot.id, sessionID: id)
            tabs.open(tab)
            tabs.open(ordinaryTab)
            let session = try XCTUnwrap(app.conversations.first { $0.id == id })
            XCTAssertTrue(session.requiresCloseConfirmation)
            p.language = .zh
            XCTAssertTrue(app.closeConfirmationMessage(session).contains(zh))
            XCTAssertTrue(app.closeConfirmationMessage(session).contains("左侧列表收起"))
            XCTAssertTrue(app.closeConfirmationMessage(session).contains("话题"))
            p.language = .en
            XCTAssertTrue(app.closeConfirmationMessage(session).contains(en))
            tabs.close(tab)
            XCTAssertFalse(tabs.entries.contains(tab))
            XCTAssertEqual(app.chatConversation(id), session)
            XCTAssertTrue(app.sidebarConversations(for: bot.id).contains { $0.id == id })
            XCTAssertFalse(app.collapseConversation(id))
            XCTAssertTrue(app.collapseConversation(id, confirmed: true))
            XCTAssertEqual(tabs.active, ordinaryTab)
            XCTAssertFalse(app.sidebarConversations(for: bot.id).contains { $0.id == id })
            XCTAssertTrue(app.conversations(for: bot.id).contains { $0.id == id })
        }
        tabs.close(ordinaryTab)
        XCTAssertNil(tabs.active)
    }

    @MainActor func testCollapsedConversationIsMemoryOnlyAndHistoryOrActivityRestoresSidebar() async throws {
        let storage = SkiffStorage(mode: .isolatedPersistent, testID: "collapsed-" + UUID().uuidString)
        let domain = try XCTUnwrap(storage.namespace)
        defer { storage.defaults.removePersistentDomain(forName: domain) }
        let p = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: gateway.origin, subject: "fixture")
        let oldDate = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))
        var sessions = [
            Conversation(id: "ordinary", botID: HostExample.bot),
            Conversation(id: "reply", botID: HostExample.bot),
            Conversation(id: "unread", botID: HostExample.bot),
            Conversation(id: "status", botID: HostExample.bot, status: "running", lastMessageAt: oldDate),
            Conversation(id: "attention", botID: HostExample.bot),
            Conversation(id: "flag", botID: HostExample.bot)
        ]
        let readBegan = expectation(description: "The visible chat already started acknowledging read")
        MockProtocol.respond = { request in
            let nodes: [[String: Any]] = [["node_id": localID, "name": "Local", "online": true, "engines": []]]
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case "/api/v1/nodes": return (200, MockProtocol.json(nodes))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (200, Data())
            case "/api/v1/sessions/unread/messages": return (200, MockProtocol.json(["items": []]))
            case "/api/v1/sessions/unread/read":
                readBegan.fulfill()
                Thread.sleep(forTimeInterval: 0.2)
                sessions[2].markRead()
                return (204, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let member: [String: Any] = ["id": HostExample.bot, "name": "Member", "persona": "", "model": "", "thinking": "", "default_node_id": NSNull(), "default_engine": ""]
                let raw = try JSONSerialization.jsonObject(with: JSONEncoder().encode(sessions))
                var payload: [String: Any] = ["bots": [member], "nodes": nodes, "sessions": raw]
                for name in ["tasks", "skills", "workers", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            default: XCTFail("Closing a tab must not issue a server mutation: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: gateway, store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertEqual(app.sidebarConversations(for: HostExample.bot).count, 4)
        var tabs = SessionTabs()
        let ordinary = SessionTab(botID: HostExample.bot, sessionID: "ordinary")
        for session in sessions { tabs.open(SessionTab(botID: session.botID, sessionID: session.id)) }
        tabs.open(ordinary)
        tabs.close(ordinary)
        XCTAssertEqual(tabs.active?.sessionID, "flag")
        XCTAssertEqual(app.sidebarConversations(for: HostExample.bot).count, 4)
        for session in sessions { XCTAssertTrue(app.collapseConversation(session.id, confirmed: true)) }
        XCTAssertTrue(app.sidebarConversations(for: HostExample.bot).isEmpty)
        XCTAssertEqual(app.conversations(for: HostExample.bot).count, sessions.count)
        await app.refresh()
        XCTAssertTrue(app.sidebarConversations(for: HostExample.bot).isEmpty, "An identical snapshot must not restore a closed session")

        let restored = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway,
                                store: store, transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        await restored.setSceneActive(false)
        await restored.restore()
        XCTAssertEqual(restored.sidebarConversations(for: HostExample.bot).count, 4)
        XCTAssertFalse(storage.defaults.dictionaryRepresentation().keys.contains { $0.hasPrefix("chat.collapsed.") })
        for session in sessions { XCTAssertTrue(restored.collapseConversation(session.id, confirmed: true)) }
        XCTAssertEqual(restored.conversations(for: HostExample.bot).count, sessions.count)
        restored.revealConversation("ordinary")
        XCTAssertEqual(restored.sidebarConversations(for: HostExample.bot).map(\.id), ["ordinary"])
        XCTAssertTrue(restored.collapseConversation("ordinary"))

        // New activity releases local suppression. The finished row competes for a history slot.
        sessions[1].last_message_at = Conversation.now()
        sessions[2].unread_count += 1
        sessions[3].status = "idle"
        sessions[4].needs_you = true
        sessions[5].unread_count = 1
        await restored.refresh()
        XCTAssertEqual(Set(restored.sidebarConversations(for: HostExample.bot).map(\.id)), ["reply", "unread", "attention", "flag"])
        XCTAssertEqual(restored.conversations(for: HostExample.bot).count, sessions.count)
        XCTAssertTrue(restored.collapseConversation("reply"))
        XCTAssertTrue(restored.sidebarConversations(for: HostExample.bot).contains { $0.id == "status" })
        await restored.setSceneActive(true)
        let activation = Task { await restored.activateConversation("unread") }
        await fulfillment(of: [readBegan], timeout: 2)
        XCTAssertTrue(restored.collapseConversation("unread", confirmed: true))
        await activation.value
        await restored.setSceneActive(false)
        XCTAssertFalse(restored.sidebarConversations(for: HostExample.bot).contains { $0.id == "unread" }, "A delayed read acknowledgement is not new activity")
        await restored.refresh()
        XCTAssertFalse(restored.sidebarConversations(for: HostExample.bot).contains { $0.id == "unread" })
        let reopened = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway,
                                store: store, transport: MockProtocol.session(), storage: storage)
        await reopened.setSceneActive(false)
        await reopened.restore()
        XCTAssertEqual(reopened.sidebarConversations(for: HostExample.bot).count, 4)
        XCTAssertFalse(reopened.sidebarConversations(for: HostExample.bot).contains { $0.id == "status" })
    }

    @MainActor func testHistoryDeletionConfirmationExplainsEachStatusAndDraft() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        for (session, zh, en) in [
            (Conversation(botID: bot.id, unread: 1), "未读", "Unread"),
            (Conversation(botID: bot.id, status: "running"), "进行中", "Running"),
            (Conversation(botID: bot.id, needsYou: true), "需要你", "Needs you")
        ] {
            XCTAssertTrue(app.requiresDeleteConfirmation(session))
            p.language = .zh
            XCTAssertTrue(app.deleteConfirmationMessage(session).contains(zh))
            p.language = .en
            XCTAssertTrue(app.deleteConfirmationMessage(session).contains(en))
        }
        let created = await app.newConversation(bot.id)
        let id = try XCTUnwrap(created)
        let clean = try XCTUnwrap(app.chatConversation(id))
        XCTAssertFalse(app.requiresDeleteConfirmation(clean))
        app.setDraftText("Unsent draft", sessionID: id)
        XCTAssertTrue(app.requiresDeleteConfirmation(clean))
        p.language = .zh
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("含草稿"))
        await app.uploadAttachments([.init(bytes: Data("draft".utf8), filename: "draft.txt", mime: "text/plain")], botID: bot.id, sessionID: id)
        XCTAssertTrue(app.requiresDeleteConfirmation(clean))
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("含附件"))
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("含草稿"))
        p.language = .en
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("Has attachments"))
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("Has draft text"))
        XCTAssertTrue(app.deleteConfirmationMessage(clean).contains("permanently deleted"))
        await app.requestSessionCleanup(clean, deleting: true)
        XCTAssertEqual(app.sessionCleanup?.row.id, id)
        XCTAssertTrue(app.conversations(for: bot.id).contains { $0.id == id })
    }

    @MainActor func testMemberProfileExplicitSaveAndValidation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        var draft = bot
        draft.name = "New name"
        XCTAssertEqual(app.workspace.bots.first?.name, bot.name)
        let renamed = await app.saveBotProfile(draft, baseline: bot)
        XCTAssertTrue(renamed)
        XCTAssertEqual(app.workspace.bots.first?.name, draft.name)
        let current = try XCTUnwrap(app.workspace.bots.first)
        draft = current
        draft.name = " "
        let empty = await app.saveBotProfile(draft, baseline: current)
        XCTAssertFalse(empty)
        draft.name = String(repeating: "a", count: 61)
        let longName = await app.saveBotProfile(draft, baseline: current)
        XCTAssertFalse(longName)
        draft = current
        draft.summary = String(repeating: "a", count: 121)
        let longSummary = await app.saveBotProfile(draft, baseline: current)
        XCTAssertFalse(longSummary)
        XCTAssertEqual(app.avatarPool.count, 27)
        let avatar = try XCTUnwrap(app.avatarPool.first { $0.id != current.softAvatarID })
        let bytes = await app.avatarData(fileID: avatar.file_id, filename: avatar.filename)
        XCTAssertNotNil(bytes.flatMap(UIImage.init(data:)))
        draft = current
        draft.avatar = avatar.id; draft.avatar_file_id = avatar.file_id; draft.avatar_filename = avatar.filename
        let avatarSaved = await app.saveBotProfile(draft, baseline: current)
        XCTAssertTrue(avatarSaved)
        XCTAssertEqual(app.workspace.bots.first?.avatar_filename, avatar.filename)
        XCTAssertEqual(app.workspace.bots.first?.summary, current.summary)
    }

    @MainActor func testSkillPickerHidesBuiltinAndAllowsRemovingEveryPersonalSkill() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let secretary = try XCTUnwrap(app.workspace.secretary)
        let hidden = Skill(id: "internal", name: "internal-sample", description: "Internal", builtin: true)
        let first = Skill(id: "first", name: "internal-sample", description: "Research independently")
        let second = Skill(id: "second", name: "Review", description: "Research findings")
        let third = Skill(id: "third", name: "Release notes", description: "Summarize changes")
        for skill in [first, second, third] {
            let saved = await app.saveSkill(skill, content: "# Skill", source: "")
            XCTAssertTrue(saved)
        }
        let rejected = await app.saveSkill(hidden, content: "# Internal", source: "")
        XCTAssertFalse(rejected)
        let seeded = await app.setBotSkills(botID: secretary.id, adding: [first.id], removing: [])
        XCTAssertTrue(seeded)
        let mounted = app.workspace.botDetails[secretary.id]?.skills ?? []
        let skills = app.workspace.skills + [hidden]
        var picker = MemberSkillSelection(skills: skills, mounted: mounted.union([hidden.id]))
        XCTAssertFalse(picker.selected.contains(hidden.id))
        XCTAssertTrue(picker.selected.contains(first.id))
        XCTAssertEqual(MemberSkillSelection.filtered([hidden, first, second, third], query: " research ").map(\.id), [first.id, second.id])
        XCTAssertEqual(MemberSkillSelection.filtered([hidden, first, second, third], query: "").map(\.id), [first.id, second.id, third.id])
        picker.toggle(hidden.id)
        XCTAssertFalse(picker.selected.contains(hidden.id))
        picker.toggle(first.id); picker.toggle(second.id); picker.toggle(third.id)
        XCTAssertEqual(picker.additions, [second.id, third.id])
        XCTAssertEqual(picker.removals, [first.id])
        let changed = await app.setBotSkills(botID: secretary.id, adding: picker.additions, removing: picker.removals)
        XCTAssertTrue(changed)
        XCTAssertEqual(app.workspace.botDetails[secretary.id]?.skills, mounted.union(picker.additions).subtracting(picker.removals))
    }

    func testRecommendedSkillSourceIDWireCompatibility() throws {
        var json: [String: Any] = ["id": "copy", "name": "Renamed", "description": "", "scope": "both",
                                   "version": 1, "source_ref": "", "source_type": "recommended"]
        XCTAssertNil(try JSONDecoder().decode(Skill.self, from: MockProtocol.json(json)).recommendedSkillID)
        json["recommended_skill_id"] = "immutable-recommendation"
        let skill = try JSONDecoder().decode(Skill.self, from: MockProtocol.json(json))
        XCTAssertEqual(skill.recommendedSkillID, "immutable-recommendation")
        let encoded = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(skill)) as? [String: Any])
        XCTAssertEqual(encoded["recommended_skill_id"] as? String, skill.recommendedSkillID)
    }

    func testSkillTagsParsingWireAndSearch() throws {
        XCTAssertEqual(parseSkillTags("  UI,  文档，界面 , UI， ，\n搜索\n,文档"), ["UI", "文档", "界面", "搜索"])
        XCTAssertEqual(parseSkillTags(" ， , \n"), [])
        var json: [String: Any] = [
            "id": "skill", "name": "Design", "description": "Review notes", "scope": "both",
            "version": 1, "source_ref": "", "source_type": "manual"
        ]
        let decoder = JSONDecoder()
        XCTAssertEqual(try decoder.decode(Skill.self, from: MockProtocol.json(json)).tags, [])
        json["tags"] = NSNull()
        XCTAssertEqual(try decoder.decode(Skill.self, from: MockProtocol.json(json)).tags, [])
        json["tags"] = ["界面", "Knowledge"]
        let skill = try decoder.decode(Skill.self, from: MockProtocol.json(json))
        XCTAssertEqual(skill.tags, ["界面", "Knowledge"])
        XCTAssertEqual(try decoder.decode(Skill.self, from: JSONEncoder().encode(skill)), skill)
        XCTAssertTrue(skill.matches(" DESIGN "))
        XCTAssertTrue(skill.matches("notes"))
        XCTAssertTrue(skill.matches("界面"))
        XCTAssertTrue(skill.matches("kNoWlEdGe"))
        XCTAssertFalse(skill.matches("unrelated"))
        XCTAssertEqual(MemberSkillSelection.filtered([skill, Skill(name: "Other"), Skill(builtin: true, tags: ["Knowledge"])], query: "knowledge"), [skill])
        let recommended = RecommendedSkill.preview(chinese: true)
        XCTAssertEqual(recommended.map { $0.tags ?? [] }, [["界面", "设计"], ["文档", "知识库"], ["知识库", "检索"], ["文档", "审查"], ["测试", "界面"], ["流程", "验收"]])
        XCTAssertEqual(recommended.map(\.tags), RecommendedSkill.preview(chinese: false).map(\.tags))
        XCTAssertEqual(recommended.filter { $0.matches("界面") }.map(\.slug), ["paico-design", "ui-auto-test"])
        XCTAssertEqual(NativeMarkdown.blocks("> **Note**\n> Use `code`"), [.quote("**Note**\nUse `code`")])
    }

    @MainActor func testSkillDetailDefaultsToReadingAndEditingIsSelectionScoped() {
        var presentation = SkillDetailPresentation()
        XCTAssertFalse(presentation.isEditing("one"))
        presentation.edit("one")
        XCTAssertTrue(presentation.isEditing("one"))
        XCTAssertFalse(presentation.isEditing("two"))
        presentation.browse()
        XCTAssertFalse(presentation.isEditing("one"))
        let draft = SkillEditorDraft(skill: Skill(tags: ["设计", "UI"]), content: "# Skill")
        XCTAssertEqual(draft.tags, "设计, UI")
    }

    @MainActor func testSkillDetailNativeReaderScreens() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previousWindow = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previousWindow?.makeKeyAndVisible() }
        for language in [Language.zh, .en] {
            preferences.language = language
            var skill = try XCTUnwrap(app.workspace.skills.first)
            skill.name = preferences.text("协作设计指南", "Collaborative design guide")
            skill.description = preferences.text("在不同设备上保持清晰一致的交互。", "Keep interactions clear and consistent across devices.")
            skill.tags = ["界面", "设计", "协作", "可访问性", "Documentation", "Accessibility", "深浅主题"]
            skill.references = [.init(path: "references/guide.md")]
            let content = preferences.text(
                "# 阅读规范\n\n以 **实际需求** 为准，使用 `SKILL.md` 记录约定。\n\n## 核对流程\n- 对齐主题\n- 检查布局\n\n> 保留必要的说明。\n\n```swift\nlet theme = \"dark\"\n```",
                "# Guidelines\n\nUse **real requirements** and record decisions in `SKILL.md`.\n\n## Review\n- Align themes\n- Check layout\n\n> Keep only necessary notes.\n\n```swift\nlet theme = \"dark\"\n```"
            )
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                let host = UIHostingController(rootView: NavigationStack {
                    SkillDetailView(skill: skill, content: content)
                }.environmentObject(preferences).environmentObject(app)
                    .environment(\.locale, preferences.locale))
                window.rootViewController = host
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(300))
                host.view.layoutIfNeeded()
                XCTAssertGreaterThan(host.view.bounds.width, 0)
                XCTAssertGreaterThan(host.view.bounds.height, 0)
                let image = UIGraphicsImageRenderer(bounds: host.view.bounds).image { _ in
                    window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                }
                let attachment = XCTAttachment(image: image)
                attachment.name = "Skill reader - \(language.rawValue) - \(style == .dark ? "dark" : "light")"
                attachment.lifetime = .keepAlways
                add(attachment)
            }
        }
    }

    @MainActor func testRecommendedSkillsRESTCopyDeleteAndReinstall() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: gateway.origin, subject: "fixture")
        let hidden = Skill(id: "hidden", name: "internal-sample", builtin: true, content: "# Internal")
        let ref = SkillReference(path: "references/guide + 中文.md", size: 5, hash: "hash")
        let manual = Skill(id: "manual", name: "Design", content: "# Unrelated")
        var personal: Skill?
        var serverInstalled = false
        var copies = 0
        var calls = [String]()
        var referenceJSON = true
        var referenceOffline = false
        func raw<T: Encodable>(_ value: T) throws -> Any {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        }
        func catalog(detail: Bool) -> RecommendedSkill {
            .init(id: "rec-1", slug: "paico-design", name: "Design", description: "Design apps",
                  scope: "both", tags: ["design"], recommendedRoles: ["design"], contentHash: "abc", referenceCount: 1,
                  references: [ref], content: detail ? "# Design" : nil, installed: serverInstalled, installedSkillId: serverInstalled ? personal?.id : nil)
        }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let nodes: [[String: Any]] = [["node_id": localID, "name": "Local", "online": true, "engines": []]]
            let path = request.url!.path
            switch (request.httpMethod!, path) {
            case ("GET", "/api/me"): return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case ("POST", "/api/v1/nodes/register-device"): return (200, Data())
            case ("GET", "/api/v1/nodes"): return (200, MockProtocol.json(nodes))
            case ("GET", "/api/v1/transfers"): return (200, MockProtocol.json([]))
            case ("GET", AppFixture.workspace), ("GET", AppFixture.workspace + "/delta"):
                let bot = Bot(id: HostExample.bot, name: "Secretary", kind: .secretary, skill_ids: [hidden.id])
                var payload: [String: Any] = ["bots": try raw([bot]), "nodes": nodes, "skills": try raw([hidden, manual] + [personal].compactMap { $0 })]
                for key in ["tasks", "workers", "sessions", "connectors"] { payload[key] = [] }
                return (200, HostExample.workspace(payload))
            case ("GET", "/api/v1/recommended-skills"):
                calls.append("list")
                return (200, try JSONEncoder().encode([catalog(detail: false)]))
            case ("GET", "/api/v1/recommended-skills/rec-1"):
                calls.append("detail")
                return (200, try JSONEncoder().encode(catalog(detail: true)))
            case ("POST", "/api/v1/recommended-skills/rec-1/install"):
                calls.append("install")
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], [:])
                copies += 1
                let skill = Skill(id: "copy-\(copies)", name: "Design", source_ref: "recommended:paico-design", source_type: "recommended", builtin: false,
                                  content: "# Design", referenceCount: 1, references: [ref], recommendedSkillID: "rec-1", tags: ["design"])
                personal = skill
                var response = skill; response.content = nil
                return (201, try JSONEncoder().encode(response))
            case ("GET", "/api/v1/skills/copy-1/references"):
                XCTAssertEqual(URLComponents(url: request.url!, resolvingAgainstBaseURL: false)?.queryItems, [URLQueryItem(name: "path", value: ref.path)])
                XCTAssertTrue(request.url!.absoluteString.contains("%2B"))
                if referenceOffline { throw URLError(.notConnectedToInternet) }
                return (200, referenceJSON ? MockProtocol.json(["content": "# Reference guide"]) : Data("# Reference guide".utf8))
            case ("PATCH", "/api/v1/skills/copy-1"):
                let fields = try XCTUnwrap(try JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(fields["tags"] as? [String], ["界面", "Review"])
                XCTAssertNil(fields["recommended_roles"])
                personal?.tags = fields["tags"] as? [String] ?? []
                return (200, Data())
            case ("DELETE", "/api/v1/skills/copy-1"):
                calls.append("delete"); personal = nil; return (204, Data())
            default: XCTFail("Unexpected request: \(request.httpMethod!) \(path)"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: p, gateway: gateway, store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertTrue(app.signedIn)
        XCTAssertEqual(app.workspace.skills.map(\.id), [manual.id])
        XCTAssertTrue(app.workspace.botDetails[HostExample.bot]?.skills.isEmpty == true)
        XCTAssertEqual(app.workspace.bots[0].skill_ids, [])
        XCTAssertNil(app.workspace.skillContent[hidden.id])

        let loaded = await app.loadRecommendedSkills()
        XCTAssertTrue(loaded)
        let summary = try XCTUnwrap(app.recommendedSkills.first)
        XCTAssertEqual(summary.fileCount, 1)
        XCTAssertEqual(summary.recommendedRoles, ["design"])
        XCTAssertEqual(summary.contentHash, "abc")
        XCTAssertNil(summary.content)
        XCTAssertTrue(summary.matches("design"))
        XCTAssertFalse(summary.installed, "An unrelated personal skill with the same name must not hide Add")
        XCTAssertNil(app.workspace.skills.first?.recommendedSkillID)
        let detail = await app.loadRecommendedSkill(summary.id)
        XCTAssertTrue(detail)
        XCTAssertEqual(app.recommendedSkills.first?.content, "# Design")
        // The server's explicit installation marker is authoritative even if
        // the personal copy has not arrived in the workspace snapshot yet.
        serverInstalled = true
        let serverMarkerLoaded = await app.loadRecommendedSkills()
        XCTAssertTrue(serverMarkerLoaded)
        XCTAssertTrue(app.recommendedSkills.first?.installed == true)
        let alreadyInstalled = await app.installRecommendedSkill(summary.id)
        XCTAssertTrue(alreadyInstalled)
        XCTAssertEqual(copies, 0)
        serverInstalled = false
        let markerCleared = await app.loadRecommendedSkills()
        XCTAssertTrue(markerCleared)
        XCTAssertFalse(app.recommendedSkills.first?.installed ?? true)

        let installed = await app.installRecommendedSkill(summary.id)
        XCTAssertTrue(installed)
        let copy = try XCTUnwrap(app.workspace.skills.first { $0.recommendedSkillID == summary.id })
        XCTAssertEqual(copy.id, "copy-1")
        XCTAssertEqual(copy.recommendedSkillID, summary.id)
        XCTAssertEqual(copy.references, [ref])
        XCTAssertEqual(copy.referenceCount, 1)
        XCTAssertEqual(copy.tags, ["design"])
        let referenceContent = try await app.loadSkillReference(skillID: copy.id, path: ref.path)
        XCTAssertEqual(referenceContent, "# Reference guide")
        referenceJSON = false
        let rawReference = try await app.loadSkillReference(skillID: copy.id, path: ref.path)
        XCTAssertEqual(rawReference, referenceContent)
        referenceOffline = true
        do {
            _ = try await app.loadSkillReference(skillID: copy.id, path: ref.path)
            XCTFail("Offline reference must not pretend to return its content")
        } catch {
            XCTAssertFalse(app.busy)
            XCTAssertNil(app.error, "The reference reader owns its local retry state")
        }
        var editedCopy = copy
        editedCopy.tags = parseSkillTags(" 界面，Review,界面")
        let savedTags = await app.saveSkill(editedCopy, content: "# Design", source: "")
        XCTAssertTrue(savedTags)
        XCTAssertEqual(app.workspace.skills.first { $0.id == copy.id }?.tags, ["界面", "Review"])
        XCTAssertEqual(app.workspace.skillContent[copy.id], "# Design")
        let draft = SkillEditorDraft(skill: copy, content: "# Design")
        XCTAssertFalse(draft.external)
        XCTAssertEqual(draft.source, "", "The platform source marker must not appear in the public link editor")
        XCTAssertEqual(app.recommendedSkills.first?.installedSkillId, copy.id)
        XCTAssertTrue(app.recommendedSkills.first?.installed == true)
        personal?.name = "Renamed copy"
        await app.refresh()
        let refreshedCatalog = await app.loadRecommendedSkills()
        XCTAssertTrue(refreshedCatalog)
        XCTAssertTrue(app.recommendedSkills.first?.installed == true, "A renamed copy is matched by source ID even with a stale false catalog flag")
        let refreshedDetail = await app.loadRecommendedSkill(summary.id)
        XCTAssertTrue(refreshedDetail)
        XCTAssertEqual(app.recommendedSkills.first?.installedSkillId, copy.id)
        let duplicate = await app.installRecommendedSkill(summary.id)
        XCTAssertTrue(duplicate)
        XCTAssertEqual(copies, 1)
        app.requestSkillDeletion(copy)
        await app.confirmSkillDeletion(try XCTUnwrap(app.deleteRequest))
        XCTAssertEqual(app.workspace.skills.map(\.id), [manual.id])
        XCTAssertFalse(app.recommendedSkills.first?.installed ?? true)
        XCTAssertNil(app.recommendedSkills.first?.installedSkillId)
        let reinstalled = await app.installRecommendedSkill(summary.id)
        XCTAssertTrue(reinstalled)
        XCTAssertEqual(app.workspace.skills.first { $0.recommendedSkillID == summary.id }?.id, "copy-2")
        XCTAssertEqual(app.recommendedSkills.first?.installedSkillId, "copy-2")
        XCTAssertEqual(calls, ["list", "detail", "list", "list", "install", "list", "detail", "delete", "install"])
        personal?.id = "remote-copy"
        personal?.name = "Renamed remotely"
        await app.refresh()
        XCTAssertEqual(app.recommendedSkills.first?.installedSkillId, "remote-copy")
        personal = nil
        await app.refresh()
        XCTAssertFalse(app.recommendedSkills.first?.installed ?? true)
        XCTAssertEqual(app.workspace.skills.map(\.id), [manual.id])
    }

    @MainActor func testPreviewRecommendedCatalogKeepsCopiesIndependent() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        XCTAssertEqual(app.recommendedSkills.map(\.slug), ["paico-design", "okf-generate", "okf-consume", "okf-audit", "ui-auto-test", "flow-closure-audit"])
        XCTAssertTrue(app.workspace.skills.allSatisfy(\.isPersonal))
        let recommendation = try XCTUnwrap(app.recommendedSkills.first)
        let manual = Skill(name: recommendation.name)
        let manualSaved = await app.saveSkill(manual, content: "# Unrelated", source: "")
        XCTAssertTrue(manualSaved)
        XCTAssertFalse(app.recommendedSkills.first?.installed ?? true)
        let installed = await app.installRecommendedSkill(recommendation.id)
        XCTAssertTrue(installed)
        let oldID = try XCTUnwrap(app.recommendedSkills.first?.installedSkillId)
        var copy = try XCTUnwrap(app.workspace.skills.first { $0.id == oldID })
        XCTAssertEqual(copy.tags, recommendation.tags)
        let file = try XCTUnwrap(copy.references?.first)
        let referenceBody = try await app.loadSkillReference(skillID: copy.id, path: file.path)
        XCTAssertTrue(referenceBody.contains(recommendation.description))
        copy.name = "Renamed personal copy"
        let saved = await app.saveSkill(copy, content: "# New content", source: "")
        XCTAssertTrue(saved)
        XCTAssertEqual(app.workspace.skillContent[oldID], "# New content")
        XCTAssertEqual(app.workspace.skills.first { $0.id == oldID }?.references, recommendation.references)
        XCTAssertEqual(app.workspace.skills.first { $0.id == oldID }?.source_type, "recommended")
        XCTAssertEqual(app.workspace.skills.first { $0.id == oldID }?.recommendedSkillID, recommendation.id)
        let duplicate = await app.installRecommendedSkill(recommendation.id)
        XCTAssertTrue(duplicate)
        XCTAssertEqual(app.workspace.skills.filter { $0.recommendedSkillID == recommendation.id }.map(\.id), [oldID])
        XCTAssertEqual(app.recommendedSkills.first?.name, recommendation.name)
        XCTAssertEqual(app.recommendedSkills.first?.content, recommendation.content)
        app.requestSkillDeletion(copy)
        await app.confirmSkillDeletion(try XCTUnwrap(app.deleteRequest))
        XCTAssertFalse(app.recommendedSkills.first?.installed ?? true)
        let reinstalled = await app.installRecommendedSkill(recommendation.id)
        XCTAssertTrue(reinstalled)
        XCTAssertNotEqual(app.recommendedSkills.first?.installedSkillId, oldID)
        XCTAssertTrue(app.workspace.skills.contains { $0.id == manual.id })
        XCTAssertEqual(app.workspace.skills.first { $0.id == app.recommendedSkills.first?.installedSkillId }?.name, recommendation.name)
    }

    @MainActor func testMemberDeletionExactPhraseAndFailureCompletionPhases() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let member = try XCTUnwrap(app.workspace.bots.first { !$0.protected })
        let protected = try XCTUnwrap(app.workspace.secretary)
        let chinese = MemberDeletionConfirmation(bot: member, chinese: true)
        let english = MemberDeletionConfirmation(bot: member, chinese: false)
        XCTAssertEqual(chinese.title, "删除派派「\(member.name)」")
        XCTAssertEqual(chinese.phrase, "我确认删除\(member.name)")
        XCTAssertTrue(chinese.impact.contains("该派派"))
        XCTAssertTrue(chinese.impact.contains("连接器"))
        XCTAssertEqual(english.title, "Delete Pai \"\(member.name)\"")
        XCTAssertEqual(english.phrase, "I confirm deleting \(member.name)")
        XCTAssertTrue(english.impact.contains("scheduled tasks"))
        for confirmation in [chinese, english] {
            XCTAssertFalse(confirmation.canDelete)
            confirmation.input = confirmation.phrase + "!"
            XCTAssertFalse(confirmation.canDelete)
            let wrong = await confirmation.confirm(in: app)
            XCTAssertFalse(wrong)
            confirmation.input = "  " + confirmation.phrase + " \n"
            XCTAssertTrue(confirmation.canDelete)
            XCTAssertTrue(app.workspace.bots.contains { $0.id == member.id })
        }
        let secretary = MemberDeletionConfirmation(bot: protected, chinese: true)
        secretary.input = secretary.phrase
        XCTAssertTrue(secretary.canDelete)

        let created = await app.newConversation(member.id)
        let session = try XCTUnwrap(created)
        let sent = await app.send(bot: member, conversation: session, message: "Demo task", dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
        XCTAssertTrue(sent)
        let confirmed = await app.confirmExecution(sessionID: session, nodeID: "preview-mac")
        XCTAssertTrue(confirmed)
        XCTAssertTrue(app.conversations.first { $0.id == session }?.activeWorkers == true)
        app.memberDeletionRequest = member
        var phases: [MemberDeletionConfirmation.Phase] = []
        let observer = chinese.$phase.sink { phases.append($0) }
        defer { observer.cancel() }
        let accepted = await chinese.confirm(in: app)
        XCTAssertTrue(accepted)
        XCTAssertEqual(chinese.phase, .completed)
        XCTAssertNil(chinese.failure)
        XCTAssertFalse(chinese.canDelete)
        XCTAssertNil(app.error)
        XCTAssertTrue(app.workspace.bots.contains { $0.id == member.id })
        let notice = try XCTUnwrap(app.pendingNotifications.first)
        XCTAssertEqual(notice.error_code, "ACTIVE_WORKERS_EXIST")
        XCTAssertTrue(app.hasPendingNotifications)
        for _ in 0..<40 where app.conversations.first(where: { $0.id == session })?.activeWorkers == true {
            try await Task.sleep(for: .milliseconds(100))
        }
        await app.retryNotification(notice)
        XCTAssertEqual(phases, [.waiting, .deleting, .completed])
        XCTAssertFalse(app.hasPendingNotifications)
        XCTAssertEqual(app.currentOperationToast?.resource_id, member.id)
        XCTAssertEqual(chinese.completedTitle, "已受理")
        XCTAssertFalse(app.workspace.bots.contains { $0.id == member.id })
        XCTAssertFalse(app.conversations.contains { $0.botID == member.id })
        XCTAssertEqual(app.memberDeletionRequest?.id, member.id, "The deletion request retains its snapshot after the member is removed")
    }

    @MainActor func testLifecycleNativeScreensInBothAppearances() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults); p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.secretary)
        let ordinary = try XCTUnwrap(app.workspace.bots.first { !$0.protected })
        let required = Skill(id: "personal", name: "internal-sample", description: "记录会议摘要")
        let optional = Skill(id: "review", name: "报告审阅", description: "核对报告和交付内容")
        for skill in [required, optional] {
            let saved = await app.saveSkill(skill, content: "# Skill", source: "")
            XCTAssertTrue(saved)
        }
        let mounted = await app.setBotSkill(botID: bot.id, skillID: required.id, mounted: true)
        XCTAssertTrue(mounted)
        let created = await app.newConversation(bot.id)
        let id = try XCTUnwrap(created)
        var tabs = SessionTabs()
        let tab = SessionTab(botID: bot.id, sessionID: id)
        tabs.open(tab)
        tabs.close(tab)

        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene); window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        func show<V: View>(_ view: V, style: UIUserInterfaceStyle) async throws {
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: view
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(800))
            window.layoutIfNeeded()
        }
        func capture(_ name: String) {
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name; attachment.lifetime = .keepAlways; add(attachment)
        }
        for style in [UIUserInterfaceStyle.light, .dark] {
            let mode = style == .light ? "Light" : "Dark"
            if scene.traitCollection.horizontalSizeClass == .regular {
                try await show(Workbench(initialTabs: tabs), style: style)
                XCTAssertEqual(app.activeConversation, try XCTUnwrap(app.mainSession(bot.id)).id)
                capture("Lifecycle main conversation - " + mode)
            } else {
                let draft = try XCTUnwrap(app.newChat(bot.id))
                try await show(NavigationStack { BotChat(bot: bot, requestedSession: draft) }, style: style)
                XCTAssertNotNil(app.newChatDraft(for: app.activeConversation))
                capture("Lifecycle unused draft - " + mode)
            }
            try await show(NavigationStack {
                MemberInformation(bot: bot)
                    .navigationTitle(bot.displayName(chinese: p.chinese)).navigationBarTitleDisplayMode(.inline)
            }, style: style)
            capture("Lifecycle member information - " + mode)
            try await show(NativeSheetSnapshotHost(content: NavigationStack {
                MemberInformation(bot: bot)
                    .navigationTitle(bot.displayName(chinese: p.chinese)).navigationBarTitleDisplayMode(.inline)
            }, sheet: MemberSkillPicker(bot: bot, skills: app.workspace.skills, mounted: app.workspace.botDetails[bot.id]?.skills ?? [])), style: style)
            capture("Lifecycle skill picker - " + mode)
            app.memberDeletionRequest = ordinary
            try await show(Workbench(initialTabs: tabs), style: style)
            capture("Lifecycle member deletion - " + mode)
            app.memberDeletionRequest = nil
        }
    }

    @MainActor func testVisibleConversationDoesNotRepublishUnchangedState() throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        let chat = Conversation(id: "active", botID: "pai")
        app.conversations = [chat]
        var changes = 0
        let observation = app.objectWillChange.sink { changes += 1 }
        defer { observation.cancel() }
        app.revealConversation(chat.id)
        app.discardEmptyComposer(chat.id)
        XCTAssertEqual(changes, 0)
        XCTAssertTrue(app.collapseConversation(chat.id))
        app.revealConversation(chat.id)
        XCTAssertNil(app.collapsedConversations[chat.id])
    }

    @MainActor func testVisibleConversationPrecedesLoading() async {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        app.conversations = [Conversation(id: "a", botID: "one"), Conversation(id: "b", botID: "one")]
        let old = UUID(), replacement = UUID(), next = UUID()
        app.setDraftText("Alpha", sessionID: "a")
        app.setDraftText("Bravo", sessionID: "b")
        app.selectVisibleConversation("a", owner: old, readingEarlier: true)
        XCTAssertEqual(app.activeConversation, "a")
        XCTAssertTrue(app.readingEarlier)
        app.selectVisibleConversation("a", owner: replacement, readingEarlier: true)
        app.leaveConversation("a", owner: old)
        await app.readVisibleConversation("a", owner: old)
        XCTAssertEqual(app.conversationOwner, replacement)
        XCTAssertTrue(app.readingEarlier)
        app.selectVisibleConversation("b", owner: next, readingEarlier: false)
        await app.readVisibleConversation("a", owner: replacement)
        app.leaveConversation("a", owner: replacement)
        XCTAssertEqual(app.activeConversation, "b")
        XCTAssertEqual(app.conversationOwner, next)
        XCTAssertFalse(app.readingEarlier)
        XCTAssertEqual(app.draftText(for: "a"), "Alpha")
        XCTAssertEqual(app.draftText(for: "b"), "Bravo")
    }

    @MainActor func testConversationActivationBelongsToNewestVisibleChat() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        try await AuthAcceptance.preparePreview(app)
        let id = try XCTUnwrap(app.conversations.first?.id)
        let previous = UUID(), current = UUID()
        await app.activateConversation(id, owner: previous)
        await app.activateConversation(id, owner: current)
        app.leaveConversation(id, owner: previous)
        XCTAssertEqual(app.activeConversation, id, "A replaced view cannot deactivate the newly mounted chat")
        app.leaveConversation(id, owner: current)
        XCTAssertNil(app.activeConversation)
    }

    @MainActor func testTopicSelectionOnWindowExpansion() {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        let first = SessionTab(botID: "one", sessionID: "a")
        let second = SessionTab(botID: "one", sessionID: "b")
        app.conversations = [Conversation(id: "a", botID: "one"), Conversation(id: "b", botID: "one")]
        var tabs = SessionTabs()
        tabs.open(first)
        let route = first.destination
        app.setDraftText("草稿 A", sessionID: first.id)
        tabs.open(second)
        app.setDraftText("草稿 B", sessionID: second.id)

        for preserve in [false, true] {
            let owner = UUID()
            app.activeConversation = second.id
            app.conversationOwner = owner
            app.leaveConversation(second.id, owner: owner, preserveComposer: preserve)
            XCTAssertNil(app.activeConversation)
            let restored = route.expandedSession(visible: app.chatConversation(app.activeConversation), tab: tabs.active)
            XCTAssertEqual(restored, second.id)
            XCTAssertEqual(app.draftText(for: restored), "草稿 B")
        }
        XCTAssertEqual(route.expandedSession(visible: app.chatConversation(first.id), tab: tabs.active), first.id)
        XCTAssertEqual(route.expandedSession(visible: Conversation(id: "z", botID: "two"), tab: tabs.active), first.id)
        XCTAssertEqual(route.expandedSession(visible: nil, tab: nil), first.id)
        XCTAssertEqual(Destination(id: "two", conversation: "z").expandedSession(visible: nil, tab: tabs.active), "z")
        tabs.close(second)
        XCTAssertEqual(tabs.active, first)
        XCTAssertEqual(app.draftText(for: tabs.active?.id), "草稿 A")
    }

    @MainActor func testRetiredStackCannotReplaceSelectedTopic() {
        let a = SessionTab(botID: "one", sessionID: "a")
        let b = SessionTab(botID: "one", sessionID: "b")
        var tabs = SessionTabs()
        var tablet = false
        let shared = Binding(get: { tabs }, set: { tabs = $0 })
        let phone = shared.forCurrentStack { !tablet }
        phone.wrappedValue.open(a)
        phone.wrappedValue.open(b)
        XCTAssertEqual(tabs.active, b)

        tablet = true
        let wide = shared.forCurrentStack { tablet }
        // The retiring phone bar can still synchronize its original destination.
        phone.wrappedValue.open(a)
        XCTAssertEqual(tabs.active, b)
        wide.wrappedValue.open(a)
        XCTAssertEqual(tabs.active, a)

        tablet = false
        wide.wrappedValue.open(b)
        XCTAssertEqual(tabs.active, a)
        let returned = shared.forCurrentStack { !tablet }
        returned.wrappedValue.open(b)
        XCTAssertEqual(tabs.active, b)
        returned.wrappedValue.close(b)
        XCTAssertEqual(tabs.active, a)
    }

    func testConversationLayoutUsesAvailableWindow() {
        for width: CGFloat in [390, 510, 599, 600, 613] {
            XCTAssertEqual(WorkbenchLayout(width: width), .phone)
        }
        for (width, rail, list): (CGFloat, CGFloat, CGFloat) in [
            (614, 50, 204), (669, 50, 204), (834, 56, 236), (1000, 60, 256), (1210, 60, 276)
        ] {
            XCTAssertEqual(WorkbenchLayout(width: width), .columns(rail: rail, list: list))
        }
        for scale: CGFloat in [1, 1.2, 1.5, 2] {
            var previous: CGFloat = 0
            for width in stride(from: CGFloat(510), through: 1366, by: 1) {
                let layout = WorkbenchLayout(width: width, textScale: scale)
                guard case let .columns(rail, list) = layout else {
                    XCTAssertEqual(previous, 0, "A larger window must not drop back to one column")
                    continue
                }
                let body = width - rail - list
                XCTAssertGreaterThanOrEqual(body, 32 + 328 * scale)
                XCTAssertGreaterThanOrEqual(list, 204)
                XCTAssertGreaterThanOrEqual(rail, 50)
                XCTAssertGreaterThanOrEqual(body, previous - 1)
                previous = body
            }
            XCTAssertGreaterThan(previous, 0)
        }
        XCTAssertEqual(WorkbenchLayout(width: 669, textScale: 1.5), .phone)
        XCTAssertEqual(WorkbenchLayout(width: 834 - 2 * 110), .columns(rail: 50, list: 204))
    }

    func testWorkbenchFitsOnBothSidesOfReservedRegion() {
        let size = CGSize(width: 834, height: 900)
        // A system edge strip can extend through the safe content vertically.
        // It does not split the window, even when the keyboard shortens it.
        let landscape = CGSize(width: 1210, height: 782)
        for x: CGFloat in [0, 1178] {
            let strip = CGRect(x: x, y: -32, width: 32, height: 834)
            XCTAssertEqual(WorkbenchSpace(size: landscape, reserved: [strip]), WorkbenchSpace(size: landscape))
        }
        let fold = CGRect(x: 300, y: 0, width: 24, height: 900)
        let split = WorkbenchSpace(size: size, reserved: [fold])
        XCTAssertEqual(split.layout.railWidth + split.layout.listWidth, fold.minX)
        XCTAssertEqual(split.gap, 24)
        XCTAssertEqual(split.leading, 0)
        XCTAssertEqual(split.trailing, 0)
        let narrow = WorkbenchSpace(size: size, reserved: [CGRect(x: 220, y: 0, width: 16, height: 900)])
        XCTAssertEqual(narrow.layout, .phone)
        XCTAssertEqual(narrow.leading, 236)
        XCTAssertEqual(narrow.trailing, 0)
        let edge = WorkbenchSpace(size: size, reserved: [CGRect(x: 614, y: 0, width: 16, height: 900)])
        XCTAssertEqual(edge.layout, .columns(rail: 50, list: 204))
        XCTAssertEqual(edge.trailing, 220)
        XCTAssertEqual(WorkbenchSpace(size: size, reserved: [CGRect(x: 100, y: 0, width: 50, height: 22)]).layout,
                       WorkbenchLayout(width: size.width))
        XCTAssertEqual(WorkbenchSpace(size: CGSize(width: 834, height: 150), reserved: [fold]).layout, split.layout)
    }

    func testDetailsUseSpaceAfterNavigationAndFolds() {
        func space(_ width: CGFloat, scale: CGFloat = 1, height: CGFloat = 834, fold: CGFloat? = nil) -> WorkbenchSpace {
            let regions = fold.map { [CGRect(x: $0, y: 0, width: 20, height: 834)] } ?? []
            return WorkbenchSpace(size: CGSize(width: width, height: height), textScale: scale, reserved: regions)
        }
        for width: CGFloat in [382, 510, 613] { XCTAssertEqual(space(width).details, .bottom) }
        for width: CGFloat in [614, 669, 834, 1000, 1099] { XCTAssertEqual(space(width).details, .center) }
        for width: CGFloat in [1100, 1210] {
            XCTAssertEqual(space(width).details, .sidebar(width: 304))
            XCTAssertEqual(space(width, height: 180).details, space(width).details)
        }
        XCTAssertEqual(space(1119, fold: 320).details, .center)
        XCTAssertEqual(space(1120, fold: 320).details, .sidebar(width: 304))
        XCTAssertEqual(space(1210, fold: 650).details, .center)
        XCTAssertEqual(space(1210, fold: 100).details, .center)
        XCTAssertEqual(space(1220, fold: 100).details, .sidebar(width: 304))
        XCTAssertEqual(space(1100, scale: 1.5).details, .center)
        XCTAssertEqual(space(669, scale: 1.5).details, .bottom)
        for scale: CGFloat in [1, 1.25, 1.5, 2] {
            for width in stride(from: CGFloat(614), through: 1700, by: 1) {
                let window = space(width, scale: scale)
                guard case let .sidebar(panel) = window.details else { continue }
                XCTAssertGreaterThanOrEqual(panel, 304)
                XCTAssertGreaterThanOrEqual(width - window.layout.railWidth - window.layout.listWidth - panel,
                                            WorkbenchLayout.minimums(scale).body)
            }
        }
    }

    func testDetailsPresentationHost() {
        for width: CGFloat in [613, 614, 639, 640, 669, 834, 1099, 1100, 1210] {
            let space = WorkbenchSpace(size: CGSize(width: width, height: 834))
            let center = (614..<1100).contains(width)
            XCTAssertEqual(space.details.needsRegularContainer(compactWindow: true, isolated: true), center)
            XCTAssertFalse(space.details.needsRegularContainer(compactWindow: false, isolated: true))
            XCTAssertFalse(space.details.needsRegularContainer(compactWindow: true, isolated: false))
        }
        let large = WorkbenchSpace(size: CGSize(width: 740, height: 834), textScale: 1.5)
        XCTAssertFalse(large.details.needsRegularContainer(compactWindow: true, isolated: true))
    }

    func testDetailsHaveOnePresenterPerWindow() {
        var route = PaiDetailsRoute.closed
        let wide = PaiDetailsPlacement.sidebar(width: 304)
        for placement: PaiDetailsPlacement in [.bottom, .center, wide] {
            route.update(open: false, placement: placement, editing: false)
            XCTAssertEqual(route, .closed)
        }
        route.update(open: true, placement: wide, editing: false)
        XCTAssertEqual(route, .sidebar)
        route.update(open: true, placement: .bottom, editing: true)
        XCTAssertEqual(route, .sidebar)
        route.update(open: true, placement: .bottom, editing: false)
        XCTAssertEqual(route, .sheet)
        route.update(open: true, placement: .center, editing: false)
        XCTAssertEqual(route, .sheet)
        route.update(open: true, placement: wide, editing: true)
        XCTAssertEqual(route, .sheet)
        route.update(open: true, placement: wide, editing: false)
        XCTAssertEqual(route, .dismissing)
        route.update(open: true, placement: .center, editing: false)
        XCTAssertEqual(route, .dismissing)
        route.didDismiss(open: true, placement: .center)
        XCTAssertEqual(route, .sheet)
        route.update(open: true, placement: wide, editing: false)
        route.didDismiss(open: true, placement: wide)
        XCTAssertEqual(route, .sidebar)
        route.update(open: false, placement: wide, editing: false)
        XCTAssertEqual(route, .closed)
        route.didDismiss(open: true, placement: .center)
        XCTAssertEqual(route, .closed, "A late dismiss callback cannot reopen a closed pane")
        route.update(open: true, placement: .center, editing: false)
        route.update(open: true, placement: wide, editing: false)
        route.didDismiss(open: false, placement: wide)
        XCTAssertEqual(route, .closed)
    }

    func testSSEParserIncrementalFramesIDsAndHeartbeat() throws {
        var parser = SSEParser()
        let stream = "\u{FEFF}event: ready\r\ndata: {\r\ndata: \"requires_snapshot\":true}\r\n\r\n: keepalive\n\nid: 99\nevent: node.registered\ndata: 设备\n\nid: 98\revent: node.deleted\rdata: {}\r\rdata: uncommitted"
        let frames = try stream.utf8.compactMap { try parser.push($0) }
        XCTAssertEqual(frames, [
            SSEFrame(event: "ready", id: nil, data: "{\n\"requires_snapshot\":true}"),
            SSEFrame(event: "node.registered", id: "99", data: "设备"),
            SSEFrame(event: "node.deleted", id: "98", data: "{}")
        ])
    }
    @MainActor func testNotificationReconnectBearerLastEventIDAndDeduplication() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let ready = "event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n"
        func frame(_ id: String, _ user: String = "owner") -> String {
            "id: \(id)\nevent: node.registered\ndata: {\"event_id\":\"\(id)\",\"type\":\"node.registered\",\"user_id\":\"\(user)\",\"resource_type\":\"node\",\"resource_id\":\"fixture\",\"occurred_at\":\"now\",\"payload\":{}}\n\n"
        }
        let lock = NSLock()
        var attempts = 0
        MockProtocol.respond = { request in
            lock.lock(); defer { lock.unlock() }
            attempts += 1
            XCTAssertEqual(request.url?.path, "/notifications/stream")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture-token")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "text/event-stream")
            switch attempts {
            case 1:
                XCTAssertNil(request.value(forHTTPHeaderField: "Last-Event-ID"))
                return (200, Data((ready + ": keepalive\n\n" + frame("100") + frame("99") + frame("101", "other")).utf8))
            case 2:
                XCTAssertEqual(request.value(forHTTPHeaderField: "Last-Event-ID"), "99")
                return (200, Data((ready + frame("100") + frame("98") + "event: resync-required\ndata: {}\n\n").utf8))
            default:
                XCTAssertNil(request.value(forHTTPHeaderField: "Last-Event-ID"))
                return (401, Data())
            }
        }
        var ids: [String] = [], readyCount = 0, resyncCount = 0, expired = false
        let stream = NotificationStream(gateway: gateway, transport: MockProtocol.session())
        await stream.run(token: "fixture-token", userID: "owner", expiresAt: .distantFuture) { signal in
            switch signal {
            case .ready: readyCount += 1
            case .resyncRequired: resyncCount += 1
            case .changed(let event): ids.append(event.event_id)
            case .expired: expired = true
            case .disconnected: break
            }
        }
        XCTAssertEqual(readyCount, 2)
        XCTAssertEqual(resyncCount, 1)
        XCTAssertEqual(ids, ["100", "99", "98"])
        XCTAssertTrue(expired)
    }
    @MainActor func testNotification401UsesRotatingBearerWithoutBrowserHeaders() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "old", email: "fixture@example.test", expiresAt: Date().addingTimeInterval(900),
                              origin: gateway.origin, refreshToken: "refresh-old", clientID: gateway.clientID)
        var requests: [String] = []
        let lock = NSLock()
        MockProtocol.respond = { request in
            lock.lock(); defer { lock.unlock() }
            if request.url?.path == "/oauth2/token" {
                requests.append("refresh")
                XCTAssertEqual(query(String(decoding: body(request), as: UTF8.self))["refresh_token"], "refresh-old")
                return (200, MockProtocol.json(["access_token": "new", "refresh_token": "refresh-new", "expires_in": 900]))
            }
            XCTAssertNil(request.value(forHTTPHeaderField: "X-Skiff-Browser-Id"))
            XCTAssertNil(request.value(forHTTPHeaderField: "X-Skiff-Browser-Name"))
            let token = request.value(forHTTPHeaderField: "Authorization") ?? ""
            requests.append(token)
            if token == "Bearer old" { return (401, Data()) }
            return (200, Data("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n".utf8))
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let ready = expectation(description: "SSE ready after refresh")
        let task = Task {
            await NotificationStream(gateway: gateway, transport: MockProtocol.session()).run(token: "old", userID: "owner", expiresAt: .distantFuture, auth: auth) { signal in
                if case .ready = signal { ready.fulfill() }
            }
        }
        await fulfillment(of: [ready], timeout: 3)
        task.cancel(); await task.value
        XCTAssertEqual(Array(requests.prefix(3)), ["Bearer old", "refresh", "Bearer new"])
        XCTAssertEqual(store.session?.refreshToken, "refresh-new")
    }
    @MainActor func testAppStateNotificationSnapshotAnd401ClearSession() async throws {
        let key = "skiff.sse.unit." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture-token", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: preferences.installationID, origin: Gateway.local, subject: "fixture")
        let ready = "event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n"
        let frame = "id: 1\nevent: node.registered\ndata: {\"event_id\":\"1\",\"type\":\"node.registered\",\"user_id\":\"owner\",\"resource_type\":\"node\",\"resource_id\":\"peer\",\"occurred_at\":\"now\",\"payload\":{}}\n\n"
        let scheduleFrame = "id: 2\nevent: schedule.updated\ndata: {\"event_id\":\"2\",\"type\":\"schedule.updated\",\"user_id\":\"owner\",\"resource_type\":\"schedule\",\"resource_id\":\"preview-schedule-active\",\"occurred_at\":\"now\",\"payload\":{\"operation\":\"update\",\"status\":\"active\",\"enabled\":true}}\n\n"
        var schedule = try XCTUnwrap(ScheduledTask.preview(chinese: false).first)
        schedule.running_at = Conversation.now()
        let scheduleJSON = try JSONSerialization.jsonObject(with: JSONEncoder().encode([schedule]))
        let lock = NSLock()
        var sentEvent = false, snapshotCount = 0
        MockProtocol.respond = { request in
            lock.lock(); defer { lock.unlock() }
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture-token")
            switch request.url?.path {
            case "/api/logout": return (200, Data())
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner", "name": sentEvent ? "Updated" : "Initial"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                snapshotCount += 1
                var nodes = [["node_id": localID, "name": "Local", "online": true, "engines": []] as [String: Any]]
                if sentEvent { nodes.append(["node_id": "peer", "name": "New peer", "online": true, "engines": []]) }
                var payload: [String: Any] = ["nodes": nodes]
                payload["schedules"] = sentEvent ? scheduleJSON : []
                payload["schedule_limits"] = ["max_active": 20, "min_interval_hours": 12]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/notifications/stream":
                if !sentEvent {
                    sentEvent = true
                    return (200, Data((ready + frame + scheduleFrame).utf8))
                }
                return (snapshotCount >= 2 ? 401 : 503, Data())
            default: XCTFail("Unexpected path: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: preferences, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session())
        var observedPeer = false
        var observedAccount = false
        var observedSchedule = false
        let observer = app.feed.$value.sink { snapshot in
            observedPeer = observedPeer || snapshot.nodes.contains { $0.id == "peer" }
            observedAccount = observedAccount || snapshot.account?.name == "Updated"
            observedSchedule = observedSchedule || snapshot.schedules.contains(where: \.running)
        }
        defer { observer.cancel() }
        await app.restore()
        for _ in 0..<100 where app.signedIn { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertTrue(observedPeer, "Ready and event should trigger a new REST snapshot without polling")
        XCTAssertTrue(observedAccount, "Ready / event must fetch the latest /me profile")
        XCTAssertTrue(observedSchedule, "schedule.updated updates the running state from the workspace snapshot")
        XCTAssertFalse(app.signedIn)
        XCTAssertNil(store.session)
        XCTAssertEqual(app.error as? SkiffError, .expired)
        XCTAssertFalse(app.notificationReady)
        XCTAssertTrue(app.workspace.nodes.isEmpty)
        await app.startPreview()
        XCTAssertTrue(app.preview)
        XCTAssertFalse(app.notificationReady)
        await app.signOut()
    }
    @MainActor func testLinearPaletteFollowsLightAndDarkAppearance() throws {
        func assertRGB(_ color: Color, _ hex: UInt32, style: UIUserInterfaceStyle, file: StaticString = #filePath, line: UInt = #line) {
            // Resolve in the SwiftUI environment; UIKit's Color bridge on iOS 18
            // can resolve eagerly using the simulator's current appearance.
            var environment = EnvironmentValues()
            environment.colorScheme = style == .dark ? .dark : .light
            let resolved = color.resolve(in: environment)
            XCTAssertEqual(Int((resolved.red * 255).rounded()), Int((hex >> 16) & 255), file: file, line: line)
            XCTAssertEqual(Int((resolved.green * 255).rounded()), Int((hex >> 8) & 255), file: file, line: line)
            XCTAssertEqual(Int((resolved.blue * 255).rounded()), Int(hex & 255), file: file, line: line)
            XCTAssertEqual(resolved.opacity, 1, accuracy: 0.001, file: file, line: line)
        }
        assertRGB(LinearStyle.canvas, 0x08090A, style: .dark)
        assertRGB(LinearStyle.tabletList, 0x101114, style: .dark)
        assertRGB(LinearStyle.tabletListSelection, 0x1D2026, style: .dark)
        assertRGB(LinearStyle.tabletInspectorLine, 0x202329, style: .dark)
        assertRGB(LinearStyle.tabletRailSelection, 0x2A303A, style: .dark)
        assertRGB(LinearStyle.tabletRailSelectedInk, 0xF0F3F8, style: .dark)
        assertRGB(LinearStyle.sidebar, 0x0F1011, style: .dark)
        assertRGB(LinearStyle.surface, 0x141517, style: .dark)
        assertRGB(LinearStyle.line, 0x23252A, style: .dark)
        assertRGB(LinearStyle.paiAvatar, 0x1E212A, style: .dark)
        assertRGB(LinearStyle.canvas, 0xFFFFFF, style: .light)
        assertRGB(LinearStyle.tabletList, 0xF8F9FB, style: .light)
        assertRGB(LinearStyle.tabletListSelection, 0xEEF0F4, style: .light)
        assertRGB(LinearStyle.tabletInspectorLine, 0xE8EBEF, style: .light)
        assertRGB(LinearStyle.tabletRailSelection, 0xDFE3E9, style: .light)
        assertRGB(LinearStyle.tabletRailSelectedInk, 0x252C39, style: .light)
        assertRGB(LinearStyle.sidebar, 0xF7F8F9, style: .light)
        assertRGB(LinearStyle.surface, 0xF0F1F4, style: .light)
        assertRGB(LinearStyle.line, 0xE4E6EB, style: .light)
        assertRGB(LinearStyle.paiAvatar, 0xF1F2F6, style: .light)
        assertRGB(LinearStyle.accent, 0x5E6AD2, style: .dark)
        assertRGB(LinearStyle.accent, 0x5E6AD2, style: .light)
        // A standalone EnvironmentValues has the system tint. Check the built app's catalog binding.
        let name = try XCTUnwrap(Bundle.main.object(forInfoDictionaryKey: "NSAccentColorName") as? String)
        XCTAssertEqual(name, "AccentColor")
        assertRGB(Color(name), 0x5E6AD2, style: .light)
        assertRGB(Color(name), 0xA4AAFF, style: .dark)
    }

    @MainActor func testLinearPreviewCoreScreensRender() async throws {
        let key = "skiff.linear.preview." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults)
        preferences.language = .en
        let app = AppState(preferences: preferences, store: MemoryStore())
        try await AuthAcceptance.preparePreview(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let conversation = try XCTUnwrap(app.conversations(for: bot.id).first)
        let desktop = try XCTUnwrap(app.workspace.nodes.first { $0.type == "desktop" })
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previousWindow = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previousWindow?.makeKeyAndVisible() }

        // Render the real SwiftUI views with isolated offline data on the target
        // simulator, keeping snapshots as test artifacts for visual inspection.
        func snapshot<Content: View>(_ title: String, style: UIUserInterfaceStyle = .dark, embedNavigation: Bool = true, appOverride: AppState? = nil, @ViewBuilder content: () -> Content) async throws {
            window.overrideUserInterfaceStyle = style
            let root = Group { if embedNavigation { NavigationStack { content() } } else { content() } }
                .environmentObject(preferences).environmentObject(appOverride ?? app)
                .environment(\.locale, preferences.locale)
            let host = UIHostingController(rootView: root)
            window.rootViewController = host
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(title.hasPrefix("Stage3") || title.hasPrefix("Audit fix - Manage") ? 650 : 250))
            host.view.layoutIfNeeded()
            XCTAssertGreaterThan(host.view.bounds.width, 0)
            XCTAssertGreaterThan(host.view.bounds.height, 0)
            let image = UIGraphicsImageRenderer(bounds: host.view.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = title
            attachment.lifetime = .keepAlways
            add(attachment)
        }

        try await snapshot("Linear - Chat - Dark") { BotChat(bot: bot, requestedSession: conversation.id) }
        try await snapshot("Linear - Chat - Light", style: .light) { BotChat(bot: bot, requestedSession: conversation.id) }
        try await snapshot("Linear - Pai sidebar") { WorkspaceList(area: .bots) }
        try await snapshot("Linear - New task") { NewTaskView() }
        try await snapshot("Linear - Desktop CLI agents") { NodeDetail(node: desktop) }
        try await snapshot("Linear - Markdown code block") {
            ScrollView {
                MarkdownText(content: "**Example**\n\n```swift\nlet title = \"Skiff\"\nprint(title)\n```\n")
                    .padding(16)
            }.background(LinearStyle.canvas)
        }
        try await snapshot("Member conversations") { ChatPanel(tab: .sessions, bot: bot.id, session: conversation, choose: { _ in }, navigate: { _ in }) }
        try await snapshot("Member information") { MemberInformation(bot: bot) }
        for language in [Language.en, .zh] {
            preferences.language = language
            await app.startPreview()
            let member = try XCTUnwrap(app.workspace.bots.first { !$0.protected })
            var failedMessage = ChatMessage(id: "failed", user: true, content: "Check the release notes")
            failedMessage.status = "failed"; failedMessage.error = preferences.text("模型暂不可用", "Model unavailable")
            for style in [UIUserInterfaceStyle.light, .dark] {
                let suffix = "\(language.rawValue)-\(style == .dark ? "Dark" : "Light")"
                try await snapshot("Stage2 navigation " + suffix, style: style, embedNavigation: false) { Workbench() }
                let signedOut = AppState(preferences: preferences, store: MemoryStore())
                try await snapshot("Clean login " + suffix, style: style, embedNavigation: false, appOverride: signedOut) { LoginView() }
                try await snapshot("Clean profile " + suffix, style: style) { ProfileView(secondaryNavigation: false) }
                let skill = try XCTUnwrap(app.workspace.skills.first)
                try await snapshot("Clean skill " + suffix, style: style) { SkillDetailView(skill: skill, content: app.workspace.skillContent[skill.id] ?? "") }
                try await snapshot("Clean terminal " + suffix, style: style) { TerminalView(node: desktop) }
                try await snapshot("Clean remote desktop " + suffix, style: style) { RemoteDesktopView(node: desktop) }
                try await snapshot("Stage2 tasks " + suffix, style: style, embedNavigation: false) { Workbench(initialArea: .tasks) }
                try await snapshot("Stage2 member information " + suffix, style: style) { MemberInformation(bot: member).navigationTitle(member.name) }
                if let task = app.workspace.tasks.first { try await snapshot("Stage2 task details " + suffix, style: style) { TaskDetail(initial: task) } }
                try await snapshot("Audit user retry " + suffix, style: style) {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 12) {
                            Text(failedMessage.content)
                            FailedMessageActions(sessionID: "mock", message: failedMessage)
                        }.frame(maxWidth: .infinity, alignment: .leading).padding()
                    }
                }
                try await snapshot("Audit native Markdown " + suffix, style: style) {
                    ScrollView {
                        MarkdownText(content: "# Plan\n\n1. First step\n- **Review** *today* with `code`\n\n| Topic | Result |\n| --- | --- |\n| QA | Passed |\n| A longer description | [Open](https://example.test) |\n\n```swift\nlet title = \"Skiff\"\nprint(title)\n```")
                            .frame(maxWidth: .infinity, alignment: .leading).padding()
                    }
                }
                let newID = await app.newConversation(member.id)
                let workerConversation = try XCTUnwrap(newID)
                let workerSent = await app.send(bot: member, conversation: workerConversation, message: preferences.text("整理发布说明", "Review release notes"), dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
                XCTAssertTrue(workerSent)
                try await snapshot("Audit actual execution card " + suffix, style: style) { BotChat(bot: member, requestedSession: workerConversation) }
                let workerConfirmed = await app.confirmExecution(sessionID: workerConversation, nodeID: "preview-mac")
                XCTAssertTrue(workerConfirmed)
                try await snapshot("Audit actual chat Worker " + suffix, style: style) { BotChat(bot: member, requestedSession: workerConversation) }
            }
        }
        let imageBytes = UIGraphicsImageRenderer(size: CGSize(width: 64, height: 48)).image { context in
            UIColor.systemBlue.setFill(); context.fill(CGRect(x: 0, y: 0, width: 64, height: 48))
        }.pngData()!
        let createdSession = await app.newConversation(bot.id)
        let attachmentSession = try XCTUnwrap(createdSession)
        await app.uploadAttachments([.init(bytes: imageBytes, filename: "Sample.png", mime: "image/png"), .init(bytes: Data("Sample".utf8), filename: "Notes.txt", mime: "text/plain")], botID: bot.id, sessionID: attachmentSession)
        try await snapshot("Stage2 attachment draft") { BotChat(bot: bot, requestedSession: attachmentSession) }
        let attachmentSent = await app.send(bot: bot, conversation: attachmentSession, message: "", dispatch: false, agent: nil); XCTAssertTrue(attachmentSent)
        try await snapshot("Stage2 attachment message", style: .light) { BotChat(bot: bot, requestedSession: attachmentSession) }
        try await snapshot("Linear - Node") { NodeDetail(node: desktop) }
        try await snapshot("Linear - Devices") { WorkspaceList(area: .nodes) }
        // Verify the real list and agent-row views in both languages and themes.
        // The iPad's middle column has a 225–340 pt width, not the full screen.
        var sharedAgent = try XCTUnwrap(desktop.registeredAgents.first { $0.quota != nil })
        sharedAgent.quota?.scope = "shared"
        sharedAgent.quota?.summary = "Provider summary"
        for language in [Language.en, .zh] {
            preferences.language = language
            await app.startPreview()
            for style in [UIUserInterfaceStyle.light, .dark] {
                let suffix = "\(language.rawValue) - \(style == .dark ? "Dark" : "Light")"
                try await snapshot("Telemetry - Nodes - " + suffix, style: style) {
                    if scene.traitCollection.horizontalSizeClass == .regular {
                        HStack(spacing: 0) {
                            WorkspaceList(area: .nodes, selected: desktop.id, select: { _, _ in })
                                .frame(width: 270)
                            LinearDivider(vertical: true)
                            NodeDetail(node: desktop)
                                .frame(maxWidth: .infinity)
                        }
                    } else {
                        WorkspaceList(area: .nodes)
                    }
                }
                try await snapshot("Telemetry - Agent quotas - " + suffix, style: style) {
                    Form {
                        Section("Agents") {
                            ForEach(desktop.registeredAgents) { NodeAgentRow(agent: $0) }
                            NodeAgentRow(agent: sharedAgent)
                        }.listRowBackground(LinearStyle.surface)
                    }
                }
                try await snapshot("Managed Agent - Node detail - " + suffix, style: style) { NodeDetail(node: desktop) }
                try await snapshot("Managed Agent - Model editor - " + suffix, style: style) {
                    NodeAgentEditor(nodeID: desktop.id, agent: desktop.registeredAgents.first!)
                }
                try await snapshot("Manual Agent - Model editor - " + suffix, style: style) {
                    NodeAgentEditor(nodeID: desktop.id, agent: desktop.registeredAgents[1])
                }
                try await snapshot("Stage3 - Model sheet - " + suffix, style: style, embedNavigation: false) {
                    NativeSheetSnapshotHost(content: NavigationStack { NodeDetail(node: desktop) },
                                            sheet: NavigationStack { NodeAgentEditor(nodeID: desktop.id, agent: desktop.registeredAgents[1]) })
                }
                try await snapshot("Stage3 - Manage agents - " + suffix, style: style, embedNavigation: false) {
                    NativeSheetSnapshotHost(content: NavigationStack { NodeDetail(node: desktop) },
                                            sheet: NavigationStack { ManageAgentsView(nodeID: desktop.id) }.presentationDetents([.large]))
                }
                try await snapshot("Stage3 - Create member - " + suffix, style: style, embedNavigation: false) {
                    NativeSheetSnapshotHost(content: NavigationStack { WorkspaceList(area: .bots) },
                                            sheet: NavigationStack { MemberCreateView(onSaved: {}) })
                }
                try await snapshot("Stage3 - Account center - " + suffix, style: style, embedNavigation: false) {
                    if UIDevice.current.userInterfaceIdiom == .pad {
                        NativeSheetSnapshotHost(content: NavigationStack { ProfileView(secondaryNavigation: true) },
                                                sheet: NavigationStack { AccountCenterView(sheet: true) }.presentationDetents([.large]))
                    } else {
                        NavigationStack { AccountCenterView() }
                    }
                }
                try await snapshot("Execution - Explicit alternative - " + suffix, style: style) {
                    ScrollView {
                        ExecutionRouteView(sessionID: conversation.id, route: .init(
                            status: "agent_unavailable", node_id: desktop.id, node_name: desktop.name,
                            engine: "gemini", message: preferences.text("Gemini 暂不可用。", "Gemini is unavailable."),
                            model: "gemini-standard", thinking: "medium", candidates: [.init(engine: "codex", name: "Codex"), .init(engine: "claude", name: "Claude")]
                        ), disabled: false).padding(12)
                    }.background(LinearStyle.canvas)
                }
            }
        }
        preferences.language = .en
        try await snapshot("Linear - Sign in", embedNavigation: false, appOverride: AppState(preferences: preferences, store: MemoryStore())) { LoginView() }
        try await snapshot("Linear - Local files settings") { NodeDetail(node: app.workspace.nodes.first { $0.id == app.localNodeID }!) }
        let browser = try XCTUnwrap(app.workspace.nodes.first { $0.isBrowser })
        try await snapshot("Linear - Browser detail", style: .light) { NodeDetail(node: browser) }
        try await snapshot("Linear - Terminal") { TerminalView(node: desktop) }
        try await snapshot("Linear - Remote desktop") { RemoteDesktopView(node: desktop) }

        // Actual affected views, using isolated preview data for all four theme/language combinations.
        let auditStorage = SkiffStorage(mode: .isolatedFresh)
        let auditApp = AppState(preferences: preferences, store: MemoryStore(), storage: auditStorage)
        for language in [Language.en, .zh] {
            preferences.language = language
            await auditApp.startPreview(includeWorkerDecisions: true)
            let recommendation = try XCTUnwrap(auditApp.recommendedSkills.first)
            let manual = await auditApp.saveSkill(Skill(name: recommendation.name), content: "# Unrelated", source: "")
            XCTAssertTrue(manual)
            let auditNode = try XCTUnwrap(auditApp.workspace.nodes.first { $0.id == desktop.id })
            let disabled = await auditApp.setAgentEnabled(nodeID: auditNode.id, engine: "claude", enabled: false)
            XCTAssertTrue(disabled)
            let auditSession = try XCTUnwrap(auditApp.conversations.first { $0.id == "preview-decision" })
            let auditMessage = try XCTUnwrap(auditSession.pendingCard)
            let auditDecision = try XCTUnwrap(auditMessage.workerDecision)
            for style in [UIUserInterfaceStyle.light, .dark] {
                let suffix = "\(language.rawValue)-\(style == .dark ? "Dark" : "Light")"
                try await snapshot("Audit fix - Skill same name - " + suffix, style: style, appOverride: auditApp) { AddSkillSheet(onClose: {}) }
                try await snapshot("Audit fix - Worker cancel - " + suffix, style: style, appOverride: auditApp) {
                    ScrollView { WorkerDecisionCard(sessionID: auditSession.id, messageID: auditMessage.id, decision: auditDecision, status: nil).padding(12) }
                }
                try await snapshot("Audit fix - Disabled agent - " + suffix, style: style, appOverride: auditApp) { NodeDetail(node: auditNode) }
                try await snapshot("Audit fix - Manage disabled agent - " + suffix, style: style, embedNavigation: false, appOverride: auditApp) {
                    NativeSheetSnapshotHost(content: NavigationStack { NodeDetail(node: auditNode) },
                                            sheet: NavigationStack { ManageAgentsView(nodeID: auditNode.id) }.presentationDetents([.large]))
                }
            }
            let installed = await auditApp.installRecommendedSkill(recommendation.id)
            XCTAssertTrue(installed)
            for style in [UIUserInterfaceStyle.light, .dark] {
                let suffix = "\(language.rawValue)-\(style == .dark ? "Dark" : "Light")"
                try await snapshot("Audit fix - Skill installed - " + suffix, style: style, appOverride: auditApp) { AddSkillSheet(onClose: {}) }
            }
        }
    }
    override func tearDown() { MockProtocol.respond = nil; super.tearDown() }
    @MainActor func testManagedCLITransitions() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let index = try XCTUnwrap(app.workspace.nodes.firstIndex { $0.id == "preview-mac" })
        var probe = try JSONDecoder().decode(AgentProbe.self, from: Data(#"{"managed":true,"engine":"codex","found":false,"runnable":false,"status":"not_installed"}"#.utf8))
        XCTAssertEqual(probe.primaryAction, "install")
        probe.progress = .init(action: "install", bytes: 4, total: 5)
        XCTAssertEqual(probe.primaryAction, "cancel")
        probe.progress = nil; probe.status = "needs_login"; probe.found = true
        XCTAssertEqual(probe.primaryAction, "login")
        probe.status = "update_required"
        XCTAssertEqual(probe.primaryAction, "update")
        probe.status = "update_available"
        XCTAssertEqual(probe.primaryAction, "toggle")
        XCTAssertTrue(probe.updatable)
        app.workspace.nodes[index].agent_probes = [probe]
        let removed = await app.manageCLI(nodeID: "preview-mac", engine: "codex", action: "uninstall")
        XCTAssertTrue(removed)
        XCTAssertEqual(app.workspace.nodes[index].managedCLIs.first?.primaryAction, "install")
    }

    @MainActor func testManageAgentsPreviewAndNativeScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let mac = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
        let linux = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-server" })
        XCTAssertTrue(mac.canManageExternalAgents)
        XCTAssertTrue(linux.canManageExternalAgents, "Offline devices retain the management entry")
        XCTAssertFalse(app.workspace.nodes.contains(where: \.isCloud))
        XCTAssertFalse(try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-ios" }).canManageExternalAgents)
        var fixture = mac
        fixture.owned = nil
        XCTAssertTrue(fixture.canManageExternalAgents)
        fixture.owned = false
        XCTAssertFalse(fixture.canManageExternalAgents)
        fixture.owned = true
        fixture.supports_agents = false
        XCTAssertFalse(fixture.canManageExternalAgents)
        XCTAssertEqual(linux.availability("codex"), .available)
        XCTAssertFalse(linux.canSetExternalAgent("codex", enabled: true))
        XCTAssertFalse(mac.canSetExternalAgent("gemini", enabled: true))
        XCTAssertFalse(mac.canSetExternalAgent("zcode", enabled: true))
        let offlineScan = await app.probeAgents(nodeID: linux.id)
        XCTAssertFalse(offlineScan)
        let offlineEnable = await app.setAgentEnabled(nodeID: linux.id, engine: "codex", enabled: true)
        XCTAssertFalse(offlineEnable)
        let scanned = await app.probeAgents(nodeID: mac.id)
        XCTAssertTrue(scanned)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == mac.id }?.agent_probes?.map(\.engine), AgentProbe.supportedEngines)
        let record = try XCTUnwrap(mac.externalAgent("codex"))
        let disabled = await app.setAgentEnabled(nodeID: mac.id, engine: "codex", enabled: false)
        XCTAssertTrue(disabled)
        XCTAssertFalse(try XCTUnwrap(app.workspace.nodes.first { $0.id == mac.id }).visibleAgents.contains { $0.id == record.id })
        let enabled = await app.setAgentEnabled(nodeID: mac.id, engine: "codex", enabled: true)
        XCTAssertTrue(enabled)
        XCTAssertTrue(try XCTUnwrap(app.workspace.nodes.first { $0.id == mac.id }).visibleAgents.contains { $0.id == record.id })

        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previousWindow = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previousWindow?.makeKeyAndVisible() }
        func snapshot<Content: View>(_ title: String, style: UIUserInterfaceStyle, @ViewBuilder content: () -> Content) async throws {
            window.overrideUserInterfaceStyle = style
            let host = UIHostingController(rootView: content()
                .environmentObject(preferences).environmentObject(app)
                .environment(\.locale, preferences.locale))
            window.rootViewController = host
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(650))
            host.view.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = title
            attachment.lifetime = .keepAlways
            add(attachment)
        }
        let index = try XCTUnwrap(app.workspace.nodes.firstIndex { $0.id == mac.id })
        app.workspace.nodes[index].agent_probes = [
            .init(managed: true, latest_version: "0.179.0", engine: "codex", found: true, runnable: true, status: "update_available", version: "0.176.0"),
            .init(managed: true, engine: "claude", found: true, runnable: false, status: "needs_login", version: "2.1.353"),
            .init(managed: true, engine: "agy", found: false, runnable: false, status: "not_installed"),
            .init(managed: true, engine: "pi-agent", found: false, runnable: false, status: "not_installed"),
            .init(managed: true, engine: "opencode", found: false, runnable: false, status: "not_installed"),
            .init(managed: true, engine: "qwen", found: false, runnable: false, status: "not_installed"),
            .init(managed: true, engine: "kimi", found: false, runnable: false, status: "not_installed"),
            .init(managed: true, progress: .init(action: "install", bytes: 32, total: 100), engine: "gemini", found: false, runnable: false, status: "not_installed")
        ]
        for language in [Language.zh, .en] {
            preferences.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                let suffix = "\(language.rawValue)-\(style == .dark ? "dark" : "light")"
                try await snapshot("Manage agents device " + suffix, style: style) {
                    NavigationStack { NodeDetail(node: mac) }
                }
                try await snapshot("Manage agents online " + suffix, style: style) {
                    NativeSheetSnapshotHost(content: NavigationStack { NodeDetail(node: mac) },
                                            sheet: ManageAgentsView(nodeID: mac.id).presentationDetents([.large]))
                }
                try await snapshot("Manage agents offline " + suffix, style: style) {
                    NativeSheetSnapshotHost(content: NavigationStack { NodeDetail(node: linux) },
                                            sheet: ManageAgentsView(nodeID: linux.id).presentationDetents([.large]))
                }
            }
        }
    }
    @MainActor func testExternalAgentWireContractAndAuthenticationFailure() async throws {
        let key = "skiff.external-agents." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: "fixture")
        var agents: [[String: Any]] = [["id": HostExample.other, "engine": "codex", "name": "Codex", "command": "", "enabled": true, "auth_status": "authenticated", "ready": true]]
        var engine: Any = NSNull()
        var patchCount = 0
        var scans = 0
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            switch request.url?.path {
            case "/api/logout": return (200, Data())
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let node: [String: Any] = ["node_id": "mac", "name": "Mac", "online": true, "engines": ["codex"], "device_type": "desktop", "supports_agents": true, "default_worker_engine": engine, "agents": agents, "agent_probes": [
                    ["engine": "codex", "found": true, "runnable": true, "available": true, "status": "available",
                     "models": [["id": "external/model", "is_default": true, "supported_thinking_levels": ["off"]]]],
                    ["engine": "agy", "found": true, "runnable": false, "available": false, "status": "unavailable"]
                ]]
                let local: [String: Any] = ["node_id": localID, "name": "Local", "online": true, "engines": []]
                var payload: [String: Any] = ["nodes": [node, local]]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/nodes/mac":
                XCTAssertEqual(request.httpMethod, "PATCH")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(Set(fields.keys), ["default_worker_engine"])
                engine = try XCTUnwrap(fields["default_worker_engine"])
                patchCount += 1
                return (200, Data())
            case "/api/v1/nodes/mac/agents":
                XCTAssertEqual(request.httpMethod, "POST")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(fields["engine"] as? String, "codex")
                XCTAssertEqual(fields["enabled"] as? Bool, true)
                agents[0]["enabled"] = true
                return (200, Data())
            case "/api/v1/nodes/mac/probe-agents":
                XCTAssertEqual(request.httpMethod, "POST")
                scans += 1
                return (200, MockProtocol.json(["agent_probes": [
                    ["engine": "codex", "found": true, "runnable": true, "status": "available"],
                    ["engine": "zcode", "found": true, "runnable": true, "status": "available"]
                ]]))
            case "/api/v1/nodes/mac/agents/\(HostExample.other)":
                XCTAssertEqual(request.httpMethod, "PATCH")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                if let enabled = fields["enabled"] as? Bool {
                    XCTAssertFalse(enabled)
                    XCTAssertEqual(Set(fields.keys), ["enabled"])
                    agents[0]["enabled"] = enabled
                    return (200, Data())
                }
                XCTAssertEqual(fields["model"] as? String, "external/model")
                XCTAssertEqual(fields["thinking"] as? String, "off")
                XCTAssertEqual(Set(fields.keys), ["model", "thinking"])
                agents[0].merge(fields) { _, new in new }
                patchCount += 1
                return (200, Data())
            default: XCTFail("Unexpected path: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false)
        await app.restore()
        let hosts = try XCTUnwrap(app.hosts)
        XCTAssertTrue(hosts.receive(.ready, from: try XCTUnwrap(hosts.account)))
        try await app.reload(refreshNodes: true)
        let mac = try XCTUnwrap(app.workspace.nodes.first { $0.id == "mac" })
        XCTAssertNil(mac.default_worker_engine)
        XCTAssertEqual(mac.defaultWorkerCandidates.map(\.engine), ["codex"])
        XCTAssertEqual(mac.readyWorkerEngine, "codex")
        XCTAssertEqual(mac.probe("codex")?.catalog.effectiveDefault?.id, "external/model")
        XCTAssertEqual(mac.availability("agy"), .unavailable)
        XCTAssertFalse(mac.canSetExternalAgent("agy", enabled: true))
        let unauthenticated = await app.setAgentEnabled(nodeID: mac.id, engine: "agy", enabled: true)
        XCTAssertFalse(unauthenticated)
        let invalid = await app.setDefaultWorker(nodeID: mac.id, engine: "agy")
        XCTAssertFalse(invalid)
        let selected = await app.setDefaultWorker(nodeID: mac.id, engine: "codex")
        XCTAssertTrue(selected)
        XCTAssertEqual(app.workspace.nodes.first?.default_worker_engine, "codex")
        let cleared = await app.setDefaultWorker(nodeID: mac.id, engine: "")
        XCTAssertTrue(cleared)
        XCTAssertTrue(engine is NSNull)
        XCTAssertNil(app.workspace.nodes.first?.default_worker_engine)
        var manual = try XCTUnwrap(mac.registeredAgents.last)
        manual.model = "external/model"; manual.thinking = "off"
        let manualSaved = await app.saveAgent(nodeID: mac.id, agent: manual)
        XCTAssertTrue(manualSaved)
        XCTAssertEqual(patchCount, 3)
        let switchedOff = await app.setAgentEnabled(nodeID: mac.id, engine: "codex", enabled: false)
        XCTAssertTrue(switchedOff)
        let switchedOn = await app.setAgentEnabled(nodeID: mac.id, engine: "codex", enabled: true)
        XCTAssertTrue(switchedOn)
        let scanned = await app.probeAgents(nodeID: mac.id)
        XCTAssertTrue(scanned)
        XCTAssertEqual(scans, 1)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == mac.id }?.availability("zcode"), .available,
                       "The returned probe list must be shown even if the snapshot still has older probes")
        await app.signOut()
    }
    @MainActor func testExecutionCandidateSelectionAndConflictRefresh() async throws {
        let key = "skiff.execution." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: "fixture")
        let decoder = JSONDecoder()
        let routeJSON: [String: Any] = ["task_id": "task", "activity_id": "original", "status": "agent_unavailable", "node_id": "mac", "node_name": "Mac", "engine": "gemini", "model": "codex-standard", "thinking": "high", "message": "Unavailable", "candidates": [["engine": "codex", "name": "Codex"], ["engine": "claude", "name": "Claude"]], "options": [["id": "mac", "name": "Mac", "online": true, "engines": ["codex"]]]]
        let route = try decoder.decode(ExecutionRoute.self, from: MockProtocol.json(routeJSON))
        XCTAssertEqual(route.engine, "gemini")
        XCTAssertEqual(route.model, "codex-standard")
        XCTAssertEqual(route.thinking, "high")
        XCTAssertEqual(route.alternatives.map(\.engine), ["codex", "claude"])
        var updated = route
        updated.message = "Default agent disconnected"
        updated.activity_id = "changed"
        let changedJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(updated)) as? [String: Any])
        var messages: [[String: Any]] = [["id": "original", "role": "assistant", "content": "Unavailable", "execution_route": routeJSON]]
        var posts = 0
        var handled = false
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/logout": return (200, Data())
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let bot: [String: Any] = ["id": HostExample.bot, "name": "Bot", "persona": "", "model": "", "thinking": "", "default_node_id": "mac", "default_engine": "", "last_node_id": "mac", "last_engine": "gemini", "worker_model": "", "worker_thinking": "low"]
                let session: [String: Any] = ["id": "session", "bot_id": HostExample.bot, "title": "Task", "status": "idle", "unread_count": 0, "has_unread": false, "needs_you": !handled, "messages": messages]
                var payload: [String: Any] = ["bots": [bot], "sessions": [session], "nodes": [["node_id": localID, "name": "Local", "online": true, "engines": [], "device_type": "ios", "supports_agents": false], ["node_id": "mac", "name": "Mac", "online": true, "engines": ["codex"], "supports_agents": true, "device_type": "desktop"]]]
                for name in ["tasks", "skills", "workers", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/sessions/session/execution":
                XCTAssertEqual(request.httpMethod, "POST")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                posts += 1
                XCTAssertEqual(fields["confirm"] as? Bool, true)
                XCTAssertEqual(fields["node_id"] as? String, "mac")
                XCTAssertNil(fields["engine"])
                XCTAssertNil(fields["associate_node"])
                XCTAssertEqual(fields["local_path"] as? String, "/Demo/项目 A")
                XCTAssertEqual(fields["task_id"] as? String, "task")
                XCTAssertEqual(fields["activity_id"] as? String, posts == 1 ? "original" : "changed")
                XCTAssertNil(fields["model"], "Do not carry the unavailable target's model to its replacement")
                XCTAssertNil(fields["thinking"])
                if posts == 1 {
                    messages[messages.count - 1]["card_status"] = "expired"
                    messages.append(["id": "changed", "role": "assistant", "content": "Codex disconnected", "execution_route": changedJSON])
                    return (409, MockProtocol.json(["execution_route": changedJSON, "error": "Codex disconnected"]))
                }
                handled = true
                messages[messages.count - 1]["card_status"] = "confirmed"
                messages.append(["id": "success", "role": "assistant", "content": "Submitted"])
                return (202, MockProtocol.json(["worker_id": "worker", "session_id": "session", "text": "Submitted"]))
            default: XCTFail("Unexpected path: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        XCTAssertEqual(bot.last_node_id, "mac")
        XCTAssertEqual(bot.last_engine, "gemini")
        XCTAssertNil(bot.fields["worker_model"])
        XCTAssertNil(bot.fields["worker_thinking"])
        let worker = try decoder.decode(Worker.self, from: MockProtocol.json(["id": "w", "bot_id": HostExample.bot, "task": "task", "status": "queued", "node_id": "mac", "engine": "codex", "log_summary": "", "model": "external/model", "thinking": "low"]))
        XCTAssertEqual(worker.model, "external/model")
        XCTAssertEqual(worker.thinking, "low")
        let missing = await app.confirmExecution(sessionID: "session", nodeID: localID)
        XCTAssertFalse(missing)
        XCTAssertEqual(posts, 0)
        let conflict = await app.confirmExecution(sessionID: "session", nodeID: "mac", startingDirectory: "/Demo/项目 A")
        XCTAssertFalse(conflict)
        XCTAssertEqual(posts, 1)
        let latest = try XCTUnwrap(app.conversations.first?.messages.last)
        XCTAssertEqual(latest.id, "changed")
        XCTAssertEqual(latest.execution_route, updated)
        XCTAssertTrue(app.conversations.first?.needs_you == true)
        let confirmed = await app.confirmExecution(sessionID: "session", nodeID: "mac", startingDirectory: "/Demo/项目 A")
        XCTAssertTrue(confirmed)
        XCTAssertEqual(posts, 2)
        XCTAssertFalse(app.conversations.first?.needs_you == true)
        await app.signOut()
    }
    @MainActor func testBrowserEphemeralityAndNativeWireContract() throws {
        let data = MockProtocol.json(["node_id": "browser-1", "name": "Safari", "online": true,
            "device_type": "browser", "ephemeral": true, "engines": [], "owned": true,
            "supports_agents": false, "supports_file_transfer": false, "supports_terminal": false,
            "supports_remote_desktop": false])
        var browser = try JSONDecoder().decode(Node.self, from: data)
        XCTAssertTrue(browser.isBrowser)
        XCTAssertTrue(browser.visible)
        XCTAssertFalse(browser.canTransfer || browser.canDesktop || browser.canTerminal || browser.supportsAgents)
        var w = Workspace(); w.nodes = [browser]
        XCTAssertTrue(w.agentChoices.isEmpty)
        XCTAssertTrue(w.agentChoices.isEmpty)
        browser.online = false; w.nodes = [browser]
        XCTAssertTrue(w.visibleNodes.isEmpty)
        let registration = DeviceTransferController.registration(userID: "user", nodeID: "ios-1", name: "iPhone")
        XCTAssertEqual(registration["type"] as? String, "register")
        let caps = try XCTUnwrap(registration["capabilities"] as? [String: Any])
        XCTAssertEqual(caps["supports_file_transfer"] as? Bool, true)
        let osVersion = "\(UIDevice.current.systemName) \(UIDevice.current.systemVersion)"
        XCTAssertEqual(registration["os_version"] as? String, osVersion)
        XCTAssertEqual(caps["os_version"] as? String, osVersion)
        for key in ["supports_agents", "supports_terminal", "supports_remote_desktop"] {
            XCTAssertEqual(caps[key] as? Bool, false)
        }
        let ws = try DeviceTransferController.socketRequest(origin: Gateway.local, token: "fixture")
        XCTAssertEqual(ws.url?.path, "/ws/node")
        XCTAssertEqual(ws.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
        XCTAssertNil(ws.value(forHTTPHeaderField: "Origin"))
        let bundle = Bundle.main
        XCTAssertEqual(bundle.object(forInfoDictionaryKey: "UIFileSharingEnabled") as? Bool, true)
        XCTAssertEqual(bundle.object(forInfoDictionaryKey: "LSSupportsOpeningDocumentsInPlace") as? Bool, true)
        XCTAssertEqual(DirectICE.fallback(["stun:fixture.invalid:3478"]), ["stun:fixture.invalid:3478"])
        XCTAssertEqual(DirectICE.servers(nil, fallback: []).first?.urlStrings, DirectICE.defaults)
    }
    func testStage3AccountRefreshSharesLatestRotationWithoutReplacingBusinessBearer() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = KeychainStore(service: "app.skiff.stage3." + UUID().uuidString)
        defer { try? store.clear() }
        try store.write(.init(token: "business-0", email: "fixture@example.test", expiresAt: .distantFuture,
                              origin: gateway.origin, refreshToken: "refresh-0", clientID: gateway.clientID))
        let lock = NSLock()
        var count = 0
        MockProtocol.respond = { request in
            lock.withLock {
                if request.url?.path.hasSuffix("/oauth2/token") == true {
                    let fields = query(String(decoding: body(request), as: UTF8.self))
                    XCTAssertEqual(fields["refresh_token"], "refresh-\(count)")
                    XCTAssertEqual(fields["grant_type"], "refresh_token")
                    let isAccount = fields["resource"] == gateway.origin + "/api/me"
                    XCTAssertEqual(fields["scope"], isAccount ? "account:read account:write" : nil)
                    XCTAssertEqual(fields["resource"], isAccount ? gateway.origin + "/api/me" : gateway.resource)
                    count += 1
                    return (200, MockProtocol.json(["access_token": isAccount ? "account" : "business-1", "refresh_token": "refresh-\(count)", "expires_in": 900]))
                }
                XCTAssertEqual(request.url?.path, "/identity-api/api/me")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer account")
                return (200, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        async let firstAccount = auth.accountToken()
        async let secondAccount = auth.accountToken()
        let firstPair = try await (firstAccount, secondAccount)
        XCTAssertEqual(firstPair.0, firstPair.1)
        XCTAssertEqual(try store.read()?.token, "business-0")
        XCTAssertEqual(try store.read()?.refreshToken, "refresh-1")
        async let a = auth.accountToken(rejectedToken: firstPair.0)
        async let b = auth.validSession(rejectedToken: "business-0")
        let (account, business) = try await (a, b)
        XCTAssertEqual(account, "account")
        XCTAssertEqual(business.token, "business-1")
        let latest = try XCTUnwrap(store.read())
        XCTAssertEqual(latest.token, "business-1")
        XCTAssertEqual(latest.refreshToken, "refresh-3")
        _ = try await auth.accountRequest("/api/me")
        XCTAssertEqual(count, 3)
        // Entitlement errors cannot clear an otherwise valid business session.
        MockProtocol.respond = { _ in (403, MockProtocol.json(["error": "invalid_scope"])) }
        do { _ = try await auth.accountToken(rejectedToken: account); XCTFail("Unexpected account access") }
        catch { XCTAssertEqual(try store.read(), latest) }
        MockProtocol.respond = { _ in (400, MockProtocol.json(["error": "invalid_target"])) }
        do { _ = try await auth.accountToken(rejectedToken: account); XCTFail("Unexpected account access") }
        catch { XCTAssertEqual(try store.read(), latest) }
        MockProtocol.respond = { _ in (400, MockProtocol.json(["error": "invalid_grant"])) }
        do { _ = try await auth.accountToken(rejectedToken: account); XCTFail("Unexpected account access") }
        catch { XCTAssertEqual(error as? SkiffError, .expired) }
        XCTAssertNil(try store.read())
    }

    @MainActor func testStage3PATReauthenticationReplaysOnceAndClearsPlaintext() async throws {
        let preview = PreviewAccountAPI()
        var calls: [String] = []
        let model = AccountCenterModel(request: { path, method, fields in
            calls.append(method + " " + path)
            return try preview.request(path, method: method, fields: fields ?? [:])
        })
        await model.load()
        XCTAssertNotNil(model.person)
        await model.beginPAT(.create(name: "Fixture", days: 30))
        XCTAssertEqual(model.sheet, .reauthenticate)
        XCTAssertEqual(model.pending, .create(name: "Fixture", days: 30))
        XCTAssertEqual(calls.suffix(2), ["POST /api/me/personal-access-tokens", "POST /api/reauth/verification-codes"])
        await model.verifyAndReplay("111111")
        XCTAssertNotNil(model.error)
        XCTAssertNotNil(model.pending)
        await model.verifyAndReplay("123456")
        XCTAssertNil(model.error)
        XCTAssertEqual(model.sheet, .revealed)
        XCTAssertNotNil(model.revealedToken)
        XCTAssertNil(model.pending)
        XCTAssertEqual(calls.filter { $0 == "POST /api/me/personal-access-tokens" }.count, 2)
        XCTAssertTrue(model.tokens.allSatisfy { $0.token == nil })
        let created = try XCTUnwrap(model.tokens.first)
        model.closeSheet()
        XCTAssertNil(model.revealedToken)
        await model.beginPAT(.revoke(created.id))
        XCTAssertFalse(model.tokens.contains { $0.id == created.id })
        let separateSession = PreviewAccountAPI()
        let revokeModel = AccountCenterModel(request: { path, method, fields in
            try separateSession.request(path, method: method, fields: fields ?? [:])
        })
        await revokeModel.load()
        let id = try XCTUnwrap(revokeModel.tokens.first?.id)
        await revokeModel.beginPAT(.revoke(id))
        XCTAssertEqual(revokeModel.pending, .revoke(id))
        XCTAssertEqual(revokeModel.sheet, .reauthenticate)
        await revokeModel.verifyAndReplay("123456")
        XCTAssertTrue(revokeModel.tokens.isEmpty)
        XCTAssertNil(revokeModel.pending)
        XCTAssertNil(revokeModel.sheet)
    }

    func testAccountDeletionPhrase() {
        for (phrase, expected) in [(AccountDeletionPhrase.chinese, "我确认注销账号"), (.english, "I confirm account deletion")] {
            XCTAssertTrue(phrase.matches(expected))
            for invalid in ["", String(expected.dropLast()), expected + " ", " " + expected, expected + "\n",
                            expected + "x", "我确认注销帐号", "i confirm account deletion", "I confirm  account deletion"] {
                XCTAssertFalse(phrase.matches(invalid))
            }
        }
        XCTAssertFalse(AccountDeletionPhrase.chinese.matches(AccountDeletionPhrase.english.rawValue))
        XCTAssertFalse(AccountDeletionPhrase.english.matches(AccountDeletionPhrase.chinese.rawValue))
    }

    @MainActor func testStage3ContactChangeAndDeletionPreviewContract() async throws {
        let preview = PreviewAccountAPI()
        let model = AccountCenterModel(request: { path, method, fields in
            try preview.request(path, method: method, fields: fields ?? [:])
        })
        await model.load()
        let started = try await model.read(AccountCodeReply.self, "/api/me/contact-changes", "POST",
                                           ["action": "bind", "contact_type": "email", "verification_contact": "phone"])
        let step = "/api/me/contact-changes/" + HTTPClient.segment(try XCTUnwrap(started.id))
        XCTAssertEqual(started.retry_after, 60)
        try await model.raw(step + "/verify-existing", "POST", ["verification_code": "123456"])
        _ = try await model.read(AccountCodeReply.self, step + "/target-code", "POST", ["identifier": "new@example.test"])
        let updated = try await model.read(IdentityPerson.self, step + "/confirm", "POST", ["verification_code": "123456"])
        XCTAssertEqual(updated.email, "new@example.test")
        XCTAssertTrue(updated.email_verified)
        let unbind = try await model.read(AccountCodeReply.self, "/api/me/contact-changes", "POST", ["action": "unbind", "contact_type": "phone"])
        let unbindPath = "/api/me/contact-changes/" + HTTPClient.segment(try XCTUnwrap(unbind.id))
        try await model.raw(unbindPath + "/verify-existing", "POST", ["verification_code": "123456"])
        let unlinked = try await model.read(IdentityPerson.self, unbindPath + "/confirm", "POST", [:])
        XCTAssertNil(unlinked.phone)
        XCTAssertFalse(unlinked.phone_verified)
        do {
            _ = try await model.read(AccountCodeReply.self, "/api/me/contact-changes", "POST", ["action": "unbind", "contact_type": "email"])
            XCTFail("Last verified contact cannot be unlinked")
        } catch { XCTAssertEqual(error as? SkiffError, .http(409, "last_login_contact")) }
        let fields = ["identifier": "new@example.test", "confirmation": "我确认注销账号"]
        _ = try await model.read(AccountCodeReply.self, "/api/me/deletion/verification-codes", "POST", fields)
        let deleted = try await model.read(AccountCodeReply.self, "/api/me/deletion", "POST", fields.merging(["verification_code": "123456"]) { _, new in new })
        XCTAssertEqual(deleted.status, "deleted")
    }

    @MainActor func testDeclaredEffortsAndStaleApproval() async throws {
        let levels = ["low", "medium", "high", "xhigh", "max", "ultra", "persistent", "new_v1", "new_v2"]
        let invalid = ["-flag", "é", "a b", "x\\n", String(repeating: "x", count: 33), "new_v2"]
        let model = AgentModelCatalog.Model(id: "one", supported_thinking_levels: levels + invalid, default_thinking: "new_v1")
        let catalog = AgentModelCatalog(models: [model], default_model: "one")
        XCTAssertEqual(model.levels, levels)
        XCTAssertEqual(AgentModelCatalog.Model(id: "two", supported_thinking_levels: (0...32).map { "x" + String($0) }).levels.count, 32)
        XCTAssertEqual(levels.suffix(4).map { NodeAgent.thinkingLabel($0, chinese: true) }, ["超高", "持续", "new_v1", "new_v2"])
        XCTAssertEqual(catalog.resolve(NodeAgent(model: "one", thinking: "new_v2")).thinking, "new_v2")
        XCTAssertEqual(catalog.resolve(NodeAgent(model: "one", thinking: "retired")).thinking, "retired")

        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), storage: storage)
        await app.startPreview()
        let index = try XCTUnwrap(app.workspace.nodes.firstIndex { $0.id == "preview-mac" })
        let node = app.workspace.nodes[index]
        var missing = node
        missing.engines = ["agy"]
        XCTAssertNil(missing.readyWorkerEngine)
        missing.default_worker_engine = nil
        XCTAssertEqual(missing.readyWorkerEngine, "agy")
        let old = try XCTUnwrap(node.registeredAgents.first { $0.engine == "codex" })
        var wrong = old
        wrong.model = "codex-standard"
        wrong.thinking = "xhigh"
        let accepted = await app.saveAgent(nodeID: node.id, agent: wrong)
        XCTAssertFalse(accepted)
        let bot = try XCTUnwrap(app.workspace.secretary)
        let created = await app.newConversation(bot.id)
        let session = try XCTUnwrap(created)
        let sent = await app.send(bot: bot, conversation: session, message: "Demo task", dispatch: true, agent: .init(node: node.id, engine: "codex"))
        XCTAssertTrue(sent)
        let card = try XCTUnwrap(app.conversations.first { $0.id == session }?.pendingCard)
        XCTAssertEqual(card.execution_route?.engine, "codex")
        let disabled = await app.setAgentEnabled(nodeID: node.id, engine: "codex", enabled: false)
        XCTAssertTrue(disabled)
        XCTAssertEqual(app.workspace.nodes[index].default_worker_engine, "codex")
        XCTAssertNil(app.workspace.nodes[index].readyWorkerEngine)
        let switched = await app.setDefaultWorker(nodeID: node.id, engine: "agy")
        XCTAssertTrue(switched)
        let count = app.workspace.workers.count
        let confirmed = await app.confirmExecution(sessionID: session, nodeID: node.id, messageID: card.id)
        XCTAssertFalse(confirmed)
        XCTAssertEqual(app.workspace.workers.count, count)
        let conversation = try XCTUnwrap(app.conversations.first { $0.id == session })
        XCTAssertEqual(conversation.messages.first { $0.id == card.id }?.card_status, "expired")
        XCTAssertEqual(conversation.pendingCard?.execution_route?.engine, "agy")
        let cleared = await app.setDefaultWorker(nodeID: node.id, engine: nil)
        XCTAssertTrue(cleared)
        app.workspace.nodes[index].engines = ["agy"]
        XCTAssertNil(app.workspace.nodes[index].readyWorkerEngine)
    }

    @MainActor func testStage3ModelCompatibilityAndAgentAvailability() async throws {
        let key = "skiff.stage3." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let probe = try JSONDecoder().decode(AgentProbe.self, from: MockProtocol.json([
            "engine": "codex", "found": true, "runnable": true,
            "models": [["id": "standard", "is_default": true, "supported_thinking_levels": ["off", "low"], "default_thinking": "low"],
                     ["id": "reasoning", "supported_thinking_levels": ["high", "xhigh", "max"], "default_thinking": "high"]],
            "default_model": "standard", "default_thinking": "low"
        ]))
        let catalog = probe.catalog
        let selected = catalog.resolve(NodeAgent())
        XCTAssertEqual(selected.model, "standard")
        XCTAssertEqual(selected.thinking, "low")
        XCTAssertEqual(catalog.models[1].resolvedThinking(selected.thinking), "high")
        XCTAssertEqual(catalog.models[1].resolvedThinking("max"), "max")
        XCTAssertEqual(catalog.models[1].levels, ["high", "xhigh", "max"])
        let levels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
        p.language = .zh
        XCTAssertEqual(levels.map(p.thinking), ["关闭", "极低", "低", "中", "高", "极高", "最大"])
        p.language = .en
        XCTAssertEqual(levels.map(p.thinking), ["Off", "Minimal", "Low", "Medium", "High", "Extra High", "Max"])
        let app = AppState(preferences: p, storage: .init(mode: .isolatedFresh))
        await app.startPreview()
        let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
        XCTAssertEqual(node.availability("codex"), .available)
        XCTAssertEqual(node.availability("agy"), .available)
        XCTAssertEqual(node.availability("gemini"), .unavailable)
        XCTAssertEqual(node.availability("zcode"), .notInstalled)
        let disabled = await app.setAgentEnabled(nodeID: node.id, engine: "codex", enabled: false)
        XCTAssertTrue(disabled)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == node.id }?.registeredAgents.first { $0.engine == "codex" }?.enabled, false)
        XCTAssertFalse(app.workspace.nodes.first { $0.id == node.id }?.visibleAgents.contains { $0.engine == "codex" } ?? true)
        var fixture = node
        fixture.agents = [.init(id: "enabled", engine: "codex", enabled: true),
                          .init(id: "disabled", engine: "claude", enabled: false)]
        XCTAssertEqual(fixture.visibleAgents.map(\.id), ["enabled"])
        XCTAssertEqual(fixture.registeredAgents.map(\.id), ["enabled", "disabled"], "Management needs the disabled registration")
        fixture.agent_probes = AgentProbe.supportedEngines.map {
            .init(managed: true, engine: $0, found: ["codex", "claude"].contains($0), runnable: false)
        }
        XCTAssertEqual(fixture.detailCLIs.map(\.engine), ["codex"])
        fixture.agents?[0].enabled = false
        XCTAssertTrue(fixture.detailCLIs.isEmpty)
        XCTAssertEqual(fixture.managedCLIs.count, AgentProbe.supportedEngines.count)
        let empty = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-no-cli" })
        XCTAssertTrue(empty.online && empty.supportsAgents && empty.canManageExternalAgents)
        XCTAssertTrue(empty.visibleAgents.isEmpty)
        XCTAssertNil(empty.readyWorkerEngine)
        XCTAssertEqual(AgentProbe.supportedEngines, ["codex", "claude", "gemini", "agy", "zcode", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"])
        XCTAssertTrue(AgentProbe.supportedEngines.allSatisfy { empty.availability($0) == .notInstalled })
        let enabled = await app.setAgentEnabled(nodeID: node.id, engine: "codex", enabled: true)
        XCTAssertTrue(enabled)
        XCTAssertTrue(app.workspace.nodes.first { $0.id == node.id }?.visibleAgents.contains { $0.engine == "codex" } == true)
        let denied = await app.setAgentEnabled(nodeID: node.id, engine: "gemini", enabled: true)
        XCTAssertFalse(denied)
        var agent = try XCTUnwrap(node.registeredAgents.first { $0.engine == "codex" })
        agent.model = "codex-reasoning"; agent.thinking = "xhigh"
        let edited = await app.saveAgent(nodeID: node.id, agent: agent)
        XCTAssertTrue(edited)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == node.id }?.registeredAgents.first { $0.id == agent.id }?.thinking, "xhigh")
    }

    @MainActor func testAutomaticRefreshFollowsSceneActivity() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "old", email: "fixture@example.test", expiresAt: Date().addingTimeInterval(60),
                              origin: gateway.origin, refreshToken: "r0", clientID: gateway.clientID)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                           transport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        app.busy = true // Only the scheduled renewal can refresh, not a workspace request.
        app.startAuthRefresh()
        let previous = try XCTUnwrap(app.authRefreshTask)
        await app.setSceneActive(false)
        XCTAssertTrue(previous.isCancelled)
        app.startAuthRefresh()
        XCTAssertNil(app.authRefreshTask)

        let renewed = expectation(description: "foreground rotation")
        await app.auth.onRenewal { _ in renewed.fulfill() }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/oauth2/token")
            return (200, MockProtocol.json(["access_token": "new", "refresh_token": "r1"]))
        }
        await app.setSceneActive(true)
        XCTAssertNotNil(app.authRefreshTask)
        await fulfillment(of: [renewed], timeout: 2)
        XCTAssertEqual(store.session?.refreshToken, "r1")
        await app.setSceneActive(false)
    }

    @MainActor func testRefreshBackgroundTimeCoversBothRotationsAndEndsOnce() async throws {
        final class Tasks: RefreshBackgroundTasks {
            let store = MemoryStore()
            var expiration: (@MainActor @Sendable () -> Void)?
            var ended: [String?] = []
            func beginBackgroundTask(expirationHandler handler: (@MainActor @Sendable () -> Void)?) -> UIBackgroundTaskIdentifier {
                XCTAssertNil(expiration)
                expiration = handler
                return .init(rawValue: 1)
            }
            func endBackgroundTask(_ id: UIBackgroundTaskIdentifier) {
                XCTAssertEqual(id.rawValue, 1)
                expiration = nil
                ended.append(store.session?.refreshToken)
            }
        }
        let tasks = Tasks()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        tasks.store.session = .init(token: "old", email: "fixture@example.test", expiresAt: .distantPast,
                                    origin: gateway.origin, refreshToken: "r0", clientID: gateway.clientID)
        let auth = AuthService(gateway: gateway, store: tasks.store, transport: MockProtocol.session(), backgroundTasks: tasks)
        _ = try await auth.restore()
        let caller = Task { try await auth.validSession() }
        defer { MockProtocol.hold = nil }
        MockProtocol.hold = { _, deliver in
            Task { @MainActor in
                XCTAssertNotNil(tasks.expiration)
                if tasks.ended.isEmpty { caller.cancel() }
                if tasks.ended.count == 2 { tasks.expiration?() }
                deliver()
            }
            return true
        }
        MockProtocol.respond = { request in
            let account = request.url?.path.hasPrefix("/identity-api") == true
            return (200, MockProtocol.json(["access_token": "new", "refresh_token": account ? "r2" : "r1"]))
        }
        _ = try await caller.value
        XCTAssertTrue(caller.isCancelled)
        _ = try await auth.accountToken()
        XCTAssertEqual(tasks.ended, ["r1", "r2"])
        MockProtocol.respond = { _ in (503, Data()) }
        _ = try? await auth.validSession(rejectedToken: "new")
        XCTAssertEqual(tasks.ended, ["r1", "r2", "r2"])
        XCTAssertNil(tasks.expiration)
    }

    func testRefreshRotationSingleFlightAnd401Retry() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = KeychainStore(service: "app.skiff.refresh." + UUID().uuidString)
        defer { try? store.clear() }
        try store.write(.init(token: "old", email: "test@example.test", expiresAt: Date().addingTimeInterval(60),
                              origin: gateway.origin, refreshToken: "refresh-0", clientID: gateway.clientID))
        let lock = NSLock()
        var refreshCount = 0
        MockProtocol.respond = { request in
            lock.lock(); defer { lock.unlock() }
            if request.url?.path == "/oauth2/token" {
                let form = query(String(decoding: body(request), as: UTF8.self))
                XCTAssertEqual(form["grant_type"], "refresh_token")
                XCTAssertEqual(form["refresh_token"], "refresh-\(refreshCount)")
                XCTAssertEqual(form["client_id"], gateway.clientID)
                refreshCount += 1
                return (200, MockProtocol.json(["access_token": "new-\(refreshCount)", "refresh_token": "refresh-\(refreshCount)", "expires_in": 900]))
            }
            if request.url?.path.hasSuffix("/renew-connection") == true {
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer new-2")
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], ["connection_id": "generation"])
                return (204, Data())
            }
            if request.value(forHTTPHeaderField: "Authorization") == "Bearer new-1" { return (401, Data()) }
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer new-2")
            return (200, Data())
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        async let first = auth.validSession()
        async let second = auth.validSession()
        let (a,b) = try await (first,second)
        XCTAssertEqual(a, b)
        XCTAssertEqual(a.refreshToken, "refresh-1")
        _ = try await auth.request("/api/me")
        let latest = try XCTUnwrap(store.read())
        XCTAssertEqual(latest.token, "new-2")
        XCTAssertEqual(latest.refreshToken, "refresh-2")
        try await DeviceAPI(repository: Repository(auth: auth)).renew(nodeID: "ios-1", connectionID: "generation")
        XCTAssertEqual(refreshCount, 2)
        MockProtocol.respond = { _ in (503, Data()) }
        do { _ = try await auth.validSession(rejectedToken: latest.token); XCTFail("Refresh unexpectedly worked") }
        catch { XCTAssertEqual(try store.read(), latest) }
        MockProtocol.respond = { _ in (400, MockProtocol.json(["error": "invalid_grant", "error_description": "revoked"])) }
        do { _ = try await auth.validSession(rejectedToken: latest.token); XCTFail("Revoked refresh accepted") }
        catch { XCTAssertEqual(error as? SkiffError, .expired) }
        XCTAssertNil(try store.read())
    }
    @MainActor func testNativeTransferPeerTeardownAfterCompletion() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let disk = TransferDisk(scope: "teardown", documents: root, cache: root)
        try disk.prepare()
        let file = disk.root.appendingPathComponent("send.txt")
        try Data(repeating: 42, count: 65_537).write(to: file)
        let meta = try TransferDisk.metadata(file)
        weak var lastSender: TransferPeer?
        weak var lastReceiver: TransferPeer?
        for i in 0..<20 {
            let row = FileTransfer(id: "direct-\(i)", source_node_id: "phone", target_node_id: "desktop",
                                   file_name: "\(i).txt", file_size: meta.0, sha256: meta.1)
            let sender = try TransferPeer(record: row, disk: disk, source: file, folder: nil, stun: ["stun:localhost"])
            let receiver = try TransferPeer(record: row, disk: disk, source: nil, folder: nil, stun: ["stun:localhost"])
            lastSender = sender; lastReceiver = receiver
            var toSender: Task<Void, Never>?
            var toReceiver: Task<Void, Never>?
            sender.publishSignal = { [weak receiver] signal in
                let previous = toReceiver
                toReceiver = Task { await previous?.value; try? await receiver?.apply(signal) }
            }
            receiver.publishSignal = { [weak sender] signal in
                let previous = toSender
                toSender = Task { await previous?.value; try? await sender?.apply(signal) }
            }
            let completed = expectation(description: "Peer ACK \(i)")
            sender.finished = { path, error in
                XCTAssertNil(error); XCTAssertNotNil(path)
                completed.fulfill()
            }
            receiver.finished = { path, error in XCTAssertNil(error); XCTAssertNotNil(path) }
            try await sender.offer()
            await fulfillment(of: [completed], timeout: 5)
            sender.fail(TransferError.stalled)
            if i.isMultiple(of: 2) { sender.shutdown(); sender.shutdown() }
            receiver.shutdown()
            XCTAssertNil(sender.finished)
            XCTAssertNil(sender.publishSignal)
            XCTAssertNil(receiver.finished)
        }
        for _ in 0..<100 where lastSender != nil || lastReceiver != nil { try await Task.sleep(for: .milliseconds(25)) }
        XCTAssertNil(lastSender)
        XCTAssertNil(lastReceiver)
    }

    @MainActor func testNativeDataChannelDirectTransfer() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let disk = TransferDisk(scope: "peer", documents: root, cache: root)
        try disk.prepare()
        let file = disk.root.appendingPathComponent("sender.txt")
        let bytes = Data((0..<700_013).map { UInt8(truncatingIfNeeded: $0) })
        try bytes.write(to: file)
        let meta = try TransferDisk.metadata(file)
        let row = FileTransfer(id: "direct", source_node_id: "source", target_node_id: "receiver", file_name: "file.txt", file_size: meta.0, sha256: meta.1)
        let sender = try TransferPeer(record: row, disk: disk, source: file, folder: nil, stun: DirectICE.defaults)
        let receiver = try TransferPeer(record: row, disk: disk, source: nil, folder: nil, stun: DirectICE.defaults)
        defer { sender.shutdown(); receiver.shutdown() }
        var toSender: Task<Void, Never>?
        var toReceiver: Task<Void, Never>?
        sender.publishSignal = { signal in
            let previous = toReceiver
            toReceiver = Task { await previous?.value; do { try await receiver.apply(signal) } catch { receiver.fail(error) } }
        }
        receiver.publishSignal = { signal in
            let previous = toSender
            toSender = Task { await previous?.value; do { try await sender.apply(signal) } catch { sender.fail(error) } }
        }
        let completed = expectation(description: "Both direct peers finish")
        completed.expectedFulfillmentCount = 2
        completed.assertForOverFulfill = true
        sender.finished = { path, error in XCTAssertNil(error); XCTAssertNotNil(path); completed.fulfill() }
        receiver.finished = { path, error in
            XCTAssertNil(error); XCTAssertNotNil(path)
            // ACK is on the wire, but its delegate callback cannot run on the main actor
            // until we return. Deliver both ICE and channel termination first.
            sender.transportClosed()
            sender.transportClosed()
            completed.fulfill()
        }
        var progress: [Int64] = []
        sender.progress = { progress.append($0) }
        // Both a gathering-complete sentinel and a malformed candidate may arrive before an answer.
        try await sender.apply(.init(type: "ice_candidate", candidate: .init(candidate: "", sdpMid: nil, sdpMLineIndex: 0)))
        try await sender.apply(.init(type: "ice_candidate", candidate: .init(candidate: "invalid", sdpMid: "0", sdpMLineIndex: 0)))
        try await sender.offer()
        await fulfillment(of: [completed], timeout: 20)
        sender.transportClosed()
        sender.fail(TransferError.stalled)
        XCTAssertEqual(progress.first, 0)
        XCTAssertEqual(progress.last, meta.0)
        XCTAssertTrue(zip(progress, progress.dropFirst()).allSatisfy { $0 <= $1 })
        XCTAssertEqual(try Data(contentsOf: root.appendingPathComponent("file.txt")), bytes)
    }
    func testIncomingProtocolRejectsInvalidMetadataAndOversize() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let disk = TransferDisk(scope: "peer", documents: root, cache: root)
        let row = FileTransfer(id: "sample", target_node_id: "receiver", file_name: "empty.txt", file_size: 0,
                               sha256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
        let input = try IncomingFile(transfer: row, disk: disk)
        XCTAssertThrowsError(try input.metadata(.init(type: "metadata", file_name: "../bad", file_size: 0, sha256: row.sha256)))
        try input.metadata(.init(type: "metadata", file_name: row.file_name, file_size: 0, sha256: row.sha256))
        XCTAssertThrowsError(try input.append(Data(repeating: 0, count: 65_537)))
        XCTAssertEqual(try input.finish(folder: nil).localName, "empty.txt")
    }
    func testPKCEKnownVectorAndGatewayValidation() throws {
        let pkce = PKCE(verifier: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", state: "state", nonce: "nonce")
        XCTAssertEqual(pkce.challenge, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
        let fresh = try PKCE.fresh()
        XCTAssertGreaterThanOrEqual(fresh.verifier.count, 43)
        XCTAssertLessThanOrEqual(fresh.verifier.count, 128)
        XCTAssertNotEqual(fresh.state, try PKCE.fresh().state)
        XCTAssertEqual(try Gateway(Gateway.local + "/").origin, Gateway.local)
        XCTAssertEqual(try Gateway("https://example.test").resource, "https://example.test/api/skiff")
        for invalid in ["http://example.test", "https://user@example.test", "https://example.test/path", "https://example.test?x=1", "ftp://localhost"] {
            XCTAssertThrowsError(try Gateway(invalid))
        }
        XCTAssertEqual(query(HTTPClient.form(["code": "a+b&c", "redirect": Gateway.local + "/skiff/callback"]))["code"], "a+b&c")
    }
    func testOIDCStateMachineAndBearerLifecycle() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        var state = "", challenge = "", step = 0
        MockProtocol.respond = { request in
            step += 1
            let path = request.url!.path
            switch path {
            case "/oauth2/authorize":
                let params = query(URLComponents(url: request.url!, resolvingAgainstBaseURL: false)!.percentEncodedQuery!)
                XCTAssertEqual(params["resource"], gateway.resource)
                XCTAssertEqual(params["redirect_uri"], gateway.redirect)
                XCTAssertEqual(params["code_challenge_method"], "S256")
                XCTAssertEqual(params["scope"], "openid profile skiff.access")
                XCTAssertEqual(params["client_id"], gateway.clientID)
                XCTAssertNotNil(params["nonce"])
                state = params["state"]!; challenge = params["code_challenge"]!
                return (200, MockProtocol.json(["login_challenge": "mock-id"]))
            case "/login/codes":
                XCTAssertEqual(request.value(forHTTPHeaderField: "Origin"), gateway.origin)
                let json = try JSONSerialization.jsonObject(with: body(request)) as! [String: String]
                XCTAssertEqual(json["identifier"], "test@example.test")
                XCTAssertEqual(json["login_challenge"], "mock-id")
                return (200, MockProtocol.json([:]))
            case "/login":
                let json = try JSONSerialization.jsonObject(with: body(request)) as! [String: String]
                XCTAssertEqual(json["verification_code"], "123456")
                return (200, MockProtocol.json(["redirect_uri": gateway.redirect, "response_parameters": ["state": state, "code": "mock-code"]]))
            case "/oauth2/token":
                let params = query(String(decoding: body(request), as: UTF8.self))
                XCTAssertEqual(params["grant_type"], "authorization_code")
                XCTAssertEqual(params["resource"], gateway.resource)
                XCTAssertEqual(PKCE(verifier: params["code_verifier"]!, state: "", nonce: "").challenge, challenge)
                XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/x-www-form-urlencoded")
                return (200, MockProtocol.json(["access_token": "fake-unit-token", "expires_in": 3600]))
            case "/api/me":
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fake-unit-token")
                return (200, MockProtocol.json(["subject": "fixture", "user_id": "user"]))
            case "/api/expired": return (401, MockProtocol.json(["error": "expired"]))
            default: XCTFail("Unexpected request: \(path)"); return (500, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        do { _ = try await auth.login(identifier: "test@example.test", code: "123456"); XCTFail("Missing challenge accepted") }
        catch { XCTAssertEqual(error as? SkiffError, .noChallenge) }
        try await auth.sendCode("test@example.test")
        do { _ = try await auth.login(identifier: "other@example.test", code: "123456"); XCTFail("Mismatched address accepted") }
        catch { XCTAssertEqual(error as? SkiffError, .noChallenge) }
        guard case .signedIn(let result) = try await auth.login(identifier: "test@example.test", code: "123456") else { return XCTFail("Existing login asked for an invitation") }
        XCTAssertTrue(result.valid)
        XCTAssertEqual(store.session, result)
        let account: Account = try await Repository(auth: auth).get("/api/me")
        XCTAssertEqual(account.user_id, "user")
        let restored = try await auth.restore()
        XCTAssertEqual(restored, result)
        do { _ = try await auth.request("/api/expired"); XCTFail("401 accepted") }
        catch { XCTAssertEqual(error as? SkiffError, .expired) }
        XCTAssertNil(store.session)
        XCTAssertEqual(step, 6)
    }
    func testOIDCRejectsMismatchedCallbackWithoutExchangingToken() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        MockProtocol.respond = { request in
            switch request.url!.path {
            case "/oauth2/authorize": return (200, MockProtocol.json(["login_challenge": "challenge"]))
            case "/login/codes": return (200, MockProtocol.json([:]))
            case "/login": return (200, MockProtocol.json(["redirect_uri": gateway.redirect, "response_parameters": ["state": "wrong", "code": "wrong"]]))
            default: XCTFail("Token exchange must not occur"); return (500, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        try await auth.sendCode("test@example.test")
        do { _ = try await auth.login(identifier: "test@example.test", code: "123456"); XCTFail("Invalid state accepted") }
        catch { XCTAssertEqual(error as? SkiffError, .invalidCallback) }
        XCTAssertNil(store.session)
    }
    func testExpiredOrDifferentOriginSessionCannotRestore() async throws {
        let store = MemoryStore()
        let auth = AuthService(gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store)
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantPast, origin: Gateway.local)
        let expired = try await auth.restore()
        XCTAssertNil(expired); XCTAssertNil(store.session)
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: "https://different.example.test")
        let crossOrigin = try await auth.restore()
        XCTAssertNil(crossOrigin); XCTAssertNil(store.session)
    }
    func testKeychainRoundTripAndClear() throws {
        let store = KeychainStore(service: "app.skiff.tests." + UUID().uuidString)
        defer { try? store.clear() }
        XCTAssertNil(try store.read())
        let session = AuthSession(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: Gateway.local, refreshToken: "refresh-fixture", clientID: Gateway.localClientID)
        try store.write(session)
        XCTAssertEqual(try store.read(), session)
        var next = session; next.token = "new-fixture"
        try store.write(next)
        XCTAssertEqual(try store.read(), next)
        try store.clear()
        XCTAssertNil(try store.read())
    }
    @MainActor func testLanguageAndAppearancePersistence() {
        let key = "skiff.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        XCTAssertEqual(p.language, .system)
        XCTAssertEqual(p.appearance, .system)
        XCTAssertNil(p.appearance.scheme)
        p.language = .zh; p.appearance = .dark
        XCTAssertEqual(p.text("中文", "English"), "中文")
        XCTAssertEqual(p.appearance.scheme, .dark)
        let copy = Preferences(defaults: defaults)
        XCTAssertEqual(copy.language, .zh); XCTAssertEqual(copy.appearance, .dark)
        XCTAssertEqual(copy.messageSize, 1)
        for (index, scale) in [CGFloat(0.9), 1, 1.15, 1.3].enumerated() {
            copy.messageSize = index
            XCTAssertEqual(Preferences(defaults: defaults).messageScale, scale)
        }
        copy.language = .en; copy.appearance = .light
        XCTAssertEqual(copy.text("中文", "English"), "English")
        XCTAssertEqual(copy.appearance.scheme, .light)
        copy.appearance = .system
        XCTAssertNil(copy.appearance.scheme)
        XCTAssertEqual(Preferences(defaults: defaults).appearance, .system)
    }
    func testConfiguredGatewayNormalizationAndFallback() {
        XCTAssertEqual(Gateway.configuredOrigin(" https://fixture.example:9443/ "), "https://fixture.example:9443")
        for raw in [nil, "", "https://user@example.org", "https://example.org/path", "http://example.org"] {
            XCTAssertEqual(Gateway.configuredOrigin(raw), AppFixture.origin)
        }
    }
    @MainActor func testFixedGatewayIgnoresLegacyPreferences() async throws {
        let key = "skiff.gateway.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        defaults.set("https://custom.example.test:9443", forKey: "gateway")
        defaults.set("self-hosted", forKey: "clientID")
        let preferences = Preferences(defaults: defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), transport: MockProtocol.session())
        let raw = try XCTUnwrap(Bundle.main.object(forInfoDictionaryKey: "PaiCoGatewayOrigin") as? String)
        let origin = try Gateway(raw).origin
        let endpoint = try XCTUnwrap(URL(string: origin))
        XCTAssertEqual(app.gateway.origin, origin)
        XCTAssertEqual(app.gateway.clientID, "skiff-client")
        XCTAssertEqual(app.gateway.resource, origin + "/api/skiff")
        XCTAssertEqual(app.gateway.redirect, origin + "/skiff/callback")
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.scheme, endpoint.scheme)
            XCTAssertEqual(request.url?.host, endpoint.host)
            XCTAssertEqual(request.url?.port, endpoint.port)
            XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
            switch request.url?.path {
            case "/oauth2/authorize":
                let params = query(URLComponents(url: request.url!, resolvingAgainstBaseURL: false)!.percentEncodedQuery!)
                XCTAssertEqual(params["client_id"], "skiff-client")
                XCTAssertEqual(params["resource"], origin + "/api/skiff")
                XCTAssertEqual(params["redirect_uri"], origin + "/skiff/callback")
                return (200, MockProtocol.json(["login_challenge": "official-challenge"]))
            case "/login/codes": return (200, MockProtocol.json([:]))
            default: XCTFail("Unexpected request: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        await app.sendCode("fixture@example.test")
        XCTAssertEqual(app.challengeIdentifier, "fixture@example.test")
        XCTAssertNil(app.error)

        let local = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let injected = AppState(preferences: preferences, gateway: local, store: MemoryStore())
        XCTAssertEqual(injected.gateway, local)
        let restarted = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        XCTAssertEqual(restarted.gateway, app.gateway, "Test gateway must never become a persisted preference")
    }
    @MainActor func testLegacyGatewaySessionsAreClearedWithoutNetworkRequests() async throws {
        let key = "skiff.gateway.migration." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        defaults.set("https://custom.example.test:9443", forKey: "gateway")
        defaults.set("self-hosted", forKey: "clientID")
        let preferences = Preferences(defaults: defaults)
        MockProtocol.respond = { _ in
            XCTFail("Legacy credentials must not be sent to any server")
            return (500, Data())
        }
        for (origin, clientID) in [
            ("https://custom.example.test:9443", "self-hosted"),
            (Gateway.defaultOrigin, "self-hosted"),
            (Gateway.local, Gateway.localClientID)
        ] {
            let store = MemoryStore()
            store.session = AuthSession(token: "legacy-token", email: "fixture@example.test",
                                        expiresAt: .distantFuture, origin: origin,
                                        refreshToken: "legacy-refresh", clientID: clientID)
            let app = AppState(preferences: preferences, store: store, transport: MockProtocol.session())
            await app.restore()
            XCTAssertNil(store.session)
            XCTAssertNil(app.session)
            XCTAssertFalse(app.signedIn)
            XCTAssertFalse(app.loading)
            XCTAssertTrue(app.workspace.nodes.isEmpty)
            XCTAssertNil(app.error)
        }
    }
    func testOptionalTelemetryDecodesOnBothNodeEndpoints() async throws {
        let agent: [String: Any] = ["id": "codex", "engine": "codex", "name": "Codex", "command": "", "enabled": true,
                                    "auth_status": "authenticated", "ready": true,
                                    "quota": ["scope": "user", "label": "Pro", "windows": [["name": "7天窗口", "used_percent": 10, "resets_at": "2027-01-10T12:00:00Z"]],
                                              "summary": "Additional usage", "updated_at": "2027-01-06T12:00:00Z"]]
        let metrics: [String: Any] = ["cpu_percent": 0, "gpu_percent": 85.5, "gpu_name": "NVIDIA",
                                      "gpu_memory_used_mb": 512, "gpu_memory_total_mb": 4096,
                                      "disk_used_bytes": 92_341_796_864, "disk_total_bytes": 125_627_793_408,
                                      "memory_used_bytes": 8_589_934_592, "memory_total_bytes": 17_179_869_184,
                                      "scope": "shared", "sampled_at": "2027-01-06T12:00:00Z"]
        let full: [String: Any] = ["node_id": "desktop", "name": "Desktop", "kind": "device", "device_type": "desktop",
                                  "online": true, "engines": ["codex"], "os_version": "macOS 15.4", "metrics": metrics, "agents": [agent]]
        var old = full
        old["node_id"] = "legacy"
        old.removeValue(forKey: "metrics")
        old.removeValue(forKey: "os_version")
        var oldAgent = agent
        oldAgent.removeValue(forKey: "quota")
        old["agents"] = [oldAgent]
        var partial = full
        partial["node_id"] = "partial"
        partial["metrics"] = ["cpu_percent": NSNull(), "disk_total_bytes": 0]
        partial["agents"] = [oldAgent.merging(["quota": ["windows": [["name": "missing use"], ["used_percent": 0], ["name": "zero", "used_percent": 0]]]]) { _, new in new }]
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/v1/nodes": return (200, MockProtocol.json([full, old, partial]))
            case "/api/v1/workspace":
                var snapshot: [String: Any] = ["nodes": [full, old, partial]]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { snapshot[name] = [] }
                return (200, MockProtocol.json(snapshot))
            default: XCTFail("Unexpected path: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let repository = Repository(auth: auth)
        let nodes: [Node] = try await repository.get("/api/v1/nodes")
        let snapshot = try await repository.load(account: .init(subject: "fixture", user_id: "owner"))
        XCTAssertEqual(nodes, snapshot.nodes)
        XCTAssertEqual(nodes[0].kind, "device")
        XCTAssertEqual(nodes[0].osVersion, "macOS 15.4")
        XCTAssertNil(nodes[1].osVersion)
        let wire = try JSONSerialization.jsonObject(with: JSONEncoder().encode(nodes[0])) as? [String: Any]
        XCTAssertEqual(wire?["os_version"] as? String, "macOS 15.4")
        XCTAssertEqual(nodes[0].metrics, .init(cpu_percent: 0, gpu_percent: 85.5, gpu_name: "NVIDIA",
                                               gpu_memory_used_mb: 512, gpu_memory_total_mb: 4096,
                                               disk_used_bytes: 92_341_796_864, disk_total_bytes: 125_627_793_408,
                                               memory_used_bytes: 8_589_934_592, memory_total_bytes: 17_179_869_184,
                                               scope: "shared", sampled_at: "2027-01-06T12:00:00Z"))
        XCTAssertEqual(nodes[0].registeredAgents.first?.quota, .init(scope: "user", label: "Pro",
                       windows: [.init(name: "7天窗口", used_percent: 10, resets_at: "2027-01-10T12:00:00Z")],
                       summary: "Additional usage", updated_at: "2027-01-06T12:00:00Z"))
        XCTAssertNil(nodes[1].metrics)
        XCTAssertNil(nodes[1].registeredAgents.first?.quota)
        XCTAssertNil(nodes[2].hardwareLoad(chinese: false))
        XCTAssertEqual(nodes[2].registeredAgents.first?.remainingQuotaWindows().map(\.percentage), ["100%"])
    }

    func testHardwareLoadVisibilityAndThresholds() throws {
        let gib: Double = 1_073_741_824
        var node = Node(node_id: "machine", name: "Machine", online: true, engines: [], device_type: "desktop",
                        metrics: .init(cpu_percent: 0, disk_used_bytes: 86 * gib, disk_total_bytes: 117 * gib))
        XCTAssertEqual(node.hardwareLoad(chinese: true)?.parts, [.init(text: "CPU 0%")])
        XCTAssertEqual(node.hardwareLoad(chinese: false)?.parts.map(\.text), ["CPU 0%"])
        for mobileType in ["ios", "android"] {
            node.device_type = mobileType
            XCTAssertNil(node.hardwareLoad(chinese: true))
            node.kind = "cloud"
            XCTAssertNil(node.hardwareLoad(chinese: true), "Mobile types override even stale cloud kind")
            node.kind = nil
        }
        for unsupported in ["unknown", "browser", nil] {
            node.device_type = unsupported
            XCTAssertNil(node.hardwareLoad(chinese: false))
        }
        node.device_type = "server"
        node.metrics = .init(cpu_percent: 84.9, gpu_percent: 85, gpu_name: "NVIDIA", disk_used_bytes: 90 * gib, disk_total_bytes: 100 * gib)
        let load = try XCTUnwrap(node.hardwareLoad(chinese: false))
        XCTAssertEqual(load.parts.map(\.text), ["CPU 85%", "GPU 85%"])
        XCTAssertEqual(load.parts.map(\.high), [false, true])
        XCTAssertEqual(load.parts[1].detail, "NVIDIA")
        node.metrics = .init(cpu_percent: 85, gpu_percent: 84, gpu_name: "NVIDIA", disk_used_bytes: 0, disk_total_bytes: gib)
        XCTAssertEqual(node.hardwareLoad(chinese: false)?.parts.map(\.high), [true, false])
        XCTAssertEqual(node.metrics?.storageDisks?.first?.free_bytes, Int64(gib))
        node.metrics = .init(cpu_percent: -1, gpu_percent: .infinity, disk_used_bytes: 501, disk_total_bytes: 500, scope: "shared")
        XCTAssertNil(node.hardwareLoad(chinese: false))
        node.metrics = .init(cpu_percent: .nan, gpu_percent: 101, disk_used_bytes: -1, disk_total_bytes: 500)
        XCTAssertNil(node.hardwareLoad(chinese: false))
        node.metrics = .init(disk_used_bytes: 0, disk_total_bytes: 0)
        XCTAssertNil(node.hardwareLoad(chinese: false))
        node.metrics = .init(gpu_name: "NVIDIA", memory_used_bytes: 1024)
        XCTAssertNil(node.hardwareLoad(chinese: false))
        node.metrics = nil
        XCTAssertNil(node.hardwareLoad(chinese: false))
    }

    @MainActor func testManagedNodesHideHardwareAndSharedServersKeepTelemetry() throws {
        let gib = Int64(1_073_741_824)
        var node = Node(node_id: "cloud-fixture", name: "Cloud", online: true, engines: [],
                        kind: "cloud",
                        metrics: .init(cpu_percent: 11, disk_used_bytes: 90 * Double(gib), disk_total_bytes: 100 * Double(gib)))
        XCTAssertNil(node.hardwareLoad(chinese: true))
        XCTAssertNil(node.hardwareLoad(chinese: false))
        node.kind = "device"
        node.device_type = "server"
        node.metrics = .init(cpu_percent: 20, scope: "shared")
        XCTAssertEqual(node.hardwareLoad(chinese: false)?.sharedLabel, "Shared")
    }

    func testQuotaWindowFilteringAndBilingualFormatting() throws {
        let now = try XCTUnwrap(ISO8601DateFormatter().date(from: "2027-01-06T12:00:00Z"))
        var agent = NodeAgent(engine: "codex", name: "Codex", quota: .init(scope: "shared", label: "Pro", windows: [
            .init(name: "7天窗口", used_percent: 89, resets_at: "2027-01-11T05:00:00Z"),
            .init(name: "Gemini · 5-hour window", used_percent: 20, resets_at: "2027-01-06T14:15:00.000Z"),
            .init(name: "30分钟窗口", used_percent: 0),
            .init(name: "24小时", used_percent: 85),
            .init(name: "1-day window", used_percent: 84),
            .init(name: "30d", used_percent: -1),
            .init(name: "1周", used_percent: 101),
            .init(name: "Expired", used_percent: 33, resets_at: "2027-01-06T11:59:59Z"),
            .init(name: "At reset", used_percent: 30, resets_at: "2027-01-06T12:00:00Z"),
            .init(name: "Bad date", used_percent: 40, resets_at: "bad"),
            .init(name: "NaN", used_percent: .nan),
            .init(name: "Infinity", used_percent: .infinity),
            .init(name: "Missing"),
            .init(name: " ", used_percent: 20)
        ], summary: "Provider summary"))
        let windows = agent.remainingQuotaWindows(now: now)
        XCTAssertEqual(windows.map(\.label), ["7d", "5h", "30m", "24h", "1d", "30d", "1w"])
        XCTAssertEqual(windows.map(\.percentage), ["11%", "80%", "100%", "15%", "16%", "100%", "0%"])
        XCTAssertEqual(windows.map(\.warning), [true, false, false, true, false, false, true])
        XCTAssertEqual(windows[0].description(chinese: true, now: now), "7天窗口剩余 11% · 4天17小时后重置")
        XCTAssertEqual(windows[0].description(chinese: false, now: now), "7-day window: 11% left · Resets in 4d 17h")
        XCTAssertEqual(windows[1].description(chinese: true, now: now), "Gemini · 5小时窗口剩余 80% · 2小时15分钟后重置")
        XCTAssertEqual(windows[1].description(chinese: false, now: now), "Gemini · 5-hour window: 80% left · Resets in 2h 15m")
        XCTAssertNil(windows[2].resetText(chinese: true, now: now))
        for (input, expected) in [("5小时", "5h"), ("5小时窗口", "5h"), ("7-day window", "7d"), ("30-minute window", "30m"), ("1-week window", "1w")] {
            XCTAssertEqual(RemainingQuotaWindow(window: .init(name: input, used_percent: 25), now: now)?.label, expected)
        }
        agent.enabled = false
        XCTAssertTrue(agent.remainingQuotaWindows(now: now).isEmpty)
        agent.enabled = true
        agent.quota = .init(scope: "shared", label: "Pro", windows: [.init(name: "Invalid")], summary: "Summary only")
        XCTAssertTrue(agent.remainingQuotaWindows(now: now).isEmpty, "No valid windows means no usage region, including summary-only quotas")
        agent.quota = nil
        XCTAssertTrue(agent.remainingQuotaWindows(now: now).isEmpty)
    }

    func testQuotaGroupWireCompatibilityAndOrdering() throws {
        let now = try XCTUnwrap(ISO8601DateFormatter().date(from: "2027-01-06T12:00:00Z"))
        let json: [[String: Any]] = [
            ["name": "7天窗口", "group": "Gemini Models", "used_percent": 11, "resets_at": "2027-01-12T20:00:00Z"],
            ["name": "Claude and GPT models · 7-day window", "used_percent": 0],
            ["name": "Gemini Models · 5小时窗口", "group": "", "used_percent": 4, "resets_at": "2027-01-06T15:25:00Z"],
            ["name": "5h", "used_percent": 38],
            ["name": "5-hour window", "group": "Claude and GPT models", "used_percent": 0],
            ["name": "7d", "group": NSNull(), "used_percent": 89],
            ["name": "7天窗口", "group": "  ", "used_percent": 30],
            ["name": "5h", "group": "Gemini Models", "used_percent": 80, "resets_at": "2027-01-06T11:00:00Z"]
        ]
        let decoded = try JSONDecoder().decode([QuotaWindow].self, from: MockProtocol.json(json))
        XCTAssertEqual(decoded.map(\.group), ["Gemini Models", "Claude and GPT models", "Gemini Models", nil, "Claude and GPT models", nil, nil, "Gemini Models"])
        XCTAssertEqual(decoded.map(\.name), ["7天窗口", "7-day window", "5小时窗口", "5h", "5-hour window", "7d", "7天窗口", "5h"])
        let roundTrip = try JSONDecoder().decode([QuotaWindow].self, from: JSONEncoder().encode(decoded))
        XCTAssertEqual(roundTrip, decoded)
        let explicit = QuotaWindow(name: "Other · Window", group: "Explicit", used_percent: 1)
        XCTAssertEqual(explicit.group, "Explicit"); XCTAssertEqual(explicit.name, "Other · Window")
        let groups = RemainingQuotaGroup.grouped(decoded.compactMap { RemainingQuotaWindow(window: $0, now: now) })
        XCTAssertEqual(groups.map(\.title), ["Gemini Models", "Claude and GPT models", nil])
        XCTAssertEqual(groups.map { $0.windows.map(\.label) }, [["7d", "5h"], ["7d", "5h"], ["5h", "7d", "7d"]])
        XCTAssertEqual(groups[0].descriptions(chinese: true, now: now), ["7天窗口剩余 89% · 6天8小时后重置", "5小时窗口剩余 96% · 3小时25分钟后重置"])
        XCTAssertEqual(groups[0].descriptions(chinese: false, now: now), ["7-day window: 89% left · Resets in 6d 8h", "5-hour window: 96% left · Resets in 3h 25m"])
        XCTAssertEqual(groups[1].descriptions(chinese: true, now: now), ["7天窗口剩余 100%", "5小时窗口剩余 100%"])
        XCTAssertEqual(groups[1].descriptions(chinese: false, now: now), ["7-day window: 100% left", "5-hour window: 100% left"])
        XCTAssertNil(RemainingQuotaGroup.grouped(groups[2].windows).first?.title)
    }

    func testNodePreviewSystemVersionsAndLongNames() throws {
        let nodes = Workspace.preview(chinese: false).nodes
        XCTAssertEqual(nodes.first { $0.id == "preview-mac" }?.osVersion, "macOS 15.4")
        XCTAssertEqual(nodes.first { $0.id == "preview-ios" }?.osVersion, "iOS 18.4")
        XCTAssertEqual(nodes.first { $0.id == "preview-android" }?.osVersion, "Android 15")
        XCTAssertEqual(nodes.first { $0.id == "preview-server" }?.osVersion, "Ubuntu 24.04 LTS")
        XCTAssertEqual(nodes.first { $0.id == "preview-browser" }?.osVersion, "iPadOS · Safari")
        XCTAssertGreaterThan(try XCTUnwrap(nodes.first { $0.id == "preview-android" }).name.count, 30)
        let agents = try XCTUnwrap(nodes.first { $0.id == "preview-mac" }).registeredAgents
        XCTAssertGreaterThan(try XCTUnwrap(agents.first { $0.id == "preview-codex" }).name.count, 30)
        XCTAssertFalse(try XCTUnwrap(agents.first { $0.id == "preview-codex" }).remainingQuotaWindows().isEmpty)
        XCTAssertTrue(try XCTUnwrap(agents.first { $0.id == "preview-claude" }).remainingQuotaWindows().isEmpty)
    }
    func testWireDecodingAndSkillConflict() async throws {
        let json = MockProtocol.json(["id": "bot", "name": "Bot", "persona": "SOUL", "kind": "secretary"])
        let decoded = try JSONDecoder().decode(Bot.self, from: json)
        XCTAssertTrue(decoded.protected)
        XCTAssertNil(decoded.fields["persona"])
        let page = try JSONDecoder().decode(ItemsPage<Conversation>.self, from: MockProtocol.json(["items": [
            ["id": "s", "bot_id": "b", "title": "Hi", "status": "idle", "unread_count": 2, "has_unread": false, "last_message_at": "2026-12-05T12:00:00Z"]
        ]]))
        XCTAssertTrue(page.items[0].unread)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        MockProtocol.respond = { request in
            XCTAssertEqual(request.httpMethod, "DELETE")
            XCTAssertNil(URLComponents(url: request.url!, resolvingAgainstBaseURL: false)?.query)
            return (409, MockProtocol.json(["error": "skill is mounted", "bots": [["id": "b", "name": "Bot"]]]))
        }
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        do { try await Repository(auth: auth).change("/api/v1/skills/skill", "DELETE"); XCTFail("409 not surfaced") }
        catch { XCTAssertEqual(error as? SkiffError, .skillReferenced([.init(id: "b", name: "Bot")])) }
    }
    @MainActor func testCreateWithoutAnyPaiPreservesOtherDrafts() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let first = try XCTUnwrap(app.workspace.secretary)
        let session = try XCTUnwrap(app.newChat(first.id))
        app.setDraftText("Keep this draft", sessionID: session)
        let draft = PaiDraft()
        draft.name = "Review"
        draft.purpose = "Review designs"
        try await app.createPai(draft, target: "preview-mac")
        XCTAssertEqual(app.draftText(for: session), "Keep this draft")
        app.removeBots(Set(app.workspace.bots.map(\.id)).subtracting([first.id]))
        let deleted = await app.deleteBot(first)
        XCTAssertTrue(deleted)
        XCTAssertTrue(app.workspace.bots.isEmpty)
        XCTAssertNil(app.newChatDraft(for: session))
        try await app.createPai(draft, target: "preview-mac")
        XCTAssertEqual(app.workspace.bots.count, 1)
        XCTAssertEqual(app.navigationRequest?.id, app.workspace.bots.first?.id)
    }

    @MainActor func testIndependentMemberAndTaskLifecycle() async throws {
        let key = "skiff.shared.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        let secretary = try XCTUnwrap(app.workspace.secretary)
        XCTAssertTrue(secretary.protected)
        let draft = PaiDraft()
        draft.name = "Reviewer"
        draft.purpose = "Review customer reports"
        try await app.createPai(draft, target: "preview-mac")
        let member = try XCTUnwrap(app.workspace.bots.first(where: { $0.persona == draft.purpose }))
        XCTAssertEqual(app.navigationRequest?.id, member.id)
        let session = try XCTUnwrap(app.newChat(member.id))
        XCTAssertFalse(member.protected)
        XCTAssertEqual(app.newChatDraft(for: session)?.botID, member.id)
        XCTAssertFalse(app.conversations.contains { $0.id == session })
        let before = app.workspace.bots.count
        let first = await app.createTask(title: "First task", description: "Delivery")
        XCTAssertNil(first)
        XCTAssertNil(app.workspace.tasks.first?.bot_id)
        XCTAssertEqual(app.workspace.bots.count, before)
        XCTAssertTrue(app.workspace.bots.contains { $0.id == member.id })
        XCTAssertEqual(app.newChatDraft(for: session)?.botID, member.id)
        let removed = await app.deleteBot(member); XCTAssertTrue(removed)
        XCTAssertFalse(app.conversations.contains { $0.id == session })
        XCTAssertNil(app.newChatDraft(for: session))
    }
    @MainActor func testWorkbenchOpensNewMemberConversation() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for (scheme, language) in [(ColorScheme.dark, Language.en), (.light, .zh)] {
            let storage = SkiffStorage(mode: .isolatedFresh)
            let preferences = Preferences(defaults: storage.defaults)
            preferences.language = language
            let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
            try await AuthAcceptance.preparePreview(app)
            let host = UIHostingController(rootView: Workbench().environmentObject(preferences).environmentObject(app).environment(\.locale, preferences.locale).environment(\.scenePhase, .active).preferredColorScheme(scheme))
            window.rootViewController = host; window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(300))
            let description = language == .zh ? "设计助手" : "Review releases"
            let draft = PaiDraft()
            draft.name = description
            draft.purpose = description
            try await app.createPai(draft, target: "preview-mac")
            for _ in 0..<20 where app.navigationRequest != nil { try await Task.sleep(for: .milliseconds(100)) }
            XCTAssertNil(app.navigationRequest)
            try await Task.sleep(for: .milliseconds(900))
            let active = try XCTUnwrap(app.activeConversation)
            let member = try XCTUnwrap(app.workspace.bots.first { $0.name == description })
            XCTAssertEqual(active, app.mainSession(member.id)?.id)
            XCTAssertNil(app.newChatDraft(for: active))
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: host.view.bounds).image { _ in host.view.drawHierarchy(in: host.view.bounds, afterScreenUpdates: true) }
            let attachment = XCTAttachment(image: image); attachment.name = "New-Pai-\(scheme)"; attachment.lifetime = .keepAlways; add(attachment)
        }
    }
    @MainActor func testWorkbenchMemberNavigationAndNativeScreens() async throws {
        let key = "skiff.member.screens." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore())
        try await AuthAcceptance.preparePreview(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let old = try XCTUnwrap(app.conversations(for: bot.id).first)
        let another = try XCTUnwrap(app.workspace.bots.dropFirst().first)
        let anotherConversation = await app.newConversation(another.id)
        XCTAssertNotNil(anotherConversation)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }

        func show<V: View>(_ view: V, _ scheme: ColorScheme) async throws {
            window.rootViewController = UIHostingController(rootView: view
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active).preferredColorScheme(scheme))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(550))
            window.layoutIfNeeded()
        }
        func capture(_ name: String) {
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name; attachment.lifetime = .keepAlways; add(attachment)
        }
        for scheme in [ColorScheme.light, .dark] {
            let mode = scheme == .light ? "Light" : "Dark"
            try await show(Workbench(), scheme)
            capture("Member list - \(mode)")
            app.navigationRequest = Destination(id: bot.id, conversation: old.id)
            try await Task.sleep(for: .milliseconds(650))
            XCTAssertEqual(app.activeConversation, old.id)
            let fresh = await Destination(id: bot.id, conversation: nil, startNewSession: true).creatingSessionIfNeeded(in: app)
            let freshID = try XCTUnwrap(fresh?.conversation)
            app.navigationRequest = fresh
            try await Task.sleep(for: .milliseconds(650))
            XCTAssertNotEqual(freshID, old.id)
            XCTAssertEqual(freshID, app.mainSession(bot.id)?.id)
            XCTAssertEqual(app.activeConversation, freshID)
            capture("Main - \(mode)")
        }
    }
    @MainActor func testStageThreeNativeScreens() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences:p, store:MemoryStore(), storage:storage)
        await app.startPreview()
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
        let bot = try XCTUnwrap(app.workspace.secretary)
        func capture<V: View>(_ view: V, _ name: String, dark: Bool) async throws {
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.rootViewController = UIHostingController(rootView: NavigationStack { view }
                .environmentObject(p).environmentObject(app).environment(\.locale,p.locale))
            window.makeKeyAndVisible()
            try await Task.sleep(for:.milliseconds(450))
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds:window.bounds).image { _ in window.drawHierarchy(in:window.bounds, afterScreenUpdates:true) }
            let shot = XCTAttachment(image:image)
            shot.name = "Stage3-\(name)-\(dark ? "dark" : "light")"
            shot.lifetime = .keepAlways; add(shot)
        }
        for dark in [false,true] {
            p.appearance = dark ? .dark : .light
            p.language = dark ? .en : .zh
            try await capture(WorkspaceList(area:.nodes), "nodes", dark:dark)
            try await capture(NodeDetail(node:node), "device", dark:dark)
            try await capture(MemberInformation(bot: bot), "member", dark:dark)
        }
    }
    @MainActor func testEmptyPanelsNativeScreens() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let tablet = scene.traitCollection.horizontalSizeClass == .regular

        func show<V: View>(_ view: V, style: UIUserInterfaceStyle) async throws {
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: view
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(500))
            window.layoutIfNeeded()
        }
        func capture(_ name: String, suffix: String) {
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = "Empty center " + name + " " + suffix
            attachment.lifetime = .keepAlways
            add(attachment)
        }
        for language in [Language.zh, .en] {
            p.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                p.appearance = style == .light ? .light : .dark
                await app.startPreview(emptyPanels: true)
                let bot = try XCTUnwrap(app.workspace.bots.first)
                let suffix = (tablet ? "iPad-" : "iPhone-") + (language == .zh ? "zh-" : "en-") + (style == .light ? "light" : "dark")
                if tablet {
                    try await show(Workbench(), style: style)
                } else {
                    try await show(NavigationStack { BotChat(bot: bot) }, style: style)
                }
                capture("chat guide", suffix: suffix)
                if tablet {
                    try await show(Workbench(initialMemberInspector: true), style: style)
                    capture("chat with empty inspector", suffix: suffix)
                }
                try await show(ChatPanel(tab: .sessions, bot: bot.id, session: nil, choose: { _ in }, navigate: { _ in }), style: style)
                capture("member history", suffix: suffix)
                try await show(NavigationStack { MemberInformation(bot: bot) }, style: style)
                capture("member information", suffix: suffix)
                try await show(MemberSkillPicker(bot: bot, skills: [], mounted: []), style: style)
                capture("member skill picker", suffix: suffix)
                try await show(NotificationCenterSheet(), style: style)
                capture("notifications", suffix: suffix)
                for area in [Area.skills, .nodes, .schedules] {
                    if tablet || area == .nodes {
                        try await show(Workbench(initialArea: area), style: style)
                    } else if area == .schedules {
                        try await show(NavigationStack { SchedulesView() }, style: style)
                    } else {
                        try await show(NavigationStack { WorkspaceList(area: area, isRoot: false) }, style: style)
                    }
                    capture(area.rawValue, suffix: suffix)
                }
                let newSession = await app.newConversation(bot.id)
                let sessionID = try XCTUnwrap(newSession)
                try await show(NavigationStack { BotChat(bot: bot, requestedSession: sessionID) }, style: style)
                capture("new conversation", suffix: suffix)
            }
        }

        // Verify the measured content center, independently of device size or
        // the navigation bar/safe area. A fixed offset would fail this assertion.
        var panel = CGRect.zero
        var block = CGRect.zero
        try await show(NavigationStack {
            CenteredPanel {
                Color.clear.frame(width: 80, height: 60)
                    .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { block = $0 }
            }
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { panel = $0 }
        }, style: .light)
        XCTAssertGreaterThan(panel.height, 60)
        XCTAssertEqual(block.midX, panel.midX, accuracy: 1)
        XCTAssertEqual(block.midY, panel.midY, accuracy: 1)
    }

    @MainActor func testConversationRingsAndTabletTabsNativeScreens() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        try await AuthAcceptance.preparePreview(app)
        let first = try XCTUnwrap(app.workspace.bots.first)
        // Keep both completed rings above the phone's floating tab bar.
        let second = try XCTUnwrap(app.workspace.orderedMembers.dropFirst().first)
        let attention = try XCTUnwrap(app.conversations(for: first.id).first)
        let runningResult = await app.newConversation(first.id)
        let running = try XCTUnwrap(runningResult)
        let unreadResult = await app.newConversation(second.id)
        let completedUnread = try XCTUnwrap(unreadResult)
        let runningSent = await app.send(bot: first, conversation: running, message: "工作进展", dispatch: false, agent: nil)
        let unreadSent = await app.send(bot: second, conversation: completedUnread, message: "发布清单", dispatch: false, agent: nil)
        let readResult = await app.newConversation(second.id)
        let completedRead = try XCTUnwrap(readResult)
        let readSent = await app.send(bot: second, conversation: completedRead, message: "需求复盘", dispatch: false, agent: nil)
        XCTAssertTrue(runningSent && unreadSent && readSent)
        await app.markConversationRead(completedRead)
        let reset = await app.resetConversationState(running, status: "running", needsYou: true)
        XCTAssertTrue(reset)
        XCTAssertEqual(app.conversations.first { $0.id == completedUnread }.map { SessionStatusRing(conversation: $0).status }, .completedUnread)
        XCTAssertEqual(app.conversations.first { $0.id == completedRead }.map { SessionStatusRing(conversation: $0).status }, .completedRead)
        var tabs = SessionTabs()
        tabs.open(SessionTab(botID: first.id, sessionID: running))
        tabs.open(SessionTab(botID: second.id, sessionID: completedUnread))
        tabs.open(SessionTab(botID: second.id, sessionID: completedRead))
        tabs.open(SessionTab(botID: first.id, sessionID: attention.id))
        var inspectorTabs = tabs
        inspectorTabs.open(SessionTab(botID: second.id, sessionID: completedRead))

        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let regular = scene.traitCollection.horizontalSizeClass == .regular
        func show<V: View>(_ view: V, style: UIUserInterfaceStyle) async throws {
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: view
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(700))
            window.layoutIfNeeded()
        }
        func capture(_ name: String) {
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name; attachment.lifetime = .keepAlways; add(attachment)
        }
        for style in [UIUserInterfaceStyle.light, .dark] {
            let mode = style == .light ? "Light" : "Dark"
            if regular {
                try await show(Workbench(initialTabs: tabs), style: style)
                XCTAssertEqual(app.activeConversation, attention.id)
                capture("Tablet Tabs - \(mode)")
                try await show(Workbench(initialTabs: inspectorTabs, initialMemberInspector: true), style: style)
                XCTAssertEqual(app.activeConversation, completedRead)
                capture("Tablet Tabs and Member Inspector - \(mode)")
            } else {
                try await show(Workbench(), style: style)
                capture("Phone Member Rings - \(mode)")
                app.navigationRequest = Destination(id: first.id, conversation: attention.id)
                try await Task.sleep(for: .milliseconds(700))
                XCTAssertEqual(app.activeConversation, attention.id)
                capture("Phone Chat without Tabs - \(mode)")
                try await show(ChatPanel(tab: .sessions, bot: second.id, session: app.chatConversation(completedRead), choose: { _ in }, navigate: { _ in }), style: style)
                capture("Phone conversation panel - \(mode)")
            }
            XCTAssertEqual(app.conversations.first { $0.id == completedUnread }.map { SessionStatusRing(conversation: $0).status }, .completedUnread)
            XCTAssertEqual(app.conversations.first { $0.id == completedRead }.map { SessionStatusRing(conversation: $0).status }, .completedRead)
        }
        if regular {
            try await show(Workbench(initialTabs: tabs), style: .dark)
            XCTAssertEqual(app.activeConversation, attention.id)
            await app.deleteConversation(attention)
            try await Task.sleep(for: .milliseconds(650))
            XCTAssertEqual(app.activeConversation, running, "Deleting the active tab selects the adjacent session of the same member")
            let deleted = await app.deleteBot(second)
            XCTAssertTrue(deleted)
            try await Task.sleep(for: .milliseconds(650))
            XCTAssertEqual(app.activeConversation, running, "Deleting a different member leaves the current conversation untouched")
        }
    }

    @MainActor func testSendKeepsRichHistoryVisibleUntilFirstToken() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        try await AuthAcceptance.preparePreview(app)
        let bot = try XCTUnwrap(app.workspace.orderedMembers.first)
        var session = Conversation(id: "history", botID: bot.id, title: "Release review")
        for i in 1...24 {
            session.messages.append(.init(user: true, content: "Review \(i)"))
            let block = """
            ### Checkpoint \(i)

            1. Verify the previous release.
            2. Review the migration.

            | Device | Status |
            | --- | --- |
            | Phone | Ready |
            | Tablet | Ready |

            ```text
            Check both themes.
            Scroll to the latest reply.
            ```

            """
            session.messages.append(.init(user: false, content: String(repeating: block, count: 4 + i % 6)))
        }
        app.conversations = [session]
        var tabs = SessionTabs()
        tabs.open(SessionTab(botID: bot.id, sessionID: session.id))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        window.rootViewController = UIHostingController(rootView: Workbench(initialTabs: tabs)
            .environmentObject(p).environmentObject(app).environment(\.scenePhase, .active))
        window.makeKeyAndVisible()
        window.overrideUserInterfaceStyle = .light
        window.frame = CGRect(x: 0, y: 0, width: 1150, height: 800)

        // Accessibility and estimated scroll bounds can both report visible rows
        // while the middle of the transcript is entirely white. Check the pixels.
        func check(_ name: String) async throws {
            try await Task.sleep(for: .milliseconds(450))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: false)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name
            attachment.lifetime = .keepAlways
            add(attachment)
            let area = CGRect(x: 390, y: 110, width: 710, height: 540)
            let crop = try XCTUnwrap(image.cgImage?.cropping(to: area.applying(.init(scaleX: image.scale, y: image.scale))))
            let context = try XCTUnwrap(CGContext(data: nil, width: 320, height: 240, bitsPerComponent: 8,
                                                bytesPerRow: 320, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
            context.draw(crop, in: CGRect(x: 0, y: 0, width: 320, height: 240))
            let pixels = Data(bytes: try XCTUnwrap(context.data), count: 320 * 240)
            XCTAssertTrue(pixels.contains { $0 < 170 }, name)
        }
        try await check("Rich history")
        let send = try XCTUnwrap(app.beginSend(bot: bot, conversation: session.id, message: "Compare the results", dispatch: false, agent: nil))
        try await check("Local send")
        var message = send.message
        message.turn_id = "turn"
        message.status = "sending"
        app.conversations[0].messages.append(message)
        app.conversations[0].active_turn_id = message.turn_id
        app.conversations[0].status = "running"
        try await check("Waiting for first token")
    }

    @MainActor func testChatWindowContinuity() async throws {
        try await checkChatWindow(widths: [1000, 740, 390, 740, 510, 600, 960])
    }

    @MainActor func testChatWindowBoundaries() async throws {
        for following in [false, true] {
            try await checkChatWindow(widths: [1000, 382, 669, 599, 600, 599, 613, 614, 613, 834, 959, 960, 959, 960],
                                      available: true, following: following)
        }
    }

    @MainActor func testChatWindowWidthAndAppearanceSeparately() async throws {
        // First grow without changing appearance, then change appearance at constant width.
        try await checkChatWindow(widths: [1000, 382, 669, 669], available: true,
                                  styles: [.light, .light, .light, .dark])
    }

    @MainActor func testChatWindowMatchingFormerTranscriptWidth() async throws {
        // Keep the original 382 → 669 transition above. Also match the former
        // open reading pane (669 minus the old 56 pt rail) with the list visible.
        let target: CGFloat = 669 - 56
        let expanded = try XCTUnwrap(stride(from: CGFloat(614), through: 1210, by: 1).first { width in
            let layout = WorkbenchLayout(width: width)
            return width - layout.railWidth - layout.listWidth == target
        })
        try await checkChatWindow(widths: [1000, 382, expanded], available: true,
                                  styles: [.light, .light, .dark], finalTranscriptWidth: target)
    }

    @MainActor func testChatWindowDetailsContinuity() async throws {
        for following in [false, true] {
            try await checkChatWindow(widths: [1210, 1100, 1099, 834, 669, 614, 613, 614, 1099, 1100, 1210],
                                      available: true, following: following, details: true)
        }
    }

    @MainActor func testChatWindowFirstFrame() async throws {
        try await checkChatWindow(widths: [1000], available: true, clocked: true)
    }

    @MainActor func testChatWindowSceneFirstFrame() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        try await checkChatWindow(widths: [scene.coordinateSpace.bounds.width], available: true, clocked: true, originalWindow: true)
    }

    @MainActor func testSameWindowHotEntry() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let width = scene.coordinateSpace.bounds.width
        try await checkChatWindow(widths: [width, width], available: true, clocked: true, originalWindow: true)
    }

    @MainActor private func checkChatWindow(widths: [CGFloat], available: Bool = false,
                                            clocked: Bool = false, originalWindow: Bool = false, following: Bool = false, details: Bool = false,
                                            styles: [UIUserInterfaceStyle]? = nil, finalTranscriptWidth: CGFloat? = nil) async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        try await AuthAcceptance.preparePreview(app)
        let bot = try XCTUnwrap(app.workspace.orderedMembers.first)
        app.conversations = (1...8).map { index in
            Conversation(id: "chat-\(index)", botID: bot.id, title: "第\(index)次产品设计方案讨论和评审意见汇总", needsYou: true)
        }
        let id = "history"
        app.conversations.append(Conversation(id: id, botID: bot.id, title: "这次的评审意见"))
        XCTAssertFalse(app.sidebarConversations(for: bot.id).contains { $0.id == id })
        app.conversations[app.conversations.count - 1].messages = (1...40).map { index in
            .init(id: "note-\(index)", user: false, content: "第 \(index) 次评审意见\n保留全局搜索，分屏时给对话多留一些空间。")
        }
        if !following { app.searchMessageJump = .init(sessionID: id, messageID: "note-20") }
        var tabs = SessionTabs()
        tabs.open(SessionTab(botID: bot.id, sessionID: id))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        var measured: CGFloat = 0
        var probe: ChatSearchFrames?
        var sawGeometry = false
        let host = UIHostingController(rootView: Workbench(initialTabs: tabs, initialMemberInspector: details)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: {
                measured = $0
                if !sawGeometry { sawGeometry = true; probe?.record("geometry") }
            }
            .onAppear { probe?.record("workbench appeared") }
            .environmentObject(p).environmentObject(app).environment(\.scenePhase, .active))
        func transcript(_ view: UIView) -> UIScrollView? {
            if let scroll = view as? UIScrollView, scroll.contentSize.height > window.bounds.height * 2 { return scroll }
            for child in view.subviews {
                if let scroll = transcript(child) { return scroll }
            }
            return nil
        }
        if clocked {
            // Do not start the recording epoch during the system's launch transition.
            let active = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                scene.activationState == .foregroundActive
            }, object: nil)
            await fulfillment(of: [active], timeout: 10)
        }
        // Cross the navigation-stack boundary in both directions on the phone idiom too.
        var inset: CGFloat = 0
        for (step, width) in widths.enumerated() {
            if clocked && step > 0 {
                app.navigationRequest = Destination(id: bot.id, conversation: "chat-1")
                let away = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                    app.activeConversation == "chat-1" && app.navigationRequest == nil && transcript(window) == nil
                }, object: nil)
                await fulfillment(of: [away], timeout: 5)
                XCTAssertEqual(app.activeConversation, "chat-1")
            }
            let clock = clocked ? ChatFrameClock(scene: scene, hot: step > 0) : nil
            defer { clock?.window.isHidden = true }
            if let clock {
                let link = CADisplayLink(target: clock, selector: #selector(ChatFrameClock.sample(_:)))
                link.add(to: .main, forMode: .common)
                defer { link.invalidate() }
                await fulfillment(of: [clock.running], timeout: 2)
            }
            let frames = ChatSearchFrames(find: { transcript(window) }) {
                let sheet = host.presentedViewController
                let presentation = sheet == nil ? "inline" : (sheet?.isBeingDismissed == true ? "dismissing" : "sheet")
                return "\(presentation) target=\(app.activeConversation == id) jump=\(app.searchMessageJump != nil)"
            }
            let selection = app.$activeConversation.sink { current in
                frames.record(current == nil ? "inactive" : (current == id ? "selected" : "other"))
            }
            let link = CADisplayLink(target: frames, selector: #selector(ChatSearchFrames.sample(_:)))
            link.add(to: .main, forMode: .common)
            defer {
                link.invalidate()
                selection.cancel()
                let trace = XCTAttachment(string: frames.report)
                trace.name = "Display-\(step)-\(Int(width))-\(following ? "latest" : "reading")"
                trace.lifetime = .keepAlways
                add(trace)
            }
            probe = frames
            defer { probe = nil }
            frames.trigger(clock: clock)
            if clocked && step > 0 { app.searchMessageJump = .init(sessionID: id, messageID: "note-20") }
            if originalWindow { app.navigationRequest = Destination(id: bot.id, conversation: id) }
            if step == 0 {
                window.rootViewController = host
                frames.record("root assigned")
                window.makeKeyAndVisible()
                frames.record("window activated")
            }
            let windowWidth = originalWindow ? width : width + inset
            window.overrideUserInterfaceStyle = styles?[step] ?? (width >= 600 && width < 960 ? .dark : .light)
            if originalWindow {
                XCTAssertEqual(window.bounds.size, scene.coordinateSpace.bounds.size)
            } else {
                window.frame = CGRect(x: 0, y: 0, width: windowWidth, height: 900)
            }
            frames.record("geometry assigned")
            try await Task.sleep(for: .seconds(frames.remaining))
            frames.record("deadline read started")
            window.layoutIfNeeded()
            XCTAssertEqual(host.view.bounds.width, windowWidth, accuracy: 1)
            if available {
                // Calibrate once against the actual content width, independent of device type.
                if step == 0 {
                    XCTAssertGreaterThan(measured, 0)
                    inset = windowWidth - measured
                } else {
                    XCTAssertEqual(measured, originalWindow ? width - inset : width, accuracy: 0.5)
                }
            }
            let active = app.activeConversation
            let scroll = try XCTUnwrap(transcript(window))
            let range = scroll.contentSize.height - scroll.bounds.height
            let initial = scroll.contentOffset.y / range
            let contentWidth = scroll.safeAreaLayoutGuide.layoutFrame.width
            let presented = host.presentedViewController
            let sampledAt = frames.elapsed
            frames.record("model \(initial) width \(contentWidth) dismissing=\(presented?.isBeingDismissed == true)")
            XCTAssertEqual(active, id)
            print("Chat sample", step, "available", measured, "transcript", scroll.bounds.width, "ms", sampledAt)
            var expectedSidebarBody: CGFloat?
            if details {
                let scale = UIFont.preferredFont(forTextStyle: .body, compatibleWith: window.traitCollection).pointSize / 17
                let space = WorkbenchSpace(size: CGSize(width: measured, height: 900), textScale: scale)
                let side = space.details.sidebarWidth
                XCTAssertEqual(presented == nil, side != nil)
                XCTAssertNil(host.presentedViewController?.presentedViewController)
                let expected = measured - space.layout.railWidth - space.layout.listWidth - (side ?? 0)
                if side != nil { expectedSidebarBody = expected }
                XCTAssertEqual(contentWidth, expected, accuracy: 1)
            }
            if step == widths.count - 1, let finalTranscriptWidth {
                // Native chrome can occupy a side of the scroll view. Verify
                // the usable transcript and its enclosing bounds independently.
                let sides = scroll.safeAreaInsets.left + scroll.safeAreaInsets.right
                XCTAssertEqual(scroll.bounds.width, finalTranscriptWidth + sides, accuracy: 1)
                XCTAssertEqual(scroll.safeAreaLayoutGuide.layoutFrame.width, finalTranscriptWidth, accuracy: 1)
                XCTAssertEqual(scroll.contentSize.width, finalTranscriptWidth, accuracy: 1)
            }
            if following {
                XCTAssertLessThanOrEqual(abs(range + scroll.adjustedContentInset.bottom - scroll.contentOffset.y), 64)
            } else {
                XCTAssertEqual(initial, 0.5, accuracy: 0.15, "Keep reading near the middle at \(width) pt")
            }
            if step == 0 { app.setDraftText("保留这条草稿", sessionID: id) }
            XCTAssertEqual(app.draftText(for: id), "保留这条草稿")
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = "Chat-window-\(step)-\(Int(measured))-\(following ? "latest" : "reading")"
            attachment.lifetime = .keepAlways
            add(attachment)
            if let expected = expectedSidebarBody {
                if presented != nil || abs(contentWidth - expected) > 1 {
                    // Only measure recovery. The original assertions above remain failed.
                    let settled = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                        host.presentedViewController == nil &&
                            abs((transcript(window)?.safeAreaLayoutGuide.layoutFrame.width ?? 0) - expected) <= 1
                    }, object: nil)
                    await fulfillment(of: [settled], timeout: 1.55)
                }
                frames.record("post-image width \(transcript(window)?.safeAreaLayoutGuide.layoutFrame.width ?? 0)")
            }
            if (step == 0 || clocked) && !following {
                // The original position check is unchanged. A late read cannot
                // establish what was on screen at the 650 ms deadline.
                let positioned = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                    let ratio = scroll.contentOffset.y / (scroll.contentSize.height - scroll.bounds.height)
                    return app.searchMessageJump == nil && abs(ratio - 0.5) <= 0.15
                }, object: nil)
                await fulfillment(of: [positioned], timeout: 1.55)
                let ratio = scroll.contentOffset.y / (scroll.contentSize.height - scroll.bounds.height)
                XCTAssertEqual(ratio, 0.5, accuracy: 0.15)
                XCTAssertEqual(app.activeConversation, id)
                frames.record("settled \(ratio)")
                let sample = XCTAttachment(string: "Search 650 ms \(initial), settled \(ratio)\n" +
                    "Measured at \(sampledAt) ms, settled check at \(frames.elapsed) ms, presentation \(frames.samples)" +
                    (sampledAt > 650 ? " (late read, deadline unverified)" : ""))
                sample.lifetime = .keepAlways
                add(sample)
            } else if !following {
                let sample = XCTAttachment(string: "Step \(step) at \(measured) pt, \(sampledAt) ms, " +
                    "model \(initial), presentation transitions \(frames.samples)")
                sample.lifetime = .keepAlways
                add(sample)
            }
        }
    }

    @MainActor func testWorkbenchKeepsSelectedEntryAcrossSizeClasses() async throws {
        let key = "skiff.workbench.resize." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults); preferences.language = .en
        let app = AppState(preferences: preferences, store: MemoryStore())
        try await AuthAcceptance.preparePreview(app)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let fixture = WorkbenchSizeFixture()
        let host = UIHostingController(rootView: WorkbenchSizeHost(fixture: fixture)
            .environmentObject(preferences).environmentObject(app))
        window.rootViewController = host; window.makeKeyAndVisible()
        for (index, size) in [UserInterfaceSizeClass.regular, .compact, .regular].enumerated() {
            fixture.size = size
            try await Task.sleep(for: .milliseconds(300))
            host.view.layoutIfNeeded()
            XCTAssertGreaterThan(host.view.bounds.width, 0)
            let image = UIGraphicsImageRenderer(bounds: host.view.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = "Audit size switch \(index) \(size == .regular ? "regular" : "compact")"
            attachment.lifetime = .keepAlways; add(attachment)
        }
    }
    @MainActor func testMobileRegistrationAndCapabilityGate() async throws {
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let auth = AuthService(gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let id = DeviceIdentity.id(installation: "install", origin: Gateway.local, subject: "user")
        XCTAssertEqual(id, DeviceIdentity.id(installation: "install", origin: Gateway.local, subject: "user"))
        XCTAssertNotEqual(id, DeviceIdentity.id(installation: "install", origin: Gateway.local, subject: "another"))
        let osVersion = "\(UIDevice.current.systemName) \(UIDevice.current.systemVersion)"
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/nodes/register-device")
            XCTAssertEqual(request.httpMethod, "POST")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let fields = try JSONSerialization.jsonObject(with: body(request)) as! [String: Any]
            XCTAssertEqual(fields["node_id"] as? String, id)
            XCTAssertEqual(fields["device_type"] as? String, "ios")
            XCTAssertEqual(fields["os_version"] as? String, osVersion)
            XCTAssertEqual(fields["supports_agents"] as? Bool, false)
            XCTAssertEqual(fields["supports_file_transfer"] as? Bool, true)
            XCTAssertEqual(fields["supports_terminal"] as? Bool, false)
            XCTAssertEqual(fields["supports_remote_desktop"] as? Bool, false)
            XCTAssertEqual((fields["mcp_capabilities"] as? [Any])?.count, 0)
            return (200, MockProtocol.json(fields))
        }
        try await DeviceAPI(repository: Repository(auth: auth)).register(id: id, name: "Test iPhone")
        let node = try JSONDecoder().decode(Node.self, from: MockProtocol.json([
            "node_id": "desktop", "name": "Mac", "online": true, "engines": [],
            "device_type": "desktop", "owned": true, "supports_file_transfer": true,
            "supports_terminal": true, "supports_remote_desktop": false, "mcp_capabilities": []
        ]))
        XCTAssertTrue(node.canTransfer); XCTAssertTrue(node.canTerminal); XCTAssertFalse(node.canDesktop)
        var changed = node; changed.owned = false
        XCTAssertFalse(changed.canTransfer); XCTAssertFalse(changed.canTerminal)
        changed.owned = true; changed.online = false
        XCTAssertFalse(changed.canTransfer); XCTAssertFalse(changed.canTerminal)
    }
    func testTicketAndTerminalFrames() async throws {
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let auth = AuthService(gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/nodes/node/session-ticket")
            XCTAssertEqual(request.httpMethod, "POST")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let fields = try JSONSerialization.jsonObject(with: body(request)) as! [String: String]
            XCTAssertEqual(fields["kind"], "terminal")
            return (201, MockProtocol.json(["ticket": "single-use"]))
        }
        let url = try await DeviceAPI(repository: Repository(auth: auth)).ticketURL(node: "node", kind: "terminal", origin: Gateway.local)
        XCTAssertEqual(url.absoluteString, "ws://127.0.0.1:28130/ws/terminal/node?ticket=single-use")
        XCTAssertEqual(try TerminalFrame.decode(TerminalFrame.resize.message()).rows, 24)
        let frame = TerminalFrame.input("你好\r")
        XCTAssertEqual(try TerminalFrame.decode(frame.message()), frame)
        XCTAssertEqual(Data(base64Encoded: frame.data!), Data("你好\r".utf8))
        XCTAssertEqual(Data(base64Encoded: TerminalFrame.input("\u{3}").data!), Data([3]))
        XCTAssertEqual(TerminalFrame(type: "terminal_output", data: Data("test".utf8).base64EncodedString()).output, Data("test".utf8))
    }
    func testReceivedDiskChecksumCollisionAndNoHistory() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let disk = TransferDisk(scope: "test", documents: root, cache: root)
        try disk.prepare()
        let bytes = Data("hello".utf8)
        let partial = disk.partial("one")
        try bytes.write(to: partial)
        let metadata = try TransferDisk.metadata(partial)
        XCTAssertEqual(metadata.0, 5)
        XCTAssertEqual(metadata.1, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824")
        var row = FileTransfer(id: "one", target_node_id: "ios", file_name: "hello.txt", file_size: 5, sha256: metadata.1, status: "transferring", bytes_transferred: 5)
        let first = try disk.finalize(row, partial: partial, folder: nil)
        XCTAssertEqual(first.localName, "hello.txt")
        row.id = "two"
        try bytes.write(to: disk.partial(row.id))
        let second = try disk.finalize(row, partial: disk.partial(row.id), folder: nil)
        XCTAssertEqual(second.localName, "hello (1).txt")
        XCTAssertEqual(try Data(contentsOf: disk.archive.appendingPathComponent(first.localName)), bytes)
        XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: disk.root.path), [])
        row.id = "bad"
        try Data("wrong".utf8).write(to: disk.partial(row.id))
        XCTAssertThrowsError(try disk.finalize(row, partial: disk.partial(row.id), folder: nil))
        XCTAssertFalse(FileManager.default.fileExists(atPath: disk.partial(row.id).path))
        for name in ["../unsafe", "/", ".", "..", "bad\\file", "bad\nfile"] {
            XCTAssertFalse(TransferDisk.validName(name))
        }
    }
    @MainActor func testReceiveFolderBookmarkPersistence() throws {
        let key = "skiff.folder." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let first = DeviceTransferController(defaults: defaults)
        first.configure(api: nil, nodeID: "fixture-folder", preview: false)
        first.chooseFolder(root)
        XCTAssertNotNil(first.folder)
        let second = DeviceTransferController(defaults: defaults)
        second.configure(api: nil, nodeID: "fixture-folder", preview: false)
        let folder = try XCTUnwrap(second.folder)
        XCTAssertEqual(folder.name, root.lastPathComponent)
        try folder.withURL { XCTAssertEqual($0.standardizedFileURL.path, root.standardizedFileURL.path) }
        second.clearFolder()
        let third = DeviceTransferController(defaults: defaults)
        third.configure(api: nil, nodeID: "fixture-folder", preview: false)
        XCTAssertNil(third.folder)
    }
    @MainActor func testDeviceWorkSync() async throws {
        let key = "paico.work." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        for enabled in [false, true] {
            let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "preview-mac" })
            await app.setDeviceWork(node, enabled: enabled)
            let current = try XCTUnwrap(app.workspace.nodes.first { $0.id == node.id })
            XCTAssertEqual(current.workPaused, !enabled)
            XCTAssertTrue(current.online)
        }
    }

    @MainActor func testDeviceAliasPreviewAndValidation() async throws {
        let key = "skiff.alias." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let fixture = Node(node_id: "desk", name: "Mac", online: true, engines: [])
        var fields = ["node_id": "desk", "name": "Mac", "online": true, "engines": []] as [String: Any]
        XCTAssertEqual(try JSONDecoder().decode(Node.self, from: MockProtocol.json(fields)).displayName, fixture.name)
        fields["alias"] = "  Desk  "
        let decoded = try JSONDecoder().decode(Node.self, from: MockProtocol.json(fields))
        XCTAssertEqual(decoded.displayName, "Desk")
        XCTAssertTrue(decoded.hasDistinctAlias)
        var cloud = Node(node_id: "cloud", name: "派派引擎", online: true, engines: [])
        XCTAssertEqual(cloud.localizedDisplayName(chinese: false), AppFixture.cloud.en)
        XCTAssertEqual(cloud.localizedDisplayName(chinese: true), AppFixture.cloud.zh)
        cloud.alias = "My Cloud"
        XCTAssertEqual(cloud.localizedDisplayName(chinese: false), AppFixture.cloud.en)
        XCTAssertEqual(cloud.localizedDisplayName(chinese: true), AppFixture.cloud.zh)
        XCTAssertEqual(try Node.normalizedAlias("  " + String(repeating: "舟", count: 60) + " "), String(repeating: "舟", count: 60))
        XCTAssertThrowsError(try Node.normalizedAlias(String(repeating: "舟", count: 61)))
        XCTAssertThrowsError(try Node.normalizedAlias("new\nline"))
        XCTAssertThrowsError(try Node.normalizedAlias("new\u{0000}line"))
        XCTAssertThrowsError(try Node.normalizedAlias("new\u{2028}line"))
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        for id in ["preview-mac", "preview-ios", "preview-android", "preview-server"] {
            let name = try XCTUnwrap(app.workspace.nodes.first { $0.id == id }).name
            let changed = await app.renameNode(nodeID: id, alias: "  Office device  ")
            XCTAssertTrue(changed)
            XCTAssertEqual(app.workspace.nodes.first { $0.id == id }?.displayName, "Office device")
            XCTAssertEqual(app.workspace.nodes.first { $0.id == id }?.name, name)
            let same = await app.renameNode(nodeID: id, alias: name)
            XCTAssertTrue(same)
            XCTAssertFalse(try XCTUnwrap(app.workspace.nodes.first { $0.id == id }).hasDistinctAlias)
            let cleared = await app.renameNode(nodeID: id, alias: "")
            XCTAssertTrue(cleared)
            XCTAssertEqual(app.workspace.nodes.first { $0.id == id }?.displayName, name)
        }
        let browserAllowed = await app.renameNode(nodeID: "preview-browser", alias: "Browser")
        XCTAssertFalse(browserAllowed)
        let invalid = await app.renameNode(nodeID: "preview-mac", alias: String(repeating: "a", count: 61))
        XCTAssertFalse(invalid)
        XCTAssertEqual(app.error as? SkiffError, .invalidNodeAlias)
    }

    @MainActor func testDeviceAliasPatchWireContract() async throws {
        let key = "skiff.alias.wire." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: "fixture")
        var alias = ""
        var patches: [String] = []
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            switch (request.httpMethod, request.url?.path) {
            case ("GET", "/api/me"): return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case ("POST", "/api/v1/nodes/register-device"): return (200, Data())
            case ("GET", AppFixture.workspace), ("GET", AppFixture.workspace + "/delta"):
                let node: [String: Any] = ["node_id": "desk", "name": "Mac", "alias": alias, "online": true, "engines": ["codex"], "device_type": "desktop", "default_worker_engine": "codex"]
                let local: [String: Any] = ["node_id": localID, "name": "Local", "online": true, "engines": []]
                var payload: [String: Any] = ["nodes": [node, local]]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case ("GET", "/api/v1/transfers"): return (200, MockProtocol.json([]))
            case ("PATCH", "/api/v1/nodes/desk"):
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(Set(fields.keys), ["alias"])
                alias = try XCTUnwrap(fields["alias"])
                patches.append(alias)
                return (200, Data())
            default: XCTFail("Unexpected request: \(request)"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false)
        await app.restore()
        let changed = await app.renameNode(nodeID: "desk", alias: "  Workshop  ")
        XCTAssertTrue(changed)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == "desk" }?.displayName, "Workshop")
        XCTAssertEqual(app.workspace.nodes.first { $0.id == "desk" }?.default_worker_engine, "codex")
        let cleared = await app.renameNode(nodeID: "desk", alias: "")
        XCTAssertTrue(cleared)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == "desk" }?.displayName, "Mac")
        XCTAssertEqual(patches, ["Workshop", ""])
    }

    @MainActor func testPreviewDeviceCapabilitiesAndTransfer() async throws {
        let key = "skiff.preview." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        let desktop = try XCTUnwrap(app.workspace.nodes.first { $0.type == "desktop" })
        XCTAssertTrue(desktop.canTransfer && desktop.canTerminal && desktop.canDesktop)
        let local = try XCTUnwrap(app.workspace.nodes.first { $0.id == app.localNodeID })
        XCTAssertTrue(local.canTransfer); XCTAssertFalse(local.canTerminal); XCTAssertFalse(local.canDesktop)
        XCTAssertTrue(app.transfers.records.isEmpty)
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let file = root.appendingPathComponent("preview.txt")
        let bytes = Data("offline fixture".utf8)
        try bytes.write(to: file)
        app.transfers.send(file, target: desktop.id)
        try await Task.sleep(for: .milliseconds(150))
        XCTAssertEqual(app.transfers.records.first?.file_name, "preview.txt")
        for _ in 0..<50 where app.transfers.working { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertTrue(app.transfers.records.isEmpty)
        XCTAssertEqual(app.transfers.toast?.success, true)
        await app.signOut()
        XCTAssertTrue(app.transfers.records.isEmpty)
    }
    @MainActor func testPreviewReplyPreservesNeedsYouAndVisibleReplyRead() async throws {
        let key = "skiff.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let c = try XCTUnwrap(app.conversations.first)
        await app.activateConversation(c.id)
        XCTAssertTrue(try XCTUnwrap(app.conversations.first).needs_you)
        let sent = await app.send(bot: bot, conversation: c.id, message: "Respond to item", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        let latest = try XCTUnwrap(app.conversations.first)
        XCTAssertTrue(latest.needs_you); XCTAssertFalse(latest.unread)
        XCTAssertEqual(latest.status, "idle")
    }
    func testSessionRecoveryAPIWireContract() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "test@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/sessions/s1/state")
            XCTAssertEqual(request.httpMethod, "PATCH")
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let fields = try JSONSerialization.jsonObject(with: body(request)) as! [String: Any]
            XCTAssertEqual(fields["status"] as? String, "idle")
            XCTAssertEqual(fields["needs_you"] as? Bool, false)
            return (204, Data())
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        try await Repository(auth: auth).change("/api/v1/sessions/s1/state", "PATCH", ["status": "idle", "needs_you": false])
    }
    private func c(_ id: String, days: Int = 5, hour: Int = 0, status: String = "idle", unread: Int = 0, needsYou: Bool = false) -> Conversation {
        .init(id: id, botID: "b", status: status, unread: unread, needsYou: needsYou,
              lastMessageAt: String(format: "2026-12-%02dT%02d:00:00Z", days, hour))
    }
    func testFiveUnreadAllVisibleAndUnreadPriorityOverridesRunning() {
        let unread = (0..<5).map { c("u\($0)", days: 1, hour: $0, unread: 1) }
        let running = [c("r1", hour: 8, status: "running"), c("r2", hour: 9, status: "running")]
        let list = unread + running + [c("recent", hour: 10)]
        XCTAssertEqual(Conversation.shortlist(list).map(\.id), ["u4", "u3", "u2", "u1", "u0", "r2", "r1"])
        XCTAssertEqual(Conversation.shortlist(unread).count, 5)
        XCTAssertEqual(Conversation.defaultConversation(list)?.id, "u4")
        XCTAssertEqual(Conversation.defaultConversation(running)?.id, "r2")
    }
    func testOldHistoryFillsOnlyVacantSlotsAfterPriorityAndDrafts() {
        let history = (0..<6).map { c("h\($0)", days: 1, hour: $0) }
        let priority = [c("n", needsYou: true), c("u", unread: 1), c("r", status: "running"),
                        c("r2", status: "running"), c("r3", status: "running")]
        for count in [0, 2, 4, 5] {
            let rows = history + priority.prefix(count)
            let expected = Array(priority.prefix(count)) + history.reversed().prefix(max(0, 4 - count))
            XCTAssertEqual(Conversation.shortlist(rows).map(\.id), expected.map(\.id))
        }
        XCTAssertEqual(Conversation.defaultConversation(history)?.id, "h5")
        XCTAssertEqual(Conversation.shortlist(history, draftIDs: ["h0"], reservedDrafts: 1).map(\.id), ["h0", "h5", "h4"])
        XCTAssertEqual(Conversation.shortlist(history + priority, draftIDs: ["u", "h0"]).count, 6)
    }
    func testFourTierNeedsYouPersistsAfterRead() {
        let unread = c("u", days: 1, unread: 1, needsYou: true)
        let needs = [c("n-old", days: 1, needsYou: true), c("n-new", hour: 3, status: "running", needsYou: true)]
        let running = [c("r-old", days: 2, status: "running"), c("r-new", hour: 10, status: "running")]
        let recent = c("h", hour: 11)
        XCTAssertEqual(Conversation.shortlist([unread, recent] + running + needs).map(\.id), ["u", "n-new", "n-old", "r-new", "r-old"])
        XCTAssertEqual(Conversation.defaultConversation([recent] + running + needs)?.id, "n-new")
        XCTAssertEqual(Conversation.shortlist([recent, needs[0], running[0]]).map(\.id), ["n-old", "r-old", "h"])
        var previouslyUnread = unread
        previouslyUnread.markRead()
        XCTAssertFalse(previouslyUnread.unread)
        XCTAssertTrue(previouslyUnread.needs_you)
        let ordinaryUnread = c("ordinary", unread: 1)
        XCTAssertEqual(Conversation.shortlist([ordinaryUnread, previouslyUnread]).map(\.id), ["u", "ordinary"])
        XCTAssertTrue(previouslyUnread.requiresDeleteConfirmation)
    }
    func testDefaultConversationAndDuplicateHistory() {
        XCTAssertNil(Conversation.defaultConversation([]))
        XCTAssertEqual(Conversation.defaultConversation([c("old", days: 1, unread: 1)])?.id, "old")
        XCTAssertEqual(Conversation.defaultConversation([c("running", days: 1, status: "running")])?.id, "running")
        XCTAssertEqual(Conversation.shortlist([c("old", days: 3), c("new"), c("new")]).map(\.id), ["new", "old"])
    }
    func testReceiveReadAndDeletionRules() {
        var conversation = c("normal")
        XCTAssertFalse(conversation.requiresDeleteConfirmation)
        conversation.receive("reply", isVisible: false)
        XCTAssertTrue(conversation.unread); XCTAssertEqual(conversation.unread_count, 1)
        XCTAssertTrue(conversation.requiresDeleteConfirmation)
        conversation.markRead()
        XCTAssertFalse(conversation.requiresCloseConfirmation)
        XCTAssertTrue(conversation.requiresDeleteConfirmation)
        var summary = c("summary")
        summary.last_message_preview = "Earlier message"
        XCTAssertTrue(summary.requiresDeleteConfirmation)
        conversation.status = "running"
        XCTAssertTrue(conversation.requiresDeleteConfirmation)
        conversation.receive("another reply", isVisible: true)
        XCTAssertFalse(conversation.unread)
    }
    @MainActor func testOfflineCoreViewModelAndDeletionConfirmation() async throws {
        let key = "skiff.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let prefs = Preferences(defaults: defaults); prefs.language = .en
        let app = AppState(preferences: prefs, store: MemoryStore())
        await app.startPreview()
        XCTAssertTrue(app.preview)
        let seeded = try XCTUnwrap(app.conversations.first)
        XCTAssertTrue(seeded.needs_you && seeded.unread)
        await app.activateConversation(seeded.id)
        let read = try XCTUnwrap(app.conversations.first { $0.id == seeded.id })
        XCTAssertFalse(read.unread); XCTAssertTrue(read.needs_you)
        let cleared = await app.resetConversationState(seeded.id, needsYou: false)
        XCTAssertFalse(cleared)
        XCTAssertTrue(try XCTUnwrap(app.conversations.first { $0.id == seeded.id }).needs_you)
        app.leaveConversation(seeded.id)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let skill = try XCTUnwrap(app.workspace.skills.first)
        app.requestSkillDeletion(skill)
        let request = try XCTUnwrap(app.deleteRequest)
        XCTAssertEqual(request.references.map(\.id), [bot.id])
        await app.confirmSkillDeletion(request)
        XCTAssertTrue(app.workspace.skills.isEmpty)
        XCTAssertTrue(app.workspace.references(to: skill.id).isEmpty)
        let normalID = await app.newConversation(bot.id)
        let normal = try XCTUnwrap(normalID)
        let normalSent = await app.send(bot: bot, conversation: normal, message: "Read", dispatch: false, agent: nil)
        XCTAssertTrue(normalSent)
        await app.markConversationRead(normal)
        let c1 = try XCTUnwrap(app.conversations.first { $0.id == normal })
        await app.requestSessionCleanup(c1, deleting: true)
        XCTAssertEqual(app.sessionCleanup?.row.id, normal)
        XCTAssertTrue(app.conversations.contains { $0.id == normal })
        await app.deleteConversation(c1)
        XCTAssertFalse(app.conversations.contains { $0.id == normal })
        XCTAssertNil(app.sessionCleanup)
        let unreadID = await app.newConversation(bot.id)
        let unread = try XCTUnwrap(unreadID)
        let sent = await app.send(bot: bot, conversation: unread, message: "Hello", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        let c2 = try XCTUnwrap(app.conversations.first { $0.id == unread })
        XCTAssertTrue(c2.unread)
        await app.requestSessionCleanup(c2, deleting: true)
        XCTAssertEqual(app.sessionCleanup?.row.id, unread)
        XCTAssertTrue(app.conversations.contains { $0.id == unread })
        await app.deleteConversation(c2)
        XCTAssertFalse(app.conversations.contains { $0.id == unread })
        let message = try XCTUnwrap(seeded.pendingCard)
        let updated = await app.answerTask(message, decision: "Confirmed", cancel: false)
        XCTAssertTrue(updated)
        XCTAssertNil(app.conversations.first { $0.id == seeded.id }?.pendingCard)
        await app.signOut()
        XCTAssertFalse(app.signedIn)
        XCTAssertTrue(app.conversations.isEmpty)
    }
    @MainActor func testWorkerDecisionConfirmationWireAndExpiredCard() async throws {
        let key = "skiff.worker-decision." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let store = MemoryStore(); store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: key)
        var cardStatus: String? = nil
        var expired = false
        var decision = WorkerDecision(worker_id: "worker", question_id: "question", kind: "permission", title: "Review", summary: "Continue?", options: [.init(id: "continue", label: "Continue", style: "primary"), .init(id: "cancel", label: "Cancel", style: "danger")], allow_custom_input: true)
        var posts: [[String: String]] = []
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": key, "user_id": key]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let member: [String: Any] = ["id": HostExample.bot, "name": "Member", "persona": "", "model": "", "thinking": "", "default_node_id": NSNull(), "default_engine": ""]
                let raw = try JSONSerialization.jsonObject(with: JSONEncoder().encode(decision))
                let message: [String: Any] = ["id": "message", "role": "assistant", "content": "", "question_card": ["kind": "worker-decision", "worker_decision": raw, "task_id": "task", "activity_id": "message"], "card_status": cardStatus as Any? ?? NSNull()]
                var payload: [String: Any] = ["bots": [member], "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]], "sessions": [["id": "session", "bot_id": HostExample.bot, "needs_you": cardStatus == nil, "messages": [message]]]]
                for name in ["tasks", "skills", "workers", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/sessions/session/worker-decision":
                XCTAssertEqual(request.httpMethod, "POST")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                posts.append(fields)
                cardStatus = expired ? "expired" : fields["option_id"] == "cancel" ? "canceled" : "confirmed"
                return expired ? (409, MockProtocol.json(["code": "WORKER_DECISION_EXPIRED"])) : (200, Data())
            case "/api/logout": return (200, Data())
            default: XCTFail("Unexpected request: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false); await app.restore()
        func submit(_ option: String, _ input: String = "") async -> Bool {
            await app.answerWorkerDecision(sessionID: "session", messageID: "message", decision: decision, optionID: option, customInput: input)
        }
        let invalid = await submit("unlisted")
        XCTAssertFalse(invalid); XCTAssertTrue(posts.isEmpty)
        let accepted = await submit("continue", "  A note  ")
        XCTAssertTrue(accepted)
        XCTAssertEqual(posts, [["task_id": "task", "activity_id": "message", "worker_id": "worker", "question_id": "question", "option_id": "continue", "custom_input": "A note"]])
        XCTAssertEqual(app.conversations.first?.messages.first?.card_status, "confirmed")
        let duplicate = await submit("continue")
        XCTAssertFalse(duplicate); XCTAssertEqual(posts.count, 1)
        cardStatus = nil; decision.allow_custom_input = false
        decision.options.removeAll(where: \.isCancellation)
        await app.refresh()
        let canceled = await submit("cancel", "Not allowed")
        XCTAssertTrue(canceled)
        XCTAssertEqual(posts.last, ["task_id": "task", "activity_id": "message", "worker_id": "worker", "question_id": "question", "option_id": "cancel"])
        XCTAssertEqual(app.conversations.first?.messages.first?.card_status, "canceled")
        cardStatus = nil; expired = true; await app.refresh()
        let stale = await submit("continue")
        XCTAssertFalse(stale)
        XCTAssertEqual(app.conversations.first?.messages.first?.card_status, "expired")
        XCTAssertNil(app.conversations.first?.pendingCard)
        await app.signOut()
    }

    @MainActor func testCancelWorkerWireAndStateConvergence() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let key = "worker-cancel-" + UUID().uuidString
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: key)
        let ids = ["queued", "running", "waiting"]
        var statuses = ["queued": "queued", "running": "running", "waiting": "waiting_user"]
        var posts: [String] = []
        var reject = true
        var failSnapshot = false
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": key, "user_id": key]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                if failSnapshot { return (503, Data()) }
                let member: [String: Any] = ["id": HostExample.bot, "name": "Member", "persona": "", "model": "", "thinking": "", "default_node_id": NSNull(), "default_engine": ""]
                let workers: [[String: Any]] = ids.map { id in
                    ["id": id, "status": statuses[id]!, "bot_id": HostExample.bot, "task": "Task", "node_id": "mac", "engine": "codex", "log_summary": "", "session_id": "session"]
                }
                var messages: [[String: Any]] = ids.map { id in
                    ["id": "message-" + id, "role": "assistant", "content": "Task"]
                }
                // A decision for the waiting worker must remain actionable
                // while either executing worker is canceled.
                messages[2]["question_card"] = ["kind": "worker-decision", "worker_decision": [
                    "worker_id": "waiting", "question_id": "question", "kind": "decision",
                    "title": "Review", "summary": "Continue?", "options": [["id": "continue", "label": "Continue"]]
                ]]
                if statuses["waiting"] == "canceled" { messages[2]["card_status"] = "canceled" }
                let session: [String: Any] = ["id": "session", "bot_id": HostExample.bot,
                    "status": statuses.values.contains(where: { ["queued", "running"].contains($0) }) ? "running" : "idle",
                    "needs_you": statuses["waiting"] == "waiting_user", "messages": messages]
                var payload: [String: Any] = ["bots": [member], "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]],
                                              "sessions": [session], "workers": workers]
                for name in ["tasks", "skills", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/sessions/session/workers/cancel":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: [String]])
                let id = try XCTUnwrap(fields["activities"]?.first)
                XCTAssertEqual(fields, ["activities": [id]])
                XCTAssertEqual(request.httpMethod, "POST")
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
                posts.append(id)
                if reject { return (403, Data()) }
                statuses[id] = "canceled"
                return (200, MockProtocol.json(["canceled_workers": 1]))
            case "/api/logout": return (200, Data())
            default: XCTFail("Unexpected request: " + (request.url?.path ?? "")); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        func assertCanceled(_ id: String, running: Bool, needsYou: Bool, file: StaticString = #filePath, line: UInt = #line) throws {
            let session = try XCTUnwrap(app.conversations.first, file: file, line: line)
            XCTAssertEqual(app.workspace.workers.first { $0.id == id }?.status, "canceled", file: file, line: line)
            XCTAssertEqual(session.status, running ? "running" : "idle", file: file, line: line)
            XCTAssertEqual(session.needs_you, needsYou, file: file, line: line)
        }
        XCTAssertEqual(app.conversations.first?.status, "running")
        let rejected = await app.cancelWorkers(sessionID: "session", activities: ["queued"])
        XCTAssertFalse(rejected)
        XCTAssertEqual(app.workspace.workers.first { $0.id == "queued" }?.status, "queued")
        reject = false
        // On successful cancellation, a brief reload failure must not reopen
        // the affordance or discard the independent waiting decision.
        failSnapshot = true
        let queued = await app.cancelWorkers(sessionID: "session", activities: ["queued"])
        XCTAssertTrue(queued)
        try assertCanceled("queued", running: true, needsYou: true)
        let duplicate = await app.cancelWorkers(sessionID: "session", activities: ["queued"])
        XCTAssertFalse(duplicate)
        XCTAssertEqual(posts, ["queued", "queued"])
        failSnapshot = false
        let running = await app.cancelWorkers(sessionID: "session", activities: ["running"])
        XCTAssertTrue(running)
        try assertCanceled("running", running: false, needsYou: true)
        XCTAssertEqual(app.conversations.first?.pendingWorkerDecisions.count, 1)
        failSnapshot = true
        let waiting = await app.cancelWorkers(sessionID: "session", activities: ["waiting"])
        XCTAssertFalse(waiting)
        XCTAssertTrue(app.conversations.first?.needs_you == true)
        XCTAssertEqual(posts, ["queued", "queued", "running"])
        await app.signOut()
    }

    func testTranscriptCopyEligibility() {
        var message = ChatMessage(user: false, content: " **Notes** ")
        XCTAssertEqual(message.transcriptText, " **Notes** ")
        XCTAssertTrue(message.isSettled)
        for status in ["queued", "sending", "failed", "streaming"] {
            message.status = status
            XCTAssertFalse(message.isSettled)
        }
        message.status = "sent"
        message.interrupted = true
        XCTAssertFalse(message.isSettled)
        message.content = " \n "
        XCTAssertNil(message.transcriptText)
    }

    func testLocalMessageDates() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try XCTUnwrap(TimeZone(secondsFromGMT: 8 * 3600))
        let midnight = try Date("2026-12-18T16:00:00Z", strategy: .iso8601)
        let previous = midnight.addingTimeInterval(-60)
        func label(_ date: Date, today: Date = midnight, language: String = "zh_CN") -> String {
            messageTimeStyle(date, today: today, locale: Locale(identifier: language), calendar: calendar).format(date)
        }
        XCTAssertEqual(label(previous, today: previous), "23:59")
        XCTAssertEqual(label(previous), "12月18日 23:59")
        XCTAssertEqual(label(midnight), "00:00")
        XCTAssertEqual(label(previous.addingTimeInterval(-365 * 86400)), "2025年12月18日 23:59")
        XCTAssertTrue(label(previous, language: "en_US").hasPrefix("Dec 18"))
        XCTAssertTrue(label(midnight, language: "en_US").hasPrefix("12:00"))
    }

    func testTranscriptTimestamp() {
        var message = ChatMessage(user: true, content: "Hello")
        XCTAssertNil(message.timestamp)
        message.created_at = "bad"
        XCTAssertNil(message.timestamp)
        message.created_at = "2026-12-14T12:30:00.000Z"
        let expected = message.timestamp
        XCTAssertNotNil(expected)
        message.created_at = "2026-12-14T12:30:00.000000000Z"
        XCTAssertEqual(message.timestamp, expected)
        message.created_at = "2026-12-14T20:30:00+08:00"
        XCTAssertEqual(message.timestamp, expected)
        message.role = "system"
        XCTAssertNil(message.timestamp)
    }

    @MainActor func testPureWorkerCardsAndReplyScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
        await app.startPreview(includeActiveWorkers: true)
        let session = try XCTUnwrap(app.conversations.first { $0.id == "preview-active-workers" })
        let bot = try XCTUnwrap(app.workspace.bots.first { $0.id == session.bot_id })
        let card = try XCTUnwrap(session.messages.first)
        XCTAssertEqual(card.role, "assistant")
        XCTAssertEqual(card.task_card?.to_kind, "device")
        XCTAssertFalse(try XCTUnwrap(session.messages.last).content.isEmpty)

        try await chatScreenshots(app, preferences, bot, session, "pure-worker-cards")
    }

    @MainActor func testPublicStepScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        var chat = Conversation(id: "review", botID: bot.id, title: "图片核对", status: "running")
        chat.active_turn_id = "review-turn"
        var source = ChatMessage(id: "source", user: true, content: "帮我检查这两张图的尺寸。")
        source.turn_id = chat.active_turn_id
        chat.messages = [source]
        for (i, body) in ["第一张图是 640 × 480。", "第二张图是 1280 × 960。"].enumerated() {
            var step = ChatMessage(id: "step-\(i)", user: false, content: body)
            step.activity_turn_id = chat.active_turn_id
            chat.messages.append(step)
        }
        app.conversations = [chat]
        app.workspace.sessions = [chat]
        app.liveChatStreams = LiveChatStreams()
        XCTAssertNil(app.liveChatStreams.waitingRow(in: chat))
        XCTAssertEqual(app.activeReply(in: chat), chat.active_turn_id)
        try await chatScreenshots(app, p, bot, chat, "steps")
    }

    @MainActor func testDeviceWorkScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = UIDevice.current.userInterfaceIdiom == .pad ? .en : .zh
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        var chat = Conversation(id: "review", botID: bot.id, title: p.text("项目检查", "Project review"), status: "running")
        let task = p.text("检查项目目录", "Check project folder")
        chat.messages = [ChatMessage(id: "source", user: true, content: task)]
        func stage(_ name: String, _ turn: String?, _ count: Int, _ dots: Bool, _ text: String = "") async throws {
            chat.active_turn_id = turn
            app.workspace.workers = (0..<count).map { Worker(id: "mac-\($0)", bot_id: bot.id, task: task, status: "running",
                node_id: "preview-mac", engine: "codex", log_summary: "", session_id: chat.id) }
            for i in 1..<chat.messages.count {
                chat.messages[i].task_card?.status = i <= count ? "running" : (i == 2 ? "canceled" : "done")
                chat.messages[i].task_card?.progress_note = i == 1 && count == 1 ? p.text("已追加引导", "Guidance added") : nil
            }
            app.conversations = [chat]
            app.workspace.sessions = [chat]
            app.liveChatStreams = LiveChatStreams()
            if let turn, !text.isEmpty {
                app.liveChatStreams.restore([.init(session_id: chat.id, bot_id: bot.id, turn_id: turn, seq: 1, text: text, thinking_ms: 5200)], previous: [:])
            }
            let work = chat.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: [])
            XCTAssertEqual(work.workers.count, count)
            XCTAssertEqual(app.activeReply(in: chat), turn)
            XCTAssertEqual(app.liveChatStreams.waitingRow(in: chat) != nil, dots)
            try await chatScreenshots(app, p, bot, chat, name)
        }
        try await stage("thinking", "dispatch", 0, true)
        for i in 0..<2 {
            var row = ChatMessage(id: "card-\(i)", user: false, content: "")
            row.activity_turn_id = "dispatch"
            row.task_card = .previewDevice("mac-\(i)", task: task, status: "running")
            row.task_card?.to_name = "Mac \(i + 1)"
            chat.messages.append(row)
        }
        try await stage("parallel", "dispatch", 2, false)
        try await stage("remaining", "dispatch", 1, false)
        XCTAssertEqual(chat.messages[2].task_card?.displayStatus, "canceled")
        try await stage("progress", "dispatch", 1, false, p.text("已在原任务中追加要求。", "I updated the original task."))
        try await stage("async", nil, 1, false)
        try await stage("wake", "receipt", 0, true)
        let result = p.text("检查完毕。", "Review complete.")
        try await stage("reply", "receipt", 0, false, result)
        chat.messages.append(ChatMessage(id: "final", user: false, content: result))
        chat.status = "idle"
        chat.messages[chat.messages.count - 1].thinking_ms = 5200
        try await stage("final", nil, 0, false)
        chat.unread_count = 1
        chat.window = .init(history: ChatHistory([chat.messages[0], chat.messages.last!]), before: "p2", after: "p4")
        try await stage("history", nil, 0, false)
    }

    @MainActor func testReplyFailureScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        var session = Conversation(id: "failed", botID: bot.id)
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        p.language = pad ? .en : .zh
        session.messages = [ChatMessage(id: "source", user: true, content: p.text("核对访谈时间", "Check the interview time"))]
        for (i, reason) in [p.text("模型请求超时，请重试", "Model request timed out. Try again."), p.text("模型未返回答复", "The model returned no reply.")].enumerated() {
            var m = ChatMessage(id: "failed\(i)", user: false, content: i == 0 ? "" : reason)
            m.status = "failed"; m.error = reason; m.reply_to_message_id = "source"; m.retryable = true
            XCTAssertNil(m.transcriptText)
            XCTAssertTrue(m.allowsRetry)
            session.messages.append(m)
        }
        app.conversations = [session]
        app.workspace.sessions = [session]
        try await chatScreenshots(app, p, bot, session, "failure")
    }

    @MainActor private func chatScreenshots(_ app: AppState, _ preferences: Preferences, _ bot: Bot, _ session: Conversation, _ name: String) async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        window.frame = scene.coordinateSpace.bounds
        for (style, label) in [(UIUserInterfaceStyle.light, "light"), (.dark, "dark")] {
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: NavigationStack {
                BotChat(bot: bot, requestedSession: session.id)
            }.environmentObject(preferences).environmentObject(app).environment(\.locale, preferences.locale))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(650))
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = name + "-" + label
            attachment.lifetime = .keepAlways
            add(attachment)
        }
    }

    @MainActor func testOfflineActiveWorkerCancellationAndDelayedCompletion() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeWorkerDecisions: true, includeActiveWorkers: true)
        func session(_ id: String) throws -> Conversation { try XCTUnwrap(app.conversations.first { $0.id == id }) }
        let queued = await app.cancelWorkers(sessionID: "preview-active-workers", activities: ["preview-worker-queued"])
        XCTAssertTrue(queued)
        XCTAssertEqual(try session("preview-active-workers").status, "running")
        XCTAssertEqual(app.workspace.workers.filter { $0.session_id == "preview-active-workers" }.map(\.status), ["canceled", "running"])
        let running = await app.cancelWorkers(sessionID: "preview-active-workers", activities: ["preview-worker-running"])
        XCTAssertTrue(running)
        XCTAssertEqual(try session("preview-active-workers").status, "idle")
        XCTAssertFalse(try session("preview-active-workers").activeWorkers)
        let waiting = await app.cancelWorkers(sessionID: "preview-permission", activities: ["preview-worker-permission"])
        XCTAssertFalse(waiting)
        XCTAssertTrue(try session("preview-permission").needs_you)
        XCTAssertTrue(try session("preview-decision").needs_you)

        let bot = try XCTUnwrap(app.workspace.secretary)
        let new = await app.newConversation(bot.id)
        let id = try XCTUnwrap(new)
        let sent = await app.send(bot: bot, conversation: id, message: "Preview task", dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
        XCTAssertTrue(sent)
        let confirmed = await app.confirmExecution(sessionID: id, nodeID: "preview-mac")
        XCTAssertTrue(confirmed)
        let workerID = try XCTUnwrap(app.workspace.workers.first { $0.session_id == id }?.id)
        let canceled = await app.cancelWorkers(sessionID: id, activities: [workerID])
        XCTAssertTrue(canceled)
        try await Task.sleep(for: .milliseconds(2200))
        XCTAssertEqual(app.workspace.workers.first { $0.id == workerID }?.status, "canceled", "Delayed demo completion must not resurrect canceled work")
        let card = try XCTUnwrap(session(id).messages.last)
        XCTAssertEqual(card.task_card?.status, "canceled")
        XCTAssertEqual(card.role, "assistant")
        XCTAssertEqual(try session(id).status, "idle")
        XCTAssertEqual(app.workspace.workers.first { $0.id == workerID }?.status, "canceled")
    }

    func testComposerMention() throws {
        func token(_ value: String) -> ComposerMention? {
            ComposerMention(value, selection: NSRange(location: value.utf16.count, length: 0))
        }
        for value in ["user@163.example.test", "foo@bar", "1@", "问@开", "@开 ", "@\n", ""] {
            XCTAssertNil(token(value))
        }
        let bots = [Bot(id: "me", name: "自己"), Bot(id: "Dev", name: "开发")]
        XCTAssertEqual(token("@")?.matches(bots, current: "me", chinese: true).map(\.id), ["Dev", "me"])
        for value in ["先通知，@dE", "帮我问 @开"] {
            XCTAssertEqual(token(value)?.matches(bots, current: "me", chinese: true).map(\.id), ["Dev"])
        }
    }

    @MainActor func testTabletComposerReturnCommands() throws {
        let editor = TabletComposer.Editor()
        var actions: [Bool] = []
        editor.onSubmit = { actions.append($0) }
        XCTAssertFalse(try XCTUnwrap(editor.keyCommands).contains { $0.input == "\t" })
        editor.canQueue = true
        func press(_ input: String, _ flags: UIKeyModifierFlags = []) throws {
            let command = try XCTUnwrap(editor.keyCommands?.first { $0.input == input && $0.modifierFlags == flags })
            XCTAssertTrue(command.wantsPriorityOverSystemBehavior)
            XCTAssertTrue(UIApplication.shared.sendAction(try XCTUnwrap(command.action), to: editor, from: command, for: nil))
        }
        try press("\r", .alternate)
        try press("\r", .command)
        try press("\t")
        try press("\r")
        try press("\r", .shift)
        try press("\r", .control)
        XCTAssertEqual(actions, [true, true, true, false])
        XCTAssertEqual(editor.text, "\n\n")
        var picks: [String] = []
        editor.onMentionKey = { picks.append($0) }
        for key in [UIKeyCommand.inputDownArrow, UIKeyCommand.inputUpArrow, "\r", "\t", UIKeyCommand.inputEscape] {
            try press(key)
            XCTAssertEqual(picks.last, key)
        }
        for key in ["\r", "\t"] {
            editor.delegate = editor
            editor.text = "先问，@开后续"
            editor.selectedRange = NSRange(location: 5, length: 0)
            let token = try XCTUnwrap(editor.currentMention)
            editor.onMentionKey = { [weak editor] _ in editor?.replaceMention(token, with: "开发助手") }
            try press(key)
            XCTAssertEqual(editor.text, "先问，@开发助手 后续")
            XCTAssertEqual(editor.selectedRange, NSRange(location: 9, length: 0))
        }
        XCTAssertEqual(actions.count, 4)
    }

    @MainActor func testTextOnlyDecisionPreview() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeWorkerDecisions: true)
        let id = "preview-decision"
        let message = try XCTUnwrap(app.conversations.first { $0.id == id }?.pendingCard)
        let decision = try XCTUnwrap(message.workerDecision)
        let ok = await app.answerWorkerDecision(sessionID: id, messageID: message.id, decision: decision,
                                                optionID: "", customInput: "  Include dates  ")
        XCTAssertTrue(ok)
        let result = app.conversations.first { $0.id == id }?.messages.first?.workerDecision?.answer
        XCTAssertEqual(result?.option_label, "")
        XCTAssertEqual(result?.custom_input, "Include dates")
    }

    @MainActor func testOfflineWorkerDecisionPreview() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeWorkerDecisions: true)
        XCTAssertEqual(app.nodeDeletionProtection("preview-mac"), .busy)
        XCTAssertTrue(app.conversations.allSatisfy { $0.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).isEmpty },
                      "A worker waiting for the user is active but not executing")
        for (id, option, status) in [("preview-permission", "continue", "confirmed"), ("preview-decision", "cancel", "canceled")] {
            let session = try XCTUnwrap(app.conversations.first { $0.id == id })
            let message = try XCTUnwrap(session.pendingCard)
            let decision = try XCTUnwrap(message.workerDecision)
            if option == "cancel" { XCTAssertFalse(decision.options.contains(where: \.isCancellation)) }
            XCTAssertTrue(session.activeWorkers)
            let submitted = await app.answerWorkerDecision(sessionID: id, messageID: message.id, decision: decision, optionID: option, customInput: "Review notes")
            XCTAssertTrue(submitted)
            let resolved = try XCTUnwrap(app.conversations.first { $0.id == id })
            XCTAssertEqual(resolved.messages.first?.card_status, status)
            XCTAssertNil(resolved.pendingCard)
            XCTAssertFalse(resolved.needs_you)
            XCTAssertFalse(resolved.activeWorkers)
        }
        XCTAssertNil(app.nodeDeletionProtection("preview-mac"))
    }
    @MainActor func testAttachmentDraftLimitsAndSessionOnlySend() async throws {
        let app = AppState(preferences: Preferences(defaults: UserDefaults(suiteName: UUID().uuidString)!), store: MemoryStore())
        await app.startPreview()
        let member = try XCTUnwrap(app.workspace.secretary)
        let id = await app.newConversation(member.id)
        let session = try XCTUnwrap(id)
        let input = AppState.UploadInput(bytes: Data("text".utf8), filename: "test.txt", mime: "text/plain")
        await app.uploadAttachments(Array(repeating: input, count: 6), botID: member.id, sessionID: session)
        XCTAssertEqual(app.error as? SkiffError, .http(413, "ATTACHMENT_COUNT_EXCEEDED"))
        XCTAssertTrue(app.drafts(for: session).isEmpty)
        await app.uploadAttachments([.init(bytes: Data(count: 20 * 1024 * 1024 + 1), filename: "big.txt", mime: "text/plain")], botID: member.id, sessionID: session)
        XCTAssertEqual(app.error as? SkiffError, .http(413, "ATTACHMENT_TOO_LARGE"))
        await app.uploadAttachments(Array(repeating: .init(bytes: Data(count: 15 * 1024 * 1024), filename: "image.png", mime: "image/png"), count: 3), botID: member.id, sessionID: session)
        XCTAssertEqual(app.error as? SkiffError, .http(413, "CHAT_IMAGE_SIZE_EXCEEDED"))
        await app.uploadAttachments([input], botID: member.id, sessionID: session)
        let slot = try XCTUnwrap(app.drafts(for: session).first)
        let attachment = try XCTUnwrap(slot.attachment)
        let loaded = try await app.attachmentData(attachment); XCTAssertEqual(loaded, input.bytes)
        let c = try XCTUnwrap(app.conversations.first { $0.id == session })
        XCTAssertTrue(app.requiresDeleteConfirmation(c))
        await app.cancelAttachment(slot, sessionID: session)
        XCTAssertTrue(app.drafts(for: session).isEmpty)
        app.setDraftText("unsent", sessionID: session)
        XCTAssertTrue(app.requiresDeleteConfirmation(c))
        XCTAssertFalse(app.hasAttachments(c))
        await app.uploadAttachments([input], botID: member.id, sessionID: session)
        let sent = await app.send(bot: member, conversation: session, message: "", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        XCTAssertTrue(app.drafts(for: session).isEmpty)
        XCTAssertTrue(app.conversations.first { $0.id == session }?.messages.contains { $0.user && !($0.attachments ?? []).isEmpty } == true)
        await app.deleteConversation(c)
        XCTAssertFalse(app.conversations.contains { $0.id == session })
        XCTAssertNil(app.unsentMessages[session])
    }

    @MainActor func testRemoteAttachmentDraftPersistenceCancellationAndBoundError() async throws {
        let key = "skiff.attachment.draft." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let p = Preferences(defaults: defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: key)
        let file = Attachment(id: "file-1", filename: "draft.txt", mime_type: "text/plain", size_bytes: 4, kind: "file", content_url: "/api/v1/attachments/file-1/content")
        var uploaded = 0; var deleted: [String] = []; var bound = false; var sent = 0; var retried = false
        let inflight = expectation(description: "upload began")
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": key, "user_id": key]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/nodes": return (200, MockProtocol.json([["node_id": localID, "name": "Device", "online": true, "engines": [], "device_type": "ios"]]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let member: [String: Any] = ["id": HostExample.bot, "name": "Member", "persona": "", "model": "", "thinking": "", "default_node_id": NSNull(), "default_engine": ""]
                let attachments = try JSONSerialization.jsonObject(with: JSONEncoder().encode([file]))
                let messages: [[String: Any]] = bound ? [["id": "message", "role": "user", "content": "", "attachments": attachments, "status": retried ? "sent" : "failed", "error": retried ? "" : "model unavailable"]] : []
                var payload: [String: Any] = ["bots": [member], "sessions": [["id": "session", "bot_id": HostExample.bot, "title": "New", "messages": messages, "draft_attachments": uploaded > 0 && !bound ? attachments : []]], "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": [], "device_type": "ios"]]]
                for name in ["tasks", "skills", "workers", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/attachments":
                uploaded += 1
                if uploaded == 2 { inflight.fulfill(); Thread.sleep(forTimeInterval: 0.3) }
                var value = file
                if uploaded == 2 { value.id = "file-2"; value.content_url = "/api/v1/attachments/file-2/content" }
                return (201, try JSONEncoder().encode(value))
            case "/api/v1/attachments/file-2":
                deleted.append("file-2"); return (204, Data())
            case "/api/v1/bots/\(HostExample.bot)/chat":
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(fields["message"] as? String, "")
                XCTAssertEqual(fields["session_id"] as? String, "session")
                XCTAssertEqual(fields["attachment_ids"] as? [String], ["file-1"])
                sent += 1; bound = true
                return (503, MockProtocol.json(["error": "model unavailable", "session_id": "session", "message_id": "message"]))
            case "/api/v1/sessions/session/retry":
                XCTAssertEqual(request.httpMethod, "POST")
                XCTAssertEqual(try JSONSerialization.jsonObject(with: body(request)) as? [String: String], ["message_id": "message"])
                retried = true
                return (200, MockProtocol.json(["session_id": "session", "text": "Retried"]))
            case "/api/logout": return (200, Data())
            default: XCTFail("Unexpected request: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        var first: AppState? = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await first?.setSceneActive(false); await first?.restore()
        try await HostExample.connect(XCTUnwrap(first))
        let input = AppState.UploadInput(bytes: Data("test".utf8), filename: "draft.txt", mime: "text/plain")
        await first?.uploadAttachments([input], botID: HostExample.bot, sessionID: "session")
        first?.setDraftText("unfinished", sessionID: "session")
        await first?.setSceneActive(false) // Flush the coalesced edit before recreating the app.
        XCTAssertTrue(defaults.persistentDomain(forName: key)?.contains(where: { entry in
            entry.key.hasPrefix("chat.drafts.") && (entry.value as? [String: String])?["session"] == "unfinished"
        }) == true, "Drafts must persist in the injected suite, not standard defaults")
        XCTAssertEqual(first?.drafts(for: "session").first?.attachment, file)
        first = nil
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store, transport: MockProtocol.session())
        await app.setSceneActive(false); await app.restore()
        try await HostExample.connect(app)
        XCTAssertEqual(app.drafts(for: "session").first?.attachment, file)
        XCTAssertEqual(app.draftText(for: "session"), "unfinished")
        let uploadTask = Task { await app.uploadAttachments([input], botID: HostExample.bot, sessionID: "session") }
        await fulfillment(of: [inflight], timeout: 5)
        let pending = try XCTUnwrap(app.drafts(for: "session").first { $0.attachment == nil })
        await app.cancelAttachment(pending, sessionID: "session")
        await uploadTask.value
        XCTAssertEqual(deleted, ["file-2"])
        let member = try XCTUnwrap(app.workspace.bots.first)
        let result = await app.send(bot: member, conversation: "session", message: "", dispatch: false, agent: nil)
        XCTAssertTrue(result, "Persisted failed message consumes the composer")
        XCTAssertEqual(sent, 1)
        XCTAssertTrue(app.drafts(for: "session").isEmpty)
        XCTAssertEqual(app.draftText(for: "session"), "unfinished", "Sending just the attachment preserves the unsent text")
        XCTAssertTrue(app.conversations.first?.messages.first?.attachments?.contains(file) == true)
        XCTAssertEqual(app.conversations.first?.messages.first?.status, "failed")
        let retrySucceeded = await app.retryMessage(sessionID: "session", messageID: "message")
        XCTAssertTrue(retrySucceeded)
        XCTAssertEqual(app.conversations.first?.messages.first?.status, "sent")
        XCTAssertEqual(app.conversations.first?.messages.first?.id, "message")
        XCTAssertEqual(app.conversations.first?.messages.first?.attachments?.first?.id, file.id)
        XCTAssertEqual(uploaded, 2, "Retry must not upload attachments again")
        await app.signOut()
    }

    func testAttachmentMultipartAuthRefreshAndErrorCodes() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "old", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin, refreshToken: "refresh", clientID: gateway.clientID)
        let bytes = Data("file body".utf8)
        let attachment = Attachment(id: "attachment", filename: "Notes.txt", mime_type: "text/plain", size_bytes: Int64(bytes.count), kind: "file", content_url: "/api/v1/attachments/attachment/content")
        var refreshes = 0; var reads = 0
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/v1/attachments":
                XCTAssertTrue(request.value(forHTTPHeaderField: "Content-Type")?.hasPrefix("multipart/form-data; boundary=") == true)
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer old")
                let multipart = String(decoding: body(request), as: UTF8.self)
                for value in ["name=\"bot_id\"", "member", "name=\"session_id\"", "session", "name=\"client_upload_id\"", "filename=\"Notes.txt\"", "file body"] { XCTAssertTrue(multipart.contains(value)) }
                return (201, try JSONEncoder().encode(attachment))
            case "/api/v1/attachments/attachment/content":
                XCTAssertNil(request.url?.query)
                reads += 1
                if request.value(forHTTPHeaderField: "Authorization") == "Bearer old" { return (401, Data()) }
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fresh")
                return (200, bytes)
            case "/oauth2/token":
                refreshes += 1
                return (200, MockProtocol.json(["access_token": "fresh", "refresh_token": "rotated", "expires_in": 900]))
            case "/api/v1/attachments/attachment":
                XCTAssertEqual(request.httpMethod, "DELETE")
                return (204, Data())
            default: XCTFail("Unexpected request"); return (500, Data())
            }
        }
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let repo = Repository(auth: auth)
        let sent = try await repo.uploadAttachment(data: bytes, filename: attachment.filename, mime: attachment.mime_type, botID: "member", sessionID: "session", hostID: "desk")
        XCTAssertEqual(sent, attachment)
        let loaded = try await repo.attachmentBytes(attachment); XCTAssertEqual(loaded, bytes)
        XCTAssertEqual(reads, 2); XCTAssertEqual(refreshes, 1)
        var external = attachment; external.content_url = "https://example.test/attachment?token=bad"
        do { _ = try await repo.attachmentBytes(external); XCTFail("External content accepted") } catch SkiffError.invalidResponse {}
        try await repo.deleteAttachment(attachment.id)
        for code in ["CLOUD_STORAGE_QUOTA_EXCEEDED", "ATTACHMENT_TOO_LARGE", "CHAT_IMAGE_SIZE_EXCEEDED"] {
            MockProtocol.respond = { _ in (413, MockProtocol.json(["error": "quota", "code": code])) }
            do { _ = try await repo.uploadAttachment(data: bytes, filename: "x", mime: "text/plain", botID: "member", sessionID: "session", hostID: "desk"); XCTFail("413 accepted") }
            catch { XCTAssertEqual(error as? SkiffError, .http(413, code)) }
        }
    }

    func testReplyFailureBelongsToAssistant() throws {
        var sent = ChatMessage(id: "original", user: true, content: "Check")
        sent.status = "sent"; sent.turn_id = "attempt"
        var failure = ChatMessage(id: "failure", user: false, content: "Unavailable")
        failure.reply_to_message_id = sent.id; failure.status = "failed"
        XCTAssertFalse(sent.allowsRetry)
        XCTAssertTrue(failure.replyFailed && failure.allowsRetry)
        XCTAssertNil(failure.transcriptText)
        failure.error = "  "
        XCTAssertEqual(failure.failureReason, "Unavailable")
        failure.error = "Timed out"
        XCTAssertEqual(failure.failureReason, "Timed out")
        failure.content = ""
        XCTAssertNil(failure.transcriptText)
        XCTAssertEqual(failure.failureReason, "Timed out")
        sent.status = "failed"
        XCTAssertEqual(sent.transcriptText, "Check")
        sent.status = "sent"
        XCTAssertTrue([sent, failure].persistedTurn("attempt"))
        failure.retryable = false
        XCTAssertFalse(failure.allowsRetry)
    }

    func testStageOneSessionWireAndRecoveryGuards() throws {
        let draft: [String: Any] = ["id": "draft", "filename": "draft.txt", "size_bytes": 3, "mime_type": "text/plain", "kind": "file", "content_url": "/api/v1/attachments/draft/content", "deleting": true]
        let route: [String: Any] = ["status": "node_offline", "message": "Offline", "options": [["id": "cloud", "name": "Cloud", "online": true, "engines": ["codex"]]]]
        let raw: [String: Any] = ["id": "session", "bot_id": "member", "status": "running", "needs_you": true,
            "draft_attachments": [draft],
                                  "messages": [
                                    ["id": "old", "role": "assistant", "content": "Old route", "execution_route": route, "card_status": "expired"],
                                    ["id": "new", "role": "assistant", "content": "Confirm", "execution_route": route],
                ["id": "work", "role": "assistant", "content": "Task"],
                                    ["id": "fail", "role": "user", "content": "Retry", "status": "failed", "error": "Failure"]
                                  ]]
        var conversation = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(raw))
        XCTAssertEqual(conversation.pendingCard?.id, "new")
        XCTAssertEqual(conversation.messages[0].card_status, "expired")
        XCTAssertEqual(conversation.pendingCard?.execution_route?.options?.first?.id, "cloud")
        XCTAssertFalse(conversation.canReset)
        XCTAssertEqual(conversation.messages[3].error, "Failure")
        XCTAssertTrue(conversation.requiresDeleteConfirmation)
        XCTAssertTrue(conversation.draft_attachments?.first?.deleting == true)
        conversation.messages[1].card_status = "canceled"
        conversation.needs_you = false
        XCTAssertNil(conversation.pendingCard)
        XCTAssertTrue(conversation.canReset)
        conversation.messages[3].status = "sending"
        conversation.last_message_at = Conversation.now()
        XCTAssertFalse(conversation.canReset, "A fresh active reply cannot be reset")
        conversation.last_message_at = "2025-01-01T00:00:00Z"
        XCTAssertTrue(conversation.canReset, "A stale interrupted turn can be reset")
        conversation.updated_at = Conversation.now()
        XCTAssertFalse(conversation.canReset, "A fresh retry has an old message date but a new update date")
        conversation.messages[3].status = "sent"
        XCTAssertFalse(conversation.canReset, "Protect the short interval before the server marks a new user message as sending")
    }

    @MainActor func testUserMessageBody() throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        let board = app.copyPasteboard
        defer { UIPasteboard.remove(withName: board.name) }
        let file = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "reply", withExtension: "md"))
        let original = try "请逐项复核，标明需要补充的材料。🧭\n\n" + String(contentsOf: file, encoding: .utf8)
        let row = ChatMessage(user: true, content: original)
        XCTAssertEqual(original.unicodeScalars.count, 1020)
        XCTAssertTrue(app.copyText(try XCTUnwrap(row.transcriptText)))
        XCTAssertEqual(board.string, original)

        let text = String(repeating: "i", count: 405)
        for size in [DynamicTypeSize.large, .xxxLarge] {
            let body = UIHostingController(rootView: UserMessageBody(content: text)
                .environmentObject(app).environmentObject(app.preferences).dynamicTypeSize(size))
            let full = UIHostingController(rootView: MarkdownText(content: text)
                .environmentObject(app.preferences).font(.callout).dynamicTypeSize(size))
            let wide = CGSize(width: 580, height: 3000)
            let narrow = CGSize(width: 126, height: 3000)
            XCTAssertEqual(body.sizeThatFits(in: wide).height, full.sizeThatFits(in: wide).height, accuracy: 1)
            XCTAssertLessThan(body.sizeThatFits(in: narrow).height, full.sizeThatFits(in: narrow).height)
        }

        app.preferences.messageSize = 3
        func height(_ view: some View) -> CGFloat {
            UIHostingController(rootView: view.environmentObject(app).environmentObject(app.preferences)
                .dynamicTypeSize(.xxxLarge)).sizeThatFits(in: CGSize(width: 580, height: 1000)).height
        }
        let eight = Array(repeating: "走 Walk", count: 8).joined(separator: "\n")
        let nine = eight + "\n末行"
        XCTAssertEqual(height(UserMessageBody(content: eight)),
                       height(MarkdownText(content: eight, parsed: [.paragraph(eight)])), accuracy: 1)
        let folded = height(UserMessageBody(content: nine))
        XCTAssertLessThan(folded, height(MarkdownText(content: nine, parsed: [.paragraph(nine)])))
        XCTAssertEqual(height(UserMessageBody(content: eight, total: 2001)), folded, accuracy: 1)
    }

    @MainActor func testMessageBodyScale() {
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let source = "你好 PaiCo"
        let bounds = CGSize(width: 800, height: 200)
        func width(_ view: some View, _ type: DynamicTypeSize, _ sizeClass: UserInterfaceSizeClass) -> CGFloat {
            let host = UIHostingController(rootView: view.environmentObject(p)
                .dynamicTypeSize(type).environment(\.horizontalSizeClass, sizeClass).fixedSize())
            return host.sizeThatFits(in: bounds).width
        }
        for (index, points) in [CGFloat(15.3), 17, 19.55, 22.1].enumerated() {
            p.messageSize = index
            let expected = width(Text(source).font(.system(size: points)), .large, .compact)
            XCTAssertEqual(width(MarkdownText(content: source), .large, .compact), expected, accuracy: 0.5)
            XCTAssertEqual(width(MarkdownText(content: source, reply: true), .large, .regular), expected, accuracy: 0.5)
        }
        let traits = UITraitCollection(preferredContentSizeCategory: .extraExtraExtraLarge)
        let points = UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits).pointSize * 1.3
        let expected = width(Text(source).font(.system(size: points)), .xxxLarge, .compact)
        XCTAssertEqual(width(MarkdownText(content: source, reply: true), .xxxLarge, .compact), expected, accuracy: 0.5)
        XCTAssertEqual(width(MarkdownText(content: source), .xxxLarge, .compact), expected, accuracy: 0.5)
        p.messageSize = 1
        let standard = width(Text(source).font(.body), .xxxLarge, .regular)
        XCTAssertEqual(width(MarkdownText(content: source, reply: true), .xxxLarge, .regular), standard, accuracy: 0.5)
        XCTAssertEqual(width(MarkdownText(content: source), .xxxLarge, .compact), standard, accuracy: 0.5)
    }

    @MainActor func testMessageMarkdownScale() {
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let source = "向前走 Walk ahead"
        func width(_ view: some View) -> CGFloat {
            UIHostingController(rootView: view.environmentObject(p).dynamicTypeSize(.xxxLarge).fixedSize())
                .sizeThatFits(in: CGSize(width: 1000, height: 300)).width
        }
        let traits = UITraitCollection(preferredContentSizeCategory: .extraExtraExtraLarge)
        let system = UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits).pointSize
        for index in [1, 3] {
            p.messageSize = index
            let scale = system * (index == 1 ? 1 : 1.3) / 17
            for reply in [false, true] {
                let title = width(MarkdownText(content: "# " + source, reply: reply))
                XCTAssertGreaterThan(title, width(MarkdownText(content: source, reply: reply)))
                XCTAssertEqual(title, width(Text(source).font(.system(size: 20 * scale, weight: .semibold))), accuracy: 0.5)
                XCTAssertEqual(width(MarkdownText(content: "## " + source, reply: reply)),
                               width(Text(source).font(.system(size: 17 * scale, weight: .semibold))), accuracy: 0.5)
            }
            XCTAssertEqual(width(MarkdownText(content: "`value_1177`")),
                           width(Text("value_1177").font(.system(size: 12.5 * scale, design: .monospaced))), accuracy: 0.5)
        }
        XCTAssertEqual(width(MarkdownText(content: "# " + source, reading: true)),
                       width(Text(source).font(.system(size: 20, weight: .semibold))), accuracy: 0.5)
    }

    @MainActor func testCompactActionBounds() {
        let button = Button("I") {}.buttonStyle(SkiffPrimaryButtonStyle(compact: true))
        let size = UIHostingController(rootView: button.fixedSize()).sizeThatFits(in: CGSize(width: 320, height: 100))
        XCTAssertGreaterThanOrEqual(size.width, 44)
        XCTAssertGreaterThanOrEqual(size.height, 44)
    }

    @MainActor func testMarkdownReplyLayout() throws {
        let file = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "reply", withExtension: "md"))
        let blocks = NativeMarkdown.blocks(try String(contentsOf: file, encoding: .utf8))
        let list = try XCTUnwrap(blocks.firstIndex { if case .listItem = $0 { true } else { false } })
        guard case .listItem("•", _, 2) = blocks[list + 1] else { return XCTFail("Lost nested item") }
        XCTAssertEqual(blocks[list + 1].replyGap(after: blocks[list]), 4)
        let section = MarkdownBlock.heading(2, "标题")
        XCTAssertEqual(section.replyGap(after: nil), 0)
        XCTAssertEqual(section.replyGap(after: .paragraph("正文")), 18)
        XCTAssertEqual(MarkdownBlock.heading(3, "小节").replyGap(after: section), 7)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        let board = app.copyPasteboard
        defer { UIPasteboard.remove(withName: board.name) }
        guard let code = blocks.first(where: { if case .code = $0 { true } else { false } }),
              case .code(let value) = code else { return XCTFail("Missing code") }
        let parsed = NativeMarkdown.codeParts(value, reply: true)
        XCTAssertEqual(parsed.language, "bash")
        XCTAssertTrue(app.copyText(parsed.code))
        XCTAssertEqual(board.string, "for target in web desktop ios android; do\n  printf '%s\\n' \"$target\"\ndone")
        XCTAssertEqual(NativeMarkdown.codeParts("swift title=demo\n  line\n", reply: true).code, "  line\n")
        guard let table = blocks.first(where: { if case .table = $0 { true } else { false } }),
              case .table(let rows) = table else { return XCTFail("Missing table") }
        XCTAssertEqual(NativeMarkdown.numericColumns(rows), [1, 2])
        XCTAssertEqual(NativeMarkdown.numericColumns([
            ["空", "占比", "编号", "数值", "错误格式"],
            ["", "-1.5%", "2", "**+1,280.50**", "12,34"],
            [" ", "  ", "T-001", "`2`", "2"],
            ["", "+3.4％", "", "  0 ", ""]
        ]), [1, 3])
        XCTAssertTrue(app.copyText(NativeMarkdown.tableText(rows)))
        XCTAssertTrue(board.string?.hasSuffix("历史\t101\t100%\t返回阅读位置\t小陈") == true)
    }

    @MainActor func testMarkdownReplyCursorWidth() {
        let preferences = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        for size in [DynamicTypeSize.large, .xxxLarge] {
            for source in ["复核本次记录并更新报告", "末尾 `CODE_1020`"] {
                let end = UIHostingController(rootView: MarkdownText(content: source, reply: true).environmentObject(preferences).dynamicTypeSize(size))
                let live = UIHostingController(rootView: MarkdownText(content: source, reply: true, streaming: true).environmentObject(preferences).dynamicTypeSize(size))
                let full = end.sizeThatFits(in: CGSize(width: 1024, height: 999))
                for width in [full.width, 88] {
                    let limit = CGSize(width: width, height: 999)
                    XCTAssertEqual(live.sizeThatFits(in: limit), end.sizeThatFits(in: limit), "\(size) \(source) at \(width)pt")
                }
            }
        }
    }

    func testLongTableCopyIncludesFoldedRows() {
        let rows = [["编号", "判定"]] + (1...12).map { [String($0), "**通过**"] }
        let text = NativeMarkdown.tableText(rows)
        XCTAssertEqual(text.components(separatedBy: "\n").count, 13)
        XCTAssertTrue(text.hasPrefix("编号\t判定\n1\t通过"))
        XCTAssertTrue(text.hasSuffix("12\t通过"))
    }

    func testTaskMarkdownLink() throws {
        for title in ["T-031", "T-031 校对样张 ↗"] {
            let link = try XCTUnwrap(NativeMarkdown.inline("[\(title)](task:T-031)").runs.first?.link)
            XCTAssertEqual(NativeMarkdown.taskCode(link), "T-031")
        }
        let link = try XCTUnwrap(NativeMarkdown.inline("[任务](TaSk:t-0021)").runs.first?.link)
        XCTAssertEqual(NativeMarkdown.taskCode(link), "T-0021")
        XCTAssertFalse(NativeMarkdown.safeLink(link))
        for url in ["task:T-2#x", "task://host/T-021", "task:T-2?q", "task:T-１", "javascript:alert"] {
            XCTAssertNil(NativeMarkdown.inline("[任务](\(url))").runs.first?.link)
        }
        XCTAssertNil(NativeMarkdown.inline("`[任务](task:T-021)`").runs.first?.link)
    }

    func testMessageTaskHeight() {
        let short = messageTaskHeight(content: 220, available: 800)
        let long = messageTaskHeight(content: 8_000, available: 800)
        XCTAssertGreaterThan(short, 220)
        XCTAssertLessThan(short, long)
        XCTAssertLessThan(long, 800)
        XCTAssertGreaterThan(long, 400)
        XCTAssertLessThanOrEqual(messageTaskHeight(content: 8_000, available: 280), 280)
        XCTAssertGreaterThan(messageTaskHeight(content: 0, available: 640), 0)
    }

    func testStageOneMarkdownBlocksAndSafeLinks() throws {
        let source = "# Heading\n\n1. one\n- **two**\n\n| Name | Value |\n| --- | :---: |\n| a | b |\n\n```swift\nlet x = 1\n```"
        XCTAssertEqual(NativeMarkdown.blocks(source), [
            .heading(1, "Heading"), .listItem("1.", "one"), .listItem("•", "**two**"),
            .table([["Name", "Value"], ["a", "b"]]), .code("swift\nlet x = 1")
        ])
        let formatted = NativeMarkdown.inline("**bold** *italic* `code` [safe](https://example.test) [unsafe](file:///tmp/file)")
        XCTAssertEqual(String(formatted.characters), "bold italic code safe unsafe")
        XCTAssertEqual(formatted.runs.compactMap(\.link), [URL(string: "https://example.test")!])
        XCTAssertFalse(NativeMarkdown.safeLink(URL(string: "javascript:alert(1)")!))
        XCTAssertFalse(NativeMarkdown.safeLink(URL(string: "https://user:password@example.test")!))
        XCTAssertEqual(NativeMarkdown.blocks("<script>alert(1)</script>"), [.paragraph("<script>alert(1)</script>")])
    }

    func testStageOneProfileDirtyFields() {
        let original = Bot(id: "member", name: "Old", summary: "Old summary")
        var draft = original; draft.name = "Edited"
        var latest = original; latest.summary = "Cross-device summary"; latest.skill_ids = ["skill"]
        draft.absorbProfile(latest, baseline: original)
        XCTAssertEqual(draft.name, "Edited")
        XCTAssertEqual(draft.summary, "Cross-device summary")
        XCTAssertEqual(draft.profileChanges(from: latest) as? [String: String], ["name": "Edited"])
        XCTAssertEqual(draft.skill_ids, ["skill"])
        XCTAssertFalse(Skill(name: "internal-sample", builtin: true).isPersonal)
        XCTAssertTrue(Skill(name: "internal-sample").isPersonal)
    }

    func testConversationOrderAcrossTimeZonesAndPrecision() {
        var untitled = Conversation(id: "untitled", botID: "b")
        untitled.topic_status = "active"
        XCTAssertEqual(untitled.displayTitle(chinese: true), "新会话")
        XCTAssertEqual(untitled.displayTitle(chinese: false), "New conversation")
        let times = ["invalid", "2026-01-01T09:00:00+09:00", "2026-01-01T00:00:00.001Z", "2026-01-01T00:00:00Z",
                     "2026-01-01T00:00:00.000001Z", "2026-01-01T00:00:00.000002Z"]
        let rows = times.enumerated().map { index, time in
            var row = Conversation(id: String(index), botID: "b")
            row.last_message_at = time
            return row
        }
        XCTAssertEqual(Conversation.ordered(rows.reversed()).map(\.id), ["2", "5", "4", "1", "3", "0"])
    }

    func testStableOrderForOldHistoryWithEqualTimestamps() {
        let exact = c("b", days: 4, hour: 12)
        let sameTime = c("a", days: 4, hour: 12)
        let olderUnread = c("u", days: 1, unread: 1)
        XCTAssertEqual(Conversation.shortlist([exact, sameTime, olderUnread]).map(\.id), ["u", "a", "b"])
    }

    func testEllaDisplayAndAvatarFallbackPreserveCustomNames() {
        for name in ["艾拉", "小秘书", "Ella", "Secretary"] {
            let bot = Bot(name: name, kind: .secretary, avatar_file_id: "same-avatar")
            XCTAssertEqual(bot.displayName(chinese: true), "艾拉")
            XCTAssertEqual(bot.displayName(chinese: false), "Ella")
            XCTAssertEqual(bot.avatarFallbackName(chinese: true), "小秘书")
            XCTAssertEqual(bot.avatar_file_id, "same-avatar")
        }
        let renamed = Bot(name: "我的助手", kind: .secretary)
        XCTAssertEqual(renamed.displayName(chinese: false), renamed.name)
        let normal = Bot(name: "小秘书", kind: .member, role_type: "secretary")
        XCTAssertFalse(normal.protected)
        XCTAssertTrue(renamed.protected)
        XCTAssertEqual(normal.displayName(chinese: false), normal.name)
        let unknown = MockProtocol.json(["id": "b", "name": "Ella", "persona": "", "kind": "unknown"])
        XCTAssertThrowsError(try JSONDecoder().decode(Bot.self, from: unknown))
    }


    @MainActor func testRestoredDeviceChecksIDsWithManagedCloud() async throws {
        for present in [true, false] {
            let storage = SkiffStorage(mode: .isolatedFresh)
            let preferences = Preferences(defaults: storage.defaults)
            let store = MemoryStore()
            store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
            let app = AppState(preferences: preferences, gateway: try Gateway(Gateway.local), store: store,
                               transport: MockProtocol.session(), storage: storage)
            defer { app.resetWorkspace(); MockProtocol.respond = nil }
            app.session = try await app.auth.restore()
            let account = Account(subject: "fixture", user_id: "owner")
            let id = DeviceIdentity.id(installation: preferences.installationID, origin: Gateway.local, subject: account.subject)
            preferences.rememberRegisteredDevice(id)
            MockProtocol.respond = { request in
                XCTAssertEqual(request.httpMethod, "GET")
                XCTAssertEqual(request.url?.path, "/api/v1/nodes")
                let cloud: [String: Any] = ["node_id": "pc-cloud", "name": "Cloud", "device_type": "cloud",
                                            "online": true, "managed_models": true]
                return (200, MockProtocol.json(present ? [cloud, HostExample.phone(id)] : [cloud]))
            }
            try await app.registerDevice(account)
            XCTAssertEqual(app.localNodeID, id)
            XCTAssertEqual(app.deviceRemoved, !present)
        }
    }

    @MainActor func testInitialSnapshotRecoveryAndSessionBoundary() async throws {
        for failure in ["/api/me", "/api/v1/nodes/register-device", AppFixture.workspace, "switch"] {
            let storage = SkiffStorage(mode: .isolatedFresh)
            let store = MemoryStore()
            store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
            let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                               store: store, transport: MockProtocol.session(), notificationTransport: HostStream.session(), storage: storage)
            defer { app.resetWorkspace(); MockProtocol.respond = nil }
            let lock = NSLock()
            var offline = true, reads = 0, show = true
            MockProtocol.respond = { request in
                lock.lock(); defer { lock.unlock() }
                let path = request.url!.path
                if offline && path == (failure == "switch" ? "/api/me" : failure) { return (503, Data()) }
                switch path {
                case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":"owner"]))
                case "/api/v1/nodes/register-device": return (200, Data())
                case "/api/v1/transfers": return (200, MockProtocol.json([]))
                case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams":[]]))
                case AppFixture.workspace, AppFixture.workspace + "/delta":
                    reads += 1
                    var page = HostExample.first
                    page["show_onboarding_guide"] = show
                    return (200, MockProtocol.json(page))
                default: XCTFail(path); return (404, Data())
                }
            }
            await app.restore()
            XCTAssertEqual(app.authScreenState, failure == "/api/me" || failure == "switch" ? .loading : .signedIn)
            XCTAssertNil(app.workspace.account)
            XCTAssertNil(app.newRecord)
            if failure == "switch" {
                let retry = try XCTUnwrap(app.authRefreshTask)
                app.resetWorkspace()
                XCTAssertTrue(retry.isCancelled)
                XCTAssertNil(app.authRefreshTask)
                app.session = .init(token: "other", email: "other@example.test", expiresAt: .distantFuture, origin: Gateway.local)
                await retry.value
                XCTAssertNil(app.workspace.account)
                XCTAssertEqual(lock.withLock { reads }, 0)
                continue
            }
            lock.withLock { offline = false }
            if failure == "/api/me" {
                app.busy = true
                try await Task.sleep(for: .milliseconds(1200))
                XCTAssertNil(app.workspace.account)
                app.busy = false
            }
            if failure == "/api/v1/nodes/register-device" {
                await app.networkAvailabilityChanged(false)
                await app.networkAvailabilityChanged(true)
            }
            for _ in 0..<160 where app.workspace.account == nil || !app.notificationReady || app.syncTask != nil {
                try await Task.sleep(for: .milliseconds(25))
            }
            XCTAssertEqual(app.workspace.account?.user_id, "owner", failure)
            XCTAssertEqual(app.hosts?.guide, .visible)
            let before = lock.withLock { reads }
            if failure == AppFixture.workspace {
                try await Task.sleep(for: .milliseconds(2200))
                XCTAssertEqual(lock.withLock { reads }, before)
            }
            lock.withLock { show = false }
            HostStream.send("id: 7\nevent: profile.updated\ndata: {\"event_id\":\"7\",\"type\":\"profile.updated\",\"user_id\":\"owner\",\"resource_type\":\"profile\",\"resource_id\":\"owner\",\"occurred_at\":\"2026-12-22T03:00:00Z\",\"payload\":{}}\n\n")
            for _ in 0..<80 where app.hosts?.guide != .closed || app.syncTask != nil {
                try await Task.sleep(for: .milliseconds(25))
            }
            XCTAssertEqual(app.hosts?.guide, .closed)
            XCTAssertEqual(lock.withLock { reads }, before + 1)
            XCTAssertNil(app.syncTask)
        }
    }

    @MainActor func testForegroundAndNetworkRecoveryRestartStreamAndSnapshotWithinOneSecond() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture-token", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: preferences.installationID, origin: Gateway.local, subject: "fixture")
        let lock = NSLock()
        var streams = 0, snapshots = 0, online = false
        MockProtocol.respond = { request in
            lock.lock(); defer { lock.unlock() }
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                snapshots += 1
                var payload: [String: Any] = ["nodes": [["node_id": localID, "name": "Local", "online": online, "engines": []]]]
                for name in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[name] = [] }
                return (200, HostExample.workspace(payload))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/notifications/stream": streams += 1; return (503, Data())
            default: return (500, Data())
            }
        }
        let app = AppState(preferences: preferences, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store,
                           transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        try await Task.sleep(for: .milliseconds(1800))
        func expectImmediateRecovery(_ recover: () async -> Void) async throws {
            let before = lock.withLock { (streams, snapshots) }
            let revision = app.recoveryRevision
            await recover()
            XCTAssertGreaterThan(app.recoveryRevision, revision)
            let deadline = Date.now.addingTimeInterval(1)
            while Date.now < deadline {
                if lock.withLock({ streams > before.0 && snapshots > before.1 }),
                   app.workspace.nodes.first?.online == true { break }
                try await Task.sleep(for: .milliseconds(25))
            }
            XCTAssertTrue(lock.withLock { streams > before.0 && snapshots > before.1 })
            XCTAssertTrue(app.workspace.nodes.first?.online == true)
            XCTAssertLessThan(Date.now, deadline)
        }
        lock.withLock { online = true }
        try await expectImmediateRecovery { await app.setSceneActive(true) }
        await app.networkAvailabilityChanged(false)
        try await expectImmediateRecovery { await app.networkAvailabilityChanged(true) }
        await app.setSceneActive(false)
    }

    @MainActor func testStageOnePreviewWorkerClosure() async throws {
        let key = "skiff.audit.preview." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let app = AppState(preferences: Preferences(defaults: defaults), store: MemoryStore())
        await app.startPreview()
        let secretary = try XCTUnwrap(app.workspace.secretary)
        let createdSession = await app.newConversation(secretary.id)
        let session = try XCTUnwrap(createdSession)
        let routed = await app.send(bot: secretary, conversation: session, message: "Demo task", dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
        XCTAssertTrue(routed)
        let pending = try XCTUnwrap(app.conversations.first { $0.id == session }?.pendingCard)
        let canceled = await app.confirmExecution(sessionID: session, confirm: false, messageID: pending.id)
        XCTAssertTrue(canceled)
        XCTAssertEqual(app.conversations.first { $0.id == session }?.messages.first { $0.id == pending.id }?.card_status, "canceled")
        let routedAgain = await app.send(bot: secretary, conversation: session, message: "Demo task", dispatch: true, agent: .init(node: "preview-mac", engine: "codex"))
        XCTAssertTrue(routedAgain)
        let before = try XCTUnwrap(app.conversations.first { $0.id == session }).messages.count
        let confirmed = await app.confirmExecution(sessionID: session, nodeID: "preview-mac")
        XCTAssertTrue(confirmed)
        XCTAssertTrue(app.conversations.first { $0.id == session }?.activeWorkers == true)
        try await Task.sleep(for: .seconds(3))
        let finished = try XCTUnwrap(app.conversations.first { $0.id == session })
        XCTAssertEqual(finished.status, "idle")
        XCTAssertEqual(finished.messages.count, before + 1)
        let card = try XCTUnwrap(finished.messages.last)
        XCTAssertEqual(card.role, "assistant")
        XCTAssertEqual(card.task_card?.status, "done")
        XCTAssertEqual(app.workspace.workers.first { $0.id == card.task_card?.id }?.status, "succeeded")
        XCTAssertEqual(card.content, "")
    }
}

final class PlatformChatDefaultsTests: XCTestCase {
    func testChatEngineJSONRoundTrip() throws {
        let decoder = JSONDecoder()
        let chat = try decoder.decode(Conversation.self, from: MockProtocol.json(["id": "chat", "bot_id": "bot", "chat_engine": "agy"]))
        XCTAssertEqual(chat.chatEngine, "agy")
        let encoded = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(chat)) as? [String: Any])
        XCTAssertEqual(encoded["chat_engine"] as? String, "agy")
        XCTAssertNil(encoded["chatEngine"])
        let empty = try decoder.decode(Conversation.self, from: MockProtocol.json(["id": "chat", "bot_id": "bot", "chat_engine": NSNull()]))
        XCTAssertNil(empty.chatEngine)
        let legacy = try decoder.decode(Conversation.self, from: MockProtocol.json(["id": "chat", "bot_id": "bot", "last_message_preview": "hello"]))
        XCTAssertNil(legacy.chatEngine)
        XCTAssertTrue(legacy.hasHistory)
    }

    func testHistoricalSwitchIsStoredButNotRendered() throws {
        var chat = Conversation(botID: "bot")
        let prior = ChatMessage(id: "prior", user: true, content: "hello")
        var historical = ChatMessage(id: "old-switch", user: false, content: "Historical switch")
        historical.role = "system"
        historical.engine_switch = .init(from_engine: "codex", to_engine: "agy", to_model: "legacy")
        var system = ChatMessage(id: "system", user: false, content: "Other system message")
        system.role = "system"
        chat.messages = [prior, historical, system]
        let decoded = try JSONDecoder().decode(Conversation.self, from: JSONEncoder().encode(chat))
        XCTAssertEqual(decoded.messages, [prior, historical, system])
        XCTAssertEqual(decoded.messagesWithLiveReply(nil), [prior, system])
    }

    @MainActor func testPreviewPlatformDefaultAndWorkerAreIndependent() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.secretary)
        let selected = await app.setDefaultWorker(nodeID: "preview-mac", engine: "agy")
        XCTAssertTrue(selected)
        let first = await app.newConversation(bot.id)
        XCTAssertNil(app.chatConversation(first)?.chatEngine, "A draft does not assign the platform's engine")
        let id = try XCTUnwrap(first)
        let sent = await app.send(bot: bot, conversation: id, message: "Hello", dispatch: false, agent: nil)
        XCTAssertTrue(sent)
        XCTAssertEqual(app.chatConversation(first)?.chatEngine, "codex")
        XCTAssertEqual(app.workspace.nodes.first { $0.id == "preview-mac" }?.default_worker_engine, "agy")
    }

    @MainActor func testClosedSessionErrorPreservesWireCodeWithDescription() async throws {
        let client = HTTPClient(gateway: try Gateway(Gateway.local), transport: MockProtocol.session())
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        defer { MockProtocol.respond = nil }
        for payload in [["error": "SESSION_CLOSED", "error_description": "closed"], ["code": "SESSION_CLOSED", "error": "closed"]] {
            MockProtocol.respond = { _ in (409, MockProtocol.json(payload)) }
            do {
                _ = try await client.request("/api/v1/bots/bot/chat", method: "POST")
                XCTFail("Expected the closed-session business error")
            } catch {
                XCTAssertEqual(error as? SkiffError, .http(409, "SESSION_CLOSED"))
                prefs.language = .zh
                XCTAssertEqual(prefs.message(error), "当前会话已关闭，请新建或选择其他会话。")
                prefs.language = .en
                XCTAssertEqual(prefs.message(error), "This chat is closed. Start a new chat or select another.")
            }
        }
    }

    @MainActor func testChatConflictPrefersCodeAndIgnoresUntrustedDescriptions() async throws {
        let client = HTTPClient(gateway: try Gateway(Gateway.local), transport: MockProtocol.session())
        defer { MockProtocol.respond = nil }
        for (payload, expected) in [
            (["code": "SESSION_CLOSED", "error": "SESSION_ENGINE_UNAVAILABLE"], "SESSION_CLOSED"),
            (["code": "PAI_HOST_OFFLINE", "error": "SESSION_CLOSED"], "PAI_HOST_OFFLINE"),
            (["code": "VERSION_CONFLICT", "error": "PAI_HOST_OFFLINE"], "VERSION_CONFLICT"),
            (["code": "", "error": "SESSION_CLOSED"], "SESSION_CLOSED"),
            (["error": "PAI_HOST_OFFLINE", "error_description": "SESSION_CLOSED"], "PAI_HOST_OFFLINE"),
            (["error": "private detail", "error_description": "SESSION_CLOSED"], ""),
            (["error": "SESSION_CLOSED: private detail"], "")
        ] {
            MockProtocol.respond = { _ in (409, MockProtocol.json(payload)) }
            do {
                _ = try await client.request("/api/v1/bots/bot/chat", method: "POST")
                XCTFail("Expected conflict")
            } catch {
                XCTAssertEqual(error as? SkiffError, .http(409, expected))
            }
        }
    }

    @MainActor func testUnavailablePlatformServerResponsePreservesDraft() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults); prefs.language = .zh
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let bot = Bot(id: HostExample.bot, name: "Bot")
        var chat = Conversation(id: "chat", botID: bot.id); chat.chatEngine = "agy"
        chat.messages = [.init(user: false, content: "Previous message")]
        let lock = NSLock()
        var requests = 0

        let detail = "该会话的 Agy 智能体已停用，请新建会话。"
        func raw<T: Encodable>(_ value: T) throws -> Any { try JSONSerialization.jsonObject(with: JSONEncoder().encode(value)) }
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device", "/api/logout", "/api/v1/sessions/chat/read": return (200, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/chat-resources":
                lock.withLock { requests += 1 }
                return (200, MockProtocol.json(["accounts": []]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                var snapshot: [String: Any] = ["nodes": try raw([Node(node_id: localID, name: "Local", online: true, engines: [])]), "bots": try raw([bot]), "sessions": try raw([chat])]
                for key in ["tasks", "skills", "workers", "connectors"] { snapshot[key] = [] }
                return (200, HostExample.workspace(snapshot))
            case "/api/v1/sessions/chat/messages": return (200, MockProtocol.json(["items": try raw(chat.messages)]))
            case "/api/v1/bots/\(HostExample.bot)/chat": return (409, MockProtocol.json(["code": "SESSION_ENGINE_UNAVAILABLE", "error": detail]))
            default: XCTFail("Unexpected request: \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        await app.activateConversation(chat.id)
        app.setDraftText("Keep this draft", sessionID: chat.id)
        let sent = await app.send(bot: bot, conversation: chat.id, message: "Keep this draft", dispatch: false, agent: nil)
        XCTAssertFalse(sent)
        XCTAssertFalse(app.busy)
        XCTAssertEqual(app.conversations.first?.status, "idle")
        XCTAssertEqual(app.conversations.first?.chatEngine, "agy")
        XCTAssertEqual(app.conversations.first?.messages, chat.messages)
        XCTAssertEqual(app.draftText(for: chat.id), "Keep this draft")
        XCTAssertEqual(app.error as? SkiffError, .sessionEngineUnavailable(detail))
        XCTAssertEqual(prefs.message(try XCTUnwrap(app.error)), "当前设备的对话智能体暂不可用，请稍后重试。")
        prefs.language = .en
        XCTAssertEqual(prefs.message(try XCTUnwrap(app.error)), "The chat agent on this device is unavailable. Try again later.")
        XCTAssertEqual(lock.withLock { requests }, 0)
        await app.signOut()
    }
}

final class NodeQuotaTests: XCTestCase {
    private func managedNode() throws -> Node {
        let desktop = try XCTUnwrap(Workspace.preview(chinese: false).nodes.first { $0.id == "preview-mac" })
        var agy = try XCTUnwrap(desktop.externalAgent("agy"))
        agy.quota?.scope = "shared"
        return Node(node_id: "cloud", name: "Studio", online: true, engines: ["codex", "agy"], device_type: "cloud",
                    owned: true, agents: [try XCTUnwrap(desktop.externalAgent("codex")), agy], default_worker_engine: "codex",
                    agent_probes: desktop.agent_probes?.filter { ["codex", "agy"].contains($0.engine) })
    }

    @MainActor func testCloudPreviewPreferencesAndSharedGroups() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), storage: storage)
        await app.startPreview()
        app.workspace.nodes.append(try managedNode())
        let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "cloud" })
        XCTAssertEqual(node.visibleAgents.map(\.engine), ["codex", "agy"])
        let agy = try XCTUnwrap(node.visibleAgents.first { $0.engine == "agy" })
        XCTAssertTrue(agy.ready)
        XCTAssertEqual(agy.quota?.scope, "shared")
        let groups = RemainingQuotaGroup.grouped(agy.remainingQuotaWindows())
        XCTAssertEqual(groups.map(\.title), ["Gemini Models", "Claude and GPT models"])
        XCTAssertEqual(groups.map { $0.windows.map(\.label) }, [["7d", "5h"], ["7d", "5h"]])
        XCTAssertEqual(groups.flatMap { $0.windows.map(\.percentage) }, ["89%", "96%", "100%", "100%"])
        XCTAssertEqual(node.probe("agy")?.catalog.models.map(\.id), ["agy-standard", "agy-reasoning"])
        try await exerciseCloudPreferences(app)
    }

    @MainActor func testCloudPreferencesRemoteWireContract() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let localID = DeviceIdentity.id(installation: p.installationID, origin: Gateway.local, subject: "fixture")
        var cloud = try managedNode()
        for engine in ["gemini", "claude", "zcode", "copilot", "cursor", "kimi"] {
            cloud.engines.append(engine)
            cloud.agents?.append(.init(id: "cloud-" + engine, engine: engine, name: AgentProbe.label(engine), ready: true))
            cloud.agent_probes?.append(.preview(engine, found: true, available: true))
        }
        cloud.agents?.append(.init(id: "hidden", engine: "custom", name: "Hidden", enabled: false))
        defer { MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            switch request.url?.path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "owner"]))
            case "/api/logout", "/api/v1/nodes/register-device": return (200, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/nodes/managed-1":
                XCTAssertEqual(request.httpMethod, "DELETE")
                return (409, MockProtocol.json(["code": "CLOUD_NODE_PROTECTED"]))
            case AppFixture.workspace:
                let local = Node(node_id: localID, name: "Local", online: true, engines: [])
                var payload: [String: Any] = ["nodes": try JSONSerialization.jsonObject(with: JSONEncoder().encode([cloud, local]))]
                for key in ["bots", "tasks", "skills", "workers", "sessions", "connectors"] { payload[key] = [] }
                return (200, HostExample.workspace(payload))
            default: XCTFail("Unexpected request: \(request.httpMethod ?? "") \(request.url?.path ?? "")"); return (500, Data())
            }
        }
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: store,
                           transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        let node = try XCTUnwrap(app.workspace.nodes.first { $0.id == "cloud" })
        XCTAssertEqual(node.visibleAgents.map(\.engine), ["codex", "agy", "gemini", "claude", "zcode", "copilot", "cursor", "kimi"])
        XCTAssertEqual(node.defaultWorkerCandidates.map(\.engine), node.visibleAgents.map(\.engine))
        for agent in node.visibleAgents {
            XCTAssertNotNil(node.probe(agent.engine)?.catalog.effectiveDefault)
        }
        try await exerciseCloudPreferences(app)
        do { try await DeviceAPI(repository: app.repository).delete(nodeID: "managed-1"); XCTFail("Protected node deleted") }
        catch { XCTAssertEqual(error as? SkiffError, .nodeDeletionProtected(.cloud)) }
        await app.signOut()
    }

    @MainActor private func exerciseCloudPreferences(_ app: AppState) async throws {
        func cloud() throws -> Node { try XCTUnwrap(app.workspace.nodes.first { $0.id == "cloud" }) }
        let original = try cloud()
        XCTAssertEqual(app.nodeDeletionProtection(original.id), .cloud)
        XCTAssertEqual(original.default_worker_engine, "codex")
        let agent = try XCTUnwrap(original.registeredAgents.first { $0.engine == "agy" })
        let selected = await app.setDefaultWorker(nodeID: "cloud", engine: "agy")
        XCTAssertFalse(selected)
        let saved = await app.saveAgent(nodeID: "cloud", agent: agent)
        XCTAssertFalse(saved)
        let probed = await app.probeAgents(nodeID: "cloud")
        XCTAssertFalse(probed)
        let managed = await app.manageCLI(nodeID: "cloud", engine: "codex", action: "install")
        XCTAssertFalse(managed)
        await app.checkClientUpdate(original)
        XCTAssertEqual(app.workspace.nodesByName(app.preferences).first?.id, "cloud")
        XCTAssertFalse(original.isUploadComputer)
        XCTAssertFalse(original.canUpdateClient)
        let deleted = await app.deleteAgent(nodeID: "cloud", agent: agent)
        XCTAssertFalse(deleted)
        let disabled = await app.setAgentEnabled(nodeID: "cloud", engine: "agy", enabled: false)
        XCTAssertFalse(disabled)
        let enabled = await app.setAgentEnabled(nodeID: "cloud", engine: "codex", enabled: true)
        XCTAssertFalse(enabled)
        let created = await app.saveAgent(nodeID: "cloud", agent: .init(id: "new", engine: "codex"))
        XCTAssertFalse(created)
        XCTAssertEqual(try cloud().registeredAgents.map(\.id), original.registeredAgents.map(\.id))
        let cleared = await app.setDefaultWorker(nodeID: "cloud", engine: nil)
        XCTAssertFalse(cleared)
        XCTAssertEqual(try cloud().default_worker_engine, original.default_worker_engine)
    }
}

final class LiveGatewayTests: XCTestCase {
    private func liveAddress(_ scenario: String) throws -> String {
        // The local Identity service no longer auto-registers unknown emails.
        // Each run uses fresh, explicitly pre-provisioned fixture accounts.
        let prefix = try XCTUnwrap(ProcessInfo.processInfo.environment["SKIFF_LIVE_PREFIX"],
                                   "Pre-register the three fixture addresses and set TEST_RUNNER_SKIFF_LIVE_PREFIX (see the iOS README).")
        return "ios-" + scenario + "-" + prefix + "@example.test"
    }
    @MainActor func testLocalGatewayDeviceCapabilities() async throws {
        guard ProcessInfo.processInfo.environment["SKIFF_LIVE"] == "1" else {
            throw XCTSkip("Set TEST_RUNNER_SKIFF_LIVE=1 for the local gateway integration test.")
        }
        let address = try liveAddress("devices")
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = KeychainStore(service: "app.skiff.device-tests." + UUID().uuidString)
        defer { try? store.clear() }
        let key = "skiff.devices.live." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults)
        let loginApp = AppState(preferences: preferences, gateway: gateway, store: store)
        let code = try await requestMailboxCode(for: address) {
            await loginApp.sendCode(address)
            if let error = loginApp.error { throw error }
        }
        await loginApp.login(identifier: address, code: code)
        XCTAssertNil(loginApp.error)
        let session = try XCTUnwrap(loginApp.session)
        XCTAssertFalse(loginApp.localNodeID.isEmpty)
        XCTAssertTrue(loginApp.workspace.nodes.contains { $0.id == loginApp.localNodeID && $0.canTransfer })
        let app = AppState(preferences: Preferences(defaults: defaults), gateway: gateway, store: store)
        await app.restore()
        await loginApp.setSceneActive(false)
        try await waitFor { app.transfers.connected }
        XCTAssertNil(app.error)
        let nodeID = app.localNodeID
        XCTAssertEqual(nodeID, loginApp.localNodeID)
        let userID = try XCTUnwrap(app.workspace.account?.user_id)
        let mobile = try XCTUnwrap(app.workspace.nodes.first { $0.id == nodeID })
        XCTAssertTrue(mobile.online); XCTAssertTrue(mobile.canTransfer)
        XCTAssertEqual(mobile.type, "ios")
        XCTAssertFalse(mobile.canTerminal); XCTAssertFalse(mobile.canDesktop)
        XCTAssertEqual(mobile.supports_agents, false)
        await app.refresh()
        XCTAssertEqual(app.localNodeID, nodeID)
        try await waitFor { app.transfers.connected }
        XCTAssertNotNil(session.refreshToken)
        XCTAssertEqual(session.clientID, gateway.clientID)
        let generation = try XCTUnwrap(app.transfers.connectionID)
        let rotated = try await app.repository.auth.validSession(rejectedToken: session.token)
        XCTAssertNotEqual(rotated.token, session.token)
        XCTAssertNotEqual(rotated.refreshToken, session.refreshToken)
        XCTAssertEqual(try store.read(), rotated)
        try await DeviceAPI(repository: app.repository).renew(nodeID: nodeID, connectionID: generation)
        XCTAssertEqual(app.transfers.connectionID, generation)
        // A real WebSocket node owned by this temporary account, using a deterministic echo/RFB
        // fixture only (no shell, runner, external machine, or Docker changes).
        let fixtureID = "ios-qa-fixture"
        let transport = HTTPClient(gateway: gateway).transport
        defer { transport.invalidateAndCancel() }
        var request = URLRequest(url: URL(string: "ws://127.0.0.1:28130/ws/node")!)
        request.setValue("Bearer " + session.token, forHTTPHeaderField: "Authorization")
        let fixture = transport.webSocketTask(with: request)
        fixture.resume()
        defer { fixture.cancel(with: .normalClosure, reason: nil) }
        let deadline = Task {
            try? await Task.sleep(for: .seconds(90))
            if !Task.isCancelled { transport.invalidateAndCancel() }
        }
        defer { deadline.cancel() }
        try await sendJSON(fixture, [
            "type": "register", "user_id": userID, "node_id": fixtureID, "name": "iOS QA desktop", "engines": ["codex"], "detected_engines": ["codex"],
            "agent_probes": [["engine": "codex", "found": true, "runnable": true]],
            "capabilities": ["device_type": "desktop", "supports_agents": true, "supports_terminal": true,
                             "supports_remote_desktop": true, "supports_file_transfer": false, "mcp_capabilities": []]
        ])
        _ = try await nextJSON(fixture, type: "registered")
        try await waitFor { app.workspace.nodes.contains { $0.id == fixtureID } }
        let desktop = try XCTUnwrap(app.workspace.nodes.first { $0.id == fixtureID })
        XCTAssertTrue(desktop.canTerminal); XCTAssertTrue(desktop.canDesktop)
        XCTAssertTrue(desktop.registeredAgents.isEmpty, "No registration is synthesized for an external-only device")
        let apiAgent = NodeAgent(engine: "codex", name: "QA external")
        let deniedAdd = await app.saveAgent(nodeID: fixtureID, agent: apiAgent)
        XCTAssertFalse(deniedAdd, "Mobile cannot add agents")
        // Simulate desktop registering an actually detected adapter.
        let registered: NodeAgent = try await app.repository.write("/api/v1/nodes/" + fixtureID + "/agents", "POST", apiAgent.fields)
        try await waitFor { app.workspace.nodes.first { $0.id == fixtureID }?.registeredAgents.contains { $0.id == registered.id } == true }
        let defaultSet = await app.setDefaultWorker(nodeID: fixtureID, engine: "codex")
        XCTAssertTrue(defaultSet)
        // Same local account, deliberately offline disposable desktop.
        let offlineID = "ios-qa-offline"
        try await app.repository.change("/api/v1/nodes/register-device", "POST", [
            "node_id": offlineID, "name": "Offline QA", "device_type": "desktop", "supports_agents": true
        ])
        await app.refresh()
        let secretary = try XCTUnwrap(app.workspace.secretary)
        let created = await app.newConversation(secretary.id)
        let conversationID = try XCTUnwrap(created)
        let dispatched = await app.send(bot: secretary, conversation: conversationID, message: "Fixture task; no command is executed", dispatch: true, agent: .init(node: offlineID, engine: ""))
        XCTAssertTrue(dispatched)
        let oldCard = try XCTUnwrap(app.conversations.first { $0.id == conversationID }?.pendingCard)
        XCTAssertEqual(oldCard.execution_route?.status, "node_offline")
        XCTAssertTrue(oldCard.execution_route?.options?.contains { $0.id == fixtureID } == true)
        let rejected = await app.confirmExecution(sessionID: conversationID, nodeID: offlineID)
        XCTAssertFalse(rejected)
        let fresh = try XCTUnwrap(app.conversations.first { $0.id == conversationID }?.pendingCard)
        XCTAssertNotEqual(fresh.id, oldCard.id)
        XCTAssertTrue(fresh.execution_route?.options?.contains { $0.id == fixtureID } == true)
        let confirmed = await app.confirmExecution(sessionID: conversationID, nodeID: fixtureID, messageID: fresh.id)
        XCTAssertTrue(confirmed, String(describing: app.error))
        let dispatchFrame = try await nextJSON(fixture, type: "dispatch")
        let job = try XCTUnwrap(dispatchFrame["job"] as? [String: Any])
        let workerID = try XCTUnwrap(job["worker_id"] as? String)
        XCTAssertEqual(job["task"] as? String, "Fixture task; no command is executed")
        let active = try XCTUnwrap(app.conversations.first { $0.id == conversationID })
        XCTAssertTrue(active.activeWorkers)
        XCTAssertEqual(active.status, "running")
        XCTAssertTrue(active.messages.contains { $0.task_card?.id == workerID })
        XCTAssertFalse(app.canResetConversation(active))
        await app.deleteConversation(active)
        XCTAssertEqual(app.error as? SkiffError, .http(409, "ACTIVE_WORKERS_EXIST"))
        try await sendJSON(fixture, ["type": "worker_running", "worker_id": workerID])
        try await waitFor { app.workspace.workers.first { $0.id == workerID }?.status == "running" }
        try await sendJSON(fixture, ["type": "worker_result", "worker_id": workerID, "status": "succeeded", "log": "Fixture finished successfully"])
        try await waitFor {
            app.conversations.first { $0.id == conversationID }?.status == "idle" &&
                app.workspace.workers.contains { $0.id == workerID && $0.status == "succeeded" }
        }
        let doneSession = try XCTUnwrap(app.conversations.first { $0.id == conversationID })
        await app.deleteConversation(doneSession)
        XCTAssertFalse(app.conversations.contains { $0.id == conversationID })
        var draft = registered
        draft.model = "qa/model"; draft.thinking = "high"
        let editedAgent = await app.saveAgent(nodeID: fixtureID, agent: draft)
        XCTAssertTrue(editedAgent)
        XCTAssertEqual(app.workspace.nodes.first { $0.id == fixtureID }?.registeredAgents.first { $0.id == registered.id }?.model, "qa/model")
        let removedAgent = await app.deleteAgent(nodeID: fixtureID, agent: registered)
        XCTAssertTrue(removedAgent)
        XCTAssertFalse(app.workspace.nodes.first { $0.id == fixtureID }?.registeredAgents.contains { $0.id == registered.id } == true)
        let ticketURL = try await app.sessionURL(node: desktop, kind: "terminal")
        let terminal = transport.webSocketTask(with: ticketURL)
        terminal.resume()
        defer { terminal.cancel(with: .normalClosure, reason: nil) }
        let opened = try await nextJSON(fixture, type: "terminal_open")
        let sid = try XCTUnwrap(opened["session_id"] as? String)
        try await terminal.send(TerminalFrame.resize.message())
        let resize = try await nextJSON(fixture, type: "terminal_resize")
        XCTAssertEqual(resize["rows"] as? Int, 24)
        try await terminal.send(TerminalFrame.input("fixture-你好\r").message())
        let input = try await nextJSON(fixture, type: "terminal_input")
        XCTAssertEqual(input["data"] as? String, Data("fixture-你好\r".utf8).base64EncodedString())
        try await sendJSON(fixture, ["type": "terminal_output", "session_id": sid, "data": input["data"]!])
        let output = try TerminalFrame.decode(await terminal.receive())
        XCTAssertEqual(output.output, Data("fixture-你好\r".utf8))
        try await terminal.send(TerminalFrame.input("\u{3}").message())
        let interrupt = try await nextJSON(fixture, type: "terminal_input")
        XCTAssertEqual(interrupt["data"] as? String, Data([3]).base64EncodedString())
        try await terminal.send(TerminalFrame(type: "terminal_close").message())
        _ = try await nextJSON(fixture, type: "terminal_close")
        let reused = transport.webSocketTask(with: ticketURL)
        reused.resume()
        defer { reused.cancel(with: .normalClosure, reason: nil) }
        do { _ = try await reused.receive(); XCTFail("Single-use ticket was accepted again") } catch {}

        // Exercise the actual bundled WKWebView/noVNC client against the real gateway.
        let desktopSession = DesktopSession()
        let host = UIHostingController(rootView: DesktopWebView(state: app, node: desktop, controller: desktopSession))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = host
        window.makeKeyAndVisible()
        defer { desktopSession.disconnect(); window.isHidden = true }
        let desktopOpen = try await nextJSON(fixture, type: "desktop_open")
        let desktopID = try XCTUnwrap(desktopOpen["session_id"] as? String)
        func rfb(_ data: Data) async throws {
            try await sendJSON(fixture, ["type": "desktop_output", "session_id": desktopID, "data": data.base64EncodedString()])
        }
        func receiveRFB() async throws -> Data {
            let frame = try await nextJSON(fixture, type: "desktop_input")
            return try XCTUnwrap(Data(base64Encoded: try XCTUnwrap(frame["data"] as? String)))
        }
        let version = Data("RFB 003.008\n".utf8)
        try await rfb(version)
        let clientVersion = try await receiveRFB()
        XCTAssertEqual(clientVersion, version)
        try await rfb(Data([1, 1]))
        let security = try await receiveRFB()
        XCTAssertEqual(security, Data([1]))
        try await rfb(Data(repeating: 0, count: 4))
        let shared = try await receiveRFB()
        XCTAssertEqual(shared, Data([1]))
        let name = Data("Skiff QA RFB".utf8)
        // 160x100, 32-bit little-endian true color, 8-bit RGB, name length.
        let initMessage = Data([0, 160, 0, 100, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255,
                                16, 8, 0, 0, 0, 0, 0, 0, 0, UInt8(name.count)]) + name
        try await rfb(initMessage)
        try await waitFor { desktopSession.connected || desktopSession.finished }
        XCTAssertTrue(desktopSession.connected)
        // Wait for the first framebuffer request, then transfer a real raw rectangle.
        while true {
            let message = try await receiveRFB()
            if message.first == 3 { break }
        }
        let header = Data([0, 0, 0, 1, 0, 0, 0, 0, 0, 160, 0, 100, 0, 0, 0, 0])
        let pixels = Data((0..<(160 * 100)).flatMap { _ in [UInt8(64), 128, 32, 0] })
        try await rfb(header + pixels)
        let webView = try XCTUnwrap(desktopSession.webView)
        var pixel: [Int] = []
        for _ in 0..<30 {
            let value = try await webView.evaluateJavaScript("Array.from(document.querySelector('canvas').getContext('2d').getImageData(0,0,1,1).data)")
            pixel = (value as? [NSNumber])?.map(\.intValue) ?? []
            if pixel == [64, 128, 32, 255] { break }
            try await Task.sleep(for: .milliseconds(100))
        }
        XCTAssertEqual(pixel, [64, 128, 32, 255])
        _ = try await webView.evaluateJavaScript("""
            (() => {
                const c = document.querySelector('canvas'), r = c.getBoundingClientRect();
                c.dispatchEvent(new MouseEvent('mousedown',{clientX:r.left+10,clientY:r.top+10,buttons:1,bubbles:true}));
                c.dispatchEvent(new MouseEvent('mouseup',{clientX:r.left+10,clientY:r.top+10,buttons:0,bubbles:true}));
            })()
            """)
        var pointerDown = false, pointerUp = false
        while !pointerUp {
            let message = try await receiveRFB()
            if message.count >= 6, message[0] == 5 {
                if message[1] & 1 == 1 { pointerDown = true }
                else if pointerDown { pointerUp = true }
            }
        }
        XCTAssertTrue(pointerDown); XCTAssertTrue(pointerUp)
        desktopSession.disconnect()
        print("Live gateway: iOS login/restore registration, native node WebSocket, one-shot terminal ticket and actual noVNC framebuffer/pointer passed.")
        await app.signOut()
    }

    @MainActor private func waitFor(_ predicate: () -> Bool) async throws {
        for _ in 0..<150 {
            if predicate() { return }
            try await Task.sleep(for: .milliseconds(100))
        }
        throw SkiffError.invalidResponse
    }

    @MainActor func testLocalGatewayNotificationsRegisterDeleteReregisterAndReceive() async throws {
        guard ProcessInfo.processInfo.environment["SKIFF_LIVE"] == "1" else {
            throw XCTSkip("Set TEST_RUNNER_SKIFF_LIVE=1 for the local gateway integration test.")
        }
        let address = try liveAddress("sse")
        let key = "skiff.notifications.live." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults)
        let app = AppState(preferences: preferences, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: MemoryStore())
        let code = try await requestMailboxCode(for: address) {
            await app.sendCode(address)
            if let error = app.error { throw error }
        }
        await app.login(identifier: address, code: code)
        XCTAssertNil(app.error)
        let session = try XCTUnwrap(app.session)
        let account = try XCTUnwrap(app.workspace.account)
        let ownID = app.localNodeID
        let disk = TransferDisk(scope: ownID)
        defer {
            app.transfers.reset()
            try? FileManager.default.removeItem(at: disk.root)
        }

        // Independent client with the same authenticated account (reusing the
        // test token avoids the Identity OTP rate limit). Register-device is
        // the exact endpoint invoked by each explicit device sign-in.
        let otherStore = MemoryStore()
        otherStore.session = session
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let otherAuth = AuthService(gateway: gateway, store: otherStore)
        _ = try await otherAuth.restore()
        let other = Repository(auth: otherAuth)
        let api = DeviceAPI(repository: other)
        let peerID = "ios-peer-" + UUID().uuidString.lowercased()
        var events: [WorkspaceEvent] = []
        var probeReady = false
        let probe = Task {
            await NotificationStream(gateway: gateway, transport: nil).run(token: session.token, userID: account.user_id, expiresAt: session.expiresAt) { signal in
                switch signal {
                case .ready: probeReady = true
                case .changed(let event): events.append(event)
                default: break
                }
            }
        }
        defer { probe.cancel() }
        try await waitFor { app.notificationReady && probeReady }
        let browserTransport = HTTPClient(gateway: gateway).transport
        defer { browserTransport.invalidateAndCancel() }
        var browserRequest = NotificationStream(gateway: gateway, transport: nil).request(token: session.token, lastEventID: nil)
        browserRequest.setValue(UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased(), forHTTPHeaderField: "X-Skiff-Browser-Id")
        browserRequest.setValue("Chrome / iOS QA", forHTTPHeaderField: "X-Skiff-Browser-Name")
        let (browserBytes, browserResponse) = try await browserTransport.bytes(for: browserRequest)
        XCTAssertEqual((browserResponse as? HTTPURLResponse)?.statusCode, 200)
        try await waitFor { app.workspace.visibleNodes.contains { $0.isBrowser } }
        let browser = try XCTUnwrap(app.workspace.visibleNodes.first { $0.isBrowser })
        XCTAssertEqual(browser.ephemeral, true)
        XCTAssertFalse(browser.canTransfer)
        XCTAssertFalse(app.workspace.listedDevices.contains { $0.id == browser.id })
        XCTAssertEqual(app.nodeDeletionProtection(browser.id), .browser)
        browserBytes.task.cancel()
        try await waitFor { !app.workspace.visibleNodes.contains { $0.id == browser.id } }

        XCTAssertFalse(app.workspace.nodes.contains { $0.id == peerID })
        try await api.register(id: peerID, name: "Other iOS")
        try await waitFor {
            events.contains { $0.type == "node.registered" && $0.resource_id == peerID } &&
            app.workspace.nodes.contains { $0.id == peerID }
        }
        let first = try XCTUnwrap(app.workspace.nodes.first { $0.id == peerID })
        let created = try XCTUnwrap(first.created_at)
        XCTAssertNil(app.nodeDeletionProtection(peerID))
        let deleted = await app.deleteNode(first)
        XCTAssertTrue(deleted, String(describing: app.error))
        try await waitFor {
            events.contains { $0.type == "node.deleted" && $0.resource_id == peerID } &&
            !app.workspace.nodes.contains { $0.id == peerID }
        }
        try await api.register(id: peerID, name: "Other iOS after sign-in")
        try await waitFor {
            events.filter { $0.type == "node.registered" && $0.resource_id == peerID }.count == 2 &&
            app.workspace.nodes.contains { $0.id == peerID }
        }
        let second = try XCTUnwrap(app.workspace.nodes.first { $0.id == peerID })
        XCTAssertNotEqual(try XCTUnwrap(second.created_at), created)
        XCTAssertEqual(second.name, "Other iOS after sign-in")
        // A deletion from the independent client must also invalidate AppState,
        // without calling refresh/pollDevices on the observing app.
        try await api.delete(nodeID: peerID)
        try await waitFor { !app.workspace.nodes.contains { $0.id == peerID } }
        try await api.register(id: peerID, name: "Other iOS restored")
        try await waitFor { app.workspace.nodes.contains { $0.id == peerID } }

        let task = try await other.createTask(title: "SSE proof")
        try await waitFor { app.workspace.tasks.contains { $0.id == task.id } }
        XCTAssertNil(app.nodeDeletionProtection(peerID))
        let edited = try await other.updateTask(task.id, title: "Changed", version: task.version)
        try await waitFor { app.workspace.tasks.first { $0.id == task.id }?.title == "Changed" }
        _ = try await other.completeTask(task.id, version: edited.task.version)
        try await waitFor { !app.workspace.tasks.contains { $0.id == task.id } }

        let secretary = try XCTUnwrap(app.workspace.secretary)
        let updated: Bot = try await other.write(Repository.base + "/bots/" + secretary.id, "PATCH", ["name": "SSE secretary"])
        try await waitFor { app.workspace.bots.contains { $0.id == updated.id && $0.name == updated.name } }
        let conversation: Conversation = try await other.write(Repository.base + "/bots/" + secretary.id + "/sessions", "POST", ["title": "Realtime"])
        try await waitFor { app.conversations.contains { $0.id == conversation.id } }
        let uploadID = UUID().uuidString
        let item = try await other.uploadAttachment(data: Data("notification attachment".utf8), filename: "event.txt", mime: "text/plain", botID: secretary.id, sessionID: conversation.id, hostID: try XCTUnwrap(secretary.host_node_id), clientUploadID: uploadID)
        let duplicate = try await other.uploadAttachment(data: Data("notification attachment".utf8), filename: "event.txt", mime: "text/plain", botID: secretary.id, sessionID: conversation.id, hostID: try XCTUnwrap(secretary.host_node_id), clientUploadID: uploadID)
        XCTAssertEqual(duplicate.id, item.id)
        try await waitFor {
            events.contains { $0.type == "attachment.updated" && $0.resource_id == item.id } &&
                app.drafts(for: conversation.id).contains { $0.attachment?.id == item.id }
        }
        try await other.deleteAttachment(item.id)
        try await waitFor { events.filter { $0.type == "attachment.updated" && $0.resource_id == item.id }.count >= 2 && app.drafts(for: conversation.id).isEmpty }
        let decision: WorkspaceTask = try await other.write(Repository.base + "/tasks", "POST", ["title": "SSE decision"])
        try await other.change(Repository.base + "/tasks/" + decision.id, "PATCH", ["status": "needs-you"])
        try await waitFor {
            events.contains { $0.type == "message.created" } &&
                app.conversations.contains { c in c.needs_you && c.messages.contains { $0.decisionTaskID == decision.id } }
        }

        try await other.change(Repository.base + "/sessions/" + conversation.id, "DELETE")
        try await waitFor { !app.conversations.contains { $0.id == conversation.id } }

        // Second native device on the same account. The file travels through
        // real WebRTC, while only offer/answer/ICE/status travel via the gateway.
        let sender = DeviceTransferController(defaults: defaults)
        sender.configure(api: api, nodeID: peerID, preview: false)
        sender.startConnection(userID: account.user_id, name: "Other iOS restored")
        defer { sender.reset() }
        try await waitFor { sender.connected && app.transfers.connected }
        let senderEvents = Task {
            await NotificationStream(gateway: gateway, transport: nil).run(token: session.token, userID: account.user_id, expiresAt: session.expiresAt) { signal in
                switch signal {
                case .ready: await sender.refresh()
                case .changed(let event):
                    if event.type == "transfer.signal" { await sender.signalAvailable(event.resource_id) }
                    if event.type == "transfer.updated" { await sender.refresh() }
                default: break
                }
            }
        }
        defer { senderEvents.cancel() }
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("p2p-" + UUID().uuidString + ".txt")
        let saved = disk.archive.appendingPathComponent(file.lastPathComponent)
        defer { try? FileManager.default.removeItem(at: file); try? FileManager.default.removeItem(at: saved) }
        let bytes = Data((0..<300_257).map { UInt8(truncatingIfNeeded: $0) })
        try bytes.write(to: file)
        sender.send(file, target: ownID)
        try await waitFor { sender.toast != nil }
        XCTAssertEqual(sender.toast?.success, true)
        XCTAssertEqual(app.transfers.toast?.success, true)
        XCTAssertEqual(try Data(contentsOf: saved), bytes)
        XCTAssertTrue(sender.records.isEmpty)
        XCTAssertTrue(app.transfers.records.isEmpty)
        XCTAssertTrue(events.contains { $0.type == "transfer.updated" && $0.payload.target_node_id == ownID })
        sender.stopConnection()

        // When an online mobile node is deleted, a foreground / manual
        // refresh must not resurrect it using its old sign-in.
        try await api.delete(nodeID: ownID)
        try await waitFor { !app.workspace.nodes.contains { $0.id == ownID } }
        await app.refresh()
        XCTAssertFalse(app.workspace.nodes.contains { $0.id == ownID })
        await app.setSceneActive(false)
        XCTAssertFalse(app.notificationReady)
        let restoredStore = MemoryStore()
        restoredStore.session = session
        let restored = AppState(preferences: Preferences(defaults: defaults), gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID), store: restoredStore)
        await restored.restore()
        XCTAssertFalse(restored.workspace.nodes.contains { $0.id == ownID }, "Restoring the previous token must not revive a deleted device")
        await restored.setSceneActive(false)
        // Changes missed while suspended must be visible after foregrounding.
        try await api.delete(nodeID: peerID)
        await app.setSceneActive(true)
        try await waitFor { app.notificationReady && !app.workspace.nodes.contains { $0.id == peerID } }
        await app.signOut()
        XCTAssertFalse(app.signedIn)
        XCTAssertFalse(app.notificationReady)
        print("Live gateway: SSE register/delete/re-register timestamps, task/Bot/session invalidation, native P2P auto-receipt and foreground resync passed.")
    }
    private func sendJSON(_ socket: URLSessionWebSocketTask, _ fields: [String: Any]) async throws {
        let bytes = try JSONSerialization.data(withJSONObject: fields)
        try await socket.send(.string(String(decoding: bytes, as: UTF8.self)))
    }
    private func nextJSON(_ socket: URLSessionWebSocketTask, type: String) async throws -> [String: Any] {
        while true {
            guard case .string(let text) = try await socket.receive(),
                  let fields = try JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any]
            else { throw SkiffError.invalidResponse }
            if fields["type"] as? String == type { return fields }
        }
    }

    @MainActor func testLocalGatewayOIDCAndBusinessResources() async throws {
        guard ProcessInfo.processInfo.environment["SKIFF_LIVE"] == "1" else {
            throw XCTSkip("Set TEST_RUNNER_SKIFF_LIVE=1 for the local gateway integration test.")
        }
        // Only a new isolated local QA account. Never print OTP or bearer; no Docker operations.
        let address = try liveAddress("qa")
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = KeychainStore(service: "app.skiff.live-tests." + UUID().uuidString)
        defer { try? store.clear() }
        let auth = AuthService(gateway: gateway, store: store)
        let code = try await requestMailboxCode(for: address) { try await auth.sendCode(address) }
        guard case .signedIn(let verified) = try await auth.login(identifier: address, code: code) else { return XCTFail("Existing login asked for an invitation") }
        XCTAssertTrue(verified.valid)
        let restored = try await auth.restore()
        XCTAssertEqual(restored, verified)
        let repo = Repository(auth: auth)
        let initial = try await repo.load()
        let account = try XCTUnwrap(initial.account)
        XCTAssertFalse(account.user_id.isEmpty)
        let base = Repository.base
        let secretary = try XCTUnwrap(initial.secretary)
        XCTAssertTrue(secretary.protected)
        let avatars: [AvatarAsset] = try await repo.get(base + "/bot-avatars")
        XCTAssertEqual(avatars.count, 27)
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let fileID = try XCTUnwrap(secretary.avatar_file_id), filename = try XCTUnwrap(secretary.avatar_filename)
        let firstCache = BotAvatarCache(directory: root)
        let probe = AvatarFetchProbe()
        async let first = firstCache.data(filename: filename) { try await probe.fetch(repo, fileID: fileID, filename: filename) }
        async let concurrent = firstCache.data(filename: filename) { try await probe.fetch(repo, fileID: fileID, filename: filename) }
        let (data, same) = try await (first, concurrent)
        XCTAssertEqual(data, same)
        let firstRequests = await probe.requests
        XCTAssertEqual(firstRequests, 1, "Concurrent requests must share one ticket/download pair")
        XCTAssertNotNil(UIImage(data: data))
        let diskCache = BotAvatarCache(directory: root)
        let cached = try await diskCache.data(filename: filename) { try await probe.fetch(repo, fileID: fileID, filename: filename) }
        XCTAssertEqual(data, cached)
        let cachedRequests = await probe.requests
        XCTAssertEqual(cachedRequests, firstRequests, "Same filename disk hit must issue zero extra ticket/download requests")
        let nextAvatar = try XCTUnwrap(avatars.first { $0.filename != filename })
        let changed: Bot = try await repo.write(base + "/bots/" + secretary.id, "PATCH", ["avatar": nextAvatar.id])
        XCTAssertEqual(changed.avatar_filename, nextAvatar.filename)
        let replaced = try await diskCache.data(filename: nextAvatar.filename) { try await probe.fetch(repo, fileID: nextAvatar.file_id, filename: nextAvatar.filename) }
        let changedRequests = await probe.requests
        XCTAssertEqual(changedRequests, firstRequests + 1, "A new filename must trigger a single new ticket/download pair")
        XCTAssertNotEqual(data, replaced)
        XCTAssertTrue(FileManager.default.fileExists(atPath: root.appendingPathComponent(nextAvatar.filename).path))
        let key = "skiff.live." + UUID().uuidString
        let defaults = UserDefaults(suiteName: key)!
        defer { defaults.removePersistentDomain(forName: key) }
        let preferences = Preferences(defaults: defaults)
        let app = AppState(preferences: preferences, gateway: gateway, store: store)
        await app.restore()
        XCTAssertTrue(app.signedIn)
        XCTAssertNotNil(app.workspace.account)
        try await captureSignedInProfile(app)
        let member: Bot = try await repo.write(base + "/bots", "POST", ["description": "Review release notes and QA reports"])
        await app.refresh()
        let sessionID = try XCTUnwrap(app.newChat(member.id))
        XCTAssertFalse(member.protected)
        XCTAssertEqual(app.newChatDraft(for: sessionID)?.botID, member.id)
        XCTAssertFalse(app.conversations.contains { $0.id == sessionID })
        for kind in ConnectorKind.allCases {
            var connector = ConnectorDraft(kind)
            connector.name = "iOS " + kind.rawValue
            connector.enabled = kind == .webhook
            connector.account = "qa-" + member.id
            connector.secret = "fixture-credential"
            connector.senders = "alice,bob"
            let created = try await app.saveMemberConnector(member.id, draft: connector, baseline: nil)
            XCTAssertEqual(created.connector.bot_id, member.id)
            try await app.loadConnectors(member.id)
            let row = try XCTUnwrap(app.memberConnectors(member.id).first { $0.id == created.connector.id })
            if kind == .webhook {
                XCTAssertNotNil(created.secret)
                try await app.testMemberConnector(row)
                XCTAssertEqual(app.memberConnectors(member.id).first { $0.id == row.id }?.last_test_ok, true)
                let rotation = try await app.rotateConnectorSecret(row, proposed: "provider-test-secret")
                XCTAssertEqual(rotation.secret, "provider-test-secret")
                XCTAssertEqual(rotation.connector.config.inbound_url, row.config.inbound_url)
            } else {
                XCTAssertEqual(row.config.allowed_senders, ["alice", "bob"])
                var update = ConnectorDraft(kind, source: row)
                update.name += " edited"
                let edited = try await app.saveMemberConnector(member.id, draft: update, baseline: row)
                XCTAssertTrue(ConnectorDraft(kind, source: edited.connector).hasSecret)
            }
            try await app.deleteMemberConnector(row)
            XCTAssertFalse(app.memberConnectors(member.id).contains { $0.id == row.id })
        }
        try await repo.change(base + "/bots/" + member.id, "PATCH", ["summary": "Cross-device updated summary"])
        var renamed = member; renamed.name = "QA reviewer"
        let saved = await app.saveBotProfile(renamed, baseline: member); XCTAssertTrue(saved, String(describing: app.error))
        XCTAssertEqual(app.workspace.bots.first { $0.id == member.id }?.summary, "Cross-device updated summary")
        XCTAssertTrue(app.workspace.skills.allSatisfy(\.isPersonal))
        XCTAssertTrue((app.workspace.botDetails[secretary.id]?.skills ?? []).isSubset(of: Set(app.workspace.skills.map(\.id))))
        // A newly opened member has only a local draft. Use it before
        // exercising the server's real-session state endpoint.
        await app.uploadAttachments([.init(bytes: Data("state fixture".utf8), filename: "state.txt", mime: "text/plain")], botID: member.id, sessionID: sessionID)
        let stateFixture = try XCTUnwrap(app.drafts(for: sessionID).first)
        try await repo.change(base + "/sessions/" + sessionID + "/state", "PATCH", ["status": "running", "needs_you": true, "has_unread": true])
        await app.refresh()
        let stuck = try XCTUnwrap(app.conversations.first { $0.id == sessionID })
        XCTAssertTrue(app.canResetConversation(stuck))
        XCTAssertTrue(app.canClearAttention(stuck))
        await app.markConversationRead(sessionID)
        let reset = await app.resetConversationState(sessionID, status: "idle", needsYou: false)
        XCTAssertTrue(reset)
        XCTAssertFalse(app.conversations.first { $0.id == sessionID }?.unread ?? true)
        let decision: WorkspaceTask = try await repo.write(base + "/tasks", "POST", ["title": "Native decision", "description": "Confirm QA"])
        try await repo.change(base + "/tasks/" + decision.id, "PATCH", ["status": "needs-you"])
        await app.refresh()
        let decisionSession = try XCTUnwrap(app.conversations.first { $0.messages.contains { $0.decisionTaskID == decision.id } })
        XCTAssertTrue(decisionSession.needs_you)
        let done = await app.answerTask(try XCTUnwrap(decisionSession.pendingCard), decision: "Confirmed", cancel: false); XCTAssertTrue(done)
        XCTAssertFalse(app.conversations.first { $0.id == decisionSession.id }?.needs_you ?? true)

        let skill: Skill = try await repo.write(base + "/skills", "POST", ["name": "iOS QA", "content": "# QA\nVerify local API contract"])
        await app.refresh()
        let mounted = await app.setBotSkill(botID: member.id, skillID: skill.id, mounted: true); XCTAssertTrue(mounted)
        let loaded = try await repo.load()
        XCTAssertTrue(loaded.references(to: skill.id).contains { $0.id == member.id })
        let unmounted = await app.setBotSkill(botID: member.id, skillID: skill.id, mounted: false)
        XCTAssertTrue(unmounted)
        XCTAssertFalse(app.workspace.references(to: skill.id).contains { $0.id == member.id })
        XCTAssertEqual(app.workspace.bots.first { $0.id == member.id }?.summary, "Cross-device updated summary")
        try await repo.change(base + "/skills/" + skill.id + "?confirm=true", "DELETE")

        // Actual scoped multipart, authenticated bytes, cancel, and cascade.
        await app.cancelAttachment(stateFixture, sessionID: sessionID)
        let bytes = UIGraphicsImageRenderer(size: CGSize(width: 12, height: 12)).image { context in UIColor.red.setFill(); context.fill(CGRect(x: 0, y: 0, width: 12, height: 12)) }.pngData()!
        let input = AppState.UploadInput(bytes: bytes, filename: "sample.png", mime: "image/png")
        await app.uploadAttachments([input], botID: member.id, sessionID: sessionID)
        let slot = try XCTUnwrap(app.drafts(for: sessionID).first)
        let uploaded = try XCTUnwrap(slot.attachment)
        XCTAssertTrue(uploaded.isImage)
        let fetched = try await app.attachmentData(uploaded); XCTAssertEqual(fetched, bytes)
        await app.cancelAttachment(slot, sessionID: sessionID)
        XCTAssertTrue(app.drafts(for: sessionID).isEmpty)
        await app.uploadAttachments([input], botID: member.id, sessionID: sessionID)
        let draft = try XCTUnwrap(app.drafts(for: sessionID).first?.attachment)
        let sent = await app.send(bot: member, conversation: sessionID, message: "", dispatch: false, agent: nil)
        XCTAssertTrue(sent, String(describing: app.error))
        XCTAssertTrue(app.drafts(for: sessionID).isEmpty)
        let history: ItemsPage<ChatMessage> = try await repo.get(base + "/sessions/" + sessionID + "/messages")
        XCTAssertTrue(history.items.contains { $0.user && $0.content.isEmpty && $0.attachments?.contains { $0.id == draft.id } == true })
        let original = try XCTUnwrap(history.items.last { $0.user && $0.attachments?.contains { $0.id == draft.id } == true })
        let idempotentReply: ChatResponse = try await repo.write(base + "/sessions/" + sessionID + "/retry", "POST", ["message_id": original.id])
        XCTAssertEqual(idempotentReply.session_id, sessionID)
        let replayedHistory: ItemsPage<ChatMessage> = try await repo.get(base + "/sessions/" + sessionID + "/messages")
        XCTAssertEqual(replayedHistory.items.filter { $0.id == original.id }.count, 1)
        XCTAssertEqual(replayedHistory.draft_attachments ?? [], [])
        let conversation = try XCTUnwrap(app.conversations.first { $0.id == sessionID })
        XCTAssertTrue(app.requiresDeleteConfirmation(conversation))
        await app.deleteConversation(conversation)
        XCTAssertTrue(app.drafts(for: sessionID).isEmpty)
        do { _ = try await repo.attachmentBytes(draft); XCTFail("Deleted attachment still readable") } catch SkiffError.http(404, _) {}
        let nextSession = await app.newConversation(member.id)
        let final = try await repo.load()
        XCTAssertTrue(final.bots.contains { $0.id == member.id })
        XCTAssertFalse(final.sessions.contains { $0.id == nextSession })
        let removed = await app.deleteBot(member); XCTAssertTrue(removed)
        try await auth.clear()
        XCTAssertNil(try store.read())
    }
    @MainActor private func captureSignedInProfile(_ app: AppState) async throws {
        let preferences = app.preferences
        let languageBefore = preferences.language
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previousWindow = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer {
            preferences.language = languageBefore
            window.isHidden = true
            previousWindow?.makeKeyAndVisible()
        }
        for language in [Language.zh, .en] {
            preferences.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                let root = Workbench()
                    .sheet(isPresented: .constant(true)) { NavigationStack { ProfileView(secondaryNavigation: false) } }
                    .environmentObject(preferences).environmentObject(app)
                    .environment(\.locale, preferences.locale)
                let host = UIHostingController(rootView: root)
                window.rootViewController = host
                window.makeKeyAndVisible()
                // Wait for the native modal presentation (including its first-use animation).
                try await Task.sleep(for: .milliseconds(1600))
                host.view.layoutIfNeeded()
                let presented = try XCTUnwrap(host.presentedViewController)
                for _ in 0..<10 {
                    if presented.transitionCoordinator == nil { break }
                    try await Task.sleep(for: .milliseconds(100))
                }
                presented.view.layoutIfNeeded()
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                }
                let attachment = XCTAttachment(image: image)
                attachment.name = "Signed-in profile \(language.rawValue)-\(style == .dark ? "Dark" : "Light")"
                attachment.lifetime = .keepAlways
                add(attachment)
                host.dismiss(animated: false)
            }
        }
    }
    /// Shared local Identity enforces verification-code cooldowns, especially
    /// when several platform suites run together. Respect 429 by waiting,
    /// rather than silently awaiting a message that was never sent.
    private func requestMailboxCode(for email: String, send: () async throws -> Void) async throws -> String {
        for delay in [0, 60, 120] {
            if delay > 0 { try await Task.sleep(for: .seconds(delay)) }
            do {
                try await send()
                return try await mailboxCode(for: email)
            } catch SkiffError.http(429, _) {
                print("Local Identity rate limited verification; respecting cooldown.")
            }
        }
        throw SkiffError.http(429, "Local Identity verification-code cooldown did not expire")
    }
    private func mailboxCode(for email: String) async throws -> String {
        struct MailList: Decodable {
            struct Message: Decodable {
                struct Recipient: Decodable { var Address: String }
                var ID: String; var To: [Recipient]
            }
            var messages: [Message]?
        }
        struct Mail: Decodable { var Text: String; var HTML: String }
        let base = "http://127.0.0.1:28135/api/v1"
        let client = URLSession(configuration: .ephemeral)
        for _ in 0..<75 {
            let (data, _) = try await client.data(from: URL(string: base + "/messages")!)
            let list = try JSONDecoder().decode(MailList.self, from: data)
            if let match = list.messages?.first(where: { $0.To.contains { $0.Address.lowercased() == email } }) {
                let (body, _) = try await client.data(from: URL(string: base + "/message/" + match.ID)!)
                let mail = try JSONDecoder().decode(Mail.self, from: body)
                let text = mail.Text + " " + mail.HTML
                if let range = text.range(of: #"(?<![0-9])[0-9]{6}(?![0-9])"#, options: .regularExpression) {
                    return String(text[range])
                }
            }
            try await Task.sleep(for: .milliseconds(300))
        }
        throw SkiffError.invalidResponse
    }
}

extension XCTestCase {
    @MainActor func captureJellyPhoto(_ initial: String) async throws -> String {
        let shot = expectation(description: "WebKit frozen portrait")
        var token: String?
        let editor = JellyAvatarEditor(avatar: initial, chinese: false, ella: false, save: {
            token = $0
            shot.fulfill()
            return true
        }, cancel: { XCTFail("Unexpected cancel") }, fallback: { XCTFail("Renderer failed") })
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        let bridge = editor.makeCoordinator()
        config.userContentController.add(bridge, name: "ella")
        config.userContentController.addUserScript(WKUserScript(source: """
            const originalOpen = window.ellaOpen;
            window.ellaOpen = async (...args) => {
                await originalOpen(...args);
                document.getElementById('capture').click();
                document.getElementById('save').click();
            };
            """, injectionTime: .atDocumentEnd, forMainFrameOnly: true))
        let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 390, height: 760), configuration: config)
        view.navigationDelegate = bridge
        defer { JellyAvatarEditor.dismantleUIView(view, coordinator: bridge) }
        let url = try XCTUnwrap(Bundle.main.url(forResource: "editor", withExtension: "html"))
        view.loadHTMLString(try String(contentsOf: url, encoding: .utf8), baseURL: nil)
        await fulfillment(of: [shot], timeout: 15)
        return try XCTUnwrap(token)
    }

    func streamEvent(_ kind: String, _ seq: Int, delta: String? = nil, text: String? = nil, turn: String = "turn", status: String? = nil, bot: String = "b") throws -> WorkspaceEvent {
        var payload: [String: Any] = ["session_id": "s", "bot_id": bot, "turn_id": turn, "seq": seq]
        if let delta { payload["delta"] = delta }
        if let text { payload["text"] = text }
        if let status { payload["status"] = status }
        return try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": String(seq + 1), "type": "chat.stream." + kind, "user_id": "account", "resource_type": "session",
            "resource_id": "s", "occurred_at": Conversation.now(), "payload": payload
        ]))
    }
}

final class WorkspaceDeltaStreamTests: XCTestCase {
    @MainActor func testCompletedBubbleStaysUntilItsMessageIsInstalled() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        var row = Conversation(id: "s", botID: "b", status: "running")
        row.turn_revision = 8
        row.active_turn_id = "turn"
        app.conversations = [row]
        var body = try streamEvent("snapshot", 1, text: "Answer")
        body.payload.turn_revision = 8
        body.payload.thinking_ms = 5400
        var end = try streamEvent("end", 2, status: "completed")
        end.payload.turn_revision = 8
        end.payload.message_id = "result"
        await app.receiveWorkspaceEvent(body)
        await app.receiveWorkspaceEvent(end)
        let current = try XCTUnwrap(app.chatConversation("s"))
        XCTAssertNil(app.activeReply(in: current))
        XCTAssertEqual(app.liveChatStreams.entry(for: current)?.stream.text, "Answer")
        XCTAssertEqual(app.liveChatStreams.entry(for: current)?.stream.thinking_ms, 5400)
        row.active_turn_id = nil
        row.messages = [ChatMessage(id: "result", user: false, content: "Answer")]
        app.liveChatStreams.reconcile([row])
        XCTAssertNil(app.liveChatStreams.entry(for: row))
    }

    func testConversationOrder() throws {
        func chat(_ revision: Int, _ turn: String?) throws -> Conversation {
            let rows: [[String: Any]] = [
                ["id": "new", "role": "assistant", "content": "done", "position": 3],
                ["id": "question", "role": "user", "content": "check", "position": 2]
            ]
            var raw: [String: Any] = ["id":"s", "bot_id":"b", "revision":revision, "turn_revision":min(8, revision),
                                      "title":"v\(revision)", "messages":rows]
            raw["active_turn_id"] = turn
            return try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(raw))
        }
        func stream(_ revision: Int, _ turn: String, _ bot: String = "b") throws -> LiveChatStream {
            let raw: [String: Any] = ["session_id":"s","bot_id":bot,"turn_id":turn,"seq":0,"text":"",
                                      "turn_revision":revision, "waiting_ms":4700]
            return try JSONDecoder().decode(LiveChatStream.self, from: MockProtocol.json(raw))
        }
        let latest = try chat(9, "now")
        XCTAssertEqual(latest.messagesWithLiveReply(nil).map(\.id), ["question", "new"])
        var older = try chat(5, "old")
        older.applyMessageChanges(to: latest)
        XCTAssertEqual(older, latest)
        var streams = LiveChatStreams()
        streams.restore([try stream(8, "now")], previous: [:])
        if case .running(let since) = streams.entries["s"]?.thinking {
            XCTAssertGreaterThanOrEqual(ContinuousClock.now - since, .milliseconds(4700))
        } else { XCTFail("A waiting sample must survive reconnect") }
        for late in [try stream(5, "old"), try stream(10, "other", "wrong")] {
            streams.restore([late], previous: streams.entries)
            XCTAssertEqual(streams.foregroundTurn(in: latest), "now")
        }
        streams.reconcile([try chat(5, "old")], checkedTurns: streams.activeTurns)
        XCTAssertEqual(streams.entries["s"]?.stream.turn_id, "now")
        streams.reconcile([try chat(10, nil)])
        XCTAssertNil(streams.entries["s"])
    }

    func testThinkingTime() throws {
        let start = ContinuousClock.now
        var streams = LiveChatStreams()
        var empty = LiveChatStream(session_id: "s", bot_id: "b", turn_id: "turn", seq: 0, text: "")
        streams.restore([empty], previous: [:])
        XCTAssertNil(streams.entries["s"]?.thinking)
        streams = LiveChatStreams()
        let first = try streamEvent("start", 0)
        XCTAssertTrue(streams.event(first, start: start))
        XCTAssertFalse(streams.event(first, start: start + .seconds(2)))
        XCTAssertEqual(streams.entries["s"]?.thinking, .running(start))
        XCTAssertNil(ChatThinking.elapsed(.milliseconds(2999), chinese: true))
        XCTAssertEqual(ChatThinking.elapsed(.seconds(3), chinese: true), "已思考 3 秒")
        XCTAssertEqual(ChatThinking.elapsed(.seconds(12), chinese: false), "Thinking · 12s")
        XCTAssertEqual(ChatThinking.elapsed(.seconds(60), chinese: true), "已思考 1 分")
        XCTAssertEqual(ChatThinking.elapsed(.seconds(83), chinese: true), "已思考 1 分 23 秒")
        XCTAssertEqual(ChatThinking.elapsed(.seconds(3600), chinese: true), "已思考 1 小时")
        XCTAssertEqual(ChatThinking.elapsed(.seconds(3683), chinese: false), "Thinking · 1h 1m 23s")
        streams.pauseThinking(at: start + .seconds(2))
        streams.pauseThinking(at: start + .seconds(7))
        XCTAssertEqual(streams.entries["s"]?.thinking, .paused(.seconds(2)))
        let paused = streams.entries
        streams.restore([empty], previous: paused)
        XCTAssertEqual(streams.entries["s"]?.thinking, .paused(.seconds(2)))
        streams.resumeThinking(previous: paused, at: start + .seconds(12))
        XCTAssertEqual(streams.entries["s"]?.thinking, .running(start + .seconds(10)))
        streams.pauseThinking(at: start + .seconds(13))
        empty.seq = 2
        let secondPause = streams.entries
        streams.restore([empty], previous: secondPause)
        streams.resumeThinking(previous: secondPause, at: start + .seconds(18))
        XCTAssertNil(streams.entries["s"]?.thinking)
        for status in ["failed", "canceled", "completed"] {
            streams = LiveChatStreams()
            XCTAssertTrue(streams.event(first, start: start))
            XCTAssertTrue(streams.event(try streamEvent("end", 1, status: status)))
            XCTAssertNil(streams.entries["s"]?.thinking)
            XCTAssertFalse(streams.event(first, start: start))
        }
    }

    @MainActor func testThinkingScope() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        app.workspace.account = Account(subject: "test", user_id: "account")
        app.notificationReady = true
        var chat = Conversation(id: "s", botID: "b")
        chat.active_turn_id = "turn"
        chat.messages = [.init(user: true, content: "Queued")]
        chat.messages[0].status = "queued"
        app.conversations = [chat, Conversation(id: "topic", botID: "b")]
        XCTAssertNil(app.liveChatStreams.entries["s"]?.thinking)
        await app.receiveWorkspaceEvent(try streamEvent("start", 0))
        let first = try XCTUnwrap(app.liveChatStreams.entries["s"]?.thinking)
        app.activeConversation = "topic"
        XCTAssertNil(app.liveChatStreams.entries["topic"]?.thinking)
        app.activeConversation = "s"
        XCTAssertEqual(app.liveChatStreams.entries["s"]?.thinking, first)
        await app.receiveWorkspaceEvent(try streamEvent("delta", 1, delta: " "))
        XCTAssertEqual(app.liveChatStreams.entries["s"]?.thinking, first)
        await app.receiveWorkspaceEvent(try streamEvent("delta", 2, delta: "首"))
        await app.receiveWorkspaceEvent(try streamEvent("snapshot", 3, text: ""))
        XCTAssertNil(app.liveChatStreams.entries["s"]?.thinking)
        await app.receiveWorkspaceEvent(try streamEvent("start", 0, turn: "card"))
        XCTAssertNotNil(app.liveChatStreams.entries["s"]?.thinking)
        app.notificationReady = false
        let paused = app.liveChatStreams.entries
        app.notificationReady = true
        app.liveChatStreams.restore(paused.values.map(\.stream), previous: paused)
        var card = ChatMessage(id: "pending", user: false, content: "")
        card.question_card = .init(kind: "item-decision", title: "", name: "", description: "", fields: [])
        card.activity_turn_id = "card"
        app.conversations[0].messages.append(card)
        app.liveChatStreams.resumeThinking(previous: paused)
        app.conversations[0].messages.removeLast()
        XCTAssertNil(app.liveChatStreams.entries["s"]?.thinking)
        await app.receiveWorkspaceEvent(try streamEvent("start", 0, turn: "device"))
        app.workspace.workers = [Worker(id: "w", bot_id: "b", task: "", status: "running", node_id: "n", engine: "", log_summary: "", session_id: "s")]
        app.workspace.workers = []
        XCTAssertNotNil(app.liveChatStreams.entries["s"]?.thinking)
        await app.receiveWorkspaceEvent(try streamEvent("start", 0, turn: "last"))
        await app.setSceneActive(false)
        guard case .paused = app.liveChatStreams.entries["s"]?.thinking else { return XCTFail("Background must pause") }
        app.workspace.account = Account(subject: "other", user_id: "other")
        XCTAssertNil(app.liveChatStreams.entries["s"]?.thinking)
    }

    @MainActor func testQueueUndoRestoresOnlyTargetAndKeepsNewDraft() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeChatQueue: true)
        let id = "preview-active-workers"
        let chat = try XCTUnwrap(app.chatConversation(id))
        let bot = try XCTUnwrap(app.workspace.bots.first { $0.id == chat.botID })
        let other = try XCTUnwrap(app.conversations.first { $0.id != id }?.id)
        func enqueue(_ text: String) async throws -> ChatMessage {
            app.setDraftText(text, sessionID: id)
            let send = try XCTUnwrap(app.beginSend(bot: bot, conversation: id, message: text, dispatch: false, agent: nil, explicitQueue: true))
            let accepted = await app.deliver(send)
            XCTAssertTrue(accepted)
            let message = try XCTUnwrap(app.chatConversation(id)?.waitingQueue.last)
            XCTAssertEqual(message.client_message_id, send.id)
            XCTAssertNotEqual(message.id, send.message.id)
            return message
        }

        let first = try await enqueue("First")
        await app.uploadAttachments([.init(bytes: Data("one".utf8), filename: "one.txt", mime: "text/plain")], botID: bot.id, sessionID: id)
        let target = try await enqueue("Alpha")
        XCTAssertEqual(target.attachments?.first?.filename, "one.txt")
        await app.uploadAttachments([.init(bytes: Data("two".utf8), filename: "two.txt", mime: "text/plain")], botID: bot.id, sessionID: id)
        app.setDraftText("Beta", sessionID: id)
        app.activeConversation = other
        app.setDraftText("Other", sessionID: other)
        app.composing(true, sessionID: id)
        for _ in 0..<2 { await app.cancelQueuedMessage(sessionID: id, messageID: target.id) }
        XCTAssertEqual(app.draftText(for: id), "Beta")
        app.composing(false, sessionID: id)
        XCTAssertEqual(app.chatConversation(id)?.waitingQueue.map(\.id), [first.id])
        XCTAssertEqual(app.draftText(for: id), "Alpha\nBeta")
        XCTAssertEqual(app.drafts(for: id).compactMap { $0.attachment?.filename }, ["two.txt"])
        await app.cancelQueuedMessage(sessionID: id, messageID: first.id)
        XCTAssertEqual(app.draftText(for: id), "First\nAlpha\nBeta")
        XCTAssertEqual(app.draftText(for: other), "Other")
        XCTAssertEqual(app.activeConversation, other)
        XCTAssertEqual(app.chatConversation(id)?.active_turn_id, chat.active_turn_id)
        XCTAssertEqual(app.chatConversation(id)?.waitingQueue.count, 0)
        XCTAssertTrue(app.localSends.isEmpty)
    }

    @MainActor func testPreviewChatQueueStopAndInterruptPreserveBackgroundTasks() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview(includeChatQueue: true)
        let id = "preview-active-workers"
        func session() throws -> Conversation { try XCTUnwrap(app.conversations.first { $0.id == id }) }
        let initial = try session()
        let bot = try XCTUnwrap(app.workspace.bots.first { $0.id == initial.botID })
        let oldTurn = try XCTUnwrap(initial.active_turn_id)
        XCTAssertTrue(initial.foregroundBusy && initial.activeWorkers)
        app.setDraftText("Cancel this", sessionID: id)
        let first = await app.send(bot: bot, conversation: id, message: "Cancel this", dispatch: false, agent: nil)
        XCTAssertTrue(first)
        XCTAssertNil(app.unsentMessages[id])
        await app.uploadAttachments([.init(bytes: Data("file".utf8), filename: "queue.txt", mime: "text/plain")], botID: bot.id, sessionID: id)
        let second = await app.send(bot: bot, conversation: id, message: "Send now", dispatch: false, agent: nil)
        XCTAssertTrue(second)
        XCTAssertTrue(app.drafts(for: id).isEmpty)
        let queued = try session().messages.filter { $0.status == "queued" }
        XCTAssertEqual(queued.map(\.content), ["Cancel this", "Send now"])
        XCTAssertEqual(queued.last?.attachments?.first?.filename, "queue.txt")
        await app.cancelQueuedMessage(sessionID: id, messageID: queued[0].id)
        XCTAssertFalse(try session().messages.contains { $0.id == queued[0].id })
        await app.interruptQueuedMessage(sessionID: id, messageID: queued[1].id, observedTurn: oldTurn)
        let afterInterrupt = try session()
        let newTurn = try XCTUnwrap(afterInterrupt.active_turn_id)
        XCTAssertNotEqual(oldTurn, newTurn)
        XCTAssertEqual(afterInterrupt.messages.first { $0.id == queued[1].id }?.status, "sending")
        XCTAssertTrue(afterInterrupt.messages.contains { $0.interrupted == true && $0.turn_id == oldTurn && !$0.content.isEmpty })
        await app.stopChat(sessionID: id, turnID: oldTurn)
        XCTAssertEqual(try session().active_turn_id, newTurn, "Delayed Stop must not stop the successor")
        let third = await app.send(bot: bot, conversation: id, message: "Third", dispatch: false, agent: nil)
        XCTAssertTrue(third)
        await app.stopChat(sessionID: id, turnID: newTurn)
        let next = try XCTUnwrap(session().active_turn_id)
        XCTAssertNotEqual(next, newTurn, "Stop automatically drains FIFO")
        let interrupted = await app.send(bot: bot, conversation: id, message: "Interrupt with draft", dispatch: false, agent: nil, interrupt: true)
        XCTAssertTrue(interrupted)
        let finalTurn = try XCTUnwrap(session().active_turn_id)
        XCTAssertNotEqual(finalTurn, next)
        await app.stopChat(sessionID: id, turnID: finalTurn)
        XCTAssertFalse(try session().foregroundBusy)
        XCTAssertTrue(try session().activeWorkers)
        XCTAssertEqual(try session().status, "running")
        XCTAssertEqual(app.chatConversation(id)?.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: app.workspace.collaborations).workers.count, 2)
        XCTAssertEqual(try session().messages.filter { $0.interrupted == true }.count, 4)
        let timeline = try session().messagesWithLiveReply(nil)
        let lastOwner = try XCTUnwrap(timeline.firstIndex { $0.user && $0.turn_id == finalTurn })
        let reply = try XCTUnwrap(timeline.firstIndex { $0.interrupted == true && $0.turn_id == finalTurn })
        XCTAssertLessThan(lastOwner, reply)
    }

    @MainActor func testQueueRESTAdmissionCancellationConflictAndStop() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        let subject = "fixture-subject"
        let localID = DeviceIdentity.id(installation: preferences.installationID, origin: Gateway.local, subject: subject)
        let bot = Bot(id: HostExample.bot, name: "Member")
        var server = Conversation(id: "s", botID: bot.id, title: "Queue", status: "running")
        server.active_turn_id = "old-turn"; server.chatEngine = "codex"
        var initial = ChatMessage(id: "first", user: true, content: "First")
        initial.turn_id = "old-turn"; initial.status = "sending"
        server.messages = [initial]
        var allRequests = 0
        let lock = NSLock()
        var deletes = 0
        var reads = 0
        let alpha = "Alpha" + String(repeating: "🌙长文", count: 2000)
        var refreshFailure = false
        func raw<T: Encodable>(_ value: T) throws -> Any { try JSONSerialization.jsonObject(with: JSONEncoder().encode(value)) }
        func accept(_ message: ChatMessage, queued: Bool) throws -> Data {
            var summary = server; summary.messages = []
            return MockProtocol.json(["session_id": server.id, "message_id": message.id, "queued": queued,
                                      "session": try raw(summary), "message": try raw(message)])
        }
        func stopFixture(_ turn: String) {
            if let i = server.messages.firstIndex(where: { $0.user && $0.turn_id == turn }) {
                server.messages[i].status = "sent"
                var reply = ChatMessage(id: "stopped-" + turn, user: false, content: "Partial reply")
                reply.turn_id = turn; reply.interrupted = true; reply.reply_to_message_id = server.messages[i].id
                server.messages.append(reply)
            }
            server.active_turn_id = nil
        }
        MockProtocol.respond = { request in
            try lock.withLock {
                switch request.url?.path {
                case "/api/me": return (200, MockProtocol.json(["subject": subject, "user_id": subject]))
                case "/api/v1/nodes/register-device": return (201, Data())
                case "/api/v1/transfers": return (200, MockProtocol.json([]))
                case AppFixture.workspace:
                    return (200, HostExample.workspace(["cursor": "fixture", "bots": try raw([bot]), "tasks": [], "skills": [], "workers": [], "connectors": [], "sessions": try raw([server]),
                        "nodes": [["node_id": localID, "name": "Device", "online": true, "engines": []]]]))
                case AppFixture.workspace + "/delta":
                    if refreshFailure { return (503, Data()) }
                    return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "fixture", "session_ids": ["s"], "sessions": try raw([server])]))
                case "/api/v1/bots/\(HostExample.bot)/chat":
                    let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                    let text = try XCTUnwrap(fields["message"] as? String)
                    if text == "Late" {
                        XCTAssertEqual(fields["delivery"] as? String, "interrupt")
                        XCTAssertEqual(fields["turn_id"] as? String, "old-turn")
                        return (409, MockProtocol.json(["code": "TURN_CHANGED"]))
                    }
                    XCTAssertEqual(fields["delivery"] as? String, "queue")
                    XCTAssertNil(fields["turn_id"])
                    if text == "Archived" { return (409, MockProtocol.json(["code": "TOPIC_ARCHIVED"])) }
                    var message = ChatMessage(id: text, user: true, content: text)
                    message.client_message_id = fields["client_message_id"] as? String
                    if text == "Older gateway" {
                        return (409, MockProtocol.json(["error": "session busy"]))
                    }
                    if text == "Stopped already" {
                        message.status = "sent"; server.messages.append(message)
                        return (409, MockProtocol.json(["error": "session was reset or deleted", "session_id": "s"]))
                    }
                    if text == "cancel" { message.full_text_length = alpha.unicodeScalars.count; message.content = "Alpha" }
                    message.status = "queued"; message.awaiting_claim = false
                    server.messages.append(message)
                    return (202, try accept(message, queued: true))
                case "/api/v1/sessions/s/messages/cancel/full-text":
                    reads += 1
                    return (200, MockProtocol.json(["content": alpha]))
                case "/api/v1/sessions/s/queue/cancel":
                    XCTAssertEqual(reads, deletes + 1)
                    XCTAssertEqual(request.httpMethod, "DELETE")
                    deletes += 1
                    if deletes == 1 { return (503, MockProtocol.json(["error": "cleanup failed"])) }
                    if deletes == 2 { return (202, Data()) }
                    refreshFailure = true
                    server.messages.removeAll { $0.id == "cancel" }
                    return (204, Data())
                case "/api/v1/sessions/s/queue/claimed":
                    stopFixture("old-turn")
                    let i = try XCTUnwrap(server.messages.firstIndex { $0.id == "claimed" })
                    server.active_turn_id = "claimed-turn"
                    server.messages[i].turn_id = "claimed-turn"
                    server.messages[i].status = "sending"
                    return (409, MockProtocol.json(["error": "already claimed"]))
                case "/api/v1/sessions/s/queue/promote/interrupt":
                    XCTAssertEqual(request.httpMethod, "POST")
                    let fields = try JSONSerialization.jsonObject(with: body(request)) as? [String: String]
                    XCTAssertEqual(fields, ["turn_id": "claimed-turn"])
                    stopFixture("claimed-turn")
                    let i = try XCTUnwrap(server.messages.firstIndex { $0.id == "promote" })
                    server.active_turn_id = "new-turn"; server.messages[i].turn_id = "new-turn"; server.messages[i].status = "sending"
                    return (202, try accept(server.messages[i], queued: false))
                case "/api/v1/sessions/s/stop":
                    let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                    if fields["scope"] != nil {
                        XCTAssertEqual(request.httpMethod, "POST")
                        XCTAssertEqual(fields as? [String: String], ["scope": "all"])
                        allRequests += 1
                        server.status = "idle"
                        server.runtime_activity = .init(running: false, active_turn: false, running_workers: 0,
                                                        active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
                        var summary = server; summary.messages = []
                        return (200, MockProtocol.json(["session": try raw(summary), "stopped_turn_id": "",
                            "interrupted_message_id": "", "canceled_queued": 0, "canceled_workers": 1]))
                    }
                    XCTAssertEqual(fields["turn_id"] as? String, "new-turn")
                    stopFixture("new-turn")
                    server.runtime_activity = .init(running: true, active_turn: false, running_workers: 1,
                                                    active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
                    var summary = server; summary.messages = []
                    return (200, MockProtocol.json(["session": try raw(summary), "stopped_turn_id": "new-turn",
                        "interrupted_message_id": "stopped-new-turn", "canceled_queued": 0]))
                default: XCTFail("Unexpected request: " + (request.url?.path ?? "")); return (500, Data())
                }
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: preferences, gateway: try Gateway(Gateway.local, clientID: Gateway.localClientID),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        try await HostExample.connect(app)
        func session() throws -> Conversation { try XCTUnwrap(app.conversations.first { $0.id == "s" }) }
        XCTAssertTrue(try session().foregroundBusy)
        await app.stopAll(sessionID: "s")
        XCTAssertEqual(allRequests, 0)
        app.setDraftText("Late", sessionID: "s")
        let late = try XCTUnwrap(app.beginSend(bot: bot, conversation: "s", message: "Late", dispatch: false, agent: nil, interrupt: true))
        app.conversations[0].active_turn_id = "newer"
        await app.deliver(late)
        XCTAssertEqual(app.draftText(for: "s"), "Late")
        XCTAssertTrue(app.operationToasts.contains { $0.title.contains("轮次已变化") })
        app.setDraftText("Archived", sessionID: "s")
        await app.send(bot: bot, conversation: "s", message: "Archived", dispatch: false, agent: nil)
        XCTAssertEqual(app.draftText(for: "s"), "Archived")
        XCTAssertTrue(app.operationToasts.contains { $0.title.contains("话题已归档") })
        for text in ["cancel", "claimed", "promote"] {
            app.setDraftText(text, sessionID: "s")
            let admitted = await app.send(bot: bot, conversation: "s", message: text, dispatch: false, agent: nil)
            XCTAssertTrue(admitted)
            XCTAssertNil(app.unsentMessages["s"])
            XCTAssertEqual(try session().messages.filter { $0.id == text }.count, 1)
        }
        app.setDraftText("Before", sessionID: "s")
        await app.cancelQueuedMessage(sessionID: "s", messageID: "cancel")
        XCTAssertEqual(app.draftText(for: "s"), "Before")
        XCTAssertEqual(app.error as? SkiffError, .http(503, "QUEUE_CANCEL_RETRY"))
        XCTAssertTrue(try session().messages.contains { $0.id == "cancel" && $0.status == "queued" })
        await app.cancelQueuedMessage(sessionID: "s", messageID: "cancel")
        XCTAssertEqual(app.error as? SkiffError, .invalidResponse)
        XCTAssertEqual(app.draftText(for: "s"), "Before")
        XCTAssertTrue(try session().waitingQueue.contains { $0.id == "cancel" })
        let deleting = expectation(description: "DELETE in flight")
        var resume: (() -> Void)?
        defer { MockProtocol.hold = nil }
        MockProtocol.hold = { path, deliver in
            guard path == "/api/v1/sessions/s/queue/cancel" else { return false }
            lock.withLock { resume = deliver }
            deleting.fulfill()
            return true
        }
        app.activeConversation = "s"
        let undo = Task { await app.cancelQueuedMessage(sessionID: "s", messageID: "cancel") }
        await fulfillment(of: [deleting], timeout: 5)
        MockProtocol.hold = nil
        app.setDraftText("Beta", sessionID: "s")
        app.activeConversation = nil
        await app.cancelQueuedMessage(sessionID: "s", messageID: "cancel")
        XCTAssertEqual(app.draftText(for: "s"), "Beta")
        let deliver = try XCTUnwrap(lock.withLock { resume })
        deliver()
        await undo.value
        XCTAssertEqual(deletes, 3)
        XCTAssertNil(app.activeConversation)
        XCTAssertEqual(app.draftText(for: "s"), alpha + "\nBeta")
        XCTAssertNotNil(app.error)
        lock.withLock { refreshFailure = false }
        XCTAssertFalse(try session().messages.contains { $0.id == "cancel" })
        await app.cancelQueuedMessage(sessionID: "s", messageID: "claimed")
        XCTAssertEqual(app.draftText(for: "s"), alpha + "\nBeta")
        XCTAssertNil(app.error)
        XCTAssertEqual(try session().messages.first { $0.id == "claimed" }?.status, "sending")
        XCTAssertEqual(try session().active_turn_id, "claimed-turn")
        try await app.interruptQueuedMessage(sessionID: "s", messageID: "promote", observedTurn: session().active_turn_id)
        XCTAssertEqual(try session().active_turn_id, "new-turn")
        XCTAssertEqual(try session().messages.first { $0.id == "promote" }?.status, "sending")
        XCTAssertTrue(try session().messages.contains { $0.id == "stopped-old-turn" && $0.interrupted == true })
        XCTAssertTrue(try session().messages.contains { $0.id == "stopped-claimed-turn" && $0.interrupted == true })
        await app.stopChat(sessionID: "s", turnID: "new-turn")
        XCTAssertFalse(try session().foregroundBusy)
        XCTAssertTrue(try session().activeWorkers)
        XCTAssertTrue(try session().messages.contains { $0.id == "stopped-new-turn" && $0.interrupted == true })
        XCTAssertEqual(try session().runtime_activity?.running_workers, 1)
        await app.stopAll(sessionID: "s")
        await app.stopAll(sessionID: "s")
        XCTAssertEqual(allRequests, 1)
        XCTAssertEqual(try session().runtime_activity?.running, false)
        XCTAssertFalse(try session().executingWorkers)
        app.setDraftText("Stopped already", sessionID: "s")
        let stopped = await app.send(bot: bot, conversation: "s", message: "Stopped already", dispatch: false, agent: nil)
        XCTAssertTrue(stopped)
        XCTAssertNil(app.unsentMessages["s"])
        XCTAssertNil(app.error)
        XCTAssertEqual(try session().messages.first { $0.id == "Stopped already" }?.status, "sent")
        app.setDraftText("Older gateway", sessionID: "s")
        let oldBusy = await app.send(bot: bot, conversation: "s", message: "Older gateway", dispatch: false, agent: nil)
        XCTAssertFalse(oldBusy)
        XCTAssertEqual(app.draftText(for: "s"), "Older gateway")
        XCTAssertNil(app.error)
    }

    func testMessageWindowChanges() {
        var old = Conversation(id: "s", botID: "b")
        var message = ChatMessage(id: "sent", user: true, content: "test")
        message.status = "sent"
        old.messages = [message]
        old.next_before_cursor = "older"
        var change = Conversation(id: "s", botID: "b")
        change.changed_message_ids = []
        change.applyMessageChanges(to: old)
        XCTAssertEqual(change.messages, old.messages)
        XCTAssertEqual(change.next_before_cursor, "older")
        XCTAssertTrue(change.history === old.history)
        change.messages[0].status = "queued"
        change.changed_message_ids = ["sent"]
        change.applyMessageChanges(to: old)
        XCTAssertEqual(change.messages, old.messages)
        change.messages = []
        change.changed_message_ids = ["sent"]
        change.applyMessageChanges(to: old)
        XCTAssertTrue(change.messages.isEmpty)
    }

    func testIdleReceiptKeepsBubbleUntilClaimWithoutOpeningQueue() {
        var chat = Conversation(id: "s", botID: "b", title: "")
        var message = ChatMessage(id: "first", user: true, content: "Hello")
        message.client_message_id = "client"
        message.status = "queued"
        message.awaiting_claim = true
        XCTAssertFalse(message.allowsQueuedActions)
        chat.messages = [message]
        XCTAssertTrue(chat.waitingQueue.isEmpty)
        var next = message
        next.id = "next"
        next.client_message_id = "other"
        next.awaiting_claim = false
        chat.messages.append(next)
        XCTAssertEqual(chat.waitingQueue.map(\.id), ["next"])
        chat.active_turn_id = "busy"
        XCTAssertEqual(chat.waitingQueue.map(\.id), ["next"])
        chat.active_turn_id = nil
        chat.messages = [next]
        XCTAssertEqual(chat.waitingQueue, [next])
    }

    func testComposerActionKeepsDraftAndAttachmentsSendableDuringReply() {
        XCTAssertEqual(ComposerAction(turn: nil, text: " ", hasAttachments: false), .idle)
        XCTAssertEqual(ComposerAction(turn: "t", text: " ", hasAttachments: false), .stop("t"))
        XCTAssertEqual(ComposerAction(turn: "t", text: "继续", hasAttachments: false), .send)
        XCTAssertEqual(ComposerAction(turn: "t", text: "", hasAttachments: true), .send)
        XCTAssertEqual(ComposerAction(turn: nil, text: "", hasAttachments: true), .send)
    }

    func testActivityControlRowsAreScopedToActionableWork() {
        var work = ConversationBackgroundWork()
        XCTAssertTrue(ChatActivity.rows(work: work).isEmpty)
        work.workers = [.init(id: "a", status: "queued", node_id: "b"),
                        .init(id: "b", status: "running", node_id: "b", stop_id: "resume", started_at: "2026-12-20T12:30:01Z"),
                        .init(id: "c", status: "running", node_id: "b", started_at: "2026-12-20T12:29:01Z"),
                        .init(id: "d", status: "waiting_user", node_id: "b")]
        let rows = ChatActivity.rows(work: work)
        XCTAssertEqual(rows.map(\.id), ["device-b"])
        guard case .device(let group) = rows.first else { return XCTFail() }
        XCTAssertEqual(group.activities, ["a", "resume", "c"])
        XCTAssertEqual(group.start, Conversation.parseDate("2026-12-20T12:29:01Z"))
    }

    func testRuntimeActivitySessionEventAndLegacySession() throws {
        let payload: [String: Any] = ["running": true, "active_turn": true, "running_workers": 2,
                                     "active_collaborations": 1, "pending_receipts": 3, "queued_messages": 4]
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "15", "user_id": "account", "type": "session.updated", "resource_type": "session",
            "resource_id": "s", "occurred_at": "2026-12-12T16:17:00Z", "payload": ["runtime_activity": payload]
        ]))
        let expected = RuntimeActivity(running: true, active_turn: true, running_workers: 2, active_collaborations: 1,
                                       pending_receipts: 3, queued_messages: 4)
        XCTAssertEqual(event.payload.runtime_activity, expected)
        XCTAssertEqual(expected.label(chinese: true), "派派回复中 · 2 个设备任务运行中 · 协作处理中 · 等待结果 · 消息排队中")
        let legacy = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(["id": "s", "bot_id": "b", "status": "running"]))
        XCTAssertNil(legacy.runtime_activity)
    }

    func testChronologicalWorkerCardsAndCrossedQueues() throws {
        func row(_ id: String, _ clock: String, user: Bool = false) -> ChatMessage {
            var row = ChatMessage(id: id, user: user, content: id)
            row.created_at = "2026-12-12T" + clock
            return row
        }
        var chat = Conversation(botID: "b")
        var user = row("u", "16:16:00Z", user: true); user.turn_id = "a"
        var first = row("w1", "16:17:00Z"); first.task_card = .previewDevice("1", task: "test", status: "running")
        var second = row("w2", "16:19:00Z"); second.task_card = .previewDevice("2", task: "test", status: "running"); second.activity_turn_id = "a"
        var reply = row("r", "16:22:00Z"); reply.reply_to_message_id = user.id
        let receipt = row("receipt", "16:22:49Z")
        chat.messages = [reply, second, receipt, first, user, second]
        let decoded = try JSONDecoder().decode(Conversation.self, from: JSONEncoder().encode(chat))
        XCTAssertEqual(decoded.messagesWithLiveReply(nil).map(\.id), ["u", "w1", "w2", "r", "receipt"])
        XCTAssertEqual(decoded.messages[1].activity_turn_id, "a")
        var q1 = row("q1", "16:16:01Z", user: true); q1.turn_id = "b"
        let q2 = row("q2", "16:16:02Z", user: true)
        var b = row("b", "16:23:00Z"); b.turn_id = "b"
        chat.messages += [q1, q2, b]
        XCTAssertEqual(chat.messagesWithLiveReply(nil).map(\.id), ["u", "w1", "w2", "r", "q1", "b", "q2", "receipt"])
        chat.messages = [user, q1, q2, first, second, receipt]
        reply.turn_id = "a"; reply.reply_to_message_id = nil
        XCTAssertEqual(chat.messagesWithLiveReply(reply).map(\.id), ["u", "w1", "w2", "r", "q1", "q2", "receipt"])
        chat.messages = [row("z", "16:16:00.123457Z"), row("a", "17:16:00.123457+01:00"), row("b", "16:16:00.123456Z")]
        XCTAssertEqual(chat.messagesWithLiveReply(nil).map(\.id), ["b", "z", "a"])
    }

    func testQueuedTimelineAssociatesStoppedAndLiveReplyWithActualParent() {
        var session = Conversation(id: "s", botID: "b")
        var first = ChatMessage(id: "first", user: true, content: "First")
        first.turn_id = "old"; first.status = "sent"
        var second = ChatMessage(id: "second", user: true, content: "Second")
        second.turn_id = "new"; second.status = "sending"
        var queued = ChatMessage(id: "queued", user: true, content: "Third")
        queued.status = "queued"
        var stopped = ChatMessage(id: "stopped", user: false, content: "Old partial")
        stopped.turn_id = "old"; stopped.reply_to_message_id = first.id; stopped.interrupted = true
        var live = ChatMessage(id: "stream-new", user: false, content: "New partial")
        live.turn_id = "new"
        session.messages = [first, second, queued, stopped]
        XCTAssertEqual(session.messagesWithLiveReply(live).map(\.id), ["first", "stopped", "second", "stream-new", "queued"])
        var durable = ChatMessage(id: "durable", user: false, content: "New answer")
        durable.turn_id = "new"; durable.reply_to_message_id = second.id
        session.messages.append(durable)
        XCTAssertEqual(session.messagesWithLiveReply(live).map(\.id), ["first", "stopped", "second", "durable", "queued"])
        session.messages[4].turn_id = nil
        XCTAssertEqual(session.messagesWithLiveReply(live).map(\.id), ["first", "stopped", "second", "durable", "queued"])
        session.messages[4].reply_to_message_id = nil
        XCTAssertTrue(session.messages.persistedTurn("new", messageID: "durable"))
    }

    func testReplacementStreamStartBeforeCanceledEndDoesNotRemoveSuccessor() throws {
        var streams = LiveChatStreams()
        XCTAssertTrue(streams.event(try streamEvent("start", 0, turn: "old")))
        XCTAssertTrue(streams.event(try streamEvent("delta", 1, delta: "partial", turn: "old")))
        XCTAssertTrue(streams.event(try streamEvent("start", 0, turn: "new")))
        XCTAssertTrue(streams.event(try streamEvent("delta", 1, delta: "new content", turn: "new")))
        XCTAssertFalse(streams.event(try streamEvent("end", 2, turn: "old")))
        streams.retire("s", turn: "old")
        XCTAssertEqual(streams.message(for: "s")?.content, "new content")
        XCTAssertEqual(streams.message(for: "s")?.turn_id, "new")
        let accepted = try JSONDecoder().decode(ChatResponse.self, from: MockProtocol.json([
            "session_id": "s", "message_id": "queued", "queued": true,
            "session": ["id": "s", "bot_id": "b", "active_turn_id": "new", "status": "running"],
            "message": ["id": "queued", "role": "user", "content": "Next", "status": "queued", "interrupted": false]
        ]))
        XCTAssertEqual(accepted.queued, true)
        XCTAssertEqual(accepted.message?.id, accepted.message_id)
        XCTAssertNil(accepted.text)
        XCTAssertTrue(accepted.session?.foregroundBusy == true)
        let background = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(["id": "s", "bot_id": "b", "status": "running"]))
        XCTAssertFalse(background.foregroundBusy)
    }

    @MainActor func testToolStepUpdates() throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        var chat = Conversation(id: "s", botID: "b", status: "running")
        chat.active_turn_id = "turn"
        var source = ChatMessage(id: "owner", user: true, content: "按上次的约定检查项目。")
        source.turn_id = "turn"
        source.position = 1
        chat.messages = [source]
        let step = ["id": "1", "label": "搜索记忆", "label_en": "Searching memory", "status": "running", "args": "hidden"]
        var group: [String: Any] = ["id": "group", "position": 2, "created_at": "2026-12-25T03:00:00Z",
                                    "session_id": "s", "role": "system", "status": "sent", "content": "",
                                    "activity_turn_id": "turn", "tool_steps": [step], "error": "hidden"]
        func delta(_ revision: Int, _ rows: [[String: Any]]) throws -> Conversation {
            var next = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json([
                "id": "s", "bot_id": "b", "active_turn_id": "turn", "revision": revision, "status": "running",
                "changed_message_ids": rows.compactMap { $0["id"] as? String }, "messages": rows
            ]))
            next.applyMessageChanges(to: chat)
            return next
        }
        let first = try delta(1, [group, group])
        XCTAssertEqual(first.messagesWithLiveReply(nil).map(\.id), ["owner", "group"])
        XCTAssertNil(app.liveChatStreams.waitingRow(in: first))
        XCTAssertEqual(app.activeReply(in: first), "turn")
        app.conversations = [first]
        XCTAssertEqual(app.headerMotion(for: "b"), .work)
        chat = first
        let second = ["id": "2", "label": "读取技能", "label_en": "Reading a skill", "status": "succeeded"]
        let third = ["id": "3", "label": "查看设备", "label_en": "Checking devices", "status": "succeeded"]
        group["tool_steps"] = [step.merging(["status": "succeeded"]) { $1 }, second, third]
        let text: [String: Any] = ["id": "body", "role": "assistant", "activity_turn_id": "turn", "position": 3, "content": "沿用上次的约定。"]
        chat = try delta(2, [text, group])
        XCTAssertEqual(chat.messagesWithLiveReply(nil).map(\.id), ["owner", "group", "body"])
        XCTAssertEqual(try delta(1, [group]), chat)
        let tools = try XCTUnwrap(chat.message("group"))
        let json = String(decoding: try JSONEncoder().encode(tools), as: UTF8.self)
        XCTAssertTrue(json.contains("Checking devices"))
        XCTAssertFalse(json.contains("hidden"))
        XCTAssertNil(tools.replyTarget)
        XCTAssertFalse(chat.history.persisted("turn"))
        app.conversations = [chat]
        XCTAssertEqual(app.headerMotion(for: "b"), .work)
        XCTAssertTrue(try app.liveChatStreams.event(streamEvent("delta", 1, delta: "已查到")))
        XCTAssertEqual(app.headerMotion(for: "b"), .idle)
        XCTAssertTrue(try app.liveChatStreams.event(streamEvent("snapshot", 2, text: "")))
        XCTAssertEqual(app.headerMotion(for: "b"), .work)
        var sent = ChatMessage(id: "device", user: false, content: "")
        sent.task_card = .previewDevice("mac", task: "核对项目", status: "running")
        sent.position = 4
        sent.activity_turn_id = "turn"
        chat.messages.append(sent)
        app.conversations = [chat]
        XCTAssertEqual(app.headerMotion(for: "b"), .device)
        var reply = ChatMessage(id: "answer", user: false, content: "已开始检查。")
        reply.turn_id = "turn"
        reply.position = 5
        chat.messages.append(reply)
        XCTAssertEqual(chat.messagesWithLiveReply(nil).map(\.id), ["owner", "group", "body", "device", "answer"])
        XCTAssertTrue(chat.history.persisted("turn"))
        let interrupted = [second.merging(["status": "failed"]) { $1 }, third.merging(["status": "canceled"]) { $1 }]
        let partial = try delta(3, [group.merging(["tool_steps": interrupted]) { $1 }])
        XCTAssertEqual(partial.message("group")?.tool_steps?.map(\.status), [.failed, .canceled])
        let excessive = (0...12).map { i in second.merging(["id": String(i)]) { $1 } }
        for invalid: [String: Any] in [["session_id": "other"], ["activity_turn_id": ""], ["status": "failed"], ["content": "hidden"],
                                       ["tool_steps": [step.merging(["label": " "]) { $1 }]], ["tool_steps": excessive],
                                       ["tool_steps": [step.merging(["status": "unknown"]) { $1 }]],
                                       ["tool_steps": [step.merging(["label_en": "first\nsecond"]) { $1 }]],
                                       ["tool_steps": [step, step]], ["tool_steps": [step, second]],
                                       ["tool_steps": ["hidden"]], ["tool_steps": []], ["tool_steps": "hidden"]] {
            let row = group.merging(invalid) { $1 }
            XCTAssertNil(try delta(3, [row]).message("group"))
        }
    }

    func testDeviceWork() throws {
        var chat = Conversation(id: "s", botID: "b", status: "running")
        chat.active_turn_id = "turn"
        var streams = LiveChatStreams()
        var step = ChatMessage(id: "one", user: false, content: "first")
        step.activity_turn_id = "turn"
        chat.messages = [step]
        XCTAssertNil(streams.waitingRow(in: chat))
        XCTAssertEqual(streams.foregroundTurn(in: chat), "turn")
        var card = ChatMessage(id: "confirm", user: false, content: "")
        card.question_card = .init(kind: "item-decision", title: "", name: "", description: "", fields: [])
        card.activity_turn_id = "turn"
        chat.messages = [card]
        XCTAssertNil(streams.waitingRow(in: chat))
        chat.messages = []
        XCTAssertTrue(streams.event(try streamEvent("snapshot", 1, text: " ")))
        XCTAssertNotNil(streams.waitingRow(in: chat))
        XCTAssertEqual(streams.foregroundTurn(in: chat), "turn")
        XCTAssertTrue(streams.event(try streamEvent("delta", 2, delta: "正文")))
        XCTAssertEqual(streams.message(for: "s")?.content, " 正文")
        streams.restore([], previous: streams.entries)
        XCTAssertNil(streams.foregroundTurn(in: chat))
        chat.active_turn_id = "receipt"
        XCTAssertNotNil(streams.waitingRow(in: chat))
        XCTAssertNil(streams.waitingRow(in: Conversation(id: "other", botID: "b")))
    }

    func testFirstDeltaWithoutStartReplacesWaitingRow() throws {
        var chat = Conversation(id: "s", botID: "b")
        var streams = LiveChatStreams()
        XCTAssertNil(streams.waitingRow(in: chat))
        chat.active_turn_id = "turn"
        let waiting = try XCTUnwrap(streams.waitingRow(in: chat))
        XCTAssertFalse(waiting.user)
        XCTAssertTrue(streams.event(try streamEvent("delta", 1, delta: "好")))
        XCTAssertEqual(streams.message(for: "s")?.id, waiting.id)
        XCTAssertEqual(streams.message(for: "s")?.content, "好")
        XCTAssertEqual(streams.entries["s"]?.needsRecovery, false)
        XCTAssertNil(streams.waitingRow(in: chat))
        XCTAssertTrue(streams.event(try streamEvent("snapshot", 2, text: "")))
        XCTAssertNil(streams.waitingRow(in: chat))
        XCTAssertTrue(streams.event(try streamEvent("end", 3)))
        XCTAssertNil(streams.foregroundTurn(in: chat))
        XCTAssertNil(streams.waitingRow(in: chat))
    }

    @MainActor func testBodyOnlyDeltasDoNotPublishWorkspace() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        var chat = Conversation(id: "s", botID: "b")
        let group = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json([
            "id": "old-tools", "session_id": "s", "role": "system", "status": "sent", "content": "",
            "activity_turn_id": "old", "created_at": "2026-12-25T03:00:00Z",
            "tool_steps": [["id": "1", "label": "查看设备", "label_en": "Checking devices", "status": "succeeded"]]
        ]))
        chat.messages = (0..<1000).map { ChatMessage(id: String($0), user: true, content: "old") } + [group]
        XCTAssertEqual(chat.messages.count, 1001)
        app.conversations = [chat]
        app.activeConversation = "other"
        await app.receiveWorkspaceEvent(try streamEvent("start", 0))
        await app.receiveWorkspaceEvent(try streamEvent("delta", 1, delta: "首"))
        let signal = try XCTUnwrap(app.liveChatStreams.entries["s"]?.signal)
        var shell = 0, bubble = 0
        let root = app.objectWillChange.sink { shell += 1 }
        let leaf = signal.objectWillChange.sink { bubble += 1 }
        defer { root.cancel(); leaf.cancel() }
        for seq in 2...101 { await app.receiveWorkspaceEvent(try streamEvent("delta", seq, delta: "字")) }
        XCTAssertEqual(shell, 0)
        XCTAssertEqual(bubble, 100)
        XCTAssertEqual(app.liveChatStreams.entries["s"]?.stream.seq, 101)
        XCTAssertTrue(app.conversations[0].history === chat.history)
        XCTAssertEqual(app.activeReply(in: chat), "turn")
        await app.receiveWorkspaceEvent(try streamEvent("snapshot", 101, text: "重写"))
        XCTAssertEqual(app.liveChatStreams.entries["s"]?.stream.text, "重写")
        XCTAssertEqual(bubble, 101)
        XCTAssertEqual(shell, 0)
    }

    func testStreamBlocksReuseClosedParagraphs() {
        var prefix = "", fullCount = 0, parsedCount = 0
        let parser = StreamingBlocks()
        for n in 1...100 {
            prefix += "第\(n)段 **正文**\n\n"
            let whole = NativeMarkdown.blocks(prefix)
            fullCount += whole.count
            XCTAssertEqual(parser.blocks(prefix) { text in
                let part = NativeMarkdown.blocks(text)
                parsedCount += part.count
                return part
            }, whole)
        }
        XCTAssertEqual(fullCount, 5050)
        XCTAssertEqual(parsedCount, 100)
        for snapshot in ["改写", "改写\n\n```swift\na\n\nb", "改写\n\n```swift\na\n\nb\n```", "|a|b|\n|---|---|\n|1|2|"] {
            XCTAssertEqual(parser.blocks(snapshot), NativeMarkdown.blocks(snapshot))
        }
    }

    func testStreamRecoverySequenceAndDurableReplacement() throws {
        var streams = LiveChatStreams()
        XCTAssertTrue(streams.event(try streamEvent("start", 0)))
        XCTAssertTrue(streams.event(try streamEvent("delta", 2, delta: "世界")))
        XCTAssertTrue(streams.entries["s"]?.needsRecovery == true)
        XCTAssertNil(streams.message(for: "s"))
        let previous = streams.entries
        streams.restore([.init(session_id: "s", bot_id: "b", turn_id: "turn", seq: 1, text: "你好")], previous: previous)
        XCTAssertEqual(streams.message(for: "s")?.content, "你好世界")
        XCTAssertFalse(streams.event(try streamEvent("delta", 2, delta: "世界")))
        XCTAssertFalse(streams.event(try streamEvent("delta", 4, delta: "stale", turn: "old")))
        streams.restore([.init(session_id: "s", bot_id: "b", turn_id: "turn", seq: 0, text: "")], previous: previous)
        XCTAssertEqual(streams.message(for: "s")?.content, "你好世界")
        XCTAssertTrue(streams.event(try streamEvent("snapshot", 3, text: "新答复")))
        var noReply = streams
        XCTAssertTrue(noReply.event(try streamEvent("end", 4, status: "completed")))
        XCTAssertNil(noReply.message(for: "s"))
        XCTAssertTrue(streams.event(try streamEvent("end", 4)))
        XCTAssertEqual(streams.message(for: "s")?.content, "新答复")
        var missedEnd = LiveChatStreams()
        XCTAssertTrue(missedEnd.event(try streamEvent("start", 0)))
        XCTAssertTrue(missedEnd.event(try streamEvent("delta", 1, delta: "partial")))
        missedEnd.reconcile([], checkedTurns: missedEnd.activeTurns, changedSessions: [])
        XCTAssertNotNil(missedEnd.message(for: "s"))
        missedEnd.reconcile([Conversation(id: "s", botID: "b")], checkedTurns: missedEnd.activeTurns, changedSessions: ["s"])
        XCTAssertNil(missedEnd.message(for: "s"))
        streams.reconcile([])
        XCTAssertNotNil(streams.message(for: "s"))
        var session = Conversation(id: "s", botID: "b")
        var reply = ChatMessage(id: "persisted", user: false, content: "新答复")
        reply.turn_id = "turn"
        session.messages = [reply]
        streams.reconcile([session], endedBeforeRequest: streams.terminalTurns)
        XCTAssertNil(streams.message(for: "s"))
        XCTAssertFalse(streams.event(try streamEvent("delta", 5, delta: "late")))
    }

    func testTaskDeltaReplacementAndOmission() throws {
        var workspace = Workspace()
        workspace.tasks = [.init(id: "a", title: "old", status: "todo")]
        func merging(_ payload: [String: Any]) throws -> Workspace {
            try JSONDecoder().decode(Repository.Snapshot.self, from: MockProtocol.json(payload)).applying(to: workspace)
        }
        XCTAssertEqual(try merging(["cursor":"1"]).tasks, workspace.tasks)
        let fresh = try merging(["cursor":"2", "tasks":[["id":"b", "title":"new", "status":"doing"]], "workers":[]])
        XCTAssertEqual(fresh.tasks.map(\.id), ["b"])
        XCTAssertEqual(fresh.cursor, "2")
        XCTAssertTrue(try merging(["cursor":"3", "tasks":[]]).tasks.isEmpty)
    }

    @MainActor func testTaskOpensSourceAndLocatesWorkerMessage() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let state = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await state.startPreview(includeFeedback: true)
        let review = try XCTUnwrap(state.workspace.tasks.first { $0.id == "follow-up-list" })
        await state.openTask(review)
        XCTAssertEqual(state.navigationRequest?.conversation, "feedback-review-chat")
        XCTAssertEqual(state.searchMessageJump?.sessionID, "feedback-review-chat")
        XCTAssertEqual(state.searchMessageJump?.messageID, "review-candidates")
    }

    @MainActor func testTaskLoadsUncachedMessagesBeforeNavigation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let botID = String(repeating: "a", count: 32), sessionID = String(repeating: "b", count: 32)
        let workerID = String(repeating: "c", count: 32), messageID = String(repeating: "d", count: 32)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let bot = Bot(id: botID, name: "Member")
        let conversation = Conversation(id: sessionID, botID: botID, title: "Task conversation", status: "running")
        var request = ChatMessage(id: messageID, user: true, content: "Verify the release")
        request.task_card = .previewDevice(workerID, task: request.content, status: "running")
        request.task_card?.task_id = "source"
        let task = WorkspaceTask(id: "source", bot_id: botID, session_id: sessionID, title: "Verify", status: "doing")
        let messages = [request, ChatMessage(id: "unrelated", user: false, content: "Another message")]
        let lock = NSLock()
        var historyReads = 0
        func raw<T: Encodable>(_ value: T) throws -> Any {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        }
        MockProtocol.respond = { request in
            let path = request.url!.path
            if path == "/api/v1/nodes/register-device" { return (201, Data()) }
            XCTAssertEqual(request.httpMethod, "GET", "Opening a task must not create a session")
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (503, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                return (200, HostExample.workspace(["bots": try raw([bot]), "sessions": try raw([conversation]),
                    "nodes": [["node_id": localID, "name": "Phone", "online": true, "engines": []]],
                    "tasks": [], "skills": [], "workers": []]))
            case "/api/v1/bots/" + botID + "/sessions":
                return (200, MockProtocol.json(["items": try raw([conversation])]))
            case "/api/v1/sessions/" + sessionID + "/messages":
                lock.withLock { historyReads += 1 }
                return (200, MockProtocol.json(["items": try raw(messages)]))
            default: XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let state = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                             notificationTransport: MockProtocol.session(), storage: storage)
        await state.restore()
        await state.setSceneActive(false)
        XCTAssertEqual(state.conversations.first?.messages, [])
        await state.openTask(task)
        XCTAssertEqual(lock.withLock { historyReads }, 1)
        XCTAssertEqual(state.navigationRequest?.conversation, sessionID)
        XCTAssertEqual(state.searchMessageJump?.messageID, messageID)
        XCTAssertEqual(state.conversations.first?.messages.map(\.id), [messageID, "unrelated"])
    }

    @MainActor func testDirectedQueueOwnershipAndSources() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .en
        let state = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await state.startPreview(includeFeedback: true)
        let sessionID = "feedback-review-chat"
        func message(_ id: String) -> ChatMessage? {
            state.conversations.first { $0.id == sessionID }?.messages.first { $0.id == id }
        }
        let collab = try XCTUnwrap(message("feedback-collaboration"))
        XCTAssertFalse(collab.allowsQueuedActions)
        var failure = collab
        failure.status = "failed"
        XCTAssertFalse(failure.allowsRetry)
        failure.source = .init(kind: "forward", channel: "wechat")
        XCTAssertTrue(failure.allowsRetry)
        failure.source = nil
        XCTAssertTrue(failure.allowsRetry)
        XCTAssertEqual(collab.source?.label(p), "From Delivery assistant")
        await state.cancelQueuedMessage(sessionID: sessionID, messageID: collab.id)
        await state.interruptQueuedMessage(sessionID: sessionID, messageID: collab.id, observedTurn: nil)
        XCTAssertEqual(message(collab.id)?.status, "queued")
        XCTAssertTrue(message("feedback-forward")?.allowsQueuedActions == true)
        for (channel, expected) in [("feishu", "Feishu"), ("wechat", "WeCom"), ("webhook", "Webhook"), ("session", "another chat")] {
            let wire = MockProtocol.json(["id": "m", "role": "user", "content": "Hello", "status": "queued", "source": ["kind": "forward", "channel": channel]])
            let forward = try JSONDecoder().decode(ChatMessage.self, from: wire)
            XCTAssertTrue(forward.allowsQueuedActions)
            XCTAssertEqual(forward.source?.label(p), "From " + expected)
        }
        await state.cancelQueuedMessage(sessionID: sessionID, messageID: "feedback-forward")
        XCTAssertNil(message("feedback-forward"))
    }

    @MainActor func testDeltaDomainAndSessionRequestsWithExpiredCursorFallback() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let vault = MemoryStore()
        vault.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let auth = AuthService(gateway: gateway, store: vault, transport: MockProtocol.session())
        let repo = Repository(auth: auth)
        let lock = NSLock()
        var requests: [String] = []
        var expire = false
        let full: [String: Any] = [
            "cursor": "c1", "bots": [], "skills": [], "tasks": [], "workers": [], "connectors": [],
            "nodes": [["node_id": "node", "name": "Device", "online": false, "engines": []]],
            "sessions": [["id": "a", "bot_id": "b"], ["id": "b", "bot_id": "b", "chat_engine": "codex"]]
        ]
        MockProtocol.respond = { request in
            let path = request.url!.path + (request.url!.query.map { "?" + $0 } ?? "")
            lock.withLock { requests.append(path) }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/workspace?message_limit=48": return (200, MockProtocol.json(full))
            case "/api/v1/workspace/delta?since=c1&message_limit=48&domains=nodes":
                return (200, MockProtocol.json(["cursor": "c2",
                    "tasks": [["id": "other-domain", "title": "Task update", "status": "todo"]],
                    "nodes": [["node_id": "node", "name": "Device", "online": true, "engines": []]]]))
            case "/api/v1/workspace/delta?since=c2&message_limit=48&session_ids=a":
                return (200, MockProtocol.json(["cursor": "c3", "session_ids": ["a"], "sessions": [["id": "a", "bot_id": "b", "chat_engine": "agy", "messages": [["id": "reply", "role": "assistant", "content": "Answer"]]]]]))
            case "/api/v1/workspace/delta?since=c3&message_limit=48&session_ids=b":
                if lock.withLock({ expire }) { return (200, MockProtocol.json(["resync_required": true])) }
                return (200, MockProtocol.json(["cursor": "c4", "session_ids": ["b"], "sessions": []]))
            default: XCTFail("Unexpected request: \(path)"); return (500, Data())
            }
        }
        _ = try await auth.restore()
        let initial = try await repo.load()
        let online = try await repo.loadChanges(from: initial, refreshNodes: true)
        XCTAssertEqual(initial.sessions, online.sessions)
        XCTAssertEqual(online.nodes.first?.online, true)
        XCTAssertEqual(online.tasks.map(\.id), ["other-domain"])
        let updated = try await repo.loadChanges(from: online, sessionIDs: ["a"])
        XCTAssertEqual(updated.sessions.first { $0.id == "a" }?.messages.first?.content, "Answer")
        XCTAssertEqual(updated.sessions.first { $0.id == "a" }?.chatEngine, "agy")
        XCTAssertEqual(updated.sessions.first { $0.id == "b" }?.chatEngine, "codex")
        XCTAssertEqual(updated.sessions.first { $0.id == "b" }, initial.sessions.first { $0.id == "b" })
        XCTAssertEqual(updated.nodes, online.nodes)
        XCTAssertEqual(updated.tasks, online.tasks)
        XCTAssertEqual(lock.withLock { requests }, [
            "/api/me", "/api/v1/workspace?message_limit=48", "/api/v1/workspace/delta?since=c1&message_limit=48&domains=nodes", "/api/v1/workspace/delta?since=c2&message_limit=48&session_ids=a"
        ])
        let deleted = try await repo.loadChanges(from: updated, sessionIDs: ["b"])
        XCTAssertEqual(deleted.sessions.map(\.id), ["a"])
        lock.withLock { expire = true }
        let fallback = try await repo.loadChanges(from: updated, sessionIDs: ["b"])
        XCTAssertEqual(fallback, initial)
        XCTAssertEqual(lock.withLock { requests.filter { $0 == "/api/v1/workspace?message_limit=48" }.count }, 2)
    }

    @MainActor func testLiveStreamBubbleRendersOnEnteringConversation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: preferences, store: MemoryStore(), storage: storage)
        try await AuthAcceptance.preparePreview(app)
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let created = await app.newConversation(bot.id)
        let id = try XCTUnwrap(created)
        await app.uploadAttachments([.init(bytes: Data("fixture".utf8), filename: "fixture.txt", mime: "text/plain")], botID: bot.id, sessionID: id)
        func event(_ kind: String, _ seq: Int, _ delta: String = "") throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": String(seq + 1), "type": "chat.stream." + kind,
                "user_id": "preview", "resource_type": "session", "resource_id": id,
                "occurred_at": Conversation.now(), "payload": [
                    "session_id": id, "bot_id": bot.id, "turn_id": "fixture-turn", "seq": seq, "delta": delta
                ]
            ]))
        }
        await app.receiveWorkspaceEvent(try event("start", 0))
        await app.receiveWorkspaceEvent(try event("delta", 1, "Cross-device live "))
        XCTAssertEqual(app.conversations.first { $0.id == id }?.status, "running")
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for style in [UIUserInterfaceStyle.light, .dark] {
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: NavigationStack { BotChat(bot: bot, requestedSession: id) }
                .environmentObject(preferences).environmentObject(app).environment(\.locale, preferences.locale)
                .environment(\.scenePhase, .active).preferredColorScheme(style == .dark ? .dark : .light))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(550))
            XCTAssertEqual(app.activeConversation, id)
            await app.receiveWorkspaceEvent(try event("delta", 2, "streaming reply."))
            await app.receiveWorkspaceEvent(try event("delta", 2, "unexpected duplicate"))
            XCTAssertEqual(app.liveChatStreams.message(for: id)?.content, "Cross-device live streaming reply.")
            try await Task.sleep(for: .milliseconds(600))
            window.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let attachment = XCTAttachment(image: image)
            attachment.name = style == .light ? "Sync stream light" : "Sync stream dark"
            attachment.lifetime = .keepAlways
            add(attachment)
        }
    }


    @MainActor func testSSEUsesDeltaAndTextChunksDoNotRequestWorkspace() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let preferences = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let vault = MemoryStore()
        vault.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let nodeID = DeviceIdentity.id(installation: preferences.installationID, origin: gateway.origin, subject: "fixture")
        let lock = NSLock()
        var requests: [String] = []
        let localNode: [String: Any] = ["node_id": nodeID, "name": "Local", "online": true, "engines": []]
        MockProtocol.respond = { req in
            let path = req.url!.path + (req.url!.query.map { "?" + $0 } ?? "")
            lock.withLock { requests.append(path) }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device": return (200, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "\(AppFixture.workspace)?message_limit=30":
                let bot = Bot(id: HostExample.bot, name: "Bot")
                let bots = try JSONSerialization.jsonObject(with: JSONEncoder().encode([bot]))
                return (200, HostExample.workspace(["cursor": "c1", "bots": bots, "skills": [], "tasks": [],
                    "workers": [], "connectors": [], "nodes": [localNode], "sessions": [["id": "s", "bot_id": HostExample.bot], ["id": "other", "bot_id": HostExample.bot]]]))
            case "\(AppFixture.workspace)/delta?since=c1&domains=profile,tasks,onboarding,nodes,bots&message_limit=30":
                return (200, HostExample.workspace(["cursor": "c2", "nodes": [localNode], "bots": [["id": HostExample.bot, "name": "Bot"]]]))
            case "\(AppFixture.workspace)/delta?since=c2&message_limit=30&session_ids=s":
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "c3", "session_ids": ["s"], "sessions": [["id": "s", "bot_id": HostExample.bot, "status": "running", "chat_engine": "agy", "active_turn_id": "turn"]]]))
            case "\(AppFixture.workspace)/delta?since=c3&message_limit=30&session_ids=s":
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "c4", "session_ids": ["s"], "sessions": [["id": "s", "bot_id": HostExample.bot, "chat_engine": "agy",
                    "messages": [["id": "reply", "role": "assistant", "content": "hello world", "turn_id": "turn"]]]]]))
            case "\(AppFixture.workspace)/delta?since=c4&message_limit=30&domains=tasks", "\(AppFixture.workspace)/delta?since=c5&message_limit=30&domains=tasks":
                let active = path.contains("since=c4")
                let task = WorkspaceTask(id: "w", bot_id: HostExample.bot, session_id: "s", title: "Review", status: "doing")
                let rows = try JSONSerialization.jsonObject(with: JSONEncoder().encode(active ? [task] : []))
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": active ? "c5" : "c6", "tasks": rows]))
            case "\(AppFixture.workspace)/delta?since=c6&message_limit=30&session_ids=archived":
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "c7", "session_ids": ["archived"],
                    "sessions": [["id": "archived", "bot_id": HostExample.bot, "title": "Earlier research"]]]))
            case "\(AppFixture.workspace)/delta?since=c7&domains=tasks,onboarding,nodes,bots&message_limit=30":
                let bots = try JSONSerialization.jsonObject(with: JSONEncoder().encode([Bot(id: HostExample.bot, name: "Bot"), Bot(id: HostExample.other, name: "Design assistant")]))
                return (200, HostExample.workspace(["cursor": "c8", "bots": bots, "nodes": [localNode]]))
            default: XCTFail("Unexpected request: \(path)"); return (500, Data())
            }
        }
        let app = AppState(preferences: preferences, gateway: gateway, store: vault, transport: MockProtocol.session(),
            notificationTransport: HostStream.session(), storage: storage)
        // Hold the ready handshake until the initial cursor is installed.
        await app.setSceneActive(false)
        await app.restore()
        XCTAssertEqual(app.workspace.cursor, "c1")
        await app.setSceneActive(true)
        let node = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "1", "type": "node.updated", "resource_type": "node", "resource_id": nodeID,
            "user_id": "account", "occurred_at": Conversation.now(), "payload": [:]
        ]))
        for _ in 0..<60 where !app.notificationReady { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertTrue(app.notificationReady)
        // Page entry and the ready handshake share one three-domain delta.
        for _ in 0..<5 { app.requestSync(workspace: true, transfers: false, refreshNodes: true) }
        await app.receiveWorkspaceEvent(node)
        for _ in 0..<60 where app.workspace.cursor != "c2" { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.workspace.cursor, "c2")
        XCTAssertEqual(Set(app.conversations.map(\.id)), ["s", "other"])
        await app.receiveWorkspaceEvent(try streamEvent("start", 0, bot: "other"))
        XCTAssertNil(app.liveChatStreams.entries["s"])
        var foreign = try streamEvent("start", 0, bot: HostExample.bot)
        foreign.user_id = "other"
        await app.receiveWorkspaceEvent(foreign)
        XCTAssertNil(app.liveChatStreams.entries["s"])
        await app.receiveWorkspaceEvent(try streamEvent("start", 0, bot: HostExample.bot))
        for _ in 0..<60 where app.workspace.cursor != "c3" { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.status, "running")
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.chatEngine, "agy")
        await app.receiveWorkspaceEvent(try streamEvent("delta", 1, delta: "hello ", bot: HostExample.bot))
        await app.receiveWorkspaceEvent(try streamEvent("delta", 2, delta: "world", bot: HostExample.bot))
        await app.receiveWorkspaceEvent(try streamEvent("delta", 2, delta: "world", bot: HostExample.bot))
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertEqual(app.liveChatStreams.message(for: "s")?.content, "hello world")
        XCTAssertEqual(lock.withLock { requests.filter { $0 == "/api/v1/workspace/streams" }.count }, 1)
        XCTAssertEqual(lock.withLock { requests.filter { $0.hasPrefix(AppFixture.workspace) || $0 == "/api/v1/workspace/streams" }.count }, 4)
        await app.receiveWorkspaceEvent(try streamEvent("end", 3, bot: HostExample.bot))
        for _ in 0..<60 where app.workspace.cursor != "c4" { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertNil(app.liveChatStreams.message(for: "s"))
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.messages.map(\.content), ["hello world"])
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.chatEngine, "agy")
        XCTAssertEqual(Set(app.conversations.map(\.id)), ["s", "other"])
        XCTAssertEqual(lock.withLock { requests.filter { $0 == "\(AppFixture.workspace)?message_limit=30" }.count }, 1)
        for (kind, resource, cursor) in [("task", "p", "c5"), ("item", "w", "c6")] {
            let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": kind == "task" ? "8" : "9", "type": kind + ".updated", "resource_type": kind, "resource_id": resource,
                "user_id": "account", "occurred_at": Conversation.now(), "payload": ["operation": "update", "worker_id": "w"]
            ]))
            await app.receiveWorkspaceEvent(event)
            for _ in 0..<60 where app.workspace.cursor != cursor { try await Task.sleep(for: .milliseconds(50)) }
            XCTAssertEqual(app.workspace.cursor, cursor)
            XCTAssertEqual(app.workspace.tasks.map(\.id), kind == "task" ? ["w"] : [])
        }
        try await app.prepareSourceConversation(HostExample.bot, sessionID: "archived")
        XCTAssertTrue(app.conversations.contains { $0.id == "archived" && $0.botID == HostExample.bot })
        XCTAssertEqual(lock.withLock { requests.filter { $0 == "\(AppFixture.workspace)?message_limit=30" }.count }, 1)
        let botEvent = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "10", "type": "bot.created", "resource_type": "bot", "resource_id": HostExample.other,
            "user_id": "account", "occurred_at": Conversation.now(), "payload": [:]
        ]))
        await app.receiveWorkspaceEvent(botEvent)
        for _ in 0..<60 where app.workspace.cursor != "c8" { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(app.workspace.bots.map(\.id), [HostExample.bot, HostExample.other])
        await app.setSceneActive(false)
    }

}

final class NavigationIconTests: XCTestCase {
    @MainActor func testAllNavigationIconsLoadAsVectorTemplatesFromMainBundle() throws {
        let expected: [Area: NavigationIcon] = [
            .bots: .chats, .tasks: .tasks, .skills: .skills, .mcp: .mcp, .nodes: .devices,
            .notifications: .notifications, .schedules: .schedules, .me: .me
        ]
        XCTAssertEqual(Set(expected.keys), Set(Area.allCases))
        for area in Area.allCases {
            XCTAssertEqual(area.icon, expected[area])
        }
        for icon in NavigationIcon.allCases {
            let image = try XCTUnwrap(UIImage(named: icon.rawValue, in: Bundle.main, compatibleWith: nil), icon.rawValue)
            XCTAssertEqual(image.renderingMode, .alwaysTemplate, icon.rawValue)
            XCTAssertEqual(image.size, CGSize(width: 24, height: 24), icon.rawValue)
        }
    }
}

final class GlobalSearchTests: XCTestCase {
    func testRiverUsesRemainingPaneAndCappedOpticalWidth() {
        let phone = CGSize(width: 393, height: 598)
        XCTAssertEqual(RiverScene.lookout.layout(in: phone, focused: false).width, 216)
        XCTAssertEqual(RiverScene.lookout.layout(in: phone, focused: true).width, 166)
        XCTAssertEqual(RiverScene.crossing.layout(in: phone, focused: false).width, 203)
        XCTAssertEqual(RiverScene.call.layout(in: CGSize(width: 1024, height: 1000), focused: false).width, 259)
        XCTAssertEqual(RiverScene.drift.layout(in: CGSize(width: 390, height: 160), focused: true).width, 0)
        XCTAssertEqual(RiverScene.summit.layout(in: CGSize(width: 130, height: 800), focused: false).width, 0)
    }

    func testSearchGroupSwitchPreservesFiltersAndCounts() {
        var request = SearchRequest(query: "河", scope: .tasks, botID: "test", channel: .feishu)
        XCTAssertTrue(request.filtered)
        XCTAssertEqual(request.grouped, SearchRequest(query: "河", botID: "test", channel: .feishu))
        request = SearchRequest(query: request.query)
        XCTAssertFalse(request.filtered)
        let result = SearchResponse(query: "河", terms: ["河"], scope: "all", counts: ["messages": 23, "sessions": 2, "tasks": 1])
        XCTAssertEqual(SearchScope.allCases.map(result.count), [26, 23, 2, 1])
    }

    @MainActor func testAllTasksIncludesPersonalHistoryWhenOpenProjectionIsEmpty() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let state = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await state.startPreview(emptyPanels: true)
        state.workspace.tasks = []
        let empty = try await state.loadTaskList(nil)
        XCTAssertTrue(empty.isEmpty)
        try XCTUnwrap(state.endpoint as? PreviewRepository).history = [.init(id: "old", title: "Past", status: "done", code: "T-021")]
        let linked = await state.linkedTask("T-021")
        XCTAssertEqual(linked?.id, "old")
        let missing = await state.linkedTask("T-999")
        XCTAssertNil(missing)
        XCTAssertTrue(state.workspace.tasks.isEmpty)
        let history = try await state.loadTaskList(nil)
        XCTAssertEqual(history.first?.id, "old")
        let new = WorkspaceTask(id: "incoming", title: "New", status: "todo")
        let fetched = history + [new]
        XCTAssertTrue(TaskFilter.open.rows(active: [], fetched: fetched, query: "").isEmpty)
        XCTAssertTrue(TaskFilter.open.rows(active: [], fetched: fetched, query: "Past").isEmpty)
        let synced = WorkspaceTask(id: "synced", title: "Newer", status: "todo")
        XCTAssertEqual(TaskFilter.open.rows(active: [synced], fetched: fetched, query: "").map(\.id), ["synced"])
    }

    @MainActor func testPhoneTabsPlaceNotificationsBeforeMeWithConsistentMetadata() {
        XCTAssertEqual(Area.phoneTabs, [.bots, .nodes, .notifications, .me])
        XCTAssertFalse(Area.tabletAreas.contains(.notifications))
        XCTAssertEqual(Area.tabletAreas, [.bots, .nodes, .tasks, .skills, .mcp])
        XCTAssertEqual(Area.tabletAreas.map(\.phoneTab), [.bots, .nodes, .me, .me, .me])
        XCTAssertEqual(Area.phoneTabs.map(\.phoneTab), Area.phoneTabs)
        XCTAssertFalse(TaskFilter.needsYou.includes(WorkspaceTask(id: "running", title: "", status: "doing")))
        XCTAssertFalse(TaskFilter.needsYou.includes(WorkspaceTask(id: "waiting", title: "", status: "needs-you")))
        XCTAssertEqual(TaskFilter.active.map(\.rawValue), ["needs-you", "doing", "todo", "planned"])
        XCTAssertFalse(TaskFilter.needsYou.includes(WorkspaceTask(id: "legacy", title: "Legacy", status: "blocked")))
        XCTAssertTrue(TaskFilter.doing.includes(WorkspaceTask(id: "legacy", title: "Legacy", status: "blocked")))
        XCTAssertEqual(Area.notifications.icon, .notifications)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        prefs.language = .zh
        XCTAssertEqual(Area.phoneTabs.map { $0.label(prefs) }, ["对话", "设备", "通知", "我的"])
        prefs.language = .en
        XCTAssertEqual(Area.phoneTabs.map { $0.label(prefs) }, ["Chats", "Devices", "Notifications", "Me"])
    }

    func testUnicodeScalarOffsetsAndDefensiveFallback() throws {
        let text = "😀飞书 12小时"
        XCTAssertEqual(searchTextPieces(text, ranges: [.init(start: 1, end: 3), .init(start: 4, end: 8)]),
                       [.init(text: "😀", matched: false), .init(text: "飞书", matched: true),
                        .init(text: " ", matched: false), .init(text: "12小时", matched: true)])
        let decomposed = "👨‍👩‍👧‍👦e\u{301}"
        XCTAssertEqual(searchTextPieces(decomposed, ranges: [.init(start: 7, end: 9)]).last?.text, "e\u{301}")
        for ranges: [SearchRange] in [
            [.init(start: -1, end: 2)], [.init(start: 3, end: 2)], [.init(start: 1, end: 9)],
            [.init(start: 1, end: 4), .init(start: 3, end: 5)], [.init(start: 4, end: 5), .init(start: 1, end: 2)]
        ] {
            XCTAssertEqual(searchTextPieces(text, ranges: ranges), [.init(text: text, matched: false)])
        }
        let invalid = try JSONDecoder().decode([SearchRange].self, from: Data("[{\"start\":\"bad\",\"end\":2},null]".utf8))
        XCTAssertEqual(searchTextPieces(text, ranges: invalid), [.init(text: text, matched: false)])
        let raw = "<script>😀飞书</script>"
        XCTAssertEqual(searchTextPieces(raw, ranges: [.init(start: 9, end: 11)]).map(\.text).joined(), raw)
    }

    func testRequestUsesScalarLimitsAndLiteralEncoding() throws {
        XCTAssertFalse(SearchRequest(query: "   ").valid)
        XCTAssertFalse(SearchRequest(query: "a\0b").valid)
        XCTAssertEqual(SearchRequest(query: " \u{200B} ").trimmed, "\u{200B}")
        XCTAssertNotEqual(SearchRequest(query: "é"), SearchRequest(query: "e\u{301}"))
        XCTAssertTrue(SearchRequest(query: " " + String(repeating: "😀", count: 200) + "\n").valid)
        XCTAssertFalse(SearchRequest(query: String(repeating: "e\u{301}", count: 101)).valid)
        let request = SearchRequest(query: "  A+B 飞书 %_\\  ", scope: .messages, channel: .manual)
        let items = try XCTUnwrap(URLComponents(string: request.path)?.queryItems)
        let params = Dictionary(uniqueKeysWithValues: items.map { ($0.name, $0.value ?? "") })
        XCTAssertEqual(params["q"], "A+B 飞书 %_\\")
        XCTAssertEqual(params["scope"], "messages")
        XCTAssertEqual(params["connector_kind"], "manual")
        XCTAssertNil(params["bot_id"])
        XCTAssertFalse(SearchRequest(query: "x").path.contains("connector_kind="))
        XCTAssertTrue(request.path.contains("%2B"))
    }

    @MainActor func testPreviewSearchAllScopesFiltersAndExactNavigation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        await app.startPreview(includeGlobalSearch: true)
        let before = app.conversations.count
        XCTAssertTrue(app.sidebarConversations(for: "preview-member").contains(where: { $0.id == "preview-search-history" }))
        XCTAssertFalse(app.sidebarConversations(for: "preview-manager").contains(where: { $0.id == "preview-search-closed" }))
        let query = try await app.searchWorkspace(.init(query: "飞书 12小时"))
        XCTAssertEqual(query.messages.count, 3)
        XCTAssertEqual(query.tasks.count, 2)
        XCTAssertEqual(Set(query.tasks.map(\.id)), ["preview-search-task","preview-canceled"])
        let first = try XCTUnwrap(query.messages.first)
        XCTAssertEqual(first.snippet.unicodeScalars.first, "😀")
        XCTAssertEqual(searchTextPieces(first.snippet, ranges: first.highlights).filter(\.matched).map(\.text), ["飞书", "12小时"])
        let sessionHits = try await app.searchWorkspace(.init(query: prefs.chinese ? "飞书 12小时" : "Feishu release", scope: .sessions))
        XCTAssertEqual(sessionHits.sessions.count, 3)
        XCTAssertEqual(sessionHits.counts["messages"], 0)
        let english = try await app.searchWorkspace(.init(query: "FEISHU RELEASE", scope: .messages, limit: 1))
        XCTAssertEqual(english.messages.count, 1)
        XCTAssertEqual(english.counts["messages"], 3)
        XCTAssertEqual(english.counts["tasks"], 0)
        XCTAssertEqual(english.has_more["messages"], true)
        let member = try await app.searchWorkspace(.init(query: "FEISHU RELEASE", botID: "preview-manager", channel: .feishu))
        XCTAssertEqual(member.messages.map(\.id), ["preview-search-closed-message"])
        XCTAssertNotNil(member.messages.first?.closed_at)
        XCTAssertEqual(member.tasks.map(\.id), ["preview-search-task"])
        let other = try await app.searchWorkspace(.init(query: "FEISHU RELEASE", botID: "preview-member"))
        XCTAssertTrue(other.tasks.isEmpty)
        let manual = try await app.searchWorkspace(.init(query: "飞书 12小时", scope: .messages, channel: .manual))
        XCTAssertEqual(Set(manual.messages.map(\.id)), ["preview-search-current-message", "preview-search-history-message"])
        let historic: SearchTarget = .conversation(botID: "preview-member", sessionID: "preview-search-history", messageID: "preview-search-history-message")
        try await app.prepareSearchTarget(historic)
        XCTAssertTrue(app.sidebarConversations(for: "preview-member").contains(where: { $0.id == "preview-search-history" }))
        try await app.prepareSearchTarget(.conversation(botID: "preview-manager", sessionID: "preview-search-closed", messageID: nil))
        XCTAssertTrue(app.sidebarConversations(for: "preview-manager").contains(where: { $0.id == "preview-search-closed" }))
        XCTAssertEqual(app.conversations.count, before)
        for (code, status) in [("t-009", "done"), ("T-10001", "canceled")] {
            let results = try await app.searchWorkspace(.init(query: code, scope: .tasks))
            XCTAssertEqual(results.tasks.count, 1)
            let row = try XCTUnwrap(results.tasks.first)
            XCTAssertEqual(row.matched_field, "code")
            let resolved = try await app.prepareSearchTarget(.task(id: row.id))
            XCTAssertEqual(resolved?.status, status)
            XCTAssertTrue(app.workspace.tasks.isEmpty)
        }
        let padded = try await app.searchWorkspace(.init(query: "T-9"))
        XCTAssertTrue(padded.tasks.isEmpty)
        do {
            try await app.prepareSearchTarget(.conversation(botID: "preview-member", sessionID: "preview-search-history", messageID: "missing"))
            XCTFail("Missing result must not navigate")
        } catch SkiffError.http(404, _) {}
        XCTAssertEqual(app.conversations.count, before)
    }

    @MainActor func testMessageWindowAndReadReceipt() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "", expiresAt: .distantFuture, origin: gateway.origin)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                           transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        var chat = Conversation(id: "s", botID: "b", unread: 1)
        chat.revision = 10
        app.conversations = [chat]
        app.activeConversation = "s"
        let lock = NSLock()
        var unavailable = true
        var reads: [String] = []
        MockProtocol.respond = { request in
            let params = query(request.url?.query ?? "")
            if request.url?.path == "/api/v1/sessions/s/read" {
                XCTAssertEqual(request.httpMethod, "POST")
                lock.withLock { reads.append(params["through_revision"] ?? "") }
                return (200, MockProtocol.json(["id":"s", "bot_id":"b", "revision":11, "last_read_at":"2026-01-01T12:00:00Z"]))
            }
            XCTAssertEqual(request.url?.path, "/api/v1/sessions/s/messages")
            XCTAssertEqual(params["message_limit"], "48")
            let id: String
            var page: [String:Any] = [:]
            if params["message_id"] == "target" {
                id = "target"
                page["next_before_cursor"] = "p3"
                page["next_after_cursor"] = "p9"
            } else if params["before_cursor"] == "p3" {
                id = "earlier"
            } else if params["after_cursor"] == "p9" {
                id = "newer"
            } else {
                XCTAssertEqual(params.count, 1)
                if lock.withLock({ unavailable }) { return (503, Data()) }
                id = "latest"
            }
            page["items"] = [["id":id, "session_id":"s", "role":"assistant", "content":id],
                             ["id":"wrong", "session_id":"other", "role":"assistant", "content":"wrong"]]
            return (200, MockProtocol.json(page))
        }
        defer { MockProtocol.respond = nil }
        try await app.loadHistory("s", through: "target")
        try await app.loadHistory("s", before: "p3")
        try await app.loadHistory("s", after: "p9")
        XCTAssertEqual(app.conversations.first?.visibleHistory.messages.map(\.id), ["earlier","target","newer"])
        XCTAssertTrue(app.conversations.first?.messages.isEmpty == true)
        do { try await app.showLatest("s"); XCTFail("A failed load must preserve the current page") }
        catch SkiffError.http(503, _) {}
        XCTAssertNotNil(app.conversations.first?.window)
        XCTAssertTrue(lock.withLock { reads.isEmpty })
        lock.withLock { unavailable = false }
        try await app.showLatest("s")
        XCTAssertNil(app.conversations.first?.window)
        XCTAssertEqual(app.conversations.first?.messages.map(\.id), ["latest"])
        XCTAssertEqual(lock.withLock { reads }, ["10"])
        XCTAssertEqual(app.conversations.first?.revision, 11)
        XCTAssertEqual(app.conversations.first?.last_read_at, "2026-01-01T12:00:00Z")
        XCTAssertFalse(app.conversations.first?.unread == true)
    }

    @MainActor func testAuthenticatedSearchAndUnloadedHistoryWireContract() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let botID = String(repeating: "a", count: 32), sessionID = String(repeating: "b", count: 32)
        let taskID = String(repeating: "c", count: 32), messageID = String(repeating: "d", count: 32)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let old = ISO8601DateFormatter().string(from: .now.addingTimeInterval(-72 * 3600))
        var closed = Conversation(id: sessionID, botID: botID, title: "Feishu release", lastMessageAt: old)
        closed.closed_at = old; closed.connector_kind = .feishu
        let bot = Bot(id: botID, name: "Member")
        let message = ChatMessage(id: messageID, user: false, content: "😀Feishu release")
        let search = SearchResponse(query: "Feishu release", terms: ["Feishu","release"], scope: "messages",
            messages: [.init(message_id: messageID, session_id: sessionID, session_title: closed.title,
                             bot_id: botID, bot_name: "Member", role: "assistant", connector_kind: .feishu,
                             closed_at: old, snippet: message.content, highlights: [.init(start: 1, end: 7), .init(start: 8, end: 15)], created_at: old)],
            counts: ["messages": 1, "sessions": 0, "tasks": 0])
        let lock = NSLock()
        var deleted = false
        var historyReads = 0
        var pushRequests: [String] = []
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            if path == "/api/v1/nodes/register-device" { return (201, Data()) }
            if path.hasPrefix("/push/v1/devices/") {
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
                if request.httpMethod == "POST" {
                    let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                    XCTAssertEqual(fields["app_id"] as? String, "skiff")
                    XCTAssertEqual(fields["push_token"] as? String, "abcd")
                    XCTAssertEqual(fields["channel"] as? String, "apns")
                    XCTAssertNil(fields["user_id"])
                } else {
                    XCTAssertEqual(request.httpMethod, "DELETE")
                    XCTAssertEqual(request.url?.query, "app_id=skiff")
                }
                lock.withLock { pushRequests.append(request.httpMethod ?? "") }
                return (204, Data())
            }
            if path == "/api/logout" { return (204, Data()) }
            XCTAssertEqual(request.httpMethod, "GET", "Search navigation must not create a session")
            if path.hasPrefix("/api/") { XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture") }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":"account"]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/notifications/stream": return (503, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                var snapshot: [String:Any] = ["bots":try JSONSerialization.jsonObject(with: JSONEncoder().encode([bot])),
                    "nodes":[["node_id":localID,"name":"Phone","online":true,"engines":[]]]]
                for key in ["tasks","skills","workers","sessions"] { snapshot[key] = [] }
                return (200, HostExample.workspace(snapshot))
            case "/api/v1/search":
                XCTAssertEqual(query(URLComponents(url: request.url!, resolvingAgainstBaseURL: false)?.percentEncodedQuery ?? "")["q"], "Feishu release")
                XCTAssertEqual(query(request.url?.query ?? "")["connector_kind"], "feishu")
                return (200, try JSONEncoder().encode(search))
            case "/api/v1/bots/" + botID + "/sessions":
                return (200, MockProtocol.json(["items":try JSONSerialization.jsonObject(with: JSONEncoder().encode([closed]))]))
            case "/api/v1/sessions/" + sessionID + "/messages":
                let (read, gone) = lock.withLock { historyReads += 1; return (historyReads, deleted) }
                let expected = read <= 2 ? ["message_limit":"48","message_id":messageID] : ["message_limit":"48"]
                XCTAssertEqual(query(request.url?.query ?? ""), expected)
                if gone { return (404, MockProtocol.json(["error":"not found"])) }
                return (200, MockProtocol.json(["items":try JSONSerialization.jsonObject(with: JSONEncoder().encode([message]))]))
            case "/api/v1/tasks":
                XCTAssertEqual(query(request.url?.query ?? ""), ["status":"all", "task_id":taskID])
                if lock.withLock({ deleted }) { return (200, MockProtocol.json(["tasks":[]])) }
                return (200, MockProtocol.json(["tasks":[["id":taskID,"title":"Roadmap","status":"done","code":"T-001"]]]))
            default: XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        await app.setSceneActive(false)
        XCTAssertTrue(app.conversations.isEmpty)
        let response = try await app.searchWorkspace(.init(query: " Feishu release ", scope: .messages, botID: botID, channel: .feishu))
        XCTAssertEqual(response.messages.first?.message_id, messageID)
        let target: SearchTarget = .conversation(botID: botID, sessionID: sessionID, messageID: messageID)
        try await app.prepareSearchTarget(target)
        XCTAssertEqual(app.conversations.map(\.id), [sessionID])
        XCTAssertEqual(app.conversations.first?.messages.map(\.id), [messageID])
        XCTAssertNotNil(app.conversations.first?.closed_at)
        XCTAssertTrue(app.sidebarConversations(for: botID).contains(where: { $0.id == sessionID }))
        let resolvedTask = try await app.prepareSearchTarget(.task(id: taskID))
        XCTAssertEqual(resolvedTask?.code, "T-001")
        XCTAssertTrue(app.workspace.tasks.isEmpty)
        lock.withLock { deleted = true }
        do {
            try await app.prepareSearchTarget(.task(id: taskID))
            XCTFail("Empty lookup must invalidate the result")
        } catch SkiffError.http(404, _) {}
        do {
            try await app.prepareSearchTarget(target)
            XCTFail("A cached but deleted result cannot open")
        } catch SkiffError.http(404, _) {}
        XCTAssertEqual(lock.withLock { historyReads }, 2)
        XCTAssertEqual(app.conversations.count, 1)
        lock.withLock { deleted = false }
        await app.setSceneActive(true)
        await app.navigatePush("skiff://bot/\(botID)/session/\(sessionID)")
        XCTAssertEqual(app.navigationRequest, Destination(id: botID, conversation: sessionID))
        lock.withLock { deleted = true }
        await app.navigatePush("skiff://bot/\(botID)/session/\(sessionID)")
        XCTAssertEqual(app.navigationRequest, Destination(id: "", conversation: nil))
        await app.registerPushToken(Data([0xab, 0xcd]))?.value
        await app.registerPushToken(Data([0xab, 0xcd]))?.value
        await app.signOut()
        XCTAssertEqual(lock.withLock { pushRequests }, ["POST", "DELETE"])
        XCTAssertFalse(app.signedIn)
    }

    func testPreviewLongExcerptAndOverlappingMatches() {
        let raw = String(repeating: "中", count: 180) + "😀Feishu release" + String(repeating: "后", count: 200)
        let (snippet, highlights) = PreviewWorkspaceSearch.excerpt(raw, terms: ["FEISHU", "release", "shu"])
        XCTAssertLessThanOrEqual(snippet.unicodeScalars.count, 160)
        XCTAssertTrue(snippet.hasPrefix("…") && snippet.hasSuffix("…"))
        XCTAssertEqual(searchTextPieces(snippet, ranges: highlights).filter(\.matched).map(\.text), ["Feishu", "release"])
    }

    @MainActor func testStage2WorkspaceActionSeparationAndAttention() throws {
        let json = MockProtocol.json([
            "kind": "workspace-action",
            "workspace_action": [
                "proposal_id": "prop-1",
                "action": "update_skill",
                "target_id": "skill-docs",
                "affected_members": ["艾拉", "交付助手"]
            ],
            "worker_decision": [
                "worker_id": "prop-1",
                "question_id": "prop-1",
                "kind": "decision",
                "title": "确认工作台配置",
                "summary": "「技术文档」",
                "options": [["id": "confirm", "label": "确认", "style": "primary"], ["id": "cancel", "label": "取消"]]
            ]
        ])
        let card = try JSONDecoder().decode(QuestionCard.self, from: json)
        XCTAssertEqual(card.workspace_action?.proposal_id, "prop-1")
        XCTAssertEqual(card.workspace_action?.affected_members, ["艾拉", "交付助手"])

        var message = ChatMessage(id: "msg-prop-1", user: false, content: "")
        message.question_card = card
        XCTAssertNotNil(message.workspaceAction)
        XCTAssertNil(message.workerDecision, "workspace_action cards must stay strictly separated from device worker_decision cards")
        XCTAssertTrue(message.pendingCard)

        var conversation = Conversation(id: "sess-1", botID: "bot-1", title: "Config", needsYou: true)
        conversation.messages = [message]
        XCTAssertEqual(conversation.pendingWorkspaceActions.map(\.id), ["msg-prop-1"])
        XCTAssertTrue(conversation.pendingWorkerDecisions.isEmpty)
        XCTAssertEqual(conversation.pendingCard?.id, "msg-prop-1")
        XCTAssertEqual(conversation.attentionEntries(collaborations: [], chinese: true).map(\.title), ["修改技能"])
        XCTAssertEqual(conversation.attentionEntries(collaborations: [], chinese: false).map(\.title), ["Update skill"])
    }

    @MainActor func testStage2WorkspaceActionRemoteEndpointsAnd409Handling() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        prefs.language = .zh
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let botID = HostExample.bot, sessionID = "sess-stage2", msgID = "msg-wa"
        let action = WorkspaceAction(proposal_id: "prop-remote", action: "disable_device_agent", target_id: "agent-1", affected_members: ["交付助手"])
        var cardMsg = ChatMessage(id: msgID, user: false, content: "")
        cardMsg.question_card = QuestionCard(kind: "workspace-action", title: "确认工作台配置", name: "", description: "「Mac」「Codex」",
                                             fields: [], workspace_action: action)
        cardMsg.question_card?.task_id = "task"; cardMsg.question_card?.activity_id = msgID
        var convo = Conversation(id: sessionID, botID: botID, title: "Config", needsYou: true)
        convo.messages = [cardMsg]
        let encodedBots = try JSONSerialization.jsonObject(with: JSONEncoder().encode([Bot(id: botID, name: "Member")]))
        let encodedSessions = try JSONSerialization.jsonObject(with: JSONEncoder().encode([convo]))

        let lock = NSLock()
        var responseMode = "busy" // "busy" -> "expired" -> "confirm"
        var calledPaths: [String] = []
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            if path == "/api/v1/nodes/register-device" { return (201, Data()) }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (503, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                return (200, HostExample.workspace([
                    "cursor": "10",
                    "bots": encodedBots,
                    "sessions": encodedSessions,
                    "nodes": [["node_id": localID, "name": "Phone", "online": true, "engines": []]],
                    "tasks": [], "skills": [], "workers": []
                ]))
            case "/api/v1/sessions/" + sessionID + "/workspace-action":
                XCTAssertEqual(request.httpMethod, "POST")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(fields["task_id"], "task")
                XCTAssertEqual(fields["activity_id"], msgID)
                lock.withLock { calledPaths.append(path) }
                let mode = lock.withLock { responseMode }
                if mode == "busy" {
                    return (409, MockProtocol.json(["code": "ACTIVE_WORKERS_EXIST", "error": "ACTIVE_WORKERS_EXIST"]))
                } else if mode == "expired" {
                    return (409, MockProtocol.json(["status": "expired", "error": "Configuration changed"]))
                }
                return (200, MockProtocol.json(["status": "confirmed"]))
            default:
                XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }

        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        await app.setSceneActive(false)
        app.activeConversation = sessionID

        // 1) 409 ACTIVE_WORKERS_EXIST retains pending card and reports clear message
        let busyErr = await app.answerWorkspaceAction(sessionID: sessionID, messageID: msgID, action: action, choice: "confirm")
        XCTAssertEqual(busyErr, "设备智能体仍有任务执行，请等待结束或先停止执行。")
        XCTAssertNil(app.conversations.first?.messages.first?.card_status)

        // 2) 409 expired transitions card authoritatively to "expired"
        lock.withLock { responseMode = "expired" }
        let expiredErr = await app.answerWorkspaceAction(sessionID: sessionID, messageID: msgID, action: action, choice: "confirm")
        XCTAssertEqual(expiredErr, "配置已变化，确认卡已失效，请重新提出。")
        XCTAssertEqual(app.conversations.first?.messages.first?.card_status, "expired")
        XCTAssertEqual(lock.withLock { calledPaths.count }, 2)
    }

    @MainActor func testPreviewRejectsCrossBoundWorkspaceDecisionAndPreservesSibling() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let state = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await state.startPreview(includeStage2: true)
        let id = "session-workspace-stage2"
        let index = try XCTUnwrap(state.conversations.firstIndex { $0.id == id })
        let message = try XCTUnwrap(state.conversations[index].messages.last)
        let action = try XCTUnwrap(message.workspaceAction)
        XCTAssertEqual(message.decisionTaskID, "task-preview-config")
        XCTAssertEqual(message.activityID, message.id)
        var sibling = message
        sibling.id = "second"
        sibling.question_card?.activity_id = sibling.id
        state.conversations[index].messages.append(sibling)
        var stale = message
        stale.question_card?.task_id = "other"
        do {
            try await state.endpoint.answerWorkspace(state, sessionID: id, message: stale, action: action, choice: "confirm")
            XCTFail("Mismatched task must not be applied")
        } catch SkiffError.invalidInput {}
        let result = await state.answerWorkspaceAction(sessionID: id, messageID: message.id, action: action, choice: "cancel")
        XCTAssertNil(result)
        let chat = state.conversations[index]
        XCTAssertTrue(chat.needs_you)
        XCTAssertEqual(chat.pendingWorkspaceActions.map(\.id), [sibling.id])
        XCTAssertEqual(state.workspace.tasks.first { $0.id == "task-preview-config" }?.activities.first?.status, "canceled")
    }

    @MainActor func testStage2PreviewTasksActivitiesActionsAndWorkspaceCards() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        prefs.language = .zh
        let state = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        await state.startPreview(includeStage2: true)

        let indTasks = state.workspace.tasks
        XCTAssertEqual(indTasks.count, 6)
        XCTAssertEqual(Set(indTasks.compactMap(\.session_id)), ["session-workspace-stage2"])

        // All 3 nested activity types + independent unlinked activities
        let nestedTypes = Set(indTasks.flatMap(\.activities).map(\.activity_type))
        XCTAssertEqual(nestedTypes, Set(["device_run", "collaboration", "needs_you"]))

        // Past history loading
        let historyBefore = try await state.loadTaskList(.done)
        XCTAssertEqual(historyBefore.map(\.id), ["task-preview-history"])

        // Edit task
        let editErr = await state.editTask("task-preview-docs", title: "整理上线检查清单", summary: "全部检查已汇总。")
        XCTAssertNil(editErr)
        let conflict = await state.editTask("task-preview-docs", version: 1, title: "Obsolete", summary: "")
        XCTAssertNotNil(conflict)
        XCTAssertEqual(state.workspace.tasks.first(where: { $0.id == "task-preview-docs" })?.title, "整理上线检查清单")

        // Complete task moves it out of active into history
        let completeErr = await state.completeTask("task-preview-docs")
        XCTAssertNil(completeErr)
        let historyAfterComplete = try await state.loadTaskList(.done)
        XCTAssertTrue(historyAfterComplete.contains { $0.id == "task-preview-docs" && $0.status == "done" })

        // Cancel task with active device_run keeps worker running and emits 5s warning toast
        let cancelErr = await state.cancelTask("task-preview-release")
        XCTAssertNil(cancelErr)
        XCTAssertTrue(state.workspace.workers.first(where: { $0.id == "worker-stage2-run" })?.active == true)
        XCTAssertTrue(state.operationToasts.contains { $0.title.contains("设备仍在执行") && $0.displayDurationMs == 5000 })

        // Workspace action preview samples: 409 busy conflict, 409 expired, confirm, cancel
        let disableAction = try XCTUnwrap(state.conversations.first(where: { $0.id == "session-stage2-disable" })?.messages.last?.workspaceAction)
        let busyErr = await state.answerWorkspaceAction(sessionID: "session-stage2-disable", messageID: "workspace-stage2-disable", action: disableAction, choice: "confirm")
        XCTAssertEqual(busyErr, "设备智能体仍有任务执行，请等待结束或先停止执行。")
        XCTAssertNil(state.conversations.first(where: { $0.id == "session-stage2-disable" })?.messages.last?.card_status)

        let expiredAction = try XCTUnwrap(state.conversations.first(where: { $0.id == "session-stage2-expired" })?.messages.last?.workspaceAction)
        let expErr = await state.answerWorkspaceAction(sessionID: "session-stage2-expired", messageID: "workspace-stage2-expired", action: expiredAction, choice: "confirm")
        XCTAssertEqual(expErr, "配置已变化，确认卡已失效，请重新提出。")
        XCTAssertEqual(state.conversations.first(where: { $0.id == "session-stage2-expired" })?.messages.last?.card_status, "expired")

        let updateAction = try XCTUnwrap(state.conversations.first(where: { $0.id == "session-workspace-stage2" })?.messages.last?.workspaceAction)
        let confirmErr = await state.answerWorkspaceAction(sessionID: "session-workspace-stage2", messageID: "workspace-stage2-update", action: updateAction, choice: "confirm")
        XCTAssertNil(confirmErr)
        XCTAssertEqual(state.conversations.first(where: { $0.id == "session-workspace-stage2" })?.messages.last?.card_status, "confirmed")

        let deleteAction = try XCTUnwrap(state.conversations.first(where: { $0.id == "session-stage2-delete" })?.messages.last?.workspaceAction)
        let cancelCardErr = await state.answerWorkspaceAction(sessionID: "session-stage2-delete", messageID: "workspace-stage2-delete", action: deleteAction, choice: "cancel")
        XCTAssertNil(cancelCardErr)
        XCTAssertEqual(state.conversations.first(where: { $0.id == "session-stage2-delete" })?.messages.last?.card_status, "canceled")

        // Task & activity jump to source session
        await state.openTask(indTasks[4])
        XCTAssertEqual(state.navigationRequest?.conversation, "session-workspace-stage2")
    }

    @MainActor func testStage2SSETaskUpdatedRefreshesTasksDomainAndHistoryRevision() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")

        let lock = NSLock()
        var deltaQueries: [String] = []
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            if path == "/api/v1/nodes/register-device" { return (201, Data()) }
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams": []]))
            case "/notifications/stream": return (503, Data())
            case AppFixture.workspace:
                return (200, HostExample.workspace([
                    "cursor": "1",
                    "bots": [], "sessions": [], "tasks": [], "skills": [], "workers": [],
                    "nodes": [["node_id": localID, "name": "Phone", "online": true, "engines": []]]
                ]))
            case AppFixture.workspace + "/delta":
                lock.withLock { deltaQueries.append(request.url?.query ?? "") }
                return (200, MockProtocol.json(["host_schema_version": 1, "cursor": "2", "tasks": []]))
            default:
                XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }

        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        for resource in ["task", "item"] {
            let revBefore = app.taskRevision
            let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": "evt-" + resource, "type": resource + ".updated", "user_id": "account",
                "resource_type": resource, "resource_id": "t1", "occurred_at": "2026-12-10T01:00:00Z", "payload": [:]
            ]))
            XCTAssertTrue(event.refreshesTasks)
            lock.withLock { deltaQueries.removeAll() }
            await app.receiveWorkspaceEvent(event)
            for _ in 0..<40 where app.taskRevision == revBefore {
                try await Task.sleep(for: .milliseconds(50))
            }
            XCTAssertGreaterThan(app.taskRevision, revBefore)
            XCTAssertTrue(lock.withLock { deltaQueries.contains { $0.contains("domains=tasks") } })
        }
        await app.setSceneActive(false)
    }
}

final class ApprovalContractTests: XCTestCase {
    func testPartialPendingPagePreservesOlderNotifications() {
        let notices = (0...100).map { id in
            UserNotification(id: String(id), kind: "notice", title: "", title_en: "", message: "", message_en: "",
                             error_code: "", resource_type: "", resource_id: "", resource_name: "", retry_action: "",
                             retry_payload: [:], status: "pending", attempts: 1, created_at: "", updated_at: "")
        }
        var page = NotificationPage(notifications: Array(notices.prefix(100)), pending_count: 101)
        XCTAssertEqual(page.mergingPending(with: notices), notices)
        page.pending_count = 100
        XCTAssertEqual(page.mergingPending(with: notices), page.notifications)
    }

    @MainActor func testPersonalTaskCreationAndCompletionRequests() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: UUID().uuidString, email: "", expiresAt: .distantFuture, origin: gateway.origin)
        let repo = Repository(auth: AuthService(gateway: gateway, store: store, transport: MockProtocol.session()))
        _ = try await repo.auth.restore()
        MockProtocol.respond = { request in
            let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
            var row: [String: Any] = ["id": "t", "code": "T-009", "title": "Review", "status": "planned",
                                      "has_active_workers": true, "version": 9]
            switch request.url?.path {
            case "/api/v1/tasks":
                XCTAssertEqual(request.httpMethod, "POST")
                XCTAssertEqual(fields["title"] as? String, "Review")
                XCTAssertEqual(Set(fields.keys), ["title","status","client_request_id"])
                return (201, MockProtocol.json(row))
            case "/api/v1/tasks/T-009":
                XCTAssertEqual(request.httpMethod, "PATCH")
                XCTAssertEqual(fields["expected_version"] as? Int, 9)
                XCTAssertEqual(Set(fields.keys), ["status", "expected_version"])
                row["status"] = try XCTUnwrap(fields["status"] as? String)
            default: throw URLError(.unsupportedURL)
            }
            return (200, MockProtocol.json(row))
        }
        defer { MockProtocol.respond = nil }
        let created = try await repo.createTask(title: "Review")
        let done = try await repo.completeTask(created.code, version: created.version)
        XCTAssertFalse(done.task.isActive)
        XCTAssertTrue(done.has_active_workers)
        XCTAssertEqual(done.task.code, created.code)
    }

    func testNullableTaskAndActivityProjection() throws {
        let data = MockProtocol.json(["id": "personal", "code": "T-001", "title": "Review", "status": "doing",
            "schedule_id": NSNull(), "bot_id":"", "session_id":"", "epoch":4,
            "activities": [["id": "m", "task_id": "personal", "activity_id": "m", "activity_type": "needs_you", "message_id": "source",
                "decision_kind": "agent-approval", "approval_id": "a", "status": "allowed", "expires_at": "2032-01-01T00:00:00Z"]]])
        let row = try JSONDecoder().decode(WorkspaceTask.self, from: data)
        XCTAssertNil(row.schedule_id); XCTAssertEqual(row.epoch, 4); XCTAssertEqual(row.bot_id, "")
        XCTAssertEqual(row.activities.first?.activity_id, "m")
        XCTAssertEqual(row.activities.first?.message_id, "source")
        XCTAssertEqual(row.activities.first?.approval_id, "a")
        XCTAssertEqual(row.activities.first?.decision_kind, "agent-approval")
        XCTAssertEqual(row.activities.first?.status, "allowed")
        XCTAssertTrue(row.isActive)
        XCTAssertEqual(row.session_id, "")
    }

    func testLegacyTaskDecisionFieldsWithoutOptions() throws {
        let data = Data(#"""
        {"id":"s","bot_id":"b","messages":[{"id":"m","role":"assistant","content":"","question_card":{
            "kind":"item-decision","task_id":"t","activity_id":"m","fields":[
                {"id":"a","label":"A","mode":"single"},{"id":"b","label":"B","mode":"multiple","options":null}
            ]}}]}
        """#.utf8)
        let chat = try JSONDecoder().decode(Conversation.self, from: data)
        XCTAssertEqual(chat.messages.first?.question_card?.fields.map(\.options), [[], []])
    }

    func testDecisionIdentityAndDeadlines() throws {
        let deadline = Date(timeIntervalSince1970: 2_000_000_000)
        var message = ChatMessage(id: "m", user: false, content: "")
        for kind in ["worker-decision", "workspace-action", "item-decision", "execution-route", "agent-approval"] {
            let bytes = MockProtocol.json(["kind": kind, "activity_id": "m", "task_id": "task", "approval_id": "a",
                "expires_at": deadline.ISO8601Format()])
            message.question_card = try JSONDecoder().decode(QuestionCard.self, from: bytes)
            let fields = try message.decisionFields(["confirm": false])
            XCTAssertEqual(fields["task_id"] as? String, "task")
            XCTAssertEqual(fields["activity_id"] as? String, "m")
        }
        let before = deadline.addingTimeInterval(-1)
        XCTAssertEqual(message.approvalState(online: true, submitting: false, now: before), .pending)
        XCTAssertEqual(message.approvalState(online: true, submitting: false, now: deadline), .expired)
        XCTAssertEqual(message.approvalState(online: false, submitting: false, now: before), .offline)
        XCTAssertEqual(message.approvalState(online: true, submitting: true, now: before), .submitting)
        message.question_card?.task_id = nil
        XCTAssertEqual(message.approvalState(online: true, submitting: false, now: before), .invalid)
        XCTAssertThrowsError(try message.decisionFields([:]))
        message.question_card?.task_id = "item"
        let fields = try message.decisionFields(["decision": "Yes"])
        XCTAssertEqual(fields["task_id"] as? String, "item")
        XCTAssertEqual(fields["activity_id"] as? String, "m")
    }

    @MainActor func testApprovalReceiptsConflictAndIndependentEvents() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        let account = AuthSession(token: UUID().uuidString, email: "", expiresAt: .distantFuture, origin: gateway.origin)
        store.session = account
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let cards: [[String: Any]] = (1...4).map { n in
            ["id": "m\(n)", "role": "assistant", "content": "Request", "turn_id": "live",
             "question_card": ["kind": "agent-approval", "task_id": "task", "activity_id": "m\(n)",
                               "approval_id": "a\(n)", "expires_at": Date.now.addingTimeInterval(120).ISO8601Format()]]
        }
        var writes = 0
        var reads = 0
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            switch path {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case AppFixture.workspace, AppFixture.workspace + "/delta":
                let bot: [String: Any] = ["id": HostExample.bot, "name": "Pai", "persona": ""]
                let chat: [String: Any] = ["id": "s", "bot_id": HostExample.bot, "active_turn_id": "live", "messages": cards, "needs_you": true]
                let other: [String: Any] = ["id": "other", "bot_id": HostExample.bot, "needs_you": true, "messages": [
                    ["id": "item-card", "role": "assistant", "content": "", "question_card":
                        ["kind": "item-decision", "task_id": "item", "activity_id": "item-card", "version": 3]]
                ]]
                return (200, HostExample.workspace(["bots": [bot], "sessions": [chat, other],
                    "nodes": [["node_id": localID, "name": "Phone", "online": true, "engines": []]],
                    "tasks": [], "skills": [], "workers": []]))
            case "/api/v1/tasks/item":
                XCTAssertEqual(request.httpMethod, "PATCH")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                XCTAssertEqual(fields["expected_version"] as? Int, 3)
                XCTAssertEqual(fields["task_id"] as? String, "item")
                XCTAssertEqual(fields["activity_id"] as? String, "item-card")
                XCTAssertEqual(fields["decision"] as? String, fields["status"] as? String == "done" ? "Yes" : "")
                return (200, Data())
            case "/api/v1/sessions/s/approvals/a1", "/api/v1/sessions/s/approvals/a2", "/api/v1/sessions/s/approvals/a3":
                writes += 1
                XCTAssertEqual(request.httpMethod, "POST")
                XCTAssertEqual(path, "/api/v1/sessions/s/approvals/a\(writes)")
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertEqual(fields, ["task_id": "task", "activity_id": "m\(writes)", "decision": writes == 2 ? "deny" : "allow"])
                if writes == 3 { return (409, MockProtocol.json(["error": "conflict"])) }
                return (200, MockProtocol.json(["task_id": "task", "activity_id": "m\(writes)",
                    "approval_id": "a\(writes)", "status": writes == 1 ? "allowed" : "denied"]))
            case "/api/v1/sessions/s/messages":
                reads += 1
                XCTAssertEqual(query(request.url?.query ?? "")["message_id"], "m3")
                var updated = cards[2]; updated["card_status"] = "expired"
                return (200, MockProtocol.json(["items": [updated]]))
            default: XCTFail("Unexpected path: " + path); return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        await app.restore()
        let chat = try XCTUnwrap(app.conversations.first(where: { $0.id == "s" }))
        XCTAssertEqual(chat.attentionEntries(collaborations: []).count, 4)
        await app.answerApproval(sessionID: chat.id, message: chat.messages[0], decision: "allow")
        XCTAssertEqual(writes, 0)
        await app.handleNotificationSignal(.ready, session: account)
        for i in 0...2 {
            await app.answerApproval(sessionID: chat.id, message: chat.messages[i], decision: i == 1 ? "deny" : "allow")
        }
        XCTAssertEqual(writes, 3); XCTAssertEqual(reads, 1)
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.messages.compactMap(\.card_status), ["allowed", "denied", "expired"])
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.attentionEntries(collaborations: []).map(\.id), ["m4"])
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "type": "question.updated", "event_id": "e", "resource_type": "session", "resource_id": "s",
            "user_id": "account", "occurred_at": "", "payload": ["task_id": "task", "activity_id": "m4", "status": "denied"]]))
        await app.receiveWorkspaceEvent(event)
        await app.receiveWorkspaceEvent(event)
        XCTAssertEqual(app.conversations.first(where: { $0.id == "s" })?.messages.last?.card_status, "denied")
        XCTAssertTrue(app.approvalRequests.isEmpty)
        let index = try XCTUnwrap(app.conversations.firstIndex(where: { $0.id == "s" }))
        let earlier = try XCTUnwrap(chat.messages.last)
        app.conversations[index].messages.removeLast()
        app.conversations[index].window = .init(history: ChatHistory([earlier]), before: "p6", after: "p7")
        await app.receiveWorkspaceEvent(event)
        XCTAssertEqual(app.conversations[index].message(earlier.id)?.card_status, "denied")
        XCTAssertEqual(app.conversations[index].messages.count, 3)
        let message = try XCTUnwrap(app.conversations.first { $0.id == "other" }?.pendingCard)
        var settled = message
        settled.card_status = "confirmed"
        let stale = await app.answerTask(settled, decision: "", cancel: true)
        XCTAssertFalse(stale)
        let canceled = await app.answerTask(message, decision: "", cancel: true)
        XCTAssertTrue(canceled)
        let answered = await app.answerTask(message, decision: "Yes", cancel: false)
        XCTAssertTrue(answered)
    }
}

final class TaskCodesTests: XCTestCase {
    func testHandoffActivity() throws {
        let data = #"{"id":"a","activity_id":"b","kind":"receipt","created_at":"","created_seq":2,"from_kind":"device","to_kind":"pai","status":"done","description":"","need_callback":false,"receipt_source":"reply"}"#
        let receipt = try JSONDecoder().decode(HandoffCard.self, from: Data(data.utf8))
        XCTAssertEqual(receipt.line(name: "Mac", chinese: true).label, "来自 Mac")
        let first = TaskActivity(id: "a", activity_type: "collaboration", status: "done", summary: "same")
        var second = first
        second.id = "b"
        second.activity_type = "receipt"
        var task = WorkspaceTask(id: "t", title: "same", status: "done", activities: [first, second])
        XCTAssertEqual(task.handoffActivity(receipt.activity_id ?? ""), second)
        XCTAssertEqual(task.handoffActivity("a"), first)
        XCTAssertNil(task.handoffActivity("missing"))
        XCTAssertNil(task.handoffActivity(""))
        task.activities[1].task_id = "other"
        XCTAssertNil(task.handoffActivity("b"))
        task.activities[0].activity_id = "b"
        XCTAssertNil(task.handoffActivity("a"))
        task.activities = [first, first]
        XCTAssertNil(task.handoffActivity("a"))
    }

    func testActionableHandoffs() {
        var question = TaskActivity(id: "decision", activity_type: "needs_you", status: "needs-you", bot_id: "b", session_id: "s")
        question.message_id = "card"
        let device = TaskActivity(id: "run", activity_type: "device_run", status: "waiting_user")
        var task = WorkspaceTask(id: "t", title: "Review", status: "doing", activities: [question, device])
        XCTAssertTrue(TaskFilter.needsYou.includes(task))
        XCTAssertFalse(TaskFilter.doing.includes(task))
        question.expires_at = "2020-01-01T00:00:00Z"
        task.activities = [question, device]
        XCTAssertFalse(TaskFilter.needsYou.includes(task))
        question.expires_at = nil
        question.task_epoch = task.epoch + 1
        task.activities = [question, device]
        XCTAssertFalse(TaskFilter.needsYou.includes(task))
        question.status = "expired"
        task.activities = [question, device]
        XCTAssertTrue(TaskFilter.doing.includes(task))
    }

    @MainActor func testTimelineStatesAndWrapping() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for language in [Language.zh, .en] {
            prefs.language = language
            await app.startPreview(includeStage2: true)
            var task = try XCTUnwrap(app.workspace.tasks.first { $0.code == "T-001" })
            var done = try XCTUnwrap(task.activities.first)
            done.id = "checked"
            done.status = "succeeded"
            done.channel_status = .returned
            done.summary = "FAIL / NO-GO"
            var failed = done
            failed.id = "offline"
            failed.channel_status = .disconnected
            failed.status = "failed"
            failed.session_id = nil
            failed.action_title = prefs.text("检查导航和多语言布局", "Check navigation and multilingual layouts")
            failed.summary = prefs.text("无法连接设备，请检查网络。", "The device could not connect. Please check the network. ") + String(repeating: "longtext", count: 7)
            let decision = TaskActivity(id: "question", activity_type: "needs_you", status: "needs-you",
                                        summary: prefs.text("是否继续执行？", "Continue the review?"),
                                        bot_id: task.bot_id, session_id: task.session_id, updated_at: done.updated_at)
            var receipt = TaskActivity(id: "return", activity_type: "receipt", status: "queued",
                                       bot_id: task.bot_id, session_id: task.session_id, updated_at: done.updated_at)
            receipt.source_bot_name = prefs.text("小满", "Robin")
            receipt.receipt_source = "reply"
            receipt.channel_status = .returned
            var blocked = try JSONDecoder().decode(TaskActivity.self, from: Data(#"{"id":"blocked","activity_type":"device_run","status":"failed","summary":"未找到源码","channel_status":"returned","updated_at":""}"#.utf8))
            XCTAssertEqual(blocked.channel_status, .returned)
            blocked.action_title = prefs.text("核对项目文件", "Review project files")
            task.activities = [done, failed, decision, blocked, receipt]
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                let root = ScrollView { TaskCardView(task: task).padding(10).frame(maxWidth: 740) }
                    .background(SkiffTheme.canvas).environmentObject(prefs).environmentObject(app)
                    .environment(\.locale, prefs.locale)
                window.rootViewController = UIHostingController(rootView: root)
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(300))
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
                }
                let shot = XCTAttachment(image: image)
                shot.name = "matrix-\(language.rawValue)-\(style == .dark ? "dark" : "light")"
                shot.lifetime = .keepAlways
                add(shot)
            }
        }
    }

    func testCodeAndSevenStatesDecodeWithoutDroppingLegacyRows() throws {
        let states = ["planned", "todo", "doing", "needs-you", "blocked", "done", "canceled"]
        let rows = try states.map { status in
            let data = try JSONSerialization.data(withJSONObject: [
                "id": "stable", "status": status,
                "code": "T-001", "title": "Deploy preview", "bot_id": "", "session_id": ""
            ])
            return try JSONDecoder().decode(WorkspaceTask.self, from: data)
        }
        XCTAssertEqual(rows.filter(\.isActive).count, 5)
        XCTAssertEqual(rows.filter(\.isInProgress).count, 3)
        XCTAssertEqual(rows.filter(\.isPlanned).count, 1)
        XCTAssertTrue(rows[0].matches(" t-001 "))
        XCTAssertTrue(rows[0].matches("PREVIEW"))
        XCTAssertFalse(rows[0].matches("t-1"))
        let old = try JSONDecoder().decode(WorkspaceTask.self, from:
            Data(#"{"id":"legacy","title":"Old","status":"future"}"#.utf8))
        XCTAssertEqual(old.id, "legacy")
        XCTAssertEqual(old.code, "")
        XCTAssertTrue(old.isActive)
        XCTAssertFalse(old.isInProgress)
        XCTAssertFalse(old.isPlanned)
        let queue = [
            WorkspaceTask(id: "b", title: "B", status: "planned", created_at: "2026-12-12T10:00:00.1Z"),
            WorkspaceTask(id: "a", title: "A", status: "planned", created_at: "2026-12-12T10:00:00.1Z"),
            WorkspaceTask(id: "c", title: "C", status: "planned", created_at: "2026-12-12T10:00:00Z")
        ]
        XCTAssertEqual(queue.planQueue.map(\.id), ["c", "a", "b"])
    }

    @MainActor func testPreviewStartCancelSearchCreateAndReopen() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        await app.startPreview(includeStage2: true)
        let workers = app.workspace.workers
        XCTAssertEqual(app.workspace.tasks.count, 6)
        XCTAssertEqual(app.workspace.tasks.filter(\.isInProgress).count, 3)
        XCTAssertEqual(app.workspace.tasks.planQueue.map(\.code), ["T-007", "T-006"])
        let plan = try XCTUnwrap(app.workspace.tasks.first { $0.id == "task-preview-plan" })
        let startError = await app.startTask(plan.id, version: plan.version)
        XCTAssertNil(startError)
        let stale = await app.cancelTask(plan.id, version: plan.version)
        XCTAssertNotNil(stale)
        XCTAssertEqual(app.workspace.tasks.first(where: { $0.code == "T-006" })?.status, "doing")
        XCTAssertEqual(app.workspace.tasks.count, 6)
        XCTAssertEqual(app.workspace.workers, workers)
        let cancelError = await app.cancelTask("task-preview-notes")
        XCTAssertNil(cancelError)
        XCTAssertEqual(app.workspace.tasks.count, 5)
        let results = try await app.searchWorkspace(.init(query: "t-007", scope: .tasks))
        let hit = try XCTUnwrap(results.tasks.first)
        XCTAssertEqual(hit.matched_field, "code")
        XCTAssertEqual(hit.code, "T-007")
        let selected = try await app.prepareSearchTarget(.task(id: hit.id))
        XCTAssertEqual(selected?.status, "canceled")
        let history = try await app.loadTaskList(.canceled)
        XCTAssertEqual(history.first?.status, "canceled")
        XCTAssertNotNil(history.first?.closed_at)
        let createError = await app.createTask(title: " Review delivery ", description: "Optional context")
        XCTAssertNil(createError)
        let created = try XCTUnwrap(app.workspace.tasks.first(where: { $0.code == "T-011" }))
        XCTAssertEqual(created.title, "Review delivery")
        XCTAssertTrue(created.isPlanned)
        XCTAssertTrue((created.bot_id ?? "").isEmpty && (created.session_id ?? "").isEmpty)
        let cancelNew = await app.cancelTask(created.id)
        XCTAssertNil(cancelNew)
        await app.refresh()
        let createAgain = await app.createTask(title: "Second", description: "", status: "todo")
        XCTAssertNil(createAgain)
        XCTAssertTrue(app.workspace.tasks.contains { $0.code == "T-012" && $0.status == "todo" })
        let past = try await app.loadTaskList(.done)
        let old = try XCTUnwrap(past.first(where: { $0.code == "T-005" }))
        let reopenError = await app.reopenTask(old.id)
        XCTAssertNil(reopenError)
        let reopened = try XCTUnwrap(app.workspace.tasks.first(where: { $0.id == old.id }))
        XCTAssertEqual(reopened.code, old.code)
        XCTAssertEqual(reopened.epoch, old.epoch + 1)
        XCTAssertEqual(reopened.status, "doing")
        XCTAssertNil(reopened.closed_at)
    }

    @MainActor func testRepositoryTaskPathsAndTopLevelMutationResponses() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let repo = Repository(auth: AuthService(gateway: gateway, store: store, transport: MockProtocol.session()))
        _ = try await repo.auth.restore()
        MockProtocol.respond = { request in
            let url = try XCTUnwrap(request.url)
            let status: String
            let code: String
            switch (request.httpMethod, url.path) {
            case ("GET", "/api/v1/tasks"):
                let params = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
                XCTAssertEqual(params?.first { $0.name == "status" }?.value, "all")
                XCTAssertEqual(params?.first { $0.name == "task_code" }?.value, "t-007")
                XCTAssertEqual(params?.first { $0.name == "task_id" }?.value, "fixture-id")
                return (200, MockProtocol.json(["tasks": [
                    ["id": "fixture-id", "code": "T-007", "title": "Notes", "status": "canceled"]
                ]]))
            case ("POST", "/api/v1/tasks"):
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                XCTAssertNotNil(fields["client_request_id"].flatMap(UUID.init(uuidString:)))
                XCTAssertEqual(fields.filter { $0.key != "client_request_id" }, ["title": "New", "description": "Optional", "status": "planned"])
                status = "planned"; code = "T-011"
            case ("POST", "/api/v1/tasks/t-007/start"), ("POST", "/api/v1/tasks/t-007/reopen"):
                status = "doing"; code = "T-007"
            case ("PATCH", "/api/v1/tasks/t-007"):
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: Any])
                status = try XCTUnwrap(fields["status"] as? String); code = "T-007"
            default: throw URLError(.unsupportedURL)
            }
            return (code == "T-011" ? 201 : 200, MockProtocol.json([
                "id": "fixture-id", "code": code, "title": "New", "status": status,
                "has_active_workers": status == "canceled"
            ]))
        }
        defer { MockProtocol.respond = nil }
        let projection = try await repo.tasks(status: "all", taskCode: "t-007", taskID: "fixture-id")
        XCTAssertEqual(projection.tasks.first?.code, "T-007")
        let created = try await repo.createTask(title: "New", description: "Optional")
        XCTAssertEqual(created.code, "T-011")
        XCTAssertTrue(created.isPlanned)
        let started = try await repo.startTask("t-007")
        XCTAssertEqual(started.task.code, "T-007")
        XCTAssertEqual(started.task.status, "doing")
        XCTAssertFalse(started.has_active_workers)
        let canceled = try await repo.cancelTask("t-007")
        XCTAssertEqual(canceled.task.status, "canceled")
        XCTAssertTrue(canceled.has_active_workers)
        let reopened = try await repo.reopenTask(id: "t-007")
        XCTAssertEqual(reopened.task.code, "T-007")
        XCTAssertEqual(reopened.task.status, "doing")
        let completed = try await repo.completeTask("t-007")
        XCTAssertEqual(completed.task.status, "done")
        let patched = try await repo.updateTask("t-007", status: "todo")
        XCTAssertEqual(patched.task.status, "todo")
    }
}

final class TaskReopenTests: XCTestCase {
    @MainActor func testReopenRepositoryContractForBothTerminalStatuses() async throws {
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let repo = Repository(auth: AuthService(gateway: gateway, store: store, transport: MockProtocol.session()))
        _ = try await repo.auth.restore()
        let lock = NSLock()
        var paths: [String] = []
        MockProtocol.respond = { request in
            let path = request.url?.path ?? ""
            lock.withLock { paths.append(path) }
            XCTAssertEqual(request.httpMethod, "POST")
            let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
            let done = path == "/api/v1/tasks/task-done/reopen"
            XCTAssertEqual(fields, done ? [:] : ["summary": "Resume"])
            return (200, MockProtocol.json([
                "id": done ? "task-done" : "task-canceled", "title": "Task",
                "summary": done ? "Original" : "Resume", "status": "doing",
                "updated_at": "2026-12-10T05:00:00Z", "closed_at": NSNull(),
                "has_active_workers": !done, "activities": []
            ]))
        }
        defer { MockProtocol.respond = nil }
        let done = try await repo.reopenTask(id: "task-done")
        let canceled = try await repo.reopenTask(id: "task-canceled", summary: "Resume")
        XCTAssertEqual(lock.withLock { paths }, ["/api/v1/tasks/task-done/reopen", "/api/v1/tasks/task-canceled/reopen"])
        XCTAssertEqual(done.task.summary, "Original")
        XCTAssertEqual(canceled.task.summary, "Resume")
        XCTAssertFalse(done.has_active_workers)
        XCTAssertTrue(canceled.has_active_workers)
        for result in [done, canceled] {
            XCTAssertEqual(result.task.status, "doing")
            XCTAssertNil(result.task.closed_at)
            XCTAssertEqual(result.task.updated_at, "2026-12-10T05:00:00Z")
        }
    }

    @MainActor func testRemoteReopenUpdatesAllProjectionsAndCacheWithoutDuplicateRequests() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        prefs.language = .en
        let store = MemoryStore()
        let gateway = try Gateway(Gateway.local, clientID: Gateway.localClientID)
        store.session = .init(token: "fixture", email: "fixture@example.test", expiresAt: .distantFuture, origin: gateway.origin)
        let localID = DeviceIdentity.id(installation: prefs.installationID, origin: gateway.origin, subject: "fixture")
        let oldStamp = "2026-12-10T01:00:00Z"
        let newStamp = "2026-12-10T05:00:00Z"
        let active = WorkspaceTask(id: "task-active", title: "Active", status: "doing", updated_at: oldStamp)
        let done = WorkspaceTask(id: "task-done", title: "Done", summary: "Old summary", status: "done", updated_at: oldStamp, closed_at: oldStamp)
        let canceled = WorkspaceTask(id: "task-canceled", title: "Canceled", status: "canceled", updated_at: oldStamp, closed_at: oldStamp,
            activities: [.init(id: "run-1", activity_type: "device_run", status: "running")])
        func jsonObject<T: Encodable>(_ value: T) throws -> Any {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        }
        let snapshot = try HostExample.workspace([
            "cursor": "1", "bots": [], "sessions": [], "skills": [], "workers": [],
            "tasks": jsonObject([active]),
            "nodes": [["node_id": localID, "name": "Phone", "online": true, "engines": []]]
        ])
        let lock = NSLock()
        var posts: [String] = []
        var rejectCanceled = true
        var serverRows = [active, done, canceled]
        MockProtocol.respond = { request in
            switch request.url?.path ?? "" {
            case "/api/me": return (200, MockProtocol.json(["subject": "fixture", "user_id": "account"]))
            case "/api/v1/nodes/register-device": return (201, Data())
            case AppFixture.workspace, AppFixture.workspace + "/delta": return (200, snapshot)
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/notifications/stream": return (503, Data())
            case "/api/v1/tasks":
                XCTAssertEqual(request.httpMethod, "GET")
                XCTAssertEqual(request.url?.query, "status=all")
                let rows = lock.withLock { serverRows }
                return (200, try JSONEncoder().encode(TaskProjection(tasks: rows)))
            case "/api/v1/tasks/task-done/reopen", "/api/v1/tasks/task-canceled/reopen":
                XCTAssertEqual(request.httpMethod, "POST")
                let taskID = request.url!.pathComponents[4]
                let fields = try XCTUnwrap(JSONSerialization.jsonObject(with: body(request)) as? [String: String])
                let rejected = lock.withLock {
                    posts.append(taskID)
                    return taskID == canceled.id && rejectCanceled
                }
                if rejected { return (503, Data()) }
                // Keep the first request in flight long enough to exercise double-tap prevention.
                Thread.sleep(forTimeInterval: 0.2)
                let row = lock.withLock {
                    let index = serverRows.firstIndex { $0.id == taskID }!
                    serverRows[index].status = "doing"
                    serverRows[index].closed_at = nil
                    serverRows[index].updated_at = newStamp
                    if let summary = fields["summary"] { serverRows[index].summary = summary }
                    return serverRows[index]
                }
                var result = try XCTUnwrap(jsonObject(row) as? [String: Any])
                result["closed_at"] = NSNull()
                result["has_active_workers"] = taskID == canceled.id
                return (200, MockProtocol.json(result))
            default:
                XCTFail("Unexpected request: \(request.url?.absoluteString ?? "")")
                return (500, Data())
            }
        }
        defer { MockProtocol.respond = nil }
        let app = AppState(preferences: prefs, gateway: gateway, store: store, transport: MockProtocol.session(),
                           notificationTransport: MockProtocol.session(), storage: storage)
        await app.restore()
        await app.setSceneActive(false)
        let firstHistory = try await app.loadTaskList(nil).filter { !$0.isActive }
        XCTAssertEqual(firstHistory, [done, canceled])
        let before = app.workspace
        let beforeRevision = app.taskRevision
        let failed = await app.reopenTask(canceled.id)
        XCTAssertEqual(failed, "Could not save. Try again later.")
        XCTAssertEqual(app.workspace, before)
        XCTAssertEqual(app.taskRevision, beforeRevision)
        XCTAssertTrue(app.taskActionsInFlight.isEmpty)

        let first = Task { await app.reopenTask(done.id) }
        for _ in 0..<20 where !app.taskActionsInFlight.contains(done.id) { await Task.yield() }
        XCTAssertTrue(app.taskActionsInFlight.contains(done.id))
        _ = await app.reopenTask(done.id)
        let firstError = await first.value
        XCTAssertNil(firstError)
        XCTAssertEqual(lock.withLock { posts }, [canceled.id, done.id])
        XCTAssertFalse(app.workspace.tasks.contains { $0.id == canceled.id })
        let reopened = try XCTUnwrap(app.workspace.tasks.first(where: { $0.id == done.id }))
        XCTAssertEqual(reopened.status, "doing")
        XCTAssertEqual(reopened.summary, done.summary)
        XCTAssertNil(reopened.closed_at)
        XCTAssertEqual(reopened.updated_at, newStamp)
        XCTAssertEqual(app.workspace.tasks.first(where: { $0.id == done.id }), reopened)
        XCTAssertGreaterThan(app.taskRevision, beforeRevision)

        lock.withLock { rejectCanceled = false }
        let secondError = await app.reopenTask(canceled.id, summary: "Restarted")
        XCTAssertNil(secondError)
        XCTAssertEqual(app.workspace.tasks.count, 3)
        let second = try XCTUnwrap(app.workspace.tasks.first(where: { $0.id == canceled.id }))
        XCTAssertEqual(second.status, "doing")
        XCTAssertEqual(second.summary, "Restarted")
        XCTAssertNil(second.closed_at)
        XCTAssertEqual(second.activities, canceled.activities)
        XCTAssertEqual(app.workspace.tasks.first(where: { $0.id == canceled.id }), second)
        XCTAssertEqual(Set(app.workspace.tasks.map(\.id)), [active.id, done.id, canceled.id])
        let refreshedHistory = try await app.loadTaskList(nil).filter { !$0.isActive }
        XCTAssertTrue(refreshedHistory.isEmpty)
        XCTAssertTrue(app.taskActionsInFlight.isEmpty)
    }

    @MainActor func testPreviewReopensDoneAndCanceledWithoutStoppingWorker() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        prefs.language = .zh
        let app = AppState(preferences: prefs, store: MemoryStore(), storage: storage)
        await app.startPreview(includeStage2: true)
        let preview = try XCTUnwrap(app.endpoint as? PreviewRepository)
        let done = try XCTUnwrap(preview.history.first)
        let cancelError = await app.cancelTask("task-preview-release")
        XCTAssertNil(cancelError)
        let canceled = try XCTUnwrap(preview.history.first(where: { $0.id == "task-preview-release" }))
        XCTAssertEqual(canceled.status, "canceled")
        XCTAssertNotNil(canceled.closed_at)
        let before = app.workspace
        let missing = await app.reopenTask("missing")
        XCTAssertEqual(missing, "任务已不存在。")
        XCTAssertEqual(app.workspace, before)
        for historical in [done, canceled] {
            let err = await app.reopenTask(historical.id, summary: "继续推进")
            XCTAssertNil(err)
            let task = try XCTUnwrap(app.workspace.tasks.first(where: { $0.id == historical.id }))
            XCTAssertEqual(task.status, "doing")
            XCTAssertNil(task.closed_at)
            XCTAssertEqual(task.summary, "继续推进")
            XCTAssertGreaterThanOrEqual(task.updated_at, historical.updated_at)
            XCTAssertEqual(task.activities, historical.activities)
            XCTAssertEqual(app.workspace.tasks.first(where: { $0.id == task.id }), task)
            XCTAssertFalse(preview.history.contains(where: { $0.id == task.id }))
            XCTAssertEqual(task.epoch, historical.epoch + 1)
        }
        let history = try await app.loadTaskList(nil).filter { !$0.isActive }
        XCTAssertTrue(history.isEmpty)
        XCTAssertTrue(app.workspace.workers.first(where: { $0.id == "worker-stage2-run" })?.active == true)
        XCTAssertTrue(app.operationToasts.contains(where: { $0.title == "任务已重新打开" }))
    }
}

final class PushIntegrationTests: XCTestCase {
    func testPushDeepLinkValidationAndForegroundSuppression() {
        let link = SkiffPushLink("skiff://bot/bot1/session/session1")
        XCTAssertEqual(link, .conversation(bot: "bot1", session: "session1"))
        XCTAssertTrue(link.suppress(activeSession: "session1"))
        XCTAssertFalse(link.suppress(activeSession: "session2"))
        for raw in ["skiff://home", "https://bot/bot1/session/session1", "skiff://bot/bot/session/a%2Fb", "skiff://bot/bot/session/session?x=1"] {
            XCTAssertEqual(SkiffPushLink(raw), .home)
        }
    }
}

final class MemoryUpdateTests: XCTestCase {
    private func row(_ id: String, _ counts: Any, session: String = "s", status: String = "sent") -> [String: Any] {
        ["id": id, "session_id": session, "role": "system", "status": status, "content": "",
         "created_at": "2026-12-25T03:00:00Z", "engine_switch": NSNull(), "memory_update": counts]
    }

    private func compaction(_ id: String) -> [String: Any] {
        var value = row(id, NSNull())
        value["context_compaction"] = ["summarized_messages": 18]
        return value
    }

    func testContextCompaction() throws {
        let invalid: [Any] = [NSNull(), [:], ["unknown": 18], [], "bad", 18, true]
        let counts: [Any] = [NSNull(), 0, -1, 0.5, "18", true, [:], [18]]
        var rows = (invalid + counts.map { ["summarized_messages": $0] }).enumerated().map { index, value in
            var data = compaction("invalid-\(index)")
            data["context_compaction"] = value
            return data
        }
        for status: Any? in [nil, NSNull(), "queued", "failed", "unknown", "Sent"] {
            var data = compaction("status-\(rows.count)")
            data["status"] = status
            rows.append(data)
        }
        var badRole = compaction("bad-role")
        var ordinary = row("ordinary", NSNull())
        ordinary["role"] = nil
        XCTAssertThrowsError(try JSONDecoder().decode(Conversation.self, from: MockProtocol.json([
            "id": "s", "bot_id": "b", "messages": [ordinary]
        ])))
        badRole["role"] = nil
        var badStatus = compaction("bad-status")
        badStatus["status"] = false
        var badMemory = compaction("bad-memory")
        badMemory["memory_update"] = [:]
        rows += [badRole, badStatus, badMemory]
        var other = compaction("other")
        other["session_id"] = "elsewhere"
        var legacy = row("legacy", NSNull())
        legacy["content"] = "Earlier context summarized"
        legacy["context_compaction"] = ["summarized_messages": "18"]
        var assistant = compaction("assistant")
        assistant["role"] = "assistant"
        assistant["content"] = "OK"
        var user = compaction("user")
        user["role"] = "user"
        user["content"] = "已整理较早对话上下文"
        var valid = compaction("first")
        valid["turn_id"] = "discard"
        valid["error"] = "discard"
        valid["content"] = "discard"
        rows += [assistant, other, row("empty", NSNull()), user, legacy, compaction("second"), valid, valid]
        for main in [true, false] {
            let chat = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json([
                "id": "s", "bot_id": "b", "is_main": main, "messages": rows
            ]))
            let messages = chat.messagesWithLiveReply(nil)
            XCTAssertEqual(messages.map(\.id), ["assistant", "first", "legacy", "second", "user"])
            XCTAssertEqual(messages.filter { $0.system && $0.content.isEmpty }.map(\.id), ["first", "second"])
            XCTAssertEqual(messages.first { $0.id == "legacy" }?.content, "Earlier context summarized")
            XCTAssertEqual(chat.realMessages.map(\.content), ["OK", "已整理较早对话上下文"])
            XCTAssertFalse(String(decoding: try JSONEncoder().encode(chat), as: UTF8.self).contains("discard"))
        }
    }

    func testSummariesAndMalformedRows() throws {
        let counts = ["added": 1, "edited": 0, "removed": 2]
        let invalid: [Any] = [NSNull(), "bad", [:], ["added": 1], ["added": 0, "edited": 0, "removed": 0],
                              ["added": 1, "edited": -1, "removed": 0], ["added": 0, "edited": 0.5, "removed": 0],
                              ["added": 1, "edited": "1", "removed": 2] as [String: Any]]
        var rows = invalid.enumerated().map { row("invalid-\($0.offset)", $0.element) }
        var extra = row("d", counts)
        extra["context_compaction"] = ["summarized_messages": 18]
        extra["turn_id"] = "private"
        extra["error"] = "private"
        extra["question_card"] = ["kind": "item-decision", "title": "private"]
        var unexpected = row("unexpected", counts)
        unexpected["content"] = "private"
        rows += [unexpected, row(" ", counts), row("failed", counts, status: "failed"), row("other", counts, session: "other"),
                 row("a", ["added": 1, "edited": 0, "removed": 0]), row("b", ["added": 0, "edited": 1, "removed": 0]),
                 row("c", ["added": 0, "edited": 0, "removed": 2]), extra,
                 row("e", ["added": 1, "edited": 1, "removed": 2, "summary": "private"] as [String: Any])]
        let chat = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(["id": "s", "bot_id": "b", "messages": rows]))
        let messages = chat.messagesWithLiveReply(nil)
        XCTAssertEqual(messages.map(\.id), ["a", "b", "c", "d", "e"])
        XCTAssertTrue(messages.allSatisfy { $0.timestamp == nil && $0.replyTarget == nil })
        XCTAssertNil(chat.pendingCard)
        XCTAssertFalse(String(decoding: try JSONEncoder().encode(chat), as: UTF8.self).contains("private"))
        let updates = messages.compactMap(\.memory_update)
        XCTAssertEqual(updates.map { $0.label(chinese: true) }, ["记忆已更新 · 已添加 1 项", "记忆已更新 · 已更正 1 项", "记忆已更新 · 已移除 2 项",
            "记忆已更新 · 已添加 1 项、已移除 2 项", "记忆已更新 · 已添加 1 项、已更正 1 项、已移除 2 项"])
        XCTAssertEqual(updates.map { $0.label(chinese: false) }, ["Memory updated · 1 added", "Memory updated · 1 edited", "Memory updated · 2 removed",
            "Memory updated · 1 added, 2 removed", "Memory updated · 1 added, 1 edited, 2 removed"])
        XCTAssertEqual(updates.first?.summary(chinese: false), "Memory updated · 1 change")
        XCTAssertEqual(updates.last?.summary(chinese: true), "记忆已更新 · 共变更 4 项")
        XCTAssertEqual(updates.last?.summary(chinese: false), "Memory updated · 4 changes")
    }

    func testMemoryInsertionDoesNotScrollOrDisableStreamFollow() {
        var follow = ChatTimelineFollow()
        XCTAssertFalse(follow.update(.init(viewportHeight: 600, contentHeight: 900, bottomY: 600, rows: 8)))
        XCTAssertFalse(follow.update(.init(viewportHeight: 600, contentHeight: 995, bottomY: 695, rows: 8, updates: 1)))
        XCTAssertFalse(follow.update(.init(viewportHeight: 600, contentHeight: 940, bottomY: 640, rows: 8, updates: 1)))
        XCTAssertTrue(follow.update(.init(viewportHeight: 600, contentHeight: 980, bottomY: 680, rows: 8, updates: 1)))
        XCTAssertTrue(follow.update(.init(viewportHeight: 600, contentHeight: 1100, bottomY: 800, rows: 9, updates: 2)))
    }

    @MainActor func testStreamPagingAndReconnect() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = MemoryStore()
        store.session = .init(token: "fixture", email: "", expiresAt: .distantFuture, origin: Gateway.local)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           store: store, transport: MockProtocol.session(), storage: storage)
        await app.setSceneActive(false)
        app.session = try await app.auth.restore()
        let session = try XCTUnwrap(app.session)
        app.workspace.account = .init(subject: "fixture", user_id: "account")
        app.workspace.bots = [.init(id: "b", name: "Pai")]
        var chat = Conversation(id: "s", botID: "b")
        chat.next_before_cursor = "older"
        chat.messages = [.init(id: "user", user: true, content: "Hello")]
        app.conversations = [chat, Conversation(id: "other", botID: "b")]
        app.activeConversation = "other"
        let counts = ["added": 1, "edited": 0, "removed": 2]
        func event(_ id: String, message: String, field: String, value: [String: Int]) throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": id, "type": "message.created", "user_id": "account", "resource_type": "message",
                "resource_id": message, "occurred_at": Conversation.now(),
                "payload": ["operation": "insert", "session_id": "s", "role": "system",
                            "created_at": "2026-12-25T03:00:00Z", field: value] as [String: Any]
            ]))
        }
        await app.receiveWorkspaceEvent(try event("216", message: "b", field: "memory_update", value: counts))
        await app.receiveWorkspaceEvent(try event("217", message: "m", field: "context_compaction", value: ["summarized_messages": 18]))
        XCTAssertEqual(app.pendingSessions, ["s"])
        XCTAssertEqual(app.lastNotificationEventID, "217")
        XCTAssertEqual(app.chatConversation("s")?.messages, chat.messages)
        await app.receiveWorkspaceEvent(try streamEvent("delta", 1, delta: "Hel"))
        let signal = try XCTUnwrap(app.liveChatStreams.entries["s"]?.signal)
        let update: [String: Any] = ["id": "s", "bot_id": "b", "active_turn_id": "turn", "last_message_preview": "Hello",
                                    "changed_message_ids": ["m", "b"], "messages": [compaction("m"), row("b", counts)]]
        let delta = try JSONDecoder().decode(Repository.Snapshot.self, from: MockProtocol.json(["cursor": "c", "sessions": [update], "session_ids": ["s"]]))
        try await app.applySnapshot(delta.applying(to: app.syncBase), checkedTurns: ["s": "turn"])
        XCTAssertEqual(app.activeConversation, "other")
        XCTAssertTrue(app.chatConversation("other")?.messages.isEmpty == true)
        await app.activateConversation("s")
        var malformed = compaction("bad")
        malformed["role"] = []
        let page = MockProtocol.json(["items": [malformed, compaction("m"), row("b", counts), compaction("a"), compaction("a")]])
        MockProtocol.respond = { request in
            XCTAssertEqual(request.url?.path, "/api/v1/sessions/s/messages")
            XCTAssertTrue(request.url?.query?.contains("before_cursor=older") == true)
            return (200, page)
        }
        defer { MockProtocol.respond = nil }
        try await app.loadHistory("s", before: "older")
        await app.handleNotificationSignal(.disconnected, session: session)
        await app.handleNotificationSignal(.ready, session: session)
        await app.receiveWorkspaceEvent(try event("218", message: "m", field: "context_compaction", value: ["summarized_messages": 18]))
        try await app.applySnapshot(delta.applying(to: app.syncBase), checkedTurns: ["s": "turn"])
        await app.receiveWorkspaceEvent(try streamEvent("delta", 2, delta: "lo"))
        let current = try XCTUnwrap(app.chatConversation("s"))
        let messages = current.messagesWithLiveReply(app.liveChatStreams.message(for: "s"))
        XCTAssertEqual(messages.map(\.id), ["user", "a", "b", "m", "stream-turn"])
        XCTAssertEqual(messages.last?.content, "Hello")
        XCTAssertTrue(app.liveChatStreams.entries["s"]?.signal === signal)
        XCTAssertEqual(current.active_turn_id, "turn")
        XCTAssertFalse(current.unread || current.needs_you)
        XCTAssertEqual(current.last_message_preview, "Hello")
        XCTAssertTrue(app.pendingNotifications.isEmpty)
        await app.resetWorkspace().value
        XCTAssertNil(app.chatConversation("s"))
    }

    @MainActor func testMixedWorkspaceDropsLegacyMemory() throws {
        let marker = UUID().uuidString
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        app.conversations = [Conversation(id: "s", botID: "b", title: "History")]
        app.setDraftText("draft", sessionID: "s")
        let bot: [String: Any] = ["id": "b", "name": "Name", "persona": "", "kind": "member", "skill_ids": ["skill"],
                                  "memory": marker, "memory_change": ["at": marker, "source": "chat"],
                                  "last_memory_upkeep_at": marker]
        let detail = try JSONDecoder().decode(Bot.self, from: MockProtocol.json(bot))
        XCTAssertFalse(String(decoding: try JSONEncoder().encode(detail), as: UTF8.self).contains(marker))
        var full: [String: Any] = ["cursor": "a", "bots": [bot]]
        full["skills"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode([Skill(id: "skill")]))
        for key in ["tasks", "nodes", "workers", "sessions"] { full[key] = [] }
        for data in [full, ["cursor": "b", "bots": [bot]], ["cursor": "c"]] {
            let page = try JSONDecoder().decode(Repository.Snapshot.self, from: MockProtocol.json(data))
            app.workspace = page.applying(to: app.workspace)
            XCTAssertEqual(app.workspace.botDetails["b"]?.skills, ["skill"])
            XCTAssertFalse(String(reflecting: app.syncBase).contains(marker))
        }
        XCTAssertThrowsError(try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "101", "type": "memory.save.status", "user_id": "account", "resource_type": "session",
            "resource_id": "s", "occurred_at": Conversation.now(), "payload": ["summary": marker, "text": marker, "delta": marker]
        ])))
        XCTAssertFalse(storage.defaults.dictionaryRepresentation().description.contains(marker))
        XCTAssertEqual(app.draftText(for: "s"), "draft")
        XCTAssertEqual(app.conversations.first?.title, "History")
    }
}

final class SoftAvatarTests: XCTestCase {
    func testBundleCatalogAndLegacyNormalization() throws {
        let catalog = SoftAvatarCatalog.shared
        XCTAssertNil(Bundle.main.url(forResource: "01-cloudlet", withExtension: "png", subdirectory: "SoftAvatars/avatars"))
        XCTAssertEqual(catalog.legacyMapping.count, 20)
        XCTAssertEqual(Set(catalog.legacyMapping.values).count, 20)
        XCTAssertEqual(catalog.normalize("mascot:A1"), "mascot:cloudlet")
        XCTAssertEqual(catalog.normalize("mascot:H1"), "mascot:cat")
        XCTAssertEqual(catalog.normalize("mascot:T1"), "mascot:panda")
        XCTAssertEqual(catalog.normalize(nil), "mascot:cloudlet")
        XCTAssertEqual(catalog.normalize("unknown"), "mascot:cloudlet")
        for (legacy, canonical) in catalog.legacyMapping {
            XCTAssertEqual(catalog.normalize(legacy), canonical)
            XCTAssertEqual(catalog.data(legacy), catalog.data(canonical))
        }
        let retired = ["scallop", "shroom", "flutter", "wisp", "seraph"].map { "mascot:" + $0 }
        let ids = catalog.assets.map(\.id) + retired
        XCTAssertEqual(Set(ids).count, 32)
        for id in ids {
            XCTAssertEqual(catalog.normalize(id), id)
            let small = try XCTUnwrap(catalog.image(id)?.cgImage)
            let big = try XCTUnwrap(catalog.image(id, highResolution: true)?.cgImage)
            XCTAssertEqual(small.width, 256)
            XCTAssertEqual(small.height, 256)
            XCTAssertEqual(big.width, 512)
            XCTAssertEqual(big.height, 512)
        }
        for entry in catalog.assets {
            let bytes = try XCTUnwrap(catalog.data(entry.id))
            XCTAssertEqual(catalog.transparentScale(entry.id), ["mascot:cat", "mascot:panda", "mascot:dino"].contains(entry.id) ? 1.12 : 1.18)
            XCTAssertTrue(BotAvatarCache.validImage(bytes, filename: entry.filename))
        }
        XCTAssertEqual(catalog.assets.count, 27)
        XCTAssertEqual(catalog.choices(ella: false).count, 26)
        XCTAssertEqual(catalog.assets.filter { catalog.isPai($0.id) }.count, 8)
        XCTAssertEqual(catalog.normalize("mascot:D1"), "mascot:scallop")
        XCTAssertEqual(catalog.transparentScale("mascot:D1"), 1.18)
        XCTAssertEqual(catalog.transparentScale("mascot:H1"), 1.12)
        XCTAssertFalse(catalog.assets.contains { $0.id == "mascot:scallop" })
        XCTAssertEqual(catalog.normalize("mascot:design"), "mascot:design")
        XCTAssertFalse(catalog.choices(ella: false).contains { $0.id == SoftAvatarCatalog.ellaID })
        XCTAssertEqual(catalog.choices(ella: true).first?.id, SoftAvatarCatalog.ellaID)
        XCTAssertEqual(catalog.normalize(SoftAvatarCatalog.ellaID), SoftAvatarCatalog.ellaID)
        let ella = try XCTUnwrap(catalog.image(SoftAvatarCatalog.ellaID)?.cgImage)
        XCTAssertEqual(ella.width, 256)
        XCTAssertEqual(ella.height, 256)
    }

    func testMissingPresetPNGsUseMatchingBundledThumbnail() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".bundle")
        defer { try? FileManager.default.removeItem(at: folder) }
        let target = folder.appendingPathComponent("FlatAvatars")
        try FileManager.default.createDirectory(at: target, withIntermediateDirectories: true)
        for file in ["manifest.json", "fallback.json"] {
            let source = try XCTUnwrap(Bundle.main.resourceURL).appendingPathComponent("FlatAvatars/" + file)
            try FileManager.default.copyItem(at: source, to: target.appendingPathComponent(file))
        }
        let catalog = SoftAvatarCatalog(bundle: try XCTUnwrap(Bundle(url: folder)))
        let coral = try XCTUnwrap(catalog.image("mascot:design"))
        let mango = try XCTUnwrap(catalog.image("mascot:product", highResolution: true))
        XCTAssertEqual(coral.cgImage?.width, 96)
        XCTAssertNotEqual(coral.pngData(), mango.pngData())
    }

    func testPNGCacheValidationAndDiskReuse() async throws {
        let bytes = try XCTUnwrap(SoftAvatarCatalog.shared.data("mascot:cloudlet"))
        func filename(_ bytes: Data) -> String {
            "cloudlet-" + SHA256.hash(data: bytes).map { String(format: "%02x", $0) }.joined() + ".png"
        }
        let name = filename(bytes)
        XCTAssertEqual(BotAvatarCache.mimeType(for: name), "image/png")
        XCTAssertTrue(BotAvatarCache.validImage(bytes, filename: name))
        XCTAssertFalse(BotAvatarCache.validImage(bytes, filename: "cloudlet-" + String(repeating: "0", count: 64) + ".png"))
        XCTAssertFalse(BotAvatarCache.validFilename("../" + name))
        XCTAssertFalse(BotAvatarCache.validFilename(name + "\n"))
        XCTAssertFalse(BotAvatarCache.validFilename("Cloudlet-" + String(repeating: "0", count: 64) + ".png"))
        let invalid = Data(repeating: 0, count: bytes.count)
        XCTAssertFalse(BotAvatarCache.validImage(invalid, filename: filename(invalid)))
        var atLimit = bytes
        atLimit.append(Data(repeating: 0, count: 262_144 - bytes.count))
        XCTAssertTrue(BotAvatarCache.validImage(atLimit, filename: filename(atLimit)))
        atLimit.append(0)
        XCTAssertFalse(BotAvatarCache.validImage(atLimit, filename: filename(atLimit)))
        let historical = "H1-" + String(repeating: "a", count: 64) + ".webp"
        XCTAssertEqual(BotAvatarCache.mimeType(for: historical), "image/webp")
        XCTAssertFalse(BotAvatarCache.validImage(bytes, filename: historical))
        XCTAssertFalse(BotAvatarCache.validFilename("H1.webp"))
        let webp = try XCTUnwrap(Data(base64Encoded: "UklGRkQAAABXRUJQVlA4TDgAAAAvAUAAEB+goG0bhj/b/g0KmbSNf6P9202AkgABkP+LkSQkIGywxf9fWoCz/0NfQDZAmSrMIvofOw=="))
        let webpName = "H1-" + SHA256.hash(data: webp).map { String(format: "%02x", $0) }.joined() + ".webp"
        XCTAssertTrue(BotAvatarCache.validImage(webp, filename: webpName))

        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let cache = BotAvatarCache(directory: root)
        let result = try await cache.data(filename: name) { bytes }
        XCTAssertEqual(result, bytes)
        let persisted = try await BotAvatarCache(directory: root).data(filename: name) { throw SkiffError.invalidResponse }
        XCTAssertEqual(persisted, bytes)
    }

    @MainActor func testJellyPortraitsAtListAndProfileSizes() throws {
        let catalog = SoftAvatarCatalog.shared
        let images = try catalog.assets.map { try XCTUnwrap(catalog.image($0.id)) }
        XCTAssertEqual(Set(images.compactMap { $0.pngData() }).count, images.count)
        XCTAssertEqual(catalog.assets.filter { !catalog.hasOrnament($0.id) }.count, 12)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        for dark in [false, true] {
            let sheet = UIGraphicsImageRenderer(size: CGSize(width: 648, height: 432), format: format).image { context in
                (dark ? UIColor(white: 0.1, alpha: 1) : .white).setFill()
                context.fill(CGRect(x: 0, y: 0, width: 648, height: 432))
                for (index, image) in images.enumerated() {
                    let x = (index % 9) * 72, y = (index / 9) * 144
                    for (offset, size) in [(0, 22), (38, 24), (78, 48)] {
                        let rect = CGRect(x: x + (72 - size) / 2, y: y + offset, width: size, height: size)
                        if size == 48 {
                            UIColor(white: dark ? 0.19 : 0.94, alpha: 1).setFill()
                            context.cgContext.fillEllipse(in: rect)
                        }
                        let scale = size == 48 ? 0.86 : catalog.transparentScale(catalog.assets[index].id)
                        let inset = rect.width * (1 - scale) / 2
                        image.draw(in: rect.insetBy(dx: inset, dy: inset))
                    }
                }
            }
            let attachment = XCTAttachment(image: sheet)
            attachment.name = dark ? "Jelly 22 24 48 dark" : "Jelly 22 24 48 light"
            attachment.lifetime = .keepAlways
            add(attachment)
        }
    }

    @MainActor func testHeaderMotionStreamEnd() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), store: MemoryStore(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.bots.first)
        let id = "header-stream"
        app.conversations = [Conversation(id: id, botID: bot.id, title: "Motion")]
        func event(_ kind: String, _ turn: String, _ seq: Int, status: String = "", delta: String = "") throws -> WorkspaceEvent {
            try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                "event_id": UUID().uuidString, "type": "chat.stream." + kind,
                "user_id": "preview", "resource_type": "session", "resource_id": id,
                "occurred_at": Conversation.now(), "payload": [
                    "session_id": id, "bot_id": bot.id, "turn_id": turn, "seq": seq, "delta": delta, "status": status
                ]
            ]))
        }
        XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
        for status in ["canceled", "failed", "completed"] {
            await app.receiveWorkspaceEvent(try event("start", status, 0))
            XCTAssertEqual(app.headerMotion(for: bot.id), .ponder)
            await app.receiveWorkspaceEvent(try event("delta", status, 1, delta: "reply"))
            XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
            await app.receiveWorkspaceEvent(try event("end", status, 2, status: status))
            XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
        }
        await app.receiveWorkspaceEvent(try event("start", "next", 0))
        await app.receiveWorkspaceEvent(try event("end", "failed", 2, status: "failed"))
        XCTAssertEqual(app.headerMotion(for: bot.id), .ponder)
        app.workspace.workers = [.init(id: "job", bot_id: bot.id, task: "", status: "running", node_id: "n",
                                       engine: "", log_summary: "", session_id: id)]
        await app.receiveWorkspaceEvent(try event("end", "next", 1, status: "failed"))
        XCTAssertEqual(app.headerMotion(for: bot.id), .device)
        app.workspace.workers.removeAll()
        XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
    }
}


final class UserAvatarTests: XCTestCase {
    private func makeTestAvatarPNG(width: Int = 640, height: Int = 480, accent: UIColor = UIColor(red: 0.31, green: 0.37, blue: 0.83, alpha: 1)) -> Data {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: width, height: height), format: format)
        let image = renderer.image { ctx in
            accent.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
            let minSide = CGFloat(min(width, height))
            UIColor(red: 0.90, green: 0.92, blue: 1.0, alpha: 1).setFill()
            let headRadius = minSide * 0.21
            ctx.cgContext.fillEllipse(in: CGRect(
                x: CGFloat(width) / 2 - headRadius,
                y: CGFloat(height) * 0.40 - headRadius,
                width: headRadius * 2,
                height: headRadius * 2
            ))
            UIColor(red: 0.71, green: 0.75, blue: 1.0, alpha: 1).setFill()
            let bodyRadius = minSide * 0.34
            ctx.cgContext.fillEllipse(in: CGRect(
                x: CGFloat(width) / 2 - bodyRadius,
                y: CGFloat(height) * 0.88 - bodyRadius,
                width: bodyRadius * 2,
                height: bodyRadius * 2
            ))
        }
        return image.pngData()!
    }

    func testUserAvatarProfileParsingDeltaAndImagePreprocessing() throws {
        let raw = makeTestAvatarPNG(width: 900, height: 600)
        let prepared = try UserAvatarImageProcessor.prepareUpload(from: raw)
        XCTAssertEqual(prepared.contentType, "image/png")
        XCTAssertLessThanOrEqual(prepared.data.count, UserAvatarCache.maximumUploadBytes)
        let decoded = try XCTUnwrap(UIImage(data: prepared.data)?.cgImage)
        XCTAssertEqual(decoded.width, 512)
        XCTAssertEqual(decoded.height, 512)
        XCTAssertThrowsError(try UserAvatarImageProcessor.prepareUpload(from: Data("not-an-image".utf8)))

        let hash = UserAvatarCache.sha256Hex(prepared.data)
        let fullData = MockProtocol.json([
            "cursor": "c-1",
            "bots": [],
            "items": [],
            "skills": [],
            "nodes": [],
            "workers": [],
            "sessions": [],
            "profile": [
                "user_id": "u-1",
                "avatar_url": "/api/v1/users/u-1/avatar/\(hash)",
                "avatar_sha256": hash,
                "avatar_updated_at": "2026-12-10T10:00:00Z"
            ]
        ])
        let fullSnapshot = try JSONDecoder().decode(Repository.Snapshot.self, from: fullData)
        let initial = fullSnapshot.applying(to: Workspace())
        XCTAssertEqual(initial.profile?.user_id, "u-1")
        XCTAssertEqual(initial.profile?.avatar_sha256, hash)
        XCTAssertTrue(initial.profile?.hasCustomAvatar == true)

        // Omitted profile in delta keeps existing profile.
        let untouchedDelta = try JSONDecoder().decode(Repository.Snapshot.self, from: MockProtocol.json(["cursor": "c-2"]))
        let kept = untouchedDelta.applying(to: initial)
        XCTAssertEqual(kept.profile, initial.profile)

        // Explicit null fields in delta clear avatar.
        let clearDelta = try JSONDecoder().decode(Repository.Snapshot.self, from: MockProtocol.json([
            "cursor": "c-3",
            "profile": [
                "user_id": "u-1",
                "avatar_url": NSNull(),
                "avatar_sha256": NSNull(),
                "avatar_updated_at": NSNull()
            ]
        ]))
        let cleared = clearDelta.applying(to: kept)
        XCTAssertEqual(cleared.profile, UserProfile(user_id: "u-1", avatar_url: nil, avatar_sha256: nil, avatar_updated_at: nil))
        XCTAssertFalse(cleared.profile?.hasCustomAvatar == true)

        // SSE profile.updated event triggers profile refresh.
        let profileEvent = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "101",
            "type": "profile.updated",
            "user_id": "u-1",
            "resource_type": "profile",
            "resource_id": "u-1",
            "occurred_at": "2026-12-10T10:00:00Z",
            "payload": ["operation": "update"]
        ]))
        XCTAssertTrue(profileEvent.refreshesProfile)
        let sessionEvent = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "102",
            "type": "session.updated",
            "user_id": "u-1",
            "resource_type": "session",
            "resource_id": "s-1",
            "occurred_at": "2026-12-10T10:00:00Z",
            "payload": [:]
        ]))
        XCTAssertFalse(sessionEvent.refreshesProfile)
    }

    func testUserAvatarAPIContractBearerAuthAndDeltaProfile() async throws {
        defer { MockProtocol.respond = nil; MockProtocol.responseHeaders = [:] }
        let png = try UserAvatarImageProcessor.prepareUpload(from: makeTestAvatarPNG(width: 256, height: 256), maxDimension: 256).data
        let hash = UserAvatarCache.sha256Hex(png)
        let avatarPath = "/api/v1/users/u-1/avatar/\(hash)"
        let gateway = try Gateway("http://127.0.0.1:28130")
        let store = MemoryStore()
        try store.write(AuthSession(token: "ios-secret-bearer", email: "owner@skiff.test",
                                    expiresAt: Date().addingTimeInterval(3600), origin: gateway.origin,
                                    refreshToken: "refresh-1", clientID: gateway.clientID))
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        let repo = Repository(auth: auth)

        var seenRequests: [(method: String, path: String, auth: String?, contentType: String?, query: String?)] = []
        MockProtocol.respond = { req in
            let path = req.url?.path ?? ""
            let method = req.httpMethod ?? "GET"
            seenRequests.append((method, path, req.value(forHTTPHeaderField: "Authorization"),
                                 req.value(forHTTPHeaderField: "Content-Type"), req.url?.query))
            switch (method, path) {
            case ("GET", "/api/v1/me/profile"), ("PUT", "/api/v1/me/avatar"):
                MockProtocol.responseHeaders = [:]
                return (200, MockProtocol.json([
                    "user_id": "u-1",
                    "avatar_url": avatarPath,
                    "avatar_sha256": hash,
                    "avatar_updated_at": "2026-12-10T10:00:00Z"
                ]))
            case ("GET", avatarPath):
                MockProtocol.responseHeaders = ["Content-Type": "image/png"]
                return (200, png)
            case ("DELETE", "/api/v1/me/avatar"):
                MockProtocol.responseHeaders = [:]
                return (200, MockProtocol.json([
                    "user_id": "u-1",
                    "avatar_url": NSNull(),
                    "avatar_sha256": NSNull(),
                    "avatar_updated_at": NSNull()
                ]))
            case ("GET", "/api/v1/workspace/delta"):
                MockProtocol.responseHeaders = [:]
                return (200, MockProtocol.json([
                    "cursor": "c-2",
                    "profile": [
                        "user_id": "u-1",
                        "avatar_url": NSNull(),
                        "avatar_sha256": NSNull(),
                        "avatar_updated_at": NSNull()
                    ]
                ]))
            default:
                return (404, MockProtocol.json(["error": "not_found"]))
            }
        }

        let fetched = try await repo.userProfile()
        XCTAssertEqual(fetched.avatar_sha256, hash)
        let uploaded = try await repo.uploadUserAvatar(data: png, contentType: "image/png")
        XCTAssertEqual(uploaded.avatar_url, avatarPath)
        let bytes = try await repo.userAvatarBytes(userID: "u-1", sha256: hash, url: avatarPath)
        XCTAssertEqual(bytes, png)
        let deleted = try await repo.deleteUserAvatar()
        XCTAssertNil(deleted.avatar_sha256)

        var previous = Workspace()
        previous.account = Account(subject: "sub-1", user_id: "u-1", email: "owner@skiff.test")
        previous.cursor = "c-1"
        previous.profile = uploaded
        let synced = try await repo.loadChanges(from: previous, refreshProfile: true)
        XCTAssertNil(synced.profile?.avatar_sha256)

        XCTAssertEqual(seenRequests.count, 5)
        for req in seenRequests {
            XCTAssertEqual(req.auth, "Bearer ios-secret-bearer", "All user avatar endpoints must include Bearer Authorization")
        }
        XCTAssertEqual(seenRequests[1].contentType, "image/png")
        XCTAssertEqual(seenRequests[2].path, avatarPath)
        XCTAssertTrue(seenRequests[4].query?.contains("domains=profile") == true)
    }

    func testUserAvatarDiskCacheZeroNetworkReplaceAndLogoutCleanup() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("user-avatar-cache-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let pngA = try UserAvatarImageProcessor.prepareUpload(from: makeTestAvatarPNG(width: 128, height: 128, accent: .systemIndigo), maxDimension: 128).data
        let hashA = UserAvatarCache.sha256Hex(pngA)
        let pngB = try UserAvatarImageProcessor.prepareUpload(from: makeTestAvatarPNG(width: 128, height: 128, accent: .systemTeal), maxDimension: 128).data
        let hashB = UserAvatarCache.sha256Hex(pngB)
        let pngOther = try UserAvatarImageProcessor.prepareUpload(from: makeTestAvatarPNG(width: 128, height: 128, accent: .systemOrange), maxDimension: 128).data
        let hashOther = UserAvatarCache.sha256Hex(pngOther)

        actor Counter {
            var count = 0
            func bump() { count += 1 }
            func value() -> Int { count }
        }
        let counter = Counter()

        let cache = UserAvatarCache(directory: dir)
        let urlA = "/api/v1/users/u-1/avatar/\(hashA)"
        let urlB = "/api/v1/users/u-1/avatar/\(hashB)"
        let urlOther = "/api/v1/users/u-2/avatar/\(hashOther)"

        // First load fetches and saves to disk.
        let loadedA = try await cache.data(userID: "u-1", sha256: hashA, url: urlA) {
            await counter.bump()
            return pngA
        }
        XCTAssertEqual(loadedA, pngA)
        let countAfterFirst = await counter.value()
        XCTAssertEqual(countAfterFirst, 1)
        let fileA = cache.fileURL(userID: "u-1", sha256: hashA)
        XCTAssertTrue(FileManager.default.fileExists(atPath: fileA.path))

        // Cold cache instance hits disk with ZERO network requests.
        let coldCache = UserAvatarCache(directory: dir)
        let diskHit = try await coldCache.data(userID: "u-1", sha256: hashA, url: urlA) {
            await counter.bump()
            return pngA
        }
        XCTAssertEqual(diskHit, pngA)
        let countAfterDiskHit = await counter.value()
        XCTAssertEqual(countAfterDiskHit, 1)

        // Replacing avatar immediately deletes old fingerprint file.
        let loadedB = try await cache.data(userID: "u-1", sha256: hashB, url: urlB) {
            await counter.bump()
            return pngB
        }
        XCTAssertEqual(loadedB, pngB)
        XCTAssertFalse(FileManager.default.fileExists(atPath: fileA.path))
        XCTAssertTrue(FileManager.default.fileExists(atPath: cache.fileURL(userID: "u-1", sha256: hashB).path))

        // Reconciling to nil deletes user directory.
        await cache.reconcile(userID: "u-1", currentSHA256: nil)
        XCTAssertFalse(FileManager.default.fileExists(atPath: cache.userDirectory(for: "u-1").path))

        // Populate two users, then logout/clearAll wipes entire cache directory.
        _ = try await cache.data(userID: "u-1", sha256: hashB, url: urlB) {
            await counter.bump()
            return pngB
        }
        _ = try await cache.data(userID: "u-2", sha256: hashOther, url: urlOther) {
            await counter.bump()
            return pngOther
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: cache.fileURL(userID: "u-2", sha256: hashOther).path))
        await cache.clearAll()
        XCTAssertFalse(FileManager.default.fileExists(atPath: dir.path))

        // A late response from a downloader that ignores cancellation must not recreate the cache.
        do {
            _ = try await cache.data(userID: "u-1", sha256: hashB, url: urlB) {
                await cache.clearAll()
                return pngB
            }
            XCTFail("A signed-out download must not be cached")
        } catch is CancellationError {}
        XCTAssertFalse(FileManager.default.fileExists(atPath: dir.path))

        // Path traversal is rejected.
        do {
            _ = try await cache.data(userID: "../escape", sha256: hashB, url: "/api/v1/users/../escape/avatar/\(hashB)") { pngB }
            XCTFail("Path traversal userID must be rejected")
        } catch {}
    }

    @MainActor func testUserAvatarPreviewFlowCacheAndNativeScreenshots() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, store: MemoryStore(), storage: storage)
        await app.startPreview()
        XCTAssertEqual(app.workspace.profile?.user_id, "preview")
        XCTAssertFalse(app.workspace.profile?.hasCustomAvatar == true)

        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previousWindow = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        defer { window.isHidden = true; window.rootViewController = nil; previousWindow?.makeKeyAndVisible() }
        let shotsDir = ProcessInfo.processInfo.environment["SKIFF_AVATAR_SHOTS"].flatMap { $0.isEmpty ? nil : URL(fileURLWithPath: $0, isDirectory: true) }
        if let shotsDir {
            try FileManager.default.createDirectory(at: shotsDir, withIntermediateDirectories: true)
        }
        func settle() async throws {
            window.rootViewController?.view.layoutIfNeeded()
            try await Task.sleep(for: .milliseconds(450))
            window.rootViewController?.view.layoutIfNeeded()
        }
        func capture(_ name: String) {
            window.rootViewController?.view.layoutIfNeeded()
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let png = image.pngData()!
            XCTAssertGreaterThan(png.count, 40_000, "Screenshot \(name) appears blank")
            let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
            attachment.name = name
            attachment.lifetime = .keepAlways
            add(attachment)
            if let shotsDir {
                try? png.write(to: shotsDir.appendingPathComponent("\(name).png"), options: .atomic)
            }
        }
        func hostView<V: View>(_ style: UIUserInterfaceStyle, _ language: Language, @ViewBuilder _ content: () -> V) async throws {
            p.appearance = style == .dark ? .dark : .light
            p.language = language
            window.overrideUserInterfaceStyle = style
            window.rootViewController?.dismiss(animated: false)
            let host = UIHostingController(rootView: content()
                .environmentObject(p)
                .environmentObject(app)
                .environment(\.locale, p.locale))
            window.rootViewController = host
            window.makeKeyAndVisible()
            try await settle()
        }

        // 1. Default avatar on Me page (Chinese + Light)
        try await hostView(.light, .zh) { NavigationStack { ProfileView(secondaryNavigation: true) } }
        capture("ios-me-zh-light-default")

        // 2. Upload custom avatar in Preview mode -> verify disk cache created
        let samplePNG = makeTestAvatarPNG(width: 640, height: 480)
        let uploaded = await app.uploadUserAvatar(rawData: samplePNG, preferences: p)
        XCTAssertTrue(uploaded)
        let sha = try XCTUnwrap(app.workspace.profile?.avatar_sha256)
        let cachedFile = app.userAvatarCache.fileURL(userID: "preview", sha256: sha)
        XCTAssertTrue(FileManager.default.fileExists(atPath: cachedFile.path))

        // 3. Custom avatar on Me page across Light/Dark & Zh/En
        try await hostView(.light, .zh) { NavigationStack { ProfileView(secondaryNavigation: true) } }
        capture("ios-me-zh-light-custom")
        try await hostView(.dark, .zh) { NavigationStack { ProfileView(secondaryNavigation: true) } }
        capture("ios-me-zh-dark-custom")
        try await hostView(.light, .en) { NavigationStack { ProfileView(secondaryNavigation: true) } }
        capture("ios-me-en-light-custom")
        try await hostView(.dark, .en) { NavigationStack { ProfileView(secondaryNavigation: true) } }
        capture("ios-me-en-dark-custom")

        // 4. Native Account Center with custom avatar (Light/Zh and Dark/En)
        try await hostView(.light, .zh) { NavigationStack { AccountCenterView() } }
        try await Task.sleep(for: .milliseconds(250))
        capture("ios-account-zh-light-custom")
        try await hostView(.dark, .en) { NavigationStack { AccountCenterView() } }
        try await Task.sleep(for: .milliseconds(250))
        capture("ios-account-en-dark-custom")

        // 5. Reset to default -> clears custom avatar and removes disk cache file
        let reset = await app.resetUserAvatar(preferences: p)
        XCTAssertTrue(reset)
        XCTAssertFalse(app.workspace.profile?.hasCustomAvatar == true)
        XCTAssertFalse(FileManager.default.fileExists(atPath: cachedFile.path))

        // 6. Invalid image triggers friendly error, re-upload succeeds, signOut wipes cache directory
        let invalid = await app.uploadUserAvatar(rawData: Data("bad-bytes".utf8), preferences: p)
        XCTAssertFalse(invalid)
        XCTAssertNotNil(app.userAvatarError)
        let reuploaded = await app.uploadUserAvatar(rawData: samplePNG, preferences: p)
        XCTAssertTrue(reuploaded)
        XCTAssertNil(app.userAvatarError)
        XCTAssertTrue(FileManager.default.fileExists(atPath: cachedFile.path))

        await app.signOut()
        XCTAssertFalse(app.signedIn)
        let cacheDirectoryPath = await app.userAvatarCache.directory.path
        XCTAssertFalse(FileManager.default.fileExists(atPath: cacheDirectoryPath))
    }
}

final class FullTextTests: XCTestCase {
    func testOverflowPreview() throws {
        let data = Data(#"{"role":"user","id":"message","content":"开头","full_text_length":2001}"#.utf8)
        let row = try JSONDecoder().decode(ChatMessage.self, from: data)
        XCTAssertEqual(row.full_text_length, 2001)
        XCTAssertEqual(row.content, "开头")
    }
}

extension PaiCoTests {
    @MainActor func testChatTopBarGeometry() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        func vertical(_ view: UIView) -> UIScrollView? {
            if let scroll = view as? UIScrollView, scroll.contentSize.height > 1600 { return scroll }
            for child in view.subviews { if let match = vertical(child) { return match } }
            return nil
        }
        for native in [false, true] {
            var button = CGRect.null
            var first = CGRect.null
            let label = Button("主会话") {}
                .frame(width: 84, height: 44)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { button = $0 }
            let messages = ScrollView {
                VStack(spacing: 0) {
                    Text("第一条")
                        .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { first = $0 }
                    Color.clear.frame(height: 2000)
                }
            }
            let host = UIHostingController(rootView: NavigationStack {
                Group {
                    if native { messages.chatScrollEdge().chatTopBar { label } }
                    else { VStack(spacing: 4) { label; messages } }
                }
                .navigationTitle("阅读位置")
                .navigationBarTitleDisplayMode(.inline)
            })
            window.rootViewController = host
            window.makeKeyAndVisible()
            let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                !button.isNull && !first.isNull && vertical(window)?.layer.presentation() != nil
            }, object: nil)
            await fulfillment(of: [ready], timeout: 5)
            let sc = try XCTUnwrap(vertical(window))
            let box = sc.convert(sc.bounds, to: host.view)
            let viewport = box.minY + sc.adjustedContentInset.top
            print("GEOMETRY", native, "bar", button, "frame", box, "inset", sc.adjustedContentInset,
                  "viewport", viewport, "first", first, "container-gap", box.minY - button.maxY,
                  "viewport-gap", viewport - button.maxY, "row-gap", first.minY - button.maxY)
            XCTAssertGreaterThanOrEqual(first.minY - button.maxY, 4)
            XCTAssertGreaterThanOrEqual(viewport - button.maxY, 4)
            let old = button
            sc.setContentOffset(CGPoint(x: 0, y: 205 - sc.adjustedContentInset.top), animated: false)
            let moved = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in first.minY < button.minY }, object: nil)
            await fulfillment(of: [moved], timeout: 5)
            XCTAssertEqual(old, button)
            print("MOVED", native, "bar", button, "row", first, "container", sc.convert(sc.bounds, to: host.view))
        }
    }
}
