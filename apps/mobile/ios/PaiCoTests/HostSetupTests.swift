import SwiftUI
import XCTest
@testable import PaiCo

final class HostSetupTests: XCTestCase {
    func testFirstPaiSubmission() {
        let draft = FirstPaiDraft()
        XCTAssertNotNil(UIImage(named: "first-pai"))
        XCTAssertNil(draft.fields(target: "desk")["avatar"])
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
                .environment(\.locale, p.locale))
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

        let storage = SkiffStorage(mode: .isolatedFresh)
        let state = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        state.loading = false
        let hosts = try XCTUnwrap(state.hosts)
        let examples = try HostVectors.http()
        func install(_ key: String, grants: Bool = false) async throws {
            var body = try XCTUnwrap(examples[key]?["body"] as? [String:Any])
            if key == "complete" { body["bots"] = [try XCTUnwrap(examples["choose_chat"]?["body"])] }
            if grants {
                var setup = try XCTUnwrap(body["onboarding"] as? [String:Any])
                setup["extensions"] = ["host_acquisition": true, "node.list.banner": true, "node_detail": true]
                body["onboarding"] = setup
                if key == "managed" {
                    var nodes = try XCTUnwrap(body["nodes"] as? [[String:Any]])
                    nodes[0]["owned"] = true
                    nodes[0]["name"] = "Studio"
                    body["nodes"] = nodes
                }
            }
            let data = MockProtocol.json(body)
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            try await hosts.refresh { _ in data }
            let page = try JSONDecoder().decode(HostPage.self, from: data)
            let base = Workspace(account: Account(subject: "fixture", user_id: HostExample.account.userID))
            state.workspace = try page.projection(data).applying(to: base)
            XCTAssertEqual(state.workspace.bots.count, hosts.current?.bots.count)
            XCTAssertEqual(state.workspace.nodes.count, hosts.current?.nodes.count)
        }

