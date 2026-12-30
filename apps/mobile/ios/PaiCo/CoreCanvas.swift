import UIKit
import WebKit
import CryptoKit
import ImageIO
import UniformTypeIdentifiers

// Closed display list. A rendered block cannot select a URL, a native method, or a file.
struct CanvasDocument {
    enum Block {
        case label(String, heading: Bool)
        case button(String, Data)
        case slider(String, String, Int, Int, Int)
        case image(String?, CGImage)
    }
    let html: String?
    let blocks: [Block]
    let revision, delivered: Int
    let savedAt: Date?
    let edit, digest, mode: String
    let state: Data
    let expires: Date

    // JSONSerialization otherwise loses duplicate keys, including escaped spellings.
    static func uniqueKeys(_ bytes: Data) -> Bool {
        var objects = [Set<String>]()
        var start: Data.Index?
        var escape = false
        for index in bytes.indices {
            let byte = bytes[index]
            if let first = start {
                if escape { escape = false; continue }
                if byte == 92 { escape = true; continue }
                if byte != 34 { continue }
                start = nil
                var next = index + 1
                while next < bytes.endIndex, [32, 9, 10, 13].contains(bytes[next]) { next += 1 }
                if next < bytes.endIndex, bytes[next] == 58 {
                    guard !objects.isEmpty,
                          let name = try? JSONDecoder().decode(String.self, from: bytes[first...index]),
                          objects[objects.count - 1].insert(name).inserted else { return false }
                }
            } else if byte == 34 { start = index }
            else if byte == 123 {
                if objects.count > 12 { return false }
                objects.append([])
            } else if byte == 125 {
                guard objects.popLast() != nil else { return false }
            }
        }
        return start == nil && objects.isEmpty
    }

    static func sha(_ data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }

