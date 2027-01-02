import SwiftUI
import simd
import XCTest
@testable import PaiCo

@MainActor final class TopicsTests: XCTestCase {
    private let bot = HostExample.bot
    private func row(_ id: String, archived: Bool = false) -> [String: Any] {
        var result: [String: Any] = ["id": id, "bot_id": bot, "user_id": "owner", "title": "整理手记",
                                     "status": id == "2" ? "running" : "idle", "is_main": id == "main",
                                     "unread_count": id == "3" ? 1 : 0]
        if id != "main" { result["topic_status"] = archived ? "archived" : "active" }
        return result
    }

    private func proposal(_ status: String) -> [String: String] {
        var fields = ["proposal_id": "p", "status": status, "title": "整理手记", "context_summary": "梳理访谈记录，整理待核实的问题。"]
        if status == "accepted" { fields["session_id"] = "5" }
        return fields
    }

    private func message(_ status: String) -> [String: Any] {
        ["id": "p", "role": "assistant", "session_id": "main", "content": "fallback", "topic_split": proposal(status)]
    }

    private func fixture(chat: Bool = false) async throws -> AppState {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let gateway = try Gateway(Gateway.local)
        try store.write(.init(token: "synthetic", email: "", expiresAt: .distantFuture, origin: gateway.origin))
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                             transport: MockProtocol.session(), notificationTransport: MockProtocol.session(), storage: storage)
        await state.setSceneActive(false)
        state.session = try await state.auth.restore()
        let hosts = try XCTUnwrap(state.hosts)
        hosts.reset(HostExample.account)
        _ = hosts.receive(.ready, from: HostExample.account)
        state.workspace = try await HostExample.install(chat ? HostExample.chat("phone") : HostExample.page(), on: hosts)
        state.loading = false
        var main = row("main")
        main["messages"] = [message("pending")]
        main["next_before_cursor"] = ""
        state.conversations = try JSONDecoder().decode([Conversation].self, from: MockProtocol.json([row("old"), main]))
        state.workspace.sessions = state.conversations
        state.activeConversation = "main"
        state.restoreDraftsIfNeeded()
        state.setDraftText("Unsent", sessionID: "main")
        return state
    }

    override func tearDown() {
        MockProtocol.respond = nil
        MockProtocol.hold = nil
        super.tearDown()
    }

    func testSplitFencesWindowAndLateDraft() async throws {
        let app = try await fixture()
        for status in ["accepted", "declined", "expired"] {
            let pending = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(message("pending")))
            var closed = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(message(status)))
            closed.activity_turn_id = "split"
            var main = try XCTUnwrap(app.chatConversation("main"))
            guard case .split = closed.topicCard(in: main) else { return XCTFail(status) }
            XCTAssertTrue(ChatHistory([closed]).persisted("split"))
            XCTAssertTrue([closed].persistedTurn("split"))
            XCTAssertFalse([closed].persistedTurn("next"))
            main.messages = []
            main.window = .init(history: ChatHistory([closed]), before: "", after: "next")
            app.conversations = [main]
            main.messages = [pending]
            main.window = .init(history: ChatHistory([pending]), before: "", after: "next")
            var snapshot = app.workspace
            snapshot.sessions = [main]
            snapshot.sessionChanges = ["main"]
            try await app.applySnapshot(snapshot)
            let result = try XCTUnwrap(app.chatConversation("main"))
            XCTAssertEqual(result.messages.first?.topic_split?.status, status)
            XCTAssertEqual(result.window?.history.messages.first?.topic_split?.status, status)
        }
    }

    func testTopicReceiptAfterSummary() async throws {
        let app = try await fixture()
        var target = row("5")
        app.conversations.append(try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(target)))
        let context = ["source_session_id": "main", "proposal_id": "p", "context_summary": "交付检查"]
        target["messages"] = [["id": "context", "session_id": "5", "role": "assistant", "content": "", "topic_context": context]]
        target["next_before_cursor"] = ""
        let receipt = MockProtocol.json(["topic_split": proposal("accepted"), "session_id": "5", "session": target])
        MockProtocol.respond = { _ in (200, receipt) }
        let selected = try await app.resolveSplit("p", sessionID: "main", title: "整理手记")
        XCTAssertEqual(selected, "5")
        XCTAssertEqual(app.chatConversation("5")?.messages.first?.topic_context?.context_summary, "交付检查")
    }

    @MainActor private final class HistoryClock: NSObject {
        var frame: (TimeInterval) -> Void = { _ in }
        @objc func tick(_ link: CADisplayLink) { frame(link.timestamp) }
        func start() -> CADisplayLink {
            let link = CADisplayLink(target: self, selector: #selector(tick(_:)))
            link.add(to: .main, forMode: .common)
            return link
        }
    }

    private func historyWindow(_ app: AppState, dark: Bool) throws -> UIWindow {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        app.preferences.language = .zh
        var tabs = SessionTabs()
        tabs.open(SessionTab(botID: bot, sessionID: "main"))
        app.navigationRequest = Destination(id: bot, conversation: "main")
        let root = Workbench(initialTabs: tabs).environmentObject(app.preferences)
            .environmentObject(app).environment(\.scenePhase, .active)
        window.rootViewController = UIHostingController(rootView: root)
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        window.makeKeyAndVisible()
        return window
    }

    private func transcript(_ view: UIView) -> UIScrollView? {
        if let list = view as? UIScrollView, list.contentSize.height > view.bounds.height * 2,
           list.bounds.width > 240, list.bounds.height > 240 { return list }
        for subview in view.subviews {
            if let match = transcript(subview) { return match }
        }
        return nil
    }

    private func screenshot(_ window: UIWindow, _ scene: String, checking list: UIScrollView? = nil) throws -> Data {
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            window.drawHierarchy(in: window.bounds, afterScreenUpdates: false)
        }
        let data = try XCTUnwrap(image.pngData())
        let snapshot = XCTAttachment(data: data, uniformTypeIdentifier: "public.png")
        snapshot.name = scene
        snapshot.lifetime = .keepAlways
        add(snapshot)
        if let list {
            // SwiftUI's bottom offset can be exact even when no history is painted.
            var rect = window.convert(list.bounds, from: list)
            rect.origin.y += 24
            rect.size.height *= 0.42
            let crop = try XCTUnwrap(image.cgImage?.cropping(to: rect.applying(.init(scaleX: image.scale, y: image.scale))))
            let sample = try XCTUnwrap(CGContext(data: nil, width: 240, height: 144, bitsPerComponent: 8,
                bytesPerRow: 240, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
            sample.draw(crop, in: CGRect(x: 0, y: 0, width: 240, height: 144))
            let pixels = Data(bytes: try XCTUnwrap(sample.data), count: 240 * 144)
            let dark = window.overrideUserInterfaceStyle == .dark
            XCTAssertGreaterThan(pixels.filter { dark ? $0 > 95 : $0 < 160 }.count, 20, scene)
        }
        return data
    }

    private func record(_ lines: [String], _ name: String) {
        let file = XCTAttachment(data: Data(lines.joined(separator: "\n").utf8), uniformTypeIdentifier: "public.comma-separated-values-text")
        file.name = name
        file.lifetime = .keepAlways
        add(file)
    }

    private nonisolated static func historyLine(_ i: Int, long: Bool = false) -> [String: Any] {
        let review = """
        ## 检查记录

        检查 **设备任务** 的回执和 `状态`，保留本轮变更的依据。请核对各端显示是否一致。

        - 检查设备与附件
        - 执行测试并收集记录
        - 核对最终结果

        ```swift
        let rows = records.sorted()
        for row in rows {
            print(row)
        }
        ```

        """
        let content = long || i % 8 == 0 ? String(repeating: review, count: long ? 8 : 3)
            : (i % 8 == 3 ? "- 检查设备\n- 执行测试\n- 核对结果" : "本次检查已完成。")
        return ["id": "h\(i)", "session_id": "main", "position": i, "role": i % 4 == 1 ? "user" : "assistant",
                "content": "第 \(i) 条\n\n" + content, "created_at": "2026-12-28T09:15:00Z", "status": "sent"]
    }

    private func streamDelta(_ seq: Int) throws -> WorkspaceEvent {
        let fields: [String: Any] = ["session_id": "main", "bot_id": bot, "turn_id": "split", "seq": seq, "delta": "进度\(seq) "]
        return try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": String(seq), "type": "chat.stream.delta", "user_id": "owner", "resource_type": "session",
            "resource_id": "main", "occurred_at": Conversation.now(), "payload": fields
        ]))
    }

    func testLongSplitLight() async throws { try await longSplit(dark: false) }
    func testLongSplitDark() async throws { try await longSplit(dark: true) }

    private func longSplit(dark: Bool) async throws {
        let app = try await fixture(chat: true)
        let member = try XCTUnwrap(app.workspace.bots.first)
        let text = "把刚才的设备任务和截图拆到新话题继续。"
        let name = dark ? "dark" : "light"
        var main = row("main")
        main["next_before_cursor"] = ""
        // Exercise both the last and the penultimate long answer.
        var history = (1...48).map { Self.historyLine($0, long: $0 % 6 == 0) }
        if dark {
            history[46] = Self.historyLine(47, long: true)
            history[47]["content"] = "设备任务正在执行。"
        }
        main["messages"] = history
        app.conversations = [try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(main))]
        app.workspace.sessions = app.conversations
        var worker = Worker(user_id: "owner", task_id: "t179", id: "job", bot_id: bot, task: "核对交付截图",
                            status: "running", node_id: "desk", engine: "codex", log_summary: "", session_id: "main")
        app.workspace.workers = [worker]
        app.setDraftText(text, sessionID: "main")
        let page = HostExample.mainTopics(user: "owner")
        MockProtocol.respond = { _ in (200, page) }
        let window = try historyWindow(app, dark: dark)
        defer { window.isHidden = true }
        try await Task.sleep(for: .milliseconds(1100))
        let scroll = try XCTUnwrap(transcript(window))
        let image = try screenshot(window, name + "-before", checking: scroll)
        let log = Data("设备执行记录\n检查通过".utf8)
        func file(_ id: String, bytes: Data, image: Bool) -> [String: Any] {
            ["id": id, "filename": image ? "会话截图.png" : "检查记录.txt", "size_bytes": bytes.count,
             "kind": image ? "image" : "file", "mime_type": image ? "image/png" : "text/plain",
             "content_url": "/api/v1/attachments/\(id)/content"]
        }
        let files = [file("screen", bytes: image, image: true), file("log", bytes: log, image: false)]
        let context = ["source_session_id": "main", "proposal_id": "p", "context_summary": "继续核对截图和设备任务记录。"]
        var target = row("5")
        target["next_before_cursor"] = ""
        target["messages"] = [["id": "context", "role": "assistant", "session_id": "5",
                               "content": "", "topic_context": context, "attachments": files]]
        target["runtime_activity"] = ["running": true, "active_turn": false, "running_workers": 1,
                                      "active_collaborations": 0, "pending_receipts": 0, "queued_messages": 0]
        let receipt = MockProtocol.json(["topic_split": proposal("accepted"), "session_id": "5", "session": target])
        let chatPath = "/api/v1/bots/\(bot)/chat"
        let decidePath = "/api/v1/sessions/main/topic-split"
        var summary = row("main")
        summary["status"] = "running"
        summary["active_turn_id"] = "split"
        let request = expectation(description: "chat")
        let deciding = expectation(description: "decision")
        var admit: (() -> Void)?, commit: (() -> Void)?
        MockProtocol.hold = { path, resume in
            if path == chatPath { admit = resume; request.fulfill(); return true }
            if path == decidePath { commit = resume; deciding.fulfill(); return true }
            return false
        }
        MockProtocol.respond = { req in
            switch req.url?.path {
            case chatPath:
                let payload = try XCTUnwrap(JSONSerialization.jsonObject(with: body(req)) as? [String: Any])
                XCTAssertEqual(payload["message"] as? String, text)
                let user: [String: Any] = ["id": "ask", "position": 49, "session_id": "main", "turn_id": "split",
                    "role": "user", "content": text, "status": "sending", "client_message_id": try XCTUnwrap(payload["client_message_id"])]
                return (202, MockProtocol.json(["session_id": "main", "message_id": "ask", "session": summary, "message": user]))
            case decidePath: return (200, receipt)
            case "/api/v1/attachments/screen/content": return (200, image)
            case "/api/v1/attachments/log/content": return (200, log)
            default: return (200, page)
            }
        }
        var stage = "outbox"
        var frames = ["phase,time,offset,content,viewport,gap"]
        var lostTail = 0, consecutive = 0
        let clock = HistoryClock()
        clock.frame = { time in
            let h = scroll.contentSize.height, y = scroll.contentOffset.y, view = scroll.bounds.height
            frames.append("\(stage),\(time),\(y),\(h),\(view),\(h - y - view)")
            consecutive = abs(h - y - view) > 3 ? consecutive + 1 : 0
            lostTail = max(lostTail, consecutive)
        }
        let link = clock.start()
        defer { link.invalidate(); record(frames, name + "-split-frames") }
        func capture(_ label: String) async throws {
            try await Task.sleep(for: .milliseconds(320))
            _ = try screenshot(window, name + "-" + label, checking: scroll)
            XCTAssertEqual(scroll.contentSize.height - scroll.contentOffset.y - scroll.bounds.height, 0, accuracy: 3, label)
        }
        let send = try XCTUnwrap(app.beginSend(bot: member, conversation: "main", message: text, dispatch: false, agent: nil))
        let task = Task { await app.deliver(send) }
        await fulfillment(of: [request], timeout: 4)
        try await capture(stage)
        stage = "waiting"
        admit?()
        let sent = await task.value
        XCTAssertTrue(sent)
        XCTAssertEqual(app.chatConversation("main")?.active_turn_id, "split")
        try await capture(stage)
        stage = "stream"
        XCTAssertTrue(try app.liveChatStreams.event(streamDelta(1)))
        try await capture(stage)
        stage = "proposal"
        var card = message("pending")
        card["position"] = 50
        card["activity_turn_id"] = "split"
        var snapshot = app.workspace
        var chat = try XCTUnwrap(app.chatConversation("main"))
        chat.messages[chat.messages.count - 1].status = "sent"
        chat.messages.append(try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(card)))
        chat.status = "idle"
        chat.active_turn_id = nil
        snapshot.sessions = [chat]
        snapshot.sessionChanges = ["main"]
        try await app.applySnapshot(snapshot)
        XCTAssertNil(app.liveChatStreams.entries["main"])
        try await capture(stage)
        stage = "confirm"
        let split = Task { try await app.resolveSplit("p", sessionID: "main", title: "整理手记") }
        await fulfillment(of: [deciding], timeout: 4)
        try await capture(stage)
        XCTAssertLessThanOrEqual(lostTail, 1, "Follow the tail in the same layout pass")
        stage = "accepted"
        commit?()
        let selected = try await split.value
        XCTAssertEqual(selected, "5")
        // The workers domain arrives separately from the split receipt.
        worker.session_id = selected
        app.workspace.workers = [worker]
        app.navigationRequest = Destination(id: bot, conversation: selected)
        try await Task.sleep(for: .milliseconds(950))
        let topic = try XCTUnwrap(app.chatConversation("5"))
        XCTAssertEqual(app.activeConversation, "5")
        XCTAssertEqual(topic.runtime_activity?.running_workers, 1)
        XCTAssertEqual(topic.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: []).count, 1)
        XCTAssertEqual(chat.backgroundWork(workspaceWorkers: app.workspace.workers, collaborations: []).count, 0)
        let attachments = try XCTUnwrap(topic.messages.first?.attachments)
        XCTAssertEqual(attachments.map(\.id), ["screen", "log"])
        for item in attachments {
            let actual = try await app.attachmentData(item)
            XCTAssertEqual(actual, item.isImage ? image : log)
        }
        _ = try screenshot(window, name + "-context")
        var relayed = topic
        let envelope: [String: Any] = ["source_session_id": "main", "source_bot_id": bot, "ask": false]
        let relay: [String: Any] = ["id": "relay", "session_id": "5", "role": "assistant", "content": "请查收交付材料。",
                                      "topic_message": envelope, "attachments": files]
        relayed.messages = [try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(relay))]
        app.conversations = [chat, relayed]
        try await Task.sleep(for: .milliseconds(550))
        _ = try screenshot(window, name + "-relay")
    }

    func testThousandMessageHistory() async throws {
        let app = try await fixture(chat: true)
        var main = row("main")
        main["messages"] = (971...1000).map { Self.historyLine($0) }
        main["next_before_cursor"] = "970"
        main["status"] = "running"
        main["active_turn_id"] = "split"
        app.conversations = [try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(main))]
        app.workspace.sessions = app.conversations
        app.setDraftText("", sessionID: "main")
        let page = HostExample.mainTopics(user: "owner")
        var pages = 0
        MockProtocol.respond = { req in
            guard req.url?.path == "/api/v1/sessions/main/messages" else { return (200, page) }
            let query = URLComponents(url: try XCTUnwrap(req.url), resolvingAgainstBaseURL: false)?.queryItems
            XCTAssertEqual(query?.first(where: { $0.name == "message_limit" })?.value, "48")
            let high = try XCTUnwrap(Int(query?.first(where: { $0.name == "before_cursor" })?.value ?? ""))
            let low = max(0, high - 48)
            pages += 1
            return (200, MockProtocol.json(["items": ((low + 1)...high).map { Self.historyLine($0) },
                                            "next_before_cursor": low == 0 ? "" : String(low)]))
        }
        func footprint() -> UInt64 {
            var info = task_vm_info_data_t()
            var count = mach_msg_type_number_t(MemoryLayout.size(ofValue: info) / MemoryLayout<integer_t>.size)
            let result = withUnsafeMutablePointer(to: &info) {
                $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                    task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
                }
            }
            XCTAssertEqual(result, KERN_SUCCESS)
            return info.phys_footprint
        }
        let window = try historyWindow(app, dark: false)
        defer { window.isHidden = true }
        try await Task.sleep(for: .milliseconds(1100))
        let list = try XCTUnwrap(transcript(window))
        XCTAssertEqual(app.chatConversation("main")?.messages.count, 30)
        let initial = footprint()
        for _ in 0..<21 {
            let cursor = try XCTUnwrap(app.chatConversation("main")?.olderCursor)
            try await app.loadHistory("main", before: cursor)
        }
        XCTAssertEqual(pages, 21)
        XCTAssertEqual(app.chatConversation("main")?.messages.count, 1000)
        XCTAssertEqual(app.chatConversation("main")?.olderCursor, "")
        let frames = try (1...361).map { try streamDelta($0) }
        XCTAssertTrue(try app.liveChatStreams.event(frames[0]))
        try await Task.sleep(for: .milliseconds(650))
        let loaded = footprint()
        var updates = 0, deltas = 0
        let signal = try XCTUnwrap(app.liveChatStreams.entries["main"]?.signal)
        let leaf = signal.objectWillChange.sink { deltas += 1 }
        let shell = app.objectWillChange.sink { updates += 1 }
        defer { leaf.cancel(); shell.cancel() }
        var rows = ["phase,time,offset,content,viewport,shell,delta"]
        func measure(_ phase: String, _ action: @escaping (Int) -> Void) async {
            var index = 0
            let ready = expectation(description: phase)
            let clock = HistoryClock()
            clock.frame = { time in
                guard index < 180 else { return }
                action(index)
                rows.append("\(phase),\(time),\(list.contentOffset.y),\(list.contentSize.height),\(list.bounds.height),\(updates),\(deltas)")
                index += 1
                if index == 180 { ready.fulfill() }
            }
            let link = clock.start()
            await fulfillment(of: [ready], timeout: 30)
            link.invalidate()
        }
        await measure("stream") { i in XCTAssertTrue(app.liveChatStreams.event(frames[i + 1])) }
        XCTAssertEqual(deltas, 180)
        XCTAssertEqual(updates, 0)
        try await Task.sleep(for: .milliseconds(450))
        let gap = list.contentSize.height - list.bounds.height - list.contentOffset.y
        XCTAssertEqual(gap, 0, accuracy: 3)
        _ = try screenshot(window, "thousand-tail", checking: list)
        app.searchMessageJump = .init(sessionID: "main", messageID: "h506")
        // Let the search highlight finish its own fade before isolating stream updates.
        try await Task.sleep(for: .milliseconds(2100))
        let anchor = list.contentOffset.y
        XCTAssertLessThan(anchor, list.contentSize.height * 0.85)
        let initialUpdates = updates
        await measure("reading") { i in XCTAssertTrue(app.liveChatStreams.event(frames[i + 181])) }
        XCTAssertEqual(deltas, 360)
        XCTAssertEqual(updates, initialUpdates)
        let drift = list.contentOffset.y - anchor
        XCTAssertEqual(drift, 0, accuracy: 2)
        _ = try screenshot(window, "thousand-reading", checking: list)
        await measure("scroll") { i in
            let distance = CGFloat(min(i, 179 - i)) * 22
            list.setContentOffset(CGPoint(x: 0, y: anchor - distance), animated: false)
        }
        rows.insert("footprintBytes,\(initial),\(loaded),\(footprint()),gap,\(gap),drift,\(drift)", at: 0)
        record(rows, "thousand-frames")
        _ = try screenshot(window, "thousand-scrolled", checking: list)
    }

    func testChatPillReadingPosition() async throws {
        let app = try await fixture(chat: true)
        var main = row("main")
        main["messages"] = (1...48).map { Self.historyLine($0) }
        main["next_before_cursor"] = ""
        app.conversations = [try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(main))]
        app.workspace.sessions = app.conversations
        let worker = Worker(id: "job", bot_id: bot, task: "检查", status: "running",
                            node_id: "desk", engine: "codex", log_summary: "", session_id: "main")
        app.workspace.workers = [worker]
        let page = HostExample.mainTopics(user: "owner")
        MockProtocol.respond = { _ in (200, page) }
        let window = try historyWindow(app, dark: false)
        defer { window.isHidden = true }
        try await Task.sleep(for: .milliseconds(1100))
        let list = try XCTUnwrap(transcript(window))
        for atBottom in [true, false] {
            if !atBottom {
                app.searchMessageJump = .init(sessionID: "main", messageID: "h20")
                try await Task.sleep(for: .milliseconds(2100))
                XCTAssertNil(app.searchMessageJump)
                XCTAssertGreaterThan(list.contentOffset.y, 0)
                XCTAssertLessThan(list.contentOffset.y + list.bounds.height, list.contentSize.height)
            }
            let origin = list.convert(.zero, to: window).y
            let inset = list.adjustedContentInset.top
            for running in [false, true, false, true] {
                app.workspace.workers = running ? [worker] : []
                try await Task.sleep(for: .milliseconds(350))
                XCTAssertEqual(!app.chatWork(for: app.chatConversation("main")).isEmpty, running)
                XCTAssertEqual(list.adjustedContentInset.top, inset, accuracy: 1)
                if atBottom {
                    let end = list.contentSize.height + list.adjustedContentInset.bottom
                    XCTAssertEqual(end - list.bounds.maxY, 0, accuracy: 2)
                } else {
                    XCTAssertEqual(list.convert(.zero, to: window).y, origin, accuracy: 1)
                }
            }
        }
    }

    func testChatHeaderFitting() {
        let standard = ChatHeaderLayout(compact: false, top: 54)
        XCTAssertEqual(standard.height, 54)
        XCTAssertEqual(standard.size, 46)
        XCTAssertEqual(standard.lift, 4)
        XCTAssertEqual(standard.height - standard.pillOverlap + 14 - (standard.height / 2 - standard.lift), 39)
        XCTAssertEqual(ChatHeaderLayout(compact: false, top: 46).size, 44)
        XCTAssertEqual(ChatHeaderLayout(compact: false, top: 20).size, 42)
        XCTAssertEqual(ChatHeaderLayout(compact: false, top: nil).size, 46)
        let landscape = ChatHeaderLayout(compact: true, top: 0)
        XCTAssertEqual(landscape.size, 32)
        XCTAssertEqual(landscape.lift, 0)
        XCTAssertEqual(landscape.pillOverlap, 0)
        for layout in [standard, landscape, ChatHeaderLayout(compact: false, top: nil, footnote: 46)] {
            XCTAssertGreaterThanOrEqual(layout.readingGap + layout.pillOverlap, layout.pillHeight)
        }
    }

    func testChatThumbnailHitArea() {
        let outline = ChatThumbnailStyle(radius: 10).outline
        // Two adjacent 96 pt crops, the second from a wide landscape image.
        func hits(_ x: CGFloat, _ y: CGFloat) -> [CGFloat] {
            [350, 452].filter { outline.contains(CGPoint(x: x - $0, y: y - 344)) }
        }
        XCTAssertEqual(hits(398, 392), [350])
        XCTAssertEqual(hits(445, 392), [350])
        XCTAssertEqual(hits(449, 392), [])
        XCTAssertEqual(hits(453, 392), [452])
        XCTAssertEqual(hits(500, 392), [452])
        XCTAssertEqual(hits(565, 392), [])
        XCTAssertEqual(hits(453, 345), [])
        XCTAssertEqual(hits(398, 343), [])
    }

    func testChatEdgeTransientGeometry() {
        // SwiftUI measures a provisional, offscreen header before placing it.
        for (bottom, center) in [(-296.0, -314.0), (-268, -286), (2, -16), (80, 0)] {
            for compact in [true, false] {
                let edge = ChatEdgeMetrics(headerBottom: bottom, pillCenter: center, compact: compact)
                let t = edge.transition / edge.extent
                XCTAssertTrue(t.isFinite)
                XCTAssertGreaterThan(t * 0.92, 0.14, "The second tint stop must follow the opaque cap")
                XCTAssertLessThan(t, 1)
                XCTAssertLessThan(t * 0.65, t, "The inner blur mask must fade down, not up")
                XCTAssertLessThan(edge.outerFadeStart, edge.extent)
                XCTAssertLessThanOrEqual(edge.extent, edge.outerFadeEnd)
                XCTAssertLessThanOrEqual(edge.outerFadeEnd, edge.extent + ChatHeaderLayout.clearance)
            }
        }
    }

    func testChatEdgeGeometry() {
        // Keep one backdrop pass intact through the pill, including its sides.
        for (bottom, center, compact): (CGFloat, CGFloat, Bool) in [(142, 124, false), (112, 94, false), (64, 46, true)] {
            let edge = ChatEdgeMetrics(headerBottom: bottom, pillCenter: center, compact: compact)
            XCTAssertEqual(edge.outerFadeStart, center + 6)
            XCTAssertEqual(edge.outerFadeEnd, bottom + ChatHeaderLayout.clearance)
            XCTAssertEqual(edge.outerFadeEnd - edge.outerFadeStart, 16)
            XCTAssertLessThan(edge.outerFadeStart, edge.extent)
            XCTAssertLessThanOrEqual(edge.extent, bottom)
        }
        let busy = ChatEdgeMetrics(headerBottom: 162, pillCenter: 120, compact: false)
        XCTAssertEqual(busy.transition, 126, accuracy: 0.01)
        XCTAssertLessThanOrEqual(busy.extent, 162)
        XCTAssertEqual(ChatEdgeMetrics(headerBottom: 139, pillCenter: nil, compact: false).extent, 136)
        XCTAssertEqual(ChatEdgeMetrics(headerBottom: 72, pillCenter: nil, compact: true).extent, 64)
        let split = ChatEdgeMetrics(headerBottom: 104, pillCenter: 62, compact: false)
        XCTAssertEqual(split.transition, 68)
        XCTAssertLessThanOrEqual(split.extent, 104)
        let layout = ChatHeaderLayout(compact: false, top: nil)
        let bottom = layout.height + layout.readingGap
        let center = layout.height - layout.pillOverlap + layout.pillHeight / 2
        for anchor in [nil, center] {
            let edge = ChatEdgeMetrics(headerBottom: bottom, pillCenter: anchor, compact: false)
            XCTAssertLessThanOrEqual(edge.extent, bottom)
            if anchor != nil { XCTAssertEqual(edge.transition, center + 6) }
            else { XCTAssertEqual(edge.outerFadeEnd, edge.extent) }
        }
    }

    func testJellyGroove() {
        let times: [Float] = [0.146, 0.318, 0.485, 0.649, 0.827, 0.995, 1.156, 1.325]
        for bar in 0...1 {
            for (i, time) in times.enumerated() {
                let g = JellyBeat(time + Float(bar) * 1.776, amount: 1)
                let left = (i + bar).isMultiple(of: 2)
                XCTAssertEqual(g.hand(left).pressure, 1, accuracy: 0.001)
                XCTAssertEqual(g.hand(!left).pressure, 0)
                XCTAssertEqual(g.hand(!left).high, [0, 4, 7].contains(i) ? 1 : 0.75, accuracy: 0.001)
                XCTAssertEqual(g.hand(left).fall, 1, accuracy: 0.001)
                XCTAssertEqual(g.show, 1)
            }
        }
        XCTAssertGreaterThan(JellyBeat(0.212, amount: 1).swing, 0.24)
        XCTAssertLessThan(JellyBeat(0.549, amount: 1).swing, -0.18)
        XCTAssertGreaterThan(JellyBeat(0.886, amount: 1).swing, 0.14)
        XCTAssertEqual(JellyBeat(1.53, amount: 1).check, 1)
        XCTAssertEqual(JellyBeat(1.68, amount: 1).nod, 1)
        XCTAssertEqual(JellyBeat(0.146, amount: 0.5).hand(true).pressure, 0)
        XCTAssertEqual(JellyThought(1.77, amount: 1).taps, 1)
        XCTAssertEqual(JellyThought(2.01, amount: 1).taps, 0)
        XCTAssertEqual(JellyThought(2.29, amount: 1).taps, 1)
        XCTAssertEqual(JellyThought(2.5, amount: 1).blink, 1)
    }

    func testHeaderMotion() async throws {
        let state = try await fixture()
        var ella = Bot(id: bot, name: "Ella", kind: .secretary, avatar: "mascot:ella")
        XCTAssertEqual(ella.animation(for: .work), .init(action: .work, rgb: 0x6068DE, ornament: 0))
        ella.avatar = "jelly:1:6068DE:1:-3300:-1600:other"
        XCTAssertNil(ella.animation(for: .work))
        ella.avatar = "mascot:panda"
        XCTAssertEqual(ella.animation(for: .work), .init(action: .work, rgb: 0x388DE4, ornament: 1))
        ella.avatar = "mascot:ella"
        ella.kind = .member
        XCTAssertNil(ella.animation(for: .work))

        var topic = Conversation(id: "other", botID: bot, title: "Work")
        topic.active_turn_id = "turn"
        topic.user_id = "someone-else"
        state.conversations.append(topic)
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.workspace.workers = [.init(id: "foreign", bot_id: bot, task: "", status: "running",
                                         node_id: "n", engine: "", log_summary: "", session_id: topic.id)]
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.workspace.workers = []
        state.workspace.collaborations = [.init(id: "foreign", kind: "request", from_bot_id: bot, to_bot_id: "peer",
                                               origin_session_id: topic.id, target_session_id: "peer-chat", title: "", status: "running")]
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.conversations[state.conversations.count - 1].user_id = "owner"
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        state.workspace.collaborations = []
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        XCTAssertEqual(state.headerMotion(for: "other"), .idle)
        let worker = Worker(id: "w", bot_id: bot, task: "", status: "running", node_id: "n", engine: "", log_summary: "", session_id: "main")
        state.workspace.workers = [worker]
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.workspace.workers[0].status = "waiting_user"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.conversations.removeLast()
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.conversations[0].runtime_activity = RuntimeActivity(running: true, active_turn: false, running_workers: 1, active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        XCTAssertEqual(state.headerMotion(for: bot), .device, "Waiting in Main must not consume a different topic’s running count")
        state.conversations[0].runtime_activity?.running_workers = 0
        state.conversations[0].runtime_activity?.active_collaborations = 1
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        state.conversations[0].runtime_activity?.active_collaborations = 0
        state.conversations[0].runtime_activity?.pending_receipts = 1
        XCTAssertEqual(state.headerMotion(for: bot), .idle)

        state.workspace.schedules = [.init(id: "daily", user_id: "owner", creator_bot_name: "", executor_bot_id: bot,
                                           executor_bot_name: "", schedule_kind: "once", content: "", running_at: "now")]
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        state.workspace.schedules.removeAll()
        var step = ChatMessage(user: false, content: "查找中")
        step.activity_turn_id = "tools"
        state.conversations[0].active_turn_id = "tools"
        state.conversations[0].messages = [step]
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        var sent = ChatMessage(user: false, content: "")
        sent.task_card = .init(id: "device", kind: "request", created_at: "now", created_seq: 1, from_kind: "pai",
                               to_kind: "device", status: "running", description: "", need_callback: true)
        sent.activity_turn_id = "tools"
        state.conversations[0].messages.append(sent)
        XCTAssertEqual(state.headerMotion(for: bot), .device)
        state.conversations[0].messages[0].tool_steps = [.init(id: "live", label: "查询", label_en: "Lookup", status: .running)]
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        state.conversations[0].messages[0].tool_steps = nil
        state.conversations[0].active_turn_id = "receipt"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.conversations[0].turn_revision = 7
        state.conversations[0].history_pending = true
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.conversations[0].history_pending = nil
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        var ask = ChatMessage(user: true, content: "你好")
        ask.turn_id = "receipt"
        state.conversations[0].messages.append(ask)
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)

        for action in [HeaderMotion.idle, .ponder, .work] {
            var clock = JellyClock(action)
            XCTAssertGreaterThan(clock.pose.swim, 2)
            clock.tick(0.72)
            XCTAssertEqual(clock.pose.swim, 0)
            clock.update(action, still: false)
            XCTAssertEqual(clock.pose.swim, 0)
            XCTAssertEqual(clock.schedule, action == .idle ? .idle : .display)
        }
    }

    func testLegacyPortraitIdentity() {
        let digest = String(repeating: "a", count: 64)
        var member = Bot(avatar: "mascot:design", avatar_filename: "product-\(digest).png")
        XCTAssertEqual(member.softAvatarID, "mascot:design")
        XCTAssertEqual(member.animation(for: .work), .init(action: .work, rgb: 0xFA795E, ornament: 0))
        member.avatar = nil
        XCTAssertEqual(member.softAvatarID, "mascot:product")
        XCTAssertEqual(member.animation(for: .work), .init(action: .work, rgb: 0xF5B537, ornament: 0))
        member.avatar_filename = "H1-\(digest).webp"
        XCTAssertEqual(member.softAvatarID, "mascot:cat")
        XCTAssertEqual(member.animation(for: .work), .init(action: .work, rgb: 0xF3892E, ornament: 1))
        member.avatar_filename = "../design-\(digest).png"
        XCTAssertEqual(member.softAvatarID, "mascot:cloudlet")
        XCTAssertNil(member.animation(for: .work))
        member.avatar = "mascot:H1"
        XCTAssertEqual(member.animation(for: .work), .init(action: .work, rgb: 0xF3892E, ornament: 1))
        XCTAssertNotNil(member.animation(for: .ponder))
        XCTAssertNotNil(member.animation(for: .idle))
    }

    func testCustomHeaderMotion() async throws {
        let state = try await fixture()
        let url = try XCTUnwrap(Bundle(for: TopicsTests.self).url(forResource: "default-photos", withExtension: "json"))
        let photos = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: url))
        let photo = try XCTUnwrap(photos["mascot:panda"])
        var member = Bot(id: bot, name: "Panda", avatar: photo)
        XCTAssertNotNil(member.animation(for: .idle))
        XCTAssertNotNil(member.animation(for: .ponder))
        XCTAssertEqual(member.animation(for: .work), .init(action: .work, rgb: 0x388DE4, ornament: 1))
        let mesh = try JellyMesh()
        for action in [HeaderMotion.idle, .ponder, .work] {
            var clock = JellyClock(action)
            clock.tick(1)
            for ornament in 0...8 {
                let rig = JellyRig(clock.pose, arms: mesh.arms, ornament: ornament)
                XCTAssertEqual(mesh.accessories[ornament].isEmpty, ornament == 0)
                XCTAssertEqual(rig.beat.show, action == .work ? 1 : 0)
                let still = JellyClock(action, still: true)
                XCTAssertEqual(still.schedule, .stop)
                XCTAssertEqual(JellyRig(still.pose, arms: mesh.arms, ornament: ornament).beat.show, 0)
            }
        }
        member.avatar = photo.replacingOccurrences(of: ":-3300:-1600:", with: ":1250:-2100:")
        let posed = try XCTUnwrap(member.animation(for: .device))
        XCTAssertEqual(posed.camera, [1250,-2100])
        XCTAssertEqual(posed.rgb, 0x388DE4)
        XCTAssertEqual(posed.ornament, 1)
        member.avatar = photos[SoftAvatarCatalog.ellaID]
        XCTAssertNil(member.animation(for: .work))
        member.avatar = "jelly:1:388DE4:1:0:0:bad"
        XCTAssertNil(member.animation(for: .work))
        let waiting = Worker(id: "wait", bot_id: bot, task: "", status: "waiting_user", node_id: "n",
                             engine: "", log_summary: "", session_id: "old")
        state.workspace.workers = [waiting]
        state.conversations[0].runtime_activity = .init(running: true, active_turn: false, running_workers: 1,
                                                       active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.conversations[0].runtime_activity?.running_workers = 2
        XCTAssertEqual(state.headerMotion(for: bot), .device)
        state.conversations[0].runtime_activity?.running_workers = 1
        state.conversations[1].active_turn_id = "thinking"
        var first = waiting
        first.id = "one"; first.status = "running"; first.session_id = "main"
        var second = first
        second.id = "two"; second.session_id = "before-hydration"
        second.user_id = "other-owner"
        state.workspace.workers.append(second)
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.workspace.workers.removeLast()
        second.user_id = "owner"
        state.conversations[1].deleting_at = "2026-12-25T03:00:00Z"
        state.workspace.workers.append(first)
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
        state.conversations[1].deleting_at = nil
        state.workspace.workers.append(second)
        state.workspace.workers[1].status = "canceled"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.activeConversation = "old"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.workspace.workers[2].status = "succeeded"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.conversations[1].active_turn_id = nil
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
    }

    func testJellyRig() throws {
        let mesh = try JellyMesh()
        XCTAssertEqual(mesh.arms.filter(\.front).count, 2)
        XCTAssertEqual(mesh.arms.filter(\.near).count, 1)
        XCTAssertEqual(mesh.arms.count, 4)
        XCTAssertEqual(MemoryLayout<JellyMesh.Vertex>.stride, 48)
        var timeline = JellyClock(.ponder)
        timeline.tick(1.76)
        let thought = JellyRig(timeline.pose, arms: mesh.arms, ornament: 0)
        for (i, arm) in mesh.arms.enumerated() {
            let tip = JellyRig.arms + i*16 + 15, rest = SIMD4(arm.bind(1), 1)
            let shift = simd_length(rest * thought.bones[tip] - rest * thought.bones[0])
            if arm.near { XCTAssertGreaterThan(shift, 0.65) } else { XCTAssertLessThan(shift, 0.2) }
        }
        timeline.update(.work, still: false)
        for i in 0...300 {
            if i == 100 { timeline.drag([140, -80]) }
            if i == 190 { timeline.drag(nil) }
            if i == 225 { timeline.update(.idle, still: false) }
            if i == 238 { timeline.update(.ponder, still: false) }
            let rig = JellyRig(timeline.pose, arms: mesh.arms, ornament: 7)
            let bell = rig.bones[JellyRig.bell]
            for axis in 0..<3 { XCTAssertEqual(simd_length(bell[axis].xyz), 1, accuracy: 0.0001) }
            for j in 0..<4 { XCTAssertEqual(rig.bones[JellyRig.arms+j*16], bell) }
            XCTAssertEqual(timeline.pose.swim, 0)
            if rig.beat.show == 1 {
                for (j, arm) in mesh.arms.enumerated() where arm.front {
                    let hand = rig.beat.hand(arm.near)
                    guard hand.fall == 1 else { continue }
                    let key = rig.bones[arm.near ? JellyRig.leftKey : JellyRig.rightKey]
                    let cap = SIMD4(arm.bind(1), 1) * rig.bones[JellyRig.arms+j*16+15]
                    let surface = SIMD4(arm.side*JellyRig.pitchX, 0, 0.036 + JellyArm.cap, 1) * key
                    XCTAssertLessThan(simd_length(cap-surface), 0.0001)
                }
            }
            timeline.tick(1/120)
        }
        XCTAssertLessThan(simd_length(timeline.pose.drag), 0.001)
    }

    func testChatPortraitFraming() throws {
        let mesh = try JellyMesh()
        let bell = mesh.vertices.filter { $0.normal.w == Float(JellyRig.bell) }.map { SIMD4($0.point.xyz, 1) }
        func width(_ pose: JellyPose, camera: SIMD2<Int> = JellyCamera.standard, ornament: Int = 1) throws -> CGFloat {
            let rig = JellyRig(pose, arms: mesh.arms, ornament: ornament, camera: camera)
            let x = bell.map { ($0 * rig.bones[JellyRig.bell]).x }
            return try CGFloat(XCTUnwrap(x.max()) - XCTUnwrap(x.min()))
        }

        var idle = JellyClock(.idle)
        idle.tick(3)
        let baseline = try width(idle.pose)
        for (action, time) in [(HeaderMotion.idle, Float(63.4)), (.ponder, 2.44), (.work, 0.836), (.device, 1)] {
            var clock = JellyClock(action)
            clock.tick(time)
            // Rigid turns change the silhouette slightly; the keyboard is not part of the bell.
            XCTAssertEqual(try width(clock.pose), baseline, accuracy: baseline * 0.02)
        }

        // The photo editor expands its 2.472917-unit frame to fit front-facing headphones.
        let cases: [(SIMD2<Int>, Int, CGFloat)] = [
            (JellyCamera.standard, 1, 2.472917), ([0, 0], 1, 2.5575), ([0, 0], 8, 2.472917)
        ]
        for (camera, ornament, photoSpan) in cases {
            let motion = PortraitMotion(action: .work, rgb: 0x388DE4, ornament: ornament, camera: camera)
            let still = JellyClock(.work, still: true)
            let projected = try width(still.pose, camera: camera, ornament: ornament)
            for size: CGFloat in [50, 32, 46] {
                let photoWidth = size * projected * mesh.photoFraming.scale(for: motion) / photoSpan
                XCTAssertEqual(photoWidth, size * projected / 2.1, accuracy: 0.001)
                XCTAssertEqual(JellyCamera.photoOffset(size), -size * 0.084 / 2.1, accuracy: 0.001)
            }
        }
    }

    func testPortraitLayerOrder() throws {
        let mesh = try JellyMesh()
        XCTAssertEqual(mesh.body.count, 3*(14112 + 7424 + 10560))
        XCTAssertEqual(mesh.keyboard.lowerBound, mesh.accessories[8].upperBound)
        XCTAssertFalse(mesh.keyboard.isEmpty)
        for index in 1...8 {
            let accessory = mesh.accessories[index]
            XCTAssertTrue(mesh.indices[accessory].allSatisfy { mesh.vertices[Int($0)].normal.w == Float(JellyRig.ornament) })
            XCTAssertTrue(mesh.vertices.contains { $0.normal.w == 0 && $0.occlusion[index-1] > 0 })
        }
        XCTAssertTrue(mesh.vertices.contains { $0.normal.w == Float(JellyRig.nearEye) && $0.color.x > 200 })
        XCTAssertTrue(mesh.vertices.contains { $0.normal.w == Float(JellyRig.farEye) && $0.color.x > 200 })
    }

    func testDeviceHeaderPriority() async throws {
        let state = try await fixture()
        var job = Worker(id: "device", bot_id: bot, task: "", status: "running",
                         node_id: "n", engine: "", log_summary: "", session_id: "old")
        state.workspace.workers = [job]
        let device = state.headerMotion(for: bot)
        var clock = JellyClock(device)
        clock.tick(1)
        XCTAssertEqual(clock.schedule, .stop)
        clock.tick(62.4)
        XCTAssertEqual(clock.pose.doze, 0)
        XCTAssertEqual(clock.schedule, .stop)
        XCTAssertEqual(device, .device)
        XCTAssertEqual(ChatPanelTab.opening(for: state.chatWork(for: state.conversations[0])), .activity)
        state.conversations[1].active_turn_id = "waiting"
        XCTAssertEqual(state.headerMotion(for: bot), .ponder)
        state.conversations[0].runtime_activity = .init(running: true, active_turn: false, running_workers: 1,
                                                       active_collaborations: 1, pending_receipts: 0, queued_messages: 0)
        XCTAssertEqual(state.headerMotion(for: bot), .work)
        state.conversations[0].runtime_activity = nil
        state.conversations[1].active_turn_id = nil
        state.workspace.workers[0].status = "queued"
        XCTAssertEqual(state.headerMotion(for: bot), .device)
        state.workspace.workers[0].status = "succeeded"
        let idle = state.headerMotion(for: bot)
        XCTAssertEqual(idle, .idle)
        clock.update(idle, still: false)
        clock.tick(59.9)
        XCTAssertEqual(clock.schedule, .idle)
        clock.tick(3.5)
        XCTAssertEqual(clock.pose.doze, 1)
        job.user_id = "other-owner"
        state.workspace.workers = [job]
        XCTAssertEqual(state.headerMotion(for: bot), .idle)
    }

    func testDevicePortraitRest() throws {
        let mesh = try JellyMesh()
        var clock = JellyClock(.work)
        clock.tick(1)
        clock.update(.device, still: false)
        clock.tick(0.8)
        XCTAssertEqual(clock.schedule, .stop)
        XCTAssertEqual(clock.pose.work, 0)
        XCTAssertEqual(clock.pose.blink, 0)
        let photo = JellyRig(clock.pose, arms: mesh.arms, ornament: 1, camera: [0, 0])
        XCTAssertEqual(photo.beat.show, 0)
        // A front-on photo maps native X right and Z up, with all parts at rest.
        let right = JellyCamera.axes.columns.0 * photo.bones[0]
        let up = JellyCamera.axes.columns.2 * photo.bones[0]
        XCTAssertLessThan(simd_length(right - [1,0,0]), 0.0001)
        XCTAssertLessThan(simd_length(up - [0,1,0]), 0.0001)
        for i in 1..<JellyRig.deck {
            XCTAssertLessThan(simd_length(SIMD4<Float>(1,1,1,1) * (photo.bones[i] - photo.bones[0])), 0.0001)
        }
        clock.drag([80, 0])
        clock.tick(0.1)
        XCTAssertGreaterThan(clock.pose.drag.x, 0)
        clock.drag(nil)
        clock.tick(1)
        XCTAssertEqual(clock.schedule, .stop)
        XCTAssertEqual(clock.pose.drag, .zero)
        clock.poke()
        XCTAssertEqual(clock.schedule, .display)
        clock.tick(1)
        XCTAssertEqual(clock.schedule, .stop)
        clock.update(.device, still: true)
        XCTAssertEqual(clock.schedule, .stop)
        clock.update(.device, still: false)
        XCTAssertEqual(clock.schedule, .stop)
        clock.update(.idle, still: false)
        clock.tick(59.9)
        XCTAssertEqual(clock.schedule, .idle)
        XCTAssertEqual(clock.pose.doze, 0)
        clock.tick(3.5)
        guard case .sleep = clock.schedule else { return XCTFail("Only true idle can nap") }
        clock.update(.device, still: false)
        clock.tick(0.8)
        XCTAssertEqual(clock.pose.doze, 0)
        XCTAssertEqual(clock.schedule, .stop)
    }

    func testReducedMotionPhoto() throws {
        let mesh = try JellyMesh()
        let camera = SIMD2<Int>(2700, -2100)
        var clock = JellyClock(.work)
        clock.tick(1)
        for action in [HeaderMotion.work, .ponder, .device, .idle] {
            clock.update(action, still: true)
            clock.tick(65)
            XCTAssertEqual(clock.action, action)
            XCTAssertEqual(clock.schedule, .stop)
            XCTAssertEqual(clock.pose.photo, 1)
            XCTAssertEqual(clock.pose.work, 0)
            XCTAssertEqual(clock.pose.ponder, 0)
            XCTAssertEqual(clock.pose.doze, 0)
            let rig = JellyRig(clock.pose, arms: mesh.arms, ornament: 7, camera: camera)
            XCTAssertEqual(rig.beat.show, 0)
            let point = SIMD4<Float>(0.3, 0.6, 0.2, 1)
            let original = (JellyCamera.photo(camera, amount: 1) * point).xyz
            let error = rig.bones.prefix(JellyRig.deck).map { simd_length(point * $0 - original) }
            XCTAssertLessThan(try XCTUnwrap(error.max()), 0.0001, action.rawValue)
            clock.update(action, still: false)
            XCTAssertEqual(clock.pose.swim, 0)
            XCTAssertEqual(clock.pose.ponder, action == .ponder ? 1 : 0)
            XCTAssertEqual(clock.pose.work, action == .work ? 1 : 0)
            XCTAssertEqual(clock.schedule, action == .device ? .stop : action == .idle ? .idle : .display)
        }
    }

    func testHeaderMotionNap() throws {
        var nap = JellyClock(.idle)
        nap.tick(1)
        XCTAssertEqual(nap.schedule, .idle)
        nap.tick(62.4)
        guard case let .sleep(delay) = nap.schedule else { return XCTFail("Expected a held nap") }
        XCTAssertEqual(delay, 1.87, accuracy: 0.001)
        XCTAssertEqual(nap.pose.doze, 1)
        var interrupted = nap
        interrupted.update(.work, still: false)
        XCTAssertEqual(interrupted.pose.doze, 1)
        XCTAssertEqual(interrupted.schedule, .display)
        interrupted.tick(0.52)
        XCTAssertEqual(interrupted.pose.doze, 0)
        XCTAssertEqual(interrupted.pose.work, 1, accuracy: 0.001)
        nap.tick(delay + 0.2)
        XCTAssertEqual(nap.pose.wake, 1, accuracy: 0.001)
        nap.tick(3)
        XCTAssertEqual(nap.schedule, .stop)
        nap.poke()
        XCTAssertEqual(nap.schedule, .display)
        nap.tick(0.12)
        XCTAssertGreaterThan(nap.pose.poke, 0)
        nap.update(.work, still: true)
        XCTAssertEqual(nap.schedule, .stop)
        XCTAssertEqual(nap.action, .work)
        XCTAssertEqual(nap.pose.work, 0)
        XCTAssertEqual(nap.pose.photo, 1)
        XCTAssertEqual(nap.pose.swim, 0)
        nap.update(.work, still: false)
        XCTAssertEqual(nap.pose.work, 1)
        XCTAssertEqual(nap.pose.swim, 0)
    }

    func testClosedTopicSummary() async throws {
        let state = try await fixture()
        var topic = try XCTUnwrap(state.chatConversation("old"))
        topic.closed_at = "2025-01-01T00:00:00Z"
        XCTAssertTrue(topic.archived)
        XCTAssertFalse(try XCTUnwrap(state.mainSession(bot)).archived)
    }

    func testTabHistory() async throws {
        let state = try await fixture()
        let main = SessionTab(botID: bot, sessionID: "main")
        let rows = (0...4).map { SessionTab(botID: bot, sessionID: String($0)) }
        var tabs = SessionTabs()
        tabs.open(main)
        tabs.seed(main: main, recent: nil)
        XCTAssertEqual(tabs.entries, [main])
        tabs.open(rows[4])
        var early = tabs
        early.close(rows[4])
        early.seed(main: main, recent: Array(rows.suffix(4)))
        XCTAssertFalse(early.entries.contains(rows[4]))
        tabs.seed(main: main, recent: Array(rows.prefix(4)))
        XCTAssertEqual(tabs.entries, [main] + rows)
        tabs.open(main)
        tabs.open(rows[1])
        tabs.open(rows[3])
        state.setDraftText("Keep", sessionID: "old")
        tabs.open(SessionTab(botID: bot, sessionID: "old"))
        tabs.close(rows[0])
        XCTAssertEqual(tabs.active?.sessionID, "old")
        tabs.close(try XCTUnwrap(tabs.active))
        XCTAssertEqual(tabs.active, rows[3])
        XCTAssertEqual(state.draftText(for: "old"), "Keep")
        tabs.close(rows[3])
        XCTAssertEqual(tabs.active, rows[1])
        tabs.close(main)
        XCTAssertEqual(tabs.entries, [main, rows[1], rows[2], rows[4]])
        tabs.open(SessionTab(botID: "other", sessionID: "other-main"))
        tabs.open(main)
        XCTAssertEqual(tabs.entries, [main, rows[1], rows[2], rows[4]])
        for row in rows { tabs.close(row) }
        tabs.seed(main: main, recent: Array(rows.suffix(4)))
        XCTAssertEqual(tabs.entries, [main])
        tabs.open(rows[4])
        XCTAssertEqual(tabs.entries, [main, rows[4]])
        tabs.close(rows[4])
        XCTAssertEqual(tabs.active, main)
        tabs.retain([])
        XCTAssertTrue(tabs.entries.isEmpty)
        tabs.open(main)
        tabs.seed(main: main, recent: [rows[0]])
        XCTAssertEqual(tabs.entries, [main, rows[0]])
    }

    func testMainAndTopics() async throws {
        let state = try await fixture()
        XCTAssertEqual(state.initialChat(for: bot), "main")
        XCTAssertNil(state.editableSession("main"))
        XCTAssertFalse(state.collapseConversation("main", confirmed: true))
        state.conversations[1].is_main = nil
        XCTAssertNil(state.initialChat(for: bot))
        XCTAssertTrue(state.newChatDrafts.isEmpty)
        for count in [0, 1, 4, 5] {
            let data = MockProtocol.json(["main_session": row("main"), "items": (0..<min(count, 4)).map { row(String($0)) }, "has_more": count > 4])
            MockProtocol.respond = { req in
                XCTAssertEqual(req.url?.path, "/api/v1/bots/" + self.bot + "/topics")
                XCTAssertEqual(req.url?.query, "status=active&limit=4&offset=0")
                return (200, data)
            }
            let page = try await state.fetchTopics(bot)
            XCTAssertEqual(page.has_more, count > 4)
            XCTAssertEqual(state.recentTopics(bot).map(\.id), (0..<min(count, 4)).map(String.init))
            XCTAssertEqual(state.initialChat(for: bot), "main")
        }
        XCTAssertTrue(state.chatConversation("3")?.unread == true)
        XCTAssertEqual(state.chatConversation("2")?.status, "running")
        let fifth = MockProtocol.json(["main_session": row("main"), "items": [row("4")], "has_more": false])
        MockProtocol.respond = { req in
            XCTAssertTrue(req.url?.query?.hasSuffix("offset=4") == true)
            return (200, fifth)
        }
        let tail = try await state.fetchTopics(bot, offset: 4)
        XCTAssertEqual(tail.items.map(\.id), ["4"])
        XCTAssertEqual(state.recentTopics(bot).map(\.id), ["0", "1", "2", "3"])
        XCTAssertEqual(state.draftText(for: "main"), "Unsent")
    }

    func testSessionCleanupIsBoundToPreviewAndCurrentAccount() async throws {
        let state = try await fixture()
        let main = try XCTUnwrap(state.chatConversation("main"))
        await state.requestSessionCleanup(main, deleting: true)
        XCTAssertNil(state.sessionCleanup)
        var deletes = 0
        MockProtocol.respond = { req in
            XCTAssertEqual(req.url?.path, "/api/v1/sessions/main/history")
            if req.httpMethod == "GET" {
                return (200, MockProtocol.json(["version": "before"]))
            }
            XCTAssertEqual(req.httpMethod, "DELETE")
            XCTAssertEqual(req.url?.query, "version=before")
            deletes += 1
            return (409, MockProtocol.json(["code": "SESSION_CACHE_BUSY"]))
        }
        await state.requestSessionCleanup(main)
        let request = try XCTUnwrap(state.sessionCleanup)
        XCTAssertEqual(request.version, "before")
        XCTAssertTrue(state.cleanupMessage(request).contains(state.preferences.text("所有设备", "every device")))
        XCTAssertTrue(state.cleanupMessage(request).contains(state.preferences.text("长期记忆", "long-term memory")))
        await state.confirmSessionCleanup(request)
        XCTAssertEqual(deletes, 1)
        guard case .http(409, "SESSION_CACHE_BUSY") = state.error as? SkiffError else {
            return XCTFail("A running session must remain available")
        }
        XCTAssertEqual(state.draftText(for: "main"), "Unsent")
        state.draftGeneration = UUID()
        await state.confirmSessionCleanup(request)
        XCTAssertEqual(deletes, 1)
    }

    func testClearHistoryDropsOnlyItsWindowPositions() async throws {
        let state = try await fixture()
        state.setDraftText("Keep", sessionID: "old")
        let first = TabletChatWindow(), second = TabletChatWindow()
        func read(_ window: TabletChatWindow, _ id: String, _ row: String) -> ChatBottomScroll {
            let scroll = ChatBottomScroll()
            state.topics.attachReader(scroll, in: window, session: id)
            scroll.open(id, followLatest: false)
            scroll.readingAnchor = row
            window.resize()
            return scroll
        }
        let stale = read(first, "main", "p")
        _ = read(first, "old", "other")
        _ = try state.media.clear(state.conversations)
        let cached = ChatBottomScroll()
        let scope = state.topics.readingScope("main")
        state.topics.attachReader(cached, in: first, session: "main")
        XCTAssertEqual(cached.position?.row, "p")
        XCTAssertEqual(state.draftText(for: "main"), "Unsent")
        first.resize()
        let active = read(second, "main", "p")
        second.attach(active, session: "main")
        state.forgetHistory("main")
        XCTAssertFalse(scope.valid)
        XCTAssertNil(cached.position)
        XCTAssertNil(active.position)
        XCTAssertFalse(active.readingHistory)
        XCTAssertTrue(state.draftText(for: "main").isEmpty)
        XCTAssertEqual(state.draftText(for: "old"), "Keep")
        first.save(stale, session: "main")
        for window in [first, second, first] {
            let fresh = ChatBottomScroll()
            state.topics.attachReader(fresh, in: window, session: "main")
            fresh.open("main", followLatest: true)
            XCTAssertFalse(fresh.readingHistory)
            XCTAssertNil(fresh.position)
            var followed = false
            fresh.appeared("main", restore: { _, _ in XCTFail("Restored cleared row") }, scroll: { followed = true })
            XCTAssertTrue(followed)
            window.resize()
        }
        // A later gesture in the new history must survive a retained page's disappearance.
        let latest = read(first, "main", "new")
        first.save(stale, session: "main")
        let revisit = ChatBottomScroll()
        state.topics.attachReader(revisit, in: first, session: "main")
        XCTAssertEqual(revisit.position?.row, "new")
        XCTAssertEqual(latest.position?.row, "new")
        let other = ChatBottomScroll()
        state.topics.attachReader(other, in: first, session: "old")
        XCTAssertEqual(other.position?.row, "other")
    }

    func testHistoryClearAfterMissedEventsAndLateReceipt() async throws {
        let state = try await fixture()
        let reader = ChatBottomScroll()
        state.topics.attachReader(reader, in: nil, session: "main")
        reader.open("main", followLatest: false)
        reader.readingAnchor = "p"
        var row = try XCTUnwrap(state.chatConversation("main"))
        var message = try XCTUnwrap(row.messages.first)
        message.position = 4
        row.revision = 4
        row.messages = [message]
        row.window = .init(history: ChatHistory([message]), before: "old", after: nil)
        let i = try XCTUnwrap(state.conversations.firstIndex { $0.id == "main" })
        state.conversations[i] = row
        let ref = MediaRef("main", "one")
        _ = try await state.media.load(ref, html: true) { Data("<p>old</p>".utf8) }
        var delta = self.row("main")
        delta["revision"] = 12
        delta["history_cleared_through"] = 11
        delta["changed_message_ids"] = ["new"]
        delta["messages"] = [["id": "new", "position": 12, "role": "user", "content": "hello"]]
        var fresh = try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(delta))
        fresh.applyMessageChanges(to: row)
        var snap = state.syncBase
        snap.sessions[i] = fresh
        snap.sessionChanges = ["main"]
        try await state.applySnapshot(snap)
        state.mergeAdmission(.init(session_id: "main", session: row, message: message), sessionID: "main", observedTurn: nil)
        XCTAssertEqual(state.chatConversation("main")?.messages.map(\.id), ["new"])
        XCTAssertNil(state.chatConversation("main")?.window)
        XCTAssertNil(reader.position)
        XCTAssertFalse(reader.readingHistory)
        XCTAssertTrue(state.draftText(for: "main").isEmpty)
        XCTAssertEqual(state.media.bytes, 0)
        XCTAssertNotNil(state.chatConversation("old"))
    }

    func testAttachmentRequiresMatchingRange() async throws {
        let state = try await fixture()
        let file = Attachment(id: "report", filename: "report.pdf", mime_type: "application/pdf", size_bytes: 99,
                              kind: "file", content_url: "/api/v1/attachments/report/content")
        defer { MockProtocol.responseHeaders = [:] }
        for (code, span, valid) in [(206,"bytes 4-7/99",true), (200,"bytes 4-7/99",false), (206,"bytes 0-3/99",false)] {
            MockProtocol.responseHeaders = ["Accept-Ranges": "bytes", "Content-Range": span, "Content-Length": "4"]
            MockProtocol.respond = { req in
                XCTAssertEqual(req.value(forHTTPHeaderField: "Range"), "bytes=4-7")
                XCTAssertEqual(req.value(forHTTPHeaderField: "Cache-Control"), "no-store")
                return (code, Data("abcd".utf8))
            }
            do {
                let data = try await state.repository.attachmentBytes(file, range: 4..<8)
                XCTAssertTrue(valid)
                XCTAssertEqual(data, Data("abcd".utf8))
            } catch { XCTAssertFalse(valid) }
        }
    }

    func testTopicPageRestoresMissingOwnerBeforeArchive() async throws {
        let state = try await fixture()
        state.conversations[0].user_id = nil
        let page = MockProtocol.json(["main_session": row("main"), "items": [row("old")], "has_more": false])
        MockProtocol.respond = { _ in (200, page) }
        _ = try await state.fetchTopics(bot)
        XCTAssertEqual(state.chatConversation("old")?.user_id, "owner")
    }

    func testCreateAndArchive() async throws {
        let state = try await fixture()
        let max = String(repeating: "👩🏽‍💻", count: 15)
        for title in [" \n", max + "1"] {
            do { _ = try await state.createTopic(bot, title: title); XCTFail() } catch {}
        }
        var topic = row("new")
        topic["title"] = max
        MockProtocol.respond = { req in
            XCTAssertEqual(req.httpMethod, "POST")
            XCTAssertEqual(try JSONDecoder().decode([String: String].self, from: body(req)), ["title": max])
            return (201, MockProtocol.json(topic))
        }
        let id = try await state.createTopic(bot, title: " " + max + " ")
        XCTAssertEqual(id, "new")
        state.setDraftText("Keep me", sessionID: id)
        for archived in [true, false] {
            topic["topic_status"] = archived ? "archived" : "active"
            MockProtocol.respond = { req in
                XCTAssertEqual(req.httpMethod, "PATCH")
                XCTAssertEqual(req.url?.path, "/api/v1/sessions/new/topic")
                XCTAssertEqual(try JSONDecoder().decode([String: String].self, from: body(req)), ["status": archived ? "archived" : "active"])
                return (200, MockProtocol.json(topic))
            }
            try await state.setArchived(try XCTUnwrap(state.chatConversation(id)), archived)
            XCTAssertEqual(BotChat.showsComposer(for: state.chatConversation(id)), !archived)
            XCTAssertEqual(state.draftText(for: id), "Keep me")
        }
    }

    func testAcceptAfterUpdateAndStaleReceipt() async throws {
        for path in ["updated", "account", "left", "window", "archived"] {
            let state = try await fixture()
            let started = expectation(description: "single request")
            var resume: (() -> Void)?
            let accepted = proposal("accepted")
            let receipt = MockProtocol.json(["topic_split": accepted, "session_id": "5", "session": row("5")])
            MockProtocol.hold = { _, deliver in resume = deliver; started.fulfill(); return true }
            MockProtocol.respond = { req in
                XCTAssertEqual(req.url?.path, "/api/v1/sessions/main/topic-split")
                XCTAssertEqual(try JSONDecoder().decode([String: String].self, from: body(req)),
                               ["proposal_id": "p", "decision": "accept", "title": "整理手记"])
                return (200, receipt)
            }
            let submit = Task { try await state.resolveSplit("p", sessionID: "main", title: " 整理手记 ") }
            await fulfillment(of: [started], timeout: 2)
            let duplicate = try? await state.resolveSplit("p", sessionID: "main", title: nil)
            XCTAssertNil(duplicate)
            switch path {
            case "account": state.clearNewChats()
            case "left": state.activeConversation = "old"; state.activeConversation = "main"
            case "window": state.conversationOwner = UUID()
            case "archived":
                state.conversations.append(try JSONDecoder().decode(Conversation.self, from: MockProtocol.json(row("5", archived: true))))
            default:
                let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
                    "event_id": "1", "type": "message.created", "user_id": "owner", "resource_type": "message",
                    "resource_id": "p", "occurred_at": Conversation.now(), "payload": ["operation": "update", "session_id": "main"]
                ]))
                await state.receiveWorkspaceEvent(event)
                XCTAssertTrue(state.pendingSessions.contains("main"))
                var snapshot = state.workspace
                snapshot.sessions[1].messages = [try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(message("accepted")))]
                snapshot.sessionChanges = ["main"]
                try await state.applySnapshot(snapshot)
                await state.handleNotificationSignal(.ready, session: try XCTUnwrap(state.session))
                snapshot.sessions[1].messages = [try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(message("pending")))]
                try await state.applySnapshot(snapshot)
                XCTAssertEqual(state.chatConversation("main")?.messages.first?.topic_split?.status, "accepted")
                XCTAssertEqual(state.activeConversation, "main")
                XCTAssertNil(state.navigationRequest)
            }
            resume?()
            let target = try? await submit.value
            XCTAssertEqual(target, path == "updated" ? "5" : nil)
            if path == "archived" { XCTAssertEqual(state.chatConversation("5")?.archived, true) }
            if path == "updated" {
                XCTAssertEqual(state.chatConversation("main")?.messages.count, 1)
                XCTAssertEqual(state.draftText(for: "main"), "Unsent")
                XCTAssertEqual(state.chatConversation("5")?.botID, bot)
            }
            MockProtocol.hold = nil
        }
    }

    func testDeclineConflictAndMalformedReceipts() async throws {
        for scenario in ["decline", "conflict", "wrong-bot", "wrong-id", "201", "timeout"] {
            let state = try await fixture()
            let decline = scenario == "decline"
            var target = row("5")
            if scenario == "wrong-bot" { target["bot_id"] = "foreign" }
            if scenario == "wrong-id" { target["id"] = "other" }
            let ack = MockProtocol.json(["topic_split": proposal("accepted"), "session_id": "5", "session": target])
            let read = MockProtocol.json(["items": [message("accepted")]])
            let declined = MockProtocol.json(["topic_split": proposal("declined")])
            var posts = 0
            MockProtocol.respond = { req in
                if req.httpMethod == "GET" {
                    XCTAssertEqual(req.url?.path, "/api/v1/sessions/main/messages")
                    return (200, read)
                }
                posts += 1
                if decline {
                    XCTAssertEqual(try JSONDecoder().decode([String: String].self, from: body(req)), ["decision": "decline", "proposal_id": "p"])
                    return (200, declined)
                }
                if scenario == "conflict" { return (409, MockProtocol.json(["code": "TOPIC_SPLIT_RESOLVED"])) }
                if scenario == "timeout" { throw URLError(.timedOut) }
                return (scenario == "201" ? 201 : 200, ack)
            }
            let result = try? await state.resolveSplit("p", sessionID: "main", title: decline ? nil : "整理手记")
            XCTAssertEqual(posts, 1)
            XCTAssertNil(result)
            XCTAssertNil(state.chatConversation("5"))
            XCTAssertEqual(state.activeConversation, "main")
            if decline || scenario == "conflict" || scenario == "timeout" {
                XCTAssertEqual(state.chatConversation("main")?.messages.first?.topic_split?.status, decline ? "declined" : "accepted")
            }
        }
    }

    func testArchiveFromAnotherDeviceAndReadOnlyStatus() async throws {
        let state = try await fixture()
        let main = row("main")
        let first = row("1")
        let archived = row("1", archived: true)
        MockProtocol.respond = { _ in (200, MockProtocol.json(["main_session": main, "items": [first], "has_more": false])) }
        _ = try await state.fetchTopics(bot)
        state.activeConversation = "1"
        state.setDraftText("Unsent topic", sessionID: "1")
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "s", "type": "session.updated", "user_id": "owner", "resource_type": "session",
            "resource_id": "1", "occurred_at": Conversation.now(), "payload": ["operation": "update", "bot_id": bot]
        ]))
        await state.receiveWorkspaceEvent(event)
        MockProtocol.respond = { req in
            let list: Any = req.url?.query?.contains("status=archived") == true ? [archived] : NSNull()
            return (200, MockProtocol.json(["main_session": main, "items": list, "has_more": false]))
        }
        await state.refreshOpenTopic(bot, id: "1")
        XCTAssertTrue(state.recentTopics(bot).isEmpty)
        XCTAssertEqual(state.activeConversation, "1")
        XCTAssertFalse(BotChat.showsComposer(for: state.chatConversation("1")))
        XCTAssertNil(state.editableSession("1"))
        XCTAssertEqual(state.draftText(for: "1"), "Unsent topic")
    }

    func testMalformedCards() throws {
        for key in ["topic_split", "topic_context", "topic_message"] {
            let item = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json([
                "id": "bad", "role": "assistant", "content": "fallback", key: ["title": 42]
            ]))
            XCTAssertNil(item.topicCard(in: Conversation(id: "main", botID: bot)))
            XCTAssertEqual(item.transcriptText, "fallback")
        }
    }
}