        for language in [Language.zh, .en] {
            p.language = language
            let tablet = UIDevice.current.userInterfaceIdiom == .pad
            window.overrideUserInterfaceStyle = p.chinese == tablet ? .dark : .light
            let link = try Gateway("https://gateway.example.org").downloadPage
            show(NavigationStack { HostSetup(downloadPage: link) })
            try await capture("choices")
            show(NavigationStack { HostGuide(kind: .computer, downloadPage: link) })
            try await capture("computer")
            show(NavigationStack { HostGuide(kind: .server, downloadPage: nil) })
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
            try await install("first")
            show(HostLanding(hosts: hosts).environmentObject(state))
            try await capture("landing")
            try await install("complete")
            show(NavigationStack { WorkspaceList(area: .bots) }.environmentObject(state))
            try await capture("chats")
            let bot = try XCTUnwrap(state.workspace.bots.first)
            show(NavigationStack { MemberInformation(bot: bot) }.environmentObject(state))
            try await capture("details")
            let scope = try XCTUnwrap(hosts.configuration(bot.id))
            show(HostChatPicker(hosts: hosts, scope: scope).environmentObject(state))
            try await capture("model-form")
            show(NavigationStack { WorkspaceList(area: .nodes) }.environmentObject(state))
            try await capture("devices")
            try await install("managed")
            let node = try XCTUnwrap(state.workspace.nodes.first)
            show(NavigationStack { NodeDetail(node: node) }.environmentObject(state))
            try await capture("managed")
            state.hostExtensions = state.makeHostExtensions([
                .acquire: { _ in AnyView(Button(action: { XCTFail() }) {
                    HostChoiceLabel(symbol: "externaldrive", name: "Fixture", detail: "Test option")
                }) },
                .nodeListBanner: { _ in AnyView(Button(action: { XCTFail() }) {
                    DeviceActionLabel(symbol: "plus", title: "Test action")
                }) },
                .nodeDetail: { _ in AnyView(Text("Detail fixture")) }
            ])
            try await install("zero")
            XCTAssertNil(state.hostExtensions.view(.acquire))
            XCTAssertNil(state.hostExtensions.view(.nodeListBanner))
            try await install("zero", grants: true)
            show(HostLanding(hosts: hosts).environmentObject(state))
            try await capture("choices-extension")
            let list = WorkspaceList(area: .nodes, embeddedSidebar: tablet)
            show(NavigationStack { list }.environmentObject(state))
            try await capture("empty-banner")
            try await install("managed", grants: true)
            XCTAssertNotNil(state.hostExtensions.view(.nodeListBanner))
            let selected = try XCTUnwrap(state.workspace.listedDevices.first)
            XCTAssertEqual(state.workspace.listedDevices.map(\.id), ["host-3"])
            if tablet {
                show(HStack(spacing: 0) {
                    list.frame(width: 264)
                    NavigationStack { NodeDetail(node: selected) }
                }.environmentObject(state))
            } else {
                try await capture("banner")
                show(NavigationStack { NodeDetail(node: selected) }.environmentObject(state))
            }
            try await capture("detail-extension")
            try await install("managed")
            XCTAssertNil(state.hostExtensions.view(.nodeListBanner))
            try await capture("revoked")
            for created in [false, true] {
                let slot: HostSlot = created ? .nodeListBanner : .acquire
                var context: HostExtensions.Context?
                state.hostExtensions = state.makeHostExtensions([slot: { value in
                    context = value
                    return AnyView(Text("Fixture"))
                }])
                hosts.reset(HostExample.account)
                _ = hosts.receive(.ready, from: HostExample.account)
                let initial = HostExample.acquisition(created: created, grant: slot, acquired: false)
                state.workspace = try await HostExample.install(initial, on: hosts)
                XCTAssertNotNil(state.hostExtensions.view(slot))
                let callback = try XCTUnwrap(context).onHostAcquired
                show(Workbench(initialArea: .nodes).environmentObject(state))
                try await Task.sleep(for: .milliseconds(300))
                callback("studio-2")
                let fresh = HostExample.acquisition(created: created)
                state.workspace = try await HostExample.install(fresh, on: hosts)
                XCTAssertNotEqual(state.workspace.nodesByName(p).first?.id, "studio-2")
                try await Task.sleep(for: .milliseconds(500))
                XCTAssertNil(hosts.arrival)
                XCTAssertFalse(hosts.waitingForAcquisition)
                try await capture(created ? "acquired-detail" : "acquired-name")
            }
            state.hostExtensions = state.makeHostExtensions()
        }

        let probe = MemoryProbe()
        let workspace = HostExample.connected()
        func update(_ revision: String, online: Bool = true) async throws {
            try await workspace.refresh { _ in
                MockProtocol.json(HostExample.page(revision: revision, online: online))
            }
        }
        try await update("0", online: false)
        show(PaiMemorySheet(workspace: workspace, botID: HostExample.bot, fetch: probe.read)
            .environment(\.scenePhase, .active))
        try await capture("offline")
        XCTAssertEqual(probe.loads, 0)
        try await update("0")
        try await capture("loading")
        let pending = try XCTUnwrap(probe.pending)
        try await update("1")
        try await capture("current")
        pending.resume(returning: "Stale content")
        try await capture("late-return")
        XCTAssertTrue(probe.cancelled)
        workspace.disconnect()
        try await capture("disconnected")
        p.language = .zh
        window.overrideUserInterfaceStyle = UIDevice.current.userInterfaceIdiom == .pad ? .dark : .light
        XCTAssertTrue(workspace.receive(.ready, from: HostExample.account))
        try await update("2")
        try await capture("empty")
        try await update("3")
        try await capture("failed")
        XCTAssertEqual(probe.loads, 4)
    }
}

@MainActor private final class MemoryProbe {
    var pending: CheckedContinuation<String, Never>?
    var loads = 0
    var cancelled = false

    func read(_ path: String) async throws -> Data {
        let index = loads
        loads += 1
        let text: String
        switch index {
        case 0:
            text = await withCheckedContinuation { pending = $0 }
            cancelled = Task.isCancelled
        case 1: text = "Keep weekly updates brief."
        case 2: text = "  "
        default: throw URLError(.timedOut)
        }
        return MockProtocol.json(["host_node_id": "desk", "host_epoch": 1, "host_revision": String(index), "content": text])
    }
}

