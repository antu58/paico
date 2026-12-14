@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.interaction.collectIsHoveredAsState
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.LocalTextSelectionColors
import androidx.compose.foundation.text.selection.TextSelectionColors
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties

/** Linear product surfaces aligned 1:1 with Skiff Web (`apps/web/src/styles.css`). */
internal object LinearTokens {
    val accent = Color(0xFF5E6AD2)
    val accentPressed = Color(0xFF5E69D1)
    val accentHover = Color(0xFF7170FF)
    val accentHighlight = Color(0xFF7170FF)
    val success = Color(0xFF27A644)
    val secure = Color(0xFF7A7FAD)
    val terminalCanvas = Color(0xFF0F1011)
    val terminalInk = Color(0xFFF7F8F8)
    val terminalBorder = Color(0xFF23252A)
    val xs = RoundedCornerShape(4.dp)
    val sm = RoundedCornerShape(6.dp)
    val md = RoundedCornerShape(8.dp)
    val lg = RoundedCornerShape(12.dp)
    val floating = RoundedCornerShape(13.dp)
    val xl = RoundedCornerShape(16.dp)
    val xxl = RoundedCornerShape(24.dp)
    val pill = RoundedCornerShape(50)
    val mono = TextStyle(
        fontFamily = FontFamily.Monospace, fontWeight = FontWeight.Normal,
        fontSize = 12.5.sp, lineHeight = 19.sp, letterSpacing = 0.sp
    )
}

internal data class LinearPalette(
    val canvas: Color, val navigation: Color, val panel: Color, val raised: Color,
    val selected: Color, val border: Color, val strongBorder: Color, val tertiaryBorder: Color,
    val ink: Color, val muted: Color, val secondary: Color, val weak: Color,
    val danger: Color, val dangerSurface: Color, val success: Color, val link: Color,
    val warning: Color, val running: Color, val completedRead: Color,
    val runningBookmarkSurface: Color, val runningBookmarkBorder: Color, val runningBookmarkInk: Color,
    val floating: Color = panel,
    val hairline: Color = border,
    val floatingDivider: Color = border,
    val dangerStrong: Color = Color(0xFFB84043),
    val successSurface: Color = raised,
    val warningSurface: Color = raised,
    val warningBorder: Color = border,
    val unreadDot: Color = danger,
    val surfaceHoverSoft: Color,
    val selectionBg: Color,
    val railActiveBg: Color,
    val railActiveFg: Color,
    val composerBg: Color,
    val composerShadow: Color,
    val composerSendBg: Color,
    val composerSendShadow: Color,
    val composerSendDisabledBg: Color,
    val composerSendDisabledFg: Color,
    val composerStopBg: Color = Color(0xFFF2F2F2),
    val composerStopFg: Color = Color(0xFF181818),
    val dark: Boolean = false
) {
    val draftPrefix: Color get() = if (dark) Color(0xFFEA7E83) else unreadDot
    val paiAvatar: Color get() = if (dark) Color(0xFF23252A) else Color(0xFFE2E5EA)
    val paiAvatarSelected: Color get() = if (dark) Color(0xFF2C2E34) else Color(0xFFDCE0E6)
}

internal val LinearDark = LinearPalette(
    canvas = Color(0xFF08090A), navigation = Color(0xFF0F1011), panel = Color(0xFF141517),
    raised = Color(0xFF191A1B), selected = Color(0xFF1F2023), border = Color(0xFF23252A),
    strongBorder = Color(0xFF393C44), tertiaryBorder = Color(0xFF3E3E44),
    ink = Color(0xFFF7F8F8), muted = Color(0xFFD0D6E0), secondary = Color(0xFF8A8F98), weak = Color(0xFF7E838D),
    danger = Color(0xFFEC777C), dangerSurface = Color(0xFF352124), success = Color(0xFF52BF78),
    link = Color(0xFFA4AAFF), warning = Color(0xFFD5AF76), running = Color(0xFFE8A25C), completedRead = Color(0xFF8B8D92),
    runningBookmarkSurface = Color(0xFF221D15), runningBookmarkBorder = Color(0xFF423624), runningBookmarkInk = Color(0xFFE5C693),
    floating = Color(0xFF1B1C1E), hairline = Color(0x14FFFFFF), floatingDivider = Color(0x12FFFFFF),
    dangerStrong = Color(0xFFB84043), successSurface = Color(0xFF17271C),
    warningSurface = Color(0xFF221E18), warningBorder = Color(0xFF3D3325),
    unreadDot = Color(0xFFE06364),
    surfaceHoverSoft = Color(0xFF181A1D), selectionBg = Color(0xFF242630),
    railActiveBg = Color(0xFF22242D), railActiveFg = Color(0xFFA4AAFF),
    composerBg = Color(0xFF111215), composerShadow = Color(0x6B000000),
    composerSendBg = Color(0xFF636FE0), composerSendShadow = Color(0x57636FE0),
    composerSendDisabledBg = Color(0xFF23252A), composerSendDisabledFg = Color(0xFF62666D),
    composerStopBg = Color(0xFF2A2C31), composerStopFg = Color(0xFFF7F8F8),
    dark = true
)

