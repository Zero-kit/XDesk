package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import com.xdesk.mobile.ui.theme.MotionTokens
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.core.tween
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.VolumeOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material.icons.filled.ContentPasteGo
import androidx.compose.material.icons.filled.DashboardCustomize
import androidx.compose.material.icons.filled.Keyboard
import androidx.compose.material.icons.filled.Monitor
import androidx.compose.material.icons.filled.Mouse
import androidx.compose.material.icons.filled.PhoneDisabled
import androidx.compose.material.icons.filled.ScreenRotation
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material.icons.filled.TouchApp
import androidx.compose.material.icons.filled.ZoomOutMap
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.*
import kotlin.math.roundToInt

/**
 * Native mobile in-session HUD using a draggable edge-snapping FAB + grouped Material 3
 * ModalBottomSheet instead of a Web-style permanent bottom chip strip.
 * Virtual mouse and immersive IME keyboard live in VirtualMouseOverlay.kt & ImeKeyboardBridge.kt.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun StreamHudOverlay(
    deviceName: String = "",
    deviceOs: String,
    statusText: String,
    statsText: String,
    showMetrics: Boolean,
    toolbarVisible: Boolean,
    touchMode: String,
    zoomScale: Float,
    audioOn: Boolean,
    isPortrait: Boolean,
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
    onExtend: () -> Unit,
    displayTabs: List<DisplayTab>,
    onSelectDisplay: (Long) -> Unit,
    onToggleOrientation: () -> Unit,
    onToggleAudio: () -> Unit,
    onToggleMetrics: () -> Unit,
    onShowToolbar: () -> Unit = {},
    onHideToolbar: () -> Unit,
    onDisconnect: () -> Unit,
    onVirtualMouseDrag: (dx: Float, dy: Float) -> Unit,
    onVirtualMouseClick: (btn: Int) -> Unit,
    onVirtualMouseWheel: (dy: Int) -> Unit,
) {
    val remoteIsMac = deviceOs.lowercase().contains("mac") || deviceOs.lowercase().contains("darwin")
    val density = LocalDensity.current

    BoxWithConstraints(modifier = Modifier.fillMaxSize()) {
        val containerW = with(density) { maxWidth.toPx() }
        val containerH = with(density) { maxHeight.toPx() }
        val fabSizePx = with(density) { 46.dp.toPx() }
        val marginPx = with(density) { 12.dp.toPx() }

        var targetX by remember { mutableStateOf(marginPx) }
        var targetY by remember { mutableStateOf((containerH * 0.42f).coerceAtLeast(marginPx)) }
        var isDragging by remember { mutableStateOf(false) }

        LaunchedEffect(containerW, containerH) {
            val maxX = (containerW - fabSizePx - marginPx).coerceAtLeast(marginPx)
            val maxY = (containerH - fabSizePx - marginPx).coerceAtLeast(marginPx)
            targetX = if (targetX < containerW * 0.5f) marginPx else maxX
            targetY = targetY.coerceIn(marginPx, maxY)
        }

        val animX by animateFloatAsState(
            targetValue = targetX,
            animationSpec = spring(stiffness = Spring.StiffnessMediumLow, dampingRatio = 0.78f),
            label = "fabX",
        )
        val animY by animateFloatAsState(
            targetValue = targetY,
            animationSpec = spring(stiffness = Spring.StiffnessMediumLow, dampingRatio = 0.85f),
            label = "fabY",
        )

        // Connection / error status overlay
        if (statusText.isNotEmpty()) {
            Surface(
                modifier = Modifier.align(Alignment.Center),
                shape = RoundedCornerShape(10.dp),
                color = ZincSurface.copy(alpha = 0.90f),
                border = BorderStroke(1.dp, ZincBorder),
            ) {
                Text(
                    statusText,
                    color = ZincText,
                    fontSize = 13.sp,
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
                )
            }
        }

        // Top-left compact telemetry pill
        AnimatedVisibility(
            visible = showMetrics && statsText.isNotEmpty(),
            modifier = Modifier.align(Alignment.TopStart),
            enter = fadeIn(tween(MotionTokens.panelMs, easing = MotionTokens.ease)) +
                scaleIn(tween(MotionTokens.panelMs, easing = MotionTokens.ease), initialScale = MotionTokens.panelScale),
            exit = fadeOut(tween(MotionTokens.controlMs)),
        ) {
            Surface(
                modifier = Modifier.padding(10.dp),
                shape = RoundedCornerShape(6.dp),
                color = ZincSurface.copy(alpha = 0.80f),
                border = BorderStroke(1.dp, ZincBorder),
            ) {
                Text(
                    statsText,
                    color = ZincText,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                )
            }
        }

        // Floating virtual mouse (VirtualMouseOverlay.kt)
        if (virtualMouseOpen) {
            FloatingVirtualMouse(
                onDrag = onVirtualMouseDrag,
                onClickBtn = onVirtualMouseClick,
                onWheel = onVirtualMouseWheel,
            )
        }

        // Draggable edge-snapping floating menu button (FAB)
        if (!toolbarVisible) {
            Surface(
                onClick = onShowToolbar,
                modifier = Modifier
                    .offset {
                        IntOffset(
                            (if (isDragging) targetX else animX).roundToInt(),
                            (if (isDragging) targetY else animY).roundToInt(),
                        )
                    }
                    .size(46.dp)
                    .shadow(6.dp, CircleShape)
                    .pointerInput(containerW, containerH) {
                        detectDragGestures(
                            onDragStart = { isDragging = true },
                            onDragEnd = {
                                isDragging = false
                                val maxX = (containerW - fabSizePx - marginPx).coerceAtLeast(marginPx)
                                targetX = if (targetX + fabSizePx / 2f < containerW / 2f) marginPx else maxX
                            },
                            onDragCancel = { isDragging = false },
                            onDrag = { change, dragAmount ->
                                change.consume()
                                val maxX = (containerW - fabSizePx - marginPx).coerceAtLeast(marginPx)
                                val maxY = (containerH - fabSizePx - marginPx).coerceAtLeast(marginPx)
                                targetX = (targetX + dragAmount.x).coerceIn(marginPx, maxX)
                                targetY = (targetY + dragAmount.y).coerceIn(marginPx, maxY)
                            },
                        )
                    },
                shape = CircleShape,
                color = ZincSurface.copy(alpha = 0.78f),
                border = BorderStroke(
                    1.dp,
                    if (latchedMods.isNotEmpty()) OnlineGreen.copy(alpha = 0.75f) else ZincBorder.copy(alpha = 0.9f),
                ),
            ) {
                Box(contentAlignment = Alignment.Center) {
                    Icon(
                        Icons.Default.DashboardCustomize,
                        contentDescription = msgText(R.string.open_controls),
                        tint = if (latchedMods.isNotEmpty()) OnlineGreen else ZincText,
                        modifier = Modifier.size(20.dp),
                    )
                    if (statusText.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopEnd)
                                .padding(9.dp)
                                .size(6.dp)
                                .background(OnlineGreen, CircleShape),
                        )
                    }
                }
            }
        }

        // Material 3 Modal Bottom Sheet with grouped mobile controls
        if (toolbarVisible) {
            val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
            ModalBottomSheet(
                onDismissRequest = onHideToolbar,
                sheetState = sheetState,
                containerColor = ZincSurface,
                contentColor = ZincText,
                shape = RoundedCornerShape(topStart = 22.dp, topEnd = 22.dp),
                dragHandle = {
                    Box(
                        modifier = Modifier
                            .padding(top = 10.dp, bottom = 6.dp)
                            .width(36.dp)
                            .height(4.dp)
                            .background(ZincBorder, CircleShape),
                    )
                },
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp)
                        .verticalScroll(rememberScrollState())
                        .padding(bottom = 20.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                PulseOnlineDot(color = OnlineGreen, active = statusText.isEmpty(), dotSize = 6.dp)
                                Text(
                                    deviceName.ifBlank { msgText(R.string.remote_desktop) },
                                    color = ZincText,
                                    fontSize = 15.sp,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (statsText.isNotEmpty()) {
                                Text(
                                    statsText,
                                    color = ZincMuted,
                                    fontSize = 11.sp,
                                    fontFamily = FontFamily.Monospace,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }

                        Button(
                            onClick = {
                                onHideToolbar()
                                onDisconnect()
                            },
                            colors = ButtonDefaults.buttonColors(
                                containerColor = DangerRed.copy(alpha = 0.16f),
                                contentColor = DangerRed,
                            ),
                            border = BorderStroke(1.dp, DangerRed.copy(alpha = 0.35f)),
                            shape = RoundedCornerShape(10.dp),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            Icon(Icons.Default.PhoneDisabled, contentDescription = null, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(5.dp))
                            Text(msgText(R.string.disconnect), fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                        }
                    }

                    if (displayTabs.size > 1) {
                        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            displayTabs.forEachIndexed { index, tab ->
                                val name = tab.name.ifBlank { "${msgText(R.string.display)} ${index + 1}" }
                                val tint = if (tab.active) OnlineGreen else ZincText
                                val tip = buildString {
                                    append(name)
                                    if (tab.width > 0 && tab.height > 0) append(" · ${tab.width}×${tab.height}")
                                    if (tab.hz > 0) append("@${tab.hz}Hz")
                                    if (tab.main) append(" · " + msgText(R.string.display_primary))
                                    if (tab.virtual) append(" · " + msgText(R.string.display_virtual))
                                }
                                key(tab.id) {
                                    TooltipBox(
                                        positionProvider = TooltipDefaults.rememberPlainTooltipPositionProvider(),
                                        tooltip = { PlainTooltip { Text(tip) } },
                                        state = rememberTooltipState(),
                                    ) {
                                        HudSurface(tab.active, Modifier.height(40.dp), onClick = {
                                            onHideToolbar()
                                            if (!tab.active) onSelectDisplay(tab.id)
                                        }) {
                                            Row(Modifier.padding(horizontal = 12.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                                Icon(Icons.Default.Monitor, null, Modifier.size(16.dp), tint = tint)
                                                if (tab.main) Text("★", color = WarnAmber, fontSize = 12.sp)
                                                if (tab.virtual) {
                                                    Surface(
                                                        shape = CircleShape,
                                                        color = tint.copy(alpha = 0.08f),
                                                        border = BorderStroke(1.dp, tint.copy(alpha = 0.28f)),
                                                    ) {
                                                        Box(Modifier.sizeIn(minWidth = 16.dp, minHeight = 16.dp),
                                                            contentAlignment = Alignment.Center) {
                                                            Text("V", color = tint, fontFamily = FontFamily.Monospace,
                                                                fontSize = 10.sp, lineHeight = 12.sp)
                                                        }
                                                    }
                                                }
                                                Text(name, Modifier.widthIn(max = 155.dp), color = tint,
                                                    fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            HudTile(icon = Icons.Default.DashboardCustomize, label = msgText(R.string.virtual_keys), active = false,
                                modifier = Modifier.weight(1f), onClick = onKeyLayout)
                            HudTile(icon = Icons.Default.Mouse, label = msgText(R.string.pointer_size), active = false,
                                modifier = Modifier.weight(1f), onClick = onCursorSize)
                            HudTile(icon = Icons.Default.Monitor, label = msgText(R.string.wireless_display), active = false,
                                modifier = Modifier.weight(1f), onClick = onExtend)
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            HudTile(
                                icon = Icons.Default.TouchApp,
                                label = if (touchMode == "trackpad") msgText(R.string.trackpad) else msgText(R.string.direct_touch),
                                active = touchMode == "direct",
                                modifier = Modifier.weight(1f),
                                onClick = onToggleTouchMode,
                            )
                            HudTile(
                                icon = Icons.Default.Mouse,
                                label = msgText(R.string.pointer),
                                active = virtualMouseOpen,
                                modifier = Modifier.weight(1f),
                                onClick = {
                                    onToggleVirtualMouse()
                                    onHideToolbar()
                                },
                            )
                            HudTile(
                                icon = Icons.Default.ScreenRotation,
                                label = if (isPortrait) msgText(R.string.landscape) else msgText(R.string.portrait),
                                active = isPortrait,
                                modifier = Modifier.weight(1f),
                                onClick = {
                                    onToggleOrientation()
                                    onHideToolbar()
                                },
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            HudTile(
                                icon = if (audioOn) Icons.AutoMirrored.Filled.VolumeUp else Icons.AutoMirrored.Filled.VolumeOff,
                                label = if (audioOn) msgText(R.string.sound_on) else msgText(R.string.muted),
                                active = audioOn,
                                modifier = Modifier.weight(1f),
                                onClick = onToggleAudio,
                            )
                            HudTile(
                                icon = Icons.Default.Speed,
                                label = msgText(R.string.stats),
                                active = showMetrics,
                                modifier = Modifier.weight(1f),
                                onClick = onToggleMetrics,
                            )
                            HudTile(
                                icon = Icons.Default.Keyboard,
                                label = msgText(R.string.keyboard),
                                active = false,
                                modifier = Modifier.weight(1f),
                                onClick = {
                                    onHideToolbar()
                                    onOpenKeyboard()
                                },
                            )
                            if (zoomScale > 1.01f) {
                                HudTile(
                                    icon = Icons.Default.ZoomOutMap,
                                    label = msgText(R.string.reset_zoom, zoomScale),
                                    active = true,
                                    modifier = Modifier.weight(1f),
                                    onClick = onResetZoom,
                                )
                            } else {
                                HudTile(
                                    icon = Icons.Default.ContentPasteGo,
                                    label = msgText(R.string.type_clipboard),
                                    active = false,
                                    modifier = Modifier.weight(1f),
                                    onClick = {
                                        onTypeClipboard()
                                        onHideToolbar()
                                    },
                                )
                            }
                        }
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(msgText(R.string.key_combinations_and_shortcuts), color = ZincMuted, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            ModKeyPill("Ctrl", latchedMods.contains(0x11), Modifier.weight(1f)) { onToggleMod(0x11) }
                            ModKeyPill(if (remoteIsMac) "Opt" else "Alt", latchedMods.contains(0x12), Modifier.weight(1f)) { onToggleMod(0x12) }
                            ModKeyPill("Shift", latchedMods.contains(0x10), Modifier.weight(1f)) { onToggleMod(0x10) }
                            ModKeyPill(if (remoteIsMac) "⌘" else "Win", latchedMods.contains(0x5B), Modifier.weight(1f)) { onToggleMod(0x5B) }
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            ModKeyPill("Esc", false, Modifier.weight(1f)) { onTapKey(0x1B) }
                            ModKeyPill("Tab", false, Modifier.weight(1f)) { onTapKey(0x09) }
                            ModKeyPill("Del", false, Modifier.weight(1f)) { onTapKey(0x2E) }
                            ModKeyPill("Enter", false, Modifier.weight(1f)) { onTapKey(0x0D) }
                        }
                    }
                }
            }
        }

        // Direct immersive IME keyboard bridge (ImeKeyboardBridge.kt)
        if (keyboardDialogOpen) {
            ImeKeyboardBridge(
                onSubmitText = onSubmitText,
                onTapKey = onTapKey,
                onClose = onCloseKeyboard,
            )
        }
    }
}

@Composable
private fun HudSurface(
    active: Boolean,
    modifier: Modifier,
    onClick: () -> Unit,
    content: @Composable () -> Unit,
) {
    val interactions = remember { MutableInteractionSource() }
    val pressed by interactions.collectIsPressedAsState()
    val scale by animateFloatAsState(
        if (pressed) MotionTokens.pressedScale else 1f,
        tween(if (pressed) MotionTokens.pressMs / 3 else MotionTokens.pressMs, easing = MotionTokens.ease),
        label = "hudPress",
    )
    val background by animateColorAsState(
        if (active) OnlineGreen.copy(alpha = 0.16f) else ZincSurfaceSubtle,
        tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "hudBackground",
    )
    val border by animateColorAsState(
        if (active) OnlineGreen.copy(alpha = 0.50f) else ZincBorder,
        tween(MotionTokens.controlMs, easing = MotionTokens.ease),
        label = "hudBorder",
    )
    Surface(
        onClick = onClick,
        interactionSource = interactions,
        modifier = modifier.graphicsLayer { scaleX = scale; scaleY = scale },
        shape = RoundedCornerShape(10.dp),
        color = background,
        border = BorderStroke(1.dp, border),
        content = content,
    )
}

@Composable
private fun HudTile(
    icon: ImageVector,
    label: String,
    active: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    HudSurface(active, modifier.heightIn(min = 58.dp), onClick) {
        Column(
            modifier = Modifier.padding(horizontal = 4.dp, vertical = 8.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterVertically),
        ) {
            Icon(
                icon,
                contentDescription = label,
                tint = if (active) OnlineGreen else ZincText,
                modifier = Modifier.size(18.dp),
            )
            Text(
                label,
                color = if (active) OnlineGreen else ZincMuted,
                fontSize = 11.sp,
                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
                maxLines = 2,
                textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun ModKeyPill(
    label: String,
    active: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    HudSurface(active, modifier.height(38.dp), onClick) {
        Box(contentAlignment = Alignment.Center) {
            Text(
                label,
                color = if (active) OnlineGreen else ZincText,
                fontSize = 12.sp,
                fontFamily = FontFamily.Monospace,
                fontWeight = FontWeight.Medium,
            )
        }
    }
}

data class DisplayTab(
    val id: Long, val name: String, val active: Boolean,
    val main: Boolean, val virtual: Boolean,
    val width: Int, val height: Int, val hz: Int,
)
