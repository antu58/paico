import XCTest
import UIKit

final class MCPServersUITests: XCTestCase {
    @MainActor func testManagement() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for zh in [true, false] {
            let language = zh ? "zh" : "en"
            let theme = zh ? "light" : "dark"
            app.launchArguments = ["--ui-testing-fresh", "--preview", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            if !zh { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            func snapshot(_ title: String) {
                let capture = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                capture.name = "mcp-\(phone ? "phone" : "pad")-\(language)-\(theme)-\(title)"
                capture.lifetime = .keepAlways
                add(capture)
            }
            func tap(_ title: String) {
                let button = app.buttons[title].firstMatch
                XCTAssertTrue(button.exists || button.waitForExistence(timeout: 5))
                button.tap()
            }
            showPaiSettings(app)
            tap("skiff-mcp")
            XCTAssertTrue(app.buttons["mcp-add"].waitForExistence(timeout: 5))
            snapshot("empty")
            tap("mcp-add")
            let name = app.textFields["mcp-name"].firstMatch
            XCTAssertTrue(name.waitForExistence(timeout: 5))
            snapshot("form")
            name.tap()
            name.typeText("Weather")
            let url = app.descendants(matching: .any)["mcp-url"].firstMatch
            url.tap()
            url.typeText("https://example.org/mcp")
            tap("mcp-save")
            XCTAssertTrue(app.staticTexts["forecast"].waitForExistence(timeout: 5))
            tap("mcp-refresh")
            tap(zh ? "展开" : "Show more")
            _ = app.staticTexts[zh ? "工具已刷新" : "Tools refreshed"].waitForNonExistence(timeout: 4)
            snapshot("tools")
            app.navigationBars.buttons.firstMatch.tap()
            let toggle = app.switches["mcp-toggle"].firstMatch
            XCTAssertTrue(toggle.waitForExistence(timeout: 5))
            toggle.tap()
            XCTAssertEqual(toggle.value as? String, "0")
            snapshot("disabled")
            tap("mcp-detail")
            tap("mcp-menu")
            tap(zh ? "编辑" : "Edit")
            XCTAssertTrue(name.waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["mcp-save"].isEnabled)
            snapshot("edit")
            tap(zh ? "添加认证头" : "Add header")
            XCTAssertFalse(app.buttons["mcp-save"].isEnabled)
            tap(zh ? "取消" : "Cancel")
            for confirm in [false, true] {
                tap("mcp-menu")
                tap(zh ? "删除服务" : "Delete server")
                XCTAssertTrue(app.alerts.firstMatch.waitForExistence(timeout: 5))
                if !confirm { snapshot("delete") }
                app.alerts.buttons[confirm ? "mcp-confirm-delete" : (zh ? "取消" : "Cancel")].firstMatch.tap()
            }
            XCTAssertTrue(app.buttons["mcp-add"].waitForExistence(timeout: 5))
            app.terminate()
        }
    }
}
