package com.xdesk.mobile.stream

import android.graphics.Bitmap
import android.os.Handler
import android.os.Looper
import android.view.PixelCopy
import android.view.SurfaceView
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.graphics.createBitmap
import androidx.lifecycle.lifecycleScope
import com.xdesk.mobile.R
import com.xdesk.mobile.msgText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Bound the one outstanding RGBA allocation to a 4K frame, including portrait sources.
internal fun screenshotSize(width: Int, height: Int, rotation: Int): Pair<Int, Int>? {
    if (width <= 0 || height <= 0) return null
    val horizontal = width >= height
    val bounds = VideoBounds.fit(
        minOf(width, if (horizontal) 3840 else 2160),
        minOf(height, if (horizontal) 2160 else 3840),
        width, height, 0,
    )
    return if (rotation == 90 || rotation == 270) bounds.height to bounds.width
        else bounds.width to bounds.height
}

internal class StreamScreenshot(private val activity: ComponentActivity) {
    var busy by mutableStateOf(false)
        private set
    private var pending: Bitmap? = null

    private fun notice(id: Int) {
        if (!activity.isDestroyed && !activity.isFinishing) {
            Toast.makeText(activity, msgText(id), Toast.LENGTH_SHORT).show()
        }
    }

    private val save = activity.registerForActivityResult(ActivityResultContracts.CreateDocument("image/png")) { uri ->
        val bitmap = pending
        pending = null
        if (bitmap == null || uri == null) {
            busy = false
            bitmap?.recycle()
            if (uri != null) notice(R.string.stream_capture_failed)
            return@registerForActivityResult
        }
        activity.lifecycleScope.launch {
            try {
                val saved = withContext(Dispatchers.IO) {
                    activity.contentResolver.openOutputStream(uri, "wt")?.use { file ->
                        bitmap.compress(Bitmap.CompressFormat.PNG, 100, file)
                    } == true
                }
                notice(if (saved) R.string.stream_capture_saved else R.string.stream_capture_failed)
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (_: Exception) {
                notice(R.string.stream_capture_failed)
            } finally {
                bitmap.recycle()
                busy = false
            }
        }
    }

    // Copy only the decoder surface, before the document picker pauses streaming.
    fun capture(view: SurfaceView, width: Int, height: Int, rotation: Int, stillActive: () -> Boolean) {
        if (busy) return
        val size = screenshotSize(width, height, rotation)
        if (size == null || !view.holder.surface.isValid) return notice(R.string.stream_capture_failed)
        busy = true
        activity.lifecycleScope.launch {
            val bitmap = try {
                withContext(Dispatchers.Default) { createBitmap(size.first, size.second) }
            } catch (_: OutOfMemoryError) {
                busy = false
                return@launch notice(R.string.stream_capture_failed)
            }
            fun discard() {
                pending = null
                bitmap.recycle()
                busy = false
                notice(R.string.stream_capture_failed)
            }
            if (!stillActive()) return@launch discard()
            try {
                PixelCopy.request(view, bitmap, { result ->
                    if (result != PixelCopy.SUCCESS || !stillActive()) {
                        discard()
                    } else {
                        pending = bitmap
                        try {
                            save.launch("XDesk_${System.currentTimeMillis()}.png")
                        } catch (_: RuntimeException) {
                            discard()
                        }
                    }
                }, Handler(Looper.getMainLooper()))
            } catch (_: IllegalArgumentException) {
                discard()
            }
        }
    }
}