    init(_ bytes: Data, scope: CanvasState.Scope, message: String, item: MessageResource.Item,
         loginExpiry: Date) throws {
        typealias Object = [String: Any]
        let invalid = CanvasState.Issue.invalid
        func number(_ v: Any?) throws -> Int {
            guard let n = v as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID(),
                  let i = Int(n.stringValue), (-9_007_199_254_740_991...9_007_199_254_740_991).contains(i) else { throw invalid }
            return i
        }
        func json(_ value: Any?) throws -> Data {
            guard let obj = value as? Object else { throw invalid }
            return try CanvasState.json(JSONSerialization.data(withJSONObject: obj, options: [.withoutEscapingSlashes]))
        }
        guard bytes.count <= 6_291_456, Self.uniqueKeys(bytes),
              let root = try JSONSerialization.jsonObject(with: bytes) as? Object,
              let marker = item.canvas, try number(root["schema"]) == 1, root["owner"] as? String == scope.account,
              root["session_id"] as? String == scope.session, root["message_id"] as? String == message,
              try number(root["version"]) == item.version, root["mode"] as? String == marker.mode,
              try number(root["size_bytes"]) == item.size_bytes,
              let hash = root["sha256"] as? String, hash.wholeMatch(of: #/[0-9a-f]{64}/#) != nil,
              let until = root["expires_at"] as? String, let id = root["edit_id"] as? String,
              let items = root["assets"] as? [Object], items.count == marker.assets.count,
              let rows = root["surface"] as? [Object], marker.mode == "standalone" ? rows.isEmpty : (1...256).contains(rows.count) else { throw invalid }
        let now = Date(), end = Conversation.parseDate(until)
        // The clock-skew allowance applies only to validation, never to the lease.
        guard end > now, end.timeIntervalSince(now) <= 301, loginExpiry > now else { throw invalid }
        expires = min(loginExpiry, end, now.addingTimeInterval(300))
        digest = hash
        mode = marker.mode
        if mode == "standalone" {
            guard let source = root["html"] as? String, source.utf8.count == item.size_bytes,
                  Self.sha(Data(source.utf8)) == hash, items.isEmpty else { throw invalid }
            html = source
        } else { html = nil }
        state = try json(root["state"])
        revision = try number(root["state_rev"])
        delivered = try number(root["delivered_rev"])
        edit = id
        guard delivered >= 0, revision >= delivered else { throw invalid }
        if revision == 0 {
            guard id.isEmpty, state == Data("{}".utf8), root["saved_at"] is NSNull else { throw invalid }
            savedAt = nil
        } else {
            let time = Conversation.parseDate(root["saved_at"] as? String)
            guard mode == "isolated", time != .distantPast, time <= end,
                  id.wholeMatch(of: #/[A-Za-z0-9_-]{1,128}/#) != nil else { throw invalid }
            savedAt = min(time, Date())
        }
        var images = [String: CGImage]()
        var pixels = 8_000_000
        for (asset, key) in zip(items, marker.assets) {
            let w = try number(asset["width"]), h = try number(asset["height"])
            guard mode == "images", asset["id"] as? String == key,
                  (1...4096).contains(w), (1...4096).contains(h), w * h <= pixels,
                  let encoded = asset["data"] as? String, encoded.utf8.count <= 1_398_104,
                  let data = Data(base64Encoded: encoded), (1...1_048_576).contains(data.count),
                  try number(asset["size_bytes"]) == data.count, asset["sha256"] as? String == Self.sha(data),
                  let mime = asset["mime_type"] as? String,
                  (mime == "image/png" && data.starts(with: [137,80,78,71,13,10,26,10])) ||
                  (mime == "image/jpeg" && data.starts(with: [255,216,255])),
                  let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) == 1,
                  let type = CGImageSourceGetType(source) as String?, UTType(type)?.preferredMIMEType == mime,
                  let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
                  props[kCGImagePropertyPixelWidth] as? Int == w, props[kCGImagePropertyPixelHeight] as? Int == h,
                  CGImageSourceGetStatus(source) == .statusComplete,
                  let image = CGImageSourceCreateImageAtIndex(source, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary),
                  image.width == w, image.height == h else { throw invalid }
            images[key] = image
            pixels -= w * h
        }
        var content = [Block]()
        for row in rows {
            guard let kind = row["kind"] as? String, let label = (row["text"] ?? "") as? String,
                  label.utf8.count <= 65536, !label.utf8.contains(0) else { throw invalid }
            let extra = Set(row.keys).subtracting(["kind", "text"])
            switch kind {
            case "heading", "text":
                guard extra.isEmpty, !label.isEmpty else { throw invalid }
                content.append(.label(label, heading: kind == "heading"))
            case "button":
                guard mode == "isolated", extra == ["state"], !label.isEmpty else { throw invalid }
                content.append(.button(label, try json(row["state"])))
            case "range":
                guard mode == "isolated", extra.isSubset(of: ["key","min","max","value"]),
                      let key = row["key"] as? String else { throw invalid }
                let lo = try number(row["min"] ?? 0), hi = try number(row["max"] ?? 0), value = try number(row["value"] ?? 0)
                guard lo >= -1000000, hi <= 1000000, lo < hi, (lo...hi).contains(value) else { throw invalid }
                _ = try json([key:value])
                content.append(.slider(label, key, lo, hi, value))
            case "image":
                guard mode == "images", extra == ["asset"], let key = row["asset"] as? String,
                      let image = images.removeValue(forKey: key) else { throw invalid }
                content.append(.image(label.isEmpty ? nil : label, image))
            default: throw invalid
            }
        }
        guard images.isEmpty else { throw invalid }
        blocks = content
    }
}

// Only native controls can invoke report. Standalone HTML has no report channel.
@MainActor final class CanvasPanel: CanvasSurface {
    let scroll = UIScrollView()
    private let stack = UIStackView()
    private var restoreControls = [([String:Any]) -> Void]()
    private var data = Data()
    private var report: ((Int, CanvasState.Change, Data) throws -> Void)?
    private var sequence = 0
    private var pending: Data?
    private var last = Date.distantPast
    private var task: Task<Void, Never>?
    private var page: ArtifactPage?
    func show(_ minute: Int) { page?.show(minute) }
    var view: UIView { page ?? scroll }
    let mode: String
    let lease: CanvasState.Lease
    let revision: Int
    let initial: Data
    let savedEditID: String?
    let savedAt: Date?
    let delivered: Int
    var expires: Date
    var height: CGFloat { max(48, min(scroll.contentSize.height, 360)) }

