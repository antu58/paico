import XCTest
@testable import PaiCo

@MainActor
final class SessionTitleTests: XCTestCase {
    override func tearDown() {
        MockProtocol.respond = nil
        MockProtocol.hold = nil
        TitlePending.started = nil
        TitlePending.stopped = nil
        super.tearDown()
    }

    private func fixture(_ transport: URLSession = MockProtocol.session()) async throws -> (AppState, SessionTitleEdit) {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let gateway = try Gateway("https://fixture.invalid")
        try store.write(.init(token: "synthetic", email: "", expiresAt: .distantFuture, origin: gateway.origin))
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: gateway, store: store,
                             transport: transport, notificationTransport: MockProtocol.session(), storage: storage)
        await state.setSceneActive(false)
        state.session = try await state.auth.restore()
        state.workspace.account = .init(subject: "test", user_id: "test")
        state.workspace.bots = [.init(id: "bot", name: "Pai")]
        var row = Conversation(id: "b", botID: "bot", title: "Original", unread: 4)
        row.is_main = false
        row.topic_status = "active"
        row.messages = [.init(user: true, content: "History")]
        state.conversations = [.init(id: "a", botID: "bot", title: "Other"), row]
        state.workspace.sessions = state.conversations
        state.activeConversation = "a"
        state.restoreDraftsIfNeeded()
        state.setDraftText("Composer", sessionID: "a")
        state.editSessionTitle("b")
        return (state, try XCTUnwrap(state.titleEdit))
    }

    func testDraft() async throws {
        let (state, edit) = try await fixture()
        XCTAssertEqual(edit.draft, "Original")
        for invalid in [" Original ", " \n\t ", String(repeating: "👩🏽‍💻", count: 15) + "a"] {
            edit.input(invalid)
            XCTAssertFalse(edit.canSubmit)
        }
        edit.input("  " + String(repeating: "👩🏽‍💻", count: 15) + " ")
        XCTAssertEqual(edit.count, 60)
        XCTAssertTrue(edit.canSubmit)
        edit.input("e\u{301}\r\n2")
        XCTAssertEqual(edit.draft, "e\u{301} 2")
        XCTAssertEqual(edit.count, 4)
        MockProtocol.respond = { _ in (200, MockProtocol.json(["title": "Candidate"])) }
        edit.generate(state)
        await edit.generation?.value
        XCTAssertEqual(edit.draft, "Candidate")
        edit.input("Tweaked")
        edit.generate(state)
        await edit.generation?.value
        edit.undo()
        XCTAssertEqual(edit.draft, "Tweaked")
        XCTAssertEqual(state.conversations[1].title, "Original")
    }

    func testRequests() async throws {
        let (state, edit) = try await fixture()
        let original = state.conversations
        let generated = expectation(description: "Single POST")
        let saved = expectation(description: "Single PATCH")
        MockProtocol.respond = { request in
            let fields = try JSONDecoder().decode([String: String].self, from: body(request))
            if request.httpMethod == "POST" {
                XCTAssertEqual(request.url?.path, "/api/v1/sessions/b/title/generate")
                XCTAssertEqual(fields, [:])
                generated.fulfill()
                return (200, MockProtocol.json(["title": "Suggestion"]))
            }
            XCTAssertEqual(request.httpMethod, "PATCH")
            XCTAssertEqual(request.url?.path, "/api/v1/sessions/b/state")
            XCTAssertEqual(fields, ["title": "Edited"])
            saved.fulfill()
            return (200, MockProtocol.json(["id": "b", "bot_id": "bot", "title": "Edited"]))
        }
        edit.generate(state)
        edit.generate(state)
        XCTAssertFalse(edit.canSubmit)
        await edit.generation?.value
        XCTAssertEqual(edit.draft, "Suggestion")
        XCTAssertEqual(state.conversations, original)
        edit.input("  Edited\n")
        await edit.save(state)
        await edit.save(state)
        await fulfillment(of: [generated, saved], timeout: 2, enforceOrder: true)
        XCTAssertNil(state.titleEdit)
        var expected = original
        expected[1].title = "Edited"
        XCTAssertEqual(state.workspace.sessions, expected)
        XCTAssertEqual(state.conversations, expected)
        XCTAssertEqual(state.activeConversation, "a")
        XCTAssertEqual(state.draftText(for: "a"), "Composer")
    }

    func testCancel() async throws {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [TitlePending.self]
        let (state, edit) = try await fixture(URLSession(configuration: config))
        for action in ["cancel", "type", "close"] {
            let started = expectation(description: "started " + action)
            let stopped = expectation(description: "stopped " + action)
            TitlePending.started = started
            TitlePending.stopped = stopped
            edit.generate(state)
            let task = edit.generation
            await fulfillment(of: [started], timeout: 2)
            switch action {
            case "cancel": edit.cancel()
            case "type": edit.input("Mine")
            default: state.titleEdit = nil
            }
            await fulfillment(of: [stopped], timeout: 2)
            await task?.value
            XCTAssertEqual(edit.draft, action == "cancel" ? "Original" : "Mine")
            XCTAssertNil(edit.error)
        }
    }

    func testConflict() async throws {
        let (state, edit) = try await fixture()
        edit.input("Mine")
        let started = expectation(description: "PATCH")
        var reply: (() -> Void)?
        MockProtocol.hold = { _, deliver in reply = deliver; started.fulfill(); return true }
        MockProtocol.respond = { _ in (200, MockProtocol.json(["id": "b", "bot_id": "bot", "title": "Mine"])) }
        let save = Task { await edit.save(state) }
        await fulfillment(of: [started], timeout: 2)
        await edit.save(state)
        let event = try JSONDecoder().decode(WorkspaceEvent.self, from: MockProtocol.json([
            "event_id": "title", "type": "session.updated", "user_id": "test", "resource_type": "session",
            "resource_id": "b", "occurred_at": Conversation.now(), "payload": [:]
        ]))
        await state.receiveWorkspaceEvent(event)
        XCTAssertTrue(state.pendingSessions.contains("b"))
        var snapshot = state.workspace
        snapshot.sessions[1].title = "Other device"
        snapshot.sessionChanges = ["b"]
        try await state.applySnapshot(snapshot)
        reply?()
        await save.value
        XCTAssertTrue(state.titleEdit === edit)
        XCTAssertEqual(edit.draft, "Mine")
        XCTAssertEqual(edit.conflict(in: state), "Other device")
        MockProtocol.hold = nil
        await edit.save(state)
        XCTAssertEqual(state.conversations[1].title, "Other device")
        await edit.save(state, overriding: "Other device")
        XCTAssertEqual(state.conversations[1].title, "Mine")
    }

    func testErrors() async throws {
        let (state, edit) = try await fixture()
        edit.input("Mine")
        for (status, code) in [(422, "INSUFFICIENT_CONTEXT"), (401, "unauthorized"),
            (409, "PAI_HOST_OFFLINE"), (409, "HOST_AGENT_UNAVAILABLE"), (409, "HOST_MODEL_UNAVAILABLE"),
            (504, "HOST_TIMEOUT"), (502, "TITLE_GENERATION_FAILED"), (429, "rate_limit")] {
            let sent = expectation(description: code)
            MockProtocol.respond = { _ in
                sent.fulfill()
                return (status, MockProtocol.json(["code": code, "error": "internal"]))
            }
            edit.generate(state)
            await fulfillment(of: [sent], timeout: 2)
            await edit.generation?.value
            XCTAssertEqual(edit.draft, "Mine")
            let message = try XCTUnwrap(edit.error)
            XCTAssertFalse(message.contains("internal") || message.contains(code))
        }
        for (status, fields) in [(400, ["code": "INVALID_SESSION_TITLE", "error": "internal"]),
                                  (200, ["id": "a", "bot_id": "bot", "title": "Mine"]),
                                  (200, ["id": "b", "bot_id": "bot", "title": "Mine", "user_id": "foreign"]),
                                  (200, ["id": "b", "bot_id": "bot", "title": "Mine", "updated_at": "2019-01-01T00:00:00Z"])] {
            MockProtocol.respond = { _ in (status, MockProtocol.json(fields)) }
            await edit.save(state)
            XCTAssertNotNil(edit.error)
            XCTAssertTrue(state.titleEdit === edit)
            XCTAssertEqual(edit.draft, "Mine")
            XCTAssertEqual(state.conversations[1].title, "Original")
        }
        MockProtocol.respond = { _ in (403, MockProtocol.json(["code": "SESSION_ACCESS_DENIED", "error": "internal"])) }
        await edit.save(state)
        XCTAssertTrue(edit.denied)
        XCTAssertEqual(edit.draft, "Mine")
        MockProtocol.respond = { _ in XCTFail("Denied edit attempted another request"); return (403, Data()) }
        edit.input("More")
        XCTAssertFalse(edit.canSubmit)
        edit.generate(state)
        await edit.generation?.value
        await edit.save(state)
    }

    func testScope() async throws {
        let (state, edit) = try await fixture()
        let draft = try XCTUnwrap(state.newChat("bot"))
        XCTAssertNil(state.editableSession(draft))
        state.conversations[1].user_id = "other"
        XCTAssertNil(state.editableSession("b"))
        state.conversations[1].user_id = "test"
        state.conversations[1].deleting_at = "now"
        XCTAssertNil(state.editableSession("b"))
        state.conversations[1].deleting_at = nil
        edit.input("Mine")
        let started = expectation(description: "Request before switch")
        var reply: (() -> Void)?
        MockProtocol.hold = { _, deliver in reply = deliver; started.fulfill(); return true }
        MockProtocol.respond = { _ in (200, MockProtocol.json(["title": "Late"])) }
        edit.generate(state)
        let task = edit.generation
        await fulfillment(of: [started], timeout: 2)
        state.workspace.account?.subject = "other"
        reply?()
        await task?.value
        XCTAssertEqual(edit.draft, "Mine")
        XCTAssertNil(edit.current(in: state))
    }
}

private final class TitlePending: URLProtocol {
    static var started: XCTestExpectation?
    static var stopped: XCTestExpectation?
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        XCTAssertEqual(request.url?.path, "/api/v1/sessions/b/title/generate")
        Self.started?.fulfill()
    }
    override func stopLoading() { Self.stopped?.fulfill() }
}
