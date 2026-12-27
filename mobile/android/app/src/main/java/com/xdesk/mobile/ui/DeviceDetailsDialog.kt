package com.xdesk.mobile.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.theme.XDeskColors

internal fun deviceVersionLabel(version: String): String =
    version.trim().removePrefix("v").let { if (it.isEmpty()) "" else "v$it" }

@Composable
internal fun DeviceDetailsDialog(device: DeviceItem, dismiss: () -> Unit) {
    ZincDialog(
        title = msgText(R.string.device_details),
        onDismiss = dismiss,
        dismissText = msgText(R.string.close),
    ) {
        DeviceDetail(R.string.device_name, device.name)
        DeviceDetail(R.string.device_id, device.id)
        DeviceDetail(R.string.device_system, formatOsName(device.os, includeArchitecture = true))
        DeviceDetail(R.string.device_version, deviceVersionLabel(device.version))
        DeviceDetail(R.string.device_gpu, device.gpu)
        val display = listOfNotNull(
            device.resolution.takeIf { it.isNotBlank() },
            device.refreshRate.takeIf { it > 0 }?.let { "$it Hz" },
        ).joinToString(" · ")
        DeviceDetail(R.string.device_display, display)
        DeviceDetail(R.string.video_codec, device.codecs)
        DeviceDetail(R.string.device_mac, device.macAddress)
        DeviceDetail(R.string.group, device.groupName)
        DeviceDetail(R.string.notes, device.notes)
    }
}

@Composable
private fun DeviceDetail(label: Int, value: String) {
    if (value.isBlank()) return
    val colors = XDeskColors
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(msgText(label), color = colors.muted, fontSize = 12.sp)
        SelectionContainer {
            Text(value, color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
        }
    }
}
