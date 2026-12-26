package com.xdesk.mobile.stream

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import com.xdesk.mobile.ui.theme.MotionTokens
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.systemGestureExclusion
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.AbsoluteRoundedCornerShape
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.selection.toggleable
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSwitch
import com.xdesk.mobile.ui.smartMouseOptions
import com.xdesk.mobile.ui.streamFrameRateOptions
import com.xdesk.mobile.ui.streamQualityLabel
import com.xdesk.mobile.ui.streamQualityOptions
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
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
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import android.content.res.Configuration
import com.xdesk.mobile.R
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay
import kotlin.math.roundToInt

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
    sourceVideoSpec: String,
    chromaChecked: Boolean?,
    onQuality: (String) -> Unit,
    onFpsCap: (Int) -> Unit,
    onToggleChroma: () -> Unit,
    onFabPosition: (Boolean, Float) -> Unit,
    onMousePosition: (Float, Float) -> Unit,
    onDisplayCommand: (String, Long, WirelessDisplayMode?) -> Unit,
    showMetrics: Boolean,
    toolbarVisible: Boolean,
    touchMode: String,
    fixedViewOnly: Boolean,
    zoomScale: Float,
    audioOn: Boolean,
    canSetOrientation: Boolean,
    cursorSizePercent: Int,
    keyLayoutName: String,
    virtualMouseOpen: Boolean,
    keyboardDialogOpen: Boolean,
    latchedMods: Set<Int>,
    onSelectTouchMode: (String) -> Unit,
    onResetZoom: () -> Unit,
    onToggleMod: (Int) -> Unit,
    onTapKey: (Int) -> Unit,
    onTypeClipboard: () -> Unit,
    clipboardAvailable: Boolean,
    onToggleClipboard: () -> Unit,
    onOpenKeyboard: () -> Unit,
    onCloseKeyboard: () -> Unit,
    onSubmitText: (String) -> Unit,
    onToggleVirtualMouse: () -> Unit,
    onSmartMouseMode: (String) -> Unit,
    cursorMode: String,
    onCursorMode: (String) -> Unit,
    onKeyLayout: () -> Unit,
    onCursorSize: () -> Unit,
    displayTabs: List<DisplayTab>,
    onSelectDisplay: (Long) -> Unit,
    onToggleOrientation: (Boolean) -> Unit,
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
    val viewOnly = touchMode == "view"
    val density = LocalDensity.current
    val landscape = LocalConfiguration.current.orientation == Configuration.ORIENTATION_LANDSCAPE
    val remoteIsMac = deviceOs.contains("mac", ignoreCase = true) || deviceOs.contains("darwin", ignoreCase = true)
    val remoteIsWindows = deviceOs.startsWith("win", ignoreCase = true)
    var showCreate by remember { mutableStateOf(false) }
    var manageId by remember { mutableStateOf<Long?>(null) }
    var confirmRemove by remember { mutableStateOf<Long?>(null) }
    var confirmDisconnect by remember { mutableStateOf(false) }
    var qualityMenuOpen by remember(toolbarVisible) { mutableStateOf(false) }
    var fpsMenuOpen by remember(toolbarVisible) { mutableStateOf(false) }
    val managed = displayTabs.firstOrNull { it.id == manageId && it.managed }
    val dismiss = {
        when {
            showCreate || manageId != null -> {
                showCreate = false
                manageId = null
            }
            qualityMenuOpen -> qualityMenuOpen = false
            fpsMenuOpen -> fpsMenuOpen = false
            else -> onHideToolbar()
        }
    }
    BackHandler(enabled = !keyboardDialogOpen && (toolbarVisible || confirmDisconnect || confirmRemove != null)) {
        when {
            confirmDisconnect -> confirmDisconnect = false
            confirmRemove != null -> confirmRemove = null
            else -> dismiss()
        }
    }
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
            Column(
                Modifier.align(Alignment.Center).windowInsetsPadding(WindowInsets.safeDrawing).widthIn(max = 320.dp)
                    .clip(RoundedCornerShape(8.dp)).background(colors.surface)
                    .border(1.dp, colors.border, RoundedCornerShape(8.dp)).padding(14.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                HudText(statusText, color = if (canReconnect) colors.danger else colors.text, fontSize = 13.sp)
                if (canReconnect || showDelayedRetry) {
                    ShadcnActionButton(active = true, onClick = onReconnect) { HudText(msgText(R.string.stream_reconnect)) }
                }
            }
        }

        if (showMetrics && statsText.isNotEmpty()) {
            HudText(statsText, Modifier.align(Alignment.TopStart)
                .windowInsetsPadding(WindowInsets.safeDrawing).padding(10.dp)
                .clip(RoundedCornerShape(6.dp)).background(colors.surface)
                .border(1.dp, colors.border, RoundedCornerShape(6.dp))
                .padding(horizontal = 8.dp, vertical = 4.dp), fontSize = 11.sp, fontFamily = FontFamily.Monospace)
        }

        if (displayBusy && !toolbarVisible) {
            HudText(msgText(R.string.stream_display_busy), Modifier.align(Alignment.TopEnd)
                .windowInsetsPadding(WindowInsets.safeDrawing).padding(10.dp)
                .clip(RoundedCornerShape(8.dp)).background(colors.surface)
                .border(1.dp, colors.border, RoundedCornerShape(8.dp)).padding(8.dp), fontSize = 11.sp)
        }

        BoxWithConstraints(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing)) {
            if (!viewOnly && virtualMouseOpen) {
                FloatingVirtualMouse(
                    maxX = with(density) { (maxWidth - 74.dp).toPx().coerceAtLeast(0f) },
                    maxY = with(density) { (maxHeight - 70.dp).toPx().coerceAtLeast(0f) },
                    xRatio = prefs.mouseXRatio, yRatio = prefs.mouseYRatio, onPosition = onMousePosition,
                    onDrag = onVirtualMouseDrag, onClickBtn = onVirtualMouseClick, onWheel = onVirtualMouseWheel,
                )
            }

            FloatingHudButton(
                widthPx = with(density) { maxWidth.toPx() }, heightPx = with(density) { maxHeight.toPx() },
                visible = !toolbarVisible, right = prefs.fabOnRight, ratio = prefs.fabYRatio,
                modifiersLatched = latchedMods.isNotEmpty(), onPosition = onFabPosition, onOpen = onShowToolbar,
            )
        }

        ShadcnDrawer(toolbarVisible, landscape, dismiss, header = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                        Box(Modifier.size(7.dp).background(if (statusText.isEmpty()) colors.online else colors.muted, RoundedCornerShape(50)))
                        HudText(deviceName.ifBlank { msgText(R.string.remote_desktop) }, fontWeight = FontWeight.SemiBold,
                            color = colors.text, fontSize = 15.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                    HudText(listOf(hudStatsText, if (fixedViewOnly) "" else streamQualityLabel(streamQuality), if (viewOnly) msgText(R.string.stream_view_only) else "").filter { it.isNotBlank() }.joinToString(" · "),
                        color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                ShadcnActionButton(height = 30.dp, fill = colors.dangerSurface, foreground = colors.danger,
                    padding = PaddingValues(horizontal = 12.dp), onClick = { confirmDisconnect = true }) {
                    HudIcon(StreamHudIcons.PhoneOff, null, Modifier.size(14.dp), tint = colors.danger)
                    Spacer(Modifier.width(5.dp))
                    HudText(msgText(R.string.disconnect), fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                }
            }
        }) {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (displayTabs.isNotEmpty()) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(Modifier.weight(1f).clip(RoundedCornerShape(8.dp)).background(colors.surface)
                            .padding(4.dp).horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                            displayTabs.forEach { tab ->
                                key(tab.id) {
                                    val canManage = tab.managed && !viewOnly
                                    Row(
                                        Modifier.clip(RoundedCornerShape(8.dp))
                                            .background(if (tab.active) colors.primary else Color.Transparent),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        ShadcnActionButton(active = tab.active, fill = Color.Transparent, foreground = if (tab.active) colors.onPrimary else colors.muted, onClick = {
                                            if (!tab.active) onSelectDisplay(tab.id)
                                            onHideToolbar()
                                        }, onLongClick = if (canManage) ({ manageId = tab.id }) else null) {
                                            if (tab.main) HudText("★ ", color = if (tab.active) colors.onPrimary else colors.warning, fontSize = 11.sp)
                                            HudText(tab.name, Modifier.widthIn(max = 130.dp), fontSize = 12.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                        if (canManage) {
                                            val manageLabel = msgText(R.string.stream_manage_display, tab.name)
                                            ShadcnActionButton(active = tab.active, fill = Color.Transparent, foreground = if (tab.active) colors.onPrimary else colors.muted,
                                                modifier = Modifier.semantics { contentDescription = manageLabel },
                                                onClick = { manageId = tab.id }, padding = PaddingValues(start = 2.dp, end = 8.dp)) {
                                                HudIcon(StreamHudIcons.Ellipsis, null, Modifier.size(14.dp), tint = LocalHudForeground.current.copy(alpha = .75f))
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        if (!viewOnly && remoteIsWindows && displayTabs.count { it.managed } < 4) {
                            val addLabel = msgText(R.string.stream_add_display)
                            ShadcnActionButton(enabled = !displayBusy, onClick = { showCreate = true },
                                modifier = Modifier.size(36.dp).semantics { contentDescription = addLabel },
                                shape = RoundedCornerShape(8.dp), padding = PaddingValues(0.dp)) {
                                if (displayBusy) HudText("…") else HudIcon(StreamHudIcons.Plus, null, Modifier.size(18.dp), tint = LocalHudForeground.current)
                            }
                        } else if (!viewOnly && remoteIsMac) {
                            ShadcnActionButton(enabled = !displayBusy, onClick = {
                                onDisplayCommand("display.extend", 0, null)
                                onHideToolbar()
                            }) { HudText(msgText(R.string.wireless_display)) }
                        }
                    }
                    Row(Modifier.fillMaxWidth().padding(horizontal = 2.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        val hint = if (!viewOnly && displayTabs.any { it.managed }) msgText(R.string.stream_display_gesture_hint) else ""
                        HudText(hint, Modifier.weight(1f), color = colors.muted, fontSize = 11.sp)
                        HudText(msgText(R.string.stream_display_count, displayTabs.size), color = colors.muted,
                            fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                    }
                }
                if (displayBusy) HudText(msgText(R.string.stream_display_busy), color = colors.muted, fontSize = 12.sp)

                if (!fixedViewOnly) Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(colors.surface).padding(4.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    listOf(
                        Triple("trackpad", R.string.trackpad, StreamHudIcons.MousePointer2),
                        Triple("direct", R.string.direct_touch, StreamHudIcons.Hand),
                        Triple("view", R.string.stream_view_only, StreamHudIcons.Eye),
                    ).forEach { (value, label, icon) ->
                        val selected = touchMode == value
                        ShadcnActionButton(modifier = Modifier.weight(1f), active = selected, fill = if (selected) null else Color.Transparent,
                            height = 32.dp, foreground = if (selected) colors.onPrimary else colors.muted,
                            padding = PaddingValues(horizontal = 3.dp), onClick = { if (!selected) onSelectTouchMode(value) }) {
                            HudIcon(icon, null, Modifier.size(13.dp), tint = LocalHudForeground.current)
                            Spacer(Modifier.width(4.dp))
                            HudText(msgText(label), fontSize = 11.sp, fontWeight = FontWeight.Medium, maxLines = 1)
                        }
                    }
                }
            }

            if (viewOnly) {
                val shape = RoundedCornerShape(8.dp)
                Row(
                    Modifier.fillMaxWidth().clip(shape).background(colors.onlineSurface)
                        .border(1.dp, colors.onlineBorder, shape).padding(horizontal = 10.dp, vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    HudIcon(StreamHudIcons.Eye, null, Modifier.size(14.dp), tint = colors.online)
                    HudText(msgText(if (fixedViewOnly) R.string.mobile_share_controlled else R.string.connect_view_description),
                        color = colors.online, fontSize = 11.sp)
                }
            }

            if (!viewOnly) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ShadcnActionButton(modifier = Modifier.weight(1f).height(58.dp), shape = RoundedCornerShape(8.dp), onClick = { onHideToolbar(); onOpenKeyboard() }) {
                    Tile(StreamHudIcons.Keyboard, msgText(R.string.keyboard))
                }
                ShadcnActionButton(active = audioOn, modifier = Modifier.weight(1f).height(58.dp), shape = RoundedCornerShape(8.dp), onClick = onToggleAudio) {
                    Tile(if (audioOn) StreamHudIcons.Volume2 else StreamHudIcons.VolumeX,
                        msgText(if (audioOn) R.string.sound_on else R.string.muted))
                }
                ShadcnActionButton(modifier = Modifier.weight(1f).height(58.dp), shape = RoundedCornerShape(8.dp), onClick = { onTypeClipboard(); onHideToolbar() }) {
                    Tile(StreamHudIcons.ClipboardPaste, msgText(R.string.stream_tile_paste))
                }
                ShadcnActionButton(modifier = Modifier.weight(1f).height(58.dp), active = virtualMouseOpen, shape = RoundedCornerShape(8.dp), onClick = { onToggleVirtualMouse(); onHideToolbar() }) {
                    Tile(StreamHudIcons.Mouse, msgText(R.string.stream_tile_virtual_mouse))
                }
            }
            if (!viewOnly) Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                HudText(msgText(R.string.stream_shortcut_keys), Modifier.padding(horizontal = 2.dp),
                    color = colors.muted, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                Row(Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("Ctrl" to 0x11, (if (remoteIsMac) "Opt" else "Alt") to 0x12,
                        "Shift" to 0x10, (if (remoteIsMac) "⌘" else "Win") to 0x5B).forEach { (label, code) ->
                        ShadcnActionButton(active = code in latchedMods, modifier = Modifier.weight(1f), height = 32.dp, shape = RoundedCornerShape(6.dp), onClick = { onToggleMod(code) }) {
                            HudText(label, fontSize = 12.sp, fontWeight = FontWeight.Medium, fontFamily = FontFamily.Monospace, maxLines = 1)
                        }
                    }
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("Esc" to 0x1B, "Tab" to 0x09, "Del" to 0x2E, "Enter" to 0x0D).forEach { (label, code) ->
                        ShadcnActionButton(modifier = Modifier.weight(1f), height = 32.dp, shape = RoundedCornerShape(6.dp), onClick = { onTapKey(code) }) { HudText(label, fontSize = 12.sp, fontWeight = FontWeight.Medium, fontFamily = FontFamily.Monospace, maxLines = 1) }
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                HudText(msgText(R.string.stream_display_tools), Modifier.padding(horizontal = 2.dp),
                    color = colors.muted, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                ShadcnGroupCard {
                    if (canSetOrientation) {
                        SettingRow(StreamHudIcons.Smartphone, msgText(R.string.stream_orientation), { onToggleOrientation(!landscape) },
                            value = msgText(if (landscape) R.string.landscape else R.string.portrait))
                        SettingDivider()
                    }
                    if (viewOnly) {
                        SettingRow(StreamHudIcons.Volume2, msgText(R.string.remote_audio), onToggleAudio, checked = audioOn)
                        SettingDivider()
                    }
                    if (sourceVideoSpec.isNotEmpty()) {
                        HudText(sourceVideoSpec, Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                            color = colors.muted, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
                        SettingDivider()
                    }
                    if (!fixedViewOnly) {
                        SettingRow(StreamHudIcons.Sparkles, msgText(R.string.quality_preset), { qualityMenuOpen = !qualityMenuOpen },
                            value = streamQualityLabel(streamQuality))
                        AnimatedVisibility(qualityMenuOpen) {
                            ZincOptionRow(
                                options = streamQualityOptions(),
                                selected = streamQuality,
                                onSelect = { onQuality(it); qualityMenuOpen = false },
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp).padding(bottom = 8.dp),
                            )
                        }
                        SettingDivider()
                        SettingRow(StreamHudIcons.Activity, msgText(R.string.frame_rate_limit), { fpsMenuOpen = !fpsMenuOpen }, value = "${prefs.fpsCap} FPS")
                        AnimatedVisibility(fpsMenuOpen) {
                            ZincOptionRow(
                                options = streamFrameRateOptions,
                                selected = prefs.fpsCap,
                                onSelect = { onFpsCap(it); fpsMenuOpen = false },
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp).padding(bottom = 8.dp),
                            )
                        }
                        SettingDivider()
                        SettingRow(StreamHudIcons.Sparkles, msgText(R.string.stream_chroma_444), onToggleChroma,
                            checked = chromaChecked,
                            value = if (chromaChecked == null) msgText(R.string.stream_chroma_pending) else null)
                        if (prefs.chroma444) {
                            HudText(msgText(R.string.stream_chroma_444_note),
                                Modifier.padding(horizontal = 14.dp).padding(bottom = 10.dp),
                                color = colors.muted, fontSize = 12.sp)
                        }
                        SettingDivider()
                    }
                    SettingRow(StreamHudIcons.Activity, msgText(R.string.stats), onToggleMetrics, checked = showMetrics)
                    if (!viewOnly) {
                        if (clipboardAvailable) {
                            SettingDivider()
                            SettingRow(StreamHudIcons.ClipboardPaste, msgText(R.string.clipboard_sync), onToggleClipboard, checked = prefs.clipboardEnabled)
                        }
                        SettingDivider()
                        SettingRow(StreamHudIcons.Gamepad2, msgText(R.string.virtual_keys), onKeyLayout, value = keyLayoutName)
                        SettingDivider()
                        MouseSettings(prefs.smartMouseMode, onSmartMouseMode, cursorMode, onCursorMode)
                        if (usesTouchPointer(touchMode, virtualMouseOpen, cursorMode) && prefs.smartMouseMode != "relative") {
                            SettingDivider()
                            SettingRow(StreamHudIcons.Scaling, msgText(R.string.pointer_size), onCursorSize, value = "$cursorSizePercent%")
                        }
                    }
                    if (zoomScale > 1.01f) {
                        SettingDivider()
                        SettingRow(StreamHudIcons.ZoomOut, msgText(R.string.reset_zoom, zoomScale), onResetZoom)
                    }
                }
            }
        }

        if (!viewOnly && toolbarVisible && (showCreate || managed != null)) {
            DisplayPanelOverlay(onDismiss = dismiss) {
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
                    },
                    onRemove = if (!create && managed?.removable == true && displayTabs.size > 1 && !displayBusy) {
                        { confirmRemove = managed.id }
                    } else null,
                    busy = displayBusy,
                )
            }
        }

        if (!viewOnly && keyboardDialogOpen) ImeKeyboardBridge(onSubmitText = onSubmitText, onTapKey = onTapKey, onClose = onCloseKeyboard)
        when {
            confirmDisconnect -> ZincDialog(
                title = msgText(R.string.stream_confirm_disconnect),
                confirmText = msgText(R.string.disconnect),
                onDismiss = { confirmDisconnect = false },
                onConfirm = onDisconnect,
                danger = true,
            ) {
                HudText(msgText(R.string.stream_disconnect_description), color = colors.muted, fontSize = 12.sp)
            }
            !viewOnly && confirmRemove != null -> ZincDialog(
                title = msgText(R.string.stream_remove_display),
                confirmText = msgText(R.string.stream_remove_display),
                confirmEnabled = removing != null && displayTabs.size > 1 && !displayBusy,
                onDismiss = { confirmRemove = null },
                onConfirm = {
                    removing?.let { onDisplayCommand("display.remove", it.id, null) }
                    confirmRemove = null
                    manageId = null
                },
                danger = true,
            ) {
                HudText(msgText(R.string.stream_remove_display_description), color = colors.muted, fontSize = 12.sp)
            }
        }
    }
}

@Composable
private fun ShadcnDrawer(
    visible: Boolean, landscape: Boolean, onDismiss: () -> Unit,
    header: @Composable ColumnScope.() -> Unit,
    content: @Composable ColumnScope.() -> Unit,
) {
    val colors = XDeskColors
    val dismiss by rememberUpdatedState(onDismiss)
    val drawerTitle = msgText(R.string.open_controls)
    val threshold = with(LocalDensity.current) { 60.dp.toPx() }
    var dragging by remember(landscape) { mutableStateOf(false) }
    var drag by remember(landscape) { mutableFloatStateOf(0f) }
    val animatedDrag by animateFloatAsState(
        drag, if (dragging) snap() else spring(dampingRatio = Spring.DampingRatioNoBouncy), label = "drawer drag",
    )
    fun finishDrag() {
        val shouldDismiss = drag >= threshold
        dragging = false
        drag = 0f
        if (shouldDismiss) dismiss()
    }
    fun cancelDrag() {
        dragging = false
        drag = 0f
    }

    Box(Modifier.fillMaxSize()) {
        AnimatedVisibility(
            visible, Modifier.matchParentSize(),
            enter = fadeIn(tween(MotionTokens.panelMs, easing = MotionTokens.ease)),
            exit = fadeOut(tween(MotionTokens.controlMs, easing = MotionTokens.ease)),
        ) {
            HudScrim(.55f, onDismiss)
        }
        BoxWithConstraints(Modifier.matchParentSize().windowInsetsPadding(WindowInsets.safeDrawing)) {
            val shape = if (landscape) RoundedCornerShape(topStart = 12.dp, bottomStart = 12.dp)
                else RoundedCornerShape(topStart = 12.dp, topEnd = 12.dp)
            val bounds = if (landscape) Modifier.width(minOf(330.dp, maxWidth * .85f)).fillMaxHeight()
                else Modifier.fillMaxWidth().heightIn(max = maxHeight * .82f)
            val slide = tween<IntOffset>(MotionTokens.panelMs, easing = MotionTokens.ease)
            AnimatedVisibility(
                visible,
                Modifier.align(if (landscape) Alignment.CenterEnd else Alignment.BottomCenter),
                enter = if (landscape) slideInHorizontally(slide) { it } else slideInVertically(slide) { it },
                exit = if (landscape) slideOutHorizontally(slide) { it } else slideOutVertically(slide) { it },
            ) {
                Box(bounds.offset {
                    val distance = if (dragging) drag else animatedDrag
                    if (landscape) IntOffset(distance.roundToInt(), 0) else IntOffset(0, distance.roundToInt())
                }.shadow(12.dp, shape, clip = false).clip(shape).hudPanel(colors.surface, colors.bg).semantics { paneTitle = drawerTitle }.blockHudTouches()) {
                    if (landscape) {
                        Box(Modifier.align(Alignment.CenterStart).fillMaxHeight().width(1.dp).background(colors.border))
                        Box(Modifier.fillMaxSize()) {
                            DrawerContents(header, content)
                            Box(Modifier.align(Alignment.CenterStart).size(14.dp, 72.dp).pointerInput(threshold) {
                                detectHorizontalDragGestures(
                                    onDragStart = { dragging = true },
                                    onDragEnd = ::finishDrag,
                                    onDragCancel = ::cancelDrag,
                                ) { change, delta ->
                                    change.consume()
                                    drag = (drag + delta).coerceAtLeast(0f)
                                }
                            }, contentAlignment = Alignment.Center) {
                                Box(Modifier.size(3.dp, 28.dp).background(colors.border, CircleShape))
                            }
                        }
                    } else {
                        Box(Modifier.align(Alignment.TopCenter).fillMaxWidth().height(1.dp).background(colors.border))
                        Column(Modifier.fillMaxWidth()) {
                            Box(Modifier.fillMaxWidth().pointerInput(threshold) {
                                detectVerticalDragGestures(
                                    onDragStart = { dragging = true },
                                    onDragEnd = ::finishDrag,
                                    onDragCancel = ::cancelDrag,
                                ) { change, delta ->
                                    change.consume()
                                    drag = (drag + delta).coerceAtLeast(0f)
                                }
                            }.padding(top = 10.dp, bottom = 4.dp), contentAlignment = Alignment.Center) {
                                Box(Modifier.size(36.dp, 4.dp).background(colors.border, CircleShape))
                            }
                            DrawerContents(header, content)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DrawerContents(header: @Composable ColumnScope.() -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Column(Modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 12.dp), content = header)
        HudDivider(1.dp, XDeskColors.border)
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
            content = content,
        )
    }
}

// Video stays on its own SurfaceView. Cache one translucent Zinc gradient per
// panel size and never sample the video or allocate a per-frame blur buffer.
private fun Modifier.hudPanel(top: Color, bottom: Color) = drawWithCache {
    val tint = Brush.verticalGradient(listOf(top, bottom))
    onDrawBehind { drawRect(tint) }
}

@Composable
private fun HudScrim(alpha: Float, onDismiss: () -> Unit) {
    Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = alpha))
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, onClick = onDismiss))
}

private fun Modifier.blockHudTouches() = pointerInput(Unit) {
    awaitPointerEventScope { while (true) awaitPointerEvent() }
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
    val width by animateDpAsState(if (idle) 22.dp else 40.dp,
        tween(MotionTokens.controlMs, easing = MotionTokens.ease), label = "hud width")
    val opacity by animateFloatAsState(if (idle) .44f else .72f,
        tween(MotionTokens.controlMs, easing = MotionTokens.ease), label = "hud opacity")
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
    val colors = XDeskColors
    val outline = if (modifiersLatched) colors.online.copy(alpha = .85f) else colors.text.copy(alpha = .14f)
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
                            x = (x + delta.x).coerceIn(0f, maxX)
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
            .clip(shape).background(colors.surface.copy(alpha = opacity)).border(1.dp, outline, shape),
        contentAlignment = Alignment.Center,
    ) {
        if (idle) Box(Modifier.size(3.dp, 18.dp).background(colors.text.copy(alpha = .52f), RoundedCornerShape(50)))
        else Canvas(Modifier.size(18.dp)) {
            fun ribbon(points: FloatArray) = Path().apply {
                moveTo(points[0] * this@Canvas.size.width / 24, points[1] * this@Canvas.size.height / 24)
                for (i in 2 until points.size step 2) {
                    lineTo(points[i] * this@Canvas.size.width / 24, points[i + 1] * this@Canvas.size.height / 24)
                }
                close()
            }
            drawPath(ribbon(floatArrayOf(4.6f, 5.2f, 8.4f, 5.2f, 19.4f, 18.8f, 15.6f, 18.8f)), colors.text.copy(alpha = .42f))
            val front = ribbon(floatArrayOf(15.6f, 5.2f, 19.4f, 5.2f, 8.4f, 18.8f, 4.6f, 18.8f))
            drawPath(front, colors.text.copy(alpha = .86f))
            drawPath(front, colors.text.copy(alpha = .38f), style = Stroke(.5.dp.toPx()))
        }
    }
}

private val LocalHudForeground = staticCompositionLocalOf { Color.Unspecified }

@Composable
internal fun HudText(
    text: String, modifier: Modifier = Modifier, color: Color = Color.Unspecified,
    fontSize: TextUnit = 13.sp, fontWeight: FontWeight? = null, fontFamily: FontFamily? = null,
    lineHeight: TextUnit = 1.35.em, maxLines: Int = Int.MAX_VALUE,
    overflow: TextOverflow = TextOverflow.Clip,
) {
    val inherited = LocalHudForeground.current
    val textColor = when {
        color != Color.Unspecified -> color
        inherited != Color.Unspecified -> inherited
        else -> XDeskColors.text
    }
    BasicText(
        text = text,
        modifier = modifier,
        style = TextStyle(
            color = textColor,
            fontSize = fontSize,
            fontWeight = fontWeight,
            fontFamily = fontFamily,
            letterSpacing = 0.sp,
            lineHeight = lineHeight,
        ),
        maxLines = maxLines,
        overflow = overflow,
    )
}

@Composable
internal fun HudIcon(icon: ImageVector, contentDescription: String?, modifier: Modifier, tint: Color) {
    Image(icon, contentDescription, modifier, colorFilter = ColorFilter.tint(tint))
}

@Composable
private fun HudDivider(height: Dp, color: Color) {
    Box(Modifier.fillMaxWidth().height(height).background(color))
}

@Composable
private fun ShadcnGroupCard(content: @Composable ColumnScope.() -> Unit) {
    val shape = RoundedCornerShape(8.dp)
    Column(
        Modifier.fillMaxWidth().clip(shape).background(XDeskColors.surface).border(1.dp, XDeskColors.border, shape),
        content = content,
    )
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ShadcnActionButton(
    modifier: Modifier = Modifier, active: Boolean = false, enabled: Boolean = true,
    onClick: () -> Unit, onLongClick: (() -> Unit)? = null,
    fill: Color? = null, foreground: Color? = null, shape: RoundedCornerShape = RoundedCornerShape(8.dp),
    height: Dp = 30.dp, padding: PaddingValues = PaddingValues(horizontal = 8.dp),
    content: @Composable RowScope.() -> Unit,
) {
    val colors = XDeskColors
    val textColor = if (!enabled) colors.muted else foreground ?: if (active) colors.onPrimary else colors.text
    val border = when {
        active || fill == Color.Transparent -> Color.Transparent
        fill == colors.dangerSurface -> colors.danger.copy(alpha = .35f)
        else -> colors.border
    }
    CompositionLocalProvider(LocalHudForeground provides textColor) {
        Row(modifier.heightIn(min = height).clip(shape)
            .background(fill ?: if (active) colors.primary else colors.surface)
            .border(1.dp, border, shape)
            .combinedClickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
                role = Role.Button, enabled = enabled, onClick = onClick, onLongClick = onLongClick)
            .padding(padding),
            horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically,
            content = content)
    }
}

@Composable
private fun Tile(icon: ImageVector, label: String) {
    Column(horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterVertically)) {
        HudIcon(icon, null, Modifier.size(18.dp), tint = LocalHudForeground.current)
        HudText(label, fontSize = 11.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun SettingDivider() {
    HudDivider(1.dp, XDeskColors.border)
}

@Composable
private fun MouseSettings(
    mouseMode: String, onMouseMode: (String) -> Unit,
    cursorMode: String, onCursorMode: (String) -> Unit,
) {
    val colors = XDeskColors
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        HudText(msgText(R.string.smart_mouse), fontWeight = FontWeight.Medium)
        ZincOptionRow(options = smartMouseOptions(), selected = mouseMode, onSelect = onMouseMode)
        HudText(msgText(R.string.smart_mouse_hint), color = colors.muted, fontSize = 12.sp)
        HudText(msgText(R.string.cursor_mode), fontWeight = FontWeight.Medium)
        ZincOptionRow(
            options = listOf(
                "local" to msgText(R.string.cursor_local),
                "remote" to msgText(R.string.cursor_remote),
                "hidden" to msgText(R.string.cursor_hidden),
            ),
            selected = cursorMode,
            onSelect = onCursorMode,
        )
        if (cursorMode == "remote") {
            HudText(msgText(R.string.cursor_remote_hint), color = colors.muted, fontSize = 12.sp)
        }
    }
}

@Composable
private fun SettingRow(icon: ImageVector, label: String, onClick: () -> Unit, value: String? = null, checked: Boolean? = null) {
    val colors = XDeskColors
    val interaction = remember { MutableInteractionSource() }
    val action = if (checked == null) Modifier.clickable(interactionSource = interaction, indication = null, onClick = onClick)
        else Modifier.toggleable(value = checked, interactionSource = interaction, indication = null,
            role = Role.Switch, onValueChange = { onClick() })
    Row(Modifier.fillMaxWidth().height(44.dp).then(action).padding(horizontal = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        HudIcon(icon, null, Modifier.size(16.dp), tint = colors.muted)
        HudText(label, Modifier.weight(1f), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (checked != null) {
            ZincSwitch(checked)
        } else {
            value?.let { HudText(it, color = colors.muted, fontSize = 12.sp) }
            HudIcon(StreamHudIcons.ChevronRight, null, Modifier.size(14.dp), tint = colors.muted)
        }
    }
}

@Composable
private fun DisplayPanelOverlay(onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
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
private fun DisplayModePanel(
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
        ShadcnActionButton(height = 32.dp, fill = Color.Transparent, onClick = onBack) {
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
