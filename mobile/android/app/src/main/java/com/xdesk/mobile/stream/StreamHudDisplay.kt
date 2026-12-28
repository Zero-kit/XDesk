package com.xdesk.mobile.stream

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun DisplayPanelOverlay(onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    val colors = XDeskColors
    val shape = RoundedCornerShape(12.dp)
    Box(Modifier.fillMaxSize()) {
        HudScrim(.60f, onDismiss)
        BoxWithConstraints(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing).padding(12.dp)) {
            Column(
                Modifier.align(Alignment.BottomCenter).widthIn(max = 340.dp).fillMaxWidth()
                    .heightIn(max = maxHeight * .82f).shadow(12.dp, shape, clip = false)
                    .clip(shape).hudPanel(colors.surface, colors.bg).border(1.dp, colors.border, shape)
                    .blockHudTouches().verticalScroll(rememberScrollState()).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                content = content,
            )
        }
    }
}

@Composable
internal fun DisplayModePanel(
    title: String, modes: List<WirelessDisplayMode>, current: WirelessDisplayMode?,
    create: Boolean, onBack: () -> Unit, onMode: (WirelessDisplayMode?) -> Unit,
    onRemove: (() -> Unit)?, busy: Boolean,
) {
    var expanded by remember { mutableStateOf(false) }
    var showUnlisted by remember { mutableStateOf(false) }
    val advertised = modes.distinct()
    val presets = if (create) {
        commonDisplayModes.filter { advertised.isEmpty() || it in advertised }
    } else {
        (listOfNotNull(current?.takeIf { it.width > 0 && it.height > 0 && it.hz > 0 }) +
            commonDisplayModes.filter { it in advertised }).distinct()
    }
    val remaining = advertised.filterNot { it in presets }
    val unlisted = if (create) emptyList() else commonDisplayModes.filter { it !in advertised && it != current }
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            HudText(title, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (current != null) HudText(current.label, color = XDeskColors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
        }
        val closeLabel = msgText(R.string.close)
        ShadcnActionButton(fill = Color.Transparent, onClick = onBack) {
            HudIcon(StreamHudIcons.X, closeLabel, Modifier.size(16.dp), tint = XDeskColors.muted)
        }
    }
    if (create) {
        ShadcnActionButton(active = !busy, modifier = Modifier.fillMaxWidth(), enabled = !busy,
            shape = RoundedCornerShape(8.dp), padding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
            onClick = { onMode(null) }) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                HudText(msgText(R.string.stream_host_defaults), fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                HudText(msgText(R.string.stream_host_defaults_detail), fontSize = 11.sp, color = LocalHudForeground.current.copy(alpha = .60f))
            }
            Spacer(Modifier.width(8.dp))
            HudText(msgText(R.string.stream_quick_create), Modifier.clip(CircleShape)
                .background(LocalHudForeground.current.copy(alpha = .10f)).padding(horizontal = 8.dp, vertical = 3.dp), fontSize = 10.sp)
        }
        if (presets.isNotEmpty()) HudText(msgText(R.string.stream_common_presets), color = XDeskColors.muted, fontSize = 11.sp)
    }
    if (!create && presets.isNotEmpty()) HudText(msgText(R.string.stream_common_presets), color = XDeskColors.muted, fontSize = 11.sp)
    DisplayModeGrid(presets, current, busy, onMode)
    if (remaining.isNotEmpty()) {
        ShadcnActionButton(fill = Color.Transparent, onClick = { expanded = !expanded }) {
            HudText(msgText(R.string.stream_more_modes) + if (expanded) " ▴" else " ▾")
        }
        if (expanded) DisplayModeGrid(remaining, current, busy, onMode)
    }
    if (unlisted.isNotEmpty()) {
        ShadcnActionButton(fill = Color.Transparent, onClick = { showUnlisted = !showUnlisted }) {
            HudText(msgText(R.string.stream_try_unlisted_modes) + if (showUnlisted) " ▴" else " ▾")
        }
        if (showUnlisted) {
            HudText(msgText(R.string.stream_unlisted_modes_hint), color = XDeskColors.muted, fontSize = 11.sp)
            DisplayModeGrid(unlisted, current, busy, onMode)
        }
    }
    if (onRemove != null) {
        HudDivider(1.dp, XDeskColors.border)
        ShadcnActionButton(modifier = Modifier.fillMaxWidth(), height = 38.dp, shape = RoundedCornerShape(10.dp),
            fill = XDeskColors.dangerSurface, foreground = XDeskColors.danger, onClick = onRemove) {
            HudText(msgText(R.string.stream_remove_display))
        }
    }
}

@Composable
private fun DisplayModeGrid(
    modes: List<WirelessDisplayMode>, current: WirelessDisplayMode?, busy: Boolean,
    onMode: (WirelessDisplayMode) -> Unit,
) {
    modes.chunked(2).forEach { pair ->
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            pair.forEach { mode ->
                val selected = mode == current
                ShadcnActionButton(active = selected, modifier = Modifier.weight(1f), enabled = !busy, shape = RoundedCornerShape(10.dp),
                    padding = PaddingValues(horizontal = 10.dp, vertical = 7.dp), onClick = { onMode(mode) }) {
                    if (current != null) {
                        HudText(mode.label, fontSize = 12.sp, fontFamily = FontFamily.Monospace,
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal)
                    } else {
                        Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            HudText("${mode.width}×${mode.height}", fontSize = 12.sp, fontFamily = FontFamily.Monospace)
                            HudText("${mode.hz} Hz", fontSize = 10.sp, color = XDeskColors.muted)
                        }
                    }
                }
            }
            if (pair.size == 1) Spacer(Modifier.weight(1f))
        }
    }
}
