package com.skiff.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.dropShadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.shadow.Shadow
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineBreak
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal class CloudWizardLayout(width: Dp, agentCount: Int) {
    val wide = width >= 600.dp
    val columns = if (wide && agentCount >= 4) 2 else 1
    val tileHeight = if (wide) 54.dp else 52.dp
    val gap = if (wide) 10.dp else 8.dp
    val contentWidth = if (!wide) Dp.Infinity else if (columns == 2) 560.dp else 440.dp
    val actionWidth = if (!wide) Dp.Infinity else if (columns == 2) 420.dp else 440.dp
}

internal val LinearPalette.cloudCard get() = if (dark) Color(0xFF111214) else Color.White
internal val LinearPalette.cloudSuccess get() = if (dark) Color(0xFF47BA69) else Color(0xFF25833D)

@Composable
internal fun CloudWizardFrame(
    model: AppModel, step: Int, agentCount: Int, canAdvance: Boolean, saving: Boolean,
    back: () -> Unit, next: () -> Unit, content: @Composable (CloudWizardLayout) -> Unit
) {
    val glow = LinearTokens.accent.copy(alpha = if (linear.dark) 0.11f else 0.075f)
    BoxWithConstraints(Modifier.fillMaxSize().background(linear.canvas)
        .drawBehind {
            val top = Offset(size.width / 2, 0f)
            scale(620f / 300f, 1f, top) {
                drawRect(Brush.radialGradient(listOf(glow, glow.copy(alpha = 0f)), top, 216.dp.toPx()))
            }
        }.safeDrawingPadding().testTag("cloud-onboarding"), contentAlignment = Alignment.Center) {
        val layout = CloudWizardLayout(maxWidth, if (step == 1) agentCount else 0)
        val short = maxHeight < 480.dp
        val top = when { short -> 6; layout.wide -> 12; maxHeight < 740.dp -> 20; else -> 38 }
        val bottom = when { short -> 6; layout.wide -> 12; else -> 20 }
        // A fixed tablet stage keeps the brand and actions still when the grid becomes a form.
        Column(Modifier.heightIn(max = if (layout.wide) 500.dp else maxHeight).fillMaxSize()
            .padding(start = 20.dp, end = 20.dp, top = top.dp, bottom = bottom.dp),
            horizontalAlignment = Alignment.CenterHorizontally) {
            CloudHeader(model, step, layout.wide, short)
            Spacer(Modifier.height(if (short) 10.dp else if (layout.wide) 12.dp else 22.dp))
            key(step) {
                Column(Modifier.weight(1f).fillMaxWidth().testTag("cloud-agent-scroll").verticalScroll(rememberScrollState()),
                    verticalArrangement = if (layout.wide) Arrangement.Center else Arrangement.Top,
                    horizontalAlignment = Alignment.CenterHorizontally) {
                    Column(Modifier.widthIn(max = layout.contentWidth).fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(12.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                        content(layout)
                    }
                }
            }
            Spacer(Modifier.height(if (short) 10.dp else if (layout.wide) 12.dp else 18.dp))
            Row(Modifier.widthIn(max = layout.actionWidth).fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                CloudAction(if (step == 1) model.t("退出登录", "Sign out") else model.t("上一步", "Back"),
                    Modifier.weight(1f).testTag(if (step == 1) "cloud-sign-out" else "cloud-back"),
                    enabled = !saving, click = back)
                CloudAction(if (step == 3) model.t("开始使用", "Get Started") else model.t("下一步", "Next"),
                    Modifier.weight(1.38f).testTag("cloud-next"), enabled = canAdvance && !saving,
                    primary = true, saving = saving, click = next)
            }
        }
    }
}

@Composable
private fun CloudHeader(model: AppModel, step: Int, wide: Boolean, short: Boolean) {
    val shape = RoundedCornerShape(11.dp)
    BrandIcon(Modifier.size(44.dp)
        .dropShadow(shape, Shadow(10.dp, LinearTokens.accent.copy(alpha = if (linear.dark) 0.28f else 0.22f), offset = DpOffset(0.dp, 6.dp)))
        .dropShadow(shape, Shadow(4.dp, Color.Black.copy(alpha = if (linear.dark) 0.5f else 0.08f), offset = DpOffset(0.dp, 2.dp)))
        .border(1.dp, linear.hairline, shape).clip(shape))
    Spacer(Modifier.height(if (short) 6.dp else 16.dp))
    val title = when (step) {
        1 -> model.t("登录你要使用的智能体", "Sign in to the agent you want to use")
        2 -> model.t("选择对话模型", "Choose a chat model")
        else -> model.t("选择执行模型", "Choose an execution model")
    }
    val wrap = if (wide) "" else "\n"
    val subtitle = when (step) {
        1 -> model.t("与派派对话或者云端执行任务时使用", "Used for chatting with Pai and running cloud tasks.")
        2 -> model.t("对话建议选响应快、性价比均衡的模型，${wrap}后续随时可在云电脑页修改。", "Choose a fast, balanced model. Change it anytime in Cloud Computer.")
        else -> model.t("执行工作建议选能力更强的旗舰模型，${wrap}写代码与长链路任务更稳妥。", "Choose a powerful model for coding and multi-step tasks.")
    }
    val centered = TextStyle(lineBreak = LineBreak.Heading, textAlign = TextAlign.Center)
    Text(title, Modifier.semantics { heading() }, color = linear.ink, style = centered, fontWeight = FontWeight.SemiBold,
        fontSize = if (wide) 25.sp else 22.sp, lineHeight = if (wide) 31.sp else 27.sp, letterSpacing = (-0.55).sp)
    Spacer(Modifier.height(if (short) 4.dp else 8.dp))
    Text(subtitle, Modifier.widthIn(max = 440.dp), color = linear.secondary, style = centered, fontSize = 14.sp, lineHeight = 22.sp)
}

@Composable
private fun CloudAction(label: String, modifier: Modifier, enabled: Boolean, primary: Boolean = false,
                        saving: Boolean = false, click: () -> Unit) {
    val active = enabled && primary
    val shape = RoundedCornerShape(10.dp)
    val background = if (active) LinearTokens.accent else if (primary) linear.selected else linear.canvas
    val ink = if (active) Color.White else if (primary || !enabled) linear.secondary else linear.muted
    val shadow = if (active) Modifier.dropShadow(shape,
        Shadow(10.dp, LinearTokens.accent.copy(alpha = 0.25f), offset = DpOffset(0.dp, 4.dp))) else Modifier
    Row(modifier.heightIn(min = 48.dp).then(shadow).clip(shape).background(background)
        .border(1.dp, if (active) Color.White.copy(alpha = 0.08f) else linear.border, shape)
        .clickable(enabled = enabled, role = Role.Button, onClick = click),
        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
        if (saving) CircularProgressIndicator(Modifier.size(14.dp), color = ink, strokeWidth = 2.dp)
        Text(label, fontWeight = FontWeight.SemiBold, fontSize = 14.sp, color = ink, maxLines = 1)
    }
}

@Composable
internal fun CloudAgentTiles(model: AppModel, agents: List<CloudAgent>, layout: CloudWizardLayout, choose: (CloudAgent) -> Unit) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(layout.gap)) {
        // Only order tiles; changing the catalog would affect model recommendations.
        val ordered = agents.sortedBy { cloudMarks.keys.indexOf(it.engine).takeIf { index -> index >= 0 } ?: Int.MAX_VALUE }
        ordered.chunked(layout.columns).forEach { row ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(layout.gap)) {
                row.forEach { agent ->
                    val signed = agent.loggedIn
                    val success = linear.cloudSuccess
                    val border = if (signed) success.copy(alpha = if (linear.dark) 0.30f else 0.28f) else linear.border
                    val background = if (signed) success.copy(alpha = 0.055f).compositeOver(linear.cloudCard) else linear.cloudCard
                    val shape = LinearTokens.lg
                    Row(Modifier.weight(1f).heightIn(min = layout.tileHeight).testTag("cloud-engine-${agent.engine.wire}")
                        .dropShadow(shape, Shadow(3.dp, Color.Black.copy(alpha = 0.055f), offset = DpOffset(0.dp, 1.dp)))
                        .clip(shape).background(background).border(1.dp, border, shape)
                        .semantics { selected = signed }.clickable(role = Role.Button) { choose(agent) }
                        .padding(start = 12.dp, end = 13.dp), horizontalArrangement = Arrangement.spacedBy(11.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        CloudAgentMark(agent.engine)
                        Text(agent.name, Modifier.weight(1f), color = linear.ink, fontWeight = FontWeight.Medium,
                            fontSize = 13.5.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (signed) {
                            val pill = if (linear.dark) success.copy(alpha = 0.11f) else linear.successSurface
                            Row(Modifier.background(pill, LinearTokens.pill).border(1.dp, border, LinearTokens.pill)
                                .padding(start = 7.dp, end = 10.dp, top = 4.dp, bottom = 4.dp),
                                horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                                LineIcon("M20 6L9 17L4 12", 13.dp, success, 2.4f)
                                Text(model.t("已登录", "Signed in"), color = success, fontWeight = FontWeight.SemiBold,
                                    fontSize = 11.5.sp, lineHeight = 15.sp, maxLines = 1)
                            }
                        } else {
                            Row(horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) {
                                Text(model.t("登录", "Sign in"), color = linear.secondary, fontSize = 12.sp,
                                    fontWeight = FontWeight.Medium, maxLines = 1)
                                LineIcon("M9 18L15 12L9 6", 14.dp, linear.secondary, 2f)
                            }
                        }
                    }
                }
                if (row.size < layout.columns) Spacer(Modifier.weight(1f))
            }
        }
    }
}

