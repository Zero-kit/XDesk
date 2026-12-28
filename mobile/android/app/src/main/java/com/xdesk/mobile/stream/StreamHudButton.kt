package com.xdesk.mobile.stream

import com.xdesk.mobile.ui.theme.MotionTokens
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.systemGestureExclusion
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.AbsoluteRoundedCornerShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay
import kotlin.math.roundToInt

@Composable
internal fun FloatingHudButton(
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
