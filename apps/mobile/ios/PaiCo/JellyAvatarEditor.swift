import SwiftUI
import WebKit

/// The renderer exists only while the edit sheet is visible. Lists use the saved PNG.
struct JellyAvatarEditor: UIViewRepresentable {
    let avatar: String
    let chinese: Bool
    let ella: Bool
    let save: (String) async -> Bool
    let cancel: () -> Void
    let fallback: () -> Void
    var ready: (() -> Void)?

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.userContentController.add(context.coordinator, name: "ella")
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.scrollView.contentInsetAdjustmentBehavior = .never
        view.isOpaque = false
        view.backgroundColor = .clear
        guard let url = Bundle.main.url(forResource: "editor", withExtension: "html"),
              let page = try? String(contentsOf: url, encoding: .utf8) else {
            DispatchQueue.main.async { fallback() }
            return view
        }
        view.loadHTMLString(page, baseURL: nil)
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {}

    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) {
        view.configuration.userContentController.removeScriptMessageHandler(forName: "ella")
        view.navigationDelegate = nil
        view.stopLoading()
    }

    @MainActor final class Coordinator: NSObject, WKNavigationDelegate, WKScriptMessageHandler {
        private let editor: JellyAvatarEditor
        private var saving = false
        init(_ editor: JellyAvatarEditor) { self.editor = editor }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            decisionHandler(action.targetFrame?.isMainFrame == true && action.request.url?.absoluteString == "about:blank" ? .allow : .cancel)
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            webView.callAsyncJavaScript("await window.ellaOpen(avatar, language, ella, true)",
                arguments: ["avatar": editor.avatar, "language": editor.chinese ? "zh" : "en", "ella": editor.ella],
                in: nil, in: .page) { [weak self] result in
                    if case .failure = result { self?.editor.fallback() }
                }
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { editor.fallback() }
        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { editor.fallback() }
        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { editor.fallback() }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard !saving, message.frameInfo.isMainFrame, let view = message.webView,
                  let body = message.body as? String, body.utf8.count <= 50_000,
                  let event = try? JSONDecoder().decode([String: String].self, from: Data(body.utf8)) else { return }
            switch event["type"] {
            case "ready": editor.ready?()
            case "cancel": editor.cancel()
            case "presets", "error": editor.fallback()
            case "save":
                guard let avatar = event["avatar"], JellyPhoto.image(avatar, ella: editor.ella) != nil else {
                    view.evaluateJavaScript("window.ellaResult(false)", completionHandler: nil)
                    return
                }
                saving = true
                Task {
                    defer { saving = false }
                    if !(await editor.save(avatar)) { _ = try? await view.evaluateJavaScript("window.ellaResult(false)") }
                }
            default: break
            }
        }
    }
}
