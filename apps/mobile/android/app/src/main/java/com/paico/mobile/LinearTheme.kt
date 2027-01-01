@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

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
import androidx.compose.ui.graphics.Shape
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
    val workspaceRow = RoundedCornerShape(7.dp)
    val md = RoundedCornerShape(8.dp)
    val lg = RoundedCornerShape(12.dp)
    val floating = RoundedCornerShape(13.dp)
    val xl = RoundedCornerShape(16.dp)
    val xxl = RoundedCornerShape(24.dp)
    val pill = RoundedCornerShape(50)
    val body = type(16f)
    val replyBody = body.copy(lineHeight = 26.sp)
    val buttonLabel = type(14f, FontWeight.Medium).copy(lineHeight = 20.sp)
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
    val warning: Color, val running: Color, val runningInk: Color, val completedRead: Color,
    val runningBookmarkSurface: Color, val runningBookmarkInk: Color,
    val floating: Color = panel,
    val hairline: Color = border,
    val floatingDivider: Color = border,
    val dangerStrong: Color = Color(0xFFB84043),
    val successSurface: Color = raised,
    val warningSurface: Color = raised,
    val unreadDot: Color = success,
    val surfaceHoverSoft: Color,
    val selectionBg: Color,
    val railSelection: Color, val railSelectionInk: Color,
    val chatSelection: Color,
    val railActiveFg: Color,
    val composerBg: Color,
    val composerSendBg: Color,
    val composerSendShadow: Color,
    val composerSendDisabledBg: Color,
    val composerSendDisabledFg: Color,
    val dark: Boolean = false
) {
    val workspaceList: Color get() = if (dark) Color(0xFF101114) else Color(0xFFF8F9FB)
    val inspectorLine: Color get() = if (dark) Color(0xFF202329) else Color(0xFFE8EBEF)
    val workspaceSelection: Color get() = if (dark) Color(0xFF1D2026) else Color(0xFFEEF0F4)
    val composerControlBg: Color get() = if (dark) Color(0xFF1E212A) else Color(0xFFF1F2F6)
    val tabTint: Color get() = if (dark) Color(0xBD181A1F) else Color(0x47FFFFFF)
    val tabSelected: Color get() = if (dark) Color(0xBD262A4A) else Color(0xA1E5EBFF)
    val tabInk: Color get() = if (dark) Color(0xFFC3CCFF) else Color(0xFF3F4CB9)
    val userBubble: Color get() = if (dark) Color(0xFF17181C) else Color(0xFFF2F3F6)
    val draftPrefix: Color get() = if (dark) Color(0xFFEA7E83) else Color(0xFFC44249)
    val paiAvatar: Color get() = composerControlBg
    val paiHeading: Color get() = if (dark) Color(0xFF969DAC) else Color(0xFF5E6575)
    val replyText: Color get() = if (dark) Color(0xFFE6E8EC) else Color(0xFF1F2329)
    val replyMuted: Color get() = if (dark) Color(0xFFC8CFD9) else muted
    val replyMarker: Color get() = if (dark) Color(0xFF666C77) else Color(0xFF8A909E)
    val replyLine: Color get() = if (dark) Color(0xFF1C1E23) else Color(0xFFECEEF2)
    val replyCode: Color get() = if (dark) Color(0xFFB4B9FF) else Color(0xFF3B46A8)
    val replyCodeBg: Color get() = railActiveFg.copy(alpha = if (dark) .13f else .09f)
    val replyWarning: Color get() = if (dark) Color(0xFFE7C996) else Color(0xFF6B4819)
    val replyWarningBg: Color get() = warning.copy(alpha = if (dark) .1f else .07f)
}

