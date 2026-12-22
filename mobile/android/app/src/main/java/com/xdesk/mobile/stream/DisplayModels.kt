package com.xdesk.mobile.stream

import org.json.JSONArray

data class WirelessDisplayMode(val width: Int, val height: Int, val hz: Int) {
    val label get() = "${width}×${height} @ ${hz}Hz"
}

data class DisplayTab(
    val id: Long, val name: String, val active: Boolean,
    val main: Boolean, val virtual: Boolean,
    val width: Int, val height: Int, val hz: Int,
    val managed: Boolean = false, val removable: Boolean = false, val modes: List<WirelessDisplayMode> = emptyList(),
)


internal fun decodeDisplayTabs(json: String?, english: Boolean): List<DisplayTab> {
    val displays = JSONArray(json ?: "[]")
    return List(displays.length()) { index ->
        val display = displays.getJSONObject(index)
        val name = display.optString("name")
        DisplayTab(
            id = display.getLong("id"),
            name = if (english) display.optString("name_en").ifBlank { name } else name,
            active = display.getBoolean("active"),
            main = display.optBoolean("is_main"),
            virtual = display.optBoolean("is_virtual"),
            width = display.optInt("width"),
            height = display.optInt("height"),
            hz = display.optInt("refresh_rate"),
            managed = display.optBoolean("managed"),
            removable = display.optBoolean("removable"),
            modes = display.optJSONArray("modes")?.let { modes ->
                List(modes.length()) { modeIndex ->
                    modes.getJSONObject(modeIndex).let {
                        WirelessDisplayMode(it.getInt("width"), it.getInt("height"), it.getInt("refresh_rate"))
                    }
                }
            }.orEmpty(),
        )
    }
}
