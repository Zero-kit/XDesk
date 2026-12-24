package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.truncate

/**
 * Draggable floating virtual mouse widget for precision left/right clicks and scroll wheel
 * control on mobile touchscreens.
 */
@Composable
fun BoxScope.FloatingVirtualMouse(
    maxX: Float,
    maxY: Float,
    xRatio: Float,
    yRatio: Float,
    onPosition: (Float, Float) -> Unit,
    onDrag: (dx: Float, dy: Float) -> Unit,
    onClickBtn: (btn: Int) -> Unit,
    onWheel: (dy: Int) -> Unit,
) {
    val colors = XDeskColors
    var offX by remember(maxX, xRatio) { mutableFloatStateOf(maxX * xRatio) }
    var offY by remember(maxY, yRatio) { mutableFloatStateOf(maxY * yRatio) }
    val savePosition by rememberUpdatedState(onPosition)
    val dragPointer by rememberUpdatedState(onDrag)
    Column(
        modifier = Modifier
            .align(Alignment.TopStart)
            .offset { IntOffset(offX.roundToInt(), offY.roundToInt()) }
            .width(74.dp)
            .background(colors.surface.copy(alpha = 0.86f), RoundedCornerShape(16.dp))
            .border(1.dp, colors.border, RoundedCornerShape(16.dp))
            .pointerInput(maxX, maxY) {
                detectDragGestures(onDragEnd = {
                    savePosition(if (maxX > 0) offX / maxX else xRatio, if (maxY > 0) offY / maxY else yRatio)
                }) { change, dragAmount ->
                    change.consume()
                    offX = (offX + dragAmount.x).coerceIn(0f, maxX)
                    offY = (offY + dragAmount.y).coerceIn(0f, maxY)
                    dragPointer(dragAmount.x, dragAmount.y)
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
                    .clip(RoundedCornerShape(topStart = 11.dp, bottomStart = 6.dp))
                    .background(colors.surfaceSubtle)
                    .clickable { onClickBtn(0) },
                contentAlignment = Alignment.Center,
            ) { HudText(msgText(R.string.left), color = colors.text, fontSize = 11.sp) }
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxHeight()
                    .clip(RoundedCornerShape(topEnd = 11.dp, bottomEnd = 6.dp))
                    .background(colors.surfaceSubtle)
                    .clickable { onClickBtn(2) },
                contentAlignment = Alignment.Center,
            ) { HudText(msgText(R.string.right), color = colors.text, fontSize = 11.sp) }
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(22.dp)
                .background(colors.surfaceSubtle.copy(alpha = 0.75f), RoundedCornerShape(8.dp))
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
        ) { HudText(msgText(R.string.wheel), color = colors.muted, fontSize = 10.sp) }
    }
}