internal val LinearDark = LinearPalette(
    canvas = Color(0xFF08090A), navigation = Color(0xFF0F1011), panel = Color(0xFF141517),
    raised = Color(0xFF191A1B), selected = Color(0xFF1F2023), border = Color(0xFF23252A),
    strongBorder = Color(0xFF393C44), tertiaryBorder = Color(0xFF3E3E44),
    ink = Color(0xFFF7F8F8), muted = Color(0xFFD0D6E0), secondary = Color(0xFF8A8F98), weak = Color(0xFF7E838D),
    danger = Color(0xFFEC777C), dangerSurface = Color(0xFF352124), success = Color(0xFF52BF78),
    link = Color(0xFFA4AAFF), warning = Color(0xFFD5AF76), running = Color(0xFFFFBF37),
    runningInk = Color(0xFFE8A25C), completedRead = Color(0xFF8B8D92),
    runningBookmarkSurface = Color(0xFF221D15), runningBookmarkInk = Color(0xFFE5C693),
    floating = Color(0xFF1B1C1E), hairline = Color(0x14FFFFFF), floatingDivider = Color(0x12FFFFFF),
    dangerStrong = Color(0xFFB84043), successSurface = Color(0xFF17271C),
    warningSurface = Color(0xFF221E18),
    surfaceHoverSoft = Color(0xFF181A1D), selectionBg = Color(0xFF242630),
    railSelection = Color(0xFF2A303A), railSelectionInk = Color(0xFFF0F3F8),
    chatSelection = Color(0xFF26292F),
    railActiveFg = Color(0xFFA4AAFF),
    composerBg = Color(0xFF111215),
    composerSendBg = Color(0xFF636FE0), composerSendShadow = Color(0x57636FE0),
    composerSendDisabledBg = Color(0xFF23252A), composerSendDisabledFg = Color(0xFF62666D),
    dark = true
)

internal val LinearLight = LinearPalette(
    canvas = Color.White, navigation = Color(0xFFF7F8F9), panel = Color(0xFFF7F8F9),
    raised = Color(0xFFF0F1F4), selected = Color(0xFFE9EBEF), border = Color(0xFFE4E6EB),
    strongBorder = Color(0xFFC8CDD6), tertiaryBorder = Color(0xFFBFC3CC),
    ink = Color(0xFF111318), muted = Color(0xFF363B45), secondary = Color(0xFF5E6470), weak = Color(0xFF686E79),
    danger = Color(0xFFD44750), dangerSurface = Color(0xFFFBEDEE), success = Color(0xFF268B49),
    link = Color(0xFF515DC4), warning = Color(0xFF916326), running = Color(0xFFFFA000),
    runningInk = Color(0xFFC46B1E), completedRead = Color(0xFF6E7176),
    runningBookmarkSurface = Color(0xFFFAF4E8), runningBookmarkInk = Color(0xFF6E4D1F),
    floating = Color.White, hairline = Color(0x14111318), floatingDivider = Color(0x0F0F172A),
    dangerStrong = Color(0xFFB84043), successSurface = Color(0xFFEDF7EF),
    warningSurface = Color(0xFFFCF8EE),
    surfaceHoverSoft = Color(0xFFEEF0F3), selectionBg = Color(0xFFDFE3EC),
    railSelection = Color(0xFFDFE3E9), railSelectionInk = Color(0xFF252C39),
    chatSelection = Color(0xFFEFF0F2),
    railActiveFg = Color(0xFF5E6AD2),
    composerBg = Color.White,
    composerSendBg = Color(0xFF5E6AD2), composerSendShadow = Color(0x475E6AD2),
    composerSendDisabledBg = Color(0xFFE6E8EC), composerSendDisabledFg = Color(0xFF9AA0AA),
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
        ProvideTextStyle(LinearTokens.buttonLabel.copy(color = LocalContentColor.current)) { content() }
    }
}

internal enum class SecondaryStyle { Subtle, Ghost, Selector }

@Composable
internal fun LinearSecondaryButton(
    onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    contentPadding: PaddingValues = linearButtonPadding, style: SecondaryStyle = SecondaryStyle.Subtle,
    content: @Composable RowScope.() -> Unit
) {
    val interactions = remember { MutableInteractionSource() }
    val pressed by interactions.collectIsPressedAsState()
    val hovered by interactions.collectIsHoveredAsState()
    val focused by interactions.collectIsFocusedAsState()
    val container = when {
        pressed || hovered -> linear.selectionBg
        style == SecondaryStyle.Ghost -> Color.Transparent
        style == SecondaryStyle.Selector -> linear.canvas
        else -> linear.selected
    }
    val outline = when {
        style == SecondaryStyle.Selector -> BorderStroke(1.dp, if (focused) linear.strongBorder else linear.border)
        focused -> BorderStroke(1.5.dp, LinearTokens.accentPressed.copy(alpha = 0.6f))
        else -> null
    }
    Button(
        onClick, modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp), enabled, shape = LinearTokens.md,
        colors = ButtonDefaults.buttonColors(
            containerColor = container, contentColor = linear.ink,
            disabledContainerColor = if (style == SecondaryStyle.Ghost) Color.Transparent else linear.raised,
            disabledContentColor = linear.weak
        ),
        elevation = null, border = outline,
        contentPadding = contentPadding, interactionSource = interactions
    ) {
        ProvideTextStyle(LinearTokens.buttonLabel.copy(color = LocalContentColor.current)) { content() }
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
        ProvideTextStyle(LinearTokens.buttonLabel.copy(color = LocalContentColor.current)) { content() }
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
        ProvideTextStyle(LinearTokens.buttonLabel.copy(color = LocalContentColor.current)) { content() }
    }
}

