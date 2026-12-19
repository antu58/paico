import Foundation
import Network

// Only the current Pi challenge can select a callback path. OpenRouter uses
// a random UUID in that path in place of the usual state parameter.
struct CloudChallenge {
    let port: NWEndpoint.Port
    private let authority: String
    private let path: String
    let state: String?

    init?(_ authorization: URL) {
        guard let auth = URLComponents(url: authorization, resolvingAgainstBaseURL: false),
              auth.scheme == "https", auth.user == nil, auth.password == nil, auth.port == nil else { return nil }
        let router = auth.host == "openrouter.ai" && auth.path == "/auth"
        let redirects = auth.queryItems?.filter { $0.name == (router ? "callback_url" : "redirect_uri") }
        let states = auth.queryItems?.filter { $0.name == "state" } ?? []
        guard redirects?.count == 1, let raw = redirects?.first?.value,
              let redirect = URLComponents(string: raw), let host = redirect.host, let port = redirect.port,
              (1024...65535).contains(port), let endpoint = NWEndpoint.Port(rawValue: UInt16(port)) else { return nil }
        if router {
            guard states.isEmpty, raw.range(of: #"^http://(127\.0\.0\.1|localhost):\d{4,5}/oauth/callback/[a-f0-9-]{36}$"#, options: .regularExpression) != nil else { return nil }
        } else {
            guard auth.path == "/oauth/authorize", states.count == 1, states.first?.value?.isEmpty == false,
                  (auth.host == "auth.openai.com" && raw == "http://localhost:1455/auth/callback") ||
                  (auth.host == "claude.ai" && raw == "http://localhost:\(port)/callback") else { return nil }
        }
        self.port = endpoint
        authority = "\(host):\(port)"
        path = redirect.path
        state = states.first?.value
    }

    func callback(_ request: String) -> String? {
        let lines = request.components(separatedBy: "\r\n")
        let parts = lines.first?.split(separator: " ") ?? []
        let hosts = lines.filter { $0.lowercased().hasPrefix("host:") }
        guard parts.count == 3, parts[0] == "GET", parts[2] == "HTTP/1.1",
              hosts.count == 1, hosts[0].dropFirst(5).trimmingCharacters(in: .whitespaces) == authority,
              parts[1].hasPrefix(path + "?"), !parts[1].contains("#"), !parts[1].contains("\\") else { return nil }
        let raw = "http://" + authority + parts[1]
        guard raw.utf8.count <= 8192, let items = URLComponents(string: raw)?.queryItems,
              !items.contains(where: { $0.name == "error" }) else { return nil }
        let codes = items.filter { $0.name == "code" }
        let states = items.filter { $0.name == "state" }
        guard codes.count == 1, codes[0].value?.isEmpty == false,
              states.count == (state == nil ? 0 : 1), states.first?.value == state else { return nil }
        return raw
    }
}

@MainActor final class CloudCallback {
    private var opened = false
    private var listener: NWListener?
    private var clients: [NWConnection] = []
    private var timer: Task<Void, Never>?

    func close() {
        timer?.cancel()
        listener?.cancel()
        listener = nil
        clients.forEach { $0.cancel() }
        clients.removeAll()
    }

    func start(_ url: URL, expires: Date, ready: @escaping (Bool) -> Void, submit: @escaping (String) -> Void) {
        close()
        guard let auth = CloudChallenge(url), expires > .now else { ready(false); return }
        let parameters = NWParameters.tcp
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: auth.port)
        guard let server = try? NWListener(using: parameters) else { ready(false); return }
        listener = server
        opened = false
        server.stateUpdateHandler = { [weak self, weak server] status in
            MainActor.assumeIsolated {
                guard let self, let server, self.listener === server else { return }
                switch status {
                case .ready: self.opened = true; ready(true)
                case .failed, .waiting: self.close(); if !self.opened { ready(false) }
                default: break
                }
            }
        }
        server.newConnectionHandler = { [weak self, weak server] client in
            MainActor.assumeIsolated {
                guard let self, let server, self.listener === server, self.clients.count < 8 else { client.cancel(); return }
                self.clients.append(client)
                client.stateUpdateHandler = { [weak self, weak client] status in
                    MainActor.assumeIsolated {
                        if case .cancelled = status { self?.clients.removeAll { $0 === client } }
                    }
                }
                client.start(queue: .main)
                DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak client] in client?.cancel() }
                self.read(client, server, Data(), auth, expires, submit)
            }
        }
        server.start(queue: .main)
        timer = Task { [weak self] in
            try? await Task.sleep(for: .seconds(min(300, expires.timeIntervalSinceNow)))
            if !Task.isCancelled { self?.close() }
        }
    }

    private func read(_ client: NWConnection, _ server: NWListener, _ prefix: Data, _ auth: CloudChallenge,
                      _ expires: Date, _ submit: @escaping (String) -> Void) {
        client.receive(minimumIncompleteLength: 1, maximumLength: 16384 - prefix.count) { [weak self] data, _, done, error in
            MainActor.assumeIsolated {
                guard let self, self.listener === server, expires > .now, let data, error == nil else { client.cancel(); return }
                let request = prefix + data
                guard let end = request.range(of: Data("\r\n\r\n".utf8)) else {
                    if done || request.count >= 16384 { client.cancel(); return }
                    self.read(client, server, request, auth, expires, submit)
                    return
                }
                let value = auth.callback(String(decoding: request[..<end.lowerBound], as: UTF8.self))
                let status = value == nil ? "400 Bad Request" : "200 OK"
                let page = "HTTP/1.1 \(status)\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nConnection: close\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
                    (value == nil ? "Invalid callback" : "请返回派派协作。 Return to PaiCo.")
                client.send(content: Data(page.utf8), completion: .contentProcessed { _ in client.cancel() })
                if let value {
                    self.clients.removeAll { $0 === client }
                    self.close()
                    submit(value)
                }
            }
        }
    }
}
