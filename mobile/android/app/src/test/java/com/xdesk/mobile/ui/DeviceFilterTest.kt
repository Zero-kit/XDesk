package com.xdesk.mobile.ui

import com.xdesk.mobile.data.DeviceItem
import org.junit.Assert.assertEquals
import org.junit.Test

class DeviceFilterTest {
    private val desktop = DeviceItem(
        id = "pc", name = "Desktop", os = "windows", gpu = "", resolution = "",
        refreshRate = 60, online = true, allowRemoteControl = true, privacyActive = false,
        cpuPercent = null, memPercent = null, groupName = " ALL ",
    )
    private val offline = desktop.copy(id = "offline", online = false)
    private val phone = desktop.copy(id = "phone", os = "Android 15", groupName = "Home",
        online = false, controllerOnline = true, notes = "Gaming")
    private val all = listOf(desktop, offline, phone)

    @Test fun onlineIncludesControllersAndCombinesWithSearch() {
        assertEquals(listOf(phone) to listOf(desktop), filterDeviceSections(all, null, true, ""))
        assertEquals(listOf(phone) to emptyList<DeviceItem>(), filterDeviceSections(all, "Home", true, " GAMING "))
    }

    @Test fun literalAllIsARealGroupAndNullMeansAllGroups() {
        assertEquals(emptyList<DeviceItem>() to listOf(desktop, offline), filterDeviceSections(all, "ALL", false, ""))
        assertEquals(listOf(phone) to listOf(desktop, offline), filterDeviceSections(all, null, false, ""))
    }
}
