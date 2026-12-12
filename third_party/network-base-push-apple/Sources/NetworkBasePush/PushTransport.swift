import Foundation

public struct PushHTTPResponse: Sendable {
    public let statusCode: Int
    public let data: Data

    public init(statusCode: Int, data: Data) {
        self.statusCode = statusCode
        self.data = data
    }
}

public protocol PushHTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> PushHTTPResponse
}

public final class URLSessionPushTransport: PushHTTPTransport {
    private let session: URLSession

    public init(session: URLSession = .shared) {
        self.session = session
    }

    public func send(_ request: URLRequest) async throws -> PushHTTPResponse {
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw PushClientError.invalidResponse
        }
        return PushHTTPResponse(statusCode: http.statusCode, data: data)
    }
}

public struct RegisteredTokenRecord: Codable, Equatable, Sendable {
    public let appId: String
    public let deviceId: String
    public let tokenHex: String
    public let sandbox: Bool
    public let userScope: String

    public init(appId: String, deviceId: String, tokenHex: String, sandbox: Bool, userScope: String) {
        self.appId = appId
        self.deviceId = deviceId
        self.tokenHex = tokenHex
        self.sandbox = sandbox
        self.userScope = userScope
    }
}

public protocol PushTokenStore: Sendable {
    func load() -> RegisteredTokenRecord?
    func save(_ record: RegisteredTokenRecord)
    func clear()
}

public final class InMemoryPushTokenStore: PushTokenStore, @unchecked Sendable {
    private let lock = NSLock()
    private var current: RegisteredTokenRecord?

    public init() {}

    public func load() -> RegisteredTokenRecord? {
        lock.lock()
        defer { lock.unlock() }
        return current
    }

    public func save(_ record: RegisteredTokenRecord) {
        lock.lock()
        defer { lock.unlock() }
        current = record
    }

    public func clear() {
        lock.lock()
        defer { lock.unlock() }
        current = nil
    }
}

public final class UserDefaultsPushTokenStore: PushTokenStore, @unchecked Sendable {
    private let defaults: UserDefaults
    private let key: String

    public init(defaults: UserDefaults = .standard, key: String = "network_base.push.registered_token") {
        self.defaults = defaults
        self.key = key
    }

    public func load() -> RegisteredTokenRecord? {
        guard let data = defaults.data(forKey: key) else { return nil }
        return try? JSONDecoder().decode(RegisteredTokenRecord.self, from: data)
    }

    public func save(_ record: RegisteredTokenRecord) {
        if let data = try? JSONEncoder().encode(record) {
            defaults.set(data, forKey: key)
        }
    }

    public func clear() {
        defaults.removeObject(forKey: key)
    }
}