internal val LinearLight = LinearPalette(
    canvas = Color.White, navigation = Color(0xFFF7F8F9), panel = Color(0xFFF7F8F9),
    raised = Color(0xFFF0F1F4), selected = Color(0xFFE9EBEF), border = Color(0xFFE4E6EB),
    strongBorder = Color(0xFFC8CDD6), tertiaryBorder = Color(0xFFBFC3CC),
    ink = Color(0xFF111318), muted = Color(0xFF363B45), secondary = Color(0xFF5E6470), weak = Color(0xFF686E79),
    danger = Color(0xFFD44750), dangerSurface = Color(0xFFFBEDEE), success = Color(0xFF268B49),
    link = Color(0xFF515DC4), warning = Color(0xFF916326), running = Color(0xFFC46B1E), completedRead = Color(0xFF6E7176),
    runningBookmarkSurface = Color(0xFFFAF4E8), runningBookmarkBorder = Color(0xFFE5D5B7), runningBookmarkInk = Color(0xFF6E4D1F),
    floating = Color.White, hairline = Color(0x14111318), floatingDivider = Color(0x0F0F172A),
    dangerStrong = Color(0xFFB84043), successSurface = Color(0xFFEDF7EF),
    warningSurface = Color(0xFFFCF8EE), warningBorder = Color(0xFFE9DCC1),
    unreadDot = Color(0xFFC44249),
    surfaceHoverSoft = Color(0xFFEEF0F3), selectionBg = Color(0xFFDFE3EC),
    railActiveBg = Color(0xFFE2E5EE), railActiveFg = Color(0xFF5E6AD2),
    composerBg = Color.White, composerShadow = Color(0x160F172A),
    composerSendBg = Color(0xFF5E6AD2), composerSendShadow = Color(0x475E6AD2),
    composerSendDisabledBg = Color(0xFFE6E8EC), composerSendDisabledFg = Color(0xFF9AA0AA),
    composerStopBg = Color(0xFFF2F2F2), composerStopFg = Color(0xFF181818),
    dark = false
)

private val LocalLinearPalette = staticCompositionLocalOf { LinearLight }
internal val linear: LinearPalette @Composable get() = LocalLinearPalette.current
internal val linearBorder: BorderStroke @Composable get() = BorderStroke(1.dp, linear.border)
internal val linearFloatingBorder: BorderStroke
    @Composable get() = BorderStroke(1.dp, if (linear.dark) Color(0x17FFFFFF) else Color(0x120F172A))
internal val linearCardElevation: CardElevation
    @Composable get() = CardDefaults.outlinedCardElevation(
        defaultElevation = 0.dp, draggedElevation = 0.dp, disabledElevation = 0.dp
    )

internal object LinearSpacing {
    val xxs = 4.dp
    val xs = 8.dp
    val sm = 12.dp
    val md = 16.dp
    val lg = 24.dp
    val xl = 32.dp
    val xxl = 48.dp
    val section = 96.dp
}

internal val linearButtonPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)

