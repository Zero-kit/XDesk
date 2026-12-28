package com.xdesk.mobile.stream

import android.os.Build
import android.os.VibrationEffect
import android.os.Vibrator
import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import kotlin.math.abs

// Filter the neutral range advertised by this stick only. A controller with
// no flat range keeps full precision. Avoid emitting idle jitter over the link.
internal fun centeredStick(value: Float, flat: Float): Float =
    if (flat > 0f && flat < 1f && abs(value) <= flat) 0f else value

/**
 * Translates Android Bluetooth/USB gamepad events into XDesk's XUSB-compatible
 * 18-byte binary gamepad report, including its sequence number.
 */
class GamepadController(
    private val phoneVibrator: Vibrator? = null,
    private val onState: (index: Int, buttons: Int, lt: Int, rt: Int, lx: Int, ly: Int, rx: Int, ry: Int) -> Unit,
) {
    // Match the four XUSB slots accepted by the viewer. Keep assignments
    // stable across a temporary focus loss, freeing them on actual unplug.
    private val pads = arrayOfNulls<Pad>(4)
    private val feedback = GamepadRumble<Vibrator> { motor, amplitude ->
        // A driver may disappear between the feedback and the unplug event.
        runCatching {
            if (amplitude == 0) motor.cancel()
            else {
                val duration = if (motor === phoneVibrator) 60L else 800L
                motor.vibrate(VibrationEffect.createOneShot(duration, amplitude))
            }
        }
    }

    private class Pad(val id: Int, private val device: InputDevice?, index: Int,
        onState: (Int, Int, Int, Int, Int, Int, Int, Int) -> Unit) {
        val state = GamepadState(index, onState)
        val vibrator: Vibrator? by lazy(LazyThreadSafetyMode.NONE) {
            runCatching {
                val motor = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    device?.vibratorManager?.defaultVibrator
                } else {
                    @Suppress("DEPRECATION")
                    device?.vibrator
                }
                motor?.takeIf { it.hasVibrator() }
            }.getOrNull()
        }
        private fun has(axis: Int) = device?.getMotionRange(axis) != null
        val rx = if (!has(MotionEvent.AXIS_Z) && has(MotionEvent.AXIS_RX)) MotionEvent.AXIS_RX else MotionEvent.AXIS_Z
        val ry = if (!has(MotionEvent.AXIS_RZ) && has(MotionEvent.AXIS_RY)) MotionEvent.AXIS_RY else MotionEvent.AXIS_RZ
        val lt = if (has(MotionEvent.AXIS_LTRIGGER)) MotionEvent.AXIS_LTRIGGER else MotionEvent.AXIS_BRAKE
        val rt = if (has(MotionEvent.AXIS_RTRIGGER)) MotionEvent.AXIS_RTRIGGER else MotionEvent.AXIS_GAS
        val analogLeft = has(lt)
        val analogRight = has(rt)
        private fun flat(axis: Int) = device?.getMotionRange(axis, InputDevice.SOURCE_JOYSTICK)?.flat ?: 0f
        val flatX = flat(MotionEvent.AXIS_X)
        val flatY = flat(MotionEvent.AXIS_Y)
        val flatRx = flat(rx)
        val flatRy = flat(ry)
    }

    private inline fun pad(id: Int, device: () -> InputDevice?): Pad? {
        var free = -1
        for (i in pads.indices) {
            val pad = pads[i]
            if (pad?.id == id) return pad
            if (pad == null && free < 0) free = i
        }
        if (free < 0) return null
        return Pad(id, device(), free, onState).also { pads[free] = it }
    }

    private fun mapButton(keyCode: Int): Int = when (keyCode) {
        KeyEvent.KEYCODE_DPAD_UP -> 0x0001
        KeyEvent.KEYCODE_DPAD_DOWN -> 0x0002
        KeyEvent.KEYCODE_DPAD_LEFT -> 0x0004
        KeyEvent.KEYCODE_DPAD_RIGHT -> 0x0008
        KeyEvent.KEYCODE_BUTTON_START -> 0x0010
        KeyEvent.KEYCODE_BUTTON_SELECT -> 0x0020
        KeyEvent.KEYCODE_BUTTON_THUMBL -> 0x0040
        KeyEvent.KEYCODE_BUTTON_THUMBR -> 0x0080
        KeyEvent.KEYCODE_BUTTON_L1 -> 0x0100
        KeyEvent.KEYCODE_BUTTON_R1 -> 0x0200
        KeyEvent.KEYCODE_BUTTON_MODE -> 0x0400
        KeyEvent.KEYCODE_BUTTON_A -> 0x1000
        KeyEvent.KEYCODE_BUTTON_B -> 0x2000
        KeyEvent.KEYCODE_BUTTON_X -> 0x4000
        KeyEvent.KEYCODE_BUTTON_Y -> 0x8000
        else -> 0
    }

    fun handleKeyEvent(event: KeyEvent): Boolean {
        if (event.action != KeyEvent.ACTION_DOWN && event.action != KeyEvent.ACTION_UP) return false
        if (!event.isFromSource(InputDevice.SOURCE_GAMEPAD) && !event.isFromSource(InputDevice.SOURCE_JOYSTICK) &&
            !(event.isFromSource(InputDevice.SOURCE_DPAD) && event.device?.supportsSource(InputDevice.SOURCE_GAMEPAD) == true)
        ) return false
        val left = event.keyCode == KeyEvent.KEYCODE_BUTTON_L2
        val right = event.keyCode == KeyEvent.KEYCODE_BUTTON_R2
        val mask = mapButton(event.keyCode)
        if (mask == 0 && !left && !right) return false
        val pad = pad(event.deviceId) { event.device } ?: return false
        val down = event.action == KeyEvent.ACTION_DOWN
        // Some drivers report the same analog trigger as both an axis and
        // a key. The digital edge must not force a half-press to full power.
        if (left || right) {
            val analog = if (left) pad.analogLeft else pad.analogRight
            if (!analog) pad.state.digitalTrigger(left, down)
        } else pad.state.button(mask, down)
        return true
    }

    fun handleMotionEvent(event: MotionEvent): Boolean {
        if (!event.isFromSource(InputDevice.SOURCE_JOYSTICK) || event.action != MotionEvent.ACTION_MOVE) return false
        val pad = pad(event.deviceId) { event.device } ?: return false
        pad.state.axes(
            centeredStick(event.getAxisValue(MotionEvent.AXIS_X), pad.flatX),
            centeredStick(event.getAxisValue(MotionEvent.AXIS_Y), pad.flatY),
            centeredStick(event.getAxisValue(pad.rx), pad.flatRx),
            centeredStick(event.getAxisValue(pad.ry), pad.flatRy),
            event.getAxisValue(pad.lt), event.getAxisValue(pad.rt),
            event.getAxisValue(MotionEvent.AXIS_HAT_X), event.getAxisValue(MotionEvent.AXIS_HAT_Y),
        )
        return true
    }

    fun rumble(index: Int, large: Int, small: Int) {
        val pad = pads.getOrNull(index) ?: return
        feedback.update(index, large, small, pad.vibrator ?: phoneVibrator)
    }

    fun remove(deviceId: Int) {
        for (i in pads.indices) {
            val pad = pads[i] ?: continue
            if (pad.id == deviceId) {
                feedback.stop(i)
                pad.state.reset()
                pads[i] = null
                return
            }
        }
    }

    fun reset() {
        for (i in pads.indices) {
            feedback.stop(i)
            pads[i]?.state?.reset()
        }
    }
}

