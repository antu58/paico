import XCTest
import UIKit

final class DeviceToolsUITests: XCTestCase {
    @MainActor func testDeviceActionAlignment() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        app.launchArguments = ["--preview", "--ui-testing-fresh", phone ? "--preview-en" : "--preview-zh",
                               phone ? "--preview-dark" : "--preview-light"]
        app.launch()
        let devices = app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch
        XCTAssertTrue(devices.waitForExistence(timeout: 12))
        devices.tap()
        for node in ["preview-no-cli", "preview-mac"] {
            let row = app.buttons["skiff-node-row-" + node].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 5))
            row.tap()
            let actions = ["skiff-manage-agents", "device-tool-add", "node-secret-add"].map { app.buttons[$0].firstMatch }
            XCTAssertTrue(actions.last!.waitForExistence(timeout: 5))
            let frames = actions.map(\.frame)
            for frame in frames {
                XCTAssertGreaterThanOrEqual(frame.width, 44)
                XCTAssertGreaterThanOrEqual(frame.height, 44)
                XCTAssertEqual(frame.midX, frames[0].midX, accuracy: 1)
            }
            XCTAssertLessThan(frames[0].maxY, frames[1].minY)
            XCTAssertLessThan(frames[1].maxY, frames[2].minY)
            print("Device actions", node, frames)
            func capture(_ section: String) {
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = node + "-" + section
                shot.lifetime = .keepAlways
                add(shot)
            }
            capture("top")
            if !actions[2].isHittable {
                app.scrollViews.containing(.button, identifier: "skiff-manage-agents").firstMatch.swipeUp()
                capture("actions")
            }
            if phone { app.navigationBars.buttons.firstMatch.tap() }
        }
    }

    @MainActor func testDeviceWork() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            (phone ? app.tabBars.buttons["设备"] : app.buttons["skiff-rail-nodes"]).firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            XCTAssertFalse(app.switches["device-accept-work"].exists)
            for paused in [true, false] {
                app.buttons["skiff-node-more"].tap()
                let item = app.buttons[paused ? "暂停使用" : "允许使用"].firstMatch
                XCTAssertTrue(item.waitForExistence(timeout: 5))
                let menu = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                menu.name = "work-\(theme)-menu-\(paused ? "pause" : "allow")"
                menu.lifetime = .keepAlways
                add(menu)
                item.tap()
                let label = paused ? "已暂停使用" : "设备在线"
                XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", label)).firstMatch.waitForExistence(timeout: 5))
                let shot = XCTAttachment(screenshot: app.screenshot())
                shot.name = "work-\(theme)-\(paused ? "paused" : "enabled")"
                shot.lifetime = .keepAlways
                add(shot)
            }
            app.terminate()
        }
    }

    @MainActor func testManagedAgentMenu() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme, "--preview-managed-codex"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            let more = app.buttons["skiff-managed-menu-codex"].firstMatch
            let disable = app.buttons[zh ? "禁用" : "Disable"]
            let enable = app.buttons[zh ? "启用" : "Enable"]
            for active in [true, false] {
                XCTAssertTrue(more.waitForExistence(timeout: 5))
                XCTAssertFalse(app.switches["skiff-agent-toggle-codex"].exists)
                if !more.isHittable { app.swipeUp() }
                more.tap()
                let action = active ? disable : enable
                XCTAssertTrue(action.waitForExistence(timeout: 5))
                XCTAssertFalse((active ? enable : disable).exists)
                XCTAssertTrue(app.buttons[zh ? "退出登录" : "Sign out"].exists)
                let shot = XCTAttachment(screenshot: app.screenshot())
                shot.name = "agent-\(language)-\(theme)-\(active ? "disable" : "enable")"
                shot.lifetime = .keepAlways
                add(shot)
                action.tap()
                if active {
                    XCTAssertTrue(more.waitForNonExistence(timeout: 5))
                    app.buttons["skiff-manage-agents"].tap()
                }
            }
            app.buttons[zh ? "关闭" : "Close"].firstMatch.tap()
            XCTAssertTrue(more.waitForExistence(timeout: 5))
            more.tap()
            XCTAssertTrue(disable.waitForExistence(timeout: 5))
            app.terminate()
        }
    }

    @MainActor func testManagedLogin() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let variant = (phone ? "phone" : "tablet") + "-\(language)-\(theme)"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "--preview-managed-codex", "--preview-login-success", "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            if !zh { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            (phone ? app.tabBars.buttons[zh ? "设备" : "Devices"] : app.buttons["skiff-rail-nodes"]).firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            app.buttons["skiff-managed-menu-codex"].tap()
            let logout = app.buttons[zh ? "退出登录" : "Sign out"]
            XCTAssertTrue(logout.waitForExistence(timeout: 5))
            let menu = XCTAttachment(screenshot: app.screenshot())
            menu.name = "logout-menu-" + variant; menu.lifetime = .keepAlways; add(menu)
            logout.tap()
            func capture(_ prefix: String, _ value: String) -> [CGRect] {
                let code = app.staticTexts[prefix + "-code"]
                XCTAssertTrue(code.waitForExistence(timeout: 5))
                XCTAssertEqual(code.label, value)
                XCTAssertFalse(app.buttons["Ctrl+C"].exists)
                XCTAssertFalse(app.textFields[zh ? "输入命令" : "Command"].exists)
                let copy = app.buttons[prefix + "-copy"], authorize = app.buttons[prefix + "-authorize"], close = app.buttons[prefix + "-close"]
                let frames = [code, copy, authorize, close].map { element in
                    XCTAssertTrue(element.isHittable)
                    return element.frame
                }
                print("MEASURE \(variant) \(prefix) code copy authorize close \(frames)")
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = variant + "-" + prefix; shot.lifetime = .keepAlways; add(shot)
                code.swipeDown()
                XCTAssertTrue(code.exists)
                if prefix == "agent-login" {
                    if !phone {
                        app.typeKey(.tab, modifierFlags: [])
                        app.typeKey(.escape, modifierFlags: [])
                        XCTAssertTrue(close.isHittable)
                    }
                    XCUIDevice.shared.press(.home)
                    app.activate()
                    XCTAssertTrue(code.waitForExistence(timeout: 5))
                    XCTAssertEqual(code.label, value)
                    copy.tap()
                    XCTAssertTrue(app.staticTexts["skiff-operation-toast"].waitForExistence(timeout: 3))
                }
                close.tap()
                XCTAssertTrue(code.waitForNonExistence(timeout: 5))
                return frames
            }
            app.buttons["device-tool-sign-in"].tap()
            let github = capture("device-tool", "DEMO-390A")
            app.buttons["agent-login-codex"].tap()
            let agent = capture("agent-login", "DEMO-12345")
            XCTAssertEqual(agent[0].minX, github[0].minX, accuracy: 1)
            if agent[1].minX > agent[0].minX {
                XCTAssertEqual(agent[1].midY, agent[0].midY, accuracy: 1)
            }
            for i in 1...3 {
                XCTAssertEqual(agent[i].minX, github[i].minX, accuracy: 1)
                XCTAssertEqual(agent[i].minY, github[i].minY, accuracy: 1)
                XCTAssertEqual(agent[i].width, github[i].width, accuracy: 1)
                XCTAssertEqual(agent[i].height, github[i].height, accuracy: 1)
            }
            XCTAssertTrue(app.buttons["agent-login-codex"].isHittable)
            app.buttons["agent-login-codex"].tap()
            let open = app.buttons["agent-login-authorize"]
            XCTAssertTrue(open.waitForExistence(timeout: 5))
            open.tap()
            let toast = app.staticTexts["skiff-operation-toast"].firstMatch
            XCTAssertTrue(toast.waitForExistence(timeout: 3))
            XCTAssertEqual(toast.label, zh ? "Codex 登录成功" : "Signed in to Codex")
            let success = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            success.name = variant + "-agent-success"; success.lifetime = .keepAlways; add(success)
            XCTAssertTrue(open.waitForNonExistence(timeout: 5))
            XCTAssertTrue(app.buttons["skiff-managed-menu-codex"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.switches["skiff-agent-toggle-codex"].exists)
            app.buttons["skiff-managed-menu-codex"].tap()
            XCTAssertTrue(app.buttons[zh ? "退出登录" : "Sign out"].waitForExistence(timeout: 5))
            app.terminate()
        }
    }

    @MainActor func testManagedLoginURLOnlyAndExpiry() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-light",
                               "--preview-managed-codex", "--preview-managed-claude", "--preview-login-expired"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        (phone ? app.tabBars.buttons["Devices"] : app.buttons["skiff-rail-nodes"]).firstMatch.tap()
        app.buttons["skiff-node-row-preview-mac"].tap()
        app.buttons["agent-login-claude"].tap()
        let open = app.buttons["agent-login-authorize"], close = app.buttons["agent-login-close"]
        XCTAssertTrue(open.waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["agent-login-code"].exists)
        XCTAssertFalse(app.buttons["agent-login-copy"].exists)
        XCTAssertTrue(app.buttons["Continue interactive sign-in"].exists)
        let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        shot.name = "url-only"; shot.lifetime = .keepAlways; add(shot)
        open.tap()
        let retry = app.buttons["Try again"]
        XCTAssertTrue(retry.waitForExistence(timeout: 5))
        XCTAssertFalse(open.exists)
        XCTAssertTrue(close.isHittable)
        retry.swipeDown()
        XCTAssertTrue(close.isHittable)
        retry.tap()
        XCTAssertTrue(open.waitForExistence(timeout: 5))
        close.tap()
        XCTAssertTrue(open.waitForNonExistence(timeout: 5))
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
            XCTAssertTrue(appears(app.staticTexts[zh ? "GitHub 登录成功" : "Signed in to GitHub"]))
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
            XCTAssertTrue(appears(app.buttons["device-tool-add"])); XCTAssertTrue(disappears(status)); XCTAssertFalse(empty.exists)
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
            XCTAssertTrue(appears(app.buttons["device-tool-add"])); XCTAssertTrue(disappears(status)); XCTAssertFalse(empty.exists)
            screenshot("empty")
            app.buttons["device-tool-add"].tap()
            let install = app.buttons["device-tool-install"]
            XCTAssertTrue(appears(install)); screenshot("picker"); install.tap()
            XCTAssertTrue(appears(signIn)); XCTAssertEqual(status.label, signedOut)
            screenshot("added")
            app.buttons["device-tool-more"].tap()
            app.buttons["device-tool-remove"].tap()
            app.alerts.buttons["device-tool-remove-confirm"].firstMatch.tap()
            XCTAssertTrue(appears(app.buttons["device-tool-add"])); XCTAssertTrue(disappears(status)); XCTAssertFalse(empty.exists)
            back()
            enter("preview-ios")
            XCTAssertTrue(appears(app.navigationBars.firstMatch))
            XCTAssertFalse(status.exists)
            app.terminate()
        }
    }
}
