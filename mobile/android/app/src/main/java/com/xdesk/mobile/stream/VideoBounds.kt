package com.xdesk.mobile.stream

import kotlin.math.roundToInt

// Host input coordinates refer to the upright desktop, including for rotated capture.
data class VideoBounds(val left: Int, val top: Int, val width: Int, val height: Int) {
    fun normalize(x: Float, y: Float, viewport: ViewportState): Pair<Float, Float> {
        val ux = (x - viewport.tx) / viewport.scale
        val uy = (y - viewport.ty) / viewport.scale
        return ((ux - left) / width).coerceIn(0f, 1f) to ((uy - top) / height).coerceIn(0f, 1f)
    }

    companion object {
        fun rotation(degrees: Long): Int {
            val angle = ((degrees % 360 + 360) % 360).toInt()
            return if (angle % 90 == 0) angle else 0
        }

        fun fit(sw: Int, sh: Int, rawW: Int, rawH: Int, rotation: Int): VideoBounds {
            if (sw <= 0 || sh <= 0 || rawW <= 0 || rawH <= 0) {
                return VideoBounds(0, 0, sw.coerceAtLeast(1), sh.coerceAtLeast(1))
            }
            val swap = rotation == 90 || rotation == 270
            val w = if (swap) rawH else rawW
            val h = if (swap) rawW else rawH
            val scale = minOf(sw.toDouble() / w, sh.toDouble() / h)
            val width = (w * scale).roundToInt().coerceIn(1, sw)
            val height = (h * scale).roundToInt().coerceIn(1, sh)
            return VideoBounds((sw - width) / 2, (sh - height) / 2, width, height)
        }
    }
}
