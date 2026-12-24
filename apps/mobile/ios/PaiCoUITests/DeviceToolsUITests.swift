import XCTest
import UIKit

final class DeviceToolsUITests: XCTestCase {
    @MainActor func testManagedLogin() {
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-light", "--preview-managed-codex"]
        app.launch()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        XCTAssertTrue(app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.waitForExistence(timeout: 15))
        app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
        app.buttons["skiff-node-row-preview-mac"].tap()
        app.buttons["skiff-managed-menu-codex"].tap()
        XCTAssertTrue(app.buttons["退出登录"].waitForExistence(timeout: 5))
        let menu = XCTAttachment(screenshot: app.screenshot())
        menu.name = "logout-menu"; menu.lifetime = .keepAlways; add(menu)
        app.buttons["退出登录"].tap()
        XCTAssertTrue(app.buttons["agent-login-codex"].waitForExistence(timeout: 5))
        app.buttons["agent-login-codex"].tap()
        XCTAssertTrue(app.staticTexts["agent-login-code"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.staticTexts["agent-login-code"].label, "DEMO-12345")
        XCTAssertFalse(app.buttons["Ctrl+C"].exists)
        XCTAssertFalse(app.textFields["输入命令"].exists)
        XCTAssertTrue(app.buttons["agent-login-authorize"].exists)
        let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        shot.name = "tools-codex"; shot.lifetime = .keepAlways; add(shot)
        app.staticTexts["agent-login-code"].swipeDown()
        XCTAssertTrue(app.staticTexts["agent-login-code"].exists)
        app.buttons["agent-login-copy"].tap()
        app.buttons["agent-login-close"].tap()
        XCTAssertTrue(app.staticTexts["agent-login-code"].waitForNonExistence(timeout: 5))
    }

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
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            enter("preview-mac")
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            signIn.tap()
            XCTAssertTrue(appears(code)); XCTAssertEqual(code.label, "DEMO-390A")
            screenshot("device-code")
            code.swipeDown()
            XCTAssertTrue(code.exists)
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
            screenshot("connected")
            disconnect.tap()
            XCTAssertTrue(appears(confirm))
            screenshot("disconnect")
            close.tap()
            XCTAssertTrue(disappears(confirm)); XCTAssertEqual(status.label, "@octo-preview")
            let empty = app.staticTexts["device-tools-empty"]
            app.buttons["device-tool-more"].tap()
            app.buttons["device-tool-remove"].tap()
            screenshot("remove")
            app.alerts.buttons["device-tool-remove-confirm"].firstMatch.tap()
            XCTAssertTrue(appears(empty)); XCTAssertFalse(status.exists)
            screenshot("removed")
            app.buttons["device-tool-add"].tap()
            app.buttons["device-tool-install"].tap()
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            signIn.tap()
            XCTAssertTrue(appears(code))
            app.buttons["device-tool-authorize"].tap()
            XCTAssertTrue(appears(disconnect))
            disconnect.tap(); confirm.tap()
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            back()

            enter("preview-no-cli")
            XCTAssertTrue(appears(empty)); XCTAssertFalse(status.exists)
            screenshot("empty")
            app.buttons["device-tool-add"].tap()
            let install = app.buttons["device-tool-install"]
            XCTAssertTrue(appears(install)); screenshot("picker"); install.tap()
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            screenshot("added")
            app.buttons["device-tool-more"].tap()
            app.buttons["device-tool-remove"].tap()
            app.alerts.buttons["device-tool-remove-confirm"].firstMatch.tap()
            XCTAssertTrue(appears(empty)); XCTAssertFalse(status.exists)
            back()
            enter("preview-ios")
            XCTAssertTrue(appears(app.navigationBars.firstMatch))
            XCTAssertFalse(status.exists)
            app.terminate()
        }
    }
}
