package com.paico.networkbase.push

import android.content.Context
import android.content.Intent
import java.net.URLEncoder

class PushApiException(val statusCode: Int, message: String) : RuntimeException(message)

/**
 * Main Android push client for Network Base Push Platform.
 * Selects the optimal official OEM channel or FCM automatically, uploads & deduplicates
 * device tokens, handles logout unregistration, and normalizes click DeepLink intents.
 */
class NetworkBasePushClient(
    private val config: PushConfig,
    adapters: List<PushChannelAdapter>,
    private val transport: PushHttpTransport = HttpURLConnectionPushTransport(),
    private val store: PushRegistrationStore = InMemoryPushRegistrationStore(),
    private val manufacturerProvider: () -> String = { android.os.Build.MANUFACTURER.orEmpty() },
    private val brandProvider: () -> String = { android.os.Build.BRAND.orEmpty() }
) {
    private val adaptersByChannel: Map<PushChannel, PushChannelAdapter> = adapters.associateBy { it.channel }
    private var deepLinkListener: ((PushMessageIntent) -> Unit)? = null
    private var activeAdapter: PushChannelAdapter? = null

    fun setDeepLinkListener(listener: ((PushMessageIntent) -> Unit)?) {
        this.deepLinkListener = listener
    }

    fun selectChannelAdapter(context: Context?): PushChannelAdapter? {
        val selected = DeviceVendorDetector.selectAdapter(
            adapters = adaptersByChannel.values,
            isAvailable = { it.isAvailable(context) },
            manufacturer = manufacturerProvider(),
            brand = brandProvider(),
            preferFcmOverseas = config.preferFcmOverseas
        )
        activeAdapter = selected
        return selected
    }

    /**
     * Initializes the vendor-optimal official channel adapter and uploads its token
     * to `/v1/devices/register`.
     */
    fun initializeAndRegister(
        context: Context?,
        userScope: String = "",
        onComplete: (Result<Boolean>) -> Unit = {}
    ) {
        val adapter = selectChannelAdapter(context)
        if (adapter == null) {
            onComplete(Result.failure(IllegalStateException("No available official PushChannelAdapter registered")))
            return
        }
        adapter.register(
            context = context,
            onToken = { token ->
                runCatching {
                    registerToken(
                        channel = adapter.channel,
                        vendor = adapter.vendor,
                        pushToken = token,
                        userScope = userScope
                    )
                }.also(onComplete)
            },
            onError = { err -> onComplete(Result.failure(err)) }
        )
    }

    /**
     * Uploads a push token directly to `/v1/devices/register`, deduplicating identical
     * `(appId, deviceId, channel, pushToken, userScope)` uploads.
     * Returns true if a network upload occurred, false if skipped by deduplication.
     */
    fun registerToken(
        channel: PushChannel,
        vendor: PushVendor,
        pushToken: String,
        userScope: String = "",
        force: Boolean = false
    ): Boolean {
        val trimmed = pushToken.trim()
        require(trimmed.isNotEmpty()) { "pushToken must not be blank" }

        val desired = RegistrationSnapshot(
            appId = config.appId,
            deviceId = config.deviceId,
            channel = channel,
            pushToken = trimmed,
            userScope = userScope
        )
        if (!force && store.load() == desired) {
            return false
        }

        val json = buildString {
            append('{')
            append("\"app_id\":").append(jsonString(config.appId)).append(',')
            append("\"device_id\":").append(jsonString(config.deviceId)).append(',')
            append("\"platform\":\"android\",")
            append("\"vendor\":").append(jsonString(vendor.wireValue)).append(',')
            append("\"channel\":").append(jsonString(channel.wireValue)).append(',')
            append("\"push_token\":").append(jsonString(trimmed)).append(',')
            append("\"sandbox\":false,")
            append("\"app_version\":").append(jsonString(config.appVersion)).append(',')
            append("\"locale\":").append(jsonString(config.locale))
            append('}')
        }

        executeWithRetry("POST", "/v1/devices/register", json)
        store.save(desired)
        return true
    }

    /**
     * Unregisters this device on logout (both locally and via DELETE /v1/devices/{deviceId}).
     */
    fun unregister(context: Context? = null) {
        val encodedDevice = URLEncoder.encode(config.deviceId, "UTF-8")
        val encodedApp = URLEncoder.encode(config.appId, "UTF-8")
        executeWithRetry("DELETE", "/v1/devices/$encodedDevice?app_id=$encodedApp", null)
        activeAdapter?.unregister(context)
        store.clear()
    }

    /**
     * Dispatches a clicked Android notification Intent to the registered DeepLink listener.
     */
    fun handleNotificationIntent(intent: Intent?): PushMessageIntent? {
        val parsed = NotificationHelper.parseIntent(intent) ?: return null
        deepLinkListener?.invoke(parsed)
        return parsed
    }

    fun handleNotificationExtras(extras: Map<String, String>, intentUri: String? = null): PushMessageIntent {
        val parsed = NotificationHelper.parseExtras(extras, intentUri)
        deepLinkListener?.invoke(parsed)
        return parsed
    }

    private fun executeWithRetry(method: String, path: String, body: String?) {
        val url = config.baseUrl.trimEnd('/') + path
        var lastErr: Throwable? = null
        val attempts = maxOf(1, config.maxRetryAttempts)
        for (attempt in 1..attempts) {
            try {
                val headers = mapOf(
                    "Accept" to "application/json",
                    "Authorization" to "Bearer ${config.authTokenProvider()}"
                )
                val response = transport.request(method, url, headers, body)
                if (response.statusCode in 200..299) {
                    return
                }
                val err = PushApiException(response.statusCode, "HTTP ${response.statusCode}: ${response.body}")
                val retryable = response.statusCode == 429 || response.statusCode >= 500
                if (!retryable || attempt == attempts) {
                    throw err
                }
                lastErr = err
            } catch (ex: PushApiException) {
                throw ex
            } catch (ex: Throwable) {
                if (attempt == attempts) throw ex
                lastErr = ex
            }
        }
        throw lastErr ?: IllegalStateException("push request failed")
    }
}

private fun jsonString(value: String): String {
    val sb = StringBuilder(value.length + 2)
    sb.append('"')
    for (ch in value) {
        when (ch) {
            '"' -> sb.append("\\\"")
            '\\' -> sb.append("\\\\")
            '\n' -> sb.append("\\n")
            '\r' -> sb.append("\\r")
            '\t' -> sb.append("\\t")
            else -> sb.append(ch)
        }
    }
    sb.append('"')
    return sb.toString()
}