internal class GamepadRumble<T : Any>(private val drive: (T, Int) -> Unit) {
    private val active = mutableMapOf<Int, T>()

    fun update(index: Int, large: Int, small: Int, motor: T?) {
        if (motor == null || large !in 0..255 || small !in 0..255) return stop(index)
        val amplitude = (large * 7 + small * 3) / 10
        if (amplitude <= 8) return stop(index)
        if (active[index] !== motor) stop(index)
        active[index] = motor
        drive(motor, amplitude)
    }

    fun stop(index: Int) {
        val motor = active.remove(index) ?: return
        // Multiple controllers may share the handset fallback.
        if (active.values.none { it === motor }) drive(motor, 0)
    }
}

// No per-motion allocations. Only changed reports cross the gomobile bridge.
// The viewer owns sequence numbers, dead zones and reliable neutral retries.
internal class GamepadState(
    private val index: Int,
    private val send: (Int, Int, Int, Int, Int, Int, Int, Int) -> Unit,
) {
    private var buttons = 0
    private var hat = 0
    private var leftPressed = false
    private var rightPressed = false
    private var lt = 0
    private var rt = 0
    private var lx = 0
    private var ly = 0
    private var rx = 0
    private var ry = 0

    fun button(mask: Int, down: Boolean) {
        val next = if (down) buttons or mask else buttons and mask.inv()
        val changed = (next or hat) != (buttons or hat)
        buttons = next
        if (changed) emit()
    }

    fun digitalTrigger(left: Boolean, down: Boolean) {
        val value = if (down) 255 else 0
        if (left) {
            leftPressed = down
            update(lx, ly, rx, ry, value, rt, hat)
        } else {
            rightPressed = down
            update(lx, ly, rx, ry, lt, value, hat)
        }
    }

    fun axes(x: Float, y: Float, z: Float, rz: Float, left: Float, right: Float, hatX: Float, hatY: Float) {
        val horizontal = when { hatX <= -.5f -> 4; hatX >= .5f -> 8; else -> 0 }
        val vertical = when { hatY <= -.5f -> 1; hatY >= .5f -> 2; else -> 0 }
        update(stick(x), stick(-y), stick(z), stick(-rz),
            if (leftPressed) 255 else trigger(left), if (rightPressed) 255 else trigger(right), horizontal or vertical)
    }

    private fun stick(value: Float) = (value * 32767f).toInt().coerceIn(-32768, 32767)
    private fun trigger(value: Float) = (value * 255f).toInt().coerceIn(0, 255)

    private fun update(x: Int, y: Int, z: Int, rz: Int, left: Int, right: Int, dpad: Int) {
        val changed = lx != x || ly != y || rx != z || ry != rz || lt != left || rt != right ||
            (hat or buttons) != (dpad or buttons)
        hat = dpad
        if (!changed) return
        lx = x
        ly = y
        rx = z
        ry = rz
        lt = left
        rt = right
        emit()
    }

    fun reset() {
        if ((buttons or hat or lt or rt or lx or ly or rx or ry) == 0) return
        buttons = 0
        hat = 0
        leftPressed = false
        rightPressed = false
        lt = 0
        rt = 0
        lx = 0
        ly = 0
        rx = 0
        ry = 0
        emit()
    }

    private fun emit() = send(index, buttons or hat, lt, rt, lx, ly, rx, ry)
}