extension TopicsTests {
    func testAppearance() async throws {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let state = try await fixture()
        let p = state.preferences
        let member = try XCTUnwrap(state.workspace.bots.first)
        if !UIApplication.shared.connectedScenes.contains(where: { $0.activationState == .foregroundActive }) {
            let active = expectation(forNotification: UIScene.didActivateNotification, object: nil)
            await fulfillment(of: [active], timeout: 15)
        }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        func capture<V: View>(_ view: V, name: String, large: Bool = false) async throws {
            window.overrideUserInterfaceStyle = p.chinese != large ? .light : .dark
            window.rootViewController = UIHostingController(rootView: view.environmentObject(p).environmentObject(state)
                .environment(\.locale, p.locale).environment(\.scenePhase, .active)
                .environment(\.dynamicTypeSize, large ? .accessibility1 : .large))
            window.makeKeyAndVisible()
            if pad { window.frame = CGRect(x: 0, y: 0, width: large ? 840 : 1210, height: 834) }
            try await Task.sleep(for: .milliseconds(650))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
            }
            let shot = XCTAttachment(image: image)
            shot.name = "topics-\(pad ? "pad" : "phone")-\(p.language.rawValue)-\(name)"
            shot.lifetime = .keepAlways
            add(shot)
        }
        for language in [Language.zh, .en] {
            p.language = language
            let names = p.chinese ? ["整理手记", "展厅走访", "整理手记", "下次访谈提纲", "采访提纲"] :
                ["Interview notes", "Field visits", "Interview notes", "Follow-up questions", "Outline"]
            let rows = names.enumerated().map { i, title in
                row(String(i)).merging(["title": title, "last_message_preview": "fallback"]) { _, value in value }
            }
            let main = row("main")
            MockProtocol.respond = { req in
                guard req.url?.path.hasSuffix("/topics") == true else { return (200, MockProtocol.json(["items": []])) }
                let limit = req.url?.query?.contains("limit=4&") == true ? 4 : 5
                return (200, MockProtocol.json(["main_session": main, "items": Array(rows.prefix(limit)), "has_more": limit == 4]))
            }
            _ = try await state.fetchTopics(bot)
            try await capture(NavigationStack { MemberConnectorEditor(botID: bot, kind: .webhook, source: nil) }, name: "webhook")
            var original = ChatMessage(user: true, content: p.text("手记怎么整理？", "How should I organize the notes?"))
            original.source = .init(kind: "forward", channel: "feishu")
            let reply = ChatMessage(user: false, content: p.text("可以先按受访人分类。", "Group them by interviewee first."))
            var pending = message("pending")
            if !p.chinese {
                var split = proposal("pending")
                split["title"] = "Interview notes"
                split["context_summary"] = "Organize the interviews and list questions to verify."
                pending["topic_split"] = split
            }
            state.conversations[1].messages = [original, reply, try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(pending))]
            var tabs = SessionTabs()
            tabs.open(SessionTab(botID: bot, sessionID: "main"))
            if pad {
                try await capture(Workbench(initialTabs: tabs, initialMemberInspector: true), name: "main")
            } else {
                try await capture(Workbench(), name: "list")
                try await capture(NavigationStack { BotChat(bot: member, requestedSession: "main") }, name: "main")
            }
            try await capture(ChatPanel(tab: .sessions, bot: member.id, session: state.chatConversation("main"), choose: { _ in }, navigate: { _ in }), name: "topics")
            if pad {
                try await capture(Workbench(initialTabs: tabs), name: "large", large: true)
            } else {
                try await capture(NavigationStack { BotChat(bot: member, requestedSession: "main") }, name: "large", large: true)
            }
            if p.chinese {
                for status in ["accepted", "declined"] {
                    state.conversations[1].messages = [original, reply, try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json(message(status)))]
                    try await capture(NavigationStack { BotChat(bot: member, requestedSession: "main") }, name: status)
                }
            }
            let context = ["source_session_id": "main", "proposal_id": "p", "context_summary": p.text("整理访谈记录。", "Organize the interviews.")]
            let first = try JSONDecoder().decode(ChatMessage.self, from: MockProtocol.json([
                "id": "first", "role": "assistant", "content": "fallback", "topic_context": context
            ]))
            let index = try XCTUnwrap(state.conversations.firstIndex { $0.id == "0" })
            var directed = ChatMessage(user: false, content: "fallback")
            directed.topic_message = TopicMessage(source_session_id: "main", source_bot_id: bot, ask: false,
                                                  conclusion: p.text("已核对三份记录。", "Three records verified."))
            state.conversations[index].messages = [first, directed]
            state.conversations[index].topic_status = p.chinese ? "active" : "archived"
            if !p.chinese {
                let afterArchive = MockProtocol.json(["main_session": main, "items": Array(rows.dropFirst()), "has_more": false])
                MockProtocol.respond = { _ in (200, afterArchive) }
                _ = try await state.fetchTopics(bot)
                XCTAssertEqual(state.recentTopics(bot).map(\.id), ["1", "2", "3", "4"])
            }
            if !p.chinese {
                state.conversations[index].messages.append(reply)
                XCTAssertFalse(BotChat.showsComposer(for: state.conversations[index]))
            }
            state.conversations[index].next_before_cursor = ""
            tabs.open(SessionTab(botID: bot, sessionID: "0"))
            if pad { try await capture(Workbench(initialTabs: tabs), name: "context") }
            else { try await capture(NavigationStack { BotChat(bot: member, requestedSession: "0") }, name: "context") }
        }
    }
}

