package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import org.junit.Rule
import org.junit.Test

class StorageBreakdownUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun volumesAndQuota() {
        val gib = 1L shl 30
        val disk = DeviceDisk("one", "Research & Development • Long Volume Name", 2*gib, 8*gib, 6*gib)
        val disks = mutableStateOf(listOf(disk, disk.copy(id = "two", used_bytes = 8*gib - 1, free_bytes = 1)))
        val used = mutableStateOf(1L)
        val online = mutableStateOf(true)
        val english = mutableStateOf(false)
        val pai = mutableStateOf<Long?>(1L)
        compose.setContent {
            val en = english.value
            LinearTheme(en) {
                Column(Modifier.fillMaxSize().background(linear.canvas).systemBarsPadding().padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    DeviceDisks(Node("server", "Work", online.value, emptyList(), owned = true,
                        metrics = NodeMetrics(disks = disks.value)), en, confirmed = true)
                    StorageBreakdown(en, 25*gib, used.value, pai.value, online.value)
                }
            }
        }
        fun bars(n: Int) = compose.onAllNodesWithTag("storage-breakdown").assertCountEquals(n)
        bars(3)
        compose.onNodeWithText("剩余 1 B").assertIsDisplayed()
        compose.onNodeWithText("1 B").assertIsDisplayed()
        captureUxScreenshot("storage-multi")
        compose.runOnIdle {
            disks.value = listOf(disk, disk.copy(id = "two", name = "External", free_bytes = null))
            english.value = true
            used.value = 27*gib
        }
        bars(2)
        compose.onNodeWithText("Over by 2 GiB").assertIsDisplayed()
        compose.onNodeWithText("Unavailable").assertIsDisplayed()
        captureUxScreenshot("storage-partial")
        compose.runOnIdle { disks.value = listOf(disk); pai.value = null }
        bars(1)
        compose.onNodeWithText("External").assertDoesNotExist()
        compose.onAllNodesWithText("—").assertCountEquals(2)
        compose.runOnIdle { online.value = false }
        bars(0)
        compose.onNodeWithText(disk.name).assertDoesNotExist()
        compose.onAllNodesWithText("Unavailable").assertCountEquals(2)
    }
}