extension HostSetupTests {
    @MainActor func testChatIdentity() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        app.loading = false
        let hosts = try XCTUnwrap(app.hosts)
        if !UIApplication.shared.connectedScenes.contains(where: { $0.activationState == .foregroundActive }) {
            let active = expectation(forNotification: UIScene.didActivateNotification, object: nil)
            await fulfillment(of: [active], timeout: 15)
        }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        func show<V: View>(_ view: V) {
            window.rootViewController = UIHostingController(rootView: NavigationStack { view }
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale))
            window.makeKeyAndVisible()
        }
        func capture(_ name: String) async throws {
            try await Task.sleep(for: .milliseconds(480))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "identity-\(p.language.rawValue)-\(name)"
            shot.lifetime = .keepAlways
            add(shot)
        }
        let image = try XCTUnwrap(UIImage(named: "first-pai"))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let bounds = CGRect(x: 0, y: 0, width: 128, height: 128)
        let png = UIGraphicsImageRenderer(bounds: bounds, format: format).pngData { _ in image.draw(in: bounds) }
        for lang in [Language.zh, .en] {
            p.language = lang
            window.overrideUserInterfaceStyle = p.chinese ? .light : .dark
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            func install(_ online: Bool) async throws {
                var page = HostExample.page(kind: "cloud", revision: online ? "2" : "1", online: online)
                var nodes = try XCTUnwrap(page["nodes"] as? [[String: Any]])
                nodes[0]["name"] = p.text("云电脑", "Cloud computer")
                page["nodes"] = nodes
                app.workspace = try await HostExample.install(page, on: hosts)
                app.workspace.bots[0].name = p.text("艾拉", "Ella · Product design and engineering research team")
                app.workspace.bots[0].kind = .secretary
                app.workspace.bots[0].avatar = "jelly:1:6068DE:0:3300:1600:" + png.base64EncodedString()
            }
            try await install(false)
            let bot = try XCTUnwrap(app.workspace.bots.first)
            XCTAssertNotNil(JellyPhoto.image(bot.avatar, ella: true))
            var welcome = Conversation(id: "welcome", botID: bot.id, title: p.text("欢迎使用派派协作", "Welcome to PaiCo"), needsYou: true)
            welcome.messages = [ChatMessage(user: false, content: p.text(
                "你好，我是艾拉，你在派派协作里的默认派派。我能帮你组建派派团队、跟进任务、协调分工。  \n在手机上，你随时可以找我商量、安排任务；搭配桌面端（Mac / Windows / Linux），我还能帮你读写电脑上的文件和代码。  \n要不要花两分钟一起上手？我可以帮你按职能建派派，接手你的第一项任务。  \n也可以跳过，直接告诉我你现在想做什么。",
                "Hi, I'm Ella, your default Pai in PaiCo. I can help you build a team of Pais, track tasks, and share out the work.  \nYou can chat and give me tasks from anywhere on your phone. Pair it with the desktop app for Mac, Windows, or Linux so I can work on files and code on your computer.  \nWant a two-minute tour? We can set up your first Pais by role and start your first task.  \nOr skip the tour and tell me what you'd like to do."))]
            if !p.chinese { welcome.messages.append(ChatMessage(user: false, content: "What would you like to work on?")) }
            app.conversations = [Conversation(id: "plan", botID: bot.id, title: p.text("本周工作", "Weekly plan")), welcome]
            show(WorkspaceList(area: .bots))
            try await capture("list")
            show(BotChat(bot: bot, requestedSession: welcome.id))
            try await capture("chat")
            try await install(true)
            try await capture("online")
            show(BotPanel(bot: bot, selectedSession: welcome.id, choose: { _ in }, initialInformation: true).navigationTitle(p.text("派派详情", "Pai Details")).navigationBarTitleDisplayMode(.inline))
            try await capture("info")
            hosts.disconnect()
            try await capture("unknown")
        }
    }
}
