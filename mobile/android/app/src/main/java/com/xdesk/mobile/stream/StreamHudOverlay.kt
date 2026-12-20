package com.xdesk.mobile.stream

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.*
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.truncate

@Composable
fun StreamHudOverlay(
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
    onToggleOrientation: () -> Unit,
    onToggleAudio: () -> Unit,
    onToggleMetrics: () -> Unit,
    onHideToolbar: () -> Unit,
    onDisconnect: () -> Unit,
    onVirtualMouseDrag: (dx: Float, dy: Float) -> Unit,
    onVirtualMouseClick: (btn: Int) -> Unit,
    onVirtualMouseWheel: (dy: Int) -> Unit,
) {
    val remoteIsMac = deviceOs.lowercase().contains("mac") || deviceOs.lowercase().contains("darwin")

    Box(modifier = Modifier.fillMaxSize()) {
        if (statusText.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .align(Alignment.Center)
                    .background(ZincSurface.copy(alpha = 0.88f), RoundedCornerShape(10.dp))
                    .border(1.dp, ZincBorder, RoundedCornerShape(10.dp))
                    .padding(horizontal = 16.dp, vertical = 10.dp)
            ) {
                Text(statusText, color = ZincText, fontSize = 13.sp)
            }
        }

        if (showMetrics && statsText.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(10.dp)
                    .background(ZincSurface.copy(alpha = 0.82f), RoundedCornerShape(6.dp))
                    .border(1.dp, ZincBorder, RoundedCornerShape(6.dp))
                    .padding(horizontal = 8.dp, vertical = 4.dp)
            ) {
                Text(statsText, color = ZincText, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
            }
        }

        if (virtualMouseOpen) {
            FloatingVirtualMouse(
                onDrag = onVirtualMouseDrag,
                onClickBtn = onVirtualMouseClick,
                onWheel = onVirtualMouseWheel,
            )
        }

        if (toolbarVisible) {
            Row(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 10.dp, start = 10.dp, end = 10.dp)
                    .background(ZincSurface.copy(alpha = 0.90f), RoundedCornerShape(12.dp))
                    .border(1.dp, ZincBorder, RoundedCornerShape(12.dp))
                    .horizontalScroll(rememberScrollState())
                    .padding(horizontal = 8.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                HudChip(if (touchMode == "trackpad") "触控板" else "直触", touchMode == "trackpad", onToggleTouchMode)
                if (zoomScale > 1.01f) {
                    HudChip(String.format("%.1f×", zoomScale), true, onResetZoom)
                }
                HudChip("Ctrl", latchedMods.contains(0x11)) { onToggleMod(0x11) }
                HudChip(if (remoteIsMac) "Opt" else "Alt", latchedMods.contains(0x12)) { onToggleMod(0x12) }
                HudChip("Shift", latchedMods.contains(0x10)) { onToggleMod(0x10) }
                HudChip(if (remoteIsMac) "⌘" else "Win", latchedMods.contains(0x5B)) { onToggleMod(0x5B) }
                HudChip("Esc") { onTapKey(0x1B) }
                HudChip("Tab") { onTapKey(0x09) }
                HudChip("Del") { onTapKey(0x2E) }
                HudChip("键入", onClick = onTypeClipboard)
                HudChip("输入", onClick = onOpenKeyboard)
                HudChip("浮鼠", virtualMouseOpen, onToggleVirtualMouse)
                HudChip(if (isPortrait) "横屏" else "竖屏", onClick = onToggleOrientation)
                HudChip(if (audioOn) "静音" else "声音", audioOn, onToggleAudio)
                HudChip("监控", showMetrics, onToggleMetrics)
                HudChip("收起", onClick = onHideToolbar)
                HudChip("断开", onClick = onDisconnect)
            }
        } else {
            Box(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(10.dp)
                    .background(ZincSurface.copy(alpha = 0.65f), RoundedCornerShape(8.dp))
                    .border(1.dp, ZincBorder, RoundedCornerShape(8.dp))
                    .padding(horizontal = 10.dp, vertical = 4.dp)
            ) {
                Text("三指轻点呼出栏", color = ZincMuted, fontSize = 11.sp)
            }
        }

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

@Composable
private fun HudChip(label: String, active: Boolean = false, onClick: () -> Unit) {
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(6.dp),
        color = if (active) OnlineGreen.copy(alpha = 0.22f) else Color(0xFF27272A),
        border = BorderStroke(1.dp, if (active) OnlineGreen.copy(alpha = 0.55f) else ZincBorder),
    ) {
        Text(
            text = label,
            color = if (active) OnlineGreen else ZincText,
            fontSize = 12.sp,
            fontWeight = FontWeight.Medium,
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
        )
    }
}