private fun scheme(dark: Boolean, p: LinearPalette): ColorScheme {
    val base = if (dark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = LinearTokens.accent, onPrimary = Color.White,
        primaryContainer = p.selected, onPrimaryContainer = p.ink,
        inversePrimary = LinearTokens.accentHighlight,
        secondary = p.secondary, onSecondary = p.canvas,
        secondaryContainer = p.selected, onSecondaryContainer = p.ink,
        tertiary = p.secondary, onTertiary = p.canvas,
        tertiaryContainer = p.raised, onTertiaryContainer = p.ink,
        background = p.canvas, onBackground = p.ink,
        surface = p.panel, onSurface = p.ink,
        surfaceVariant = p.raised, onSurfaceVariant = p.secondary,
        surfaceTint = Color.Transparent,
        inverseSurface = if (dark) LinearLight.panel else LinearDark.panel,
        inverseOnSurface = if (dark) LinearLight.ink else LinearDark.ink,
        error = p.danger, onError = Color.White,
        errorContainer = p.dangerSurface, onErrorContainer = p.danger,
        outline = p.border, outlineVariant = p.border, scrim = Color(0x80000000),
        surfaceBright = p.selected, surfaceDim = p.canvas,
        surfaceContainerLowest = p.canvas, surfaceContainerLow = p.navigation,
        surfaceContainer = p.panel, surfaceContainerHigh = p.raised, surfaceContainerHighest = p.selected,
        primaryFixed = p.selected, primaryFixedDim = p.raised, onPrimaryFixed = p.ink, onPrimaryFixedVariant = p.muted,
        secondaryFixed = p.selected, secondaryFixedDim = p.raised, onSecondaryFixed = p.ink, onSecondaryFixedVariant = p.muted,
        tertiaryFixed = p.selected, tertiaryFixedDim = p.raised, onTertiaryFixed = p.ink, onTertiaryFixedVariant = p.muted
    )
}

private fun type(size: Float, weight: FontWeight = FontWeight.Normal, line: Float = 1.5f, tracking: Float = 0f) =
    TextStyle(
        fontFamily = FontFamily.SansSerif, fontSize = size.sp, fontWeight = weight,
        lineHeight = (size * line).sp, letterSpacing = tracking.sp
    )

// Compact Linear / Skiff Web type scale: crisp hierarchy without oversized Material defaults.
private val linearTypography = Typography(
    displayLarge = type(56f, FontWeight.SemiBold, 1.08f, -1.8f),
    displayMedium = type(40f, FontWeight.SemiBold, 1.12f, -1.0f),
    displaySmall = type(28f, FontWeight.SemiBold, 1.20f, -0.6f),
    headlineLarge = type(24f, FontWeight.SemiBold, 1.22f, -0.5f),
    headlineMedium = type(20f, FontWeight.SemiBold, 1.28f, -0.4f),
    headlineSmall = type(18f, FontWeight.SemiBold, 1.32f, -0.25f),
    titleLarge = type(17f, FontWeight.SemiBold, 1.32f, -0.25f),
    titleMedium = type(14.5f, FontWeight.Medium, 1.42f, -0.1f),
    titleSmall = type(13f, FontWeight.SemiBold, 1.35f, 0f),
    bodyLarge = type(15f, FontWeight.Normal, 1.55f, -0.05f),
    bodyMedium = type(14f, FontWeight.Normal, 1.52f, 0f),
    bodySmall = type(12.5f, FontWeight.Normal, 1.48f, 0f),
    labelLarge = type(13.5f, FontWeight.Medium, 1.25f, 0f),
    labelMedium = type(12f, FontWeight.Medium, 1.32f, 0.1f),
    labelSmall = type(11.5f, FontWeight.Normal, 1.35f, 0f)
)

private val linearShapes = Shapes(
    extraSmall = LinearTokens.xs, small = LinearTokens.sm,
    medium = LinearTokens.md, large = LinearTokens.lg, extraLarge = LinearTokens.xl
)

@Composable
internal fun LinearTheme(dark: Boolean, content: @Composable () -> Unit) {
    val palette = if (dark) LinearDark else LinearLight
    val colors = remember(dark) { scheme(dark, palette) }
    CompositionLocalProvider(LocalLinearPalette provides palette, LocalTonalElevationEnabled provides false) {
        MaterialTheme(colorScheme = colors, typography = linearTypography, shapes = linearShapes) {
            Surface(Modifier.fillMaxSize(), color = palette.canvas, tonalElevation = 0.dp) {
                ProvideTextStyle(MaterialTheme.typography.bodyMedium, content)
            }
        }
    }
}

