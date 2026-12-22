/*
消息 → 资源卡（每个 test 自备合成会话、独立存储和 URLProtocol，互不依赖）。
在 apps/mobile/ios 执行，UDID 为 simctl list devices available 中现有空闲且关机的单台模拟器。
确认其它模拟器测试已退出，再执行如下单动作命令。切换视口须先关闭本次设备。

set -e
xcrun simctl list devices available | grep -F "(${UDID:?}) (Shutdown)"
CASE=testFilesBatchDownload
RUN=$(python3 ../../../tests/run.py --start) || exit 1
trap 'xcrun simctl shutdown "$UDID"' EXIT
xcodebuild test -project PaiCo.xcodeproj -scheme PaiCo -destination "id=${UDID:?}" \
  -derivedDataPath "$RUN/dd" -resultBundlePath "$RUN/results.xcresult" \
  -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1 \
  SKIFF_BUNDLE_ID=com.paico.resourceuitest SKIFF_GATEWAY_ORIGIN=https://example.invalid \
  "-only-testing:PaiCoTests/MessageResourceTests/$CASE" > "$RUN/test.log" 2>&1
xcrun simctl shutdown "$UDID"
trap - EXIT
xcrun xcresulttool export attachments --path "$RUN/results.xcresult" --output-path "$RUN/shots"

替换 CASE，在 test.log 核对仅执行 1 项。按需要在 shots 复核以下场景。
testFilesPreview             文件折叠、鉴权预览，检查浅色裁切和 SVG 纯源码。
testFilesBatchDownload       逐项保存不覆盖、离线失败，检查深色长名称和扩展名。
testMoveRetryThenConfirm     移动重试后仅待确认子集，检查目标和确认、取消热区。
testArtifactVersionSwitch    切换后按版本鉴权，检查 v1 源码没有可执行内容。
testCanvasHostedCard         受控原生作品及只读快照复用同一视图，返回后保留选择。
testCanvasViewer             合成图片和只读 HTML 全屏，核对深浅、关闭、还原及焦点窗口。
testCanvasBoundary           作品标记、原卡回退、非对象及超限状态。
testCanvasHandoff            快拖、冻结、同键重试、丢 ACK、撤权、切号和冲突。
testCanvasDebounce           静默合并、回显及新版本隔离。
testTransferDeliveryErrors   送达未确认、保留源文件、设备忙、配额不足和成功逐项区分，无错误重试入口。检查中英文、深浅主题，断言 10 项各 20 MiB 和 50 版各 64 KiB 的边界不截断。
testTransferCancelConflict   409 只刷新一次，检查真实字节和进度。
testLoopbackDownload         本机合成服务，逐字节核对批量落盘内容和展开的文件。
testLoopbackVersion          本机合成服务，检查实际作品版本和纯文本预览。
testLoopbackCancel           本机合成服务，检查消息流初始四卡和移动取消后的原卡回读。每次取消使用新服务。
在 xcodebuild 前执行 export TEST_RUNNER_RESOURCE_SNAPSHOT="$RESOURCE_SNAPSHOT"，仅允许 127.0.0.1 动态端口的消息地址。
以下为逻辑断言，无截图。
testFilesCancellationAndLogout  短读、取消、切号、预览上限和异常字节。
testMessageContract             三份样例、旧消息兼容、重试边界。
testHistoryAndReconnect         快照乱序、SSE 触发、重连和切号。
*/
import XCTest
import SwiftUI
@testable import PaiCo