// Keep the label in decorationBox so accessibility resolves it to the editable field.
@Composable
internal fun LinearInput(
    value: String, onValueChange: (String) -> Unit, modifier: Modifier = Modifier,
    enabled: Boolean = true, label: @Composable (() -> Unit)? = null, singleLine: Boolean = false,
    minLines: Int = 1, maxLines: Int = if (singleLine) 1 else Int.MAX_VALUE,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    keyboardActions: KeyboardActions = KeyboardActions.Default,
    visualTransformation: VisualTransformation = VisualTransformation.None,
    textStyle: TextStyle = LinearTokens.body,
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
                            ProvideTextStyle(LinearTokens.buttonLabel) { label() }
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

internal val LocalDialogPane = staticCompositionLocalOf<PaddingValues?> { null }

@Composable
internal fun LinearDialog(
    onDismissRequest: () -> Unit, title: @Composable () -> Unit,
    text: @Composable () -> Unit, confirmButton: @Composable () -> Unit, dismissButton: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    securePolicy: androidx.compose.ui.window.SecureFlagPolicy = androidx.compose.ui.window.SecureFlagPolicy.Inherit,
    properties: DialogProperties = DialogProperties(securePolicy = securePolicy, usePlatformDefaultWidth = LocalDialogPane.current == null),
) {
    AlertDialog(
        onDismissRequest = onDismissRequest,
        modifier = modifier.padding(LocalDialogPane.current ?: PaddingValues()).dismissKeyboardOnBlankTap(),
        properties = properties,
        containerColor = linear.floating,
        titleContentColor = linear.ink,
        textContentColor = linear.muted,
        title = { ToastDialogHost(); title() },
        text = text,
        confirmButton = confirmButton,
        dismissButton = dismissButton
    )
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
    Surface(color = if (dot) Color.Transparent else linear.selected, shape = LinearTokens.sm, tonalElevation = 0.dp) {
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

// The shell already consumes the status bar. Use the same Material height for the overlay window.
internal val navigationBarHeight = TopAppBarDefaults.TopAppBarExpandedHeight

@Composable
internal fun LinearSheetTopBar(model: AppModel, title: String, tag: String, enabled: Boolean = true, close: () -> Unit) {
    LinearTopBar(
        title = { Text(title) },
        tag = tag,
        containerColor = linear.floating,
        navigationIcon = { LinearIconAction("×", model.t("关闭", "Close"), enabled = enabled, onClick = close) }
    )
}

@Composable
internal fun LinearTopBar(
    title: @Composable () -> Unit, navigationIcon: @Composable () -> Unit = {},
    windowInsets: WindowInsets = WindowInsets(0, 0, 0, 0),
    containerColor: Color = linear.canvas,
    tag: String = "page-top-bar", expandedHeight: Dp = navigationBarHeight,
    actions: @Composable RowScope.() -> Unit = {}
) {
    TopAppBar(
        modifier = Modifier.testTag(tag),
        expandedHeight = expandedHeight,
        title = title,
        navigationIcon = navigationIcon,
        actions = actions,
        windowInsets = windowInsets,
        colors = TopAppBarDefaults.topAppBarColors(
            containerColor = containerColor,
            scrolledContainerColor = containerColor,
            titleContentColor = linear.ink,
            navigationIconContentColor = linear.secondary,
            actionIconContentColor = linear.secondary
        )
    )
}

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

@Composable
internal fun LinearProgressBar(modifier: Modifier = Modifier.fillMaxWidth()) {
    LinearProgressIndicator(
        modifier = modifier.height(2.dp),
        color = LinearTokens.accent,
        trackColor = linear.border
    )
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
    shape: Shape = IconButtonDefaults.standardShape,
    onClick: () -> Unit
) {
    val color = if (enabled) tint else linear.weak
    IconButton(
        onClick = onClick, enabled = enabled, shape = shape,
        modifier = modifier.size(48.dp).semantics { contentDescription = description }
    ) {
        when (glyph) {
            "‹" -> Icon(androidx.compose.ui.res.painterResource(R.drawable.ic_arrow_back), null, tint = color)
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
