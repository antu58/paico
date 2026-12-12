package com.hoewo.networkbase.push

import android.content.Context
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private class StubBridge(
    private val supported: Boolean = true,
    private val token: String = "stub-token"
) : VendorSdkBridge {
    var revoked: Boolean = false
    override fun isSupported(context: Context?): Boolean = supported
    override fun fetchToken(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        onToken(token)
    }
    override fun revokeToken(context: Context?) {
        revoked = true
    }
}

private class FakeTransport(
    private val queue: ArrayDeque<PushHttpResponse> = ArrayDeque()
) : PushHttpTransport {
    data class RecordedRequest(val method: String, val url: String, val headers: Map<String, String>, val body: String?)
    val requests = mutableListOf<RecordedRequest>()

    override fun request(
        method: String,
        url: String,
        headers: Map<String, String>,
        jsonBody: String?
    ): PushHttpResponse {
        requests.add(RecordedRequest(method, url, headers, jsonBody))
        return if (queue.isEmpty()) PushHttpResponse(200, "{\"ok\":true}") else queue.removeFirst()
    }
}

class NetworkBasePushClientTest {

    @Test
    fun detectsOfficialVendorsAndSelectsOptimalChannel() {
        assertEquals(PushVendor.XIAOMI, DeviceVendorDetector.detectVendor("Xiaomi", "Redmi"))
        assertEquals(PushVendor.OPPO, DeviceVendorDetector.detectVendor("OnePlus", "OnePlus"))
        assertEquals(PushVendor.VIVO, DeviceVendorDetector.detectVendor("vivo", "iQOO"))
        assertEquals(PushVendor.HONOR, DeviceVendorDetector.detectVendor("HONOR", "HONOR"))
        assertEquals(PushVendor.GOOGLE, DeviceVendorDetector.detectVendor("Samsung", "samsung"))

        val adapters = listOf(
            FcmChannelAdapter(StubBridge(token = "fcm-tok")),
            XiaomiPushAdapter(StubBridge(token = "mi-tok")),
            OppoPushAdapter(StubBridge(token = "oppo-tok")),
            VivoPushAdapter(StubBridge(token = "vivo-tok")),
            HonorPushAdapter(StubBridge(token = "honor-tok"))
        )

        val selectedMi = DeviceVendorDetector.selectAdapter(adapters, { true }, "Xiaomi", "Redmi")
        assertEquals(PushChannel.XIAOMI, selectedMi?.channel)

        val selectedOppo = DeviceVendorDetector.selectAdapter(adapters, { true }, "realme", "realme")
        assertEquals(PushChannel.OPPO, selectedOppo?.channel)

        val selectedOverseas = DeviceVendorDetector.selectAdapter(adapters, { true }, "Xiaomi", "POCO", preferFcmOverseas = true)
        assertEquals(PushChannel.FCM, selectedOverseas?.channel)

        // Falls back to FCM when OEM adapter is unavailable on ROM.
        val unavailableMi = listOf(
            FcmChannelAdapter(StubBridge(supported = true, token = "fcm-tok")),
            XiaomiPushAdapter(StubBridge(supported = false, token = "mi-tok"))
        )
        val fallback = DeviceVendorDetector.selectAdapter(unavailableMi, { it.isAvailable(null) }, "Xiaomi", "Redmi")
        assertEquals(PushChannel.FCM, fallback?.channel)
    }

    @Test
    fun registersDeduplicatesRebindsAndUnregisters() {
        val transport = FakeTransport(
            ArrayDeque(
                listOf(
                    PushHttpResponse(503, "busy"),
                    PushHttpResponse(200, "{\"device\":{}}"),
                    PushHttpResponse(200, "{\"device\":{}}"),
                    PushHttpResponse(200, "{\"unregistered\":1}")
                )
            )
        )
        val store = InMemoryPushRegistrationStore()
        val miBridge = StubBridge(token = "mi-regid-001")
        val client = NetworkBasePushClient(
            config = PushConfig(
                baseUrl = "https://api.network-base.test/push",
                appId = "skiff",
                deviceId = "redmi-k80",
                authTokenProvider = { "access-jwt-1" },
                appVersion = "1.0.0"
            ),
            adapters = listOf(
                FcmChannelAdapter(StubBridge(token = "fcm-tok")),
                XiaomiPushAdapter(miBridge)
            ),
            transport = transport,
            store = store,
            manufacturerProvider = { "Xiaomi" },
            brandProvider = { "Redmi" }
        )

        var firstResult: Result<Boolean>? = null
        client.initializeAndRegister(null, userScope = "user-A") { firstResult = it }
        assertTrue(firstResult!!.getOrThrow())
        // 1 retry after 503 + 1 success = 2 requests.
        assertEquals(2, transport.requests.size)
        assertTrue(transport.requests[1].body!!.contains("\"channel\":\"xiaomi\""))
        assertEquals("Bearer access-jwt-1", transport.requests[1].headers["Authorization"])

        // Same token + same userScope -> deduplicated (no extra request).
        var secondResult: Result<Boolean>? = null
        client.initializeAndRegister(null, userScope = "user-A") { secondResult = it }
        assertFalse(secondResult!!.getOrThrow())
        assertEquals(2, transport.requests.size)

        // Account switch -> uploads rebind.
        var rebindResult: Result<Boolean>? = null
        client.initializeAndRegister(null, userScope = "user-B") { rebindResult = it }
        assertTrue(rebindResult!!.getOrThrow())
        assertEquals(3, transport.requests.size)

        // Logout -> DELETE + vendor revoke + cache cleared.
        client.unregister(null)
        assertEquals(4, transport.requests.size)
        assertEquals("DELETE", transport.requests[3].method)
        assertTrue(miBridge.revoked)
        assertNull(store.load())
    }

    @Test
    fun parsesVendorExtrasAndDispatchesDeepLinkCallback() {
        val client = NetworkBasePushClient(
            config = PushConfig("https://api.test/push", "skiff", "dev-1", { "tok" }),
            adapters = emptyList(),
            transport = FakeTransport()
        )
        var captured: PushMessageIntent? = null
        client.setDeepLinkListener { captured = it }

        val parsed = client.handleNotificationExtras(
            mapOf(
                "title" to "私信通知",
                "content" to "Alice 提到了你",
                "extra.deep_link" to "skiff://chat/room-9",
                "message_id" to "msg_77"
            )
        )
        assertEquals("skiff://chat/room-9", parsed.deepLink)
        assertEquals("私信通知", parsed.title)
        assertEquals("Alice 提到了你", parsed.body)
        assertEquals("skiff://chat/room-9", captured?.deepLink)
    }
}
