package com.xdesk.mobile.stream

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import com.xdesk.mobile.ui.theme.MotionTokens
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlin.math.roundToInt

private val DrawerGutter = 16.dp

@Composable
internal fun ShadcnDrawer(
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
        BoxWithConstraints(Modifier.matchParentSize()) {
            // Paint the drawer through the system bars. Only its controls
            // and drag handle need to avoid the cutout and navigation area.
            val contentInsets = WindowInsets.safeDrawing.only(
                if (landscape) WindowInsetsSides.Vertical + WindowInsetsSides.End
                else WindowInsetsSides.Horizontal + WindowInsetsSides.Bottom,
            )
            val endInset = contentInsets.asPaddingValues().calculateEndPadding(LocalLayoutDirection.current)
            val shape = if (landscape) RoundedCornerShape(topStart = 12.dp, bottomStart = 12.dp)
                else RoundedCornerShape(topStart = 12.dp, topEnd = 12.dp)
            val bounds = if (landscape) Modifier.width(minOf(330.dp + endInset, maxWidth * .85f)).fillMaxHeight()
                else Modifier.fillMaxWidth().heightIn(max = maxHeight * .82f)
            // Extend the grip into the scrim so it never covers the first column of actions.
            val handleSize = 48.dp
            val headerGrip = 24.dp
            val overhang = if (landscape) PaddingValues(start = handleSize - DrawerGutter)
                else PaddingValues(top = handleSize - headerGrip)
            val slide = tween<IntOffset>(MotionTokens.panelMs, easing = MotionTokens.ease)
            AnimatedVisibility(
                visible,
                Modifier.align(if (landscape) Alignment.CenterEnd else Alignment.BottomCenter),
                enter = if (landscape) slideInHorizontally(slide) { it } else slideInVertically(slide) { it },
                exit = if (landscape) slideOutHorizontally(slide) { it } else slideOutVertically(slide) { it },
            ) {
                Box(Modifier.offset {
                    val distance = if (dragging) drag else animatedDrag
                    if (landscape) IntOffset(distance.roundToInt(), 0) else IntOffset(0, distance.roundToInt())
                }) {
                    Box(Modifier.padding(overhang).then(bounds).shadow(12.dp, shape, clip = false)
                        .clip(shape).hudPanel(colors.surface, colors.bg)
                        .semantics { paneTitle = drawerTitle }.blockHudTouches().windowInsetsPadding(contentInsets)) {
                        if (landscape) {
                            Box(Modifier.align(Alignment.CenterStart).fillMaxHeight().width(1.dp).background(colors.border))
                        } else {
                            Box(Modifier.align(Alignment.TopCenter).fillMaxWidth().height(1.dp).background(colors.border))
                        }
                        DrawerContents(header, content, if (landscape) 0.dp else headerGrip)
                    }
                    val handle = if (landscape) Modifier.align(Alignment.CenterStart).size(handleSize, 72.dp)
                        else Modifier.align(Alignment.TopCenter).fillMaxWidth().height(handleSize)
                    val collapse = msgText(R.string.collapse)
                    Box(handle.pointerInput(landscape, threshold) {
                        if (landscape) {
                            detectHorizontalDragGestures(
                                onDragStart = { dragging = true }, onDragEnd = ::finishDrag, onDragCancel = ::cancelDrag,
                            ) { change, delta ->
                                change.consume()
                                drag = (drag + delta).coerceAtLeast(0f)
                            }
                        } else {
                            detectVerticalDragGestures(
                                onDragStart = { dragging = true }, onDragEnd = ::finishDrag, onDragCancel = ::cancelDrag,
                            ) { change, delta ->
                                change.consume()
                                drag = (drag + delta).coerceAtLeast(0f)
                            }
                        }
                    }.clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
                        role = Role.Button, onClick = { dismiss() })
                        .semantics { contentDescription = collapse }
                        .padding(overhang), contentAlignment = Alignment.Center) {
                        val grip = if (landscape) Modifier.size(3.dp, 28.dp) else Modifier.size(36.dp, 4.dp)
                        Box(grip.background(colors.border, CircleShape))
                    }
                }
            }
        }
    }
}

@Composable
private fun DrawerContents(
    header: @Composable ColumnScope.() -> Unit, content: @Composable ColumnScope.() -> Unit, topInset: Dp,
) {
    Column(Modifier.fillMaxWidth().padding(top = topInset)) {
        Column(Modifier.fillMaxWidth().padding(start = DrawerGutter, end = DrawerGutter, top = 8.dp, bottom = 12.dp), content = header)
        HudDivider(1.dp, XDeskColors.border)
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState())
                .padding(horizontal = DrawerGutter, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
            content = content,
        )
    }
}

// Video stays on its own SurfaceView. Cache one translucent Zinc gradient per
// panel size and never sample the video or allocate a per-frame blur buffer.
internal fun Modifier.hudPanel(top: Color, bottom: Color) = drawWithCache {
    val tint = Brush.verticalGradient(listOf(top, bottom))
    onDrawBehind { drawRect(tint) }
}

@Composable
internal fun HudScrim(alpha: Float, onDismiss: () -> Unit) {
    Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = alpha))
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, onClick = onDismiss))
}

internal fun Modifier.blockHudTouches() = pointerInput(Unit) {
    awaitPointerEventScope { while (true) awaitPointerEvent() }
}