    init(_ document: CanvasDocument, message: String, version: Int, origin: String) {
        mode = document.mode
        initial = document.state
        revision = document.revision
        savedEditID = document.edit
        savedAt = document.savedAt
        delivered = document.delivered
        expires = document.expires
        if let html = document.html { page = ArtifactPage(html) }
        lease = .init(source: ObjectIdentifier(page ?? scroll), origin: origin, message: message, version: version)
        if page != nil { return }
        stack.axis = .vertical
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)
        let guide = scroll.contentLayoutGuide
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: guide.topAnchor),
            stack.bottomAnchor.constraint(equalTo: guide.bottomAnchor),
            stack.leadingAnchor.constraint(equalTo: guide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: guide.trailingAnchor),
            stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor)
        ])
        func label(_ value: String, heading: Bool = false) -> UILabel {
            let label = UILabel()
            label.text = value
            label.font = .preferredFont(forTextStyle: heading ? .headline : .subheadline)
            label.numberOfLines = 0
            label.adjustsFontForContentSizeCategory = true
            return label
        }
        var buttons: UIStackView?
        for block in document.blocks {
            if case .button = block {} else { buttons = nil }
            switch block {
            case .label(let text, let heading):
                stack.addArrangedSubview(label(text, heading: heading))
            case .image(let alt, let image):
                let picture = UIImageView(image: UIImage(cgImage: image))
                picture.contentMode = .scaleAspectFit
                picture.isAccessibilityElement = true
                picture.accessibilityLabel = alt
                picture.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
                picture.heightAnchor.constraint(equalToConstant: min(300, CGFloat(image.height))).isActive = true
                stack.addArrangedSubview(picture)
            case .button(let text, let next):
                let button = UIButton(configuration: .tinted())
                button.configuration?.title = text
                button.configuration?.titleLineBreakMode = .byWordWrapping
                button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                button.addAction(UIAction { [weak self] _ in self?.input(next) }, for: .touchUpInside)
                if buttons == nil || buttons?.arrangedSubviews.count == 2 {
                    let group = UIStackView()
                    group.distribution = .fillEqually
                    group.spacing = 8
                    stack.addArrangedSubview(group)
                    buttons = group
                }
                buttons?.addArrangedSubview(button)
                restoreControls.append { [weak self] _ in
                    button.configuration?.baseForegroundColor = self?.data == next ? .systemIndigo : .label
                    button.isSelected = self?.data == next
                }
            case .slider(let text, let key, let low, let high, let value):
                let title = label(text)
                let slider = UISlider()
                slider.accessibilityLabel = text
                slider.minimumValue = Float(low)
                slider.maximumValue = Float(high)
                slider.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
                slider.minimumTrackTintColor = .systemIndigo
                stack.addArrangedSubview(title)
                stack.addArrangedSubview(slider)
                slider.addAction(UIAction { [weak self, weak slider] _ in
                    guard let self, let slider, var next = try? JSONSerialization.jsonObject(with: self.data) as? [String:Any] else { return }
                    next[key] = Int(slider.value.rounded())
                    guard let json = try? JSONSerialization.data(withJSONObject: next, options: [.withoutEscapingSlashes]) else { return }
                    self.input(json)
                }, for: .valueChanged)
                restoreControls.append { values in
                    let number = (values[key] as? Int).flatMap { (low...high).contains($0) ? $0 : nil } ?? value
                    slider.value = Float(number)
                    title.text = text + "  " + String(number)
                }
            }
        }
    }

    func restore(_ restored: Data) {
        guard pending == nil, let object = try? JSONSerialization.jsonObject(with: restored) as? [String:Any] else { return }
        data = restored
        for control in restoreControls { control(object) }
    }

    func bind(_ restored: Data, report: @escaping (Int, CanvasState.Change, Data) throws -> Void) {
        self.report = report
        restore(restored)
    }

    private func input(_ bytes: Data) {
        guard expires > .now, report != nil, let next = try? CanvasState.json(bytes), data != next else { return }
        pending = nil
        restore(next)
        pending = next
        if last.timeIntervalSinceNow <= -0.04 { try? drain() }
        else if task == nil {
            task = Task { [weak self] in
                do { try await Task.sleep(for: .milliseconds(40)) } catch { return }
                try? self?.drain()
            }
        }
    }

    func drain() throws {
        task?.cancel()
        task = nil
        guard let pending else { return }
        guard expires > .now, let report else { throw CanvasState.Issue.revoked }
        sequence += 1
        try report(sequence, .user, pending)
        last = .now
        self.pending = nil
    }

    func close() {
        page?.stop()
        try? drain()
        report = nil
        task?.cancel()
    }
}

