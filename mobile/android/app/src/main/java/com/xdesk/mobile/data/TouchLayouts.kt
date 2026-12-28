package com.xdesk.mobile.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.put
import java.util.UUID

@Serializable
internal enum class TouchOrientation(val wire: String) {
    @SerialName("wide") Wide("wide"),
    @SerialName("tall") Tall("tall"),
}

@Serializable
internal data class TouchKeySpec(val combo: String, val x: Float, val y: Float, val size: Int)

@Serializable
internal data class TouchDirection(val opacity: Int, val keys: List<TouchKeySpec>)

@Serializable
internal data class TouchLayout(
    val id: String = UUID.randomUUID().toString(),
    @SerialName("device_id") val device: String? = null,
    val profile: Int,
    val name: String,
    val enabled: Boolean = true,
    val selected: Boolean = false,
    @SerialName("layout_json") val directions: Map<TouchOrientation, TouchDirection> = emptyMap(),
    @SerialName("rev") val revision: Long = 1,
) {
    fun toJSON() = buildJsonObject {
        put("id", id)
        put("device_id", device?.let(::JsonPrimitive) ?: JsonNull)
        put("profile", profile)
        put("name", name)
        put("enabled", enabled)
        put("selected", selected)
        put("layout_json", apiJson.encodeToJsonElement(directions))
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
        fun toJSON(expectedRevision: Long) = buildJsonObject {
            put("expected_rev", expectedRevision)
            name?.let { put("name", it) }
            enabled?.let { put("enabled", it) }
            selected?.let { put("selected", it) }
            direction?.let { (orientation, layout) ->
                put("layout_directions", buildJsonObject {
                    put(orientation.wire, layout?.let { apiJson.encodeToJsonElement(it) } ?: JsonNull)
                })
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
