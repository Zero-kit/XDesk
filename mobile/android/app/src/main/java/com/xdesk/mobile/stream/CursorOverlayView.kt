package com.xdesk.mobile.stream

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.view.View

/**
 * Local 0ms-latency software cursor overlay rendered directly atop the video view
 * in trackpad mode so pointer motion feels instantaneous regardless of network RTT.
 */
class CursorOverlayView(context: Context) : View(context) {
    private var nx = 0.5f
    private var ny = 0.5f
    private var dragging = false

    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.WHITE
        style = Paint.Style.FILL
    }
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#09090B")
        style = Paint.Style.STROKE
        strokeWidth = 3f
        strokeJoin = Paint.Join.ROUND
    }
    private val ringPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#AA10B981")
        style = Paint.Style.STROKE
        strokeWidth = 4f
    }
    private val path = Path()

    fun update(nx: Float, ny: Float, dragging: Boolean, show: Boolean) {
        this.nx = nx
        this.ny = ny
        this.dragging = dragging
        visibility = if (show) VISIBLE else GONE
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val x = nx * width
        val y = ny * height
        if (dragging) {
            canvas.drawCircle(x, y, 22f, ringPaint)
        }
        path.reset()
        path.moveTo(x, y)
        path.lineTo(x + 28f, y + 17f)
        path.lineTo(x + 15f, y + 20f)
        path.lineTo(x + 9f, y + 32f)
        path.close()
        canvas.drawPath(path, fillPaint)
        canvas.drawPath(path, strokePaint)
    }
}
