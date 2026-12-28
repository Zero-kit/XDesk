package com.xdesk.mobile.data

import org.junit.Assert.*
import org.junit.Test

class TouchLayoutsTest {
    @Test
    fun touchLayoutUsesTheAccountSyncWireFormat() {
        val row = parseApiObject("""
            {"id":"layout","device_id":null,"profile":0,"name":"Game","enabled":true,"rev":7,
             "layout_json":{"wide":{"opacity":80,"keys":[{"combo":"W","x":0.1,"y":0.8,"size":42}]}}}
        """.trimIndent())
        val layout = apiJson.decodeFromJsonElement(TouchLayout.serializer(), row)
        assertEquals(7L, layout.revision)
        assertEquals("W", layout.directions.getValue(TouchOrientation.Wide).keys.single().combo)
        assertEquals(
            parseApiObject("""{"expected_rev":7,"layout_directions":{"wide":null}}"""),
            TouchEdit.Update(layout.id, direction = TouchOrientation.Wide to null).toJSON(layout.revision),
        )
    }

    @Test
    fun deviceSelectionAndDirectionEditsPreserveOtherLayouts() {
        val wide = TouchDirection(90, listOf(TouchKeySpec("WASD", .09f, .78f, 126)))
        val tall = TouchDirection(40, emptyList())
        val general = TouchLayout(id = "general", device = null, profile = 0, name = "General", selected = true)
        val old = TouchLayout(id = "desktop-a", device = "a", profile = 0, name = "Actions", selected = true)
        val other = TouchLayout(id = "desktop-b", device = "b", profile = 1, name = "Office", selected = true)
        val next = TouchLayout(id = "next", device = "a", profile = 2, name = "Custom", selected = true,
            directions = mapOf(TouchOrientation.Wide to wide, TouchOrientation.Tall to tall))
        val rows = linkedMapOf(general.id to general, old.id to old, other.id to other)
        applyTouchEdit(rows, TouchEdit.Create(next))
        assertEquals(next, selectedTouchLayout(rows.values.toList(), "a"))
        assertFalse(rows.getValue(old.id).selected)
        assertEquals(other, selectedTouchLayout(rows.values.toList(), "b"))
        assertEquals(general, selectedTouchLayout(rows.values.toList(), "c"))

        applyTouchEdit(rows, TouchEdit.Update(next.id, direction = TouchOrientation.Wide to null))
        val saved = rows.getValue(next.id).directions
        assertFalse(saved.containsKey(TouchOrientation.Wide))
        assertEquals(tall, saved[TouchOrientation.Tall])
        applyTouchEdit(rows, TouchEdit.Delete(next.id))
        assertEquals(general, selectedTouchLayout(rows.values.toList(), "a"))
    }
}