@MainActor final class CoreCanvasHost: CanvasHost {
    let scope: CanvasState.Scope
    private weak var app: AppState?
    private let generation: UUID
    private var watchers = [String: () -> MessageResourceControls?]()
    private var deadlines = [String: Task<Void, Never>]()
    private var versions = [String:Int]()
    private(set) var digests = [String: String]()
    private var ready: CanvasPanel?
    private var reads: [Task<Void, Never>?] = [nil, nil]
    private var lane = 0
    lazy var state = CanvasState(scope: scope, current: { [weak self] in self?.owned == true },
        put: { [weak self] edit in
            guard let self else { throw CanvasState.Issue.revoked }
            return try await self.save(edit)
        }, issue: { [weak self] issue in
            self?.app?.showLocalToast(zh: issue == .conflict ? "作品已在别处修改，请重新打开" : "作品修改未同步",
                en: issue == .conflict ? "Artifact changed elsewhere. Reopen to review." : "Artifact changes not synced",
                resourceType: "session", resourceID: self?.scope.session ?? "", error: true)
        })

    init(_ app: AppState, scope: CanvasState.Scope) {
        self.app = app
        self.scope = scope
        generation = app.draftGeneration
    }

    private var owned: Bool {
        guard let app else { return false }
        return app.workspace.canvasAvailable && !app.preview && app.session?.valid == true &&
            app.draftGeneration == generation && app.workspace.account?.user_id == scope.account
    }
    private var active: Bool { owned && app?.canvasHost === self && app?.activeConversation == scope.session }

    func row(_ id: String, replyID: String? = nil) -> ChatMessage? {
        let reply = replyID ?? watchers[id]?()?.replyID
        guard var row = app?.chatConversation(scope.session)?.message(reply ?? id) else { return nil }
        if reply != nil {
            guard let result = row.results.values.first(where: { $0.card.id == id }),
                  result.item.canvas?.mode == "standalone" else { return nil }
            row.id = id
            row.resource_card = result.card
        }
        return row
    }
    func authorize(message: String, item: MessageResource.Item) -> CanvasSurface? {
        defer { ready = nil }
        return ready
    }
    func drain() throws {
        for watch in watchers.values { try (watch()?.surface as? CanvasPanel)?.drain() }
    }
    func prune() {
        for (id, version) in versions where row(id)?.canvasCandidate?.version != version { revoke(id) }
    }
    func suspendViews() {
        for watch in watchers.values { watch()?.stopCanvas() }
    }
    func detach(_ id: String, _ controls: MessageResourceControls) {
        if watchers[id]?() === controls { watchers[id] = nil }
    }
    func refresh(_ message: String? = nil) {
        let pending = state.pendingLeases
        for id in Set(watchers.keys).union(pending.keys) where message == nil || id == message {
            if let controls = watchers[id]?(), controls.version == nil, controls.preview == nil {
                load(id, controls)
            } else if let lease = pending[id] {
                // An off-screen edit may have been delivered by another client. Refresh only its watermark.
                load(id, nil, pending: lease)
            }
        }
    }
    func revoke(_ id: String) {
        watchers[id]?()?.stopCanvas()
        deadlines.removeValue(forKey: id)?.cancel()
        digests[id] = nil
        versions[id] = nil
        state.revoke(id)
    }

