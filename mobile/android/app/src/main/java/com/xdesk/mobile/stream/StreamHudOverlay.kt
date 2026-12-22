package com.xdesk.mobile.stream

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.spring
import androidx.compose.animation.slideInHorizontally
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.systemGestureExclusion
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.AbsoluteRoundedCornerShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.VolumeOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.CallEnd
import androidx.compose.material.icons.filled.ChevronRight
import androidx.compose.material.icons.filled.ContentPasteGo
import androidx.compose.material.icons.filled.Gamepad
import androidx.compose.material.icons.filled.Insights
import androidx.compose.material.icons.filled.ScreenRotation
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material.icons.filled.ZoomOut
import androidx.compose.material.icons.filled.Keyboard
import androidx.compose.material.icons.filled.Mouse
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import android.content.res.Configuration
import com.xdesk.mobile.R
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay
import kotlin.math.roundToInt

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun StreamHudOverlay(
    deviceName: String,
    deviceOs: String,
    statusText: String,
    statsText: String,
    hudStatsText: String,
    prefs: StreamPrefs,
    canReconnect: Boolean,
    onReconnect: () -> Unit,
    displayBusy: Boolean,
    streamQuality: String,
    onQuality: (String) -> Unit,
    onFabPosition: (Boolean, Float) -> Unit,
    onMousePosition: (Float, Float) -> Unit,
    onDisplayCommand: (String, Long, WirelessDisplayMode?) -> Unit,
    showMetrics: Boolean,
    toolbarVisible: Boolean,
    touchMode: String,
    zoomScale: Float,
    audioOn: Boolean,
    isPortrait: Boolean,
    cursorSizePercent: Int,
    keyLayoutName: String,
    virtualMouseOpen: Boolean,
    keyboardDialogOpen: Boolean,
    latchedMods: Set<Int>,
    onToggleTouchMode: () -> Unit,
    onResetZoom: () -> Unit,
    onToggleMod: (Int) -> Unit,
    onTapKey: (Int) -> Unit,
    onTypeClipboard: () -> Unit,
    onOpenKeyboard: () -> Unit,
    onCloseKeyboard: () -> Unit,
    onSubmitText: (String) -> Unit,
    onToggleVirtualMouse: () -> Unit,
    onKeyLayout: () -> Unit,
    onCursorSize: () -> Unit,
    displayTabs: List<DisplayTab>,
    onSelectDisplay: (Long) -> Unit,
    onToggleOrientation: () -> Unit,
    onToggleAudio: () -> Unit,
    onToggleMetrics: () -> Unit,
    onShowToolbar: () -> Unit,
    onHideToolbar: () -> Unit,
    onDisconnect: () -> Unit,
    onVirtualMouseDrag: (Float, Float) -> Unit,
    onVirtualMouseClick: (Int) -> Unit,
    onVirtualMouseWheel: (Int) -> Unit,
) {
    val colors = XDeskColors
    val density = LocalDensity.current
    val landscape = LocalConfiguration.current.orientation == Configuration.ORIENTATION_LANDSCAPE
    val remoteIsMac = deviceOs.contains("mac", ignoreCase = true) || deviceOs.contains("darwin", ignoreCase = true)
    val remoteIsWindows = deviceOs.startsWith("win", ignoreCase = true)
    var showCreate by remember { mutableStateOf(false) }
    var manageId by remember { mutableStateOf<Long?>(null) }
    var confirmRemove by remember { mutableStateOf<Long?>(null) }
    var confirmDisconnect by remember { mutableStateOf(false) }
    var qualityMenuOpen by remember(toolbarVisible) { mutableStateOf(false) }
    val managed = displayTabs.firstOrNull { it.id == manageId && it.managed }
    val removing = displayTabs.firstOrNull { it.id == confirmRemove && it.managed && it.removable }

    LaunchedEffect(toolbarVisible) {
        if (!toolbarVisible) {
            showCreate = false
            manageId = null
        }
    }

    var showDelayedRetry by remember { mutableStateOf(false) }
    LaunchedEffect(statusText.isNotEmpty()) {
        showDelayedRetry = false
        if (statusText.isNotEmpty()) {
            delay(7000)
            showDelayedRetry = true
        }
    }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        if (statusText.isNotEmpty()) {
            Surface(Modifier.align(Alignment.Center).widthIn(max = 320.dp), shape = RoundedCornerShape(12.dp),
                color = colors.surface, border = BorderStroke(1.dp, colors.border)) {
                Column(Modifier.padding(14.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(statusText, color = colors.text, fontSize = 13.sp)
                    if (canReconnect || showDelayedRetry) TextButton(onClick = onReconnect) { Text(msgText(R.string.stream_reconnect)) }
                }
            }
        }

        if (showMetrics && statsText.isNotEmpty()) {
            Surface(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .windowInsetsPadding(WindowInsets.displayCutout)
                    .padding(10.dp),
                shape = RoundedCornerShape(6.dp),
                color = colors.surface.copy(alpha = .85f),
            ) {
                Text(statsText, Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                    color = colors.text, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
            }
        }

        if (displayBusy && !toolbarVisible) {
            Surface(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .windowInsetsPadding(WindowInsets.displayCutout)
                    .padding(10.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.surface,
            ) {
                Text(msgText(R.string.stream_display_busy), Modifier.padding(8.dp), color = colors.text, fontSize = 11.sp)
            }
        }

        if (virtualMouseOpen) {
            FloatingVirtualMouse(
                maxX = with(density) { (maxWidth - 74.dp).toPx().coerceAtLeast(0f) },
                maxY = with(density) { (maxHeight - 70.dp).toPx().coerceAtLeast(0f) },
                xRatio = prefs.mouseXRatio, yRatio = prefs.mouseYRatio, onPosition = onMousePosition,
                onDrag = onVirtualMouseDrag, onClickBtn = onVirtualMouseClick, onWheel = onVirtualMouseWheel,
            )
        }

        BoxWithConstraints(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.displayCutout)) {
            FloatingHudButton(
                widthPx = with(density) { maxWidth.toPx() }, heightPx = with(density) { maxHeight.toPx() },
                visible = !toolbarVisible, right = prefs.fabOnRight, ratio = prefs.fabYRatio,
                modifiersLatched = latchedMods.isNotEmpty(), onPosition = onFabPosition, onOpen = onShowToolbar,
            )
        }

        if (toolbarVisible) {
            val dismiss = {
                if (showCreate || manageId != null) {
                    showCreate = false
                    manageId = null
                } else onHideToolbar()
            }
            HudDrawer(landscape, showCreate || managed != null, dismiss) {
                when {
                    showCreate || managed != null -> {
                        val create = showCreate
                        val driverModes = if (create) {
                            val eligible = displayTabs.filter { it.managed && it.modes.isNotEmpty() }
                            (eligible.firstOrNull { it.active } ?: eligible.firstOrNull())?.modes.orEmpty()
                        } else managed?.modes.orEmpty()
                        DisplayModePanel(
                            title = if (create) msgText(R.string.stream_add_display) else managed?.name.orEmpty(),
                            modes = driverModes, current = managed?.let { WirelessDisplayMode(it.width, it.height, it.hz) },
                            create = create, onBack = dismiss,
                            onMode = { mode ->
                                onDisplayCommand(if (create) "display.extend" else "display.mode", managed?.id ?: 0L, mode)
                                showCreate = false
                                manageId = null
                                onHideToolbar()
                            },
                            onRemove = if (!create && managed?.removable == true && displayTabs.size > 1 && !displayBusy) {
                                { confirmRemove = managed.id }
                            } else null,
                            busy = displayBusy,
                        )
                    }
                    else -> {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                                    Box(Modifier.size(6.dp).background(if (statusText.isEmpty()) colors.online else colors.muted, RoundedCornerShape(50)))
                                    Text(deviceName.ifBlank { msgText(R.string.remote_desktop) }, fontWeight = FontWeight.SemiBold,
                                        color = colors.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                                Text(listOf(hudStatsText, qualityLabel(streamQuality)).filter { it.isNotBlank() }.joinToString(" · "),
                                    color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace,
                                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                            Row(Modifier.height(32.dp).clip(RoundedCornerShape(8.dp))
                                .background(colors.dangerSurface).clickable(role = Role.Button) { confirmDisconnect = true }
                                .padding(horizontal = 12.dp), horizontalArrangement = Arrangement.spacedBy(5.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                Icon(Icons.Default.CallEnd, null, Modifier.size(14.dp), tint = colors.danger)
                                Text(msgText(R.string.disconnect), color = colors.danger, fontSize = 12.sp)
                            }
                        }
                        HorizontalDivider(thickness = .5.dp, color = colors.border)

                        if (displayTabs.isNotEmpty()) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Row(Modifier.weight(1f).clip(RoundedCornerShape(11.dp)).background(colors.surface)
                                    .padding(3.dp).horizontalScroll(rememberScrollState()),
                                    horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                                    displayTabs.forEach { tab ->
                                        key(tab.id) {
                                            val canManage = tab.active && tab.managed
                                            Row(
                                                Modifier.clip(RoundedCornerShape(9.dp))
                                                    .background(if (tab.active) colors.primary else Color.Transparent),
                                                verticalAlignment = Alignment.CenterVertically,
                                            ) {
                                                HudItem(tab.active, fill = Color.Transparent, onClick = {
                                                    if (!tab.active) onSelectDisplay(tab.id)
                                                    onHideToolbar()
                                                }, onLongClick = if (tab.managed) ({ manageId = tab.id }) else null) {
                                                    if (tab.main) Text("★ ", color = if (tab.active) colors.onPrimary else colors.warning)
                                                    Text(tab.name, Modifier.widthIn(max = 130.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                }
                                                if (canManage) {
                                                    val manageLabel = msgText(R.string.stream_manage_display, tab.name)
                                                    HudItem(tab.active, fill = Color.Transparent,
                                                        modifier = Modifier.semantics { contentDescription = manageLabel },
                                                        onClick = { manageId = tab.id }) { Text("⋯") }
                                                }
                                            }
                                        }
                                    }
                                }
                                if (remoteIsWindows && displayTabs.count { it.managed } < 4) {
                                    val addLabel = msgText(R.string.stream_add_display)
                                    HudItem(enabled = !displayBusy, onClick = { showCreate = true },
                                        modifier = Modifier.size(36.dp).semantics { contentDescription = addLabel },
                                        padding = PaddingValues(0.dp)) {
                                        if (displayBusy) Text("…") else Icon(Icons.Default.Add, null, Modifier.size(18.dp))
                                    }
                                } else if (deviceOs.contains("mac", true) || deviceOs.contains("darwin", true)) {
                                    TextButton(enabled = !displayBusy, onClick = {
                                        onDisplayCommand("display.extend", 0, null)
                                        onHideToolbar()
                                    }) { Text(msgText(R.string.wireless_display)) }
                                }
                            }
                        }
                        if (displayBusy) Text(msgText(R.string.stream_display_busy), color = colors.muted, fontSize = 12.sp)

                        Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(11.dp)).background(colors.surface).padding(3.dp),
                            horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                            HudItem(touchMode == "trackpad", Modifier.weight(1f), fill = if (touchMode == "trackpad") null else Color.Transparent, onClick = { if (touchMode != "trackpad") onToggleTouchMode() }) {
                                Text(msgText(R.string.trackpad))
                            }
                            HudItem(touchMode == "direct", Modifier.weight(1f), fill = if (touchMode == "direct") null else Color.Transparent, onClick = { if (touchMode != "direct") onToggleTouchMode() }) {
                                Text(msgText(R.string.direct_touch))
                            }
                        }

                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            HudItem(modifier = Modifier.weight(1f).height(56.dp), shape = RoundedCornerShape(12.dp), onClick = { onHideToolbar(); onOpenKeyboard() }) {
                                Tile(Icons.Default.Keyboard, msgText(R.string.keyboard))
                            }
                            HudItem(modifier = Modifier.weight(1f).height(56.dp), shape = RoundedCornerShape(12.dp), onClick = onToggleAudio) {
                                Tile(if (audioOn) Icons.AutoMirrored.Filled.VolumeUp else Icons.AutoMirrored.Filled.VolumeOff,
                                    msgText(if (audioOn) R.string.sound_on else R.string.muted))
                            }
                            HudItem(modifier = Modifier.weight(1f).height(56.dp), shape = RoundedCornerShape(12.dp), onClick = { onTypeClipboard(); onHideToolbar() }) {
                                Tile(Icons.Default.ContentPasteGo, msgText(R.string.type_clipboard))
                            }
                            HudItem(virtualMouseOpen, Modifier.weight(1f).height(56.dp), shape = RoundedCornerShape(12.dp), onClick = { onToggleVirtualMouse(); onHideToolbar() }) {
                                Tile(Icons.Default.Mouse, msgText(R.string.pointer))
                            }
                        }
                        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                            listOf("Ctrl" to 0x11, (if (remoteIsMac) "Opt" else "Alt") to 0x12,
                                "Shift" to 0x10, (if (remoteIsMac) "⌘" else "Win") to 0x5B).forEach { (label, code) ->
                                HudItem(fill = if (code in latchedMods) colors.border else colors.surface, onClick = { onToggleMod(code) }) { Text(label, fontFamily = FontFamily.Monospace) }
                            }
                            listOf("Esc" to 0x1B, "Tab" to 0x09, "Del" to 0x2E, "Enter" to 0x0D).forEach { (label, code) ->
                                HudItem(onClick = { onTapKey(code) }) { Text(label, fontFamily = FontFamily.Monospace) }
                            }
                        }

                        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(colors.surface)) {
                            SettingRow(Icons.Default.ScreenRotation, msgText(R.string.stream_orientation), onToggleOrientation,
                                value = msgText(if (isPortrait) R.string.portrait else R.string.landscape))
                            SettingDivider()
                            Box {
                                SettingRow(Icons.Default.Tune, msgText(R.string.quality_preset), { qualityMenuOpen = true },
                                    value = qualityLabel(streamQuality))
                                DropdownMenu(expanded = qualityMenuOpen, onDismissRequest = { qualityMenuOpen = false }) {
                                    listOf("eco", "balanced", "original").forEach { quality ->
                                        DropdownMenuItem(text = { Text(qualityLabel(quality)) }, onClick = {
                                            qualityMenuOpen = false
                                            onQuality(quality)
                                        })
                                    }
                                }
                            }
                            SettingDivider()
                            SettingRow(Icons.Default.Insights, msgText(R.string.stats), onToggleMetrics, checked = showMetrics)
                            SettingDivider()
                            SettingRow(Icons.Default.Gamepad, msgText(R.string.virtual_keys), onKeyLayout, value = keyLayoutName)
                            SettingDivider()
                            SettingRow(Icons.Default.Mouse, msgText(R.string.pointer_size), onCursorSize, value = "$cursorSizePercent%")
                            if (zoomScale > 1.01f) {
                                SettingDivider()
                                SettingRow(Icons.Default.ZoomOut, msgText(R.string.reset_zoom, zoomScale), onResetZoom)
                            }
                        }
                    }
                }
            }
        }

        if (confirmDisconnect) {
            AlertDialog(onDismissRequest = { confirmDisconnect = false },
                title = { Text(msgText(R.string.stream_confirm_disconnect)) },
                dismissButton = { TextButton(onClick = { confirmDisconnect = false }) { Text(msgText(R.string.cancel)) } },
                confirmButton = { TextButton(onClick = onDisconnect) { Text(msgText(R.string.disconnect), color = colors.danger) } })
        }
        if (confirmRemove != null) {
            AlertDialog(onDismissRequest = { confirmRemove = null },
                title = { Text(msgText(R.string.stream_remove_display)) },
                text = { Text(msgText(R.string.stream_remove_display_description)) },
                dismissButton = { TextButton(onClick = { confirmRemove = null }) { Text(msgText(R.string.cancel)) } },
                confirmButton = {
                    TextButton(enabled = removing != null && displayTabs.size > 1 && !displayBusy, onClick = {
                        removing?.let { onDisplayCommand("display.remove", it.id, null) }
                        confirmRemove = null
                        manageId = null
                        onHideToolbar()
                    }) { Text(msgText(R.string.stream_remove_display), color = colors.danger) }
                })
        }
        if (keyboardDialogOpen) ImeKeyboardBridge(onSubmitText = onSubmitText, onTapKey = onTapKey, onClose = onCloseKeyboard)
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun HudDrawer(landscape: Boolean, secondary: Boolean, onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    val colors = XDeskColors
    val panel: @Composable () -> Unit = {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp), content = content)
    }
    if (landscape) {
        Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
            BoxWithConstraints(Modifier.fillMaxSize()) {
                Box(Modifier.matchParentSize().background(Color.Black.copy(alpha = .50f)).clickable(onClick = onDismiss))
                var visible by remember { mutableStateOf(false) }
                var dragX by remember { mutableFloatStateOf(0f) }
                val dismissThreshold = with(LocalDensity.current) { 60.dp.toPx() }
                val dismiss by rememberUpdatedState(onDismiss)
                LaunchedEffect(Unit) { visible = true }
                AnimatedVisibility(visible, Modifier.align(Alignment.CenterEnd), enter = slideInHorizontally { it }) {
                    Surface(Modifier.offset { IntOffset(dragX.roundToInt(), 0) }
                        .width((maxWidth * .42f).coerceIn(320.dp, 360.dp).coerceAtMost(maxWidth)).fillMaxHeight(),
                        shape = RoundedCornerShape(topStart = 16.dp, bottomStart = 16.dp),
                        color = colors.bg, contentColor = colors.text) {
                        Box(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing)) {
                            panel()
                            Box(Modifier.align(Alignment.CenterStart).width(12.dp).height(72.dp)
                                .pointerInput(dismissThreshold) {
                                    detectHorizontalDragGestures(
                                        onDragCancel = { dragX = 0f },
                                        onDragEnd = {
                                            if (dragX >= dismissThreshold) dismiss()
                                            dragX = 0f
                                        },
                                    ) { change, delta ->
                                        change.consume()
                                        dragX = (dragX + delta).coerceAtLeast(0f)
                                    }
                                }, contentAlignment = Alignment.Center) {
                                Box(Modifier.size(2.dp, 28.dp).background(colors.muted.copy(alpha = .50f), RoundedCornerShape(50)))
                            }
                        }
                    }
                }
            }
        }
    } else {
        val limit = LocalConfiguration.current.screenHeightDp.dp * if (secondary) .55f else .82f
        ModalBottomSheet(onDismissRequest = onDismiss, modifier = Modifier.heightIn(max = limit), sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = colors.bg, contentColor = colors.text) { panel() }
    }
}

