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
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal sealed interface AvatarVariant {
    data object Transparent : AvatarVariant
    data object Circle : AvatarVariant
    data class Header(val look: PaiAppearance?) : AvatarVariant
}

private val grayscale = ColorFilter.colorMatrix(ColorMatrix().apply { setToSaturation(0f) })

@Composable
internal fun Avatar(
    model: AppModel, member: Bot?, size: Dp, modifier: Modifier = Modifier,
    variant: AvatarVariant = AvatarVariant.Transparent
) {
    val offline = member != null && model.hosts?.sync?.isOffline(member) == true
    val avatarId = member?.avatar.orEmpty()
    val fileId = member?.avatar_file_id.orEmpty()
    val filename = member?.avatar_filename.orEmpty()
    val context = LocalContext.current
    val catalogue = model.softAvatarCatalog
    val photo = remember(avatarId, member?.protected) {
        jellyPhoto(avatarId, member?.protected == true)?.let { BitmapFactory.decodeByteArray(it, 0, it.size) }
    }
    val id = member?.let(catalogue::normalize) ?: catalogue.defaultId
    val large = with(LocalDensity.current) { size.roundToPx() } > 256
    val local = remember(photo, id, large, context.assets) {
        photo ?: catalogue.flatBitmap(context.assets, id, large)
            ?: catalogue.flatBitmap(context.assets, id, !large)
            ?: catalogue.thumbnail(context.assets, id)
    }
    val remote by produceState<ImageBitmap?>(null, id, fileId, filename, local, model.preview) {
        value = if (local == null && catalogue.matchesFlatFile(id, filename)) model.avatarBytes(fileId, filename)?.let { bytes ->
            withContext(Dispatchers.IO) { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() }
        } else null
    }
    val fallback = remember(local, context.assets) {
        (local ?: catalogue.firstPai(context.assets))?.asImageBitmap()
    }
    val bitmap = if (local != null) fallback else remote ?: fallback
    val circle = variant == AvatarVariant.Circle
    Box(
        modifier.size(size).then(if (circle) Modifier.background(linear.paiAvatar, CircleShape) else Modifier),
        contentAlignment = Alignment.Center
    ) {
        if (bitmap != null) {
            val framing = when (variant) {
                AvatarVariant.Transparent -> Modifier.scale(catalogue.transparentScale(if (photo != null) avatarId else id))
                AvatarVariant.Circle -> Modifier.scale(.86f)
                is AvatarVariant.Header -> {
                    // Presets (including the fallback for an unreadable photo) are E-camera captures.
                    val frame = remember(variant, photo) { chatPhotoFrame(variant.look.takeIf { photo != null }) }
                    val px = with(LocalDensity.current) { size.toPx() }
                    Modifier.graphicsLayer {
                        scaleX = px * frame.scale / this.size.minDimension.coerceAtLeast(1f)
                        scaleY = scaleX
                        translationX = px * frame.x
                        translationY = px * frame.y
                    }
                }
            }
            Image(bitmap, null, Modifier.fillMaxSize().then(framing), contentScale = ContentScale.Fit,
                colorFilter = if (offline) grayscale else null)
        } else {
            val name = member?.let(model::memberName) ?: model.t("派派", "Pai")
            Text(name.take(1).uppercase().ifBlank { "?" }, fontWeight = FontWeight.SemiBold,
                color = linear.muted, style = MaterialTheme.typography.labelSmall)
        }
    }
}