    func load(_ id: String, _ controls: MessageResourceControls?, pending: CanvasState.Lease? = nil) {
        guard let app, active, let message = row(id, replyID: controls?.replyID), let item = message.canvasCandidate, let version = item.version,
              let card = message.resource, controls?.version == nil, controls?.preview == nil else { return }
        if let controls {
            watchers[id] = { [weak controls] in controls }
            controls.readCanvas?.cancel()
            controls.conflict = false
        }
        guard app.networkAvailable != false, let login = app.session else { controls?.stopCanvas(); return }
        let previous = reads[lane]
        let read = Task { [weak self, weak controls] in
            await previous?.value
            guard !Task.isCancelled, self?.active == true else { return }
            do {
                let generation = app.media.generation
                let bytes = try await app.auth.canvas(card, version: version, replyID: controls?.replyID)
                guard let owner = self?.scope else { return }
                let document = try await Task.detached(priority: .userInitiated) {
                    try CanvasDocument(bytes, scope: owner,
                                       message: id, item: item, loginExpiry: login.expiresAt)
                }.value
                guard let self, !Task.isCancelled, active, row(id)?.canvasCandidate == item,
                      pending == nil ? controls != nil : state.pendingLeases[id] == pending else { return }
                guard document.expires > Date(), digests[id].map({ $0 == document.digest }) != false else {
                    revoke(id)
                    return
                }
                versions[id] = version
                digests[id] = document.digest
                if let html = document.html, generation == app.media.generation {
                    _ = try? await app.media.load(MediaRef(scope.session, card, item), html: true) { Data(html.utf8) }
                    guard active, !Task.isCancelled else { return }
                }
                let panel = controls?.surface as? CanvasPanel
                if let lease = panel?.lease ?? pending {
                    panel?.expires = document.expires
                    if document.mode == "isolated" {
                        let restored = try state.open(lease, rev: document.revision, editID: document.edit,
                            state: document.state, delivered: document.delivered, savedAt: document.savedAt, expires: document.expires)
                        panel?.restore(restored)
                    }
                } else if let controls {
                    ready = CanvasPanel(document, message: id, version: version, origin: login.origin)
                    controls.surface = attach(message)
                    controls.conflict = state.conflicted(id)
                }
                deadlines[id]?.cancel()
                let timeout = max(0, document.expires.timeIntervalSinceNow)
                deadlines[id] = Task { [weak self] in
                    do { try await Task.sleep(for: .seconds(timeout)) } catch { return }
                    self?.revoke(id)
                }
            } catch {
                guard !Task.isCancelled, let self, active else { return }
                if case SkiffError.http(409, _) = error { app.requestSync(workspace: true, transfers: false, sessionIDs: [scope.session]) }
                if case CanvasState.Issue.conflict = error {
                    app.showLocalToast(zh: "作品已在别处修改，请重新打开", en: "Artifact changed elsewhere. Reopen to review.",
                                       resourceType: "session", resourceID: scope.session, error: true)
                    controls?.stopCanvas()
                    controls?.conflict = true
                } else if error is URLError {
                    controls?.stopCanvas()
                } else { revoke(id) }
            }
        }
        controls?.readCanvas = read
        reads[lane] = read
        lane = 1 - lane
    }

    private func save(_ edit: CanvasState.Snapshot) async throws -> CanvasState.Ack {
        let id = edit.message_id
        guard active, let app, let card = row(id)?.resource, versions[id] == edit.version else { throw CanvasState.Issue.revoked }
        guard app.networkAvailable != false else { throw CanvasState.Issue.offline }
        do {
            let data = try await app.auth.canvas(card, version: edit.version, edit: edit)
            guard active, versions[id] == edit.version else { throw CanvasState.Issue.revoked }
            return try JSONDecoder().decode(CanvasState.Ack.self, from: data)
        } catch SkiffError.http(let status, _) where [403, 404, 410].contains(status) {
            revoke(id)
            throw CanvasState.Issue.revoked
        } catch SkiffError.http(409, _) {
            refresh(id)
            throw CanvasState.Issue.conflict
        }
    }
}

extension AppState {
    func reconcileCanvas() {
        guard let account = workspace.account?.user_id, !account.isEmpty, let id = activeConversation,
              workspace.canvasAvailable, !preview, session?.valid == true else {
            if canvasHost is CoreCanvasHost { canvasHost = nil }
            return
        }
        let scope = CanvasState.Scope(account: account, session: id)
        if canvasHost?.state.scope != scope {
            canvasHost = localSends.first { $0.scope == scope && $0.pendingHost != nil }?.pendingHost
                ?? CoreCanvasHost(self, scope: scope)
            (canvasHost as? CoreCanvasHost)?.prune()
        }
    }
}

