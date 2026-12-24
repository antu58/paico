package com.paico.mobile

import com.google.gson.JsonParser
import org.junit.Assert.*
import org.junit.Test

class StorageBreakdownTest {
    private fun read(disks: String? = null): Node {
        val metrics = json("disk_total_bytes" to 100, "disk_used_bytes" to 30)
        if (disks != null) metrics.add("disks", JsonParser.parseString(disks))
        return Node.from(json("node_id" to "work", "owned" to true, "device_type" to "desktop", "online" to true, "metrics" to metrics))
    }

    private val first = """{"id":"a","name":"Data","total_bytes":200,"used_bytes":199,"free_bytes":1}"""
    private val second = """{"id":"b","name":"Data","total_bytes":300,"used_bytes":1,"free_bytes":299}"""

    @Test fun missingOnlyFallsBackToLegacyDisk() {
        assertEquals(listOf(DeviceDisk("", "硬盘", 30, 100, 70)), read().storageDisks(false))
        for (value in listOf("[]", "null", "{}", "[null]")) assertTrue(read(value).storageDisks(true).isEmpty())
        assertEquals(listOf("Data (1)", "Data (2)"), read("[$first,$first,$second]").storageDisks(true).map { it.name })
        assertEquals(299L, read("[$second]").storageDisks(true).single().free_bytes)
    }

    @Test fun neverShowOtherDevicesOrStaleData() {
        val node = read("[$first]")
        assertTrue(node.copy(device_type = "server").storageDisks(true).single().valid)
        for (hidden in listOf(node.copy(kind = "cloud"), node.copy(owned = false), node.copy(owned = null),
            node.copy(online = false), node.copy(ephemeral = true), node.copy(device_type = "ios"))) {
            assertTrue(hidden.storageDisks(false).isEmpty())
        }
    }

    @Test fun malformedVolumesDoNotHideSiblingsOrInventValues() {
        val broken = listOf("null", "\"1\"", "0.1", "-1", "2", "9223372036854775808")
        for (value in broken) {
            val invalid = first.replace("\"free_bytes\":1", "\"free_bytes\":$value")
            assertEquals(listOf(false, true), read("[$invalid,$second]").storageDisks(false).map { it.valid })
        }
        assertFalse(DeviceDisk("a", "A", 0, 0, 0).valid)
        assertFalse(DeviceDisk("a", "A", 1, Long.MAX_VALUE, Long.MAX_VALUE).valid)
    }

    @Test fun adaptiveBinaryUnits() {
        assertEquals("0 B", storageSize(0))
        assertEquals("1 B", storageSize(1))
        assertEquals("1.5 KiB", storageSize(1536))
        assertEquals("1.23 MiB", storageSize(1290000))
        assertEquals("25 GiB", storageSize(25L shl 30))
        assertEquals("2 TiB", storageSize(2L shl 40))
    }
}
