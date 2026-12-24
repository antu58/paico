package com.paico.mobile

import android.graphics.BitmapFactory
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.draw.scale
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.ColorMatrix
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal enum class AvatarVariant { Transparent, Circle, Message }

private val grayscale = ColorFilter.colorMatrix(ColorMatrix().apply { setToSaturation(0f) })

@Composable
internal fun Avatar(
    model: AppModel, member: Bot?, size: Dp, modifier: Modifier = Modifier,
    variant: AvatarVariant = AvatarVariant.Transparent
) {
    Avatar(model, member?.let(model::memberName) ?: model.t("派派", "Pai"), member?.avatarId.orEmpty(),
        member?.avatar_file_id.orEmpty(), member?.avatar_filename.orEmpty(), size, modifier, variant,
        offline = member != null && model.hosts?.sync?.isOffline(member) == true)
}

/** Static only, including active conversations. Custom photos never start a renderer. */
@Composable
internal fun Avatar(
    model: AppModel, name: String, avatarId: String, fileId: String, filename: String,
    size: Dp, modifier: Modifier = Modifier, variant: AvatarVariant = AvatarVariant.Transparent,
    offline: Boolean = false
) {
    val context = LocalContext.current
    val catalogue = model.softAvatarCatalog
    val photo = remember(avatarId) { jellyPhoto(avatarId)?.let { BitmapFactory.decodeByteArray(it, 0, it.size) } }
    val id = catalogue.normalize(avatarId)
    val large = with(LocalDensity.current) { size.roundToPx() } > 256
    val local = remember(photo, id, large, context.assets) {
        photo ?: catalogue.flatBitmap(context.assets, id, large)
            ?: catalogue.flatBitmap(context.assets, id, false)
    }
    val remote by produceState<ImageBitmap?>(null, id, fileId, filename, local, model.preview) {
        value = if (local == null && catalogue.matchesFlatFile(id, filename)) model.avatarBytes(fileId, filename)?.let { bytes ->
            withContext(Dispatchers.IO) { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() }
        } else null
    }
    val fallback = remember(local, context.assets) {
        (local ?: catalogue.flatBitmap(context.assets, catalogue.defaultId, false))?.asImageBitmap()
    }
    val bitmap = if (local != null) fallback else remote ?: fallback
    val circle = variant != AvatarVariant.Transparent
    Box(
        modifier.size(size).then(if (circle) Modifier.background(linear.paiAvatar, CircleShape) else Modifier),
        contentAlignment = Alignment.Center
    ) {
        if (bitmap != null) {
            val scale = when (variant) {
                AvatarVariant.Transparent -> catalogue.transparentScale(if (photo != null) avatarId else id)
                AvatarVariant.Circle -> 0.86f
                AvatarVariant.Message -> 1f
            }
            Image(bitmap, null, Modifier.fillMaxSize().scale(scale), contentScale = ContentScale.Fit,
                colorFilter = if (offline) grayscale else null)
        } else {
            Text(name.take(1).uppercase().ifBlank { "?" }, fontWeight = FontWeight.SemiBold,
                color = linear.muted, style = MaterialTheme.typography.labelSmall)
        }
    }
}
