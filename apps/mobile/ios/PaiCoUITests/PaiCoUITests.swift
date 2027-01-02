import XCTest
import UIKit

@MainActor private func showTasks(_ app: XCUIApplication) {
    let phone = UIDevice.current.userInterfaceIdiom == .phone
    if phone {
        let me = app.tabBars.buttons.matching(NSPredicate(format: "label IN %@", ["我的", "Me"])).firstMatch
        XCTAssertTrue(me.waitForExistence(timeout: 12))
        if !me.isSelected { me.tap() }
    }
    let tasks = app.buttons[phone ? "skiff-profile-tasks" : "skiff-rail-tasks"].firstMatch
    XCTAssertTrue(tasks.waitForExistence(timeout: 12))
    tasks.tap()
}

@MainActor func showPaiSettings(_ app: XCUIApplication, account: Bool = false) {
    let phone = UIDevice.current.userInterfaceIdiom == .phone
    let nav = phone ? app.tabBars.buttons.matching(NSPredicate(format: "label IN %@", ["我的", "Me"])).firstMatch
                    : app.buttons["skiff-tablet-user-menu"].firstMatch
    XCTAssertTrue(nav.waitForExistence(timeout: 10))
    nav.tap()
    if !phone && !account {
        let settings = app.buttons.matching(NSPredicate(format: "label IN %@", ["设置", "Settings"])).firstMatch
        XCTAssertTrue(settings.waitForExistence(timeout: 5))
        settings.tap()
    }
    XCTAssertTrue(app.buttons[phone || account ? "skiff-account-center" : "skiff-updates"].firstMatch.waitForExistence(timeout: 8))
    XCTAssertFalse(app.buttons["skiff-token-usage"].exists)
    XCTAssertFalse(app.buttons["skiff-pai-engine"].exists)
}

@MainActor private func closePaiDetails(_ app: XCUIApplication) {
    let close = app.buttons.matching(identifier: "skiff-close-pai-details")
    XCTAssertTrue(close.firstMatch.waitForExistence(timeout: 5))
    XCTAssertEqual(close.count, 1)
    close.firstMatch.tap()
    XCTAssertTrue(close.firstMatch.waitForNonExistence(timeout: 5))
}

private extension XCTestCase {
    @MainActor func showSessions(_ app: XCUIApplication) {
        let portrait = app.buttons["skiff-chat-portrait"].firstMatch
        XCTAssertTrue(portrait.wait(for: \.isHittable, toEqual: true, timeout: 6))
        portrait.tap()
        let chats = app.segmentedControls.buttons.matching(NSPredicate(format: "label IN %@", ["会话", "Chats"])).firstMatch
        XCTAssertTrue(chats.waitForExistence(timeout: 6))
        if !chats.isSelected { chats.tap() }
        XCTAssertTrue(chats.wait(for: \.isSelected, toEqual: true, timeout: 5))
    }

    @MainActor func closePanel(_ app: XCUIApplication) {
        let close = app.buttons["skiff-close-chat-panel"].firstMatch
        XCTAssertTrue(close.waitForExistence(timeout: 5))
        close.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 5))
    }

    @MainActor func selectSession(_ app: XCUIApplication, _ id: String) {
        showSessions(app)
        let row = app.buttons["skiff-history-session-" + id].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 5), id)
        row.tap()
        XCTAssertTrue(app.buttons["skiff-close-chat-panel"].waitForNonExistence(timeout: 5))
    }

    @MainActor func assertSession(_ app: XCUIApplication, _ id: String) {
        showSessions(app)
        let row = app.buttons["skiff-history-session-" + id].firstMatch
        XCTAssertTrue(row.wait(for: \.isSelected, toEqual: true, timeout: 5), id)
        XCTAssertTrue(row.isHittable)
        closePanel(app)
    }
}

final class PaiCoUITests: XCTestCase {

    @MainActor private func stopActivity(_ app: XCUIApplication, _ id: String) {
        let stop = app.buttons["skiff-stop-" + id].firstMatch
        XCTAssertTrue(stop.waitForExistence(timeout: 5))
        stop.tap()
        let confirm = app.alerts.buttons["skiff-confirm-activity-stop"].firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5))
        confirm.tap()
        XCTAssertTrue(stop.waitForNonExistence(timeout: 5))
    }

    @MainActor func testMessageViewportAfterInformation() { checkInformationReturn(main: false) }
    @MainActor func testMainViewportAfterInformation() { checkInformationReturn(main: true) }
    @MainActor func testTopicViewportAfterInformation() { checkInformationReturn(main: false, switchTopic: true) }

    @MainActor private func checkInformationReturn(main: Bool, switchTopic: Bool = false) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); if pad { XCUIDevice.shared.orientation = original } }
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stream-resize", "--preview-en", "--preview-light"]
        if main { app.launchArguments.append("--preview-resize-main") }
        app.launch()
        let row = app.buttons[main ? "skiff-member-row-preview-bot" : "skiff-sidebar-session-preview-stream-resize"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        XCTAssertTrue(list.waitForExistence(timeout: 5))
        func roundTrip() {
            if switchTopic {
                selectSession(app, "preview-main-preview-bot")
                assertSession(app, "preview-main-preview-bot")
                selectSession(app, "preview-stream-resize")
                assertSession(app, "preview-stream-resize")
                XCTAssertTrue(list.waitForExistence(timeout: 5))
                return
            }
            let details = app.buttons["skiff-chat-member-details"].firstMatch
            details.tap()
            let information = app.scrollViews["skiff-member-info-scroll"].firstMatch
            XCTAssertTrue(information.waitForExistence(timeout: 5))
            closePaiDetails(app)
            XCTAssertTrue(information.waitForNonExistence(timeout: 5))
            XCTAssertTrue(list.exists)
        }
        list.swipeDown(velocity: .slow)
        let message = list.descendants(matching: .any)["skiff-chat-message-resize-history-24"].firstMatch
        let before = message.frame
        XCTAssertTrue(before.intersects(list.frame))
        if pad && app.frame.width == 1210 { XCTAssertEqual(list.frame.width, 874, accuracy: 1) }
        print("History before", before, list.frame)
        screenshot("History-before")
        for index in 1...3 {
            roundTrip()
            let after = message.frame
            print("History after", index, after, list.frame)
            screenshot("History-return-\(index)")
            XCTAssertTrue(after.intersects(list.frame))
            XCTAssertEqual(after.minY, before.minY, accuracy: 3)
        }
        if switchTopic { return }
        let editor = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        editor.tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        editor.typeText("Check the release")
        XCTAssertEqual(editor.value as? String, "Check the release")
        let send = app.buttons["skiff-send-message"]
        // The keyboard can exist before the composer moves out of its way.
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            keyboard.frame.intersects(app.frame) && send.isHittable && send.frame.maxY <= keyboard.frame.minY + 2
        }, object: nil)
        XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 5), .completed)
        send.tap()
        let tail = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Stream tail ")).firstMatch
        XCTAssertTrue(tail.waitForExistence(timeout: 8))
        // Read the reply and viewport from one layout pass. Streaming replaces
        // the tail text between independent accessibility queries.
        func visibleTail(_ node: XCUIElementSnapshot, in viewport: CGRect) -> Bool {
            if node.label.hasPrefix("Stream tail "), node.frame.intersects(viewport) { return true }
            return node.children.contains { visibleTail($0, in: viewport) }
        }
        for index in 1...3 {
            roundTrip()
            guard let snapshot = try? list.snapshot() else { return XCTFail("Missing message list") }
            XCTAssertTrue(visibleTail(snapshot, in: snapshot.frame))
            screenshot("Stream-return-\(index)")
        }
    }

    @MainActor func testTabletFocusMenu() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("Tablet rail") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme,
                                   "--preview-sidebar-pattern-b", "--preview-notifications", "--preview-session-switch", "--preview-running"]
            app.launch()
            let recent = app.buttons["skiff-sidebar-session-preview-recent"]
            XCTAssertTrue(recent.waitForExistence(timeout: 12))
            recent.tap()
            assertSession(app, "preview-recent")
            let avatar = app.buttons["skiff-tablet-user-menu"]
            let bell = app.buttons["skiff-notification-bell"]
            let settings = app.buttons["设置"]
            let account = app.buttons["skiff-account-center"]
            let notice = app.buttons["skiff-rail-notice"].firstMatch
            func checkCard(_ title: String, close: String) {
                let bar = app.navigationBars[title].firstMatch
                XCTAssertTrue(bar.waitForExistence(timeout: 5))
                XCTAssertTrue(app.buttons[close].isHittable)
                XCTAssertEqual(bar.frame.midX, app.frame.midX, accuracy: 6)
                XCTAssertLessThan(bar.frame.width, app.frame.width - 44)
                XCTAssertFalse(account.exists)
                XCTAssertFalse(notice.exists)
            }
            screenshot("Focus-" + theme + "-before")
            avatar.tap()
            XCTAssertTrue(settings.waitForExistence(timeout: 4))
            XCTAssertEqual(account.label, "账号")
            XCTAssertFalse(app.buttons["退出登录"].exists)
            XCTAssertFalse(app.buttons["skiff-rail-privacy"].exists)
            XCTAssertGreaterThanOrEqual(account.frame.height, 44)
            XCTAssertEqual(account.frame.maxY, settings.frame.minY, accuracy: 1)
            screenshot("Focus-" + theme + "-me")
            XCTAssertTrue(app.buttons["skiff-rail-tasks"].exists)
            XCTAssertGreaterThanOrEqual(settings.frame.minX, avatar.frame.maxX)
            XCTAssertLessThan(settings.frame.width, app.frame.width / 2)
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)).tap()
            XCTAssertTrue(settings.waitForNonExistence(timeout: 4))
            avatar.tap()
            account.tap()
            checkCard("账号中心", close: "skiff-account-close")
            XCTAssertTrue(app.buttons["skiff-account-email"].waitForExistence(timeout: 5))
            screenshot("Focus-" + theme + "-account")
            app.buttons["skiff-account-close"].tap()
            avatar.tap()
            settings.tap()
            checkCard("设置", close: "skiff-rail-close")
            if #available(iOS 18, *) {
                XCTAssertLessThanOrEqual(app.navigationBars["设置"].firstMatch.frame.width, 500)
            }
            XCTAssertTrue(app.buttons["skiff-updates"].exists)
            screenshot("Focus-" + theme + "-settings")
            app.buttons["隐私政策"].firstMatch.tap()
            XCTAssertTrue(app.navigationBars["隐私政策"].waitForExistence(timeout: 5))
            screenshot("Focus-" + theme + "-privacy")
            app.navigationBars["隐私政策"].buttons.firstMatch.tap()
            XCTAssertTrue(app.buttons["skiff-rail-close"].waitForExistence(timeout: 5))
            app.buttons["skiff-rail-close"].tap()
            avatar.tap()
            bell.tap()
            XCTAssertTrue(notice.waitForExistence(timeout: 4))
            XCTAssertFalse(account.exists)
            XCTAssertGreaterThanOrEqual(notice.frame.minX, bell.frame.maxX)
            screenshot("Focus-" + theme + "-notices")
            notice.tap()
            checkCard("通知中心", close: "skiff-notification-close")
            screenshot("Focus-" + theme + "-notice")
            app.buttons["skiff-notification-close"].tap()
            assertSession(app, "preview-recent")
            XCTAssertTrue(recent.exists)
            XCTAssertEqual(app.descendants(matching: .any)["skiff-chat-composer"].value as? String, "Status update")
            screenshot("Focus-" + theme + "-returned")
            app.terminate()
        }
    }

    @MainActor func testSessionCacheLight() { sessionCache(theme: "light") }
    @MainActor func testSessionCacheDark() { sessionCache(theme: "dark") }

    @MainActor private func sessionCache(theme: String) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); if pad { XCUIDevice.shared.orientation = original } }
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-session-cache", "--preview-zh", "--preview-" + theme]
        app.launch()
        let name = (pad ? "ipad-" : "ios-") + theme + "-"
        let row = app.buttons["skiff-member-row-preview-bot"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        func tap(_ identifier: String) {
            let button = app.buttons[identifier].firstMatch
            XCTAssertTrue(button.waitForExistence(timeout: 6), identifier)
            button.tap()
        }
        func back() { app.navigationBars.buttons.firstMatch.tap() }
        row.tap()
        let image = app.buttons["chat-attachment-image"].firstMatch
        XCTAssertTrue(image.waitForExistence(timeout: 8))
        if !pad { back() }
        if pad { tap("skiff-rail-nodes") } else { app.tabBars.buttons["设备"].tap() }
        tap("skiff-node-row-preview-ios")
        XCTAssertTrue(app.buttons["storage-entry"].waitForExistence(timeout: 6))
        screenshot(name + "device")
        tap("storage-entry")
        let clear = app.buttons["storage-clear"].firstMatch
        XCTAssertTrue(clear.waitForExistence(timeout: 6))
        XCTAssertTrue(clear.isEnabled)
        screenshot(name + "storage")
        clear.tap()
        XCTAssertFalse(clear.isEnabled)
        let toast = app.staticTexts["skiff-operation-toast"].firstMatch
        XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
        tap("storage-pai-preview-bot")
        let main = "storage-topic-preview-main-preview-bot"
        XCTAssertTrue(app.buttons[main].waitForExistence(timeout: 6))
        screenshot(name + "topics")
        tap(main)
        XCTAssertTrue(app.buttons["storage-history"].waitForExistence(timeout: 6))
        XCTAssertFalse(app.buttons["storage-clear"].isEnabled)
        screenshot(name + "detail")
        back(); back(); back()
        if !pad { back() }
        if pad { tap("skiff-rail-bots") } else {
            app.tabBars.buttons["对话"].tap()
            row.tap()
        }
        let old = app.buttons["storage-picture-placeholder"]
        XCTAssertTrue(old.waitForExistence(timeout: 6))
        screenshot(name + "placeholder")
        old.tap()
        XCTAssertTrue(image.waitForExistence(timeout: 6))
        image.tap()
        tap("attachment-more")
        XCTAssertTrue(app.buttons["下载"].firstMatch.waitForExistence(timeout: 3))
        screenshot(name + "download")
        app.coordinate(withNormalizedOffset: .init(dx: 0.5, dy: 0.6)).tap()
        tap("退出全屏")
        let menu = app.buttons["skiff-member-more"]
        if !menu.exists { tap("skiff-chat-member-details") }
        tap("skiff-member-more")
        XCTAssertTrue(app.buttons["storage-manage"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["删除话题"].firstMatch.exists)
        screenshot(name + "menu")
        tap("storage-manage")
        tap(main)
        tap("storage-history")
        let confirm = app.alerts.buttons["清空记录"]
        XCTAssertTrue(confirm.waitForExistence(timeout: 6))
        XCTAssertTrue(app.alerts.staticTexts.containing(NSPredicate(format: "label CONTAINS '长期记忆'")).firstMatch.exists)
        screenshot(name + "confirm")
        confirm.tap()
        XCTAssertTrue(confirm.waitForNonExistence(timeout: 4))
        XCTAssertFalse(app.buttons["storage-history"].isEnabled)
        screenshot(name + "cleared")
        XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
        back(); back()
        closePaiDetails(app)
        showSessions(app)
        tap("skiff-topic-actions-pattern-read")
        tap("删除话题")
        XCTAssertTrue(app.alerts.buttons["删除话题"].waitForExistence(timeout: 5))
        screenshot(name + "delete")
        app.alerts.buttons["取消"].tap()
        XCTAssertTrue(app.buttons["skiff-topic-actions-pattern-read"].waitForExistence(timeout: 4))
    }

    @MainActor func testTopicBarVisibility() throws {
        continueAfterFailure = false
        for theme in ["light", "dark"] {
            let app = XCUIApplication()
            defer { app.terminate() }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b",
                                   "--preview-topic-navigation", "--preview-zh", "--preview-" + theme]
            app.launch()
            let row = app.buttons["skiff-sidebar-session-pattern-unread"]
            XCTAssertTrue(row.waitForExistence(timeout: 15))
            row.tap()
            let portrait = app.buttons["skiff-chat-portrait"].firstMatch
            let list = app.scrollViews["skiff-chat-message-list"].firstMatch
            XCTAssertTrue(portrait.waitForExistence(timeout: 5))
            let details = app.buttons["skiff-chat-member-details"]
            let origin = portrait.frame
            XCTAssertGreaterThanOrEqual(origin.height, 44)
            XCTAssertGreaterThanOrEqual(origin.width, 44)
            XCTAssertEqual(origin.midX, list.frame.midX, accuracy: 2)
            XCTAssertLessThanOrEqual(origin.maxX, details.frame.minX)
            XCTAssertFalse(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'skiff-tablet-tab-'")).firstMatch.exists)
            for _ in 0..<3 {
                list.swipeDown(velocity: .slow)
                XCTAssertEqual(portrait.frame, origin)
                XCTAssertTrue(portrait.isHittable && details.isHittable)
            }
            assertSession(app, "pattern-unread")
            XCTAssertEqual(portrait.frame, origin)
        }
    }

    @MainActor func testTopicFirstRowAfterScroll() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-topic-navigation", "--preview-zh", "--preview-light"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-pattern-unread"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let main = app.buttons["skiff-chat-portrait"].firstMatch
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let message = list.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-chat-message-")).firstMatch
        XCTAssertTrue(main.waitForExistence(timeout: 5))
        assertSession(app, "pattern-unread")
        XCTAssertTrue(message.waitForExistence(timeout: 5))
        let top = main.frame.minY
        var previous: CGFloat?
        for n in 0...5 {
            if n > 0 { list.swipeDown(velocity: .slow) }
            XCTAssertEqual(main.frame.minY, top, accuracy: 1)
            let bottom = main.frame.maxY
            let y = message.frame.minY
            if let previous, abs(y - previous) < 1 {
                XCTAssertGreaterThanOrEqual(y - bottom, 4)
                return
            }
            previous = y
        }
        XCTFail("The first row did not settle after scrolling to the beginning")
    }

    @MainActor func testChatPortraitGestures() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b",
                               "--preview-topic-navigation", "--preview-zh", "--preview-light"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-pattern-unread"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let portrait = app.buttons["skiff-chat-portrait"].firstMatch
        XCTAssertTrue(portrait.wait(for: \.isHittable, toEqual: true, timeout: 8))
        let close = app.buttons["skiff-close-chat-panel"]
        let body = portrait.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.43))
        portrait.coordinate(withNormalizedOffset: CGVector(dx: 0.03, dy: 0.45)).tap()
        XCTAssertFalse(close.waitForExistence(timeout: 1))
        let timeline = app.scrollViews["skiff-chat-message-list"].firstMatch
        let message = timeline.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-chat-message-")).firstMatch
        XCTAssertTrue(message.waitForExistence(timeout: 5))
        let start = message.frame.minY
        for vector in [CGVector(dx: 85, dy: 4), CGVector(dx: -43, dy: 3)] {
            body.press(forDuration: 0.1, thenDragTo: body.withOffset(vector))
            XCTAssertFalse(close.waitForExistence(timeout: 1))
            XCTAssertEqual(message.frame.minY, start, accuracy: 2)
        }
        body.press(forDuration: 0.1, thenDragTo: body.withOffset(CGVector(dx: 2, dy: 145)))
        XCTAssertFalse(close.waitForExistence(timeout: 1))
        XCTAssertGreaterThan(message.frame.minY, start + 20)
        body.tap()
        XCTAssertTrue(close.waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["skiff-history-session-pattern-unread"].isSelected)
        closePanel(app)
        XCTAssertTrue(portrait.isHittable)
    }

    @MainActor func testChatPanelNewTopic() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-topic-navigation", "--preview-en", "--preview-dark"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-pattern-unread"]
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        row.tap()
        showSessions(app)
        app.buttons["skiff-new-topic"].tap()
        let confirm = app.buttons["skiff-topic-confirm"]
        XCTAssertTrue(confirm.waitForExistence(timeout: 5))
        XCTAssertFalse(confirm.isEnabled)
        let field = app.textFields["skiff-title-field"]
        field.tap()
        field.typeText("Gallery checklist")
        confirm.tap()
        XCTAssertTrue(app.buttons["skiff-close-chat-panel"].waitForNonExistence(timeout: 5))
        showSessions(app)
        let created = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Gallery checklist")).firstMatch
        XCTAssertTrue(created.wait(for: \.isSelected, toEqual: true, timeout: 5))
        XCTAssertTrue(created.isHittable)
        app.buttons["skiff-history-session-pattern-unread"].tap()
        let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        XCTAssertTrue(app.buttons["skiff-close-chat-panel"].waitForNonExistence(timeout: 5))
        XCTAssertEqual(composer.value as? String, "Draft")
    }

    @MainActor func testTopicNavigation() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        func goBack() {
            // The native back button may live in a side toolbar.
            let native = app.buttons["BackButton"]
            let back = native.exists ? native : app.navigationBars.buttons.firstMatch
            XCTAssertTrue(back.isHittable)
            back.tap()
        }
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); if pad { XCUIDevice.shared.orientation = original } }
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-topic-navigation", "--preview-zh", "--preview-light"]
        app.launch()
        let row = app.buttons["skiff-member-row-preview-bot"]
        XCTAssertTrue(app.buttons["skiff-sidebar-session-pattern-read"].waitForExistence(timeout: 15))
        XCTAssertFalse(row.label.contains("[草稿]"))
        XCTAssertFalse(app.buttons["skiff-sidebar-session-pattern-unread"].label.contains("[草稿]"))
        XCTAssertTrue(app.buttons["skiff-sidebar-session-pattern-manager-read"].label.contains("[草稿]"))
        screenshot("Topic-list")
        row.tap()
        let portrait = app.buttons["skiff-chat-portrait"]
        XCTAssertTrue(portrait.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["skiff-chat-activity"].exists)
        XCTAssertFalse(app.buttons["skiff-chat-more"].exists)
        XCTAssertFalse(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'skiff-tablet-tab-'")).firstMatch.exists)
        if !pad { XCTAssertFalse(app.tabBars.firstMatch.exists) }
        portrait.tap()
        let main = app.buttons["skiff-history-session-preview-main-preview-bot"]
        let first = app.buttons["skiff-history-session-pattern-running"]
        let last = app.buttons["skiff-history-session-pattern-read"]
        XCTAssertTrue(main.waitForExistence(timeout: 6))
        XCTAssertTrue(main.isSelected)
        XCTAssertTrue(app.segmentedControls.buttons["会话"].isSelected)
        XCTAssertFalse(app.buttons["skiff-topic-actions-preview-main-preview-bot"].exists)
        XCTAssertTrue(app.buttons["skiff-new-topic"].exists)
        XCTAssertTrue(first.waitForExistence(timeout: 5))
        XCTAssertLessThan(main.frame.maxY, first.frame.midY)
        first.tap()
        assertSession(app, "pattern-running")
        selectSession(app, "preview-main-preview-bot")
        selectSession(app, "pattern-read")
        showSessions(app)
        XCTAssertTrue(last.wait(for: \.isSelected, toEqual: true, timeout: 5))
        XCTAssertGreaterThanOrEqual(last.frame.height, 44)
        XCTAssertLessThanOrEqual(last.frame.maxX, app.buttons["skiff-topic-actions-pattern-read"].frame.minX + 1)
        screenshot("Topic-management")
        last.press(forDuration: 0.8)
        XCTAssertTrue(app.buttons["编辑话题标题"].firstMatch.waitForExistence(timeout: 4))
        app.buttons["归档"].firstMatch.tap()
        XCTAssertTrue(last.waitForNonExistence(timeout: 5))
        if app.buttons["skiff-close-chat-panel"].exists { closePanel(app) }
        assertSession(app, "preview-main-preview-bot")
        screenshot("Topic-archive-fallback")
        showSessions(app)
        app.buttons["skiff-session-archive"].tap()
        XCTAssertTrue(last.waitForExistence(timeout: 5))
        last.tap()
        XCTAssertTrue(last.waitForNonExistence(timeout: 5))
        let reactivate = app.buttons["重新激活"].firstMatch
        XCTAssertTrue(reactivate.waitForExistence(timeout: 4))
        XCTAssertFalse(app.buttons["skiff-send-message"].exists)
        screenshot("Topic-readonly")
        reactivate.tap()
        XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 4))
        if pad {
            XCUIDevice.shared.orientation = .portrait
            XCTAssertTrue(app.buttons["skiff-toggle-sidebar"].waitForExistence(timeout: 5))
            assertSession(app, "pattern-read")
            screenshot("Topic-portrait")
        }
        for id in ["read", "unread", "attention", "running"] {
            selectSession(app, "pattern-" + id)
            assertSession(app, "pattern-" + id)
        }
        selectSession(app, "preview-main-preview-bot")
        assertSession(app, "preview-main-preview-bot")
        if !pad {
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            composer.tap()
            let keyboard = app.keyboards.firstMatch
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
            XCTAssertGreaterThan(keyboard.frame.intersection(app.frame).height, 100)
            composer.typeText("Keep")
            XCTAssertLessThanOrEqual(composer.frame.maxY, keyboard.frame.minY + 2)
            screenshot("Topic-keyboard")
            goBack()
            XCTAssertFalse(row.label.contains("[草稿]"))
            app.buttons["skiff-sidebar-session-pattern-unread"].tap()
            XCTAssertTrue(portrait.waitForExistence(timeout: 4))
            XCTAssertEqual(composer.value as? String, "Draft")
            let list = app.scrollViews["skiff-chat-message-list"].firstMatch
            XCTAssertTrue(list.waitForExistence(timeout: 5))
            let top = portrait.frame.minY
            list.swipeDown(velocity: .slow)
            XCTAssertEqual(portrait.frame.minY, top, accuracy: 1)
            XCTAssertTrue(portrait.isHittable)
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertEqual(details.label, "派派详情")
            details.tap()
            XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["话题"].exists)
            screenshot("Topic-details")
            closePaiDetails(app)
            assertSession(app, "pattern-unread")
            XCTAssertEqual(composer.value as? String, "Draft")
            screenshot("Topic-returned")
            selectSession(app, "preview-main-preview-bot")
            XCTAssertEqual(composer.value as? String, "Keep")
            composer.tap()
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
            XCTAssertLessThanOrEqual(composer.frame.maxY, keyboard.frame.minY + 2)
            screenshot("Topic-drafts")
            app.terminate()
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-topic-navigation", "--preview-en", "--preview-dark"]
            app.launch()
            let unread = app.buttons["skiff-sidebar-session-pattern-unread"]
            XCTAssertTrue(unread.waitForExistence(timeout: 15))
            unread.tap()
            XCTAssertTrue(list.waitForExistence(timeout: 5))
            XCTAssertEqual(details.label, "Pai Details")
            list.swipeDown(velocity: .slow)
            screenshot("Topic-list-dark")
        }
    }

    @MainActor func testUpdateSettingsNavigation() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        app.launchArguments = ["--preview", "--ui-testing-fresh", pad ? "--preview-en" : "--preview-zh",
                               pad ? "--preview-dark" : "--preview-light"]
        app.launch()
        showPaiSettings(app)
        let entry = app.buttons["skiff-updates"].firstMatch
        XCTAssertTrue(entry.waitForExistence(timeout: 6))
        if !entry.isHittable { app.swipeUp() }
        screenshot("Updates entry")
        entry.tap()
        let toggle = app.switches["skiff-beta-updates"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 6))
        XCTAssertEqual(toggle.value as? String, "0")
        app.buttons["skiff-check-updates"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts[pad ? "Couldn’t check for updates" : "检查更新失败"].waitForExistence(timeout: 5))
        setSwitch(toggle, enabled: true)
        screenshot("Updates on")
        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        XCTAssertTrue(toggle.waitForExistence(timeout: 5))
        XCTAssertEqual(toggle.value as? String, "1")
    }

    @MainActor func testDefaultDecisionRequiresExplicitSubmission() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-light"]
        app.launch()
        let row = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-sidebar-session-")).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 12))
        row.tap()
        let submit = app.buttons["提交决定"].firstMatch
        let choice = app.buttons["同意此计划"].firstMatch
        XCTAssertTrue(submit.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["skiff-attention-bookmark"].exists)
        screenshot("Pending only")
        XCTAssertFalse(submit.isEnabled)
        choice.tap()
        XCTAssertTrue(submit.isEnabled)
        choice.tap()
        XCTAssertFalse(submit.isEnabled)
        let note = app.textFields["或输入其他决定"].firstMatch
        note.tap()
        note.typeText("Later")
        XCTAssertTrue(submit.isEnabled)
    }

    @MainActor func testSchedulesReturnToFilteredTasks() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        func button(_ id: String) -> XCUIElement { app.buttons["skiff-" + id].firstMatch }
        func back() {
            if phone { app.navigationBars.buttons.firstMatch.tap() }
        }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--preview-stage2", "--preview-task-tabs", "--ui-testing-fresh",
                                   "--preview-zh", "--preview-" + theme, "-AppleLanguages", "(zh-Hans)"]
            app.launch()
            showTasks(app)
            let prefix = (phone ? "iphone-" : "ipad-") + theme + "-"
            let filter = button("task-filter")
            let item = button("task-task-preview-release")
            XCTAssertTrue(item.waitForExistence(timeout: 8))
            XCTAssertGreaterThanOrEqual(filter.frame.height, 44)
            XCTAssertGreaterThanOrEqual(button("task-schedules").frame.height, 44)
            screenshot(prefix + "tasks")
            filter.tap()
            XCTAssertTrue(app.buttons["进行中"].firstMatch.waitForExistence(timeout: 5))
            screenshot(prefix + "filter")
            app.buttons["进行中"].firstMatch.tap()
            let query = app.textFields["skiff-task-query"].firstMatch
            query.tap()
            query.typeText("T-001\n")
            XCTAssertTrue(item.waitForExistence(timeout: 5))
            item.tap()
            XCTAssertTrue(button("task-status").waitForExistence(timeout: 5))
            screenshot(prefix + "task-detail")
            button("task-status").tap()
            XCTAssertTrue(app.buttons["待办"].firstMatch.waitForExistence(timeout: 5))
            app.buttons["待办"].firstMatch.tap()
            XCTAssertTrue(app.textFields["skiff-task-edit-title"].waitForExistence(timeout: 5))
            screenshot(prefix + "task-edit")
            app.buttons["取消"].firstMatch.tap()
            back()
            button("task-schedules").tap()
            let search = app.textFields["skiff-schedule-query"].firstMatch
            XCTAssertTrue(search.waitForExistence(timeout: 5))
            XCTAssertFalse(button("new-task").exists)
            XCTAssertTrue(app.descendants(matching: .any)["skiff-schedule-count"].firstMatch.exists)
            screenshot(prefix + "schedules")
            for id in ["active", "completed", "paused"] {
                let row = button("schedule-preview-schedule-" + id)
                XCTAssertTrue(row.waitForExistence(timeout: 5))
                row.tap()
                XCTAssertTrue(button("schedule-run-preview-schedule-" + id).waitForExistence(timeout: 5))
                XCTAssertEqual(app.switches["skiff-schedule-toggle-preview-schedule-" + id].exists, id != "completed")
                if !phone {
                    let bar = app.navigationBars.containing(.button, identifier: "skiff-schedule-delete-preview-schedule-" + id).firstMatch
                    XCTAssertLessThan(bar.buttons["关闭"].frame.midX, bar.frame.midX)
                }
                screenshot(prefix + "schedule-" + id)
                back()
            }
            let scheduleFilter = button("schedule-filter")
            scheduleFilter.tap()
            app.buttons["已暂停"].firstMatch.tap()
            search.tap()
            search.typeText("客户\n")
            XCTAssertTrue(button("schedule-preview-schedule-paused").waitForExistence(timeout: 5))
            XCTAssertFalse(button("schedule-preview-schedule-active").exists)
            button("task-ordinary").tap()
            XCTAssertTrue(query.waitForExistence(timeout: 5))
            XCTAssertEqual(query.value as? String, "T-001")
            XCTAssertTrue(filter.label.contains("进行中"))
            if !phone { XCTAssertTrue(item.isSelected) }
            screenshot(prefix + "task-return")
            button("task-schedules").tap()
            XCTAssertTrue(search.waitForExistence(timeout: 5))
            XCTAssertTrue(scheduleFilter.label.contains("已暂停"))
            XCTAssertEqual(search.value as? String, "客户")
            screenshot(prefix + "schedule-return")
            app.terminate()
        }
    }

    @MainActor func testTaskActivityLoop() {
        continueAfterFailure = false
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let app = XCUIApplication()
        defer { app.terminate() }
        for (theme, language) in [("light", "zh"), ("dark", "zh"), ("light", "en"), ("dark", "en")] {
            app.launchArguments = ["--preview", "--preview-stage2", "--preview-task-tabs", "--ui-testing-fresh",
                                   "--preview-" + language, "--preview-" + theme, "-AppleLanguages", language == "zh" ? "(zh-Hans)" : "(en)"]
            app.launch()
            func tap(_ key: String) {
                let button = app.buttons[key].firstMatch
                XCTAssertTrue(button.waitForExistence(timeout: 10), key)
                button.tap()
            }
            func capture(_ name: String) {
                RunLoop.current.run(until: Date().addingTimeInterval(0.45))
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = (phone ? "iphone-" : "ipad-") + name + "-" + theme + "-" + language
                shot.lifetime = .keepAlways
                add(shot)
            }
            if phone {
                let me = app.tabBars.buttons[language == "zh" ? "我的" : "Me"].firstMatch
                XCTAssertTrue(me.waitForExistence(timeout: 10))
                me.tap()
                XCTAssertFalse(app.buttons["skiff-profile-schedules"].exists)
                XCTAssertFalse(app.staticTexts["通知中心"].exists)
                capture("me")
            }
            showTasks(app)
            XCTAssertTrue(app.buttons["skiff-task-task-preview-release"].waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["task-source-worker-stage2-run"].exists)
            if !phone {
                XCTAssertTrue(app.staticTexts[language == "zh" ? "选择一个任务" : "Select a task"].exists)
            }
            capture("tasks")
            tap("skiff-task-task-preview-release")
            let origin = app.buttons["task-source-worker-stage2-run"].firstMatch
            XCTAssertTrue(origin.waitForExistence(timeout: 5))
            if !phone {
                let row = app.buttons["skiff-task-task-preview-release"]
                XCTAssertTrue(row.isSelected)
                XCTAssertLessThanOrEqual(row.frame.maxX, origin.frame.minX)
            }
            XCTAssertGreaterThanOrEqual(origin.frame.height, 44)
            XCTAssertGreaterThan(origin.frame.width, 240)
            XCTAssertTrue(origin.label.contains(language == "zh" ? "检查导航" : "Review navigation"))
            capture("timeline")
            tap("task-source-worker-stage2-run")
            XCTAssertTrue(app.buttons["skiff-chat-activity"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["skiff-attention-bookmark"].exists)
            capture("chat")
            tap("skiff-chat-activity")
            capture("running")
            XCTAssertTrue(app.buttons["skiff-activity-device-preview-mac"].exists)
            closePanel(app)
            tap("activity-toggle-worker-stage2-run")
            tap("activity-task-worker-stage2-run")
            capture("drawer")
            tap("task-source-worker-stage2-run")
            capture("source")
            XCTAssertTrue(app.buttons["skiff-chat-activity"].waitForExistence(timeout: 5))
            tap("skiff-chat-portrait")
            app.segmentedControls.buttons[language == "zh" ? "任务" : "Tasks"].tap()
            let current = app.buttons["skiff-task-task-preview-release"]
            XCTAssertTrue(current.waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["skiff-task-personal"].exists)
            let done = app.buttons["skiff-task-task-preview-history"]
            if !done.isHittable { current.swipeUp() }
            XCTAssertTrue(done.waitForExistence(timeout: 5))
            done.tap()
            XCTAssertTrue(app.buttons["skiff-close-chat-panel"].waitForNonExistence(timeout: 5))
            XCTAssertTrue(app.navigationBars["T-005"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons["task-source-worker-stage2-run"].exists)
            app.terminate()
        }
    }

    @MainActor func testProfileCardsAndAvatarMenu() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        for theme in ["light", "dark"] {
            let prefix = (phone ? "iphone-" : "ipad-") + theme + "-"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme,
                                   "--preview-profile"]
            app.launch()
            showPaiSettings(app, account: true)
            let center = app.buttons["skiff-account-center"].firstMatch
            XCTAssertTrue(center.exists)
            XCTAssertFalse(app.buttons["更换头像"].exists)
            screenshot(prefix + "me")
            if phone {
                app.swipeUp()
                screenshot(prefix + "preferences")
                app.swipeDown()
            }
            center.tap()
            XCTAssertTrue(app.staticTexts["暂无访问令牌"].waitForExistence(timeout: 6))
            XCTAssertTrue(app.buttons["skiff-account-nickname"].exists)
            screenshot(prefix + "account")
            app.buttons["skiff-account-avatar-menu"].firstMatch.tap()
            XCTAssertTrue(app.buttons["恢复默认头像"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertTrue(app.buttons["更换头像"].firstMatch.exists)
            screenshot(prefix + "menu")
            app.buttons["恢复默认头像"].firstMatch.tap()
            XCTAssertTrue(app.staticTexts["已恢复默认头像"].firstMatch.waitForExistence(timeout: 3))
            XCTAssertTrue(app.staticTexts["已恢复默认头像"].firstMatch.waitForNonExistence(timeout: 6))
            app.buttons["skiff-account-avatar-menu"].firstMatch.tap()
            XCTAssertTrue(app.buttons["更换头像"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertFalse(app.buttons["恢复默认头像"].exists)
            app.terminate()
        }
    }

    @MainActor func testDeviceCardMenus() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            func shot(_ name: String) {
                RunLoop.current.run(until: Date().addingTimeInterval(0.45))
                let image = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                image.name = (phone ? "iphone-" : "ipad-") + theme + "-" + name
                image.lifetime = .keepAlways
                add(image)
            }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-active-workers", "--preview-" + theme, "-AppleLanguages", "(zh-Hans)"]
            app.launch()
            let nav = app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch
            XCTAssertTrue(nav.waitForExistence(timeout: 12))
            nav.tap()
            let mac = app.buttons["skiff-node-quick-preview-mac"].firstMatch
            let linux = app.buttons["skiff-node-quick-preview-server"].firstMatch
            XCTAssertTrue(mac.waitForExistence(timeout: 6))
            XCTAssertTrue(app.buttons["skiff-node-row-preview-mac"].firstMatch.label.contains("正在执行"))
            XCTAssertTrue(app.buttons["skiff-node-row-preview-server"].firstMatch.label.contains("离线"))
            XCTAssertTrue(app.buttons["skiff-node-row-preview-ios"].firstMatch.label.contains("待命"))
            shot("list")
            linux.tap()
            XCTAssertTrue(app.buttons["移除设备"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertFalse(app.buttons["发文件"].exists || app.buttons["打开 SSH"].exists)
            shot("offline")
            app.buttons["重命名"].firstMatch.tap()
            XCTAssertTrue(app.buttons["取消"].firstMatch.waitForExistence(timeout: 5))
            app.buttons["取消"].firstMatch.tap()
            XCTAssertTrue(mac.waitForExistence(timeout: 5))
            mac.tap()
            XCTAssertTrue(app.buttons["打开 SSH"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertTrue(app.buttons["发文件"].firstMatch.exists)
            shot("online")
            app.buttons["打开 SSH"].firstMatch.tap()
            XCTAssertTrue(app.buttons["断开"].firstMatch.waitForExistence(timeout: 5))
            shot("terminal")
            app.buttons["断开"].firstMatch.tap()
            mac.tap()
            app.buttons["发文件"].firstMatch.tap()
            let files = app.descendants(matching: .any).matching(NSPredicate(format: "label IN %@", ["最近项目", "Recents", "浏览", "Browse"])).firstMatch
            XCTAssertTrue(files.waitForExistence(timeout: 6))
            shot("file")
            app.terminate()
        }
    }

    @MainActor func testAutomaticDeviceRefresh() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme]
            if theme == "dark" { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            let tab = phone ? app.tabBars.buttons["设备"].firstMatch : app.buttons["skiff-rail-nodes"].firstMatch
            XCTAssertTrue(tab.waitForExistence(timeout: 12))
            tab.tap()
            let mac = app.buttons["skiff-node-row-preview-mac"]
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["重试"].exists)
            XCTAssertFalse(app.buttons["刷新"].exists)
            func capture(_ name: String) {
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = "automatic-" + theme + "-" + name
                shot.lifetime = .keepAlways
                add(shot)
            }
            capture("devices")
            mac.tap()
            XCTAssertTrue(app.staticTexts["skiff-node-os-version"].waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts["skiff-agent-quota-preview-agy-0-percentage"].waitForExistence(timeout: 5))
            capture("detail")
            app.terminate()
        }
    }

    @MainActor func testDevicesSettingsAndMCPWithoutExtensions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            func capture(_ page: String) {
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = (phone ? "iphone-" : "ipad-") + theme + "-" + page
                shot.lifetime = .keepAlways
                add(shot)
            }
            func button(_ id: String) -> XCUIElement { app.buttons[id].firstMatch }
            func tap(_ id: String) {
                let element = button(id)
                XCTAssertTrue(element.waitForExistence(timeout: 10), id)
                element.tap()
            }
            let zh = theme == "light"
            let args = ["--preview", "--ui-testing-fresh", zh ? "--preview-zh" : "--preview-en", "--preview-" + theme,
                        "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launchArguments = args
            app.launch()
            let devices = app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch
            XCTAssertTrue(devices.waitForExistence(timeout: 12))
            devices.tap()
            XCTAssertTrue(app.buttons["skiff-node-row-preview-mac"].waitForExistence(timeout: 6))
            XCTAssertFalse(button("skiff-node-row-cloud").exists)
            XCTAssertEqual(app.buttons.matching(identifier: "skiff-node-row-preview-mac").count, 1)
            XCTAssertFalse(button("skiff-node-row-preview-browser").exists)
            capture("devices")
            tap("skiff-node-row-preview-mac")
            XCTAssertTrue(app.staticTexts["skiff-node-os-version"].waitForExistence(timeout: 8))
            capture("device-detail")
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            if !phone {
                XCTAssertLessThan(button("skiff-rail-skills").frame.minY, button("skiff-rail-mcp").frame.minY)
                tap("skiff-rail-mcp")
                XCTAssertTrue(button("mcp-add").waitForExistence(timeout: 5))
                capture("mcp")
            }
            showPaiSettings(app)
            XCTAssertFalse(button(zh ? "时区" : "Time zone").exists)
            XCTAssertFalse(button("skiff-secrets").exists)
            XCTAssertEqual(button("skiff-mcp").exists, phone)
            capture("settings")
            if phone {
                XCTAssertLessThan(button("skiff-profile-skills").frame.minY, button("skiff-mcp").frame.minY)
                tap("skiff-mcp")
                XCTAssertTrue(button("mcp-add").waitForExistence(timeout: 5))
                capture("mcp")
            }
            app.terminate()
        }
    }

    @MainActor func testMessageReaderLight() throws { try checkMessageReader("light") }
    @MainActor func testMessageReaderDark() throws { try checkMessageReader("dark") }

    @MainActor private func checkMessageReader(_ theme: String) throws {
        let file = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "reply", withExtension: "md"))
        let source = try "请逐项复核，标明需要补充的材料。🧭\n\n" + String(contentsOf: file, encoding: .utf8)
        let english = theme == "dark"
        func t(_ zh: String, _ en: String) -> String { english ? en : zh }
        let app = openMarkdownReply(t("我会把缺少的样本和复查结果分开列出。", "I’ll list missing samples and review results separately."),
                                    theme: theme, user: source)
        defer { app.terminate() }
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let count = source.unicodeScalars.count
        let button = app.buttons[t("查看全文（\(count) 字）", "Read more (\(count) characters)")].firstMatch
        let reader = app.scrollViews["skiff-message-reader"].firstMatch
        let close = app.buttons[t("关闭", "Close")].firstMatch
        func shot(_ name: String) { screenshot("reader-\(theme)-\(name)") }
        XCTAssertTrue(button.waitForExistence(timeout: 10))
        XCTAssertGreaterThanOrEqual(button.frame.height, 44 - 1e-6)
        let entry = button.frame
        shot("bubble")
        button.tap()
        XCTAssertTrue(reader.waitForExistence(timeout: 5))
        let title = reader.staticTexts["交付检查记录"].firstMatch
        XCTAssertTrue(title.isHittable)
        shot("top")
        title.press(forDuration: 0.8)
        shot("selected")
        app.navigationBars.firstMatch.tap()
        app.buttons[t("复制全文", "Copy full text")].firstMatch.tap()
        let toast = app.staticTexts["skiff-operation-toast"].firstMatch
        XCTAssertTrue(toast.waitForExistence(timeout: 3))
        XCTAssertEqual(toast.label, t("已复制", "Copied"))
        shot("copied")
        XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
        let full = app.buttons[t("全屏查看表格", "View table full screen")].firstMatch
        for _ in 0..<4 where !full.isHittable {
            reader.coordinate(withNormalizedOffset: CGVector(dx: 0.94, dy: 0.8)).press(forDuration: 0.05, thenDragTo:
                reader.coordinate(withNormalizedOffset: CGVector(dx: 0.94, dy: 0.3)), withVelocity: .slow, thenHoldForDuration: 0.15)
        }
        XCTAssertTrue(full.isHittable)
        XCTAssertTrue(reader.staticTexts["bash"].firstMatch.exists)
        full.tap()
        XCTAssertTrue(app.navigationBars[t("表格", "Table")].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["历史"].firstMatch.exists)
        shot("table")
        close.tap()
        XCTAssertTrue(reader.waitForExistence(timeout: 5))
        reader.swipeUp(velocity: .fast)
        XCTAssertTrue(reader.staticTexts["四、下一步"].firstMatch.isHittable)
        shot("end")
        close.tap()
        XCTAssertTrue(button.waitForExistence(timeout: 5))
        XCTAssertEqual(button.frame.minY, entry.minY, accuracy: 2)
        XCTAssertTrue(list.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Notes.txt")).firstMatch.exists)
        list.swipeDown(velocity: .fast)
        let retry = app.buttons[t("重试", "Retry")].firstMatch
        XCTAssertTrue(retry.isHittable && retry.isEnabled)
        let eight = "周一\n校对说明\n整理截图\n更新清单\n\n周二\n复现问题\n核对结果"
        XCTAssertTrue(list.staticTexts[eight].firstMatch.isHittable)
        let plain = eight + "\n确认交付 🧭"
        let n = plain.unicodeScalars.count
        let nine = app.buttons[t("查看全文（\(n) 字）", "Read more (\(n) characters)")].firstMatch
        XCTAssertTrue(nine.isHittable)
        // A short line must not squeeze the label to the width of the source.
        XCTAssertGreaterThanOrEqual(nine.frame.width, entry.width - 24)
        shot("boundary")
        nine.tap()
        XCTAssertTrue(reader.staticTexts[plain].firstMatch.waitForExistence(timeout: 5))
        shot("plain")
        close.tap()
        retry.tap()
        XCTAssertTrue(retry.waitForNonExistence(timeout: 5))
    }

    @MainActor func testToolStepsLight() { checkToolSteps("light") }
    @MainActor func testToolStepsDark() { checkToolSteps("dark") }

    @MainActor private func checkToolSteps(_ theme: String) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        app.launchArguments = ["--preview", "--ui-testing-fresh", phone ? "--preview-zh" : "--preview-en", "--preview-" + theme]
        app.launchEnvironment["PREVIEW_CHAT_MESSAGES"] = """
        [
          {"id":"owner","role":"user","position":1,"content":"\(phone ? "按上次的约定检查项目。" : "Check the project as agreed.")"},
          {"id":"body","role":"assistant","position":2,"content":"\(phone ? "我先核对上次的约定。" : "I'll check what we agreed.")","activity_turn_id":"turn"},
          {"id":"tools","role":"system","position":3,"session_id":"preview-main-preview-bot","created_at":"2026-12-25T03:00:00Z",
           "status":"sent","content":"","activity_turn_id":"turn","tool_steps":[
             {"id":"one","label":"搜索记忆","label_en":"Searching memory","status":"succeeded","args":"hidden"},
             {"id":"two","label":"读取技能","label_en":"Reading a skill","status":"succeeded"},
             {"id":"three","label":"查看设备","label_en":"Checking devices","status":"succeeded"}]},
          {"id":"dispatch","role":"assistant","position":4,"content":"","activity_turn_id":"turn",
           "task_card":{"id":"mac","kind":"request","created_at":"2026-12-25T03:00:01Z","created_seq":1,"from_kind":"pai",
                        "to_kind":"device","to_name":"Mac","status":"running","description":"","need_callback":true}}
        ]
        """
        app.launch()
        defer { app.terminate() }
        if phone {
            let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
        }
        let toggle = app.buttons[phone ? "共 3 步" : "3 steps"].firstMatch
        let detail = app.staticTexts[phone ? "搜索记忆" : "Searching memory"].firstMatch
        let card = app.buttons["activity-toggle-mac"].firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 12))
        XCTAssertFalse(toggle.exists)
        XCTAssertFalse(detail.exists)
        XCTAssertFalse(app.staticTexts["hidden"].exists)
        XCTAssertTrue(card.isHittable)
        XCTAssertGreaterThanOrEqual(card.frame.height, 44 - 1e-6)
        screenshot("tool-steps-\(theme)-handoff")
    }

    @MainActor func testMessageTaskSheet() {
        let theme = UIDevice.current.userInterfaceIdiom == .pad ? "dark" : "light"
        let app = openMarkdownReply("[T-031](task:T-031)\n\n[T-032 校对样张](task:T-032)",
                                    theme: theme, large: theme == "dark", taskLinks: true)
        defer { app.terminate() }
        let chat = app.scrollViews["skiff-chat-message-list"]
        let short = chat.links["task:T-031"]
        let long = chat.links["task:T-032"]
        XCTAssertTrue(short.waitForExistence(timeout: 8))
        let start = chat.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.35))
        let before = short.frame.minY
        start.press(forDuration: 0.08, thenDragTo: start.withOffset(CGVector(dx: 0, dy: 80)),
                    withVelocity: .slow, thenHoldForDuration: 0.4)
        let y = short.frame.minY
        XCTAssertGreaterThan(y, before + 20)
        short.tap()
        let close = app.buttons["message-task-close"]
        let menu = app.buttons["skiff-task-menu-sample-short"]
        XCTAssertTrue(menu.waitForExistence(timeout: 5))
        XCTAssertTrue(close.isHittable)
        func checkBar(_ code: String, menu: XCUIElement) {
            let bar = app.navigationBars.containing(.button, identifier: "message-task-close").firstMatch
            XCTAssertTrue(bar.exists)
            XCTAssertLessThan(close.frame.midX, bar.frame.midX)
            XCTAssertEqual(bar.staticTexts[code].frame.midX, bar.frame.midX, accuracy: 3)
            XCTAssertGreaterThan(menu.frame.midX, bar.frame.midX)
            XCTAssertEqual(app.buttons.matching(identifier: "message-task-close").count, 1)
        }
        checkBar("T-031", menu: menu)
        let shortTop = close.frame.minY
        screenshot("message-task-short-" + theme)
        menu.tap()
        app.buttons["编辑标题/摘要"].firstMatch.tap()
        XCTAssertTrue(app.textFields["skiff-task-edit-title"].waitForExistence(timeout: 4))
        let title = app.textFields["skiff-task-edit-title"]
        title.coordinate(withNormalizedOffset: CGVector(dx: 0.16, dy: 0.5)).tap()
        title.typeText("A")
        XCTAssertTrue((title.value as? String)?.contains("A") == true)
        app.buttons["取消"].firstMatch.tap()
        XCTAssertTrue(close.waitForExistence(timeout: 4))
        app.buttons["skiff-task-status"].tap()
        app.buttons["进行中"].firstMatch.tap()
        XCTAssertTrue(app.textFields["skiff-task-edit-title"].waitForExistence(timeout: 4))
        app.buttons["取消"].firstMatch.tap()
        XCTAssertTrue(close.waitForExistence(timeout: 4))
        close.tap()
        XCTAssertTrue(long.waitForExistence(timeout: 5))
        XCTAssertEqual(short.frame.minY, y, accuracy: 2)
        long.tap()
        XCTAssertTrue(app.buttons["skiff-task-menu-sample-long"].waitForExistence(timeout: 5))
        checkBar("T-032", menu: app.buttons["skiff-task-menu-sample-long"])
        XCTAssertLessThan(close.frame.minY, shortTop)
        screenshot("message-task-long-" + theme)
        let handle = app.buttons["message-task-grabber"]
        if handle.exists { handle.tap() } else { app.scrollViews["message-task-content"].swipeUp() }
        let row = app.buttons["task-source-sample-run"]
        for _ in 0..<10 where !row.isHittable { app.scrollViews["message-task-content"].swipeUp() }
        XCTAssertTrue(row.isHittable)
        XCTAssertTrue(row.label.contains("连接中断"))
        XCTAssertTrue(close.isHittable)
        screenshot("message-task-activity-" + theme)
        close.tap()
        XCTAssertTrue(short.waitForExistence(timeout: 5))
        XCTAssertEqual(short.frame.minY, y, accuracy: 2)
        XCTAssertEqual(app.descendants(matching: .any)["skiff-chat-composer"].firstMatch.value as? String, "草稿保留")
    }

    @MainActor func testMarkdownReplyLight() throws { try checkMarkdownReply("light") }
    @MainActor func testMarkdownReplyDark() throws { try checkMarkdownReply("dark") }
    @MainActor func testMarkdownReplyLarge() throws { try checkMarkdownReply("dark", large: true) }

    @MainActor private func openMarkdownReply(_ source: String, theme: String, large: Bool = false, user: String? = nil, taskLinks: Bool = false) -> XCUIApplication {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchEnvironment["PREVIEW_CHAT_REPLY"] = source
        app.launchEnvironment["PREVIEW_CHAT_USER"] = user
        let english = user != nil && theme == "dark"
        app.launchArguments = ["--preview", "--ui-testing-fresh", english ? "--preview-en" : "--preview-zh", "--preview-" + theme]
        if taskLinks { app.launchArguments.append("--preview-message-tasks") }
        if large { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
        app.launch()
        if UIDevice.current.userInterfaceIdiom == .phone {
            let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
        }
        return app
    }

    @MainActor func testMarkdownReplyLongHeader() {
        let column = "需要在同一行完整显示的本周全部交付模块及设备检查记录"
        let app = openMarkdownReply("## 检查范围\n\n| \(column) | 数量 |\n| --- | --- |\n| 文件 | 123 |", theme: "light")
        defer { app.terminate() }
        let header = app.staticTexts[column].firstMatch
        XCTAssertTrue(header.waitForExistence(timeout: 8))
        XCTAssertGreaterThan(header.frame.width, 280)
        XCTAssertEqual(header.frame.height, app.staticTexts["数量"].firstMatch.frame.height, accuracy: 1)
        screenshot("reply-first-section")
    }

    @MainActor private func checkMarkdownReply(_ theme: String, large: Bool = false) throws {
        let file = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "reply", withExtension: "md"))
        let app = try openMarkdownReply(String(contentsOf: file, encoding: .utf8), theme: theme, large: large)
        defer { app.terminate() }
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let title = app.staticTexts["交付检查记录"].firstMatch
        let expand = app.buttons["展开全部 12 行"].firstMatch
        let full = app.buttons["全屏查看表格"].firstMatch
        let toast = app.staticTexts["skiff-operation-toast"].firstMatch
        func shot(_ part: String) { screenshot("reply-\(large ? "large" : theme)-\(part)") }
        func copy(_ label: String) {
            let button = app.buttons[label].firstMatch
            XCTAssertTrue(button.isHittable)
            XCTAssertGreaterThanOrEqual(button.frame.height, 44 - 1e-6)
            button.tap()
            XCTAssertTrue(toast.waitForExistence(timeout: 3))
            XCTAssertEqual(toast.label, "已复制")
            shot(label)
            XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
        }
        XCTAssertTrue(expand.waitForExistence(timeout: 10))
        XCTAssertFalse(list.staticTexts["历史"].exists)
        shot("bottom")
        for _ in 0..<4 where !title.isHittable { list.swipeDown(velocity: .fast) }
        XCTAssertTrue(title.isHittable)
        shot("top")
        let code = app.buttons["复制代码"].firstMatch
        for part in 1...5 {
            if code.isHittable && code.frame.midY < list.frame.midY + 50 { break }
            list.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.81))
                .press(forDuration: 0.05, thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.25)),
                       withVelocity: .slow, thenHoldForDuration: 0.15)
            shot("middle-\(part)")
        }
        XCTAssertTrue(app.staticTexts["bash"].firstMatch.isHittable)
        let body = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "for target in web")).firstMatch
        XCTAssertGreaterThan(body.frame.height, 44, "The code block must show all three lines")
        if body.frame.maxX > code.frame.maxX {
            let start = body.frame.minX
            body.swipeLeft()
            XCTAssertLessThan(body.frame.minX, start)
            shot("code-end")
        }
        copy("复制代码")
        list.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.75))
            .press(forDuration: 0.05, thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.55)),
                   withVelocity: .slow, thenHoldForDuration: 0.15)
        copy("复制表格")
        let position = full.frame.minY
        full.tap()
        XCTAssertTrue(app.navigationBars["表格"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["历史"].exists)
        shot("full")
        if UIDevice.current.userInterfaceIdiom == .phone {
            let last = app.staticTexts["负责人"].firstMatch
            XCTAssertFalse(last.isHittable)
            app.staticTexts["通过率"].firstMatch.swipeLeft()
            XCTAssertTrue(last.isHittable)
            shot("end")
        }
        app.buttons["关闭"].firstMatch.tap()
        XCTAssertTrue(expand.waitForExistence(timeout: 5))
        XCTAssertEqual(full.frame.minY, position, accuracy: 2)
        if !expand.isHittable { list.swipeUp() }
        expand.tap()
        XCTAssertTrue(list.staticTexts["历史"].waitForExistence(timeout: 5))
        let fold = app.buttons["收起"].firstMatch
        if !fold.isHittable { list.swipeUp() }
        shot("expanded")
        fold.tap()
        XCTAssertTrue(expand.waitForExistence(timeout: 5))
        XCTAssertFalse(list.staticTexts["历史"].exists)
    }

    @MainActor func testWideTableLight() { checkWideTable("light") }
    @MainActor func testWideTableDark() { checkWideTable("dark") }

    @MainActor private func checkWideTable(_ theme: String) {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme, "--preview-long-table"]
        app.launch()
        defer { app.terminate() }
        if UIDevice.current.userInterfaceIdiom == .phone {
            let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
        }
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let expand = app.buttons["展开全部 12 行"].firstMatch
        XCTAssertTrue(expand.waitForExistence(timeout: 8))
        XCTAssertFalse(app.staticTexts["T-012"].exists)
        let full = app.buttons["全屏查看表格"].firstMatch
        if !full.isHittable { list.swipeDown() }
        XCTAssertTrue(full.isHittable)
        func checkRowSpacing() {
            let long = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "切换到窄屏")).firstMatch.frame
            let before = app.staticTexts["T-002"].firstMatch.frame
            let current = app.staticTexts["T-003"].firstMatch.frame
            let next = app.staticTexts["T-004"].firstMatch.frame
            XCTAssertGreaterThan(long.height, before.height)
            // Compare single-line labels in one column. The selectable description's AX frame includes padding.
            XCTAssertGreaterThanOrEqual(next.minY - current.minY, current.minY - before.minY + 12)
        }
        screenshot("table-" + theme + "-folded")
        checkRowSpacing()
        full.tap()
        XCTAssertTrue(app.navigationBars["表格"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["T-012"].exists)
        screenshot("table-" + theme + "-full")
        checkRowSpacing()
        if UIDevice.current.userInterfaceIdiom == .phone {
            let last = app.staticTexts["计划"].firstMatch
            XCTAssertFalse(last.isHittable)
            app.staticTexts["涉及端"].firstMatch.swipeLeft()
            XCTAssertTrue(last.isHittable)
            screenshot("table-" + theme + "-end")
        }
        app.buttons["关闭"].firstMatch.tap()
        XCTAssertTrue(expand.waitForExistence(timeout: 5))
        if !expand.isHittable { list.swipeUp() }
        expand.tap()
        XCTAssertTrue(app.staticTexts["T-012"].waitForExistence(timeout: 5))
        screenshot("table-" + theme + "-expanded")
    }

    @MainActor func testTaskTabs() {
        continueAfterFailure = false
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--preview-stage2", "--preview-task-tabs", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme, "-AppleLanguages", "(zh-Hans)"]
            app.launch()
            func capture(_ name: String) {
                RunLoop.current.run(until: Date().addingTimeInterval(0.6))
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = (phone ? "iphone-" : "ipad-") + name + "-" + theme
                shot.lifetime = .keepAlways
                add(shot)
            }
            let tabs = phone ? ["对话", "设备", "通知", "我的"].map { app.tabBars.buttons[$0].firstMatch }
                             : ["bots", "nodes", "tasks", "skills", "mcp"].map { app.buttons["skiff-rail-" + $0].firstMatch }
            XCTAssertTrue(tabs[1].waitForExistence(timeout: 15))
            let positions = tabs.map { phone ? $0.frame.midX : $0.frame.midY }
            XCTAssertEqual(positions, positions.sorted())
            if phone {
                tabs[3].tap()
                let row = app.buttons["skiff-profile-tasks"]
                XCTAssertTrue(row.waitForExistence(timeout: 5))
                XCTAssertTrue(row.label.contains("待你处理"))
                XCTAssertGreaterThanOrEqual(row.frame.height, 44)
                XCTAssertGreaterThanOrEqual(row.frame.minY, app.buttons["skiff-account-center"].frame.maxY)
                XCTAssertLessThan(row.frame.maxY, app.buttons["skiff-profile-skills"].frame.minY)
                capture("me")
            }
            showTasks(app)
            if phone { XCTAssertTrue(app.tabBars.firstMatch.waitForNonExistence(timeout: 3)) }
            XCTAssertTrue(app.buttons["skiff-task-personal"].waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["task-source-worker-stage2-run"].exists)
            if !phone {
                XCTAssertTrue(app.staticTexts["选择一个任务"].exists)
            }
            capture("tasks")
            app.buttons["skiff-task-filter"].firstMatch.tap()
            capture("filter")
            app.buttons["待规划"].firstMatch.tap()
            XCTAssertTrue(app.buttons["skiff-task-task-preview-plan"].waitForExistence(timeout: 5))
            capture("backlog")
            app.buttons["skiff-new-task"].firstMatch.tap()
            XCTAssertTrue(app.textFields["skiff-new-plan-title"].waitForExistence(timeout: 5))
            capture("create")
            app.buttons["取消"].firstMatch.tap()
            let item = app.buttons["skiff-task-task-preview-plan"].firstMatch
            XCTAssertTrue(item.waitForExistence(timeout: 8))
            let y = item.frame.midY
            item.tap()
            let close = phone ? app.navigationBars["T-006"].buttons.firstMatch : app.buttons["skiff-task-close"]
            XCTAssertTrue(close.waitForExistence(timeout: 5))
            let bar = app.navigationBars["T-006"]
            XCTAssertLessThan(close.frame.midX, bar.frame.midX)
            XCTAssertGreaterThan(bar.buttons["skiff-task-menu-task-preview-plan"].frame.midX, bar.frame.midX)
            XCTAssertEqual(app.buttons.matching(identifier: "skiff-task-close").count, phone ? 0 : 1)
            capture("detail")
            close.tap()
            XCTAssertTrue(item.waitForExistence(timeout: 5))
            XCTAssertTrue(app.buttons["skiff-task-filter"].label.contains("待规划"))
            XCTAssertEqual(item.frame.midY, y, accuracy: 2)
            capture("return-list")
            if phone {
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(app.buttons["skiff-profile-tasks"].waitForExistence(timeout: 5))
                XCTAssertTrue(app.buttons["skiff-profile-tasks"].label.contains("待你处理"))
                XCTAssertTrue(tabs[3].isSelected)
                capture("return-me")
            }
            app.terminate()
        }
    }

    @MainActor func testTaskRailKeyboard() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .pad)
        guard ProcessInfo.processInfo.environment["SKIFF_SOFTWARE_KEYBOARD"] == "1" else {
            throw XCTSkip("Disconnect the simulator hardware keyboard and set TEST_RUNNER_SKIFF_SOFTWARE_KEYBOARD=1.")
        }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        app.launchArguments = ["--preview", "--preview-stage2", "--ui-testing-fresh", "--preview-zh", "--preview-light"]
        app.launch()
        showTasks(app)
        let filter = app.buttons["skiff-task-filter"]
        filter.tap()
        app.buttons["待规划"].firstMatch.tap()
        app.buttons["skiff-new-task"].firstMatch.tap()
        XCTAssertTrue(app.textFields["skiff-new-plan-title"].waitForExistence(timeout: 5))
        app.buttons["取消"].firstMatch.tap()
        let field = app.textFields["skiff-task-query"]
        field.tap()
        for orientation in [UIDeviceOrientation.landscapeLeft, .portrait] {
            if orientation == .portrait { XCUIDevice.shared.orientation = orientation }
            let keyboard = app.keyboards.firstMatch
            let visible = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                keyboard.exists && keyboard.frame.intersection(app.frame).height > 100
            }, object: keyboard)
            let status = XCTWaiter.wait(for: [visible], timeout: 12)
            screenshot(orientation == .portrait ? "ipad-before-portrait" : "ipad-before-landscape")
            XCTAssertEqual(status, .completed)
            XCTAssertTrue(keyboard.keys.allElementsBoundByIndex.contains { $0.isHittable })
            if orientation == .landscapeLeft { field.typeText("T-006") }
            XCTAssertTrue(app.buttons["skiff-task-task-preview-plan"].waitForExistence(timeout: 5))
            XCTAssertEqual(field.value as? String, "T-006")
            XCTAssertTrue(filter.label.contains("待规划"))
            let avatar = app.buttons["skiff-tablet-user-menu"]
            let start = app.buttons["skiff-rail-mcp"].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            start.press(forDuration: 0.1, thenDragTo: start.withOffset(CGVector(dx: 0, dy: -115)))
            screenshot(orientation == .portrait ? "ipad-task-portrait" : "ipad-task-landscape")
            XCTAssertGreaterThan(keyboard.frame.intersection(app.frame).height, 100)
            XCTAssertTrue(app.buttons["skiff-notification-bell"].isHittable)
            XCTAssertTrue(avatar.isHittable)
            XCTAssertLessThanOrEqual(avatar.frame.maxY, keyboard.frame.minY)
        }
    }

    @MainActor func testNativeDeviceToolbar() {
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let previous = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = previous } }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme]
            let pending = phone && theme == "dark"
            if pending { app.launchArguments.append("--preview-notifications") }
            app.launch()
            let nodes = app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch
            XCTAssertTrue(nodes.waitForExistence(timeout: 10))
            if phone { screenshot("iphone-chats-" + theme) }
            nodes.tap()
            XCTAssertTrue(app.buttons["skiff-node-row-preview-mac"].firstMatch.waitForExistence(timeout: 6))
            for label in ["筛选", "搜索", "刷新", "Filter", "Search", "Refresh"] {
                XCTAssertFalse(app.navigationBars.buttons[label].exists)
                if !phone && !["搜索", "Search"].contains(label) {
                    XCTAssertFalse(app.buttons[label].exists)
                }
            }
            if phone {
                let bar = app.navigationBars.firstMatch
                let title = bar.staticTexts["设备"].firstMatch
                let addDevice = bar.buttons["skiff-add-device"]
                XCTAssertFalse(bar.buttons["skiff-notification-bell"].exists)
                XCTAssertEqual(bar.buttons.count, 1)
                XCTAssertEqual(title.frame.midX, app.frame.midX, accuracy: 1)
                XCTAssertGreaterThan(title.frame.width, 30)
                XCTAssertLessThan(title.frame.maxX, addDevice.frame.minX)
                screenshot("iphone-devices-" + theme)
                addDevice.tap()
                XCTAssertTrue(app.buttons["skiff-guide-computer"].waitForExistence(timeout: 5))
                screenshot("iphone-add-device-" + theme)
                app.buttons["skiff-guide-skip"].tap()
                XCTAssertTrue(addDevice.waitForExistence(timeout: 5))
                showTasks(app)
                XCTAssertTrue(app.buttons["skiff-new-task"].waitForExistence(timeout: 5))
                screenshot("iphone-tasks-" + theme)
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(app.navigationBars.staticTexts["我的"].firstMatch.waitForExistence(timeout: 5))
                XCTAssertFalse(bar.buttons["skiff-notification-bell"].exists)
                XCTAssertEqual(bar.buttons.count, 0)
                XCTAssertEqual(bar.staticTexts["我的"].frame.midX, app.frame.midX, accuracy: 1)
                screenshot("iphone-me-" + theme)
                let notifications = app.buttons["skiff-phone-tab-notifications"]
                notifications.tap()
                let content = pending ? "skiff-notification-dismiss-preview-failure" : "skiff-notifications-empty"
                XCTAssertTrue(app.descendants(matching: .any)[content].firstMatch.waitForExistence(timeout: 5))
                XCTAssertTrue(notifications.isSelected)
                screenshot("iphone-notifications-" + theme)
            } else {
                screenshot("ipad-devices-" + theme)
            }
            app.terminate()
        }
    }

    @MainActor func testDraftRemovalTargets() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-upload-fixture",
                               "--preview-image-batches", "--preview-en"]
        app.launch()
        defer { app.terminate() }
        if UIDevice.current.userInterfaceIdiom == .phone {
            let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
        }
        let add = app.buttons["skiff-composer-attachments"]
        XCTAssertTrue(add.waitForExistence(timeout: 10))
        add.tap()
        app.buttons["Choose files"].tap()
        let targets = (1...3).map { app.buttons["Remove attachment Batch-1-\($0).png"] }
        for target in targets {
            XCTAssertTrue(target.waitForExistence(timeout: 6))
            XCTAssertGreaterThanOrEqual(target.frame.width, 44)
            XCTAssertGreaterThanOrEqual(target.frame.height, 44)
            XCTAssertFalse(target.frame.intersects(add.frame))
        }
        for (a, b) in zip(targets, targets.dropFirst()) {
            XCTAssertFalse(a.frame.intersects(b.frame))
        }
        targets[1].coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.9)).tap()
        XCTAssertTrue(targets[1].waitForNonExistence(timeout: 4))
        XCTAssertTrue(targets[0].exists && targets[2].exists)
    }

    @MainActor func testConsecutiveImageSends() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-upload-fixture", "--preview-image-batches", "--preview-en", phone ? "--preview-light" : "--preview-dark"]
        app.launch()
        defer { app.terminate() }
        if phone {
            let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
        }
        let add = app.buttons["skiff-composer-attachments"]
        let history = app.scrollViews["skiff-chat-message-list"].firstMatch
        let send = app.buttons["skiff-send-message"]
        for batch in 1...2 {
            XCTAssertTrue(add.waitForExistence(timeout: 10))
            add.tap()
            app.buttons["Choose files"].tap()
            let remove = app.buttons["Remove attachment Batch-\(batch)-2.png"]
            XCTAssertTrue(remove.waitForExistence(timeout: 6))
            screenshot("Draft images \(batch)")
            remove.tap()
            XCTAssertTrue(remove.waitForNonExistence(timeout: 4))
            XCTAssertTrue(send.waitForExistence(timeout: 5))
            send.tap()
            let image = history.buttons["Batch-\(batch)-3.png"].firstMatch
            XCTAssertTrue(image.waitForExistence(timeout: 6))
            screenshot("Sent images \(batch)")
            history.swipeUp()
            let visible = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                image.exists && history.frame.intersects(image.frame)
            }, object: nil)
            XCTAssertEqual(XCTWaiter.wait(for: [visible], timeout: 4), .completed)
        }
    }

    @MainActor func testLongPaste() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in [UIDevice.current.userInterfaceIdiom == .phone ? "light" : "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh", "--preview-" + theme,
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            if UIDevice.current.userInterfaceIdiom == .phone {
                let row = app.buttons["skiff-member-row-preview-bot"].firstMatch
                XCTAssertTrue(row.waitForExistence(timeout: 12))
                row.tap()
            }
            XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 10))
            let field = app.textViews["skiff-chat-composer"].firstMatch
            field.tap()
            UIPasteboard.general.setItems([["public.utf8-plain-text": String(repeating: "文", count: 2001)]],
                                         options: [.localOnly: true, .expirationDate: Date().addingTimeInterval(30)])
            field.press(forDuration: 1)
            let paste = app.menuItems.matching(NSPredicate(format: "label IN %@", ["粘贴", "Paste"])).firstMatch
            XCTAssertTrue(paste.waitForExistence(timeout: 4))
            paste.tap()
            XCTAssertEqual(field.value as? String, String(repeating: "文", count: 2001))
            XCTAssertFalse(app.otherElements["skiff-chat-attachment-drafts"].exists)
            screenshot("long-text")
        }
    }

    @MainActor func testComposerMentions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh", "--preview-" + theme,
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            let row = app.buttons["skiff-sidebar-session-controls-reply"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 10))
            row.tap()
            let stop = app.buttons["skiff-stop-reply-controls-reply"]
            XCTAssertTrue(stop.waitForExistence(timeout: 5))
            stop.tap()
            XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 4))
            XCTAssertFalse(app.descendants(matching: .any)["skiff-chat-avatar-default"].firstMatch.exists)
            XCTAssertFalse(app.staticTexts["你"].exists)
            let field = app.textViews["skiff-chat-composer"].firstMatch
            field.tap()
            field.typeText("@")
            let member = app.buttons["skiff-mention-preview-member"]
            XCTAssertTrue(member.waitForExistence(timeout: 4))
            let manager = app.buttons["skiff-mention-preview-manager"]
            XCTAssertTrue(manager.exists)
            screenshot("controls-" + theme + "-mention")
            field.typeText("mem")
            XCTAssertTrue(manager.waitForNonExistence(timeout: 3))
            screenshot("controls-" + theme + "-filter")
            member.tap()
            XCTAssertTrue(member.waitForNonExistence(timeout: 3))
            XCTAssertEqual(field.value as? String, "@开发助手 ")
            screenshot("controls-" + theme + "-insert")
            field.typeText("ok")
            XCTAssertEqual(field.value as? String, "@开发助手 ok")
            if UIDevice.current.userInterfaceIdiom == .pad && theme == "dark" {
                field.typeText(" @")
                XCTAssertTrue(manager.waitForExistence(timeout: 4))
                field.typeKey(.downArrow, modifierFlags: [])
                XCTAssertTrue(member.wait(for: \.isSelected, toEqual: true, timeout: 4))
                field.typeKey(.tab, modifierFlags: [])
                XCTAssertTrue(manager.waitForNonExistence(timeout: 4))
                XCTAssertEqual(field.value as? String, "@开发助手 ok @开发助手 ")
            }
            app.terminate()
        }
    }

    @MainActor func testExecutionCardActions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for (lang, theme) in [("zh", "light"), ("en", "dark")] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activity-cards", "--preview-" + lang, "--preview-" + theme]
            app.launch()
            let tablet = UIDevice.current.userInterfaceIdiom == .pad
            let row = app.buttons["skiff-sidebar-session-outgoing"].firstMatch
            if !tablet && !row.waitForExistence(timeout: 3) { app.navigationBars.buttons.firstMatch.tap() }
            XCTAssertTrue(row.waitForExistence(timeout: 8))
            row.tap()
            let toggle = app.buttons["activity-toggle-run"]
            XCTAssertTrue(toggle.waitForExistence(timeout: 5))
            toggle.tap()
            let detail = app.buttons["activity-task-run"]
            XCTAssertTrue(detail.waitForExistence(timeout: 3))
            XCTAssertEqual(detail.label, lang == "zh" ? "查看动态详情" : "View activity details")
            XCTAssertTrue(app.staticTexts[lang == "zh" ? "gpt-6.3-astra · 最大" : "gpt-6.3-astra · Max"].exists)
            screenshot("execution-" + lang + "-" + theme)
            let stop = app.buttons["activity-stop-run"]
            XCTAssertTrue(stop.isHittable)
            XCTAssertGreaterThanOrEqual(detail.frame.height, 44)
            XCTAssertEqual(detail.frame.height, stop.frame.height, accuracy: 1)
            XCTAssertEqual(detail.frame.midY, stop.frame.midY, accuracy: 1)
            XCTAssertGreaterThanOrEqual(stop.frame.minX - detail.frame.maxX, 8)
            stop.tap()
            XCTAssertTrue(stop.waitForNonExistence(timeout: 4))
            XCTAssertTrue(detail.isHittable)
            detail.tap()
            XCTAssertTrue(app.staticTexts["task-expanded-run"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.staticTexts["task-expanded-receive"].exists)
            screenshot("execution-" + lang + "-located")
            app.terminate()
        }
    }


    @MainActor func testFirstPersonCards() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activity-cards", "--preview-zh", "--preview-" + theme,
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            func open(_ id: String) {
                let row = app.buttons["skiff-sidebar-session-" + id].firstMatch
                if !row.waitForExistence(timeout: 3) {
                    if UIDevice.current.userInterfaceIdiom == .pad { app.buttons["skiff-toggle-sidebar"].firstMatch.tap() }
                    else { app.navigationBars.buttons.firstMatch.tap() }
                }
                XCTAssertTrue(row.waitForExistence(timeout: 8))
                row.tap()
            }
            open("outgoing")
            let run = app.buttons["activity-toggle-run"]
            XCTAssertTrue(run.waitForExistence(timeout: 5))
            XCTAssertTrue(run.label.contains("发给 MacBook Pro"))
            XCTAssertTrue(app.buttons["activity-toggle-peer"].label.contains("发给 开发派派"))
            XCTAssertTrue(app.buttons["activity-toggle-update"].label.contains("来自 MacBook Pro"))
            XCTAssertTrue(app.buttons["activity-toggle-peer-update"].label.contains("来自 开发派派"))
            screenshot("cards-" + theme + "-send")
            let receipt = app.buttons["activity-toggle-update"]
            receipt.tap()
            XCTAssertTrue(app.staticTexts["发布资料已归档，版本和下载地址均已核对。"].waitForExistence(timeout: 4))
            screenshot("cards-" + theme + "-receipt")
            let archived = app.buttons["activity-task-update"]
            XCTAssertTrue(archived.waitForExistence(timeout: 4))
            let position = archived.frame.minY
            archived.tap()
            let expanded = app.staticTexts["task-expanded-receipt"]
            XCTAssertTrue(expanded.waitForExistence(timeout: 5))
            screenshot("cards-" + theme + "-located")
            XCTAssertTrue(app.staticTexts["校对下载地址"].firstMatch.waitForExistence(timeout: 6))
            Thread.sleep(forTimeInterval: 2)
            XCTAssertTrue(expanded.isHittable)
            let bar = app.navigationBars["T-138"]
            XCTAssertTrue(bar.exists)
            XCTAssertEqual(bar.buttons.matching(identifier: "关闭").count, 1)
            XCTAssertLessThan(bar.buttons["关闭"].frame.midX, bar.frame.midX)
            XCTAssertGreaterThan(bar.buttons["skiff-task-menu-past"].frame.midX, bar.frame.midX)
            XCTAssertEqual(bar.staticTexts["T-138"].frame.midX, bar.frame.midX, accuracy: 3)
            screenshot("cards-" + theme + "-past")
            let toggle = app.buttons["task-toggle-receipt"]
            toggle.tap()
            XCTAssertTrue(expanded.waitForNonExistence(timeout: 3))
            toggle.tap()
            XCTAssertTrue(expanded.waitForExistence(timeout: 3))
            screenshot("cards-" + theme + "-manual")
            app.navigationBars.buttons["关闭"].firstMatch.tap()
            XCTAssertTrue(archived.waitForExistence(timeout: 4))
            archived.tap()
            XCTAssertTrue(expanded.waitForExistence(timeout: 5))
            screenshot("cards-" + theme + "-relocated")
            app.navigationBars.buttons["关闭"].firstMatch.tap()
            XCTAssertTrue(archived.waitForExistence(timeout: 4))
            XCTAssertEqual(archived.frame.minY, position, accuracy: 1)
            let locate = app.buttons["activity-locate-update"]
            XCTAssertEqual(locate.label, "定位原消息")
            locate.tap()
            XCTAssertTrue(run.waitForExistence(timeout: 4))
            receipt.tap()
            app.buttons["activity-toggle-peer-update"].tap()
            XCTAssertFalse(app.buttons["activity-task-peer-update"].exists)
            app.buttons["activity-toggle-peer-update"].tap()
            run.tap()
            XCTAssertTrue(app.buttons["activity-task-run"].waitForExistence(timeout: 3))
            run.tap()
            open("incoming")
            let receive = app.buttons["activity-toggle-receive"]
            XCTAssertTrue(receive.waitForExistence(timeout: 5))
            XCTAssertTrue(receive.label.contains("来自 艾拉"))
            XCTAssertTrue(receive.label.contains("复核发布说明"))
            XCTAssertFalse(receive.label.contains("交接要点"))
            let task = app.buttons["activity-task-receive"]
            XCTAssertFalse(task.exists)
            screenshot("cards-" + theme + "-receive")
            receive.tap()
            XCTAssertTrue(task.waitForExistence(timeout: 4))
            XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'file://'")).firstMatch.exists)
            XCTAssertTrue(app.staticTexts["draft.png"].exists)
            XCTAssertFalse(app.buttons["draft.png"].exists)
            screenshot("cards-" + theme + "-expanded")
            task.tap()
            XCTAssertTrue(app.staticTexts["task-expanded-receive"].waitForExistence(timeout: 5))
            let source = app.buttons["task-source-receive"]
            XCTAssertTrue(source.waitForExistence(timeout: 5))
            XCTAssertTrue(source.label.contains("复核发布说明"))
            XCTAssertFalse(source.label.contains("通过"))
            screenshot("cards-" + theme + "-timeline")
            source.tap()
            XCTAssertTrue(source.waitForNonExistence(timeout: 4))
            XCTAssertTrue(receive.exists)
            app.terminate()
        }
    }

    @MainActor func testActivityControls() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh", "--preview-" + theme,
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            for scene in ["typing", "reply", "stream", "queue", "multi", "decision"] {
                let id = scene == "decision" ? "preview-decision" : "controls-" + scene
                if scene == "typing" && UIDevice.current.userInterfaceIdiom == .phone {
                    let bot = app.buttons["skiff-member-row-preview-bot"].firstMatch
                    XCTAssertTrue(bot.waitForExistence(timeout: 10))
                    bot.tap()
                }
                selectSession(app, id)
                let send = app.buttons["skiff-send-message"]
                let dots = app.descendants(matching: .any)["skiff-chat-thinking"]
                let stopping = ["reply", "stream", "multi", "queue"].contains(scene)
                XCTAssertTrue((stopping ? app.buttons["skiff-stop-reply-" + id] : send).waitForExistence(timeout: 5))
                XCTAssertFalse(app.staticTexts["思考中"].exists)
                XCTAssertEqual(dots.exists, ["reply", "typing", "queue", "multi"].contains(scene))
                if scene == "typing" {
                    XCTAssertTrue(send.isEnabled)
                    XCTAssertTrue(app.buttons["skiff-queue-message"].exists)
                    screenshot("controls-" + theme + "-" + scene)
                } else if scene == "reply" || scene == "stream" {
                    screenshot("controls-" + theme + "-" + scene)
                    XCTAssertTrue(app.buttons["skiff-stop-reply-" + id].exists)
                    XCTAssertFalse(app.buttons["skiff-runtime-queue"].exists)
                    if scene == "reply" {
                        app.buttons["skiff-stop-reply-" + id].tap()
                        XCTAssertTrue(send.waitForExistence(timeout: 4))
                        XCTAssertFalse(send.isEnabled)
                        XCTAssertFalse(dots.exists)
                        assertSession(app, id)
                        screenshot("controls-" + theme + "-idle")
                    }
                } else if scene == "queue" {
                    let queue = app.buttons["skiff-queue-more-next"]
                    XCTAssertTrue(queue.waitForExistence(timeout: 5))
                    XCTAssertFalse(app.buttons["skiff-runtime-queue"].exists)
                    let input = app.textViews["skiff-chat-composer"].firstMatch
                    input.tap()
                    input.typeText("Beta")
                    queue.tap()
                    screenshot("controls-" + theme + "-queue")
                    app.buttons["skiff-queue-cancel-next"].tap()
                    XCTAssertTrue(queue.waitForNonExistence(timeout: 5))
                    XCTAssertEqual(input.value as? String, "再加上下一周的安排。\nBeta")
                } else if scene == "multi" {
                    let queueTab = app.buttons["skiff-runtime-queue"]
                    let queue = app.buttons["skiff-queue-more-next"]
                    XCTAssertTrue(queue.waitForExistence(timeout: 5))
                    XCTAssertFalse(app.buttons["skiff-queue-message"].exists)
                    let history = app.scrollViews["skiff-chat-message-list"].firstMatch
                    history.swipeDown(velocity: .slow)
                    let viewport = history.frame
                    let numbered = history.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '第'"))
                    guard let row = numbered.allElementsBoundByIndex.filter({ viewport.contains($0.frame) })
                        .min(by: { abs($0.frame.midY - viewport.midY) < abs($1.frame.midY - viewport.midY) }) else {
                        return XCTFail("No visible release note")
                    }
                    let anchor = history.staticTexts[row.label].firstMatch
                    let y = anchor.frame.minY
                    screenshot("controls-" + theme + "-multi")
                    queueTab.tap()
                    XCTAssertTrue(queue.waitForNonExistence(timeout: 3))
                    XCTAssertEqual(history.frame, viewport)
                    XCTAssertEqual(anchor.frame.minY, y, accuracy: 1)
                    screenshot("controls-" + theme + "-tabs")
                    let pill = app.buttons["skiff-chat-activity"]
                    let portrait = app.buttons["skiff-chat-portrait"]
                    XCTAssertEqual(pill.label, "进行中")
                    XCTAssertGreaterThanOrEqual(pill.frame.height, 44)
                    XCTAssertEqual(pill.frame.midX, portrait.frame.midX, accuracy: 2)
                    XCTAssertFalse(app.buttons["skiff-runtime-device"].exists || app.buttons["skiff-runtime-collaboration"].exists)
                    for entry in [portrait, pill] {
                        entry.tap()
                        let device = app.buttons["skiff-stop-device-preview-mac"]
                        XCTAssertTrue(device.waitForExistence(timeout: 5))
                        XCTAssertTrue(app.segmentedControls.buttons["进行中"].isSelected)
                        XCTAssertTrue(app.buttons["skiff-stop-collaboration-order-controls-multi"].exists)
                        XCTAssertGreaterThanOrEqual(device.frame.width, 44)
                        screenshot("controls-" + theme + "-" + entry.identifier)
                        closePanel(app)
                        XCTAssertEqual(history.frame, viewport)
                        XCTAssertEqual(anchor.frame.minY, y, accuracy: 1)
                    }
                    pill.tap()
                    stopActivity(app, "collaboration-order-controls-multi")
                    closePanel(app)
                    XCTAssertTrue(pill.wait(for: \.isHittable, toEqual: true, timeout: 5))
                    XCTAssertEqual(history.frame, viewport)
                    XCTAssertEqual(anchor.frame.minY, y, accuracy: 1)
                    pill.tap()
                    stopActivity(app, "device-preview-mac")
                    closePanel(app)
                    XCTAssertFalse(pill.exists)
                    XCTAssertEqual(history.frame, viewport)
                    XCTAssertEqual(anchor.frame.minY, y, accuracy: 1)
                    XCTAssertTrue(app.buttons["skiff-stop-reply-controls-multi"].waitForExistence(timeout: 6))
                } else {
                    let choice = app.buttons["skiff-worker-decision-option-preview-decision-markdown"]
                    let submit = app.buttons["skiff-worker-decision-submit-preview-decision"]
                    XCTAssertTrue(choice.waitForExistence(timeout: 5))
                    XCTAssertFalse(submit.isEnabled)
                    choice.tap()
                    XCTAssertTrue(submit.isEnabled)
                    screenshot("controls-" + theme + "-decision")
                    let note = app.textFields["skiff-worker-decision-input-preview-decision"]
                    note.tap()
                    note.typeText("Links\n")
                    submit.tap()
                    XCTAssertTrue(submit.waitForNonExistence(timeout: 5))
                    XCTAssertTrue(app.staticTexts["Links"].waitForExistence(timeout: 4))
                    screenshot("controls-" + theme + "-done")
                }
            }
            app.terminate()
        }
    }

    @MainActor func testTimelineRuntime() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-timeline",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            let row = app.buttons["skiff-sidebar-session-preview-timeline"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
            let stop = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stop-reply-")).firstMatch
            XCTAssertTrue(stop.isHittable)
            XCTAssertTrue(app.buttons["skiff-chat-activity"].waitForExistence(timeout: 5))
            RunLoop.current.run(until: Date().addingTimeInterval(0.45))
            screenshot("timeline-active-" + theme)
            XCTAssertFalse(app.buttons["skiff-send-message"].exists)
            stop.tap()
            XCTAssertTrue(stop.waitForNonExistence(timeout: 5))
            XCTAssertFalse(app.buttons["skiff-stop-generation"].exists)
            XCTAssertFalse(app.buttons["skiff-worker-cancel-timeline-running"].exists)
            screenshot("timeline-idle-" + theme)
            app.terminate()
        }
    }

    @MainActor func testSettingsOpensAccountWithoutUsageRoute() {
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh"]
        app.launch()
        defer { app.terminate() }
        showPaiSettings(app, account: true)
        app.buttons["skiff-account-center"].firstMatch.tap()
        XCTAssertFalse(app.buttons["skiff-token-usage"].exists)
        screenshot("account-settings")
    }

    @MainActor func test664MessageCopy() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-dark",
                               "--preview-active-workers", "--preview-timestamps"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-preview-active-workers"]
        XCTAssertTrue(session.waitForExistence(timeout: 12))
        session.tap()
        let toast = app.staticTexts["skiff-operation-toast"].firstMatch
        for id in ["follow-up", "summary"] {
            let copy = app.buttons["skiff-message-copy-" + id]
            XCTAssertTrue(copy.waitForExistence(timeout: 6))
            copy.tap()
            XCTAssertTrue(toast.waitForExistence(timeout: 2))
            XCTAssertEqual(toast.label, "Copied")
            copy.tap()
            screenshot("664-message-" + id)
        }
        let top = toast.frame.minY
        app.textViews["skiff-chat-composer"].firstMatch.tap()
        XCTAssertEqual(toast.frame.minY, top)
        screenshot("664-keyboard")
        XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
        app.buttons["skiff-message-copy-summary"].tap()
        XCTAssertTrue(toast.waitForExistence(timeout: 2))
        XCTAssertEqual(toast.frame.minY, top)
    }

    @MainActor func testDisplaySettingsWithoutAppIconPicker() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        for (theme, language) in [("light", "en"), ("dark", "zh"), ("dark", "en"), ("light", "zh")] {
            let zh = language == "zh"
            let arguments = ["--ui-testing-fresh", "--preview-" + language, "--preview-" + theme]
            app.launchArguments = arguments
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-out-isolated"].firstMatch.waitForExistence(timeout: 15))
            screenshot("Brand login " + language + " " + theme)
            app.terminate()

            app.launchArguments = arguments + ["--preview"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].firstMatch.waitForExistence(timeout: 15))
            showPaiSettings(app)

            let appearance = app.buttons["skiff-appearance"].firstMatch
            XCTAssertTrue(appearance.waitForExistence(timeout: 8))
            XCTAssertTrue(appearance.isHittable)
            XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(
                format: "label == %@ OR label == %@ OR identifier BEGINSWITH %@",
                "App Icon", "应用图标", "skiff-app-icon"
            )).allElementsBoundByIndex.isEmpty)
            XCTAssertFalse(app.buttons.containing(.staticText, identifier: zh ? "时区" : "Time zone").firstMatch.exists)
            XCTAssertFalse(app.sliders["skiff-size"].exists)
            screenshot("Display settings " + language + " " + theme)
            appearance.tap()
            let slider = app.sliders["skiff-size"]
            XCTAssertTrue(slider.waitForExistence(timeout: 5))
            slider.adjust(toNormalizedSliderPosition: 1)
            XCTAssertEqual(slider.value as? String, zh ? "特大" : "Extra large")
            screenshot("Appearance " + language + " " + theme)
            let opposite = theme == "dark" ? (zh ? "浅色" : "Light") : (zh ? "深色" : "Dark")
            let choice = app.segmentedControls.buttons[opposite].firstMatch
            choice.tap()
            XCTAssertTrue(choice.wait(for: \.isSelected, toEqual: true, timeout: 5))
            screenshot("Switched " + language + " " + theme)
            app.navigationBars.buttons.element(boundBy: 0).tap()
            app.buttons["skiff-language"].tap()
            let search = app.searchFields.firstMatch
            XCTAssertTrue(search.waitForExistence(timeout: 5))
            search.tap()
            search.typeText("en")
            XCTAssertTrue(app.buttons["language-en"].exists)
            XCTAssertFalse(app.buttons["language-zh"].exists)
            screenshot("Language " + language + " " + theme)
            let english = app.buttons["language-en"].firstMatch
            english.tap()
            let selected = english.wait(for: \.isSelected, toEqual: true, timeout: 5)
            screenshot("Selected " + language + " " + theme)
            XCTAssertTrue(selected)
            app.terminate()
        }
    }

    @MainActor func testConversationDraftPreviews() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone)
        continueAfterFailure = false
        let app = XCUIApplication()
        for (lang, theme) in [("en", "light"), ("zh", "dark"), ("zh", "light"), ("en", "dark")] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse",
                                   "--preview-" + lang, "--preview-" + theme]
            app.launch()
            let row = app.buttons["skiff-sidebar-session-pattern-review"]
            XCTAssertTrue(row.waitForExistence(timeout: 12))
            row.tap()
            let input = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            input.tap()
            let text = "Align mobile toast position across devices"
            input.typeText(text)
            let label = lang == "zh" ? "草稿" : "Draft"
            let title = app.navigationBars.firstMatch
            XCTAssertTrue(title.exists)
            XCTAssertFalse(title.label.contains(label))
            let scene = "ios-" + lang + "-" + theme
            screenshot(scene + "-chat")
            showSessions(app)
            let record = app.buttons["skiff-history-session-pattern-review"]
            XCTAssertTrue(record.waitForExistence(timeout: 8))
            XCTAssertTrue(record.isSelected)
            XCTAssertFalse(record.label.contains(text))
            XCTAssertFalse(record.label.contains(label))
            screenshot(scene + "-history")
            closePanel(app)
            XCTAssertEqual(input.value as? String, text)
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(row.waitForExistence(timeout: 8))
            XCTAssertFalse(row.label.contains("[\(label)] " + text))
            screenshot(scene + "-list")
            row.tap()
            XCTAssertEqual(input.value as? String, text)
            app.terminate()
        }
    }

    @MainActor func testResumeDraftFromMemberWithHistory() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (theme, lang) in [("light", "en"), ("dark", "zh")] {
            let label = lang == "en" ? "Draft" : "草稿"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse",
                                   "--preview-" + lang, "--preview-" + theme]
            app.launch()
            let history = app.buttons["skiff-sidebar-session-pattern-hello"]
            let member = app.descendants(matching: .any)["skiff-member-row-preview-bot"]
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            let back = app.navigationBars.buttons.firstMatch
            let plus = app.buttons["skiff-chat-new-conversation"]
            XCTAssertTrue(history.waitForExistence(timeout: 12))
            history.tap()
            composer.tap()
            composer.typeText("History text")
            XCTAssertFalse(plus.exists)
            if phone { back.tap() }
            member.tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            XCTAssertNotEqual(composer.value as? String, "History text")
            composer.tap()
            composer.typeText("Draft text")
            XCTAssertFalse(plus.exists)
            XCTAssertEqual(composer.value as? String, "Draft text")
            if phone {
                back.tap()
                showTasks(app)
                back.tap()
                for tab in ["nodes", "notifications", "me", "bots"] {
                    app.buttons["skiff-phone-tab-" + tab].tap()
                }
            }
            XCTAssertFalse(member.label.contains(label))
            XCTAssertFalse(history.label.contains("[\(label)] History text"))
            app.buttons["skiff-sidebar-session-pattern-intro"].tap()
            if phone { back.tap() }
            XCTAssertFalse(app.buttons["skiff-compose-preview-bot"].exists)
            member.tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            XCTAssertEqual(composer.value as? String, "Draft text")
            screenshot("Resume draft " + theme)
            if phone { back.tap() }
            history.tap()
            XCTAssertEqual(composer.value as? String, "History text")
            app.terminate()
        }
    }

    @MainActor func testUnusedChatDraftNavigation() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing", "--ui-testing-fresh", "--preview-en", "--preview-" + theme,
                                   "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let empty = app.buttons["skiff-member-row-preview-member"]
            let composer = app.descendants(matching: .any)["skiff-chat-composer"]
            let plus = app.buttons["skiff-chat-new-conversation"]
            let sidebar = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-sidebar-session-"))
            let tabs = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-tablet-tab-"))
            XCTAssertTrue(sidebar.firstMatch.waitForExistence(timeout: 8))
            let originalCount = sidebar.count
            let originalSession = try XCTUnwrap(sidebar.allElementsBoundByIndex.first?.identifier)
            empty.tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            let main = "preview-main-preview-member"
            XCTAssertEqual(tabs.count, 0)
            screenshot("Unused draft " + theme)
            if theme == "light" {
                app.buttons["skiff-composer-attachments"].tap()
                let photos = app.buttons["Choose photos"].firstMatch
                XCTAssertTrue(photos.waitForExistence(timeout: 8))
                photos.tap()
                let cancel = app.buttons["Cancel"].firstMatch
                XCTAssertTrue(cancel.waitForExistence(timeout: 8))
                cancel.tap()
                XCTAssertTrue(composer.waitForExistence(timeout: 8))
                XCTAssertFalse(app.descendants(matching: .any)["skiff-chat-attachment-drafts"].exists)
                assertSession(app, main)
            }
            composer.tap()
            composer.typeText("Retain this text")
            XCTAssertFalse(plus.exists)
            XCTAssertEqual(composer.value as? String, "Retain this text")
            if !phone {
                XCTAssertFalse(app.buttons["skiff-chat-portrait"].label.contains("Draft"))
                XCTAssertEqual(sidebar.count, originalCount)
                app.buttons[originalSession].tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
                empty.tap()
                assertSession(app, main)
                XCTAssertEqual(composer.value as? String, "Retain this text")
            }
            showSessions(app)
            XCTAssertTrue(app.buttons["skiff-new-topic"].waitForExistence(timeout: 8))
            let sessions = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-history-session-"))
            XCTAssertEqual(sessions.count, 1)
            XCTAssertTrue(app.buttons["skiff-history-session-" + main].isSelected)
            screenshot("No draft in topics " + theme)
            closePanel(app)
            if phone {
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(empty.waitForExistence(timeout: 8))
                XCTAssertEqual(empty.label, "Developer")
                XCTAssertEqual(sidebar.count, originalCount)
                empty.tap()
                XCTAssertTrue(composer.waitForExistence(timeout: 8))
                XCTAssertEqual(composer.value as? String, "Retain this text")
            }
            app.terminate()
        }
    }
    @MainActor func testCompactChatDrawer() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad compact window") }
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-columns-workbench", "--preview-dark",
                               "--preview-sidebar-pattern-b", "--preview-notifications", "--preview-session-switch", "--preview-running"]
        app.launch()
        let window = app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"]
        XCTAssertTrue(window.waitForExistence(timeout: 15))
        let toggle = app.buttons["skiff-toggle-sidebar"]
        let recent = app.buttons["skiff-sidebar-session-preview-recent"]
        XCTAssertTrue(recent.waitForExistence(timeout: 5))
        recent.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        XCTAssertTrue(list.waitForExistence(timeout: 5))
        XCTAssertTrue(recent.isHittable)
        XCTAssertLessThanOrEqual(recent.frame.maxX, list.frame.minX)
        XCTAssertEqual(list.frame.width, 669 - 50 - 204, accuracy: 1)
        XCTAssertEqual(list.frame.minX - app.buttons["skiff-rail-bots"].frame.midX, 204 + 25, accuracy: 2)
        screenshot("Chat-compact-columns")
        let portrait = app.buttons["skiff-chat-portrait"]
        assertSession(app, "preview-recent")
        XCTAssertEqual(portrait.frame.midX, list.frame.midX, accuracy: 2)
        XCTAssertLessThanOrEqual(portrait.frame.maxX, app.buttons["skiff-chat-member-details"].frame.minX)
        toggle.tap()
        XCTAssertTrue(recent.waitForNonExistence(timeout: 5))
        XCTAssertEqual(list.frame.width, 669 - 50, accuracy: 1)
        XCTAssertEqual(portrait.frame.midX, list.frame.midX, accuracy: 2)
        assertSession(app, "preview-recent")
        screenshot("Chat-compact-selected")
        selectSession(app, "preview-main-preview-bot")
        assertSession(app, "preview-main-preview-bot")
        toggle.tap()
        XCTAssertTrue(recent.waitForExistence(timeout: 5))
        recent.tap()
        assertSession(app, "preview-recent")
        XCTAssertEqual(app.descendants(matching: .any)["skiff-chat-composer"].value as? String, "Status update")
    }

    @MainActor func testCompactInspectorBack() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad compact window") }
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-compact-workbench", "--preview-light",
                               "--preview-zh", "--preview-notifications", "--preview-session-switch", "--preview-running"]
        app.launch()
        defer { app.terminate() }
        let recent = app.buttons["skiff-sidebar-session-preview-recent"]
        XCTAssertTrue(recent.waitForExistence(timeout: 15))
        XCTAssertFalse(app.buttons["skiff-toggle-sidebar"].exists)
        recent.tap()
        app.buttons["skiff-chat-member-details"].tap()
        let more = app.buttons["skiff-member-more"]
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        let editor = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        XCTAssertFalse(editor.isHittable)
        let bar = app.navigationBars.containing(.button, identifier: "skiff-close-pai-details").firstMatch
        XCTAssertLessThan(bar.buttons["skiff-close-pai-details"].frame.midX, bar.frame.midX)
        XCTAssertGreaterThan(bar.buttons["skiff-member-more"].frame.midX, bar.frame.midX)
        screenshot("Inspector-compact")
        closePaiDetails(app)
        XCTAssertTrue(more.waitForNonExistence(timeout: 5))
        XCTAssertEqual(editor.value as? String, "Status update")
        assertSession(app, "preview-recent")
    }

    @MainActor func testInspectorMaterial() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad inspector") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        for (lang, theme) in [("zh", "dark"), ("en", "light")] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stream-resize", "--preview-" + lang, "--preview-" + theme]
            app.launch()
            let row = app.buttons["skiff-sidebar-session-preview-stream-resize"]
            XCTAssertTrue(row.waitForExistence(timeout: 15))
            row.tap()
            let list = app.scrollViews["skiff-chat-message-list"].firstMatch
            let details = app.buttons["skiff-chat-member-details"]
            let more = app.buttons["skiff-member-more"]
            XCTAssertTrue(list.waitForExistence(timeout: 5))
            details.tap()
            XCTAssertTrue(more.waitForExistence(timeout: 5))
            screenshot("Inspector-" + theme + "-open")
            app.scrollViews["skiff-member-info-scroll"].firstMatch.swipeUp()
            XCTAssertTrue(app.buttons["skiff-close-pai-details"].isHittable)
            screenshot("Inspector-" + theme + "-scroll")
            closePaiDetails(app)
            XCTAssertTrue(more.waitForNonExistence(timeout: 4))
            details.tap()
            XCTAssertTrue(more.waitForExistence(timeout: 5))
            XCTAssertTrue(more.isHittable)
            screenshot("Inspector-" + theme + "-reopen")
            app.terminate()
        }
    }

    @MainActor func testInlineInspector() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad inspector") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stream-resize", "--preview-en", "--preview-dark"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-preview-stream-resize"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let editor = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        let details = app.buttons["skiff-chat-member-details"]
        let more = app.buttons["skiff-member-more"]
        XCTAssertTrue(list.waitForExistence(timeout: 8))
        let full = list.frame.width
        details.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        screenshot("Inspector-landscape")
        if app.frame.width == 1210 { XCTAssertEqual(full, 874, accuracy: 1) }
        let info = app.scrollViews["skiff-member-info-scroll"].firstMatch
        XCTAssertEqual(info.frame.maxX, app.frame.maxX, accuracy: 1)
        XCTAssertEqual(info.frame.width, 304, accuracy: 1)
        XCTAssertEqual(list.frame.width, full - 304, accuracy: 1)
        XCTAssertLessThanOrEqual(list.frame.maxX, info.frame.minX + 1)
        XCTAssertTrue(more.isHittable)
        XCTAssertTrue(editor.isHittable)
        XCTAssertTrue(row.isHittable)
        let toggle = app.buttons["skiff-toggle-sidebar"]
        toggle.tap()
        XCTAssertTrue(row.waitForNonExistence(timeout: 4))
        XCTAssertTrue(info.isHittable)
        XCTAssertGreaterThan(list.frame.width, full - 304)
        toggle.tap()
        XCTAssertTrue(row.waitForExistence(timeout: 4))
        XCTAssertEqual(list.frame.width, full - 304, accuracy: 1)
        closePaiDetails(app)
        XCTAssertEqual(list.frame.width, full, accuracy: 1)
        list.swipeDown()
        editor.tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        screenshot("Inspector-before-scroll")
        let start = app.buttons["skiff-rail-mcp"].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        start.press(forDuration: 0.1, thenDragTo: start.withOffset(CGVector(dx: 0, dy: -115)))
        screenshot("Inspector-keyboard")
        let account = app.buttons["skiff-tablet-user-menu"]
        XCTAssertTrue(account.isHittable)
        XCTAssertLessThanOrEqual(account.frame.maxY, keyboard.frame.minY)
        editor.typeText("Keep this draft")
        details.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        closePaiDetails(app)
        XCTAssertEqual(list.frame.width, full, accuracy: 1)
        XCTAssertEqual(editor.value as? String, "Keep this draft")
        editor.tap()
        editor.typeText("!")
        details.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Topics"].exists)
        XCUIDevice.shared.orientation = .portrait
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        XCTAssertEqual(app.buttons.matching(identifier: "skiff-close-pai-details").count, 1)
        XCTAssertFalse(editor.isHittable)
        screenshot("Inspector-portrait")
        closePaiDetails(app)
        showSessions(app)
        let selected = app.buttons["skiff-history-session-preview-stream-resize"]
        XCTAssertTrue(selected.waitForExistence(timeout: 5))
        XCTAssertTrue(selected.isSelected)
        screenshot("Inspector-history")
        selected.tap()
        XCTAssertTrue(selected.waitForNonExistence(timeout: 5))
        XCTAssertTrue(row.isHittable)
        assertSession(app, "preview-stream-resize")
        XCTAssertEqual(editor.value as? String, "Keep this draft!")
        XCUIDevice.shared.orientation = .landscapeLeft
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        XCTAssertEqual(list.frame.width, full, accuracy: 1)
        XCTAssertFalse(app.buttons["skiff-close-pai-details"].exists)

        editor.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        app.buttons["skiff-send-message"].tap()
        let tail = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Stream tail ")).firstMatch
        XCTAssertTrue(tail.waitForExistence(timeout: 8))
        let first = tail.label
        details.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        closePaiDetails(app)
        let growing = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label != %@", first), object: tail)
        XCTAssertEqual(XCTWaiter.wait(for: [growing], timeout: 8), .completed)
        XCTAssertEqual(list.frame.width, full, accuracy: 1)
        XCTAssertTrue(list.frame.intersects(tail.frame))
        screenshot("Inspector-stream")
    }

    @MainActor func testArchivedTopicsAcrossDetailModes() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("Resizable window") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b",
                               "--preview-topic-navigation", "--preview-en", "--preview-dark"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-pattern-unread"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        row.tap()
        let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 5))
        XCTAssertEqual(composer.value as? String, "Draft")
        let close = app.buttons.matching(identifier: "skiff-close-pai-details")
        XCTAssertEqual(close.count, 0)
        showSessions(app)
        let other = app.buttons["skiff-history-session-pattern-read"]
        let current = app.buttons["skiff-history-session-pattern-unread"]
        XCTAssertTrue(other.waitForExistence(timeout: 5))
        XCTAssertTrue(current.isSelected)
        app.buttons["skiff-topic-actions-pattern-read"].tap()
        app.buttons["Archive"].firstMatch.tap()
        XCTAssertTrue(other.waitForNonExistence(timeout: 5))
        app.buttons["skiff-session-archive"].tap()
        XCTAssertTrue(other.waitForExistence(timeout: 5))
        XCTAssertFalse(current.exists)
        for (step, orientation) in [UIDeviceOrientation.landscapeLeft, .portrait, .landscapeLeft, .portrait].enumerated() {
            XCUIDevice.shared.orientation = orientation
            let archived = app.navigationBars["Archived"].firstMatch
            XCTAssertTrue(archived.waitForExistence(timeout: 5))
            XCTAssertTrue(other.isHittable)
            XCTAssertFalse(current.exists)
            XCTAssertFalse(row.isHittable)
            screenshot("Archived-\(step)")
        }
        app.navigationBars["Archived"].buttons.firstMatch.tap()
        XCTAssertTrue(current.waitForExistence(timeout: 5))
        XCTAssertTrue(current.isSelected)
        closePanel(app)
        XCUIDevice.shared.orientation = .landscapeLeft
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        assertSession(app, "pattern-unread")
        XCTAssertEqual(composer.value as? String, "Draft")
        XCTAssertEqual(close.count, 0)
    }

    @MainActor func testDetailsPreserveEditorAcrossResize() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("Resizable window") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .landscapeLeft
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse", "--preview-en", "--preview-light"]
        app.launch()
        let topic = app.buttons["skiff-sidebar-session-pattern-review"]
        XCTAssertTrue(topic.waitForExistence(timeout: 10))
        topic.tap()
        app.buttons["skiff-chat-member-details"].tap()
        let close = app.buttons.matching(identifier: "skiff-close-pai-details")
        let more = app.buttons["skiff-member-more"]
        for orientation in [UIDeviceOrientation.portrait, .landscapeLeft] {
            XCTAssertTrue(more.waitForExistence(timeout: 5))
            more.tap()
            app.buttons["Rename"].firstMatch.tap()
            let field = app.textFields["skiff-edit-member-name"]
            XCTAssertTrue(field.waitForExistence(timeout: 5))
            field.tap()
            field.typeText("XYZ")
            let value = try XCTUnwrap(field.value as? String)
            XCTAssertTrue(value.contains("XYZ"))
            XCUIDevice.shared.orientation = orientation
            XCTAssertEqual(field.value as? String, value)
            screenshot("Editor-\(orientation.rawValue)")
            app.buttons["Cancel"].firstMatch.tap()
            XCTAssertTrue(field.waitForNonExistence(timeout: 5))
            let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                more.isHittable && close.count == 1 && topic.isHittable == (orientation == .landscapeLeft)
            }, object: nil)
            XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 5), .completed)
            screenshot("Editor-return-\(orientation.rawValue)")
        }
        closePaiDetails(app)
        assertSession(app, "pattern-review")
    }

    @MainActor func testChatSplitReadingProgress() throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("Phone to split navigation") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-controls-multi"].firstMatch
        XCTAssertTrue(session.waitForExistence(timeout: 10))
        session.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let tail = list.descendants(matching: .any)["skiff-chat-thinking"].firstMatch
        XCTAssertTrue(tail.waitForExistence(timeout: 5))
        let gap = list.frame.maxY - tail.frame.maxY
        XCTAssertTrue(list.frame.contains(tail.frame))
        for _ in 0..<2 {
            list.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.28)).press(forDuration: 0.08,
                thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.86)),
                withVelocity: .slow, thenHoldForDuration: 0.15)
        }
        XCTAssertTrue(!tail.exists || tail.frame.minY > list.frame.maxY)
        XCUIDevice.shared.orientation = .landscapeLeft
        XCTAssertTrue(app.buttons["skiff-toggle-sidebar"].waitForExistence(timeout: 5))
        XCTAssertTrue(!tail.exists || tail.frame.minY > list.frame.maxY)
        for _ in 0..<5 {
            list.swipeUp(velocity: .fast)
            if tail.exists, abs(list.frame.maxY - tail.frame.maxY - gap) < 2 { break }
        }
        XCTAssertEqual(list.frame.maxY - tail.frame.maxY, gap, accuracy: 2)
        XCUIDevice.shared.orientation = .portrait
        XCTAssertLessThan(app.frame.width, app.frame.height)
        XCTAssertTrue(tail.waitForExistence(timeout: 5))
        XCTAssertEqual(list.frame.maxY - tail.frame.maxY, gap, accuracy: 2)
    }

    @MainActor func testChatFirstRowOnRotation() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-controls-multi"].firstMatch
        XCTAssertTrue(session.waitForExistence(timeout: 12))
        session.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let pill = app.buttons["skiff-chat-activity"].firstMatch
        let first = list.staticTexts["第1 项的发布说明核对好了吗？"].firstMatch
        XCTAssertTrue(pill.waitForExistence(timeout: 6))
        var startGap: CGFloat?
        for _ in 0..<6 {
            let before = first.exists ? first.frame.minY : nil
            list.swipeDown()
            if let before, first.exists, abs(first.frame.minY - before) <= 1, first.frame.minY >= pill.frame.maxY {
                startGap = first.frame.minY - pill.frame.maxY
                break
            }
        }
        guard let gap = startGap else { return XCTFail("First question did not settle below the pill") }
        XCTAssertLessThan(gap, first.frame.height)
        for orientation: UIDeviceOrientation in [.landscapeLeft, .portrait] {
            XCUIDevice.shared.orientation = orientation
            XCTAssertEqual(app.frame.width > app.frame.height, orientation.isLandscape)
            XCTAssertTrue(first.waitForExistence(timeout: 5))
            XCTAssertTrue(list.frame.contains(first.frame))
            XCTAssertEqual(first.frame.minY - pill.frame.maxY, gap, accuracy: 1)
        }
    }

    @MainActor func testChatLandscapeDetails() throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone landscape split") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-activities", "--preview-zh"]
        app.launch()
        let bot = app.buttons["skiff-member-row-preview-bot"].firstMatch
        XCTAssertTrue(bot.waitForExistence(timeout: 10))
        bot.tap()
        selectSession(app, "controls-multi")
        XCUIDevice.shared.orientation = .landscapeLeft
        let toggle = app.buttons["skiff-toggle-sidebar"]
        let details = app.buttons["skiff-chat-member-details"]
        let portrait = app.buttons["skiff-chat-portrait"]
        let pill = app.buttons["skiff-chat-activity"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 5))
        XCTAssertTrue(pill.waitForExistence(timeout: 5))
        XCTAssertEqual(pill.frame.midX, portrait.frame.midX, accuracy: 2)
        XCTAssertGreaterThanOrEqual(details.frame.intersection(app.frame).height, 44)
        details.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()
        XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
        closePaiDetails(app)
        toggle.tap()
        XCTAssertTrue(app.buttons["skiff-add-member"].waitForNonExistence(timeout: 4))
        XCTAssertGreaterThanOrEqual(toggle.frame.intersection(app.frame).height, 44)
        XCTAssertEqual(toggle.frame.midY, details.frame.midY, accuracy: 1)
    }

    @MainActor func testChatSidebarAndTabTargets() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad conversation panel") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        for theme in ["light", "dark"] {
            XCUIDevice.shared.orientation = .landscapeLeft
            // Seed distinct timestamps so pattern-attention is among the four recent topics.
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-session-switch",
                                   "--preview-topic-navigation",
                                   "--preview-sidebar-pattern-b", "--preview-zh", "--preview-" + theme]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let toggle = app.buttons["skiff-toggle-sidebar"]
            let plus = app.buttons["skiff-add-member"]
            let recent = app.buttons["skiff-sidebar-session-preview-recent"]
            XCTAssertTrue(recent.waitForExistence(timeout: 8))
            XCTAssertTrue(app.buttons["skiff-global-search"].isHittable)
            XCTAssertFalse(app.buttons["筛选派派"].exists)
            XCTAssertLessThanOrEqual(app.staticTexts["skiff-workspace-title"].frame.maxX, plus.frame.minX)
            XCTAssertLessThanOrEqual(toggle.frame.maxX, app.staticTexts["skiff-workspace-title"].frame.minX)
            recent.tap()
            let portrait = app.buttons["skiff-chat-portrait"]
            XCTAssertTrue(portrait.waitForExistence(timeout: 5))
            for button in [plus, toggle, portrait, app.buttons["skiff-chat-member-details"]] {
                XCTAssertGreaterThanOrEqual(button.frame.height, 44)
                XCTAssertGreaterThanOrEqual(button.frame.width, 44)
            }
            showSessions(app)
            let main = app.buttons["skiff-history-session-preview-main-preview-bot"]
            let tab = app.buttons["skiff-history-session-preview-recent"]
            XCTAssertTrue(tab.waitForExistence(timeout: 5))
            XCTAssertTrue(tab.isSelected)
            XCTAssertLessThanOrEqual(main.frame.maxY, tab.frame.minY + 1)
            XCTAssertFalse(app.buttons["skiff-topic-actions-preview-main-preview-bot"].exists)
            XCTAssertTrue(app.buttons["skiff-history-session-pattern-attention"].exists)
            closePanel(app)
            screenshot("Chat-wide-" + theme)
            toggle.tap()
            XCTAssertTrue(plus.waitForNonExistence(timeout: 4))
            assertSession(app, "preview-recent")
            XCUIDevice.shared.orientation = .portrait
            XCTAssertLessThan(app.frame.width, app.frame.height)
            XCTAssertTrue(portrait.isHittable)
            screenshot("Chat-portrait-" + theme)
            selectSession(app, "preview-main-preview-bot")
            assertSession(app, "preview-main-preview-bot")
            XCTAssertFalse(app.buttons["skiff-chat-more"].exists)
            XCTAssertFalse(app.buttons["skiff-chat-new-conversation"].exists)
            toggle.tap()
            XCTAssertTrue(plus.waitForExistence(timeout: 4))
            recent.tap()
            assertSession(app, "preview-recent")
            app.terminate()
        }
    }

    @MainActor func testSidebarB2SparseReadOnlyAppearance() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse", "--preview-zh", "--preview-" + theme,
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let rows = app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-member-row-"))
            let secretary = app.descendants(matching: .any)["skiff-member-row-preview-bot"]
            let empty = app.buttons["skiff-member-row-preview-manager"]
            let hello = app.buttons["skiff-sidebar-session-pattern-hello"]
            let intro = app.buttons["skiff-sidebar-session-pattern-intro"]
            let title = phone ? app.navigationBars.firstMatch : app.staticTexts["skiff-workspace-title"]
            XCTAssertTrue(secretary.waitForExistence(timeout: 10))
            XCTAssertEqual(rows.count, 3)
            XCTAssertEqual(secretary.label, "艾拉")
            XCTAssertEqual(empty.label, "交付助手")
            XCTAssertNotEqual(empty.value as? String, "新建会话")
            XCTAssertFalse(app.buttons["skiff-compose-preview-manager"].exists)
            XCTAssertTrue(hello.waitForExistence(timeout: 5))
            XCTAssertTrue(intro.waitForExistence(timeout: 5))
            XCTAssertEqual(hello.value as? String, "已完成，已读")
            XCTAssertEqual(intro.value as? String, "已完成，已读")
            XCTAssertTrue(title.exists)
            if !phone { XCTAssertLessThanOrEqual(app.buttons["skiff-toggle-sidebar"].frame.maxX, title.frame.minX) }
            XCTAssertEqual(hello.frame.minX - secretary.frame.minX, 0, accuracy: 1.5)
            let first = app.buttons["skiff-sidebar-session-pattern-review"]
            let second = app.buttons["skiff-sidebar-session-pattern-progress"]
            XCTAssertLessThan(first.frame.minY, second.frame.minY)
            XCTAssertLessThan(hello.frame.minY, first.frame.minY)
            screenshot("Flat list " + theme)
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            func back() {
                if phone { app.navigationBars.buttons.firstMatch.tap() }
                XCTAssertTrue(secretary.waitForExistence(timeout: 5))
            }
            first.tap()
            composer.tap()
            composer.typeText("Review")
            back()
            second.tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 5))
            XCTAssertNotEqual(composer.value as? String, "Review")
            back()
            // The whole heading always opens Main, including the former trailing action.
            for offset in [15.0, 49.0, secretary.frame.width - 10] {
                secretary.coordinate(withNormalizedOffset: CGVector(dx: offset / secretary.frame.width, dy: 0.5)).tap()
                XCTAssertTrue(composer.waitForExistence(timeout: 5))
                XCTAssertNotEqual(composer.value as? String, "Review")
                if phone { back() }
            }
            if !phone {
                secretary.tap()
                assertSession(app, "preview-main-preview-bot")
                XCTAssertFalse(app.keyboards.firstMatch.exists)
            }
            app.buttons["skiff-member-row-preview-member"].tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 5))
            if !phone { assertSession(app, "preview-main-preview-member") }
            back()
            empty.tap()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertTrue(app.buttons["skiff-chat-member-details"].waitForExistence(timeout: 8))
            screenshot("Flat new " + theme)
            app.terminate()
        }
    }

    @MainActor func testSidebarAlwaysVisibleComposeAndStatusAlignment() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-pattern-b", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            func row(_ id: String) -> XCUIElement { app.descendants(matching: .any)["skiff-member-row-" + id] }
            func compose(_ id: String) -> XCUIElement { app.buttons["skiff-compose-" + id] }
            func thread(_ id: String) -> XCUIElement { app.buttons["skiff-sidebar-session-pattern-" + id] }
            let secretary = row("preview-bot")
            let manager = row("preview-manager")
            let developer = row("preview-member")
            let oldOnly = row("preview-independent-manager")
            let pen = compose("preview-manager")
            let plus = app.buttons["skiff-add-member"]
            let statuses = [
                ("running", zh ? "进行中" : "Running"),
                ("attention", zh ? "需要你" : "Needs you"),
                ("unread", zh ? "已完成，未读" : "Completed, unread"),
                ("read", zh ? "已完成，已读" : "Completed, read")
            ]
            XCTAssertTrue(secretary.waitForExistence(timeout: 10))
            XCTAssertTrue(plus.exists)
            XCTAssertFalse(pen.exists)
            XCTAssertFalse(app.buttons["skiff-chat-new-conversation"].exists)
            XCTAssertGreaterThanOrEqual(manager.frame.height, 44)
            XCTAssertGreaterThanOrEqual(secretary.frame.height, 44)
            XCTAssertEqual(secretary.label, zh ? "艾拉" : "Ella")
            XCTAssertEqual(manager.label, zh ? "交付助手" : "Delivery assistant")
            XCTAssertTrue(oldOnly.exists)
            XCTAssertFalse(app.buttons["skiff-empty-new-chat"].exists)
            XCTAssertTrue(thread("old").waitForExistence(timeout: 5))
            for (id, label) in statuses {
                let session = thread(id)
                XCTAssertTrue(session.exists, id)
                XCTAssertEqual(session.value as? String, label, id)
                XCTAssertGreaterThanOrEqual(session.frame.height, 44 - 0.001)
                XCTAssertEqual(session.frame.minX - secretary.frame.minX, 0, accuracy: 1.5, id)
                XCTAssertEqual(session.frame.maxX, manager.frame.maxX, accuracy: 1.5, id)
            }
            if phone {
                // The system navigation bar owns the trailing inset on iPhone.
                XCTAssertTrue(plus.isHittable)
                XCTAssertTrue((manager.frame.maxX - 44...manager.frame.maxX).contains(plus.frame.midX))
            } else {
                let title = app.staticTexts["skiff-workspace-title"].frame
                let toggle = app.buttons["skiff-toggle-sidebar"]
                for button in [plus, toggle] {
                    XCTAssertTrue(button.isHittable)
                    XCTAssertGreaterThanOrEqual(button.frame.width, 44)
                    XCTAssertGreaterThanOrEqual(button.frame.height, 44)
                    XCTAssertEqual(button.frame.midY, title.midY, accuracy: 1.5)
                }
                XCTAssertLessThanOrEqual(title.maxX, plus.frame.minX)
                XCTAssertLessThanOrEqual(toggle.frame.maxX, title.minX)
                // The header ends 6 pt from the sidebar edge, the rows 8 pt.
                XCTAssertEqual(plus.frame.maxX, manager.frame.maxX + 2, accuracy: 1.5)
                print("Sidebar metrics \(suffix) title \(title) add \(plus.frame) toggle \(toggle.frame) manager \(manager.frame)")
            }
            screenshot("B2 four states " + suffix)

            if !phone {
                plus.tap()
                let form = app.descendants(matching: .any)["skiff-member-description"].firstMatch
                XCTAssertTrue(form.waitForExistence(timeout: 5))
                app.buttons[zh ? "取消" : "Cancel"].tap()
                XCTAssertTrue(form.waitForNonExistence(timeout: 5))
                thread("read").tap()
                XCTAssertTrue(thread("read").isSelected)
                XCTAssertFalse(app.keyboards.firstMatch.exists, "History selection must not request composer focus")
                assertSession(app, "pattern-read")
            }
            for (heading, id) in [(secretary, "preview-bot"), (manager, "preview-manager"), (developer, "preview-member")] {
                heading.tap()
                if phone {
                    XCTAssertTrue(app.buttons["skiff-chat-member-details"].waitForExistence(timeout: 5))
                    app.navigationBars.buttons.firstMatch.tap()
                } else {
                    assertSession(app, "preview-main-" + id)
                }
            }
            XCTAssertTrue(thread("running").exists)
            XCTAssertTrue(thread("manager-attention").exists)

            XCTAssertFalse(pen.exists)
            manager.tap()
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["skiff-chat-new-conversation"].exists)
            composer.tap()
            XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 8))
            composer.typeText("Draft")
            if !phone { XCTAssertFalse(manager.label.contains(zh ? "草稿" : "Draft")) }
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            XCTAssertTrue(thread("manager-attention").exists)
            manager.tap()
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            XCTAssertEqual(composer.value as? String, "Draft")
            if !phone {
                assertSession(app, "preview-main-preview-manager")
                thread("manager-read").tap()
                showSessions(app)
                XCTAssertTrue(app.buttons["skiff-history-session-pattern-manager-read"].isSelected)
                XCTAssertTrue(app.buttons["skiff-history-session-pattern-manager-attention"].exists)
                XCTAssertEqual(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-history-session-")).count, 3)
                closePanel(app)
            }
            screenshot("B2 Main and current topic " + suffix)
            app.terminate()
        }
    }

    @MainActor func testBrandLoginInBothLanguagesAndAppearances() throws {
        continueAfterFailure = false
        let testID = try XCTUnwrap(Bundle(for: PaiCoUITests.self).bundleIdentifier)
        XCTAssertTrue(testID.hasSuffix(".uitests"))
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            app.launchArguments = ["--ui-testing", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-out-isolated"].waitForExistence(timeout: 15))
            XCTAssertTrue(app.textFields["skiff-login-email"].waitForExistence(timeout: 6))
            XCTAssertTrue(app.staticTexts[zh ? "派派协作" : "PaiCo"].exists)
            screenshot("Brand login " + language + "-" + theme)
            app.terminate()
        }
    }

    @MainActor func testManualDeviceGuideFromEmptyWorkspace() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-empty-workspace",
                               phone ? "--preview-zh" : "--preview-en", phone ? "--preview-light" : "--preview-dark"]
        app.launch()
        let add = app.buttons[phone ? "添加设备" : "Add device"].firstMatch
        XCTAssertTrue(add.waitForExistence(timeout: 8))
        let skip = app.buttons["skiff-guide-skip"].firstMatch
        XCTAssertFalse(skip.exists)
        add.tap()
        let computer = app.buttons["skiff-guide-computer"].firstMatch
        XCTAssertTrue(computer.waitForExistence(timeout: 4))
        computer.tap()
        let close = app.buttons["skiff-guide-close"].firstMatch
        XCTAssertTrue(close.waitForExistence(timeout: 4))
        screenshot("785-computer")
        app.navigationBars[phone ? "接入自己的电脑" : "Connect your computer"].buttons.firstMatch.tap()
        XCTAssertTrue(skip.waitForExistence(timeout: 4))
        app.buttons["skiff-guide-server"].firstMatch.tap()
        XCTAssertTrue(close.waitForExistence(timeout: 4))
        screenshot("785-server")
        close.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 4))
        XCTAssertTrue(add.waitForExistence(timeout: 4))
        app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts[phone ? "暂无设备" : "No devices yet"].firstMatch.waitForExistence(timeout: 4))
        screenshot("785-devices-empty")
        add.tap()
        XCTAssertTrue(skip.waitForExistence(timeout: 4))
        if phone {
            let bar = app.navigationBars["添加设备"]
            XCTAssertTrue(bar.waitForExistence(timeout: 4))
            screenshot("785-swipe-start")
            bar.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                .press(forDuration: 0.08, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85)))
            XCTAssertTrue(skip.waitForNonExistence(timeout: 4))
            XCTAssertTrue(app.staticTexts["暂无设备"].firstMatch.isHittable)
            screenshot("785-swipe-restored")
            app.buttons["skiff-phone-tab-bots"].firstMatch.tap()
            XCTAssertTrue(app.staticTexts["还没有派派"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertFalse(skip.exists)
            add.tap()
            XCTAssertTrue(skip.waitForExistence(timeout: 4))
        }
        skip.tap()
        XCTAssertTrue(skip.waitForNonExistence(timeout: 4))
        XCTAssertTrue(add.isHittable)
    }

    @MainActor func testPaiLifecycle() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let addPai = app.buttons["skiff-add-member"]
            XCTAssertTrue(addPai.waitForExistence(timeout: 8))
            XCTAssertEqual(addPai.label, zh ? "新建派派" : "New Pai")
            addPai.tap()
            let description = app.descendants(matching: .any)["skiff-member-description"].firstMatch
            XCTAssertTrue(description.waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts[zh ? "新建派派" : "New Pai"].exists)
            screenshot("New Pai " + suffix)
            let nameField = app.textFields["skiff-member-name-input"]
            nameField.tap()
            nameField.typeText("QA Pai")
            description.tap()
            description.typeText("Review changes")
            let createLabel = zh ? "创建" : "Create"
            let createButtons = app.buttons.matching(NSPredicate(format: "label == %@", createLabel))
            let create = phone ? app.buttons[createLabel].firstMatch : try XCTUnwrap(createButtons.allElementsBoundByIndex.last)
            XCTAssertTrue(create.isEnabled)
            create.tap()
            XCTAssertTrue(description.waitForNonExistence(timeout: 8))
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertTrue(details.waitForExistence(timeout: 8))
            XCTAssertEqual(details.label, zh ? "派派详情" : "Pai Details")
            screenshot("Pai chat " + suffix)

            let expectedName = "QA Pai"
            showSessions(app)
            XCTAssertTrue(app.buttons["skiff-new-topic"].waitForExistence(timeout: 5))
            closePanel(app)
            details.tap()
            XCTAssertFalse(app.buttons[zh ? "话题" : "Topics"].exists)
            let more = app.buttons["skiff-member-more"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            let name = app.staticTexts["skiff-member-name"]
            XCTAssertEqual(name.label, expectedName)
            XCTAssertEqual(more.label, zh ? "派派更多操作" : "More Pai actions")
            screenshot("Pai details " + suffix)
            more.tap()
            app.buttons["skiff-member-delete"].tap()
            let phrase = app.alerts.textFields.firstMatch
            XCTAssertTrue(phrase.waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts[zh ? "删除派派「\(expectedName)」" : "Delete Pai \"\(expectedName)\""].exists)
            XCTAssertEqual(phrase.placeholderValue, zh ? "我确认删除\(expectedName)" : "I confirm deleting \(expectedName)")
            let confirm = app.alerts.buttons.matching(NSPredicate(format: "label == %@ OR label == %@", "Delete", "删除")).firstMatch
            XCTAssertFalse(confirm.isEnabled)
            screenshot("Delete Pai confirmation " + suffix)
            phrase.tap()
            phrase.typeText("wrong")
            XCTAssertFalse(confirm.isEnabled)
            if zh {
                // The hosted test covers the exact Chinese phrase and completed deletion.
                // XCUI keyboard entry is not deterministic for CJK text.
                app.buttons["取消"].firstMatch.tap()
            } else {
                phrase.clearAndEnterText("I confirm deleting " + expectedName)
                XCTAssertTrue(confirm.isEnabled)
                app.alerts.staticTexts.firstMatch.tap()
                confirm.tap()
                XCTAssertTrue(phrase.waitForNonExistence(timeout: 8))
            }
        }
    }

    @MainActor func testPaiTerminologyInChatsCreationDeletionAndSettings() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let addPai = app.buttons["skiff-add-member"]
            XCTAssertTrue(addPai.waitForExistence(timeout: 8))
            XCTAssertEqual(addPai.label, zh ? "新建派派" : "New Pai")
            screenshot("Pai list " + suffix)
            if phone {
                XCTAssertTrue(app.buttons["skiff-global-search"].exists)
                app.buttons["skiff-global-search"].tap()
            } else {
                let search = app.buttons["skiff-global-search"].firstMatch
                XCTAssertTrue(search.waitForExistence(timeout: 8))
                search.tap()
            }
            app.buttons["skiff-search-filter"].tap()
            let filter = app.buttons["skiff-search-member"]
            XCTAssertTrue(filter.waitForExistence(timeout: 8))
            let label = zh ? "派派" : "Pai"
            let value = zh ? "全部派派" : "All Pais"
            let title = filter.label.replacingOccurrences(of: "、", with: ", ")
            if title == label {
                XCTAssertEqual(filter.value as? String, value)
            } else {
                XCTAssertEqual(title, label + ", " + value)
            }
            screenshot("Pai search filter " + suffix)
            app.buttons["skiff-search-apply"].tap()
            if phone {
                app.navigationBars.buttons.firstMatch.tap()
            } else {
                app.buttons["skiff-search-close"].tap()
            }

            // Start a fresh isolated fixture for the task and settings checks.
            app.terminate()
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            showTasks(app)
            app.buttons["skiff-new-task"].firstMatch.tap()
            XCTAssertTrue(app.textFields["skiff-new-plan-title"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertEqual(app.switches.count, 0)
            screenshot("New task " + suffix)
            app.buttons[zh ? "取消" : "Cancel"].firstMatch.tap()

            if phone {
                app.navigationBars.buttons.firstMatch.tap()
                app.swipeUp()
            } else {
                app.buttons["skiff-tablet-user-menu"].firstMatch.tap()
                app.buttons[zh ? "设置" : "Settings"].tap()
            }
            let about = app.staticTexts[zh ? "关于" : "About"]
            if !about.isHittable { app.swipeUp() }
            XCTAssertTrue(about.waitForExistence(timeout: 8))
            XCTAssertTrue(app.buttons["skiff-updates"].exists)
            screenshot("Brand about " + suffix)
            let privacy = app.staticTexts[zh ? "隐私政策" : "Privacy Policy"].firstMatch
            if !privacy.isHittable { app.swipeUp() }
            privacy.tap()
            XCTAssertTrue(app.staticTexts[zh ? "本政策说明派派协作客户端如何处理你的账号、工作台和设备数据。" : "This policy explains how the PaiCo client handles your account, workspace and device data."].waitForExistence(timeout: 8))
            screenshot("Brand privacy " + suffix)
            app.terminate()
        }
    }

    @MainActor func testTasksAndDirectedMessages() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }

        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-feedback", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                showTasks(app)
                let review = app.buttons["skiff-task-menu-follow-up-list"]
                XCTAssertTrue(review.waitForExistence(timeout: 6))
                review.tap()
                app.buttons[zh ? "查看对话" : "Open chat"].firstMatch.tap()
                let target = app.descendants(matching: .any)["skiff-chat-message-review-candidates"].firstMatch
                XCTAssertTrue(target.waitForExistence(timeout: 8))
                screenshot("Task source " + suffix)
                XCTAssertTrue(app.frame.contains(target.frame))
                let collaboration = app.staticTexts["skiff-message-source-feedback-collaboration"]
                let forward = app.staticTexts["skiff-message-source-feedback-forward"]
                XCTAssertTrue(collaboration.waitForExistence(timeout: 8))
                XCTAssertEqual(collaboration.label, zh ? "来自 交付助手" : "From Delivery assistant")
                XCTAssertEqual(forward.label, zh ? "来自飞书" : "From Feishu")
                XCTAssertFalse(app.buttons["skiff-queue-cancel-feedback-collaboration"].exists)
                XCTAssertFalse(app.buttons["skiff-queue-interrupt-feedback-collaboration"].exists)
                XCTAssertFalse(app.buttons["skiff-queue-more-feedback-collaboration"].exists)
                app.buttons["skiff-queue-more-feedback-forward"].tap()
                XCTAssertTrue(app.buttons["skiff-queue-cancel-feedback-forward"].isEnabled)
                XCTAssertTrue(app.buttons["skiff-queue-interrupt-feedback-forward"].isEnabled)
                let attention = app.buttons["skiff-attention-bookmark"]
                let running = app.buttons["skiff-chat-activity"]
                XCTAssertFalse(attention.exists)
                screenshot("Directed messages " + suffix)
                XCTAssertFalse(running.exists, "The research worker belongs to another conversation")
                let details = app.buttons["skiff-pending-item-details-follow-up-list"]
                XCTAssertTrue(details.isEnabled && details.isHittable)
                details.tap()
                XCTAssertTrue(app.staticTexts[zh ? "待确认事项" : "Decision"].waitForExistence(timeout: 5))
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(details.waitForExistence(timeout: 5))
                app.terminate()
            }
        }
    }

    @MainActor func testChatQueueStopAndInterrupt() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("zh", "dark"), ("en", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-chat-queue", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let chat = app.buttons["skiff-sidebar-session-preview-active-workers"]
            XCTAssertTrue(chat.waitForExistence(timeout: 8))
            chat.tap()
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            let replyStop = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stop-reply-")).firstMatch
            let send = app.buttons["skiff-send-message"]
            let stop = app.buttons["skiff-queue-message"]
            let interrupt = app.buttons["skiff-interrupt-send"]
            let running = app.buttons["skiff-chat-activity"]
            XCTAssertTrue(replyStop.waitForExistence(timeout: 5))
            XCTAssertTrue(composer.isEnabled)
            XCTAssertTrue(running.exists)
            screenshot("Chat queue replying " + suffix)
            func type(_ text: String, focus: Bool = true) {
                if focus { composer.tap() }
                composer.typeText(text)
                XCTAssertTrue(send.isEnabled)
                XCTAssertTrue(stop.exists)
                XCTAssertFalse(interrupt.exists)
            }
            // Keyboard transitions move the controls while a simulated tap is
            // in flight. Wait for a stable frame without repeating any action.
            func tapWhenStable(_ button: XCUIElement) {
                let deadline = ProcessInfo.processInfo.systemUptime + 5
                var frame = button.frame
                var stableSince = ProcessInfo.processInfo.systemUptime
                while ProcessInfo.processInfo.systemUptime < deadline {
                    RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.1))
                    let current = button.frame
                    let now = ProcessInfo.processInfo.systemUptime
                    if current != frame {
                        frame = current
                        stableSince = now
                    } else if now - stableSince >= 0.6 && button.isHittable {
                        button.tap()
                        return
                    }
                }
                XCTFail("Composer button did not settle: \(button.identifier)")
            }
            let more = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-queue-more-"))
            let cancel = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-queue-cancel-"))
            type("Queue one")
            tapWhenStable(stop)
            XCTAssertTrue(more.firstMatch.waitForExistence(timeout: 5))
            type("Queue two", focus: false)
            tapWhenStable(stop)
            XCTAssertTrue(more.element(boundBy: 1).waitForExistence(timeout: 5))
            more.firstMatch.tap()
            let sendNow = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-queue-interrupt-"))
            let canceled = cancel.firstMatch
            XCTAssertTrue(canceled.waitForExistence(timeout: 5))
            XCTAssertEqual(cancel.count, 1)
            XCTAssertGreaterThanOrEqual(canceled.frame.height, 44)
            XCTAssertGreaterThanOrEqual(sendNow.firstMatch.frame.height, 44)
            if !canceled.isHittable { app.swipeUp() }
            screenshot("Chat queue waiting " + suffix)
            canceled.tap()
            XCTAssertTrue(canceled.waitForNonExistence(timeout: 5))
            XCTAssertEqual(composer.value as? String, "Queue one")
            composer.tap()
            composer.clearAndEnterText("")
            more.firstMatch.tap()
            let promote = sendNow.firstMatch
            XCTAssertTrue(promote.isEnabled)
            if !promote.isHittable { app.swipeUp() }
            promote.tap()
            XCTAssertTrue(replyStop.waitForExistence(timeout: 5))
            XCTAssertEqual(cancel.count, 0)
            let stopped = app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stopped-"))
            XCTAssertTrue(stopped.firstMatch.waitForExistence(timeout: 5))
            screenshot("Chat queue interrupted " + suffix)
            type("Interrupt draft")
            screenshot("Chat queue composer " + suffix)
            tapWhenStable(send)
            XCTAssertFalse(sendNow.firstMatch.exists)
            XCTAssertTrue(replyStop.waitForExistence(timeout: 5))
            XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@ AND label CONTAINS %@", zh ? "正在处理" : "Working on", "Interrupt draft")).firstMatch.waitForExistence(timeout: 5))
            screenshot("Chat queue steered " + suffix)
            replyStop.tap()
            XCTAssertTrue(replyStop.waitForNonExistence(timeout: 5))
            XCTAssertTrue(running.waitForExistence(timeout: 5))
            XCTAssertFalse(stop.exists)
            XCTAssertTrue(stopped.firstMatch.exists)
            let partial = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@ AND label CONTAINS %@", zh ? "正在处理" : "Working on", "Interrupt draft")).firstMatch
            XCTAssertTrue(partial.waitForExistence(timeout: 5), "The stopped reply retains its Markdown text")
            let messages = app.scrollViews["skiff-chat-message-list"]
            for _ in 0..<3 where !partial.isHittable || partial.frame.maxY > composer.frame.minY {
                if messages.exists { messages.swipeUp() } else { app.swipeUp() }
            }
            XCTAssertTrue(partial.isHittable)
            XCTAssertLessThanOrEqual(partial.frame.maxY, composer.frame.minY)
            screenshot("Chat queue stopped " + suffix)
            app.terminate()
        }
    }
    @MainActor func testAgentSurface() throws {
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme]
            app.launch()
            let tab = app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch
            XCTAssertTrue(tab.waitForExistence(timeout: 12))
            tab.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            let more = app.buttons["skiff-agent-menu-preview-codex"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            screenshot("storage-" + theme)
            if phone || !more.isHittable { app.swipeUp() }
            XCTAssertTrue(more.isHittable)
            screenshot("agents-" + theme)
            let image = XCUIScreen.main.screenshot().image
            let pixels = try XCTUnwrap(image.cgImage)
            let scale = CGFloat(pixels.width) / app.frame.width
            // The trailing menu ends 14 pt inside the card. Compare the last pixel with the fill.
            let right = Int(((more.frame.maxX + 14) * scale).rounded())
            let y = Int(more.frame.midY * scale)
            func color(_ x: Int) throws -> Data {
                let pixel = try XCTUnwrap(pixels.cropping(to: CGRect(x: x, y: y, width: 1, height: 1)))
                return try XCTUnwrap(UIImage(cgImage: pixel).pngData())
            }
            more.tap()
            XCTAssertTrue(app.buttons["查看重置卡"].waitForExistence(timeout: 5))
            screenshot("menu-" + theme)
            XCTAssertEqual(try color(right - 1), try color(right - Int(scale * 5)))
            XCTAssertNotEqual(try color(right + 3), try color(right - Int(scale * 5)))
            app.terminate()
        }
    }

    @MainActor func testCodexResetCardsAfterDefaultInBothThemes() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            let managed = theme == "dark"
            if managed { app.launchArguments += ["--preview-managed-codex", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone { app.buttons["skiff-phone-tab-nodes"].tap() }
            else { app.buttons["skiff-rail-nodes"].firstMatch.tap() }
            let mac = app.buttons["skiff-node-row-preview-mac"]
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            mac.tap()
            let more = app.buttons[managed ? "skiff-managed-menu-codex" : "skiff-agent-menu-preview-codex"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            if !managed {
                // Check the menu after changing the default twice.
                let setDefault = app.buttons[zh ? "设为默认" : "Set as default"]
                for engine in ["agy", "codex"] {
                    let menu = app.buttons["skiff-agent-menu-preview-" + engine]
                    if !menu.isHittable { app.swipeUp() }
                    menu.tap()
                    XCTAssertTrue(setDefault.waitForExistence(timeout: 5))
                    setDefault.tap()
                    XCTAssertTrue(app.staticTexts["skiff-agent-default-preview-" + engine].waitForExistence(timeout: 5))
                }
            }
            if !more.isHittable { app.swipeUp() }
            more.tap()
            let reset = app.buttons[zh ? "查看重置卡" : "View reset cards"]
            XCTAssertTrue(reset.waitForExistence(timeout: 5))
            screenshot("Codex default menu " + language + "-" + theme)
            reset.tap()
            let use = app.buttons[zh ? "使用重置卡" : "Use reset card"].firstMatch
            XCTAssertTrue(use.waitForExistence(timeout: 8))
            let count = app.staticTexts["reset-card-count"]
            XCTAssertEqual(count.label, zh ? "2 张" : "2")
            let choice = app.buttons["reset-card-choice-1"]
            choice.tap()
            XCTAssertTrue(choice.isSelected)
            screenshot("Codex reset cards " + language + "-" + theme)
            use.tap()
            let alert = app.alerts.firstMatch
            XCTAssertTrue(alert.waitForExistence(timeout: 5))
            screenshot("Codex confirm " + language + "-" + theme)
            alert.buttons[zh ? "取消" : "Cancel"].tap()
            XCTAssertTrue(choice.isSelected)
            XCTAssertEqual(count.label, zh ? "2 张" : "2")
            use.tap()
            alert.buttons[zh ? "确认使用" : "Confirm"].tap()
            let toast = app.staticTexts["skiff-operation-toast"].firstMatch
            XCTAssertTrue(toast.waitForExistence(timeout: 3))
            XCTAssertEqual(toast.label, zh ? "Codex 额度已重置" : "Codex quota reset")
            XCTAssertTrue(use.waitForNonExistence(timeout: 3))
            screenshot("Codex success " + language + "-" + theme)
            let quota = app.staticTexts["skiff-agent-quota-preview-codex-0-percentage"]
            XCTAssertTrue(quota.waitForExistence(timeout: 5))
            XCTAssertEqual(quota.label, zh ? "剩余 100%" : "100% left")
            app.terminate()
        }
    }
    @MainActor func testMemberConnectorFormsAndClose() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-connectors", zh ? "--preview-zh" : "--preview-en",
                                   "--preview-" + theme, "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let session = app.buttons["skiff-member-row-preview-bot"]
            XCTAssertFalse(app.buttons["skiff-sidebar-session-preview-channel"].exists)
            XCTAssertTrue(session.waitForExistence(timeout: 8))
            screenshot("Connector conversation list " + suffix)
            session.tap()
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertTrue(details.waitForExistence(timeout: 8))
            details.tap()
            XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
            let add = app.buttons["skiff-add-connector"]
            func showAdd() {
                let infoScroll = app.scrollViews["skiff-member-info-scroll"].firstMatch
                for _ in 0..<5 where !add.isHittable {
                    if infoScroll.exists { infoScroll.swipeUp() } else { app.swipeUp() }
                }
                XCTAssertTrue(add.waitForExistence(timeout: 5))
            }
            showAdd()
            for control in [add, app.buttons["skiff-connector-actions-preview-alerts"]] {
                XCTAssertGreaterThanOrEqual(control.frame.width, 44)
                XCTAssertGreaterThanOrEqual(control.frame.height, 44)
                print("Touch target", control.identifier, control.frame.size)
            }
            screenshot("Member connectors " + suffix)
            for kind in ["feishu", "wechat", "webhook"] {
                add.tap()
                app.buttons["skiff-connector-create-" + kind].tap()
                let save = app.buttons["skiff-connector-save"]
                XCTAssertTrue(save.waitForExistence(timeout: 6))
                XCTAssertFalse(save.isEnabled)
                if kind == "webhook" {
                    let inbound = app.switches["skiff-connector-inbound"]
                    XCTAssertFalse(app.staticTexts[zh ? "会话模式" : "Conversation mode"].exists)
                    XCTAssertFalse(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", zh ? "复用会话" : "Reuse conversation")).firstMatch.exists)
                    let outbound = app.switches["skiff-connector-outbound"]
                    let permission = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", zh ? "需要审批" : "Require approval")).firstMatch
                    XCTAssertTrue(permission.waitForExistence(timeout: 4))
                    permission.tap()
                    let flag = app.buttons[zh ? "替我判断" : "Let Pai decide"].firstMatch
                    XCTAssertTrue(flag.waitForExistence(timeout: 4))
                    flag.tap()
                    screenshot("Webhook receive " + suffix)
                    setSwitch(inbound, enabled: inbound.value as? String != "1")
                    XCTAssertFalse(save.isEnabled)
                    setSwitch(outbound, enabled: true)
                    XCTAssertTrue(app.textFields["skiff-connector-target"].exists)
                    screenshot("Webhook send " + suffix)
                    setSwitch(inbound, enabled: inbound.value as? String != "1")
                    screenshot("Webhook bidirectional " + suffix)
                    let events = app.switches[zh ? "允许派派主动外发" : "Allow Pai to send"]
                    let form = app.scrollViews["skiff-connector-form-scroll"].firstMatch
                    for _ in 0..<3 where !events.isHittable { if form.exists { form.swipeUp() } else { app.swipeUp() } }
                    XCTAssertTrue(events.isHittable)
                    screenshot("Webhook subscriptions " + suffix)
                } else {
                    XCTAssertTrue(app.textFields["skiff-connector-account"].exists)
                    XCTAssertTrue(app.secureTextFields["skiff-connector-secret"].exists)
                    screenshot("Connector " + kind + " " + suffix)
                }
                app.buttons["skiff-connector-cancel"].tap()
                showAdd()
            }
            closePaiDetails(app)
            showSessions(app)
            let record = app.buttons["skiff-history-session-preview-channel"]
            XCTAssertTrue(app.buttons["skiff-new-topic"].waitForExistence(timeout: 6))
            XCTAssertFalse(record.exists)
            XCTAssertFalse(app.buttons["skiff-close-connector-session"].exists)
            screenshot("Connector is not a topic " + suffix)
            app.terminate()
        }
    }

    @MainActor func testAccountSignOutAndDeletionSafety() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("en", "light"), ("zh", "dark")] {
            let zh = language == "zh"
            let large = zh == (theme == "dark")
            let signOut = zh ? "退出登录" : "Sign Out"
            let cancel = zh ? "取消" : "Cancel"
            let phrase = zh ? "我确认注销账号" : "I confirm account deletion"
            func shot(_ name: String) {
                RunLoop.current.run(until: Date().addingTimeInterval(0.35))
                screenshot([phone ? "iphone" : "ipad", language, theme, name].joined(separator: "-"))
            }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-profile", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            if large { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            let signedIn = app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"]
            XCTAssertTrue(signedIn.waitForExistence(timeout: 15))
            showPaiSettings(app, account: true)
            for label in ["退出登录", "Sign out", "Sign Out", "退出预览", "Exit preview"] { XCTAssertFalse(app.buttons[label].exists) }
            shot("settings")
            app.buttons["skiff-account-center"].firstMatch.tap()
            let logout = app.buttons["skiff-account-sign-out"]
            let deletion = app.buttons["skiff-account-delete"]
            XCTAssertTrue(deletion.waitForExistence(timeout: 6))
            XCTAssertEqual(logout.label, signOut)
            XCTAssertGreaterThanOrEqual(deletion.frame.height, 44)
            XCTAssertGreaterThan(deletion.frame.minY - logout.frame.maxY, 32)
            shot("account")
            let alert = app.alerts.firstMatch
            logout.tap()
            XCTAssertTrue(alert.buttons[signOut].waitForExistence(timeout: 5))
            XCTAssertEqual(app.alerts.count, 1)
            shot("signout")
            alert.buttons[cancel].tap()
            XCTAssertTrue(signedIn.exists)
            if !deletion.isHittable { app.swipeUp() }
            deletion.tap()
            let warning = app.staticTexts["skiff-account-delete-warning"]
            XCTAssertTrue(warning.waitForExistence(timeout: 5))
            XCTAssertTrue(warning.label.contains("MCP"))
            XCTAssertTrue(warning.label.hasSuffix(zh ? "你电脑上的本地项目文件不受影响。" : "Local project files on your computer won’t be affected."))
            let input = app.textFields["skiff-account-delete-confirmation"]
            let send = app.buttons["skiff-account-delete-send"]
            XCTAssertFalse(send.isEnabled)
            shot(large ? "warning-large" : "warning")
            if large {
                if !send.isHittable { app.swipeUp() }
                XCTAssertTrue(input.isHittable)
                app.terminate()
                continue
            }

            input.tap()
            input.typeText("x")
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(deletion.waitForExistence(timeout: 5))
            deletion.tap()
            XCTAssertTrue(input.waitForExistence(timeout: 5))
            XCTAssertEqual(input.value as? String ?? "", "")
            let identifier = app.textFields["skiff-account-delete-identifier"]
            identifier.tap()
            identifier.typeText("linfeng@example.com")
            input.tap()
            input.typeText(String(phrase.dropLast()))
            XCTAssertFalse(send.isEnabled)
            input.typeText(String(phrase.suffix(1)) + "\n")
            XCTAssertTrue(send.isEnabled)
            send.tap()
            let code = app.textFields["skiff-account-code"]
            XCTAssertTrue(code.waitForExistence(timeout: 5))
            let review = app.buttons["skiff-account-delete-review"]
            XCTAssertFalse(review.isEnabled)
            code.tap()
            code.typeText("000000")
            XCTAssertTrue(review.isEnabled)
            func editPhrase() {
                if phone { input.coordinate(withNormalizedOffset: CGVector(dx: 0.98, dy: 0.5)).tap() }
                else { input.tap() }
            }
            editPhrase()
            input.typeText(" \n")
            XCTAssertFalse(review.isEnabled)
            shot("disabled")
            editPhrase()
            input.typeText(XCUIKeyboardKey.delete.rawValue + "\n")
            XCTAssertFalse(alert.exists)
            XCTAssertTrue(review.isEnabled)
            shot("enabled")
            review.doubleTap()
            XCTAssertTrue(alert.buttons[cancel].waitForExistence(timeout: 5))
            XCTAssertEqual(app.alerts.count, 1)
            shot("confirm")
            alert.buttons[cancel].tap()
            XCTAssertTrue(alert.waitForNonExistence(timeout: 5))
            XCTAssertFalse(review.isEnabled)
            XCTAssertEqual(input.value as? String ?? "", "")
            XCTAssertTrue(signedIn.exists)

            input.tap()
            input.typeText(phrase + "\n")
            review.tap()
            alert.buttons[zh ? "确认注销" : "Delete Account"].tap()
            XCTAssertTrue(alert.buttons[zh ? "确定" : "OK"].waitForExistence(timeout: 5))
            alert.buttons[zh ? "确定" : "OK"].tap()
            XCTAssertFalse(review.isEnabled)
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(logout.waitForExistence(timeout: 5))
            logout.tap()
            alert.buttons[signOut].tap()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-out-isolated"].waitForExistence(timeout: 8))
            app.terminate()
        }
    }

    @MainActor func testTabletAvatarMenuAccountAndCancelLogout() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad avatar menu") }
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-light", "--preview-profile",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launch()
        let signedIn = app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"]
        XCTAssertTrue(signedIn.waitForExistence(timeout: 15))
        let menu = app.buttons["skiff-tablet-user-menu"]
        menu.tap()
        XCTAssertTrue(app.buttons["设置"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["林峰"].exists)
        let account = app.buttons["skiff-account-center"]
        XCTAssertEqual(account.label, "账号")
        XCTAssertFalse(app.buttons["退出登录"].exists)
        XCTAssertFalse(app.buttons["skiff-rail-privacy"].exists)
        screenshot("Tablet-avatar-menu")
        account.tap()
        XCTAssertTrue(app.buttons["skiff-account-email"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["skiff-create-pat"].exists)
        screenshot("Tablet-account")
        app.buttons["skiff-account-sign-out"].tap()
        let alert = app.alerts.firstMatch
        XCTAssertTrue(alert.buttons["退出登录"].waitForExistence(timeout: 5))
        screenshot("Tablet-logout-confirmation")
        alert.buttons["取消"].tap()
        XCTAssertTrue(alert.waitForNonExistence(timeout: 5))
        app.buttons["skiff-account-close"].tap()
        XCTAssertTrue(signedIn.exists && menu.isHittable)
    }

    @MainActor func testTabletSettingsAndReadOnlyTransferNotification() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-" + theme, "--preview-transfer-notification",
                                   "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if tablet {
                let menu = app.buttons["skiff-tablet-user-menu"].firstMatch
                XCTAssertTrue(menu.waitForExistence(timeout: 8))
                menu.tap()
                let settings = app.buttons["Settings"]
                XCTAssertTrue(settings.waitForExistence(timeout: 8))
                XCTAssertEqual(app.buttons["skiff-account-center"].label, "Account")
                XCTAssertFalse(app.buttons["Sign out"].exists)
                XCTAssertFalse(app.buttons["Language"].exists)
                screenshot("Tablet user menu " + theme)
                settings.tap()
                XCTAssertTrue(app.staticTexts["Settings"].waitForExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts["General"].exists)
                XCTAssertTrue(app.staticTexts["About"].exists)
                XCTAssertTrue(app.buttons["skiff-updates"].exists)
                screenshot("Tablet settings " + theme)
                app.buttons["skiff-rail-close"].tap()
            } else {
                let tabBar = app.tabBars.firstMatch
                XCTAssertTrue(tabBar.exists)
                XCTAssertEqual(["bots", "nodes", "notifications", "me"].map { app.buttons["skiff-phone-tab-" + $0].label }, ["Chats", "Devices", "Notifications", "Me"])
            }
            let bell = app.buttons[UIDevice.current.userInterfaceIdiom == .phone ? "skiff-phone-tab-notifications" : "skiff-notification-bell"].firstMatch
            XCTAssertTrue(bell.waitForExistence(timeout: 8))
            bell.tap()
            if UIDevice.current.userInterfaceIdiom == .pad { app.buttons["skiff-rail-notice"].firstMatch.tap() }
            let dismiss = app.buttons["skiff-notification-dismiss-preview-failure"]
            XCTAssertTrue(dismiss.waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["skiff-notification-retry-preview-failure"].exists)
            screenshot("Transfer failure dismiss only " + theme)
            dismiss.tap()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-notifications-empty"].waitForExistence(timeout: 8))
            app.terminate()
        }
    }

    @MainActor func testMemberRowIndicatorsAndChatToolbarDetails() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        defer { app.terminate() }
        let signedIn = app.descendants(matching: .any).matching(identifier: "skiff-auth-state-signed-in-isolated").firstMatch
        XCTAssertTrue(signedIn.waitForExistence(timeout: 15), "UI flows must only run in isolated preview storage")

        func member(_ id: String) -> XCUIElement { app.descendants(matching: .any)["skiff-member-row-" + id] }
        let existing = member("preview-bot")
        let empty = member("preview-member")
        XCTAssertTrue(existing.waitForExistence(timeout: 8))
        XCTAssertTrue(empty.exists)
        XCTAssertFalse(["New conversation", "新建会话"].contains(empty.value as? String ?? ""))
        XCTAssertEqual(app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@ OR label BEGINSWITH %@", "Pai Details · ", "派派详情 · ")).count, 0)
        let sessions = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-sidebar-session-"))
        XCTAssertTrue(sessions.firstMatch.waitForExistence(timeout: 8))
        let count = sessions.count
        existing.tap()
        XCTAssertTrue(app.buttons["skiff-chat-member-details"].waitForExistence(timeout: 8))
        if UIDevice.current.userInterfaceIdiom == .phone { app.navigationBars.buttons.firstMatch.tap() }
        XCTAssertGreaterThan(count, 0)
        XCTAssertEqual(count, sessions.count)

        empty.tap()
        let details = app.buttons["skiff-chat-member-details"]
        XCTAssertTrue(details.waitForExistence(timeout: 8))
        XCTAssertTrue(details.isEnabled)
        let panel = app.descendants(matching: .any).matching(identifier: "skiff-member-info-scroll").firstMatch
        XCTAssertFalse(panel.exists)
        details.tap()
        XCTAssertTrue(panel.waitForExistence(timeout: 8), "Member details opens only from the chat toolbar")
        screenshot("Member details opened from chat toolbar")
    }

    @MainActor func testTabletMainKeepsTopicsInSidebarAndDetails() throws {
        guard UIDevice.current.userInterfaceIdiom == .pad else { throw XCTSkip("iPad conversation pane") }
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing", "--ui-testing-fresh", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        defer { app.terminate() }
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        let composer = app.descendants(matching: .any)["skiff-chat-composer"]
        let sidebar = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-sidebar-session-"))
        assertSession(app, "preview-main-preview-bot")
        XCTAssertFalse(app.buttons["skiff-empty-new-chat"].exists)
        XCTAssertFalse(app.buttons["skiff-chat-new-conversation"].exists)
        XCTAssertTrue(composer.exists)
        XCTAssertFalse(app.descendants(matching: .any)["skiff-chat-attachment-drafts"].exists)
        let original = sidebar.firstMatch
        XCTAssertTrue(original.exists)
        let suffix = original.identifier.replacingOccurrences(of: "skiff-sidebar-session-", with: "")
        original.tap()
        assertSession(app, suffix)
        selectSession(app, "preview-main-preview-bot")
        XCTAssertTrue(original.exists)
        screenshot("Tablet Main with topic in sidebar")
        app.buttons["skiff-chat-member-details"].tap()
        XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Topics"].exists)
        closePaiDetails(app)
        selectSession(app, suffix)
        assertSession(app, suffix)
        XCTAssertTrue(composer.exists)
    }

    @MainActor func testEmptyPaiBindings() {
        continueAfterFailure = false
        let app = XCUIApplication()
        for en in [false, true] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-pai-info", "--preview-empty-skills",
                                   en ? "--preview-en" : "--preview-zh", en ? "--preview-dark" : "--preview-light"]
            app.launch()
            defer { app.terminate() }
            let compose = app.buttons["skiff-member-row-preview-bot"]
            if !compose.waitForExistence(timeout: 5), UIDevice.current.userInterfaceIdiom == .pad {
                app.buttons["skiff-toggle-sidebar"].tap()
            }
            compose.tap()
            app.buttons["skiff-chat-member-details"].tap()
            let skills = app.buttons["skiff-member-add-skills"]
            let connectors = app.buttons["skiff-add-connector"]
            XCTAssertTrue(skills.waitForExistence(timeout: 5))
            screenshot(en ? "bindings-en-dark" : "bindings-zh-light")
            for button in [skills, connectors] {
                XCTAssertTrue(button.isHittable)
                XCTAssertGreaterThanOrEqual(button.frame.height, 44)
                XCTAssertGreaterThanOrEqual(button.frame.width, 44)
            }
            XCTAssertEqual(skills.frame.maxX, connectors.frame.maxX, accuracy: 1)
            XCTAssertEqual((connectors.frame.midY - skills.frame.midY).rounded(), UIDevice.current.userInterfaceIdiom == .pad ? 44 : 55, accuracy: 1)
            XCTAssertFalse(app.staticTexts[en ? "No skills" : "暂无技能"].exists)
            skills.tap()
            XCTAssertTrue(app.textFields["skiff-member-skill-search"].waitForExistence(timeout: 5))
            screenshot(en ? "bindings-picker-en" : "bindings-picker-zh")
            app.buttons[en ? "Cancel" : "取消"].firstMatch.tap()
            connectors.tap()
            XCTAssertTrue(app.buttons["skiff-connector-create-webhook"].waitForExistence(timeout: 5))
            screenshot(en ? "bindings-menu-en" : "bindings-menu-zh")
        }
    }

    @MainActor func testPhonePaiInformation() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone)
        continueAfterFailure = false
        let app = XCUIApplication()
        for mode in ["empty", "added", "large", "minimal"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", mode == "minimal" ? "--preview-empty-panels" : "--preview-pai-info",
                                   mode == "added" ? "--preview-dark" : "--preview-light"]
            if mode == "empty" { app.launchArguments += ["--preview-empty-skills"] }
            if mode == "large" { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            defer { app.terminate() }
            func tap(_ id: String) {
                let button = app.buttons[id].firstMatch
                XCTAssertTrue(button.waitForExistence(timeout: 8), id)
                button.tap()
            }
            tap(mode == "large" ? "skiff-member-row-preview-member" : "skiff-member-row-preview-bot")
            tap("skiff-chat-member-details")
            XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertTrue(app.buttons["skiff-member-add-skills"].waitForExistence(timeout: 5))
            XCTAssertFalse(app.staticTexts["此派派"].exists)
            XCTAssertFalse(app.staticTexts["暂无技能"].exists)
            XCTAssertFalse(app.staticTexts["暂无连接器"].exists)
            let bar = app.navigationBars.containing(.button, identifier: "skiff-close-pai-details").firstMatch
            XCTAssertLessThan(bar.buttons["skiff-close-pai-details"].frame.midX, bar.frame.midX)
            XCTAssertGreaterThan(bar.buttons["skiff-member-more"].frame.midX, bar.frame.midX)
            screenshot("682-" + mode)
            if mode == "minimal" {
                XCTAssertFalse(app.staticTexts["暂无任务"].exists)
                XCTAssertFalse(app.buttons["cloud-override"].exists)
                XCTAssertFalse(app.staticTexts["记忆更新"].exists)
                closePaiDetails(app)
                XCTAssertTrue(app.buttons["skiff-chat-member-details"].waitForExistence(timeout: 5))
            } else if mode == "large" {
                XCTAssertFalse(app.buttons["cloud-override"].exists)
                closePaiDetails(app)
                showSessions(app)
                XCTAssertFalse(app.buttons["cloud-override"].exists)
                closePanel(app)
                tap("skiff-chat-member-details")
                tap("skiff-add-connector")
                XCTAssertTrue(app.buttons["skiff-connector-create-webhook"].waitForExistence(timeout: 5))
                screenshot("682-connector")
            } else {
                XCTAssertFalse(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "P-00")).firstMatch.exists)
                XCTAssertEqual(app.buttons["skiff-member-remove-skill-preview-skill"].exists, mode == "added")
                XCTAssertEqual(app.buttons["skiff-connector-actions-preview-alerts"].exists, mode == "added")
            }
        }
    }

    @MainActor func testMemoryChangeInPaiInformation() {
        for en in [false, true] {
            let app = XCUIApplication()
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-compact-workbench"] +
                (en ? ["--preview-en", "--preview-dark"] : ["--preview-zh", "--preview-light"])
            app.launch()
            defer { app.terminate() }
            let member = app.buttons["skiff-member-row-preview-member"]
            XCTAssertTrue(member.waitForExistence(timeout: 15))
            member.tap()
            app.buttons["skiff-chat-member-details"].tap()
            _ = memberMore(app)
            XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label ENDSWITH %@", en ? "Auto-organized" : "自动整理")).firstMatch.exists)
            screenshot(en ? "Memory en dark" : "Memory zh light")
        }
    }

    @MainActor func testMemberInformationAvatarAndSkillSheetNativeControls() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        defer { app.terminate() }
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        let member = app.buttons["skiff-member-row-preview-member"]
        if UIDevice.current.userInterfaceIdiom == .pad && !member.exists { app.buttons["skiff-toggle-sidebar"].tap() }
        member.tap()
        let composer = app.descendants(matching: .any)["skiff-chat-composer"]
        XCTAssertTrue(composer.waitForExistence(timeout: 8))
        let details = app.buttons["skiff-chat-member-details"]
        XCTAssertTrue(details.waitForExistence(timeout: 8))
        details.tap()
        _ = memberMore(app)
        XCTAssertTrue(app.descendants(matching: .any)["skiff-member-name"].exists)
        XCTAssertTrue(app.descendants(matching: .any)["skiff-member-summary"].exists)
        XCTAssertFalse(app.buttons.matching(NSPredicate(format: "label == %@ OR label == %@", "Save", "保存")).firstMatch.exists)
        screenshot("Compact member profile")
        openMemberAvatar(app)
        avatarEditorButton(app, "拍照", "Capture")
        screenshot("Pai avatar editor")
        cancelAvatarEditor(app)
        let skills = app.buttons["skiff-member-add-skills"]
        XCTAssertTrue(skills.waitForExistence(timeout: 8))
        skills.tap()
        let search = app.textFields["skiff-member-skill-search"]
        XCTAssertTrue(search.waitForExistence(timeout: 8))
        let option = app.buttons["skiff-skill-option-preview-skill"]
        XCTAssertTrue(option.exists)
        option.tap()
        screenshot("Add skills multi-selection")
        let save = app.buttons.matching(NSPredicate(format: "label == %@ OR label == %@", "Save", "保存")).firstMatch
        XCTAssertTrue(save.exists)
        save.tap()
        XCTAssertTrue(skills.waitForExistence(timeout: 8))
        let memberName = app.staticTexts["skiff-member-name"].label
        app.buttons["skiff-member-more"].tap()
        let remove = app.buttons["skiff-member-delete"]
        XCTAssertTrue(remove.waitForExistence(timeout: 8))
        if !remove.isHittable { app.swipeUp() }
        remove.tap()
        let input = app.alerts.textFields.firstMatch
        XCTAssertTrue(input.waitForExistence(timeout: 8))
        let deleteButton = app.alerts.buttons.matching(NSPredicate(format: "label == %@ OR label == %@", "Delete", "删除")).firstMatch
        XCTAssertFalse(deleteButton.isEnabled)
        screenshot("Member deletion confirmation before typing")
        input.tap()
        input.typeText("wrong")
        XCTAssertFalse(deleteButton.isEnabled)
        input.clearAndEnterText("I confirm deleting " + memberName)
        XCTAssertTrue(deleteButton.isEnabled)
        app.alerts.staticTexts.firstMatch.tap()
        XCTAssertTrue(deleteButton.isHittable)
        deleteButton.tap()
        XCTAssertTrue(input.waitForNonExistence(timeout: 8))
        XCTAssertFalse(app.buttons["skiff-member-row-preview-member"].exists)
    }

    @MainActor func testSessionTitle() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for lang in ["en", "zh"] {
            for theme in ["light", "dark"] {
                let key = "title-\(lang)-\(theme)"
                let zh = lang == "zh"
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse",
                                       "--preview-" + lang, "--preview-" + theme]
                if !zh { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                let first = app.buttons["skiff-sidebar-session-pattern-review"]
                if UIDevice.current.userInterfaceIdiom == .pad, !first.waitForExistence(timeout: 3) {
                    app.buttons["skiff-toggle-sidebar"].tap()
                }
                XCTAssertTrue(first.waitForExistence(timeout: 8))
                first.tap()
            showSessions(app)
                app.buttons["skiff-topic-actions-pattern-review"].tap()
                let edit = app.buttons[zh ? "编辑话题标题" : "Edit topic title"].firstMatch
                edit.tap()
                let field = app.textFields["skiff-title-field"]
                XCTAssertTrue(field.waitForExistence(timeout: 4))
                XCTAssertEqual(field.value as? String, zh ? "确认交付方案" : "Confirm delivery plan")
                let save = app.buttons["skiff-title-save"]
                XCTAssertFalse(save.isEnabled)
                screenshot(key + "-selected")
                field.typeText("Test")
                XCTAssertEqual(field.value as? String, "Test")
                let generate = app.buttons["skiff-title-generate"]
                XCTAssertGreaterThanOrEqual(generate.frame.height, 44)
                generate.tap()
                let stop = app.buttons["skiff-title-stop"]
                XCTAssertTrue(stop.waitForExistence(timeout: 3))
                XCTAssertFalse(save.isEnabled)
                screenshot(key + "-generating")
                stop.tap()
                XCTAssertEqual(field.value as? String, "Test")
                generate.tap()
                let undo = app.buttons["skiff-title-undo"]
                XCTAssertTrue(undo.waitForExistence(timeout: 5))
                XCTAssertNotEqual(field.value as? String, "Test")
                screenshot(key + "-suggestion")
                undo.tap()
                XCTAssertEqual(field.value as? String, "Test")
                app.buttons["skiff-title-cancel"].tap()
                let second = app.buttons["skiff-history-session-pattern-progress"]
                XCTAssertTrue(second.waitForExistence(timeout: 4))
                second.press(forDuration: 0.8)
                edit.tap()
                XCTAssertTrue(field.waitForExistence(timeout: 4))
                field.typeText("Release")
                save.tap()
                XCTAssertTrue(field.waitForNonExistence(timeout: 4))
                XCTAssertTrue(second.label.contains("Release"))
                let selected = app.buttons["skiff-history-session-pattern-review"]
                XCTAssertTrue(selected.isSelected)
                XCTAssertTrue(selected.label.contains(zh ? "确认交付方案" : "Confirm delivery plan"))
                screenshot(key + "-history")
                app.terminate()
            }
        }
    }

    @MainActor func testPaiDetailsHistoryNavigation() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-sidebar-b2-sparse", "--preview-en", "--preview-dark"]
        app.launch()
        defer { app.terminate() }
        let first = app.buttons["skiff-sidebar-session-pattern-review"]
        if UIDevice.current.userInterfaceIdiom == .pad, !first.exists {
            app.buttons["skiff-toggle-sidebar"].tap()
        }
        XCTAssertTrue(first.waitForExistence(timeout: 12))
        first.tap()
        let details = app.buttons["skiff-chat-member-details"]
        let second = app.buttons["skiff-history-session-pattern-progress"]
        details.tap()
        XCTAssertTrue(app.buttons["skiff-member-more"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Topics"].exists)
        closePaiDetails(app)
        showSessions(app)
        XCTAssertTrue(second.waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["skiff-history-session-pattern-review"].isSelected)
        XCTAssertGreaterThanOrEqual(second.frame.height, 44)
        screenshot("Pai history")
        closePanel(app)
        XCTAssertFalse(second.exists)
        showSessions(app)
        second.tap()
        XCTAssertTrue(second.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].firstMatch.exists)
        showSessions(app)
        XCTAssertTrue(second.waitForExistence(timeout: 5))
        XCTAssertTrue(second.isSelected)
        screenshot("Pai history after opening second chat")
    }

    @MainActor func testArchiveAndReactivateAfterReading() {
        continueAfterFailure = false
        let app = XCUIApplication()
        for language in ["en", "zh"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications",
                                       "--preview-session-switch", "--preview-" + language, "--preview-" + theme]
                app.launch()
                let recent = app.buttons["skiff-sidebar-session-preview-recent"]
                XCTAssertTrue(recent.waitForExistence(timeout: 15))
                recent.tap()
                showSessions(app)
                let row = app.buttons["skiff-history-session-preview-recent"]
                XCTAssertTrue(row.waitForExistence(timeout: 8))
                let archiveFilter = app.buttons["skiff-session-archive"].firstMatch
                let add = app.buttons["skiff-new-topic"]
                XCTAssertTrue(row.isSelected)
                XCTAssertTrue(add.isHittable)
                XCTAssertGreaterThanOrEqual(archiveFilter.frame.width, 44)
                XCTAssertGreaterThanOrEqual(archiveFilter.frame.height, 44)
                XCTAssertLessThanOrEqual(archiveFilter.frame.maxY, add.frame.maxY)
                screenshot("history-\(language)-\(theme)")
                row.press(forDuration: 0.8)
                XCTAssertFalse(app.buttons[zh ? "删除会话" : "Delete conversation"].firstMatch.exists)
                let archive = app.buttons[zh ? "归档" : "Archive"].firstMatch
                XCTAssertTrue(archive.waitForExistence(timeout: 5))
                archive.tap()
                XCTAssertTrue(row.waitForNonExistence(timeout: 5))
                if !app.buttons["skiff-close-chat-panel"].exists { showSessions(app) }
                archiveFilter.tap()
                XCTAssertTrue(row.waitForExistence(timeout: 5))
                XCTAssertTrue(row.label.contains("Release notes"))
                screenshot("archived-\(language)-\(theme)")
                row.press(forDuration: 0.8)
                XCTAssertFalse(app.buttons[zh ? "编辑话题标题" : "Edit topic title"].firstMatch.exists)
                app.buttons[zh ? "重新激活" : "Reactivate"].firstMatch.tap()
                XCTAssertTrue(row.waitForNonExistence(timeout: 5))
                let archived = app.navigationBars[zh ? "已归档" : "Archived"].firstMatch
                XCTAssertTrue(archived.exists)
                XCTAssertFalse(add.exists)
                XCTAssertTrue(app.staticTexts[zh ? "暂无已归档话题" : "No archived topics"].waitForExistence(timeout: 5))
                screenshot("empty-archived-\(language)-\(theme)")
                archived.buttons.firstMatch.tap()
                XCTAssertTrue(row.waitForExistence(timeout: 5))
                XCTAssertFalse(row.isSelected)
                XCTAssertTrue(add.isHittable)
                app.terminate()
            }
        }
    }

    @MainActor func testNativeNavigationAndNotificationCenterInBothAppearances() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        defer { app.terminate(); if pad { XCUIDevice.shared.orientation = original } }
        if pad { XCUIDevice.shared.orientation = .landscapeLeft }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-" + theme, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let bell = app.buttons[UIDevice.current.userInterfaceIdiom == .phone ? "skiff-phone-tab-notifications" : "skiff-notification-bell"].firstMatch
            XCTAssertTrue(bell.waitForExistence(timeout: 10))
            if UIDevice.current.userInterfaceIdiom == .pad { XCTAssertEqual(bell.value as? String, "Pending notifications") }
            if UIDevice.current.userInterfaceIdiom == .phone {
                let tabIDs = ["bots", "nodes", "notifications", "me"]
                XCTAssertEqual(tabIDs.map { app.buttons["skiff-phone-tab-" + $0].label }, ["Chats", "Devices", "Notifications", "Me"])
                XCTAssertTrue(app.tabBars.firstMatch.exists)
                screenshot("Stage2 iPhone tabs " + theme)
                app.buttons["skiff-sidebar-session-preview-recent"].tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
                XCTAssertFalse(app.tabBars.firstMatch.exists)
                screenshot("Stage2 iPhone chat " + theme)
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(app.buttons["skiff-phone-tab-me"].waitForExistence(timeout: 8))
                app.buttons["skiff-phone-tab-me"].tap()
                XCTAssertTrue(app.staticTexts["Extensions"].waitForExistence(timeout: 8))
                screenshot("Stage2 iPhone me " + theme)
                app.swipeUp()
                XCTAssertTrue(app.buttons["skiff-updates"].exists)
                XCTAssertFalse(app.buttons["Exit preview"].exists)
                XCTAssertFalse(app.buttons["skiff-account-sign-out"].exists)
                screenshot("Stage2 iPhone me about " + theme)
                let privacy = app.staticTexts["Privacy Policy"]
                if !privacy.isHittable { app.swipeUp() }
                privacy.tap()
                XCTAssertTrue(app.staticTexts["Privacy Policy"].waitForExistence(timeout: 8))
                XCTAssertFalse(app.tabBars.firstMatch.exists)
                screenshot("Stage2 iPhone privacy " + theme)
                app.swipeUp()
                screenshot("Stage2 iPhone privacy end " + theme)
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(app.buttons["skiff-phone-tab-me"].waitForExistence(timeout: 8))
            } else {
                showSessions(app)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-main-preview-bot"].isSelected)
                XCTAssertFalse(app.buttons["skiff-history-session-preview-other"].exists)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-history"].exists)
                closePanel(app)
                let other = app.buttons["skiff-sidebar-session-preview-other"]
                XCTAssertTrue(other.waitForExistence(timeout: 8))
                other.tap()
                showSessions(app)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-other"].isSelected)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-other-unread"].exists)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-main-preview-manager"].exists)
                XCTAssertFalse(app.buttons["skiff-history-session-preview-recent"].exists)
                closePanel(app)
                app.buttons["skiff-sidebar-session-preview-recent"].tap()
                let plus = app.buttons["skiff-chat-new-conversation"]
                let member = app.buttons["skiff-chat-member-details"]
                let userMenu = app.buttons["skiff-tablet-user-menu"].firstMatch
                XCTAssertLessThan(bell.frame.maxY, userMenu.frame.maxY)
                XCTAssertFalse(plus.exists)
                XCTAssertLessThan(bell.frame.minX, member.frame.minX)
                showSessions(app)
                let history = app.buttons["skiff-history-session-preview-history"]
                XCTAssertTrue(history.waitForExistence(timeout: 8))
                XCTAssertFalse(app.buttons["skiff-history-delete-preview-history"].exists)
                screenshot("Stage2 iPad conversations " + theme)
                history.tap()
                showSessions(app)
                XCTAssertTrue(history.waitForExistence(timeout: 8))
                XCTAssertTrue(history.isSelected)
                XCTAssertTrue(app.buttons["skiff-history-session-preview-recent"].exists)
                closePanel(app)
                XCTAssertTrue(app.buttons["skiff-sidebar-session-preview-history"].waitForExistence(timeout: 5))
                screenshot("Stage2 iPad history " + theme)
            }
            bell.tap()
            if UIDevice.current.userInterfaceIdiom == .pad { app.buttons["skiff-rail-notice"].firstMatch.tap() }
            let retry = app.buttons["skiff-notification-retry-preview-failure"]
            XCTAssertTrue(retry.waitForExistence(timeout: 8))
            screenshot("Stage2 notifications pending " + theme)
            retry.tap()
            let toast = app.descendants(matching: .any)["skiff-operation-toast"].firstMatch
            XCTAssertTrue(toast.waitForExistence(timeout: 3))
            screenshot("Stage2 notification toast " + theme)
            XCTAssertTrue(app.descendants(matching: .any)["skiff-notifications-empty"].waitForExistence(timeout: 8))
            XCTAssertTrue(toast.waitForNonExistence(timeout: 5))
            screenshot("Stage2 notifications empty " + theme)
            app.buttons[UIDevice.current.userInterfaceIdiom == .phone ? "skiff-phone-tab-bots" : "skiff-notification-close"].tap()
            XCTAssertNotEqual(bell.value as? String, "Pending notifications")
            app.terminate()
        }
    }

    @MainActor func testNotificationDismissClearsBadgeWithoutDeletingMember() throws {
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-en"]
        app.launch()
        defer { app.terminate() }
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        let bell = phone ? app.tabBars.buttons["Notifications"] : app.buttons["skiff-notification-bell"]
        XCTAssertTrue(bell.waitForExistence(timeout: 8))
        screenshot("Notification-entry")
        bell.tap()
        if !phone { app.buttons["skiff-rail-notice"].firstMatch.tap() }
        let ignore = app.buttons["skiff-notification-dismiss-preview-failure"]
        XCTAssertTrue(ignore.waitForExistence(timeout: 8))
        if phone {
            XCTAssertTrue(app.tabBars.firstMatch.exists)
            XCTAssertTrue(bell.isSelected)
            XCTAssertFalse(app.buttons["skiff-notification-close"].exists)
        }
        screenshot("Notification-pending")
        ignore.tap()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-notifications-empty"].waitForExistence(timeout: 8))
        (phone ? app.tabBars.buttons["Chats"] : app.buttons["skiff-notification-close"]).tap()
        screenshot("Notification-resolved")
        XCTAssertNotEqual(bell.value as? String, "Pending notifications")
        let member = app.buttons["skiff-member-row-preview-member"]
        if UIDevice.current.userInterfaceIdiom == .pad && !member.exists { app.buttons["skiff-toggle-sidebar"].tap() }
        XCTAssertTrue(member.waitForExistence(timeout: 4))
    }

    @MainActor func testSessionSwitchAndProfileDialogMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-session-switch", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                app.buttons["skiff-sidebar-session-preview-recent"].tap()
                XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 8))
                XCTAssertFalse(app.staticTexts["skiff-composer-model-status"].exists)
                XCTAssertFalse(app.staticTexts["Historical engine switch"].exists)
                let details = app.buttons["skiff-chat-member-details"]
                details.tap()
                XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
                let more = app.buttons["skiff-member-more"]
                XCTAssertTrue(more.waitForExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts["skiff-member-name"].exists)
                XCTAssertFalse(app.textFields["skiff-member-name"].exists)
                XCTAssertFalse(app.buttons["skiff-chat-agent-picker"].exists)
                XCTAssertFalse(app.staticTexts[zh ? "对话模型" : "Chat model"].exists)
                screenshot("Member info " + suffix)
                openMemberAvatar(app)
                avatarEditorButton(app, "拍照", "Capture").tap()
                screenshot("Switch avatar photo " + suffix)
                avatarEditorButton(app, "保存", "Save").tap()
                XCTAssertTrue(app.webViews.firstMatch.waitForNonExistence(timeout: 8))
                more.tap()
                screenshot("Switch profile menu " + suffix)
                XCTAssertFalse(app.buttons[zh ? "删除" : "Delete"].exists)
                app.buttons[zh ? "修改名称" : "Rename"].tap()
                let name = app.textFields["skiff-edit-member-name"]
                XCTAssertTrue(name.waitForExistence(timeout: 8))
                XCTAssertTrue(app.frame.contains(name.frame))
                screenshot("Switch rename " + suffix)
                if language == "en" && theme == "dark" {
                    name.clearAndEnterText(String(repeating: "A", count: 61))
                    XCTAssertFalse(app.buttons["Save"].isEnabled)
                    screenshot("Switch rename validation " + suffix)
                    name.clearAndEnterText("Ella")
                }
                name.typeText(" Delivery")
                app.buttons[zh ? "保存" : "Save"].tap()
                XCTAssertTrue(name.waitForNonExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts["skiff-member-name"].label.contains("Delivery"))
                more.tap()
                app.buttons[zh ? "编辑简介" : "Edit summary"].tap()
                let summary = app.textViews["skiff-edit-member-summary"]
                XCTAssertTrue(summary.waitForExistence(timeout: 8))
                screenshot("Switch summary " + suffix)
                summary.typeText(" Coordinates delivery")
                app.buttons[zh ? "保存" : "Save"].tap()
                XCTAssertTrue(summary.waitForNonExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts["skiff-member-summary"].label.contains("Coordinates delivery"))
                closePaiDetails(app)
                XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 8))
                XCTAssertFalse(app.staticTexts["Historical engine switch"].exists)
                XCTAssertFalse(app.staticTexts["skiff-composer-model-status"].exists)
                screenshot("Clean history and composer " + suffix)
                app.terminate()
            }
        }
    }

    @MainActor func testChatImageZoom() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-light",
                               "--preview-stage2", "--preview-notifications", "--preview-session-switch", "--preview-images"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-preview-recent"]
        if !session.waitForExistence(timeout: 5) { app.buttons["skiff-toggle-sidebar"].tap() }
        session.tap()
        let thumbnail = app.buttons["photo-1.png"].firstMatch
        let close = app.buttons["Exit full screen"].firstMatch
        // Measure the teal fixture along the screen centerline, independent of display scale.
        func height() throws -> CGFloat {
            XCTAssertTrue(close.waitForExistence(timeout: 5))
            let shot = app.screenshot()
            add(XCTAttachment(screenshot: shot))
            let image = try XCTUnwrap(shot.image.cgImage)
            let strip = try XCTUnwrap(image.cropping(to: CGRect(x: image.width / 2, y: 0, width: 1, height: image.height)))
            let rgb = try XCTUnwrap(CGContext(data: nil, width: 1, height: image.height, bitsPerComponent: 8,
                bytesPerRow: 4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue))
            rgb.draw(strip, in: CGRect(x: 0, y: 0, width: 1, height: image.height))
            let pixels = try XCTUnwrap(rgb.data).assumingMemoryBound(to: UInt8.self)
            return CGFloat(stride(from: 0, to: image.height * 4, by: 4).filter {
                Int(pixels[$0 + 1]) - Int(pixels[$0]) > 60
            }.count)
        }
        XCTAssertTrue(thumbnail.waitForExistence(timeout: 5))
        thumbnail.tap()
        let original = try height()
        XCTAssertGreaterThan(original, 50)
        let center = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        center.doubleTap()
        XCTAssertEqual(try height(), original * 2, accuracy: 5)
        center.doubleTap()
        XCTAssertEqual(try height(), original, accuracy: 5)
        app.pinch(withScale: 2, velocity: 1)
        XCTAssertGreaterThan(try height(), original * 1.25)
        close.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 3))
        thumbnail.tap()
        XCTAssertEqual(try height(), original, accuracy: 5)
        close.tap()
    }

    @MainActor private func checkImageWhitespace(_ app: XCUIApplication, first: XCUIElement, second: XCUIElement? = nil) {
        let left = first.frame
        let right = second?.frame ?? left
        var points = [right.maxX + 17]
        if second != nil {
            XCTAssertEqual(right.minX - left.maxX, 6, accuracy: 1)
            points.append(right.minX - 3)
        }
        let origin = app.coordinate(withNormalizedOffset: .zero)
        for x in points {
            origin.withOffset(CGVector(dx: x, dy: left.midY)).tap()
            XCTAssertFalse(app.buttons["Exit full screen"].firstMatch.waitForExistence(timeout: 1), "Opened at x=\(x)")
        }
    }

    @MainActor func testChatImagePreview() {
        continueAfterFailure = false
        let app = XCUIApplication()
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-" + theme,
                                   "--preview-stage2", "--preview-notifications", "--preview-session-switch", "--preview-images"]
            app.launch()
            let session = app.buttons["skiff-sidebar-session-preview-recent"]
            if !session.waitForExistence(timeout: 5) { app.buttons["skiff-toggle-sidebar"].tap() }
            session.tap()
            let close = app.buttons["Exit full screen"].firstMatch
            let screen = app.coordinate(withNormalizedOffset: .zero)
            for (index, number) in [1, 2, 3, 4, 1].enumerated() {
                let name = "photo-\(number).png"
                let thumbnail = app.buttons[name].firstMatch
                XCTAssertTrue(thumbnail.waitForExistence(timeout: 5))
                XCTAssertEqual(thumbnail.frame.width, thumbnail.frame.height, accuracy: 1)
                let position = thumbnail.frame.midY
                XCTAssertEqual(thumbnail.frame.width, 96, accuracy: 1)
                if index == 0 { checkImageWhitespace(app, first: thumbnail) }
                if number == 2 {
                    checkImageWhitespace(app, first: thumbnail, second: app.buttons["photo-3.png"].firstMatch)
                }
                screen.withOffset(CGVector(dx: thumbnail.frame.midX, dy: position)).tap()
                XCTAssertTrue(close.waitForExistence(timeout: 5))
                if index == 0 {
                    XCUIDevice.shared.press(.home)
                    app.activate()
                }
                XCTAssertFalse(close.waitForNonExistence(timeout: 2))
                XCTAssertTrue(app.navigationBars[name].exists)
                let shot = XCTAttachment(screenshot: app.screenshot())
                shot.name = theme + "-" + name
                shot.lifetime = .keepAlways
                add(shot)
                close.tap()
                XCTAssertTrue(close.waitForNonExistence(timeout: 3))
                XCTAssertTrue(app.staticTexts["Updated pair"].exists)
                XCTAssertTrue(thumbnail.isHittable)
                XCTAssertEqual(thumbnail.frame.midY, position, accuracy: 8)
            }
            app.terminate()
        }
    }

    @MainActor func testChatImagesAcrossSplit() throws {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("Phone to split navigation") }
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); XCUIDevice.shared.orientation = original }
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-light",
                               "--preview-stage2", "--preview-notifications", "--preview-session-switch",
                               "--preview-images", "--preview-markdown-image", "--preview-running"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-preview-recent"].firstMatch
        XCTAssertTrue(session.waitForExistence(timeout: 10))
        session.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        let first = app.buttons["photo-1.png"].firstMatch
        XCTAssertTrue(list.waitForExistence(timeout: 5))
        list.swipeDown(velocity: .fast)
        let y = first.frame.minY
        previewImage(app, first, title: "photo-1.png")
        for orientation: UIDeviceOrientation in [.landscapeLeft, .portrait, .landscapeLeft] {
            XCUIDevice.shared.orientation = orientation
            XCTAssertEqual(app.frame.width > app.frame.height, orientation.isLandscape)
            XCTAssertEqual(composer.value as? String, "Status update")
            if !orientation.isLandscape { XCTAssertEqual(first.frame.minY, y, accuracy: 1) }
            previewImage(app, first, title: "photo-1.png")
        }
        let second = app.buttons["photo-2.png"].firstMatch
        let third = app.buttons["photo-3.png"].firstMatch
        let start = list.coordinate(withNormalizedOffset: CGVector(dx: 0.8, dy: 0.88))
        start.press(forDuration: 0.08, thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.8, dy: 0.16)),
                    withVelocity: .slow, thenHoldForDuration: 0.15)
        checkImageWhitespace(app, first: second, second: third)
        previewImage(app, second, title: "photo-2.png")
        previewImage(app, third, title: "photo-3.png")
        list.swipeUp(velocity: .fast)
        let markdown = app.buttons["chat-markdown-image"].firstMatch
        previewImage(app, markdown, title: "QA sample")
        XCTAssertEqual(composer.value as? String, "Status update")
    }

    @MainActor private func previewImage(_ app: XCUIApplication, _ image: XCUIElement, title: String) {
        let close = app.buttons["Exit full screen"].firstMatch
        XCTAssertTrue(image.wait(for: \.isHittable, toEqual: true, timeout: 5), title)
        let center = image.frame
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: center.midX, dy: center.midY)).tap()
        XCTAssertTrue(app.navigationBars[title].waitForExistence(timeout: 5), title)
        close.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 5))
        XCTAssertTrue(image.wait(for: \.isHittable, toEqual: true, timeout: 5))
    }

    @MainActor func testChatMarkdownImage() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-stage2",
                               "--preview-notifications", "--preview-session-switch", "--preview-images", "--preview-markdown-image"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-preview-recent"]
        if !session.waitForExistence(timeout: 5) { app.buttons["skiff-toggle-sidebar"].tap() }
        session.tap()
        let list = app.scrollViews["skiff-chat-message-list"].firstMatch
        XCTAssertTrue(list.waitForExistence(timeout: 5))
        list.swipeDown(velocity: .fast)
        let attachments = app.buttons.matching(identifier: "chat-attachment-image")
        for index in 0..<3 {
            let thumbnail = attachments.element(boundBy: index)
            let name = "photo-\(index + 1).png"
            XCTAssertTrue(thumbnail.wait(for: \.label, toEqual: name, timeout: 5))
            if !thumbnail.isHittable && thumbnail.frame.midY > list.frame.midY { list.swipeUp() }
            if index == 0 {
                screenshot("chat-attachments-before-opening")
                checkImageWhitespace(app, first: thumbnail)
            } else if index == 1 {
                checkImageWhitespace(app, first: thumbnail, second: attachments.element(boundBy: 2))
            }
            previewImage(app, thumbnail, title: name)
        }
        let image = app.descendants(matching: .any)["chat-markdown-image"].firstMatch
        if !image.isHittable { list.swipeUp() }
        XCTAssertTrue(image.waitForExistence(timeout: 5))
        XCTAssertGreaterThan(image.frame.width, image.frame.height)
        previewImage(app, image, title: "QA sample")
    }

    @MainActor func testNativeChromeSheetsAndEdgeNavigation() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .portrait }
        defer {
            app.terminate()
            if !phone { XCUIDevice.shared.orientation = original }
        }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme,
                                   "--preview-stage2", "--preview-notifications", "--preview-session-switch", "--preview-attachment",
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            func button(_ id: String) -> XCUIElement {
                let control = app.buttons[id].firstMatch
                XCTAssertTrue(control.exists || control.waitForExistence(timeout: 8), id)
                return control
            }
            func shot(_ scene: String) {
                RunLoop.current.run(until: Date().addingTimeInterval(0.35))
                screenshot("chrome-" + theme + "-" + scene)
            }
            func checkBar(_ title: String) {
                XCTAssertTrue(app.navigationBars[title].firstMatch.waitForExistence(timeout: 6), title)
            }
            if !phone { shot("workspace") }
            button(phone ? "skiff-phone-tab-notifications" : "skiff-notification-bell").tap()
            if phone { checkBar("通知中心") }
            func checkIcon(_ id: String, leading: Bool) {
                let control = button(id)
                let frame = control.frame
                let bar = app.navigationBars.firstMatch.frame
                if #available(iOS 26, *) {
                    XCTAssertEqual(frame.width, frame.height, accuracy: 5, id)
                }
                XCTAssertEqual(frame.midX < bar.midX, leading, id)
            }
            if !phone {
                button("skiff-rail-notice").tap()
                XCTAssertEqual(button("skiff-notification-close").label, "关闭")
                checkIcon("skiff-notification-close", leading: false)
            }
            shot("notifications")
            button(phone ? "skiff-phone-tab-bots" : "skiff-notification-close").tap()
            if !phone && !app.buttons["skiff-add-member"].exists {
                button("skiff-toggle-sidebar").tap()
            }
            button("skiff-add-member").tap()
            checkBar("新建派派")
            XCTAssertFalse(button("创建").isEnabled)
            checkIcon("取消", leading: true)
            checkIcon("创建", leading: false)
            shot("form-empty")
            let field = app.descendants(matching: .any)["skiff-member-description"].firstMatch
            XCTAssertTrue(field.waitForExistence(timeout: 5))
            field.tap()
            field.typeText("设计助手")
            XCTAssertTrue(button("创建").isEnabled)
            if !phone {
                // Let the keyboard finish repositioning the iPad form sheet.
                _ = app.keyboards.firstMatch.waitForExistence(timeout: 2)
            }
            checkIcon("创建", leading: false)
            shot("form")
            button("取消").tap()
            if phone {
                button("skiff-sidebar-session-preview-recent").tap()
                let details = button("skiff-chat-member-details")
                shot("chat")
                let attachment = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Release notes.txt")).firstMatch
                XCTAssertTrue(attachment.waitForExistence(timeout: 5))
                attachment.tap()
                checkBar("Release notes.txt")
                shot("attachment")
                button("关闭").tap()
                // UIKit exposes the 40pt glass glyph bounds. Probe the actual 44pt
                // target at the outer edge, including the extra hit slop.
                details.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                    .withOffset(CGVector(dx: 21.5, dy: 0)).tap()
                XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
                let more = button("skiff-member-more")
                shot("profile")
                more.tap()
                button("修改名称").tap()
                checkBar("修改名称")
                let name = app.textFields["skiff-edit-member-name"]
                name.tap()
                name.clearAndEnterText("Design")
                shot("edit")
                button("保存").tap()
                XCTAssertTrue(name.waitForNonExistence(timeout: 5))
                XCTAssertEqual(app.staticTexts["skiff-member-name"].label, "Design")
                XCTAssertTrue(more.waitForExistence(timeout: 6))
                more.tap()
                _ = button("修改名称")
                shot("menu")
                app.coordinate(withNormalizedOffset: CGVector(dx: 0.14, dy: 0.76)).tap()
                let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.001, dy: 0.5))
                let end = app.coordinate(withNormalizedOffset: CGVector(dx: 0.88, dy: 0.5))
                start.press(forDuration: 0.05, thenDragTo: end)
                XCTAssertTrue(details.waitForExistence(timeout: 5))
                app.navigationBars.buttons.firstMatch.tap()
                button("skiff-phone-tab-me").tap()
                button("skiff-account-center").tap()
                checkBar("账号中心")
                shot("account")
                button("skiff-create-pat").tap()
                checkBar("创建令牌")
                shot("account-token")
                button("取消").tap()
                checkBar("账号中心")
                app.navigationBars.buttons.firstMatch.tap()
            } else {
                XCTAssertTrue(field.waitForNonExistence(timeout: 4))
                button("skiff-tablet-user-menu").tap()
                button("设置").tap()
                checkBar("设置")
                shot("settings")
                button("skiff-rail-close").tap()
                button("skiff-tablet-user-menu").tap()
                button("skiff-account-center").tap()
                checkBar("账号中心")
                shot("account")
                button("skiff-account-close").tap()
            }
            showTasks(app)
            button("skiff-new-task").tap()
            checkBar("新建任务")
            shot("new-task")
            button("取消").tap()
            app.terminate()
        }
    }

    @MainActor func testSkillAndTaskSheetNavigation() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone)
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme,
                                   "--preview-stage2",
                                   "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            func tap(_ id: String) {
                let control = app.buttons[id].firstMatch
                XCTAssertTrue(control.waitForExistence(timeout: 8), id)
                for _ in 0..<4 where !control.isHittable { app.swipeUp() }
                control.tap()
            }
            func shot(_ title: String, _ scene: String) {
                XCTAssertTrue(app.navigationBars[title].waitForExistence(timeout: 6))
                screenshot("sheets-" + theme + "-" + scene)
            }
            tap("skiff-phone-tab-me")
            tap("skiff-profile-skills")
            tap("skiff-add-skill")
            XCTAssertTrue(app.textFields["skiff-recommended-skill-search"].waitForExistence(timeout: 6))
            shot("添加技能", "skills")
            tap("自定义创建")
            XCTAssertFalse(app.buttons["skiff-skill-save"].isEnabled)
            shot("添加技能", "skill-custom")
            tap("skiff-add-skill-done")
            app.navigationBars.buttons.firstMatch.tap()
            showTasks(app)
            tap("skiff-new-task")
            XCTAssertFalse(app.buttons["skiff-new-plan-save"].isEnabled)
            shot("新建任务", "plan")
            tap("取消")
            app.terminate()
        }
    }

    @MainActor func testToastStaysBelowTopBarAcrossAvatarSheetProfileAndChat() throws {
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications",
                                   "--preview-session-switch", "--preview-avatar-save-failure", "--preview-avatar-saving",
                                   "--preview-zh", "--preview-" + theme, "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons["skiff-sidebar-session-preview-recent"].tap()
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertTrue(details.waitForExistence(timeout: 8))
            let chatBarBottom = phone ? app.navigationBars.firstMatch.frame.maxY : 0
            details.tap()
            _ = memberMore(app)
            if phone { XCTAssertGreaterThan(app.buttons["skiff-close-pai-details"].frame.minY, chatBarBottom) }
            let dismiss = app.buttons["关闭提示"].firstMatch
            let toast = app.staticTexts["skiff-operation-toast"].firstMatch
            var firstTop: CGFloat?
            func verify(_ name: String) {
                XCTAssertTrue(dismiss.exists)
                // The full-height 44pt dismiss control shares the toast's top edge.
                let top = dismiss.frame.minY
                print("CHROME toast", name, top, "bar", chatBarBottom, app.navigationBars.firstMatch.frame)
                XCTAssertEqual(top, chatBarBottom + 12, accuracy: 0.5)
                if let firstTop { XCTAssertEqual(top, firstTop) } else { firstTop = top }
                screenshot("ios-" + theme + "-" + name)
            }
            openMemberAvatar(app)
            avatarEditorButton(app, "拍照", "Capture").tap()
            let save = avatarEditorButton(app, "保存", "Save")
            save.tap()
            XCTAssertTrue(toast.waitForExistence(timeout: 6))
            XCTAssertTrue(save.isEnabled)
            XCTAssertLessThanOrEqual(dismiss.frame.maxY, save.frame.minY)
            XCTAssertEqual(toast.label, "头像保存失败，请重试。")
            if !phone {
                screenshot("ios-" + theme + "-picker-error")
                app.terminate()
                continue
            }
            verify("picker-error")
            cancelAvatarEditor(app)
            verify("profile-error")
            dismiss.tap()
            XCTAssertTrue(toast.waitForNonExistence(timeout: 2))
            openMemberAvatar(app)
            avatarEditorButton(app, "拍照", "Capture").tap()
            avatarEditorButton(app, "保存", "Save").tap()
            XCTAssertTrue(save.waitForNonExistence(timeout: 8))
            XCTAssertEqual(toast.label, "派派头像已更新")
            verify("profile-success")
            closePaiDetails(app)
            XCTAssertTrue(app.buttons["skiff-send-message"].exists)
            verify("chat")
            app.terminate()
        }
    }

    // Run with the simulator hardware keyboard disconnected so the real
    // on-screen keyboard participates in the safe-area layout.
    @MainActor func testSoftAvatarPickerThemeMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
                let zh = language == "zh"
                let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-session-switch", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                app.buttons["skiff-sidebar-session-preview-recent"].tap()
                let details = app.buttons["skiff-chat-member-details"]
                XCTAssertTrue(details.waitForExistence(timeout: 8))
                screenshot("Soft Avatar chat " + suffix)
                details.tap()
                _ = memberMore(app)
                screenshot("Soft Avatar profile " + suffix)
                openMemberAvatar(app)
                let capture = avatarEditorButton(app, "拍照", "Capture")
                XCTAssertTrue(app.navigationBars[zh ? "调整头像" : "Edit avatar"].exists)
                let web = app.webViews.firstMatch
                web.descendants(matching: .any)[zh ? "蜜糖帆船" : "Sailboat"].firstMatch.tap()
                XCTAssertTrue(capture.wait(for: \.isHittable, toEqual: true, timeout: 5))
                let viewport = web.frame
                let shutter = capture.frame
                if viewport.width > 560 {
                    XCTAssertGreaterThan(shutter.midX, viewport.midX)
                    XCTAssertEqual(shutter.maxX, viewport.maxX - 16, accuracy: 2)
                } else {
                    XCTAssertEqual(shutter.midX, viewport.midX, accuracy: 2)
                }
                XCTAssertEqual(shutter.maxY, viewport.maxY, accuracy: 20)
                screenshot("Avatar sailboat " + suffix)
                if phone {
                    capture.tap()
                } else {
                    XCUIDevice.shared.orientation = .portrait
                    let settled = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
                        let sheet = web.frame, screen = app.frame
                        return screen.width < screen.height && abs(sheet.midX - screen.midX) < 2
                            && abs(sheet.width - viewport.width) < 2
                    }, object: nil)
                    XCTAssertEqual(XCTWaiter.wait(for: [settled], timeout: 5), .completed)
                    screenshot("Avatar portrait " + suffix)
                    // WebKit can retain landscape accessibility coordinates after the sheet moves.
                    let offset = CGVector(dx: shutter.midX - viewport.maxX, dy: shutter.midY - viewport.maxY)
                    web.coordinate(withNormalizedOffset: CGVector(dx: 1, dy: 1)).withOffset(offset).tap()
                }
                screenshot("Avatar photo " + suffix)
                let save = avatarEditorButton(app, "保存", "Save")
                save.tap()
                XCTAssertTrue(save.waitForNonExistence(timeout: 8))
                let toast = app.staticTexts["skiff-operation-toast"].firstMatch
                XCTAssertTrue(toast.exists || toast.waitForExistence(timeout: 3))
                XCTAssertEqual(toast.label, zh ? "派派头像已更新" : "Pai avatar updated")
                screenshot("Avatar success toast " + suffix)
                app.buttons[zh ? "关闭提示" : "Dismiss toast"].firstMatch.tap()
                openMemberAvatar(app)
                avatarEditorButton(app, "拍照", "Capture")
                screenshot("Avatar reopened " + suffix)
                if phone {
                    let hex = web.textFields.firstMatch
                    hex.tap()
                    let keyboard = app.keyboards.firstMatch
                    if keyboard.waitForExistence(timeout: 2), keyboard.frame.height > 100 {
                        screenshot("Avatar keyboard " + suffix)
                        XCTAssertLessThanOrEqual(hex.frame.maxY, keyboard.frame.minY)
                        XCTAssertLessThanOrEqual(capture.frame.maxY, keyboard.frame.minY)
                        XCTAssertTrue(capture.isHittable)
                    }
                }
                cancelAvatarEditor(app)
                app.terminate()
            }
        }
    }

    @MainActor private func openMemberAvatar(_ app: XCUIApplication) {
        memberMore(app).tap()
        let action = app.buttons["skiff-member-avatar"].firstMatch
        XCTAssertTrue(action.waitForExistence(timeout: 5))
        action.tap()
    }

    @MainActor private func memberMore(_ app: XCUIApplication) -> XCUIElement {
        let more = app.buttons["skiff-member-more"]
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        return more
    }

    @discardableResult
    @MainActor private func avatarEditorButton(_ app: XCUIApplication, _ zh: String, _ en: String) -> XCUIElement {
        let buttons = app.webViews.firstMatch.buttons
        let button = buttons.matching(NSPredicate(format: "label IN %@", [zh, en])).firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 15))
        XCTAssertFalse(buttons.matching(NSPredicate(format: "label IN %@", ["Presets", "预设头像"])).firstMatch.exists)
        return button
    }

    @MainActor private func cancelAvatarEditor(_ app: XCUIApplication) {
        let cancel = NSPredicate(format: "label IN %@", ["取消", "Cancel"])
        XCTAssertFalse(app.webViews.firstMatch.buttons.matching(cancel).firstMatch.exists)
        app.navigationBars.buttons.matching(cancel).firstMatch.tap()
    }

    @MainActor private func chatAvatar(_ app: XCUIApplication) -> Data {
        if app.buttons["skiff-member-more"].exists {
            closePaiDetails(app)
            XCTAssertTrue(app.buttons["skiff-member-more"].waitForNonExistence(timeout: 5))
        }
        let portrait = app.descendants(matching: .any)["skiff-chat-portrait"].firstMatch
        XCTAssertTrue(portrait.waitForExistence(timeout: 8))
        return portrait.screenshot().pngRepresentation
    }

    @MainActor func testJellyAvatarCaptureRetryAndCancel() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let theme = phone ? "light" : "dark"
        let zh = phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        app.launchArguments = ["--preview", "--preview-avatar-layers", "--ui-testing-fresh", "--preview-notifications",
                               "--preview-avatar-save-failure", "--preview-session-switch", zh ? "--preview-zh" : "--preview-en", "--preview-" + theme,
                               "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        XCTAssertTrue(app.buttons["skiff-sidebar-session-preview-recent"].waitForExistence(timeout: 15))
        app.buttons["skiff-sidebar-session-preview-recent"].tap()
        let details = app.buttons["skiff-chat-member-details"]
        XCTAssertTrue(details.waitForExistence(timeout: 8))
        let before = chatAvatar(app)
        details.tap()
        openMemberAvatar(app)
        let web = app.webViews.firstMatch
        let capture = avatarEditorButton(app, "拍照", "Capture")
        let save = web.buttons[zh ? "保存" : "Save"]
        XCTAssertTrue(web.frame.contains(capture.frame))
        screenshot("Jelly default " + theme)
        web.descendants(matching: .any)[zh ? "薄荷冰" : "Mint"].firstMatch.tap()
        web.descendants(matching: .any)[zh ? "蜜糖帆船" : "Sailboat"].firstMatch.tap()
        let reset = web.buttons[zh ? "恢复视角" : "Reset view"]
        XCTAssertGreaterThanOrEqual(reset.frame.width, 44)
        XCTAssertGreaterThanOrEqual(reset.frame.height, 44)
        let center = web.coordinate(withNormalizedOffset: CGVector(dx: web.frame.width > 560 ? 0.25 : 0.5, dy: 0.2))
        center.press(forDuration: 0.15, thenDragTo: center.withOffset(CGVector(dx: 52, dy: 22)))
        screenshot("Jelly rotated " + theme)
        reset.tap()
        capture.tap()
        XCTAssertTrue(save.waitForExistence(timeout: 5))
        XCTAssertFalse(capture.exists)
        screenshot("Jelly frozen " + theme)
        web.buttons[zh ? "重拍" : "Retake"].tap()
        XCTAssertTrue(capture.waitForExistence(timeout: 5))
        capture.tap()
        save.tap()
        let toast = app.staticTexts["skiff-operation-toast"].firstMatch
        XCTAssertTrue(toast.waitForExistence(timeout: 6))
        XCTAssertEqual(toast.label, zh ? "头像保存失败，请重试。" : "Could not save the avatar. Try again.")
        XCTAssertTrue(save.isEnabled)
        screenshot("Jelly retry " + theme)
        save.tap()
        XCTAssertTrue(save.waitForNonExistence(timeout: 8))
        XCTAssertEqual(toast.label, zh ? "派派头像已更新" : "Pai avatar updated")
        app.buttons[zh ? "关闭提示" : "Dismiss toast"].firstMatch.tap()
        XCTAssertTrue(toast.waitForNonExistence(timeout: 3))
        let after = chatAvatar(app)
        XCTAssertNotEqual(before, after)
        screenshot("Jelly saved " + theme)
        details.tap()
        openMemberAvatar(app)
        XCTAssertTrue(capture.waitForExistence(timeout: 15))
        screenshot("Jelly reopened " + theme)
        web.descendants(matching: .any)[zh ? "鸢尾紫" : "Iris"].firstMatch.tap()
        capture.tap()
        cancelAvatarEditor(app)
        XCTAssertTrue(save.waitForNonExistence(timeout: 8))
        XCTAssertEqual(chatAvatar(app), after)
    }

    @MainActor func testEllaExclusiveAvatarPickerBothThemes() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let original = XCUIDevice.shared.orientation
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        if tablet { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if tablet { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--preview-avatar-layers", "--ui-testing-fresh", "--preview-notifications", "--preview-session-switch", "--preview-en", "--preview-" + theme,
                                   "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let ella = app.descendants(matching: .any)["skiff-member-row-preview-bot"]
            XCTAssertTrue(ella.waitForExistence(timeout: 8))
            screenshot("Ella sidebar " + theme)
            let recent = app.buttons["skiff-sidebar-session-preview-recent"]
            XCTAssertTrue(recent.waitForExistence(timeout: 8))
            recent.tap()
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertTrue(details.waitForExistence(timeout: 8))
            screenshot("Ella chat " + theme)
            let before = chatAvatar(app)
            details.tap()
            openMemberAvatar(app)
            avatarEditorButton(app, "拍照", "Capture").tap()
            screenshot("Ella photo " + theme)
            cancelAvatarEditor(app)
            XCTAssertTrue(app.webViews.firstMatch.waitForNonExistence(timeout: 8))
            XCTAssertEqual(chatAvatar(app), before)
            app.terminate()
        }
    }

    @MainActor func testSoftAvatarTaskRowsInBothThemes() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--preview-stage2", "--ui-testing-fresh", "--preview-en", "--preview-" + theme]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            showTasks(app)
            XCTAssertTrue(app.buttons["skiff-task-task-preview-release"].waitForExistence(timeout: 8))
            screenshot("Soft Avatar task rows " + (phone ? "iPhone-" : "iPad-") + theme)
            app.terminate()
        }
    }

    @MainActor func testProfileAndComposerSoftwareKeyboard() throws {
        guard ProcessInfo.processInfo.environment["SKIFF_SOFTWARE_KEYBOARD"] == "1" else {
            throw XCTSkip("Disconnect the simulator hardware keyboard and set TEST_RUNNER_SKIFF_SOFTWARE_KEYBOARD=1.")
        }
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-session-switch", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons["skiff-sidebar-session-preview-recent"].tap()
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            let keyboard = app.keyboards.firstMatch
            func checkKeyboard(_ controls: [XCUIElement]) {
                XCTAssertTrue(keyboard.waitForExistence(timeout: 6), "Enable the simulator software keyboard for this test")
                let visibleFrame = keyboard.frame.intersection(app.frame)
                XCTAssertGreaterThan(visibleFrame.height, 100, "Keyboard must be visibly onscreen, not merely present in the accessibility tree: \(keyboard.frame)")
                XCTAssertTrue(keyboard.keys.firstMatch.waitForExistence(timeout: 5))
                XCTAssertTrue(keyboard.keys.allElementsBoundByIndex.contains { $0.isHittable }, "Software keyboard keys must be reachable")
                for control in controls {
                    XCTAssertTrue(control.isHittable, control.debugDescription)
                    XCTAssertLessThanOrEqual(control.frame.maxY, keyboard.frame.minY + 2, control.debugDescription)
                }
            }
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            composer.tap()
            composer.typeText("Keyboard")
            checkKeyboard([composer, app.buttons["skiff-send-message"]])
            screenshot("Software keyboard composer " + suffix)
            let details = app.buttons["skiff-chat-member-details"]
            details.tap()
            XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
            let more = app.buttons["skiff-member-more"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            for editingName in [true, false] {
                more.tap()
                app.buttons[editingName ? (zh ? "修改名称" : "Rename") : (zh ? "编辑简介" : "Edit summary")].tap()
                let input = editingName ? app.textFields["skiff-edit-member-name"] : app.textViews["skiff-edit-member-summary"]
                XCTAssertTrue(input.waitForExistence(timeout: 8))
                let save = app.buttons[zh ? "保存" : "Save"]
                checkKeyboard([input, save])
                screenshot("Software keyboard " + (editingName ? "rename " : "summary ") + suffix)
                app.buttons[zh ? "取消" : "Cancel"].tap()
                XCTAssertTrue(input.waitForNonExistence(timeout: 8))
            }
            app.terminate()
        }
    }

    @MainActor func testCleanComposerInBothAppearances() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-running",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons["skiff-sidebar-session-preview-recent"].tap()
            let status = app.staticTexts["skiff-composer-model-status"]
            XCTAssertTrue(app.buttons["skiff-send-message"].waitForExistence(timeout: 8))
            XCTAssertFalse(status.exists)
            let composer = app.descendants(matching: .any)["skiff-chat-composer"]
            let send = app.buttons["skiff-send-message"]
            let bookmark = app.buttons["skiff-chat-activity"]
            XCTAssertTrue(composer.exists && send.exists && send.isEnabled && !bookmark.exists)
            XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Shift+Enter")).firstMatch.exists)
            screenshot("Clean composer " + suffix)
            composer.tap()
            composer.typeText(" focus")
            XCTAssertTrue((composer.value as? String)?.contains("focus") == true)
            XCTAssertTrue(send.isEnabled && !bookmark.exists && !status.exists)
            screenshot("Clean composer focused " + suffix)
            app.terminate()
        }
    }

    @MainActor func testWorkspaceThemeComposerStates() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        for theme in ["light", "dark"] {
            let prefix = "workspace-theme-\(phone ? "iphone" : "ipad")-\(theme)"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-\(theme)",
                                   "--preview-notifications", "--preview-session-switch"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let row = app.buttons["skiff-sidebar-session-preview-recent"]
            XCTAssertTrue(row.waitForExistence(timeout: 10))
            row.tap()
            if !phone { XCTAssertTrue(row.isSelected) }
            let input = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            let send = app.buttons["skiff-send-message"]
            XCTAssertTrue(send.waitForExistence(timeout: 8))
            XCTAssertFalse(send.isEnabled)
            screenshot(prefix + "-empty")
            input.tap()
            input.typeText("Status update for visual review")
            XCTAssertTrue(send.isEnabled)
            screenshot(prefix + "-focused")
            app.terminate()
        }
    }

    @MainActor func test710ResendConfirmation() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        let original = XCUIDevice.shared.orientation
        if tablet { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if tablet { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-session-switch",
                                   "--preview-notifications", "--preview-send-failure", "--preview-" + language, "--preview-" + theme]
            app.launch()
            let chat = app.buttons["skiff-sidebar-session-preview-recent"]
            XCTAssertTrue(chat.waitForExistence(timeout: 12))
            chat.tap()
            let input = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            XCTAssertTrue(input.waitForExistence(timeout: 8))
            input.tap()
            input.typeText("Summarize this week’s updates and list the remaining tasks.")
            app.buttons["skiff-send-message"].tap()
            let failed = app.buttons["skiff-send-failed"]
            XCTAssertTrue(failed.waitForExistence(timeout: 8))
            XCTAssertGreaterThanOrEqual(failed.frame.width, 44)
            screenshot("710-" + theme + "-failed")
            failed.tap()
            let alert = app.alerts.firstMatch
            XCTAssertTrue(alert.waitForExistence(timeout: 4))
            XCTAssertTrue(alert.staticTexts[zh ? "派派所在的设备已离线，请在设备上线后重发。" : "This Pai’s device is offline. Resend when it’s online."].exists)
            screenshot("710-" + theme + "-confirm")
            alert.buttons[zh ? "取消" : "Cancel"].tap()
            XCTAssertTrue(failed.exists)
            failed.tap()
            alert.buttons[zh ? "重新发送" : "Resend"].tap()
            XCTAssertTrue(failed.waitForNonExistence(timeout: 4))
            app.terminate()
        }
    }

    @MainActor func test652SendFromHistoryWithKeyboard() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stream-resize", "--preview-en", "--preview-light"]
        app.launch()
        let row = app.buttons["skiff-sidebar-session-preview-stream-resize"]
        XCTAssertTrue(row.waitForExistence(timeout: 12))
        row.tap()
        let editor = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 8))
        let history = app.scrollViews["skiff-chat-message-list"].firstMatch
        let send = app.buttons["skiff-send-message"]
        editor.tap()
        for i in 1...3 {
            editor.typeText("Round \(i)")
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
            send.tap()
        }
        // Type before dragging: XCUI typing can resize the keyboard and restore the tail.
        editor.typeText("Return to the latest")
        history.swipeDown(velocity: .fast)
        if !keyboard.exists { editor.tap() }
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        let viewport = history.frame
        let area = CGRect(x: viewport.minX + 16, y: viewport.maxY - 190, width: viewport.width - 32, height: 170)
        send.tap()

        // A lazy stack can report visible accessibility elements while rendering a blank frame.
        let gray = try XCTUnwrap(CGContext(data: nil, width: 320, height: 100, bitsPerComponent: 8,
                                          bytesPerRow: 320, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
        for _ in 0..<5 {
            let shot = XCUIScreen.main.screenshot()
            let image = shot.image
            let crop = try XCTUnwrap(image.cgImage?.cropping(to: area.applying(.init(scaleX: image.scale, y: image.scale))))
            gray.draw(crop, in: CGRect(x: 0, y: 0, width: 320, height: 100))
            if !Data(bytes: try XCTUnwrap(gray.data), count: 32000).contains(where: { $0 < 170 }) {
                add(XCTAttachment(screenshot: shot))
                XCTFail("Empty transcript after sending from history")
            }
        }
        XCTAssertTrue(keyboard.exists)
        let tails = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Stream tail "))
        let visible = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            tails.allElementsBoundByIndex.contains { viewport.contains($0.frame) }
        }, object: nil)
        XCTAssertEqual(XCTWaiter.wait(for: [visible], timeout: 5), .completed)
    }

    @MainActor func testImageStreamBottom() { checkGrowingTranscript(images: true) }

    @MainActor func testLargeImageStreamBottom() { checkGrowingTranscript(images: true, large: true) }

    @MainActor func testGrowingTranscriptStaysVisibleWithKeyboardAndDoesNotPullHistoryDown() {
        checkGrowingTranscript(images: false)
    }

    @MainActor private func checkGrowingTranscript(images: Bool, large: Bool = false) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        let theme = phone != large ? "light" : "dark"
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stream-resize", "--preview-en", "--preview-" + theme]
        if large { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
        if images { app.launchArguments.append("--preview-stream-images") }
        app.launch()
        let conversation = app.buttons["skiff-sidebar-session-preview-stream-resize"]
        XCTAssertTrue(conversation.waitForExistence(timeout: 12))
        conversation.tap()
        let history = app.scrollViews["skiff-chat-message-list"].firstMatch
        let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(history.waitForExistence(timeout: 8))
        XCTAssertTrue(composer.waitForExistence(timeout: 8))
        let tail = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Stream tail ")).firstMatch

        func visible(_ element: XCUIElement) -> Bool {
            guard element.exists else { return false }
            let frame = element.frame
            let visibleFrame = history.frame.intersection(app.frame)
            if images && frame.maxY + 24 > min(visibleFrame.maxY, composer.frame.minY) { return false }
            return !frame.isEmpty && visibleFrame.insetBy(dx: -2, dy: -2).contains(frame)
        }
        func tailNumber() -> Int? {
            guard visible(tail) else { return nil }
            return tail.label.split(separator: " ").last.flatMap { Int($0) }
        }
        func wait(_ seconds: TimeInterval, _ test: @escaping () -> Bool) -> Bool {
            let condition = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in test() }, object: nil)
            return XCTWaiter.wait(for: [condition], timeout: seconds) == .completed
        }

        if images {
            XCTAssertTrue(history.buttons["review-3-2.png"].firstMatch.waitForExistence(timeout: 5))
        }
        screenshot("Long history")
        composer.tap(); composer.typeText("Check the release")
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        app.buttons["skiff-send-message"].tap()
        if images {
            let thinking = history.descendants(matching: .any)["skiff-chat-thinking"].firstMatch
            history.swipeUp()
            XCTAssertTrue(wait(4) { visible(thinking) })
            screenshot("Image thinking")
        }
        screenshot("Send")
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stop-reply-")).firstMatch.waitForExistence(timeout: 5))
        screenshot("Running")
        XCTAssertTrue(wait(8) { tailNumber() != nil }, "The growing reply's tail is visible with the keyboard open")
        let first = tailNumber() ?? 0
        XCTAssertTrue(wait(7) { (tailNumber() ?? 0) > first }, "Streaming growth keeps the latest content in the viewport")
        screenshot("Growing transcript with keyboard " + theme)

        app.coordinate(withNormalizedOffset: CGVector(dx: 0.97, dy: 0.27)).tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5))
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        XCTAssertTrue(wait(6) { tailNumber() != nil }, "Reopening the keyboard during an active stream does not strand the viewport")
        screenshot("Growing transcript after keyboard resize " + theme)

        // Index queries can each observe a different layout and consume most of the stream.
        func visibleCheckpoint(_ expected: String? = nil) -> String? {
            guard let snapshot = try? history.snapshot() else { return nil }
            let frame = snapshot.frame.intersection(app.frame)
            let bottom = images ? min(frame.maxY, composer.frame.minY) - 24 : frame.maxY + 2
            func find(_ node: XCUIElementSnapshot) -> String? {
                if node.elementType == .staticText, node.label.hasPrefix("History checkpoint "),
                   expected == nil || node.label == expected, !node.frame.isEmpty, node.frame.maxY <= bottom,
                   frame.insetBy(dx: -2, dy: -2).contains(node.frame) { return node.label }
                for child in node.children {
                    if let label = find(child) { return label }
                }
                return nil
            }
            return find(snapshot)
        }
        // The scroll view extends under the toolbar. Exercise the exposed transcript in both directions.
        func dragHistory(towardLatest: Bool) {
            let activity = app.buttons["skiff-chat-activity"]
            let topControl = activity.exists ? activity : app.buttons["skiff-chat-portrait"]
            let frame = history.frame.intersection(app.frame)
            let upper = max(frame.minY, topControl.frame.maxY) + 16
            let lower = min(frame.maxY, composer.frame.minY) - 24
            XCTAssertLessThan(upper, lower)
            let origin = app.coordinate(withNormalizedOffset: .zero)
            let top = origin.withOffset(CGVector(dx: frame.midX, dy: upper))
            let bottom = origin.withOffset(CGVector(dx: frame.midX, dy: lower))
            let start = towardLatest ? bottom : top
            // A return flick needs to cover the text appended while reading, too.
            start.press(forDuration: 0.05, thenDragTo: towardLatest ? top : bottom,
                        withVelocity: towardLatest ? .init(rawValue: 2400) : .fast, thenHoldForDuration: 0)
        }
        var earlier: String?
        for _ in 0..<(images ? 10 : 5) {
            dragHistory(towardLatest: false)
            earlier = visibleCheckpoint()
            if earlier != nil { break }
        }
        guard let earlier else { return XCTFail("Couldn't scroll to a historical message") }
        XCTAssertFalse(visible(tail))
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stop-reply-")).firstMatch.exists)
        let afterGrowth = XCTNSPredicateExpectation(predicate: NSPredicate(value: false), object: nil)
        _ = XCTWaiter.wait(for: [afterGrowth], timeout: 2)
        XCTAssertEqual(visibleCheckpoint(earlier), earlier, "New stream content must not pull someone reading history back to the end")
        XCTAssertFalse(visible(tail))
        screenshot("Reading history during stream " + theme)

        var resumed: Int?
        for _ in 0..<(images ? 14 : 7) {
            if let number = tailNumber() { resumed = number; break }
            dragHistory(towardLatest: true)
        }
        // A final fling may still be settling when XCTest returns from the swipe.
        if resumed == nil {
            XCTAssertTrue(wait(6) {
                resumed = tailNumber()
                return resumed != nil
            }, "The reader could not return to the stream")
        }
        guard let resumed else { return }
        XCTAssertTrue(wait(7) { (tailNumber() ?? 0) > resumed }, "Returning to the bottom resumes following")
        screenshot("Stream follow resumed " + theme)
    }

    @MainActor func testCurrentConversationWorkAndBlankTap() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("en", "light"), ("zh", "dark")] {
            let en = language == "en"
            let suffix = (phone ? "iPhone-" : "iPad-") + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-active-workers", "--preview-notifications",
                                   "--preview-thinking", "--preview-" + language, "--preview-" + theme]
            app.launch()
            let idle = app.buttons["skiff-sidebar-session-preview-recent"]
            let busy = app.buttons["skiff-sidebar-session-preview-active-workers"]
            XCTAssertTrue(idle.waitForExistence(timeout: 12))
            idle.tap()
            let composer = app.descendants(matching: .any)["skiff-chat-composer"].firstMatch
            XCTAssertTrue(composer.waitForExistence(timeout: 8))
            let running = app.buttons["skiff-chat-activity"]
            XCTAssertFalse(running.exists, "A different session of the same Pai owns the workers")
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            XCTAssertTrue(busy.waitForExistence(timeout: 8))
            busy.tap()
            XCTAssertTrue(running.waitForExistence(timeout: 8))
            XCTAssertEqual(running.label, en ? "In progress" : "进行中")
            running.tap()
            XCTAssertTrue(app.staticTexts[en ? "2 devices at work" : "2 台设备在工作"].waitForExistence(timeout: 5))
            let queued = app.descendants(matching: .any)["skiff-activity-device-preview-server"].firstMatch
            let executing = app.descendants(matching: .any)["skiff-activity-device-preview-mac"].firstMatch
            XCTAssertTrue(queued.waitForExistence(timeout: 5))
            XCTAssertTrue(executing.exists)
            screenshot("Current conversation workers " + suffix)
            closePanel(app)
            XCTAssertTrue(queued.waitForNonExistence(timeout: 5))

            composer.tap()
            composer.typeText("Check")
            let keyboard = app.keyboards.firstMatch
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
            screenshot("Composer keyboard " + suffix)
            if phone {
                running.tap()
                XCTAssertTrue(queued.waitForExistence(timeout: 5))
                screenshot("Running over draft " + suffix)
                closePanel(app)
                XCTAssertTrue(queued.waitForNonExistence(timeout: 5))
                XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
                XCTAssertTrue((composer.value as? String)?.contains("Check") == true)
            }
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.96, dy: 0.39)).tap()
            XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5))
            XCTAssertTrue((composer.value as? String)?.contains("Check") == true)
            screenshot("Composer keyboard dismissed " + suffix)

            composer.tap() // Sending while focused must not require a second tap.
            app.buttons["skiff-send-message"].tap()
            let stop = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-stop-reply-")).firstMatch
            XCTAssertTrue(stop.waitForExistence(timeout: 4))
            XCTAssertFalse(app.staticTexts[en ? "Thinking" : "思考中"].exists)
            XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-thinking"].exists)
            XCTAssertFalse(app.staticTexts[en ? "Replying" : "回复中"].exists)
            XCTAssertTrue(running.exists)
            screenshot("Activity before first token " + suffix)
            XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", en ? "Working on" : "正在处理")).firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(app.descendants(matching: .any)["skiff-chat-thinking"].exists)
            screenshot("First token " + suffix)
            app.terminate()
        }
    }

    @MainActor func testRunningBookmarkAndSendButtonInBothAppearances() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            for hasRunning in [true, false] {
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-notifications", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                if hasRunning { app.launchArguments.append("--preview-running") }
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                app.buttons["skiff-sidebar-session-preview-recent"].tap()
                let send = app.buttons["skiff-send-message"]
                let composer = app.descendants(matching: .any)["skiff-chat-composer"]
                XCTAssertTrue(send.waitForExistence(timeout: 8))
                XCTAssertTrue(composer.exists)
                XCTAssertEqual(send.isEnabled, hasRunning)
                let bookmark = app.buttons["skiff-chat-activity"]
                XCTAssertFalse(bookmark.exists, "Other-member activity is not shown on this composer")
                screenshot("Composer " + (hasRunning ? "with draft " : "idle ") + suffix)
                if hasRunning {
                    composer.tap()
                    composer.typeText(" focus")
                    XCTAssertTrue((composer.value as? String)?.contains("focus") == true)
                    XCTAssertTrue(!bookmark.exists && send.isEnabled)
                    screenshot("Composer focused " + suffix)
                }
                app.terminate()
            }
        }
    }

    @MainActor func testStage3AccountCenterNativeFlow() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            showPaiSettings(app, account: true)
            let storage = app.buttons["skiff-pai-engine"].firstMatch
            let account = app.buttons["skiff-account-center"].firstMatch
            XCTAssertTrue(account.waitForExistence(timeout: 10))
            account.tap()
            let centerTitle = zh ? "账号中心" : "Account center"
            XCTAssertTrue(app.staticTexts[centerTitle].firstMatch.waitForExistence(timeout: 8))
            let create = app.buttons["skiff-create-pat"]
            XCTAssertTrue(create.waitForExistence(timeout: 10))
            if UIDevice.current.userInterfaceIdiom == .phone { XCTAssertFalse(app.tabBars.firstMatch.exists) }
            XCTAssertFalse(storage.exists)
            screenshot("Stage3 account native " + suffix)
            let email = app.buttons["skiff-account-email"]
            XCTAssertTrue(email.exists)
            email.tap()
            let change = app.buttons["skiff-account-change-contact"]
            XCTAssertTrue(change.waitForExistence(timeout: 8))
            change.tap()
            XCTAssertTrue(app.textFields["skiff-account-code"].waitForExistence(timeout: 8))
            screenshot("Stage3 contact existing verification " + suffix)
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(create.waitForExistence(timeout: 8))
            let deletion = app.buttons["skiff-account-delete"]
            if !deletion.isHittable { app.swipeUp() }
            XCTAssertTrue(deletion.exists)
            deletion.tap()
            XCTAssertTrue(app.textFields["skiff-account-delete-identifier"].waitForExistence(timeout: 8))
            screenshot("Stage3 account deletion " + suffix)
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(create.waitForExistence(timeout: 8))
            create.tap()
            let name = app.textFields["skiff-pat-name"]
            XCTAssertTrue(name.waitForExistence(timeout: 8))
            name.tap()
            name.typeText("QA token")
            app.buttons[zh ? "创建" : "Create"].firstMatch.tap()
            XCTAssertTrue(app.textFields["skiff-account-code"].waitForExistence(timeout: 8))
            screenshot("Stage3 account reauthentication " + suffix)
            let code = app.textFields["skiff-account-code"]
            code.tap()
            code.typeText("123456")
            app.buttons[zh ? "验证" : "Verify"].firstMatch.tap()
            let copy = app.buttons[zh ? "复制令牌" : "Copy token"]
            XCTAssertTrue(copy.waitForExistence(timeout: 8))
            copy.tap()
            copy.tap()
            XCTAssertTrue(copy.isHittable)
            XCTAssertEqual(app.staticTexts["skiff-operation-toast"].firstMatch.label, zh ? "已复制" : "Copied")
            screenshot("Stage3 PAT one-time token " + suffix)
            app.buttons[zh ? "关闭" : "Close"].firstMatch.tap()
            XCTAssertTrue(app.staticTexts["QA token"].waitForExistence(timeout: 8))
            app.terminate()
        }
    }

    @MainActor func testStage4SchedulesNativeNavigationAndManagement() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone {
                let labels = ["bots", "nodes", "notifications", "me"].map { app.buttons["skiff-phone-tab-" + $0].label }
                XCTAssertEqual(labels, zh ? ["对话", "设备", "通知", "我的"] : ["Chats", "Devices", "Notifications", "Me"])
                app.buttons["skiff-phone-tab-me"].tap()
                XCTAssertFalse(app.buttons["skiff-profile-schedules"].exists)
                screenshot("Stage4 profile " + suffix)
            }
            let active = "preview-schedule-active"
            let paused = "preview-schedule-paused"
            let completed = "preview-schedule-completed"
            func open(_ id: String) {
                if phone && app.buttons["skiff-schedule-run-" + active].exists ||
                    phone && app.buttons["skiff-schedule-run-" + paused].exists {
                    app.navigationBars.buttons.firstMatch.tap()
                }
                app.buttons["skiff-schedule-" + id].firstMatch.tap()
                XCTAssertTrue(app.buttons["skiff-schedule-run-" + id].waitForExistence(timeout: 5))
            }
            func schedules() {
                showTasks(app)
                app.buttons["skiff-task-schedules"].firstMatch.tap()
                XCTAssertTrue(app.textFields["skiff-schedule-query"].firstMatch.waitForExistence(timeout: 8))
                open(active)
            }
            schedules()
            let toggle = app.switches["skiff-schedule-toggle-" + active]
            XCTAssertTrue(toggle.waitForExistence(timeout: 8))
            XCTAssertEqual(toggle.value as? String, "1")
            XCTAssertFalse(app.switches["skiff-schedule-toggle-" + completed].exists)
            screenshot("Stage4 schedules " + suffix)
            open(paused)
            let details = app.buttons["skiff-schedule-error-toggle"].firstMatch
            XCTAssertTrue(details.waitForExistence(timeout: 4))
            details.tap()
            XCTAssertTrue(app.staticTexts["skiff-schedule-error-detail"].firstMatch.waitForExistence(timeout: 4))
            screenshot("Stage4 failure " + suffix)
            details.tap()
            open(active)
            let delete = app.buttons["skiff-schedule-delete-" + active]
            delete.tap()
            let alert = app.alerts.firstMatch
            XCTAssertTrue(alert.waitForExistence(timeout: 8))
            screenshot("Stage4 delete confirmation " + suffix)
            alert.buttons[zh ? "取消" : "Cancel"].tap()
            XCTAssertTrue(alert.waitForNonExistence(timeout: 8))
            if language == "zh" && theme == "light" {
                toggle.tap()
                XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", "0"), object: toggle)], timeout: 5), .completed)
                toggle.tap()
                XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", "1"), object: toggle)], timeout: 5), .completed)
                open(paused)
                let pausedToggle = app.switches["skiff-schedule-toggle-" + paused]
                XCTAssertTrue(pausedToggle.exists)
                pausedToggle.tap()
                XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", "1"), object: pausedToggle)], timeout: 5), .completed)
                open(active)
                let run = app.buttons["skiff-schedule-run-" + active]
                run.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-operation-toast"].waitForExistence(timeout: 3))
                screenshot("Stage4 run toast " + suffix)
                let chat = app.buttons["skiff-schedule-chat-" + active]
                chat.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts[zh ? "交付助手" : "Delivery assistant"].firstMatch.exists)
                screenshot("Stage4 dedicated conversation " + suffix)
                if phone {
                    app.navigationBars.buttons.firstMatch.tap()
                }
                schedules()
                XCTAssertTrue(delete.waitForExistence(timeout: 8))
                delete.tap()
                alert.buttons["删除"].tap()
                XCTAssertTrue(delete.waitForNonExistence(timeout: 8))
            }
            app.terminate()
        }
    }

    @MainActor func testManualClientUpdate() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme]
            if !zh { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            let toggle = app.switches.matching(NSPredicate(format: "identifier == %@ OR label IN %@", "node-auto-update", ["自动更新", "Automatic updates"])).firstMatch
            XCTAssertTrue(app.staticTexts["/Users/demo/Projects"].waitForExistence(timeout: 6))
            XCTAssertFalse(toggle.exists)
            app.buttons["skiff-node-more"].tap()
            let item = app.buttons[zh ? "客户端更新" : "Client update"]
            XCTAssertTrue(item.waitForExistence(timeout: 5))
            screenshot("Client menu " + theme)
            item.tap()
            XCTAssertTrue(app.staticTexts[zh ? "有可用更新" : "Update available"].waitForExistence(timeout: 8))
            XCTAssertFalse(toggle.exists)
            screenshot("Client update " + theme)
            let update = app.buttons[zh ? "检查并更新" : "Check and update"]
            update.tap()
            XCTAssertTrue(app.staticTexts[zh ? "正在检查更新…" : "Checking for updates…"].firstMatch.waitForExistence(timeout: 4))
            XCTAssertFalse(update.isEnabled)
            screenshot("Client checking " + theme)
            app.buttons[zh ? "关闭" : "Close"].tap()
            XCTAssertTrue(app.staticTexts["node-update-notice"].waitForExistence(timeout: 5))
            XCTAssertFalse(toggle.exists)
            screenshot("Client detail " + theme)
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            showPaiSettings(app)
            XCTAssertFalse(toggle.exists)
            screenshot("Client settings " + theme)
            app.terminate()
        }
    }

    @MainActor func testDeviceAliasRenameMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            let rename = zh ? "修改设备名称" : "Rename device"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone { app.buttons["skiff-phone-tab-nodes"].tap() }
            else { app.buttons["skiff-rail-nodes"].firstMatch.tap() }
            let mac = app.buttons["skiff-node-row-preview-mac"]
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            XCTAssertTrue(mac.label.contains("Studio Workspace"))
            mac.tap()
            let more = app.buttons["skiff-node-more"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            more.tap()
            let renameAction = app.buttons[rename].firstMatch
            XCTAssertTrue(renameAction.waitForExistence(timeout: 5))
            screenshot("Device alias menu " + suffix)
            renameAction.tap()
            let input = app.textFields["skiff-node-alias-input"]
            let save = app.buttons["skiff-node-alias-save"]
            XCTAssertTrue(input.waitForExistence(timeout: 5))
            XCTAssertEqual(input.value as? String, "Studio Workspace")
            screenshot("Device alias editor " + suffix)
            input.tap()
            if !zh && theme == "dark" {
                input.clearAndEnterText(String(repeating: "A", count: 61))
                XCTAssertFalse(save.isEnabled)
                XCTAssertTrue(app.staticTexts["skiff-node-alias-error"].waitForExistence(timeout: 5))
                XCTAssertTrue(input.exists)
                screenshot("Device alias validation " + suffix)
                input.tap()
            }
            input.clearAndEnterText("Office Mac")
            save.tap()
            XCTAssertTrue(input.waitForNonExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts["Office Mac"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertTrue(app.descendants(matching: .any)["skiff-node-original-name"].exists)
            screenshot("Device alias saved detail " + suffix)
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            XCTAssertTrue(mac.label.contains("Office Mac"))
            screenshot("Device alias saved list " + suffix)
            if phone { mac.tap() }
            more.tap()
            renameAction.tap()
            XCTAssertTrue(input.waitForExistence(timeout: 5))
            XCTAssertEqual(input.value as? String, "Office Mac")
            input.tap()
            input.clearAndEnterText("")
            save.tap()
            XCTAssertTrue(input.waitForNonExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts["Mac Studio"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertFalse(app.descendants(matching: .any)["skiff-node-original-name"].exists)
            screenshot("Device alias cleared " + suffix)
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            XCTAssertTrue(mac.label.contains("Mac Studio"))
            if zh && theme == "light" {
                XCTAssertFalse(app.buttons["skiff-node-row-cloud"].exists)
                let mobile = app.buttons["skiff-node-row-preview-android"]
                XCTAssertTrue(mobile.waitForExistence(timeout: 5))
                mobile.tap()
                XCTAssertTrue(more.waitForExistence(timeout: 5))
                more.tap()
                XCTAssertTrue(renameAction.waitForExistence(timeout: 5))
                renameAction.tap()
                XCTAssertTrue(input.waitForExistence(timeout: 5))
                input.tap()
                input.typeText("Travel Phone")
                save.tap()
                XCTAssertTrue(input.waitForNonExistence(timeout: 8))
                XCTAssertTrue(app.staticTexts["Travel Phone"].firstMatch.waitForExistence(timeout: 8))
                if phone { app.navigationBars.buttons.firstMatch.tap() }
                let browser = app.buttons["skiff-node-row-preview-browser"]
                XCTAssertFalse(browser.exists)
            }
            app.terminate()
        }
    }

    @MainActor func test667AgentHelp() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for zh in [true, false] {
            app.launchArguments = ["--preview", "--ui-testing-fresh",
                                   zh ? "--preview-zh" : "--preview-en", zh ? "--preview-light" : "--preview-dark"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].firstMatch.tap()
            for (label, text, name) in [
                (zh ? "第三方工具使用说明" : "About third-party tools", zh ? "授权的范围" : "permissions you grant", "tools")
            ] {
                let button = app.buttons[label]
                XCTAssertTrue(button.waitForExistence(timeout: 8))
                if !button.isHittable { app.swipeUp() }
                button.tap()
                let popup = app.alerts.element
                XCTAssertTrue(popup.waitForExistence(timeout: 5))
                XCTAssertTrue(popup.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", text)).firstMatch.exists)
                screenshot("700-" + name + (zh ? "-zh" : "-en"))
                popup.buttons[zh ? "关闭" : "Close"].tap()
                XCTAssertTrue(popup.waitForNonExistence(timeout: 5))
            }
            let help = app.buttons[zh ? "智能体使用说明" : "About agents"].firstMatch
            XCTAssertTrue(help.waitForExistence(timeout: 8))
            if !help.isHittable { app.swipeUp() }
            let alert = app.alerts[zh ? "智能体有什么用？" : "What do agents do?"]
            XCTAssertFalse(alert.exists)
            help.tap()
            XCTAssertTrue(alert.waitForExistence(timeout: 5))
            XCTAssertTrue(alert.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", zh ? "停止任务" : "Stopping a task")).firstMatch.exists)
            screenshot(zh ? "667-help-zh" : "667-help-en")
            alert.buttons[zh ? "关闭" : "Close"].tap()
            XCTAssertTrue(alert.waitForNonExistence(timeout: 5))
            XCTAssertTrue(app.buttons["skiff-manage-agents"].isHittable)
            screenshot(zh ? "667-detail-zh" : "667-detail-en")
            app.terminate()
        }
    }

    @MainActor func testLargeQuotaLayout() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let original = XCUIDevice.shared.orientation
        defer { app.terminate(); if pad { XCUIDevice.shared.orientation = original } }
        for theme in ["light", "dark"] {
            if pad { XCUIDevice.shared.orientation = .landscapeLeft }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-zh", "--preview-" + theme,
                                   "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"]
            app.launch()
            app.buttons[pad ? "skiff-rail-nodes" : "skiff-phone-tab-nodes"].firstMatch.tap()
            app.buttons["skiff-node-row-preview-mac"].tap()
            let first = app.staticTexts["skiff-agent-quota-preview-codex-0-percentage"]
            let last = app.staticTexts["skiff-agent-quota-preview-codex-1-percentage"]
            for orientation: UIDeviceOrientation in pad ? [.landscapeLeft, .portrait] : [.portrait] {
                if pad { XCUIDevice.shared.orientation = orientation }
                if !last.isHittable { app.swipeUp(velocity: .slow) }
                XCTAssertTrue(last.isHittable)
                XCTAssertEqual(first.label, "剩余 62%")
                XCTAssertEqual(last.label, "剩余 11%")
                XCTAssertEqual(first.frame.maxX, last.frame.maxX, accuracy: 1)
                screenshot("Quota-XXXL-\(theme)-\(orientation.rawValue)")
            }
            app.terminate()
        }
    }

    @MainActor func testNodeCardsAndRemainingQuotaMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone { app.buttons["skiff-phone-tab-nodes"].tap() }
            else { app.buttons["skiff-rail-nodes"].firstMatch.tap() }
            let mac = app.buttons["skiff-node-row-preview-mac"]
            let android = app.buttons["skiff-node-row-preview-android"]
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            XCTAssertTrue(android.exists)
            XCTAssertFalse(mac.label.contains("CPU"))
            XCTAssertEqual(android.frame.height, mac.frame.height, accuracy: 3, "Long device names must occupy one row")
            XCTAssertLessThan(mac.frame.height, phone ? 78 : 65)
            mac.tap()
            let version = app.staticTexts["skiff-node-os-version"]
            XCTAssertTrue(version.waitForExistence(timeout: 8))
            XCTAssertEqual(version.label, "macOS 15.4")
            let info = app.staticTexts[zh ? "设备信息" : "Device information"]
            let agents = app.staticTexts[zh ? "智能体" : "Agents"]
            XCTAssertTrue(info.exists && agents.exists)
            XCTAssertLessThan(info.frame.minY, agents.frame.minY)
            let more = app.buttons["skiff-node-more"]
            let plus = app.buttons["skiff-manage-agents"]
            XCTAssertTrue(more.exists && plus.exists)
            XCTAssertEqual(plus.label, zh ? "管理智能体" : "Manage agents")
            let gemini = app.staticTexts["skiff-agent-quota-group-preview-agy-0"]
            let claude = app.staticTexts["skiff-agent-quota-group-preview-agy-1"]
            XCTAssertTrue(gemini.waitForExistence(timeout: 5) && claude.exists)
            XCTAssertEqual(gemini.label, "Gemini Models")
            XCTAssertEqual(claude.label, "Claude and GPT models")
            XCTAssertLessThan(gemini.frame.minY, claude.frame.minY)
            let agyMenu = app.buttons["skiff-agent-menu-preview-agy"]
            XCTAssertEqual(agyMenu.frame.maxX, plus.frame.maxX, accuracy: 3)
            for (index, percent) in ["89%", "96%", "100%", "100%"].enumerated() {
                let quota = app.staticTexts["skiff-agent-quota-preview-agy-\(index)-percentage"]
                XCTAssertTrue(quota.exists)
                XCTAssertEqual(quota.label, zh ? "剩余 " + percent : percent + " left")
                XCTAssertEqual(quota.frame.maxX, agyMenu.frame.maxX, accuracy: 3)
            }
            XCTAssertTrue(app.staticTexts["5h"].firstMatch.exists && app.staticTexts["7d"].firstMatch.exists)
            let quota = app.staticTexts["skiff-agent-quota-preview-codex-0-percentage"]
            let week = app.staticTexts["skiff-agent-quota-preview-codex-1-percentage"]
            if !week.isHittable && phone { app.swipeUp() }
            XCTAssertTrue(quota.waitForExistence(timeout: 8) && week.exists)
            XCTAssertEqual(quota.label, zh ? "剩余 62%" : "62% left")
            XCTAssertEqual(week.label, zh ? "剩余 11%" : "11% left")
            XCTAssertFalse(app.staticTexts["skiff-agent-quota-group-preview-codex-0"].exists)
            XCTAssertFalse(app.staticTexts["skiff-agent-quota-preview-claude-0-percentage"].exists)
            let menu = app.buttons["skiff-agent-menu-preview-codex"]
            XCTAssertEqual(quota.frame.maxX, week.frame.maxX, accuracy: 1)
            XCTAssertEqual(quota.frame.maxX, menu.frame.maxX, accuracy: 3)
            if phone && !gemini.isHittable { app.swipeDown() }
            screenshot("Nodes grouped quotas " + suffix)

            // Native menu retains all supported operations, with destructive action separated.
            more.tap()
            let send = app.buttons[zh ? "发送文件" : "Send file"]
            let terminal = app.buttons[zh ? "开启终端" : "Open terminal"]
            let desktop = app.buttons[zh ? "远程桌面" : "Remote desktop"]
            let delete = app.buttons[zh ? "删除设备" : "Delete device"]
            XCTAssertTrue(send.waitForExistence(timeout: 5))
            XCTAssertTrue(terminal.exists && desktop.exists && delete.exists)
            screenshot("Nodes more menu " + suffix)
            delete.tap()
            let cancel = app.buttons[zh ? "取消" : "Cancel"].firstMatch
            let confirm = app.buttons[zh ? "确认删除" : "Delete"].firstMatch
            XCTAssertTrue(confirm.waitForExistence(timeout: 5))
            // Newer iOS uses a popover without an explicit cancel action.
            if cancel.exists { cancel.tap() }
            else { app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.9)).tap() }
            XCTAssertTrue(confirm.waitForNonExistence(timeout: 5))
            XCTAssertFalse(app.staticTexts[zh ? "设备能力" : "Device capabilities"].exists)
            XCTAssertFalse(delete.exists)
            XCTAssertFalse(app.descendants(matching: .any)["skiff-working-directories"].exists)

            let agyQuota = app.staticTexts["skiff-agent-quota-preview-agy-0-percentage"]
            if phone && !agyQuota.isHittable { app.swipeDown() }
            agyQuota.press(forDuration: 0.8)
            let popover = app.staticTexts["skiff-agent-quota-popover-group-0"]
            XCTAssertTrue(popover.waitForExistence(timeout: 5))
            XCTAssertEqual(popover.label, "Gemini Models")
            XCTAssertEqual(app.staticTexts["skiff-agent-quota-popover-group-1"].label, "Claude and GPT models")
            let description = app.staticTexts["skiff-agent-quota-popover-0-0"]
            XCTAssertTrue(description.label.contains(zh ? "7天窗口剩余 89%" : "7-day window: 89% left"))
            XCTAssertTrue(description.label.contains(zh ? "后重置" : "Resets in"))
            XCTAssertEqual(app.staticTexts["skiff-agent-quota-popover-1-1"].label, zh ? "5小时窗口剩余 100%" : "5-hour window: 100% left")
            screenshot("Nodes grouped popover " + suffix)
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.93)).tap()
            XCTAssertTrue(popover.waitForNonExistence(timeout: 5))
            if phone && !plus.isHittable { app.swipeDown() }
            plus.tap()
            XCTAssertTrue(app.staticTexts[zh ? "管理智能体" : "Manage agents"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertTrue(app.switches["skiff-agent-toggle-agy"].exists)
            app.buttons[zh ? "关闭" : "Close"].tap()
            XCTAssertTrue(more.waitForExistence(timeout: 5))
            if language == "zh" && theme == "light" {
                more.tap()
                terminal.tap()
                XCTAssertTrue(app.textFields["输入命令"].waitForExistence(timeout: 5))
                app.buttons["断开"].tap()
                XCTAssertTrue(more.waitForExistence(timeout: 5))
                more.tap()
                desktop.tap()
                XCTAssertTrue(app.staticTexts["模拟桌面"].waitForExistence(timeout: 5))
                app.buttons["断开"].tap()
                XCTAssertTrue(more.waitForExistence(timeout: 5))
                if phone { app.navigationBars.buttons.firstMatch.tap() }
                XCTAssertTrue(android.waitForExistence(timeout: 8))
                android.tap()
                XCTAssertTrue(version.waitForExistence(timeout: 8))
                XCTAssertEqual(version.label, "Android 15")
                XCTAssertTrue(app.staticTexts["设备离线"].exists)
                XCTAssertFalse(plus.exists)
                XCTAssertTrue(more.exists)
                more.tap()
                XCTAssertTrue(delete.waitForExistence(timeout: 5))
                XCTAssertFalse(send.exists || terminal.exists || desktop.exists)
                app.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.6)).tap()
                if phone { app.navigationBars.buttons.firstMatch.tap() }
                let browser = app.buttons["skiff-node-row-preview-browser"]
                XCTAssertFalse(browser.exists)
                let mobile = app.buttons["skiff-node-row-preview-ios"]
                XCTAssertTrue(mobile.waitForExistence(timeout: 8))
                mobile.tap()
                XCTAssertTrue(version.waitForExistence(timeout: 8))
                XCTAssertEqual(version.label, "iOS 18.4")
                XCTAssertFalse(plus.exists)
                XCTAssertTrue(more.exists)
            }
            app.terminate()
        }
    }

    @MainActor func testBotCollaborationFlow() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh","light"), ("en","dark"), ("zh","dark"), ("en","light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview","--ui-testing-fresh","--preview-collaborations","--preview-" + language,"--preview-" + theme,
                                   "-AppleLanguages",zh ? "(zh-Hans)" : "(en)","-AppleLocale",zh ? "zh_CN" : "en_US"]
            if language == "en" && theme == "light" { app.launchArguments.append("--preview-collaboration-draft") }
            app.launch()
            let origin = app.buttons["skiff-sidebar-session-collab-origin"]
            XCTAssertTrue(origin.waitForExistence(timeout: 15))
            screenshot("Collaboration sources " + suffix)
            origin.tap()
            let running = app.buttons["skiff-activity-collaboration-running"]
            let attention = app.buttons["skiff-attention-bookmark"]
            let review = app.buttons["activity-toggle-waiting_user"]
            XCTAssertTrue(review.waitForExistence(timeout: 8))
            XCTAssertFalse(attention.exists)
            screenshot("Collaboration latest " + suffix)
            let scroll = app.scrollViews.containing(.button, identifier: "activity-toggle-waiting_user").firstMatch
            if !app.buttons["activity-toggle-queued"].isHittable { scroll.swipeDown() }
            screenshot("Collaboration progress " + suffix)
            app.buttons["skiff-chat-activity"].tap()
            XCTAssertTrue(running.waitForExistence(timeout: 8))
            XCTAssertTrue(app.buttons["skiff-stop-collaboration-running"].isHittable)
            XCTAssertFalse(app.buttons["skiff-activity-collaboration-queued"].exists, "The queued collaboration does not expect a reply")
            XCTAssertFalse(app.buttons["skiff-activity-collaboration-waiting_user"].exists)
            screenshot("Collaboration running " + suffix)
            closePanel(app)
            if !review.isHittable { scroll.swipeUp() }
            review.tap()
            app.buttons["skiff-collaboration-waiting_user"].tap()
            let decision = app.buttons["skiff-worker-decision-option-delivery-format-pdf"]
            XCTAssertTrue(decision.waitForExistence(timeout: 8))
            screenshot("Collaboration recipient " + suffix)
            if language == "en" && theme == "light" {
                let composer = app.descendants(matching: .any)["skiff-chat-composer"]
                XCTAssertEqual(composer.value as? String, "Any update?")
                let send = app.buttons["skiff-send-message"]
                XCTAssertTrue(send.isEnabled)
                send.tap()
                if !decision.isHittable { app.swipeDown() }
            }
            decision.tap()
            app.buttons["skiff-worker-decision-submit-delivery-format"].tap()
            XCTAssertTrue(decision.waitForNonExistence(timeout: 8))
            screenshot("Collaboration confirmed " + suffix)
            app.terminate()
        }
    }

    // Run one action on a shut-down iPhone or iPad with the isolated command in ChatReplyTests.
    @MainActor func testReplyDraftLight() { replyDraft(dark: false) }
    @MainActor func testReplyDraftDark() { replyDraft(dark: true) }

    @MainActor func testReplyHistory() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-replies", "--preview-reply-history", "--preview-zh", "--preview-light"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-replies"]
        XCTAssertTrue(session.waitForExistence(timeout: 15))
        session.tap()
        let next = app.buttons["skiff-reply-next"]
        XCTAssertTrue(next.waitForExistence(timeout: 8))
        for id in ["time", "place"] {
            let destination = app.buttons["skiff-message-reply-" + id]
            XCTAssertFalse(destination.isHittable)
            next.tap()
            replyDestination(destination, above: next, capture: "history-" + id)
        }
    }

    @MainActor private func replyDestination(_ target: XCUIElement, above pill: XCUIElement, capture: String) {
        // Capture after the scroll animation, inside the 1.5 s highlight.
        RunLoop.current.run(until: Date().addingTimeInterval(0.55))
        XCTAssertTrue(target.isHittable)
        XCTAssertLessThanOrEqual(target.frame.midY, pill.frame.minY)
        screenshot(capture)
    }

    @MainActor func testReplyToSelf() { replyDraft(dark: false, sendTo: "mine") }
    @MainActor func testReplyToPai() { replyDraft(dark: true, sendTo: "pai") }

    @MainActor private func replyDraft(dark: Bool, sendTo: String? = nil) {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let style = dark ? "dark" : "light"
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-replies", "--preview-" + style,
                               dark ? "--preview-en" : "--preview-zh"]
        app.launch()
        let session = app.buttons["skiff-sidebar-session-replies"]
        XCTAssertTrue(session.waitForExistence(timeout: 15))
        session.tap()
        let next = app.buttons["skiff-reply-next"]
        XCTAssertTrue(next.waitForExistence(timeout: 8))
        XCTAssertTrue(next.label.contains("2"))
        let draft = app.buttons["skiff-reply-draft"]
        XCTAssertFalse(draft.exists)
        let pending = app.buttons["skiff-message-reply-place"]
        XCTAssertEqual(pending.label, dark ? "Reply" : "回复")
        XCTAssertTrue((pending.value as? String ?? "").isEmpty)
        XCTAssertFalse(app.buttons["skiff-reply-status-place"].exists)
        XCTAssertEqual(pending.frame.height, 44, accuracy: 0.01)
        XCTAssertGreaterThanOrEqual(pending.frame.width, 44 - 0.01)
        XCTAssertLessThan(pending.frame.width, dark ? 70 : 55)
        XCTAssertLessThanOrEqual(app.buttons["skiff-message-copy-place"].frame.maxX, pending.frame.minX + 0.1)
        let clock = app.staticTexts["skiff-message-time-place"]
        XCTAssertLessThanOrEqual(pending.frame.maxX, clock.frame.minX + 0.1)
        XCTAssertEqual(pending.frame.midY, clock.frame.midY, accuracy: 1)
        screenshot("pending-" + style)
        for id in sendTo.map({ [$0] }) ?? ["mine", "pai"] {
            let reply = app.buttons["skiff-message-reply-" + id]
            let copy = app.buttons["skiff-message-copy-" + id]
            XCTAssertGreaterThanOrEqual(reply.frame.height, 44 - 0.01)
            XCTAssertLessThanOrEqual(copy.frame.maxX, reply.frame.minX + 0.1)
            reply.tap()
            XCTAssertTrue(draft.waitForExistence(timeout: 3))
            XCTAssertTrue(draft.label.contains(id == "mine" ? (dark ? "Me" : "我") : (dark ? "park" : "公园")))
            if sendTo != nil {
                let editor = app.textViews["skiff-chat-composer"]
                editor.tap()
                editor.typeText("Sunday")
                app.buttons["skiff-send-message"].tap()
                XCTAssertTrue(draft.waitForNonExistence(timeout: 5))
                XCTAssertTrue(next.label.contains("2"))
                let quote = app.buttons["skiff-quote-" + id]
                XCTAssertTrue(quote.waitForExistence(timeout: 3))
                XCTAssertLessThanOrEqual(quote.frame.width, 240)
                XCTAssertGreaterThanOrEqual(quote.frame.height, 44)
                XCTAssertFalse(quote.label.contains("**"))
                XCTAssertTrue(quote.label.contains(dark ? "Ella" : "我"))
                if id == "pai" { XCTAssertTrue(quote.label.contains("Sunday plan")) }
                screenshot("sent-" + id)
                quote.tap()
                replyDestination(reply, above: next, capture: "ordinary-" + id)
                return
            }
            app.buttons["skiff-reply-clear"].tap()
            XCTAssertFalse(draft.exists)
        }
        next.tap()
        XCTAssertTrue(draft.label.contains(dark ? "leave" : "出发"))
        next.tap()
        let target = dark ? "exhibition" : "展览"
        XCTAssertTrue(draft.label.contains(target))
        let editor = app.textViews["skiff-chat-composer"]
        editor.tap()
        editor.typeText("Art")
        next.tap()
        XCTAssertTrue(draft.label.contains(target))
        XCTAssertEqual(editor.value as? String, "Art")
        next.tap()
        replyDestination(pending, above: next, capture: "draft-" + style)
        app.buttons["skiff-reply-clear"].tap()
        XCTAssertFalse(draft.exists)
        XCTAssertEqual(editor.value as? String, "Art")
        pending.tap()
        XCTAssertTrue(draft.label.contains(target))
        XCTAssertEqual(editor.value as? String, "Art")
        XCTAssertTrue(next.label.contains("2"))
        let send = app.buttons["skiff-send-message"]
        XCTAssertTrue(send.isEnabled)
        screenshot("send-ready-" + style)
        // Sample inside the circle, left of the white arrow.
        guard let image = CIImage(image: send.screenshot().image) else { return XCTFail("Missing send button") }
        var rgba = [UInt8](repeating: 0, count: 4)
        CIContext().render(image, toBitmap: &rgba, rowBytes: 4,
                           bounds: CGRect(x: image.extent.width / 4, y: image.extent.midY, width: 1, height: 1),
                           format: .RGBA8, colorSpace: CGColorSpace(name: CGColorSpace.sRGB))
        XCTAssertGreaterThan(Int(rgba[2]) - Int(rgba[0]), 90)
        send.tap(withNumberOfTaps: 5, numberOfTouches: 1)
        let quote = app.buttons["skiff-quote-place"]
        XCTAssertTrue(quote.waitForExistence(timeout: 6))
        XCTAssertEqual(app.buttons.matching(identifier: "skiff-quote-place").count, 1)
        XCTAssertTrue(next.label.contains("1"))
        XCTAssertTrue(draft.waitForNonExistence(timeout: 5))
        XCTAssertFalse(send.isEnabled)
        XCTAssertNotEqual(editor.value as? String, "Art")
        XCTAssertFalse(pending.exists)
        XCTAssertEqual(app.buttons["skiff-reply-status-place"].label, dark ? "Replied" : "已回复")
        quote.tap()
        replyDestination(app.buttons["skiff-reply-status-place"], above: next, capture: "original-" + style)
        app.buttons["skiff-reply-status-place"].tap()
        replyDestination(quote, above: next, capture: "answer-" + style)
    }

    @MainActor func testMessageTimestamps() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let device = UIDevice.current.userInterfaceIdiom == .phone ? "iPhone" : "iPad"
        for (theme, lang) in [("light", "zh"), ("dark", "zh"), ("dark", "en"), ("light", "en")] {
            let zh = lang == "zh"
            let suffix = device + "-" + lang + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-active-workers", "--preview-timestamps",
                                   "--preview-" + lang, "--preview-" + theme, "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            let session = app.buttons["skiff-sidebar-session-preview-active-workers"]
            if device == "iPad" && !session.exists { app.buttons["skiff-toggle-sidebar"].tap() }
            XCTAssertTrue(session.waitForExistence(timeout: 15))
            XCTAssertEqual(session.label, zh ? "任务进度" : "Task progress")
            let ordinary = app.buttons["skiff-sidebar-session-timestamp-long"]
            XCTAssertEqual(session.frame.height, ordinary.frame.height, accuracy: 1)
            XCTAssertTrue(app.buttons["skiff-sidebar-session-timestamp-draft"].label.contains(zh ? "[草稿]" : "[Draft]"))
            session.tap()
            XCTAssertTrue(app.staticTexts["skiff-message-time-summary"].waitForExistence(timeout: 10))
            screenshot("timestamps-" + suffix)
            var axis: CGFloat?
            for id in ["request", "reply", "follow-up", "notes", "progress", "summary"] {
                let body = app.descendants(matching: .any)["skiff-message-body-" + id].firstMatch
                let times = app.staticTexts.matching(identifier: "skiff-message-time-" + id)
                XCTAssertEqual(times.count, 1)
                let stamp = times.firstMatch.frame
                let label = times.firstMatch.label
                if id == "request" { XCTAssertTrue(label.contains(String(Calendar.current.component(.year, from: .now) - 1))) }
                if id == "summary" { XCTAssertFalse(label.contains(zh ? "日" : " at ")) }
                let rect = body.frame
                let user = id == "request" || id == "follow-up"
                print("Timestamp \(device) \(theme) \(id) body \(rect) time \(stamp)")
                XCTAssertEqual(stamp.minY - rect.maxY, (id == "notes" || id == "progress") ? 4 : 11, accuracy: 1)
                let copy = app.buttons["skiff-message-copy-" + id]
                if id == "notes" || id == "progress" {
                    XCTAssertFalse(copy.exists)
                    XCTAssertEqual(stamp.minX, rect.minX, accuracy: 1)
                } else {
                    XCTAssertEqual(copy.label, zh ? "复制" : "Copy")
                    let reply = app.buttons["skiff-message-reply-" + id]
                    XCTAssertEqual(reply.label, zh ? "回复" : "Reply")
                    for icon in [copy.frame, reply.frame] {
                        XCTAssertEqual(icon.width, 44, accuracy: 0.01)
                        XCTAssertEqual(icon.height, 44, accuracy: 0.01)
                        XCTAssertEqual(icon.midY, stamp.midY, accuracy: 1)
                    }
                    XCTAssertLessThanOrEqual(copy.frame.maxX, reply.frame.minX + 0.1)
                    XCTAssertEqual(reply.frame.maxX, stamp.minX, accuracy: 1)
                    if user { XCTAssertEqual(stamp.maxX, rect.maxX, accuracy: 1) }
                    else { XCTAssertEqual(copy.frame.midX + 12, rect.minX + 7, accuracy: 1) }
                }
                if !user {
                    XCTAssertEqual(rect.minX, axis ?? rect.minX, accuracy: 1)
                    axis = rect.minX
                }
            }
            app.buttons[zh ? "skiff-message-copy-summary" : "skiff-message-copy-follow-up"].tap()
            let toast = app.staticTexts["skiff-operation-toast"].firstMatch
            XCTAssertTrue(toast.waitForExistence(timeout: 2))
            XCTAssertTrue(toast.label.contains(zh ? "已复制" : "Copied"))
            screenshot("copied-" + suffix)
            app.terminate()
        }
    }

    @MainActor func testRunningSummaries() {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for theme in ["light", "dark"] {
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-active-workers", "--preview-zh", "--preview-" + theme]
            if theme == "dark" { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
            let body = theme == "light" ? "整理展览目录\n\n" + String(repeating: "核对每幅作品的名称、编号和展厅位置。", count: 10)
                : String(repeating: "ExhibitionCatalogue", count: 12)
            app.launchEnvironment["PREVIEW_WORKER_BODY"] = body
            app.launch()
            let session = app.buttons["skiff-sidebar-session-preview-active-workers"]
            XCTAssertTrue(session.waitForExistence(timeout: 12))
            session.tap()
            app.buttons["skiff-chat-activity"].tap()
            let row = app.buttons["skiff-activity-device-preview-server"]
            let short = app.buttons["skiff-activity-device-preview-mac"]
            let stop = app.buttons["skiff-stop-device-preview-server"]
            XCTAssertTrue(row.waitForExistence(timeout: 5))
            screenshot("Summaries-" + (phone ? "phone-" : "tablet-") + theme)
            XCTAssertTrue(row.label.contains("Linux"))
            XCTAssertTrue(short.label.contains("Studio"))
            XCTAssertTrue(row.label.contains("排队中"))
            XCTAssertFalse(row.label.contains(String(body.suffix(32))))
            XCTAssertFalse(short.label.contains(String(body.suffix(32))))
            XCTAssertEqual(row.frame.midY, stop.frame.midY, accuracy: 2)
            XCTAssertGreaterThanOrEqual(stop.frame.width, phone ? 42 : 44)
            XCTAssertTrue(stop.isHittable)
            stopActivity(app, "device-preview-server")
            XCTAssertTrue(short.exists)
            closePanel(app)
            XCTAssertTrue(short.waitForNonExistence(timeout: 5))
            XCTAssertTrue(app.buttons["activity-toggle-preview-worker-running"].waitForExistence(timeout: 5))
            app.terminate()
        }
    }

    @MainActor func testActiveWorkerCancelMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-active-workers", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let session = app.buttons["skiff-sidebar-session-preview-active-workers"]
            XCTAssertTrue(session.waitForExistence(timeout: 8))
            session.tap()
            app.buttons["skiff-chat-activity"].tap()
            let queued = app.buttons["skiff-stop-device-preview-server"]
            let running = app.buttons["skiff-stop-device-preview-mac"]
            XCTAssertTrue(queued.waitForExistence(timeout: 8))
            XCTAssertTrue(running.isHittable && queued.isHittable)
            XCTAssertTrue(queued.label.hasSuffix(zh ? " 执行" : " execution"))
            XCTAssertTrue(running.label.hasSuffix(zh ? " 执行" : " execution"))
            XCTAssertTrue(app.buttons["skiff-activity-device-preview-server"].label.contains(zh ? "排队中" : "Queued"))
            XCTAssertTrue(app.buttons["skiff-activity-device-preview-mac"].label.contains("Studio"))
            screenshot("Active workers " + suffix)
            queued.tap()
            app.alerts.buttons[zh ? "取消" : "Cancel"].firstMatch.tap()
            XCTAssertTrue(queued.isHittable && running.isHittable)
            stopActivity(app, "device-preview-server")
            XCTAssertTrue(running.isHittable)
            XCTAssertTrue(app.staticTexts[zh ? "1 台设备在工作" : "1 device at work"].waitForExistence(timeout: 5))
            screenshot("One device " + suffix)
            stopActivity(app, "device-preview-mac")
            XCTAssertTrue(app.staticTexts[zh ? "当前会话暂无进行中的活动" : "No activity in this conversation"].waitForExistence(timeout: 5))
            closePanel(app)
            XCTAssertFalse(app.buttons["skiff-chat-activity"].exists)
            for id in ["queued", "running"] {
                let card = app.buttons["activity-toggle-preview-worker-" + id]
                XCTAssertTrue(card.exists)
                XCTAssertFalse(card.label.contains(zh ? "已取消" : "Canceled"))
            }
            screenshot("Canceled workers " + suffix)
            app.terminate()
        }
    }

    @MainActor func testWorkerDecisionCardsMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-worker-decisions", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            let permission = app.buttons["skiff-sidebar-session-preview-permission"]
            XCTAssertTrue(permission.waitForExistence(timeout: 8))
            permission.tap()
            let proceed = app.buttons["skiff-worker-decision-option-preview-permission-continue"]
            let cancel = app.buttons["skiff-worker-decision-cancel-preview-permission"]
            let input = app.textFields["skiff-worker-decision-input-preview-permission"]
            XCTAssertTrue(proceed.waitForExistence(timeout: 8))
            XCTAssertTrue(cancel.exists && input.exists)
            XCTAssertTrue(app.staticTexts[zh ? "系统权限受阻" : "Permission needed"].exists)
            XCTAssertTrue(app.staticTexts["Studio Workspace"].exists)
            XCTAssertTrue(app.staticTexts["/Users/demo/Projects/report.md"].exists)
            XCTAssertTrue(app.staticTexts[zh ? "放行指引" : "How to proceed"].exists)
            XCTAssertTrue(app.staticTexts[zh ? "任务 · 待你处理" : "Task · Needs You"].exists)
            XCTAssertFalse(app.buttons["skiff-chat-activity"].exists)
            XCTAssertTrue(proceed.isHittable && cancel.isHittable)
            screenshot("Worker permission " + suffix)
            // Exercise the optional note with one keyboard interaction per device.
            if language == "en", theme == "light" {
                input.tap(); input.typeText("Review notes\n")
                if !proceed.isHittable { app.swipeUp() }
            }
            proceed.tap()
            app.buttons["skiff-worker-decision-submit-preview-permission"].tap()
            let confirmed = app.descendants(matching: .any)["skiff-worker-decision-status-preview-permission"].firstMatch
            XCTAssertTrue(confirmed.waitForExistence(timeout: 8))
            XCTAssertFalse(proceed.exists || cancel.exists || input.exists)
            XCTAssertTrue(confirmed.label.contains(zh ? "已完成决策" : "Decision submitted"))
            screenshot("Worker permission confirmed " + suffix)
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            let decision = app.buttons["skiff-sidebar-session-preview-decision"]
            XCTAssertTrue(decision.waitForExistence(timeout: 8))
            decision.tap()
            let markdown = app.buttons["skiff-worker-decision-option-preview-decision-markdown"]
            let pdf = app.buttons["skiff-worker-decision-option-preview-decision-pdf"]
            let decline = app.buttons["skiff-worker-decision-cancel-preview-decision"]
            XCTAssertTrue(markdown.waitForExistence(timeout: 8))
            XCTAssertTrue(pdf.isHittable && decline.isHittable)
            XCTAssertTrue(app.staticTexts[zh ? "需要决策" : "Decision needed"].exists)
            XCTAssertTrue(app.staticTexts[zh ? "选择报告格式" : "Choose the report format"].exists)
            XCTAssertFalse(app.staticTexts[zh ? "受阻路径" : "Blocked path"].exists)
            XCTAssertTrue(app.textFields["skiff-worker-decision-input-preview-decision"].exists)
            screenshot("Worker decision " + suffix)
            decline.tap()
            let canceled = app.descendants(matching: .any)["skiff-worker-decision-status-preview-decision"].firstMatch
            XCTAssertTrue(canceled.waitForExistence(timeout: 8))
            XCTAssertTrue(canceled.label.contains(zh ? "已取消" : "Canceled"))
            XCTAssertFalse(markdown.exists || decline.exists)
            screenshot("Worker decision canceled " + suffix)
            app.terminate()
        }
    }

    @MainActor func testPersonalSkillReadOnlyEditorTransitions() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-en", "--preview-dark",
                               "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        if phone {
            app.buttons["skiff-phone-tab-me"].tap()
            app.buttons["skiff-profile-skills"].tap()
        } else {
            app.buttons["skiff-rail-skills"].firstMatch.tap()
        }
        let personal = app.descendants(matching: .any)["skiff-personal-skill-preview-skill"].firstMatch
        XCTAssertTrue(personal.waitForExistence(timeout: 8))
        personal.tap()
        let more = app.buttons["skiff-skill-more"]
        let name = app.textFields["skiff-skill-name"]
        let title = app.staticTexts["skiff-skill-detail-title"]
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        XCTAssertTrue(title.exists)
        XCTAssertFalse(name.exists)
        XCTAssertTrue(app.staticTexts["会议"].exists)
        screenshot("Personal skill reading")
        func edit() {
            more.tap()
            app.buttons["Edit"].tap()
            XCTAssertTrue(name.waitForExistence(timeout: 8))
        }
        edit()
        name.tap()
        name.typeText(" draft")
        app.buttons["skiff-skill-cancel"].tap()
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        XCTAssertEqual(title.label, "Meeting notes")
        edit()
        name.tap()
        name.typeText(" updated")
        let tags = app.descendants(matching: .any)["skiff-skill-tags"].firstMatch
        XCTAssertTrue(tags.exists)
        tags.tap()
        tags.typeText(", Review, Review, ")
        screenshot("Personal skill editor")
        app.buttons["skiff-skill-save"].tap()
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        XCTAssertEqual(title.label, "Meeting notes updated")
        XCTAssertFalse(name.exists)
        XCTAssertEqual(app.staticTexts.matching(identifier: "Review").count, 1)
        XCTAssertTrue(app.staticTexts["会议"].exists)
        XCTAssertTrue(app.staticTexts["协作"].exists)
        if phone {
            app.navigationBars.buttons.firstMatch.tap()
        }
        app.buttons["skiff-add-skill"].tap()
        let search = app.textFields["skiff-recommended-skill-search"]
        XCTAssertTrue(search.waitForExistence(timeout: 8))
        search.tap()
        search.typeText("paico")
        let install = app.buttons["skiff-recommended-install-paico-design"]
        XCTAssertTrue(install.waitForExistence(timeout: 8))
        install.tap()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-recommended-added-paico-design"].firstMatch.waitForExistence(timeout: 8))
        app.buttons["skiff-add-skill-done"].tap()
        let installed = app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@ AND identifier != %@", "skiff-personal-skill-", "skiff-personal-skill-preview-skill")).firstMatch
        XCTAssertTrue(installed.waitForExistence(timeout: 8))
        if !phone {
            personal.tap()
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            edit()
        }
        installed.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        XCTAssertFalse(name.exists, "Selecting a different skill must discard the old edit presentation")
        XCTAssertEqual(title.label, "PaiCo Design Style")
        let reference = app.buttons["skiff-skill-reference-references/guide.md"]
        if !reference.isHittable { app.swipeUp() }
        XCTAssertTrue(reference.waitForExistence(timeout: 8))
        reference.tap()
        XCTAssertTrue(app.buttons["skiff-skill-reference-done"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Reference guide"].waitForExistence(timeout: 8))
        screenshot("Personal skill reference")
        app.buttons["skiff-skill-reference-done"].tap()
        more.tap()
        screenshot("Personal skill menu")
        app.buttons["Delete"].tap()
        XCTAssertTrue(app.alerts.buttons["Delete"].waitForExistence(timeout: 8))
        app.alerts.buttons["Delete"].tap()
        XCTAssertTrue(installed.waitForNonExistence(timeout: 8))
    }

    @MainActor func testRecommendedSkillCatalogCopyDeleteAndMemberSelectionMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let originalOrientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { if !phone { XCUIDevice.shared.orientation = originalOrientation } }
        for (language, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = language == "zh"
            let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
            let title = zh ? "技能" : "Skills"
            let catalogTitle = zh ? "添加技能" : "Add skill"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "--preview-legacy-skills", "--preview-empty-skills",
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone {
                app.buttons["skiff-phone-tab-me"].tap()
                app.buttons["skiff-profile-skills"].tap()
            } else {
                app.buttons["skiff-rail-skills"].firstMatch.tap()
            }
            XCTAssertTrue(app.staticTexts[title].firstMatch.waitForExistence(timeout: 8))
            XCTAssertFalse(app.staticTexts["internal-sample"].exists)
            let empty = app.buttons["skiff-add-skill"]
            XCTAssertTrue(empty.waitForExistence(timeout: 8))
            XCTAssertTrue(app.buttons["skiff-home-recommended-install-paico-design"].waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts[zh ? "暂无技能" : "No skills"].exists)
            screenshot("Skills empty " + suffix)
            empty.tap()
            XCTAssertTrue(app.staticTexts[catalogTitle].firstMatch.waitForExistence(timeout: 8))
            let search = app.textFields["skiff-recommended-skill-search"]
            XCTAssertTrue(search.waitForExistence(timeout: 8))
            let install = app.buttons["skiff-recommended-install-paico-design"]
            XCTAssertTrue(install.waitForExistence(timeout: 8))
            XCTAssertFalse(app.staticTexts["internal-sample"].exists)
            screenshot("Skills recommendations " + suffix)

            let custom = app.buttons[zh ? "自定义创建" : "Create custom"]
            XCTAssertTrue(custom.exists)
            custom.tap()
            XCTAssertTrue(app.textFields["skiff-skill-name"].waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["skiff-skill-save"].isEnabled)
            screenshot("Skills custom " + suffix)
            app.buttons[zh ? "公开链接" : "Public link"].tap()
            XCTAssertTrue(app.textFields["skiff-skill-source"].waitForExistence(timeout: 8))
            screenshot("Skills custom link " + suffix)
            app.buttons[zh ? "手动 / 文件" : "Manual / file"].tap()
            app.buttons[zh ? "平台推荐" : "Recommended"].tap()
            XCTAssertTrue(install.waitForExistence(timeout: 8))

            search.tap()
            search.typeText("paico")
            XCTAssertTrue(install.waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["skiff-recommended-install-okf-audit"].exists)
            let detail = app.descendants(matching: .any)["skiff-recommended-detail-paico-design"].firstMatch
            XCTAssertTrue(detail.waitForExistence(timeout: 8))
            detail.tap()
            XCTAssertTrue(app.staticTexts[zh ? "PaiCo设计风格" : "PaiCo Design Style"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts["SKILL.md"].exists)
            XCTAssertTrue(app.descendants(matching: .any)["skiff-skill-reference-references/guide.md"].exists)
            screenshot("Skills preview " + suffix)
            XCTAssertTrue(install.waitForExistence(timeout: 8))
            install.tap()
            let added = app.descendants(matching: .any)["skiff-recommended-added-paico-design"].firstMatch
            XCTAssertTrue(added.waitForExistence(timeout: 8))
            screenshot("Skills added preview " + suffix)
            app.navigationBars.buttons.firstMatch.tap()
            XCTAssertTrue(added.waitForExistence(timeout: 8))
            app.buttons[zh ? "清除搜索" : "Clear search"].tap()
            XCTAssertTrue(app.buttons["skiff-recommended-install-okf-audit"].waitForExistence(timeout: 8))
            screenshot("Skills added " + suffix)
            app.buttons["skiff-add-skill-done"].tap()

            let personal = app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-personal-skill-")).firstMatch
            XCTAssertTrue(personal.waitForExistence(timeout: 8))
            let firstID = personal.identifier
            XCTAssertNotEqual(firstID, "skiff-personal-skill-preview-system")
            personal.tap()
            let more = app.buttons["skiff-skill-more"]
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            XCTAssertFalse(app.textFields["skiff-skill-name"].exists)
            XCTAssertTrue(app.staticTexts["skiff-skill-detail-title"].exists)
            XCTAssertTrue(app.staticTexts["界面"].exists)
            XCTAssertTrue(app.staticTexts["设计"].exists)
            screenshot("Skills personal reader " + suffix)
            more.tap()
            screenshot("Skills personal menu " + suffix)
            app.buttons[zh ? "编辑" : "Edit"].tap()
            XCTAssertTrue(app.textFields["skiff-skill-name"].waitForExistence(timeout: 8))
            XCTAssertEqual(app.textFields["skiff-skill-name"].value as? String, zh ? "PaiCo设计风格" : "PaiCo Design Style")
            screenshot("Skills personal editor " + suffix)
            app.buttons[zh ? "公开链接" : "Public link"].tap()
            let publicLink = app.textFields["skiff-skill-source"]
            XCTAssertTrue(publicLink.waitForExistence(timeout: 8))
            XCTAssertFalse((publicLink.value as? String ?? "").contains("recommended:"))
            app.buttons[zh ? "手动 / 文件" : "Manual / file"].tap()
            app.buttons["skiff-skill-cancel"].tap()
            XCTAssertTrue(more.waitForExistence(timeout: 8))
            XCTAssertFalse(app.textFields["skiff-skill-name"].exists)
            let reference = app.buttons["skiff-skill-reference-references/guide.md"]
            if !reference.isHittable { app.swipeUp() }
            XCTAssertTrue(reference.waitForExistence(timeout: 8))
            screenshot("Skills personal references " + suffix)
            reference.tap()
            XCTAssertTrue(app.buttons["skiff-skill-reference-done"].waitForExistence(timeout: 8))
            XCTAssertTrue(app.staticTexts[zh ? "参考指南" : "Reference guide"].waitForExistence(timeout: 8))
            screenshot("Skills personal reference reader " + suffix)
            app.buttons["skiff-skill-reference-done"].tap()
            more.tap()
            app.buttons[zh ? "删除" : "Delete"].tap()
            let confirm = app.alerts.buttons[zh ? "确认删除" : "Delete"]
            XCTAssertTrue(confirm.waitForExistence(timeout: 8))
            confirm.tap()
            let plus = app.buttons["skiff-add-skill"]
            XCTAssertTrue(plus.waitForExistence(timeout: 8))
            XCTAssertFalse(personal.exists)
            // Empty library recommends direct copy without re-opening the add sheet.
            let directInstall = app.buttons["skiff-home-recommended-install-paico-design"]
            XCTAssertTrue(directInstall.waitForExistence(timeout: 8))
            directInstall.tap()
            XCTAssertTrue(personal.waitForExistence(timeout: 8))
            XCTAssertNotEqual(personal.identifier, firstID)
            let copyID = String(personal.identifier.dropFirst("skiff-personal-skill-".count))
            screenshot("Skills reinstalled " + suffix)

            if phone {
                app.navigationBars.buttons.firstMatch.tap()
                app.buttons["skiff-phone-tab-bots"].tap()
            } else {
                app.buttons["skiff-rail-bots"].firstMatch.tap()
            }
            let secretary = app.descendants(matching: .any)["skiff-member-row-preview-bot"]
            XCTAssertTrue(secretary.waitForExistence(timeout: 8))
            XCTAssertTrue(secretary.label.contains(zh ? "艾拉" : "Ella"))
            let session = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "skiff-sidebar-session-")).firstMatch
            XCTAssertTrue(session.waitForExistence(timeout: 8))
            session.tap()
            let details = app.buttons["skiff-chat-member-details"]
            XCTAssertTrue(details.waitForExistence(timeout: 8))
            details.tap()
            XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
            let addSkills = app.buttons["skiff-member-add-skills"]
            XCTAssertTrue(addSkills.waitForExistence(timeout: 8))
            XCTAssertFalse(app.staticTexts["internal-sample"].exists)
            addSkills.tap()
            let option = app.buttons["skiff-skill-option-" + copyID]
            XCTAssertTrue(option.waitForExistence(timeout: 8))
            XCTAssertTrue(option.isEnabled)
            XCTAssertFalse(app.buttons["skiff-skill-option-preview-system"].exists)
            option.tap()
            screenshot("Skills member selection " + suffix)
            app.buttons[zh ? "保存" : "Save"].firstMatch.tap()
            let remove = app.buttons["skiff-member-remove-skill-" + copyID]
            XCTAssertTrue(remove.waitForExistence(timeout: 8))
            XCTAssertTrue(remove.isEnabled)
            addSkills.tap()
            XCTAssertTrue(option.waitForExistence(timeout: 8))
            XCTAssertTrue(option.isEnabled)
            option.tap()
            app.buttons[zh ? "保存" : "Save"].firstMatch.tap()
            XCTAssertTrue(remove.waitForNonExistence(timeout: 8))
            XCTAssertFalse(app.staticTexts["internal-sample"].exists)
            screenshot("Skills member unmounted " + suffix)
            app.terminate()
        }
    }

    @MainActor func testMemberConnectorLifecycle() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        let zh = !phone
        let suffix = phone ? "iPhone-en-dark" : "iPad-zh-light"
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-connectors", zh ? "--preview-zh" : "--preview-en",
                               zh ? "--preview-light" : "--preview-dark", "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        XCTAssertTrue(app.buttons["skiff-member-row-preview-bot"].waitForExistence(timeout: 15))
        app.buttons["skiff-member-row-preview-bot"].tap()
        app.buttons["skiff-chat-member-details"].tap()
        XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
        let add = app.buttons["skiff-add-connector"]
        let ownerForm = app.scrollViews["skiff-member-info-scroll"].firstMatch
        for _ in 0..<5 where !add.isHittable { ownerForm.swipeUp() }
        XCTAssertTrue(add.isHittable)
        add.tap()
        app.buttons["skiff-connector-create-webhook"].tap()
        let name = "Deployments"
        let nameField = app.textFields["skiff-connector-name"]
        nameField.tap(); nameField.typeText(name)
        let save = app.buttons["skiff-connector-save"]
        XCTAssertTrue(save.isEnabled)
        save.tap()
        let done = app.buttons["skiff-credential-done"]
        XCTAssertTrue(done.waitForExistence(timeout: 8))
        screenshot("Webhook credential " + suffix)
        done.tap()
        func reveal(_ item: XCUIElement) {
            for _ in 0..<5 where !item.isHittable { ownerForm.swipeUp() }
            XCTAssertTrue(item.isHittable)
        }
        func action(_ label: String) {
            let menu = app.buttons[(zh ? "管理" : "Manage") + " · " + name]
            reveal(menu); menu.tap(); app.buttons[label].firstMatch.tap()
        }
        let menu = app.buttons[(zh ? "管理" : "Manage") + " · " + name]
        reveal(menu)
        let enabled = app.switches[menu.identifier.replacingOccurrences(of: "skiff-connector-actions-", with: "skiff-connector-toggle-")]
        reveal(enabled)
        setSwitch(enabled, enabled: false)
        setSwitch(enabled, enabled: true)
        action(zh ? "测试连接" : "Test connection")
        let tested = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", zh ? "测试通过" : "Test passed")).firstMatch
        XCTAssertTrue(tested.waitForExistence(timeout: 8))
        screenshot("Member connector test " + suffix)
        action(zh ? "编辑" : "Edit")
        XCTAssertEqual(nameField.value as? String, name)
        setSwitch(app.switches["skiff-connector-inbound"], enabled: false)
        let outbound = app.switches["skiff-connector-outbound"]
        setSwitch(outbound, enabled: true)
        let target = app.textFields["skiff-connector-target"]
        target.tap(); target.typeText("https://example.test/events")
        XCTAssertTrue(save.isEnabled)
        save.tap()
        action(zh ? "编辑" : "Edit")
        setSwitch(app.switches["skiff-connector-inbound"], enabled: true)
        save.tap()
        action(zh ? "轮换密钥" : "Rotate secret")
        app.secureTextFields.firstMatch.tap()
        app.secureTextFields.firstMatch.typeText("test-provider-key")
        app.buttons[zh ? "轮换密钥" : "Rotate secret"].firstMatch.tap()
        app.alerts.buttons[zh ? "轮换密钥" : "Rotate secret"].firstMatch.tap()
        XCTAssertTrue(done.waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["test-provider-key"].exists)
        done.tap()
        action(zh ? "删除" : "Delete")
        let confirmationName = app.alerts.textFields.firstMatch
        confirmationName.tap()
        confirmationName.typeText(name)
        app.alerts.buttons[zh ? "删除连接器" : "Delete connector"].firstMatch.tap()
        XCTAssertTrue(app.buttons[(zh ? "管理" : "Manage") + " · " + name].waitForNonExistence(timeout: 8))
        let releaseMenu = app.buttons[zh ? "管理 · 发布提醒" : "Manage · Release alerts"]
        reveal(releaseMenu); releaseMenu.tap()
        app.buttons[zh ? "最近投递" : "Recent deliveries"].tap()
        let delivery = app.buttons["skiff-connector-delivery-preview-delivery"]
        XCTAssertTrue(delivery.waitForExistence(timeout: 5))
        screenshot("Webhook deliveries " + suffix)
        delivery.tap()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
    }

    @MainActor private func setSwitch(_ control: XCUIElement, enabled: Bool) {
        let expected = enabled ? "1" : "0"
        guard control.value as? String != expected else { return }
        control.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.5)).tap()
        let changed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", expected), object: control)
        XCTAssertEqual(XCTWaiter.wait(for: [changed], timeout: 5), .completed)
    }

    @MainActor func screenshot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}

final class NodeQuotaUITests: XCTestCase {
    @MainActor func testDesktopCLIAbsenceAndAuthFailure() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        for (language, theme) in [("en", "light"), ("zh", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme]
            app.launch()
            app.buttons[phone ? "skiff-phone-tab-nodes" : "skiff-rail-nodes"].firstMatch.tap()
            let spare = app.buttons["skiff-node-row-preview-no-cli"]
            XCTAssertTrue(spare.waitForExistence(timeout: 8))
            if phone && !spare.isHittable { app.swipeUp() }
            spare.tap()
            let empty = app.descendants(matching: .any)["skiff-device-agents-empty"].firstMatch
            XCTAssertTrue(empty.waitForExistence(timeout: 8))
            XCTAssertTrue(empty.label.contains(zh ? "未检测到智能体" : "No agents detected"))
            XCTAssertTrue(empty.label.contains("+"))
            screenshot("Desktop no CLI " + language + "-" + theme)
            app.buttons["skiff-manage-agents"].tap()
            XCTAssertTrue(app.switches["skiff-agent-toggle-codex"].firstMatch.waitForExistence(timeout: 5))
            for engine in ["codex", "claude", "gemini", "agy", "zcode", "copilot", "cursor", "kimi"] {
                let toggle = app.descendants(matching: .switch)["skiff-agent-toggle-" + engine].firstMatch
                XCTAssertTrue(toggle.exists)
                XCTAssertFalse(toggle.isEnabled)
            }
            screenshot("Desktop CLI catalog " + language + "-" + theme)
            app.buttons[zh ? "关闭" : "Close"].tap()
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            let mac = app.buttons["skiff-node-row-preview-mac"]
            XCTAssertTrue(mac.waitForExistence(timeout: 8))
            mac.tap()
            app.buttons["skiff-manage-agents"].tap()
            let gemini = app.descendants(matching: .switch)["skiff-agent-toggle-gemini"].firstMatch
            XCTAssertTrue(gemini.waitForExistence(timeout: 5))
            XCTAssertTrue(app.staticTexts[zh ? "请先在本机登录" : "Sign in on this device first"].exists)
            XCTAssertEqual(gemini.value as? String, "1")
            screenshot("Desktop CLI auth required " + language + "-" + theme)
            gemini.tap() // An already enabled CLI can still be turned off.
            let blocked = XCTNSPredicateExpectation(predicate: NSPredicate(format: "enabled == false"), object: gemini)
            XCTAssertEqual(XCTWaiter.wait(for: [blocked], timeout: 5), .completed)
            XCTAssertEqual(gemini.value as? String, "0")
            for engine in ["copilot", "cursor", "kimi"] {
                let control = app.switches["skiff-agent-toggle-" + engine].firstMatch
                XCTAssertTrue(control.isEnabled)
                XCTAssertEqual(control.value as? String, "0")
                control.tap()
                let enabled = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == '1'"), object: control)
                XCTAssertEqual(XCTWaiter.wait(for: [enabled], timeout: 5), .completed)
            }
            XCTAssertFalse(app.buttons["cloud-browser"].exists)
            screenshot("Desktop enabled CLI " + language + "-" + theme)
        }
    }

    @MainActor func testDevicesAndSkillsNavigationMatrix() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                if phone { app.buttons["skiff-phone-tab-nodes"].tap() }
                else { app.buttons["skiff-rail-nodes"].firstMatch.tap() }
                XCTAssertTrue(app.buttons["skiff-node-row-preview-mac"].waitForExistence(timeout: 8))
                if !phone {
                    XCTAssertEqual(app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.filter { $0.isHittable }.count, 1)
                    XCTAssertTrue(app.staticTexts[zh ? "设备" : "Devices"].firstMatch.exists)
                }
                screenshot("Devices " + language + "-" + theme)
                if !phone {
                    let toggle = app.buttons["skiff-toggle-sidebar"]
                    let row = app.buttons["skiff-node-row-preview-mac"]
                    row.tap()
                    let detail = app.navigationBars["Studio Workspace"]
                    XCTAssertTrue(detail.waitForExistence(timeout: 5))
                    let anchor = toggle.frame
                    toggle.tap()
                    XCTAssertTrue(row.waitForNonExistence(timeout: 4))
                    XCTAssertTrue(detail.exists)
                    XCTAssertFalse(app.buttons["skiff-chat-member-details"].exists)
                    XCTAssertEqual(anchor.midX, toggle.frame.midX, accuracy: 1)
                    screenshot("Devices-collapsed-" + language + "-" + theme)
                    toggle.tap()
                    XCTAssertTrue(row.waitForExistence(timeout: 4))
                    XCTAssertTrue(detail.exists)
                    let global = app.buttons["skiff-global-search"]
                    XCTAssertTrue(global.isHittable)
                    global.tap()
                    XCTAssertTrue(app.descendants(matching: .any)["skiff-search-filter"].firstMatch.waitForExistence(timeout: 8))
                    app.buttons[zh ? "关闭" : "Close"].tap()
                    app.buttons["skiff-rail-skills"].firstMatch.tap()
                    XCTAssertTrue(app.staticTexts[zh ? "技能" : "Skills"].firstMatch.waitForExistence(timeout: 8))
                    XCTAssertEqual(app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.filter { $0.isHittable }.count, 1)
                    screenshot("Skills sidebar " + language + "-" + theme)
                }
                app.terminate()
            }
        }
    }

    @MainActor private func screenshot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}

private extension XCUIElement {
    func clearAndEnterText(_ text: String) {
        if let value = value as? String {
            typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: value.count))
        }
        if !text.isEmpty { typeText(text) }
    }
}

final class PhoneAuthUITests: XCTestCase {
    @MainActor func testPhoneLoginRegionPicker() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer {
            app.terminate()
            if !phone { XCUIDevice.shared.orientation = original }
        }
        for (lang, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            app.launchArguments = arguments(lang, theme)
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-out-isolated"].waitForExistence(timeout: 15))
            XCTAssertTrue(app.textFields["skiff-login-email"].exists)
            app.buttons["skiff-login-method"].tap()
            let region = app.buttons["skiff-login-phone-region"]
            let number = app.textFields["skiff-login-phone"]
            XCTAssertTrue(number.waitForExistence(timeout: 6))
            XCTAssertTrue((region.value as? String ?? "").contains("+86"))
            capture("phone-login-\(lang)-\(theme)")
            region.tap()
            let search = app.textFields["skiff-phone-region-search"]
            XCTAssertTrue(search.waitForExistence(timeout: 6))
            capture("phone-login-regions-\(lang)-\(theme)")
            search.tap()
            search.typeText(lang == "en" ? "United Kingdom" : "+44")
            let uk = app.buttons["skiff-phone-region-GB"]
            XCTAssertTrue(uk.waitForExistence(timeout: 6))
            XCTAssertFalse(app.buttons["skiff-phone-region-CN"].exists)
            uk.tap()
            XCTAssertTrue((region.value as? String ?? "").contains("+44"))
            number.tap()
            number.typeText("12")
            if !phone {
                capture("phone-login-keyboard-\(lang)-\(theme)")
                dismissTabletKeyboard(in: app)
            }
            app.buttons["skiff-login-send-code"].tap()
            XCTAssertTrue(app.staticTexts["skiff-login-invalid-phone"].waitForExistence(timeout: 6))
            XCTAssertFalse(app.textFields["skiff-login-code"].isEnabled)
            XCTAssertFalse(app.buttons["skiff-login-submit"].isEnabled)
            capture("phone-login-invalid-\(lang)-\(theme)")
            app.terminate()
        }
    }

    @MainActor func testLinkAndChangePhoneWithCodes() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .portrait }
        defer {
            app.terminate()
            if !phone { XCUIDevice.shared.orientation = original }
        }

        let variants = [("zh", "light", true), ("en", "dark", false), ("zh", "dark", false), ("en", "light", true)]
        // The iPad covers both account operations here and the full appearance matrix in the sign-in test.
        for (lang, theme, link) in (phone ? variants : Array(variants.prefix(2))) {
            let zh = lang == "zh"
            let suffix = "\(lang)-\(theme)"
            app.launchArguments = arguments(lang, theme) + ["--preview"] + (link ? ["--preview-no-phone"] : [])
                + (phone ? [] : ["--preview-empty-panels"])
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if !phone { app.buttons["skiff-rail-tasks"].tap() }
            showPaiSettings(app, account: true)
            let center = app.buttons["skiff-account-center"].firstMatch
            XCTAssertTrue(center.waitForExistence(timeout: 8))
            center.tap()
            let phoneRow = app.buttons["skiff-account-phone"]
            XCTAssertTrue(phoneRow.waitForExistence(timeout: 8))
            let verified = zh ? "已验证" : "Verified"
            let emailRow = app.buttons["skiff-account-email"]
            XCTAssertTrue(emailRow.label.contains(verified))
            if link { XCTAssertTrue(emailRow.label.contains("long-address-for-account-center-preview@example.test")) }
            XCTAssertEqual(emailRow.frame.height, phoneRow.frame.height)
            XCTAssertGreaterThanOrEqual(phoneRow.frame.height, 44)
            XCTAssertTrue(phoneRow.label.contains(link ? (zh ? "未绑定" : "Not linked") : verified))
            capture("phone-account-contacts-" + suffix)
            phoneRow.tap()
            let start = app.buttons["skiff-account-change-contact"]
            XCTAssertTrue(start.waitForExistence(timeout: 6))
            let number = app.textFields["skiff-account-phone-number"]
            XCTAssertFalse(number.exists, "The new number must wait for verified existing contact")
            start.tap()

            let code = app.textFields["skiff-account-code"]
            let verify = app.buttons["skiff-account-verify-existing"]
            XCTAssertTrue(code.waitForExistence(timeout: 6))
            XCTAssertFalse(verify.isEnabled)
            code.tap()
            if phone { code.typeText("123456") }
            else { app.typeText("123456") }
            waitUntilValue(code, is: "123456")
            waitUntilEnabled(verify)
            tapFormButton(verify, onPhone: phone)
            XCTAssertTrue(number.waitForExistence(timeout: 6))
            XCTAssertTrue(code.exists)
            XCTAssertFalse(code.isEnabled)
            let send = app.buttons["skiff-account-send-phone-code"]
            let confirm = app.buttons["skiff-account-confirm-contact"]
            XCTAssertFalse(send.isEnabled)
            XCTAssertFalse(confirm.isEnabled)
            capture("phone-account-target-" + suffix)

            let region = app.buttons["skiff-account-phone-number-region"]
            region.tap()
            let search = app.textFields["skiff-phone-region-search"]
            XCTAssertTrue(search.waitForExistence(timeout: 6))
            search.tap()
            let regionQuery = link ? "+86" : "+44"
            if phone { search.typeText(regionQuery) }
            else { app.typeText(regionQuery) }
            waitUntilValue(search, is: regionQuery)
            let match = app.buttons[link ? "skiff-phone-region-CN" : "skiff-phone-region-GB"]
            XCTAssertTrue(match.waitForExistence(timeout: 6))
            capture("phone-account-regions-" + suffix)
            match.tap()
            XCTAssertTrue(search.waitForNonExistence(timeout: 6))
            number.tap()
            let newNumber = link ? "13900000000" : "07700900123"
            if zh && phone {
                number.typeText("12")
                XCTAssertEqual(number.value as? String, "12")
                send.tap()
                XCTAssertTrue(app.staticTexts["skiff-account-invalid-phone"].waitForExistence(timeout: 5))
                XCTAssertFalse(code.isEnabled)
                number.tap()
                number.clearAndEnterText(newNumber)
            } else if phone {
                number.typeText(newNumber)
            } else {
                app.typeText(newNumber)
            }
            waitUntilValue(number, is: newNumber)
            waitUntilEnabled(send)
            tapFormButton(send, onPhone: phone)
            XCTAssertTrue(app.staticTexts["skiff-account-phone-code-sent"].waitForExistence(timeout: 6))
            XCTAssertFalse(send.isEnabled)
            XCTAssertTrue(send.label.contains(zh ? "重发" : "Resend in"))
            XCTAssertFalse(confirm.isEnabled)
            capture("phone-account-sms-" + suffix)

            if !phone {
                // Sending the SMS already focuses this field. Type into the app
                // without refocusing it or waiting on the keyboard's Done animation.
                waitUntilEnabled(code)
                app.typeText("123456")
            } else if zh {
                code.tap()
                code.typeText("000000")
                waitUntilEnabled(confirm)
                confirm.tap()
                let alert = app.alerts.firstMatch
                XCTAssertTrue(alert.staticTexts["验证码错误或已过期，请核对后重试。"].waitForExistence(timeout: 6))
                capture("phone-account-wrong-code-" + suffix)
                alert.buttons.firstMatch.tap()
                code.tap()
                code.clearAndEnterText("123456")
            } else {
                code.tap()
                code.typeText("123456")
            }
            waitUntilValue(code, is: "123456")
            waitUntilEnabled(confirm)
            tapFormButton(confirm, onPhone: phone)
            XCTAssertTrue(phoneRow.waitForExistence(timeout: 8))
            let expected = link ? "13900000000" : "+447700900123"
            XCTAssertTrue(phoneRow.label.contains(expected) || app.staticTexts[expected].exists)
            XCTAssertTrue(app.descendants(matching: .any)["skiff-account-saved"].firstMatch.exists)
            capture("phone-account-saved-" + suffix)
            app.terminate()
        }
    }

    private func arguments(_ lang: String, _ theme: String) -> [String] {
        ["--ui-testing-fresh", "--preview-" + lang, "--preview-" + theme,
         "-AppleLanguages", lang == "zh" ? "(zh-Hans)" : "(en)",
         "-AppleLocale", lang == "zh" ? "zh_CN" : "en_US"]
    }

    @MainActor private func waitUntilEnabled(_ element: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        let enabled = XCTNSPredicateExpectation(predicate: NSPredicate(format: "enabled == true"), object: element)
        XCTAssertEqual(XCTWaiter.wait(for: [enabled], timeout: 4), .completed, file: file, line: line)
    }

    @MainActor private func waitUntilValue(_ field: XCUIElement, is text: String, file: StaticString = #filePath, line: UInt = #line) {
        let value = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value == %@", text), object: field)
        XCTAssertEqual(XCTWaiter.wait(for: [value], timeout: 4), .completed, file: file, line: line)
    }

    @MainActor private func dismissTabletKeyboard(in app: XCUIApplication) {
        let done = app.keyboards.buttons.matching(NSPredicate(format:
            "identifier == %@ OR label == %@ OR label == %@ OR label == %@",
            "Done", "完成", "隐藏键盘", "Hide keyboard"))
            .firstMatch
        if done.waitForExistence(timeout: 2) { done.tap() }
    }

    @MainActor private func tapFormButton(_ button: XCUIElement, onPhone: Bool) {
        if onPhone { button.tap() }
        else { button.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap() }
    }

    @MainActor private func capture(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}

final class NavigationIconUITests: XCTestCase {
    @MainActor func testNavigationIconMatrix() async throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        let prefix = phone ? "skiff-phone-tab-" : "skiff-rail-"
        let ids = phone ? ["bots", "nodes", "notifications", "me"] : ["bots", "nodes", "tasks", "skills", "mcp"]

        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stage2", "--preview-notifications", "--preview-" + language, "--preview-" + theme,
                                       "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                if !zh && theme == "dark" { app.launchArguments += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXXL"] }
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                if phone {
                    XCTAssertEqual(app.tabBars.count, 1)
                    XCTAssertFalse(app.buttons["skiff-phone-tab-tasks"].exists)
                    XCTAssertEqual(app.tabBars.firstMatch.buttons.allElementsBoundByIndex.map(\.label).filter { !$0.isEmpty }.count, 4)
                }
                let tabs = ids.map { app.buttons[prefix + $0] }
                XCTAssertTrue(tabs[0].waitForExistence(timeout: 6))
                XCTAssertTrue(tabs.allSatisfy { $0.isHittable && app.frame.contains($0.frame) })
                if phone {
                    XCTAssertEqual(tabs.map(\.label), zh ? ["对话", "设备", "通知", "我的"] : ["Chats", "Devices", "Notifications", "Me"])
                    XCTAssertEqual(tabs.map { $0.frame.midX }, tabs.map { $0.frame.midX }.sorted())
                    for tab in tabs { XCTAssertEqual(tab.frame.midY, tabs[0].frame.midY, accuracy: 1) }
                } else {
                    XCTAssertTrue(app.buttons["skiff-global-search"].isHittable)
                    XCTAssertTrue(app.buttons["skiff-notification-bell"].isHittable)
                    XCTAssertTrue(app.buttons["skiff-tablet-user-menu"].isHittable)
                    for tab in tabs {
                        XCTAssertEqual(tab.frame.midX, tabs[0].frame.midX, accuracy: 1)
                        XCTAssertGreaterThanOrEqual(tab.frame.width, 44)
                        XCTAssertGreaterThanOrEqual(tab.frame.height, 44)
                    }
                    let rail = [app.buttons["skiff-global-search"]] + tabs
                        + [app.buttons["skiff-notification-bell"], app.buttons["skiff-tablet-user-menu"]]
                    for (before, after) in zip(rail, rail.dropFirst()) {
                        XCTAssertLessThanOrEqual(before.frame.maxY, after.frame.minY)
                    }
                    XCTAssertTrue(tabs[0].isSelected)
                }
                let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
                func capture(_ state: String) {
                    let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                    attachment.name = "Navigation-" + suffix + "-" + state
                    attachment.lifetime = .keepAlways
                    add(attachment)
                }
                capture("chats")
                for index in zh && theme == "light" ? Array(ids.indices.dropFirst()) : [phone ? 3 : 4] {
                    tabs[index].tap()
                    XCTAssertTrue(tabs[index].isSelected)
                    if !phone { XCTAssertEqual(tabs.filter(\.isSelected).count, 1) }
                    // Allow the button's pressed highlight to settle before checking tint.
                    try await Task.sleep(for: .milliseconds(300))
                    capture(ids[index])
                }
                if phone {
                    XCTAssertTrue(app.buttons["skiff-profile-tasks"].label.contains(zh ? "待你处理" : "Needs You"))
                } else {
                    app.buttons["skiff-tablet-user-menu"].tap()
                    XCTAssertTrue(app.buttons[zh ? "设置" : "Settings"].waitForExistence(timeout: 5))
                    capture("account-menu")
                }
                app.terminate()
            }
        }
    }
}

final class GlobalSearchUITests: XCTestCase {
    @MainActor func testSearchFiltersChineseLight() { checkSearchFilters("zh", "light") }
    @MainActor func testSearchFiltersChineseDark() { checkSearchFilters("zh", "dark") }
    @MainActor func testSearchFiltersEnglishLight() { checkSearchFilters("en", "light") }
    @MainActor func testSearchFiltersEnglishDark() { checkSearchFilters("en", "dark") }

    @MainActor private func checkSearchFilters(_ language: String, _ theme: String) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        func menu(_ id: String) -> XCUIElement { app.descendants(matching: .any).matching(identifier: id).firstMatch }
        func select(_ id: String, choice: String) {
            let control = menu(id)
            XCTAssertTrue(control.exists || control.waitForExistence(timeout: 5))
            control.tap()
            let predicate = NSPredicate(format: "label BEGINSWITH %@", choice)
            let matches = app.buttons.matching(predicate)
            XCTAssertTrue(matches.firstMatch.waitForExistence(timeout: 5))
            let option = matches.allElementsBoundByIndex.first(where: { $0.isHittable }) ?? matches.firstMatch
            option.tap()
        }
        func capture(_ label: String) {
            let item = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            item.name = label; item.lifetime = .keepAlways; add(item)
        }
        let zh = language == "zh", suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-global-search", "--preview-" + language, "--preview-" + theme,
                               "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        if phone {
            let tabs = app.tabBars.firstMatch.buttons.allElementsBoundByIndex
            XCTAssertEqual(tabs.map(\.label).filter { !$0.isEmpty }, zh ? ["对话", "设备", "通知", "我的"] : ["Chats", "Devices", "Notifications", "Me"])
            let search = app.buttons["skiff-global-search"]
            XCTAssertLessThan(search.frame.midX, app.buttons["skiff-add-member"].frame.midX)
            XCTAssertFalse(app.buttons["skiff-notification-bell"].exists)
            capture("Phone chats 4-tab " + suffix)
            app.buttons["skiff-global-search"].tap()
            XCTAssertFalse(app.buttons["skiff-search-close"].exists)
            XCTAssertTrue(app.tabBars.firstMatch.waitForNonExistence(timeout: 4))
            XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
            capture("Search empty " + suffix)
        } else {
            let search = app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.first(where: { $0.isHittable })
            XCTAssertNotNil(search); search?.tap()
        }
        let filter = app.buttons["skiff-search-filter"]
        XCTAssertTrue(filter.waitForExistence(timeout: 5))
        XCTAssertFalse(menu("skiff-search-member").exists)
        XCTAssertTrue(filter.isHittable)
        XCTAssertEqual(filter.value as? String, zh ? "未筛选" : "No filters")
        if phone { XCTAssertFalse(app.buttons["skiff-notification-bell"].exists) }
        let field = app.textFields["skiff-search-input"]
        if !phone { field.tap() }; field.typeText(zh ? "飞书 12小时" : "Feishu release"); field.typeText("\n")
        XCTAssertTrue(app.buttons["skiff-search-range-all"].waitForExistence(timeout: 6))
        XCTAssertTrue(app.buttons["skiff-search-range-all"].label.contains("8"))
        capture("Grouped results " + suffix)
        filter.tap()
        select("skiff-search-scope", choice: zh ? "消息" : "Messages")
        select("skiff-search-member", choice: zh ? "开发助手" : "Developer")
        select("skiff-search-channel", choice: zh ? "工作台" : "Workbench")
        capture("Filter choices " + suffix)
        app.buttons["skiff-search-apply"].tap()
        XCTAssertTrue(app.buttons["skiff-search-message-preview-search-history-message"].waitForExistence(timeout: 6))
        for control in ["remove-member", "remove-channel", "clear", "reset"].map({ app.buttons["skiff-search-" + $0] }) {
            XCTAssertTrue(control.isHittable && app.frame.contains(control.frame))
            XCTAssertGreaterThanOrEqual(control.frame.width, 44)
            XCTAssertGreaterThanOrEqual(control.frame.height, 44)
        }
        XCTAssertEqual(filter.value as? String, zh ? "已筛选" : "Filters applied")
        capture("Compact filters " + suffix)
        app.buttons["skiff-search-remove-channel"].tap()
        XCTAssertFalse(app.buttons["skiff-search-remove-channel"].exists)
        app.buttons["skiff-search-reset"].tap()
        XCTAssertEqual(filter.value as? String, zh ? "未筛选" : "No filters")
        XCTAssertEqual(field.value as? String, zh ? "飞书 12小时" : "Feishu release")
        XCTAssertFalse(app.buttons["skiff-search-remove-member"].exists)
        let tasks = app.buttons["skiff-search-range-tasks"]
        XCTAssertTrue(tasks.waitForExistence(timeout: 6))
        tasks.tap()
        XCTAssertTrue(app.buttons["skiff-search-task-preview-search-task"].waitForExistence(timeout: 6))
        capture("Task results " + suffix)
    }

    @MainActor func testJumpToMessageInMiddleOfHistory() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-global-search", "--preview-en", "--preview-dark",
                               "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
        if phone {
            XCTAssertTrue(app.buttons["skiff-global-search"].exists)
            app.buttons["skiff-global-search"].tap()
            XCTAssertFalse(app.buttons["skiff-search-close"].exists)
        } else {
            let search = app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.first(where: { $0.isHittable })
            XCTAssertNotNil(search)
            app.typeKey("k", modifierFlags: .command)
        }
        let scope = app.descendants(matching: .any).matching(identifier: "skiff-search-filter").firstMatch
        XCTAssertTrue(scope.exists || scope.waitForExistence(timeout: 5))
        let field = app.textFields["skiff-search-input"]
        field.tap(); field.typeText("Feishu release"); field.typeText("\n")
        let messages = app.buttons["skiff-search-range-messages"]
        XCTAssertTrue(messages.waitForExistence(timeout: 5))
        messages.tap()
        let hit = app.buttons["skiff-search-message-preview-search-history-message"]
        XCTAssertTrue(hit.waitForExistence(timeout: 6)); hit.tap()
        let target = app.descendants(matching: .any).matching(identifier: "skiff-chat-message-preview-search-history-message").firstMatch
        XCTAssertTrue(target.waitForExistence(timeout: 8))
        XCTAssertTrue(target.isHittable)
        if phone { XCTAssertFalse(app.buttons["skiff-global-search"].exists) }
        let list = app.descendants(matching: .any).matching(identifier: "skiff-chat-message-list").firstMatch
        XCTAssertTrue(list.exists)
        XCTAssertLessThan(abs(target.frame.midY - list.frame.midY), list.frame.height * 0.35)
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = "Middle history jump " + (phone ? "iPhone-en-dark" : "iPad-en-dark")
        attachment.lifetime = .keepAlways
        add(attachment)
        if phone {
            XCTAssertFalse(app.tabBars.firstMatch.exists)
            selectSession(app, "preview-main-preview-member")
            assertSession(app, "preview-main-preview-member")
            selectSession(app, "preview-search-history")
            XCTAssertTrue(target.waitForExistence(timeout: 5))
            XCTAssertTrue(target.isHittable)
            XCTAssertLessThan(abs(target.frame.midY - list.frame.midY), list.frame.height * 0.35)
            let reading = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            reading.name = "Restored history"; reading.lifetime = .keepAlways; add(reading)
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.001, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.88, dy: 0.5)))
        } else { app.buttons["skiff-global-search"].firstMatch.tap() }
        XCTAssertTrue(hit.waitForExistence(timeout: 8))
        XCTAssertEqual(field.value as? String, "Feishu release")
        XCTAssertTrue(messages.isSelected)
        let restored = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        restored.name = "Restored search"; restored.lifetime = .keepAlways; add(restored)

        app.buttons["skiff-search-range-all"].tap()
        app.scrollViews["skiff-search-results"].swipeUp()
        let task = app.buttons["skiff-search-task-preview-search-task"]
        XCTAssertTrue(task.isHittable)
        let y = task.frame.midY
        if phone {
            XCTAssertFalse(app.tabBars.firstMatch.exists)
            XCTAssertEqual(field.value as? String, "Feishu release")
            XCTAssertEqual(task.frame.midY, y, accuracy: 2)
        }
        task.tap()
        XCTAssertTrue(app.navigationBars["T-009"].waitForExistence(timeout: 8))
        if phone { XCTAssertTrue(app.tabBars.firstMatch.waitForNonExistence(timeout: 3)) }
        app.navigationBars.buttons.firstMatch.tap()
        XCTAssertTrue(task.waitForExistence(timeout: 8))
        let visible = XCTNSPredicateExpectation(predicate: NSPredicate(format: "hittable == true"), object: task)
        let status = XCTWaiter.wait(for: [visible], timeout: 4)
        let scrolled = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        scrolled.name = "Task return"; scrolled.lifetime = .keepAlways; add(scrolled)
        XCTAssertEqual(status, .completed, "Task now at \(task.frame.midY), previously at \(y)")
        XCTAssertEqual(task.frame.midY, y, accuracy: 48)
        XCTAssertTrue(task.isSelected)
    }

    @MainActor func testRiverEmptyAndNoMatches() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        for zh in [true, false] {
            if !phone { XCUIDevice.shared.orientation = zh ? .portrait : .landscapeLeft }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-empty-workspace",
                                   zh ? "--preview-zh" : "--preview-en", zh ? "--preview-light" : "--preview-dark"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 12))
            func capture(_ name: String, _ title: String) {
                XCTAssertTrue(app.staticTexts[title].firstMatch.waitForExistence(timeout: 6))
                let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                attachment.name = name + (zh ? "-zh-light" : "-en-dark")
                attachment.lifetime = .keepAlways; add(attachment)
            }
            capture("Chats", zh ? "还没有派派" : "No Pais yet")
            if !phone {
                XCTAssertFalse(app.buttons["skiff-chat-new-conversation"].exists)
                XCTAssertFalse(app.buttons["skiff-chat-member-details"].exists)
            }
            if phone {
                app.tabBars.buttons[zh ? "通知" : "Notifications"].tap()
                capture("Notifications", zh ? "暂无待处理通知" : "No pending notifications")
                app.tabBars.buttons[zh ? "我的" : "Me"].tap()
                let row = app.buttons["skiff-profile-tasks"]
                XCTAssertTrue(row.waitForExistence(timeout: 5))
                XCTAssertEqual(row.label, zh ? "任务" : "Tasks")
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = "Me-empty-" + (zh ? "zh-light" : "en-dark")
                shot.lifetime = .keepAlways; add(shot)
            }
            app.buttons[phone ? "skiff-profile-skills" : "skiff-rail-skills"].firstMatch.tap()
            capture("Skills", zh ? "暂无技能" : "No skills")
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            showTasks(app)
            capture("Tasks", zh ? "暂无任务" : "No tasks yet")
            if !phone { XCTAssertTrue(app.staticTexts[zh ? "未选择任务" : "No task selected"].exists) }
            let task = app.textFields["skiff-task-query"]
            task.tap(); task.typeText("777")
            capture("Task match", zh ? "没有找到相关任务" : "No matching tasks")
            if phone { app.navigationBars.buttons.firstMatch.tap() }
            (phone ? app.tabBars.buttons[zh ? "设备" : "Devices"] : app.buttons["skiff-rail-nodes"]).firstMatch.tap()
            capture("Devices", zh ? "暂无设备" : "No devices yet")
            if phone { app.tabBars.buttons[zh ? "对话" : "Chats"].tap() }
            app.buttons["skiff-global-search"].firstMatch.tap()
            capture("Initial", zh ? "想找什么？" : "What are you looking for?")
            let field = app.textFields["skiff-search-input"]
            field.tap(); field.typeText("river")
            capture("Typing", zh ? "没有找到相关内容" : "No results found")
            field.typeText("\n")
            capture("No matches", zh ? "没有找到相关内容" : "No results found")
            app.buttons["skiff-search-clear"].tap()
            XCTAssertTrue(app.staticTexts[zh ? "想找什么？" : "What are you looking for?"].exists)
            app.terminate()
        }
    }

    @MainActor func testSearchMatrixAndHistoryTaskNavigation() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        func screenshot(_ name: String) {
            let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            attachment.name = name; attachment.lifetime = .keepAlways; add(attachment)
        }
        func openSearch(fromChat: Bool = false) {
            if phone {
                if fromChat {
                    XCTAssertFalse(app.tabBars.firstMatch.exists)
                    app.navigationBars.buttons.firstMatch.tap()
                } else { app.buttons["skiff-global-search"].tap() }
                XCTAssertFalse(app.buttons["skiff-search-close"].exists)
            } else {
                let button = app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.first(where: { $0.isHittable })
                XCTAssertNotNil(button)
                button?.tap()
            }
            let scope = app.descendants(matching: .any).matching(identifier: "skiff-search-filter").firstMatch
            XCTAssertTrue(scope.exists || scope.waitForExistence(timeout: 6))
        }
        func enter(_ text: String) {
            let field = app.textFields["skiff-search-input"]
            field.tap(); field.typeText(text)
            // Submitting the native field dismisses the software keyboard.
            field.typeText("\n")
        }
        func picker(_ identifier: String, option: String) {
            let button = app.descendants(matching: .any).matching(identifier: identifier).firstMatch
            XCTAssertTrue(button.exists || button.waitForExistence(timeout: 4))
            button.tap()
            let predicate = NSPredicate(format: "label BEGINSWITH %@", option)
            let matches = app.buttons.matching(predicate)
            XCTAssertTrue(matches.firstMatch.waitForExistence(timeout: 4))
            let choice = matches.allElementsBoundByIndex.first(where: { $0.isHittable }) ?? matches.firstMatch
            choice.tap()
        }
        for language in ["zh", "en"] {
            for theme in ["light", "dark"] {
                let zh = language == "zh"
                let suffix = (phone ? "iPhone-" : "iPad-") + language + "-" + theme
                app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-global-search",
                    "--preview-" + language, "--preview-" + theme,
                    "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
                app.launch()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
                XCTAssertTrue(app.buttons["skiff-sidebar-session-preview-search-history"].exists)
                if !phone && zh && theme == "light" {
                    app.typeKey("k", modifierFlags: .command)
                    let scope = app.descendants(matching: .any).matching(identifier: "skiff-search-filter").firstMatch
                    XCTAssertTrue(scope.exists || scope.waitForExistence(timeout: 6))
                } else { openSearch() }
                app.textFields["skiff-search-input"].tap()
                screenshot("Focused search " + suffix)
                enter(zh ? "飞书 12小时" : "Feishu release")
                let historical = app.buttons["skiff-search-message-preview-search-history-message"]
                XCTAssertTrue(historical.waitForExistence(timeout: 8))
                screenshot("Global search results " + suffix)
                app.buttons["skiff-search-filter"].tap()
                picker("skiff-search-scope", option: zh ? "消息" : "Messages")
                picker("skiff-search-member", option: zh ? "开发助手" : "Developer")
                picker("skiff-search-channel", option: zh ? "工作台" : "Workbench")
                app.buttons["skiff-search-apply"].tap()
                XCTAssertTrue(historical.waitForExistence(timeout: 8))
                XCTAssertFalse(app.buttons["skiff-search-message-preview-search-closed-message"].exists)
                screenshot("Global search filters " + suffix)
                historical.tap()
                let target = app.descendants(matching: .any).matching(identifier: "skiff-chat-message-preview-search-history-message").firstMatch
                XCTAssertTrue(target.waitForExistence(timeout: 8))
                XCTAssertTrue(target.isHittable)
                if phone { XCTAssertFalse(app.buttons["skiff-global-search"].exists) }
                screenshot("Historic jump " + suffix)

                openSearch(fromChat: true)
                XCTAssertTrue(historical.waitForExistence(timeout: 8))
                XCTAssertEqual(app.textFields["skiff-search-input"].value as? String, zh ? "飞书 12小时" : "Feishu release")
                app.buttons["skiff-search-reset"].tap()
                let bySession = theme == "dark"
                app.buttons["skiff-search-filter"].tap()
                picker("skiff-search-scope", option: bySession ? (zh ? "会话" : "Chats") : (zh ? "消息" : "Messages"))
                picker("skiff-search-channel", option: zh ? "飞书" : "Feishu")
                app.buttons["skiff-search-apply"].tap()
                let closed = app.buttons[bySession ? "skiff-search-session-preview-search-closed" : "skiff-search-message-preview-search-closed-message"]
                XCTAssertTrue(closed.waitForExistence(timeout: 8))
                screenshot("Closed channel results " + suffix)
                closed.tap()
                XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "skiff-chat-message-preview-search-closed-message").firstMatch.waitForExistence(timeout: 8))
                XCTAssertFalse(app.buttons["skiff-send-message"].exists)
                screenshot("Closed channel jump " + suffix)

                let canceled = theme == "dark"
                let code = canceled ? "T-10001" : "T-009"
                openSearch(fromChat: true)
                app.buttons["skiff-search-reset"].tap()
                app.buttons["skiff-search-clear"].tap()
                enter(code.lowercased())
                app.buttons["skiff-search-filter"].tap()
                picker("skiff-search-scope", option: zh ? "任务" : "Tasks")
                app.buttons["skiff-search-apply"].tap()
                let task = app.buttons[canceled ? "skiff-search-task-preview-canceled" : "skiff-search-task-preview-search-task"]
                XCTAssertTrue(task.waitForExistence(timeout: 8))
                screenshot("Task search " + suffix)
                task.tap()
                XCTAssertTrue(app.navigationBars[code].waitForExistence(timeout: 8))
                let status = canceled ? (zh ? "已取消" : "Canceled") : (zh ? "已完成" : "Done")
                XCTAssertTrue(app.buttons[status].firstMatch.exists)
                screenshot("Task detail jump " + suffix)
                app.navigationBars.buttons.firstMatch.tap()
                XCTAssertTrue(task.waitForExistence(timeout: 8))
                XCTAssertEqual(app.textFields["skiff-search-input"].value as? String, code.lowercased())
                XCTAssertTrue(app.buttons["skiff-search-range-tasks"].isSelected)
                app.terminate()
            }
        }
    }
}

final class TaskCodesUITests: XCTestCase {
    @MainActor func testChineseLight() { verify("zh", "light") }
    @MainActor func testChineseDark() { verify("zh", "dark") }
    @MainActor func testEnglishLight() { verify("en", "light") }
    @MainActor func testEnglishDark() { verify("en", "dark") }

    @MainActor private func verify(_ language: String, _ theme: String) {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let orientation = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = orientation } }
        let zh = language == "zh"
        let suffix = "\(language)-\(theme)"
        func find(_ id: String) -> XCUIElement { app.descendants(matching: .any).matching(identifier: id).firstMatch }
        func button(_ id: String) -> XCUIElement { app.buttons[id].firstMatch }
        func reveal(_ element: XCUIElement, down: Bool = true, file: StaticString = #filePath, line: UInt = #line) {
            for _ in 0..<6 where !element.isHittable {
                if down { app.swipeUp() } else { app.swipeDown() }
            }
            XCTAssertTrue(element.isHittable, "Not visible: \(element)", file: file, line: line)
        }
        func shot(_ scene: String) {
            let artifact = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            artifact.name = "task-codes-\(suffix)-\(scene)"
            artifact.lifetime = .keepAlways
            add(artifact)
        }
        func back() { app.navigationBars.buttons.firstMatch.tap() }
        app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stage2",
                               "--preview-" + language, "--preview-" + theme,
                               "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        XCTAssertTrue(find("skiff-auth-state-signed-in-isolated").waitForExistence(timeout: 15))
        showTasks(app)

        let start = button("skiff-task-start-task-preview-plan")
        let planned = button("skiff-task-task-preview-plan")
        reveal(planned)
        XCTAssertTrue(planned.label.contains("T-006"))
        XCTAssertTrue(planned.label.contains(zh ? "待规划" : "Backlog"))
        shot("plan")
        planned.tap()
        XCTAssertTrue(start.waitForExistence(timeout: 6))
        start.tap()
        XCTAssertTrue(start.waitForNonExistence(timeout: 8))
        back()
        let started = XCTNSPredicateExpectation(predicate: NSPredicate(format: "label CONTAINS %@", zh ? "进行中" : "In Progress"), object: planned)
        XCTAssertEqual(XCTWaiter.wait(for: [started], timeout: 5), .completed, planned.label)
        button("skiff-task-filter").tap()
        button(zh ? "待规划" : "Backlog").tap()
        let query = app.textFields["skiff-task-query"]
        query.tap(); query.typeText("t-007\n")
        button("skiff-task-task-preview-notes").tap()
        XCTAssertTrue(app.navigationBars["T-007"].waitForExistence(timeout: 6))
        shot("filter")
        let notesMenu = button("skiff-task-menu-task-preview-notes")
        XCTAssertTrue(notesMenu.waitForExistence(timeout: 8))
        reveal(notesMenu)
        notesMenu.tap()
        let cancel = zh ? "取消任务" : "Cancel task"
        button(cancel).tap()
        XCTAssertTrue(app.alerts.buttons[cancel].waitForExistence(timeout: 5))
        shot("confirm")
        app.alerts.buttons[cancel].tap()
        XCTAssertTrue(notesMenu.waitForNonExistence(timeout: 8))

        if phone {
            back()
            button("skiff-phone-tab-bots").tap()
            button("skiff-global-search").tap()
        }
        else {
            let trigger = app.buttons.matching(identifier: "skiff-global-search").allElementsBoundByIndex.first(where: \.isHittable)
            XCTAssertNotNil(trigger)
            trigger?.tap()
        }
        let field = app.textFields["skiff-search-input"]
        field.tap(); field.typeText("t-007\n")
        let searchHit = button("skiff-search-task-task-preview-notes")
        XCTAssertTrue(searchHit.waitForExistence(timeout: 8))
        searchHit.tap()
        XCTAssertTrue(app.navigationBars["T-007"].waitForExistence(timeout: 8))
        XCTAssertTrue(button(zh ? "已取消" : "Canceled").exists)
        shot("history")
        app.navigationBars["T-007"].buttons.firstMatch.tap()

        XCTAssertTrue(searchHit.waitForExistence(timeout: 8))
        XCTAssertTrue(searchHit.isSelected)
        XCTAssertEqual(field.value as? String, "t-007")
        if phone { back() } else { button("skiff-search-close").tap() }
        showTasks(app)
        if query.value as? String == "t-007" {
            query.tap()
            query.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 5) + "\n")
        }
        button("skiff-task-filter").tap()
        button(zh ? "已完成" : "Done").tap()
        let doneMenu = button("skiff-task-menu-task-preview-history")
        reveal(doneMenu)
        doneMenu.tap()
        button(zh ? "重新打开" : "Reopen").tap()
        button("skiff-task-filter").tap()
        button(zh ? "未完成" : "Open").tap()
        let reopened = button("skiff-task-task-preview-history")
        XCTAssertTrue(reopened.waitForExistence(timeout: 6))
        XCTAssertTrue(reopened.label.contains("T-005"))
        XCTAssertTrue(reopened.label.contains(zh ? "进行中" : "In Progress"))

        let new = button("skiff-new-task")
        if !new.isHittable { app.swipeDown() }
        reveal(new)
        new.tap()
        let title = app.textFields["skiff-new-plan-title"]
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        title.tap(); title.typeText("Delivery 392")
        button("skiff-new-plan-save").tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 8))
        let created = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "T-011")).firstMatch
        reveal(created)
        created.tap()
        XCTAssertTrue(app.navigationBars["T-011"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "task-source-")).firstMatch.exists)
        shot("created")
    }
}

final class VisualRedesignShowcaseUITests: XCTestCase {
    @MainActor func testFullVisualRedesignCapture() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        let devicePrefix = phone ? "iphone" : "ipad"

        func snap(_ name: String) {
            let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            attachment.name = devicePrefix + "_" + name
            attachment.lifetime = .keepAlways
            add(attachment)
        }

        // 1. Login page: zh light, zh dark, en dark, en light
        for (language, theme) in [("zh", "light"), ("zh", "dark"), ("en", "dark"), ("en", "light")] {
            let zh = language == "zh"
            app.launchArguments = ["--ui-testing-fresh", "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-out-isolated"].waitForExistence(timeout: 15))
            XCTAssertTrue(app.textFields["skiff-login-email"].waitForExistence(timeout: 6))
            snap("01_login_\(language)_\(theme)")
            app.terminate()
        }

        // 2. Main workspace pages: zh light, zh dark, en dark
        for (language, theme) in [("zh", "light"), ("zh", "dark"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-feedback", "--preview-notifications",
                                   "--preview-running", "--preview-connectors", "--preview-global-search",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))

            if phone {
                // Chats root list with bottom tab bar
                XCTAssertTrue(app.tabBars.firstMatch.waitForExistence(timeout: 8))
                snap("02_chats_list_\(language)_\(theme)")

                // Chat detail (no bottom tab bar)
                let recent = app.buttons["skiff-sidebar-session-preview-recent"]
                XCTAssertTrue(recent.waitForExistence(timeout: 8))
                recent.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
                XCTAssertFalse(app.tabBars.firstMatch.exists)
                snap("03_chat_detail_\(language)_\(theme)")

                // Member info & connectors
                app.buttons["skiff-chat-member-details"].tap()
                XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
                XCTAssertTrue(app.staticTexts["skiff-member-name"].waitForExistence(timeout: 8))
                snap("04_member_info_\(language)_\(theme)")
                closePaiDetails(app)
                app.navigationBars.buttons.firstMatch.tap()

                // Devices list + mac detail + codex reset cards
                app.buttons["skiff-phone-tab-nodes"].tap()
                XCTAssertFalse(app.buttons["skiff-node-row-cloud"].exists)
                snap("07_devices_list_\(language)_\(theme)")
                app.buttons["skiff-node-row-preview-mac"].tap()
                XCTAssertTrue(app.staticTexts["skiff-node-os-version"].waitForExistence(timeout: 8))
                snap("09_device_mac_\(language)_\(theme)")
                app.navigationBars.buttons.firstMatch.tap()

                // Me aggregated page + skills + schedules + global search
                app.buttons["skiff-phone-tab-me"].tap()
                XCTAssertTrue(app.buttons["skiff-account-center"].waitForExistence(timeout: 8))
                snap("10_me_\(language)_\(theme)")

                showTasks(app)
                app.buttons["skiff-task-schedules"].firstMatch.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-schedule-count"].firstMatch.waitForExistence(timeout: 8))
                snap("11_schedules_\(language)_\(theme)")
                app.navigationBars.buttons.firstMatch.tap()

                app.buttons["skiff-phone-tab-bots"].tap()
                app.buttons["skiff-global-search"].tap()
                XCTAssertTrue(app.textFields["skiff-search-input"].waitForExistence(timeout: 8))
                snap("12_global_search_\(language)_\(theme)")
                app.navigationBars.buttons.firstMatch.tap()
            } else {
                // iPad 3-pane chats + tabs + composer
                let recent = app.buttons["skiff-sidebar-session-preview-recent"]
                XCTAssertTrue(recent.waitForExistence(timeout: 8))
                recent.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-chat-composer"].waitForExistence(timeout: 8))
                snap("02_chats_3pane_\(language)_\(theme)")

                // Pai details sheet
                app.buttons["skiff-chat-member-details"].tap()
                XCTAssertTrue(app.scrollViews["skiff-member-info-scroll"].firstMatch.waitForExistence(timeout: 5))
                XCTAssertTrue(app.staticTexts["skiff-member-name"].waitForExistence(timeout: 8))
                snap("03_chats_inline_details_\(language)_\(theme)")
                closePaiDetails(app)

                // Devices + Mac agents + Codex reset cards
                app.buttons["skiff-rail-nodes"].tap()
                XCTAssertFalse(app.buttons["skiff-node-row-cloud"].exists)
                app.buttons["skiff-node-row-preview-mac"].tap()
                XCTAssertTrue(app.staticTexts["skiff-node-os-version"].waitForExistence(timeout: 8))
                snap("06_devices_mac_\(language)_\(theme)")

                let codexMenu = app.buttons["skiff-agent-menu-preview-codex"]
                if codexMenu.waitForExistence(timeout: 5) {
                    if !codexMenu.isHittable { app.swipeUp() }
                    codexMenu.tap()
                    let reset = app.buttons[zh ? "查看重置卡" : "View reset cards"]
                    if reset.waitForExistence(timeout: 4) {
                        reset.tap()
                        XCTAssertTrue(app.buttons[zh ? "使用重置卡" : "Use reset card"].firstMatch.waitForExistence(timeout: 8))
                        snap("07_codex_reset_cards_\(language)_\(theme)")
                        app.buttons[zh ? "关闭" : "Close"].tap()
                    }
                }

                // Skills split view
                app.buttons["skiff-rail-skills"].tap()
                let skill = app.descendants(matching: .any)["skiff-personal-skill-preview-skill"].firstMatch
                XCTAssertTrue(skill.waitForExistence(timeout: 8))
                skill.tap()
                XCTAssertTrue(app.staticTexts["skiff-skill-detail-title"].waitForExistence(timeout: 8))
                snap("08_skills_\(language)_\(theme)")

                // Schedules view
                showTasks(app)
                app.buttons["skiff-task-schedules"].firstMatch.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-schedule-count"].firstMatch.waitForExistence(timeout: 8))
                snap("09_schedules_\(language)_\(theme)")

                // Global search
                app.buttons["skiff-global-search"].firstMatch.tap()
                XCTAssertTrue(app.textFields["skiff-search-input"].waitForExistence(timeout: 8))
                snap("10_global_search_\(language)_\(theme)")
                app.buttons["skiff-search-close"].tap()

                // Settings detail
                app.buttons["skiff-tablet-user-menu"].firstMatch.tap()
                let settingsBtn = app.buttons[zh ? "设置" : "Settings"]
                XCTAssertTrue(settingsBtn.waitForExistence(timeout: 6))
                settingsBtn.tap()
                XCTAssertTrue(app.descendants(matching: .any)["skiff-tablet-settings-form"].firstMatch.waitForExistence(timeout: 8))
                snap("11_settings_detail_\(language)_\(theme)")
                app.buttons["skiff-rail-close"].tap()
            }
            app.terminate()
        }
    }
}

final class ChatDeviceFilesUITests: XCTestCase {
    @MainActor func testOfflineFileRoutingMatrix() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let old = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = old } }
        for (language, theme) in [("en", "light"), ("zh", "dark")] {
            let zh = language == "zh"
            func t(_ chinese: String, _ english: String) -> String { zh ? chinese : english }
            func shot(_ scene: String) {
                let attachment = XCTAttachment(screenshot: phone ? app.screenshot() : XCUIScreen.main.screenshot())
                attachment.name = "files391-\(phone ? "phone" : "tablet")-\(language)-\(theme)-\(scene)"
                attachment.lifetime = .keepAlways
                add(attachment)
            }
            let settings = app.switches[t("接收测试版更新", "Receive beta updates")].firstMatch
            let plus = app.buttons["skiff-composer-attachments"].firstMatch
            let send = app.buttons["skiff-send-message"].firstMatch
            let member = app.buttons["skiff-member-row-preview-member"].firstMatch
            let chips = app.descendants(matching: .any).matching(identifier: "skiff-device-file-chip")
            func openSettings() {
                if phone {
                    app.buttons["skiff-phone-tab-me"].tap()
                    if settings.exists && !settings.isHittable { app.swipeUp() }
                } else {
                    app.buttons["skiff-tablet-user-menu"].firstMatch.tap()
                    app.buttons[t("设置", "Settings")].firstMatch.tap()
                }
                XCTAssertTrue(settings.waitForExistence(timeout: 8))
                if !settings.isHittable { app.swipeUp() }
            }
            func closeSettings() {
                if phone { app.buttons["skiff-phone-tab-bots"].tap() }
                else { app.buttons["skiff-rail-close"].tap() }
            }
            func upload() {
                XCTAssertTrue(plus.waitForExistence(timeout: 8)); plus.tap()
                let choice = app.buttons[t("选取文件", "Choose files")].firstMatch
                XCTAssertTrue(choice.waitForExistence(timeout: 5)); choice.tap()
            }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-upload-fixture", "--preview-" + language,
                                   "--preview-" + theme, "-AppleLanguages", zh ? "(zh-Hans)" : "(en)",
                                   "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            openSettings()
            shot("settings")
            closeSettings()
            XCTAssertTrue(member.waitForExistence(timeout: 8)); member.tap()
            upload()
            let draft = app.descendants(matching: .any)["skiff-chat-attachment-drafts"].firstMatch
            XCTAssertTrue(draft.descendants(matching: .any)["skiff-device-file-chip"].firstMatch.waitForExistence(timeout: 8))
            XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: NSPredicate(format: "enabled == true"), object: send)], timeout: 8), .completed)
            shot("mixed-draft")
            send.tap()
            XCTAssertTrue(draft.waitForNonExistence(timeout: 12))
            XCTAssertTrue(chips.firstMatch.waitForExistence(timeout: 8))
            XCTAssertTrue(chips.firstMatch.label.contains("Brief.txt"))
            XCTAssertTrue(chips.firstMatch.label.contains("Studio Workspace"))
            shot("mixed-history")
            app.terminate()
        }
    }
}

final class ApprovalUITests: XCTestCase {
    @MainActor func testPersonalTaskAndLiveApprovals() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            func capture(_ name: String) {
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = "approval-\(language)-\(theme)-\(name)"
                shot.lifetime = .keepAlways
                add(shot)
            }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-approvals",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", language == "zh" ? "(zh-Hans)" : "(en)"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            showTasks(app)
            let task = app.buttons["skiff-task-personal"].firstMatch
            XCTAssertTrue(task.waitForExistence(timeout: 5))
            capture("tasks")
            app.buttons["skiff-task-menu-personal"].firstMatch.tap()
            app.buttons[language == "zh" ? "查看对话" : "Open chat"].firstMatch.tap()
            let deny = app.buttons["approval-deny-approval-1"].firstMatch
            let allow = app.buttons["approval-allow-approval-2"].firstMatch
            XCTAssertTrue(deny.waitForExistence(timeout: 10))
            XCTAssertTrue(deny.isEnabled)
            capture("pending")
            deny.tap()
            XCTAssertTrue(app.staticTexts[language == "zh" ? "已拒绝" : "Denied"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(deny.isEnabled)
            XCTAssertTrue(allow.isEnabled)
            allow.tap()
            XCTAssertTrue(app.staticTexts[language == "zh" ? "已允许" : "Allowed"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(allow.isEnabled)
            capture("settled")
            app.terminate()
        }
    }
}

final class Stage2TasksWorkspaceUITests: XCTestCase {
    @MainActor func testStage2WorkspaceActionTasksAndDeviceActions() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }

        let devicePrefix = phone ? "iphone" : "ipad"

        func snap(_ name: String) {
            let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            attachment.name = "stage2_" + devicePrefix + "_" + name
            attachment.lifetime = .keepAlways
            add(attachment)
        }

        // Cover Light + Dark in Chinese, plus Dark in English for bilingual verification.
        for (language, theme) in [("zh", "light"), ("zh", "dark"), ("en", "dark")] {
            let zh = language == "zh"
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stage2",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))

            showTasks(app)
            XCTAssertTrue(app.buttons["skiff-task-task-preview-docs"].waitForExistence(timeout: 6))

            app.buttons["skiff-task-filter"].tap()
            app.buttons[zh ? "已完成" : "Done"].tap()
            XCTAssertTrue(app.buttons["skiff-task-task-preview-history"].waitForExistence(timeout: 6))
            snap("02_history_\(language)_\(theme)")
            app.buttons["skiff-task-filter"].tap()
            app.buttons[zh ? "未完成" : "Open"].tap()

            // Mark complete on task-preview-docs (only in light/zh to verify flow, or every pass)
            let docsMenu = app.buttons["skiff-task-menu-task-preview-docs"].firstMatch
            if !docsMenu.isHittable { app.swipeDown() }
            XCTAssertTrue(docsMenu.waitForExistence(timeout: 6))
            docsMenu.tap()
            let completeItem = app.buttons[zh ? "标记完成" : "Mark complete"].firstMatch
            XCTAssertTrue(completeItem.waitForExistence(timeout: 5))
            completeItem.tap()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-operation-toast"].firstMatch.waitForExistence(timeout: 5))

            // Cancel task-preview-release (has active device_run -> confirmation alert + non-stopping toast)
            let releaseMenu = app.buttons["skiff-task-menu-task-preview-release"].firstMatch
            XCTAssertTrue(releaseMenu.waitForExistence(timeout: 6))
            releaseMenu.tap()
            let cancelItem = app.buttons[zh ? "取消任务" : "Cancel task"].firstMatch
            XCTAssertTrue(cancelItem.waitForExistence(timeout: 5))
            cancelItem.tap()
            let confirmCancel = app.alerts.buttons[zh ? "取消任务" : "Cancel task"].firstMatch
            XCTAssertTrue(confirmCancel.waitForExistence(timeout: 5))
            snap("03_task_cancel_alert_\(language)_\(theme)")
            confirmCancel.tap()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-operation-toast"].firstMatch.waitForExistence(timeout: 5))

            // 3. Jump from remaining task (task-preview-config) straight to source session with WorkspaceActionCard
            let configTask = app.buttons["skiff-task-task-preview-config"].firstMatch
            for _ in 0..<4 where !configTask.isHittable { app.swipeDown() }
            XCTAssertTrue(configTask.waitForExistence(timeout: 6))
            configTask.tap()
            app.buttons["task-source-workspace-stage2-update"].firstMatch.tap()

            // Verify WorkspaceActionCard in chat (update_skill with affected_members)
            let updateConfirm = app.buttons["skiff-workspace-action-confirm-workspace-stage2-update"].firstMatch
            XCTAssertTrue(updateConfirm.waitForExistence(timeout: 8))
            XCTAssertFalse(app.buttons["skiff-attention-bookmark"].exists)
            snap("06_workspace_action_card_\(language)_\(theme)")

            // Confirm update_skill -> transitions to terminal Confirmed state
            updateConfirm.tap()
            let confirmedStatus = app.staticTexts["skiff-workspace-action-status-workspace-stage2-update"].firstMatch
            XCTAssertTrue(confirmedStatus.waitForExistence(timeout: 6))
            snap("07_workspace_action_confirmed_\(language)_\(theme)")

            // Open disable_device_agent conflict session -> 409 ACTIVE_WORKERS_EXIST keeps card pending + inline error
            if phone {
                app.navigationBars.buttons.firstMatch.tap()
            }
            let disableSession = app.buttons["skiff-sidebar-session-session-stage2-disable"].firstMatch
            if !disableSession.waitForExistence(timeout: 6) {
                app.swipeUp()
            }
            XCTAssertTrue(disableSession.waitForExistence(timeout: 6))
            disableSession.tap()
            let disableConfirm = app.buttons["skiff-workspace-action-confirm-workspace-stage2-disable"].firstMatch
            XCTAssertTrue(disableConfirm.waitForExistence(timeout: 8))
            disableConfirm.tap()
            let conflictError = app.staticTexts["skiff-workspace-action-error-workspace-stage2-disable"].firstMatch
            XCTAssertTrue(conflictError.waitForExistence(timeout: 6))
            XCTAssertTrue(disableConfirm.exists, "409 ACTIVE_WORKERS_EXIST must keep the confirmation card pending")
            snap("08_workspace_action_409_conflict_\(language)_\(theme)")

            app.terminate()
        }
    }
}

final class TaskReopenUITests: XCTestCase {
    @MainActor func testReopenCompletedAndCanceledFromHistory() throws {
        continueAfterFailure = false
        let app = XCUIApplication()
        defer { app.terminate() }

        func reveal(_ element: XCUIElement, up: Bool = true) {
            for _ in 0..<7 where !element.isHittable {
                if up { app.swipeUp() } else { app.swipeDown() }
            }
            XCTAssertTrue(element.isHittable, "Unreachable: \(element)")
        }
        func snap(_ name: String) {
            let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            attachment.name = "task_reopen_" + name
            attachment.lifetime = .keepAlways
            add(attachment)
        }
        for (language, theme) in [("zh", "light"), ("en", "dark")] {
            let zh = language == "zh"
            let suffix = language + "_" + theme
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-stage2",
                                   "--preview-" + language, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            showTasks(app)
            func filter(_ name: String) {
                app.buttons["skiff-task-filter"].firstMatch.tap()
                app.buttons[name].firstMatch.tap()
            }
            filter(zh ? "已完成" : "Done")
            let doneMenu = app.buttons["skiff-task-menu-task-preview-history"].firstMatch
            reveal(doneMenu)
            doneMenu.tap()
            let reopen = app.buttons[zh ? "重新打开" : "Reopen"].firstMatch
            XCTAssertTrue(reopen.waitForExistence(timeout: 5))
            XCTAssertFalse(app.buttons[zh ? "标记完成" : "Mark complete"].exists)
            snap("01_done_card_menu_" + suffix)
            reopen.tap()
            let toast = app.descendants(matching: .any)["skiff-operation-toast"].firstMatch
            XCTAssertTrue(toast.waitForExistence(timeout: 5))
            let noHistory = app.staticTexts[zh ? "没有符合条件的任务" : "No tasks match this filter"].firstMatch
            reveal(noHistory)
            snap("02_card_history_empty_" + suffix)
            // A reopened card must immediately have the active-task actions,
            // not retain a stale history menu after its move.
            filter(zh ? "未完成" : "Open")
            reveal(doneMenu, up: false)
            XCTAssertTrue(doneMenu.isEnabled)
            doneMenu.tap()
            XCTAssertTrue(app.buttons[zh ? "标记完成" : "Mark complete"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(reopen.exists)
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.1)).tap()

            let reopenedRow = app.buttons["skiff-task-task-preview-history"].firstMatch
            XCTAssertTrue(reopenedRow.waitForExistence(timeout: 6))
            XCTAssertTrue(reopenedRow.label.contains(zh ? "进行中" : "In Progress"))

            let docsMenu = app.buttons["skiff-task-menu-task-preview-docs"].firstMatch
            reveal(docsMenu)
            docsMenu.tap()
            let cancel = app.buttons[zh ? "取消任务" : "Cancel task"].firstMatch
            XCTAssertTrue(cancel.waitForExistence(timeout: 5))
            XCTAssertFalse(reopen.exists, "Active tasks must not offer Reopen")
            cancel.tap()
            app.alerts.buttons[zh ? "取消任务" : "Cancel task"].firstMatch.tap()
            XCTAssertTrue(toast.waitForExistence(timeout: 5))

            filter(zh ? "已取消" : "Canceled")
            reveal(docsMenu)
            docsMenu.tap()
            XCTAssertTrue(reopen.waitForExistence(timeout: 5))
            snap("03_canceled_detail_menu_" + suffix)
            reopen.tap()
            XCTAssertTrue(toast.waitForExistence(timeout: 5))
            reveal(noHistory)
            filter(zh ? "未完成" : "Open")
            let docsRow = app.buttons["skiff-task-task-preview-docs"].firstMatch
            XCTAssertTrue(docsRow.waitForExistence(timeout: 6))
            XCTAssertTrue(docsRow.label.contains(zh ? "进行中" : "In Progress"))
            snap("04_detail_history_empty_" + suffix)
            reveal(docsMenu, up: false)
            XCTAssertTrue(docsMenu.isEnabled)
            docsMenu.tap()
            XCTAssertTrue(app.buttons[zh ? "标记完成" : "Mark complete"].firstMatch.waitForExistence(timeout: 5))
            XCTAssertFalse(reopen.exists)
            snap("05_reopened_active_menu_" + suffix)
            app.terminate()
        }
    }
}

final class DeviceSecretsUITests: XCTestCase {
    @MainActor func testDeviceSecrets() {
        continueAfterFailure = false
        let app = XCUIApplication()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let original = XCUIDevice.shared.orientation
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        defer { app.terminate(); if !phone { XCUIDevice.shared.orientation = original } }
        for (lang, theme) in [("zh", "light"), ("en", "dark"), ("zh", "dark"), ("en", "light")] {
            let zh = lang == "zh"
            func capture(_ page: String) {
                let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
                shot.name = [phone ? "phone" : "pad", lang, theme, page].joined(separator: "-")
                shot.lifetime = .keepAlways
                add(shot)
            }
            app.launchArguments = ["--preview", "--ui-testing-fresh", "--preview-" + lang, "--preview-" + theme,
                                   "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
            app.launch()
            XCTAssertTrue(app.descendants(matching: .any)["skiff-auth-state-signed-in-isolated"].waitForExistence(timeout: 15))
            if phone { app.tabBars.buttons[zh ? "设备" : "Devices"].firstMatch.tap() }
            else { app.buttons["skiff-rail-nodes"].firstMatch.tap() }
            app.buttons["skiff-node-row-preview-mac"].firstMatch.tap()
            let addButton = app.buttons["node-secret-add"]
            let row = app.buttons["node-secret-row"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 5))
            XCTAssertTrue(app.staticTexts["device-secrets-heading"].exists)
            let protection = app.staticTexts[zh ? "可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。" : "Add API keys or tokens. Values are encrypted on this device, injected securely when tasks run, and never stored in the cloud."]
            XCTAssertFalse(protection.exists)
            app.buttons[zh ? "环境变量使用说明" : "About environment variables"].tap()
            XCTAssertTrue(protection.waitForExistence(timeout: 3))
            capture("help")
            app.alerts.buttons.firstMatch.tap()
            capture("list")
            let cancel = app.buttons[zh ? "取消" : "Cancel"].firstMatch
            let secure = app.secureTextFields["node-secret-value"]
            let field = app.textFields["node-secret-name"]
            addButton.tap()
            XCTAssertTrue(secure.waitForExistence(timeout: 5))
            XCTAssertTrue(field.exists)
            XCTAssertFalse(app.buttons[zh ? "保存" : "Save"].firstMatch.isEnabled)
            capture("add")
            if zh && theme == "light" {
                XCUIDevice.shared.press(.home)
                app.activate()
                XCTAssertTrue(secure.waitForExistence(timeout: 5))
                XCTAssertTrue(field.exists)
                capture("resumed")
            }
            cancel.tap()
            XCTAssertTrue(row.waitForExistence(timeout: 5))
            if zh == (theme == "light") {
                row.tap()
                XCTAssertTrue(secure.waitForExistence(timeout: 5))
                XCTAssertFalse(field.exists)
                XCTAssertFalse(app.buttons[zh ? "保存" : "Save"].firstMatch.isEnabled)
                capture("update")
                let remove = app.buttons[zh ? "删除环境变量" : "Delete environment variable"]
                remove.tap()
                let alert = app.alerts.firstMatch
                XCTAssertTrue(alert.waitForExistence(timeout: 5))
                for fragment in ["Studio Workspace", "MY_API_KEY"] {
                    XCTAssertTrue(alert.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", fragment)).firstMatch.exists)
                }
                capture("confirm")
                alert.buttons[zh ? "取消" : "Cancel"].tap()
                XCTAssertTrue(remove.waitForExistence(timeout: 5))
                remove.tap()
                alert.buttons[zh ? "删除" : "Delete"].tap()
                XCTAssertTrue(row.waitForNonExistence(timeout: 5))
                XCTAssertTrue(addButton.waitForExistence(timeout: 5))
                XCTAssertFalse(app.staticTexts[zh ? "暂无环境变量" : "No environment variables yet"].exists)
                let help = app.buttons[zh ? "环境变量使用说明" : "About environment variables"]
                XCTAssertGreaterThanOrEqual(addButton.frame.height, 44)
                XCTAssertGreaterThanOrEqual(help.frame.width, 44)
                XCTAssertEqual(help.frame.midY, addButton.frame.midY, accuracy: 1)
                capture("empty")
                help.tap()
                XCTAssertTrue(protection.waitForExistence(timeout: 3))
                XCTAssertFalse(field.exists)
                app.alerts.buttons.firstMatch.tap()
                addButton.tap()
                XCTAssertTrue(field.waitForExistence(timeout: 5))
                cancel.tap()
                if phone { app.navigationBars.buttons.firstMatch.tap() }
                app.buttons["skiff-node-row-preview-server"].firstMatch.tap()
                let offline = zh ? "设备离线，暂无法查看或修改本机环境变量" : "Device offline. You can’t view or change environment variables on this device right now."
                XCTAssertTrue(app.staticTexts[offline].waitForExistence(timeout: 5))
                XCTAssertFalse(row.exists || addButton.exists)
                capture("offline")
            }
            app.terminate()
        }
    }
}
