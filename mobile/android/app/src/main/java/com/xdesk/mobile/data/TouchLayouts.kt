package com.xdesk.mobile.data

import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

internal enum class TouchOrientation(val wire: String) { Wide("wide"), Tall("tall") }

internal data class TouchKeySpec(val combo: String, val x: Float, val y: Float, val size: Int)

internal fun decodeTouchKeys(source: JSONArray): List<TouchKeySpec> = List(source.length()) { i ->
    val key = source.getJSONObject(i)
    TouchKeySpec(key.getString("combo"), key.getDouble("x").toFloat(), key.getDouble("y").toFloat(), key.getInt("size"))
}

internal data class TouchDirection(val opacity: Int, val keys: List<TouchKeySpec>) {
    fun toJSON() = JSONObject().put("opacity", opacity).put("keys", JSONArray().apply {
        for (key in keys) put(JSONObject().put("combo", key.combo).put("x", key.x.toDouble())
            .put("y", key.y.toDouble()).put("size", key.size))
    })
}

internal data class TouchLayout(
    val id: String = UUID.randomUUID().toString(),
    val device: String?,
    val profile: Int,
    val name: String,
    val enabled: Boolean = true,
    val selected: Boolean = false,
    val directions: Map<TouchOrientation, TouchDirection> = emptyMap(),
    val revision: Long = 1,
) {
    fun toJSON() = JSONObject().put("id", id).put("device_id", device ?: JSONObject.NULL)
        .put("profile", profile).put("name", name).put("enabled", enabled).put("selected", selected)
        .put("layout_json", JSONObject().apply {
            for ((direction, layout) in directions) put(direction.wire, layout.toJSON())
        })

    companion object {
        fun fromJSON(row: JSONObject): TouchLayout {
            val raw = row.getJSONObject("layout_json")
            val directions = TouchOrientation.entries.mapNotNull { orientation ->
                val direction = raw.optJSONObject(orientation.wire) ?: return@mapNotNull null
                orientation to TouchDirection(direction.getInt("opacity"), decodeTouchKeys(direction.getJSONArray("keys")))
            }.toMap()
            return TouchLayout(
                id = row.getString("id"), device = if (row.isNull("device_id")) null else row.getString("device_id"),
                profile = row.getInt("profile"), name = row.getString("name"),
                enabled = row.getBoolean("enabled"), selected = row.optBoolean("selected"), directions = directions, revision = row.optLong("rev", 1),
            )
        }
    }
}

internal sealed interface TouchEdit {
    val id: String

    data class Create(val layout: TouchLayout) : TouchEdit { override val id = layout.id }
    data class Update(
        override val id: String,
        val name: String? = null,
        val enabled: Boolean? = null,
        val selected: Boolean? = null,
        val direction: Pair<TouchOrientation, TouchDirection?>? = null,
    ) : TouchEdit {
        fun toJSON(expectedRevision: Long) = JSONObject().apply {
            put("expected_rev", expectedRevision)
            name?.let { put("name", it) }
            enabled?.let { put("enabled", it) }
            selected?.let { put("selected", it) }
            direction?.let { (orientation, layout) ->
                put("layout_directions", JSONObject().put(orientation.wire, layout?.toJSON() ?: JSONObject.NULL))
            }
        }
    }
    data class Delete(override val id: String) : TouchEdit
}

internal fun applyTouchEdit(layouts: MutableMap<String, TouchLayout>, edit: TouchEdit) {
    val next = when (edit) {
        is TouchEdit.Create -> edit.layout
        is TouchEdit.Delete -> {
            layouts.remove(edit.id)
            return
        }
        is TouchEdit.Update -> {
            val old = layouts[edit.id] ?: return
            val directions = old.directions.toMutableMap()
            edit.direction?.let { (orientation, layout) ->
                if (layout == null) directions.remove(orientation) else directions[orientation] = layout
            }
            val updated = old.copy(name = edit.name ?: old.name, enabled = edit.enabled ?: old.enabled,
                selected = edit.selected ?: old.selected, directions = directions)
            if (updated == old) old else updated.copy(revision = old.revision + 1)
        }
    }
    if (next.selected) {
        layouts.replaceAll { id, row ->
            if (id != next.id && row.device == next.device && row.selected) row.copy(selected = false, revision = row.revision + 1) else row
        }
    }
    layouts[next.id] = next
}

internal fun selectedTouchLayout(layouts: List<TouchLayout>, device: String): TouchLayout? =
    layouts.firstOrNull { it.device == device && it.selected }
        ?: layouts.firstOrNull { it.device == null && it.selected }