internal data class CloudMark(val light: Color, val dark: Color, val path: String, val stroke: Float = 1.9f)

internal val cloudMarks = mapOf(
    CloudEngine.Codex to CloudMark(Color(0xFF10A37F), Color(0xFF34D399), "M4 12a8 8 0 1 0 16 0a8 8 0 1 0 -16 0M9.5 9.5L14.5 14.5M14.5 9.5L9.5 14.5", 1.85f),
    CloudEngine.Claude to CloudMark(Color(0xFFD97757), Color(0xFFE89275), "M12 4v16M4 12h16M6.5 6.5l11 11M17.5 6.5l-11 11"),
    CloudEngine.Agy to CloudMark(Color(0xFF5E6AD2), Color(0xFF8B96F6), "M12 4L4.5 19h15L12 4Z"),
    CloudEngine.ZCode to CloudMark(Color(0xFF4F86F7), Color(0xFF7BA6FF), "M6 7h12L6 17h12", 2f),
    CloudEngine.Gemini to CloudMark(Color(0xFF5C7CFA), Color(0xFF8DA6FF), "M12 3c.6 5.2 3.8 8.4 9 9-5.2.6-8.4 3.8-9 9-.6-5.2-3.8-8.4-9-9 5.2-.6 8.4-3.8 9-9Z", 1.85f),
    CloudEngine.Copilot to CloudMark(Color(0xFF6E7681), Color(0xFF9AA2AD), "M8.5 8h7a4.5 4.5 0 0 1 0 9h-7a4.5 4.5 0 0 1 0-9Z", 1.85f),
    CloudEngine.Cursor to CloudMark(Color(0xFF6366F1), Color(0xFF9194F7), "M5.5 4.5L19 10.5l-6.2 2.2-2.3 6.3-5-14.5Z"),
    CloudEngine.Kimi to CloudMark(Color(0xFF0EA5E9), Color(0xFF56C2F5), "M7 5v14M17 5l-7.5 7L17 19")
)

