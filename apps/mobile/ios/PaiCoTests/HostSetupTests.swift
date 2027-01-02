import SwiftUI
import Metal
import XCTest
@testable import PaiCo

final class HostSetupTests: XCTestCase {
    @MainActor func testPaiSubmission() throws {
        let draft = PaiDraft()
        XCTAssertNotNil(UIImage(named: "first-pai"))
        draft.name = "  小林  "
        draft.purpose = "  \n"
        XCTAssertFalse(draft.valid)
        draft.purpose = "  整理会议记录  "
        draft.name = "  "
        XCTAssertFalse(draft.valid)
        draft.name = "  小林  "
        XCTAssertTrue(draft.valid)
        let fields = draft.fields(target: "desk")
        XCTAssertEqual(Set(fields.keys), ["name", "purpose", "host_node_id", "idempotency_key"])
        XCTAssertEqual(fields["name"], "小林")
        XCTAssertEqual(fields["purpose"], "整理会议记录")
        XCTAssertEqual(fields["host_node_id"], "desk")
        let key = try XCTUnwrap(fields["idempotency_key"])
        XCTAssertFalse(key.isEmpty)
        XCTAssertEqual(draft.fields(target: "desk")["idempotency_key"], key)
        draft.avatar = "mascot:starling"
        let changed = draft.fields(target: "desk")
        XCTAssertEqual(changed["avatar"], draft.avatar)
        XCTAssertNotEqual(changed["idempotency_key"], key)
    }

    @MainActor func activeScene() async throws -> UIWindowScene {
        if !UIApplication.shared.connectedScenes.contains(where: { $0.activationState == .foregroundActive }) {
            let active = expectation(forNotification: UIScene.didActivateNotification, object: nil)
            await fulfillment(of: [active], timeout: 15)
        }
        return try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
    }

    @MainActor @discardableResult
    private func screenshot(_ window: UIWindow, _ name: String) async throws -> UIImage {
        try await Task.sleep(for: .milliseconds(400))
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
        }
        let shot = XCTAttachment(image: image)
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
        return image
    }

    @MainActor private func portrait(in parent: UIView) -> JellySurface? {
        if let surface = parent as? JellySurface { return surface }
        for view in parent.subviews { if let found = portrait(in: view) { return found } }
        return nil
    }

    @MainActor private func awaitPortrait(_ window: UIWindow, seconds: Int = 6,
                                          where ready: (JellySurface) -> Bool) async throws -> JellySurface {
        let until = ContinuousClock.now + .seconds(seconds)
        while ContinuousClock.now < until {
            if let view = portrait(in: window), ready(view) { return view }
            try await Task.sleep(for: .milliseconds(20))
        }
        return try XCTUnwrap(portrait(in: window).flatMap { ready($0) ? $0 : nil }, "No matching rendered portrait")
    }

    @MainActor func testHostViews() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }

        func show<Content: View>(_ view: Content) {
            window.rootViewController = UIHostingController(rootView: view.environmentObject(p)
                .environment(\.locale, p.locale))
            window.makeKeyAndVisible()
        }

        func capture(_ title: String) async throws {
            try await screenshot(window, "713-\(p.language.rawValue)-\(title)")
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
            try await install("first")
            show(MemberCreateView(onSaved: {}).environmentObject(state))
            try await capture("first")
            show(NavigationStack { PaiEmptyView() }.environmentObject(state))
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
            do {
                try await hosts.refresh { _ in throw SkiffError.http(502, "") }
                XCTFail("Expected a failed refresh")
            } catch SkiffError.http(502, _) {}
            XCTAssertTrue(hosts.readFailed)
            XCTAssertNotNil(hosts.deviceDisplay)
            show(NavigationStack { WorkspaceList(area: .nodes) }.environmentObject(state)
                .dynamicTypeSize(.xxxLarge))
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
            show(HostLanding(guided: false, close: {}).environmentObject(state))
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
                try await capture(created ? "acquired-detail" : "acquired-empty")
            }
            state.hostExtensions = state.makeHostExtensions()
        }
    }
}

