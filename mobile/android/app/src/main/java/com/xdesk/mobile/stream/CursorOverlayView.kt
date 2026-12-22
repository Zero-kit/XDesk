package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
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
    private val prefs = context.getSharedPreferences("cursor", Context.MODE_PRIVATE)
    private var percent = prefs.getInt("size", 75)
    val sizePercent: Int get() = percent
    var zoom = 1f
        set(value) { field = value.coerceAtLeast(1f); invalidate() }

    fun chooseSize() {
        val sizes = listOf(60, 75, 100)
        android.app.AlertDialog.Builder(context).setTitle(msgText(R.string.pointer_size))
            .setSingleChoiceItems(arrayOf(msgText(R.string.small_60), msgText(R.string.compact_75), msgText(R.string.original_100)), sizes.indexOf(percent)) { dialog, i ->
                percent = sizes[i]
                prefs.edit().putInt("size", percent).apply()
                invalidate()
                dialog.dismiss()
            }.show()
    }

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
        canvas.save()
        val scale = percent / (100f * zoom)
        canvas.scale(scale, scale, x, y)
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
        canvas.restore()
    }
}
