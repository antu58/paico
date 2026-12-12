package com.skiff.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import java.net.URI

@Composable
internal fun ResourceEmpty(text: String, modifier: Modifier = Modifier.fillMaxSize()) {
    Box(modifier.fillMaxSize().testTag("resource-empty-skill"), contentAlignment = Alignment.Center) {
        Column(Modifier.testTag("resource-empty-skill-content").padding(horizontal = 8.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            val outline = linear.secondary.copy(alpha = 0.76f)
            val panel = linear.raised
            val detail = linear.tertiaryBorder
            Canvas(Modifier.size(100.dp, 80.dp)) {
                val u = size.width / 100f
                fun p(x: Float, y: Float) = Offset(x*u, y*u)
                fun line(x: Float, y: Float, x2: Float, y2: Float) =
                    drawLine(outline, p(x,y), p(x2,y2), 1.4f*u, StrokeCap.Round)
                fun card(x: Float, y: Float, w: Float, h: Float) {
                    drawRoundRect(panel, p(x,y), Size(w*u,h*u), CornerRadius(7*u))
                    drawRoundRect(detail, p(x,y), Size(w*u,h*u), CornerRadius(7*u), style = Stroke(1.2f*u))
                }
                drawCircle(panel, 32*u, p(50f,39f))
                card(33f,16f,43f,56f); card(24f,10f,43f,56f)
                line(34f,25f,56f,25f); line(34f,34f,55f,34f); line(34f,43f,49f,43f)
                line(34f,52f,53f,52f)
                listOf(p(13f,14f), p(85f,63f), p(89f,16f)).forEach {
                    drawCircle(detail, 2*u, it)
                }
            }
            Text(text, style = MaterialTheme.typography.bodySmall, color = linear.secondary, textAlign = TextAlign.Center)
        }
    }
}

internal fun connectorKindLabel(model: AppModel, kind: String) = when (kind) {
    "wechat" -> model.t("企业微信", "WeCom")
    "webhook" -> "Webhook"
    else -> model.t("飞书", "Feishu")
}

@Composable
internal fun ConnectorGlyph(kind: String) {
    val color = linear.secondary
    Canvas(Modifier.size(24.dp)) {
        val u = size.width / 24f
        fun p(x: Float, y: Float) = Offset(x*u,y*u)
        fun line(x: Float,y: Float,a: Float,b: Float) = drawLine(color,p(x,y),p(a,b),1.5f*u,StrokeCap.Round)
        when (kind) {
            "feishu" -> {
                val path = Path().apply {
                    moveTo(3*u,5*u); lineTo(14*u,11*u); lineTo(21*u,3*u)
                    lineTo(17*u,16*u); lineTo(7*u,21*u); lineTo(10*u,13*u); close()
                }
                drawPath(path, color, style = Stroke(1.5f*u))
            }
            "wechat" -> {
                drawRoundRect(color, p(2f,3f), Size(15*u,12*u), CornerRadius(5*u), style = Stroke(1.5f*u))
                line(6f,15f,5f,18f); line(5f,18f,10f,15f)
                drawRoundRect(color, p(11f,11f), Size(11*u,9*u), CornerRadius(3.5f*u), style = Stroke(1.5f*u))
                line(18f,20f,21f,22f)
            }
            else -> {
                listOf(p(12f,5f),p(5f,18f),p(19f,18f)).forEach { drawCircle(color,3*u,it, style = Stroke(1.5f*u)) }
                line(10f,8f,6f,15f); line(8f,18f,16f,18f); line(17f,15f,14f,8f)
            }
        }
    }
}

internal fun validTargetUrl(value: String): Boolean = runCatching {
    val url = URI(value.trim())
    url.scheme == "https" && !url.host.isNullOrBlank() && url.userInfo == null && url.fragment == null
}.getOrDefault(false)

internal const val defaultConnectorSigningHeader = "X-Skiff-Signature-256"
internal val connectorEvents = listOf("worker.completed", "worker.failed", "schedule.failed", "bot.send")
internal fun connectorEventLabel(model: AppModel, event: String) = when (event) {
    "worker.completed" -> model.t("任务完成", "Task completed")
    "worker.failed" -> model.t("任务失败", "Task failed")
    "schedule.failed" -> model.t("定时任务失败", "Schedule failed")
    "bot.send" -> model.t("允许派派主动外发", "Allow Pai to send")
    else -> model.t("未知事件", "Unknown event")
}

internal fun validSigningHeader(header: String) = header.matches(Regex("[!#$%&'*+.^_`|~0-9A-Za-z-]+")) &&
    header.lowercase() !in setOf("host", "content-type", "content-length", "transfer-encoding", "connection", "trailer",
        "upgrade", "te", "proxy-authorization", "proxy-authenticate")

internal fun connectorTestError(model: AppModel, message: String): String {
    val http = Regex("HTTP (\\d+)").find(message)?.groupValues?.get(1)
    if (http != null) return model.t("测试连接失败：HTTP $http", "Connection test failed: HTTP $http")
    return when (message) {
        "连接器配置不完整", "请先配置连接器", "Configure the connector first" -> model.t("请先配置连接器", "Configure the connector first")
        "Webhook 配置无效", "Webhook 地址无效", "连接器配置无效" -> model.t("连接器配置无效", "Invalid connector configuration")
        "Webhook 目标必须是公网 HTTPS 地址" -> model.t("Webhook 目标必须是公网 HTTPS 地址", "Webhook target must be a public HTTPS URL")
        "Webhook 请求失败或超时", "平台请求失败或超时" -> model.t("请求失败或超时", "Request failed or timed out")
        "平台未授予访问令牌，请检查连接器凭据", "飞书凭据不可用", "企业微信凭据不可用" -> model.t("请检查连接器凭据", "Check connector credentials")
        else -> model.t("测试连接失败", "Connection test failed")
    }
}
