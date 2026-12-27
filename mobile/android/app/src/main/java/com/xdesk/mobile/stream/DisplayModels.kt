package com.xdesk.mobile.stream

import com.xdesk.mobile.ui.formatOsName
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

internal class DisplayAccess(os: String, controlling: Boolean, private val tabs: List<DisplayTab>) {
    private val host = formatOsName(os.trim().substringBefore(' ')).lowercase()
    val mac = host == "macos"
    val windows = host == "windows"
    val metaKey = when {
        mac -> "⌘"
        windows -> "Win"
        host == "linux" -> "Super"
        else -> "Meta"
    }
    private val canManage = controlling && windows
    val canCreate = canManage && tabs.isNotEmpty() && tabs.count { it.managed } < 4
    val canExtendMac = controlling && mac && tabs.any { it.main && !it.virtual }
    fun manageable(tab: DisplayTab) = canManage && tab.virtual && tab.managed
    fun removable(tab: DisplayTab) = manageable(tab) && tab.removable && tabs.size > 1

    fun allows(command: String, id: Long) = when (command) {
        "display.extend" -> canCreate || canExtendMac
        "display.mode" -> tabs.any { it.id == id && manageable(it) }
        "display.remove" -> tabs.any { it.id == id && removable(it) }
        else -> false
    }
}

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