@Composable
internal fun LinearPrimaryButton(
    onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    contentPadding: PaddingValues = linearButtonPadding, content: @Composable RowScope.() -> Unit
) {
    val interactions = remember { MutableInteractionSource() }
    val pressed by interactions.collectIsPressedAsState()
    val hovered by interactions.collectIsHoveredAsState()
    val focused by interactions.collectIsFocusedAsState()
    Button(
        onClick, modifier.heightIn(min = 42.dp), enabled, shape = LinearTokens.md,
        colors = ButtonDefaults.buttonColors(
            containerColor = when {
                pressed -> LinearTokens.accentPressed
                hovered -> LinearTokens.accentHover
                else -> LinearTokens.accent
            },
            contentColor = Color.White,
            disabledContainerColor = LinearTokens.accent.copy(alpha = if (linear.dark) 0.26f else 0.14f),
            disabledContentColor = linear.secondary
        ),
        elevation = null,
        border = if (focused) BorderStroke(1.5.dp, LinearTokens.accentHover.copy(alpha = 0.6f)) else null,
        contentPadding = contentPadding, interactionSource = interactions
    ) {
        ProvideTextStyle(MaterialTheme.typography.labelLarge.copy(color = LocalContentColor.current)) { content() }
    }
}

@Composable
internal fun LinearSecondaryButton(
    onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    contentPadding: PaddingValues = linearButtonPadding, content: @Composable RowScope.() -> Unit
) {
    val interactions = remember { MutableInteractionSource() }
    val pressed by interactions.collectIsPressedAsState()
    val hovered by interactions.collectIsHoveredAsState()
    val focused by interactions.collectIsFocusedAsState()
    val container = when {
        pressed || hovered -> linear.surfaceHoverSoft
        linear.dark -> linear.navigation
        else -> linear.canvas
    }
    OutlinedButton(
        onClick, modifier.heightIn(min = 42.dp), enabled, shape = LinearTokens.md,
        colors = ButtonDefaults.outlinedButtonColors(
            containerColor = container, contentColor = linear.ink,
            disabledContainerColor = linear.navigation, disabledContentColor = linear.weak
        ),
        border = if (focused) BorderStroke(1.5.dp, LinearTokens.accentPressed.copy(alpha = 0.6f)) else linearBorder,
        contentPadding = contentPadding, interactionSource = interactions
    ) {
        ProvideTextStyle(MaterialTheme.typography.labelLarge.copy(color = LocalContentColor.current)) { content() }
    }
}

@Composable
internal fun LinearDangerButton(
    onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    contentPadding: PaddingValues = linearButtonPadding, content: @Composable RowScope.() -> Unit
) {
    Button(
        onClick, modifier.heightIn(min = 42.dp), enabled, shape = LinearTokens.md,
        colors = ButtonDefaults.buttonColors(
            containerColor = linear.dangerStrong, contentColor = Color.White,
            disabledContainerColor = linear.raised, disabledContentColor = linear.weak
        ),
        elevation = null, contentPadding = contentPadding
    ) {
        ProvideTextStyle(MaterialTheme.typography.labelLarge.copy(color = LocalContentColor.current)) { content() }
    }
}

@Composable
internal fun LinearTextButton(
    onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    colors: ButtonColors = ButtonDefaults.textButtonColors(contentColor = linear.secondary, disabledContentColor = linear.weak),
    contentPadding: PaddingValues = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
    content: @Composable RowScope.() -> Unit
) {
    TextButton(
        onClick, modifier.heightIn(min = 36.dp), enabled, shape = LinearTokens.md,
        colors = colors, contentPadding = contentPadding
    ) {
        ProvideTextStyle(MaterialTheme.typography.labelLarge.copy(color = LocalContentColor.current)) { content() }
    }
}

/**
 * Clean Skiff Web style hairline input without Material 3 notched floating labels.
 * The optional label sits cleanly above the hairline field inside BasicTextField's
 * decorationBox so Compose accessibility & UI tests targeting label text still resolve
 * directly onto the editable TextField semantics node.
 */
