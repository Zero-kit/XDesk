package com.xdesk.mobile.ui.theme

import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.lazy.LazyItemScope
import androidx.compose.foundation.lazy.grid.LazyGridItemScope
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp

// Animate a reorder (for example starring a device), never the first draw
// of a row that has just entered the viewport during a scroll.
private val cardPlacementSpec = tween<IntOffset>(MotionTokens.panelMs, easing = MotionTokens.ease)

internal fun Modifier.cardPlacement(scope: LazyItemScope): Modifier = with(scope) {
    this@cardPlacement.animateItem(fadeInSpec = null, fadeOutSpec = null, placementSpec = cardPlacementSpec)
}

internal fun Modifier.cardPlacement(scope: LazyGridItemScope): Modifier = with(scope) {
    this@cardPlacement.animateItem(fadeInSpec = null, fadeOutSpec = null, placementSpec = cardPlacementSpec)
}

/**
 * Mirrors Web/Desktop CSS `animate-pulse-ring` on online device status indicators.
 */
@Composable
fun PulseOnlineDot(
    color: Color,
    active: Boolean,
    modifier: Modifier = Modifier,
    dotSize: Dp = 6.dp,
) {
    Box(
        modifier = modifier.size(dotSize * 2f),
        contentAlignment = Alignment.Center,
    ) {
        if (active) {
            val infinite = rememberInfiniteTransition(label = "pulseRing")
            val progress by infinite.animateFloat(
                initialValue = 0f,
                targetValue = 1f,
                animationSpec = infiniteRepeatable(
                    animation = tween(durationMillis = 1500, easing = FastOutSlowInEasing),
                    repeatMode = RepeatMode.Restart,
                ),
                label = "pulse",
            )
            Box(
                modifier = Modifier
                    .size(dotSize)
                    .graphicsLayer {
                        scaleX = 1f + 1.1f * progress
                        scaleY = scaleX
                        alpha = .55f * (1f - progress)
                    }
                    .background(color, CircleShape),
            )
        }
        Box(
            modifier = Modifier
                .size(dotSize)
                .background(color, CircleShape),
        )
    }
}