extension HostSetupTests {
    @MainActor func testModelAppearance() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), store: store,
                           transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        var page = HostExample.page()
        var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
        let gpt = ["provider":"custom", "engine":"codex", "model":"gpt-6.3-sol"]
        let pi = ["provider":"openai", "engine":"pi-agent", "model":"gpt-6.3-astra"]
        let codex = ["provider":"openai", "engine":"codex", "model":"gpt-6.3-astra"]
        let basic = gpt.merging(["model":"local-basic"]) { _, new in new }
        host["model_catalog"] = [gpt, codex, pi, basic].map { value -> [String: Any] in
            var item: [String: Any] = value
            item["provider_label"] = value == gpt || value == basic ? "飞天橙子" : "OpenAI"
            item["custom_provider"] = value == gpt || value == basic
            item["model_label"] = ""
            item["thinking_levels"] = value == basic ? [] : ["high", "medium"]
            item["speed_levels"] = value == basic ? [] : ["standard", "fast"]
            item["supports_chat"] = true
            item["supports_worker"] = true
            return item
        }
        host["capabilities"] = ["configure_agents":true, "configure_chat":true]
        host["alias"] = "Studio"
        host["os_version"] = "macOS 26"
        let gib = 1_073_741_824
        host["metrics"] = ["cpu_percent": 32, "memory_used_bytes": 8 * gib, "memory_total_bytes": 16 * gib, "disks": [
            ["id": "system", "name": "System", "total_bytes": 256 * gib, "used_bytes": 128 * gib, "free_bytes": 128 * gib],
            ["id": "data", "name": "Data", "total_bytes": 512 * gib, "used_bytes": 510 * gib, "free_bytes": 2 * gib]
        ]]
        host["tools"] = [["id": "github", "name": "GitHub", "installed": false, "manageable": true]]
        MockProtocol.respond = { request in
            guard request.httpMethod == "GET", request.url?.path.hasSuffix("/desk/secrets") == true else { throw URLError(.cancelled) }
            return (200, MockProtocol.json(["node_id": "desk", "online": true, "secrets": []]))
        }
        defer { MockProtocol.respond = nil }
        host["default_worker_model"] = pi.merging(["thinking":"high", "speed":"standard"]) { _, new in new }
        for language in [Language.zh, .en] {
            p.language = language
            window.overrideUserInterfaceStyle = p.chinese == pad ? .dark : .light
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            hosts.modelWriter = { _ in { _ in XCTFail("Opening a picker must not write") } }
            func capture<V: View>(_ name: String, _ view: V, large: Bool = false) async throws {
                window.rootViewController = UIHostingController(rootView: view.environmentObject(p).environmentObject(app)
                    .environment(\.locale, p.locale).dynamicTypeSize(large ? .xxxLarge : .large))
                window.makeKeyAndVisible()
                try await screenshot(window, "marks-\(language.rawValue)-\(name)")
            }
            for speed in ["standard", "fast"] {
                host["default_chat_model"] = gpt.merging(["thinking":"high", "speed":speed]) { _, new in new }
                page["nodes"] = [host]
                app.workspace = try await HostExample.install(page, on: hosts)
                let chat = try XCTUnwrap(hosts.modelContext("desk", .chat))
                let worker = try XCTUnwrap(hosts.modelContext("desk", .worker))
                XCTAssertEqual(chat.initial?.speed, speed)
                XCTAssertEqual(worker.initial?.speed, "standard")
                try await capture(speed, ModelPicker(hosts: hosts, context: chat), large: !p.chinese)
                if speed == "fast" {
                    let device = try XCTUnwrap(app.workspace.nodes.first)
                    try await capture("device", NavigationStack { NodeDetail(node: device) })
                    XCTAssertEqual(device.metrics?.storageDisks?.count, 2)
                    func scrollView(_ root: UIView) -> UIScrollView? {
                        if let scroll = root as? UIScrollView, scroll.contentSize.height > scroll.bounds.height { return scroll }
                        for child in root.subviews {
                            if let found = scrollView(child) { return found }
                        }
                        return nil
                    }
                    if let scroll = scrollView(window) {
                        scroll.contentOffset.y = scroll.contentSize.height + scroll.adjustedContentInset.bottom - scroll.bounds.height
                        try await screenshot(window, "marks-\(language.rawValue)-device-bottom")
                    }
                    try await capture("agents", ManageAgentsView(nodeID: "desk"))
                    try await capture("worker", ModelPicker(hosts: hosts, context: worker))
                    var empty = page
                    var unconfigured = host
                    unconfigured["model_catalog"] = []
                    empty["nodes"] = [unconfigured]
                    app.workspace = try await HostExample.install(empty, on: hosts)
                    let emptyWorker = try XCTUnwrap(hosts.modelContext("desk", .worker))
                    try await capture("worker-empty", ModelPicker(hosts: hosts, context: emptyWorker))
                    hosts.modelWriter = nil
                    var cloud = HostExample.page(kind: "cloud")
                    var remote = try XCTUnwrap((cloud["nodes"] as? [[String: Any]])?.first)
                    var option = try XCTUnwrap((host["model_catalog"] as? [[String: Any]])?.first { ($0["engine"] as? String) == "pi-agent" })
                    option["agent"] = option.removeValue(forKey: "engine")
                    option["model_label"] = "GPT-6.3 Astra · Research and development workspace"
                    option["speed_levels"] = []
                    remote["model_catalog"] = [option]
                    remote["default_chat_model"] = ["provider":"openai", "model":"gpt-6.3-astra", "thinking":"high"]
                    cloud["nodes"] = [remote]
                    app.workspace = try await HostExample.install(cloud, on: hosts)
                    let context = try XCTUnwrap(hosts.modelContext("desk", .pai(HostExample.bot)))
                    XCTAssertEqual(context.options?.first?.agentID, "pi-agent")
                    try await capture("cloud", ModelPicker(hosts: hosts, context: context), large: true)
                    let bot = try XCTUnwrap(app.workspace.bots.first)
                    try await capture("cloud-info", NavigationStack {
                        MemberInformation(bot: bot, requestDeletion: { _ in XCTFail() })
                    }, large: true)
                }
            }
        }
    }

    @MainActor func testConcreteChatModel() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        var page = HostExample.page()
        var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
        var row = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
        let model = ModelSelection(provider: "openai", model: "gpt-6.3-astra", thinking: "medium", speed: "standard", engine: "codex")
        let directory: [String: Any] = ["engine":"codex", "provider":"openai", "provider_label":"OpenAI",
            "model": model.model, "model_label":model.model, "thinking_levels":["low","medium","high","xhigh","max","ultra","persistent","future_v2"], "speed_levels":["priority","fast","standard"],
            "supports_chat":true, "supports_worker":true]
        let effective: [String: Any] = ["provider":"openai", "model":model.model, "engine":"codex", "reasoning_effort":"medium",
                                        "speed":"standard", "inherited":true, "inherited_from":"device"]
        host["model_catalog"] = [directory]
        page["nodes"] = [host]
        row["chat_model"] = NSNull()
        row["effective_chat_model"] = effective
        let keys = "off minimal low medium high xhigh max none auto priority fast normal standard default flex batch turbo unknown".components(separatedBy: " ")
        for language in [Language.zh, .en] {
            p.language = language
            XCTAssertEqual(keys.map { levelLabel($0, p) }.joined(separator: ","), p.text(
                "关闭,极低,低,中,高,极高,最大,无,自动,快速,快速,标准,标准,标准,弹性,批量,极速,unknown",
                "Off,Minimal,Low,Medium,High,Extra High,Max,None,Auto,Fast,Fast,Standard,Standard,Standard,Flex,Batch,Turbo,unknown"))
            window.overrideUserInterfaceStyle = p.chinese == (UIDevice.current.userInterfaceIdiom == .pad) ? .dark : .light
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            row["chat_model"] = NSNull()
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            let bot = try XCTUnwrap(app.workspace.bots.first)
            let target = ModelTarget.pai(bot.id)
            let context = try XCTUnwrap(hosts.modelContext("desk", target))
            let value = try XCTUnwrap(context.initial)
            XCTAssertEqual(value, model)
            XCTAssertEqual(value.summary(context.option(value), p, showSource: false), "Codex · gpt-6.3-astra · " + p.text("中", "Medium"))
            var writes = [ModelSelection?]()
            hosts.modelWriter = { _ in { writes.append($0) } }
            func render(_ editing: Bool, _ name: String) async throws {
                let current = try XCTUnwrap(hosts.modelContext("desk", target))
                let view = NavigationStack {
                    MemberInformation(bot: bot, requestDeletion: { _ in XCTFail() })
                        .navigationTitle(p.text("派派详情", "Pai Details")).navigationBarTitleDisplayMode(.inline)
                        .background(ProfileStyle.canvas.ignoresSafeArea())
                }.sheet(isPresented: .constant(editing)) { ModelPicker(hosts: hosts, context: current) }
                window.rootViewController = UIHostingController(rootView: view.environmentObject(p).environmentObject(app).environment(\.locale, p.locale))
                window.makeKeyAndVisible()
                try await screenshot(window, "model-\(language.rawValue)-\(name)")
            }
            try await render(false, "info")
            try await render(true, "picker")
            XCTAssertTrue(writes.isEmpty)
            var changed = value
            changed.speed = "fast"
            try await hosts.saveModel(changed, in: context)
            XCTAssertEqual(writes, [changed])
            row["chat_model"] = ["engine":"pi-agent", "provider":"old", "model":"retired"]
            page["bots"] = [row]
            _ = try await HostExample.install(page, on: hosts)
            XCTAssertEqual(hosts.modelContext("desk", target)?.initial, model)
            XCTAssertNil(hosts.revalidated(context))
            row["effective_chat_model"] = effective.merging(["speed":"fast"]) { _, new in new }
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            XCTAssertEqual(hosts.modelContext("desk", target)?.initial?.speed, "fast")
            try await render(false, "fast")
            row["effective_chat_model"] = effective.merging(["speed":"standard"]) { _, new in new }
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            XCTAssertEqual(hosts.modelContext("desk", target)?.initial?.speed, "standard")
            try await render(false, "standard")
            row["effective_chat_model"] = NSNull()
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            let removed = try XCTUnwrap(hosts.modelContext("desk", target))
            XCTAssertTrue(removed.unavailable)
            XCTAssertTrue(removed.accepts(nil))
            try await render(false, "unavailable")
            try await render(true, "reset")
            try await hosts.saveModel(nil, in: removed)
            XCTAssertEqual(writes, [changed, nil])
            row["effective_chat_model"] = effective
        }
    }

    @MainActor func testPaiLifecycleAppearance() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), store: store,
                           transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        app.session = try await app.auth.restore()
        defer { MockProtocol.respond = nil }
        app.loading = false
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let tablet = UIDevice.current.userInterfaceIdiom == .pad

        @discardableResult
        func render<V: View>(_ name: String, _ view: V) async throws -> UIImage {
            window.rootViewController = UIHostingController(rootView: view.environmentObject(p)
                .environmentObject(app).environment(\.locale, p.locale).environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            let theme = window.overrideUserInterfaceStyle == .dark ? "dark" : "light"
            return try await screenshot(window, "778-\(p.language.rawValue)-\(theme)-\(name)")
        }

        for language in [Language.zh, .en] {
            p.language = language
            window.overrideUserInterfaceStyle = p.chinese == tablet ? .dark : .light
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            app.conversations = []
            var empty = HostExample.acquisition(created: false)
            var devices = try XCTUnwrap(empty["nodes"] as? [[String: Any]])
            for index in devices.indices {
                devices[index]["capabilities"] = ["chat": true]
                devices[index]["ready_for_bots"] = true
            }
            devices[1]["name"] = p.text("云电脑", "Cloud computer")
            devices[1]["agents"] = []
            devices[2]["name"] = p.text("影音工作室备用电脑", "Media studio backup computer")
            devices[2]["device_type"] = "desktop"
            devices[2]["has_configured_agent"] = false
            devices[2]["ready_for_bots"] = false
            empty["nodes"] = devices
            app.workspace = try await HostExample.install(empty, on: hosts)
            XCTAssertEqual(app.paiDevices.map(\.id), ["other", "desk", "studio-2"])
            XCTAssertEqual(app.paiDevices.map(\.available), [true, true, false])
            try await render("empty", NavigationStack { PaiEmptyView() })
            let draft = PaiDraft()
            draft.name = p.text("展览策划", "Exhibition planner")
            draft.purpose = p.text("收集各地展览资料，按举办时间归纳。", "Collect regional exhibition schedules and organize them by date.")
            try await render("create", MemberCreateView(onSaved: {}, draft: draft))

            var page = HostExample.page()
            var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
            let model: [String: Any] = ["provider": "Studio", "model": "Research Pro", "reasoning_effort": "high",
                                       "speed": "fast", "inherited": true, "inherited_from": "platform"]
            host["effective_chat_model"] = model
            host["effective_worker_model"] = ["provider": "Studio", "model": "Build", "inherited": false]
            page["nodes"] = [host]
            var row = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
            row["effective_chat_model"] = model.merging(["inherited_from": "device"]) { _, new in new }
            row["name"] = p.text("展览策划与博物馆公共教育项目资料整理助手", "Exhibition planning and museum education research assistant")
            row["summary"] = draft.purpose
            row["setup_status"] = "ready"
            row["memory_updated_at"] = p.chinese ? "2026-05-08T07:30:00Z" as Any : NSNull()
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            let bot = try XCTUnwrap(app.workspace.bots.first)
            let summary = try XCTUnwrap(hosts.deviceDisplay?.memorySummary(for: bot.id))
            XCTAssertEqual(summary.updated_at, p.chinese ? "2026-05-08T07:30:00Z" : nil)
            let device = try XCTUnwrap(app.workspace.nodes.first)
            try await render("device", NavigationStack { NodeDetail(node: device) })

            var chat = Conversation(id: "tour", botID: bot.id, title: p.text("下季度各城市展览巡回和场地排期计划", "Tour dates and gallery reservations for the next quarter"))
            chat.last_message_at = "2026-05-10T09:00:00Z"
            chat.last_message_preview = draft.purpose
            app.conversations = [chat, Conversation(id: "ideas", botID: bot.id, title: p.text("选题", "Ideas"))]
            let main: [String: Any] = ["id": "main", "bot_id": bot.id, "user_id": "owner", "is_main": true]
            let topics: [[String: Any]] = app.conversations.map {
                ["id": $0.id, "title": $0.title, "bot_id": bot.id, "user_id": "owner", "is_main": false, "topic_status": "active"]
            }
            let pageData = MockProtocol.json(["main_session": main, "items": topics, "has_more": false])
            MockProtocol.respond = { request in
                guard request.url?.lastPathComponent == "topics" else { return (200, MockProtocol.json([])) }
                return (200, pageData)
            }
            for width in tablet ? [window.bounds.width, 336] : [window.bounds.width] {
                for information in [true, false] {
                    let panel = Group {
                        if information {
                            NavigationStack {
                                MemberInformation(bot: bot, selectedSession: chat.id, requestDeletion: { _ in XCTFail() })
                                    .navigationTitle(p.text("派派详情", "Pai Details"))
                                    .navigationBarTitleDisplayMode(.inline)
                                    .background(ProfileStyle.canvas.ignoresSafeArea())
                            }
                        } else {
                            ChatPanel(tab: .sessions, bot: bot.id, session: chat, choose: { _ in }, navigate: { _ in })
                        }
                    }
                    let name = (information ? "info" : "topics") + "-\(Int(width))"
                    let image = try await render(name, HStack(spacing: 0) {
                        if width < window.bounds.width { NavigationStack { WorkspaceList(area: .bots) } }
                        panel.frame(width: width)
                    })
                    if information {
                        try checkCardInsets(image, width: width, top: window.safeAreaInsets.top, label: name)
                    } else {
                        XCTAssertEqual(app.mainSession(bot.id)?.id, "main")
                        XCTAssertEqual(app.recentTopics(bot.id).map(\.id), topics.compactMap { $0["id"] as? String })
                    }
                }
            }

            var failed = row
            row["setup_status"] = "initializing"
            row["online"] = false
            row["availability"] = "host_initializing"
            failed["id"] = HostExample.other
            failed["name"] = p.text("翻译助手", "Translation assistant")
            failed["setup_status"] = "failed"
            failed["online"] = false
            failed["availability"] = "agent_unavailable"
            failed["setup_error"] = p.text("智能体暂不可用", "The agent is unavailable.")
            page["bots"] = [row, failed]
            app.conversations = []
            app.workspace = try await HostExample.install(page, on: hosts)
            try await render("setup", NavigationStack { WorkspaceList(area: .bots) })
        }
    }

    // Sample the first card below the inline navigation bar.
    @MainActor private func checkCardInsets(_ image: UIImage, width: CGFloat, top: CGFloat, label: String) throws {
        let line = CGRect(x: image.size.width - width, y: top + 86, width: width, height: 1)
        let pixels = try XCTUnwrap(image.cgImage?.cropping(to: line.applying(.init(scaleX: image.scale, y: image.scale))))
        let context = try XCTUnwrap(CGContext(data: nil, width: Int(width), height: 1, bitsPerComponent: 8,
                                             bytesPerRow: 0, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
        context.draw(pixels, in: CGRect(x: 0, y: 0, width: width, height: 1))
        let row = Data(bytes: try XCTUnwrap(context.data), count: Int(width))
        let canvas = Int(row[0])
        let surface: (UInt8) -> Bool = { abs(Int($0) - canvas) > 4 }
        XCTAssertEqual(try XCTUnwrap(row.firstIndex(where: surface)), 16, accuracy: 1, label)
        XCTAssertEqual(row.count - 1 - (try XCTUnwrap(row.lastIndex(where: surface))), 16, accuracy: 1, label)
    }

    @MainActor func testTaskWindowChanges() async throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .pad)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .zh
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        await app.startPreview(includeStage2: true)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        func show(_ tasks: TaskListState, height: CGFloat? = nil) {
            window.rootViewController = UIHostingController(rootView: Workbench(initialArea: .tasks, initialTasks: tasks)
                .frame(height: height)
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale))
            window.makeKeyAndVisible()
        }
        show(TaskListState())
        window.traitOverrides.preferredContentSizeCategory = .extraExtraExtraLarge
        for width: CGFloat in [960, 370, 600, 510, 834] {
            window.frame = CGRect(x: 0, y: 0, width: width, height: width == 600 ? 352 : 834)
            try await Task.sleep(for: .milliseconds(500))
            try await screenshot(window, "Tasks-\(Int(width))")
            XCTAssertEqual(window.bounds.width, width, accuracy: 1)
        }
        // A docked keyboard reduces usable height without switching to compact layout.
        show(TaskListState(), height: 360)
        try await screenshot(window, "Task-rail-short")
        var view = window.hitTest(CGPoint(x: 28, y: window.bounds.midY), with: nil)
        while let next = view, !(next is UIScrollView) { view = next.superview }
        let rail = try XCTUnwrap(view as? UIScrollView)
        let viewport = rail.bounds.inset(by: rail.adjustedContentInset)
        XCTAssertEqual(viewport.width, 56, accuracy: 1)
        XCTAssertGreaterThan(rail.contentSize.height, viewport.height)
        rail.contentOffset.y = rail.contentSize.height - viewport.height - rail.adjustedContentInset.top
        try await screenshot(window, "Task-rail-scrolled")
        for offset: CGFloat in [32, 80] {
            let point = rail.convert(CGPoint(x: 28, y: rail.contentSize.height - offset), to: window)
            XCTAssertTrue(window.safeAreaLayoutGuide.layoutFrame.contains(point))
            XCTAssertTrue(window.hitTest(point, with: nil)?.isDescendant(of: rail) == true)
        }
        let task = try XCTUnwrap(app.workspace.tasks.first { $0.code == "T-006" })
        show(TaskListState(filter: .planned, query: task.code, selection: task))
        for width: CGFloat in [960, 370, 834] {
            window.frame.size.width = width
            try await Task.sleep(for: .milliseconds(700))
            try await screenshot(window, "Task-detail-\(Int(width))")
        }
        app.workspace.tasks.removeAll { $0.id == task.id }
        try await Task.sleep(for: .milliseconds(500))
        try await screenshot(window, "Task-return-query")
        show(TaskListState())
        app.workspace.tasks = []
        try await screenshot(window, "Tasks-no-open")
    }

    private struct InspectorSheetFrame {
        let frame: CGRect
        var nested = false

        func matchesBottom(of native: Self) -> Bool {
            guard !nested, !native.nested, !frame.isEmpty, !native.frame.isEmpty else { return false }
            // Either detent can be selected. Only the top edge may move independently.
            return abs(frame.minX - native.frame.minX) <= 2 &&
                abs(frame.maxX - native.frame.maxX) <= 2 &&
                abs(frame.maxY - native.frame.maxY) <= 2
        }
    }

    func testInspectorBottomGeometry() {
        let host = CGRect(x: 0, y: 0, width: 613, height: 834)
        for gap: CGFloat in [0, 8] {
            let bounds = host.insetBy(dx: gap, dy: gap)
            let native = InspectorSheetFrame(frame: bounds)
            let panel = bounds.divided(atDistance: bounds.height * 0.72, from: .maxYEdge).slice
            let actual = InspectorSheetFrame(frame: panel)
            XCTAssertTrue(actual.matchesBottom(of: native))
            XCTAssertTrue(InspectorSheetFrame(frame: panel.offsetBy(dx: 0, dy: -2)).matchesBottom(of: native))
            for offset: CGFloat in [-3, 3] {
                XCTAssertFalse(InspectorSheetFrame(frame: panel.offsetBy(dx: offset, dy: 0)).matchesBottom(of: native))
                XCTAssertFalse(InspectorSheetFrame(frame: panel.offsetBy(dx: 0, dy: offset)).matchesBottom(of: native))
            }
            XCTAssertFalse(InspectorSheetFrame(frame: panel.insetBy(dx: 3, dy: 0)).matchesBottom(of: native))
            XCTAssertFalse(InspectorSheetFrame(frame: panel.insetBy(dx: 0, dy: 12)).matchesBottom(of: native))
            XCTAssertFalse(InspectorSheetFrame(frame: panel, nested: true).matchesBottom(of: native))
            XCTAssertFalse(actual.matchesBottom(of: InspectorSheetFrame(frame: bounds, nested: true)))
        }
    }

    @MainActor private struct InspectorSample {
        let panel: InspectorSheetFrame
        let sizes: [CGSize]
        let horizontal: [UIUserInterfaceSizeClass]
        let vertical: [UIUserInterfaceSizeClass]
        let textSize: UIContentSizeCategory

        init(window: UIWindow, sheet: UIViewController) throws {
            let presenter = try XCTUnwrap(sheet.presentingViewController)
            let container = try XCTUnwrap(sheet.presentationController?.containerView)
            XCTAssertTrue(sheet.view.window === window && container.window === window)
            let traits = [window.traitCollection, presenter.traitCollection, container.traitCollection, sheet.traitCollection]
            sizes = [window.bounds.size, presenter.view.bounds.size, container.bounds.size]
            horizontal = traits.map(\.horizontalSizeClass)
            vertical = traits.map(\.verticalSizeClass)
            textSize = window.traitCollection.preferredContentSizeCategory
            panel = InspectorSheetFrame(frame: sheet.view.convert(sheet.view.bounds, to: window),
                                        nested: sheet.presentedViewController != nil)
        }
    }

    // No Workbench, PaiDetailsSheet or presentation-container overrides in the control.
    private struct NativeInspectorReference: View {
        let shown: Bool

        var body: some View {
            Color.clear.sheet(isPresented: .constant(shown)) {
                Color.clear
                    .presentationDetents([.fraction(0.72), .large])
                    .presentationDragIndicator(.visible)
                    .presentationCompactAdaptation(.sheet)
            }
            .environment(\.horizontalSizeClass, .compact)
        }
    }

    @MainActor private func checkNativeBottom(_ sample: InspectorSample, in window: UIWindow, locale: Locale) async throws {
        let frame = window.frame
        let category = window.traitCollection.preferredContentSizeCategory
        defer {
            window.rootViewController = nil
            window.frame = frame
            window.traitOverrides.preferredContentSizeCategory = category
        }
        func reference(_ shown: Bool) -> some View {
            NativeInspectorReference(shown: shown).environment(\.locale, locale)
        }
        let host = UIHostingController(rootView: reference(false))
        window.rootViewController = host
        window.frame.size = sample.sizes[0]
        window.traitOverrides.preferredContentSizeCategory = sample.textSize
        window.makeKeyAndVisible()
        host.rootView = reference(true)
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            guard let sheet = host.presentedViewController else { return false }
            return sheet.viewIfLoaded?.window === window && !sheet.isBeingPresented && sheet.transitionCoordinator == nil
        }, object: nil)
        await fulfillment(of: [ready], timeout: 5)
        window.layoutIfNeeded()
        let native = try InspectorSample(window: window, sheet: XCTUnwrap(host.presentedViewController))
        XCTAssertFalse(window.traitOverrides.contains(UITraitHorizontalSizeClass.self))
        XCTAssertEqual(sample.sizes, native.sizes)
        XCTAssertEqual(sample.horizontal, native.horizontal)
        XCTAssertEqual(sample.vertical, native.vertical)
        XCTAssertEqual(sample.textSize, native.textSize)
        print("Bottom sheet", window.bounds.size, "native", native.panel.frame, "details", sample.panel.frame)
        XCTAssertTrue(sample.panel.matchesBottom(of: native.panel),
                      "Expected one native bottom sheet. Details: \(sample.panel), control: \(native.panel)")
        host.rootView = reference(false)
        let closed = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in host.presentedViewController == nil }, object: nil)
        await fulfillment(of: [closed], timeout: 5)
    }

    @MainActor func testInspectorLayout() async throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad inspector") }
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), store: store, transport: MockProtocol.session(), storage: storage)
        app.loading = false
        app.session = try await app.auth.restore()
        MockProtocol.respond = { request in
            XCTAssertNotEqual(request.url?.lastPathComponent, "messages", "Resizing must not reload the current page")
            return (200, MockProtocol.json([]))
        }
        defer { MockProtocol.respond = nil }
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for language in [Language.zh, .en] {
            p.language = language
            window.overrideUserInterfaceStyle = p.chinese ? .light : .dark
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            var page = HostExample.page()
            var row = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
            row["name"] = p.text("展览策划", "Exhibition planning and museum education research assistant")
            row["summary"] = p.text("收集各地展览资料，按举办时间归纳。", "Collect regional exhibition schedules and organize them by date.")
            row["effective_chat_model"] = ["provider": "openai", "model": "gpt-6.3-astra", "reasoning_effort": "high",
                                            "speed": "fast", "inherited": true, "inherited_from": "device"]
            row["memory_updated_at"] = NSNull()
            page["bots"] = [row]
            app.workspace = try await HostExample.install(page, on: hosts)
            let bot = try XCTUnwrap(app.workspace.bots.first)
            var chat = Conversation(id: "tour", botID: bot.id, title: p.text("春季展览", "Spring exhibition"))
            chat.next_before_cursor = "earlier"
            chat.messages = [
                .init(user: true, content: p.text("春季展览哪天开幕？", "When does the spring exhibition open?")),
                .init(user: false, content: p.text("3 月 8 日上午 10 点开幕。", "It opens on March 8 at 10 am."))
            ]
            app.conversations = [chat]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
            let draft = p.text("把开幕时间记下来", "Save the opening time")
            app.setDraftText(draft, sessionID: chat.id)
            window.rootViewController = UIHostingController(rootView: Workbench(initialTabs: tabs, initialMemberInspector: true)
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            var presented: UIViewController?
            var bottomSamples: [InspectorSample] = []
            for (step, width) in [CGFloat(1210), 1100, 1099, 1000, 834, 740, 669, 640, 614, 613, 600, 510, 614, 640, 834, 1099, 1100, 1210].enumerated() {
                window.frame = CGRect(x: 0, y: 0, width: width, height: width == 834 ? 1210 : 834)
                window.traitOverrides.preferredContentSizeCategory = width == 740 ? .extraExtraExtraLarge : .large
                if step == 0 {
                    // Check continuity after the fixture has actually entered chat.
                    let entered = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                        app.activeConversation == chat.id
                    }, object: nil)
                    await fulfillment(of: [entered], timeout: 5)
                }
                let proposal = window.safeAreaLayoutGuide.layoutFrame
                let scale = UIFont.preferredFont(forTextStyle: .body, compatibleWith: window.traitCollection).pointSize / 17
                let placement = WorkbenchSpace(size: proposal.size, textScale: scale).details
                XCTAssertEqual(placement == .bottom, width < 614 || width == 740, "740 pt uses XXXL text")
                let needsSheet = placement.sidebarWidth == nil
                let transitioned = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                    let controller = window.rootViewController?.presentedViewController
                    return needsSheet ? controller?.viewIfLoaded?.window != nil && controller?.isBeingDismissed == false : controller == nil
                }, object: nil)
                await fulfillment(of: [transitioned], timeout: 5)
                try await screenshot(window, "Inspector-\(p.language.rawValue)-\(step)-\(Int(width))")
                // Read the safe frame and the presented frame in the same layout pass.
                // During the detent transition the system can change the bottom inset.
                let available = window.safeAreaLayoutGuide.layoutFrame
                XCTAssertEqual(WorkbenchSpace(size: available.size, textScale: scale).details, placement)
                print("Details window", width, "before", proposal, "safe", available, "placement", placement)
                if needsSheet {
                    let sheet = try XCTUnwrap(window.rootViewController?.presentedViewController)
                    if let presented { XCTAssertTrue(sheet === presented, "Switching detents must preserve the detail stack") }
                    else { presented = sheet }
                    XCTAssertNil(sheet.presentedViewController)
                    let frame = sheet.view.convert(sheet.view.bounds, to: window)
                    let container = try XCTUnwrap(sheet.presentationController?.containerView)
                    let presenter = try XCTUnwrap(sheet.presentingViewController)
                    print("Details frame", width, frame, "scene", scene.coordinateSpace.bounds.size,
                          "window", window.bounds.size, window.traitCollection.horizontalSizeClass.rawValue,
                          "presenter", presenter.view.bounds.size, presenter.traitCollection.horizontalSizeClass.rawValue,
                          "container", container.bounds.size, container.traitCollection.horizontalSizeClass.rawValue,
                          "sheet", sheet.traitCollection.horizontalSizeClass.rawValue)
                    XCTAssertEqual(presenter.traitCollection.horizontalSizeClass, window.traitCollection.horizontalSizeClass)
                    XCTAssertFalse(window.traitOverrides.contains(UITraitHorizontalSizeClass.self))
                    XCTAssertEqual(frame.midX, available.midX, accuracy: 2)
                    if placement == .bottom {
                        bottomSamples.append(try InspectorSample(window: window, sheet: sheet))
                    } else {
                        XCTAssertEqual(frame.midY, window.bounds.midY, accuracy: 24)
                        XCTAssertGreaterThan(frame.minX, available.minX)
                        XCTAssertLessThan(frame.maxX, available.maxX)
                    }
                } else {
                    XCTAssertNil(window.rootViewController?.presentedViewController)
                    presented = nil
                }
                XCTAssertEqual(app.activeConversation, chat.id)
                XCTAssertEqual(app.draftText(for: chat.id), draft)
                XCTAssertEqual(window.bounds.width, width, accuracy: 1)
            }
            // Keep the workbench and its sheet alive for the complete round trip.
            // Only then reuse the same UIWindow for independent native presentations.
            for sample in bottomSamples { try await checkNativeBottom(sample, in: window, locale: p.locale) }
        }
    }

    @MainActor func testThinkingAppearance() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        app.loading = false
        app.notificationReady = true
        let hosts = try XCTUnwrap(app.hosts)
        hosts.reset(HostExample.account)
        _ = hosts.receive(.ready, from: HostExample.account)
        app.workspace = try await HostExample.install(HostExample.page(), on: hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let url = try XCTUnwrap(Bundle(for: HostSetupTests.self).url(forResource: "default-photos", withExtension: "json"))
        let photos = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: url))
        let photo = try XCTUnwrap(photos[SoftAvatarCatalog.ellaID])
        for (language, dark, seconds, custom) in [(Language.zh, false, 0, false), (.en, true, 12, false),
                                                  (.zh, true, 83, false), (.en, false, 83, false), (.zh, true, 0, true)] {
            let large = language == .en && !dark
            p.language = language
            var bot = try XCTUnwrap(app.workspace.bots.first)
            bot.name = large ? "Ella · Museum exhibition and public education project coordinator" : p.text("艾拉", "Ella")
            if custom { bot.name = "星拍" }
            bot.kind = custom ? .member : .secretary
            bot.avatar = custom ? try XCTUnwrap(photos["mascot:panda"]) : photo
            XCTAssertNotNil(bot.animation(for: .work))
            app.workspace.bots = [bot]
            var chat = Conversation(id: "s", botID: bot.id, title: p.text("周末计划", "Weekend plans"))
            chat.next_before_cursor = ""
            chat.active_turn_id = "turn"
            chat.messages = [.init(user: true, content: p.text("周末去哪儿看展？", "Which exhibitions could we see this weekend?"))]
            chat.messages[0].turn_id = "turn"
            chat.messages[0].created_at = "2026-12-25T03:00:00Z"
            app.liveChatStreams = LiveChatStreams()
            app.conversations = [chat]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
            let root = Group {
                if pad { Workbench(initialTabs: tabs) }
                else { NavigationStack { BotChat(bot: bot, requestedSession: chat.id) } }
            }
            .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
            .environment(\.scenePhase, .active).environment(\.dynamicTypeSize, large ? .accessibility2 : .large)
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.rootViewController = UIHostingController(rootView: root)
            window.makeKeyAndVisible()
            if pad { window.frame = CGRect(x: 0, y: 0, width: large ? 840 : 1210, height: 834) }
            let name = "thinking-\(pad ? "pad" : "phone")-\(language.rawValue)-\(dark ? "dark" : "light")"
            if custom {
                let prefix = "custom-work-" + (pad ? "pad" : "phone")
                app.conversations[0].active_turn_id = nil
                let idle = try await awaitPortrait(window) { $0.clock.action == .idle && $0.completed > 0 }
                let first = idle.completed
                try await screenshot(window, prefix + "-idle")
                app.workspace.workers = [.init(id: "device", bot_id: bot.id, task: "", status: "running", node_id: "node",
                                               engine: "", log_summary: "", session_id: "another-topic")]
                XCTAssertEqual(app.headerMotion(for: bot.id), .device)
                app.conversations[0].runtime_activity = .init(running: true, active_turn: false, running_workers: 1,
                                                             active_collaborations: 1, pending_receipts: 0, queued_messages: 0)
                XCTAssertEqual(app.headerMotion(for: bot.id), .work)
                try await screenshot(window, prefix + "-first")
                let working = try await awaitPortrait(window) { $0.clock.pose.work == 1 && $0.completed > first }
                XCTAssertTrue(working === idle)
                try await screenshot(window, prefix + "-second")
                app.showsGlobalSearch = true
                let covered = try await awaitPortrait(window) { !$0.drawing && !$0.sleeping && $0.completed == $0.submitted }
                let held = covered.completed
                try await screenshot(window, prefix + "-covered")
                XCTAssertEqual(covered.submitted, held)
                app.showsGlobalSearch = false
                let resumed = try await awaitPortrait(window) { $0.completed > held && $0.drawing }
                XCTAssertTrue(covered === resumed)
                app.workspace.workers = []
                app.conversations[0].runtime_activity = nil
                XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
                try await screenshot(window, prefix + "-restored")
                continue
            }
            let now = ContinuousClock.now
            XCTAssertTrue(app.liveChatStreams.event(try streamEvent("start", 0, bot: bot.id), start: now - .seconds(seconds)))
            if seconds == 0 {
                try await screenshot(window, name + "-before")
                try await Task.sleep(until: now + .seconds(3), clock: .continuous)
            }
            try await screenshot(window, name + "-during")
            XCTAssertEqual(app.activeConversation, chat.id)
            if seconds == 0 {
                XCTAssertTrue(app.liveChatStreams.event(try streamEvent("delta", 1, delta: "可以去市美术馆。", bot: bot.id)))
                try await screenshot(window, name + "-first")
                app.liveChatStreams = LiveChatStreams()
                app.conversations[0].active_turn_id = nil
                XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
                try await screenshot(window, name + "-idle")
                app.workspace.workers = [Worker(id: "device", bot_id: bot.id, task: "", status: "running", node_id: "node",
                                                engine: "", log_summary: "", session_id: "another-topic")]
                XCTAssertEqual(app.headerMotion(for: bot.id), .device)
                app.conversations[0].runtime_activity = .init(running: true, active_turn: false, running_workers: 1,
                                                             active_collaborations: 1, pending_receipts: 0, queued_messages: 0)
                XCTAssertEqual(app.headerMotion(for: bot.id), .work)
                try await screenshot(window, name + "-other-topic-work")
                app.workspace.workers = []
                app.conversations[0].runtime_activity = nil
                XCTAssertEqual(app.headerMotion(for: bot.id), .idle)
                try await screenshot(window, name + "-restored")
            }
        }
    }

    @MainActor private func noticeFixture() async throws -> (AppState, Bot) {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        app.loading = false
        let hosts = try XCTUnwrap(app.hosts)
        hosts.reset(HostExample.account)
        _ = hosts.receive(.ready, from: HostExample.account)
        app.workspace = try await HostExample.install(HostExample.page(), on: hosts)
        return (app, try XCTUnwrap(app.workspace.bots.first))
    }

    // Deterministic inspection sheets from the real Metal pipeline, not a playback verdict.
    @MainActor func testPortraitSamples() throws {
        let mesh = try JellyMesh()
        let renderer = try JellyRenderer(mesh: mesh)
        var target = JellyRenderer.Target()
        var completed = 0
        for action in [HeaderMotion.ponder, .work, .idle] {
            var images: [UIImage] = []
            var sample = JellyClock(action)
            sample.tick(action == .ponder ? 2.44 : action == .work ? 0.836 : 63.4)
            for rgb in [0x6068DE, 0xF3892E, 0x388DE4, 0x138883, 0xEA86AE, 0] {
                for id in [0, 1, 7, 8] {
                    let rig = JellyRig(sample.pose, arms: mesh.arms, ornament: id)
                    let motion = PortraitMotion(action: action, rgb: rgb, ornament: id)
                    let edge = 336
                    let d = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .bgra8Unorm, width: edge, height: edge, mipmapped: false)
                    d.storageMode = .shared; d.usage = .renderTarget
                    let texture = try XCTUnwrap(renderer.device.makeTexture(descriptor: d))
                    let command = try XCTUnwrap(renderer.encode(rig, motion: motion, scale: 2*46/(112*2.1), into: texture, target: &target))
                    command.commit(); command.waitUntilCompleted()
                    XCTAssertEqual(command.status, .completed)
                    if command.status == .completed { completed += 1 }
                    let info = CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue
                    let context = try XCTUnwrap(CGContext(data: nil, width: edge, height: edge, bitsPerComponent: 8,
                                                           bytesPerRow: edge*4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: info))
                    texture.getBytes(try XCTUnwrap(context.data), bytesPerRow: edge*4, from: MTLRegionMake2D(0,0,edge,edge), mipmapLevel: 0)
                    images.append(UIImage(cgImage: try XCTUnwrap(context.makeImage()), scale: 3, orientation: .up))
                }
            }
            for dark in [true, false] {
                let sheet = UIGraphicsImageRenderer(size: CGSize(width: 448, height: 672)).image { context in
                    (dark ? UIColor.black : .white).setFill()
                    context.fill(CGRect(x: 0, y: 0, width: 448, height: 672))
                    for (i,image) in images.enumerated() { image.draw(at: CGPoint(x: i%4*112, y: i/4*112)) }
                }
                let shot = XCTAttachment(image: sheet)
                shot.name = "samples-\(dark ? "dark" : "light")-\(action.rawValue)"
                shot.lifetime = .keepAlways
                add(shot)
            }
        }
        XCTAssertEqual(completed, 72)
    }

    @MainActor func testJellySchedulingAndInteraction() async throws {
        let scene = try await activeScene(), window = UIWindow(windowScene: scene)
        let previous = scene.windows.first { $0.isKeyWindow }
        let view = JellySurface(frame: CGRect(x: 64, y: 94, width: 76, height: 44))
        defer { view.dispose(); window.isHidden = true; previous?.makeKeyAndVisible() }
        window.rootViewController = UIViewController()
        window.makeKeyAndVisible()
        window.rootViewController?.view.addSubview(view)
        var opens = 0
        view.open = { opens += 1 }
        view.failure = { _ in XCTFail("The Metal surface failed") }
        func configure(_ rgb: Int, paused: Bool = false, still: Bool = false) {
            view.configure(.init(motion: .init(action: .work, rgb: rgb, ornament: 1),
                                 size: 46, paused: paused, still: still, offline: false))
        }
        configure(0x6068DE)
        _ = try await awaitPortrait(window) { $0.completed > 0 && $0.clock.pose.swim == 0 }
        XCTAssertTrue(view.point(inside: CGPoint(x: 38, y: 18), with: nil))
        XCTAssertFalse(view.point(inside: CGPoint(x: 1, y: 3), with: nil))
        let time = view.clock.time
        for _ in 0..<30 { configure(0x6068DE) }
        configure(0xF3892E)
        XCTAssertEqual(view.clock.time, time)
        XCTAssertTrue(view.drawing)
        view.sendActions(for: .primaryActionTriggered)
        view.sendActions(for: .primaryActionTriggered)
        _ = try await awaitPortrait(window) { _ in opens > 0 }
        XCTAssertEqual(opens, 1)
        configure(0xF3892E, paused: true)
        _ = try await awaitPortrait(window) { $0.submitted == $0.completed }
        let before = view.completed, at = view.clock.time
        XCTAssertFalse(view.drawing || view.sleeping)
        try await Task.sleep(for: .milliseconds(250))
        XCTAssertEqual(before, view.submitted)
        configure(0xF3892E)
        XCTAssertEqual(at, view.clock.time)
        _ = try await awaitPortrait(window) { $0.completed > before + 2 }
        view.isHidden = true
        XCTAssertFalse(view.drawing || view.sleeping)
        view.isHidden = false
        XCTAssertTrue(view.drawing)
        configure(0xF3892E, still: true)
        _ = try await awaitPortrait(window) { $0.submitted == $0.completed }
        let still = view.submitted
        for _ in 0..<30 { configure(0xF3892E, still: true) }
        XCTAssertFalse(view.drawing || view.sleeping)
        XCTAssertTrue(view.accessibilityActivate())
        XCTAssertEqual(opens, 2)
        XCTAssertEqual(still, view.submitted)
        print("Portrait submitted=\(view.submitted) completed=\(view.completed) covered=0 still=0")
    }

    @MainActor func testPortraitAccessibilitySettings() async throws {
        let (app, member) = try await noticeFixture()
        let url = try XCTUnwrap(Bundle(for: HostSetupTests.self).url(forResource: "default-photos", withExtension: "json"))
        let photos = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: url))
        var bot = member
        bot.avatar = try XCTUnwrap(photos["mascot:octopus"])
            .replacingOccurrences(of: "393878:7:-3300:-1600:", with: "F3892E:7:2700:-2100:")
        XCTAssertEqual(bot.animation(for: .work), .init(action: .work, rgb: 0xF3892E, ornament: 7, camera: [2700, -2100]))
        let chat = Conversation(id: "s", botID: bot.id, title: "复核")
        app.conversations = [chat]
        app.workspace.collaborations = [.init(id: "c", kind: "request", from_bot_id: bot.id, to_bot_id: "peer",
                                               origin_session_id: chat.id, target_session_id: "other", title: "", status: "running")]
        let scene = try await activeScene(), window = UIWindow(windowScene: scene)
        let previous = scene.windows.first { $0.isKeyWindow }
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        var opened: ChatPanelTab?
        let panel = Binding(get: { opened }, set: { opened = $0 })
        func root(reduced: Bool, opaque: Bool) -> some View {
            Color.clear.modifier(ChatHeader(panel: panel, bot: bot, session: chat, prepare: {}) { EmptyView() })
                .environmentObject(app).environmentObject(app.preferences).environment(\.scenePhase, .active)
                .environment(\._accessibilityReduceMotion, reduced)
                .environment(\._accessibilityReduceTransparency, opaque)
        }
        let host = UIHostingController(rootView: root(reduced: false, opaque: true))
        window.rootViewController = host
        window.makeKeyAndVisible()
        let view = try await awaitPortrait(window) { $0.clock.pose.work == 1 && $0.completed > 0 && $0.drawing }
        XCTAssertFalse(view.clock.still)
        for opaque in [false, true] {
            host.rootView = root(reduced: true, opaque: opaque)
            let still = try await awaitPortrait(window) { $0.clock.still && $0.submitted == $0.completed }
            XCTAssertTrue(still === view)
            XCTAssertEqual(still.clock.action, .work)
            XCTAssertEqual(still.clock.pose.photo, 1)
            XCTAssertEqual(still.clock.pose.work, 0)
            XCTAssertFalse(still.drawing || still.sleeping)
            let count = still.completed
            try await Task.sleep(for: .milliseconds(200))
            XCTAssertEqual(still.submitted, count)
        }
        XCTAssertTrue(view.accessibilityActivate())
        XCTAssertEqual(opened, .activity)
        opened = nil
        app.workspace.collaborations = []
        app.conversations[0].active_turn_id = "thinking"
        _ = try await awaitPortrait(window) { $0.clock.still && $0.clock.action == .ponder }
        XCTAssertEqual(view.clock.pose.photo, 1)
        host.rootView = root(reduced: false, opaque: true)
        let resumed = try await awaitPortrait(window) { $0.clock.pose.ponder == 1 && $0.drawing }
        XCTAssertTrue(resumed === view)
        XCTAssertEqual(view.clock.pose.swim, 0)
    }

    @MainActor func testPortraitActivity() async throws {
        let (app, member) = try await noticeFixture()
        let p = app.preferences
        p.language = .zh
        app.notificationReady = true
        let url = try XCTUnwrap(Bundle(for: HostSetupTests.self).url(forResource: "default-photos", withExtension: "json"))
        let photos = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: url))
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let lines = ["周末想去看展，顺便逛一下附近的书店。", "先去市美术馆看水彩展，午饭后沿河散步，最后到书店休息。",
                     "美术馆几点开门？", "周六上午九点开门。建议从南门入馆，二层是常设展，三层是临时展厅。",
                     "把上午的安排再放慢一点。", "那就十点出发，先看水彩展。午餐可以选河边的小店，书店放在下午三点。"]
        func history(_ view: UIView) -> UIScrollView? {
            if let scroll = view as? UIScrollView, scroll.contentSize.height > window.bounds.height * 2 { return scroll }
            for child in view.subviews {
                if let list = history(child) { return list }
            }
            return nil
        }
        let black = try await captureJellyPhoto("jelly:1:000000:7:-3300:-1600:")
        XCTAssertTrue(black.hasPrefix("jelly:1:000000:7:"))
        for id in ["ella", "visual-orange", "panda", "lion", "rabbit", "black"] {
            var bot = member
            let original = id == "ella"
            bot.name = original ? "艾拉" : "小禾"
            bot.kind = original ? .secretary : .member
            bot.avatar = try XCTUnwrap(id == "black" ? black : photos["mascot:" + id])
            app.workspace.bots = [bot]
            app.workspace.workers = []
            var chat = Conversation(id: "s", botID: bot.id, title: "周末计划")
            chat.next_before_cursor = ""
            chat.messages = (0..<37).map { ChatMessage(id: "plan-\($0)", user: $0.isMultiple(of: 2), content: lines[$0 % lines.count]) }
            chat.messages[36].turn_id = "turn"
            chat.active_turn_id = "turn"
            app.conversations = [chat]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
            let root = Group {
                if pad { Workbench(initialTabs: tabs) }
                else { NavigationStack { BotChat(bot: bot, requestedSession: chat.id) } }
            }.environmentObject(p).environmentObject(app).environment(\.locale, p.locale).environment(\.scenePhase, .active)
            window.rootViewController = UIHostingController(rootView: root)
            window.makeKeyAndVisible()
            let surface = try await awaitPortrait(window) { $0.completed > 0 && $0.clock.pose.swim == 0 }
            func capture(_ clip: String, _ motion: HeaderMotion) async throws {
                XCTAssertEqual(window.bounds.size, scene.coordinateSpace.bounds.size)
                XCTAssertEqual(app.headerMotion(for: bot.id), motion)
                XCTAssertEqual(bot.animation(for: motion)?.action, motion)
                let live = try await awaitPortrait(window) { $0.clock.action == motion }
                XCTAssertTrue(live === surface)
                let start = ContinuousClock.now, before = surface.completed
                for style in [UIUserInterfaceStyle.light, .dark] {
                    window.overrideUserInterfaceStyle = style
                    try await screenshot(window, "\(pad ? "pad" : "phone")-\(style == .dark ? "dark" : "light")-\(id)-\(clip)")
                }
                let count = surface.completed - before
                print("Portrait \(clip) completed=\(count) interval=\(ContinuousClock.now-start) link=\(surface.drawing) wake=\(surface.sleeping)")
                if motion == .device || clip == "nap" || clip == "scroll" {
                    XCTAssertFalse(surface.drawing)
                    XCTAssertEqual(count, 0)
                } else {
                    XCTAssertTrue(surface.drawing)
                    XCTAssertGreaterThan(count, 0)
                }
            }
            try await capture("ponder", .ponder)
            app.conversations[0].active_turn_id = nil
            app.conversations[0].runtime_activity = .init(running: true, active_turn: false, running_workers: 0,
                                                         active_collaborations: 1, pending_receipts: 0, queued_messages: 0)
            try await Task.sleep(for: .seconds(1))
            try await capture("work", .work)
            app.conversations[0].runtime_activity?.active_collaborations = 0
            app.conversations[0].runtime_activity?.running_workers = 1
            app.workspace.workers = [.init(id: "visit", bot_id: bot.id, task: "整理周末参观计划", status: "running",
                                           node_id: "node", engine: "codex", log_summary: "", session_id: chat.id)]
            _ = try await awaitPortrait(window) { $0.clock.action == .device && !$0.drawing && $0.submitted == $0.completed }
            XCTAssertFalse(surface.sleeping)
            XCTAssertEqual(ChatPanelTab.opening(for: app.chatWork(for: app.conversations[0])), .activity)
            try await capture("dispatched", .device)
            app.workspace.workers.removeAll()
            app.conversations[0].runtime_activity = nil
            _ = try await awaitPortrait(window) { $0.clock.schedule == .idle }
            try await capture("idle", .idle)
            if id == "ella" {
                _ = try await awaitPortrait(window, seconds: 85) { $0.sleeping && $0.submitted == $0.completed }
                XCTAssertEqual(surface.clock.pose.doze, 1)
                try await capture("nap", .idle)
                _ = try await awaitPortrait(window, seconds: 10) { !$0.sleeping && !$0.drawing && $0.submitted == $0.completed }
            }
            app.searchMessageJump = .init(sessionID: chat.id, messageID: "plan-19")
            try await Task.sleep(for: .milliseconds(2_100)) // Let the jump highlight disappear before inspecting the fade.
            let list = try XCTUnwrap(history(window))
            list.setContentOffset(CGPoint(x: 0, y: list.contentSize.height / 2 + (pad ? 35 : 80)), animated: false)
            try await capture(id == "ella" ? "scroll" : "scroll-active", .idle)
            XCTAssertGreaterThan(list.contentOffset.y, 0)
            XCTAssertLessThan(list.contentOffset.y + list.bounds.height, list.contentSize.height)
        }
    }

    private func compaction(_ id: String) throws -> ChatMessage {
        try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json([
            "id": id, "session_id": "s", "role": "system", "status": "sent", "content": "",
            "created_at": "2026-12-25T03:00:00Z", "context_compaction": ["summarized_messages": 18]
        ]))
    }

    @MainActor func testMemoryUpdateAppearance() async throws {
        let (app, bot) = try await noticeFixture()
        let p = app.preferences
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        for (language, dark, large) in [(Language.zh, false, false), (.en, true, false), (.zh, true, true), (.en, false, true)] {
            p.language = language
            var chat = Conversation(id: "s", botID: bot.id, title: p.text("本周安排", "Weekly plan"))
            chat.is_main = !large
            chat.next_before_cursor = ""
            let once = language == .zh && !large
            let counts = ["added": 1, "edited": language == .zh && large ? 1 : 0, "removed": once ? 0 : 2]
            let notice = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json([
                "id": "m", "session_id": "s", "role": "system", "status": "sent", "content": "",
                "created_at": "2026-12-25T03:00:00Z", "memory_update": counts
            ]))
            var reply = ChatMessage(user: false, content: p.text("安排好了。", "All set."))
            reply.created_at = "2026-12-25T03:00:01Z"
            chat.messages = [.init(user: true, content: p.text("请更新本周安排。", "Update this week’s plan.")), notice, try compaction("n"), reply]
            app.conversations = [chat]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
            let root = Group {
                if pad { Workbench(initialTabs: tabs) }
                else { NavigationStack { BotChat(bot: bot, requestedSession: chat.id) } }
            }
            .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
            .environment(\.scenePhase, .active)
            .environment(\.dynamicTypeSize, large ? .accessibility2 : .large)
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.rootViewController = UIHostingController(rootView: root)
            window.makeKeyAndVisible()
            if pad { window.frame = CGRect(x: 0, y: 0, width: large ? 840 : 1210, height: 834) }
            try await screenshot(window, "memory-\(pad ? "pad" : "phone")-\(language.rawValue)-\(dark ? "dark" : "light")")
            XCTAssertEqual(app.activeConversation, "s")
        }
    }

    @MainActor func testToolStepStream() async throws {
        let (app, member) = try await noticeFixture()
        let p = app.preferences
        p.language = .zh
        app.notificationReady = true
        let url = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "default-photos", withExtension: "json"))
        var bot = member
        bot.name = "艾拉"
        bot.kind = .secretary
        bot.avatar = try XCTUnwrap(JSONDecoder().decode([String: String].self, from: Data(contentsOf: url))["mascot:ella"])
        app.workspace.bots = [bot]
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        for theme in ["light", "dark"] {
            var chat = Conversation(id: "s", botID: bot.id, status: "running")
            chat.active_turn_id = "turn"
            chat.next_before_cursor = ""
            var owner = ChatMessage(id: "owner", user: true, content: "按上次的约定检查项目。")
            owner.turn_id = "turn"
            owner.position = 1
            chat.messages = [owner]
            app.workspace.workers = []
            app.liveChatStreams = LiveChatStreams()
            app.conversations = [chat]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
            let root = Group {
                if UIDevice.current.userInterfaceIdiom == .pad { Workbench(initialTabs: tabs) }
                else { NavigationStack { BotChat(bot: bot, requestedSession: chat.id) } }
            }.environmentObject(p).environmentObject(app).environment(\.locale, p.locale).environment(\.scenePhase, .active)
            window.overrideUserInterfaceStyle = theme == "dark" ? .dark : .light
            window.rootViewController = UIHostingController(rootView: root)
            window.makeKeyAndVisible()
            let body = "我先核对上次的约定。"
            XCTAssertTrue(try app.liveChatStreams.event(streamEvent("delta", 1, delta: body, bot: bot.id)))
            try await screenshot(window, "steps-\(theme)-transition")
            XCTAssertEqual(app.activeConversation, chat.id)
            var text = ChatMessage(id: "body", user: false, content: body)
            text.activity_turn_id = "turn"
            text.position = 2
            chat.messages.append(text)
            XCTAssertTrue(try app.liveChatStreams.event(streamEvent("snapshot", 2, text: "", bot: bot.id)))
            let labels = [("搜索记忆", "Searching memory"), ("读取技能", "Reading a skill"), ("查看设备", "Checking devices")]
            var steps: [[String: String]] = []
            for (i, label) in labels.enumerated() {
                steps.append(["id": String(i), "label": label.0, "label_en": label.1, "status": "running"])
                for phase in ["running", "succeeded"] {
                    steps[i]["status"] = phase
                    let group: [String: Any] = ["id": "tools", "session_id": "s", "role": "system", "content": "",
                                                "status": "sent", "position": 3, "activity_turn_id": "turn",
                                                "created_at": "2026-12-25T03:00:00Z", "tool_steps": steps]
                    var update = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json([
                        "id": "s", "bot_id": bot.id, "status": "running", "active_turn_id": "turn",
                        "changed_message_ids": ["tools"], "messages": [group]
                    ]))
                    update.applyMessageChanges(to: chat)
                    chat = update
                    app.conversations = [chat]
                    XCTAssertEqual(chat.messagesWithLiveReply(nil).map(\.id), ["owner", "body", "tools"])
                    XCTAssertNil(app.liveChatStreams.waitingRow(in: chat))
                    XCTAssertEqual(app.headerMotion(for: bot.id), .work)
                    if phase == "running" {
                        try await screenshot(window, "steps-\(theme)-running-\(i + 1)")
                    }
                }
            }
            var card = ChatMessage(id: "dispatch", user: false, content: "")
            card.position = 4
            card.activity_turn_id = "turn"
            card.task_card = .previewDevice("mac", task: "检查项目", status: "running")
            card.task_card?.to_name = "Mac"
            chat.messages.append(card)
            app.conversations = [chat]
            app.workspace.workers = [.init(id: "mac", bot_id: bot.id, task: "检查项目", status: "running",
                                           node_id: "node", engine: "codex", log_summary: "", session_id: chat.id)]
            XCTAssertEqual(app.headerMotion(for: bot.id), .device)
            XCTAssertNil(app.liveChatStreams.waitingRow(in: chat))
            try await screenshot(window, "steps-\(theme)-dispatched")
        }
    }

    @MainActor func testMarkdownReplyStream() async throws {
        let file = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "reply", withExtension: "md"))
        let source = try String(contentsOf: file, encoding: .utf8)
        let (app, bot) = try await noticeFixture()
        app.preferences.language = .zh
        var chat = Conversation(id: "s", botID: bot.id, status: "running")
        chat.next_before_cursor = ""
        chat.active_turn_id = "turn"
        chat.messages = (0..<36).map { ChatMessage(id: "old-\($0)", user: false, content: "检查记录 \($0)") }
        app.conversations = [chat]
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let root = NavigationStack { BotChat(bot: bot, requestedSession: chat.id) }
            .environmentObject(app.preferences).environmentObject(app).environment(\.scenePhase, .active)
        window.rootViewController = UIHostingController(rootView: root)
        window.makeKeyAndVisible()
        func history(_ view: UIView) -> UIScrollView? {
            if let scroll = view as? UIScrollView, scroll.contentSize.height > window.bounds.height { return scroll }
            for child in view.subviews {
                if let list = history(child) { return list }
            }
            return nil
        }
        func advance(_ n: Int, _ chunk: String) throws {
            XCTAssertTrue(try app.liveChatStreams.event(streamEvent("delta", n, delta: chunk, bot: bot.id)))
        }
        try advance(1, String(source.prefix(1)))
        try await Task.sleep(for: .milliseconds(700))
        let list = try XCTUnwrap(history(window))
        let signal = try XCTUnwrap(app.liveChatStreams.entries["s"]?.signal)
        var count = 0, updates = 0
        let leaf = signal.objectWillChange.sink { count += 1 }
        let shell = app.objectWillChange.sink { updates += 1 }
        defer { leaf.cancel(); shell.cancel() }
        let initialHeight = list.contentSize.height
        var remaining = source.dropFirst()
        var intervals = [TimeInterval]()
        while !remaining.isEmpty {
            let chunk = remaining.prefix(7)
            let start = CACurrentMediaTime()
            try advance(intervals.count + 2, String(chunk))
            remaining = remaining[chunk.endIndex...]
            try await Task.sleep(for: .milliseconds(8))
            intervals.append(CACurrentMediaTime() - start)
        }
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertGreaterThan(intervals.count, 100)
        XCTAssertEqual(count, intervals.count)
        XCTAssertEqual(updates, 0)
        let contentUpdates = (bubble: count, shell: updates)
        XCTAssertEqual(app.liveChatStreams.entries["s"]?.stream.text, source)
        XCTAssertGreaterThan(list.contentSize.height, initialHeight + 500)
        let gap = list.contentSize.height - list.bounds.height - list.contentOffset.y
        XCTAssertEqual(gap, 0, accuracy: 2)
        try await screenshot(window, "reply-stream-follow")
        app.searchMessageJump = .init(sessionID: chat.id, messageID: "old-20")
        try await Task.sleep(for: .milliseconds(800))
        let position = list.contentOffset.y
        XCTAssertLessThan(position, list.contentSize.height * 0.6)
        for n in 1...40 {
            try advance(intervals.count + 1 + n, "继续核对。")
            try await Task.sleep(for: .milliseconds(8))
            XCTAssertEqual(list.contentOffset.y, position, accuracy: 1)
        }
        // A delta arrives faster than a display frame. Compare settled layouts on both sides of end.
        let pendingHeight = list.contentSize.height
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertEqual(list.contentOffset.y, position, accuracy: 1)
        let height = list.contentSize.height
        XCTAssertTrue(try app.liveChatStreams.event(streamEvent("end", intervals.count + 42, bot: bot.id)))
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertEqual(list.contentOffset.y, position, accuracy: 1)
        let handoff = list.contentSize.height - height
        XCTAssertEqual(handoff, 0, accuracy: 2)
        var final = try XCTUnwrap(app.liveChatStreams.message(for: chat.id))
        final.id = "persisted"
        chat.messages.append(final)
        chat.active_turn_id = nil
        chat.status = "idle"
        app.conversations = [chat]
        app.liveChatStreams.reconcile([chat])
        try await Task.sleep(for: .milliseconds(350))
        XCTAssertNil(app.liveChatStreams.message(for: chat.id))
        XCTAssertEqual(list.contentOffset.y, position, accuracy: 1)
        let sorted = intervals.sorted()
        print("Last delta layout before end \(height - pendingHeight) pt")
        let peak = try XCTUnwrap(intervals.indices.max { intervals[$0] < intervals[$1] })
        print("Slowest stream chunk \(peak + 1), interval ms \(intervals[peak] * 1000)")
        print("Markdown stream chunks \(intervals.count), \(contentUpdates), p50 ms \(sorted[sorted.count / 2] * 1000), p95 ms \(sorted[sorted.count * 95 / 100] * 1000), bottom gap \(gap), scroll drift \(list.contentOffset.y - position), handoff drift \(handoff)")
    }

    @MainActor func testContextCompactionScroll() async throws {
        let (app, bot) = try await noticeFixture()
        var chat = Conversation(id: "s", botID: bot.id)
        chat.next_before_cursor = ""
        chat.messages = (0..<48).map { ChatMessage(id: "old-\($0)", user: false, content: "Note \($0)") }
        app.conversations = [chat]
        app.setDraftText("draft", sessionID: chat.id)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let root = NavigationStack { BotChat(bot: bot, requestedSession: chat.id) }
            .environmentObject(app.preferences).environmentObject(app).environment(\.scenePhase, .active)
        window.rootViewController = UIHostingController(rootView: root)
        window.makeKeyAndVisible()
        func find(_ view: UIView, matching predicate: (UIView) -> Bool) -> UIView? {
            if predicate(view) { return view }
            for child in view.subviews {
                if let target = find(child, matching: predicate) { return target }
            }
            return nil
        }
        try await Task.sleep(for: .milliseconds(750))
        window.layoutIfNeeded()
        XCTAssertEqual(app.activeConversation, chat.id)
        let editor = try XCTUnwrap(find(window) { $0.accessibilityIdentifier == "skiff-chat-composer" && $0 is UITextView })
        func captureComposer(_ state: String) async throws {
            for style in [UIUserInterfaceStyle.light, .dark] {
                window.overrideUserInterfaceStyle = style
                try await screenshot(window, "composer-\(style == .dark ? "dark" : "light")-\(state)")
            }
        }
        try await captureComposer("idle")
        XCTAssertTrue(editor.becomeFirstResponder())
        try await Task.sleep(for: .milliseconds(700))
        try await captureComposer("focused")
        let list = try XCTUnwrap(find(window) { ($0 as? UIScrollView)?.contentSize.height ?? 0 > window.bounds.height * 2 } as? UIScrollView)
        XCTAssertGreaterThan(list.contentOffset.y + list.bounds.height, list.contentSize.height - 5)
        for id in ["bottom", "history"] {
            if id == "history" {
                app.searchMessageJump = .init(sessionID: chat.id, messageID: "old-23")
                try await Task.sleep(for: .milliseconds(650))
                XCTAssertLessThan(list.contentOffset.y, list.contentSize.height * 0.7)
            }
            let position = list.contentOffset.y
            app.conversations[0].messages.append(try compaction(id))
            try await Task.sleep(for: .milliseconds(400))
            XCTAssertEqual(app.conversations[0].messages.last?.id, id)
            XCTAssertEqual(list.contentOffset.y, position, accuracy: 1)
            XCTAssertTrue(editor.isFirstResponder)
            XCTAssertEqual(app.draftText(for: chat.id), "draft")
        }

        let input = try XCTUnwrap(editor as? UITextView)
        func measure(_ text: String, _ name: String) async throws -> CGFloat {
            input.selectedRange = NSRange(location: 0, length: input.text.utf16.count)
            input.insertText(text)
            try await screenshot(window, "composer-" + name)
            XCTAssertEqual(input.text, text)
            let caret = input.caretRect(for: input.endOfDocument)
            XCTAssertTrue(input.bounds.insetBy(dx: -1, dy: -1).contains(caret), "Caret outside \(name): \(caret), \(input.bounds)")
            return input.bounds.height
        }
        let one = try await measure("One", "one")
        let lines = "One\nTwo\nThree\nFour"
        let four = try await measure(lines, "four")
        let five = try await measure(lines + "\nFive", "five")
        XCTAssertGreaterThan(four, one)
        XCTAssertEqual(four, five, accuracy: 1)
        XCTAssertGreaterThan(input.contentOffset.y, 0)
        let wrapped = try await measure(String(repeating: "自动折行 ", count: 110), "wrap")
        XCTAssertEqual(wrapped, four, accuracy: 1)
        let shrunk = try await measure("One", "shrunk")
        XCTAssertEqual(shrunk, one, accuracy: 1)
    }

    @MainActor func testChatIdentity() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        app.loading = false
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let image = try XCTUnwrap(UIImage(named: "first-pai"))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let bounds = CGRect(x: 0, y: 0, width: 128, height: 128)
        let png = UIGraphicsImageRenderer(bounds: bounds, format: format).pngData { _ in image.draw(in: bounds) }
        let photo = "jelly:1:6068DE:0:3300:1600:" + png.base64EncodedString()
        XCTAssertNotNil(JellyPhoto.image(photo, ella: true))
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        func brightness(_ image: UIImage, _ rect: CGRect) throws -> [UInt8] {
            let pixels = try XCTUnwrap(image.cgImage?.cropping(to: rect.applying(.init(scaleX: image.scale, y: image.scale))))
            var grays = [UInt8](repeating: 0, count: pixels.width * pixels.height)
            try grays.withUnsafeMutableBytes { bytes in
                let context = try XCTUnwrap(CGContext(data: bytes.baseAddress, width: pixels.width, height: pixels.height,
                    bitsPerComponent: 8, bytesPerRow: pixels.width, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
                context.draw(pixels, in: CGRect(x: 0, y: 0, width: pixels.width, height: pixels.height))
            }
            return grays
        }
        for language in [Language.zh, .en] {
            p.language = language
            window.overrideUserInterfaceStyle = p.chinese == tablet ? .dark : .light
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            func snapshot(online: Bool) throws -> [String: Any] {
                var page = HostExample.page(online: online)
                var row = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
                row["name"] = p.text("艾拉", "Ella · Museum exhibition and public education project coordinator")
                row["avatar"] = p.text(photo, "mascot:panda")
                row["kind"] = p.text("secretary", "member")
                page["bots"] = [row]
                return page
            }
            app.workspace = try await HostExample.install(snapshot(online: true), on: hosts)
            let bot = try XCTUnwrap(app.workspace.bots.first)
            var chat = Conversation(id: "tour", botID: bot.id, title: p.text("春季展览", "Spring exhibition"))
            chat.is_main = true
            chat.next_before_cursor = "earlier"
            chat.messages = [
                .init(user: true, content: p.text("春季展览哪天开幕？", "When does the spring exhibition open?")),
                .init(user: false, content: p.text("3 月 8 日上午 10 点开幕。", "It opens on March 8 at 10 am."))
            ]
            app.conversations = [chat]
            let draft = p.text("把开幕时间记下来", "Save the opening time")
            app.setDraftText(draft, sessionID: chat.id)
            func capture<V: View>(_ name: String, _ view: V) async throws {
                window.rootViewController = UIHostingController(rootView: view.environmentObject(p)
                    .environmentObject(app).environment(\.locale, p.locale))
                window.makeKeyAndVisible()
                if tablet {
                    let size = scene.coordinateSpace.bounds.size
                    window.frame = CGRect(x: 0, y: 0, width: max(size.width, size.height), height: min(size.width, size.height))
                }
                for phase in ["online", "offline", "restored"] {
                    let data = try MockProtocol.json(snapshot(online: phase != "offline"))
                    try await hosts.refresh { _ in data }
                    XCTAssertEqual(app.paiPresence(bot)?.offline, phase == "offline")
                    let image = try await screenshot(window, "790-\(p.language.rawValue)-\(name)-\(phase)")
                    if tablet && name == "chat" && phase == "online" {
                        // The empty band spans a uniform list and a white (or dark) reading pane.
                        let layout = WorkbenchLayout(width: image.size.width)
                        let row = try brightness(image, CGRect(x: 0, y: 480, width: image.size.width, height: 1 / image.scale))
                        let start = Int(layout.railWidth * image.scale)
                        let end = start + Int(layout.listWidth * image.scale)
                        let canvas = row[4 * Int(image.scale)]
                        XCTAssertNotEqual(row[start + 10], canvas)
                        XCTAssertEqual(Set(row[start..<end]).count, 1)
                        XCTAssertTrue(row.dropFirst(end).allSatisfy { $0 == canvas })
                    }
                    if tablet && name == "info" && phase == (p.chinese ? "online" : "offline") {
                        let available = window.safeAreaLayoutGuide.layoutFrame
                        let frame: CGRect
                        if let width = WorkbenchSpace(size: available.size).details.sidebarWidth {
                            XCTAssertNil(window.rootViewController?.presentedViewController)
                            frame = CGRect(x: available.maxX - width, y: available.minY, width: width, height: available.height)
                        } else {
                            let sheet = try XCTUnwrap(window.rootViewController?.presentedViewController)
                            frame = sheet.view.convert(sheet.view.bounds, to: window)
                            XCTAssertEqual(frame.midX, window.bounds.midX, accuracy: 2)
                        }
                        // Sample the empty margin beside the profile.
                        let strip = CGRect(x: frame.maxX - 10, y: frame.minY + 110, width: 2, height: 44)
                        let values = try brightness(image, strip)
                        XCTAssertLessThan(Int(values.max()!) - Int(values.min()!), 20, "Inspector band: \(phase)")
                    }
                    XCTAssertEqual(app.draftText(for: chat.id), draft)
                    if phase == "offline" && name == "chat" {
                        hosts.disconnect()
                        let pending = try MockProtocol.json(snapshot(online: true))
                        try await hosts.refresh(allowDisconnected: true) { _ in pending }
                        XCTAssertEqual(app.paiPresence(bot)?.offline, true)
                        try await screenshot(window, "790-\(p.language.rawValue)-chat-disconnected")
                        XCTAssertTrue(hosts.receive(.ready, from: HostExample.account))
                    }
                }
            }
            if tablet {
                var tabs = SessionTabs()
                tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
                try await capture("chat", Workbench(initialTabs: tabs))
                try await capture("info", Workbench(initialTabs: tabs, initialMemberInspector: true))
                window.rootViewController?.dismiss(animated: false)
                app.workspace.bots.append(Bot(id: "second", name: p.text("策展", "Curator"), avatar: "mascot:lion"))
                try await screenshot(window, "sidebar-two-" + p.language.rawValue)
            } else {
                try await capture("list", NavigationStack { WorkspaceList(area: .bots) })
                try await capture("chat", NavigationStack { BotChat(bot: bot, requestedSession: chat.id) })
                try await capture("info", NavigationStack {
                    MemberInformation(bot: bot, selectedSession: chat.id, requestDeletion: { _ in XCTFail() })
                        .navigationTitle(p.text("派派详情", "Pai Details"))
                        .navigationBarTitleDisplayMode(.inline)
                        .background(ProfileStyle.canvas.ignoresSafeArea())
                })
            }
        }
    }
}

