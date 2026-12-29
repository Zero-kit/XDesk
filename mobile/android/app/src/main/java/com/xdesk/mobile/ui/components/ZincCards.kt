package com.xdesk.mobile.ui.components

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun ZincErrorBanner(text: String) {
    Text(text, color = XDeskColors.danger, fontSize = 12.sp,
        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
}

@Composable
internal fun ZincCardSurface(content: @Composable () -> Unit) {
    val colors = XDeskColors
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(10.dp),
        color = colors.surface,
        border = BorderStroke(1.dp, colors.border),
        content = content,
    )
}

@Composable
internal fun ZincCard(content: @Composable ColumnScope.() -> Unit) {
    ZincCardSurface {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            content = content,
        )
    }
}

@Composable
internal fun ZincStatusPill(
    text: String,
    bg: Color,
    border: Color,
    fg: Color,
    mono: Boolean = false,
    rounded: Boolean = false,
) {
    Surface(
        shape = RoundedCornerShape(if (rounded) 999.dp else 4.dp),
        color = bg,
        border = BorderStroke(1.dp, border),
    ) {
        Text(
            text,
            color = fg,
            fontSize = 10.sp,
            fontFamily = if (mono) FontFamily.Monospace else FontFamily.Default,
            fontWeight = FontWeight.Medium,
            modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
        )
    }
}
