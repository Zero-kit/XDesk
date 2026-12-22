package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.view.View
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog

/**
 * Local 0ms-latency software cursor overlay rendered directly atop the video view
 * in trackpad mode so pointer motion feels instantaneous regardless of network RTT.
 */
class CursorOverlayView(context: Context) : View(context) {
    private val prefs = context.getSharedPreferences("cursor", Context.MODE_PRIVATE)
    var sizePercent by mutableStateOf(prefs.getInt("size", 75))
        private set
    private var sizePickerOpen by mutableStateOf(false)
    var zoom = 1f
        set(value) { field = value.coerceAtLeast(1f); invalidate() }

    fun chooseSize() { sizePickerOpen = true }
    fun dismissSizePicker() { sizePickerOpen = false }

    @Composable
    fun SizeDialog() {
        if (!sizePickerOpen) return
        ZincDialog(title = msgText(R.string.pointer_size), onDismiss = { sizePickerOpen = false }) {
            listOf(60 to R.string.small_60, 75 to R.string.compact_75, 100 to R.string.original_100).forEach { (size, label) ->
                ZincButton(
                    modifier = Modifier.fillMaxWidth(),
                    variant = if (size == sizePercent) ZincButtonVariant.Primary else ZincButtonVariant.Outline,
                    onClick = {
                        sizePercent = size
                        prefs.edit().putInt("size", size).apply()
                        invalidate()
                        sizePickerOpen = false
                    },
                ) { Text(msgText(label)) }
            }
        }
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
        val scale = sizePercent / (100f * zoom)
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