@Composable
internal fun LinearInput(
    value: String, onValueChange: (String) -> Unit, modifier: Modifier = Modifier,
    enabled: Boolean = true, label: @Composable (() -> Unit)? = null, singleLine: Boolean = false,
    minLines: Int = 1, maxLines: Int = if (singleLine) 1 else Int.MAX_VALUE,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    keyboardActions: KeyboardActions = KeyboardActions.Default,
    visualTransformation: VisualTransformation = VisualTransformation.None,
    textStyle: TextStyle = MaterialTheme.typography.bodyMedium,
    isError: Boolean = false,
    containerColor: Color = linear.panel,
    trailingIcon: @Composable (() -> Unit)? = null,
    placeholder: @Composable (() -> Unit)? = null
) {
    val interactions = remember { MutableInteractionSource() }
    val focused by interactions.collectIsFocusedAsState()
    val selection = TextSelectionColors(handleColor = linear.link, backgroundColor = LinearTokens.accent.copy(alpha = 0.30f))
    val borderColor = when {
        isError -> linear.danger
        focused -> linear.strongBorder
        else -> linear.border
    }
    val borderWidth = if (isError) 1.5.dp else 1.dp
    CompositionLocalProvider(LocalTextSelectionColors provides selection) {
        BasicTextField(
            value = value, onValueChange = onValueChange,
            modifier = modifier.semantics(mergeDescendants = true) {},
            enabled = enabled, singleLine = singleLine, minLines = minLines, maxLines = maxLines,
            keyboardOptions = keyboardOptions, keyboardActions = keyboardActions,
            visualTransformation = visualTransformation,
            textStyle = textStyle.copy(color = if (enabled) linear.ink else linear.weak),
            cursorBrush = SolidColor(LinearTokens.accent), interactionSource = interactions,
            decorationBox = { inner ->
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (label != null) {
                        CompositionLocalProvider(LocalContentColor provides if (enabled) linear.ink else linear.secondary) {
                            ProvideTextStyle(MaterialTheme.typography.labelMedium) { label() }
                        }
                    }
                    val verticalPadding = when {
                        !singleLine -> 10.dp
                        trailingIcon != null -> 0.dp
                        else -> 6.dp
                    }
                    Row(
                        Modifier.fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(LinearTokens.md)
                            .background(if (enabled) containerColor else linear.navigation)
                            .border(borderWidth, borderColor, LinearTokens.md)
                            .padding(
                                start = 12.dp,
                                end = if (trailingIcon != null) 4.dp else 12.dp,
                                top = verticalPadding, bottom = verticalPadding
                            ),
                        verticalAlignment = if (singleLine) Alignment.CenterVertically else Alignment.Top
                    ) {
                        Box(Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                            if (value.isEmpty() && placeholder != null) {
                                CompositionLocalProvider(LocalContentColor provides linear.weak) {
                                    ProvideTextStyle(textStyle.copy(color = linear.weak)) { placeholder() }
                                }
                            }
                            inner()
                        }
                        if (trailingIcon != null) {
                            Box(Modifier.padding(start = 4.dp), contentAlignment = Alignment.Center) { trailingIcon() }
                        }
                    }
                }
            }
        )
    }
}

@Composable
internal fun LinearDialog(
    onDismissRequest: () -> Unit, title: @Composable () -> Unit,
    text: @Composable () -> Unit, confirmButton: @Composable () -> Unit, dismissButton: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    securePolicy: androidx.compose.ui.window.SecureFlagPolicy = androidx.compose.ui.window.SecureFlagPolicy.Inherit,
) {
    KeyboardDismissDialog(onDismissRequest = onDismissRequest, properties = DialogProperties(usePlatformDefaultWidth = false, securePolicy = securePolicy)) {
        Surface(
            modifier = modifier.widthIn(max = 460.dp).fillMaxWidth(0.92f),
            shape = LinearTokens.floating, color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 16.dp else 10.dp,
            tonalElevation = 0.dp
        ) {
            Column(Modifier.fillMaxWidth()) {
                Box(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 16.dp)) {
                    CompositionLocalProvider(LocalContentColor provides linear.ink) {
                        ProvideTextStyle(MaterialTheme.typography.titleLarge, title)
                    }
                }
                HorizontalDivider(color = linear.floatingDivider)
                Box(Modifier.weight(1f, fill = false).fillMaxWidth().padding(horizontal = 20.dp, vertical = 16.dp)) {
                    CompositionLocalProvider(LocalContentColor provides linear.muted) {
                        ProvideTextStyle(MaterialTheme.typography.bodyMedium, text)
                    }
                }
                HorizontalDivider(color = linear.floatingDivider)
                FlowRow(
                    Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 12.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    dismissButton(); confirmButton()
                }
            }
        }
    }
}

