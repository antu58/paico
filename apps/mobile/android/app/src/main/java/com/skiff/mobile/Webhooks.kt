package com.skiff.mobile

import com.google.gson.JsonObject
import com.google.gson.annotations.SerializedName

enum class WebhookAdapter(val wire: String, val label: String) {
    @SerializedName("standard") Standard("standard", "Standard"),
    @SerializedName("github") GitHub("github", "GitHub"),
    @SerializedName("gitlab") GitLab("gitlab", "GitLab"),
    @SerializedName("sentry") Sentry("sentry", "Sentry"),
    @SerializedName("linear") Linear("linear", "Linear"),
    @SerializedName("pagerduty") PagerDuty("pagerduty", "PagerDuty"),
    @SerializedName("stripe") Stripe("stripe", "Stripe")
}

data class BotWebhookDelivery(
    val id: String, val event_key: String = "", val session_id: String? = null,
    val status: String = "", val signature_valid: Boolean = false, val is_sample: Boolean = false,
    val payload_preview: String = "", val error_message: String = "", val callback_status: String = "",
    val created_at: String = "", val completed_at: String? = null
) {
    companion object {
        fun from(row: JsonObject) = BotWebhookDelivery(
            row.str("id"), row.str("event_key"), row.optionalString("session_id"), row.str("status"),
            row.str("signature_valid") == "true", row.str("is_sample") == "true", row.str("payload_preview"),
            row.str("error_message"), row.str("callback_status"), row.str("created_at"), row.optionalString("completed_at"))
    }
}

private fun JsonObject.optionalString(key: String) = str(key).ifBlank { null }

internal fun validWebhookSecret(secret: String): Boolean = secret.isEmpty() ||
    (secret.codePointCount(0, secret.length) in 8..512 && secret.trim() == secret && secret.none { it.isISOControl() })

internal fun webhookStatusText(status: String, english: Boolean): String = when (status) {
    "accepted" -> if (english) "Accepted" else "已接收"
    "running" -> if (english) "Running" else "处理中"
    "succeeded", "completed" -> if (english) "Completed" else "已完成"
    "failed" -> if (english) "Failed" else "失败"
    "rejected_signature" -> if (english) "Invalid signature" else "验签失败"
    "rate_limited" -> if (english) "Rate limited" else "已限流"
    "deduplicated" -> if (english) "Duplicate" else "重复调用"
    "disabled" -> if (english) "Disabled" else "已停用"
    else -> if (english) "Unknown" else "未知"
}
