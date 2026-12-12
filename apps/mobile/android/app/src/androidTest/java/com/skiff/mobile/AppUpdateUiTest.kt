package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.awaitCancellation
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

@RunWith(AndroidJUnit4::class)
class AppUpdateUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun launchUpdateAvailableBeforeSignIn() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val client = object : UpdateClient {
            override suspend fun check() = UpdateCheck("1.0.0", true, false,
                UpdateRelease("2.1.0", 8, "New release", "https://example.test/update", emptyList()))
            override suspend fun download(artifact: UpdateArtifact, directory: File, progress: (Int) -> Unit): File =
                error("External update must never download an APK")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            val controller = AppUpdateController(InstalledVersion("1.0", 1), "arm64", client,
                File(compose.activity.cacheDir, "updates"), model.viewModelScope)
            model.updates = controller
            controller.checkOnLaunch()
        }
        compose.onNodeWithTag(AuthUiState.SignedOut.tag).assertExists()
        compose.onNodeWithText("Update available").assertIsDisplayed()
        compose.onNodeWithText("Open update").assertIsDisplayed()
        compose.onNodeWithTag("dismiss-app-update").performClick()
        compose.onNodeWithTag("app-update-dialog").assertDoesNotExist()
    }

    @Test fun settingsChecksProgressCancellationAndMandatoryPrompt() {
        val activity = compose.activity
        val model = ViewModelProvider(activity)[AppModel::class.java]
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val version = InstalledVersion("1.0", 1)
        val apk = UpdateArtifact("a".repeat(32), "apk", "any", 1024, "a".repeat(64), "/unused")
        val release = UpdateRelease("2.1.0", 8, "Improved collaboration and stability.", null, listOf(apk))
        var response = UpdateCheck("1.0.0", false, false, null)
        var checks = 0
        val client = object : UpdateClient {
            override suspend fun check(): UpdateCheck { checks++; return response }
            override suspend fun download(artifact: UpdateArtifact, directory: File, progress: (Int) -> Unit): File {
                progress(42)
                awaitCancellation()
            }
        }
        val controller = AppUpdateController(version, "arm64", client, File(activity.cacheDir, "updates"), model.viewModelScope)
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.updates = controller
            controller.checkOnLaunch()
            controller.checkOnLaunch()
        }
        compose.waitForIdle()
        compose.runOnIdle { assertEquals(1, checks) }
        compose.onNodeWithTag("app-update-dialog").assertDoesNotExist()
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        assertEquals(InstrumentationRegistry.getArguments().getString("viewport") == "tablet", wide)
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.light) }
        if (wide) {
            compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
            compose.onNodeWithTag("tablet-user-Settings").performClick()
        } else compose.onNodeWithTag("nav-Me").performClick()
        val entry = compose.onNodeWithTag("check-app-update")
        entry.performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Version").assertExists()
        captureUxScreenshot("release-update-settings-light-en")
        entry.performClick()
        compose.onNodeWithText("You're up to date").assertIsDisplayed()
        captureUxScreenshot("release-update-current-light-en")
        compose.onNodeWithTag("dismiss-app-update").performClick()

        compose.runOnIdle { response = UpdateCheck("1.0.0", true, false, release) }
        entry.performClick()
        compose.onNodeWithText("Update available").assertIsDisplayed()
        compose.onNodeWithText("2.1.0 (8)").assertIsDisplayed()
        captureUxScreenshot("release-update-available-light-en")
        compose.onNodeWithTag("perform-app-update").performClick()
        compose.onNodeWithText("42%").assertIsDisplayed()
        captureUxScreenshot("release-update-progress-light-en")
        compose.onNodeWithTag("cancel-app-update").performClick()
        compose.onNodeWithTag("dismiss-app-update").performClick()

        for ((language, appearance, suffix) in listOf(
            Triple(Language.zh, Appearance.light, "light-zh"),
            Triple(Language.en, Appearance.dark, "dark-en")
        )) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            entry.performScrollTo().assertIsDisplayed()
            captureUxScreenshot("release-update-settings-$suffix")
            entry.performClick()
            compose.onNodeWithTag("app-update-dialog").assertIsDisplayed()
            captureUxScreenshot("release-update-available-$suffix")
            compose.onNodeWithTag("dismiss-app-update").performClick()
        }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.dark) }
        entry.performScrollTo().assertIsDisplayed()
        captureUxScreenshot("release-update-settings-dark-zh")
        compose.runOnIdle { response = UpdateCheck("1.0.0", true, true, release) }
        entry.performClick()
        compose.onNodeWithText("需要更新").assertIsDisplayed()
        compose.onNodeWithTag("dismiss-app-update").assertDoesNotExist()
        captureUxScreenshot("release-update-required-dark-zh")
        Espresso.pressBack()
        compose.onNodeWithTag("app-update-dialog").assertIsDisplayed()
        compose.runOnIdle { controller.dismiss(); assertTrue(controller.required) }
    }
}