@MainActor
final class MessageResourceTests: XCTestCase {
    private let files = #"{"schema":1,"id":"a","rev":1,"kind":"files","title":"报告","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf"}]}"#
    private let transfer = #"{"schema":1,"id":"b","rev":3,"kind":"transfer","title":"报告","operation":"copy","target_node_id":"cloud","target_name":"云电脑","status":"running","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf","status":"running","bytes_done":512,"retryable":false}]}"#
    private let artifact = #"{"schema":1,"id":"c","rev":2,"kind":"artifact","title":"设计稿","versions":[{"version":1,"name":"design.html","mime_type":"text/html","size_bytes":200},{"version":2,"name":"design.html","mime_type":"text/html","size_bytes":300}]}"#
    private var batch: String {
        let file = #"{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf"}"#
        return files.replacingOccurrences(of: file, with: ["first", "second", "offline"].map {
            file.replacingOccurrences(of: #""f""#, with: "\"\($0)\"")
                .replacingOccurrences(of: "report.pdf", with: "资料-Release-202612-产品路线图-LongLongReportName-V2.pdf")
        }.joined(separator: ","))
    }

    private func move(_ status: String, _ item: String, _ rev: Int) -> String {
        transfer.replacingOccurrences(of: "copy", with: "move")
            .replacingOccurrences(of: #""rev":3"#, with: "\"rev\":\(rev)")
            .replacingOccurrences(of: #""status":"running","items":["#, with:
                """
                "status":"\(status)","items":[{"id":"done","node_id":"n","device_name":"Mac","name":"ok.pdf","mime_type":"application/pdf","size_bytes":8,"status":"completed"},
                """)
            .replacingOccurrences(of: #""status":"running","bytes_done":512,"retryable":false"#, with: "\"status\":\"\(item)\",\"retryable\":true")
    }

    private func message(_ raw: String, id: String = "a", role: String = "assistant") throws -> ChatMessage {
        try JSONDecoder().decode(ChatMessage.self, from: Data("""
        {"id":"\(id)","role":"\(role)","content":"报告","resource_card":\(raw)}
        """.utf8))
    }

    private func fixture(_ raw: String, id: String = "a", transport: URLSession = MockProtocol.session()) async throws -> (AppState, MessageResource) {
        let storage = SkiffStorage(mode: .isolatedFresh)
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let store = storage.makeSessionStore()
        let gateway = try Gateway("https://fixture.invalid")
        try store.write(.init(token: "synthetic", email: "", expiresAt: Date().addingTimeInterval(3600), origin: gateway.origin))
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                             transport: transport, storage: storage)
        state.session = try await state.auth.restore()
        state.workspace.account = .init(subject: "one", user_id: "one")
        state.workspace.bots = [.init(id: "bot", name: "Ella")]
        var row = Conversation(id: "s", botID: "bot")
        row.messages = [try message(raw, id: id)]
        state.conversations = [row]
        state.workspace.sessions = [row]
        return (state, try XCTUnwrap(row.messages.first?.resource))
    }

    override func tearDown() {
        MockProtocol.respond = nil
        MockProtocol.hold = nil
        super.tearDown()
    }

    private func render(_ name: String, _ state: AppState, _ card: MessageResource,
                        _ controls: MessageResourceControls, dark: Bool = false, thread: Bool = false) async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        state.preferences.language = dark ? .en : .zh
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        let open = controls.fullScreen
        controls.fullScreen = false
        let content = Group {
            if thread {
                NavigationStack { BotChat(bot: state.workspace.bots[0], requestedSession: "s") }
            } else {
                VStack(alignment: .leading, spacing: 7) {
                    Text("Ella").font(.caption).foregroundStyle(LinearStyle.muted)
                    Text(dark ? "Here is your report." : "报告整理好了。")
                    MessageResourceView(sessionID: "s", card: card, owner: state.draftGeneration, pause: {}, controls: controls)
                }.padding(.leading, 54).padding(.trailing, 16)
            }
        }
            .environmentObject(state).environmentObject(state.preferences).environment(\.locale, state.preferences.locale)
        window.rootViewController = UIHostingController(rootView: content)
        window.makeKeyAndVisible()
        if open {
            try await Task.sleep(for: .milliseconds(100))
            controls.fullScreen = true
        }
        try await Task.sleep(for: .milliseconds(220))
        let mounted = controls.surface?.view
        let surface = open ? try XCTUnwrap(scene.windows.first { $0.isKeyWindow }) : window
        XCTAssertEqual(surface !== window, open)
        if let mounted {
            XCTAssertTrue(mounted.window === surface)
            if let action = mounted as? UIButton, action.isUserInteractionEnabled {
                action.sendActions(for: .touchUpInside)
            }
        }
        let image = UIGraphicsImageRenderer(bounds: surface.bounds).image { _ in
            XCTAssertTrue(surface.drawHierarchy(in: surface.bounds, afterScreenUpdates: true))
        }
        let shot = XCTAttachment(image: image)
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
        if open {
            let scale = controls.zoom.scale
            controls.fullScreen = false
            try await Task.sleep(for: .milliseconds(100))
            XCTAssertTrue(window.isKeyWindow)
            if let mounted {
                XCTAssertTrue(controls.surface?.view === mounted)
                XCTAssertTrue(mounted.window === window)
            } else { XCTAssertNotNil(controls.preview) }
            XCTAssertEqual(controls.zoom.scale, scale)
        }
    }

    func testMessageContract() throws {
        XCTAssertEqual(try message(files).resource?.kind, .files)
        XCTAssertEqual(try message(transfer, id: "b").resource?.actions, [.cancel])
        XCTAssertEqual(try message(artifact, id: "c").resource?.versions?.last?.version, 2)
        XCTAssertNil(try message(files, role: "user").resource)
        XCTAssertNil(try message(files, id: "other").resource)
        for raw in ["null", "[]", "{}", "17", files.replacingOccurrences(of: "files", with: "unknown"),
                    files.replacingOccurrences(of: #""items":"#, with: #""versions":[],"items":"#),
                    files.replacingOccurrences(of: #""schema":1"#, with: #""schema":2"#),
                    files.replacingOccurrences(of: #""f""#, with: #""../evil""#)] {
            let row = try message(raw)
            XCTAssertNil(row.resource)
            XCTAssertEqual(row.transcriptText, "报告")
        }
        for reason in ["DELIVERY_UNKNOWN", "SOURCE_RETAINED"] {
            let raw = move("partial", "failed", 1).replacingOccurrences(of: #""retryable":true"#, with: "\"retryable\":true,\"error_code\":\"\(reason)\"")
            XCTAssertEqual(try message(raw, id: "b").resource?.actions, [])
        }
        let absent = move("partial", "failed", 1).replacingOccurrences(of: #","retryable":true"#, with: "")
        XCTAssertEqual(try message(absent, id: "b").resource?.actions, [])
    }

    func testHistoryAndReconnect() async throws {
        let (state, card) = try await fixture(transfer, id: "b")
        let older = try message(move("failed", "failed", 2), id: "b")
        var snapshot = state.workspace
        snapshot.sessions[0].messages = [older, older]
        try await state.applySnapshot(snapshot)
        XCTAssertEqual(state.conversations[0].messages.compactMap(\.resource), [card])
        var changed = try message(move("partial", "failed", 4), id: "b")
        changed.content = ""
        snapshot.sessions[0].messages = [changed]
        try await state.applySnapshot(snapshot)
        XCTAssertEqual(state.conversations[0].messages.compactMap(\.resource).map(\.rev), [4])
        XCTAssertEqual(state.conversations[0].messages.first?.content, "报告")
        snapshot.sessions[0].messages = [try message(move("failed", "failed", 4), id: "b")]
        try await state.applySnapshot(snapshot)
        XCTAssertEqual(state.conversations[0].messages.first?.resource?.status, .partial)
        state.scene.active = false
        for type in ["session.updated", "message.created"] {
            let event = try JSONDecoder().decode(WorkspaceEvent.self, from: Data("""
            {"event_id":"1","type":"\(type)","resource_id":"s","resource_type":"session","occurred_at":"","user_id":"one","payload":{}}
            """.utf8))
            await state.receiveWorkspaceEvent(event)
            XCTAssertTrue(state.pendingSessions.contains("s"))
            state.stopNotifications()
        }
        state.activeConversation = "s"
        await state.handleNotificationSignal(.ready, session: try XCTUnwrap(state.session))
        XCTAssertTrue(state.pendingSessions.contains("s"))
        XCTAssertTrue(state.pendingWorkspace)
        XCTAssertTrue(state.pendingStreams)
        state.resetWorkspace()
        snapshot.account = .init(subject: "two", user_id: "two")
        snapshot.sessions[0].messages = [older]
        try await state.applySnapshot(snapshot)
        XCTAssertEqual(state.conversations[0].messages.first?.resource?.rev, 2)
    }

    func testFilesPreview() async throws {
        let (state, card) = try await fixture(files)
        let controls = MessageResourceControls()
        let string = "<svg onload='alert(1)'><image href='http://example.invalid'/></svg>".padding(toLength: 1024, withPad: " ", startingAt: 0)
        MockProtocol.respond = { req in
            XCTAssertEqual(req.url?.absoluteString, "https://fixture.invalid/api/v1/message-resources/a/files/f")
            XCTAssertFalse(req.httpShouldHandleCookies)
            XCTAssertEqual(req.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer synthetic")
            return (200, Data(string.utf8))
        }
        XCTAssertFalse(controls.expanded)
        try await render("files-folded", state, card, .init())
        controls.expanded = true
        controls.read(card.visibleItems, card: card, state: state, sessionID: "s", owner: state.draftGeneration)
        await controls.work?.value
        guard case .source(let text) = controls.preview else { return XCTFail("Expected source: \(controls.errors)") }
        XCTAssertEqual(text, string)
        try await render("files-source", state, card, controls)
    }

    func testFilesBatchDownload() async throws {
        let (state, card) = try await fixture(batch)
        let controls = MessageResourceControls()
        controls.expanded = true
        let folder = state.storage.temporaryDirectory
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        MockProtocol.respond = { req in
            XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer synthetic")
            return req.url?.lastPathComponent == "offline" ? (503, MockProtocol.json(["code":"NODE_OFFLINE"])) :
                (200, Data(repeating: req.url?.lastPathComponent == "first" ? 1 : 2, count: 1024))
        }
        controls.read(card.visibleItems, card: card, state: state, sessionID: "s", owner: state.draftGeneration, folder: folder)
        await controls.work?.value
        XCTAssertEqual(controls.errors, ["offline":"NODE_OFFLINE"])
        let urls = try FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
        XCTAssertEqual(try urls.map { try Data(contentsOf: $0).first ?? 0 }.sorted(), [1, 2])
        XCTAssertTrue(urls.allSatisfy { $0.pathExtension == "pdf" })
        try await render("files-batch", state, card, controls, dark: true)
    }

    func testFilesCancellationAndLogout() async throws {
        let (state, card) = try await fixture(files)
        let controls = MessageResourceControls()
        let owner = state.draftGeneration
        MockProtocol.respond = { _ in (200, Data(repeating: 0, count: 1000)) }
        controls.read(card.visibleItems, card: card, state: state, sessionID: "s", owner: owner)
        await controls.work?.value
        XCTAssertEqual(controls.errors["f"], "INTERRUPTED")
        MockProtocol.respond = { _ in (200, Data(repeating: 32, count: 1024)) }
        controls.read(card.visibleItems, card: card, state: state, sessionID: "s", owner: owner)
        let task = controls.work
        controls.stop()
        await task?.value
        XCTAssertNil(controls.preview)
        controls.read(card.visibleItems, card: card, state: state, sessionID: "s", owner: owner)
        state.resetWorkspace()
        await controls.work?.value
        XCTAssertNotEqual(owner, state.draftGeneration)
        XCTAssertNil(controls.preview)
        XCTAssertThrowsError(try ResourcePreview(data: Data(repeating: 65, count: 1_048_577)))
        XCTAssertThrowsError(try ResourcePreview(data: Data([0, 1, 2])))
    }

    func testArtifactVersionSwitch() async throws {
        let (state, card) = try await fixture(artifact, id: "c")
        let controls = MessageResourceControls()
        let versions = try XCTUnwrap(card.versions)
        MockProtocol.respond = { req in
            let version = try XCTUnwrap(req.url?.lastPathComponent)
            XCTAssertEqual(req.url?.path, "/api/v1/message-resources/c/versions/" + version)
            let code = "<script>window.open('file:///demo')</script><p>v\(version)</p>" + String(repeating: "\n<p>Draft</p>", count: 9)
            return (200, Data(code.padding(toLength: version == "2" ? 300 : 200, withPad: " ", startingAt: 0).utf8))
        }
        for item in versions.reversed() {
            controls.version = item.version
            controls.read([item], card: card, state: state, sessionID: "s", owner: state.draftGeneration)
            await controls.work?.value
            guard case .source(let code) = controls.preview else { return XCTFail("No source") }
            XCTAssertTrue(code.contains("<script>"))
            XCTAssertTrue(code.contains("v" + item.key))
        }
        try await render("artifact-v1", state, card, controls, dark: true)
    }

    func testMoveRetryThenConfirm() async throws {
        let (state, card) = try await fixture(move("partial", "failed", 3), id: "b")
        let pending = move("pending", "pending", 4), running = move("running", "running", 5)
        var paths = [String]()
        MockProtocol.respond = { req in
            let path = try XCTUnwrap(req.url?.lastPathComponent)
            paths.append(path)
            XCTAssertEqual(req.httpMethod, "POST")
            XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer synthetic")
            let stream = try XCTUnwrap(req.httpBodyStream)
            stream.open()
            defer { stream.close() }
            let body = try JSONSerialization.jsonObject(with: stream) as? [String:Int]
            XCTAssertEqual(body, ["rev": path == "retry" ? 3 : 4])
            return (200, Data((path == "retry" ? pending : running).utf8))
        }
        let owner = state.draftGeneration
        XCTAssertEqual(card.actions, [.retry])
        try await state.actOnResource(.retry, card: card, sessionID: "s", owner: owner)
        let next = try XCTUnwrap(state.conversations[0].messages.first?.resource)
        XCTAssertEqual(paths, ["retry"])
        XCTAssertEqual(next.visibleItems.map(\.key), ["f"])
        XCTAssertEqual(next.actions, [.confirm, .cancel])
        try await render("move-pending", state, next, .init())
        try await state.actOnResource(.confirm, card: next, sessionID: "s", owner: owner)
        try await state.actOnResource(.confirm, card: next, sessionID: "s", owner: owner)
        XCTAssertEqual(paths, ["retry", "confirm"])
        XCTAssertEqual(state.conversations[0].messages.first?.resource?.rev, 5)
    }

    func testTransferDeliveryErrors() async throws {
        let codes = ["DELIVERY_UNKNOWN", "SOURCE_RETAINED", "BUSY", "CLOUD_STORAGE_QUOTA_EXCEEDED", ""]
        let entries = codes.enumerated().map { index, code in
            ["id": "item\(index)", "name": "report-\(index).pdf", "node_id": "desktop-1",
             "device_name": "Mac", "mime_type": "application/pdf", "size_bytes": 1024,
             "status": code.isEmpty ? "completed" : "failed", "error_code": code,
             "retryable": index < 2] as [String: Any]
        }
        let raw = MockProtocol.json(["schema": 1, "id": "x", "rev": 7, "kind": "transfer", "title": "Reports",
                                    "operation": "move", "status": "partial", "target_node_id": "cloud",
                                    "target_name": "Cloud", "items": entries])
        let (state, card) = try await fixture(String(decoding: raw, as: UTF8.self), id: "x")
        XCTAssertEqual(card.visibleItems.compactMap(\.error_code), codes)
        XCTAssertEqual(card.visibleItems.last?.status, .completed)
        XCTAssertTrue(card.actions.isEmpty)
        MockProtocol.respond = { _ in XCTFail("Ambiguous delivery must never retry"); return (500, Data()) }
        try await state.actOnResource(.retry, card: card, sessionID: "s", owner: state.draftGeneration)
        for dark in [false, true] {
            try await render(dark ? "delivery-errors-en" : "delivery-errors-zh", state, card, .init(), dark: dark)
        }

        let batch = (1...10).map { index in
            ["id": "f\(index)", "name": "report-\(index).pdf", "node_id": "desktop-1", "device_name": "Mac",
             "mime_type": "application/pdf", "size_bytes": 20 * 1024 * 1024] as [String: Any]
        }
        let maxFiles = MockProtocol.json(["schema": 1, "id": "a", "rev": 1, "kind": "files", "title": "", "items": batch])
        let all = try XCTUnwrap(message(String(decoding: maxFiles, as: UTF8.self)).resource)
        XCTAssertEqual(all.visibleItems.count, 10)
        XCTAssertTrue(all.visibleItems.allSatisfy { $0.size_bytes == 20 * 1024 * 1024 })
        let versions = (1...50).map { ["version": $0, "name": "design.html", "mime_type": "text/html", "size_bytes": 65536] as [String: Any] }
        let maxVersions = MockProtocol.json(["schema": 1, "id": "a", "rev": 1, "kind": "artifact", "title": "", "versions": versions])
        let history = try XCTUnwrap(message(String(decoding: maxVersions, as: UTF8.self)).resource?.versions)
        XCTAssertEqual(history.count, 50)
        XCTAssertEqual(history.last?.version, 50)
        guard case .source(let source) = try ResourcePreview(data: Data(repeating: 65, count: 65_536)) else {
            return XCTFail("Expected UTF-8 source")
        }
        XCTAssertEqual(source.utf8.count, 65_536)
    }

    func testTransferCancelConflict() async throws {
        let (state, card) = try await fixture(transfer, id: "b")
        var paths = [String]()
        let next = transfer.replacingOccurrences(of: #""rev":3"#, with: #""rev":4"#).replacingOccurrences(of: "512", with: "700")
        MockProtocol.respond = { req in
            paths.append(try XCTUnwrap(req.url?.path))
            return req.httpMethod == "POST" ? (409, MockProtocol.json(["code":"BUSY"])) : (200, Data(next.utf8))
        }
        try await state.actOnResource(.cancel, card: card, sessionID: "s", owner: state.draftGeneration)
        XCTAssertEqual(paths, [card.path + "/cancel", card.path])
        let updated = try XCTUnwrap(state.conversations[0].messages.first?.resource)
        XCTAssertEqual(updated.visibleItems.first?.bytes_done, 700)
        XCTAssertEqual(state.currentOperationToast?.title_en, "Device busy. Try again later.")
        try await render("transfer-refresh", state, updated, .init(), dark: true)
        paths = []
        MockProtocol.respond = { req in
            paths.append(try XCTUnwrap(req.url?.path))
            return (401, MockProtocol.json(["code":"ACCESS_REVOKED"]))
        }
        do {
            try await state.actOnResource(.cancel, card: updated, sessionID: "s", owner: state.draftGeneration)
            XCTFail("Expected rejected cancel")
        } catch SkiffError.expired {}
        XCTAssertEqual(paths, [updated.path + "/cancel"])
    }

    private func loopback() async throws -> (AppState, [MessageResource]) {
        guard let source = ProcessInfo.processInfo.environment["RESOURCE_SNAPSHOT"] else {
            throw XCTSkip("Requires a fresh local TestMessageResourcePreview snapshot")
        }
        guard source.wholeMatch(of: #/http:\/\/127\.0\.0\.1:[0-9]+\/api\/v1\/sessions\/[A-Za-z0-9_-]+\/messages/#) != nil,
              let snapshot = URL(string: source), let port = snapshot.port, (1...65535).contains(port) else {
            throw URLError(.badURL)
        }
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [ResourceLoopback.self]
        let (state, _) = try await fixture(files, transport: URLSession(configuration: config))
        ResourceLoopback.origin = "http://127.0.0.1:\(port)"
        ResourceLoopback.paths = ["GET " + snapshot.path]
        addTeardownBlock { ResourceLoopback.paths = [] }
        let page: ItemsPage<ChatMessage> = try await state.repository.get(snapshot.path)
        state.conversations[0].messages = page.items
        let cards = page.items.compactMap(\.resource)
        XCTAssertEqual(cards.count, 4)
        return (state, cards)
    }

    func testLoopbackDownload() async throws {
        let (state, cards) = try await loopback()
        let file = try XCTUnwrap(cards.first { $0.kind == .files })
        ResourceLoopback.paths = Set(file.visibleItems.map { "GET " + file.path + $0.suffix })
        let folder = state.storage.temporaryDirectory
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let controls = MessageResourceControls()
        controls.expanded = true
        let owner = state.draftGeneration
        controls.read(file.visibleItems, card: file, state: state, sessionID: "s", owner: owner, folder: folder)
        await controls.work?.value
        XCTAssertTrue(controls.errors.isEmpty)
        XCTAssertEqual(file.visibleItems.map(\.name), ["draft.md", "notes.txt"])
        for item in file.visibleItems {
            let bytes = try Data(contentsOf: folder.appendingPathComponent(item.name))
            XCTAssertEqual(bytes.count, Int(item.size_bytes))
            let expected = "示例文件 \(item.name)\n" + String(repeating: "x", count: 70_000)
            XCTAssertEqual(bytes, Data(expected.utf8), item.name)
        }
        try await render("loopback-files", state, file, controls)
    }

    func testLoopbackVersion() async throws {
        let (state, cards) = try await loopback()
        let artifact = try XCTUnwrap(cards.first { $0.kind == .artifact })
        let version = try XCTUnwrap(artifact.versions?.last)
        ResourceLoopback.paths = ["GET " + artifact.path + version.suffix]
        let controls = MessageResourceControls()
        controls.read([version], card: artifact, state: state, sessionID: "s", owner: state.draftGeneration)
        await controls.work?.value
        guard case .source(let html) = controls.preview else { return XCTFail("Expected HTML source") }
        XCTAssertEqual(html.utf8.count, Int(version.size_bytes))
        try await render("loopback-source", state, artifact, controls)
    }

    func testLoopbackCancel() async throws {
        let (state, cards) = try await loopback()
        let move = try XCTUnwrap(cards.first { $0.operation == "move" })
        ResourceLoopback.paths = ["GET " + move.path, "POST " + move.path + "/cancel"]
        let owner = state.draftGeneration
        try await render("loopback-initial", state, move, .init(), thread: true)
        try await state.actOnResource(.cancel, card: move, sessionID: "s", owner: owner)
        let updated = try XCTUnwrap(state.conversations[0].messages.first { $0.id == move.id }?.resource)
        let data = try await state.auth.resource(updated) { true }
        XCTAssertEqual(try JSONDecoder().decode(MessageResource.self, from: data), updated)
        XCTAssertEqual(updated.status, .canceled)
        XCTAssertGreaterThan(updated.rev, move.rev)
        XCTAssertEqual(state.conversations[0].messages.compactMap(\.resource).count, cards.count)
        try await render("loopback-canceled", state, updated, .init(), dark: true)
    }
}

// Never forward the original headers. A fresh request receives only the JSON body.
private final class ResourceLoopback: URLProtocol {
    static var origin = ""
    static var paths = Set<String>()
    private var forwarding: URLSessionDataTask?
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        guard let url = request.url, let method = request.httpMethod,
              url.host == "fixture.invalid", url.query == nil,
              Self.paths.contains(method + " " + url.path),
              request.value(forHTTPHeaderField: "Authorization") == "Bearer synthetic",
              let local = URL(string: Self.origin + url.path) else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        var proxy = URLRequest(url: local, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 12)
        proxy.httpMethod = method
        proxy.httpShouldHandleCookies = false
        if method == "POST" {
            proxy.httpBody = request.httpBody
            if proxy.httpBody == nil { proxy.httpBodyStream = request.httpBodyStream }
            proxy.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let session = URLSession(configuration: .ephemeral, delegate: NoRedirect(), delegateQueue: nil)
        forwarding = session.dataTask(with: proxy) { data, response, error in
            defer { session.finishTasksAndInvalidate() }
            guard let original = response as? HTTPURLResponse, !(300...399).contains(original.statusCode),
                  let reply = HTTPURLResponse(url: url, statusCode: original.statusCode, httpVersion: nil, headerFields: nil),
                  let data else {
                self.client?.urlProtocol(self, didFailWithError: error ?? URLError(.badServerResponse))
                return
            }
            self.client?.urlProtocol(self, didReceive: reply, cacheStoragePolicy: .notAllowed)
            self.client?.urlProtocol(self, didLoad: data)
            self.client?.urlProtocolDidFinishLoading(self)
        }
        forwarding?.resume()
    }
    override func stopLoading() { forwarding?.cancel() }
}

extension MessageResourceTests {
    func testCanvasHostedCard() async throws {
        for mode in ["isolated", "snapshot"] {
            let kind = mode == "snapshot" ? mode : "html"
            let marker = #"{"schema":1,"kind":"\#(kind)","complete":true,"mode":"\#(mode)","assets":[]}"#
            let (app, card) = try await fixture(artifact.replacingOccurrences(of: #""version":2"#,
                with: #""version":2,"canvas":"# + marker), id: "c")
            app.conversations[0].messages[0].status = "sent"
            let host = FixtureCanvasHost(account: "one")
            app.canvasHost = host
            let controls = MessageResourceControls()
            controls.fullScreen = true
            try await render("hosted-" + mode, app, card, controls)
            XCTAssertEqual(host.presentations, 1)
            XCTAssertEqual(host.bound, mode == "isolated")
            let frozen = try host.state.reserve("send", in: host.state.scope) {}
            if mode == "isolated" {
                XCTAssertEqual(frozen.first?.state, Data(#"{"focus":"B"}"#.utf8))
                let restored = try host.state.open(host.lease, rev: 0, editID: nil, state: host.initial)
                XCTAssertEqual(restored, frozen.first?.state)
            } else { XCTAssertTrue(frozen.isEmpty) }
        }
    }

    func testCanvasViewer() async throws {
        let (state, card) = try await fixture(artifact, id: "c")
        let controls = MessageResourceControls()
        controls.preview = .source("<h1>作品</h1>\n<script>alert(1)</script>")
        controls.previewKey = "2"
        controls.fullScreen = true
        try await render("source-full", state, card, controls, dark: true)
        let (imageState, imageCard) = try await fixture(files.replacingOccurrences(of: "report.pdf", with: "chart.png")
            .replacingOccurrences(of: "application/pdf", with: "image/png"))
        let bytes = UIGraphicsImageRenderer(size: CGSize(width: 320, height: 180)).pngData { ctx in
            UIColor.secondarySystemBackground.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: 320, height: 180))
            UIColor.systemIndigo.setFill()
            for (i, h) in [30, 42, 118, 74, 65, 90].enumerated() {
                UIBezierPath(roundedRect: CGRect(x: 20 + i * 48, y: 156 - h, width: 36, height: h), cornerRadius: 5).fill()
            }
        }
        var attachment = Attachment(id: "a", filename: "chart.png", mime_type: "image/png",
                                    size_bytes: Int64(bytes.count), kind: "image", content_url: "")
        let image = try attachmentRaster(bytes, for: attachment, edge: 960)
        attachment.mime_type = "image/jpeg"
        XCTAssertThrowsError(try attachmentRaster(bytes, for: attachment, edge: 960))
        controls.preview = .image(image)
        controls.previewKey = "f"
        controls.expanded = true
        controls.fullScreen = true
        controls.zoom.scale = 1.1
        try await render("image-full", imageState, imageCard, controls)
        controls.stop()
        XCTAssertEqual(controls.zoom.scale, 1)
    }

    func testCanvasBoundary() throws {
        let valid = #"{"schema":1,"kind":"html","complete":true,"mode":"isolated","assets":[]}"#
        func row(_ marker: String) throws -> ChatMessage {
            var m = try message(artifact.replacingOccurrences(of: #""version":2"#, with: #""version":2,"canvas":"# + marker), id: "c")
            m.status = "sent"
            return m
        }
        var candidate = try row(valid)
        XCTAssertEqual(candidate.canvasCandidate?.version, 2)
        candidate.interrupted = true
        XCTAssertNil(candidate.canvasCandidate)
        candidate.interrupted = false
        candidate.status = "streaming"
        XCTAssertNil(candidate.canvasCandidate)
        for marker in ["null", "42", valid.replacingOccurrences(of: "true", with: "false"),
                       valid.replacingOccurrences(of: "[]", with: #"["../a"]"#)] {
            let original = try row(marker)
            XCTAssertEqual(original.resource?.kind, .artifact)
            XCTAssertNil(original.canvasCandidate)
        }
        for raw in [#"{"Password":"x"}"#, #"{"x":{"prototype":null}}"#, #"{"x":[[[[[[]]]]]]}"#,
                    #"{"n":9007199254740992}"#, "[]", String(repeating: " ", count: 4096) + "{}",
                    "{\"s\":\"" + String(repeating: "界", count: 171) + "\"}",
                    "{\"many\":[" + String(repeating: "1,", count: 126) + "1]}"] {
            XCTAssertThrowsError(try CanvasState.json(Data(raw.utf8)))
        }
        XCTAssertNoThrow(try CanvasState.json(Data(#"{"region":[null,0,false,{"x":0.5}]}"#.utf8)))
    }

    func testCanvasSavedAndDelivered() async throws {
        let scope = CanvasState.Scope(account: "a", session: "s")
        let store = CanvasState(scope: scope, current: { true }, put: { _ in throw CanvasState.Issue.offline }, issue: { _ in XCTFail() })
        let lease = CanvasState.Lease(source: ObjectIdentifier(self), origin: "isolated", message: "m", version: 1)
        let initial = Data("{}".utf8), a = Data(#"{"focus":"A"}"#.utf8), b = Data(#"{"focus":"B"}"#.utf8)
        _ = try store.open(lease, rev: 0, editID: nil, state: initial)
        let frozen = try store.reserve("send", in: scope) {
            try store.report(lease, sequence: 1, visible: true, change: .user, state: a)
        }
        let snap = try XCTUnwrap(frozen.first)
        try store.report(lease, sequence: 2, visible: true, change: .user, state: b)
        XCTAssertEqual(try store.open(lease, rev: 1, editID: snap.edit_id, state: a), b)
        XCTAssertEqual(try store.retry("send", in: scope), frozen)
        XCTAssertEqual(try store.open(lease, rev: 2, editID: snap.edit_id, state: a), b)
        let receipt = CanvasState.Ack(message_id: "m", version: 1, edit_id: snap.edit_id, state_rev: 1)
        XCTAssertTrue(store.accept("send", in: scope, receipts: [receipt]))
        XCTAssertFalse(store.accept("send", in: scope, receipts: [receipt]))
        let second = try store.reserve("second", in: scope) {}.first
        XCTAssertEqual(second?.state, b)
        XCTAssertEqual(second?.base_rev, 1)
        store.close()
    }

    func testCanvasHandoff() async throws {
        let scope = CanvasState.Scope(account: "a", session: "s")
        let store = CanvasState(scope: scope, current: { true }, put: { _ in XCTFail(); throw CanvasState.Issue.offline }, issue: { _ in XCTFail() })
        let lease = CanvasState.Lease(source: ObjectIdentifier(self), origin: "isolated", message: "m", version: 1)
        let initial = Data("{}".utf8)
        _ = try store.open(lease, rev: 0, editID: nil, state: initial)
        func change(_ seq: Int, _ kind: CanvasState.Change = .user) throws {
            try store.report(lease, sequence: seq, visible: true, change: kind, state: Data("{\"radius\":\(seq)}".utf8))
        }
        try change(1, .restore)
        try change(2, .sensitive)
        let empty = try await store.freeze("passive") {}
        XCTAssertTrue(empty.isEmpty)
        XCTAssertThrowsError(try store.report(lease, sequence: 3, visible: false, change: .user, state: initial))
        let impostor = CanvasState.Lease(source: ObjectIdentifier(self), origin: "isolated", message: "m", version: 1)
        XCTAssertThrowsError(try store.report(impostor, sequence: 3, visible: true, change: .user, state: initial))
        for seq in 3...24 { try change(seq) }
        let frozen = try await store.freeze("send") { try change(25) }
        let snap = try XCTUnwrap(frozen.first)
        XCTAssertEqual(try snap.fields()["state"] as? [String: Int], ["radius":25])
        try change(26)
        XCTAssertThrowsError(try change(26))
        XCTAssertEqual(try store.retry("send", in: scope), frozen)
        XCTAssertThrowsError(try store.retry("send", in: .init(account: "b", session: "s")))
        XCTAssertThrowsError(try store.retry("send", in: .init(account: "a", session: "other")))
        XCTAssertFalse(store.accept("send", in: scope, receipts: []))
        XCTAssertFalse(store.accept("send", in: scope, receipts: [.init(message_id: "m", version: 2, edit_id: snap.edit_id, state_rev: 1)]))
        XCTAssertTrue(store.accept("send", in: scope, receipts: [.init(message_id: "m", version: 1, edit_id: snap.edit_id, state_rev: 1)]))
        let next = try await store.freeze("later") {}
        XCTAssertEqual(next.first?.base_rev, 1)
        XCTAssertEqual(next.first?.state, Data(#"{"radius":26}"#.utf8))
        XCTAssertThrowsError(try store.open(lease, rev: 2, editID: "other", state: initial))
        XCTAssertThrowsError(try store.retry("later", in: scope))
        store.close()
        XCTAssertThrowsError(try change(27))
    }

    func testCanvasDebounce() async throws {
        let scope = CanvasState.Scope(account: "a", session: "s")
        var writes = [CanvasState.Snapshot]()
        let store = CanvasState(scope: scope, current: { true }, put: { item in
            writes.append(item)
            return .init(message_id: "m", version: item.version, edit_id: item.edit_id, state_rev: 1)
        }, issue: { _ in XCTFail() })
        let lease = CanvasState.Lease(source: ObjectIdentifier(self), origin: "isolated", message: "m", version: 1)
        let initial = Data("{}".utf8), state = Data(#"{"focus":"B"}"#.utf8)
        _ = try store.open(lease, rev: 0, editID: nil, state: initial)
        try store.report(lease, sequence: 1, visible: true, change: .user, state: Data(#"{"focus":"A"}"#.utf8))
        try store.report(lease, sequence: 2, visible: true, change: .user, state: state)
        try await Task.sleep(for: .milliseconds(450))
        XCTAssertEqual(writes.map(\.state), [state])
        XCTAssertEqual(try store.open(lease, rev: 0, editID: nil, state: initial), state)
        let batch = try await store.freeze("key") {}
        XCTAssertEqual(batch.first?.base_rev, 1)
        let id = try XCTUnwrap(batch.first?.edit_id)
        XCTAssertFalse(store.accept("key", in: scope, receipts: [.init(message_id: "m", version: 1, edit_id: id, state_rev: 2)]))
        XCTAssertTrue(store.accept("key", in: scope, receipts: [.init(message_id: "m", version: 1, edit_id: id, state_rev: 1)]))
        let later = CanvasState.Lease(source: ObjectIdentifier(self), origin: "isolated", message: "m", version: 2)
        XCTAssertEqual(try store.open(later, rev: 0, editID: nil, state: initial), initial)
        XCTAssertThrowsError(try store.retry("key", in: scope))
        XCTAssertThrowsError(try store.open(lease, rev: 0, editID: nil, state: initial))
    }
}

@MainActor final class FixtureCanvasHost: CanvasHost, CanvasSurface {
    let state: CanvasState
    let button = UIButton(type: .system)
    var view: UIView { button }
    var mode = "isolated"
    lazy var lease = CanvasState.Lease(source: ObjectIdentifier(view), origin: "fixture", message: "c", version: 2)
    let revision = 0
    let savedEditID: String? = nil
    let initial = Data(#"{"focus":"A"}"#.utf8)
    var presentations = 0
    var bound = false
    var pending: (() throws -> Void)?
    private var report: ((Int, CanvasState.Change, Data) throws -> Void)?

    init(account: String) {
        state = CanvasState(scope: .init(account: account, session: "s"), current: { true },
                            put: { _ in throw CanvasState.Issue.offline }, issue: { _ in })
        button.addAction(UIAction { [weak self] _ in
            guard let self, let report = self.report else { return }
            do {
                try report(1, .user, Data(#"{"focus":"B"}"#.utf8))
                self.button.setTitle("B", for: .normal)
            } catch { XCTFail("Rejected visible fixture interaction") }
        }, for: .touchUpInside)
    }
    func authorize(message: String, item: MessageResource.Item) -> CanvasSurface? {
        guard message == "c", item.version == 2, let mode = item.canvas?.mode else { return nil }
        self.mode = mode
        presentations += 1
        view.isUserInteractionEnabled = mode == "isolated"
        button.setTitle("对比 A · B", for: .normal)
        return self
    }
    func bind(_ restored: Data, report: @escaping (Int, CanvasState.Change, Data) throws -> Void) {
        bound = true
        self.report = report
        button.setTitle(String(decoding: restored, as: UTF8.self), for: .normal)
    }
    func close() { report = nil }
    func drain() throws { try pending?(); pending = nil }
}