@Composable
private fun FloatingHudButton(
    widthPx: Float, heightPx: Float, visible: Boolean, right: Boolean, ratio: Float,
    modifiersLatched: Boolean, onPosition: (Boolean, Float) -> Unit, onOpen: () -> Unit,
) {
    val density = LocalDensity.current
    val size = with(density) { 40.dp.toPx() }
    val maxX = (widthPx - size).coerceAtLeast(0f)
    val maxY = (heightPx - size).coerceAtLeast(0f)
    var x by remember { mutableFloatStateOf(if (right) maxX else 0f) }
    var y by remember { mutableFloatStateOf(maxY * ratio) }
    var dragging by remember { mutableStateOf(false) }
    var idle by remember { mutableStateOf(false) }
    val open by rememberUpdatedState(onOpen)
    val save by rememberUpdatedState(onPosition)
    val preferredRatio by rememberUpdatedState(ratio)
    LaunchedEffect(maxX, maxY, right, ratio) {
        if (!dragging) {
            x = if (right) maxX else 0f
            y = maxY * ratio
        }
    }
    LaunchedEffect(visible, dragging) {
        idle = false
        if (visible && !dragging) {
            delay(3500)
            idle = true
        }
    }

    val dockRight = x + size / 2 > widthPx / 2
    val width by animateDpAsState(if (idle) 22.dp else 40.dp, label = "hud width")
    val opacity by animateFloatAsState(if (idle) .44f else .72f, label = "hud opacity")
    val widthNow = with(density) { width.toPx() }
    val targetDrawX = if (idle && dockRight) (widthPx - widthNow).coerceAtLeast(0f) else x
    val animatedX by animateFloatAsState(
        targetDrawX,
        if (dragging) snap() else spring(dampingRatio = Spring.DampingRatioNoBouncy, stiffness = Spring.StiffnessMediumLow),
        label = "hud dock",
    )
    val drawX = (if (dragging) x else animatedX).coerceIn(0f, (widthPx - widthNow).coerceAtLeast(0f))
    val currentDrawX by rememberUpdatedState(drawX)
    if (!visible) return
    val label = msgText(R.string.open_controls)
    val shape = when {
        !idle -> RoundedCornerShape(50)
        dockRight -> AbsoluteRoundedCornerShape(topLeft = 10.dp, bottomLeft = 10.dp)
        else -> AbsoluteRoundedCornerShape(topRight = 10.dp, bottomRight = 10.dp)
    }
    val outline = if (modifiersLatched) XDeskColors.online.copy(alpha = .85f) else Color.White.copy(alpha = .14f)
    Box(
        modifier = Modifier.absoluteOffset { IntOffset(drawX.roundToInt(), y.roundToInt()) }
            .size(width, 40.dp)
            .systemGestureExclusion()
            .semantics {
                contentDescription = label
                role = Role.Button
                onClick { open(); true }
            }
            .pointerInput(widthPx, maxX, maxY) {
                awaitEachGesture {
                    val down = awaitFirstDown()
                    var travel = Offset.Zero
                    try {
                        while (true) {
                            val change = awaitPointerEvent().changes.firstOrNull { it.id == down.id } ?: break
                            if (change.isConsumed) break
                            if (!change.pressed) {
                                change.consume()
                                if (!dragging) open()
                                break
                            }
                            val delta = change.positionChange()
                            if (!dragging) {
                                travel += delta
                                if (travel.getDistance() <= viewConfiguration.touchSlop) continue
                                x = currentDrawX
                                idle = false
                                dragging = true
                            }
                            x = (x + delta.x).coerceIn(0f, widthPx)
                            y = (y + delta.y).coerceIn(0f, maxY)
                            change.consume()
                        }
                    } finally {
                        if (dragging) {
                            val toRight = x + size / 2 > widthPx / 2
                            x = if (toRight) maxX else 0f
                            dragging = false
                            save(toRight, if (maxY > 0f) y / maxY else preferredRatio)
                        }
                    }
                }
            }
            .clip(shape).background(Color(0xFF18181B).copy(alpha = opacity)).border(1.dp, outline, shape),
        contentAlignment = Alignment.Center,
    ) {
        if (idle) Box(Modifier.size(3.dp, 18.dp).background(Color.White.copy(alpha = .52f), RoundedCornerShape(50)))
        else Canvas(Modifier.size(18.dp)) {
            fun ribbon(points: FloatArray) = Path().apply {
                moveTo(points[0] * this@Canvas.size.width / 24, points[1] * this@Canvas.size.height / 24)
                for (i in 2 until points.size step 2) {
                    lineTo(points[i] * this@Canvas.size.width / 24, points[i + 1] * this@Canvas.size.height / 24)
                }
                close()
            }
            drawPath(ribbon(floatArrayOf(4.6f, 5.2f, 8.4f, 5.2f, 19.4f, 18.8f, 15.6f, 18.8f)), Color.White.copy(alpha = .42f))
            val front = ribbon(floatArrayOf(15.6f, 5.2f, 19.4f, 5.2f, 8.4f, 18.8f, 4.6f, 18.8f))
            drawPath(front, Color.White.copy(alpha = .86f))
            drawPath(front, Color.White.copy(alpha = .38f), style = Stroke(.5.dp.toPx()))
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun HudItem(
    active: Boolean = false, modifier: Modifier = Modifier, enabled: Boolean = true,
    onClick: () -> Unit, onLongClick: (() -> Unit)? = null,
    fill: Color? = null, shape: RoundedCornerShape = RoundedCornerShape(9.dp),
    padding: PaddingValues = PaddingValues(horizontal = 8.dp, vertical = 7.dp),
    content: @Composable RowScope.() -> Unit,
) {
    val colors = XDeskColors
    val foreground = if (active) colors.onPrimary else if (enabled) colors.text else colors.muted
    CompositionLocalProvider(LocalContentColor provides foreground) {
        Row(modifier.heightIn(min = 36.dp).clip(shape)
            .background(fill ?: if (active) colors.primary else colors.surface)
            .combinedClickable(enabled = enabled, onClick = onClick, onLongClick = onLongClick)
            .padding(padding),
            horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically,
            content = content)
    }
}

@Composable
private fun Tile(icon: ImageVector, label: String) {
    Column(horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterVertically)) {
        Icon(icon, null, Modifier.size(18.dp))
        Text(label, fontSize = 11.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun SettingDivider() {
    HorizontalDivider(thickness = .5.dp, color = XDeskColors.border.copy(alpha = .6f))
}

@Composable
private fun SettingRow(icon: ImageVector, label: String, onClick: () -> Unit, value: String? = null, checked: Boolean? = null) {
    val colors = XDeskColors
    val action = if (checked == null) Modifier.clickable(onClick = onClick)
        else Modifier.toggleable(value = checked, role = Role.Switch, onValueChange = { onClick() })
    Row(Modifier.fillMaxWidth().height(44.dp).then(action).padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(icon, null, Modifier.size(16.dp), tint = colors.muted)
        Text(label, Modifier.weight(1f), color = colors.text, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (checked != null) {
            Switch(checked = checked, onCheckedChange = null, modifier = Modifier.scale(.72f))
        } else {
            value?.let { Text(it, color = colors.muted, fontSize = 12.sp) }
            Icon(Icons.Default.ChevronRight, null, Modifier.size(16.dp), tint = colors.muted)
        }
    }
}

@Composable
private fun DisplayModePanel(
    title: String, modes: List<WirelessDisplayMode>, current: WirelessDisplayMode?,
    create: Boolean, onBack: () -> Unit, onMode: (WirelessDisplayMode?) -> Unit,
    onRemove: (() -> Unit)?, busy: Boolean,
) {
    var expanded by remember { mutableStateOf(false) }
    val presets = if (create) commonDisplayModes.filter { modes.isEmpty() || it in modes } else modes
    val remaining = if (create) modes.filterNot { it in presets } else emptyList()
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        TextButton(onClick = onBack) { Text(msgText(R.string.stream_back)) }
        Text(title, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
    if (create) {
        HudItem(active = !busy, modifier = Modifier.fillMaxWidth(), enabled = !busy,
            shape = RoundedCornerShape(12.dp), padding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
            onClick = { onMode(null) }) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(msgText(R.string.stream_host_defaults), fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                Text(msgText(R.string.stream_host_defaults_detail), fontSize = 10.sp, color = LocalContentColor.current.copy(alpha = .72f))
            }
            Text(msgText(R.string.stream_quick_create), Modifier.padding(start = 8.dp), fontSize = 10.sp)
        }
        if (presets.isNotEmpty()) Text(msgText(R.string.stream_common_presets), color = XDeskColors.muted, fontSize = 11.sp)
    }
    DisplayModeGrid(presets, current, busy, onMode)
    if (remaining.isNotEmpty()) {
        TextButton(onClick = { expanded = !expanded }) {
            Text(msgText(R.string.stream_more_modes) + if (expanded) " ▴" else " ▾")
        }
        if (expanded) DisplayModeGrid(remaining, current, busy, onMode)
    }
    if (onRemove != null) {
        HorizontalDivider(color = XDeskColors.border)
        TextButton(onClick = onRemove) { Text(msgText(R.string.stream_remove_display), color = XDeskColors.danger) }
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
                HudItem(active = selected, modifier = Modifier.weight(1f), enabled = !busy,
                    onClick = { onMode(mode) }) {
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("${mode.width}×${mode.height}", fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                        Text("${mode.hz} Hz", fontSize = 10.sp,
                            color = if (selected) XDeskColors.onPrimary.copy(alpha = .72f) else XDeskColors.muted)
                    }
                }
            }
            if (pair.size == 1) Spacer(Modifier.weight(1f))
        }
    }
}

private fun qualityLabel(value: String) = msgText(when (value) {
    "low", "eco" -> R.string.data_saver
    "high", "original" -> R.string.original
    else -> R.string.balanced
})