@Composable
internal fun LinearDropdownMenu(
    expanded: Boolean, onDismissRequest: () -> Unit, modifier: Modifier = Modifier,
    offset: DpOffset = DpOffset(0.dp, 4.dp),
    content: @Composable ColumnScope.() -> Unit
) {
    DropdownMenu(
        expanded = expanded, onDismissRequest = onDismissRequest,
        modifier = modifier.padding(horizontal = 4.dp),
        offset = offset,
        shape = LinearTokens.floating,
        containerColor = linear.floating,
        tonalElevation = 0.dp,
        shadowElevation = if (linear.dark) 12.dp else 8.dp,
        border = linearFloatingBorder,
        content = content
    )
}

@Composable
internal fun LinearDropdownItem(
    text: String, onClick: () -> Unit, modifier: Modifier = Modifier,
    enabled: Boolean = true, selected: Boolean = false, danger: Boolean = false,
    subtitle: String? = null, leadingIcon: @Composable (() -> Unit)? = null
) {
    val contentColor = when {
        !enabled -> linear.weak
        danger -> linear.danger
        else -> linear.ink
    }
    DropdownMenuItem(
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Text(text, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal),
                    color = contentColor, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (!subtitle.isNullOrBlank()) {
                    Text(subtitle, style = MaterialTheme.typography.labelSmall, color = linear.secondary,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        },
        onClick = onClick,
        modifier = modifier.heightIn(min = 48.dp).clip(LinearTokens.md)
            .background(if (selected) linear.selected.copy(alpha = 0.7f) else Color.Transparent),
        enabled = enabled,
        leadingIcon = leadingIcon,
        trailingIcon = if (selected) ({
            val checkTint = linear.link
            Canvas(Modifier.size(14.dp)) {
                val stroke = 1.6.dp.toPx()
                drawLine(checkTint, Offset(size.width * 0.18f, size.height * 0.52f), Offset(size.width * 0.42f, size.height * 0.76f), stroke, StrokeCap.Round)
                drawLine(checkTint, Offset(size.width * 0.42f, size.height * 0.76f), Offset(size.width * 0.84f, size.height * 0.24f), stroke, StrokeCap.Round)
            }
        }) else null,
        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp)
    )
}

@Composable
internal fun LinearStatus(label: String, color: Color = linear.muted, dot: Boolean = false) {
    Surface(color = linear.raised, shape = LinearTokens.sm, border = linearBorder, tonalElevation = 0.dp) {
        Row(
            Modifier.padding(horizontal = 7.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (dot) Box(Modifier.size(6.dp).clip(CircleShape).background(color))
            Text(label, style = MaterialTheme.typography.labelSmall, color = color, maxLines = 1, softWrap = false)
        }
    }
}

internal val navigationBarHeight = 50.dp

@Composable
internal fun LinearTopBar(
    title: @Composable () -> Unit, navigationIcon: @Composable () -> Unit = {},
    windowInsets: WindowInsets = WindowInsets(0, 0, 0, 0),
    containerColor: Color = linear.canvas,
    height: Dp = navigationBarHeight,
    showDivider: Boolean = true,
    actions: @Composable RowScope.() -> Unit = {}
) {
    Column(Modifier.fillMaxWidth().background(containerColor).windowInsetsPadding(windowInsets).testTag("page-top-bar")) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = height).padding(horizontal = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            navigationIcon()
            Box(Modifier.weight(1f).padding(start = 6.dp, end = 4.dp), contentAlignment = Alignment.CenterStart) {
                CompositionLocalProvider(LocalContentColor provides linear.ink) {
                    ProvideTextStyle(MaterialTheme.typography.titleLarge) { title() }
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp), content = actions)
        }
        if (showDivider) HorizontalDivider(color = linear.border)
    }
}