extension HostSetupTests {
    @MainActor func testGuideWorkspaceShell() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        app.loading = false
        app.session = .init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local)
        await app.setSceneActive(false)
        for language in [Language.zh, .en] {
            p.language = language
            for style in [UIUserInterfaceStyle.light, .dark] {
                let prefix = "785-\(language.rawValue)-\(style == .light ? "light" : "dark")-"
                window.overrideUserInterfaceStyle = style
                hosts.reset(HostExample.account)
                _ = hosts.receive(.ready, from: HostExample.account)
                app.workspace = Workspace()
                app.busy = true
                let root = UIHostingController(rootView: Workbench().environmentObject(p)
                    .environmentObject(app).environment(\.locale, p.locale))
                window.rootViewController = root
                window.makeKeyAndVisible()
                try await screenshot(window, prefix + "loading")
                XCTAssertNil(app.newRecord)
                app.busy = false
                var page = HostExample.first
                app.workspace = try await HostExample.install(page, on: hosts)
                try await screenshot(window, prefix + "empty")
                XCTAssertNil(app.newRecord)
                page["show_onboarding_guide"] = true
                app.workspace = try await HostExample.install(page, on: hosts)
                try await Task.sleep(for: .milliseconds(300))
                try await screenshot(window, prefix + "devices")
                XCTAssertEqual(app.newRecord, .guide)
                let sheet = try XCTUnwrap(root.presentedViewController)
                hosts.disconnect()
                XCTAssertEqual(app.newRecord, .guide)
                XCTAssertNil(hosts.current)
                _ = hosts.receive(.ready, from: HostExample.account)
                page = HostExample.page(kind: "cloud", created: false)
                var devices = try XCTUnwrap(page["nodes"] as? [[String: Any]])
                devices[0]["capabilities"] = ["chat": true]
                page["nodes"] = devices
                page["show_onboarding_guide"] = true
                app.workspace = try await HostExample.install(page, on: hosts)
                XCTAssertTrue(app.paiDevices.first?.available == true)
                try await screenshot(window, prefix + "invitation")
                XCTAssertTrue(sheet === root.presentedViewController)
                XCTAssertEqual(app.newRecord, .guide)
                XCTAssertEqual(hosts.guideStep, .invitation)
                hosts.acceptInvitation()
                try await screenshot(window, prefix + "form")
                hosts.disconnect()
                XCTAssertNil(hosts.current)
                XCTAssertEqual(hosts.guideStep, .create)
                _ = hosts.receive(.ready, from: HostExample.account)
                app.workspace = try await HostExample.install(page, on: hosts)
                XCTAssertEqual(hosts.guideStep, .create)
                XCTAssertTrue(sheet === root.presentedViewController)
                for step in 1...10 {
                    let id = try XCTUnwrap(devices[0]["node_id"] as? String)
                    XCTAssertTrue(hosts.receive(try HostExample.event("node.updated", id: id), from: HostExample.account))
                    XCTAssertNil(hosts.current?.nodes[id])
                    devices[0]["host_revision"] = "download-\(step)"
                    page["nodes"] = devices
                    app.workspace = try await HostExample.install(page, on: hosts)
                    await Task.yield()
                    XCTAssertEqual(hosts.guideStep, .create)
                    XCTAssertTrue(sheet === root.presentedViewController)
                }
                XCTAssertTrue(hosts.receive(try HostExample.event("bot.created"), from: HostExample.account))
                page = HostExample.page()
                page["show_onboarding_guide"] = false
                app.workspace = try await HostExample.install(page, on: hosts)
                try await Task.sleep(for: .milliseconds(300))
                try await screenshot(window, prefix + "desktop-created")
                XCTAssertNil(app.newRecord)
                XCTAssertNil(root.presentedViewController)
                XCTAssertEqual(app.workspace.bots.first?.id, HostExample.bot)
                XCTAssertNil(app.navigationRequest)
                XCTAssertTrue(window.rootViewController === root)
            }
        }
    }
}

