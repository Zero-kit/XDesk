package com.xdesk.mobile.stream

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.streamFrameRateOptions
import com.xdesk.mobile.ui.streamQualityLabel
import com.xdesk.mobile.ui.streamQualityOptions
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import android.content.res.Configuration
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay

@Composable
internal fun StreamHudOverlay(state: StreamHudState, actions: StreamHudActions) {
    val (
        deviceName,
        deviceOs,
        statusText,
        statsText,
        hudStatsText,
        prefs,
        canReconnect,
        capturing,
        displayBusy,
        streamQuality,
        sourceVideoSpec,
        chromaChecked,
        showMetrics,
        toolbarVisible,
        touchMode,
        fixedViewOnly,
        zoomScale,
        audioOn,
        canSetOrientation,
        cursorSizePercent,
        keyLayoutName,
        virtualMouseOpen,
        keyboardDialogOpen,
        latchedMods,
        shortcutsJSON,
        clipboardAvailable,
        cursorMode,
        displayTabs,
    ) = state
    val (
        onReconnect,
        onRefreshStream,
        onScreenshot,
        onQuality,
        onFpsCap,
        onToggleChroma,
        onFabPosition,
        onMousePosition,
        onDisplayCommand,
        onSelectTouchMode,
        onResetZoom,
        onToggleMod,
        onTapKey,
        onShortcut,
        onTypeClipboard,
        onToggleClipboard,
        onOpenKeyboard,
        onCloseKeyboard,
        onSubmitText,
        onToggleVirtualMouse,
        onSmartMouseMode,
        onCursorMode,
        onKeyLayout,
        onCursorSize,
        onSelectDisplay,
        onToggleOrientation,
        onToggleAudio,
        onToggleMetrics,
        onShowToolbar,
        onHideToolbar,
        onDisconnect,
        onVirtualMouseDrag,
        onVirtualMouseClick,
        onVirtualMouseWheel,
    ) = actions
    val colors = XDeskColors
    val viewOnly = touchMode == "view"
    val density = LocalDensity.current
    val landscape = LocalConfiguration.current.orientation == Configuration.ORIENTATION_LANDSCAPE
    val connected = statusText.isEmpty() && !canReconnect
    val controlling = connected && !viewOnly && !fixedViewOnly
    val access = remember(deviceOs, controlling, displayTabs) {
        DisplayAccess(deviceOs, controlling, displayTabs)
    }
    var showCreate by remember { mutableStateOf(false) }
    var manageId by remember { mutableStateOf<Long?>(null) }
    var confirmRemove by remember { mutableStateOf<Long?>(null) }
    var confirmDisconnect by remember { mutableStateOf(false) }
    var qualityMenuOpen by remember(toolbarVisible) { mutableStateOf(false) }
    var fpsMenuOpen by remember(toolbarVisible) { mutableStateOf(false) }
    val managed = displayTabs.firstOrNull { it.id == manageId && access.manageable(it) }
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
    val removing = displayTabs.firstOrNull { it.id == confirmRemove && access.removable(it) }

    LaunchedEffect(toolbarVisible, access) {
        if (!toolbarVisible || !access.canCreate) showCreate = false
        if (!toolbarVisible || managed == null) manageId = null
        if (!toolbarVisible || removing == null) confirmRemove = null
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
            if (controlling && virtualMouseOpen) {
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
                ShadcnActionButton(fill = colors.dangerSurface, foreground = colors.danger,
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
                                    val canManage = access.manageable(tab)
                                    Row(
                                        Modifier.clip(RoundedCornerShape(8.dp))
                                            .background(if (tab.active) colors.primary else Color.Transparent),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        ShadcnActionButton(enabled = connected, active = tab.active, fill = Color.Transparent, foreground = if (tab.active) colors.onPrimary else colors.muted, onClick = {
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
                                                onClick = { manageId = tab.id }, padding = PaddingValues(0.dp)) {
                                                HudIcon(StreamHudIcons.Ellipsis, null, Modifier.size(14.dp), tint = LocalHudForeground.current.copy(alpha = .75f))
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        if (access.canCreate) {
                            val addLabel = msgText(R.string.stream_add_display)
                            ShadcnActionButton(enabled = !displayBusy, onClick = { showCreate = true },
                                modifier = Modifier.semantics { contentDescription = addLabel },
                                shape = RoundedCornerShape(8.dp), padding = PaddingValues(0.dp)) {
                                if (displayBusy) HudText("…") else HudIcon(StreamHudIcons.Plus, null, Modifier.size(18.dp), tint = LocalHudForeground.current)
                            }
                        } else if (access.canExtendMac) {
                            ShadcnActionButton(enabled = !displayBusy, onClick = {
                                onDisplayCommand("display.extend", 0, null)
                                onHideToolbar()
                            }) { HudText(msgText(R.string.wireless_display)) }
                        }
                    }
                    Row(Modifier.fillMaxWidth().padding(horizontal = 2.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        val hint = if (displayTabs.any(access::manageable)) msgText(R.string.stream_display_gesture_hint) else ""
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
                            foreground = if (selected) colors.onPrimary else colors.muted,
                            padding = PaddingValues(horizontal = 3.dp), onClick = { if (!selected) onSelectTouchMode(value) }) {
                            HudIcon(icon, null, Modifier.size(13.dp), tint = LocalHudForeground.current)
                            Spacer(Modifier.width(4.dp))
                            HudText(msgText(label), Modifier.weight(1f, fill = false), fontSize = 11.sp,
                                fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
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

            if (controlling) HudActionRows(HudTileGrid) {
                ShadcnActionButton(modifier = Modifier.weight(1f), height = 58.dp, onClick = { onHideToolbar(); onOpenKeyboard() }) {
                    Tile(StreamHudIcons.Keyboard, msgText(R.string.keyboard))
                }
                ShadcnActionButton(active = audioOn, modifier = Modifier.weight(1f), height = 58.dp, onClick = onToggleAudio) {
                    Tile(if (audioOn) StreamHudIcons.Volume2 else StreamHudIcons.VolumeX,
                        msgText(if (audioOn) R.string.sound_on else R.string.muted))
                }
                ShadcnActionButton(modifier = Modifier.weight(1f), height = 58.dp, onClick = { onTypeClipboard(); onHideToolbar() }) {
                    Tile(StreamHudIcons.ClipboardPaste, msgText(R.string.stream_tile_paste))
                }
                ShadcnActionButton(modifier = Modifier.weight(1f), height = 58.dp, active = virtualMouseOpen, onClick = { onToggleVirtualMouse(); onHideToolbar() }) {
                    Tile(StreamHudIcons.Mouse, msgText(R.string.stream_tile_virtual_mouse))
                }
            }
            if (controlling) Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                HudText(msgText(R.string.stream_shortcut_keys), Modifier.padding(horizontal = 2.dp),
                    color = colors.muted, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                HudActionRows(HudKeyGrid) {
                    listOf("Ctrl" to 0x11, (if (access.mac) "Opt" else "Alt") to 0x12,
                        "Shift" to 0x10, access.metaKey to 0x5B).forEach { (label, code) ->
                        ShadcnActionButton(active = code in latchedMods, modifier = Modifier.weight(1f), shape = RoundedCornerShape(6.dp), onClick = { onToggleMod(code) }) {
                            HudText(label, fontSize = HudKeyGrid.fontSize, fontWeight = FontWeight.Medium, fontFamily = FontFamily.Monospace, maxLines = 1)
                        }
                    }
                    listOf("Esc" to 0x1B, "Tab" to 0x09, "Del" to 0x2E, "Enter" to 0x0D).forEach { (label, code) ->
                        ShadcnActionButton(modifier = Modifier.weight(1f), shape = RoundedCornerShape(6.dp), onClick = { onTapKey(code) }) {
                            HudText(label, fontSize = HudKeyGrid.fontSize, fontWeight = FontWeight.Medium, fontFamily = FontFamily.Monospace, maxLines = 1)
                        }
                    }
                }
                if (toolbarVisible) HostShortcuts(shortcutsJSON, onShortcut)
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
                    if (!controlling) {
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
                    if (connected) {
                        SettingDivider()
                        SettingRow(StreamHudIcons.RefreshCw, msgText(R.string.refresh_stream), onRefreshStream, showChevron = false)
                        SettingDivider()
                        SettingRow(StreamHudIcons.Camera, msgText(R.string.stream_capture), onScreenshot, showChevron = false, enabled = !capturing)
                    }
                    if (controlling) {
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

        if (toolbarVisible && ((showCreate && access.canCreate) || managed != null)) {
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
                    onRemove = if (!create && managed != null && access.removable(managed) && !displayBusy) {
                        { confirmRemove = managed.id }
                    } else null,
                    busy = displayBusy,
                )
            }
        }

        if (controlling && keyboardDialogOpen) ImeKeyboardBridge(onSubmitText = onSubmitText, onTapKey = onTapKey, onClose = onCloseKeyboard)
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
            toolbarVisible && removing != null -> ZincDialog(
                title = msgText(R.string.stream_remove_display),
                confirmText = msgText(R.string.stream_remove_display),
                confirmEnabled = !displayBusy,
                onDismiss = { confirmRemove = null },
                onConfirm = {
                    onDisplayCommand("display.remove", removing.id, null)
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
