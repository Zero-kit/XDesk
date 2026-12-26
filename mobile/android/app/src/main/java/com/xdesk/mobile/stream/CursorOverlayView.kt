package com.xdesk.mobile.stream

import androidx.core.content.edit
import androidx.core.graphics.withSave
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.view.View
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.toArgb
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.theme.HudPalette

/**
 * Local 0ms-latency software cursor overlay rendered directly atop the video view
 * in trackpad mode so pointer motion feels instantaneous regardless of network RTT.
 */
class CursorOverlayView(context: Context) : View(context) {
    private val prefs = context.getSharedPreferences("cursor", Context.MODE_PRIVATE)
    var sizePercent by mutableIntStateOf(prefs.getInt("size", 75))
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
                        prefs.edit { putInt("size", size) }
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
        color = HudPalette.text.toArgb()
        style = Paint.Style.FILL
    }
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = HudPalette.bg.copy(alpha = 1f).toArgb()
        style = Paint.Style.STROKE
        strokeWidth = 3f
        strokeJoin = Paint.Join.ROUND
    }
    private val ringPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = HudPalette.online.copy(alpha = .67f).toArgb()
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
        val x = nx * (width - 1)
        val y = ny * (height - 1)
        canvas.withSave {
            val factor = sizePercent / (100f * zoom)
            scale(factor, factor, x, y)
            if (dragging) {
                drawCircle(x, y, 22f, ringPaint)
            }
            path.reset()
            path.moveTo(x, y)
            path.lineTo(x + 28f, y + 17f)
            path.lineTo(x + 15f, y + 20f)
            path.lineTo(x + 9f, y + 32f)
            path.close()
            drawPath(path, fillPaint)
            drawPath(path, strokePaint)
        }
    }
}