final class SessionCacheTests: XCTestCase {
    @MainActor func testStoredMediaLRUReopenAndRevoke() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        defer { try? FileManager.default.removeItem(at: root) }
        var store = MediaStore(directory: root, limit: 16)
        var row = Conversation(id: "s", botID: "b")
        row.revision = 8
        store.bind(account: "first", rows: [row], sources: ["pc","second"])
        let a = MediaRef("s","a",source:"second"), b = MediaRef("s","b"), c = MediaRef("s","c",source:"pc")
        var calls = 0
        func fetch() async -> Data { calls += 1; return Data("<p>a</p>".utf8) }
        for ref in [a,b,a,c] { _ = try await store.load(ref, html: true, read: fetch) }
        XCTAssertEqual(calls, 3)
        XCTAssertFalse(store.contains(b))
        XCTAssertEqual(store.bytes, 16)
        store = MediaStore(directory: root, limit: 16)
        store.bind(account: "first", rows: [row], sources: ["second"])
        XCTAssertTrue(store.contains(a))
        XCTAssertFalse(store.contains(c))
        XCTAssertEqual(try store.clear([row]), 8)
        store = MediaStore(directory: root, limit: 16)
        store.bind(account: "first", rows: [row], sources: ["second"])
        var picture = ChatMessage(user: false, content: "image")
        picture.position = 8
        XCTAssertTrue(store.manual(a, message: picture))
        picture.position = 9
        XCTAssertFalse(store.manual(a, message: picture))
        _ = try await store.load(a, html: true, read: fetch)
        store.bind(account: "second", rows: [row], sources: ["second"])
        XCTAssertEqual(store.bytes, 0)
        XCTAssertFalse(store.contains(a))
        _ = try await store.load(a) { Data("%PDF-this".utf8) }
        _ = try await store.load(b, html: true) { Data(repeating: 65, count: 17) }
        XCTAssertEqual(store.bytes, 0)
        do {
            _ = try await store.load(a, html: true) {
                _ = try store.clear([row])
                return Data("old".utf8)
            }
            XCTFail("A late response repopulated the cache")
        } catch is CancellationError {}
        XCTAssertEqual(store.bytes, 0)
        do {
            _ = try await store.load(a, html: true) {
                store.bind(account: "second", rows: [row], sources: [])
                return Data("stale".utf8)
            }
            XCTFail("A response crossed revocation")
        } catch is CancellationError {}
        do {
            _ = try await store.load(a, html: true, read: fetch)
            XCTFail("Revoked source was read")
        } catch is CancellationError {}
        _ = try await store.load(b, html: true, read: fetch)
        store.reset()
        XCTAssertEqual(store.bytes, 0)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("ChatMedia").path))
    }

    func testClearedFilesDoNotRequireAnAddressOrStartACanvas() throws {
        let messages = try JSONDecoder().decode([ChatMessage].self, from: Data(#"""
        [{"id":"m","role":"user","content":"正文保留","attachments":[
          {"id":"p","filename":"照片.png","kind":"image","mime_type":"image/png","size_bytes":32,"cleared":true},
          {"id":"d","filename":"说明.pdf","kind":"file","mime_type":"application/pdf","size_bytes":64,"cleared":true}]},
         {"id":"web","role":"assistant","content":"预览","status":"sent","resource_card":{
          "schema":1,"id":"web","rev":2,"title":"预览","kind":"artifact","status":"cleared",
          "versions":[{"name":"活动页.html","mime_type":"text/html","size_bytes":99,"version":1,
          "canvas":{"schema":1,"kind":"html","mode":"standalone","complete":true,"assets":[]}}]}},
         {"id":"f","role":"assistant","content":"脚本","status":"sent","resource_card":{
          "schema":1,"id":"f","rev":2,"title":"脚本","kind":"files","items":[
          {"node_id":"pc","device_name":"电脑","id":"1","status":"cleared","name":"临时.py","mime_type":"text/plain","size_bytes":24},
          {"node_id":"pc","device_name":"电脑","id":"2","name":"项目.py","mime_type":"text/plain","size_bytes":24}]}}]
        """#.utf8))
        XCTAssertEqual(messages[0].content, "正文保留")
        XCTAssertEqual(messages[0].attachments?.map(\.filename), ["照片.png", "说明.pdf"])
        XCTAssertEqual(messages[1].resource?.versions?.last?.name, "活动页.html")
        XCTAssertNil(messages[1].canvasCandidate)
        let old = try JSONDecoder().decode(ChatMessage.self, from: Data(#"""
            {"id":"web","role":"assistant","content":"预览","status":"sent","resource_card":{
             "schema":1,"id":"web","rev":2,"title":"预览","kind":"artifact",
             "versions":[{"name":"活动页.html","mime_type":"text/html","size_bytes":99,"version":1}]}}
            """#.utf8))
        XCTAssertEqual([messages[1]].mergingResources(from: [old]).first?.resource?.status, .cleared)
        XCTAssertEqual([old].mergingResources(from: [messages[1]]).first?.resource?.status, .cleared)
        XCTAssertEqual(messages[2].resource?.visibleItems.map(\.name), ["项目.py"])
    }
}
