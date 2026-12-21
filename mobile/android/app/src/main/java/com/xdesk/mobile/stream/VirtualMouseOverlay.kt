package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.ui.theme.OnlineGreen
import com.xdesk.mobile.ui.theme.ZincMuted
import com.xdesk.mobile.ui.theme.ZincSurface
import com.xdesk.mobile.ui.theme.ZincText
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.truncate

/**
 * Draggable floating virtual mouse widget for precision left/right clicks and scroll wheel
 * control on mobile touchscreens.
 */
@Composable
fun BoxScope.FloatingVirtualMouse(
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
            ) { Text(msgText(R.string.left), color = ZincText, fontSize = 11.sp) }
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxHeight()
                    .background(Color(0xFF27272A), RoundedCornerShape(topEnd = 11.dp, bottomEnd = 6.dp))
                    .clickable { onClickBtn(2) },
                contentAlignment = Alignment.Center,
            ) { Text(msgText(R.string.right), color = ZincText, fontSize = 11.sp) }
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
        ) { Text(msgText(R.string.wheel), color = ZincMuted, fontSize = 10.sp) }
    }
}
