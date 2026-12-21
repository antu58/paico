import XCTest
import UIKit

final class DeviceToolsUITests: XCTestCase {
    @MainActor func testOfflineDeviceToolsMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let variant = (phone ? "phone" : "tablet") + "-\(language)-\(theme)"
            func screenshot(_ scene: String) {
                // App-window snapshots can be cropped before rotation on landscape iPad.
                let capture = phone ? app.screenshot() : XCUIScreen.main.screenshot()
                let attachment = XCTAttachment(screenshot: capture)
                attachment.name = "tools-\(variant)-\(scene)"
                attachment.lifetime = .keepAlways
                add(attachment)
            }
            func appears(_ element: XCUIElement, timeout: TimeInterval = 5) -> Bool {
                element.exists || element.waitForExistence(timeout: timeout)
            }
            func disappears(_ element: XCUIElement) -> Bool {
                !element.exists || element.waitForNonExistence(timeout: 5)
            }
            func enter(_ id: String) {
                let row = app.buttons["skiff-node-row-" + id]
                XCTAssertTrue(appears(row, timeout: 8))
                row.tap()
            }
            func back() { if phone { app.navigationBars.buttons.firstMatch.tap() } }
            let status = app.staticTexts["device-tool-github-status"]
            let disconnect = app.buttons["device-tool-disconnect"]
            let signIn = app.buttons["device-tool-sign-in"]
            let confirm = app.alerts.buttons["device-tool-disconnect-confirm"].firstMatch
            let code = app.staticTexts["device-tool-code"]
            let close = app.buttons["device-tool-close"].firstMatch
            let signedOut = zh ? "未登录" : "Signed out"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(appears(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"], timeout: 15))
            openPaiEngine(app)
            XCTAssertTrue(appears(status, timeout: 8)); XCTAssertEqual(status.label, "@octo-preview")
            screenshot("cloud")
            disconnect.tap()
            XCTAssertTrue(appears(confirm))
            screenshot("disconnect")
            close.tap()
            XCTAssertTrue(disappears(confirm)); XCTAssertEqual(status.label, "@octo-preview")
            disconnect.tap(); confirm.tap()
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            closePaiSettings(app)
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            enter("preview-mac")
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            signIn.tap()
            XCTAssertTrue(appears(code)); XCTAssertEqual(code.label, "DEMO-390A")
            screenshot("device-code")
            if zh && theme == "light" {
                let copy = app.buttons["device-tool-copy"]
                copy.tap()
                copy.tap()
                XCTAssertEqual(copy.label, "复制设备码")
                XCTAssertTrue(appears(app.staticTexts["skiff-operation-toast"]))
            }
            close.tap()
            XCTAssertTrue(disappears(code)); XCTAssertEqual(status.label, signedOut)
            signIn.tap()
            XCTAssertTrue(appears(code))
            app.buttons["device-tool-authorize"].tap()
            XCTAssertTrue(appears(disconnect)); XCTAssertEqual(status.label, "@octo-preview")
            XCTAssertFalse(code.exists)
            back()

            enter("preview-no-cli")
            XCTAssertTrue(appears(status))
            XCTAssertTrue(status.label.contains("GitHub CLI (gh)")); XCTAssertFalse(signIn.exists); XCTAssertFalse(disconnect.exists)
            screenshot("not-installed")
            back()
            enter("preview-ios")
            XCTAssertTrue(appears(app.navigationBars.firstMatch))
            XCTAssertFalse(status.exists)
            app.terminate()
        }
    }
}
