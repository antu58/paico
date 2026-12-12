import Foundation
import XCTest
@testable import NetworkBasePush

actor MockTransport: PushHTTPTransport {
    private var responses: [Result<PushHTTPResponse, Error>]
    private(set) var requests: [URLRequest] = []

    init(responses: [Result<PushHTTPResponse, Error>]) {
        self.responses = responses
    }

    func send(_ request: URLRequest) async throws -> PushHTTPResponse {
        requests.append(request)
        let next = responses.isEmpty
            ? .success(PushHTTPResponse(statusCode: 200, data: Data("{\"ok\":true}".utf8)))
            : responses.removeFirst()
        return try next.get()
    }
}

final class NetworkBasePushTests: XCTestCase {
    func testAPNsTokenHexEncoding() throws {
        let data = Data([0x00, 0x0a, 0xde, 0xad, 0xbe, 0xef, 0xff])
        XCTAssertEqual(try APNsTokenEncoder.encodeHex(data), "000adeadbeefff")
        XCTAssertThrowsError(try APNsTokenEncoder.encodeHex(Data()))
    }

    func testRegisterDeduplicatesAndRebindsOnAccountSwitch() async throws {
        let transport = MockTransport(responses: [
            .success(PushHTTPResponse(statusCode: 200, data: Data("{\"device\":{}}".utf8))),
            .success(PushHTTPResponse(statusCode: 200, data: Data("{\"device\":{}}".utf8))),
            .success(PushHTTPResponse(statusCode: 200, data: Data("{\"unregistered\":1}".utf8)))
        ])
        let store = InMemoryPushTokenStore()
        let config = PushConfiguration(
            baseURL: URL(string: "https://api.network-base.test/push")!,
            appId: "skiff",
            deviceId: "iphone-16-pro",
            platform: .ios,
            sandbox: true,
            appVersion: "1.2.0",
            locale: "zh_CN",
            baseRetryDelayNanoseconds: 1_000_000,
            authTokenProvider: { "jwt-access-token" }
        )
        let client = PushClient(configuration: config, transport: transport, tokenStore: store)
        let tokenData = Data([0xaa, 0xbb, 0xcc, 0xdd])

        // First upload succeeds.
        let uploaded1 = try await client.register(deviceToken: tokenData, userScope: "user-A")
        XCTAssertTrue(uploaded1)
        let reqs1 = await transport.requests
        XCTAssertEqual(reqs1.count, 1)
        XCTAssertEqual(reqs1[0].value(forHTTPHeaderField: "Authorization"), "Bearer jwt-access-token")

        // Same token + same userScope -> deduplicated (no extra HTTP call).
        let uploaded2 = try await client.register(deviceToken: tokenData, userScope: "user-A")
        XCTAssertFalse(uploaded2)
        let reqs2 = await transport.requests
        XCTAssertEqual(reqs2.count, 1)

        // Account switch -> forces rebind upload.
        let rebound = try await client.rebindForAccountSwitch(userScope: "user-B")
        XCTAssertTrue(rebound)
        let reqs3 = await transport.requests
        XCTAssertEqual(reqs3.count, 2)

        // Logout -> DELETE /v1/devices/{deviceId}?app_id=skiff and clears cache.
        try await client.unregister()
        let reqs4 = await transport.requests
        XCTAssertEqual(reqs4.count, 3)
        XCTAssertEqual(reqs4[2].httpMethod, "DELETE")
        XCTAssertNil(store.load())
    }

    func testTransient503RetriesAndSucceeds() async throws {
        let transport = MockTransport(responses: [
            .success(PushHTTPResponse(statusCode: 503, data: Data("unavailable".utf8))),
            .success(PushHTTPResponse(statusCode: 200, data: Data("{\"device\":{}}".utf8)))
        ])
        let config = PushConfiguration(
            baseURL: URL(string: "https://api.network-base.test/push")!,
            appId: "skiff",
            deviceId: "macbook-air",
            platform: .macos,
            maxRetryAttempts: 3,
            baseRetryDelayNanoseconds: 1_000_000,
            authTokenProvider: { "tok" }
        )
        let client = PushClient(configuration: config, transport: transport, tokenStore: InMemoryPushTokenStore())
        let uploaded = try await client.register(deviceToken: Data([0x01, 0x02]))
        XCTAssertTrue(uploaded)
        let reqs = await transport.requests
        XCTAssertEqual(reqs.count, 2)
    }

    func testPayloadParsingAndDeepLinkDispatch() async {
        let userInfo: [AnyHashable: Any] = [
            "aps": [
                "alert": [
                    "title": "新私信",
                    "subtitle": "轻舟",
                    "body": "Alice 发来一条消息"
                ],
                "badge": 5,
                "sound": "default",
                "thread-id": "room-42"
            ],
            "deep_link": "skiff://chat/room-42",
            "message_id": "msg_99"
        ]

        let payload = PushNotificationPayload.parse(userInfo: userInfo)
        XCTAssertEqual(payload.title, "新私信")
        XCTAssertEqual(payload.subtitle, "轻舟")
        XCTAssertEqual(payload.body, "Alice 发来一条消息")
        XCTAssertEqual(payload.badge, 5)
        XCTAssertEqual(payload.threadId, "room-42")
        XCTAssertEqual(payload.deepLink, "skiff://chat/room-42")
        XCTAssertEqual(payload.customData["message_id"], "msg_99")

        let config = PushConfiguration(
            baseURL: URL(string: "https://api.network-base.test/push")!,
            appId: "skiff",
            deviceId: "ipad-1",
            platform: .ipados,
            authTokenProvider: { "tok" }
        )
        let client = PushClient(configuration: config, transport: MockTransport(responses: []), tokenStore: InMemoryPushTokenStore())
        await client.setForegroundPresentationHandler { p in
            p.threadId == "room-42" ? .listOnly : .bannerAndSound
        }
        let mode = await client.evaluateForegroundPresentation(userInfo: userInfo)
        XCTAssertEqual(mode, .listOnly)

        let opened = await client.handleNotificationOpen(userInfo: userInfo)
        XCTAssertEqual(opened.deepLink, "skiff://chat/room-42")
    }
}
