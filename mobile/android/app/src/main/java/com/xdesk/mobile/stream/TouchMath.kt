package com.xdesk.mobile.stream

import kotlin.math.sqrt

data class ViewportState(
    val scale: Float = 1f,
    val tx: Float = 0f,
    val ty: Float = 0f,
)

object TouchMath {
    const val MIN_SCALE = 1f
    const val MAX_SCALE = 4f

    // The host already mapped the OS cursor onto the selected upright display.
    // Both coordinates are required. A missing pair must not jump to (0, 0).
    fun remoteCursor(x: Long, y: Long): Pair<Float, Float>? {
        if (x !in 0L..65535L || y !in 0L..65535L) return null
        return x / 65535f to y / 65535f
    }

    fun trackpadGain(
        dx: Float,
        dy: Float,
        dtMs: Float,
        sensitivity: Float = 1f,
    ): Float {
        val dist = sqrt(dx * dx + dy * dy)
        if (dist == 0f) return 0f
        val clampedDt = dtMs.coerceIn(4f, 60f)
        val speed = dist / clampedDt

        val gain = when {
            speed <= 0.25f -> 0.55f + (speed / 0.25f) * 0.35f
            speed <= 1.2f -> 0.90f + ((speed - 0.25f) / 0.95f) * 1.05f
            else -> (1.95f + (speed - 1.2f) * 0.65f).coerceAtMost(2.85f)
        }
        return gain * sensitivity
    }

    fun clampViewport(scale: Float, tx: Float, ty: Float, stageW: Float, stageH: Float): ViewportState {
        val s = scale.coerceIn(MIN_SCALE, MAX_SCALE)
        if (s <= 1.001f || stageW <= 0f || stageH <= 0f) return ViewportState()
        val minTx = stageW * (1f - s)
        val minTy = stageH * (1f - s)
        return ViewportState(
            scale = s,
            tx = tx.coerceIn(minTx, 0f),
            ty = ty.coerceIn(minTy, 0f),
        )
    }

    fun zoomAround(
        current: ViewportState,
        nextScale: Float,
        focalX: Float,
        focalY: Float,
        panDx: Float,
        panDy: Float,
        stageW: Float,
        stageH: Float,
    ): ViewportState {
        val clamped = nextScale.coerceIn(MIN_SCALE, MAX_SCALE)
        if (clamped <= 1.001f) return ViewportState()
        val contentX = (focalX - current.tx) / current.scale
        val contentY = (focalY - current.ty) / current.scale
        return clampViewport(
            scale = clamped,
            tx = focalX - contentX * clamped + panDx,
            ty = focalY - contentY * clamped + panDy,
            stageW = stageW,
            stageH = stageH,
        )
    }

    fun computeAutoPan(
        vp: ViewportState,
        cursorStageX: Float,
        cursorStageY: Float,
        stageW: Float,
        stageH: Float,
    ): ViewportState {
        if (vp.scale <= 1.01f || stageW <= 0f || stageH <= 0f) return vp
        val sx = cursorStageX * vp.scale + vp.tx
        val sy = cursorStageY * vp.scale + vp.ty
        val mx = stageW * 0.12f
        val my = stageH * 0.12f
        var tx = vp.tx
        var ty = vp.ty
        if (sx < mx) tx += mx - sx else if (sx > stageW - mx) tx -= sx - (stageW - mx)
        if (sy < my) ty += my - sy else if (sy > stageH - my) ty -= sy - (stageH - my)
        if (tx == vp.tx && ty == vp.ty) return vp
        return clampViewport(vp.scale, tx, ty, stageW, stageH)
    }
}