extension HostSetupTests {
    @MainActor func testSetupPanel() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), store: store,
                           transport: MockProtocol.session(), storage: storage)
        app.loading = false
        await app.setSceneActive(false)
        app.session = try await app.auth.restore()
        let hosts = try XCTUnwrap(app.hosts)
        let scene = try await activeScene()
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        let id = HostExample.bot
        defer {
            MockProtocol.respond = nil
            window.isHidden = true
            previous?.makeKeyAndVisible()
        }
        let lock = NSLock()
        var retries = 0
        MockProtocol.respond = { request in
            if request.url?.path == "/api/v1/bots/" + id + "/topics" {
                return (200, HostExample.mainTopics(user: HostExample.account.userID))
            }
            if request.url?.path == "/api/v1/sessions/main/messages" { return (200, MockProtocol.json(["items": []])) }
            if request.url?.path == "/api/v1/sessions/main/read" { return (200, Data()) }
            XCTAssertEqual(request.url?.path, "/api/v1/bots/" + id + "/retry-setup")
            return lock.withLock {
                retries += 1
                return (retries.isMultiple(of: 2) ? 204 : 503, Data())
            }
        }
        for language in [Language.zh, .en] {
            p.language = language
            window.overrideUserInterfaceStyle = p.chinese ? .light : .dark
            hosts.reset(HostExample.account)
            _ = hosts.receive(.ready, from: HostExample.account)
            var page = HostExample.chat("phone")
            var devices = try XCTUnwrap(page["nodes"] as? [[String: Any]])
            devices[0]["ready_for_bots"] = true
            page["nodes"] = devices
            var row = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
            row["name"] = p.text("展览策划", "Exhibition planner")
            row["avatar"] = "mascot:starling"
            row["setup_error"] = p.text("智能体暂不可用", "The agent is unavailable.")
            func install(_ status: String) async throws {
                row["setup_status"] = status
                page["bots"] = [row]
                app.workspace = try await HostExample.install(page, on: hosts)
                app.resolvePaiSetup()
                XCTAssertEqual(hosts.setupFailure(id) != nil, status == "failed")
            }
            let prefix = "809-\(language.rawValue)-"
            hosts.pendingPai = id
            try await install("initializing")
            window.rootViewController = UIHostingController(rootView: Workbench()
                .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                .environment(\.scenePhase, .active))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(450))
            func capture(_ name: String) async throws {
                try await screenshot(window, prefix + name)
                let point = CGPoint(x: window.bounds.width * 0.72, y: window.bounds.midY)
                var view = window.hitTest(point, with: nil)
                while let next = view, !(next is UIScrollView) { view = next.superview }
                guard let scroll = view as? UIScrollView else { return XCTFail("Setup should scroll in a short window") }
                let rect = scroll.convert(scroll.bounds.inset(by: scroll.adjustedContentInset), to: window)
                    .intersection(window.safeAreaLayoutGuide.layoutFrame)
                print(prefix + name, "viewport", rect, "window", window.bounds, "safe area", window.safeAreaInsets, "content", scroll.contentSize)
                XCTAssertEqual(scroll.contentSize.width, rect.width, accuracy: 1)
                if name == "long" {
                    XCTAssertGreaterThan(scroll.contentSize.height, rect.height)
                    scroll.contentOffset.y = scroll.contentSize.height - rect.height - scroll.adjustedContentInset.top
                    try await screenshot(window, prefix + "bottom")
                } else {
                    XCTAssertEqual(scroll.contentSize.height, rect.height, accuracy: 1)
                }
            }
            try await capture("progress")
            try await install("failed")
            try await capture("failed")
            XCTAssertNil(hosts.pendingPai)
            await app.retryPai(id)
            XCTAssertEqual(hosts.pendingPai, id)
            XCTAssertNil(hosts.setupFailure(id))
            try await capture("retry")
            await app.retryPai(id)
            XCTAssertEqual(lock.withLock { retries }, p.chinese ? 1 : 3)
            try await install("unknown")
            XCTAssertEqual(hosts.pendingPai, id)
            try await install("failed")
            try await screenshot(window, prefix + "recover")
            app.memberDeletionRequest = app.workspace.bots.first
            try await Task.sleep(for: .milliseconds(350))
            hosts.disconnect()
            try await Task.sleep(for: .milliseconds(350))
            XCTAssertEqual(app.memberDeletionRequest?.id, id)
            XCTAssertNotNil(hosts.setupFailure(id))
            await app.retryPai(id)
            XCTAssertNil(hosts.submission)
            app.memberDeletionRequest = nil
            _ = hosts.receive(.ready, from: HostExample.account)
            try await install("failed")
            await app.retryPai(id)
            try await install("initializing")
            try await install("ready")
            XCTAssertEqual(app.navigationRequest?.id, id)
            try await Task.sleep(for: .milliseconds(450))
            try await screenshot(window, prefix + "ready")
            XCTAssertNil(app.navigationRequest)
            XCTAssertEqual(app.chatConversation(app.activeConversation)?.botID, id)
            if language == .en {
                let phone = UIDevice.current.userInterfaceIdiom == .phone
                let bounds = window.bounds
                if phone {
                    scene.requestGeometryUpdate(.iOS(interfaceOrientations: .landscapeRight))
                    try await Task.sleep(for: .milliseconds(700))
                } else {
                    window.bounds = CGRect(x: 0, y: 0, width: bounds.height, height: bounds.width)
                }
                defer {
                    if phone { scene.requestGeometryUpdate(.iOS(interfaceOrientations: .portrait)) }
                    else { window.bounds = bounds }
                }
                hosts.pendingPai = id
                try await install("initializing")
                window.rootViewController = UIHostingController(rootView: Workbench()
                    .environmentObject(p).environmentObject(app).environment(\.locale, p.locale)
                    .environment(\.scenePhase, .active))
                window.makeKeyAndVisible()
                try await Task.sleep(for: .milliseconds(450))
                XCTAssertGreaterThan(window.bounds.width, window.bounds.height)
                try await capture("rotated")
                row["name"] = String(repeating: "Museum planning and educational projects ", count: 3)
                row["setup_error"] = String(repeating: "The agent cannot connect. Check the device and retry. ", count: 18)
                window.traitOverrides.preferredContentSizeCategory = .accessibilityLarge
                try await install("failed")
                try await capture("long")
            }
            window.rootViewController = nil
        }
    }
}
