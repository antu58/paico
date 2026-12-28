import XCTest
import UIKit

final class MCPServersUITests: XCTestCase {
    @MainActor func testManagement() { verify([true, false]) }
    @MainActor func testEmptyLightChinese() { verify([true], only: "empty") }
    @MainActor func testEmptyDarkEnglish() { verify([false], only: "empty") }
    @MainActor func testAddFormDarkEnglish() { verify([false], only: "form") }

    @MainActor private func verify(_ languages: [Bool], only: String? = nil) {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for zh in languages {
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
            if phone { showPaiSettings(app) }
            tap(phone ? "skiff-mcp" : "skiff-rail-mcp")
            XCTAssertTrue(app.buttons["mcp-add"].waitForExistence(timeout: 5))
            XCTAssertTrue(app.staticTexts[zh ? "暂无 MCP 服务" : "No MCP servers yet"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.textFields["mcp-name"].exists)
            if UIDevice.current.userInterfaceIdiom == .pad {
                XCTAssertTrue(app.staticTexts[zh ? "暂无服务" : "No servers"].exists)
            }
            if only != "form" { snapshot("empty") }
            if only == "empty" { return }
            tap("mcp-add")
            let name = app.textFields["mcp-name"].firstMatch
            XCTAssertTrue(name.waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["mcp-save"].isEnabled)
            snapshot("form")
            if only == "form" { return }
            name.tap()
            name.typeText("Weather")
            let url = app.descendants(matching: .any)["mcp-url"].firstMatch
            // On iPad the sheet can move after typing in either field.
            func waitForStableFrame(_ element: XCUIElement) {
                var previous = CGRect.null
                let settled = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                    let frame = element.frame
                    defer { previous = frame }
                    return !frame.isEmpty && frame == previous && element.isHittable && element.isEnabled
                }, object: nil)
                XCTAssertEqual(XCTWaiter.wait(for: [settled], timeout: 8), .completed)
            }
            waitForStableFrame(url)
            url.coordinate(withNormalizedOffset: CGVector(dx: 0.8, dy: 0.5)).tap()
            let focused = XCTNSPredicateExpectation(predicate: NSPredicate(format: "hasKeyboardFocus == true"), object: url)
            XCTAssertEqual(XCTWaiter.wait(for: [focused], timeout: 5), .completed)
            let address = "https://example.org/mcp"
            url.typeText(address)
            XCTAssertEqual(url.value as? String, address)
            XCTAssertEqual(name.value as? String, "Weather")
            snapshot("address")
            let save = app.buttons["mcp-save"].firstMatch
            waitForStableFrame(save)
            save.tap()
            XCTAssertTrue(app.staticTexts["forecast"].waitForExistence(timeout: 5))
            tap("mcp-refresh")
            tap(zh ? "展开" : "Show more")
            _ = app.staticTexts[zh ? "工具已刷新" : "Tools refreshed"].waitForNonExistence(timeout: 4)
            snapshot("tools")
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            else { XCTAssertTrue(app.buttons["mcp-detail"].isHittable) }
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
            XCTAssertTrue(app.staticTexts[zh ? "暂无 MCP 服务" : "No MCP servers yet"].waitForExistence(timeout: 5))
            if phone { app.navigationBars.buttons.firstMatch.tap() } else { tap("skiff-rail-skills") }
            tap(phone ? "skiff-mcp" : "skiff-rail-mcp")
            XCTAssertTrue(app.buttons["mcp-add"].waitForExistence(timeout: 5))
            app.terminate()
        }
    }
}
