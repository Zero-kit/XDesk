package com.xdesk.mobile.stream

import com.xdesk.mobile.data.apiJson
import com.xdesk.mobile.data.boolean
import com.xdesk.mobile.data.flag
import com.xdesk.mobile.data.int
import com.xdesk.mobile.data.long
import com.xdesk.mobile.data.string
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import com.xdesk.mobile.ui.formatOsName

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
    val displays = apiJson.parseToJsonElement(json ?: "[]").jsonArray
    return displays.map { element ->
        val display = element.jsonObject
        val name = display.string("name")
        DisplayTab(
            id = requireNotNull(display.long("id")),
            name = if (english) display.string("name_en").ifBlank { name } else name,
            active = requireNotNull(display.flag("active")),
            main = display.boolean("is_main"),
            virtual = display.boolean("is_virtual"),
            width = display.int("width"),
            height = display.int("height"),
            hz = display.int("refresh_rate"),
            managed = display.boolean("managed"),
            removable = display.boolean("removable"),
            modes = (display["modes"] as? JsonArray)?.let { modes ->
                modes.map { element ->
                    element.jsonObject.let {
                        WirelessDisplayMode(it.int("width"), it.int("height"), it.int("refresh_rate"))
                    }
                }
            }.orEmpty(),
        )
    }
}
