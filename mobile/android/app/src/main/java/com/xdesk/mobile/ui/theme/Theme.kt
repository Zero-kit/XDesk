package com.xdesk.mobile.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color

internal val BrandBackground = Color(0xFF09090B)

@Immutable
data class XDeskPalette(
    val isDark: Boolean,
    val bg: Color,
    val surface: Color,
    val surfaceSubtle: Color,
    val border: Color,
    val borderStrong: Color,
    val text: Color,
    val muted: Color,
    val primary: Color,
    val onPrimary: Color,
    val online: Color,
    val onlineSurface: Color,
    val onlineBorder: Color,
    val danger: Color,
    val dangerSurface: Color,
    val warning: Color,
    val warningSurface: Color,
)

private val DarkPalette = XDeskPalette(
    isDark = true,
    bg = Color(0xFF09090B),
    surface = Color(0xFF18181B),
    surfaceSubtle = Color(0xFF27272A),
    border = Color(0xFF27272A),
    borderStrong = Color(0xFF3F3F46),
    text = Color(0xFFFAFAFA),
    muted = Color(0xFFA1A1AA),
    primary = Color(0xFFFAFAFA),
    onPrimary = Color(0xFF18181B),
    online = Color(0xFF10B981),
    onlineSurface = Color(0x2610B981),
    onlineBorder = Color(0x4D10B981),
    danger = Color(0xFFF87171),
    dangerSurface = Color(0xFF3B181C),
    warning = Color(0xFFF59E0B),
    warningSurface = Color(0x26F59E0B),
)

private val LightPalette = XDeskPalette(
    isDark = false,
    bg = Color(0xFFFAFAFA),
    surface = Color(0xFFFFFFFF),
    surfaceSubtle = Color(0xFFF4F4F5),
    border = Color(0xFFE4E4E7),
    borderStrong = Color(0xFFD4D4D8),
    text = Color(0xFF18181B),
    muted = Color(0xFF71717A),
    primary = Color(0xFF18181B),
    onPrimary = Color(0xFFFFFFFF),
    online = Color(0xFF047857),
    onlineSurface = Color(0xFFECFDF5),
    onlineBorder = Color(0xFFA7F3D0),
    danger = Color(0xFFDC2626),
    dangerSurface = Color(0xFFFEF2F2),
    warning = Color(0xFFB45309),
    warningSurface = Color(0xFFFFFBEB),
)

// Shared by Compose and native View overlays. Keep the video visible behind
// the controls and match the web HUD's Zinc 900 surface and Zinc 700 border.
internal val HudPalette = DarkPalette.copy(
    bg = DarkPalette.bg.copy(alpha = .94f),
    surface = DarkPalette.surface.copy(alpha = .90f),
    border = DarkPalette.borderStrong,
)

val LocalXDeskPalette = staticCompositionLocalOf { DarkPalette }

val XDeskColors: XDeskPalette
    @Composable get() = LocalXDeskPalette.current

private val XDeskDarkColors = darkColorScheme(
    primary = DarkPalette.primary,
    onPrimary = DarkPalette.onPrimary,
    background = DarkPalette.bg,
    onBackground = DarkPalette.text,
    surface = DarkPalette.surface,
    onSurface = DarkPalette.text,
    surfaceVariant = DarkPalette.surfaceSubtle,
    onSurfaceVariant = DarkPalette.muted,
    outline = DarkPalette.border,
    error = DarkPalette.danger,
)

private val XDeskLightColors = lightColorScheme(
    primary = LightPalette.primary,
    onPrimary = LightPalette.onPrimary,
    background = LightPalette.bg,
    onBackground = LightPalette.text,
    surface = LightPalette.surface,
    onSurface = LightPalette.text,
    surfaceVariant = LightPalette.surfaceSubtle,
    onSurfaceVariant = LightPalette.muted,
    outline = LightPalette.border,
    error = LightPalette.danger,
)

@Composable
internal fun XDeskHudTheme(content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalXDeskPalette provides HudPalette) {
        MaterialTheme(colorScheme = XDeskDarkColors, content = content)
    }
}

@Composable
fun XDeskTheme(
    themeMode: String = "system",
    content: @Composable () -> Unit,
) {
    val useDark = when (themeMode) {
        "light" -> false
        "dark" -> true
        else -> isSystemInDarkTheme()
    }
    val palette = if (useDark) DarkPalette else LightPalette
    CompositionLocalProvider(LocalXDeskPalette provides palette) {
        MaterialTheme(
            colorScheme = if (useDark) XDeskDarkColors else XDeskLightColors,
            content = content,
        )
    }
}
