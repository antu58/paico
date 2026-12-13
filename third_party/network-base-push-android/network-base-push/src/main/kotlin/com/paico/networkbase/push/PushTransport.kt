package com.paico.networkbase.push

import android.content.Context
import android.content.SharedPreferences
import java.io.OutputStreamWriter
import java.net.HttpURLConnection
import java.net.URL

data class PushHttpResponse(
    val statusCode: Int,
    val body: String
)

interface PushHttpTransport {
    fun request(
        method: String,
        url: String,
        headers: Map<String, String>,
        jsonBody: String?
    ): PushHttpResponse
}

class HttpURLConnectionPushTransport(
    private val connectTimeoutMs: Int = 10_000,
    private val readTimeoutMs: Int = 10_000
) : PushHttpTransport {
    override fun request(
        method: String,
        url: String,
        headers: Map<String, String>,
        jsonBody: String?
    ): PushHttpResponse {
        val conn = (URL(url).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            connectTimeout = connectTimeoutMs
            readTimeout = readTimeoutMs
            doInput = true
            for ((k, v) in headers) {
                setRequestProperty(k, v)
            }
            if (jsonBody != null) {
                doOutput = true
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
            }
        }
        try {
            if (jsonBody != null) {
                OutputStreamWriter(conn.outputStream, Charsets.UTF_8).use { writer ->
                    writer.write(jsonBody)
                }
            }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            return PushHttpResponse(code, body)
        } finally {
            conn.disconnect()
        }
    }
}

data class RegistrationSnapshot(
    val appId: String,
    val deviceId: String,
    val channel: PushChannel,
    val pushToken: String,
    val userScope: String
)

interface PushRegistrationStore {
    fun load(): RegistrationSnapshot?
    fun save(snapshot: RegistrationSnapshot)
    fun clear()
}

class InMemoryPushRegistrationStore : PushRegistrationStore {
    private var snapshot: RegistrationSnapshot? = null
    override fun load(): RegistrationSnapshot? = snapshot
    override fun save(snapshot: RegistrationSnapshot) {
        this.snapshot = snapshot
    }
    override fun clear() {
        snapshot = null
    }
}

class SharedPreferencesPushRegistrationStore(
    context: Context,
    prefsName: String = "network_base_push_sdk"
) : PushRegistrationStore {
    private val prefs: SharedPreferences = context.getSharedPreferences(prefsName, Context.MODE_PRIVATE)

    override fun load(): RegistrationSnapshot? {
        val appId = prefs.getString("app_id", null) ?: return null
        val deviceId = prefs.getString("device_id", null) ?: return null
        val channelName = prefs.getString("channel", null) ?: return null
        val token = prefs.getString("push_token", null) ?: return null
        val userScope = prefs.getString("user_scope", "").orEmpty()
        val channel = PushChannel.entries.firstOrNull { it.wireValue == channelName } ?: return null
        return RegistrationSnapshot(appId, deviceId, channel, token, userScope)
    }

    override fun save(snapshot: RegistrationSnapshot) {
        prefs.edit()
            .putString("app_id", snapshot.appId)
            .putString("device_id", snapshot.deviceId)
            .putString("channel", snapshot.channel.wireValue)
            .putString("push_token", snapshot.pushToken)
            .putString("user_scope", snapshot.userScope)
            .apply()
    }

    override fun clear() {
        prefs.edit().clear().apply()
    }
}