/** Skiff Web style underline tabs replacing chunky Material 3 SegmentedButton / TabRow. */
@Composable
internal fun LinearUnderlineTabs(
    tabs: List<String>, selectedIndex: Int, onSelect: (Int) -> Unit,
    modifier: Modifier = Modifier, enabled: Boolean = true,
    tabTag: ((Int) -> String)? = null,
    horizontalPadding: Dp = 14.dp,
    height: Dp = 44.dp
) {
    val indicatorColor = linear.ink
    Column(modifier.fillMaxWidth()) {
        Row(
            Modifier.fillMaxWidth().height(height).padding(horizontal = horizontalPadding),
            horizontalArrangement = Arrangement.spacedBy(20.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            tabs.forEachIndexed { index, label ->
                val selected = index == selectedIndex
                Box(
                    Modifier.fillMaxHeight()
                        .then(if (tabTag != null) Modifier.testTag(tabTag(index)) else Modifier)
                        .selectable(selected = selected, enabled = enabled, role = Role.Tab, onClick = { onSelect(index) })
                        .drawBehind {
                            if (selected) {
                                val h = 2.dp.toPx()
                                drawRect(indicatorColor, topLeft = Offset(0f, size.height - h), size = androidx.compose.ui.geometry.Size(size.width, h))
                            }
                        }
                        .padding(horizontal = 2.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        label,
                        style = MaterialTheme.typography.bodySmall.copy(
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal
                        ),
                        color = if (selected) linear.ink else linear.secondary,
                        maxLines = 1
                    )
                }
            }
        }
        HorizontalDivider(color = linear.border)
    }
}

/** Crisp 36x20dp toggle matching Skiff Web's `.toggle` instead of bulky Material 3 Switch. */
@Composable
internal fun LinearSwitch(
    checked: Boolean, onCheckedChange: (Boolean) -> Unit,
    modifier: Modifier = Modifier, enabled: Boolean = true
) {
    val trackColor by animateColorAsState(
        targetValue = when {
            checked && enabled -> LinearTokens.accent
            checked -> LinearTokens.accent.copy(alpha = 0.45f)
            else -> linear.strongBorder
        },
        animationSpec = tween(140), label = "switch-track"
    )
    val knobOffset by animateDpAsState(
        targetValue = if (checked) 16.dp else 0.dp,
        animationSpec = tween(140), label = "switch-knob"
    )
    Box(
        modifier = modifier.heightIn(min = 40.dp).widthIn(min = 44.dp)
            .toggleable(value = checked, enabled = enabled, role = Role.Switch, onValueChange = onCheckedChange),
        contentAlignment = Alignment.Center
    ) {
        Box(
            Modifier.size(width = 36.dp, height = 20.dp)
                .clip(CircleShape)
                .background(trackColor)
                .padding(2.dp)
        ) {
            Box(
                Modifier.offset(x = knobOffset)
                    .size(16.dp)
                    .clip(CircleShape)
                    .background(if (enabled) Color.White else Color.White.copy(alpha = 0.65f))
            )
        }
    }
}

/** Keep the search scope borderless and distinguish dropdowns with a hairline. */
@Composable
internal fun LinearFilterPill(
    label: String, selected: Boolean, onClick: () -> Unit,
    modifier: Modifier = Modifier, enabled: Boolean = true,
    trailingChevron: Boolean = false
) {
    Surface(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp),
        shape = LinearTokens.sm,
        color = if (selected) linear.selected else if (trailingChevron) linear.panel else Color.Transparent,
        border = if (trailingChevron) linearBorder else null,
        tonalElevation = 0.dp
    ) {
        Row(
            Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp)
        ) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium.copy(
                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal
                ),
                color = if (!enabled) linear.weak else if (selected) linear.ink else linear.secondary,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = 128.dp)
            )
            if (trailingChevron) {
                LinearChevronDown(color = if (selected) linear.ink else linear.secondary, size = 11.dp)
            }
        }
    }
}

@Composable
internal fun LinearProgressBar(modifier: Modifier = Modifier.fillMaxWidth()) {
    LinearProgressIndicator(
        modifier = modifier.height(2.dp),
        color = LinearTokens.accent,
        trackColor = linear.border
    )
}

@Composable
internal fun LinearModeChip(selected: Boolean, onClick: () -> Unit, label: String) {
    Surface(
        color = if (selected) linear.selected else linear.canvas, shape = LinearTokens.md,
        border = BorderStroke(1.dp, if (selected) linear.strongBorder else linear.border), tonalElevation = 0.dp
    ) {
        Box(
            Modifier.selectable(selected = selected, onClick = onClick, role = Role.Tab)
                .heightIn(min = 40.dp).padding(horizontal = 14.dp, vertical = 6.dp),
            contentAlignment = Alignment.Center
        ) {
            Text(label, style = MaterialTheme.typography.labelLarge, color = if (selected) linear.ink else linear.secondary)
        }
    }
}

