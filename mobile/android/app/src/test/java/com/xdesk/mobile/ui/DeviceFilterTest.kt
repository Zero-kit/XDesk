package com.xdesk.mobile.ui

import com.xdesk.mobile.R
import com.xdesk.mobile.data.DeviceItem
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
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

    @Test fun searchMatchesIdGpuRawOsAndDisplayedSystemName() {
        val mac = desktop.copy(id = "host-A12", os = "darwin arm64", gpu = "Apple M3 Pro")
        for (query in listOf(" a12 ", "M3 PRO", "darwin", "arm64", "macOS")) {
            assertEquals(listOf(mac), filterDeviceSections(all + mac, "ALL", true, query).second)
        }
        assertEquals(emptyList<DeviceItem>(), filterDeviceSections(all + mac, "Home", true, "macOS").second)
    }

    @Test fun favoritesAndRecencyPrecedeOnlineStatusWithStableNameTies() {
        val favorite = offline.copy(id = "favorite")
        val recent = offline.copy(id = "recent")
        val duplicate = desktop.copy(id = "another")
        val order = deviceOrder("phone", favorite = { it == favorite.id },
            lastConnectedAt = { if (it == recent.id) 100L else 0L })
        assertEquals(
            listOf(phone, favorite, recent, duplicate, desktop, offline),
            (all + listOf(recent, favorite, duplicate)).sortedWith(order),
        )
    }

    @Test fun onlyOtherOnlineDesktopsWithRemoteControlCanReceivePowerActions() {
        assertTrue(desktop.canManageDesktop("local"))
        assertFalse(desktop.canManageDesktop(desktop.id))
        assertFalse(offline.canManageDesktop("local"))
        assertFalse(desktop.copy(allowRemoteControl = false).canManageDesktop("local"))
        assertFalse(phone.canManageDesktop("local"))
        assertFalse(phone.copy(online = true).canManageDesktop("local"))
    }

    @Test fun detailsKeepArchitectureAndNormalizeVersionPrefix() {
        assertEquals("macOS", formatOsName("darwin arm64"))
        assertEquals("macOS arm64", formatOsName("darwin arm64", includeArchitecture = true))
        assertEquals("Android 15", formatOsName("Android 15", includeArchitecture = true))
        assertEquals("v1.0.1", deviceVersionLabel("1.0.1"))
        assertEquals("v1.0.1", deviceVersionLabel("v1.0.1"))
        assertEquals("", deviceVersionLabel(" "))
    }

    @Test fun remoteTaskLabelsDistinguishInstallProgressAndResults() {
        assertEquals(R.string.remote_update_verifying, remoteTaskStatusLabel("verifying"))
        assertEquals(R.string.remote_update_installing, remoteTaskStatusLabel("installing"))
        assertEquals(R.string.remote_update_succeeded, remoteTaskStatusLabel("succeeded"))
        assertEquals(R.string.remote_update_satisfied, remoteTaskStatusLabel("satisfied"))
        assertEquals(R.string.remote_update_failed, remoteTaskStatusLabel("failed"))
    }
}
