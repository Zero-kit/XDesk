package com.xdesk.mobile.stream

import android.hardware.input.InputManager
import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.PointerIcon
import android.view.View
import com.xdesk.core.mobilecore.Session

// Android navigation, media, volume and power buttons stay local.
internal fun remoteKey(code: Int): Int = when (code) {
    in KeyEvent.KEYCODE_A..KeyEvent.KEYCODE_Z -> 0x41 + code - KeyEvent.KEYCODE_A
    in KeyEvent.KEYCODE_0..KeyEvent.KEYCODE_9 -> 0x30 + code - KeyEvent.KEYCODE_0
    in KeyEvent.KEYCODE_F1..KeyEvent.KEYCODE_F12 -> 0x70 + code - KeyEvent.KEYCODE_F1
    in KeyEvent.KEYCODE_NUMPAD_0..KeyEvent.KEYCODE_NUMPAD_9 -> 0x60 + code - KeyEvent.KEYCODE_NUMPAD_0
    KeyEvent.KEYCODE_DEL -> 0x08
    KeyEvent.KEYCODE_TAB -> 0x09
    KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> 0x0D
    KeyEvent.KEYCODE_SHIFT_LEFT, KeyEvent.KEYCODE_SHIFT_RIGHT -> 0x10
    KeyEvent.KEYCODE_CTRL_LEFT, KeyEvent.KEYCODE_CTRL_RIGHT -> 0x11
    KeyEvent.KEYCODE_ALT_LEFT, KeyEvent.KEYCODE_ALT_RIGHT -> 0x12
    KeyEvent.KEYCODE_BREAK -> 0x13
    KeyEvent.KEYCODE_CAPS_LOCK -> 0x14
    KeyEvent.KEYCODE_ESCAPE -> 0x1B
    KeyEvent.KEYCODE_SPACE -> 0x20
    KeyEvent.KEYCODE_PAGE_UP -> 0x21
    KeyEvent.KEYCODE_PAGE_DOWN -> 0x22
    KeyEvent.KEYCODE_MOVE_END -> 0x23
    KeyEvent.KEYCODE_MOVE_HOME -> 0x24
    KeyEvent.KEYCODE_DPAD_LEFT -> 0x25
    KeyEvent.KEYCODE_DPAD_UP -> 0x26
    KeyEvent.KEYCODE_DPAD_RIGHT -> 0x27
    KeyEvent.KEYCODE_DPAD_DOWN -> 0x28
    KeyEvent.KEYCODE_SYSRQ -> 0x2C
    KeyEvent.KEYCODE_INSERT -> 0x2D
    KeyEvent.KEYCODE_FORWARD_DEL -> 0x2E
    KeyEvent.KEYCODE_META_LEFT, KeyEvent.KEYCODE_META_RIGHT -> 0x5B
    KeyEvent.KEYCODE_NUMPAD_MULTIPLY -> 0x6A
    KeyEvent.KEYCODE_NUMPAD_ADD -> 0x6B
    KeyEvent.KEYCODE_NUMPAD_SUBTRACT -> 0x6D
    KeyEvent.KEYCODE_NUMPAD_DOT -> 0x6E
    KeyEvent.KEYCODE_NUMPAD_DIVIDE -> 0x6F
    KeyEvent.KEYCODE_NUM_LOCK -> 0x90
    KeyEvent.KEYCODE_SCROLL_LOCK -> 0x91
    KeyEvent.KEYCODE_SEMICOLON -> 0xBA
    KeyEvent.KEYCODE_EQUALS -> 0xBB
    KeyEvent.KEYCODE_COMMA -> 0xBC
    KeyEvent.KEYCODE_MINUS -> 0xBD
    KeyEvent.KEYCODE_PERIOD -> 0xBE
    KeyEvent.KEYCODE_SLASH -> 0xBF
    KeyEvent.KEYCODE_GRAVE -> 0xC0
    KeyEvent.KEYCODE_LEFT_BRACKET -> 0xDB
    KeyEvent.KEYCODE_BACKSLASH -> 0xDC
    KeyEvent.KEYCODE_RIGHT_BRACKET -> 0xDD
    KeyEvent.KEYCODE_APOSTROPHE -> 0xDE
    else -> 0
}

internal class ExternalKeys(private val send: (Int, Boolean) -> Unit) {
    private val keys = mutableMapOf<Int, Int>()

    fun update(code: Int, down: Boolean): Boolean {
        val vk = remoteKey(code)
        if (vk == 0) return false
        if (down) {
            if (code !in keys) {
                // Left and right modifiers share one wire key.
                val first = vk !in keys.values
                keys[code] = vk
                if (first) send(vk, true)
            }
        } else if (keys.remove(code) != null && vk !in keys.values) {
            send(vk, false)
        }
        return true
    }