@Composable
internal fun LinearChevronDown(color: Color = linear.secondary, size: Dp = 12.dp) {
    Canvas(Modifier.size(size)) {
        val stroke = 1.5.dp.toPx()
        drawLine(color, Offset(size.toPx() * 0.2f, size.toPx() * 0.36f), Offset(size.toPx() * 0.5f, size.toPx() * 0.66f), stroke, StrokeCap.Round)
        drawLine(color, Offset(size.toPx() * 0.5f, size.toPx() * 0.66f), Offset(size.toPx() * 0.8f, size.toPx() * 0.36f), stroke, StrokeCap.Round)
    }
}

@Composable
internal fun LinearChevronRight(color: Color = linear.secondary, size: Dp = 14.dp) {
    Canvas(Modifier.size(size)) {
        val stroke = 1.5.dp.toPx()
        drawLine(color, Offset(size.toPx() * 0.36f, size.toPx() * 0.22f), Offset(size.toPx() * 0.66f, size.toPx() * 0.5f), stroke, StrokeCap.Round)
        drawLine(color, Offset(size.toPx() * 0.66f, size.toPx() * 0.5f), Offset(size.toPx() * 0.36f, size.toPx() * 0.78f), stroke, StrokeCap.Round)
    }
}

@Composable
internal fun LinearIconAction(glyph: String, description: String, onClick: () -> Unit) =
    LinearIconAction(glyph = glyph, description = description, modifier = Modifier, enabled = true, tint = linear.secondary, onClick = onClick)

@Composable
internal fun LinearIconAction(
    glyph: String, description: String,
    modifier: Modifier = Modifier, enabled: Boolean = true, tint: Color = linear.secondary,
    onClick: () -> Unit
) {
    val color = if (enabled) tint else linear.weak
    Box(
        modifier = modifier.size(44.dp).clip(LinearTokens.md)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { contentDescription = description },
        contentAlignment = Alignment.Center
    ) {
        when (glyph) {
            "‹" -> Canvas(Modifier.size(22.dp)) {
                val stroke = 1.6.dp.toPx()
                drawLine(color, Offset(size.width * 0.62f, size.height * 0.20f), Offset(size.width * 0.32f, size.height * 0.50f), stroke, StrokeCap.Round)
                drawLine(color, Offset(size.width * 0.32f, size.height * 0.50f), Offset(size.width * 0.62f, size.height * 0.80f), stroke, StrokeCap.Round)
            }
            "+" -> Canvas(Modifier.size(22.dp)) {
                val stroke = 1.6.dp.toPx()
                drawLine(color, Offset(size.width * 0.2f, size.height / 2), Offset(size.width * 0.8f, size.height / 2), stroke, StrokeCap.Round)
                drawLine(color, Offset(size.width / 2, size.height * 0.2f), Offset(size.width / 2, size.height * 0.8f), stroke, StrokeCap.Round)
            }
            "×" -> Canvas(Modifier.size(20.dp)) {
                val stroke = 1.6.dp.toPx()
                drawLine(color, Offset(size.width * 0.22f, size.height * 0.22f), Offset(size.width * 0.78f, size.height * 0.78f), stroke, StrokeCap.Round)
                drawLine(color, Offset(size.width * 0.78f, size.height * 0.22f), Offset(size.width * 0.22f, size.height * 0.78f), stroke, StrokeCap.Round)
            }
            "⋯", "···" -> Canvas(Modifier.size(18.dp)) {
                val r = 1.4.dp.toPx()
                val cy = size.height / 2
                drawCircle(color, r, Offset(size.width * 0.22f, cy))
                drawCircle(color, r, Offset(size.width * 0.50f, cy))
                drawCircle(color, r, Offset(size.width * 0.78f, cy))
            }
            else -> Text(glyph, style = MaterialTheme.typography.titleMedium, color = color)
        }
    }
}

/** Crisp 15dp globe/language icon for the login screen language button. */
@Composable
internal fun LanguageGlyph(color: Color = linear.secondary, size: Dp = 15.dp) {
    Canvas(Modifier.size(size)) {
        val stroke = 1.4.dp.toPx()
        val r = size.toPx() * 0.42f
        val c = Offset(size.toPx() / 2f, size.toPx() / 2f)
        drawCircle(color, r, c, style = Stroke(stroke))
        drawLine(color, Offset(c.x - r, c.y), Offset(c.x + r, c.y), stroke * 0.85f)
        drawOval(
            color,
            topLeft = Offset(c.x - r * 0.48f, c.y - r),
            size = androidx.compose.ui.geometry.Size(r * 0.96f, r * 2f),
            style = Stroke(stroke * 0.85f)
        )
    }
}
