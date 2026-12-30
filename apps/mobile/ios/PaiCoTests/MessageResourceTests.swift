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
testFilesPreview             旧卡补读、鉴权预览与普通下载参数隔离。
testFilesBatchDownload       逐项保存不覆盖、离线失败，检查深色长名称和扩展名。
testMoveRetryThenConfirm     移动重试后仅待确认子集，检查目标和确认、取消热区。
testArtifactVersionSwitch    切换后按版本鉴权，检查 v1 源码没有可执行内容。
testCanvasHostedCard         受控原生作品及只读快照复用同一视图，返回后保留选择。
testCanvasViewer             合成图片和只读 HTML 全屏，核对深浅、关闭、还原及焦点窗口。
testCanvasBoundary           作品标记、原卡回退、非对象及超限状态。
testCanvasGrantAndHandoffWatermark   授权范围、时限、重复键和跨端交付水位。
testCanvasImages             图像清单、摘要、编码、像素、类型、只读和多余绑定。
testCanvasCore               仅使用本地隔离 Core 与合成身份，按下文环境变量选单次动作。
testCanvasHandoff            快拖、冻结、同键重试、丢 ACK、撤权、切号和冲突。
testCanvasDebounce           静默合并、回显及新版本隔离。
testTransferDeliveryErrors   送达未确认、保留源文件、设备忙、配额不足和成功逐项区分，无错误重试入口。检查中英文、深浅主题，断言 10 项各 20 MiB 和 50 版各 64 KiB 的边界不截断。
testTransferCancelConflict   409 只刷新一次，检查真实字节和进度。
testLoopbackDownload         本机合成服务，逐字节核对批量落盘内容和展开的文件。
testLoopbackVersion          本机合成服务，检查实际作品版本和纯文本预览。
testLoopbackCancel           本机合成服务，检查正文中的三个链接、两张传输卡和取消后的原卡回读。每次取消使用新服务。
在 xcodebuild 前执行 export TEST_RUNNER_RESOURCE_SNAPSHOT="$RESOURCE_SNAPSHOT"，仅允许 127.0.0.1 动态端口的消息地址。
以下为逻辑断言，无截图。
testFilesCancellationAndLogout  短读、取消、切号、预览上限和异常字节。
testMessageContract             三份样例、旧消息兼容、重试边界。
testHistoryAndReconnect         快照乱序、SSE 触发、重连和切号。
*/
import XCTest
import SwiftUI
import WebKit
import AVKit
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

    private func fixture(_ raw: String, id: String = "a", transport: URLSession = MockProtocol.session(),
                         origin: String = "https://fixture.invalid") async throws -> (AppState, MessageResource) {
        let storage = SkiffStorage(mode: .isolatedFresh)
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let store = storage.makeSessionStore()
        let gateway = try Gateway(origin)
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
        MockProtocol.responseHeaders = [:]
        super.tearDown()
    }

    private func find<T: UIView>(_ type: T.Type, in view: UIView) -> T? {
        if let found = view as? T { return found }
        for child in view.subviews {
            if let found = find(type, in: child) { return found }
        }
        return nil
    }

    private func pageLoader(_ web: WKWebView) -> UIActivityIndicatorView? {
        web.superview?.subviews.compactMap { $0 as? UIActivityIndicatorView }.first
    }

    private func render(_ name: String, _ state: AppState, _ card: MessageResource,
                        _ controls: MessageResourceControls, dark: Bool = false, thread: Bool = false,
                        waitingFor request: XCTestExpectation? = nil) async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        state.preferences.language = dark ? .en : .zh
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        controls.source = name.hasPrefix("source")
        let content = Group {
            if thread {
                NavigationStack { BotChat(bot: state.workspace.bots[0], requestedSession: "s") }
            } else if let item = card.versions?.first(where: { $0.version == controls.version }) ?? card.versions?.last, state.canvasHost != nil || controls.preview != nil {
                ResourcePage(route: .init(sessionID: "s", card: card, item: item, owner: state.draftGeneration, kind: nil),
                             controls: controls)
            } else {
                VStack(alignment: .leading, spacing: 7) {
                    Text("Ella").font(.caption).foregroundStyle(LinearStyle.muted)
                    Text(dark ? "Here is your report." : "报告整理好了。")
                    MessageResourceView(sessionID: "s", card: card, owner: state.draftGeneration, present: { _ in }, controls: controls)
                }.padding(.leading, 54).padding(.trailing, 16)
            }
        }
            .environmentObject(state).environmentObject(state.preferences).environment(\.locale, state.preferences.locale)
        window.rootViewController = UIHostingController(rootView: content)
        window.makeKeyAndVisible()
        if let request { await fulfillment(of: [request], timeout: 5) }
        try await Task.sleep(for: .milliseconds(350))
        if name == "artifact-v1" {
            let page = try XCTUnwrap(find(WKWebView.self, in: window))
            for _ in 0..<80 where page.isLoading { try await Task.sleep(for: .milliseconds(50)) }
            let version = try await page.evaluateJavaScript("document.querySelector('p')?.textContent")
            XCTAssertEqual(version as? String, "v1")
            XCTAssertFalse(page.configuration.defaultWebpagePreferences.allowsContentJavaScript)
            try await Task.sleep(for: .milliseconds(150))
        }
        let mounted = controls.surface?.view
        if let panel = (state.canvasHost as? FixtureCanvasHost)?.panel {
            XCTAssertTrue(mounted === panel.view)
            let slider = try XCTUnwrap(find(UISlider.self, in: panel.view))
            slider.value = 6
            slider.sendActions(for: .valueChanged)
        }
        let surface = window
        XCTAssertTrue(window.isKeyWindow)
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
    }

    func testRefreshKeepsSameRevisionViewerOnly() async throws {
        let (app, card) = try await fixture(artifact, id: "c")
        let owner = app.draftGeneration
        let marker = #"{"schema":1,"kind":"html","complete":true,"mode":"standalone","assets":[]}"#
        let refreshed = artifact.replacingOccurrences(of: #""version":2"#, with: #""version":2,"canvas":"# + marker)
        app.conversations[0].messages[0] = try message(refreshed, id: "c")
        XCTAssertTrue(app.isCurrent(card, "s", owner))
        XCTAssertFalse(app.isCurrent(card, "s", UUID()))
        app.conversations[0].messages[0] = try message(refreshed.replacingOccurrences(of: #""rev":2"#, with: #""rev":3"#), id: "c")
        XCTAssertFalse(app.isCurrent(card, "s", owner))
    }

    func testLegacyHTML() throws {
        for marker in ["{}", "null", #"{"schema":1}"#] {
            let json = artifact.replacingOccurrences(of: #""version":2"#, with: #""version":2,"canvas":"# + marker)
            let page = try XCTUnwrap(JSONDecoder().decode(MessageResource.self, from: Data(json.utf8)).versions?.last)
            XCTAssertEqual(page.name, "design.html")
            XCTAssertNil(page.canvas)
        }
    }

    func testReplyResults() async throws {
        let (state, _) = try await fixture(files)
        let path = "/api/v1/message-resources/a/files/f"
        let version = "/api/v1/message-resources/c/versions/"
        var row = try JSONDecoder().decode(ChatMessage.self, from: Data("""
        {"id":"answer","role":"assistant","status":"sent","content":"[报告](\(path))","resource_links":[\(files),\(artifact),\(transfer)]}
        """.utf8))
        let selected = try XCTUnwrap(row.results[path])
        XCTAssertEqual(row.results.count, 2)
        XCTAssertEqual(row.results[version+"2"]?.item.name, "design.html")
        XCTAssertNil(row.results[version+"1"])
        XCTAssertNil(row.results[path+"?other=1"])
        XCTAssertNil(row.results["https://fixture.invalid"+path])
        XCTAssertNil(row.results[path+"/../f"])
        XCTAssertNil(row.resource)
        XCTAssertNil(NativeMarkdown.inline(row.content).runs.first?.link)
        XCTAssertEqual(NativeMarkdown.inline(row.content, results: row.results).runs.first?.link?.absoluteString, path)
        state.conversations[0].messages = [row]
        XCTAssertTrue(state.isCurrent(selected.card, "s", state.draftGeneration))
        state.conversations[0].messages = []
        state.conversations[0].window = .init(history: ChatHistory([row]), before: nil, after: "tail")
        XCTAssertTrue(state.isCurrent(selected.card, "s", state.draftGeneration))
        state.conversations[0].window = nil
        XCTAssertFalse(state.isCurrent(selected.card, "s", state.draftGeneration))
        row.role = "user"
        state.conversations[0].messages = [row]
        XCTAssertTrue(row.results.isEmpty)
        XCTAssertFalse(state.isCurrent(selected.card, "s", state.draftGeneration))
        row.role = "assistant"
        row.interrupted = true
        XCTAssertTrue(row.results.isEmpty)
        let bad = try JSONDecoder().decode(ChatMessage.self, from: Data(#"{"id":"r","role":"assistant","status":"sent","content":"保留","resource_links":[{}]}"#.utf8))
        XCTAssertEqual(bad.content, "保留")
        XCTAssertTrue(bad.results.isEmpty)
    }

    func testReplyTimeline() throws {
        let points = #"{"unit":"kW","initial":360,"points":[{"minute":360,"value":2,"image":"a"},{"minute":720,"value":12,"image":"b"}]}"#
        let page = artifact.replacingOccurrences(of: #""size_bytes":300"#, with:
            #""size_bytes":300,"canvas":{"schema":1,"complete":true,"kind":"html","mode":"standalone","assets":[]},"timeline":"# + points)
        let file = fileCard("picture.png", "image", 42).replacingOccurrences(of: "application/pdf", with: "image/png")
        let image = try XCTUnwrap(message(file).resource?.items?.first)
        let second = try JSONEncoder().encode(image)
        let raw = try XCTUnwrap(String(data: second, encoding: .utf8))
        let pair = ["a", "b"].map { raw.replacingOccurrences(of: #""id":"\#(image.key)""#, with: #""id":"\#($0)""#) }.joined(separator: ",")
        func answer(_ version: String) throws -> ChatMessage {
            try JSONDecoder().decode(ChatMessage.self, from: Data("""
            {"id":"response","role":"assistant","status":"sent","content":"demo","resource_links":[
              {"schema":1,"id":"files","rev":1,"kind":"files","title":"pictures","items":[\(pair)]},\(version)]}
            """.utf8))
        }
        let row = try answer(page)
        let url = "/api/v1/message-resources/c/versions/2"
        let work = try XCTUnwrap(row.results[url])
        let player = try XCTUnwrap(MediaPlayhead(work, images: row.resultImages))
        XCTAssertEqual(player.time, "06:00")
        XCTAssertEqual(player.frame.item.key, "a")
        player.seek(450)
        XCTAssertEqual(player.value, 3.5625, accuracy: 0.001)
        player.seek(630)
        XCTAssertEqual(player.time, "10:30")
        XCTAssertEqual(player.frame.item.key, "b")
        player.seek(-1)
        XCTAssertEqual(player.minute, 630)
        XCTAssertNil(MediaPlayhead(work, images: Array(row.resultImages.prefix(1))))
        for invalid in [page.replacingOccurrences(of: "720", with: "360"), page.replacingOccurrences(of: "standalone", with: "isolated"), page.replacingOccurrences(of: points, with: "{}")] {
            let edited = try answer(invalid)
            XCTAssertNil(MediaPlayhead(try XCTUnwrap(edited.results[url]), images: edited.resultImages))
        }
        func link(_ suffix: String) -> URL? { NativeMarkdown.inline("[clock](\(url)\(suffix))", results: row.results).runs.first?.link }
        XCTAssertEqual(link("#at=480")?.fragment, "at=480")
        XCTAssertNil(link("#bad"))
        XCTAssertNil(link("?file=remote"))
        XCTAssertNil(link("#at=-2"))
        let a = "![first](/api/v1/message-resources/files/files/a)"
        let b = "![second](/api/v1/message-resources/files/files/b)"
        let parts = NativeMarkdown.mediaParts(NativeMarkdown.inline(a + " " + b), links: row.results)
        guard case .images(let duo) = parts.first, parts.count == 1 else { return XCTFail("pair missing") }
        XCTAssertEqual(duo.map(\.alt), ["first", "second"])
        XCTAssertEqual(NativeMarkdown.mediaParts(NativeMarkdown.inline(a + " text " + b), links: row.results).count, 3)
        XCTAssertEqual(NativeMarkdown.blocks(a + "\n\n" + b).count, 2)
        XCTAssertNil(NativeMarkdown.inline("`\(a)`").runs.first?.imageURL)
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

    private func fileCard(_ name: String, _ kind: String, _ size: Int = 1024) -> String {
        files.replacingOccurrences(of: "report.pdf", with: name)
            .replacingOccurrences(of: "1024", with: String(size))
            .replacingOccurrences(of: #""mime_type":"#, with: #""preview_kind":"\#(kind)","mime_type":"#)
    }

    func testFilesPreview() async throws {
        let (state, card) = try await fixture(files)
        state.activeConversation = "s"
        let controls = MessageResourceControls()
        let source = "<svg onload='alert(1)'><image href='http://example.invalid'/></svg>".padding(toLength: 1024, withPad: " ", startingAt: 0)
        var paths = [String]()
        let fresh = fileCard("report.pdf", "text")
        MockProtocol.respond = { req in
            XCTAssertFalse(req.httpShouldHandleCookies)
            XCTAssertEqual(req.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer synthetic")
            paths.append(req.url?.absoluteString ?? "")
            return (200, Data((paths.count == 1 ? fresh : source).utf8))
        }
        let item = try XCTUnwrap(card.visibleItems.first)
        XCTAssertNil(controls.fileKind(item))
        for _ in 0..<2 {
            await controls.refreshFiles(card, state: state, sessionID: "s", owner: state.draftGeneration)
        }
        XCTAssertEqual(controls.fileKind(item), .text)
        MockProtocol.responseHeaders = ["Content-Type": "text/plain; charset=utf-8", "X-Preview-Truncated": "true"]
        controls.openFile(item, card: card, state: state, sessionID: "s", owner: state.draftGeneration)
        await controls.filePreview?.work?.value
        guard case .source(let text, true) = controls.filePreview?.content else { return XCTFail("Expected source") }
        XCTAssertEqual(text, source)
        controls.stop()
        _ = try await state.auth.resource(card, item: item, active: { true })
        let root = "https://fixture.invalid/api/v1/message-resources/a"
        XCTAssertEqual(paths, [root, root + "/files/f?preview=1", root + "/files/f"])

        let stale = MessageResourceControls()
        MockProtocol.respond = { _ in (200, Data(fresh.replacingOccurrences(of: "desktop-1", with: "other").utf8)) }
        await stale.refreshFiles(card, state: state, sessionID: "s", owner: state.draftGeneration)
        XCTAssertNil(stale.fileKind(item))

        let late = MessageResourceControls()
        let started = expectation(description: "metadata request")
        var release: (() -> Void)?
        MockProtocol.hold = { _, reply in release = reply; started.fulfill(); return true }
        MockProtocol.respond = { _ in (200, Data(fresh.utf8)) }
        let task = Task { await late.refreshFiles(card, state: state, sessionID: "s", owner: state.draftGeneration) }
        await fulfillment(of: [started], timeout: 2)
        state.activeConversation = "other"
        release?()
        await task.value
        XCTAssertNil(late.fileKind(item))
        MockProtocol.hold = nil

        let prefix = Data(repeating: 65, count: 1_048_575)
        let body = prefix + Data("汉字".utf8)
        for kind in ["text", "markdown"] {
            let (app, file) = try await fixture(fileCard("notes.md", kind))
            app.activeConversation = "s"
            MockProtocol.responseHeaders = ["Content-Type": "text/plain; charset=utf-8"]
            if kind == "text" { MockProtocol.responseHeaders["Content-Length"] = String(body.count) }
            MockProtocol.respond = { _ in (200, body) }
            controls.openFile(file.visibleItems[0], card: file, state: app, sessionID: "s", owner: app.draftGeneration)
            await controls.filePreview?.work?.value
            switch controls.filePreview?.content {
            case .source(let text, true): XCTAssertEqual(text.utf8.count, prefix.count)
            case .markdown(let blocks, true):
                guard case .paragraph(let text) = blocks.first else { return XCTFail("Expected a paragraph") }
                XCTAssertEqual(text.utf8.count, prefix.count)
            default: XCTFail("Oversized response was not safely truncated")
            }
            controls.stop()
        }
    }

    func testReplyRaster() async throws {
        let bytes = UIGraphicsImageRenderer(size: .init(width: 320, height: 156)).pngData { ctx in
            UIColor.systemIndigo.setFill()
            ctx.fill(.init(x: 0, y: 0, width: 320, height: 156))
            "PaiCo".draw(at: CGPoint(x: 26, y: 52), withAttributes: [.font: UIFont.boldSystemFont(ofSize: 40), .foregroundColor: UIColor.white])
        }
        let raw = fileCard("cover.png", "image", bytes.count).replacingOccurrences(of: "application/pdf", with: "image/png")
        let (app, card) = try await fixture(raw)
        let page = try XCTUnwrap(message(artifact, id: "c").resource)
        let path = card.path + card.visibleItems[0].suffix
        var row = ChatMessage(id: "answer", user: false, content: """
        首页的主图和[网页预览](/api/v1/message-resources/c/versions/2)都在这里。

        ![封面](\(path))

        [查看原图](\(path))
        """)
        row.status = "sent"
        row.resource_links = [card, page]
        app.conversations[0].messages = [row]
        app.activeConversation = "s"
        let request = expectation(description: "Only the displayed raster is requested")
        MockProtocol.responseHeaders = ["Content-Type":"image/png", "Content-Length":String(bytes.count)]
        MockProtocol.respond = { req in
            if req.url?.path == "/api/v1/bots/bot/topics" { return (200, MockProtocol.json(["items": []])) }
            XCTAssertEqual(req.url?.path, path)
            XCTAssertEqual(req.url?.query, "preview=1")
            XCTAssertNotNil(req.value(forHTTPHeaderField: "Authorization"))
            request.fulfill()
            return (200, bytes)
        }
        try await render("markdown-image-and-link", app, card, .init(), thread: true, waitingFor: request)
    }

    func testChatImageSources() throws {
        let origin = "https://example.invalid"
        let text = NativeMarkdown.inline("Before ![QA sample](/api/photo.png) after `![ignored](/api/code.png)`")
        let paths = text.runs.compactMap { $0.imageURL?.absoluteString }
        XCTAssertEqual(paths, ["/api/photo.png"])
        XCTAssertNil(FilePreview.inline("![QA sample](/api/photo.png)").imageURL)
        for path in ["/api/photo.png", "/api/v1/attachments/photo-1/content"] {
            XCTAssertEqual(NativeMarkdown.imagePath(path, origin: origin), path)
            XCTAssertEqual(NativeMarkdown.imagePath(origin + path, origin: origin), path)
        }
        for url in ["file:///api/a.png", "//example.invalid/api/a.png", origin + ".other/api/a.png",
                    "/api/../a.png", "/api/a.svg", "/api/a.png?next=x", "/api/v1/attachments/x/content#x"] {
            XCTAssertNil(NativeMarkdown.imagePath(url, origin: origin))
        }
    }

    func testFilePreviewPolicy() throws {
        let controls = MessageResourceControls()
        for ext in ["html", "svg", "xml", "xhtml", "htm"] {
            for kind in ["image", "markdown", "text"] {
                let item = try XCTUnwrap(message(fileCard("sample." + ext, kind)).resource?.visibleItems.first)
                XCTAssertEqual(controls.fileKind(item), .text)
            }
        }
        for type in ["text/html; charset=utf-8", "image/svg+xml", "application/xml"] {
            let raw = fileCard("renamed.md", "markdown").replacingOccurrences(of: "application/pdf", with: type)
            XCTAssertEqual(controls.fileKind(try XCTUnwrap(message(raw).resource?.visibleItems.first)), .text)
        }
        for kind in ["none", "other", ""] {
            let item = try XCTUnwrap(message(fileCard("sample.pdf", kind)).resource?.visibleItems.first)
            XCTAssertNil(controls.fileKind(item))
        }
        let inline = FilePreview.inline("![x](file:///a) [click](https://example.invalid) <script>void()</script>")
        XCTAssertTrue(inline.runs.allSatisfy { $0.link == nil && $0.imageURL == nil })
        XCTAssertEqual(try FilePreview.source(Data([97, 0xe4, 0xbf]), truncated: true), "a")
        XCTAssertThrowsError(try FilePreview.source(Data([97, 0xff, 98]), truncated: true))
        XCTAssertThrowsError(try FilePreview.source(Data(count: 1_048_577), truncated: true))
    }

    func testFilePreviewScope() async throws {
        let (state, card) = try await fixture(fileCard("demo.png", "image"))
        state.activeConversation = "s"
        let controls = MessageResourceControls()
        let item = card.visibleItems[0]
        func open() throws -> FilePreview {
            controls.openFile(item, card: card, state: state, sessionID: "s", owner: state.draftGeneration)
            return try XCTUnwrap(controls.filePreview)
        }
        MockProtocol.respond = { _ in (200, Data(repeating: 65, count: 1024)) }
        for type in ["text/html", "image/svg+xml", "image/png"] {
            MockProtocol.responseHeaders = ["Content-Type": type]
            let preview = try open()
            await preview.work?.value
            guard case .failed("UNSUPPORTED") = preview.content else { return XCTFail(type) }
        }
        MockProtocol.respond = { _ in (403, MockProtocol.json(["code":"ACCESS_REVOKED"])) }
        let denied = try open()
        await denied.work?.value
        guard case .failed("ACCESS_REVOKED") = denied.content else { return XCTFail("Must deny access") }
        let first = try open(), second = try open()
        XCTAssertNil(first.content)
        state.activeConversation = "other"
        XCTAssertNotNil(second.issue)
        state.activeConversation = "s"
        state.networkAvailable = false
        XCTAssertEqual(second.issue, "NODE_OFFLINE")
        state.networkAvailable = true
        state.resetWorkspace()
        await second.work?.value
        XCTAssertNil(second.content)
        XCTAssertNotNil(second.issue)

        let (videoState, video) = try await fixture(fileCard("demo.mp4", "video"))
        for (status, start, accepts) in [(200, 4, "bytes"), (206, 3, "bytes"), (206, 4, ""), (206, 4, "none"), (416, 4, "bytes")] {
            MockProtocol.responseHeaders = ["Content-Type": "video/mp4", "Content-Length": "4",
                                            "Content-Range": "bytes \(start)-\(start + 3)/1024"]
            if !accepts.isEmpty { MockProtocol.responseHeaders["Accept-Ranges"] = accepts }
            MockProtocol.respond = { req in
                XCTAssertEqual(req.value(forHTTPHeaderField: "Range"), "bytes=4-7")
                return (status, Data(count: 4))
            }
            do {
                _ = try await videoState.auth.filePreview(video, item: video.visibleItems[0], kind: .video, range: 4..<8) { true }
                XCTFail("Accepted a missing or mismatched range")
            } catch SkiffError.http(let code, _) { XCTAssertEqual(code, status == 416 ? 416 : 0) }
        }
    }

    func testFilesBatchDownload() async throws {
        let (state, card) = try await fixture(batch)
        let controls = MessageResourceControls()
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
        let (state, card) = try await fixture(fileCard("demo.log", "text"))
        state.activeConversation = "s"
        let controls = MessageResourceControls()
        let owner = state.draftGeneration
        MockProtocol.respond = { _ in (200, Data(repeating: 0, count: 1000)) }
        do {
            _ = try await state.auth.resource(card, item: card.visibleItems[0], active: { true })
            XCTFail("Short download")
        } catch SkiffError.http(_, "INTERRUPTED") {}
        MockProtocol.responseHeaders = ["Content-Type": "text/plain"]
        MockProtocol.respond = { _ in (200, Data(repeating: 32, count: 1024)) }
        for logout in [false, true] {
            controls.openFile(card.visibleItems[0], card: card, state: state, sessionID: "s", owner: owner)
            let preview = try XCTUnwrap(controls.filePreview)
            let task = preview.work
            if logout { state.resetWorkspace() } else { controls.stop() }
            await task?.value
            XCTAssertNil(preview.content)
        }
        XCTAssertNotEqual(owner, state.draftGeneration)

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [PendingFile.self]
        let (next, file) = try await fixture(fileCard("pending.log", "text"), transport: URLSession(configuration: config))
        next.activeConversation = "s"
        let started = expectation(description: "preview request started")
        let cancelled = expectation(description: "preview request cancelled")
        PendingFile.started = started
        PendingFile.cancelled = cancelled
        defer { PendingFile.started = nil; PendingFile.cancelled = nil }
        controls.openFile(file.visibleItems[0], card: file, state: next, sessionID: "s", owner: next.draftGeneration)
        await fulfillment(of: [started], timeout: 3)
        controls.stop()
        await fulfillment(of: [cancelled], timeout: 3)
        XCTAssertNil(controls.filePreview)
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
        try await render("source-v1", state, card, controls, dark: true)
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
        XCTAssertEqual(resourceError("CLOUD_STORAGE_QUOTA_EXCEEDED").zh, "个人云空间不足，请清理文件后重试")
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
        let transfers = page.items.compactMap(\.resource)
        XCTAssertEqual(transfers.map(\.kind), [.transfer, .transfer])
        let reply = try XCTUnwrap(page.items.first { !$0.results.isEmpty })
        XCTAssertEqual(reply.results.count, 3)
        XCTAssertTrue(reply.results.keys.allSatisfy { reply.content.contains("(\($0))") })
        return (state, transfers + (reply.resource_links ?? []))
    }

    // Test-only loopback gateway. Use an isolated account, real file bytes and
    // the exact reply returned by Core instead of constructing display models.
    func testLoopbackTimeline() async throws {
        let env = ProcessInfo.processInfo.environment
        guard let port = env["CANVAS_PORT"].flatMap(UInt16.init), port > 1024,
              let token = env["CANVAS_TOKEN"], let owner = env["CANVAS_OWNER"],
              let subject = env["CANVAS_SUBJECT"], let session = env["CANVAS_SESSION"],
              let bot = env["CANVAS_BOT"] else { throw XCTSkip("Requires isolated timeline Core") }
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let gateway = try Gateway("http://127.0.0.1:\(port)")
        try store.write(.init(token: token, email: "", expiresAt: .now + 900, origin: gateway.origin))
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                           transport: URLSession(configuration: .ephemeral), storage: storage)
        await app.setSceneActive(false)
        app.session = try await app.auth.restore()
        app.workspace.account = .init(subject: subject, user_id: owner)
        app.workspace.canvasAvailable = true
        let snapshot: ItemsPage<ChatMessage> = try await app.repository.get("/api/v1/sessions/" + HTTPClient.segment(session) + "/messages")
        var conversation = Conversation(id: session, botID: bot)
        conversation.messages = snapshot.items
        app.conversations = [conversation]
        app.activeConversation = session
        let reply = try XCTUnwrap(snapshot.items.first { $0.results.values.contains { $0.item.timeline != nil } })
        let work = try XCTUnwrap(reply.results.values.first { $0.item.timeline != nil })
        let photos = reply.resultImages
        let player = try XCTUnwrap(MediaPlayhead(work, images: photos))
        let path = work.card.path + work.item.suffix
        var anchor = "", opened: ResourceRoute?
        let results = ChatResults(links: reply.results, images: photos, session: session, owner: app.draftGeneration,
                                  reply: reply.id, reveal: { anchor = $0 }, present: { opened = $0 }, players: [path: player])
        let start = player.range.lowerBound
        XCTAssertTrue(results.open(try XCTUnwrap(URL(string: path + "#at=\(start)"))))
        XCTAssertEqual(player.minute, start)
        XCTAssertEqual(anchor, reply.id + path)
        player.toggle()
        for _ in 0..<20 where player.minute == start { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertGreaterThan(player.minute, start)
        XCTAssertTrue(results.open(try XCTUnwrap(URL(string: path + "#table"))))
        XCTAssertTrue(player.table)
        XCTAssertFalse(player.playing)
        for fragment in ["cover", "gallery"] {
            XCTAssertTrue(results.open(try XCTUnwrap(URL(string: path + "#" + fragment))))
            XCTAssertEqual(opened?.gallery, photos)
            XCTAssertEqual(opened?.item, player.frame.item)
        }
        let controls = MessageResourceControls()
        controls.openFile(player.frame.item, card: player.frame.card, state: app, sessionID: session, owner: app.draftGeneration)
        await controls.filePreview?.work?.value
        guard case .image(let image) = controls.filePreview?.content, image.width > 0 else { return XCTFail("No authorized frame") }
        controls.stop()
        XCTAssertTrue(results.open(try XCTUnwrap(URL(string: path))))
        XCTAssertTrue(opened?.player === player)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { controls.stop(); window.isHidden = true; previous?.makeKeyAndVisible() }
        window.rootViewController = UIHostingController(rootView:
            ResourcePage(route: try XCTUnwrap(opened), controls: controls)
                .environmentObject(app).environmentObject(app.preferences))
        window.makeKeyAndVisible()
        // Both loopback scenes have gradients. WebKit can update the time before painting the first frame.
        func painted(_ web: WKWebView) throws -> Bool {
            let frame = UIGraphicsImageRenderer(bounds: web.bounds).image { _ in
                XCTAssertTrue(web.drawHierarchy(in: web.bounds, afterScreenUpdates: true))
            }
            let page = try XCTUnwrap(frame.cgImage)
            let pixels = try XCTUnwrap(page.dataProvider?.data) as Data
            let row = page.height / 3 * page.bytesPerRow
            let width = page.width * page.bitsPerPixel / 8
            return pixels[row ..< row + width] != pixels[2 * row ..< 2 * row + width]
        }
        for minute in [start + 1, player.range.upperBound] {
            player.seek(minute)
            var visible: String?
            for _ in 0..<100 {
                if let web = find(WKWebView.self, in: window) {
                    let time = try? await web.evaluateJavaScript("document.querySelector('time')?.textContent") as? String
                    if time == player.time, pageLoader(web)?.isAnimating == false, try painted(web) {
                        visible = time
                        break
                    }
                }
                try await Task.sleep(for: .milliseconds(50))
            }
            XCTAssertEqual(visible, player.time)
            try await capture("timeline-page-\(minute)", window)
        }
        XCTAssertEqual(player.frame.item.key, player.timeline.points.last?.image)
        app.conversations = []
        XCTAssertFalse(app.isCurrent(work.card, session, app.draftGeneration))
    }

    func testLoopbackDownload() async throws {
        let (state, cards) = try await loopback()
        let file = try XCTUnwrap(cards.first { $0.kind == .files })
        ResourceLoopback.paths = Set(file.visibleItems.map { "GET " + file.path + $0.suffix })
        let folder = state.storage.temporaryDirectory
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let controls = MessageResourceControls()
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
        try await render("loopback-files", state, file, controls, thread: true)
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
        XCTAssertEqual(version.version, 2)
        XCTAssertEqual(html, "<h1>v2</h1><script>throw 1</script>")
        try await render("source-loopback", state, artifact, controls)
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
        XCTAssertEqual(state.conversations[0].messages.compactMap(\.resource).count, 2)
        XCTAssertEqual(state.conversations[0].messages.flatMap { $0.results.keys }.count, 3)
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
    func testIndependentArtifactPreview() async throws {
        let html = """
        {"schema":1,"id":"c","rev":1,"kind":"artifact","title":"设备状态设计稿","versions":[
          {"version":1,"name":"device-status-card-redesign.html","mime_type":"text/html","size_bytes":27000,
           "canvas":{"schema":1,"kind":"html","complete":true,"mode":"isolated","assets":[]}}]}
        """
        for dark in [false, true] {
            let (app, card) = try await fixture(html, id: "c")
            app.conversations[0].messages[0].status = "sent"
            let host = FixtureCanvasHost(account: "one")
            let grant: [String: Any] = [
                "schema": 1, "owner": "one", "session_id": "s", "message_id": "c", "version": 1,
                "mode": "isolated", "size_bytes": 27000, "expires_at": Date().addingTimeInterval(190).ISO8601Format(),
                "sha256": String(repeating: "0", count: 64), "assets": [], "state": [String: Any](),
                "state_rev": 0, "delivered_rev": 0, "edit_id": "", "saved_at": NSNull(),
                "surface": [["kind": "heading", "text": "设备状态"],
                            ["kind": "text", "text": "MacBook Pro · 在线"],
                            ["kind": "range", "key": "limit", "max": 10, "value": 8, "text": "并发上限"]]
            ]
            let document = try CanvasDocument(JSONSerialization.data(withJSONObject: grant), scope: host.state.scope,
                message: "c", item: XCTUnwrap(card.versions?.last), loginExpiry: .distantFuture)
            host.panel = CanvasPanel(document, message: "c", version: 1, origin: "fixture")
            app.canvasHost = host
            let controls = MessageResourceControls()
            try await render("panel-full-\(dark)", app, card, controls, dark: dark)
            XCTAssertEqual(host.presentations, 1)
            XCTAssertNil(controls.preview)
        }
    }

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
        try await render("source-full", state, card, controls, dark: true)
        let (imageState, imageCard) = try await fixture(artifact.replacingOccurrences(of: "design.html", with: "chart.png")
            .replacingOccurrences(of: "text/html", with: "image/png"), id: "c")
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
        try await render("image-full", imageState, imageCard, controls)
        controls.stop()
        XCTAssertNil(controls.preview)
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
        XCTAssertNil(candidate.attachments)
        candidate.attachment_count = 1
        let counted = try JSONDecoder().decode(ChatMessage.self, from: JSONEncoder().encode(candidate))
        XCTAssertNil(counted.canvasCandidate)
        XCTAssertEqual(counted.resource?.kind, .artifact)
        candidate.attachment_count = 0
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
    var panel: CanvasPanel?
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
        guard message == "c", item.version == (panel?.lease.version ?? 2), let mode = item.canvas?.mode else { return nil }
        self.mode = mode
        presentations += 1
        if let panel { return panel }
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

extension MessageResourceTests {
    func testCanvasImages() throws {
        let marker = #"{"schema":1,"kind":"html","complete":true,"mode":"images","assets":["asset"]}"#
        let row = try message(artifact.replacingOccurrences(of: #""version":2"#, with: #""version":2,"canvas":"# + marker), id: "c")
        let item = try XCTUnwrap(row.resource?.versions?.last)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let image = UIGraphicsImageRenderer(size: .init(width: 3, height: 4), format: format).pngData { ctx in
            UIColor.systemIndigo.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: 3, height: 4))
        }
        let asset: [String:Any] = ["id":"asset", "mime_type":"image/png", "width":3, "height":4,
                                   "size_bytes":image.count, "data":image.base64EncodedString(), "sha256":CanvasDocument.sha(image)]
        func decode(_ change: [String:Any], block: [String:Any] = ["kind":"image", "asset":"asset"]) throws -> CanvasDocument {
            let body: [String:Any] = ["schema":1, "owner":"a", "session_id":"s", "message_id":"c", "version":2,
                "mode":"images", "size_bytes":300, "expires_at":Date().addingTimeInterval(240).ISO8601Format(),
                "sha256":String(repeating:"1", count:64), "assets":[asset.merging(change) { _, value in value }], "surface":[block],
                "state":[String:String](), "state_rev":0, "delivered_rev":0, "edit_id":"", "saved_at":NSNull()]
            return try CanvasDocument(JSONSerialization.data(withJSONObject: body), scope: .init(account:"a", session:"s"),
                                      message:"c", item:item, loginExpiry: .distantFuture)
        }
        XCTAssertNoThrow(try decode([:]))
        for patch in [["id":"other"], ["mime_type":"image/jpeg"], ["mime_type":"image/svg+xml"], ["width":4],
                      ["height":4097], ["width":3000, "height":3000], ["data":"*"], ["size_bytes":1],
                      ["sha256":String(repeating:"f", count:64)]] as [[String:Any]] {
            XCTAssertThrowsError(try decode(patch))
        }
        XCTAssertThrowsError(try decode([:], block:["kind":"image", "asset":"other"]))
        XCTAssertThrowsError(try decode([:], block:["kind":"button", "text":"Test", "state":["focus":"B"]]))
    }

    func testCanvasGrantAndHandoffWatermark() throws {
        let valid = #"{"schema":1,"kind":"html","complete":true,"mode":"isolated","assets":[]}"#
        let record = try message(artifact.replacingOccurrences(of: #""version":2"#, with: #""version":2,"canvas":"# + valid), id: "c")
        let item = try XCTUnwrap(record.resource?.versions?.last)
        let scope = CanvasState.Scope(account: "a", session: "s")
        let now = Date()
        let base: [String:Any] = ["schema":1, "owner":"a", "session_id":"s", "message_id":"c", "version":2,
            "mode":"isolated", "size_bytes":300, "expires_at":now.addingTimeInterval(190).ISO8601Format(),
            "sha256":String(repeating:"0", count:64), "assets":[], "surface":[["kind":"range", "key":"x", "max":9]],
            "state":["x":8], "state_rev":2, "delivered_rev":1, "edit_id":"e", "saved_at":now.ISO8601Format()]
        func decode(_ patch: [String:Any]) throws -> CanvasDocument {
            try CanvasDocument(JSONSerialization.data(withJSONObject: base.merging(patch) { _, new in new }),
                               scope: scope, message: "c", item: item, loginExpiry: .distantFuture)
        }
        for patch in [["owner":"b"], ["session_id":"z"], ["message_id":"z"], ["version":1], ["mode":"snapshot"],
                      ["expires_at":now.ISO8601Format()], ["delivered_rev":3], ["sha256":"123"], ["state":["password":1]],
                      ["surface":[["kind":"text","text":"hello","url":"anything"]]], ["surface":[["kind":"script"]]],
                      ["surface":[["kind":"range","max":1,"key":"token"]]]] as [[String:Any]] {
            XCTAssertThrowsError(try decode(patch))
        }
        for raw in [#"{"a":1,"\u0061":2}"#, #"{"a":"\u0000"}"#] { XCTAssertThrowsError(try CanvasState.json(Data(raw.utf8))) }
        let skewed = Date().addingTimeInterval(300.5).ISO8601Format(.init(includingFractionalSeconds: true))
        let capped = try decode(["expires_at": skewed])
        XCTAssertLessThanOrEqual(capped.expires.timeIntervalSinceNow, 300)
        let grant = try decode([:])
        let store = CanvasState(scope: scope, current: { true }, put: { _ in XCTFail(); throw CanvasState.Issue.invalid },
                                issue: { _ in XCTFail() })
        let lease = CanvasState.Lease(source: ObjectIdentifier(self), origin: "test", message: "c", version: 2)
        func read(_ delivered: Int) throws {
            _ = try store.open(lease, rev: grant.revision, editID: grant.edit, state: grant.state,
                               delivered: delivered, savedAt: grant.savedAt, expires: grant.expires)
        }
        try read(1)
        let edit = try XCTUnwrap(store.reserve("one", in: scope) {}.first)
        XCTAssertEqual(edit.edit_id, "e")
        XCTAssertEqual(edit.base_rev, 2)
        XCTAssertTrue(edit.alreadySaved)
        store.release("one")
        try read(2)
        try read(1)
        XCTAssertTrue(try store.reserve("two", in: scope) {}.isEmpty)
        // A late ACK for an already saved revision cannot hide a newer cross-device edit.
        _ = try store.open(lease, rev: 3, editID: "new", state: grant.state, delivered: 2, savedAt: now)
        let prior = try XCTUnwrap(store.reserve("hold", in: scope) {}.first)
        let latest = Data(#"{"x":1}"#.utf8)
        XCTAssertEqual(try store.open(lease, rev: 4, editID: "current", state: latest, delivered: 3, savedAt: now), latest)
        XCTAssertEqual(try store.retry("hold", in: scope), [prior])
        XCTAssertTrue(store.accept("hold", in: scope, receipts: [
            .init(message_id: "c", version: 2, edit_id: "new", state_rev: 3)
        ]))
        XCTAssertEqual(try store.reserve("next", in: scope) {}.first?.edit_id, "current")
        _ = try store.open(lease, rev: 4, editID: "current", state: latest, delivered: 4, savedAt: now)
        store.release("next")
        XCTAssertTrue(try store.reserve("again", in: scope) {}.isEmpty)
        let flags = try JSONDecoder().decode(Repository.Snapshot.self, from: Data(#"{"capabilities":{"canvas":1}}"#.utf8))
        let available = flags.applying(to: Workspace())
        XCTAssertTrue(available.canvasAvailable)
        XCTAssertFalse(try JSONDecoder().decode(Repository.Snapshot.self, from: Data(#"{"capabilities":{"canvas":true}}"#.utf8))
            .applying(to: available).canvasAvailable)
    }

    // Explicit local integration only. Run testCanvasCore with TEST_RUNNER_CANVAS_PORT, _TOKEN,
    // _SESSION, _OWNER, _SUBJECT and _ACTION (read, receive, write or retry through a fault proxy) on an isolated test app.
    func testCanvasCore() async throws {
        let env = ProcessInfo.processInfo.environment
        guard let port = env["CANVAS_PORT"].flatMap(UInt16.init), port > 1024, let token = env["CANVAS_TOKEN"],
              let session = env["CANVAS_SESSION"], let account = env["CANVAS_OWNER"], let subject = env["CANVAS_SUBJECT"],
              let action = env["CANVAS_ACTION"] else { throw XCTSkip("Requires isolated canvas Core") }
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let gateway = try Gateway("http://127.0.0.1:\(port)")
        try store.write(.init(token: token, email: "", expiresAt: .now + 900, origin: gateway.origin))
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                           transport: URLSession(configuration: .ephemeral), storage: storage)
        await app.setSceneActive(false)
        app.session = try await app.auth.restore()
        let hosts = try XCTUnwrap(app.hosts)
        let owner = HostWorkspace.AccountScope(origin: gateway.origin, userID: account, authEpoch: UUID())
        hosts.reset(owner)
        let stream = NotificationStream(gateway: gateway, transport: nil)
        var ready = false
        let events = Task {
            await stream.run(token: token, userID: account, expiresAt: .now + 900) { signal in
                if case .ready = signal { ready = hosts.receive(signal, from: owner) }
                if case .changed(let event) = signal, event.type == "canvas.updated" {
                    await app.receiveWorkspaceEvent(event)
                    print("Apple canvas.updated received")
                }
            }
        }
        defer { events.cancel() }
        for _ in 0..<80 where !ready { try await Task.sleep(for: .milliseconds(50)) }
        guard ready else { return XCTFail("No ready frame from local notification stream") }
        print("Apple SSE ready")
        app.workspace.account = .init(subject: subject, user_id: account)
        app.workspace = try await app.loadWorkspace(from: app.workspace)
        XCTAssertTrue(app.workspace.canvasAvailable)
        app.workspace = try await app.loadWorkspace(from: app.workspace, sessionIDs: [session])
        XCTAssertTrue(app.workspace.canvasAvailable)
        app.conversations = app.workspace.sessions
        let chat = try XCTUnwrap(app.chatConversation(session))
        let bot = try XCTUnwrap(app.workspace.bots.first { $0.id == chat.botID })
        XCTAssertTrue(hosts.canChat(bot.id))
        app.activeConversation = session
        let host = try XCTUnwrap(app.canvasHost as? CoreCanvasHost)
        app.setDraftText("草稿保留", sessionID: session)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer {
            window.isHidden = true
            previous?.makeKeyAndVisible()
            app.activeConversation = nil
            app.stopNotifications()
        }
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        app.preferences.language = tablet ? .en : .zh
        window.overrideUserInterfaceStyle = tablet ? .dark : .light
        func capture(_ name: String, _ target: UIWindow) {
            let image = UIGraphicsImageRenderer(bounds: target.bounds).image { _ in
                XCTAssertTrue(target.drawHierarchy(in: target.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = name
            shot.lifetime = .keepAlways
            add(shot)
        }
        for mode in ["snapshot", "images", "isolated"] {
            let message = try XCTUnwrap(chat.messages.first { $0.canvasCandidate?.canvas?.mode == mode }, "Missing " + mode)
            let card = try XCTUnwrap(message.resource)
            let item = try XCTUnwrap(message.canvasCandidate)
            let version = try XCTUnwrap(item.version)
            let controls = MessageResourceControls()
            let view = ResourcePage(route: .init(sessionID: session, card: card, item: item,
                                                    owner: app.draftGeneration, kind: nil), controls: controls)
                .environmentObject(app).environmentObject(app.preferences)
            let controller = UIHostingController(rootView: view.frame(maxWidth: .infinity))
            window.rootViewController = controller
            window.makeKeyAndVisible()
            try await Task.sleep(for: .milliseconds(200))
            await controls.readCanvas?.value
            try await Task.sleep(for: .milliseconds(250))
            let panel = try XCTUnwrap(controls.surface as? CanvasPanel, "Missing authorized " + mode)
            XCTAssertTrue(panel.view.window === window)
            XCTAssertTrue(window.isKeyWindow)
            XCTAssertGreaterThan(panel.view.bounds.height, 0)
            capture(mode + "-full", window)
            if mode == "isolated", action == "write" {
                let slider = try XCTUnwrap(find(UISlider.self, in: panel.view))
                slider.value = slider.value == 17 ? 18 : 17
                slider.sendActions(for: .valueChanged)
                try await Task.sleep(for: .milliseconds(700))
            }
            XCTAssertTrue(panel.view.window === window)
            XCTAssertEqual(app.draftText(for: session), "草稿保留")
            if mode == "isolated" {
                func readback() async throws -> CanvasDocument {
                    try await CanvasDocument(app.auth.canvas(card, version: version), scope: host.scope,
                                             message: message.id, item: item, loginExpiry: .distantFuture)
                }
                let saved = try await readback()
                if action == "read" {
                    print("Apple read revision", saved.revision, "delivered", saved.delivered)
                    if saved.delivered == saved.revision { XCTAssertTrue(host.state.pendingLeases.isEmpty) }
                    if let slider = find(UISlider.self, in: panel.view),
                       let values = try JSONSerialization.jsonObject(with: saved.state) as? [String: Any],
                       let radius = values["radius"] as? Int {
                        XCTAssertEqual(slider.value, Float(radius))
                    }
                }
                if action == "write" {
                    XCTAssertGreaterThan(saved.revision, saved.delivered)
                    let local = try XCTUnwrap(host.state.reserve("check", in: host.scope, drain: host.drain).first)
                    XCTAssertEqual(local.state, saved.state)
                    XCTAssertEqual(local.edit_id, saved.edit)
                    host.state.release("check")
                    print("Apple saved revision", saved.revision, "delivered", saved.delivered)
                }
                if action == "receive" || action == "retry" {
                    if action == "retry" {
                        let slider = try XCTUnwrap(find(UISlider.self, in: panel.view))
                        for n in [4, 8, 12, 14] {
                            slider.value = Float(n)
                            slider.sendActions(for: .valueChanged)
                        }
                    } else { XCTAssertGreaterThan(saved.revision, saved.delivered) }
                    let send = try XCTUnwrap(app.beginSend(bot: bot, conversation: session, message: "就按我调好的继续",
                                                          dispatch: false, agent: nil, explicitQueue: true))
                    let frozen = try XCTUnwrap(send.canvas?.retry(send.id, in: send.scope).first)
                    if action == "receive" {
                        XCTAssertEqual(saved.edit, frozen.edit_id)
                        XCTAssertEqual(saved.state, frozen.state)
                    } else {
                        XCTAssertEqual(try (frozen.fields()["state"] as? [String:Any])?["radius"] as? Int, 14)
                    }
                    let accepted = await app.deliver(send)
                    if action == "retry" {
                        XCTAssertFalse(accepted)
                        let projection = try await app.loadWorkspace(from: app.workspace, sessionIDs: [session])
                        app.observeAdmissions(projection.sessions)
                        XCTAssertEqual(app.localSends.first?.failure, .unconfirmed)
                        XCTAssertEqual(try host.state.retry(send.id, in: send.scope), [frozen])
                        let second = await app.retrySend(send.id)
                        XCTAssertTrue(second)
                    } else { XCTAssertTrue(accepted) }
                    let after = try await readback()
                    XCTAssertEqual(after.delivered, saved.revision + (action == "retry" ? 1 : 0))
                    XCTAssertEqual(after.revision, after.delivered)
                    XCTAssertEqual(after.edit, frozen.edit_id)
                    let page: ItemsPage<ChatMessage> = try await app.repository.get(app.sessionPath(session, suffix: "/messages?client_message_id=" + send.id))
                    XCTAssertEqual(page.items.count, 1)
                    let hit = try XCTUnwrap(page.items.first)
                    XCTAssertEqual(hit.client_message_id, send.id)
                    XCTAssertTrue(frozen.matches(try XCTUnwrap(hit.canvas_ack?.first)))
                    print("Apple exact lookup accepted", after.delivered)
                }
                app.workspace.canvasAvailable = false
                XCTAssertNil(controls.surface)
                XCTAssertNil(app.canvasHost)
                for _ in 0..<60 {
                    if let page = find(WKWebView.self, in: window), !page.isLoading, page.url != nil { break }
                    try await Task.sleep(for: .milliseconds(50))
                }
                let page = try XCTUnwrap(find(WKWebView.self, in: window))
                XCTAssertFalse(page.configuration.defaultWebpagePreferences.allowsContentJavaScript)
                XCTAssertFalse(page.isLoading)
                try await Task.sleep(for: .milliseconds(250))
                capture("fallback", window)
            }
            controls.stop()
        }
    }
}

private final class PendingFile: URLProtocol {
    static var started: XCTestExpectation?
    static var cancelled: XCTestExpectation?
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        XCTAssertEqual(request.url?.query, "preview=1")
        Self.started?.fulfill()
    }
    override func stopLoading() { Self.cancelled?.fulfill() }
}

extension MessageResourceTests {
    private func capture(_ name: String, _ window: UIWindow) async throws {
        try await Task.sleep(for: .milliseconds(250))
        if #available(iOS 26, *), let scene = window.windowScene {
            let geometry = scene.effectiveGeometry
            print("FilePreview", name, "scene", geometry.coordinateSpace.bounds.size, "landscape", geometry.interfaceOrientation.isLandscape, "window", window.bounds.size)
        }
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
        }
        let shot = XCTAttachment(image: image)
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }

    private func display(_ name: String, _ state: AppState, _ card: MessageResource, dark: Bool,
                         verify: (FilePreview, UIWindow) async throws -> Void) async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        let controls = MessageResourceControls()
        defer { controls.stop(); window.isHidden = true; previous?.makeKeyAndVisible() }
        let owner = state.draftGeneration
        state.activeConversation = "s"
        state.restoreDraftsIfNeeded()
        state.setDraftText("Draft", sessionID: "s")
        state.preferences.language = dark ? .en : .zh
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        let body = MessageResourceView(sessionID: "s", card: card, owner: owner, present: { _ in })
            .frame(maxWidth: dark ? 286 : 460).padding()
            .environmentObject(state).environmentObject(state.preferences)
            .environment(\.locale, state.preferences.locale)
            .dynamicTypeSize(dark ? .xxLarge : .large)
        window.rootViewController = UIHostingController(rootView: body)
        window.makeKeyAndVisible()
        let landscape = dark && UIDevice.current.userInterfaceIdiom == .pad
        if landscape { window.frame = CGRect(x: 0, y: 0, width: 1210, height: 834) }
        try await capture(name + "-card", window)
        if landscape { XCTAssertGreaterThan(window.bounds.width, window.bounds.height) }
        let file = card.visibleItems[0]
        let kind = try XCTUnwrap(controls.fileKind(file))
        let page = ResourcePage(route: .init(sessionID: "s", card: card, item: file, owner: owner, kind: kind), controls: controls)
            .environmentObject(state).environmentObject(state.preferences)
        window.rootViewController = UIHostingController(rootView: page)
        try await Task.sleep(for: .milliseconds(200))
        let preview = try XCTUnwrap(controls.filePreview)
        await preview.work?.value
        let overlay = try XCTUnwrap(scene.windows.first { $0.isKeyWindow })
        XCTAssertTrue(overlay === window)
        if landscape {
            overlay.frame = window.bounds
            overlay.layoutIfNeeded()
            XCTAssertGreaterThan(overlay.bounds.width, overlay.bounds.height)
        }
        try await verify(preview, overlay)
        controls.stop()
        try await Task.sleep(for: .milliseconds(150))
        XCTAssertTrue(window.isKeyWindow)
        XCTAssertNil(preview.content)
        XCTAssertEqual(state.activeConversation, "s")
        XCTAssertEqual(state.draftText(for: "s"), "Draft")
    }

    private func capturePadWorkspace() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let app = AppState(preferences: p, gateway: try Gateway("https://fixture.invalid"),
                           transport: MockProtocol.session(), storage: storage)
        await app.startPreview()
        let bot = try XCTUnwrap(app.workspace.orderedMembers.first)
        var chat = Conversation(id: "files", botID: bot.id, title: "设计评审")
        chat.messages = try [("a", "产品路线图-Product-Roadmap-2026-Design-Review-V2.pdf", "pdf"),
                             ("b", "配套资料.zip", "none")].map { id, name, kind in
            var row = try message(fileCard(name, kind).replacingOccurrences(of: #""id":"a""#, with: #""id":"\#(id)""#), id: id)
            row.content = id == "a" ? "这是本周的评审文件。" : "附件已整理好。"
            row.status = "sent"
            return row
        }
        app.conversations = [chat]
        app.setDraftText("保留这条草稿", sessionID: chat.id)
        var tabs = SessionTabs()
        tabs.open(SessionTab(botID: bot.id, sessionID: chat.id))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let host = UIHostingController(rootView: Workbench(initialTabs: tabs, initialMemberInspector: true)
            .environmentObject(p).environmentObject(app).environment(\.scenePhase, .active))
        window.rootViewController = host
        window.makeKeyAndVisible()
        for width: CGFloat in [1210, 834] {
            p.language = width == 1210 ? .zh : .en
            window.overrideUserInterfaceStyle = width == 1210 ? .light : .dark
            window.frame = CGRect(x: 0, y: 0, width: width, height: width == 1210 ? 834 : 1210)
            try await Task.sleep(for: .milliseconds(400))
            try await capture("workspace-\(Int(width))", window)
            XCTAssertEqual(host.view.bounds.size, window.frame.size)
            XCTAssertEqual(host.view.bounds.width, width, accuracy: 1)
            XCTAssertEqual(app.activeConversation, chat.id)
            XCTAssertEqual(app.draftText(for: chat.id), "保留这条草稿")
            XCTAssertEqual(app.chatConversation(chat.id)?.messages.compactMap(\.resource).count, 2)
        }
    }

    func testFilePreviewScreens() async throws {
        if UIDevice.current.userInterfaceIdiom == .pad { try await capturePadWorkspace() }
        let canvas = CGRect(x: 0, y: 0, width: 480, height: 640)
        func draw(_ title: String) {
            UIColor.systemIndigo.setFill()
            UIBezierPath(roundedRect: canvas.insetBy(dx: 30, dy: 45), cornerRadius: 20).fill()
            title.draw(at: CGPoint(x: 72, y: 140), withAttributes: [.font: UIFont.boldSystemFont(ofSize: 44), .foregroundColor: UIColor.white])
        }
        let png = UIGraphicsImageRenderer(bounds: canvas).pngData { _ in draw("PaiCo") }
        let pdf = UIGraphicsPDFRenderer(bounds: canvas).pdfData { context in
            for page in 1...2 { context.beginPage(); draw("Page \(page)") }
        }
        let md = Data("""
        # 计划与进展
        这周完成了 **文件预览**。

        - 校对正文
        - 检查图片

        > 只读预览

        ```swift
        let title = "PaiCo"
        ```
        ![remote](https://example.invalid/x) [local](file:///a)
        <script>alert(1)</script>
        """.utf8)
        let text = Data("<svg onload='alert(1)'>\n  <!-- source -->\n</svg>".utf8)
        for (kind, ext, type, bytes, dark) in [("image", "png", "image/png", png, false),
                ("pdf", "pdf", "application/pdf", pdf, true), ("markdown", "md", "text/plain", md, false),
                ("text", "svg", "text/plain", text, true)] {
            let size = kind == "text" ? 1_048_577 : bytes.count
            let (state, card) = try await fixture(fileCard("产品路线图-Product-Roadmap-2026-Design-Review-V2." + ext, kind, size))
            if kind == "image" {
                state.workspace.nodes = [Node(node_id: "desktop-1", name: "Mac", online: true, engines: [])]
            }
            MockProtocol.responseHeaders = ["Content-Type": type]
            MockProtocol.respond = { req in
                XCTAssertEqual(req.url?.query, "preview=1")
                XCTAssertNil(req.value(forHTTPHeaderField: "Range"))
                return (200, bytes)
            }
            try await display(kind, state, card, dark: dark) { preview, window in
                switch preview.content {
                case .image:
                    XCTAssertEqual(kind, "image")
                    try await capture("image", window)
                    preview.zoom = PreviewZoom(scale: 2)
                case .pdf(let document):
                    XCTAssertEqual(document.numberOfPages, 2)
                    let raster = await FilePage.raster(document.page(at: 1))
                    let page = try XCTUnwrap(raster)
                    let pixels = try XCTUnwrap(page.dataProvider?.data)
                    // The indigo rectangle begins well before the first quarter of the page.
                    let offset = page.height / 4 * page.bytesPerRow + page.width / 4 * page.bitsPerPixel / 8
                    XCTAssertLessThan(CFDataGetBytePtr(pixels)[offset], 200)
                    try await capture("page-1", window)
                    preview.page = 2
                case .markdown(let blocks, false):
                    XCTAssertTrue(blocks.contains(.heading(1, "计划与进展")))
                    XCTAssertTrue(blocks.contains(.listItem("•", "校对正文")))
                case .source(let source, true): XCTAssertEqual(source, String(decoding: text, as: UTF8.self))
                default: return XCTFail("Could not preview \(kind)")
                }
                try await capture(kind + "-full", window)
                if kind == "image" {
                    state.workspace.nodes = []
                    try await capture("device-revoked", window)
                    guard case .failed("ACCESS_REVOKED") = preview.content else { return XCTFail("Retained image") }
                } else if kind == "pdf" {
                    preview.zoom = PreviewZoom(scale: 2)
                    try await capture("pdf-zoom", window)
                } else if kind == "markdown" {
                    state.workspace.nodes = [Node(node_id: "desktop-1", name: "Mac", online: false, engines: [])]
                    try await capture("device-offline", window)
                    guard case .failed("NODE_OFFLINE") = preview.content else { return XCTFail("Retained content") }
                }
            }
        }
    }

    func testFilePreviewVideo() async throws {
        guard let input = ProcessInfo.processInfo.environment["FILE_PREVIEW_VIDEO"] else {
            throw XCTSkip("Start the local ios-file-preview.py fixture")
        }
        let values = input.split(separator: ",").compactMap { Int($0) }
        guard values.count == 2, (1024...65535).contains(values[0]), values[1] > 2_097_152 else {
            throw URLError(.badURL)
        }
        let origin = "http://127.0.0.1:\(values[0])"
        let raw = fileCard("Video.mp4", "video", values[1])
        let (state, card) = try await fixture(raw, transport: URLSession(configuration: .ephemeral), origin: origin)
        var request = URLRequest(url: try XCTUnwrap(URL(string: origin + card.path + "/files/f?preview=1")))
        request.setValue("Bearer synthetic", forHTTPHeaderField: "Authorization")
        request.setValue("bytes=\(values[1])-\(values[1])", forHTTPHeaderField: "Range")
        let (_, response) = try await URLSession(configuration: .ephemeral).data(for: request, delegate: NoRedirect())
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 416)
        try await display("video", state, card, dark: false) { preview, window in
            guard case .video(let video) = preview.content else { return XCTFail("Video unavailable") }
            let player = video.player
            player.play()
            for _ in 0..<100 {
                if player.currentTime().seconds > 0.2 { break }
                try await Task.sleep(for: .milliseconds(100))
            }
            XCTAssertGreaterThan(player.currentTime().seconds, 0)
            player.pause()
            let buffered = player.currentItem?.loadedTimeRanges.map { $0.timeRangeValue.end.seconds }.max() ?? 0
            XCTAssertLessThan(buffered, 25, "Must seek outside the buffered region")
            let seek = await player.seek(to: CMTime(seconds: 25, preferredTimescale: 600), toleranceBefore: .zero, toleranceAfter: .zero)
            XCTAssertTrue(seek)
            XCTAssertEqual(player.currentTime().seconds, 25, accuracy: 0.5)
            try await capture("video-seek", window)
            player.play()
            state.networkAvailable = false
            try await capture("video-interrupted", window)
            XCTAssertNil(player.currentItem)
            XCTAssertEqual(player.rate, 0)
            guard case .failed("NODE_OFFLINE") = preview.content else { return XCTFail("Video not cleared") }
        }
    }
}

extension MessageResourceTests {
    func testStandaloneCard() async throws {
        let source = """
        <!doctype html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>
        :root{color-scheme:light dark}body{margin:12px;font:16px system-ui;background:light-dark(#eef2fa,#101525)}
        main{padding:24px;border-radius:24px;background:#304acb;color:white;display:grid;gap:14px}
        main.on{background:#08765a}b{font-size:30px}button{border:0;background:white;color:#192749;border-radius:24px;padding:12px;font:bold 16px system-ui}
        @media(max-width:340px){main{padding:14px;border-radius:16px}b{font-size:23px}}
        </style></head><body><main><span>STUDIO / 01 · 设备状态</span><b>待机</b><span id="detail">任务已暂停</span><button>开始运行</button></main>
        <script>
        const card=document.querySelector('main'),button=document.querySelector('button');
        button.onclick=()=>{const on=card.classList.toggle('on');card.querySelector('b').textContent=on?'运行中':'待机';document.getElementById('detail').textContent=on?'正在同步 · 3 项':'任务已暂停';button.textContent=on?'暂停':'开始运行'}
        </script></body></html>
        """
        let size = source.utf8.count
        let raw = """
        {"schema":1,"id":"c","rev":1,"kind":"artifact","title":"设备状态 · 示例","versions":[
        {"version":1,"name":"sample.html","mime_type":"text/html","size_bytes":\(size),
        "canvas":{"schema":1,"kind":"html","complete":true,"mode":"standalone","assets":[]}}]}
        """
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        for dark in [false, true] {
            let (app, card) = try await fixture(raw, id: "c")
            app.conversations[0].messages[0].status = "sent"
            app.workspace.canvasAvailable = true
            app.activeConversation = "s"
            app.reconcileCanvas()
            let grant: [String: Any] = [
                "schema": 1, "owner": "one", "session_id": "s", "message_id": "c", "version": 1,
                "mode": "standalone", "size_bytes": size, "expires_at": Date().addingTimeInterval(190).ISO8601Format(),
                "sha256": CanvasDocument.sha(Data(source.utf8)), "assets": [], "state": [String: Any](),
                "state_rev": 0, "delivered_rev": 0, "edit_id": "", "saved_at": NSNull(),
                "surface": [], "html": source
            ]
            let response = try JSONSerialization.data(withJSONObject: grant)
            let doc = try CanvasDocument(response, scope: .init(account: "one", session: "s"),
                message: "c", item: XCTUnwrap(card.versions?.last), loginExpiry: .distantFuture)
            let panel = CanvasPanel(doc, message: "c", version: 1, origin: "fixture")
            let page = try XCTUnwrap(find(WKWebView.self, in: panel.view))
            let loading = try XCTUnwrap(pageLoader(page))
            XCTAssertTrue(loading.isAnimating)
            panel.close()
            XCTAssertFalse(loading.isAnimating)
            if dark {
                var row = ChatMessage(id: "answer", user: false, content: "[网页](/api/v1/message-resources/c/versions/1)")
                row.status = "sent"
                row.resource_links = [card]
                app.conversations[0].messages = [row]
            }
            MockProtocol.respond = { request in
                if request.url?.path.hasSuffix("/canvas") == true {
                    XCTAssertEqual(request.url?.query, dark ? "reply_id=answer" : nil)
                    return (200, response)
                }
                return (200, Data(source.utf8))
            }
            let controls = MessageResourceControls()
            let previous = scene.windows.first { $0.isKeyWindow }
            let window = UIWindow(windowScene: scene)
            defer { controls.stop(); window.isHidden = true; previous?.makeKeyAndVisible() }
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.rootViewController = UIHostingController(rootView:
                ResourcePage(route: .init(sessionID: "s", card: card, item: try XCTUnwrap(card.versions?.last),
                                         owner: app.draftGeneration, kind: nil, replyID: dark ? "answer" : nil), controls: controls)
                .environmentObject(app).environmentObject(app.preferences))
            window.makeKeyAndVisible()
            for _ in 0..<100 {
                if let web = find(WKWebView.self, in: window), pageLoader(web)?.isAnimating == false,
                   (try? await web.evaluateJavaScript("document.querySelector('b')?.textContent") as? String) == "待机" { break }
                try await Task.sleep(for: .milliseconds(100))
            }
            let web = try XCTUnwrap(find(WKWebView.self, in: window))
            XCTAssertFalse(try XCTUnwrap(pageLoader(web)).isAnimating)
            XCTAssertFalse(web.configuration.websiteDataStore.isPersistent)
            func capture(_ name: String) async throws {
                try await Task.sleep(for: .milliseconds(400))
                let visible = try XCTUnwrap(scene.windows.first { $0.isKeyWindow })
                let image = UIGraphicsImageRenderer(bounds: visible.bounds).image { _ in
                    XCTAssertTrue(visible.drawHierarchy(in: visible.bounds, afterScreenUpdates: true))
                }
                let shot = XCTAttachment(image: image)
                shot.name = "standalone-\(dark)-\(name)"
                shot.lifetime = .keepAlways
                add(shot)
            }
            for (step, click, expected) in [("full",false,"待机|rgb(48, 74, 203)"),
                ("active",true,"运行中|rgb(8, 118, 90)"),("paused",true,"待机|rgb(48, 74, 203)")] {
                XCTAssertTrue(window.isKeyWindow)
                XCTAssertTrue(web.window === window)
                if click { _ = try await web.evaluateJavaScript("document.querySelector('button').click()") }
                let result = try await web.evaluateJavaScript("document.querySelector('b').textContent+'|'+getComputedStyle(document.querySelector('main')).backgroundColor")
                XCTAssertEqual(result as? String, expected)
                try await capture(step)
            }
            let safe = try await web.evaluateJavaScript("!window.webkit?.messageHandlers && !window.require && !window.open && !window.RTCPeerConnection")
            XCTAssertEqual(safe as? Bool, true)
            let blocked = try await web.callAsyncJavaScript("try { await fetch('https://example.invalid/');return false }catch{return true}", arguments: [:], in: nil, contentWorld: .page)
            XCTAssertEqual(blocked as? Bool, true)
            _ = try await web.evaluateJavaScript("location.href='https://example.invalid/'")
            try await Task.sleep(for: .milliseconds(300))
            XCTAssertEqual(web.url?.absoluteString, "about:blank")
            app.workspace.canvasAvailable = false
            XCTAssertNil(app.canvasHost)
            XCTAssertNil(controls.surface)
            for _ in 0..<50 where controls.preview == nil { try await Task.sleep(for: .milliseconds(50)) }
            try await capture("revoked")
            XCTAssertNil(web.window)
            controls.source = true
            guard case .source(let text) = controls.preview else { return XCTFail("missing source") }
            XCTAssertEqual(text, source)
            try await capture("source")
            XCTAssertNil(find(WKWebView.self, in: window))
        }
    }
}