@Composable
private fun CloudAgentMark(engine: CloudEngine) {
    val mark = cloudMarks[engine]
    val tint = (if (linear.dark) mark?.dark else mark?.light) ?: linear.secondary
    val shape = RoundedCornerShape(7.dp)
    Box(Modifier.size(28.dp).background(tint.copy(alpha = 0.11f).compositeOver(linear.panel), shape)
        .border(1.dp, tint.copy(alpha = 0.18f), shape), contentAlignment = Alignment.Center) {
        LineIcon(mark?.path ?: "M4 5L10 11L4 17M12 19H20", 15.dp, tint, mark?.stroke ?: 1.9f, engine)
    }
}

@Composable
internal fun LineIcon(data: String, extent: Dp, color: Color, stroke: Float, engine: CloudEngine? = null) {
    val path = remember(data) { PathParser().parsePathString(data).toPath() }
    Canvas(Modifier.size(extent)) {
        scale(size.width / 24f, pivot = Offset.Zero) {
            drawPath(path, color, style = Stroke(stroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
            if (engine == CloudEngine.Agy) drawCircle(color, 1.5f, Offset(12f, 14f))
            if (engine == CloudEngine.Copilot) {
                drawCircle(color, 1.2f, Offset(9.5f, 12.5f))
                drawCircle(color, 1.2f, Offset(14.5f, 12.5f))
            }
        }
    }
}