// A separate ephemeral browsing context per grant. Never reuse the app's web configuration.
@MainActor private final class ArtifactPage: UIView, WKNavigationDelegate, WKUIDelegate {
    private let web: WKWebView
    private let source: String
    private var initial: WKNavigation?
    private var closed = false
    private let loading = UIActivityIndicatorView(style: .medium)
    private let retry = UIButton(type: .system)
    private var minute: Int?

    func show(_ value: Int) {
        guard minute != value, !closed else { return }
        minute = value
        sendTime()
    }

    private func sendTime() {
        guard let minute, !closed, !web.isLoading else { return }
        web.evaluateJavaScript("window.postMessage({paicoMinute:\(minute)}, '*')")
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        sendTime()
        // A finished navigation may still show WebKit's empty backing store.
        webView.callAsyncJavaScript("await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))",
            arguments: [:], in: nil, in: .defaultClient) { [weak loading] _ in loading?.stopAnimating() }
    }

    init(_ html: String) {
        source = html
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.mediaTypesRequiringUserActionForPlayback = .all
        web = WKWebView(frame: .zero, configuration: config)
        super.init(frame: .zero)
        web.navigationDelegate = self
        web.uiDelegate = self
        web.allowsLinkPreview = false
        web.configuration.userContentController.addUserScript(WKUserScript(source: """
            addEventListener('click', e => {
              if (e.composedPath().some(n => n instanceof HTMLInputElement && n.type === 'file')) e.preventDefault()
            }, true)
            """, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: .defaultClient))
        web.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        addSubview(web)
        loading.frame = bounds
        loading.autoresizingMask = web.autoresizingMask
        loading.backgroundColor = .systemBackground
        addSubview(loading)
        retry.setTitle(Locale.preferredLanguages.first?.hasPrefix("zh") == true ?
            "安全预览失败，重试" : "Safe preview failed. Retry", for: .normal)
        retry.addTarget(self, action: #selector(loadPage), for: .touchUpInside)
        retry.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        addSubview(retry)
        loadPage()
    }

    required init?(coder: NSCoder) { nil }

    @objc private func loadPage() {
        retry.isHidden = true
        loading.startAnimating()
        let rules = #"[{"trigger":{"url-filter":".*"},"action":{"type":"block"}}]"#
        WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "artifact-offline-v1",
            encodedContentRuleList: rules) { [weak self] list, _ in
            guard let self, !closed else { return }
            guard let list else { fail(); return }
            web.configuration.userContentController.removeAllContentRuleLists()
            web.configuration.userContentController.add(list)
            web.isHidden = false
            let prefix = """
            <!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
            <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; worker-src 'none'">
            <meta name="referrer" content="no-referrer">
            <script>for(const k of ['RTCPeerConnection','webkitRTCPeerConnection','open','alert','prompt','confirm'])Object.defineProperty(window,k,{value:undefined,configurable:false,writable:false})</script>
            """
            initial = web.loadHTMLString(prefix + source, baseURL: nil)
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        let allowed = !closed && initial != nil && action.targetFrame?.isMainFrame == true &&
            action.navigationType == .other && action.request.url?.absoluteString == "about:blank" && !action.shouldPerformDownload
        decisionHandler(allowed ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) { initial = nil }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { fail() }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        if navigation === initial { fail() }
    }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { fail() }
    func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin,
                 initiatedByFrame frame: WKFrameInfo, type: WKMediaCaptureType,
                 decisionHandler: @escaping @MainActor (WKPermissionDecision) -> Void) { decisionHandler(.deny) }

    @available(iOS 18.4, *)
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor ([URL]?) -> Void) {
        completionHandler(nil)
    }

    private func fail() {
        loading.stopAnimating()
        web.isHidden = true
        retry.isHidden = false
    }

    func stop() {
        closed = true
        loading.stopAnimating()
        web.stopLoading()
        web.removeFromSuperview()
    }
}
