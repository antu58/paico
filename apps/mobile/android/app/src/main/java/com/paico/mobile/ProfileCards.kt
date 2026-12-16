package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive

internal object ProfileStyle {
    val canvas @Composable get() = if (linear.dark) Color(0xFF0D0F13) else Color(0xFFF3F4F7)
    val card @Composable get() = if (linear.dark) Color(0xFF181B22) else Color.White
    val subtle @Composable get() = if (linear.dark) Color(0xFF232731) else Color(0xFFECEDF2)
    val danger @Composable get() = if (linear.dark) Color(0xFFE06C6C) else Color(0xFFC84B4B)
    val verified @Composable get() = if (linear.dark) Color(0xFF4ADE80) else Color(0xFF16A34A)
    val separator @Composable get() = (if (linear.dark) Color.White else Color(0xFF0F172A)).copy(alpha = .065f)
}

@Composable
internal fun ProfileCard(title: String? = null, content: @Composable ColumnScope.() -> Unit) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (title != null) Text(title, Modifier.padding(start = 12.dp), color = linear.secondary, fontSize = 12.sp)
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp)).background(ProfileStyle.card), content = content)
    }
}

@Composable
internal fun ProfileDivider(icon: Boolean = false) {
    HorizontalDivider(Modifier.padding(start = if (icon) 47.dp else 15.dp), color = ProfileStyle.separator)
}

@Composable
internal fun ProfileHero(model: AppModel, open: () -> Unit) {
    val account = model.workspace.account
    LaunchedEffect(account?.user_id) {
        if (account != null) {
            try {
                val person = model.accountRequest("/api/me")
                coroutineContext.ensureActive()
                if (model.workspace.account?.user_id == account.user_id) model.updateProfileIdentity(person)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // The workspace still supplies a contact when identity is offline.
            }
        }
    }
    val email = model.profileContact.ifBlank { account?.email.orEmpty() }
    val name = model.profileNickname.ifBlank { email.substringBefore('@').ifBlank { account?.subject.orEmpty() } }
    ProfileCard {
        Row(Modifier.fillMaxWidth().testTag("me-identity").clickable(onClick = open)
            .padding(horizontal = 15.dp, vertical = 14.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(13.dp)) {
            UserAvatar(model, 52.dp, fallbackInitial = name.firstOrNull()?.uppercase(), tagPrefix = "me-avatar", profileStyle = true)
            ProfileName(name, email, Modifier.weight(1f))
            LinearChevronRight(color = linear.secondary, size = 14.dp)
        }
        val usage = account?.cloud_storage
        if (usage != null && usage.quota_bytes > 0) {
            val used = usage.used_bytes.toFloat() / usage.quota_bytes
            Column(Modifier.padding(horizontal = 15.dp).testTag("storage-breakdown")) {
                HorizontalDivider(color = ProfileStyle.separator)
                Row(Modifier.padding(top = 12.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(model.t("个人云空间", "Personal Cloud Space"), Modifier.weight(1f), color = linear.secondary, fontSize = 12.5.sp)
                    Text(cloudStorageBytes(usage.used_bytes) + " / " + cloudStorageBytes(usage.quota_bytes),
                        style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"), color = linear.secondary)
                }
                Box(Modifier.fillMaxWidth().height(4.dp).clip(LinearTokens.pill).background(ProfileStyle.subtle)) {
                    Spacer(Modifier.fillMaxWidth(used.coerceIn(0f, 1f)).fillMaxHeight().clip(LinearTokens.pill)
                        .background(if (used >= 1f) linear.danger else LinearTokens.accent))
                }
                Spacer(Modifier.height(13.dp))
            }
        }
    }
}

@Composable
internal fun ProfileName(name: String, subtitle: String, modifier: Modifier) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(name, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = linear.ink,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (subtitle.isNotBlank()) Text(subtitle, color = linear.secondary, fontSize = 12.5.sp,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
internal fun <T> ProfileChoice(label: String, value: T, options: List<Pair<T, String>>, select: (T) -> Unit,
                               icon: @Composable () -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    Box {
        ProfileOption(label, options.first { it.first == value }.second, Modifier.clickable { expanded = true }, icon)
        LinearDropdownMenu(expanded, { expanded = false }) {
            options.forEach { (key, name) ->
                LinearDropdownItem(name, { expanded = false; select(key) }, selected = value == key)
            }
        }
    }
}

@Composable
internal fun ProfileOption(label: String, value: String, modifier: Modifier, icon: @Composable () -> Unit) {
    Row(modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 15.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(20.dp), contentAlignment = Alignment.Center) { icon() }
        Text(label, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
        Text(value, Modifier.weight(1f), textAlign = androidx.compose.ui.text.style.TextAlign.End, color = linear.secondary,
            style = MaterialTheme.typography.bodySmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
        LinearChevronDown()
    }
}

@Composable
internal fun TimeZoneGlyph() {
    val tint = linear.secondary
    Canvas(Modifier.size(18.dp)) {
        drawCircle(tint, size.width * .43f, style = Stroke(1.5.dp.toPx()))
        drawLine(tint, center, Offset(center.x, size.height * .22f), strokeWidth = 1.5.dp.toPx())
        drawLine(tint, center, Offset(size.width * .72f, size.height * .63f), strokeWidth = 1.5.dp.toPx())
    }
}

@Composable
internal fun AppearanceGlyph() {
    val tint = linear.secondary
    Canvas(Modifier.size(18.dp)) {
        drawCircle(tint, size.width * .44f, style = Stroke(1.5.dp.toPx()))
        drawArc(tint, 90f, 180f, true, Offset(size.width * .06f, size.height * .06f), size * .88f)
    }
}
