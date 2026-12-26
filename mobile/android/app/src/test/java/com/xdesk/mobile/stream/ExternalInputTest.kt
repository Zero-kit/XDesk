package com.xdesk.mobile.stream

import android.view.KeyEvent
import android.view.MotionEvent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ExternalInputTest {
    @Test fun mapsPhysicalKeysAndPreservesAndroidNavigation() {
        assertEquals('W'.code, remoteKey(KeyEvent.KEYCODE_W))
        assertEquals('9'.code, remoteKey(KeyEvent.KEYCODE_9))
        assertEquals(0x7B, remoteKey(KeyEvent.KEYCODE_F12))
        assertEquals(0x25, remoteKey(KeyEvent.KEYCODE_DPAD_LEFT))
        assertEquals(0x08, remoteKey(KeyEvent.KEYCODE_DEL))
        assertEquals(0x2E, remoteKey(KeyEvent.KEYCODE_FORWARD_DEL))
        assertEquals(0, remoteKey(KeyEvent.KEYCODE_BACK))
        assertEquals(0, remoteKey(KeyEvent.KEYCODE_VOLUME_UP))
    }

    @Test fun keysReleaseOnceOnFocusLossAndShareModifiers() {
        val events = mutableListOf<Pair<Int, Boolean>>()
        val keys = ExternalKeys { vk, down -> events.add(vk to down) }
        assertFalse(keys.update(KeyEvent.KEYCODE_HOME, true))
        assertTrue(keys.update(KeyEvent.KEYCODE_CTRL_LEFT, true))
        keys.update(KeyEvent.KEYCODE_CTRL_RIGHT, true)
        keys.update(KeyEvent.KEYCODE_CTRL_LEFT, false)
        repeat(3) { keys.update(KeyEvent.KEYCODE_C, true) }
        keys.release()
        keys.release()
        keys.update(KeyEvent.KEYCODE_CTRL_RIGHT, false)
        assertEquals(listOf(17 to true, 67 to true, 67 to false, 17 to false), events)
    }

    @Test fun mouseButtonStateSuppressesDuplicateAndroidEventsAndReleasesAllButtons() {
        val events = mutableListOf<Pair<Int, Boolean>>()
        val buttons = MouseButtons()
        val all = MotionEvent.BUTTON_PRIMARY or MotionEvent.BUTTON_SECONDARY or
            MotionEvent.BUTTON_TERTIARY or MotionEvent.BUTTON_BACK or MotionEvent.BUTTON_FORWARD
        repeat(2) { buttons.update(all) { button, down -> events.add(button to down) } }
        assertTrue(buttons.dragging)
        buttons.update(all xor MotionEvent.BUTTON_SECONDARY) { button, down -> events.add(button to down) }
        buttons.update(0) { button, down -> events.add(button to down) }
        assertFalse(buttons.dragging)
        assertEquals(listOf(0, 2, 1, 3, 4).map { it to true } +
            listOf(2, 0, 1, 3, 4).map { it to false }, events)
    }

    @Test fun subpixelMotionSurvivesBurstsAndResetsAcrossModeChanges() {
        val delta = MotionRemainder()
        assertEquals(0, delta.take(0.25f))
        assertEquals(1, delta.take(0.75f))
        assertEquals(-3, delta.take(-3.5f))
        assertEquals(-1, delta.take(-0.5f))
        delta.take(0.5f)
        delta.clear()
        assertEquals(0, delta.take(0.75f))
    }

    @Test fun clipboardIgnoresEchoesSecretsNonTextAndInvalidPayloads() {
        assertEquals("普通文本", localClipboardText(null, false, "普通文本"))
        assertNull(localClipboardText("XDesk", false, "remote"))
        assertNull(localClipboardText("password", true, "do not send"))
        assertNull(localClipboardText(null, false, null))
        assertNull(localClipboardText(null, false, ""))
        assertNull(localClipboardText(null, false, "\u0000"))
        assertNull(localClipboardText(null, false, "a".repeat(65537)))
    }
}
