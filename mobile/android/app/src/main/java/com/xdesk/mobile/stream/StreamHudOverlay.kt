package com.xdesk.mobile.stream

import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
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
import androidx.compose.ui.graphics.Color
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
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.truncate

/**
 * Native mobile in-session HUD using a draggable edge-snapping FAB + grouped Material 3
 * ModalBottomSheet (modeled after AnyDesk / DeskIn / Material 3 best practices) instead of a
 * Web-style permanent bottom chip strip.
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
    onCycleDisplay: () -> Unit,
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
            // Keep snapped to nearest side on orientation change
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
        if (showMetrics && statsText.isNotEmpty()) {
            Surface(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(10.dp),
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

        // Floating virtual mouse (shown only when explicitly enabled)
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
                        contentDescription = "打开控制菜单",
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
                        .padding(bottom = 20.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    // Header: device name + live stats + Disconnect button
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
                                    deviceName.ifBlank { "远程桌面" },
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
                            Text("断开", fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                        }
                    }

                    // Quick Action Tile Grid (2 rows x 4 columns, thumb-friendly >= 48dp)
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            HudTile(
                                icon = Icons.Default.TouchApp,
                                label = if (touchMode == "trackpad") "触控板" else "直触",
                                active = touchMode == "trackpad",
                                modifier = Modifier.weight(1f),
                                onClick = onToggleTouchMode,
                            )
                            HudTile(
                                icon = Icons.Default.Mouse,
                                label = "浮鼠",
                                active = virtualMouseOpen,
                                modifier = Modifier.weight(1f),
                                onClick = {
                                    onToggleVirtualMouse()
                                    onHideToolbar()
                                },
                            )
                            HudTile(
                                icon = Icons.Default.Monitor,
                                label = "切屏",
                                active = false,
                                modifier = Modifier.weight(1f),
                                onClick = onCycleDisplay,
                            )
                            HudTile(
                                icon = Icons.Default.ScreenRotation,
                                label = if (isPortrait) "横屏" else "竖屏",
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
                                label = if (audioOn) "声音开" else "已静音",
                                active = audioOn,
                                modifier = Modifier.weight(1f),
                                onClick = onToggleAudio,
                            )
                            HudTile(
                                icon = Icons.Default.Speed,
                                label = "监控",
                                active = showMetrics,
                                modifier = Modifier.weight(1f),
                                onClick = onToggleMetrics,
                            )
                            HudTile(
                                icon = Icons.Default.Keyboard,
                                label = "软键盘",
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
                                    label = String.format("重置 %.1f×", zoomScale),
                                    active = true,
                                    modifier = Modifier.weight(1f),
                                    onClick = onResetZoom,
                                )
                            } else {
                                HudTile(
                                    icon = Icons.Default.ContentPasteGo,
                                    label = "键入剪贴",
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

                    // Grouped Keyboard Shortcuts & Latchable Modifiers
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("组合键与快捷键", color = ZincMuted, fontSize = 11.sp, fontWeight = FontWeight.Medium)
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

        // Text input modal dialog
        if (keyboardDialogOpen) {
            var text by remember { mutableStateOf("") }
            AlertDialog(
                onDismissRequest = onCloseKeyboard,
                containerColor = ZincSurface,
                title = { Text("发送文字至远端", color = ZincText, fontSize = 15.sp, fontWeight = FontWeight.SemiBold) },
                text = {
                    OutlinedTextField(
                        value = text,
                        onValueChange = { text = it },
                        placeholder = { Text("支持中英文，通过模拟键入发送") },
                        singleLine = true,
                    )
                },
                confirmButton = {
                    Button(onClick = {
                        if (text.isNotEmpty()) onSubmitText(text)
                        onCloseKeyboard()
                    }) { Text("键入") }
                },
                dismissButton = {
                    TextButton(onClick = onCloseKeyboard) { Text("取消") }
                },
            )
        }
    }
}

@Composable
private fun HudTile(
    icon: ImageVector,
    label: String,
    active: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    Surface(
        onClick = onClick,
        modifier = modifier.heightIn(min = 58.dp),
        shape = RoundedCornerShape(12.dp),
        color = if (active) OnlineGreen.copy(alpha = 0.16f) else ZincSurfaceSubtle,
        border = BorderStroke(1.dp, if (active) OnlineGreen.copy(alpha = 0.50f) else ZincBorder),
    ) {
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
                maxLines = 1,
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
    Surface(
        onClick = onClick,
        modifier = modifier.height(38.dp),
        shape = RoundedCornerShape(8.dp),
        color = if (active) OnlineGreen.copy(alpha = 0.20f) else ZincSurfaceSubtle,
        border = BorderStroke(1.dp, if (active) OnlineGreen.copy(alpha = 0.55f) else ZincBorder),
    ) {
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

@Composable
private fun BoxScope.FloatingVirtualMouse(
    onDrag: (dx: Float, dy: Float) -> Unit,
    onClickBtn: (btn: Int) -> Unit,
    onWheel: (dy: Int) -> Unit,
) {
    var offX by remember { mutableStateOf(60f) }
    var offY by remember { mutableStateOf(140f) }
    Column(
        modifier = Modifier
            .align(Alignment.TopStart)
            .offset { IntOffset(offX.roundToInt(), offY.roundToInt()) }
            .width(74.dp)
            .background(ZincSurface.copy(alpha = 0.86f), RoundedCornerShape(16.dp))
            .border(1.dp, OnlineGreen.copy(alpha = 0.55f), RoundedCornerShape(16.dp))
            .pointerInput(Unit) {
                detectDragGestures { change, dragAmount ->
                    change.consume()
                    offX += dragAmount.x
                    offY += dragAmount.y
                    onDrag(dragAmount.x, dragAmount.y)
                }
            }
            .padding(5.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(modifier = Modifier.fillMaxWidth().height(34.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxHeight()
                    .background(Color(0xFF27272A), RoundedCornerShape(topStart = 11.dp, bottomStart = 6.dp))
                    .clickable { onClickBtn(0) },
                contentAlignment = Alignment.Center,
            ) { Text("左", color = ZincText, fontSize = 11.sp) }
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxHeight()
                    .background(Color(0xFF27272A), RoundedCornerShape(topEnd = 11.dp, bottomEnd = 6.dp))
                    .clickable { onClickBtn(2) },
                contentAlignment = Alignment.Center,
            ) { Text("右", color = ZincText, fontSize = 11.sp) }
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(22.dp)
                .background(Color(0xFF1F1F23), RoundedCornerShape(8.dp))
                .pointerInput(Unit) {
                    var accum = 0f
                    detectDragGestures { change, dragAmount ->
                        change.consume()
                        accum += dragAmount.y
                        if (abs(accum) >= 12f) {
                            val s = truncate(accum / 12f).toInt()
                            accum -= s * 12f
                            onWheel(s * 80)
                        }
                    }
                },
            contentAlignment = Alignment.Center,
        ) { Text("滚轮", color = ZincMuted, fontSize = 10.sp) }
    }
}
