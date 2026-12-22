package com.paico.mobile

import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class TransferSettingsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun preloginUpdateGate() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        for ((theme, lang) in listOf(Appearance.light to Language.en, Appearance.dark to Language.zh)) {
            compose.runOnIdle {
                model.changeAppearance(theme)
                model.changeLanguage(lang)
                val link = if (lang == Language.en) "https://play.google.com/store/apps/details?id=${BuildConfig.BASE_APPLICATION_ID}"
                    else "https://example.org/app"
                model.appUpdate = AppUpdate("r12", "1.0.2", 12, false, "Faster startup", false, link)
            }
            val dismiss = compose.onNodeWithText(model.t("忽略", "Dismiss"))
            dismiss.assertIsDisplayed()
            val update = compose.onNodeWithText(model.t("前往更新", "Update"))
            update.assertIsDisplayed()
            captureUxScreenshot("login-update-$lang")
            compose.runOnIdle {
                model.appUpdate = model.appUpdate!!.copy(forced = true)
                model.dismissUpdate()
            }
            dismiss.assertDoesNotExist()
            if (lang == Language.en) update.assertIsDisplayed() else update.assertDoesNotExist()
            compose.onNodeWithTag(AuthUiState.SignedOut.tag).assertDoesNotExist()
            compose.onNodeWithText(model.t("打开官网下载页", "Open download page")).assertIsDisplayed()
            captureUxScreenshot("forced-update-$lang")
        }
    }

    @Test fun updateNotificationsAndBetaPreference() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        for ((theme, lang) in listOf(Appearance.light to Language.en, Appearance.dark to Language.zh)) {
            compose.runOnIdle {
                model.changeAppearance(theme)
                model.changeLanguage(lang)
                model.page = Page.Nodes
                model.appUpdate = AppUpdate("r12", "1.0.2", 12, true, "Faster startup", false, "https://example.org/app")
            }
            compose.onNodeWithTag("notification-bell").performClick()
            compose.onNodeWithText("1.0.2 (12)", substring = true).assertIsDisplayed()
            captureUxScreenshot("app-update-$lang")
            compose.onNodeWithText(model.t("忽略", "Dismiss")).performClick()
            compose.runOnIdle { assertNull(model.appUpdate); model.notificationOpen = false }
            if (wide) {
                compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
                compose.onNodeWithTag("tablet-user-Settings").performClick()
            } else compose.onNodeWithTag("nav-Me").performClick()
            val toggle = compose.onNodeWithContentDescription(model.t("接收测试版更新", "Receive beta updates"))
            toggle.performScrollTo().performClick()
            compose.onNodeWithText(model.t("自动更新", "Automatic updates")).assertDoesNotExist()
            compose.runOnIdle { assertEquals(lang == Language.en, model.betaUpdates) }
            captureUxScreenshot("update-settings-$lang")
            if (wide) androidx.test.espresso.Espresso.pressBack()
        }
    }

    @Test fun regionPreferences() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        compose.runOnIdle { model.changeLanguage(Language.en) }
        if (wide) {
            compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
            compose.onNodeWithTag("tablet-user-Settings").performClick()
        } else compose.onNodeWithTag("nav-Me").performClick()
        for ((theme, lang) in listOf(Appearance.light to Language.en, Appearance.dark to Language.zh)) {
            compose.runOnIdle { model.changeAppearance(theme); model.changeLanguage(lang) }
            val label = if (lang == Language.zh) "时区" else "Time zone"
            compose.onNodeWithText(label).assertDoesNotExist()
            compose.onNodeWithTag("upload-target-picker").performScrollTo().assertIsDisplayed()
            captureUxScreenshot("region-$wide-$lang")
        }
    }

    @Test fun phoneAndTabletNodeCapabilitiesNotificationsAndSettings() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes; model.changeLanguage(Language.en) }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        assertEquals(InstrumentationRegistry.getArguments().getString("viewport") == "tablet", wide)
        for ((theme, appearance) in listOf("dark" to Appearance.dark, "light" to Appearance.light)) {
            compose.runOnIdle { model.changeAppearance(appearance); model.changeLanguage(Language.en) }
            compose.onAllNodesWithText("Mac Studio").onFirst().performClick()
            compose.onNodeWithText("Working directories").assertDoesNotExist()
            compose.onNodeWithText("/Users/demo/Projects/skiff").assertDoesNotExist()
            compose.onNodeWithText("Capabilities").assertDoesNotExist()
            compose.onNodeWithTag("node-more-menu").performClick()
            compose.onNodeWithText("Send file").assertIsDisplayed()
            captureUxScreenshot("p2p-$theme-capabilities")
            androidx.test.espresso.Espresso.pressBack()
            if (!wide) compose.onNodeWithContentDescription("Back").performClick()
            compose.onAllNodesWithText("Linux").onFirst().performClick()
            compose.onNodeWithText("No working directories").assertDoesNotExist()
            if (!wide) compose.onNodeWithContentDescription("Back").performClick()
            if (wide) {
                compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
                compose.onNodeWithTag("tablet-user-Account").assertIsDisplayed()
                compose.onNodeWithTag("tablet-user-Settings").assertIsDisplayed()
                compose.onNodeWithTag("tablet-user-SignOut").assertIsDisplayed()
                compose.onNodeWithText("Language", substring = true).assertDoesNotExist()
                captureUxScreenshot("p2p-$theme-user-menu")
                compose.onNodeWithTag("tablet-user-Settings").performClick()
                compose.onNodeWithTag("tablet-settings-dialog").assertIsDisplayed()
                compose.onNodeWithText("General").assertIsDisplayed()
                compose.onNodeWithText("Language").assertIsDisplayed()
                compose.onNodeWithText("Appearance").assertIsDisplayed()
                compose.onNodeWithText("Version").performScrollTo().assertIsDisplayed()
                captureUxScreenshot("p2p-$theme-settings")
                compose.onNodeWithText("Appearance").performClick()
                compose.onNodeWithText(if (appearance == Appearance.dark) "Light" else "Dark").performClick()
                compose.runOnIdle { assertEquals(if (appearance == Appearance.dark) Appearance.light else Appearance.dark, model.display.appearance) }
                compose.onNodeWithText("Language").performClick()
                compose.onNodeWithText("简体中文").performClick()
                compose.onNodeWithText("通用").assertIsDisplayed()
                compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(appearance) }
                compose.onNodeWithTag("tablet-settings-privacy").performClick()
                compose.onNodeWithText("PaiCo privacy policy").assertIsDisplayed()
                compose.onNodeWithContentDescription("Back to settings").performClick()
                compose.onNodeWithText("General").assertIsDisplayed()
                compose.onNodeWithContentDescription("Close settings").performClick()
                compose.onNodeWithTag("tablet-settings-dialog").assertDoesNotExist()
            } else {
                compose.onNodeWithTag("primary-bottom-nav").assertIsDisplayed()
                compose.onNodeWithTag("nav-Me").performClick()
                compose.onNodeWithText("Extensions").assertIsDisplayed()
                compose.onNodeWithText("Preferences").assertExists()
                compose.onNodeWithText("About").assertExists()
                compose.onNodeWithTag("tablet-user-menu-trigger").assertDoesNotExist()
                captureUxScreenshot("p2p-$theme-phone-me")
                compose.onNodeWithTag("nav-Nodes").performClick()
            }
        }
        compose.runOnIdle {
            model.receiveNotification(WorkspaceEvent("failure-event", "notification.created", "failure",
                json("id" to "failure", "kind" to "transfer.failed", "status" to "pending",
                    "title_en" to "File transfer failed", "message_en" to "Direct connection timed out.", "retry_action" to "")))
        }
        compose.onNodeWithTag("notification-pending-dot", useUnmergedTree = true).assertExists()
        compose.onNodeWithTag("notification-bell").performClick()
        compose.onNodeWithText("File transfer failed").assertIsDisplayed()
        compose.onNodeWithTag("notification-dismiss-failure").assertIsDisplayed()
        compose.onNodeWithTag("notification-retry-failure").assertDoesNotExist()
        captureUxScreenshot("p2p-notification-failure")
    }

    @Test fun legacyTransferNotificationUsesViewerLanguage() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        var dark by mutableStateOf(false)
        val legacy = "Direct connection failed. Check both networks and retry."
        val zh = "点对点连接失败，请检查双方网络后重试。"
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.receiveNotification(WorkspaceEvent("failure-event", "notification.created", "transfer",
                json("id" to "failure", "kind" to "transfer.failed", "status" to "pending",
                    "title" to "发送「report.bin」到 Mac 失败", "title_en" to "Failed to send report.bin to Mac",
                    "message" to legacy, "message_en" to legacy, "updated_at" to "2026-12-15T10:00:00Z")))
            compose.activity.setContent { LinearTheme(dark) { NotificationSheet(model) } }
        }
        for (night in listOf(false, true)) {
            compose.runOnIdle { dark = night }
            compose.onNodeWithText(zh).assertIsDisplayed()
            compose.onNodeWithText(legacy).assertDoesNotExist()
            captureUxScreenshot("transfer-zh-${if (night) "dark" else "light"}")
        }
        compose.runOnIdle { model.changeLanguage(Language.en) }
        compose.onNodeWithText(legacy).assertIsDisplayed()
        compose.onNodeWithText(zh).assertDoesNotExist()
    }

    @Test fun directTransferProgressCancelAndDismissFailureUI() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val row = TransferRecord("fixture", "desktop", "report.bin", 1024L,
            "a".repeat(64), source_node_id = "phone", target_name = "Mac Studio")
        var records by mutableStateOf(listOf(row))
        var issues by mutableStateOf(emptyList<TransferIssue>())
        var dark by mutableStateOf(true)
        val canceled = mutableListOf<String>()
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            compose.activity.setContent {
                LinearTheme(dark) {
                    androidx.compose.material3.Surface(Modifier.fillMaxSize(), color = linear.canvas) {
                        Column(Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing).verticalScroll(rememberScrollState()).padding(16.dp)) {
                            TransferPanel(model, records, issues, "phone",
                                cancel = { id -> canceled.add(id); records = records.filterNot { it.id == id } },
                                dismiss = { node -> issues = issues.withoutIssue(node) })
                        }
                    }
                }
            }
        }
        compose.onNodeWithText("Connecting directly…").assertIsDisplayed()
        captureUxScreenshot("p2p-dark-connecting")
        compose.runOnIdle { records = listOf(row.copy(status = "transferring", bytes_transferred = 512)) }
        compose.onNodeWithText("Transferring 50% (512 B / 1.0 KiB)").assertIsDisplayed()
        captureUxScreenshot("p2p-dark-progress")
        compose.onNodeWithText("Cancel").performClick()
        compose.onNodeWithText("File transfer").assertDoesNotExist()
        assertEquals(listOf("fixture"), canceled)
        compose.runOnIdle {
            dark = false
            issues = listOf(TransferIssue("desktop", row.file_name, TransferProblem.HandshakeTimeout))
        }
        compose.onNodeWithText("Transfer failed · report.bin").assertIsDisplayed()
        compose.onNodeWithText(TransferProblem.HandshakeTimeout.en).assertIsDisplayed()
        captureUxScreenshot("p2p-light-failure")
        compose.onNodeWithContentDescription("Dismiss failure").performClick()
        compose.onNodeWithText("File transfer").assertDoesNotExist()
    }

}
