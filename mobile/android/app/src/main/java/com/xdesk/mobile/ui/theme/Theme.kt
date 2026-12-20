package com.xdesk.mobile.ui.theme

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

val ZincBg = Color(0xFF09090B)
val ZincSurface = Color(0xFF18181B)
val ZincSurfaceSubtle = Color(0xFF27272A)
val ZincBorder = Color(0xFF3F3F46)
val ZincText = Color(0xFFFAFAFA)
val ZincMuted = Color(0xFFA1A1AA)
val OnlineGreen = Color(0xFF10B981)
val DangerRed = Color(0xFFEF4444)
val WarnAmber = Color(0xFFF59E0B)

private val XDeskDarkColors = darkColorScheme(
    primary = OnlineGreen,
    onPrimary = Color(0xFF052E16),
    background = ZincBg,
    onBackground = ZincText,
    surface = ZincSurface,
    onSurface = ZincText,
    surfaceVariant = ZincSurfaceSubtle,
    onSurfaceVariant = ZincMuted,
    outline = ZincBorder,
    error = DangerRed,
)

@Composable
fun XDeskTheme(content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = XDeskDarkColors,
        content = content,
    )
}