    fun release() {
        if (keys.isEmpty()) return
        for (vk in keys.values.distinct().asReversed()) send(vk, false)
        keys.clear()
    }
}

internal class MouseButtons {
    private var held = 0
    val dragging get() = held != 0

    // Android emits the same button edge in touch and generic motion events.
    inline fun update(next: Int, send: (Int, Boolean) -> Unit) {
        val changed = held xor next
        if (changed == 0) return
        held = next
        for (i in 0..4) {
            val mask = 1 shl i
            if (changed and mask != 0) {
                val button = when (mask) {
                    MotionEvent.BUTTON_SECONDARY -> 2
                    MotionEvent.BUTTON_TERTIARY -> 1
                    else -> i
                }
                send(button, next and mask != 0)
            }
        }
    }
}

// Preserve high-resolution wheel and pointer fractions across Android event batches.
internal class MotionRemainder {
    private var remainder = 0f
    fun take(delta: Float): Int {
        remainder += delta
        val whole = remainder.toInt()
        remainder -= whole
        return whole
    }
    fun clear() { remainder = 0f }
}

internal class ExternalInput(
    private val target: View,
    private val session: () -> Session?,
    private val bounds: () -> VideoBounds,
    private val viewport: () -> ViewportState,
    private val onDeviceRemoved: (Int) -> Unit,
    private val align: (Float, Float) -> Unit,
) : InputManager.InputDeviceListener {
    private val keys = ExternalKeys { vk, down -> session()?.sendKey(vk.toLong(), down) }
    private val buttons = MouseButtons()
    private val dx = MotionRemainder()
    private val dy = MotionRemainder()
    private val wheelX = MotionRemainder()
    private val wheelY = MotionRemainder()
    private var mouseId = -1
    private var keyboardId = -1
    private var capturePending = false
    private val manager = target.context.getSystemService(InputManager::class.java)

    var enabled = false
        set(value) {
            if (field == value) return
            field = value
            if (!value) release() else captureIfNeeded()
            if (!localCursor) cursorShape(lastShape)
        }
    var locked = false
        set(value) {
            if (field == value) return
            field = value
            releaseMouse()
            if (value) captureIfNeeded()
        }

    init {
        target.isFocusableInTouchMode = true
        target.setOnHoverListener { _, event -> mouse(event) }
        target.setOnGenericMotionListener { _, event -> mouse(event) }
        target.setOnCapturedPointerListener { _, event -> mouse(event, captured = true) }
        manager?.registerInputDeviceListener(this, null)
    }

    fun key(event: KeyEvent): Boolean {
        if (!enabled || !target.hasWindowFocus() || !event.isFromSource(InputDevice.SOURCE_KEYBOARD) ||
            event.deviceId < 0 || event.flags and KeyEvent.FLAG_SOFT_KEYBOARD != 0 ||
            (event.action != KeyEvent.ACTION_DOWN && event.action != KeyEvent.ACTION_UP)) return false
        if (keyboardId != event.deviceId) {
            keys.release()
            keyboardId = event.deviceId
        }
        return keys.update(event.keyCode, event.action == KeyEvent.ACTION_DOWN)
    }

    fun mouse(event: MotionEvent, captured: Boolean = false): Boolean {
        if (!captured && !event.isFromSource(InputDevice.SOURCE_MOUSE)) return false
        if (!enabled || !target.hasWindowFocus()) return false
        if (event.actionMasked == MotionEvent.ACTION_CANCEL) {
            releaseMouse()
            return true
        }
        if (event.actionMasked == MotionEvent.ACTION_HOVER_EXIT) return false
        if (mouseId != event.deviceId) {
            releaseMouse()
            mouseId = event.deviceId
        }
        val current = session() ?: return false
        if (locked) {
            if (!captured) captureIfNeeded()
            if (event.actionMasked == MotionEvent.ACTION_MOVE || event.actionMasked == MotionEvent.ACTION_HOVER_MOVE) {
                // Captured USB/Bluetooth mice deliver deltas in X/Y. Touchpads
                // and uncaptured transitions use AXIS_RELATIVE_X/Y instead.
                val relative = captured && event.isFromSource(InputDevice.SOURCE_MOUSE_RELATIVE)
                val x = if (relative) MotionEvent.AXIS_X else MotionEvent.AXIS_RELATIVE_X
                val y = if (relative) MotionEvent.AXIS_Y else MotionEvent.AXIS_RELATIVE_Y
                var mx = event.getAxisValue(x)
                var my = event.getAxisValue(y)
                for (i in 0 until event.historySize) {
                    mx += event.getHistoricalAxisValue(x, i)
                    my += event.getHistoricalAxisValue(y, i)
                }
                val ix = dx.take(mx)
                val iy = dy.take(my)
                if (ix != 0 || iy != 0) current.sendMouseRel(ix.toLong(), iy.toLong())
            }
            buttons.update(event.buttonState) { button, down -> current.sendMouseButtonRel(button.toLong(), down) }
        } else {
            // Ignore a late captured event instead of treating a delta as a point.
            if (captured) return true
            val rect = bounds()
            val vp = viewport()
            val nx = ((event.x - vp.tx) / vp.scale - rect.left) / rect.width
            val ny = ((event.y - vp.ty) / vp.scale - rect.top) / rect.height
            if (!buttons.dragging && (nx !in 0f..1f || ny !in 0f..1f)) return true
            val x = nx.coerceIn(0f, 1f)
            val y = ny.coerceIn(0f, 1f)
            align(x, y)
            if (event.actionMasked == MotionEvent.ACTION_MOVE || event.actionMasked == MotionEvent.ACTION_HOVER_MOVE ||
                event.actionMasked == MotionEvent.ACTION_HOVER_ENTER) current.sendMouseAbs(x.toDouble(), y.toDouble())
            buttons.update(event.buttonState) { button, down ->
                current.sendMouseButton(button.toLong(), down, x.toDouble(), y.toDouble())
            }
        }
        if (event.actionMasked == MotionEvent.ACTION_SCROLL) {
            val x = wheelX.take(event.getAxisValue(MotionEvent.AXIS_HSCROLL) * 120f)
            val y = wheelY.take(event.getAxisValue(MotionEvent.AXIS_VSCROLL) * 120f)
            if (x != 0 || y != 0) current.sendMouseWheelXY(x.toLong(), y.toLong())
        }
        return true
    }

    private var lastShape: String? = null
    var localCursor = true
        set(value) {
            if (field == value) return
            field = value
            cursorShape(lastShape)
        }

    fun cursorShape(shape: String?) {
        lastShape = shape
        val icon = if (!localCursor && enabled) PointerIcon.TYPE_NULL else when (shape) {
            "text" -> PointerIcon.TYPE_TEXT
            "pointer" -> PointerIcon.TYPE_HAND
            "crosshair" -> PointerIcon.TYPE_CROSSHAIR
            "ew-resize" -> PointerIcon.TYPE_HORIZONTAL_DOUBLE_ARROW
            "ns-resize" -> PointerIcon.TYPE_VERTICAL_DOUBLE_ARROW
            "nwse-resize" -> PointerIcon.TYPE_TOP_LEFT_DIAGONAL_DOUBLE_ARROW
            "nesw-resize" -> PointerIcon.TYPE_TOP_RIGHT_DIAGONAL_DOUBLE_ARROW
            "move" -> PointerIcon.TYPE_ALL_SCROLL
            "grab" -> PointerIcon.TYPE_GRAB
            "grabbing" -> PointerIcon.TYPE_GRABBING
            "wait" -> PointerIcon.TYPE_WAIT
            else -> PointerIcon.TYPE_ARROW
        }
        target.pointerIcon = PointerIcon.getSystemIcon(target.context, icon)
    }

    fun captureIfNeeded() {
        if (enabled && locked && mouseId >= 0 && !capturePending && !target.hasPointerCapture() &&
            target.hasWindowFocus() && target.requestFocus()) {
            capturePending = true
            target.requestPointerCapture()
        }
    }

    fun captureChanged(captured: Boolean) {
        capturePending = false
        if (!captured || !locked || !enabled) releaseMouse()
    }

    private fun releaseMouse() {
        if (capturePending || target.hasPointerCapture()) target.releasePointerCapture()
        capturePending = false
        buttons.update(0) { button, _ -> session()?.sendMouseButtonRel(button.toLong(), false) }
        dx.clear()
        dy.clear()
        wheelX.clear()
        wheelY.clear()
    }

    fun release() {
        keys.release()
        releaseMouse()
    }

    override fun onInputDeviceRemoved(deviceId: Int) {
        onDeviceRemoved(deviceId)
        if (deviceId == mouseId) {
            releaseMouse()
            mouseId = -1
        }
        if (deviceId == keyboardId) {
            keys.release()
            keyboardId = -1
        }
    }
    override fun onInputDeviceAdded(deviceId: Int) = Unit
    override fun onInputDeviceChanged(deviceId: Int) = Unit

    fun close() {
        enabled = false
        manager?.unregisterInputDeviceListener(this)
    }
}
